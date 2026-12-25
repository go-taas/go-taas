// Command controller runs the resource reconciliation loop: it consumes
// desired-state change messages from the message queue and applies them
// to the Kubernetes cluster.
package main

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"gorm.io/gorm"
	metricsclientset "k8s.io/metrics/pkg/client/clientset/versioned"

	"github.com/go-taas/go-taas/internal/controller"
	"github.com/go-taas/go-taas/pkg/config"
	"github.com/go-taas/go-taas/pkg/database"
	"github.com/go-taas/go-taas/pkg/k8s"
	"github.com/go-taas/go-taas/pkg/logger"
	"github.com/go-taas/go-taas/pkg/mq"
	"github.com/go-taas/go-taas/pkg/server"
)

var (
	version   = "dev"
	commit    = "unknown"
	buildTime = "unknown"
)

var _, _, _ = version, commit, buildTime

func main() {
	args := (&config.Arguments{
		ConfigPath: config.DefaultConfigPath(),
	}).Parse()

	config.ParseConfigs(args.ConfigPath)
	cfg := config.GetConfig()
	if err := logger.Init(logger.Config{
		Level:    server.LogLevelFromConfig(cfg.Log.Level),
		Encoding: cfg.Log.Encoding,
	}); err != nil {
		panic(err)
	}

	mqClient, err := mq.NewClient(&cfg.MQ)
	if err != nil {
		logger.S().Fatalw("init mq failed", "err", err)
	}
	defer func() { _ = mqClient.Close() }()

	k8sClient, err := k8s.NewClient(&k8s.Config{Kubeconfig: cfg.Controller.Kubeconfig})
	if err != nil {
		logger.S().Fatalw("init kubernetes client failed", "err", err)
	}

	// Feature #47: the shared serving-scheme cache. It defaults to plain
	// and is populated by the runtime.scheme consumer so a restarted
	// controller reconverges without a database.
	schemeCache := controller.NewSchemeCache()

	// Serving reads the weights through the default storage backend, so the
	// backend's claim and mount path win over the legacy controller.weights
	// settings. With no storage.backends the normalized default is the
	// legacy filesystem backend, which keeps the values identical.
	weights := controller.WeightsConfig{
		StorageClass: cfg.Controller.Weights.StorageClass,
		PVCName:      cfg.Controller.Weights.PVCName,
		MountPath:    cfg.Controller.Weights.MountPath,
	}
	if backend, err := cfg.Storage.Resolve(""); err == nil {
		if claim := backend.Filesystem.ExistingClaim; claim != "" {
			weights.PVCName = claim
		}
		if mount := backend.Filesystem.MountPath; mount != "" {
			weights.MountPath = mount
		}
		if class := backend.Filesystem.Provision.StorageClass; class != "" {
			weights.StorageClass = class
		}
	}
	// A cache-delivery pod mounts the node-local warmup directory. The
	// controller resolves the host path from the platform-managed
	// LocalModelNodeGroup of the model's warmup, so no path is baked in here.
	reconciler := controller.NewK8sReconciler(k8sClient, mqClient, cfg.Infer.EndpointBaseURL, cfg.Controller.Namespace, weights, schemeCache)
	// Feature #52 (AD13): the vGPU slicing-pool HAMI contract. The
	// placement-policy annotation, the pool's scheduling hint, and the
	// pool's node label selector are config-driven.
	reconciler.SetScheduling(
		cfg.Controller.Scheduling.SchedulerName,
		cfg.Controller.Scheduling.PriorityClassHigh,
		cfg.Controller.Scheduling.PriorityClassNormal,
		cfg.Controller.Scheduling.PriorityClassLow,
		cfg.Controller.Scheduling.Queue,
	)
	// RDMA devices are allocated through DRA. The DeviceClass is cluster
	// infrastructure created by the chart; the controller only needs its
	// name for services that accept the platform default.
	reconciler.SetRDMAConfig(cfg.Controller.RDMA.DeviceClass)
	if err := reconciler.SetSGLangRouterConfig(cfg.Controller.SGLangRouterImage, cfg.Controller.SGLangRouterArgs); err != nil {
		logger.S().Fatalw("invalid SGLang Router configuration", "err", err)
	}
	if err := reconciler.SetSGLangMooncakePoolConfig(controller.SGLangMooncakePoolConfig{
		Enabled:                  cfg.Controller.MooncakePool.Enabled,
		Image:                    cfg.Controller.MooncakePool.Image,
		ImagePullPolicy:          cfg.Controller.MooncakePool.ImagePullPolicy,
		StoreReplicas:            cfg.Controller.MooncakePool.StoreReplicas,
		GlobalSegmentSize:        cfg.Controller.MooncakePool.GlobalSegmentSize,
		Protocol:                 cfg.Controller.MooncakePool.Protocol,
		DeviceName:               cfg.Controller.MooncakePool.DeviceName,
		EvictionHighWatermark:    cfg.Controller.MooncakePool.EvictionHighWatermark,
		StoreMemoryRequest:       cfg.Controller.MooncakePool.StoreMemoryRequest,
		StoreCPURequest:          cfg.Controller.MooncakePool.StoreCPURequest,
		MasterMemoryRequest:      cfg.Controller.MooncakePool.MasterMemoryRequest,
		MasterCPURequest:         cfg.Controller.MooncakePool.MasterCPURequest,
		EnableDecodeHiCache:      cfg.Controller.MooncakePool.EnableDecodeHiCache,
		EnableMultiTenants:       cfg.Controller.MooncakePool.EnableMultiTenants,
		TenantQuotaConnectorType: cfg.Controller.MooncakePool.TenantQuotaConnectorType,
		TenantQuotaConnectorURI:  cfg.Controller.MooncakePool.TenantQuotaConnectorURI,
		TenantQuotaBytes:         cfg.Controller.MooncakePool.TenantQuotaBytes,
	}); err != nil {
		logger.S().Fatalw("invalid SGLang Mooncake Pool configuration", "err", err)
	}
	reconciler.SetVGPUConfig(
		cfg.VGPU.HAMI.PolicyAnnotation,
		"binpack",
		cfg.VGPU.HAMI.SchedulerName,
	)
	// A Gateway that serves InferencePool backends lets KServe own the model
	// route; the router then forwards to it on the internal listener so the
	// endpoint picker, not the Service, chooses the pod.
	if epp, ok := reconciler.(interface {
		SetEPP(enabled bool, gatewayName, gatewayNamespace string)
	}); ok {
		name := cfg.Runtime.DataPlane.ParentRefName
		if name == "" {
			name = cfg.Runtime.Gateway.Name
		}
		namespace := cfg.Runtime.DataPlane.ParentRefNamespace
		if namespace == "" {
			namespace = cfg.Runtime.Gateway.Namespace
		}
		epp.SetEPP(cfg.Runtime.DataPlane.EPPEnabled, name, namespace)
	}
	// Model warmup: inject node affinity toward nodes whose local cache
	// holds the model.
	if warmup, ok := reconciler.(interface {
		SetWarmupConfig(enabled bool, mode string, weight int)
	}); ok {
		warmup.SetWarmupConfig(cfg.Warmup.Enabled, cfg.Warmup.Scheduling.Mode, int(cfg.Warmup.Scheduling.Weight))
	}
	ctrl := controller.New(mqClient, reconciler)
	// Asynchronous model transfers run as Kubernetes Jobs. The reconciler
	// is wired only when an image is configured: without one there is
	// nothing to run.
	if strings.TrimSpace(cfg.Transfer.Image) != "" {
		ctrl.SetModelTransferReconciler(controller.NewModelTransferReconciler(
			k8sClient.Clientset(), mqClient, cfg.Transfer, cfg.Storage,
		))
	}
	// Model warmup creates the KServe LocalModel resources the node agent
	// consumes.
	if cfg.Warmup.Enabled {
		warmupReconciler := controller.NewModelWarmupReconciler(
			k8sClient.Dynamic(), mqClient, cfg.Warmup, cfg.Storage, cfg.Controller.Namespace,
			controller.WarmupSeedConfig{
				Image:          cfg.Transfer.Image,
				Namespace:      cfg.Transfer.Namespace,
				ServiceAccount: cfg.Transfer.ServiceAccount,
				NodeSelector:   cfg.Transfer.NodeSelector,
				Tolerations:    cfg.Transfer.Tolerations,
			},
		)
		// A failed seed Job's reason is in the transfer pod's log, not in the
		// Job's generic backoff-limit condition; read it so the cache entry
		// tells the operator why warming stopped.
		warmupReconciler.SetSeedLogReader(controller.NewPodTailReader(k8sClient.Clientset()))
		ctrl.SetModelWarmupReconciler(warmupReconciler)
	}
	// The periodic pod-failure scanner publishes a failed status for any
	// running service whose pod has a terminal failure, keeping the k8s
	// resources for diagnosis.
	ctrl.SetPodFailureDetector(controller.NewPodFailureDetector(
		k8sClient.Clientset(), k8sClient.Dynamic(), cfg.Controller.Namespace, cfg.Controller.PodFailureDetector.Interval,
		cfg.Infer.EndpointBaseURL, mqClient,
	))
	// Feature #18: the accelerator inventory collector lists nodes and
	// publishes the full snapshot on the configured interval.
	ctrl.SetInventoryCollector(controller.NewInventoryCollector(
		k8sClient.Clientset(), mqClient, cfg.Accelerator.CollectInterval,
	))
	// Feature #47: the runtime collector publishes the control-plane and
	// served-model snapshot. The scheme consumer only caches the scheme the
	// console selects, which the reconciler reads when it builds an object.
	if cfg.Runtime.SchemeConsumer.Enabled {
		ctrl.SetRuntimeSchemeConsumer(controller.NewRuntimeSchemeConsumer(mqClient, schemeCache))
	}
	ctrl.SetRuntimeCollector(controller.NewRuntimeCollector(
		k8sClient.Clientset(), k8sClient.Dynamic(), mqClient,
		controller.RuntimeCollectorConfig{
			Interval:         cfg.Runtime.CollectInterval,
			Namespace:        cfg.Controller.Namespace,
			GatewayNamespace: cfg.Runtime.Gateway.DeploymentNamespace,
			Gateway:          cfg.Runtime.Gateway.Deployment,
		},
		schemeCache,
	))
	// Feature #37: the per-service resource sampling loop reads
	// CPU/memory from the Kubernetes metrics-server and GPU utilization
	// from the accelerator signals, and writes sample rows to the
	// service_resource_metrics table. It is wired when the database is
	// reachable; the metrics-server client is built from the same
	// kubeconfig.
	//
	// The connection is retried: a pod that starts before PostgreSQL is
	// ready used to lose the sampler for the rest of its life (one failed
	// InitDB silently disabled metrics until the next restart).
	// The sampler exists for installations without Prometheus. When
	// Prometheus is the source (the metrics page reads it), writing the
	// same numbers into PostgreSQL is pure churn: skip it and say so.
	if cfg.ResourceMetrics.PrometheusURL != "" {
		logger.S().Infow("controller: resource sampling disabled, the metrics page reads Prometheus",
			"prometheus", cfg.ResourceMetrics.PrometheusURL)
	} else if db, dbErr := initDBWithRetry(&cfg.Databases.Master, controllerDBRetryWindow); dbErr == nil {
		defer func() {
			if sqlDB, err := db.DB(); err == nil {
				_ = sqlDB.Close()
			}
		}()
		metricsClient, mcErr := metricsclientset.NewForConfig(k8sClient.RESTConfig())
		if mcErr == nil {
			ctrl.SetResourceSampler(controller.NewResourceSampler(
				db,
				controller.NewK8sResourceSampleProvider(
					k8sClient.Clientset(), k8sClient.Dynamic(), metricsClient, cfg.Controller.Namespace, nil,
				),
				cfg.Controller.ResourceMetrics.SampleInterval,
			))
		} else {
			logger.S().Warnw("controller: resource sampling disabled, metrics client unavailable", "err", mcErr)
		}
	} else {
		logger.S().Warnw("controller: resource sampling disabled, database unreachable", "err", dbErr)
	}

	// Feature #40: the per-cluster health collection loop reads the
	// clusters table and publishes a full snapshot to cluster.health. It
	// needs the database; the local cluster is collected with the
	// controller's own client, remote clusters resolve their kubeconfig
	// reference against controller.cluster.kubeconfigDir.
	if db, dbErr := initDBWithRetry(&cfg.Databases.Master, controllerDBRetryWindow); dbErr == nil {
		defer func() {
			if sqlDB, err := db.DB(); err == nil {
				_ = sqlDB.Close()
			}
		}()
		ctrl.SetClusterCollector(controller.NewClusterCollector(
			db,
			k8sClient.Clientset(),
			mqClient,
			cfg.Controller.Cluster.CollectInterval,
			cfg.Controller.Cluster.KubeconfigDir,
		))
		// A stop/delete marks the row before publishing its change event.
		// Reading the desired state lets a reconcile that is waiting for an
		// engine notice the change and abandon the wait, so the teardown is
		// not delayed by the 20-minute readiness timeout.
		reconciler.SetServiceStateProvider(func(ctx context.Context, serviceID string) (string, time.Time, bool, error) {
			var row struct {
				State     string
				UpdatedAt time.Time
			}
			tx := db.WithContext(ctx).Table("inference_services").
				Select("state, updated_at").Where("id = ?", serviceID).Scan(&row)
			if tx.Error != nil {
				return "", time.Time{}, false, tx.Error
			}
			if tx.RowsAffected == 0 {
				return "", time.Time{}, false, nil
			}
			return row.State, row.UpdatedAt, true, nil
		})
	} else {
		logger.S().Warnw("controller: cluster health collection disabled, database unreachable", "err", dbErr)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	run := func(runCtx context.Context) error { return ctrl.Run(runCtx) }

	// Controller HA: replicas contend for a coordination.k8s.io Lease and only
	// the holder consumes the desired-state stream. A follower holds no queue
	// consumer, so it cannot reconcile anything; when the leader dies the next
	// replica takes the lease and replays whatever the dead one had not
	// acknowledged (the queue delivers at-least-once).
	election := cfg.Controller.LeaderElection
	if election.Enabled {
		electionCfg := k8s.LeaderElectionConfig{
			LockName:      election.LeaseName,
			Namespace:     election.Namespace,
			Identity:      election.Identity,
			LeaseDuration: election.LeaseDuration,
			RenewDeadline: election.RenewDeadline,
			RetryPeriod:   election.RetryPeriod,
		}
		logger.S().Info("controller started with leader election")
		err := k8s.RunLeaderElected(ctx, k8sClient.Clientset(), electionCfg, run)
		if errors.Is(err, k8s.ErrLeadershipLost) {
			// Exit non-zero so the container restarts as a follower: a
			// replica that keeps running after losing the lease would be a
			// half-stopped consumer still holding queue messages the new
			// leader needs.
			logger.S().Errorw("controller: leadership lost; exiting so this replica restarts as a follower",
				"lease", electionCfg.LockName, "namespace", electionCfg.Namespace)
			stop()
			os.Exit(1)
		}
		if err != nil {
			logger.S().Fatalw("controller exited with error", "err", err)
		}
	} else if err := run(ctx); err != nil {
		logger.S().Fatalw("controller exited with error", "err", err)
	}
	logger.S().Info("controller stopped")
}

// controllerDBRetryWindow bounds how long startup keeps trying to reach
// the database. Long enough to outlast a dependency rolling update, short
// enough that a genuinely broken configuration still fails visibly.
const controllerDBRetryWindow = 90 * time.Second

// initDBWithRetry opens the database, retrying until the window expires.
// Features that need the database are wired from the result, so a
// transient outage at boot must not decide they are unavailable forever.
func initDBWithRetry(cfg *config.DBConfig, window time.Duration) (*gorm.DB, error) {
	deadline := time.Now().Add(window)
	var lastErr error
	for attempt := 1; ; attempt++ {
		db, err := database.InitDB(cfg)
		if err == nil {
			return db, nil
		}
		lastErr = err
		if time.Now().After(deadline) {
			return nil, lastErr
		}
		logger.S().Infow("controller: database not ready, retrying", "attempt", attempt, "err", err)
		time.Sleep(2 * time.Second)
	}
}
