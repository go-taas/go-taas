package controller

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestServiceStateProviderObservesMockedDatabaseTransitions(t *testing.T) {
	ctx := context.Background()
	started := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)

	// This mutable fake represents the inference_services row. Mutating it
	// between calls simulates an operator changing the database while an
	// engine reconcile is waiting for readiness.
	state := "running"
	updatedAt := started
	found := true
	providerErr := error(nil)

	r := &k8sReconciler{}
	r.SetServiceStateProvider(func(_ context.Context, serviceID string) (string, time.Time, bool, error) {
		if serviceID != "service-1" {
			t.Fatalf("provider received service id %q, want service-1", serviceID)
		}
		return state, updatedAt, found, providerErr
	})

	if gotState, superseded := r.serviceStateSnapshot(ctx, "service-1", started); superseded || gotState != "running" {
		t.Fatalf("initial running state = (%q, %v), want (running, false)", gotState, superseded)
	}

	state = "stopped"
	updatedAt = started.Add(time.Second)
	if gotState, superseded := r.serviceStateSnapshot(ctx, "service-1", started); !superseded || gotState != "stopped" {
		t.Fatalf("stopped state = (%q, %v), want (stopped, true)", gotState, superseded)
	}

	state = "terminated"
	if gotState, superseded := r.serviceStateSnapshot(ctx, "service-1", started); !superseded || gotState != "terminated" {
		t.Fatalf("terminated state = (%q, %v), want (terminated, true)", gotState, superseded)
	}

	state = "pending"
	updatedAt = started.Add(-time.Second)
	if gotState, superseded := r.serviceStateSnapshot(ctx, "service-1", started); superseded || gotState != "pending" {
		t.Fatalf("older pending state = (%q, %v), want (pending, false)", gotState, superseded)
	}

	updatedAt = started.Add(time.Second)
	if gotState, superseded := r.serviceStateSnapshot(ctx, "service-1", started); !superseded || gotState != "pending" {
		t.Fatalf("newer pending state = (%q, %v), want (pending, true)", gotState, superseded)
	}

	found = false
	if _, superseded := r.serviceStateSnapshot(ctx, "service-1", started); !superseded {
		t.Fatal("missing database row must supersede the in-flight reconcile")
	}
}

func TestServiceStateProviderDatabaseErrorFailsOpen(t *testing.T) {
	r := &k8sReconciler{}
	r.SetServiceStateProvider(func(context.Context, string) (string, time.Time, bool, error) {
		return "", time.Time{}, false, errors.New("database temporarily unavailable")
	})

	if state, superseded := r.serviceStateSnapshot(context.Background(), "service-1", time.Now().UTC()); superseded || state != "" {
		t.Fatalf("database error snapshot = (%q, %v), want empty state and fail-open", state, superseded)
	}
}
