package controller

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"

	"github.com/go-taas/go-taas/pkg/logger"
	"github.com/go-taas/go-taas/pkg/mq"
)

// PodFailureDetector periodically scans the inference pods in the
// namespace and publishes a "failed" status for any service whose pod
// has a terminal failure (ImagePullBackOff, CrashLoopBackOff, OOMKilled,
// Unschedulable). It covers the window after a service is running: the
// initial deploy already fails fast through awaitEngineReady, but a pod
// that crashes later would otherwise leave the service "running" forever.
//
// The detector only reports failures; it never deletes resources, so a
// failed service keeps its StormService and pods for diagnosis.
type PodFailureDetector struct {
	clientset       kubernetes.Interface
	dyn             dynamic.Interface
	namespace       string
	interval        time.Duration
	statusPublisher mq.Client
	endpointBaseURL string

	mu sync.Mutex
	// lastState remembers the state last published per service so a scan
	// reports a transition, not the same fact every tick. It also lets the
	// scanner clear a stale "failed" once the workload is healthy again:
	// recovery has no change event to ride on.
	lastState  map[string]string
	lastReason map[string]string
}

// NewPodFailureDetector builds a PodFailureDetector.
func NewPodFailureDetector(clientset kubernetes.Interface, dyn dynamic.Interface, namespace string, interval time.Duration, endpointBaseURL string, statusPublisher mq.Client) *PodFailureDetector {
	if namespace == "" {
		namespace = "taas-infer"
	}
	if interval <= 0 {
		interval = 30 * time.Second
	}
	return &PodFailureDetector{
		clientset:       clientset,
		dyn:             dyn,
		namespace:       namespace,
		interval:        interval,
		statusPublisher: statusPublisher,
		endpointBaseURL: endpointBaseURL,
		lastState:       map[string]string{},
		lastReason:      map[string]string{},
	}
}

// Run scans on the interval until ctx is cancelled.
func (d *PodFailureDetector) Run(ctx context.Context) {
	ticker := time.NewTicker(d.interval)
	defer ticker.Stop()

	d.scanOnce(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			d.scanOnce(ctx)
		}
	}
}

// scanOnce lists the inference pods and publishes a failed status for
// every service with a terminal pod failure. Errors are logged; the loop
// retries on the next tick.
func (d *PodFailureDetector) scanOnce(ctx context.Context) {
	if d.statusPublisher == nil {
		return
	}
	pods, err := d.clientset.CoreV1().Pods(d.namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		logger.S().Warnw("controller: pod failure scan failed", "err", err)
		return
	}
	// Group pods by service id. A KServe pod carries no id of its own, so the
	// index resolves it from the KServe workload's name.
	byName := serviceIDsByWorkloadName(ctx, d.dyn, d.namespace)
	newestRS := d.newestReplicaSetByPod(ctx, pods.Items)
	byService := map[string][]corev1.Pod{}
	names := map[string]string{}
	for i := range pods.Items {
		pod := pods.Items[i]
		if pod.DeletionTimestamp != nil {
			// A terminating pod describes the rollout being replaced.
			continue
		}
		if rs := podOwnerReplicaSet(&pod); rs != "" && newestRS != "" && rs != newestRS {
			continue
		}
		svcID := podServiceID(&pod, byName)
		if svcID == "" {
			continue
		}
		byService[svcID] = append(byService[svcID], pod)
		if workload := pod.Labels[kserveWorkloadNameLabel]; workload != "" {
			names[svcID] = workload
		}
	}
	for svcID, svcPods := range byService {
		if reason := terminalPodFailureIn(svcPods); reason != "" {
			d.reportFailure(ctx, svcID, reason)
			continue
		}
		// Recovery: a workload whose pods are all Ready again serves again,
		// so a "failed" row left behind by an earlier crash loop must not
		// stick forever. Reporting the transition keeps the row truthful
		// without waiting for a new change event.
		if allPodsReady(svcPods) {
			d.reportRunning(ctx, svcID, names[svcID])
		}
	}
}

// allPodsReady reports whether every pod is Ready.
func allPodsReady(pods []corev1.Pod) bool {
	if len(pods) == 0 {
		return false
	}
	for i := range pods {
		if !podReady(&pods[i]) {
			return false
		}
	}
	return true
}

// podReady reports whether the pod's Ready condition is true.
func podReady(pod *corev1.Pod) bool {
	for _, cond := range pod.Status.Conditions {
		if cond.Type == corev1.PodReady && cond.Status == corev1.ConditionTrue {
			return true
		}
	}
	return false
}

// podOwnerReplicaSet names the ReplicaSet that owns the pod, or "".
func podOwnerReplicaSet(pod *corev1.Pod) string {
	for _, ref := range pod.OwnerReferences {
		if ref.Kind == "ReplicaSet" {
			return ref.Name
		}
	}
	return ""
}

// newestReplicaSetByPod returns the newest ReplicaSet among the ones that own
// the listed pods. Pods from an older ReplicaSet are left over from the rollout
// being replaced and must not be read as the current state.
func (d *PodFailureDetector) newestReplicaSetByPod(ctx context.Context, pods []corev1.Pod) string {
	owned := map[string]struct{}{}
	for i := range pods {
		if rs := podOwnerReplicaSet(&pods[i]); rs != "" {
			owned[rs] = struct{}{}
		}
	}
	if len(owned) == 0 || d.clientset == nil {
		return ""
	}
	list, err := d.clientset.AppsV1().ReplicaSets(d.namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return ""
	}
	newest := ""
	var newestAt time.Time
	for i := range list.Items {
		rs := &list.Items[i]
		if _, ok := owned[rs.Name]; !ok {
			continue
		}
		if rs.CreationTimestamp.After(newestAt) {
			newestAt = rs.CreationTimestamp.Time
			newest = rs.Name
		}
	}
	return newest
}

// reportRunning publishes the recovered running state once per transition.
func (d *PodFailureDetector) reportRunning(ctx context.Context, serviceID, workloadName string) {
	if workloadName == "" {
		return
	}
	d.mu.Lock()
	if d.lastState[serviceID] == "running" {
		d.mu.Unlock()
		return
	}
	d.mu.Unlock()
	if err := d.publishStatus(ctx, serviceID, "running", d.endpointsFor(workloadName), nil); err != nil {
		logger.S().Warnw("controller: pod failure detector recovery publish failed",
			"service_id", serviceID, "err", err)
		return
	}
	d.mu.Lock()
	d.lastState[serviceID] = "running"
	d.mu.Unlock()
	logger.S().Infow("controller: inference service recovered", "service_id", serviceID)
}

// endpointsFor composes the endpoint list the reconciler would report for a
// running workload.
func (d *PodFailureDetector) endpointsFor(name string) []string {
	if d.endpointBaseURL != "" {
		return []string{strings.TrimSuffix(d.endpointBaseURL, "/") + "/" + name + "/v1"}
	}
	return []string{fmt.Sprintf("http://%s%s.%s.svc.cluster.local:%d/v1", name, kserveWorkloadSuffix, d.namespace, enginePort)}
}

// reportFailure publishes a failed status for the service. A publish
// failure is logged; the next scan retries.
func (d *PodFailureDetector) reportFailure(ctx context.Context, serviceID, reason string) {
	if len(reason) > 512 {
		reason = reason[:512]
	}
	d.mu.Lock()
	unchanged := d.lastState[serviceID] == "failed" && d.lastReason[serviceID] == reason
	d.mu.Unlock()
	if unchanged {
		return
	}
	if err := d.publishStatus(ctx, serviceID, "failed", nil, &reason); err != nil {
		logger.S().Warnw("controller: pod failure detector publish failed",
			"service_id", serviceID, "err", err)
		return
	}
	d.mu.Lock()
	d.lastState[serviceID] = "failed"
	d.lastReason[serviceID] = reason
	d.mu.Unlock()
	logger.S().Warnw("controller: inference service pod failed",
		"service_id", serviceID, "reason", reason)
}

// publishStatus publishes an observed-state report on the status subject.
func (d *PodFailureDetector) publishStatus(ctx context.Context, serviceID, state string, endpoints []string, failureReason *string) error {
	report := statusReport{
		ServiceID:     serviceID,
		State:         state,
		Endpoints:     endpoints,
		FailureReason: failureReason,
		ReportedAt:    time.Now().UTC().Format(time.RFC3339),
	}
	body, err := json.Marshal(report)
	if err != nil {
		return err
	}
	return d.statusPublisher.Publish(ctx, mq.DefaultSubjects().InferServiceStatus, body, nil)
}
