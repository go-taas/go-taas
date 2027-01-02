package controller

import (
	"context"
	"fmt"
	"strings"
	"sync"
)

// runtimeLifecycle is the controller-facing contract for one engine runtime.
// The desired-state event remains the existing wire model; this keeps the
// migration internal and avoids changing the MQ contract.
type runtimeLifecycle interface {
	Apply(ctx context.Context, evt changeEvent) error
	Teardown(ctx context.Context, evt changeEvent) error
	EnginePodSelector(evt changeEvent) string
	AwaitEngineReady(ctx context.Context, evt changeEvent) error
	EndpointForEvent(evt changeEvent) string
}

type runtimeKey struct {
	engine   string
	topology string
}

// RuntimeRegistry resolves an engine/topology pair to its lifecycle adapter.
// Exact registrations win, followed by engine-wide and topology-wide
// registrations, then the default adapter.
type RuntimeRegistry struct {
	mu       sync.RWMutex
	adapters map[runtimeKey]runtimeLifecycle
	fallback runtimeLifecycle
}

// NewRuntimeRegistry creates a registry with a fallback adapter. Keeping the
// old reconciler as the fallback makes the migration incremental: an engine
// can move to a native builder without rewriting the established lifecycle
// code for every other engine at once.
func NewRuntimeRegistry(fallback runtimeLifecycle) *RuntimeRegistry {
	return &RuntimeRegistry{adapters: make(map[runtimeKey]runtimeLifecycle), fallback: fallback}
}

// Register installs an adapter for an engine and optional topology. Empty
// engine or topology values act as wildcards. Registration is intended for
// controller construction, before reconciliation starts.
func (r *RuntimeRegistry) Register(engine, topology string, adapter runtimeLifecycle) error {
	if r == nil {
		return fmt.Errorf("controller: runtime registry is nil")
	}
	if adapter == nil {
		return fmt.Errorf("controller: runtime adapter is nil")
	}
	key := runtimeKey{engine: normalizeRuntimeKey(engine), topology: normalizeRuntimeKey(topology)}
	if key.engine == "" && key.topology == "" {
		return fmt.Errorf("controller: runtime adapter must constrain engine or topology")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.adapters == nil {
		r.adapters = make(map[runtimeKey]runtimeLifecycle)
	}
	r.adapters[key] = adapter
	return nil
}

// Apply dispatches an upsert through the best matching lifecycle adapter.
func (r *RuntimeRegistry) Apply(ctx context.Context, evt changeEvent) error {
	adapter, err := r.resolve(evt)
	if err != nil {
		return err
	}
	return adapter.Apply(ctx, evt)
}

// Teardown dispatches cleanup through the same adapter selected for Apply.
func (r *RuntimeRegistry) Teardown(ctx context.Context, evt changeEvent) error {
	adapter, err := r.resolve(evt)
	if err != nil {
		return err
	}
	return adapter.Teardown(ctx, evt)
}

// EnginePodSelector returns the selected runtime adapter's engine-pod label selector.
func (r *RuntimeRegistry) EnginePodSelector(evt changeEvent) (string, error) {
	adapter, err := r.resolve(evt)
	if err != nil {
		return "", err
	}
	return adapter.EnginePodSelector(evt), nil
}

// AwaitEngineReady waits until the selected runtime reports its engine workload ready.
func (r *RuntimeRegistry) AwaitEngineReady(ctx context.Context, evt changeEvent) error {
	adapter, err := r.resolve(evt)
	if err != nil {
		return err
	}
	return adapter.AwaitEngineReady(ctx, evt)
}

// EndpointForEvent returns the serving endpoint produced by the selected runtime adapter.
func (r *RuntimeRegistry) EndpointForEvent(evt changeEvent) (string, error) {
	adapter, err := r.resolve(evt)
	if err != nil {
		return "", err
	}
	return adapter.EndpointForEvent(evt), nil
}

func (r *RuntimeRegistry) resolve(evt changeEvent) (runtimeLifecycle, error) {
	if r == nil {
		return nil, fmt.Errorf("controller: runtime registry is nil")
	}
	engine := normalizeRuntimeKey(evt.Image.Engine)
	topology := normalizeRuntimeKey(evt.Topology)
	keys := []runtimeKey{
		{engine: engine, topology: topology},
		{engine: engine},
		{topology: topology},
		{},
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, key := range keys {
		if adapter := r.adapters[key]; adapter != nil {
			return adapter, nil
		}
	}
	if r.fallback != nil {
		return r.fallback, nil
	}
	return nil, fmt.Errorf("controller: no runtime adapter registered for engine=%q topology=%q", evt.Image.Engine, evt.Topology)
}

func normalizeRuntimeKey(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

// legacyRuntimeLifecycle forwards to the reconciler's established behavior.
// It is intentionally thin: engine-specific adapters can replace it gradually
// while retaining the same status, reclaim, rollback and teardown semantics.
type legacyRuntimeLifecycle struct {
	reconciler *k8sReconciler
}

func (a *legacyRuntimeLifecycle) Apply(ctx context.Context, evt changeEvent) error {
	return a.reconciler.applyUpsertLegacy(ctx, evt)
}

func (a *legacyRuntimeLifecycle) Teardown(ctx context.Context, evt changeEvent) error {
	return a.reconciler.teardownLegacy(ctx, evt)
}

func (a *legacyRuntimeLifecycle) EnginePodSelector(evt changeEvent) string {
	return a.reconciler.enginePodSelectorLegacy(evt)
}

func (a *legacyRuntimeLifecycle) AwaitEngineReady(ctx context.Context, evt changeEvent) error {
	return a.reconciler.awaitEngineReadyLegacy(ctx, evt)
}

func (a *legacyRuntimeLifecycle) EndpointForEvent(evt changeEvent) string {
	return a.reconciler.endpointForEventLegacy(evt)
}
