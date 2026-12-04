package vgpu

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/go-taas/go-taas/pkg/mq"

	apierrors "github.com/go-taas/go-taas/pkg/errors"
)

func TestMembershipConsumerHandle(t *testing.T) {
	proj := NewMembershipProjection()
	consumer := NewMembershipConsumer(mq.NewFake(), proj)

	// A valid snapshot applies to the projection.
	snap := inventorySnapshot{
		Nodes: []acceleratorNode{
			{
				NodeID: "n1", Name: "node-a",
				Labels: map[string]string{"go-taas.com/vgpu-pool": "pool-a"},
				GPUs: []acceleratorGPU{{
					Index: 0, Model: "A800",
					Slices: []sliceAllocation{{TemplateName: "small", ServiceID: "s1", MemoryGiB: 8, ComputePct: 25}},
				}},
			},
		},
	}
	body, err := json.Marshal(snap)
	require.NoError(t, err)
	require.NoError(t, consumer.handle(context.Background(), mq.Message{Subject: "accelerator.inventory", Body: body}))

	assert.Equal(t, int64(1), proj.NodeCount("pool-a", "go-taas.com/vgpu-pool", "pool-a"))

	// A malformed snapshot is skipped without error.
	require.NoError(t, consumer.handle(context.Background(), mq.Message{Subject: "accelerator.inventory", Body: []byte("{bad")}))
}

func TestMembershipUtilization(t *testing.T) {
	proj := NewMembershipProjection()
	proj.Replace(map[string]*acceleratorNode{
		"n1": {
			NodeID: "n1", Name: "node-a",
			Labels: map[string]string{"go-taas.com/vgpu-pool": "pool-a"},
			GPUs: []acceleratorGPU{{
				Index: 0, Model: "A800",
				Slices: []sliceAllocation{{TemplateName: "small", ServiceID: "s1", MemoryGiB: 8, ComputePct: 25}},
			}},
		},
	})
	// The snapshot carries neither slot counts nor card memory: the last
	// fallback measures the cards that carry slices, so the only card in the
	// pool is fully used.
	assert.Equal(t, int64(100), proj.Utilization("pool-a", "go-taas.com/vgpu-pool", "pool-a"))
}

func TestMembershipConsumerRun(_ *testing.T) {
	client := mq.NewFake()
	proj := NewMembershipProjection()
	consumer := NewMembershipConsumer(client, proj)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- consumer.Run(ctx)
	}()
	cancel()
	<-done
}

func TestRepositoryCreateUniqueViolation(t *testing.T) {
	db := newTestDB(t)
	repo := NewRepository(db)
	ctx := context.Background()

	pool := &VGPUPool{ID: "p1", Name: "pool-a", LabelKey: "k", LabelValue: "v", PlacementPolicy: PolicyBinpack}
	require.NoError(t, repo.CreateVGPUPool(ctx, pool))
	// Duplicate name maps to CodeVGPUPoolInvalid.
	err := repo.CreateVGPUPool(ctx, &VGPUPool{ID: "p2", Name: "pool-a", LabelKey: "k", LabelValue: "v"})
	assert.EqualValues(t, apierrors.CodeVGPUPoolInvalid, apierrors.CodeOf(err))
}

// TestMembershipMatchesAnyNodeLabel pins the fix for a pool created with
// HAMi's own opt-in label (gpu=on) reporting zero nodes: membership must
// match the full node-label set the Controller publishes, and must fall
// back to the legacy accelerator-label subset for a snapshot from an
// older Controller.
func TestMembershipMatchesAnyNodeLabel(t *testing.T) {
	proj := NewMembershipProjection()
	proj.Replace(map[string]*acceleratorNode{
		"n1": {
			NodeID: "n1", Name: "node-a",
			NodeLabels: map[string]string{"gpu": "on", "kubernetes.io/hostname": "node-a"},
		},
		"n2": {
			NodeID: "n2", Name: "node-b",
			NodeLabels: map[string]string{"gpu": "off"},
		},
		"n3": {
			NodeID: "n3", Name: "node-c",
			// Legacy snapshot: no node_labels, only the accelerator subset.
			Labels: map[string]string{"go-taas.com/vgpu-pool": "pool-legacy"},
		},
	})

	assert.Equal(t, int64(1), proj.NodeCount("pool", "gpu", "on"))
	assert.Equal(t, int64(1), proj.NodeCount("pool", "kubernetes.io/hostname", "node-a"))
	assert.Equal(t, int64(0), proj.NodeCount("pool", "gpu", "missing"))
	assert.Len(t, proj.Nodes("pool", "gpu", "on"), 1)
	// A snapshot from an older Controller still resolves through labels.
	assert.Equal(t, int64(1), proj.NodeCount("pool-legacy", "go-taas.com/vgpu-pool", "pool-legacy"))
}

// TestMembershipUtilizationUsesSliceCapacity pins the pool utilization: it is
// the member nodes' allocated slice capacity over their total slice capacity,
// so a pool with two of twenty slices used reads 10%, not the 0% the old
// memory-only accumulator produced (it never accumulated a total).
func TestMembershipUtilizationUsesSliceCapacity(t *testing.T) {
	proj := NewMembershipProjection()
	proj.Replace(map[string]*acceleratorNode{
		"n1": {
			NodeID: "n1", Name: "node-a", NodeLabels: map[string]string{"gpu": "on"},
			VGPUSlicing: true, VGPUSlotsTotal: 20, VGPUSlotsAllocated: 2,
		},
		"n2": {
			NodeID: "n2", Name: "node-b", NodeLabels: map[string]string{"gpu": "on"},
			VGPUSlicing: true, VGPUSlotsTotal: 10, VGPUSlotsAllocated: 0,
		},
		"n3": {
			// Not a pool member: its capacity must not dilute the pool.
			NodeID: "n3", NodeLabels: map[string]string{"gpu": "off"},
			VGPUSlicing: true, VGPUSlotsTotal: 100, VGPUSlotsAllocated: 100,
		},
	})
	// 2 of 30 slices used.
	assert.EqualValues(t, 6, proj.Utilization("pool", "gpu", "on"))

	// A snapshot without slot counts falls back to allocated card memory.
	legacy := NewMembershipProjection()
	legacy.Replace(map[string]*acceleratorNode{
		"n1": {
			NodeID: "n1", NodeLabels: map[string]string{"gpu": "on"},
			GPUs: []acceleratorGPU{
				{MemoryMib: 24564, Slices: []sliceAllocation{{TemplateName: "small", MemoryGiB: 8}}},
				{MemoryMib: 24564, Slices: []sliceAllocation{{TemplateName: "small", MemoryGiB: 8}}},
			},
		},
	})
	assert.EqualValues(t, 33, legacy.Utilization("pool", "gpu", "on"))

	// No capacity at all reads 0 rather than dividing by zero.
	empty := NewMembershipProjection()
	empty.Replace(map[string]*acceleratorNode{
		"n1": {NodeID: "n1", NodeLabels: map[string]string{"gpu": "on"}},
	})
	assert.EqualValues(t, 0, empty.Utilization("pool", "gpu", "on"))
}
