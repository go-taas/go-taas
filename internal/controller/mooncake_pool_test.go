package controller

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func validMooncakePoolConfig() SGLangMooncakePoolConfig {
	return SGLangMooncakePoolConfig{
		Enabled: true, Image: "ghcr.io/kvcache-ai/mooncake:0.3.5",
		ImagePullPolicy: string(corev1.PullIfNotPresent), StoreReplicas: 3,
		GlobalSegmentSize: "64gb", Protocol: "rdma", DeviceName: "mlx5_0",
		EvictionHighWatermark: "0.92", StoreMemoryRequest: "72Gi", StoreCPURequest: "4",
		MasterMemoryRequest: "2Gi", MasterCPURequest: "1",
	}
}

func TestMooncakePoolConfigValidation(t *testing.T) {
	t.Run("valid production pool", func(t *testing.T) {
		assert.NoError(t, validMooncakePoolConfig().validate())
	})
	t.Run("enabled pool requires an image", func(t *testing.T) {
		cfg := validMooncakePoolConfig()
		cfg.Image = ""
		assert.ErrorContains(t, cfg.validate(), "image is empty")
	})
	t.Run("only tcp and rdma are supported by this controller integration", func(t *testing.T) {
		cfg := validMooncakePoolConfig()
		cfg.Protocol = "nvlink"
		assert.ErrorContains(t, cfg.validate(), "must be rdma or tcp")
	})
	t.Run("device name is only valid with RDMA", func(t *testing.T) {
		cfg := validMooncakePoolConfig()
		cfg.Protocol = "tcp"
		assert.ErrorContains(t, cfg.validate(), "only valid when protocol=rdma")
	})
	t.Run("segment size must be positive", func(t *testing.T) {
		cfg := validMooncakePoolConfig()
		cfg.GlobalSegmentSize = "0gb"
		assert.ErrorContains(t, cfg.validate(), "globalSegmentSize")
	})
	t.Run("store memory request must fit its contributed segment", func(t *testing.T) {
		cfg := validMooncakePoolConfig()
		cfg.StoreMemoryRequest = "32Gi"
		assert.ErrorContains(t, cfg.validate(), "must be at least globalSegmentSize")
	})
	t.Run("store replica count is bounded", func(t *testing.T) {
		cfg := validMooncakePoolConfig()
		cfg.StoreReplicas = 101
		assert.ErrorContains(t, cfg.validate(), "between 1 and 100")
	})
}

func TestMooncakePoolBuildsMasterAndStoreWorkloads(t *testing.T) {
	cfg := validMooncakePoolConfig()
	master := mooncakeMasterStatefulSet(cfg, reconcileNamespace)
	store := mooncakeStoreStatefulSet(cfg)
	require.NotNil(t, master.Spec.Replicas)
	assert.Equal(t, int32(1), *master.Spec.Replicas)
	require.Len(t, master.Spec.Template.Spec.Containers, 1)
	assert.Equal(t, []string{"mooncake_master"}, master.Spec.Template.Spec.Containers[0].Command)
	assert.Contains(t, master.Spec.Template.Spec.Containers[0].Args, "--enable_http_metadata_server=true")
	assert.Contains(t, master.Spec.Template.Spec.Containers[0].Args, "--enable_metadata_cleanup_on_timeout=true")
	assert.Contains(t, master.Spec.Template.Spec.Containers[0].Args, "--cluster_id=go-taas-taas-infer")
	assert.Equal(t, int32(50051), master.Spec.Template.Spec.Containers[0].Ports[0].ContainerPort)

	require.NotNil(t, store.Spec.Replicas)
	assert.Equal(t, int32(3), *store.Spec.Replicas)
	assert.Equal(t, appsv1.ParallelPodManagement, store.Spec.PodManagementPolicy)
	assert.Len(t, store.Spec.Template.Spec.TopologySpreadConstraints, 1)
	require.Len(t, store.Spec.Template.Spec.Containers, 1)
	container := store.Spec.Template.Spec.Containers[0]
	assert.Equal(t, []string{"python", "-m", "mooncake.mooncake_store_service", "--port=8081"}, container.Command)
	env := map[string]corev1.EnvVar{}
	for _, item := range container.Env {
		env[item.Name] = item
	}
	assert.Equal(t, "64gb", env["MOONCAKE_GLOBAL_SEGMENT_SIZE"].Value)
	assert.Equal(t, "0", env["MOONCAKE_LOCAL_BUFFER_SIZE"].Value)
	assert.Equal(t, "rdma", env["MOONCAKE_PROTOCOL"].Value)
	assert.Equal(t, "http://taas-mooncake-master.$(POD_NAMESPACE).svc.cluster.local:8080/metadata", env["MOONCAKE_TE_META_DATA_SERVER"].Value)
	assert.Equal(t, "go-taas-$(POD_NAMESPACE)", env["MC_METADATA_CLUSTER_ID"].Value)
	assert.Equal(t, "status.hostIP", env["MOONCAKE_LOCAL_HOSTNAME"].ValueFrom.FieldRef.FieldPath)
}

func TestEnsureMooncakePoolCreatesSharedNamespaceResources(t *testing.T) {
	r := testReconciler()
	r.mooncakePool = validMooncakePoolConfig()
	require.NoError(t, r.ensureSGLangMooncakePool(context.Background()))

	sets, err := r.clientset.AppsV1().StatefulSets(reconcileNamespace).List(context.Background(), metav1.ListOptions{})
	require.NoError(t, err)
	require.Len(t, sets.Items, 2)
	services, err := r.clientset.CoreV1().Services(reconcileNamespace).List(context.Background(), metav1.ListOptions{})
	require.NoError(t, err)
	require.Len(t, services.Items, 2)
	for _, svc := range services.Items {
		assert.Equal(t, corev1.ClusterIPNone, svc.Spec.ClusterIP)
		assert.Equal(t, "taas-controller", svc.Labels["app.kubernetes.io/managed-by"])
	}
}

func TestManagedMooncakePoolInjectsHiCacheConfigForPrefillOnly(t *testing.T) {
	r := testReconciler()
	cfg := validMooncakePoolConfig()
	cfg.EnableMultiTenants = true
	r.mooncakePool = cfg
	evt := sglangPDEvent()
	prefill := serveRoles(evt)[0]
	configured, err := r.configureSGLangMooncakeEvent(evt, prefill)
	require.NoError(t, err)
	args, _ := configured.argsForRole(serveRolePrefill)
	assert.Equal(t, "mooncake", args["hicache-storage-backend"])
	var extra map[string]any
	require.NoError(t, json.Unmarshal([]byte(args["hicache-storage-backend-extra-config"]), &extra))
	assert.Equal(t, "taas-mooncake-master.taas-infer.svc.cluster.local:50051", extra["master_server_address"])
	assert.Equal(t, "http://taas-mooncake-master.taas-infer.svc.cluster.local:8080/metadata", extra["metadata_server"])
	assert.Equal(t, "0", extra["global_segment_size"])
	assert.Equal(t, "org-1", extra["tenant_id"])
	assert.Equal(t, "rdma", extra["protocol"])

	decode, err := r.configureSGLangMooncakeEvent(evt, serveRoles(evt)[1])
	require.NoError(t, err)
	decodeArgs, _ := decode.argsForRole(serveRoleDecode)
	assert.Empty(t, decodeArgs["hicache-storage-backend"], "Decode is not silently switched to HiCache; opt in separately with async offload")
}

func TestManagedMooncakePoolRejectsConflictingHiCacheConfig(t *testing.T) {
	r := testReconciler()
	r.mooncakePool = validMooncakePoolConfig()
	evt := sglangPDEvent()
	evt.RoleEngineArgs[0].EngineArgs["hicache-storage-backend-extra-config"] = `{"protocol":"tcp"}`
	err := r.validateMooncakeForSGLang(evt)
	assert.ErrorContains(t, err, "conflicts with managed pool value")
}

func TestManagedMooncakeEngineEnvironmentUsesHostIP(t *testing.T) {
	r := testReconciler()
	cfg := validMooncakePoolConfig()
	cfg.EnableMultiTenants = true
	r.mooncakePool = cfg
	vars := r.mooncakeEngineEnv(sglangPDEvent())
	byName := map[string]corev1.EnvVar{}
	for _, item := range vars {
		byName[item.Name] = item
	}
	require.Contains(t, byName, "MOONCAKE_LOCAL_HOSTNAME")
	assert.Equal(t, "status.hostIP", byName["MOONCAKE_LOCAL_HOSTNAME"].ValueFrom.FieldRef.FieldPath)
	assert.Equal(t, "0", byName["MOONCAKE_GLOBAL_SEGMENT_SIZE"].Value)
	assert.Equal(t, "org-1", byName["MOONCAKE_TENANT_ID"].Value)
}

func TestManagedMooncakePoolCanOptIntoDecodeHiCache(t *testing.T) {
	r := testReconciler()
	cfg := validMooncakePoolConfig()
	cfg.EnableDecodeHiCache = true
	r.mooncakePool = cfg
	evt := sglangPDEvent()
	for _, role := range []string{serveRolePrefill, serveRoleDecode} {
		var err error
		evt, err = r.configureSGLangMooncakeEvent(evt, serveRole{Name: role})
		require.NoError(t, err)
	}
	require.NoError(t, validateSGLangNativePD(evt))
	decodeArgs, _ := evt.argsForRole(serveRoleDecode)
	assert.Equal(t, "mooncake", decodeArgs["hicache-storage-backend"])
	assert.Equal(t, "flag:true", decodeArgs["disaggregation-decode-enable-offload-kvcache"])
}

func TestMooncakeHiCacheSettingsReachPrefillPodTemplate(t *testing.T) {
	r := testReconciler()
	r.mooncakePool = validMooncakePoolConfig()
	evt := sglangPDEvent()
	var err error
	evt, err = r.configureSGLangMooncakeEvent(evt, serveRole{Name: serveRolePrefill})
	require.NoError(t, err)
	role := serveRoles(evt)[0]
	role.Namespace = reconcileNamespace
	spec, _ := r.buildPodTemplate(context.Background(), evt, role)
	require.Len(t, spec.Containers, 1)
	container := spec.Containers[0]
	assert.Contains(t, container.Command, "--hicache-storage-backend")
	assert.Contains(t, container.Command, "mooncake")
	env := map[string]corev1.EnvVar{}
	for _, item := range container.Env {
		env[item.Name] = item
	}
	assert.Equal(t, "status.hostIP", env["MOONCAKE_LOCAL_HOSTNAME"].ValueFrom.FieldRef.FieldPath)
	assert.Equal(t, "taas-mooncake-master.taas-infer.svc.cluster.local:50051", env["MOONCAKE_MASTER"].Value)
}

func TestMooncakeMasterStrictMultiTenantArgs(t *testing.T) {
	cfg := validMooncakePoolConfig()
	cfg.EnableMultiTenants = true
	cfg.TenantQuotaConnectorType = "etcd"
	cfg.TenantQuotaConnectorURI = "etcd-0.etcd:2379;etcd-1.etcd:2379"
	cfg.TenantQuotaBytes = 1 << 30
	require.NoError(t, cfg.validate())
	args := mooncakeMasterArgs(cfg, reconcileNamespace)
	assert.Contains(t, args, "--enable_multi_tenants=true")
	assert.Contains(t, args, "--tenant_quota_connector_type=etcd")
	assert.Contains(t, args, "--tenant_quota_connector_uri=etcd-0.etcd:2379;etcd-1.etcd:2379")
}

func TestMooncakeStrictTenantRequiresQuotaConnector(t *testing.T) {
	cfg := validMooncakePoolConfig()
	cfg.EnableMultiTenants = true
	cfg.TenantQuotaConnectorType = "file"
	assert.ErrorContains(t, cfg.validate(), "requires tenantQuotaConnectorType=etcd")
	cfg.TenantQuotaConnectorType = "etcd"
	assert.ErrorContains(t, cfg.validate(), "requires tenantQuotaConnectorURI")
	cfg.TenantQuotaConnectorURI = "etcd:2379"
	assert.ErrorContains(t, cfg.validate(), "requires positive tenantQuotaBytes")
}
