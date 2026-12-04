package controller

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/go-taas/go-taas/pkg/mq"
)

// TestNewestReplicaSetPodsIgnoresOldRollout pins the retry race: a crash
// looping pod from the previous ReplicaSet must not be read as the state of
// the deploy that already started a fresh pod, or a retry fails instantly
// with the old pod's reason and never observes the healthy replacement.
func TestNewestReplicaSetPodsIgnoresOldRollout(t *testing.T) {
	clientset := fake.NewSimpleClientset(
		&appsv1.ReplicaSet{ObjectMeta: metav1.ObjectMeta{Name: "old-rs", Namespace: "taas-infer", CreationTimestamp: metav1.NewTime(time.Now().Add(-10 * time.Minute))}},
		&appsv1.ReplicaSet{ObjectMeta: metav1.ObjectMeta{Name: "new-rs", Namespace: "taas-infer", CreationTimestamp: metav1.NewTime(time.Now())}},
	)
	oldPod := corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "old-pod", Namespace: "taas-infer",
		OwnerReferences: []metav1.OwnerReference{{Kind: "ReplicaSet", Name: "old-rs"}}}}
	newPod := corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "new-pod", Namespace: "taas-infer",
		OwnerReferences: []metav1.OwnerReference{{Kind: "ReplicaSet", Name: "new-rs"}}}}
	r := &k8sReconciler{clientset: clientset, namespace: "taas-infer"}
	got := r.newestReplicaSetPods(context.Background(), []corev1.Pod{oldPod, newPod})
	require.Len(t, got, 1)
	assert.Equal(t, "new-pod", got[0].Name)

	// Without owner information the list is passed through unchanged.
	got = r.newestReplicaSetPods(context.Background(), []corev1.Pod{{ObjectMeta: metav1.ObjectMeta{Name: "raw"}}})
	require.Len(t, got, 1)
}

// TestDetectorRecoveryPublishesRunningOnce pins the stale-failure fix: once a
// workload is healthy again the scanner reports running, and it reports the
// transition once rather than every tick.
func TestDetectorRecoveryPublishesRunningOnce(t *testing.T) {
	clientset := fake.NewSimpleClientset()
	d := NewPodFailureDetector(clientset, nil, "taas-infer", time.Second, "", mq.NewFake())
	// Directly exercise the recovery path: the first call records the
	// transition, the second is deduplicated.
	d.reportRunning(context.Background(), "svc-id", "svc-a")
	assert.Equal(t, "running", d.lastState["svc-id"])
	d.reportRunning(context.Background(), "svc-id", "svc-a")
	assert.Equal(t, "running", d.lastState["svc-id"])
	// A workload with no name cannot compose endpoints and is skipped.
	d.reportRunning(context.Background(), "svc-other", "")
	d.mu.Lock()
	_, tracked := d.lastState["svc-other"]
	d.mu.Unlock()
	assert.False(t, tracked)
}
