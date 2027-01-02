package controller

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8sruntime "k8s.io/apimachinery/pkg/runtime"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

func sglangPDEvent() changeEvent {
	evt := testChangeEvent("upsert", "sglang-demo")
	evt.Image.Engine = "sglang"
	evt.Image.Reference = "lmsysorg/sglang:v0.5.22-cu130"
	evt.Topology = topologyPD
	evt.TensorParallelSize = 4
	evt.PipelineParallelSize = 1
	evt.GPUPerPod = 2
	evt.PrefillReplicas = 2
	evt.DecodeReplicas = 3
	evt.RoleEngineArgs = []roleEngineArgs{
		{Role: serveRolePrefill, EngineArgs: map[string]string{"tp-size": "8", "pp-size": "2", "disaggregation-transfer-backend": "mooncake"}},
		{Role: serveRoleDecode, EngineArgs: map[string]string{"tp-size": "4", "pp-size": "1", "disaggregation-transfer-backend": "mooncake"}},
	}
	return evt
}

func TestSGLangPDServeRolesUseIndependentTPPP(t *testing.T) {
	evt := sglangPDEvent()
	roles := serveRoles(evt)
	require.Len(t, roles, 2)
	assert.Equal(t, serveRolePrefill, roles[0].Name)
	assert.Equal(t, int32(8), roles[0].TPSize)
	assert.Equal(t, int32(2), roles[0].PPSize)
	assert.Equal(t, int32(8), roles[0].PodGroupSize, "16 GPU ranks / 2 GPUs per pod")
	assert.Equal(t, int32(2), roles[0].Replicas)
	assert.Equal(t, int32(4), roles[1].TPSize)
	assert.Equal(t, int32(1), roles[1].PPSize)
	assert.Equal(t, int32(2), roles[1].PodGroupSize, "4 GPU ranks / 2 GPUs per pod")
	assert.Equal(t, int32(3), roles[1].Replicas)
}

func TestSGLangPDValidation(t *testing.T) {
	t.Run("default nixl backend", func(t *testing.T) {
		evt := sglangPDEvent()
		for i := range evt.RoleEngineArgs {
			evt.RoleEngineArgs[i].EngineArgs["pp-size"] = "1"
			evt.RoleEngineArgs[i].EngineArgs["disaggregation-transfer-backend"] = "nixl"
		}
		require.NoError(t, validateSGLangNativePD(evt))
	})
	t.Run("backend must match", func(t *testing.T) {
		evt := sglangPDEvent()
		evt.RoleEngineArgs[0].EngineArgs["disaggregation-transfer-backend"] = "nixl"
		require.ErrorContains(t, validateSGLangNativePD(evt), "backends differ")
	})
	t.Run("decode pp is currently one", func(t *testing.T) {
		evt := sglangPDEvent()
		evt.RoleEngineArgs[1].EngineArgs["pp-size"] = "2"
		require.ErrorContains(t, validateSGLangNativePD(evt), "decode pp-size=1")
	})
	t.Run("prefill pp requires mooncake", func(t *testing.T) {
		evt := sglangPDEvent()
		evt.RoleEngineArgs[0].EngineArgs["disaggregation-transfer-backend"] = "nixl"
		evt.RoleEngineArgs[1].EngineArgs["disaggregation-transfer-backend"] = "nixl"
		require.ErrorContains(t, validateSGLangNativePD(evt), "prefill pp-size>1")
	})
	t.Run("decode HiCache requires async offload", func(t *testing.T) {
		evt := sglangPDEvent()
		evt.RoleEngineArgs[0].EngineArgs["hicache-storage-backend"] = "hf3fs"
		evt.RoleEngineArgs[1].EngineArgs["hicache-storage-backend"] = "hf3fs"
		require.ErrorContains(t, validateSGLangNativePD(evt), "disaggregation-decode-enable-offload-kvcache")
	})
	t.Run("bad extra config is rejected", func(t *testing.T) {
		evt := sglangPDEvent()
		evt.RoleEngineArgs[0].EngineArgs["hicache-storage-backend-extra-config"] = "not-json"
		require.ErrorContains(t, validateSGLangNativePD(evt), "must be JSON")
	})
	t.Run("controller owns distributed rendezvous flags", func(t *testing.T) {
		evt := sglangPDEvent()
		evt.RoleEngineArgs[0].EngineArgs["nnodes"] = "8"
		require.ErrorContains(t, validateSGLangNativePD(evt), "managed by the native PD controller")
	})
	t.Run("bootstrap port is prefill only", func(t *testing.T) {
		evt := sglangPDEvent()
		evt.RoleEngineArgs[1].EngineArgs["disaggregation-bootstrap-port"] = "8998"
		require.ErrorContains(t, validateSGLangNativePD(evt), "Prefill-only")
	})
	t.Run("worker role overrides are not valid for PD", func(t *testing.T) {
		evt := sglangPDEvent()
		evt.RoleEngineArgs = append(evt.RoleEngineArgs, roleEngineArgs{Role: "worker", EngineArgs: map[string]string{"tp-size": "8"}})
		require.ErrorContains(t, validateSGLangNativePD(evt), "worker role is not valid")
	})
	t.Run("topology flags must not be passed through extra args", func(t *testing.T) {
		evt := sglangPDEvent()
		evt.RoleEngineArgs[0].ExtraArgs = []string{"--tp-size=8"}
		require.ErrorContains(t, validateSGLangNativePD(evt), "engine_args, not extra_args")
	})
}

func TestSGLangEngineCommandUsesNativePDAndRoleParallelism(t *testing.T) {
	evt := sglangPDEvent()
	role := serveRoles(evt)[0]
	role.Namespace = reconcileNamespace
	cmd := engineCommand(evt, "/weights", "qwen/v1", "sglang-demo", role)
	require.Greater(t, len(cmd), 8)
	assert.Equal(t, "sh", cmd[0])
	script := cmd[2]
	assert.Contains(t, script, "rank=$((ordinal % 8))")
	assert.Contains(t, script, sglangStatefulSetName(evt, serveRolePrefill)+"-${group_start}")
	assert.Contains(t, script, sglangHeadlessServiceName(evt, serveRolePrefill))
	assert.Contains(t, script, reconcileNamespace+".svc.cluster.local")
	assert.Contains(t, cmd, "--tp-size")
	assert.Contains(t, cmd, "--pp-size")
	assert.Contains(t, cmd, "--disaggregation-mode")
	assert.Contains(t, cmd, "prefill")
	assert.Contains(t, cmd, "--disaggregation-transfer-backend")
	assert.Contains(t, cmd, "mooncake")
	assert.Contains(t, cmd, "--disaggregation-bootstrap-port")
	assert.Contains(t, cmd, "8998")
}

func TestApplySGLangPDBuildsRoleStatefulSetsAndRouter(t *testing.T) {
	evt := sglangPDEvent()
	r := testReconciler()
	require.NoError(t, r.applySGLangPD(context.Background(), evt))

	sets, err := r.clientset.AppsV1().StatefulSets(reconcileNamespace).List(context.Background(), metav1.ListOptions{})
	require.NoError(t, err)
	require.Len(t, sets.Items, 2)
	var prefill, decode *appsv1.StatefulSet
	for i := range sets.Items {
		switch sets.Items[i].Labels["go-taas.com/role"] {
		case serveRolePrefill:
			prefill = &sets.Items[i]
		case serveRoleDecode:
			decode = &sets.Items[i]
		}
	}
	require.NotNil(t, prefill)
	require.NotNil(t, decode)
	require.NotNil(t, prefill.Spec.Replicas)
	require.NotNil(t, decode.Spec.Replicas)
	assert.Equal(t, int32(16), *prefill.Spec.Replicas, "2 prefill groups × 8 pods")
	assert.Equal(t, int32(6), *decode.Spec.Replicas, "3 decode groups × 2 pods")
	assert.Equal(t, appsv1.ParallelPodManagement, prefill.Spec.PodManagementPolicy)
	assert.Equal(t, appsv1.OnDeleteStatefulSetStrategyType, prefill.Spec.UpdateStrategy.Type, "rank sets are restarted atomically rather than rolling one rank at a time")

	services, err := r.clientset.CoreV1().Services(reconcileNamespace).List(context.Background(), metav1.ListOptions{})
	require.NoError(t, err)
	var discoveredPrefill, discoveredDecode int
	for _, svc := range services.Items {
		if svc.Labels["go-taas.com/discovery"] != "sglang-router" {
			continue
		}
		if svc.Labels["go-taas.com/role"] == serveRolePrefill {
			discoveredPrefill++
		}
		if svc.Labels["go-taas.com/role"] == serveRoleDecode {
			discoveredDecode++
		}
	}
	assert.Equal(t, 2, discoveredPrefill, "one Router endpoint per prefill replica group")
	assert.Equal(t, 3, discoveredDecode, "one Router endpoint per decode replica group")

	router, err := r.clientset.AppsV1().Deployments(reconcileNamespace).Get(context.Background(), sglangRouterDeploymentName(evt), metav1.GetOptions{})
	require.NoError(t, err)
	require.Len(t, router.Spec.Template.Spec.Containers, 1)
	assert.Equal(t, "sgl-router", router.Spec.Template.Spec.Containers[0].Command[0])
	assert.Equal(t, "lmsysorg/sgl-router:latest", router.Spec.Template.Spec.Containers[0].Image)
	assert.Contains(t, router.Spec.Template.Spec.Containers[0].Args, "--service-discovery")
	assert.Contains(t, router.Spec.Template.Spec.Containers[0].Args, "--prefill-selector")
	assert.Contains(t, router.Spec.Template.Spec.Containers[0].Args, "--decode-selector")

	_, err = r.clientset.RbacV1().Roles(reconcileNamespace).Get(context.Background(), sglangRouterRoleName(evt), metav1.GetOptions{})
	require.NoError(t, err)
	_, err = r.clientset.RbacV1().RoleBindings(reconcileNamespace).Get(context.Background(), sglangRouterRoleName(evt), metav1.GetOptions{})
	require.NoError(t, err)
}

func TestSGLangFrontendServiceSwitchesOnlyAfterRouterWarmup(t *testing.T) {
	evt := sglangPDEvent()
	r := testReconciler()
	require.NoError(t, r.applySGLangPD(context.Background(), evt))
	_, err := r.clientset.CoreV1().Services(reconcileNamespace).Get(context.Background(), sglangRouterServiceName(evt), metav1.GetOptions{})
	require.NoError(t, err, "internal Router service is created with the Router")
	_, err = r.clientset.CoreV1().Services(reconcileNamespace).Get(context.Background(), sglangFrontendServiceName(evt), metav1.GetOptions{})
	require.True(t, apierrors.IsNotFound(err), "stable frontend must not switch before readiness")

	require.NoError(t, r.applySGLangFrontendService(context.Background(), evt))
	frontend, err := r.clientset.CoreV1().Services(reconcileNamespace).Get(context.Background(), sglangFrontendServiceName(evt), metav1.GetOptions{})
	require.NoError(t, err)
	assert.Equal(t, sglangRouterComponent, frontend.Spec.Selector["go-taas.com/component"])
	assert.Equal(t, "http://"+sglangFrontendServiceName(evt)+"."+reconcileNamespace+".svc.cluster.local/v1", r.endpointForEvent(evt))
}

func TestSGLangPDLeaderServiceSelectsOnlyRankZero(t *testing.T) {
	evt := sglangPDEvent()
	r := testReconciler()
	require.NoError(t, r.applySGLangPD(context.Background(), evt))
	name := sglangLeaderServiceName(evt, serveRolePrefill, 1)
	svc, err := r.clientset.CoreV1().Services(reconcileNamespace).Get(context.Background(), name, metav1.GetOptions{})
	require.NoError(t, err)
	assert.Equal(t, sglangStatefulSetName(evt, serveRolePrefill)+"-8", svc.Spec.Selector["statefulset.kubernetes.io/pod-name"])
	assert.Equal(t, serveRolePrefill, svc.Labels["go-taas.com/role"])
	assert.Equal(t, sglangEngineComponent, svc.Labels["go-taas.com/component"])
}

func TestSGLangFullHiCacheAllowsDecodeOffload(t *testing.T) {
	evt := sglangPDEvent()
	evt.RoleEngineArgs = []roleEngineArgs{
		{Role: serveRolePrefill, EngineArgs: map[string]string{"tp-size": "8", "pp-size": "2", "disaggregation-transfer-backend": "mooncake", "hicache-storage-backend": "hf3fs"}},
		{Role: serveRoleDecode, EngineArgs: map[string]string{"tp-size": "4", "pp-size": "1", "disaggregation-transfer-backend": "mooncake", "hicache-storage-backend": "hf3fs", "disaggregation-decode-enable-offload-kvcache": "flag:true"}},
	}
	require.NoError(t, validateSGLangNativePD(evt))
	decode := serveRoles(evt)[1]
	cmd := engineCommand(evt, "/weights", "qwen/v1", "sglang-demo", decode)
	assert.Contains(t, cmd, "--enable-hierarchical-cache")
	assert.Contains(t, cmd, "--hicache-storage-backend")
	assert.Contains(t, cmd, "hf3fs")
	assert.Contains(t, cmd, "--disaggregation-decode-enable-offload-kvcache")
}

func TestSGLangDNSNamesKeepRoleAndReplicaSuffixes(t *testing.T) {
	evt := sglangPDEvent()
	evt.Name = strings.Repeat("very-long-service-name-", 4)
	prefill := sglangStatefulSetName(evt, serveRolePrefill)
	decode := sglangStatefulSetName(evt, serveRoleDecode)
	leader0 := sglangLeaderServiceName(evt, serveRolePrefill, 0)
	leader1 := sglangLeaderServiceName(evt, serveRolePrefill, 1)
	for _, name := range []string{prefill, decode, leader0, leader1, sglangHeadlessServiceName(evt, serveRolePrefill)} {
		assert.LessOrEqual(t, len(name), 63)
	}
	assert.NotEqual(t, prefill, decode)
	assert.NotEqual(t, leader0, leader1)
	assert.True(t, strings.HasSuffix(prefill, "-sgl-prefill"))
	assert.True(t, strings.HasSuffix(leader1, "-sgl-prefill-g1"))
}

func TestValidateSGLangRouterArgs(t *testing.T) {
	assert.NoError(t, validateSGLangRouterArgs([]string{"--policy", "power_of_two"}))
	assert.ErrorContains(t, validateSGLangRouterArgs([]string{"--port", "9000"}), "controller-managed")
	assert.ErrorContains(t, validateSGLangRouterArgs([]string{"--policy", "cache_aware", "--no-tokenizer"}), "only with power_of_two")
	assert.ErrorContains(t, validateSGLangRouterArgs([]string{"--policy", "cache_aware", "--cache-prefix-provider", "indexer"}), "requires --kv-indexer-endpoint")
	assert.NoError(t, validateSGLangRouterArgs([]string{"--policy", "cache_aware", "--cache-prefix-provider", "indexer", "--kv-indexer-endpoint", "http://kv-indexer:8080"}))
}

func TestSGLangRouterWaitsForEngineHealthOnEveryLeader(t *testing.T) {
	evt := sglangPDEvent()
	r := testReconciler()
	healthy := map[string]bool{"10.0.0.1": true, "10.0.0.2": false}
	r.engineProber = func(_ context.Context, host string, _ int) bool { return healthy[host] }
	for _, role := range sglangPDServeRoles(evt) {
		for replica := int32(0); replica < role.Replicas; replica++ {
			ip := "10.0.0.1"
			if role.Name == serveRoleDecode && replica == role.Replicas-1 {
				ip = "10.0.0.2"
			}
			name := sglangLeaderServiceName(evt, role.Name, replica)
			_, err := r.clientset.CoreV1().Endpoints(reconcileNamespace).Create(context.Background(),
				&corev1.Endpoints{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: reconcileNamespace},
					Subsets: []corev1.EndpointSubset{{Addresses: []corev1.EndpointAddress{{IP: ip}}}}},
				metav1.CreateOptions{})
			require.NoError(t, err)
		}
	}
	ready, err := r.allSGLangLeaderEndpointsReady(context.Background(), evt)
	require.NoError(t, err)
	assert.False(t, ready, "a published but unhealthy rank-0 endpoint must not make the PD fleet ready")

	healthy["10.0.0.2"] = true
	ready, err = r.allSGLangLeaderEndpointsReady(context.Background(), evt)
	require.NoError(t, err)
	assert.True(t, ready, "every Prefill and Decode Engine Group must answer engine health")
}

func TestSGLangRouterWaitsForEveryLeaderEndpoint(t *testing.T) {
	evt := sglangPDEvent()
	r := testReconciler()
	r.engineProber = func(context.Context, string, int) bool { return true }
	require.NoError(t, r.applySGLangPD(context.Background(), evt))
	ready, err := r.allSGLangLeaderEndpointsReady(context.Background(), evt)
	require.NoError(t, err)
	assert.False(t, ready)

	var serviceNames []string
	for _, role := range sglangPDServeRoles(evt) {
		for i := int32(0); i < role.Replicas; i++ {
			serviceNames = append(serviceNames, sglangLeaderServiceName(evt, role.Name, i))
		}
	}
	for i, name := range serviceNames {
		if i == len(serviceNames)-1 {
			break
		}
		_, err := r.clientset.CoreV1().Endpoints(reconcileNamespace).Create(context.Background(), &corev1.Endpoints{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: reconcileNamespace}, Subsets: []corev1.EndpointSubset{{Addresses: []corev1.EndpointAddress{{IP: "10.0.0.1"}}}}}, metav1.CreateOptions{})
		require.NoError(t, err)
	}
	ready, err = r.allSGLangLeaderEndpointsReady(context.Background(), evt)
	require.NoError(t, err)
	assert.False(t, ready, "one missing Engine Group must keep the service pending")
	last := serviceNames[len(serviceNames)-1]
	_, err = r.clientset.CoreV1().Endpoints(reconcileNamespace).Create(context.Background(), &corev1.Endpoints{ObjectMeta: metav1.ObjectMeta{Name: last, Namespace: reconcileNamespace}, Subsets: []corev1.EndpointSubset{{Addresses: []corev1.EndpointAddress{{IP: "10.0.0.2"}}}}}, metav1.CreateOptions{})
	require.NoError(t, err)
	ready, err = r.allSGLangLeaderEndpointsReady(context.Background(), evt)
	require.NoError(t, err)
	assert.True(t, ready)
}

func TestSGLangScaleDownWithdrawsDiscoveryBeforeStatefulSetPatch(t *testing.T) {
	evt := sglangPDEvent()
	r := testReconciler()
	require.NoError(t, r.applySGLangPD(context.Background(), evt))
	client := r.clientset.(*k8sfake.Clientset)
	client.ClearActions()

	evt.PrefillReplicas = 1
	require.NoError(t, r.applySGLangPD(context.Background(), evt))

	deleteIndex, patchIndex := -1, -1
	for i, action := range client.Actions() {
		if action.GetVerb() == "delete" && action.GetResource().Resource == "services" {
			if action.(ktesting.DeleteAction).GetName() == sglangLeaderServiceName(evt, serveRolePrefill, 1) {
				deleteIndex = i
			}
		}
		if action.GetVerb() == "patch" && action.GetResource().Resource == "statefulsets" {
			if action.(ktesting.PatchAction).GetName() == sglangStatefulSetName(evt, serveRolePrefill) {
				patchIndex = i
			}
		}
	}
	require.NotEqual(t, -1, deleteIndex, "scaled-down Engine Group discovery Service must be deleted")
	require.NotEqual(t, -1, patchIndex, "StatefulSet must be patched to the reduced rank count")
	assert.Less(t, deleteIndex, patchIndex,
		"Router discovery must be withdrawn before Kubernetes starts deleting the rank group")
}

func TestSGLangPDReplicaScaleDownDeletesStaleLeaderServices(t *testing.T) {
	evt := sglangPDEvent()
	r := testReconciler()
	require.NoError(t, r.applySGLangPD(context.Background(), evt))
	evt.PrefillReplicas = 1
	require.NoError(t, r.applySGLangPD(context.Background(), evt))
	services, err := r.clientset.CoreV1().Services(reconcileNamespace).List(context.Background(), metav1.ListOptions{LabelSelector: labelServiceID + "=" + evt.ServiceID + ",go-taas.com/discovery=sglang-router,go-taas.com/role=prefill"})
	require.NoError(t, err)
	assert.Len(t, services.Items, 1)
	set, err := r.clientset.AppsV1().StatefulSets(reconcileNamespace).Get(context.Background(), sglangStatefulSetName(evt, serveRolePrefill), metav1.GetOptions{})
	require.NoError(t, err)
	require.NotNil(t, set.Spec.Replicas)
	assert.Equal(t, int32(8), *set.Spec.Replicas)
}

func TestSGLangStatefulSetRolloutDeletesWholeStaleRankGroup(t *testing.T) {
	evt := sglangPDEvent()
	r := testReconciler()
	require.NoError(t, r.applySGLangPD(context.Background(), evt))
	setName := sglangStatefulSetName(evt, serveRolePrefill)
	oldSet, err := r.clientset.AppsV1().StatefulSets(reconcileNamespace).Get(context.Background(), setName, metav1.GetOptions{})
	require.NoError(t, err)
	oldHash := oldSet.Spec.Template.Annotations[sglangPodTemplateHashAnnotation]
	require.NotEmpty(t, oldHash)

	updated := evt
	updated.RoleEngineArgs = append([]roleEngineArgs(nil), evt.RoleEngineArgs...)
	updated.RoleEngineArgs[0].EngineArgs = cloneStringMap(evt.RoleEngineArgs[0].EngineArgs)
	updated.RoleEngineArgs[0].EngineArgs["max-running-requests"] = "64"
	r2 := testReconciler()
	require.NoError(t, r2.applySGLangPD(context.Background(), updated))
	newSet, err := r2.clientset.AppsV1().StatefulSets(reconcileNamespace).Get(context.Background(), setName, metav1.GetOptions{})
	require.NoError(t, err)
	newHash := newSet.Spec.Template.Annotations[sglangPodTemplateHashAnnotation]
	require.NotEmpty(t, newHash)
	assert.NotEqual(t, oldHash, newHash)

	createPod := func(ordinal int, hash string) {
		pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: setName + "-" + strconv.Itoa(ordinal), Namespace: reconcileNamespace, Labels: cloneStringMap(oldSet.Spec.Template.Labels), Annotations: map[string]string{sglangPodTemplateHashAnnotation: hash}}}
		_, createErr := r.clientset.CoreV1().Pods(reconcileNamespace).Create(context.Background(), pod, metav1.CreateOptions{})
		require.NoError(t, createErr)
	}
	createPod(0, oldHash) // one stale rank makes the whole group stale
	createPod(1, newHash) // this rank is already new, but must restart with its peers
	createPod(8, newHash) // group 1 is already on the desired revision
	createPod(9, newHash)

	require.NoError(t, r.applySGLangPD(context.Background(), updated))
	for _, ordinal := range []int{0, 1} {
		_, err := r.clientset.CoreV1().Pods(reconcileNamespace).Get(context.Background(), setName+"-"+strconv.Itoa(ordinal), metav1.GetOptions{})
		assert.True(t, apierrors.IsNotFound(err), "all ranks in stale group 0 should be deleted together")
	}
	for _, ordinal := range []int{8, 9} {
		_, err := r.clientset.CoreV1().Pods(reconcileNamespace).Get(context.Background(), setName+"-"+strconv.Itoa(ordinal), metav1.GetOptions{})
		assert.NoError(t, err, "unchanged group 1 should remain online")
	}
}

func TestSGLangRoleStatusReportsGroupsAndPhysicalPods(t *testing.T) {
	evt := sglangPDEvent()
	r := testReconciler()
	r.engineProber = func(context.Context, string, int) bool { return true }
	for _, role := range sglangPDServeRoles(evt) {
		set := &appsv1.StatefulSet{
			ObjectMeta: metav1.ObjectMeta{Name: sglangStatefulSetName(evt, role.Name), Namespace: reconcileNamespace},
			Spec:       appsv1.StatefulSetSpec{Replicas: ptr(role.Replicas * role.PodGroupSize)},
			Status: appsv1.StatefulSetStatus{
				Replicas:        role.Replicas * role.PodGroupSize,
				ReadyReplicas:   (role.Replicas - 1) * role.PodGroupSize,
				UpdatedReplicas: role.Replicas * role.PodGroupSize,
			},
		}
		_, err := r.clientset.AppsV1().StatefulSets(reconcileNamespace).Create(context.Background(), set, metav1.CreateOptions{})
		require.NoError(t, err)
		for replica := int32(0); replica < role.Replicas-1; replica++ {
			endpoint := &corev1.Endpoints{
				ObjectMeta: metav1.ObjectMeta{Name: sglangLeaderServiceName(evt, role.Name, replica), Namespace: reconcileNamespace},
				Subsets:    []corev1.EndpointSubset{{Addresses: []corev1.EndpointAddress{{IP: "10.0.0.1"}}}},
			}
			_, err := r.clientset.CoreV1().Endpoints(reconcileNamespace).Create(context.Background(), endpoint, metav1.CreateOptions{})
			require.NoError(t, err)
		}
	}
	status, err := r.sglangRoleStatus(context.Background(), evt)
	require.NoError(t, err)
	prefill := status[serveRolePrefill]
	decode := status[serveRoleDecode]
	assert.Equal(t, int32(2), prefill.DesiredGroups)
	assert.Equal(t, int32(1), prefill.ReadyGroups)
	assert.Equal(t, int32(16), prefill.DesiredPods)
	assert.Equal(t, int32(8), prefill.ReadyPods)
	assert.Equal(t, int32(3), decode.DesiredGroups)
	assert.Equal(t, int32(2), decode.ReadyGroups)
	assert.Equal(t, int32(6), decode.DesiredPods)
	assert.Equal(t, int32(4), decode.ReadyPods)
}

func TestSGLangHeadlessServiceExistsBeforeStatefulSetCreation(t *testing.T) {
	evt := sglangPDEvent()
	r := testReconciler()
	client := r.clientset.(*k8sfake.Clientset)
	headlessCreated := false
	headlessCreatedBeforeStatefulSet := false
	headlessName := sglangHeadlessServiceName(evt, serveRolePrefill)
	statefulSetName := sglangStatefulSetName(evt, serveRolePrefill)

	// Fake-client reactors execute while the client's action lock is held.
	// Record the create actions directly instead of making a nested API call,
	// which would deadlock the fake client.
	client.PrependReactor("create", "services", func(action ktesting.Action) (bool, k8sruntime.Object, error) {
		obj, ok := action.(ktesting.CreateAction).GetObject().(*corev1.Service)
		if ok && obj.Name == headlessName {
			headlessCreated = true
		}
		return false, nil, nil
	})
	client.PrependReactor("create", "statefulsets", func(action ktesting.Action) (bool, k8sruntime.Object, error) {
		obj, ok := action.(ktesting.CreateAction).GetObject().(*appsv1.StatefulSet)
		if ok && obj.Name == statefulSetName {
			headlessCreatedBeforeStatefulSet = headlessCreated
		}
		return false, nil, nil
	})

	require.NoError(t, r.applySGLangPD(context.Background(), evt))
	assert.True(t, headlessCreatedBeforeStatefulSet,
		"the StatefulSet serviceName must exist before the StatefulSet can create pods")
}

func TestSGLangPDDecodeScaleUpLeavesPrefillUnchanged(t *testing.T) {
	ctx := context.Background()
	evt := sglangPDEvent()
	r := testReconciler()
	require.NoError(t, r.applySGLangPD(ctx, evt))

	prefillName := sglangStatefulSetName(evt, serveRolePrefill)
	decodeName := sglangStatefulSetName(evt, serveRoleDecode)
	beforePrefill, err := r.clientset.AppsV1().StatefulSets(reconcileNamespace).Get(ctx, prefillName, metav1.GetOptions{})
	require.NoError(t, err)
	require.NotNil(t, beforePrefill.Spec.Replicas)
	assert.Equal(t, int32(16), *beforePrefill.Spec.Replicas)

	evt.DecodeReplicas = 4
	require.NoError(t, r.applySGLangPD(ctx, evt))

	afterPrefill, err := r.clientset.AppsV1().StatefulSets(reconcileNamespace).Get(ctx, prefillName, metav1.GetOptions{})
	require.NoError(t, err)
	require.NotNil(t, afterPrefill.Spec.Replicas)
	assert.Equal(t, int32(16), *afterPrefill.Spec.Replicas,
		"Decode scale-up must not alter Prefill rank Pods")

	afterDecode, err := r.clientset.AppsV1().StatefulSets(reconcileNamespace).Get(ctx, decodeName, metav1.GetOptions{})
	require.NoError(t, err)
	require.NotNil(t, afterDecode.Spec.Replicas)
	assert.Equal(t, int32(8), *afterDecode.Spec.Replicas,
		"four Decode Engine Groups each contain two rank Pods")

	prefillServices, err := r.clientset.CoreV1().Services(reconcileNamespace).List(ctx, metav1.ListOptions{
		LabelSelector: labelServiceID + "=" + evt.ServiceID + ",go-taas.com/discovery=sglang-router,go-taas.com/role=prefill",
	})
	require.NoError(t, err)
	assert.Len(t, prefillServices.Items, 2,
		"Prefill Engine Group discovery must remain unchanged")
	decodeServices, err := r.clientset.CoreV1().Services(reconcileNamespace).List(ctx, metav1.ListOptions{
		LabelSelector: labelServiceID + "=" + evt.ServiceID + ",go-taas.com/discovery=sglang-router,go-taas.com/role=decode",
	})
	require.NoError(t, err)
	assert.Len(t, decodeServices.Items, 4,
		"Decode discovery must expose all four Engine Groups")
}

// TestSGLangPDScaleUpAndDownReconcilesBothRoles verifies that Prefill can
// scale up independently and that scaling either role down updates both the
// physical rank count and Router discovery endpoints.
func TestSGLangPDScaleUpAndDownReconcilesBothRoles(t *testing.T) {
	ctx := context.Background()
	evt := sglangPDEvent()
	r := testReconciler()
	require.NoError(t, r.applySGLangPD(ctx, evt))

	// Grow Prefill while Decode remains at its original target.
	evt.PrefillReplicas = 3
	require.NoError(t, r.applySGLangPD(ctx, evt))

	prefill, err := r.clientset.AppsV1().StatefulSets(reconcileNamespace).Get(ctx,
		sglangStatefulSetName(evt, serveRolePrefill), metav1.GetOptions{})
	require.NoError(t, err)
	require.NotNil(t, prefill.Spec.Replicas)
	assert.Equal(t, int32(24), *prefill.Spec.Replicas,
		"three Prefill groups each span eight rank Pods")
	decode, err := r.clientset.AppsV1().StatefulSets(reconcileNamespace).Get(ctx,
		sglangStatefulSetName(evt, serveRoleDecode), metav1.GetOptions{})
	require.NoError(t, err)
	require.NotNil(t, decode.Spec.Replicas)
	assert.Equal(t, int32(6), *decode.Spec.Replicas,
		"Prefill scale-up must not change Decode rank Pods")

	// Shrink both roles to different targets to catch accidental coupling.
	evt.PrefillReplicas = 1
	evt.DecodeReplicas = 2
	require.NoError(t, r.applySGLangPD(ctx, evt))

	prefill, err = r.clientset.AppsV1().StatefulSets(reconcileNamespace).Get(ctx,
		sglangStatefulSetName(evt, serveRolePrefill), metav1.GetOptions{})
	require.NoError(t, err)
	require.NotNil(t, prefill.Spec.Replicas)
	assert.Equal(t, int32(8), *prefill.Spec.Replicas)
	decode, err = r.clientset.AppsV1().StatefulSets(reconcileNamespace).Get(ctx,
		sglangStatefulSetName(evt, serveRoleDecode), metav1.GetOptions{})
	require.NoError(t, err)
	require.NotNil(t, decode.Spec.Replicas)
	assert.Equal(t, int32(4), *decode.Spec.Replicas)

	for _, tc := range []struct {
		role string
		want int
	}{
		{role: serveRolePrefill, want: 1},
		{role: serveRoleDecode, want: 2},
	} {
		services, listErr := r.clientset.CoreV1().Services(reconcileNamespace).List(ctx, metav1.ListOptions{
			LabelSelector: labelServiceID + "=" + evt.ServiceID +
				",go-taas.com/discovery=sglang-router,go-taas.com/role=" + tc.role,
		})
		require.NoError(t, listErr)
		assert.Len(t, services.Items, tc.want, "%s discovery must match its Engine Group target", tc.role)
	}
}
