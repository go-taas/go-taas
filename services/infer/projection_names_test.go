package infer

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	inferv1 "github.com/go-taas/go-taas/proto/taas/infer/v1"
)

// fakePoolNameResolver resolves pool ids to display names.
type fakePoolNameResolver struct{ names map[string]string }

func (f fakePoolNameResolver) PoolName(_ context.Context, poolID string) (string, error) {
	return f.names[poolID], nil
}

// TestServiceProjectionNames pins the fields the console needs but the row
// does not carry: the catalog image reference, the shared-GPU flag, and the
// vGPU pool's display name on both the summary and the assigned slice.
func TestServiceProjectionNames(t *testing.T) {
	seedImageRegistry(t)
	svc, _, _ := newInferTestService(t)
	svc.SetPoolNameResolver(fakePoolNameResolver{names: map[string]string{"pool-a": "pool-display"}})
	ctx := context.Background()

	repo, err := svc.repository()
	require.NoError(t, err)
	shared := seedService(t, repo, "org-1", "shared-svc", StateRunning, time.Now())
	_ = seedService(t, repo, "org-1", "whole-svc", StateRunning, time.Now())
	require.NoError(t, repo.DB(ctx).Model(&InferenceService{}).Where("id = ?", shared.ID).Updates(map[string]any{
		"pool_id": "pool-a", "slice_template_id": "small",
		"slice_memory_gib": 8, "slice_compute_pct": 25, "slice_node_id": "node-a", "slice_gpu_index": 0,
	}).Error)

	detail, err := svc.GetInferenceService(orgContext("org-1"), &inferv1.GetInferenceServiceRequest{ServiceId: shared.ID})
	require.NoError(t, err)
	assert.Equal(t, "ghcr.io/go-taas/vllm-test:v0.6.3", detail.GetService().GetImageReference())
	assert.True(t, detail.GetService().GetSharedGpu())
	assert.Equal(t, "pool-a", detail.GetService().GetPoolId())
	assert.Equal(t, "pool-display", detail.GetService().GetPoolName())
	require.NotNil(t, detail.GetAssignedSlice())
	assert.Equal(t, "pool-display", detail.GetAssignedSlice().GetPoolName())

	list, err := svc.ListInferenceServices(orgContext("org-1"), &inferv1.ListInferenceServicesRequest{})
	require.NoError(t, err)
	byName := map[string]*inferv1.InferenceServiceSummary{}
	for _, s := range list.GetServices() {
		byName[s.GetName()] = s
	}
	require.Contains(t, byName, "shared-svc")
	assert.True(t, byName["shared-svc"].GetSharedGpu())
	assert.Equal(t, "pool-display", byName["shared-svc"].GetPoolName())
	assert.Equal(t, "ghcr.io/go-taas/vllm-test:v0.6.3", byName["shared-svc"].GetImageReference())
	// A whole-card service keeps the flag off and has no pool fields.
	require.Contains(t, byName, "whole-svc")
	assert.False(t, byName["whole-svc"].GetSharedGpu())
	assert.Empty(t, byName["whole-svc"].GetPoolId())
	assert.Empty(t, byName["whole-svc"].GetPoolName())
}
