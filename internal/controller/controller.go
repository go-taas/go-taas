// Package controller consumes desired-state change messages from the
// message queue and reconciles them into Kubernetes resources:
// inference workloads, Services and image pre-pull jobs.
package controller

import (
	"context"
	"fmt"

	"github.com/go-taas/go-taas/pkg/mq"
)

// subjects holds the canonical subject names consumed by the controller.
var subjects = mq.DefaultSubjects()

// Reconciler applies desired-state changes to the cluster. It is the
// seam where message handling meets Kubernetes: keeping it an interface
// lets the consume loop be tested against a fake.
type Reconciler interface {
	// ApplyInferServiceChange applies one inference-service desired-state
	// change event.
	ApplyInferServiceChange(ctx context.Context, msg mq.Message) error

	// ApplyImageWarmup applies one image pre-pull task.
	ApplyImageWarmup(ctx context.Context, msg mq.Message) error

	// SetVGPUConfig installs the vGPU slicing-pool HAMI contract
	// (feature #52, AD13). It must be called before serving.
	SetVGPUConfig(policyAnnotation, placementPolicy, hamiSchedulerName string)

	// SetScheduling installs the pod-scheduling configuration: the
	// scheduler inference pods ask for, the PriorityClass names a service
	// priority maps onto, and the Volcano queue its PodGroup joins. It must
	// be called before serving.
	SetScheduling(schedulerName, highClass, normalClass, lowClass, queue string)

	// SetServiceStateProvider installs the desired-state reader used to
	// abandon a reconcile whose service was stopped or deleted while it
	// waited for its engine. It must be called before serving.
	SetServiceStateProvider(provider ServiceStateProvider)

	// SetRDMAConfig installs the DRA DeviceClass used when a service
	// requests RDMA devices without naming one. It must be called before
	// serving.
	SetRDMAConfig(deviceClass string)

	// SetSGLangRouterConfig configures the standalone SGLang Router image and
	// optional process-wide arguments. It must be called before serving.
	SetSGLangRouterConfig(image string, args []string) error

	// SetSGLangMooncakeConfig configures the namespace-scoped Mooncake
	SetSGLangMooncakeConfig(cfg SGLangMooncakeConfig) error
}

// Controller wires the message queue subscriptions to a Reconciler.
type Controller struct {
	client     mq.Client
	reconciler Reconciler
	// inventory is the optional accelerator inventory collector
	// (feature #18). Nil when not configured.
	inventory *InventoryCollector
	// resourceSampler is the optional per-service resource sampling loop
	// (feature #37). Nil when not configured.
	resourceSampler *ResourceSampler
	// runtimeCollector is the optional distributed-inference-runtime
	// component + registered-model collector (feature #47). Nil when not
	// configured.
	runtimeCollector *RuntimeCollector
	// runtimeScheme is the optional serving-scheme consumer (feature #47).
	runtimeScheme *RuntimeSchemeConsumer
	// clusterCollector is the optional per-cluster health collection
	// loop (feature #40). Nil when not configured.
	clusterCollector *ClusterCollector
	// podFailureDetector is the optional periodic pod-failure scanner.
	// Nil when not configured.
	podFailureDetector *PodFailureDetector
	// modelTransfer reconciles model.transfers into Kubernetes Jobs.
	// Nil when transfer Jobs are not configured.
	modelTransfer *ModelTransferReconciler
	// modelWarmup reconciles model.warmups into KServe LocalModel resources.
	// Nil when warmup is disabled.
	modelWarmup *ModelWarmupReconciler
}

// New constructs a Controller consuming client and applying events with
// reconciler.
func New(client mq.Client, reconciler Reconciler) *Controller {
	return &Controller{client: client, reconciler: reconciler}
}

// SetInventoryCollector installs the accelerator inventory collector
// (feature #18). It must be called before Run.
func (c *Controller) SetInventoryCollector(collector *InventoryCollector) {
	c.inventory = collector
}

// SetResourceSampler installs the per-service resource sampling loop
// (feature #37). It must be called before Run.
func (c *Controller) SetResourceSampler(sampler *ResourceSampler) {
	c.resourceSampler = sampler
}

// SetRuntimeCollector installs the distributed-inference-runtime
// collector (feature #47). It must be called before Run.
func (c *Controller) SetRuntimeCollector(collector *RuntimeCollector) {
	c.runtimeCollector = collector
}

// SetRuntimeSchemeConsumer installs the serving-scheme consumer
// (feature #47). It must be called before Run.
func (c *Controller) SetRuntimeSchemeConsumer(consumer *RuntimeSchemeConsumer) {
	c.runtimeScheme = consumer
}

// SetClusterCollector installs the per-cluster health collection loop
// (feature #40). It must be called before Run.
func (c *Controller) SetClusterCollector(collector *ClusterCollector) {
	c.clusterCollector = collector
}

// SetPodFailureDetector installs the periodic pod-failure scanner. It
// must be called before Run.
func (c *Controller) SetPodFailureDetector(detector *PodFailureDetector) {
	c.podFailureDetector = detector
}

// SetModelTransferReconciler installs the model-transfer Job reconciler. It
// must be called before Run.
func (c *Controller) SetModelTransferReconciler(reconciler *ModelTransferReconciler) {
	c.modelTransfer = reconciler
}

// SetModelWarmupReconciler installs the model warmup reconciler. It must be
// called before Run.
func (c *Controller) SetModelWarmupReconciler(reconciler *ModelWarmupReconciler) {
	c.modelWarmup = reconciler
}

// Run subscribes to all consumed subjects and blocks until ctx is
// cancelled or a subscription fails. Subscriptions are started in the
// background because broker clients differ in whether Subscribe blocks;
// Run only owns the overall lifecycle.
func (c *Controller) Run(ctx context.Context) error {
	errCh := make(chan error, 8)

	go func() {
		if err := mq.SubscribeDurable(ctx, c.client, subjects.InferServiceChanges, "", func(msg mq.Message) error {
			return c.reconciler.ApplyInferServiceChange(ctx, msg)
		}); err != nil {
			errCh <- err
		}
	}()
	go func() {
		if err := mq.SubscribeDurable(ctx, c.client, subjects.ImageWarmups, "", func(msg mq.Message) error {
			return c.reconciler.ApplyImageWarmup(ctx, msg)
		}); err != nil {
			errCh <- err
		}
	}()
	// Autoscaling consumes the same gateway concurrency reports that the
	// infer module persists. The controller evaluates the already-published
	// policy and republishes an ordinary desired-state event, so all engine
	// lifecycle work still flows through the existing reconciler.
	if autoscaler, ok := c.reconciler.(interface {
		ApplyConcurrencyReport(context.Context, mq.Message) error
		RunAutoscaling(context.Context)
	}); ok {
		go func() {
			if err := mq.SubscribeDurable(ctx, c.client, subjects.InferServiceConcurrency, "", func(msg mq.Message) error {
				return autoscaler.ApplyConcurrencyReport(ctx, msg)
			}); err != nil {
				errCh <- err
			}
		}()
		go autoscaler.RunAutoscaling(ctx)
	}
	if c.modelTransfer != nil {
		go func() {
			if err := mq.SubscribeDurable(ctx, c.client, subjects.ModelTransfers, "", func(msg mq.Message) error {
				return c.modelTransfer.ApplyModelTransfer(ctx, msg)
			}); err != nil {
				errCh <- err
			}
		}()
		go c.modelTransfer.Run(ctx)
	}
	if c.modelWarmup != nil {
		go func() {
			if err := mq.SubscribeDurable(ctx, c.client, subjects.ModelWarmups, "", func(msg mq.Message) error {
				return c.modelWarmup.ApplyModelWarmup(ctx, msg)
			}); err != nil {
				errCh <- err
			}
		}()
		go func() {
			if err := mq.SubscribeDurable(ctx, c.client, subjects.ModelWarmupGroups, "", func(msg mq.Message) error {
				return c.modelWarmup.ApplyNodeGroup(ctx, msg)
			}); err != nil {
				errCh <- err
			}
		}()
		go c.modelWarmup.Run(ctx)
	}
	if c.inventory != nil {
		go c.inventory.Run(ctx)
	}
	if c.resourceSampler != nil {
		go c.resourceSampler.Run(ctx)
	}
	// Feature #47: the runtime scheme/model-change consumers and the
	// component collector.
	if c.runtimeScheme != nil {
		go func() {
			if err := c.runtimeScheme.Run(ctx); err != nil {
				errCh <- err
			}
		}()
	}
	if c.runtimeCollector != nil {
		go c.runtimeCollector.Run(ctx)
	}
	// Feature #40: the per-cluster health collection loop.
	if c.clusterCollector != nil {
		go c.clusterCollector.Run(ctx)
	}
	// The periodic pod-failure scanner.
	if c.podFailureDetector != nil {
		go c.podFailureDetector.Run(ctx)
	}

	select {
	case <-ctx.Done():
		return nil
	case err := <-errCh:
		return fmt.Errorf("controller: subscription failed: %w", err)
	}
}
