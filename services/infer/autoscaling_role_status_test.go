package infer

import (
	"testing"

	"gorm.io/datatypes"
)

func TestAutoscalingStatusFromRowIncludesRoleStatus(t *testing.T) {
	row := &InferenceService{
		AutoscalingRoleStatus: datatypes.JSON([]byte(`{"prefill":{"current_concurrency":4,"desired_groups":2,"ready_groups":1,"desired_pods":4,"ready_pods":2,"updated_pods":2},"decode":{"current_concurrency":7,"desired_groups":3,"ready_groups":3,"desired_pods":6,"ready_pods":6,"updated_pods":6}}`)),
	}
	status := autoscalingStatusFromRow(row)
	if status.RoleStatus["prefill"].CurrentConcurrency != 4 {
		t.Fatalf("Prefill concurrency = %d, want 4", status.RoleStatus["prefill"].CurrentConcurrency)
	}
	if status.RoleStatus["decode"].ReadyGroups != 3 {
		t.Fatalf("Decode ready groups = %d, want 3", status.RoleStatus["decode"].ReadyGroups)
	}
}
