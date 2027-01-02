package controller

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/go-taas/go-taas/pkg/logger"
)

// Engine lifecycle observation (feature: service state machine).
//
// A Kubernetes pod is "Running" long before the engine inside it can serve
// traffic: the container process starts, then vLLM/SGLang load the weights
// and build their runtime. The console therefore distinguishes:
//
//	queued    the controller accepted the change; nothing is scheduled yet
//	starting  the scheduler placed a pod on a node and the engine is loading
//	running   the engine itself answered its health endpoint
//	failed    scheduling, pulling, starting or health-checking failed
//
// The state is derived from the cluster, not from a timer, so it stays
// truthful when a deploy stalls.

// engineReadyTimeout bounds how long one deploy waits for the engine to
// answer its health endpoint. Loading a large model over a shared
// filesystem takes minutes; a deploy that never answers must not block the
// consumer forever.
const engineReadyTimeout = 20 * time.Minute

// engineProbeInterval is how often the engine's health endpoint is polled
// once a pod is running.
const engineProbeInterval = 3 * time.Second

// engineHealthPath is the readiness endpoint of the supported engines.
// vLLM serves /health; SGLang serves /health_generate (it only answers once
// the model is loaded and able to generate). Both also answer /health, so
// the probe tries them in order.
var engineHealthPaths = []string{"/health", "/health_generate"}

// engineHTTPClient probes the engine through the pod IP. The timeout is
// short: a slow answer means "not ready yet", not an error.
var engineHTTPClient = &http.Client{Timeout: 3 * time.Second}

// awaitEngineReady follows one deploy until the engine answers, reporting
// "starting" when the scheduler placed a pod and "running" when the engine
// responds. Scheduling and container failures surface as failed with the
// cluster's own reason.
func (r *k8sReconciler) awaitEngineReady(ctx context.Context, evt changeEvent) error {
	if r.runtimeRegistry == nil {
		return r.awaitEngineReadyLegacy(ctx, evt)
	}
	return r.runtimeRegistry.AwaitEngineReady(ctx, evt)
}

func (r *k8sReconciler) awaitEngineReadyLegacy(ctx context.Context, evt changeEvent) error {
	ctx, cancel := context.WithTimeout(ctx, engineReadyTimeout)
	defer cancel()

	port := enginePort
	if pinned := enginePortFrom(evt.EngineArgs); pinned > 0 {
		port = pinned
	}

	// The reconcile began before this wait did; a "pending" row written after
	// it is a newer change the operator queued (often to fix this very wait),
	// so the wait must yield instead of holding the consumer for 20 minutes.
	started := time.Now()
	reportedStarting := false
	// A route-reconcile heartbeat re-applies a service that is already
	// running. Announcing "starting" would flip the served model out of the
	// router until the engine probe returns; keep the running state instead.
	quietProgress := evt.EventType == eventTypeReconcileRoute
	// The zero time makes the first loop iteration check immediately: a
	// stale change for an already-deleted service must not create pods.
	var lastStateCheck time.Time
	ticker := time.NewTicker(engineProbeInterval)
	defer ticker.Stop()
	for {
		// A stop/delete marks the row immediately but its change event is
		// queued behind this reconcile. Without this check the teardown
		// would wait out the readiness timeout (20 minutes) while the
		// operator sees the resources still running.
		if r.serviceState != nil && time.Since(lastStateCheck) >= serviceStateCheckInterval {
			lastStateCheck = time.Now()
			if _, superseded := r.serviceStateSnapshot(ctx, evt.ServiceID, started); superseded {
				return errReconcileSuperseded
			}
		}
		pods, err := r.clientset.CoreV1().Pods(r.namespace).
			List(ctx, metav1.ListOptions{LabelSelector: r.enginePodSelector(evt)})
		if err != nil {
			if ctx.Err() != nil {
				return r.engineTimeoutError(ctx, evt)
			}
			return fmt.Errorf("controller: list pods for %s: %w", evt.Name, err)
		}
		// Pods from an older ReplicaSet belong to the rollout this event is
		// replacing. A crash-looping old pod must not fail the retry that is
		// already starting a fresh one: judge only the newest ReplicaSet.
		pods.Items = r.newestReplicaSetPods(ctx, pods.Items)
		if len(pods.Items) == 0 {
			// No pod yet: still queued behind the scheduler. A deployment
			// that never produces a pod is reported by the timeout below.
			if ctx.Err() != nil {
				return r.engineTimeoutError(ctx, evt)
			}
			select {
			case <-ctx.Done():
				return r.engineTimeoutError(ctx, evt)
			case <-ticker.C:
			}
			continue
		}

		pod := newestPod(pods.Items)
		// A container that will never start is a failure now, not in 20
		// minutes: the reason (ImagePullBackOff, CreateContainerError,
		// OOMKilled) is actionable. A storm has several pods (one per
		// device, one per PD role), so any pod that can never start fails
		// the whole deploy: the pod group cannot serve without it.
		if reason := terminalPodFailureIn(pods.Items); reason != "" {
			return errors.New(reason)
		}

		if pod.Spec.NodeName != "" && !reportedStarting && !quietProgress {
			// The scheduler placed the pod: the engine is pulling weights
			// and starting up.
			if err := r.publishStatus(ctx, evt.ServiceID, "starting", nil, nil); err != nil {
				logger.S().Warnw("controller: publish starting status failed",
					"service_id", evt.ServiceID, "err", err)
			}
			reportedStarting = true
			logger.S().Infow("controller: inference service starting",
				"service_id", evt.ServiceID, "name", evt.Name, "node", pod.Spec.NodeName)
		}

		// "running" means an engine is actually serving. In a distributed or
		// PD storm only one pod of the group exposes the API (rank 0 / the
		// decode role), and which one it is is the engine's business, so the
		// first pod that answers is enough; polling the wrong rank forever
		// would report a healthy service as failed.
		//
		// A KServe workload reports its own readiness: the Ready condition is
		// true once the engine answers the preset's health probe and the
		// route is written, which is the same fact observed from the object
		// that owns the workload rather than from a pod the platform does not
		// label.
		ready := false
		if r.dynamic != nil && !isSGLangNativePD(evt) {
			kserveReady, err := r.llmInferenceServiceReady(ctx, evt)
			if err != nil {
				return err
			}
			// The LLMInferenceService keeps a stale Ready condition while a
			// freshly rolled pod is still loading, so the object alone is not
			// enough: one pod of the current ReplicaSet must also be Ready.
			ready = kserveReady && anyPodReady(pods.Items)
		} else {
			ready = r.anyPodAnswers(ctx, pods.Items, port)
		}
		if ready {
			return nil
		}

		if ctx.Err() != nil {
			return r.engineTimeoutError(ctx, evt)
		}
		select {
		case <-ctx.Done():
			return r.engineTimeoutError(ctx, evt)
		case <-ticker.C:
		}
	}
}

// anyPodAnswers reports whether any live pod of the service answers the
// engine's health endpoint. A distributed or PD storm only exposes the API on
// one pod, and which one is the engine's business, so the first answer wins.
func (r *k8sReconciler) anyPodAnswers(ctx context.Context, pods []corev1.Pod, port int) bool {
	for i := range pods {
		pod := &pods[i]
		if pod.DeletionTimestamp != nil || pod.Status.PodIP == "" {
			continue
		}
		if r.probeEngine(ctx, pod.Status.PodIP, port) {
			return true
		}
	}
	return false
}

// probeEngine runs the injected prober, or the HTTP health probe.
func (r *k8sReconciler) probeEngine(ctx context.Context, host string, port int) bool {
	if r.engineProber != nil {
		return r.engineProber(ctx, host, port)
	}
	return r.engineAnswers(ctx, host, port)
}

// engineAnswers probes the engine's health endpoint on the pod IP.
func (r *k8sReconciler) engineAnswers(ctx context.Context, host string, port int) bool {
	for _, path := range engineHealthPaths {
		url := "http://" + net.JoinHostPort(host, strconv.Itoa(port)) + path
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			continue
		}
		resp, err := engineHTTPClient.Do(req)
		if err != nil {
			continue
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
		_ = resp.Body.Close()
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			return true
		}
	}
	return false
}

// engineTimeoutError explains a deploy that never became ready, preferring
// the cluster's own reason when one is available.
//
// A pod that is Running but silent is the hardest case for an operator: the
// scheduler, the image and the container all look fine, and the generic
// "did not answer" says nothing about why. In that case the engine's own last
// log line is appended, because it is where the answer actually is (NCCL
// waiting for a peer, a weight read stalled on the shared filesystem, a
// compile pass still running).
func (r *k8sReconciler) engineTimeoutError(ctx context.Context, evt changeEvent) error {
	quiet := context.WithoutCancel(ctx)
	detail := r.deployBlockedReason(quiet, evt.Name)
	if detail == "" || strings.HasPrefix(detail, "pod phase ") {
		detail = "the engine did not answer its health endpoint"
		if hint := r.engineLastLogLine(quiet, evt); hint != "" {
			detail += "; last engine log: " + hint
		}
	}
	return fmt.Errorf("controller: service %s not ready within %s: %s",
		evt.Name, engineReadyTimeout, detail)
}

// engineLastLogLine returns the last non-empty line the busiest pod's engine
// container wrote, trimmed to a size that fits a failure reason. It is a
// diagnostic aid: every failure path of the log read falls back to "".
func (r *k8sReconciler) engineLastLogLine(ctx context.Context, evt changeEvent) string {
	pods, err := r.clientset.CoreV1().Pods(r.namespace).List(ctx,
		metav1.ListOptions{LabelSelector: r.enginePodSelector(evt)})
	if err != nil || len(pods.Items) == 0 {
		return ""
	}
	raw, err := r.podLogTail(ctx, newestPod(pods.Items).Name)
	if err != nil {
		return ""
	}
	return lastLogLine(raw)
}

// podLogTail reads the tail of one pod's engine container log. The indirection
// exists so tests can exercise the hint without a fake log endpoint, which the
// typed fake clientset does not implement.
func (r *k8sReconciler) podLogTail(ctx context.Context, podName string) (string, error) {
	if r.logTail != nil {
		return r.logTail(ctx, podName)
	}
	// Twenty lines is enough to catch a stack trace's last line or the
	// collective a process is blocked on, and small enough to read.
	tail := int64(20)
	raw, err := r.clientset.CoreV1().Pods(r.namespace).
		GetLogs(podName, &corev1.PodLogOptions{Container: "engine", TailLines: &tail}).
		DoRaw(ctx)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// lastLogLine returns the last non-empty, trimmed line of a log tail, capped to
// the size a failure reason can carry.
func lastLogLine(raw string) string {
	lines := strings.Split(raw, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			continue
		}
		if len(line) > engineLogHintMaxLen {
			line = line[:engineLogHintMaxLen] + "…"
		}
		return line
	}
	return ""
}

// engineLogHintMaxLen bounds the log line quoted in a failure reason, which
// the database column caps at 512 characters.
const engineLogHintMaxLen = 240

// newestPod returns the most recently created pod of the set.
func newestPod(pods []corev1.Pod) corev1.Pod {
	newest := pods[0]
	for _, pod := range pods[1:] {
		if pod.CreationTimestamp.After(newest.CreationTimestamp.Time) {
			newest = pod
		}
	}
	return newest
}

// anyPodReady reports whether at least one pod is Ready.
func anyPodReady(pods []corev1.Pod) bool {
	for i := range pods {
		for _, cond := range pods[i].Status.Conditions {
			if cond.Type == corev1.PodReady && cond.Status == corev1.ConditionTrue {
				return true
			}
		}
	}
	return false
}

// newestReplicaSetPods keeps the pods owned by the newest ReplicaSet among
// them. A rollout creates a new ReplicaSet; until the old pods are deleted both
// exist, and the old ReplicaSet's crash loop must not be read as this deploy's
// state. When no owner can be resolved (pods from a raw workload, or a fake
// client in tests) every pod is returned unchanged.
func (r *k8sReconciler) newestReplicaSetPods(ctx context.Context, pods []corev1.Pod) []corev1.Pod {
	rsNames := map[string]struct{}{}
	for i := range pods {
		for _, ref := range pods[i].OwnerReferences {
			if ref.Kind == "ReplicaSet" {
				rsNames[ref.Name] = struct{}{}
			}
		}
	}
	if len(rsNames) == 0 || r.clientset == nil {
		return pods
	}
	list, err := r.clientset.AppsV1().ReplicaSets(r.namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return pods
	}
	newest := ""
	var newestAt time.Time
	for i := range list.Items {
		rs := &list.Items[i]
		if _, ok := rsNames[rs.Name]; !ok {
			continue
		}
		if rs.CreationTimestamp.After(newestAt) {
			newestAt = rs.CreationTimestamp.Time
			newest = rs.Name
		}
	}
	if newest == "" {
		return pods
	}
	filtered := make([]corev1.Pod, 0, len(pods))
	for i := range pods {
		pod := pods[i]
		for _, ref := range pod.OwnerReferences {
			if ref.Kind == "ReplicaSet" && ref.Name == newest {
				filtered = append(filtered, pod)
				break
			}
		}
	}
	if len(filtered) == 0 {
		return pods
	}
	return filtered
}

// terminalPodFailureIn returns the first terminal failure among the pods of a
// storm. A pod that is being deleted is skipped: a rolling update leaves
// terminating pods around, and their old state says nothing about the new
// desired spec.
func terminalPodFailureIn(pods []corev1.Pod) string {
	for i := range pods {
		if pods[i].DeletionTimestamp != nil {
			continue
		}
		if reason := terminalPodFailure(pods[i]); reason != "" {
			return reason
		}
	}
	return ""
}

// terminalPodFailure returns a human-readable reason when the pod can never
// become ready on its own: an image that cannot be pulled, a container
// that cannot be created, or one that keeps crashing.
func terminalPodFailure(pod corev1.Pod) string {
	for _, cs := range pod.Status.ContainerStatuses {
		if w := cs.State.Waiting; w != nil {
			switch w.Reason {
			case "ImagePullBackOff", "ErrImagePull", "InvalidImageName",
				"CreateContainerError", "CreateContainerConfigError", "RunContainerError":
				if w.Message != "" {
					return w.Reason + ": " + w.Message
				}
				return w.Reason
			case "CrashLoopBackOff":
				// The engine starts, exits with an error and restarts. It
				// never becomes ready on its own, so the deploy has failed.
				// The last exit reason (when the kubelet records one) names
				// why (e.g. "Error", "OOMKilled").
				reason := "CrashLoopBackOff: the engine container keeps crashing"
				if cs.LastTerminationState.Terminated != nil && cs.LastTerminationState.Terminated.ExitCode != 0 {
					reason += " (last exit code " + strconv.Itoa(int(cs.LastTerminationState.Terminated.ExitCode)) + ")"
				}
				if w.Message != "" {
					reason += ": " + w.Message
				}
				return reason
			}
		}
		if t := cs.State.Terminated; t != nil && strings.TrimSpace(t.Reason) == "OOMKilled" {
			return "OOMKilled: the engine ran out of memory while loading the model"
		}
	}
	for _, cond := range pod.Status.Conditions {
		if cond.Type == corev1.PodScheduled && cond.Status == corev1.ConditionFalse &&
			cond.Reason == corev1.PodReasonUnschedulable && cond.Message != "" {
			// Unschedulable is terminal for this deploy: the requested
			// accelerator stays unavailable until someone changes the request.
			return "Unschedulable: " + cond.Message
		}
	}
	return ""
}

// llmInferenceServiceReady reports whether the model a service serves can
// answer.
//
// The verdict is the LLMInferenceService's own MainWorkloadReady condition:
// KServe marks it when the model's workload has its minimum replicas serving
// the preset's readiness probe, and that probe is the model's own health
// endpoint, so a ready workload has loaded the model. The overall Ready
// condition is not used because it also requires KServe's own model route to be
// accepted by the cluster's Gateway, which needs the Gateway API Inference
// Extension; the platform's data plane reaches a model's workload Service
// directly, so its readiness does not depend on it.
func (r *k8sReconciler) llmInferenceServiceReady(ctx context.Context, evt changeEvent) (bool, error) {
	svc, err := r.dynamic.Resource(llmSVCGVR).Namespace(r.namespace).
		Get(ctx, llmSVCName(evt), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("controller: read LLMInferenceService %s: %w", evt.Name, err)
	}
	conditions, found, err := unstructured.NestedSlice(svc.Object, "status", "conditions")
	if err != nil || !found {
		return false, err
	}
	for _, raw := range conditions {
		condition, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if condition["type"] == "MainWorkloadReady" {
			return condition["status"] == "True", nil
		}
	}
	return false, nil
}

// enginePodSelector is the label selector of a service's engine pods.
//
// A pod the platform's own workload creates carries the service id. A KServe
// workload does not: KServe owns the pod template's metadata, so the pod is
// found by the name, part-of and component labels KServe stamps on it
// instead. The component label matters: the router-scheduler pod KServe starts
// beside the engine carries the same name and part-of labels, so matching on
// those alone would count the router as a serving replica.
func (r *k8sReconciler) enginePodSelector(evt changeEvent) string {
	if r.runtimeRegistry == nil {
		return r.enginePodSelectorLegacy(evt)
	}
	selector, err := r.runtimeRegistry.EnginePodSelector(evt)
	if err != nil {
		logger.S().Warnw("controller: runtime selector lookup failed; using legacy selector", "service_id", evt.ServiceID, "err", err)
		return r.enginePodSelectorLegacy(evt)
	}
	return selector
}

func (r *k8sReconciler) enginePodSelectorLegacy(evt changeEvent) string {
	if isSGLangNativePD(evt) {
		return "app=" + evt.Name + "," + labelServiceID + "=" + evt.ServiceID + ",go-taas.com/component=" + sglangEngineComponent
	}
	if r.dynamic == nil {
		return serviceLabelKey + "=" + evt.ServiceID
	}
	return "app.kubernetes.io/name=" + evt.Name +
		",app.kubernetes.io/part-of=llminferenceservice" +
		",app.kubernetes.io/component=llminferenceservice-workload"
}
