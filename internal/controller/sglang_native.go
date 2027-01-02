package controller

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-taas/go-taas/pkg/logger"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
)

const (
	sglangRouterPort                int32 = 8000
	sglangBootstrapPort             int32 = 8998
	sglangTransferNIXL                    = "nixl"
	sglangRouterComponent                 = "router"
	sglangEngineComponent                 = "engine"
	sglangPodTemplateHashAnnotation       = "go-taas.com/pod-template-hash"
)

func isSGLangNativePD(evt changeEvent) bool {
	return strings.EqualFold(evt.Image.Engine, "sglang") && evt.Topology == topologyPD
}

func sglangStatefulSetName(evt changeEvent, role string) string {
	return dnsNameWithSuffix(evt.Name, "-sgl-"+role)
}

func sglangHeadlessServiceName(evt changeEvent, role string) string {
	return dnsNameWithSuffix(evt.Name, "-sgl-"+role+"-hl")
}

func sglangRouterDeploymentName(evt changeEvent) string {
	return dnsNameWithSuffix(evt.Name, "-sgl-router")
}
func sglangRouterServiceName(evt changeEvent) string {
	return dnsNameWithSuffix(evt.Name, "-sgl-router-svc")
}
func sglangFrontendServiceName(evt changeEvent) string { return serviceName(evt.Name) }
func sglangRouterSAName(evt changeEvent) string        { return sglangRouterDeploymentName(evt) }
func sglangRouterRoleName(evt changeEvent) string      { return sglangRouterDeploymentName(evt) }

func sanitizeDNSName(s string) string {
	s = strings.ToLower(s)
	var b strings.Builder
	lastDash := false
	for _, r := range s {
		valid := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
		if valid {
			b.WriteRune(r)
			lastDash = false
		} else if !lastDash && b.Len() > 0 {
			b.WriteByte('-')
			lastDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

func dnsName(s string) string {
	out := sanitizeDNSName(s)
	if len(out) > 63 {
		out = strings.TrimRight(out[:63], "-")
	}
	return out
}

func dnsNameWithSuffix(base, suffix string) string {
	base, suffix = sanitizeDNSName(base), sanitizeDNSName(suffix)
	if suffix != "" {
		suffix = "-" + suffix
	}
	maxBase := 63 - len(suffix)
	if maxBase < 1 {
		return dnsName(suffix)
	}
	if len(base) > maxBase {
		base = strings.TrimRight(base[:maxBase], "-")
	}
	return strings.Trim(base+suffix, "-")
}

func sglangRoleParallelism(evt changeEvent, roleName string) (tp, pp, pods int32, err error) {
	tpValue, err := intToInt32(evt.TensorParallelSize, "tensor parallel size")
	if err != nil {
		return 0, 0, 0, err
	}

	ppValue, err := intToInt32(evt.PipelineParallelSize, "pipeline parallel size")
	if err != nil {
		return 0, 0, 0, err
	}

	tp, pp = tpValue, ppValue
	if tp < 1 {
		tp = 1
	}
	if pp < 1 {
		pp = 1
	}
	args, _ := evt.argsForRole(roleName)
	for flag, target := range map[string]*int32{"tp-size": &tp, "pp-size": &pp} {
		if raw, ok := args[flag]; ok {
			v, parseErr := strconv.Atoi(strings.TrimSpace(raw))
			if parseErr != nil || v < 1 {
				return 0, 0, 0, fmt.Errorf("controller: SGLang %s role has invalid --%s=%q", roleName, flag, raw)
			}
			converted, err := intToInt32(v, "SGLang configuration")
			if err != nil {
				return 0, 0, 0, err
			}

			*target = converted
		}
	}
	gpuPerPod := evt.GPUPerPod
	if gpuPerPod < 1 {
		gpuPerPod = 1
	}
	if tp > 100 || pp > 100 {
		return 0, 0, 0, fmt.Errorf("controller: SGLang %s TP and PP must each be 1-100", roleName)
	}
	world := int(tp * pp)
	if world < gpuPerPod || world%gpuPerPod != 0 {
		return 0, 0, 0, fmt.Errorf("controller: SGLang %s TP×PP (%d×%d=%d) must be a positive multiple of gpu_per_pod (%d)", roleName, tp, pp, world, gpuPerPod)
	}
	podsInt := world / gpuPerPod
	pods, err = intToInt32(podsInt, "pods")
	if err != nil {
		return 0, 0, 0, err
	}
	if pods > 100 {
		return 0, 0, 0, fmt.Errorf("controller: SGLang %s role may span at most 100 pods", roleName)
	}
	return tp, pp, pods, nil
}

func sglangPDServeRoles(evt changeEvent) []serveRole {
	prefillReplicas := clampReplicas(evt.PrefillReplicas)
	decodeReplicas := clampReplicas(evt.DecodeReplicas)
	if prefillReplicas < 1 {
		prefillReplicas = 1
	}
	if decodeReplicas < 1 {
		decodeReplicas = 1
	}
	pTP, pPP, pPods, _ := sglangRoleParallelism(evt, serveRolePrefill)
	dTP, dPP, dPods, _ := sglangRoleParallelism(evt, serveRoleDecode)
	return []serveRole{
		{Name: serveRolePrefill, Replicas: prefillReplicas, PodGroupSize: pPods, EngineRole: serveRolePrefill, Port: enginePort, TPSize: pTP, PPSize: pPP},
		{Name: serveRoleDecode, Replicas: decodeReplicas, PodGroupSize: dPods, EngineRole: serveRoleDecode, Port: enginePort, TPSize: dTP, PPSize: dPP},
	}
}

func sglangTransferBackend(evt changeEvent, role string) string {
	args, _ := evt.argsForRole(role)
	if v := strings.TrimSpace(args["disaggregation-transfer-backend"]); v != "" {
		return strings.ToLower(v)
	}
	return sglangTransferNIXL
}

func validateSGLangExtraArgs(role string, extra []string) error {
	for _, raw := range extra {
		arg := strings.TrimSpace(raw)
		flag := strings.SplitN(arg, "=", 2)[0]
		flag = strings.TrimLeft(flag, "-")
		if flag == "tp-size" || flag == "pp-size" || flag == "disaggregation-transfer-backend" || flag == "disaggregation-mode" || flag == "disaggregation-bootstrap-port" || flag == "nnodes" || flag == "node-rank" || flag == "dist-init-addr" || flag == "port" || flag == "host" || flag == "served-model-name" || flag == "enable-hierarchical-cache" || strings.HasPrefix(flag, "hicache-") || flag == "disaggregation-decode-enable-offload-kvcache" || flag == "disaggregation-decode-allocation-policy" {
			return fmt.Errorf("controller: SGLang %s flag --%s must be set through engine_args, not extra_args", role, flag)
		}
	}
	return nil
}

func validateSGLangNativePD(evt changeEvent) error {
	if !isSGLangNativePD(evt) {
		return nil
	}
	if evt.PrefillReplicas < 0 || evt.PrefillReplicas > 100 || evt.DecodeReplicas < 0 || evt.DecodeReplicas > 100 {
		return errors.New("controller: SGLang Prefill/Decode replica groups must be between 0 (default 1) and 100")
	}
	for _, role := range evt.RoleEngineArgs {
		if strings.EqualFold(role.Role, "worker") {
			return errors.New("controller: SGLang PD uses prefill/decode role overrides; worker role is not valid")
		}
	}
	roles := []string{serveRolePrefill, serveRoleDecode}
	for _, role := range roles {
		if _, _, _, err := sglangRoleParallelism(evt, role); err != nil {
			return err
		}
	}
	pBackend := sglangTransferBackend(evt, serveRolePrefill)
	dBackend := sglangTransferBackend(evt, serveRoleDecode)
	if pBackend != dBackend {
		return fmt.Errorf("controller: SGLang prefill/decode transfer backends differ (%q != %q)", pBackend, dBackend)
	}
	switch pBackend {
	case "nixl", "mooncake", "mooncake_tcp", "mori", "ascend":
	default:
		return fmt.Errorf("controller: unsupported SGLang PD transfer backend %q", pBackend)
	}
	_, prefillPP, _, err := sglangRoleParallelism(evt, serveRolePrefill)
	if err != nil {
		return err
	}
	_, decodePP, _, err := sglangRoleParallelism(evt, serveRoleDecode)
	if err != nil {
		return err
	}
	if decodePP != 1 {
		return errors.New("controller: current SGLang PD runtime requires decode pp-size=1")
	}
	if prefillPP > 1 && pBackend != "mooncake" {
		return errors.New("controller: current SGLang PD runtime supports prefill pp-size>1 only with the Mooncake transfer backend")
	}
	roleArgs := map[string]map[string]string{}
	for _, role := range roles {
		args, extra := evt.argsForRole(role)
		roleArgs[role] = args
		if err := validateSGLangExtraArgs(role, extra); err != nil {
			return err
		}
		for _, reserved := range []string{"nnodes", "node-rank", "dist-init-addr", "host", "served-model-name"} {
			if _, ok := args[reserved]; ok {
				return fmt.Errorf("controller: SGLang %s flag --%s is managed by the native PD controller", role, reserved)
			}
		}
		if raw := strings.TrimSpace(args["port"]); raw != "" && raw != strconv.Itoa(int(enginePort)) {
			return fmt.Errorf("controller: SGLang %s port is fixed at %d for native PD routing", role, enginePort)
		}
		if mode := strings.TrimSpace(args["disaggregation-mode"]); mode != "" && mode != role {
			return fmt.Errorf("controller: SGLang %s role cannot set --disaggregation-mode=%s", role, mode)
		}
		if raw := strings.TrimSpace(args["disaggregation-bootstrap-port"]); raw != "" {
			if role != serveRolePrefill {
				return errors.New("controller: disaggregation-bootstrap-port is a Prefill-only flag")
			}
			port, err := strconv.Atoi(raw)
			if err != nil || port < 1 || port > 65535 {
				return fmt.Errorf("controller: invalid SGLang disaggregation bootstrap port %q", raw)
			}
		}
		if raw := strings.TrimSpace(args["hicache-storage-backend-extra-config"]); raw != "" {
			var cfg map[string]any
			if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
				return fmt.Errorf("controller: SGLang %s hicache-storage-backend-extra-config must be JSON: %w", role, err)
			}
		}
	}
	prefillCacheBackend := strings.TrimSpace(roleArgs[serveRolePrefill]["hicache-storage-backend"])
	decodeCacheBackend := strings.TrimSpace(roleArgs[serveRoleDecode]["hicache-storage-backend"])
	for role, backend := range map[string]string{serveRolePrefill: prefillCacheBackend, serveRoleDecode: decodeCacheBackend} {
		if backend != "" {
			switch backend {
			case "file", "fast_file", "mooncake", "hf3fs", "nixl", "aibrix", "dynamic":
			default:
				return fmt.Errorf("controller: unsupported SGLang HiCache L3 backend %q", backend)
			}
		}
		if backend != "" {
			if enabled, ok := roleArgs[role]["enable-hierarchical-cache"]; ok && (enabled == "flag:false" || enabled == "false" || enabled == "0") {
				return fmt.Errorf("controller: SGLang %s hicache-storage-backend requires --enable-hierarchical-cache", role)
			}
		}
	}
	if _, ok := roleArgs[serveRolePrefill]["disaggregation-decode-enable-offload-kvcache"]; ok {
		return errors.New("controller: disaggregation-decode-enable-offload-kvcache is a Decode-only flag")
	}
	decodeHiCache := false
	for flag := range roleArgs[serveRoleDecode] {
		if flag == "enable-hierarchical-cache" || strings.HasPrefix(flag, "hicache-") {
			decodeHiCache = true
			break
		}
	}
	decodeOffload := false
	if value, ok := roleArgs[serveRoleDecode]["disaggregation-decode-enable-offload-kvcache"]; ok && value != "flag:false" && value != "false" && value != "0" {
		decodeOffload = true
	}
	if decodeHiCache && (!decodeOffload || decodeCacheBackend == "" || prefillCacheBackend == "" || decodeCacheBackend != prefillCacheBackend) {
		return errors.New("controller: Decode HiCache requires --disaggregation-decode-enable-offload-kvcache and the same hicache-storage-backend configured on Prefill and Decode")
	}
	if decodeOffload && !decodeHiCache {
		return errors.New("controller: --disaggregation-decode-enable-offload-kvcache requires HiCache storage backend on both Prefill and Decode")
	}
	if decodeHiCache {
		policy := strings.TrimSpace(roleArgs[serveRoleDecode]["disaggregation-decode-allocation-policy"])
		if policy == "prefill_start" || policy == "prefill_complete" {
			return errors.New("controller: current SGLang decode allocation policy does not support Decode HiCache")
		}
	}
	return validateSGLangRouterArgs(evt.SGLangRouterArgs)
}

func validateSGLangRouterArgs(args []string) error {
	reserved := map[string]bool{"--model-id": true, "--host": true, "--port": true, "--service-discovery": true, "--service-discovery-namespace": true, "--prefill-selector": true, "--decode-selector": true, "--worker-urls": true}
	seenPolicy := false
	policy := "power_of_two"
	noTokenizer := false
	for i, arg := range args {
		flag := strings.SplitN(strings.TrimSpace(arg), "=", 2)[0]
		if reserved[flag] {
			return fmt.Errorf("controller: SGLang router argument %q overrides a controller-managed flag", arg)
		}
		if flag == "--no-tokenizer" {
			noTokenizer = true
		}
		if flag == "--policy" {
			if seenPolicy {
				return errors.New("controller: SGLang Router --policy may be specified only once")
			}
			seenPolicy = true
			if strings.Contains(arg, "=") {
				policy = strings.TrimSpace(strings.SplitN(arg, "=", 2)[1])
				if policy == "" {
					return errors.New("controller: SGLang Router --policy requires a value")
				}
			} else if i+1 >= len(args) || strings.HasPrefix(args[i+1], "--") {
				return errors.New("controller: SGLang Router --policy requires a value")
			} else {
				policy = strings.TrimSpace(args[i+1])
			}
		}
	}
	if noTokenizer && policy != "power_of_two" && policy != "session_aware" {
		return errors.New("controller: SGLang Router --no-tokenizer is supported only with power_of_two or session_aware policy")
	}
	if routerArgValue(args, "--cache-prefix-provider") == "indexer" {
		if policy != "cache_aware" {
			return errors.New("controller: external KV indexer requires cache_aware policy")
		}
		if routerArgValue(args, "--kv-indexer-endpoint") == "" {
			return errors.New("controller: --cache-prefix-provider indexer requires --kv-indexer-endpoint")
		}
		if routerArgValue(args, "--kv-peer-selector") != "" {
			return errors.New("controller: --kv-peer-selector cannot be combined with external KV indexer provider")
		}
	}
	if routerArgValue(args, "--kv-peer-selector") != "" && policy != "cache_aware" {
		return errors.New("controller: --kv-peer-selector requires cache_aware policy")
	}
	return nil
}

func hasRouterFlag(args []string, name string) bool {
	for _, arg := range args {
		if strings.SplitN(strings.TrimSpace(arg), "=", 2)[0] == name {
			return true
		}
	}
	return false
}

func routerArgValue(args []string, name string) string {
	for i := 0; i < len(args); i++ {
		if strings.HasPrefix(args[i], name+"=") {
			return strings.TrimSpace(strings.TrimPrefix(args[i], name+"="))
		}
		if args[i] == name && i+1 < len(args) {
			return strings.TrimSpace(args[i+1])
		}
	}
	return ""
}

func (r *k8sReconciler) applySGLangPD(
	ctx context.Context,
	evt changeEvent,
) error {
	effective := evt

	if r.mooncake.Enabled {
		if err := r.mooncake.validate(); err != nil {
			return err
		}

		for _, roleName := range []string{
			serveRolePrefill,
			serveRoleDecode,
		} {
			var err error
			effective, err = r.configureSGLangMooncakeEvent(
				effective,
				serveRole{Name: roleName},
			)
			if err != nil {
				return err
			}
		}
	}

	if err := validateSGLangNativePD(effective); err != nil {
		return err
	}

	if err := r.validateMooncakeForSGLang(effective); err != nil {
		return err
	}

	if err := validateSGLangRouterArgs(
		append(
			append([]string(nil), r.sglangRouterArgs...),
			effective.SGLangRouterArgs...,
		),
	); err != nil {
		return err
	}

	roles := sglangPDServeRoles(effective)

	for _, role := range roles {
		if role.PodGroupSize < 1 {
			return fmt.Errorf(
				"controller: invalid SGLang %s pod group size",
				role.Name,
			)
		}

		if err := r.applySGLangRole(ctx, effective, role); err != nil {
			return err
		}
	}

	if err := r.applySGLangRouterRBAC(ctx, effective); err != nil {
		return err
	}
	return r.applySGLangRouter(ctx, effective)
}

func (r *k8sReconciler) applySGLangRole(ctx context.Context, evt changeEvent, role serveRole) error {
	setName := sglangStatefulSetName(evt, role.Name)
	headlessName := sglangHeadlessServiceName(evt, role.Name)
	labels := map[string]string{
		"app.kubernetes.io/managed-by": "taas-controller",
		labelServiceID:                 evt.ServiceID,
		"app":                          evt.Name,
		"go-taas.com/component":        sglangEngineComponent,
		"go-taas.com/role":             role.Name,
	}
	podSpec, annotations := r.buildPodTemplate(ctx, evt, role)
	if role.Name == serveRolePrefill {
		bootstrap := sglangBootstrapPort
		if raw := strings.TrimSpace(mustRoleArgs(evt, role.Name)["disaggregation-bootstrap-port"]); raw != "" {
			v, err := strconv.ParseInt(raw, 10, 32)
			if err != nil {
				return fmt.Errorf("invalid bootstrap value %d: %w", v, err)
			}
			bootstrap = int32(v)

		}
		if annotations == nil {
			annotations = map[string]string{}
		}
		annotations["sglang.ai/bootstrap-port"] = strconv.Itoa(int(bootstrap))
		podSpec.Containers[0].Ports = append(podSpec.Containers[0].Ports, corev1.ContainerPort{Name: "bootstrap", ContainerPort: bootstrap})

	}
	podLabels := cloneStringMap(labels)
	template := corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: podLabels, Annotations: cloneStringMap(annotations)}, Spec: podSpec}
	templateBytes, err := json.Marshal(template)
	if err != nil {
		return fmt.Errorf("controller: hash SGLang %s pod template: %w", role.Name, err)
	}
	templateHash := fmt.Sprintf("%x", sha256.Sum256(templateBytes))
	if template.Annotations == nil {
		template.Annotations = map[string]string{}
	}
	template.Annotations[sglangPodTemplateHashAnnotation] = templateHash
	// The headless service exists only for stable per-rank DNS. Its labels
	// intentionally omit role=prefill/decode so sgl-router does not register
	// every rank as an independent engine.
	headless := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: headlessName, Namespace: r.namespace, Labels: map[string]string{"app.kubernetes.io/managed-by": "taas-controller", labelServiceID: evt.ServiceID, "app": evt.Name, "go-taas.com/component": "headless"}}, Spec: corev1.ServiceSpec{ClusterIP: corev1.ClusterIPNone, PublishNotReadyAddresses: true, Selector: map[string]string{"app": evt.Name, labelServiceID: evt.ServiceID, "go-taas.com/component": sglangEngineComponent, "go-taas.com/role": role.Name}, Ports: []corev1.ServicePort{{Name: "http", Port: enginePort, TargetPort: intstr.FromInt32(enginePort)}}}}
	if err := r.applySGLangService(ctx, headless); err != nil {
		return fmt.Errorf("controller: apply SGLang %s headless Service: %w", role.Name, err)
	}
	// Each logical replica group gets one discovery Service selecting only
	// its rank-0 pod. EndpointSlice discovery therefore sees one URL per
	// distributed engine group, never one URL per TP/PP rank.
	for replica := int32(0); replica < role.Replicas; replica++ {
		leaderOrdinal := replica * role.PodGroupSize
		name := sglangLeaderServiceName(evt, role.Name, replica)
		serviceLabels := cloneStringMap(labels)
		serviceLabels["go-taas.com/discovery"] = "sglang-router"
		svc := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: r.namespace, Labels: serviceLabels, Annotations: map[string]string{}}, Spec: corev1.ServiceSpec{Selector: map[string]string{"statefulset.kubernetes.io/pod-name": setName + "-" + strconv.Itoa(int(leaderOrdinal))}, Ports: []corev1.ServicePort{{Name: "http", Port: enginePort, TargetPort: intstr.FromInt32(enginePort)}}}}
		if err := r.applySGLangService(ctx, svc); err != nil {
			return fmt.Errorf("controller: apply SGLang %s leader Service: %w", role.Name, err)
		}
	}
	set := &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{Name: setName, Namespace: r.namespace, Labels: cloneStringMap(labels)},
		Spec: appsv1.StatefulSetSpec{
			ServiceName:         headlessName,
			Replicas:            ptr(role.Replicas * role.PodGroupSize),
			PodManagementPolicy: appsv1.ParallelPodManagement,
			UpdateStrategy:      appsv1.StatefulSetUpdateStrategy{Type: appsv1.OnDeleteStatefulSetStrategyType},
			Selector:            &metav1.LabelSelector{MatchLabels: cloneStringMap(labels)},
			Template:            template,
		},
	}
	wanted := map[string]bool{}
	for replica := int32(0); replica < role.Replicas; replica++ {
		wanted[sglangLeaderServiceName(evt, role.Name, replica)] = true
	}
	selector := labelServiceID + "=" + evt.ServiceID + ",go-taas.com/discovery=sglang-router,go-taas.com/role=" + role.Name
	services, err := r.clientset.CoreV1().Services(r.namespace).List(ctx, metav1.ListOptions{LabelSelector: selector})
	if err != nil {
		return fmt.Errorf("controller: list stale SGLang %s discovery Services: %w", role.Name, err)
	}
	for i := range services.Items {
		if !wanted[services.Items[i].Name] {
			if err := r.drainSGLangDiscoveryService(ctx, evt, role, services.Items[i].Name); err != nil {
				return fmt.Errorf("controller: drain SGLang %s Engine Group discovery Service %s: %w", role.Name, services.Items[i].Name, err)
			}
		}
	}
	if err := r.createOrUpdateStatefulSet(ctx, set); err != nil {
		return fmt.Errorf("controller: apply SGLang %s StatefulSet: %w", role.Name, err)
	}
	return r.restartStaleSGLangGroups(ctx, evt, role, setName, labels, templateHash)
}

// restartStaleSGLangGroups uses StatefulSet OnDelete semantics and restarts
// every stale logical Engine Group as a unit. Deleting individual TP/PP ranks
// during a rolling update can strand NCCL/collective workers on mixed revisions.
func (r *k8sReconciler) restartStaleSGLangGroups(ctx context.Context, evt changeEvent, role serveRole, setName string, selector map[string]string, desiredHash string) error {
	pods, err := r.clientset.CoreV1().Pods(r.namespace).List(ctx, metav1.ListOptions{LabelSelector: labels.Set(selector).AsSelector().String()})
	if err != nil {
		return fmt.Errorf("controller: list SGLang %s pods for group rollout: %w", role.Name, err)
	}
	staleGroups := map[int]bool{}
	prefix := setName + "-"
	desiredPods := role.Replicas * role.PodGroupSize
	for i := range pods.Items {
		pod := &pods.Items[i]
		if pod.DeletionTimestamp != nil || !strings.HasPrefix(pod.Name, prefix) {
			continue
		}
		ordinal, err := strconv.Atoi(strings.TrimPrefix(pod.Name, prefix))
		if err != nil {
			return fmt.Errorf("controller: parse SGLang pod ordinal %s: %w", pod.Name, err)
		}
		if int64(ordinal) >= int64(desiredPods) {
			continue
		}
		if pod.Annotations[sglangPodTemplateHashAnnotation] != desiredHash {
			staleGroups[ordinal/int(role.PodGroupSize)] = true
		}
	}
	if len(staleGroups) == 0 {
		return nil
	}
	for i := range pods.Items {
		pod := &pods.Items[i]
		if pod.DeletionTimestamp != nil || !strings.HasPrefix(pod.Name, prefix) {
			continue
		}
		ordinal, err := strconv.Atoi(strings.TrimPrefix(pod.Name, prefix))
		if err != nil {
			return fmt.Errorf("controller: parse SGLang pod ordinal %s: %w", pod.Name, err)
		}

		if int64(ordinal) >= int64(desiredPods) || !staleGroups[ordinal/int(role.PodGroupSize)] {
			continue
		}
		if err := r.clientset.CoreV1().Pods(r.namespace).Delete(ctx, pod.Name, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("controller: restart SGLang %s Engine Group pod %s: %w", role.Name, pod.Name, err)
		}
	}
	logger.S().Infow("controller: restarted stale SGLang Engine Groups as atomic rank sets", "service_id", evt.ServiceID, "role", role.Name, "groups", len(staleGroups))
	return nil
}

func mustRoleArgs(evt changeEvent, role string) map[string]string {
	args, _ := evt.argsForRole(role)
	return args
}

func sglangLeaderServiceName(evt changeEvent, role string, replica int32) string {
	return dnsNameWithSuffix(evt.Name, fmt.Sprintf("-sgl-%s-g%d", role, replica))
}

func (r *k8sReconciler) applySGLangRouterRBAC(ctx context.Context, evt changeEvent) error {
	name := sglangRouterSAName(evt)
	labels := map[string]string{"app.kubernetes.io/managed-by": "taas-controller", labelServiceID: evt.ServiceID, "app": evt.Name}
	sa := &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: r.namespace, Labels: cloneStringMap(labels)}}
	if _, err := r.clientset.CoreV1().ServiceAccounts(r.namespace).Create(ctx, sa, metav1.CreateOptions{}); err != nil {
		if !apierrors.IsAlreadyExists(err) {
			return err
		}
		existing, getErr := r.clientset.CoreV1().ServiceAccounts(r.namespace).Get(ctx, name, metav1.GetOptions{})
		if getErr != nil {
			return getErr
		}
		if !ownedByService(existing.Labels, evt.ServiceID) {
			return fmt.Errorf("ServiceAccount %s is not owned by this service", name)
		}
	}
	role := &rbacv1.Role{ObjectMeta: metav1.ObjectMeta{Name: sglangRouterRoleName(evt), Namespace: r.namespace, Labels: cloneStringMap(labels)}, Rules: []rbacv1.PolicyRule{
		{APIGroups: []string{""}, Resources: []string{"pods", "services", "endpoints"}, Verbs: []string{"get", "list", "watch"}},
		{APIGroups: []string{"discovery.k8s.io"}, Resources: []string{"endpointslices"}, Verbs: []string{"get", "list", "watch"}},
	}}
	if _, err := r.clientset.RbacV1().Roles(r.namespace).Create(ctx, role, metav1.CreateOptions{}); err != nil {
		if !apierrors.IsAlreadyExists(err) {
			return err
		}
		existing, getErr := r.clientset.RbacV1().Roles(r.namespace).Get(ctx, role.Name, metav1.GetOptions{})
		if getErr != nil {
			return getErr
		}
		if !ownedByService(existing.Labels, evt.ServiceID) {
			return fmt.Errorf("role %s is not owned by this service", role.Name)
		}
		patch, _ := json.Marshal(map[string]any{"rules": role.Rules})
		if _, err = r.clientset.RbacV1().Roles(r.namespace).Patch(ctx, role.Name, types.StrategicMergePatchType, patch, metav1.PatchOptions{}); err != nil {
			return err
		}
	}
	binding := &rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Name: sglangRouterRoleName(evt), Namespace: r.namespace, Labels: cloneStringMap(labels)}, Subjects: []rbacv1.Subject{{Kind: "ServiceAccount", Name: name, Namespace: r.namespace}}, RoleRef: rbacv1.RoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "Role", Name: role.Name}}
	if _, err := r.clientset.RbacV1().RoleBindings(r.namespace).Create(ctx, binding, metav1.CreateOptions{}); err != nil {
		if !apierrors.IsAlreadyExists(err) {
			return err
		}
		existing, getErr := r.clientset.RbacV1().RoleBindings(r.namespace).Get(ctx, binding.Name, metav1.GetOptions{})
		if getErr != nil {
			return getErr
		}
		if !ownedByService(existing.Labels, evt.ServiceID) {
			return fmt.Errorf("RoleBinding %s is not owned by this service", binding.Name)
		}
		patch, _ := json.Marshal(map[string]any{"subjects": binding.Subjects})
		if _, err = r.clientset.RbacV1().RoleBindings(r.namespace).Patch(ctx, binding.Name, types.StrategicMergePatchType, patch, metav1.PatchOptions{}); err != nil {
			return err
		}
	}
	return nil
}

func (r *k8sReconciler) applySGLangRouter(ctx context.Context, evt changeEvent) error {
	labels := map[string]string{"app.kubernetes.io/managed-by": "taas-controller", labelServiceID: evt.ServiceID, "app": evt.Name, "go-taas.com/component": sglangRouterComponent}
	modelID := servedModelName(evt)
	routerExtraArgs := append(append([]string(nil), r.sglangRouterArgs...), evt.SGLangRouterArgs...)
	policy := routerArgValue(routerExtraArgs, "--policy")
	if policy == "" {
		policy = "power_of_two"
	}
	args := []string{"--model-id", modelID, "--host", "0.0.0.0", "--port", strconv.Itoa(int(sglangRouterPort)), "--service-discovery", "--service-discovery-namespace", r.namespace, "--prefill-selector", "app=" + evt.Name + ",go-taas.com/role=prefill,go-taas.com/component=engine", "--decode-selector", "app=" + evt.Name + ",go-taas.com/role=decode,go-taas.com/component=engine"}
	if (policy == "power_of_two" || policy == "session_aware") && routerArgValue(routerExtraArgs, "--tokenizer-path") == "" && !hasRouterFlag(routerExtraArgs, "--no-tokenizer") {
		args = append(args, "--no-tokenizer")
	}
	if routerArgValue(routerExtraArgs, "--policy") == "" {
		args = append(args, "--policy", policy)
	}
	for _, arg := range routerExtraArgs {
		args = append(args, strings.ReplaceAll(arg, "{{router_service}}", sglangRouterServiceName(evt)))
	}
	image := strings.TrimSpace(evt.SGLangRouterImage)
	if image == "" {
		image = strings.TrimSpace(r.sglangRouterImage)
	}
	if image == "" {
		image = "lmsysorg/sgl-router:latest"
	}
	container := corev1.Container{Name: "router", Image: image, Command: []string{"sgl-router"}, Args: args, Ports: []corev1.ContainerPort{{Name: "http", ContainerPort: sglangRouterPort}}, Resources: corev1.ResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceCPU: resourceQuantity("250m"), corev1.ResourceMemory: resourceQuantity("256Mi")}, Limits: corev1.ResourceList{corev1.ResourceCPU: resourceQuantity("2"), corev1.ResourceMemory: resourceQuantity("2Gi")}}, ReadinessProbe: &corev1.Probe{ProbeHandler: corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{Path: "/readyz", Port: intstr.FromInt32(sglangRouterPort)}}, InitialDelaySeconds: 5, PeriodSeconds: 3, TimeoutSeconds: 2, FailureThreshold: 10}, LivenessProbe: &corev1.Probe{ProbeHandler: corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{Path: "/healthz", Port: intstr.FromInt32(sglangRouterPort)}}, InitialDelaySeconds: 10, PeriodSeconds: 10, TimeoutSeconds: 2}}
	dep := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: sglangRouterDeploymentName(evt), Namespace: r.namespace, Labels: cloneStringMap(labels)}, Spec: appsv1.DeploymentSpec{Replicas: ptr(int32(2)), Selector: &metav1.LabelSelector{MatchLabels: cloneStringMap(labels)}, Template: corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: cloneStringMap(labels)}, Spec: corev1.PodSpec{ServiceAccountName: sglangRouterSAName(evt), Containers: []corev1.Container{container}}}}}
	if existing, err := r.clientset.AppsV1().Deployments(r.namespace).Get(ctx, dep.Name, metav1.GetOptions{}); err == nil && !ownedByService(existing.Labels, evt.ServiceID) {
		return fmt.Errorf("controller: SGLang Router Deployment %s is not owned by this service", dep.Name)
	} else if err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	if err := r.createOrUpdateDeployment(ctx, dep); err != nil {
		return fmt.Errorf("controller: apply SGLang Router Deployment: %w", err)
	}
	svc := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: sglangRouterServiceName(evt), Namespace: r.namespace, Labels: map[string]string{"app.kubernetes.io/managed-by": "taas-controller", labelServiceID: evt.ServiceID, "app": evt.Name, "go-taas.com/component": sglangRouterComponent}}, Spec: corev1.ServiceSpec{Selector: cloneStringMap(labels), Ports: []corev1.ServicePort{{Name: "http", Port: 80, TargetPort: intstr.FromInt32(sglangRouterPort)}}}}
	return r.applySGLangService(ctx, svc)
}

// applySGLangFrontendService switches the stable TaaS service endpoint to
// the Router only after all Engine Groups and the Router itself are ready.
// The internal Router Service is separate so warm-up does not interrupt an
// existing Deployment or KServe backend.
func (r *k8sReconciler) applySGLangFrontendService(ctx context.Context, evt changeEvent) error {
	labels := resourceLabels(evt)
	labels["app"] = evt.Name
	labels["go-taas.com/component"] = sglangRouterComponent
	selector := map[string]string{"app": evt.Name, labelServiceID: evt.ServiceID, "go-taas.com/component": sglangRouterComponent}
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: sglangFrontendServiceName(evt), Namespace: r.namespace, Labels: labels},
		Spec:       corev1.ServiceSpec{Selector: selector, Ports: []corev1.ServicePort{{Name: "http", Port: 80, TargetPort: intstr.FromInt32(sglangRouterPort)}}},
	}
	return r.applySGLangService(ctx, svc)
}

func resourceQuantity(raw string) resource.Quantity { return resource.MustParse(raw) }

func cloneStringMap(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func ownedByService(labels map[string]string, serviceID string) bool {
	if !managedByController(labels) && labels[labelServiceID] == "" {
		return false
	}
	return !ownedByOtherService(labels, serviceID)
}

func (r *k8sReconciler) createOrUpdateStatefulSet(ctx context.Context, set *appsv1.StatefulSet) error {
	sets := r.clientset.AppsV1().StatefulSets(r.namespace)
	_, err := sets.Create(ctx, set, metav1.CreateOptions{})
	if err == nil {
		return nil
	}
	if !apierrors.IsAlreadyExists(err) {
		return err
	}
	existing, err := sets.Get(ctx, set.Name, metav1.GetOptions{})
	if err != nil {
		return err
	}
	if !ownedByService(existing.Labels, set.Labels[labelServiceID]) {
		return fmt.Errorf("StatefulSet %s is not owned by this service", set.Name)
	}
	patch, err := json.Marshal(map[string]any{"spec": set.Spec})
	if err != nil {
		return err
	}
	_, err = sets.Patch(ctx, set.Name, types.StrategicMergePatchType, patch, metav1.PatchOptions{})
	return err
}

func (r *k8sReconciler) applySGLangService(ctx context.Context, svc *corev1.Service) error {
	services := r.clientset.CoreV1().Services(r.namespace)
	_, err := services.Create(ctx, svc, metav1.CreateOptions{})
	if err == nil {
		return nil
	}
	if !apierrors.IsAlreadyExists(err) {
		return err
	}
	existing, err := services.Get(ctx, svc.Name, metav1.GetOptions{})
	if err != nil {
		return err
	}
	if !ownedByService(existing.Labels, svc.Labels[labelServiceID]) {
		return fmt.Errorf("service %s is not owned by this service", svc.Name)
	}
	metadata := map[string]any{"labels": svc.Labels}
	if svc.Annotations != nil {
		metadata["annotations"] = svc.Annotations
	}
	patch, err := json.Marshal(map[string]any{"metadata": metadata, "spec": map[string]any{"selector": svc.Spec.Selector, "ports": svc.Spec.Ports, "publishNotReadyAddresses": svc.Spec.PublishNotReadyAddresses}})
	if err != nil {
		return err
	}
	_, err = services.Patch(ctx, svc.Name, types.StrategicMergePatchType, patch, metav1.PatchOptions{})
	return err
}

func (r *k8sReconciler) sglangRoleStatus(ctx context.Context, evt changeEvent) (map[string]roleAutoscalingStatus, error) {
	out := make(map[string]roleAutoscalingStatus, 2)
	for _, role := range sglangPDServeRoles(evt) {
		status := roleAutoscalingStatus{
			DesiredGroups: role.Replicas,
			DesiredPods:   role.Replicas * role.PodGroupSize,
		}
		set, err := r.clientset.AppsV1().StatefulSets(r.namespace).Get(ctx, sglangStatefulSetName(evt, role.Name), metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			out[role.Name] = status
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("controller: get SGLang %s StatefulSet status: %w", role.Name, err)
		}
		status.DesiredPods = set.Status.Replicas
		if set.Spec.Replicas != nil {
			status.DesiredPods = *set.Spec.Replicas
		}
		status.ReadyPods = set.Status.ReadyReplicas
		status.UpdatedPods = set.Status.UpdatedReplicas
		// A logical Engine Group is ready only when its rank-0 discovery
		// endpoint is published. Dividing ReadyReplicas by PodGroupSize can
		// overcount when Kubernetes reports ready ranks from different groups.
		for replica := int32(0); replica < role.Replicas; replica++ {
			endpointName := sglangLeaderServiceName(evt, role.Name, replica)
			endpoints, endpointErr := r.clientset.CoreV1().Endpoints(r.namespace).Get(ctx, endpointName, metav1.GetOptions{})
			if apierrors.IsNotFound(endpointErr) {
				continue
			}
			if endpointErr != nil {
				return nil, fmt.Errorf("controller: get SGLang %s Engine Group %d endpoint: %w", role.Name, replica, endpointErr)
			}
			if r.sglangLeaderEndpointReady(ctx, endpoints) {
				status.ReadyGroups++
			}
		}
		out[role.Name] = status
	}
	return out, nil
}

func (r *k8sReconciler) awaitSGLangRouterReady(ctx context.Context, evt changeEvent) error {
	ctx, cancel := context.WithTimeout(ctx, engineReadyTimeout)
	defer cancel()
	ticker := time.NewTicker(engineProbeInterval)
	defer ticker.Stop()
	selector := "app=" + evt.Name + ",go-taas.com/component=" + sglangRouterComponent + "," + labelServiceID + "=" + evt.ServiceID
	for {
		groupsReady, groupErr := r.allSGLangLeaderEndpointsReady(ctx, evt)
		if groupErr != nil {
			return fmt.Errorf("controller: inspect SGLang PD leader endpoints: %w", groupErr)
		}
		if !groupsReady {
			if ctx.Err() != nil {
				return fmt.Errorf("controller: SGLang PD worker groups for %s did not become ready: %w", evt.Name, ctx.Err())
			}
			select {
			case <-ctx.Done():
				return fmt.Errorf("controller: SGLang PD worker groups for %s did not become ready: %w", evt.Name, ctx.Err())
			case <-ticker.C:
			}
			continue
		}
		pods, err := r.clientset.CoreV1().Pods(r.namespace).List(ctx, metav1.ListOptions{LabelSelector: selector})
		if err != nil {
			return fmt.Errorf("controller: list SGLang Router pods: %w", err)
		}
		ready := 0
		for i := range pods.Items {
			p := &pods.Items[i]
			if p.DeletionTimestamp != nil || p.Status.PodIP == "" {
				continue
			}
			if routerHTTPReady(ctx, p.Status.PodIP, int(sglangRouterPort)) {
				ready++
			}
		}
		if ready > 0 {
			return nil
		}
		if ctx.Err() != nil {
			return fmt.Errorf("controller: SGLang Router for %s did not become ready: %w", evt.Name, ctx.Err())
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("controller: SGLang Router for %s did not become ready: %w", evt.Name, ctx.Err())
		case <-ticker.C:
		}
	}
}

func (r *k8sReconciler) allSGLangLeaderEndpointsReady(ctx context.Context, evt changeEvent) (bool, error) {
	for _, role := range sglangPDServeRoles(evt) {
		for replica := int32(0); replica < role.Replicas; replica++ {
			name := sglangLeaderServiceName(evt, role.Name, replica)
			endpoints, err := r.clientset.CoreV1().Endpoints(r.namespace).Get(ctx, name, metav1.GetOptions{})
			if apierrors.IsNotFound(err) {
				return false, nil
			}
			if err != nil {
				return false, err
			}
			if !r.sglangLeaderEndpointReady(ctx, endpoints) {
				return false, nil
			}
		}
	}
	return true, nil
}

// sglangLeaderEndpointReady verifies the actual engine health of a logical
// Engine Group's rank-0 endpoint. Kubernetes may publish an endpoint as soon
// as its Pod is Ready; that alone does not prove SGLang has loaded the model
// or joined its distributed group. The rank-0 HTTP health endpoint is the
// serving contract used by the Router.
func (r *k8sReconciler) sglangLeaderEndpointReady(ctx context.Context, endpoints *corev1.Endpoints) bool {
	for _, subset := range endpoints.Subsets {
		for _, address := range subset.Addresses {
			if address.IP != "" && r.probeEngine(ctx, address.IP, int(enginePort)) {
				return true
			}
		}
	}
	return false
}

func routerHTTPReady(ctx context.Context, host string, port int) bool {
	client := &http.Client{Timeout: 2 * time.Second}
	for _, path := range []string{"/readyz", "/readiness"} {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://%s:%d%s", host, port, path), nil)
		if err != nil {
			continue
		}
		resp, err := client.Do(req)
		if err != nil {
			continue
		}
		_ = resp.Body.Close()
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			return true
		}
	}
	return false
}

func (r *k8sReconciler) deleteSGLangRouterRBAC(ctx context.Context, evt changeEvent) error {
	name := sglangRouterSAName(evt)
	var errs []error
	if obj, err := r.clientset.RbacV1().RoleBindings(r.namespace).Get(ctx, sglangRouterRoleName(evt), metav1.GetOptions{}); err == nil && ownedByService(obj.Labels, evt.ServiceID) {
		if err := r.clientset.RbacV1().RoleBindings(r.namespace).Delete(ctx, sglangRouterRoleName(evt), metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
			errs = append(errs, err)
		}
	} else if err != nil && !apierrors.IsNotFound(err) {
		errs = append(errs, err)
	}
	if obj, err := r.clientset.RbacV1().Roles(r.namespace).Get(ctx, sglangRouterRoleName(evt), metav1.GetOptions{}); err == nil && ownedByService(obj.Labels, evt.ServiceID) {
		if err := r.clientset.RbacV1().Roles(r.namespace).Delete(ctx, sglangRouterRoleName(evt), metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
			errs = append(errs, err)
		}
	} else if err != nil && !apierrors.IsNotFound(err) {
		errs = append(errs, err)
	}
	if obj, err := r.clientset.CoreV1().ServiceAccounts(r.namespace).Get(ctx, name, metav1.GetOptions{}); err == nil && ownedByService(obj.Labels, evt.ServiceID) {
		if err := r.clientset.CoreV1().ServiceAccounts(r.namespace).Delete(ctx, name, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
			errs = append(errs, err)
		}
	} else if err != nil && !apierrors.IsNotFound(err) {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// deleteSGLangPDResources removes only the native-SGLang resources owned by
// this service. It is called on topology/engine switches and during teardown.
func (r *k8sReconciler) deleteSGLangPDResources(ctx context.Context, evt changeEvent) error {
	selector := "app=" + evt.Name + "," + labelServiceID + "=" + evt.ServiceID
	var errs []error
	sets, err := r.clientset.AppsV1().StatefulSets(r.namespace).List(ctx, metav1.ListOptions{LabelSelector: selector})
	if err != nil {
		errs = append(errs, err)
	} else {
		for i := range sets.Items {
			if sets.Items[i].Labels["go-taas.com/component"] == sglangEngineComponent {
				if err := r.clientset.AppsV1().StatefulSets(r.namespace).Delete(ctx, sets.Items[i].Name, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
					errs = append(errs, err)
				}
			}
		}
	}
	deps, err := r.clientset.AppsV1().Deployments(r.namespace).List(ctx, metav1.ListOptions{LabelSelector: selector})
	if err != nil {
		errs = append(errs, err)
	} else {
		for i := range deps.Items {
			if deps.Items[i].Labels["go-taas.com/component"] == sglangRouterComponent {
				if err := r.clientset.AppsV1().Deployments(r.namespace).Delete(ctx, deps.Items[i].Name, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
					errs = append(errs, err)
				}
			}
		}
	}
	svcs, err := r.clientset.CoreV1().Services(r.namespace).List(ctx, metav1.ListOptions{LabelSelector: selector})
	if err != nil {
		errs = append(errs, err)
	} else {
		for i := range svcs.Items {
			component := svcs.Items[i].Labels["go-taas.com/component"]
			if component == "headless" || component == sglangRouterComponent || svcs.Items[i].Labels["go-taas.com/discovery"] == "sglang-router" {
				if err := r.clientset.CoreV1().Services(r.namespace).Delete(ctx, svcs.Items[i].Name, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
					errs = append(errs, err)
				}
			}
		}
	}
	if err := r.deleteSGLangRouterRBAC(ctx, evt); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// sglangReclaimTargets discovers native SGLang resources by service name so a
// new service that reuses the name cannot collide with StatefulSets, per-group
// discovery Services, or the Router's RBAC objects left by an old owner.
func (r *k8sReconciler) sglangReclaimTargets(ctx context.Context, evt changeEvent) ([]reclaimTarget, error) {
	var targets []reclaimTarget
	sets, err := r.clientset.AppsV1().StatefulSets(r.namespace).List(ctx, metav1.ListOptions{LabelSelector: "app=" + evt.Name})
	if err != nil {
		return nil, err
	}
	for i := range sets.Items {
		if sets.Items[i].Labels["go-taas.com/component"] != sglangEngineComponent {
			continue
		}
		name := sets.Items[i].Name
		targets = append(targets, r.reclaimTyped("StatefulSet", name,
			func(ctx context.Context) (*metav1.ObjectMeta, error) {
				obj, err := r.clientset.AppsV1().StatefulSets(r.namespace).Get(ctx, name, metav1.GetOptions{})
				if err != nil {
					return nil, err
				}
				return &obj.ObjectMeta, nil
			},
			func(ctx context.Context) error {
				return r.clientset.AppsV1().StatefulSets(r.namespace).Delete(ctx, name, metav1.DeleteOptions{})
			}))
	}
	svcs, err := r.clientset.CoreV1().Services(r.namespace).List(ctx, metav1.ListOptions{LabelSelector: "app=" + evt.Name})
	if err != nil {
		return nil, err
	}
	for i := range svcs.Items {
		obj := &svcs.Items[i]
		if obj.Labels["go-taas.com/component"] != "headless" && obj.Labels["go-taas.com/component"] != sglangRouterComponent && obj.Labels["go-taas.com/discovery"] != "sglang-router" {
			continue
		}
		name := obj.Name
		targets = append(targets, r.reclaimTyped("Service", name,
			func(ctx context.Context) (*metav1.ObjectMeta, error) {
				v, err := r.clientset.CoreV1().Services(r.namespace).Get(ctx, name, metav1.GetOptions{})
				if err != nil {
					return nil, err
				}
				return &v.ObjectMeta, nil
			},
			func(ctx context.Context) error {
				return r.clientset.CoreV1().Services(r.namespace).Delete(ctx, name, metav1.DeleteOptions{})
			}))
	}
	deps, err := r.clientset.AppsV1().Deployments(r.namespace).List(ctx, metav1.ListOptions{LabelSelector: "app=" + evt.Name})
	if err != nil {
		return nil, err
	}
	for i := range deps.Items {
		if deps.Items[i].Labels["go-taas.com/component"] != sglangRouterComponent {
			continue
		}
		name := deps.Items[i].Name
		targets = append(targets, r.reclaimTyped("Deployment", name,
			func(ctx context.Context) (*metav1.ObjectMeta, error) {
				v, err := r.clientset.AppsV1().Deployments(r.namespace).Get(ctx, name, metav1.GetOptions{})
				if err != nil {
					return nil, err
				}
				return &v.ObjectMeta, nil
			},
			func(ctx context.Context) error {
				return r.clientset.AppsV1().Deployments(r.namespace).Delete(ctx, name, metav1.DeleteOptions{})
			}))
	}
	// Router identity resources are namespaced and deterministic.
	for _, kind := range []string{"ServiceAccount", "Role", "RoleBinding"} {
		name := sglangRouterRoleName(evt)
		target := reclaimTarget{kind: kind, name: name}
		target.get = func(ctx context.Context) (map[string]string, bool, bool, error) {
			switch kind {
			case "ServiceAccount":
				obj, err := r.clientset.CoreV1().ServiceAccounts(r.namespace).Get(ctx, name, metav1.GetOptions{})
				if apierrors.IsNotFound(err) {
					return nil, false, false, nil
				}
				if err != nil {
					return nil, false, false, err
				}
				return obj.Labels, obj.DeletionTimestamp != nil, true, nil
			case "Role":
				obj, err := r.clientset.RbacV1().Roles(r.namespace).Get(ctx, name, metav1.GetOptions{})
				if apierrors.IsNotFound(err) {
					return nil, false, false, nil
				}
				if err != nil {
					return nil, false, false, err
				}
				return obj.Labels, obj.DeletionTimestamp != nil, true, nil
			default:
				obj, err := r.clientset.RbacV1().RoleBindings(r.namespace).Get(ctx, name, metav1.GetOptions{})
				if apierrors.IsNotFound(err) {
					return nil, false, false, nil
				}
				if err != nil {
					return nil, false, false, err
				}
				return obj.Labels, obj.DeletionTimestamp != nil, true, nil
			}
		}
		target.del = func(ctx context.Context) error {
			switch kind {
			case "ServiceAccount":
				return r.clientset.CoreV1().ServiceAccounts(r.namespace).Delete(ctx, name, metav1.DeleteOptions{})
			case "Role":
				return r.clientset.RbacV1().Roles(r.namespace).Delete(ctx, name, metav1.DeleteOptions{})
			default:
				return r.clientset.RbacV1().RoleBindings(r.namespace).Delete(ctx, name, metav1.DeleteOptions{})
			}
		}
		targets = append(targets, target)
	}
	return targets, nil
}
