package infer

import (
	"context"
	"strings"
)

// GatewayModelAccess enforces a serving service's access policy for a
// data-plane caller (feature: service access policy). It implements the
// server's GatewayModelAccessChecker: the gateway has already verified the
// caller's API key, and this decides whether that caller may use the model.
//
// The API-key owner is the caller: the user who created the key plus their
// organization and project. A restricted service lists subjects, and any one
// match admits the caller. An unrestricted service (no rows) is open to every
// platform user, which is the default.
//
// An unknown model is allowed here: the router answers it with "model does not
// exist", and inventing an access denial for a model that has no policy would
// only hide that.
func (s *Service) GatewayModelAccess(ctx context.Context, model, userID, organizationID, projectID string) (bool, string, error) {
	model = strings.TrimSpace(model)
	if model == "" {
		return true, "", nil
	}
	routes, err := s.ServingModelRoutes(ctx)
	if err != nil {
		return false, "", err
	}
	serviceName := strings.TrimSpace(routes[model])
	if serviceName == "" {
		return true, "", nil
	}
	repo, err := s.repository()
	if err != nil {
		return false, "", err
	}
	running, err := repo.ListRunning(ctx, 0)
	if err != nil {
		return false, "", err
	}
	var service *InferenceService
	for _, candidate := range running {
		if candidate.Name == serviceName {
			service = candidate
			break
		}
	}
	if service == nil {
		return true, "", nil
	}
	rows, err := repo.ListAccess(ctx, service.ID)
	if err != nil {
		return false, "", err
	}
	if len(rows) == 0 {
		return true, "", nil
	}
	for _, subject := range rows {
		switch strings.ToLower(strings.TrimSpace(subject.SubjectType)) {
		case "user":
			if userID != "" && subject.SubjectID == userID {
				return true, "", nil
			}
		case "org":
			if organizationID != "" && subject.SubjectID == organizationID {
				return true, "", nil
			}
		case "project":
			if projectID != "" && subject.SubjectID == projectID {
				return true, "", nil
			}
		}
	}
	return false, "the model is restricted to a listed set of users, organizations or projects", nil
}
