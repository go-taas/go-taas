package infer

import (
	"strings"

	apierrors "github.com/go-taas/go-taas/pkg/errors"
	inferv1 "github.com/go-taas/go-taas/proto/taas/infer/v1"
)

// A shared-GPU service runs one vGPU slice, and a slice is one device in one
// pod on one node. That fixes the service's shape: one replica, the
// single-node topology, no tensor/pipeline parallelism, one accelerator per
// pod, no priority class and no RDMA device. The console disables those
// controls; these checks are the server-side half of the same rule (a direct
// API call must not create a shape the slice cannot satisfy).

// sharedGpuViolation builds the business error for a constraint breach.
func sharedGpuViolation(format string, args ...any) error {
	return apierrors.Newf(apierrors.CodeInferSharedGPUConstraint, format, args...)
}

// validateSharedGpuCreate enforces the fixed shape on a create request.
func validateSharedGpuCreate(req *inferv1.CreateInferenceServiceRequest) error {
	if strings.TrimSpace(req.GetPoolId()) == "" {
		return nil
	}
	if req.GetReplicas() != 1 {
		return sharedGpuViolation(
			"infer: a shared-GPU service runs exactly one replica, got %d", req.GetReplicas())
	}
	topology := strings.ToLower(strings.TrimSpace(req.GetTopology()))
	if topology != "" && topology != TopologySingle {
		return sharedGpuViolation(
			"infer: a shared-GPU service runs the single-node topology, got %q", req.GetTopology())
	}
	if req.GetTensorParallelSize() > 1 || req.GetPipelineParallelSize() > 1 {
		return sharedGpuViolation(
			"infer: a shared-GPU service runs one slice per pod and cannot use tensor/pipeline parallelism")
	}
	if sched := req.GetScheduling(); sched != nil {
		if sched.GetGpuPerPod() > 1 {
			return sharedGpuViolation(
				"infer: a shared-GPU pod requests one vGPU slice, got %d accelerators", sched.GetGpuPerPod())
		}
		if priority := strings.ToLower(strings.TrimSpace(sched.GetPriority())); priority != "" && priority != PriorityNormal {
			return sharedGpuViolation(
				"infer: a shared-GPU service does not support a priority class, got %q", sched.GetPriority())
		}
	}
	if rdma := req.GetRdma(); rdma != nil && rdma.GetEnabled() {
		return sharedGpuViolation("infer: a shared-GPU service cannot request RDMA devices")
	}
	// An omitted policy inherits the global default, which may be enabled;
	// a shared service must carry an explicit disabled policy so autoscaling
	// can never be inherited into a single-slice service.
	if as := req.GetAutoscaling(); as == nil || as.GetEnabled() {
		return sharedGpuViolation(
			"infer: a shared-GPU service cannot autoscale and must carry an explicitly disabled autoscaling policy")
	}
	return nil
}

// validateSharedGpuScale blocks a replica change that would break the slice
// shape (a scale to anything but one replica).
func validateSharedGpuScale(poolID string, replicas int) error {
	if strings.TrimSpace(poolID) == "" || replicas == 1 {
		return nil
	}
	return sharedGpuViolation(
		"infer: a shared-GPU service runs exactly one replica, got %d", replicas)
}

// validateSharedGpuTopology blocks a layout change that would leave the fixed
// slice shape: the slice is one device in one pod, so the topology is
// single-node with a world size of one (no tensor or pipeline parallelism).
func validateSharedGpuTopology(poolID string, spec TopologySpec) error {
	if strings.TrimSpace(poolID) == "" {
		return nil
	}
	if spec.Topology != TopologySingle ||
		spec.TensorParallelSize > 1 || spec.PipelineParallelSize > 1 {
		return sharedGpuViolation(
			"infer: a shared-GPU service runs one slice in the single-node topology without tensor/pipeline parallelism, got topology %q (TP %d, PP %d)",
			spec.Topology, spec.TensorParallelSize, spec.PipelineParallelSize)
	}
	return nil
}

// validateSharedGpuPodShape enforces the rest of the fixed shape on a layout
// change: one accelerator per pod, no priority class, no RDMA.
func validateSharedGpuPodShape(poolID string, scheduling *PodScheduling, rdma *RdmaSpec) error {
	if strings.TrimSpace(poolID) == "" {
		return nil
	}
	if scheduling != nil {
		if scheduling.GPUPerPod > 1 {
			return sharedGpuViolation(
				"infer: a shared-GPU pod requests one vGPU slice, got %d accelerators", scheduling.GPUPerPod)
		}
		if priority := strings.ToLower(strings.TrimSpace(scheduling.Priority)); priority != "" && priority != PriorityNormal {
			return sharedGpuViolation(
				"infer: a shared-GPU service does not support a priority class, got %q", scheduling.Priority)
		}
	}
	if rdma != nil && rdma.Enabled {
		return sharedGpuViolation("infer: a shared-GPU service cannot request RDMA devices")
	}
	return nil
}
