package controller

import "context"

// sglangNativeRuntime owns the Kubernetes-native lifecycle for SGLang
// prefill/decode deployments. The adapter is deliberately registered only
// for (sglang, pd); vLLM and other engines continue through the established
// KServe/legacy lifecycle.
//
// Shared reconciliation concerns (validation, ownership, storage and status)
// remain common, while this adapter explicitly owns the SGLang PD workload
// builder, cleanup and readiness cutover. Other engines, notably vLLM, stay
// on the established KServe/legacy adapter.
type sglangNativeRuntime struct {
	reconciler *k8sReconciler
}

// applySGLangNativeWorkload is the SGLang PD workload builder entry point.
// It owns gang membership and all native StatefulSet/Service/Router resources;
// shared reconciliation concerns remain in applyUpsertWithRuntime.
func (r *k8sReconciler) applySGLangNativeWorkload(ctx context.Context, evt changeEvent) error {
	if r.gangScheduling() && !r.usesHAMiScheduler(evt) {
		if err := applyPodGroup(ctx, r.dynamic, r.buildPodGroup(evt)); err != nil {
			return err
		}
	} else if r.usesHAMiScheduler(evt) {
		if err := deleteUnstructuredOwnedBy(ctx, r.dynamic, podGroupGVR, r.namespace, podGroupName(evt), evt.ServiceID); err != nil {
			return err
		}
	}
	return r.applySGLangPD(ctx, evt)
}

func (a *sglangNativeRuntime) Apply(ctx context.Context, evt changeEvent) error {
	return a.reconciler.applyUpsertWithRuntime(ctx, evt, true)
}

func (a *sglangNativeRuntime) Teardown(ctx context.Context, evt changeEvent) error {
	if err := a.reconciler.deleteSGLangPDResources(ctx, evt); err != nil {
		return err
	}
	return a.reconciler.teardownWithRuntime(ctx, evt, true)
}

func (a *sglangNativeRuntime) EnginePodSelector(evt changeEvent) string {
	return a.reconciler.enginePodSelectorLegacy(evt)
}

func (a *sglangNativeRuntime) AwaitEngineReady(ctx context.Context, evt changeEvent) error {
	// First wait for the actual SGLang engine process, then wait for every
	// prefill/decode Engine Group and the Router before switching the stable
	// frontend Service. This keeps the old route active until the new runtime
	// is fully ready.
	if err := a.reconciler.awaitEngineReadyLegacy(ctx, evt); err != nil {
		return err
	}
	if err := a.reconciler.awaitSGLangRouterReady(ctx, evt); err != nil {
		return err
	}
	if err := a.reconciler.applySGLangFrontendService(ctx, evt); err != nil {
		return err
	}
	if err := deleteLLMInferenceService(ctx, a.reconciler.dynamic, a.reconciler.namespace, llmSVCName(evt)); err != nil {
		return err
	}
	if err := a.reconciler.deleteLegacyDeployment(ctx, evt.Name); err != nil {
		return err
	}
	return a.reconciler.deleteLegacyHPA(ctx, evt.Name)
}

func (a *sglangNativeRuntime) EndpointForEvent(evt changeEvent) string {
	return a.reconciler.endpointForEventLegacy(evt)
}

var _ runtimeLifecycle = (*sglangNativeRuntime)(nil)
