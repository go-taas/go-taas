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

func TestSGLangPrometheusQueueDepthIncludesRunningAndQueuedRequests(t *testing.T) {
	var queries []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Fatalf("parse query: %v", err)
		}
		query := r.Form.Get("query")
		queries = append(queries, query)
		value := "10"
		if strings.HasPrefix(query, "count(") {
			value = "1"
		}
		_, _ = fmt.Fprintf(w, "{\"status\":\"success\",\"data\":{\"resultType\":\"vector\",\"result\":[{\"metric\":{},\"value\":[1700000000,\"%s\"]}]}}", value)
	}))
	defer server.Close()

	evt := changeEvent{Name: "demo", ServiceID: "service-1"}
	role := serveRole{Name: serveRoleDecode, Replicas: 1, PodGroupSize: 2}
	podName := sglangStatefulSetName(evt, role.Name) + "-0"
	client := fake.NewSimpleClientset(&corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      podName,
			Namespace: "taas-infer",
			Labels: map[string]string{
				labelServiceID:          "service-1",
				"go-taas.com/component": sglangEngineComponent,
				"go-taas.com/role":      serveRoleDecode,
			},
		},
		Status: corev1.PodStatus{Conditions: []corev1.PodCondition{{
			Type: corev1.PodReady, Status: corev1.ConditionTrue,
		}}},
	})
	source := newSGLangPrometheusMetrics(server.URL, "taas-infer", time.Second)
	load, err := source.queueDepth(context.Background(), client, "taas-infer", evt, role)
	if err != nil {
		t.Fatalf("queueDepth() error = %v", err)
	}
	if load != 10 {
		t.Fatalf("queueDepth() = %d, want 10", load)
	}
	if len(queries) != 2 {
		t.Fatalf("got %d Prometheus queries, want 2", len(queries))
	}
	for _, query := range queries {
		for _, want := range []string{sglangQueueMetric, sglangRunningMetric, podName, "namespace=\"taas-infer\"", "timestamp("} {
			if !strings.Contains(query, want) {
				t.Errorf("query %q does not contain %q", query, want)
			}
		}
	}
}

func TestSGLangPrometheusQueueDepthFailsClosedWhenMetricMissing(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("{\"status\":\"success\",\"data\":{\"resultType\":\"vector\",\"result\":[]}}"))
	}))
	defer server.Close()

	evt := changeEvent{Name: "demo", ServiceID: "service-1"}
	role := serveRole{Name: serveRoleDecode, Replicas: 1, PodGroupSize: 1}
	podName := sglangStatefulSetName(evt, role.Name) + "-0"
	client := fake.NewSimpleClientset(&corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name: podName, Namespace: "taas-infer",
			Labels: map[string]string{
				labelServiceID:          "service-1",
				"go-taas.com/component": sglangEngineComponent,
				"go-taas.com/role":      serveRoleDecode,
			},
		},
		Status: corev1.PodStatus{Conditions: []corev1.PodCondition{{
			Type: corev1.PodReady, Status: corev1.ConditionTrue,
		}}},
	})
	source := newSGLangPrometheusMetrics(server.URL, "taas-infer", time.Second)
	if _, err := source.queueDepth(context.Background(), client, "taas-infer", evt, role); err == nil {
		t.Fatal("queueDepth() error = nil, want missing-metric error")
	}
}

func TestFilterSGLangAutoscalingRolesPrefillOptIn(t *testing.T) {
	roles := []serveRole{{Name: serveRolePrefill}, {Name: serveRoleDecode}}
	got := filterSGLangAutoscalingRoles(roles, false)
	if len(got) != 1 || got[0].Name != serveRoleDecode {
		t.Fatalf("default roles = %#v, want Decode only", got)
	}
	got = filterSGLangAutoscalingRoles(roles, true)
	if len(got) != 2 || got[0].Name != serveRolePrefill || got[1].Name != serveRoleDecode {
		t.Fatalf("opt-in roles = %#v, want Prefill and Decode", got)
	}
}
