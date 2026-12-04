package infer

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// seedRunningServiceWithPolicy seeds one running service whose served model is
// the catalog model's name, optionally with an access policy.
func seedRunningServiceWithPolicy(t *testing.T, svc *Service, db *gorm.DB, modelName string) (*InferenceService, *InferenceServiceRepository) {
	t.Helper()
	repo, err := svc.repository()
	require.NoError(t, err)
	modelID := seedModel(t, db, modelName, "v1")
	row := &InferenceService{
		Name: "svc-a", ModelID: modelID, ModelVersion: "v1", ImageID: "img-1",
		Replicas: 1, State: StateRunning, OrganizationID: "org-1",
	}
	require.NoError(t, repo.Create(context.Background(), row))
	return row, repo
}

// TestGatewayModelAccessEnforcesPolicy pins the data-plane half of the access
// policy: the API-key owner (user, organization or project) that a restricted
// service lists is admitted, everyone else is denied, and an open service
// stays open.
func TestGatewayModelAccessEnforcesPolicy(t *testing.T) {
	seedImageRegistry(t)
	svc, _, db := newInferTestService(t)
	service, repo := seedRunningServiceWithPolicy(t, svc, db, "Qwen-Test")
	ctx := context.Background()

	// Open by default.
	allowed, _, err := svc.GatewayModelAccess(ctx, "Qwen-Test", "user-1", "org-1", "proj-1")
	require.NoError(t, err)
	assert.True(t, allowed, "an unrestricted service admits every platform user")

	require.NoError(t, repo.ReplaceAccess(ctx, service.ID, "admin", []*InferenceServiceAccess{
		{SubjectType: "org", SubjectID: "org-allowed"},
		{SubjectType: "user", SubjectID: "user-allowed"},
		{SubjectType: "project", SubjectID: "project-allowed"},
	}))

	cases := []struct {
		name                     string
		user, organization, proj string
		want                     bool
	}{
		{"matching user", "user-allowed", "org-other", "proj-other", true},
		{"matching organization", "user-other", "org-allowed", "proj-other", true},
		{"matching project", "user-other", "org-other", "project-allowed", true},
		{"no match", "user-other", "org-other", "proj-other", false},
	}
	for _, tc := range cases {
		allowed, reason, err := svc.GatewayModelAccess(ctx, "Qwen-Test", tc.user, tc.organization, tc.proj)
		require.NoError(t, err, tc.name)
		assert.Equal(t, tc.want, allowed, tc.name)
		if !tc.want {
			assert.NotEmpty(t, reason, tc.name)
		}
	}

	// An unknown model is not this check's business: routing rejects it.
	allowed, _, err = svc.GatewayModelAccess(ctx, "no-such-model", "user-1", "org-1", "proj-1")
	require.NoError(t, err)
	assert.True(t, allowed)
}
