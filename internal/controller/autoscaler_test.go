package controller

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/go-taas/go-taas/pkg/mq"
)

func TestConcurrencyAsInt32ClampsToRepresentableRange(t *testing.T) {
	const maxInt32 = int32(1<<31 - 1)
	if got := concurrencyAsInt32(-1); got != 0 {
		t.Fatalf("negative concurrency = %d, want 0", got)
	}
	if got := concurrencyAsInt32(int(maxInt32)); got != maxInt32 {
		t.Fatalf("max int32 concurrency = %d, want %d", got, maxInt32)
	}
	if got := concurrencyAsInt32(int(^uint(0) >> 1)); got != maxInt32 {
		t.Fatalf("maximum int concurrency = %d, want clamped %d", got, maxInt32)
	}
}

func TestAutoscalingDesiredReplicas(t *testing.T) {
	policy := &autoscalingPolicy{Enabled: true, MinReplicas: 1, MaxReplicas: 8, TargetConcurrency: 10}
	cases := []struct {
		name     string
		inFlight int
		want     int
	}{
		{name: "idle respects minimum", inFlight: 0, want: 1},
		{name: "one replica", inFlight: 1, want: 1},
		{name: "exact target", inFlight: 10, want: 1},
		{name: "rounds up", inFlight: 11, want: 2},
		{name: "caps maximum", inFlight: 1000, want: 8},
		{name: "negative treated as zero", inFlight: -1, want: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := autoscalingDesiredReplicas(tc.inFlight, policy); got != tc.want {
				t.Fatalf("autoscalingDesiredReplicas(%d) = %d, want %d", tc.inFlight, got, tc.want)
			}
		})
	}
}

func TestAutoscalingDesiredReplicasScaleToZero(t *testing.T) {
	policy := &autoscalingPolicy{Enabled: true, MinReplicas: 0, MaxReplicas: 4, TargetConcurrency: 8, ScaleToZero: true}
	if got := autoscalingDesiredReplicas(0, policy); got != 0 {
		t.Fatalf("idle scale-to-zero = %d, want 0", got)
	}
	if got := autoscalingDesiredReplicas(1, policy); got != 1 {
		t.Fatalf("non-idle scale-to-zero = %d, want 1", got)
	}
}

func TestAutoscalingTargetReplicasUsesSGLangDecodeGroups(t *testing.T) {
	policy := &autoscalingPolicy{Enabled: true, MinReplicas: 0, MaxReplicas: 8, TargetConcurrency: 10, ScaleToZero: true}
	evt := sglangPDEvent()
	evt.PrefillReplicas = 2
	evt.DecodeReplicas = 3
	current, desired := autoscalingTargetReplicas(evt, 31, policy)
	if current != 3 || desired != 4 {
		t.Fatalf("SGLang target = (%d,%d), want (3,4)", current, desired)
	}
	current, desired = autoscalingTargetReplicas(evt, 0, policy)
	if current != 3 || desired != 1 {
		t.Fatalf("SGLang idle target = (%d,%d), want (3,1); decode must retain one group until coordinated scale-to-zero exists", current, desired)
	}
	if evt.PrefillReplicas != 2 {
		t.Fatalf("autoscaling target mutated Prefill replicas: %d", evt.PrefillReplicas)
	}
}

func TestAutoscalingTargetReplicasKeepsVLLMServiceReplicas(t *testing.T) {
	policy := &autoscalingPolicy{Enabled: true, MinReplicas: 1, MaxReplicas: 8, TargetConcurrency: 10}
	evt := testChangeEvent("upsert", "vllm-demo")
	evt.Image.Engine = "vllm"
	evt.Replicas = 2
	current, desired := autoscalingTargetReplicas(evt, 21, policy)
	if current != 2 || desired != 3 {
		t.Fatalf("vLLM target = (%d,%d), want (2,3)", current, desired)
	}
}

func TestAutoscalingReplicaState(t *testing.T) {
	for _, tc := range []struct {
		current, desired int
		want             string
	}{
		{0, 0, "scaled-to-zero"},
		{1, 3, "scaling-up"},
		{3, 1, "scaling-down"},
		{2, 2, "steady"},
	} {
		if got := autoscalingReplicaState(tc.current, tc.desired); got != tc.want {
			t.Errorf("autoscalingReplicaState(%d,%d) = %q, want %q", tc.current, tc.desired, got, tc.want)
		}
	}
}

func TestDesiredEnginePodCountForTopologies(t *testing.T) {
	cases := []struct {
		name  string
		event changeEvent
		want  int
	}{
		{
			name:  "single node replicas map one to one",
			event: changeEvent{Replicas: 3, Topology: "single", TensorParallelSize: 4, PipelineParallelSize: 1, GPUPerPod: 4},
			want:  3,
		},
		{
			name:  "multinode replicas include every rank pod",
			event: changeEvent{Replicas: 2, Topology: "multinode", TensorParallelSize: 8, PipelineParallelSize: 2, GPUPerPod: 2},
			want:  16,
		},
		{
			name:  "distributed replicas include every rank pod",
			event: changeEvent{Replicas: 2, Topology: "distributed", TensorParallelSize: 8, PipelineParallelSize: 2, GPUPerPod: 2},
			want:  16,
		},
		{
			name:  "multinode defaults gpu per pod to one",
			event: changeEvent{Replicas: 2, Topology: "multinode", TensorParallelSize: 4, PipelineParallelSize: 1},
			want:  8,
		},
		{
			name:  "invalid group shape falls back to one pod per replica",
			event: changeEvent{Replicas: 2, Topology: "multinode", TensorParallelSize: 3, PipelineParallelSize: 1, GPUPerPod: 2},
			want:  2,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := desiredEnginePodCount(tc.event); got != tc.want {
				t.Fatalf("desiredEnginePodCount() = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestDesiredEnginePodCountForSGLangPDUsesBothRoles(t *testing.T) {
	evt := sglangPDEvent()
	if got, want := desiredEnginePodCount(evt), 22; got != want {
		t.Fatalf("desiredEnginePodCount(SGLang PD) = %d, want %d", got, want)
	}
}

func TestAutoscalerPendingTargetCommitsOnlyAfterReconcile(t *testing.T) {
	a := newRuntimeAutoscaler(nil)
	evt := testChangeEvent("upsert", "autoscale-demo")
	evt.ServiceID = "service-1"
	evt.Replicas = 2
	evt.Autoscaling = &autoscalingPolicy{Enabled: true, MinReplicas: 1, MaxReplicas: 8, TargetConcurrency: 10}
	a.remember(evt)

	a.mu.Lock()
	a.pending[evt.ServiceID] = 4
	a.mu.Unlock()
	if got := a.events[evt.ServiceID].Replicas; got != 2 {
		t.Fatalf("committed replicas changed before reconcile: got %d, want 2", got)
	}
	if _, ok := a.pending[evt.ServiceID]; !ok {
		t.Fatal("pending target was lost before reconcile")
	}

	evt.Replicas = 4
	before := time.Now().UTC()
	a.remember(evt)
	if got := a.events[evt.ServiceID].Replicas; got != 4 {
		t.Fatalf("committed replicas = %d, want 4 after reconcile", got)
	}
	if _, ok := a.pending[evt.ServiceID]; ok {
		t.Fatal("pending target must clear after successful reconcile")
	}
	if a.lastScale[evt.ServiceID].Before(before) {
		t.Fatal("successful reconcile should record scaling time")
	}
}

func TestAutoscalerRouteHeartbeatPreservesLiveTarget(t *testing.T) {
	a := newRuntimeAutoscaler(nil)
	evt := testChangeEvent("upsert", "autoscale-heartbeat")
	evt.ServiceID = "service-heartbeat"
	evt.Replicas = 4
	evt.Autoscaling = &autoscalingPolicy{Enabled: true, MinReplicas: 1, MaxReplicas: 8}
	a.remember(evt)

	heartbeat := evt
	heartbeat.EventType = eventTypeReconcileRoute
	heartbeat.Replicas = 2
	got := a.preserveDesiredTargets(heartbeat)
	if got.Replicas != 4 {
		t.Fatalf("route heartbeat target = %d, want live autoscaler target 4", got.Replicas)
	}
}

func TestAutoscalerResyncPreservesCommittedAndPendingTargets(t *testing.T) {
	a := newRuntimeAutoscaler(nil)
	evt := testChangeEvent("upsert", "autoscale-resync")
	evt.ServiceID = "service-resync"
	evt.Replicas = 2
	evt.Autoscaling = &autoscalingPolicy{Enabled: true, MinReplicas: 1, MaxReplicas: 8, TargetConcurrency: 10}
	a.remember(evt)

	committed := evt
	committed.Replicas = 4
	a.remember(committed)
	resync := evt
	resync.EventType = eventTypeAutoscalingResync
	a.resync(resync)
	if got := a.events[evt.ServiceID].Replicas; got != 4 {
		t.Fatalf("resync reset committed target to %d, want 4", got)
	}

	a.mu.Lock()
	a.pending[evt.ServiceID] = 5
	a.mu.Unlock()
	a.resync(resync)
	if got := a.events[evt.ServiceID].Replicas; got != 5 {
		t.Fatalf("resync lost pending target: got %d, want 5", got)
	}
	if got := a.pending[evt.ServiceID]; got != 5 {
		t.Fatalf("resync cleared pending target: got %d, want 5", got)
	}
}

func TestAutoscalerRejectedTargetCanBeRetried(t *testing.T) {
	a := newRuntimeAutoscaler(nil)
	evt := testChangeEvent("upsert", "autoscale-demo")
	evt.ServiceID = "service-1"
	evt.Replicas = 4
	a.mu.Lock()
	a.pending[evt.ServiceID] = 4
	a.mu.Unlock()

	a.reject(evt)
	if _, ok := a.pending[evt.ServiceID]; ok {
		t.Fatal("failed desired-state event must release its matching pending target")
	}

	a.mu.Lock()
	a.pending[evt.ServiceID] = 5
	a.mu.Unlock()
	a.reject(evt)
	if got := a.pending[evt.ServiceID]; got != 5 {
		t.Fatalf("stale failure cleared newer pending target: got %d, want 5", got)
	}
}

func TestRuntimeAutoscalerRememberAndForgetTransitions(t *testing.T) {
	a := newRuntimeAutoscaler(nil)
	evt := testChangeEvent("upsert", "autoscale-demo")
	evt.ServiceID = "service-1"
	evt.Replicas = 2
	evt.Autoscaling = &autoscalingPolicy{Enabled: true, MinReplicas: 1, MaxReplicas: 8, TargetConcurrency: 10}

	a.remember(evt)
	if got, ok := a.events[evt.ServiceID]; !ok || got.Replicas != 2 {
		t.Fatalf("remember did not add enabled service: event=%+v present=%v", got, ok)
	}

	a.inFlight[evt.ServiceID] = map[string]int{serveRoleWorker: 7}
	a.lastScale[evt.ServiceID] = time.Now().UTC()
	a.pending[evt.ServiceID] = 3

	disabled := evt
	disabled.Autoscaling = &autoscalingPolicy{Enabled: false}
	a.remember(disabled)
	if _, ok := a.events[evt.ServiceID]; ok {
		t.Fatal("disabled service must be removed from autoscaler working set")
	}
	if _, ok := a.inFlight[evt.ServiceID]; ok {
		t.Fatal("disabled service must clear cached concurrency")
	}
	if _, ok := a.lastScale[evt.ServiceID]; ok {
		t.Fatal("disabled service must clear last scaling timestamp")
	}
	if _, ok := a.pending[evt.ServiceID]; ok {
		t.Fatal("disabled service must clear pending target")
	}

	a.remember(evt)
	a.inFlight[evt.ServiceID] = map[string]int{serveRoleWorker: 4}
	a.pending[evt.ServiceID] = 5
	a.forget(evt.ServiceID)
	if _, ok := a.events[evt.ServiceID]; ok {
		t.Fatal("forget must remove service event")
	}
	if _, ok := a.inFlight[evt.ServiceID]; ok {
		t.Fatal("forget must clear cached concurrency")
	}
	if _, ok := a.pending[evt.ServiceID]; ok {
		t.Fatal("forget must clear pending target")
	}
}

func TestRuntimeAutoscalerPublishesDesiredStateAndDeduplicatesPendingTarget(t *testing.T) {
	client := mq.NewFake()
	r := &k8sReconciler{statusPublisher: client}
	a := newRuntimeAutoscaler(r)
	r.autoscaler = a

	evt := testChangeEvent("upsert", "autoscale-demo")
	evt.ServiceID = "service-1"
	evt.Replicas = 2
	evt.Autoscaling = &autoscalingPolicy{Enabled: true, MinReplicas: 1, MaxReplicas: 8, TargetConcurrency: 10}
	a.remember(evt)

	var published []changeEvent
	requireErr := client.Subscribe(context.Background(), mq.DefaultSubjects().InferServiceChanges, func(msg mq.Message) error {
		var got changeEvent
		if err := json.Unmarshal(msg.Body, &got); err != nil {
			return err
		}
		published = append(published, got)
		return nil
	})
	if requireErr != nil {
		t.Fatalf("subscribe to desired-state events: %v", requireErr)
	}

	report, err := json.Marshal(concurrencyReport{ServiceID: evt.ServiceID, InFlight: 21})
	if err != nil {
		t.Fatalf("marshal concurrency report: %v", err)
	}
	if err := a.applyConcurrency(context.Background(), mq.Message{Body: report}); err != nil {
		t.Fatalf("apply concurrency report: %v", err)
	}
	if len(published) != 1 {
		t.Fatalf("published desired-state events = %d, want 1", len(published))
	}
	if published[0].EventType != "upsert" || published[0].Replicas != 3 {
		t.Fatalf("published desired state = type %q replicas %d, want upsert/3", published[0].EventType, published[0].Replicas)
	}
	if got := a.pending[evt.ServiceID]; got != 3 {
		t.Fatalf("pending target = %d, want 3", got)
	}

	if err := a.applyConcurrency(context.Background(), mq.Message{Body: report}); err != nil {
		t.Fatalf("apply duplicate concurrency report: %v", err)
	}
	if len(published) != 1 {
		t.Fatalf("duplicate target published again: got %d events, want 1", len(published))
	}
}

func TestRuntimeAutoscalerPreservesPendingPrefillWhenDecodeScalesInSameCycle(t *testing.T) {
	client := mq.NewFake()
	r := &k8sReconciler{statusPublisher: client}
	a := newRuntimeAutoscaler(r)

	evt := sglangPDEvent()
	evt.ServiceID = "sglang-pd-independent"
	evt.PrefillReplicas = 2
	evt.DecodeReplicas = 3
	evt.Autoscaling = &autoscalingPolicy{
		Enabled: true, MinReplicas: 1, MaxReplicas: 8, TargetConcurrency: 10,
		PrefillEnabled: true,
	}
	a.remember(evt)

	var published []changeEvent
	if err := client.Subscribe(context.Background(), mq.DefaultSubjects().InferServiceChanges, func(msg mq.Message) error {
		var got changeEvent
		if err := json.Unmarshal(msg.Body, &got); err != nil {
			return err
		}
		published = append(published, got)
		return nil
	}); err != nil {
		t.Fatalf("subscribe to desired-state events: %v", err)
	}

	for _, report := range []concurrencyReport{
		{ServiceID: evt.ServiceID, InFlight: 21, Role: serveRolePrefill},
		{ServiceID: evt.ServiceID, InFlight: 31, Role: serveRoleDecode},
	} {
		body, err := json.Marshal(report)
		if err != nil {
			t.Fatalf("marshal role report: %v", err)
		}
		if err := a.applyConcurrency(context.Background(), mq.Message{Body: body}); err != nil {
			t.Fatalf("apply %s report: %v", report.Role, err)
		}
	}

	if len(published) != 2 {
		t.Fatalf("published desired-state events = %d, want 2", len(published))
	}
	last := published[1]
	if last.PrefillReplicas != 3 || last.DecodeReplicas != 4 {
		t.Fatalf("second desired state lost pending role target: prefill=%d decode=%d, want 3/4",
			last.PrefillReplicas, last.DecodeReplicas)
	}
}

func TestRuntimeAutoscalerPublishesSGLangPrefillTargetWithoutMutatingOtherReplicaFields(t *testing.T) {
	client := mq.NewFake()
	r := &k8sReconciler{statusPublisher: client}
	a := newRuntimeAutoscaler(r)

	evt := sglangPDEvent()
	evt.ServiceID = "sglang-pd-prefill"
	evt.PrefillReplicas = 2
	evt.DecodeReplicas = 3
	evt.Replicas = 7
	evt.Autoscaling = &autoscalingPolicy{
		Enabled: true, MinReplicas: 1, MaxReplicas: 8, TargetConcurrency: 10,
		PrefillEnabled: true,
	}
	a.remember(evt)

	var published []changeEvent
	if err := client.Subscribe(context.Background(), mq.DefaultSubjects().InferServiceChanges, func(msg mq.Message) error {
		var got changeEvent
		if err := json.Unmarshal(msg.Body, &got); err != nil {
			return err
		}
		published = append(published, got)
		return nil
	}); err != nil {
		t.Fatalf("subscribe to desired-state events: %v", err)
	}

	body, err := json.Marshal(concurrencyReport{
		ServiceID: evt.ServiceID, InFlight: 21, Role: serveRolePrefill,
	})
	if err != nil {
		t.Fatalf("marshal Prefill concurrency report: %v", err)
	}
	if err := a.applyConcurrency(context.Background(), mq.Message{Body: body}); err != nil {
		t.Fatalf("apply SGLang Prefill concurrency report: %v", err)
	}
	if len(published) != 1 {
		t.Fatalf("published desired-state events = %d, want 1", len(published))
	}
	got := published[0]
	if got.EventType != "upsert" || got.PrefillReplicas != 3 {
		t.Fatalf("published SGLang desired state = type %q prefill=%d, want upsert/prefill=3", got.EventType, got.PrefillReplicas)
	}
	if got.DecodeReplicas != 3 {
		t.Fatalf("Prefill autoscaling changed Decode replicas to %d, want 3", got.DecodeReplicas)
	}
	if got.Replicas != 7 {
		t.Fatalf("Prefill autoscaling changed generic Replicas to %d, want 7", got.Replicas)
	}
	if pending := a.pendingPrefill[evt.ServiceID]; pending != 3 {
		t.Fatalf("pending Prefill target = %d, want 3", pending)
	}

	// The regular reconcile acknowledgement commits the Prefill target.
	a.remember(got)
	if committed := a.events[evt.ServiceID].PrefillReplicas; committed != 3 {
		t.Fatalf("committed Prefill replicas = %d, want 3", committed)
	}
	if _, ok := a.pendingPrefill[evt.ServiceID]; ok {
		t.Fatal("successful SGLang Prefill reconcile must clear pending target")
	}
}

func TestRuntimeAutoscalerPublishesSGLangDecodeTargetWithoutMutatingOtherReplicaFields(t *testing.T) {
	client := mq.NewFake()
	r := &k8sReconciler{statusPublisher: client}
	a := newRuntimeAutoscaler(r)

	evt := sglangPDEvent()
	evt.ServiceID = "sglang-pd-1"
	evt.PrefillReplicas = 2
	evt.DecodeReplicas = 3
	evt.Replicas = 7 // Generic field is not the PD autoscaling target.
	evt.Autoscaling = &autoscalingPolicy{
		Enabled: true, MinReplicas: 1, MaxReplicas: 8, TargetConcurrency: 10,
	}
	a.remember(evt)

	var published []changeEvent
	if err := client.Subscribe(context.Background(), mq.DefaultSubjects().InferServiceChanges, func(msg mq.Message) error {
		var got changeEvent
		if err := json.Unmarshal(msg.Body, &got); err != nil {
			return err
		}
		published = append(published, got)
		return nil
	}); err != nil {
		t.Fatalf("subscribe to desired-state events: %v", err)
	}

	body, err := json.Marshal(concurrencyReport{ServiceID: evt.ServiceID, InFlight: 31})
	if err != nil {
		t.Fatalf("marshal concurrency report: %v", err)
	}
	if err := a.applyConcurrency(context.Background(), mq.Message{Body: body}); err != nil {
		t.Fatalf("apply SGLang concurrency report: %v", err)
	}
	if len(published) != 1 {
		t.Fatalf("published desired-state events = %d, want 1", len(published))
	}
	got := published[0]
	if got.EventType != "upsert" || got.DecodeReplicas != 4 {
		t.Fatalf("published SGLang desired state = type %q decode=%d, want upsert/decode=4", got.EventType, got.DecodeReplicas)
	}
	if got.PrefillReplicas != 2 {
		t.Fatalf("autoscaling changed Prefill replicas to %d, want 2", got.PrefillReplicas)
	}
	if got.Replicas != 7 {
		t.Fatalf("autoscaling changed generic Replicas to %d, want unchanged value 7", got.Replicas)
	}
	if pending := a.pending[evt.ServiceID]; pending != 4 {
		t.Fatalf("pending Decode target = %d, want 4", pending)
	}

	// The normal reconcile acknowledgement commits the new Decode target
	// and retires the pending marker, just as it does for vLLM replicas.
	a.remember(got)
	if committed := a.events[evt.ServiceID].DecodeReplicas; committed != 4 {
		t.Fatalf("committed Decode replicas = %d, want 4", committed)
	}
	if _, ok := a.pending[evt.ServiceID]; ok {
		t.Fatal("successful SGLang reconcile must clear pending Decode target")
	}
}

func TestRuntimeAutoscalerPublishFailureDoesNotReservePendingTarget(t *testing.T) {
	closedClient := mq.NewFake()
	_ = closedClient.Close()
	r := &k8sReconciler{statusPublisher: closedClient}
	a := newRuntimeAutoscaler(r)

	evt := testChangeEvent("upsert", "autoscale-demo")
	evt.ServiceID = "service-1"
	evt.Replicas = 1
	evt.Autoscaling = &autoscalingPolicy{Enabled: true, MinReplicas: 1, MaxReplicas: 8, TargetConcurrency: 10}
	a.remember(evt)

	body, err := json.Marshal(concurrencyReport{ServiceID: evt.ServiceID, InFlight: 21})
	if err != nil {
		t.Fatalf("marshal concurrency report: %v", err)
	}
	if err := a.applyConcurrency(context.Background(), mq.Message{Body: body}); err == nil {
		t.Fatal("expected publish failure from closed fake client")
	}
	if _, ok := a.pending[evt.ServiceID]; ok {
		t.Fatal("failed publish must not reserve pending target")
	}
}

func TestAutoscalerTracksSGLangRoleCooldownsIndependently(t *testing.T) {
	a := newRuntimeAutoscaler(nil)
	evt := sglangPDEvent()
	evt.ServiceID = "sglang-cooldown"
	evt.PrefillReplicas = 2
	evt.DecodeReplicas = 3
	evt.Autoscaling = &autoscalingPolicy{Enabled: true}
	a.remember(evt)

	a.mu.Lock()
	now := time.Now().UTC()
	a.pendingPrefill[evt.ServiceID] = 3
	a.pending[evt.ServiceID] = 4
	a.mu.Unlock()

	evt.PrefillReplicas = 3
	evt.DecodeReplicas = 4
	a.remember(evt)

	prefillAt := a.lastScaleRole[autoscalingRoleKey(evt.ServiceID, serveRolePrefill)]
	decodeAt := a.lastScaleRole[autoscalingRoleKey(evt.ServiceID, serveRoleDecode)]
	if prefillAt.IsZero() || decodeAt.IsZero() {
		t.Fatalf("role cooldown timestamps missing: prefill=%v decode=%v", prefillAt, decodeAt)
	}
	if prefillAt.Before(now) || decodeAt.Before(now) {
		t.Fatalf("role cooldown timestamps not recorded on reconcile: prefill=%v decode=%v", prefillAt, decodeAt)
	}

	a.forget(evt.ServiceID)
	if len(a.lastScaleRole) != 0 {
		t.Fatalf("role cooldown timestamps not cleared on forget: %#v", a.lastScaleRole)
	}
}

func TestRuntimeAutoscalerReplacesPendingTargetWithLatestDemand(t *testing.T) {
	client := mq.NewFake()
	r := &k8sReconciler{statusPublisher: client}
	a := newRuntimeAutoscaler(r)

	evt := testChangeEvent("upsert", "autoscale-latest")
	evt.ServiceID = "service-latest"
	evt.Replicas = 2
	evt.Autoscaling = &autoscalingPolicy{
		Enabled: true, MinReplicas: 1, MaxReplicas: 8, TargetConcurrency: 10,
	}
	a.remember(evt)

	var published []changeEvent
	if err := client.Subscribe(context.Background(), mq.DefaultSubjects().InferServiceChanges, func(msg mq.Message) error {
		var got changeEvent
		if err := json.Unmarshal(msg.Body, &got); err != nil {
			return err
		}
		published = append(published, got)
		return nil
	}); err != nil {
		t.Fatalf("subscribe to desired-state events: %v", err)
	}

	for _, inFlight := range []int{21, 41} {
		body, err := json.Marshal(concurrencyReport{ServiceID: evt.ServiceID, InFlight: inFlight})
		if err != nil {
			t.Fatalf("marshal concurrency report: %v", err)
		}
		if err := a.applyConcurrency(context.Background(), mq.Message{Body: body}); err != nil {
			t.Fatalf("apply concurrency report (%d): %v", inFlight, err)
		}
	}

	if len(published) != 2 {
		t.Fatalf("published desired-state events = %d, want 2", len(published))
	}
	if published[0].Replicas != 3 || published[1].Replicas != 5 {
		t.Fatalf("published targets = %d then %d, want 3 then 5",
			published[0].Replicas, published[1].Replicas)
	}
	if got := a.pending[evt.ServiceID]; got != 5 {
		t.Fatalf("latest pending target = %d, want 5", got)
	}
}

func TestRuntimeAutoscalerScaleDownSupersedesUnreconciledScaleUp(t *testing.T) {
	client := mq.NewFake()
	r := &k8sReconciler{statusPublisher: client}
	a := newRuntimeAutoscaler(r)

	evt := testChangeEvent("upsert", "autoscale-reverse")
	evt.ServiceID = "service-reverse"
	evt.Replicas = 2
	evt.Autoscaling = &autoscalingPolicy{
		Enabled: true, MinReplicas: 1, MaxReplicas: 8, TargetConcurrency: 10,
	}
	a.remember(evt)

	var published []changeEvent
	if err := client.Subscribe(context.Background(), mq.DefaultSubjects().InferServiceChanges, func(msg mq.Message) error {
		var got changeEvent
		if err := json.Unmarshal(msg.Body, &got); err != nil {
			return err
		}
		published = append(published, got)
		return nil
	}); err != nil {
		t.Fatalf("subscribe to desired-state events: %v", err)
	}

	publishReport := func(inFlight int) {
		t.Helper()
		body, err := json.Marshal(concurrencyReport{ServiceID: evt.ServiceID, InFlight: inFlight})
		if err != nil {
			t.Fatalf("marshal concurrency report: %v", err)
		}
		if err := a.applyConcurrency(context.Background(), mq.Message{Body: body}); err != nil {
			t.Fatalf("apply concurrency report (%d): %v", inFlight, err)
		}
	}

	publishReport(41) // Desired target 5; reconciliation is deliberately delayed.
	if got := a.pending[evt.ServiceID]; got != 5 {
		t.Fatalf("pending scale-up target = %d, want 5", got)
	}

	// An older successful reconcile may complete after the newer report was
	// published. It must not prevent a later low-load report from replacing
	// the still-pending scale-up with a scale-down target.
	a.remember(evt)
	publishReport(0)

	if len(published) != 2 {
		t.Fatalf("published desired-state events = %d, want 2", len(published))
	}
	if published[0].Replicas != 5 || published[1].Replicas != 1 {
		t.Fatalf("desired targets = %d then %d, want 5 then 1",
			published[0].Replicas, published[1].Replicas)
	}
	if got := a.pending[evt.ServiceID]; got != 1 {
		t.Fatalf("latest pending target = %d, want 1", got)
	}
}


func TestRuntimeAutoscalerRejectsSGLangPrefillReportWhenOptedOut(t *testing.T) {
	client := mq.NewFake()
	r := &k8sReconciler{statusPublisher: client}
	a := newRuntimeAutoscaler(r)

	evt := sglangPDEvent()
	evt.ServiceID = "sglang-pd-prefill-opt-out"
	evt.PrefillReplicas = 2
	evt.DecodeReplicas = 3
	evt.Autoscaling = &autoscalingPolicy{
		Enabled: true, MinReplicas: 1, MaxReplicas: 8, TargetConcurrency: 10,
		PrefillEnabled: false,
	}
	a.remember(evt)

	published := 0
	if err := client.Subscribe(context.Background(), mq.DefaultSubjects().InferServiceChanges, func(mq.Message) error {
		published++
		return nil
	}); err != nil {
		t.Fatalf("subscribe to desired-state events: %v", err)
	}

	body, err := json.Marshal(concurrencyReport{
		ServiceID: evt.ServiceID, InFlight: 100, Role: serveRolePrefill,
	})
	if err != nil {
		t.Fatalf("marshal Prefill concurrency report: %v", err)
	}
	if err := a.applyConcurrency(context.Background(), mq.Message{Body: body}); err != nil {
		t.Fatalf("apply opted-out Prefill report: %v", err)
	}
	if published != 0 {
		t.Fatalf("published desired-state events = %d, want 0 when Prefill autoscaling is disabled", published)
	}
	if got := a.events[evt.ServiceID].PrefillReplicas; got != 2 {
		t.Fatalf("Prefill replicas changed to %d, want 2", got)
	}
	if _, ok := a.pendingPrefill[evt.ServiceID]; ok {
		t.Fatal("opted-out Prefill report must not reserve a pending target")
	}
	if got := a.inFlight[evt.ServiceID][serveRolePrefill]; got != 0 {
		t.Fatalf("ignored Prefill report changed cached concurrency to %d, want 0", got)
	}
}

func TestRuntimeAutoscalerTracksConcurrencyBySGLangRole(t *testing.T) {
	client := mq.NewFake()
	a := newRuntimeAutoscaler(&k8sReconciler{statusPublisher: client})
	evt := sglangPDEvent()
	evt.ServiceID = "sglang-pd-role-concurrency"
	evt.PrefillReplicas = 1
	evt.DecodeReplicas = 1
	evt.Autoscaling = &autoscalingPolicy{
		Enabled: true, MinReplicas: 1, MaxReplicas: 8, TargetConcurrency: 10,
		PrefillEnabled: true,
	}
	a.remember(evt)

	for role, inFlight := range map[string]int{serveRolePrefill: 3, serveRoleDecode: 7} {
		body, err := json.Marshal(concurrencyReport{ServiceID: evt.ServiceID, InFlight: inFlight, Role: role})
		if err != nil { t.Fatalf("marshal %s report: %v", role, err) }
		if err := a.applyConcurrency(context.Background(), mq.Message{Body: body}); err != nil {
			t.Fatalf("apply %s report: %v", role, err)
		}
	}
	if got := a.inFlight[evt.ServiceID][serveRolePrefill]; got != 3 {
		t.Fatalf("Prefill concurrency = %d, want 3", got)
	}
	if got := a.inFlight[evt.ServiceID][serveRoleDecode]; got != 7 {
		t.Fatalf("Decode concurrency = %d, want 7", got)
	}
}

