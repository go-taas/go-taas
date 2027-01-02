package infer

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestStatusReportChangesUserVisibleState(t *testing.T) {
	previous := &InferenceService{State: StateRunning, AutoscalingState: "steady"}
	unchanged := statusReport{State: StateRunning, Autoscaling: &autoscalingStatusReport{State: "steady"}}
	if statusReportChangesUserVisibleState(previous, unchanged) {
		t.Fatal("identical periodic status must not notify")
	}
	scaling := unchanged
	scaling.Autoscaling = &autoscalingStatusReport{State: "scaling-up"}
	if !statusReportChangesUserVisibleState(previous, scaling) {
		t.Fatal("autoscaling state transition must notify")
	}
	lifecycle := unchanged
	lifecycle.State = StateFailed
	if !statusReportChangesUserVisibleState(previous, lifecycle) {
		t.Fatal("lifecycle state transition must notify")
	}
}

// TestIsValidReportedState verifies the set of states a controller report
// may carry: the scheduling and engine-start phases (queued, starting)
// included, pending and terminated excluded because the RPCs own them.
func TestIsValidReportedState(t *testing.T) {
	for _, state := range []string{StateQueued, StateStarting, StateDeploying, StateRunning, StateFailed} {
		assert.True(t, isValidReportedState(state), "%q must be reportable", state)
	}
	for _, state := range []string{StatePending, StateTerminated, "", "bogus"} {
		assert.False(t, isValidReportedState(state), "%q must not be reportable", state)
	}
}
