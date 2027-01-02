package controller

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/go-taas/go-taas/pkg/logger"
	"github.com/go-taas/go-taas/pkg/mq"
)

const autoscalingStatusInterval = 15 * time.Second

type concurrencyReport struct {
	ServiceID string `json:"service_id"`
	InFlight  int    `json:"in_flight"`
	// Role is optional for backward compatibility. SGLang PD reports may
	// target "prefill" or "decode"; an omitted role keeps the historical
	// decode-only behavior. vLLM continues to use the service-level worker.
	Role string `json:"role,omitempty"`
}

// runtimeAutoscaler is a deliberately small controller-side autoscaler. It
// consumes the gateway's existing concurrency reports, evaluates the policy
// already carried by changeEvent, and republishes a normal desired-state event.
// Workload creation, readiness, ownership and teardown remain in the existing
// reconciler path; this avoids maintaining a second Kubernetes implementation.
type runtimeAutoscaler struct {
	reconciler     *k8sReconciler
	mu             sync.RWMutex
	events         map[string]changeEvent
	inFlight       map[string]map[string]int
	lastScale      map[string]time.Time
	lastScaleRole  map[string]time.Time
	pending        map[string]int
	pendingPrefill map[string]int
}

func newRuntimeAutoscaler(r *k8sReconciler) *runtimeAutoscaler {
	return &runtimeAutoscaler{
		reconciler:     r,
		events:         make(map[string]changeEvent),
		inFlight:       make(map[string]map[string]int),
		lastScale:      make(map[string]time.Time),
		lastScaleRole:  make(map[string]time.Time),
		pending:        make(map[string]int),
		pendingPrefill: make(map[string]int),
	}
}

// remember adds a successfully reconciled autoscaled service to the in-memory
// working set. Services without an enabled policy are deliberately excluded.
func (a *runtimeAutoscaler) remember(evt changeEvent) {
	if a == nil || evt.ServiceID == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if evt.Autoscaling == nil || !evt.Autoscaling.Enabled {
		delete(a.events, evt.ServiceID)
		delete(a.inFlight, evt.ServiceID)
		delete(a.lastScale, evt.ServiceID)
		deleteAutoscalingRoleTimes(a.lastScaleRole, evt.ServiceID)
		delete(a.pending, evt.ServiceID)
		delete(a.pendingPrefill, evt.ServiceID)
		return
	}
	if pending, ok := a.pending[evt.ServiceID]; ok && pending == autoscalingEventReplicas(evt) {
		now := time.Now().UTC()
		a.lastScale[evt.ServiceID] = now
		if isSGLangNativePD(evt) {
			a.lastScaleRole[autoscalingRoleKey(evt.ServiceID, serveRoleDecode)] = now
		}
		delete(a.pending, evt.ServiceID)
	}
	if pending, ok := a.pendingPrefill[evt.ServiceID]; ok && pending == evt.PrefillReplicas {
		a.lastScaleRole[autoscalingRoleKey(evt.ServiceID, serveRolePrefill)] = time.Now().UTC()
		delete(a.pendingPrefill, evt.ServiceID)
	}
	a.events[evt.ServiceID] = evt
}

// preserveDesiredTargets overlays the controller's current logical replica
// targets onto a route heartbeat. The API database retains the create-time
// replica count, while the autoscaler owns the live target.
func (a *runtimeAutoscaler) preserveDesiredTargets(evt changeEvent) changeEvent {
	if a == nil || evt.ServiceID == "" || evt.Autoscaling == nil || !evt.Autoscaling.Enabled {
		return evt
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	current, ok := a.events[evt.ServiceID]
	if !ok || current.Autoscaling == nil || !current.Autoscaling.Enabled {
		return evt
	}
	evt.Replicas = current.Replicas
	evt.PrefillReplicas = current.PrefillReplicas
	evt.DecodeReplicas = current.DecodeReplicas
	if pending, ok := a.pending[evt.ServiceID]; ok {
		if isSGLangNativePD(evt) {
			evt.DecodeReplicas = pending
		} else {
			evt.Replicas = pending
		}
	}
	if pending, ok := a.pendingPrefill[evt.ServiceID]; ok {
		evt.PrefillReplicas = pending
	}
	return evt
}

// resync refreshes the policy and service metadata without discarding an
// autoscaling target already selected by this controller. The periodic
// ServingConverger heartbeat must not reset a scaled replica count back to
// the original create-time value.
func (a *runtimeAutoscaler) resync(evt changeEvent) {
	if a == nil || evt.ServiceID == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()

	if evt.Autoscaling == nil || !evt.Autoscaling.Enabled {
		delete(a.events, evt.ServiceID)
		delete(a.inFlight, evt.ServiceID)
		delete(a.lastScale, evt.ServiceID)
		deleteAutoscalingRoleTimes(a.lastScaleRole, evt.ServiceID)
		delete(a.pending, evt.ServiceID)
		delete(a.pendingPrefill, evt.ServiceID)
		return
	}
	if current, ok := a.events[evt.ServiceID]; ok {
		evt.Replicas = current.Replicas
		evt.PrefillReplicas = current.PrefillReplicas
		evt.DecodeReplicas = current.DecodeReplicas
	}
	if pending, ok := a.pending[evt.ServiceID]; ok {
		if isSGLangNativePD(evt) {
			evt.DecodeReplicas = pending
		} else {
			evt.Replicas = pending
		}
	}
	if pending, ok := a.pendingPrefill[evt.ServiceID]; ok {
		evt.PrefillReplicas = pending
	}
	a.events[evt.ServiceID] = evt
}

func (a *runtimeAutoscaler) reject(evt changeEvent) {
	if a == nil || evt.ServiceID == "" {
		return
	}
	a.mu.Lock()
	if pending, ok := a.pending[evt.ServiceID]; ok && pending == autoscalingEventReplicas(evt) {
		delete(a.pending, evt.ServiceID)
	}
	if pending, ok := a.pendingPrefill[evt.ServiceID]; ok && pending == evt.PrefillReplicas {
		delete(a.pendingPrefill, evt.ServiceID)
	}
	a.mu.Unlock()
}

func autoscalingEventReplicas(evt changeEvent) int {
	if isSGLangNativePD(evt) {
		return evt.DecodeReplicas
	}
	return evt.Replicas
}

func (a *runtimeAutoscaler) forget(serviceID string) {
	if a == nil || serviceID == "" {
		return
	}
	a.mu.Lock()
	delete(a.events, serviceID)
	delete(a.inFlight, serviceID)
	delete(a.lastScale, serviceID)
	deleteAutoscalingRoleTimes(a.lastScaleRole, serviceID)
	delete(a.pending, serviceID)
	delete(a.pendingPrefill, serviceID)
	a.mu.Unlock()
}

// ApplyConcurrencyReport is called by the durable concurrency subscription.
func (r *k8sReconciler) ApplyConcurrencyReport(ctx context.Context, msg mq.Message) error {
	if r.autoscaler == nil {
		return nil
	}
	return r.autoscaler.applyConcurrency(ctx, msg)
}

func (a *runtimeAutoscaler) applyConcurrency(ctx context.Context, msg mq.Message) error {
	var report concurrencyReport
	if err := json.Unmarshal(msg.Body, &report); err != nil {
		logger.S().Warnw("controller: malformed inference concurrency report; skipping", "subject", msg.Subject, "err", err)
		return nil
	}
	if report.ServiceID == "" {
		logger.S().Warnw("controller: concurrency report missing service_id; skipping", "subject", msg.Subject)
		return nil
	}
	if report.InFlight < 0 {
		report.InFlight = 0
	}

	a.mu.Lock()
	evt, ok := a.events[report.ServiceID]
	if !ok || evt.Autoscaling == nil || !evt.Autoscaling.Enabled {
		a.mu.Unlock()
		return nil
	}
	policy := evt.Autoscaling
	// When Prometheus is configured, native SGLang PD role loads come only
	// from the role-labelled internal metrics collector. Ignore legacy
	// Gateway reports (which have no role and represent service-wide
	// concurrency) so they cannot overwrite Decode's queue-based decision.
	if isSGLangNativePD(evt) && a.reconciler.sglangMetrics != nil && strings.TrimSpace(report.Role) == "" {
		a.mu.Unlock()
		return nil
	}
	// A Prefill and Decode sample can be published in the same collection
	// cycle before the reconciler feeds either desired state back into events.
	// Carry the first role's pending target into the second role's event so
	// the latter cannot overwrite the former with stale replica counts.
	if isSGLangNativePD(evt) {
		if pending, ok := a.pendingPrefill[report.ServiceID]; ok {
			evt.PrefillReplicas = pending
		}
		if pending, ok := a.pending[report.ServiceID]; ok {
			evt.DecodeReplicas = pending
		}
	}
	role, validRole := autoscalingReportRole(evt, report.Role)
	if !validRole {
		a.mu.Unlock()
		logger.S().Warnw("controller: unsupported autoscaling report role; skipping", "service_id", report.ServiceID, "role", report.Role)
		return nil
	}
	// Prefill autoscaling is explicitly opt-in. The Prometheus collector
	// filters this role, but reports may also arrive through the durable
	// concurrency subject from an older or external producer.
	if isSGLangNativePD(evt) && role == serveRolePrefill && !policy.PrefillEnabled {
		a.mu.Unlock()
		return nil
	}
	// Keep only accepted role samples for status reporting.
	if a.inFlight[report.ServiceID] == nil {
		a.inFlight[report.ServiceID] = make(map[string]int, 2)
	}
	a.inFlight[report.ServiceID][role] = report.InFlight
	current, desired := autoscalingTargetReplicasForRole(evt, report.InFlight, policy, role)
	now := time.Now().UTC()
	if desired < current && policy.CooldownSeconds > 0 {
		last := a.lastScale[report.ServiceID]
		if isSGLangNativePD(evt) {
			if roleLast := a.lastScaleRole[autoscalingRoleKey(report.ServiceID, role)]; !roleLast.IsZero() {
				last = roleLast
			}
		}
		if !last.IsZero() && now.Sub(last) < time.Duration(policy.CooldownSeconds)*time.Second {
			a.mu.Unlock()
			return nil
		}
	}
	pendingTargets := a.pending
	if isSGLangNativePD(evt) && role == serveRolePrefill {
		pendingTargets = a.pendingPrefill
	}
	if pending, ok := pendingTargets[report.ServiceID]; ok && pending == desired {
		a.mu.Unlock()
		return nil
	}
	if desired == current {
		if _, pending := pendingTargets[report.ServiceID]; !pending {
			a.mu.Unlock()
			return nil
		}
	}
	// PD roles are independently scalable. The legacy report without a role
	// targets Decode, preserving the existing behavior. A role-labelled
	// Prefill report opts into Prefill scaling; sending both role reports
	// enables independent Prefill/Decode decisions without changing vLLM.
	if isSGLangNativePD(evt) {
		switch role {
		case serveRolePrefill:
			evt.PrefillReplicas = desired
		case serveRoleDecode:
			evt.DecodeReplicas = desired
		}
		// Replicas is deliberately untouched: it has no PD role semantics.
	} else {
		evt.Replicas = desired
	}
	evt.EventType = "upsert"
	body, err := json.Marshal(evt)
	if err != nil {
		a.mu.Unlock()
		return fmt.Errorf("controller: encode autoscaling change for %s: %w", report.ServiceID, err)
	}
	if a.reconciler.statusPublisher == nil {
		a.mu.Unlock()
		return fmt.Errorf("controller: cannot publish autoscaling change: message publisher is nil")
	}
	if err := a.reconciler.statusPublisher.Publish(ctx, mq.DefaultSubjects().InferServiceChanges, body, nil); err != nil {
		a.mu.Unlock()
		return fmt.Errorf("controller: publish autoscaling change for %s: %w", report.ServiceID, err)
	}
	pendingTargets[report.ServiceID] = desired
	a.mu.Unlock()

	logger.S().Infow("controller: autoscaling desired replicas updated",
		"service_id", report.ServiceID, "in_flight", report.InFlight,
		"target_concurrency", policy.TargetConcurrency, "desired_replicas", desired, "scaled_role", role)
	return nil
}

// concurrencyAsInt32 keeps the protobuf int32 field bounded when the
// internal concurrency counter (an int) exceeds its representable range.
func concurrencyAsInt32(value int) int32 {
	if value <= 0 {
		return 0
	}
	const maxInt32 = int64(1<<31 - 1)
	if int64(value) > maxInt32 {
		return int32(maxInt32)
	}
	return int32(value)
}

func autoscalingRoleKey(serviceID, role string) string {
	return serviceID + "/" + role
}

func deleteAutoscalingRoleTimes(times map[string]time.Time, serviceID string) {
	prefix := serviceID + "/"
	for key := range times {
		if strings.HasPrefix(key, prefix) {
			delete(times, key)
		}
	}
}

func autoscalingRole(evt changeEvent) string {
	if isSGLangNativePD(evt) {
		return serveRoleDecode
	}
	return "worker"
}

// autoscalingReportRole resolves a report's target role. An omitted role is
// Decode for SGLang PD (backward compatibility) and the ordinary worker for
// vLLM. Role-labelled reports are accepted only for native SGLang PD.
func autoscalingReportRole(evt changeEvent, requested string) (string, bool) {
	requested = strings.ToLower(strings.TrimSpace(requested))
	if !isSGLangNativePD(evt) {
		return "worker", requested == ""
	}
	if requested == "" {
		return serveRoleDecode, true
	}
	return requested, requested == serveRolePrefill || requested == serveRoleDecode
}

// autoscalingTargetReplicas returns the legacy target: vLLM worker replicas
// or SGLang PD Decode groups when no explicit role is supplied.
func autoscalingTargetReplicas(evt changeEvent, inFlight int, policy *autoscalingPolicy) (current, desired int) {
	return autoscalingTargetReplicasForRole(evt, inFlight, policy, autoscalingRole(evt))
}

// autoscalingTargetReplicasForRole computes one elastic role independently.
// SGLang PD role counts are logical Engine Groups, not physical rank pods.
func autoscalingTargetReplicasForRole(evt changeEvent, inFlight int, policy *autoscalingPolicy, role string) (current, desired int) {
	if isSGLangNativePD(evt) {
		switch role {
		case serveRolePrefill:
			current = evt.PrefillReplicas
		case serveRoleDecode:
			current = evt.DecodeReplicas
		default:
			return 0, 0
		}
		if current < 1 {
			current = 1
		}
		if policy == nil {
			return current, current
		}
		rolePolicy := *policy
		// PD roles cannot be independently scaled to zero: the platform does
		// not yet coordinate a full service suspension/restoration operation.
		rolePolicy.ScaleToZero = false
		if rolePolicy.MinReplicas < 1 {
			rolePolicy.MinReplicas = 1
		}
		desired = autoscalingDesiredReplicas(inFlight, &rolePolicy)
		return current, desired
	}
	current = evt.Replicas
	return current, autoscalingDesiredReplicas(inFlight, policy)
}

func autoscalingDesiredReplicas(inFlight int, policy *autoscalingPolicy) int {
	if policy == nil || !policy.Enabled {
		return 0
	}
	if inFlight < 0 {
		inFlight = 0
	}
	if policy.ScaleToZero && inFlight == 0 {
		return 0
	}
	target := policy.TargetConcurrency
	if target < 1 {
		target = 1
	}
	desired := 0
	if inFlight > 0 {
		desired = 1 + (inFlight-1)/target
	}
	if desired < policy.MinReplicas {
		desired = policy.MinReplicas
	}
	if policy.MaxReplicas > 0 && desired > policy.MaxReplicas {
		desired = policy.MaxReplicas
	}
	return desired
}

// RunAutoscaling publishes periodic observed replica/concurrency status for
// services in the autoscaler's working set. It is a best-effort observer: a
// transient Kubernetes or MQ failure is logged and retried on the next tick.
func (r *k8sReconciler) RunAutoscaling(ctx context.Context) {
	if r.autoscaler == nil {
		return
	}
	r.autoscaler.run(ctx)
}

func (a *runtimeAutoscaler) run(ctx context.Context) {
	ticker := time.NewTicker(autoscalingStatusInterval)
	defer ticker.Stop()
	a.collectSGLangMetrics(ctx)
	a.publishStatuses(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			a.collectSGLangMetrics(ctx)
			a.publishStatuses(ctx)
		}
	}
}

// desiredEnginePodCount converts the event's logical replica target into the
// number of physical engine pods observed by readyReplicaCount. Autoscaling
// decisions remain in logical replicas; only status reporting uses this
// physical-pod count so multinode services do not remain stuck in "scaling".
func desiredEnginePodCount(evt changeEvent) int {
	if isSGLangNativePD(evt) {
		pods := int64(0)
		for _, role := range sglangPDServeRoles(evt) {
			pods += int64(role.Replicas) * int64(role.PodGroupSize)
		}
		if pods > int64(^uint(0)>>1) {
			return int(^uint(0) >> 1)
		}
		return int(pods)
	}

	replicas := evt.Replicas
	if replicas < 0 {
		replicas = 0
	}
	podsPerReplica := 1
	if isMultiNode(strings.ToLower(strings.TrimSpace(evt.Topology))) {
		tp, pp := evt.TensorParallelSize, evt.PipelineParallelSize
		if tp < 1 {
			tp = 1
		}
		if pp < 1 {
			pp = 1
		}
		gpuPerPod := evt.GPUPerPod
		if gpuPerPod < 1 {
			gpuPerPod = 1
		}
		worldSize := tp * pp
		if worldSize >= gpuPerPod && worldSize%gpuPerPod == 0 {
			podsPerReplica = worldSize / gpuPerPod
		}
	}
	if replicas > int(^uint(0)>>1)/podsPerReplica {
		return int(^uint(0) >> 1)
	}
	return replicas * podsPerReplica
}

func autoscalingReplicaState(current, desired int) string {
	if desired == 0 && current == 0 {
		return "scaled-to-zero"
	}
	if desired > current {
		return "scaling-up"
	}
	if desired < current {
		return "scaling-down"
	}
	return "steady"
}

func (a *runtimeAutoscaler) publishStatuses(ctx context.Context) {
	a.mu.RLock()
	events := make([]changeEvent, 0, len(a.events))
	concurrency := make(map[string]map[string]int, len(a.inFlight))
	lastScale := make(map[string]time.Time, len(a.lastScale))
	for id, evt := range a.events {
		events = append(events, evt)
		roleLoads := make(map[string]int, len(a.inFlight[id]))
		for role, load := range a.inFlight[id] { roleLoads[role] = load }
		concurrency[id] = roleLoads
		lastScale[id] = a.lastScale[id]
	}
	a.mu.RUnlock()

	for _, evt := range events {
		if err := ctx.Err(); err != nil {
			return
		}
		current := a.reconciler.readyReplicaCount(ctx, evt)
		desiredReplicas := desiredEnginePodCount(evt)
		var roleStatus map[string]roleAutoscalingStatus
		if isSGLangNativePD(evt) {
			observedRoles, observeErr := a.reconciler.sglangRoleStatus(ctx, evt)
			if observeErr != nil {
				logger.S().Warnw("controller: observe SGLang Engine Groups failed", "service_id", evt.ServiceID, "err", observeErr)
				continue
			}
			for role, roleState := range observedRoles {
				roleState.CurrentConcurrency = concurrencyAsInt32(concurrency[evt.ServiceID][role])
				observedRoles[role] = roleState
			}
			roleStatus = observedRoles
		}
		currentConcurrency := concurrency[evt.ServiceID][serveRoleWorker]
		if isSGLangNativePD(evt) { currentConcurrency = concurrency[evt.ServiceID][serveRoleDecode] }
		status := &autoscalingStatus{
			CurrentReplicas:     current,
			DesiredReplicas:    desiredReplicas,
			CurrentConcurrency: currentConcurrency,
			TargetConcurrency:  evt.Autoscaling.TargetConcurrency,
			State:              autoscalingReplicaState(current, desiredReplicas),
			RoleStatus:         roleStatus,
		}
		if !lastScale[evt.ServiceID].IsZero() {
			status.LastScalingEventAt = lastScale[evt.ServiceID].Format(time.RFC3339)
		}
		if err := a.reconciler.publishStatusWithAutoscaling(ctx, evt.ServiceID, "running",
			[]string{a.reconciler.endpointForEvent(evt)}, nil, status); err != nil {
			logger.S().Warnw("controller: publish autoscaling observation failed", "service_id", evt.ServiceID, "err", err)
		}
	}
}
