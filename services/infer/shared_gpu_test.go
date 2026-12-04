package infer

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	inferv1 "github.com/go-taas/go-taas/proto/taas/infer/v1"

	apierrors "github.com/go-taas/go-taas/pkg/errors"
)

// sharedCreateRequest builds the smallest valid shared-GPU create request.
func sharedCreateRequest(modelID string) *inferv1.CreateInferenceServiceRequest {
	return &inferv1.CreateInferenceServiceRequest{
		Name: "shared-svc", ModelId: modelID, ModelVersion: "v1",
		ImageId: "img-vllm-nvidia", Replicas: 1, Accelerator: "nvidia",
		PoolId: "pool-a", SliceTemplateId: "small",
		// A shared service must say autoscaling is off; leaving the policy
		// out would inherit the global default, which may be on.
		Autoscaling: &inferv1.AutoscalingPolicy{
			Enabled: false, MinReplicas: 1, MaxReplicas: 4, TargetConcurrency: 10,
		},
	}
}

// TestCreateInferenceServiceSharedGpuShape pins the fixed shape of a shared-GPU
// service: one replica, one single-node pod, one slice per pod, no
// parallelism, autoscaling, priority class or RDMA device.
func TestCreateInferenceServiceSharedGpuShape(t *testing.T) {
	seedImageRegistry(t)
	svc, _, db := newInferTestService(t)
	modelID := seedModel(t, db, "qwen-3b", "v1")
	svc.SetSliceValidator(fakeSliceValidator{info: SliceTemplateInfo{MemoryGiB: 8, ComputePct: 25}})

	cases := []struct {
		name   string
		mutate func(*inferv1.CreateInferenceServiceRequest)
		ok     bool
	}{
		{name: "valid single-slice shape", ok: true},
		{
			name:   "more than one replica is rejected",
			mutate: func(r *inferv1.CreateInferenceServiceRequest) { r.Replicas = 2 },
		},
		{
			name: "multi-node topology is rejected",
			mutate: func(r *inferv1.CreateInferenceServiceRequest) {
				r.Topology = TopologyMultiNode
			},
		},
		{
			name: "pd topology is rejected",
			mutate: func(r *inferv1.CreateInferenceServiceRequest) {
				r.Topology = TopologyPD
				r.PrefillReplicas = 1
				r.DecodeReplicas = 1
			},
		},
		{
			name: "tensor parallelism is rejected",
			mutate: func(r *inferv1.CreateInferenceServiceRequest) {
				r.TensorParallelSize = 2
			},
		},
		{
			name: "pipeline parallelism is rejected",
			mutate: func(r *inferv1.CreateInferenceServiceRequest) {
				r.PipelineParallelSize = 2
			},
		},
		{
			name: "more than one accelerator per pod is rejected",
			mutate: func(r *inferv1.CreateInferenceServiceRequest) {
				r.Scheduling = &inferv1.PodScheduling{GpuPerPod: 2}
			},
		},
		{
			name: "a priority class is rejected",
			mutate: func(r *inferv1.CreateInferenceServiceRequest) {
				r.Scheduling = &inferv1.PodScheduling{Priority: PriorityHigh}
			},
		},
		{
			name: "an RDMA device is rejected",
			mutate: func(r *inferv1.CreateInferenceServiceRequest) {
				r.Rdma = &inferv1.RdmaConfig{Enabled: true}
			},
		},
		{
			name: "autoscaling is rejected",
			mutate: func(r *inferv1.CreateInferenceServiceRequest) {
				r.Autoscaling = &inferv1.AutoscalingPolicy{
					Enabled: true, MinReplicas: 1, MaxReplicas: 4, TargetConcurrency: 10,
				}
			},
		},
		{
			name: "an inherited autoscaling policy is rejected",
			mutate: func(r *inferv1.CreateInferenceServiceRequest) {
				r.Autoscaling = nil
			},
		},
	}

	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := sharedCreateRequest(modelID)
			// Service names are platform-unique; the cases share one DB.
			req.Name = fmt.Sprintf("shared-%d", i)
			if tc.mutate != nil {
				tc.mutate(req)
			}
			_, err := svc.CreateInferenceService(orgContext("org-1"), req)
			if tc.ok {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.EqualValues(t, apierrors.CodeInferSharedGPUConstraint, apierrors.CodeOf(err), err.Error())
		})
	}

	// A whole-card service keeps every option: the constraints apply only
	// when a pool was requested.
	whole := sharedCreateRequest(modelID)
	whole.Name = "whole-card"
	whole.PoolId, whole.SliceTemplateId = "", ""
	whole.Replicas, whole.Topology = 2, TopologyMultiNode
	whole.TensorParallelSize = 2
	whole.Scheduling = &inferv1.PodScheduling{Priority: PriorityHigh}
	whole.Rdma = &inferv1.RdmaConfig{Enabled: true}
	_, err := svc.CreateInferenceService(orgContext("org-1"), whole)
	require.NoError(t, err)
}

// TestSharedGpuScaleAndTopologyGuards pins the same invariant on the two
// later mutations that could break it: scaling and re-laying out the service.
func TestSharedGpuScaleAndTopologyGuards(t *testing.T) {
	seedImageRegistry(t)
	svc, _, db := newInferTestService(t)
	modelID := seedModel(t, db, "qwen-3b", "v1")
	svc.SetSliceValidator(fakeSliceValidator{info: SliceTemplateInfo{MemoryGiB: 8, ComputePct: 25}})

	resp, err := svc.CreateInferenceService(orgContext("org-1"), sharedCreateRequest(modelID))
	require.NoError(t, err)
	serviceID := resp.GetServiceId()

	_, err = svc.ScaleInferenceService(orgContext("org-1"), &inferv1.ScaleInferenceServiceRequest{
		ServiceId: serviceID, Replicas: 2,
	})
	assert.EqualValues(t, apierrors.CodeInferSharedGPUConstraint, apierrors.CodeOf(err))

	_, err = svc.UpdateInferenceServiceTopology(orgContext("org-1"), &inferv1.UpdateInferenceServiceTopologyRequest{
		ServiceId: serviceID, Topology: TopologyMultiNode, TensorParallelSize: 2, PipelineParallelSize: 1,
	})
	assert.EqualValues(t, apierrors.CodeInferSharedGPUConstraint, apierrors.CodeOf(err))

	// A layout change must keep the whole fixed shape, not just the topology
	// name: parallelism, pod card count, priority and RDMA are all rejected.
	_, err = svc.UpdateInferenceServiceTopology(orgContext("org-1"), &inferv1.UpdateInferenceServiceTopologyRequest{
		ServiceId: serviceID, Topology: TopologySingle, TensorParallelSize: 2, PipelineParallelSize: 1,
	})
	assert.EqualValues(t, apierrors.CodeInferSharedGPUConstraint, apierrors.CodeOf(err), "TP 2 on a slice")

	_, err = svc.UpdateInferenceServiceTopology(orgContext("org-1"), &inferv1.UpdateInferenceServiceTopologyRequest{
		ServiceId: serviceID, Topology: TopologySingle, TensorParallelSize: 1, PipelineParallelSize: 1,
		Replicas: 2,
	})
	assert.EqualValues(t, apierrors.CodeInferSharedGPUConstraint, apierrors.CodeOf(err), "two replicas on a slice")

	_, err = svc.UpdateInferenceServiceTopology(orgContext("org-1"), &inferv1.UpdateInferenceServiceTopologyRequest{
		ServiceId: serviceID, Topology: TopologySingle, TensorParallelSize: 1, PipelineParallelSize: 1,
		Scheduling: &inferv1.PodScheduling{GpuPerPod: 2, Priority: PriorityNormal},
	})
	assert.EqualValues(t, apierrors.CodeInferSharedGPUConstraint, apierrors.CodeOf(err), "two cards per pod")

	_, err = svc.UpdateInferenceServiceTopology(orgContext("org-1"), &inferv1.UpdateInferenceServiceTopologyRequest{
		ServiceId: serviceID, Topology: TopologySingle, TensorParallelSize: 1, PipelineParallelSize: 1,
		Scheduling: &inferv1.PodScheduling{GpuPerPod: 1, Priority: PriorityHigh},
	})
	assert.EqualValues(t, apierrors.CodeInferSharedGPUConstraint, apierrors.CodeOf(err), "priority class")

	_, err = svc.UpdateInferenceServiceTopology(orgContext("org-1"), &inferv1.UpdateInferenceServiceTopologyRequest{
		ServiceId: serviceID, Topology: TopologySingle, TensorParallelSize: 1, PipelineParallelSize: 1,
		Rdma: &inferv1.RdmaConfig{Enabled: true, Devices: 1},
	})
	assert.EqualValues(t, apierrors.CodeInferSharedGPUConstraint, apierrors.CodeOf(err), "RDMA request")

	// The fixed shape itself stays accepted.
	_, err = svc.UpdateInferenceServiceTopology(orgContext("org-1"), &inferv1.UpdateInferenceServiceTopologyRequest{
		ServiceId: serviceID, Topology: TopologySingle, TensorParallelSize: 1, PipelineParallelSize: 1,
		Replicas:   1,
		Scheduling: &inferv1.PodScheduling{GpuPerPod: 1, CpuCores: 4, MemoryMib: 16384, Priority: PriorityNormal},
	})
	assert.NoError(t, err, "the fixed single-slice shape is a valid layout change")
}

// TestCreateInferenceServiceDefaultsToLatestVersion pins the catalog rule: the
// version is an internal detail, so a create without one deploys the model's
// latest version.
func TestCreateInferenceServiceDefaultsToLatestVersion(t *testing.T) {
	seedImageRegistry(t)
	svc, client, db := newInferTestService(t)
	modelID := seedModel(t, db, "qwen-3b", "v2")

	resp, err := svc.CreateInferenceService(orgContext("org-1"), &inferv1.CreateInferenceServiceRequest{
		Name: "no-version-svc", ModelId: modelID,
		ImageId: "img-vllm-nvidia", Replicas: 1, Accelerator: "nvidia",
	})
	require.NoError(t, err)
	require.NotEmpty(t, resp.GetServiceId())

	repo, err := svc.repository()
	require.NoError(t, err)
	stored, err := repo.FindByIDAndOrganization(orgContext("org-1"), "org-1", resp.GetServiceId())
	require.NoError(t, err)
	assert.Equal(t, "v2", stored.ModelVersion)
	require.Len(t, client.published, 1)
}

// TestSharedGpuAutoscalingUpdateGuard keeps the invariant on the autoscaling
// RPC: a shared service may carry a disabled policy but must not be turned
// into an autoscaled multi-replica service.
func TestSharedGpuAutoscalingUpdateGuard(t *testing.T) {
	seedImageRegistry(t)
	svc, _, db := newInferTestService(t)
	modelID := seedModel(t, db, "qwen-3b", "v1")
	svc.SetSliceValidator(fakeSliceValidator{info: SliceTemplateInfo{MemoryGiB: 8, ComputePct: 25}})

	resp, err := svc.CreateInferenceService(orgContext("org-1"), sharedCreateRequest(modelID))
	require.NoError(t, err)
	serviceID := resp.GetServiceId()

	_, err = svc.UpdateInferenceServiceAutoscaling(orgContext("org-1"), &inferv1.UpdateInferenceServiceAutoscalingRequest{
		ServiceId: serviceID,
		Policy: &inferv1.AutoscalingPolicy{
			Enabled: true, MinReplicas: 1, MaxReplicas: 4, TargetConcurrency: 10,
		},
	})
	assert.EqualValues(t, apierrors.CodeInferSharedGPUConstraint, apierrors.CodeOf(err))

	_, err = svc.UpdateInferenceServiceAutoscaling(orgContext("org-1"), &inferv1.UpdateInferenceServiceAutoscalingRequest{
		ServiceId: serviceID,
		Policy: &inferv1.AutoscalingPolicy{
			Enabled: false, MinReplicas: 1, MaxReplicas: 4, TargetConcurrency: 10,
		},
	})
	require.NoError(t, err)
}
