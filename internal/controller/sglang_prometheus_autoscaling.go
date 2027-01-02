package controller

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-taas/go-taas/pkg/logger"
	"github.com/go-taas/go-taas/pkg/mq"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/client-go/kubernetes"
)

const (
	sglangQueueMetric     = "sglang:num_queue_reqs"
	sglangRunningMetric   = "sglang:num_running_reqs"
	sglangMetricFreshness = 45 * time.Second
)

type sglangPrometheusMetrics struct {
	baseURL   string
	namespace string
	client    *http.Client
}

func newSGLangPrometheusMetrics(baseURL, namespace string, timeout time.Duration) *sglangPrometheusMetrics {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		return nil
	}
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	return &sglangPrometheusMetrics{baseURL: baseURL, namespace: namespace, client: &http.Client{Timeout: timeout}}
}

// collectSGLangMetrics polls role-specific queue depth through Prometheus.
// Only rank-zero Pods are queried: each is the leader endpoint for one
// logical Engine Group, so TP/PP ranks are not counted as extra replicas.
func (a *runtimeAutoscaler) collectSGLangMetrics(ctx context.Context) {
	if a == nil || a.reconciler == nil || a.reconciler.sglangMetrics == nil {
		return
	}
	a.mu.RLock()
	events := make([]changeEvent, 0, len(a.events))
	for _, evt := range a.events {
		if isSGLangNativePD(evt) && evt.Autoscaling != nil && evt.Autoscaling.Enabled {
			events = append(events, evt)
		}
	}
	a.mu.RUnlock()

	for _, evt := range events {
		// Prefill remains opt-in per service. Decode is always collected;
		// Prefill is added only when the effective service policy enables it.
		roles := filterSGLangAutoscalingRoles(sglangPDServeRoles(evt), evt.Autoscaling != nil && evt.Autoscaling.PrefillEnabled)
		for _, role := range roles {
			load, err := a.reconciler.sglangMetrics.queueDepth(ctx, a.reconciler.clientset, a.reconciler.namespace, evt, role)
			if err != nil {
				logger.S().Warnw("controller: SGLang Prometheus autoscaling sample unavailable; keeping current replicas",
					"service_id", evt.ServiceID, "role", role.Name, "err", err)
				continue
			}
			body, err := json.Marshal(concurrencyReport{ServiceID: evt.ServiceID, InFlight: load, Role: role.Name})
			if err != nil {
				continue
			}
			if err := a.applyConcurrency(ctx, mq.Message{Body: body}); err != nil {
				logger.S().Warnw("controller: apply SGLang Prometheus autoscaling sample failed",
					"service_id", evt.ServiceID, "role", role.Name, "err", err)
			}
		}
	}
}

func filterSGLangAutoscalingRoles(roles []serveRole, prefillEnabled bool) []serveRole {
	if prefillEnabled {
		return roles
	}
	filtered := make([]serveRole, 0, len(roles))
	for _, role := range roles {
		if role.Name != serveRolePrefill {
			filtered = append(filtered, role)
		}
	}
	return filtered
}

func (p *sglangPrometheusMetrics) queueDepth(ctx context.Context, clientset kubernetes.Interface, namespace string, evt changeEvent, role serveRole) (int, error) {
	if p == nil {
		return 0, fmt.Errorf("prometheus metrics source is not configured")
	}
	if namespace == "" {
		namespace = p.namespace
	}
	if namespace == "" {
		return 0, fmt.Errorf("inference namespace is empty")
	}
	if role.PodGroupSize < 1 || role.Replicas < 1 {
		return 0, fmt.Errorf("invalid SGLang %s role topology", role.Name)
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
	setName := sglangStatefulSetName(evt, role.Name)
	leaders := make([]string, 0, role.Replicas)
	for i := range pods.Items {
		pod := &pods.Items[i]
		if pod.DeletionTimestamp != nil || !podReady(pod) {
			continue
		}
		ordinal, parseErr := strconv.Atoi(strings.TrimPrefix(pod.Name, setName+"-"))
		if parseErr != nil || ordinal < 0 || ordinal%int(role.PodGroupSize) != 0 {
			continue
		}
		leaders = append(leaders, pod.Name)
	}
	if len(leaders) != int(role.Replicas) {
		return 0, fmt.Errorf("SGLang %s leader Pods not ready: got %d, want %d", role.Name, len(leaders), role.Replicas)
	}
	podPattern := make([]string, 0, len(leaders))
	for _, name := range leaders {
		podPattern = append(podPattern, regexp.QuoteMeta(name))
	}
	// namespace and pod are Kubernetes target labels added by the
	// ServiceMonitor relabelings below; SGLang itself exports engine/rank
	// labels (model_name, engine_type, tp_rank, pp_rank, moe_ep_rank).
	podMatcher := fmt.Sprintf("namespace=%q,pod=~%q", namespace, strings.Join(podPattern, "|"))
	freshPerPod := func(metric string) string {
		selector := metric + "{" + podMatcher + "}"
		fresh := fmt.Sprintf("%s and (time() - timestamp(%s) < %d)",
			selector, selector, int(sglangMetricFreshness.Seconds()))
		return fmt.Sprintf("max by (pod) (%s)", fresh)
	}
	// Include running requests as well as queued requests. Queue-only
	// scaling misses saturation when all Engine Groups are busy but their
	// waiting queues have not started growing yet.
	perPod := freshPerPod(sglangQueueMetric) + " + " + freshPerPod(sglangRunningMetric)
	sum, found, err := p.queryScalar(ctx, "sum("+perPod+")")
	if err != nil {
		return 0, err
	}
	if !found {
		return 0, fmt.Errorf("SGLang %s queue metric is missing or stale", role.Name)
	}
	count, countFound, err := p.queryScalar(ctx, "count("+perPod+")")
	if err != nil {
		return 0, err
	}
	if !countFound || int(count) != len(leaders) {
		return 0, fmt.Errorf("SGLang %s queue metrics incomplete: got %.0f series, want %d", role.Name, count, len(leaders))
	}
	if math.IsNaN(sum) || math.IsInf(sum, 0) || sum < 0 {
		return 0, fmt.Errorf("SGLang %s queue metric is invalid: %v", role.Name, sum)
	}
	return int(math.Ceil(sum)), nil
}

func (p *sglangPrometheusMetrics) queryScalar(ctx context.Context, query string) (float64, bool, error) {
	form := url.Values{"query": []string{query}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseURL+"/api/v1/query", strings.NewReader(form.Encode()))
	if err != nil {
		return 0, false, fmt.Errorf("build Prometheus query: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := p.client.Do(req)
	if err != nil {
		return 0, false, fmt.Errorf("call Prometheus: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return 0, false, fmt.Errorf("read Prometheus response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return 0, false, fmt.Errorf("prometheus returned %s", resp.Status)
	}
	var payload struct {
		Status string
		Error  string
		Data   struct {
			Result []struct {
				Value []json.RawMessage
			}
		}
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return 0, false, fmt.Errorf("decode Prometheus response: %w", err)
	}
	if payload.Status != "success" {
		return 0, false, fmt.Errorf("prometheus query failed: %s", payload.Error)
	}
	if len(payload.Data.Result) == 0 || len(payload.Data.Result[0].Value) != 2 {
		return 0, false, nil
	}
	var raw string
	if err := json.Unmarshal(payload.Data.Result[0].Value[1], &raw); err != nil {
		return 0, false, fmt.Errorf("decode Prometheus scalar: %w", err)
	}
	value, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
		return 0, false, fmt.Errorf("invalid Prometheus scalar %q", raw)
	}
	return value, true, nil
}
