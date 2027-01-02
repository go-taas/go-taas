package controller

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestSGLangEngineGroupLoadUsesOnlySelectedRankZeroPod(t *testing.T) {
	var queries []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		query := r.Form.Get("query")
		queries = append(queries, query)
		value := "0"
		if strings.HasPrefix(query, "count(") {
			value = "1"
		}
		_, _ = fmt.Fprintf(w, "{\"status\":\"success\",\"data\":{\"resultType\":\"vector\",\"result\":[{\"metric\":{},\"value\":[1700000000,\"%s\"]}]}}", value)
	}))
	defer server.Close()

	evt := changeEvent{Name: "demo", ServiceID: "service-1"}
	role := serveRole{Name: serveRoleDecode, Replicas: 2, PodGroupSize: 2}
	leader := sglangStatefulSetName(evt, role.Name) + "-2"
	client := fake.NewSimpleClientset(&corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: leader, Namespace: "taas-infer", Labels: map[string]string{
			labelServiceID:          "service-1",
			"go-taas.com/component": sglangEngineComponent,
			"go-taas.com/role":      serveRoleDecode,
		}},
		Status: corev1.PodStatus{Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}},
	})
	source := newSGLangPrometheusMetrics(server.URL, "taas-infer", time.Second)
	load, err := source.engineGroupLoad(context.Background(), client, "taas-infer", evt, role, 1)
	if err != nil {
		t.Fatalf("engineGroupLoad() error = %v", err)
	}
	if load != 0 {
		t.Fatalf("engineGroupLoad() = %d, want 0", load)
	}
	if len(queries) != 2 {
		t.Fatalf("got %d Prometheus queries, want 2", len(queries))
	}
	for _, query := range queries {
		for _, want := range []string{sglangQueueMetric, sglangRunningMetric, leader, `namespace="taas-infer"`, "timestamp("} {
			if !strings.Contains(query, want) {
				t.Errorf("query %q does not contain %q", query, want)
			}
		}
	}
}

func TestSGLangEngineGroupLoadFailsClosedWhenLeaderOrMetricsMissing(t *testing.T) {
	evt := changeEvent{Name: "demo", ServiceID: "service-1"}
	role := serveRole{Name: serveRoleDecode, Replicas: 1, PodGroupSize: 1}
	source := newSGLangPrometheusMetrics("http://127.0.0.1:1", "taas-infer", time.Second)
	if _, err := source.engineGroupLoad(context.Background(), fake.NewSimpleClientset(), "taas-infer", evt, role, 0); err == nil || !strings.Contains(err.Error(), "is not ready") {
		t.Fatalf("engineGroupLoad() error = %v, want leader-not-ready error", err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("{\"status\":\"success\",\"data\":{\"resultType\":\"vector\",\"result\":[]}}"))
	}))
	defer server.Close()
	leader := sglangStatefulSetName(evt, role.Name) + "-0"
	client := fake.NewSimpleClientset(&corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: leader, Namespace: "taas-infer", Labels: map[string]string{
			labelServiceID:          "service-1",
			"go-taas.com/component": sglangEngineComponent,
			"go-taas.com/role":      serveRoleDecode,
		}},
		Status: corev1.PodStatus{Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}},
	})
	source = newSGLangPrometheusMetrics(server.URL, "taas-infer", time.Second)
	if _, err := source.engineGroupLoad(context.Background(), client, "taas-infer", evt, role, 0); err == nil || !strings.Contains(err.Error(), "missing or stale") {
		t.Fatalf("engineGroupLoad() error = %v, want missing-metrics error", err)
	}
}

func TestRouterMetricsContainWorkerIP(t *testing.T) {
	metrics := "# HELP sgl_router_worker_health Worker health\n" +
		"sgl_router_worker_health{worker_url=\"http://10.0.0.8:8000\",model_id=\"demo\"} 1\n"
	if !routerMetricsContainWorkerIP(metrics, "10.0.0.8") {
		t.Fatal("expected worker IP to be found in Router registry metrics")
	}
	if routerMetricsContainWorkerIP(metrics, "10.0.0.9") {
		t.Fatal("unexpected worker IP match")
	}
	if !routerMetricsContainWorkerIP(metrics, "") {
		t.Fatal("empty worker IP must fail closed")
	}
}

func TestSGLangDrainSkipsMetricsWhenEngineMetricsAreDisabled(t *testing.T) {
	evt := changeEvent{Name: "demo", ServiceID: "service-1"}
	serviceName := sglangLeaderServiceName(evt, serveRoleDecode, 0)
	discovery := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: serviceName, Namespace: "taas-infer",
		Labels: map[string]string{labelServiceID: evt.ServiceID}},
		Spec: corev1.ServiceSpec{Selector: map[string]string{labelServiceID: evt.ServiceID}}}
	r := &k8sReconciler{clientset: fake.NewSimpleClientset(discovery), namespace: "taas-infer",
		sglangMetrics: newSGLangPrometheusMetrics("http://prometheus:9090", "taas-infer", time.Second)}
	if err := r.drainSGLangDiscoveryService(context.Background(), evt,
		serveRole{Name: serveRoleDecode, Replicas: 1, PodGroupSize: 1}, serviceName); err != nil {
		t.Fatalf("drainSGLangDiscoveryService() error = %v", err)
	}
	if _, err := r.clientset.CoreV1().Services("taas-infer").Get(context.Background(), serviceName, metav1.GetOptions{}); err == nil {
		t.Fatal("discovery Service should be deleted without waiting for unavailable engine metrics")
	}
}

func TestSGLangDrainMissingLeaderFallsBackAfterDiscoveryRemoval(t *testing.T) {
	evt := changeEvent{Name: "demo", ServiceID: "service-1", Autoscaling: &autoscalingPolicy{Enabled: true}}
	serviceName := sglangLeaderServiceName(evt, serveRoleDecode, 0)
	discovery := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: serviceName, Namespace: "taas-infer",
		Labels: map[string]string{labelServiceID: evt.ServiceID}},
		Spec: corev1.ServiceSpec{Selector: map[string]string{labelServiceID: evt.ServiceID}}}
	r := &k8sReconciler{clientset: fake.NewSimpleClientset(discovery), namespace: "taas-infer",
		sglangMetrics: newSGLangPrometheusMetrics("http://prometheus:9090", "taas-infer", time.Second)}
	if err := r.drainSGLangDiscoveryService(context.Background(), evt,
		serveRole{Name: serveRoleDecode, Replicas: 1, PodGroupSize: 1}, serviceName); err != nil {
		t.Fatalf("drainSGLangDiscoveryService() error = %v", err)
	}
	if _, err := r.clientset.CoreV1().Services("taas-infer").Get(context.Background(), serviceName, metav1.GetOptions{}); err == nil {
		t.Fatal("missing leader must not wedge scale-down; discovery Service should be removed")
	}
}

func TestSGLangDrainGroupIndex(t *testing.T) {
	evt := changeEvent{Name: "demo"}
	for _, tc := range []struct {
		service string
		want    int32
	}{
		{service: sglangLeaderServiceName(evt, serveRoleDecode, 0), want: 0},
		{service: sglangLeaderServiceName(evt, serveRoleDecode, 7), want: 7},
	} {
		got, err := sglangDrainGroupIndex(evt, serveRoleDecode, tc.service)
		if err != nil {
			t.Fatalf("sglangDrainGroupIndex(%q) error = %v", tc.service, err)
		}
		if got != tc.want {
			t.Errorf("sglangDrainGroupIndex(%q) = %d, want %d", tc.service, got, tc.want)
		}
	}
	if _, err := sglangDrainGroupIndex(evt, serveRoleDecode, "not-a-discovery-service"); err == nil {
		t.Fatal("sglangDrainGroupIndex() error = nil, want invalid-name error")
	}
}

func TestRouterMetricsWorkerRegisteredRequiresMetricFamily(t *testing.T) {
	registered, available := routerMetricsWorkerRegistered("# HELP unrelated_metric example\nunrelated_metric 1\n", "10.0.0.8")
	if registered || available {
		t.Fatalf("got registered=%v available=%v, want false,false", registered, available)
	}

	metrics := "# TYPE sgl_router_worker_health gauge\n" +
		"sgl_router_worker_health{worker_url=\"http://10.0.0.80:8000\"} 1\n"
	registered, available = routerMetricsWorkerRegistered(metrics, "10.0.0.8")
	if registered || !available {
		t.Fatalf("substring collision: got registered=%v available=%v, want false,true", registered, available)
	}
}
