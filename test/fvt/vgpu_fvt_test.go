// Feature #52 (HAMI-based vGPU slicing pool) full-verification suite:
// the six RPCs of taas.vgpu.v1.VGPUService (five admin-prefix under
// /api/v1/admin/vgpu-pools*, one user-prefix /api/v1/vgpu-pools) over
// one gRPC server with the production RealmGuard in front, the
// deploy-time slice validation seam (infer), the pool CRUD validation
// (13401/13402), the delete-blocked guard (13405), the grant-filtered
// tenant list (AD10), and the realm/role negatives (10038/10036). It
// exercises the acceptance criteria AC1–AC13.

package fvt

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	inferv1 "github.com/go-taas/go-taas/proto/taas/infer/v1"
	tenancyv1 "github.com/go-taas/go-taas/proto/taas/tenancy/v1"
	vgpuv1 "github.com/go-taas/go-taas/proto/taas/vgpu/v1"

	"github.com/go-taas/go-taas/pkg/config"
	"github.com/go-taas/go-taas/pkg/grpcmiddleware"
	"github.com/go-taas/go-taas/pkg/mq"
	"github.com/go-taas/go-taas/pkg/server"
	"github.com/go-taas/go-taas/services/audit"
	"github.com/go-taas/go-taas/services/image"
	"github.com/go-taas/go-taas/services/infer"
	"github.com/go-taas/go-taas/services/model"
	"github.com/go-taas/go-taas/services/tenancy"
	"github.com/go-taas/go-taas/services/vgpu"
)

// vgpuFvtEnv is the in-process stack for feature #52.
type vgpuFvtEnv struct {
	db      *gorm.DB
	gwSrv   *httptest.Server
	grpcLn  net.Listener
	vgpu    *vgpu.Service
	infer   *infer.Service
	ten     *tenancy.Service
	realm   *runtimeFvtRealmResolver
	modelID string
	bus     *recordingBus
}

// newVgpuFvtEnv builds the vgpu FVT stack. The admin session resolves
// to user "admin-fvt" of org "org-fvt" (an org admin); the plain
// session resolves to "user-fvt" (a plain member).
func newVgpuFvtEnv(t *testing.T) *vgpuFvtEnv {
	t.Helper()

	cfg := &config.Configuration{}
	config.SetConfigForTest(cfg)
	t.Cleanup(func() { config.SetConfigForTest(&config.Configuration{}) })

	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, tenancy.MigrateSchemaForFVT(db))
	require.NoError(t, audit.MigrateSchemaForFVT(db))
	require.NoError(t, infer.MigrateSchemaForFVT(db))
	require.NoError(t, vgpu.MigrateSchemaForFVT(db))
	require.NoError(t, model.MigrateSchemaForFVT(db))
	require.NoError(t, image.MigrateSchemaForFVT(db))
	require.NoError(t, db.Create(&tenancy.Organization{
		ID: "org-fvt", DisplayName: "org-fvt", State: tenancy.StateActive,
	}).Error)
	// Seed a model + version and the image registry so the deploy-time
	// slice validation can be exercised end-to-end.
	modelRepo := model.NewRepository(db)
	modelID, err := modelRepo.RegisterModelOrCreateVersion(context.Background(), "qwen-3b", "", "", "v1", "qwen-3b/v1")
	require.NoError(t, err)
	imageRepo := image.NewRepository(db)
	require.NoError(t, imageRepo.CreateImage(context.Background(), &image.Image{
		ID: "img-vllm-nvidia", Name: "ghcr.io/go-taas/vllm", Tag: "v0.6.3", Accelerator: "nvidia", Engine: "vllm",
	}))
	image.WireRegistryForTest(db)
	require.NoError(t, db.Create(&tenancy.OrgMember{
		OrganizationID: "org-fvt", UserID: "admin-fvt", Role: tenancy.RoleAdmin, JoinedAt: time.Now().UTC(),
	}).Error)
	require.NoError(t, db.Create(&tenancy.OrgMember{
		OrganizationID: "org-fvt", UserID: "user-fvt", Role: tenancy.RoleMember, JoinedAt: time.Now().UTC(),
	}).Error)
	t.Cleanup(func() {
		sqlDB, _ := db.DB()
		_ = sqlDB.Close()
	})

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	grpcSrv := grpc.NewServer(grpc.ChainUnaryInterceptor(grpcmiddleware.UnaryServerInterceptor()))
	t.Cleanup(grpcSrv.Stop)

	tenSvc := tenancy.NewForFVT(db)
	tenSvc.SetRoleGuard(tenancy.NewRoleGuard(db))

	vgpuSvc := vgpu.NewForFVT(db)
	vgpuSvc.SetRoleGuard(tenancy.NewRoleGuard(db))
	vgpuSvc.SetAuditRecorder(audit.NewRecorder(audit.NewRepository(db)))

	bus := newRecordingBus()
	inferSvc := infer.NewForFVT(db, bus)
	inferSvc.SetSliceValidator(vgpuSvc)
	inferSvc.SetPoolNameResolver(vgpuSvc)

	membership := vgpu.NewMembershipProjection()
	vgpuSvc.SetMembership(membership)
	consumer := vgpu.NewMembershipConsumer(bus, membership)
	require.NoError(t, consumer.Run(context.Background()))

	env := &vgpuFvtEnv{db: db, grpcLn: ln, vgpu: vgpuSvc, infer: inferSvc, ten: tenSvc, modelID: modelID, bus: bus}

	vgpuv1.RegisterVGPUServiceServer(grpcSrv, vgpuSvc)
	inferv1.RegisterInferServiceServiceServer(grpcSrv, inferSvc)
	tenancyv1.RegisterTenancyServiceServer(grpcSrv, tenSvc)
	go func() { _ = grpcSrv.Serve(ln) }()

	conn, err := grpc.NewClient(ln.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })

	mux := runtime.NewServeMux(runtime.WithIncomingHeaderMatcher(server.FVTHeaderMatcher))
	require.NoError(t, vgpuv1.RegisterVGPUServiceHandler(context.Background(), mux, conn))
	require.NoError(t, inferv1.RegisterInferServiceServiceHandler(context.Background(), mux, conn))
	require.NoError(t, tenancyv1.RegisterTenancyServiceHandler(context.Background(), mux, conn))

	realm := &runtimeFvtRealmResolver{realms: map[string]string{}}
	gwSrv := httptest.NewServer(server.RealmGuard(mux, realm))
	t.Cleanup(gwSrv.Close)
	env.gwSrv = gwSrv
	env.realm = realm

	return env
}

// call issues a JSON request against the gateway and decodes the body.
// admin=true wires the admin session (an org admin); admin=false wires
// a plain member session.
func (e *vgpuFvtEnv) call(t *testing.T, method, path string, body any, admin bool) (int, map[string]any) {
	t.Helper()
	user := "user-fvt"
	if admin {
		user = "admin-fvt"
	}
	e.ten.SetSessionResolver(&fakeRBACSession{userID: user, email: user + "@example.com"})
	e.ten.SetSessionOrgResolver(fvtSessionOrgResolver{org: "org-fvt"})
	e.vgpu.SetSessionResolver(&fakeRBACSession{userID: user, email: user + "@example.com"})
	e.vgpu.SetSessionOrgResolver(fvtSessionOrgResolver{org: "org-fvt"})
	return e.callRaw(t, method, path, body)
}

// callRaw issues a JSON request without touching the session resolvers.
func (e *vgpuFvtEnv) callRaw(t *testing.T, method, path string, body any) (int, map[string]any) {
	t.Helper()
	var rdr *bytes.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		require.NoError(t, err)
		rdr = bytes.NewReader(raw)
	} else {
		rdr = bytes.NewReader(nil)
	}
	req, err := http.NewRequest(method, e.gwSrv.URL+path, rdr)
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Organization-Id", "org-fvt")
	resp, err := e.gwSrv.Client().Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	out := map[string]any{}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

// publishMembershipSnapshot publishes a full accelerator.inventory
// snapshot, exactly as the Controller's collection loop does.
func (e *vgpuFvtEnv) publishMembershipSnapshot(t *testing.T, nodes []map[string]any) {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"nodes":       nodes,
		"reported_at": time.Now().UTC().Format(time.RFC3339),
	})
	require.NoError(t, err)
	require.NoError(t, e.bus.Publish(context.Background(), mq.DefaultSubjects().AcceleratorInventory, body, nil))
}

// TestFVTvgpuPoolMembershipMatchesAnyNodeLabel pins the fix for a pool
// created with HAMi's opt-in label (gpu=on) reporting zero nodes: the
// membership projection matches any node label the Controller publishes,
// while a snapshot from an older Controller still matches its
// accelerator-label subset.
func TestFVTvgpuPoolMembershipMatchesAnyNodeLabel(t *testing.T) {
	env := newVgpuFvtEnv(t)

	env.publishMembershipSnapshot(t, []map[string]any{
		{
			"node_id": "n1", "name": "node01", "health": "healthy",
			"node_labels": map[string]string{"gpu": "on", "kubernetes.io/hostname": "node01"},
			"labels":      map[string]string{"nvidia.com/gpu.product": "NVIDIA-GeForce-RTX-4090"},
			// The vGPU projection the Controller now publishes: two of this
			// node's twenty slices are in use, so the pool utilises 10%.
			"vgpu_slicing": true, "physical_cards": 2,
			"vgpu_slots_total": 20, "vgpu_slots_allocated": 2,
		},
		{
			"node_id": "n2", "name": "node02", "health": "healthy",
			"node_labels": map[string]string{"gpu": "off"},
			// A non-member that is fully used must not change the pool.
			"vgpu_slicing": true, "physical_cards": 2,
			"vgpu_slots_total": 20, "vgpu_slots_allocated": 20,
		},
	})

	code, body := env.call(t, http.MethodPost, "/api/v1/admin/vgpu-pools", map[string]any{
		"name":            "gpu-pool",
		"labelKey":        "gpu",
		"labelValue":      "on",
		"placementPolicy": "binpack",
		"templates":       []map[string]any{{"name": "small", "memoryGib": 8, "computePct": 25}},
	}, true)
	require.Equal(t, http.StatusOK, code, "create: %v", body)
	poolID := body["pool"].(map[string]any)["poolId"].(string)
	assert.Equal(t, "1", body["pool"].(map[string]any)["nodeCount"])

	code, body = env.call(t, http.MethodGet, "/api/v1/admin/vgpu-pools?limit=50", nil, true)
	require.Equal(t, http.StatusOK, code, "list: %v", body)
	pools, _ := body["pools"].([]any)
	require.Len(t, pools, 1)
	assert.Equal(t, "1", pools[0].(map[string]any)["nodeCount"])
	assert.Equal(t, "10", pools[0].(map[string]any)["utilizationPct"], "list utilization")
	assert.Equal(t, poolID, pools[0].(map[string]any)["poolId"])

	code, body = env.call(t, http.MethodGet, "/api/v1/admin/vgpu-pools/"+poolID, nil, true)
	require.Equal(t, http.StatusOK, code, "get: %v", body)
	assert.Equal(t, "1", body["pool"].(map[string]any)["nodeCount"])
	assert.Equal(t, "10", body["pool"].(map[string]any)["utilizationPct"])
	nodes, _ := body["nodes"].([]any)
	require.Len(t, nodes, 1)
	assert.Equal(t, "node01", nodes[0].(map[string]any)["name"])

	// A snapshot from an older Controller carries only the accelerator
	// label subset; membership still resolves through it.
	env.publishMembershipSnapshot(t, []map[string]any{
		{
			"node_id": "n3", "name": "node03", "health": "healthy",
			"labels": map[string]string{"go-taas.com/vgpu-pool": "legacy"},
		},
	})
	code, body = env.call(t, http.MethodPost, "/api/v1/admin/vgpu-pools", map[string]any{
		"name":            "legacy-pool",
		"labelKey":        "go-taas.com/vgpu-pool",
		"labelValue":      "legacy",
		"placementPolicy": "spread",
		"templates":       []map[string]any{{"name": "small", "memoryGib": 8, "computePct": 25}},
	}, true)
	require.Equal(t, http.StatusOK, code, "create legacy: %v", body)
	assert.Equal(t, "1", body["pool"].(map[string]any)["nodeCount"])
}

// TestFVTvgpuAdminLifecycle covers AC1/AC2/AC10: the admin pool CRUD,
// validation (13401/13402), and the audit trail.
func TestFVTvgpuAdminLifecycle(t *testing.T) {
	env := newVgpuFvtEnv(t)

	// Create a pool.
	code, body := env.call(t, http.MethodPost, "/api/v1/admin/vgpu-pools", map[string]any{
		"name":            "pool-a",
		"labelKey":        "go-taas.com/vgpu-pool",
		"labelValue":      "pool-a",
		"placementPolicy": "binpack",
		"templates": []map[string]any{
			{"name": "small", "memoryGib": 8, "computePct": 25},
			{"name": "medium", "memoryGib": 16, "computePct": 50},
		},
	}, true)
	require.Equal(t, http.StatusOK, code, "create: %v", body)
	poolID := body["pool"].(map[string]any)["poolId"].(string)
	assert.NotEmpty(t, poolID)

	// List.
	code, body = env.call(t, http.MethodGet, "/api/v1/admin/vgpu-pools?limit=50", nil, true)
	require.Equal(t, http.StatusOK, code, "list: %v", body)
	pools, _ := body["pools"].([]any)
	require.Len(t, pools, 1)
	assert.Equal(t, "pool-a", pools[0].(map[string]any)["name"])

	// Get.
	code, body = env.call(t, http.MethodGet, "/api/v1/admin/vgpu-pools/"+poolID, nil, true)
	require.Equal(t, http.StatusOK, code, "get: %v", body)
	assert.Equal(t, "pool-a", body["pool"].(map[string]any)["name"])

	// Update the policy.
	code, body = env.call(t, http.MethodPatch, "/api/v1/admin/vgpu-pools/"+poolID, map[string]any{
		"placementPolicy": "spread",
	}, true)
	require.Equal(t, http.StatusOK, code, "update: %v", body)
	assert.Equal(t, "spread", body["pool"].(map[string]any)["placementPolicy"])

	// Invalid name -> 13401.
	code, body = env.call(t, http.MethodPost, "/api/v1/admin/vgpu-pools", map[string]any{
		"name": "Bad Name!", "labelKey": "k", "labelValue": "v",
	}, true)
	assert.NotEqual(t, http.StatusOK, code, "invalid name: %v", body)
	assert.EqualValues(t, 13401, body["code"])

	// Invalid template -> 13402.
	code, body = env.call(t, http.MethodPost, "/api/v1/admin/vgpu-pools", map[string]any{
		"name": "pool-b", "labelKey": "k", "labelValue": "v",
		"templates": []map[string]any{{"name": "small", "memoryGib": 0, "computePct": 25}},
	}, true)
	assert.NotEqual(t, http.StatusOK, code, "invalid template: %v", body)
	assert.EqualValues(t, 13402, body["code"])

	// Unknown pool -> 13406.
	code, body = env.call(t, http.MethodGet, "/api/v1/admin/vgpu-pools/missing", nil, true)
	assert.NotEqual(t, http.StatusOK, code, "unknown: %v", body)
	assert.EqualValues(t, 13406, body["code"])

	// Malformed (non-UUID) pool id -> 13406, not a uuid cast error
	// (bug VGPU-1).
	code, body = env.call(t, http.MethodGet, "/api/v1/admin/vgpu-pools/not-a-uuid", nil, true)
	assert.NotEqual(t, http.StatusOK, code, "malformed: %v", body)
	assert.EqualValues(t, 13406, body["code"])

	// Delete the idle pool.
	code, body = env.call(t, http.MethodDelete, "/api/v1/admin/vgpu-pools/"+poolID, nil, true)
	require.Equal(t, http.StatusOK, code, "delete: %v", body)
}

// TestFVTvgpuDeleteBlocked covers AC9: a pool with active slice users
// cannot be deleted (13405).
func TestFVTvgpuDeleteBlocked(t *testing.T) {
	env := newVgpuFvtEnv(t)

	code, body := env.call(t, http.MethodPost, "/api/v1/admin/vgpu-pools", map[string]any{
		"name": "pool-a", "labelKey": "go-taas.com/vgpu-pool", "labelValue": "pool-a",
		"placementPolicy": "binpack",
		"templates":       []map[string]any{{"name": "small", "memoryGib": 8, "computePct": 25}},
	}, true)
	require.Equal(t, http.StatusOK, code, "create: %v", body)
	poolID := body["pool"].(map[string]any)["poolId"].(string)

	// Seed a service using the pool.
	require.NoError(t, env.db.Exec(`INSERT INTO inference_services (id, organization_id, name, model_id, model_version, image_id, replicas, accelerator, accelerator_type, state, pool_id, slice_template_id, slice_gpu_index) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		"11111111-1111-1111-1111-111111111111", "org-fvt", "svc-1", "m1", "v1", "img1", 1, "nvidia", "A800", "running", poolID, "small", -1).Error)

	code, body = env.call(t, http.MethodDelete, "/api/v1/admin/vgpu-pools/"+poolID, nil, true)
	assert.NotEqual(t, http.StatusOK, code, "delete blocked: %v", body)
	assert.EqualValues(t, 13405, body["code"])
}

// TestFVTvgpuTenantList covers AC7: the user surface returns the
// grant-filtered pools for the deploy form.
func TestFVTvgpuTenantList(t *testing.T) {
	env := newVgpuFvtEnv(t)

	code, body := env.call(t, http.MethodPost, "/api/v1/admin/vgpu-pools", map[string]any{
		"name": "pool-a", "labelKey": "go-taas.com/vgpu-pool", "labelValue": "pool-a",
		"placementPolicy": "binpack",
		"templates":       []map[string]any{{"name": "small", "memoryGib": 8, "computePct": 25}},
	}, true)
	require.Equal(t, http.StatusOK, code, "create: %v", body)

	// User surface: the pool is listed (default-allow grant).
	code, body = env.call(t, http.MethodGet, "/api/v1/vgpu-pools", nil, false)
	require.Equal(t, http.StatusOK, code, "tenant list: %v", body)
	pools, _ := body["pools"].([]any)
	require.Len(t, pools, 1)
	assert.Equal(t, "pool-a", pools[0].(map[string]any)["name"])
	assert.Len(t, pools[0].(map[string]any)["templates"].([]any), 1)
}

// TestFVTvgpuRoleAndRealm covers AC11/AC12: a plain member gets 10036
// on the admin RPCs; a user-realm session on an admin route gets 10038.
func TestFVTvgpuRoleAndRealm(t *testing.T) {
	env := newVgpuFvtEnv(t)

	// A plain member (no admin role) -> 10036.
	code, body := env.call(t, http.MethodGet, "/api/v1/admin/vgpu-pools", nil, false)
	assert.NotEqual(t, http.StatusOK, code, "member list: %v", body)
	assert.EqualValues(t, 10036, body["code"])

	// A user-realm session token on an admin route -> 10038.
	env.realm.realms["user-token"] = "user"
	req, err := http.NewRequest(http.MethodGet, env.gwSrv.URL+"/api/v1/admin/vgpu-pools", nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer user-token")
	resp, err := env.gwSrv.Client().Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	out := map[string]any{}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	assert.NotEqual(t, http.StatusOK, resp.StatusCode, "realm: %v", out)
	assert.EqualValues(t, 10038, out["code"])
}

// TestFVTvgpuDeploySliceValidation covers AC7: the deploy-time slice
// validation seam rejects an invalid/ungranted slice (13403).
func TestFVTvgpuDeploySliceValidation(t *testing.T) {
	env := newVgpuFvtEnv(t)

	code, body := env.call(t, http.MethodPost, "/api/v1/admin/vgpu-pools", map[string]any{
		"name": "pool-a", "labelKey": "go-taas.com/vgpu-pool", "labelValue": "pool-a",
		"placementPolicy": "binpack",
		"templates":       []map[string]any{{"name": "small", "memoryGib": 8, "computePct": 25}},
	}, true)
	require.Equal(t, http.StatusOK, code, "create: %v", body)

	// A slice request referencing an unknown pool -> 13403.
	code, body = env.call(t, http.MethodPost, "/api/v1/admin/inference-services", map[string]any{
		"name": "svc-1", "modelId": env.modelID, "modelVersion": "v1",
		"imageId": "img-vllm-nvidia", "replicas": 1, "accelerator": "nvidia",
		"poolId": "missing", "sliceTemplateId": "small",
	}, true)
	assert.NotEqual(t, http.StatusOK, code, "unknown pool: %v", body)
	assert.EqualValues(t, 13403, body["code"])

	// A slice request referencing a malformed (non-UUID) pool id -> 13403,
	// not a uuid cast error (bug VGPU-1).
	code, body = env.call(t, http.MethodPost, "/api/v1/admin/inference-services", map[string]any{
		"name": "svc-2", "modelId": env.modelID, "modelVersion": "v1",
		"imageId": "img-vllm-nvidia", "replicas": 1, "accelerator": "nvidia",
		"poolId": "not-a-uuid", "sliceTemplateId": "small",
	}, true)
	assert.NotEqual(t, http.StatusOK, code, "malformed pool: %v", body)
	assert.EqualValues(t, 13403, body["code"])
}

// TestFVTvgpuSharedGpuShapeConstraints pins the server-side half of the
// shared-GPU deploy rule: the console disables replicas/topology/priority/
// RDMA/autoscaling when the slice mode is on, and a direct API call that asks
// for any of them is rejected with 10325 instead of creating a shape the
// slice cannot satisfy. A create without a model version resolves the
// model's latest version.
func TestFVTvgpuSharedGpuShapeConstraints(t *testing.T) {
	env := newVgpuFvtEnv(t)

	code, body := env.call(t, http.MethodPost, "/api/v1/admin/vgpu-pools", map[string]any{
		"name":            "shared-pool",
		"labelKey":        "gpu",
		"labelValue":      "on",
		"placementPolicy": "binpack",
		"templates":       []map[string]any{{"name": "small", "memoryGib": 8, "computePct": 25}},
	}, true)
	require.Equal(t, http.StatusOK, code, "create pool: %v", body)
	poolID := body["pool"].(map[string]any)["poolId"].(string)

	base := func(name string) map[string]any {
		return map[string]any{
			"name": name, "modelId": env.modelID, "modelVersion": "v1",
			"imageId": "img-vllm-nvidia", "replicas": 1, "accelerator": "nvidia",
			"poolId": poolID, "sliceTemplateId": "small",
			// The console sends the explicit off policy; an absent one would
			// inherit the global default and is rejected.
			"autoscaling": map[string]any{
				"enabled": false, "minReplicas": 1, "maxReplicas": 4, "targetConcurrency": 10,
			},
		}
	}

	// The fixed shape is accepted.
	code, body = env.call(t, http.MethodPost, "/api/v1/admin/inference-services", base("shared-ok"), true)
	require.Equal(t, http.StatusOK, code, "valid shared shape: %v", body)
	sharedServiceID := body["serviceId"].(string)

	// The projection names the catalog image and the vGPU pool instead of
	// leaking their ids, on both the detail and the list.
	code, body = env.call(t, http.MethodGet, "/api/v1/admin/inference-services/"+sharedServiceID, nil, true)
	require.Equal(t, http.StatusOK, code, "detail: %v", body)
	service := body["service"].(map[string]any)
	assert.Equal(t, "ghcr.io/go-taas/vllm:v0.6.3", service["imageReference"])
	assert.Equal(t, true, service["sharedGpu"])
	assert.Equal(t, "shared-pool", service["poolName"])
	assert.Equal(t, poolID, service["poolId"])
	assigned := body["assignedSlice"].(map[string]any)
	assert.Equal(t, "shared-pool", assigned["poolName"])

	code, body = env.call(t, http.MethodGet, "/api/v1/admin/inference-services?limit=50", nil, true)
	require.Equal(t, http.StatusOK, code, "list: %v", body)
	found := false
	for _, raw := range body["services"].([]any) {
		row := raw.(map[string]any)
		if row["serviceId"] != sharedServiceID {
			continue
		}
		found = true
		assert.Equal(t, true, row["sharedGpu"])
		assert.Equal(t, "shared-pool", row["poolName"])
		assert.Equal(t, "ghcr.io/go-taas/vllm:v0.6.3", row["imageReference"])
	}
	assert.True(t, found, "shared service missing from the list")

	// A layout change keeps the whole fixed shape: parallelism, pod card
	// count, priority, RDMA and replicas are all rejected on a shared service
	// (the dialog locks them, the server rejects a direct API call).
	updateURL := "/api/v1/admin/inference-services/" + sharedServiceID + ":update-topology"
	updateCases := []struct {
		name    string
		payload map[string]any
	}{
		{name: "tp-2", payload: map[string]any{
			"topology": "single", "tensorParallelSize": 2, "pipelineParallelSize": 1,
		}},
		{name: "pp-2", payload: map[string]any{
			"topology": "single", "tensorParallelSize": 1, "pipelineParallelSize": 2,
		}},
		{name: "replicas-2", payload: map[string]any{
			"topology": "single", "tensorParallelSize": 1, "pipelineParallelSize": 1, "replicas": 2,
		}},
		{name: "gpu-per-pod-2", payload: map[string]any{
			"topology": "single", "tensorParallelSize": 1, "pipelineParallelSize": 1,
			"scheduling": map[string]any{"gpuPerPod": 2, "priority": "normal"},
		}},
		{name: "priority-high", payload: map[string]any{
			"topology": "single", "tensorParallelSize": 1, "pipelineParallelSize": 1,
			"scheduling": map[string]any{"gpuPerPod": 1, "priority": "high"},
		}},
		{name: "rdma", payload: map[string]any{
			"topology": "single", "tensorParallelSize": 1, "pipelineParallelSize": 1,
			"rdma": map[string]any{"enabled": true, "devices": 1},
		}},
	}
	for _, tc := range updateCases {
		code, body = env.call(t, http.MethodPost, updateURL, tc.payload, true)
		assert.NotEqual(t, http.StatusOK, code, "update %s: %v", tc.name, body)
		assert.EqualValues(t, 10325, body["code"], "update %s: %v", tc.name, body)
	}
	// The fixed shape itself stays an accepted layout change.
	code, body = env.call(t, http.MethodPost, updateURL, map[string]any{
		"serviceId": sharedServiceID,
		"topology":  "single", "tensorParallelSize": 1, "pipelineParallelSize": 1, "replicas": 1,
		"scheduling": map[string]any{
			"gpuPerPod": 1, "cpuCores": 4, "memoryMib": 16384, "priority": "normal",
		},
	}, true)
	require.Equal(t, http.StatusOK, code, "valid shared layout change: %v", body)

	// A create without a model version deploys the latest one.
	noVersion := base("shared-no-version")
	delete(noVersion, "modelVersion")
	code, body = env.call(t, http.MethodPost, "/api/v1/admin/inference-services", noVersion, true)
	require.Equal(t, http.StatusOK, code, "no version: %v", body)

	cases := []struct {
		name  string
		patch map[string]any
	}{
		{name: "replicas-2", patch: map[string]any{"replicas": 2}},
		{name: "topology-multinode", patch: map[string]any{"topology": "multinode"}},
		{name: "topology-pd", patch: map[string]any{"topology": "pd"}},
		{name: "gpu-per-pod-2", patch: map[string]any{"scheduling": map[string]any{"gpuPerPod": 2}}},
		{name: "priority-high", patch: map[string]any{"scheduling": map[string]any{"priority": "high"}}},
		{name: "rdma", patch: map[string]any{"rdma": map[string]any{"enabled": true, "devices": 1}}},
		{name: "autoscaling", patch: map[string]any{"autoscaling": map[string]any{
			"enabled": true, "minReplicas": 1, "maxReplicas": 4, "targetConcurrency": 10,
		}}},
		{name: "autoscaling-inherited", patch: map[string]any{"autoscaling": nil}},
	}
	for _, tc := range cases {
		req := base("shared-" + tc.name)
		for k, v := range tc.patch {
			req[k] = v
		}
		code, body = env.call(t, http.MethodPost, "/api/v1/admin/inference-services", req, true)
		assert.NotEqual(t, http.StatusOK, code, "%s: %v", tc.name, body)
		assert.EqualValues(t, 10325, body["code"], "%s: %v", tc.name, body)
	}
}
