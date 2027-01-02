package controller

import (
	"context"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"

	"github.com/go-taas/go-taas/pkg/logger"
	"k8s.io/client-go/kubernetes"
)

const (
	sglangDrainStartedAnnotation = "go-taas.com/drain-started-at"
	sglangDrainSelectorLabel     = "go-taas.com/sglang-drain"
	sglangDrainSelectorValue     = "excluded"
	sglangRouterDiscoveryTimeout = 30 * time.Second
	sglangRouterDiscoveryPoll    = time.Second
	sglangDrainPollInterval      = 2 * time.Second
	sglangDrainTimeout           = 2 * time.Minute
	sglangDrainZeroSamples       = 3
)

// sglangDrainGroupIndex extracts the logical group index from its stable
// discovery Service name. StatefulSet ordinals are groupIndex*PodGroupSize.
func sglangDrainGroupIndex(evt changeEvent, role, serviceName string) (int32, error) {
	prefix := dnsNameWithSuffix(evt.Name, "-sgl-"+role+"-g")
	if !strings.HasPrefix(serviceName, prefix) {
		return 0, fmt.Errorf("unexpected discovery Service name %q for role %s", serviceName, role)
	}
	raw := strings.TrimPrefix(serviceName, prefix)
	group, err := strconv.ParseInt(raw, 10, 32)
	if err != nil || group < 0 {
		return 0, fmt.Errorf("invalid Engine Group index in discovery Service %q", serviceName)
	}
	return int32(group), nil
}

// drainSGLangDiscoveryService removes one logical Engine Group from Kubernetes
// discovery before reducing StatefulSet replicas. The Service itself is kept
// as the durable drain record: its annotation survives controller restarts,
// while its deliberately unmatched selector removes the group from Router
// discovery. Every Router replica must confirm that the worker disappeared
// from its live registry before engine running+queued metrics are sampled.
//
// When Prometheus is not configured, preserve the historical immediate-delete
// behavior for existing installations. When it is configured but unavailable,
// fail closed and leave the Service drain record and StatefulSet intact.
func sglangEngineMetricsEnabled(evt changeEvent, role serveRole) bool {
	engineArgs, extraArgs := evt.argsForRole(role.Name)
	if value, configured := engineArgs["enable-metrics"]; configured {
		value = strings.TrimSpace(strings.ToLower(value))
		return value != "" && value != "flag:false" && value != "false" && value != "0"
	}
	for i, arg := range extraArgs {
		arg = strings.TrimSpace(arg)
		if arg == "--enable-metrics" {
			if i+1 < len(extraArgs) {
				next := strings.ToLower(strings.TrimSpace(extraArgs[i+1]))
				if next == "false" || next == "0" {
					return false
				}
			}
			return true
		}
		if arg == "--enable-metrics=true" {
			return true
		}
		if arg == "--enable-metrics=false" {
			return false
		}
	}
	return evt.Autoscaling != nil && evt.Autoscaling.Enabled
}

func (r *k8sReconciler) deleteSGLangDiscoveryService(ctx context.Context, serviceName string) error {
	if err := r.clientset.CoreV1().Services(r.namespace).Delete(ctx, serviceName, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("delete discovery Service: %w", err)
	}
	return nil
}

// drainSGLangDiscoveryService removes one logical Engine Group from discovery
// before reducing StatefulSet replicas. Metrics are consulted only when this
// engine role actually exports them; discovery removal always has a bounded
// fallback so a missing leader, Router metric, or ServiceMonitor cannot wedge
// a scale-down indefinitely.
func (r *k8sReconciler) drainSGLangDiscoveryService(
	ctx context.Context,
	evt changeEvent,
	role serveRole,
	serviceName string,
) error {
	services := r.clientset.CoreV1().Services(r.namespace)
	svc, err := services.Get(ctx, serviceName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("get discovery Service: %w", err)
	}
	if !ownedByService(svc.Labels, evt.ServiceID) {
		return fmt.Errorf("discovery Service is not owned by service %s", evt.ServiceID)
	}

	// A general Prometheus URL does not imply this engine exposes SGLang queue
	// metrics. Autoscaling-disabled roles do not receive --enable-metrics.
	if r.sglangMetrics == nil || !sglangEngineMetricsEnabled(evt, role) {
		return r.deleteSGLangDiscoveryService(ctx, serviceName)
	}

	group, err := sglangDrainGroupIndex(evt, role.Name, serviceName)
	if err != nil {
		return err
	}
	if raw := svc.Annotations[sglangDrainStartedAnnotation]; raw == "" {
		if svc.Annotations == nil {
			svc.Annotations = make(map[string]string)
		}
		svc.Annotations[sglangDrainStartedAnnotation] = time.Now().UTC().Format(time.RFC3339Nano)
		svc.Spec.Selector = map[string]string{sglangDrainSelectorLabel: sglangDrainSelectorValue}
		if _, err := services.Update(ctx, svc, metav1.UpdateOptions{}); err != nil {
			return fmt.Errorf("mark discovery Service as draining: %w", err)
		}
	} else if _, err := time.Parse(time.RFC3339Nano, raw); err != nil {
		return fmt.Errorf("invalid drain timestamp on Service %s: %w", serviceName, err)
	}

	leaderName := sglangStatefulSetName(evt, role.Name) + "-" + strconv.Itoa(int(group*role.PodGroupSize))
	leader, leaderErr := r.clientset.CoreV1().Pods(r.namespace).Get(ctx, leaderName, metav1.GetOptions{})
	if leaderErr != nil || leader.Status.PodIP == "" || !podReady(leader) {
		logger.S().Warnw("controller: SGLang drain cannot sample an unavailable Engine Group leader; proceeding with scale-down",
			"service_id", evt.ServiceID, "role", role.Name, "group", group, "pod", leaderName, "err", leaderErr)
		return r.deleteSGLangDiscoveryService(ctx, serviceName)
	}

	if err := r.awaitSGLangRouterWorkerRemoval(ctx, evt, leader.Status.PodIP); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		logger.S().Warnw("controller: SGLang Router discovery confirmation unavailable; proceeding after bounded wait",
			"service_id", evt.ServiceID, "role", role.Name, "group", group, "err", err)
		return r.deleteSGLangDiscoveryService(ctx, serviceName)
	}

	drainCtx, cancel := context.WithTimeout(ctx, sglangDrainTimeout)
	defer cancel()
	ticker := time.NewTicker(sglangDrainPollInterval)
	defer ticker.Stop()
	zeroSamples := 0
	var lastErr error
	for {
		load, sampleErr := r.sglangMetrics.engineGroupLoad(drainCtx, r.clientset, r.namespace, evt, role, group)
		if sampleErr != nil {
			lastErr = sampleErr
			zeroSamples = 0
		} else if load == 0 {
			zeroSamples++
			if zeroSamples >= sglangDrainZeroSamples {
				return r.deleteSGLangDiscoveryService(ctx, serviceName)
			}
		} else {
			zeroSamples = 0
			lastErr = nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-drainCtx.Done():
			if ctx.Err() != nil {
			return ctx.Err()
		}
			logger.S().Warnw("controller: SGLang Engine Group did not produce a confirmed zero-load sample before drain timeout; proceeding with scale-down",
				"service_id", evt.ServiceID, "role", role.Name, "group", group, "last_error", lastErr, "timeout", sglangDrainTimeout)
			return r.deleteSGLangDiscoveryService(ctx, serviceName)
		case <-ticker.C:
		}
	}
}

// awaitSGLangRouterWorkerRemoval waits until every ready Router replica has
// removed the target engine from its live worker registry. The worker-health
// gauge is sampled from that registry; after EndpointSlice watch convergence,
// the target worker_url series disappears on every Router pod.
func (r *k8sReconciler) awaitSGLangRouterWorkerRemoval(ctx context.Context, evt changeEvent, workerIP string) error {
	waitCtx, cancel := context.WithTimeout(ctx, sglangRouterDiscoveryTimeout)
	defer cancel()
	ticker := time.NewTicker(sglangRouterDiscoveryPoll)
	defer ticker.Stop()

	selector := "app=" + evt.Name + ",go-taas.com/component=" + sglangRouterComponent + "," + labelServiceID + "=" + evt.ServiceID
	for {
		deployment, err := r.clientset.AppsV1().Deployments(r.namespace).Get(waitCtx, sglangRouterDeploymentName(evt), metav1.GetOptions{})
		if err != nil {
			return fmt.Errorf("get Router Deployment: %w", err)
		}
		expected := int32(1)
		if deployment.Spec.Replicas != nil {
			expected = *deployment.Spec.Replicas
		}
		pods, err := r.clientset.CoreV1().Pods(r.namespace).List(waitCtx, metav1.ListOptions{LabelSelector: selector})
		if err != nil {
			return fmt.Errorf("list Router Pods: %w", err)
		}
		ready := make([]*corev1.Pod, 0, expected)
		for i := range pods.Items {
			pod := &pods.Items[i]
			if pod.DeletionTimestamp == nil && pod.Status.PodIP != "" && podReady(pod) {
				ready = append(ready, pod)
			}
		}
		if len(ready) == int(expected) && expected > 0 {
			allRemoved := true
			for _, pod := range ready {
				body, err := routerMetrics(waitCtx, pod.Status.PodIP, int(sglangRouterPort))
				if err != nil {
					return fmt.Errorf("read Router %s metrics: %w", pod.Name, err)
				}
				registered, metricAvailable := routerMetricsWorkerRegistered(body, workerIP)
				if !metricAvailable {
					return fmt.Errorf("router %s does not expose sgl_router_worker_health; refusing unsafe scale-down", pod.Name)
				}
				if registered {
					allRemoved = false
					break
				}
			}
			if allRemoved {
				return nil
			}
		}
		select {
		case <-waitCtx.Done():
			return fmt.Errorf("router replicas did not all remove worker %s within %s: %w", workerIP, sglangRouterDiscoveryTimeout, waitCtx.Err())
		case <-ticker.C:
		}
	}
}

func routerMetrics(ctx context.Context, host string, port int) (string, error) {
	client := &http.Client{Timeout: 2 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://%s:%d/metrics", host, port), nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("router metrics endpoint returned %s", resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return "", err
	}
	return string(body), nil
}

func routerMetricsWorkerRegistered(metrics, workerIP string) (registered, metricAvailable bool) {
	for _, line := range strings.Split(metrics, "\n") {
		if strings.HasPrefix(line, "# HELP sgl_router_worker_health ") || strings.HasPrefix(line, "# TYPE sgl_router_worker_health ") {
			metricAvailable = true
		}
		if !strings.HasPrefix(line, "sgl_router_worker_health{") {
			continue
		}
		metricAvailable = true
		if workerIP == "" {
			return true, true
		}
		// Kubernetes discovery registers endpoint Pod IPs as worker URLs.
		// Match the worker_url label boundary rather than a loose IP substring
		// (10.0.0.8 must not match 10.0.0.80).
		if strings.Contains(line, `worker_url="http://`+workerIP+":") ||
			strings.Contains(line, `worker_url="https://`+workerIP+":") {
			return true, true
		}
	}
	return false, metricAvailable
}

// routerMetricsContainWorkerIP is retained as a small predicate for unit tests.
func routerMetricsContainWorkerIP(metrics, workerIP string) bool {
	registered, _ := routerMetricsWorkerRegistered(metrics, workerIP)
	return registered
}

// engineGroupLoad observes exactly one rank-zero Pod. A logical Engine Group
// may contain multiple TP/PP ranks, but counting every rank would multiply the
// same request load and could never establish a correct drain condition.
func (p *sglangPrometheusMetrics) engineGroupLoad(
	ctx context.Context,
	clientset kubernetes.Interface,
	namespace string,
	evt changeEvent,
	role serveRole,
	group int32,
) (int, error) {
	if p == nil {
		return 0, fmt.Errorf("prometheus metrics source is not configured")
	}
	if namespace == "" {
		namespace = p.namespace
	}
	if namespace == "" {
		return 0, fmt.Errorf("inference namespace is empty")
	}
	if role.PodGroupSize < 1 || group < 0 || group >= 100 {
		return 0, fmt.Errorf("invalid SGLang %s Engine Group %d topology", role.Name, group)
	}

	selector := labels.Set{
		labelServiceID:          evt.ServiceID,
		"go-taas.com/component": sglangEngineComponent,
		"go-taas.com/role":      role.Name,
	}.AsSelector().String()
	pods, err := clientset.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{LabelSelector: selector})
	if err != nil {
		return 0, fmt.Errorf("list SGLang %s Pods: %w", role.Name, err)
	}
	leaderName := sglangStatefulSetName(evt, role.Name) + "-" + strconv.Itoa(int(group*role.PodGroupSize))
	leaderReady := false
	for i := range pods.Items {
		pod := &pods.Items[i]
		if pod.Name == leaderName && pod.DeletionTimestamp == nil && podReady(pod) {
			leaderReady = true
			break
		}
	}
	if !leaderReady {
		return 0, fmt.Errorf("SGLang %s Engine Group %d leader Pod %s is not ready", role.Name, group, leaderName)
	}

	podMatcher := fmt.Sprintf("namespace=%q,pod=%q", namespace, leaderName)
	freshPerPod := func(metric string) string {
		selector := metric + "{" + podMatcher + "}"
		fresh := fmt.Sprintf("%s and (time() - timestamp(%s) < %d)",
			selector, selector, int(sglangMetricFreshness.Seconds()))
		return fmt.Sprintf("max by (pod) (%s)", fresh)
	}
	perPod := freshPerPod(sglangQueueMetric) + " + " + freshPerPod(sglangRunningMetric)
	sum, found, err := p.queryScalar(ctx, "sum("+perPod+")")
	if err != nil {
		return 0, err
	}
	if !found {
		return 0, fmt.Errorf("SGLang %s Engine Group %d running/queued metrics are missing or stale", role.Name, group)
	}
	count, countFound, err := p.queryScalar(ctx, "count("+perPod+")")
	if err != nil {
		return 0, err
	}
	if !countFound || int(count) != 1 {
		return 0, fmt.Errorf("SGLang %s Engine Group %d metrics incomplete: got %.0f series, want 1", role.Name, group, count)
	}
	if math.IsNaN(sum) || math.IsInf(sum, 0) || sum < 0 {
		return 0, fmt.Errorf("SGLang %s Engine Group %d load is invalid: %v", role.Name, group, sum)
	}
	return int(math.Ceil(sum)), nil
}
