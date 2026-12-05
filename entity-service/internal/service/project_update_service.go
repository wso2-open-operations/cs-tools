// Copyright (c) 2026 WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
// Version 2.0 (the "License"); you may not use this file except
// in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

package service

import (
	"context"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/auth"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/middleware"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// pgProjectUpdateService implements ProjectUpdateService against Postgres,
// for DATA_SOURCE=postgres.
//
// It covers the PATCH /projects/{id} contract (domain.ProjectUpdateRequest)
// fields that have a real Postgres column to write to:
//   - EndDateClosureState/InvoiceDueDateClosureState/
//     ComplianceViolationClosureState -- project table columns of the same
//     name (migration 0014).
//   - SuspensionProcessOverridden -- project.suspension_process_overridden
//     (migration 0281); touches no closure state.
//   - SuspensionProcessState -- project.suspension_process_state (migration
//     0202), stored as sent and returned by GET/search.
//   - HasAgent/HasKbReferences -- the linked account's
//     ai_gen_response_enabled/smart_knowledge_base_suggestions_enabled
//     columns (migration 0012), the same mapping
//     ProjectRepository.GetProjectByID already reads from (see that file's
//     own doc comment for why the name doesn't match).
//
// ClosureState is recomputed by the repository in the same transaction, from the
// rule ServiceNow's "Update WSO2 Closure State" business rule applied.
//
// An allow-listed internal client (AccessService.ResolveScope is Unrestricted)
// may call without a user token; updated_by is then its client id.
type pgProjectUpdateService struct {
	repo     repository.ProjectRepository
	userRepo repository.UserRepository
	access   AccessService
}

// NewProjectUpdateService constructs a ProjectUpdateService backed by
// Postgres.
func NewProjectUpdateService(repo repository.ProjectRepository, userRepo repository.UserRepository, access AccessService) ProjectUpdateService {
	return &pgProjectUpdateService{repo: repo, userRepo: userRepo, access: access}
}

// UpdateProject implements ProjectUpdateService.
//
// Authorizes the caller against projectID before touching anything -- a
// write has no WHERE-clause scope predicate to fold the caller's
// AccessScope into the way a scoped list/by-id read does (see
// authorizeProject's own doc comment), so without this call any caller
// who merely holds the projects:update permission (customer_admin
// included, as of the AI Assistant settings toggle) could update any
// project's settings just by knowing its UUID -- a real IDOR, caught in
// review once that permission was first granted to an external-facing
// role.
func (s *pgProjectUpdateService) UpdateProject(ctx context.Context, id string, req domain.ProjectUpdateRequest) (domain.ProjectUpdateResponse, error) {
	// A nil access (only possible via direct construction -- routes.go always
	// wires a real AccessService) can't resolve anyone's scope, so it must
	// fail closed for every caller here, same as resolveUpdatedBy's own
	// identical guard on its separate no-token/M2M branch below.
	if s.access == nil {
		return domain.ProjectUpdateResponse{}, &apierror.UnauthorizedError{Msg: "x-user-id-token header is required"}
	}
	if _, err := authorizeProject(ctx, s.access, id); err != nil {
		return domain.ProjectUpdateResponse{}, err
	}
	if !hasStoredProjectFields(req) {
		return domain.ProjectUpdateResponse{}, &apierror.ValidationError{Msg: "at least one field must be provided"}
	}
	if req.OnboardingOwner != nil {
		if err := validateUUIDs("onboardingOwner", []string{*req.OnboardingOwner}); err != nil {
			return domain.ProjectUpdateResponse{}, err
		}
	}

	if _, err := repository.ParseOnboardingDates(req); err != nil {
		return domain.ProjectUpdateResponse{}, err
	}

	updatedBy, err := s.resolveUpdatedBy(ctx)
	if err != nil {
		return domain.ProjectUpdateResponse{}, err
	}

	result, err := s.repo.UpdateProject(ctx, id, req, updatedBy)
	if err != nil {
		return domain.ProjectUpdateResponse{}, err
	}

	return domain.ProjectUpdateResponse{
		Message: "Project updated successfully",
		Project: result,
	}, nil
}

// resolveUpdatedBy returns the user-token caller's email, or, with no user token,
// the client id of an allow-listed internal client.
func (s *pgProjectUpdateService) resolveUpdatedBy(ctx context.Context) (string, error) {
	token := middleware.UserIDTokenFromContext(ctx)
	if token == "" {
		if s.access == nil {
			return "", &apierror.UnauthorizedError{Msg: "x-user-id-token header is required"}
		}
		scope, err := s.access.ResolveScope(ctx)
		if err != nil {
			return "", err
		}
		if !scope.Unrestricted {
			return "", &apierror.UnauthorizedError{Msg: "x-user-id-token header is required"}
		}
		if clientID := auth.IdentityFromContext(ctx).ClientID; clientID != "" {
			return clientID, nil
		}
		return "internal-client", nil
	}
	email, err := emailFromJWT(token)
	if err != nil {
		return "", &apierror.ValidationError{Msg: "x-user-id-token: " + err.Error()}
	}
	user, err := s.userRepo.GetUserByEmail(ctx, email)
	if err != nil {
		return "", err
	}
	return user.Email, nil
}

// hasStoredProjectFields reports whether req sets a field Postgres stores.
func hasStoredProjectFields(req domain.ProjectUpdateRequest) bool {
	return req.HasAgent != nil || req.HasKbReferences != nil || req.EndDateClosureState != nil ||
		req.InvoiceDueDateClosureState != nil || req.ComplianceViolationClosureState != nil ||
		req.SuspensionProcessState != nil || req.ClosureState != nil || req.VerificationEnabled != nil ||
		req.SuspensionProcessOverridden != nil || req.OnboardingStatus != nil || req.OnboardingOwner != nil || hasOnboardingDates(req)
}

// hasOnboardingDates reports whether req sets any of the five onboarding dates.
func hasOnboardingDates(req domain.ProjectUpdateRequest) bool {
	return req.OnboardingStartDate != nil || req.OnboardingGoLivePlanDate != nil ||
		req.OnboardingGoLiveDate != nil || req.OnboardingExpiryDate != nil ||
		req.OnboardingProductionReadinessCompletionDate != nil
}
