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
	"strings"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/auth"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/middleware"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// pgProjectUpdateService implements ProjectUpdateService against Postgres.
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
	scope, err := authorizeProject(ctx, s.access, id)
	if err != nil {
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

	// Only the project's own settings are open to a customer-side caller. The
	// closure-state fields and the other support-team fields are internal only,
	// even on a project the caller is a registered contact of.
	if !isInternalScope(scope) {
		if fields := internalOnlyProjectFields(req); len(fields) > 0 {
			return domain.ProjectUpdateResponse{}, &apierror.ForbiddenError{Msg: "only internal users may change " + strings.Join(fields, ", ")}
		}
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

// Project field rules for PATCH /projects/{id}:
//
//	field                                   customer-side   note
//	hasAgent, hasKbReferences               allowed         the project's AI assistant settings; the
//	                                                        customer portal sends these.
//	verificationEnabled                     allowed         the project's pending-verification setting;
//	                                                        the customer portal sends this.
//	endDateClosureState,                    internal only   inputs to the project's closure state.
//	  invoiceDueDateClosureState,
//	  complianceViolationClosureState
//	closureState                            internal only   direct override of the closure state.
//	suspensionProcessState,                 internal only   account closure process fields.
//	  suspensionProcessOverridden
//	onboardingStatus, onboardingOwner,      internal only   onboarding tracking.
//	  the five onboarding dates
//
// "Internal" is the same test as for case fields (isInternalScope).

// internalOnlyProjectFields names the fields in req that only an internal
// caller may set, in the order of the table above.
func internalOnlyProjectFields(req domain.ProjectUpdateRequest) []string {
	var fields []string
	add := func(set bool, name string) {
		if set {
			fields = append(fields, name)
		}
	}
	add(req.EndDateClosureState != nil, "endDateClosureState")
	add(req.InvoiceDueDateClosureState != nil, "invoiceDueDateClosureState")
	add(req.ComplianceViolationClosureState != nil, "complianceViolationClosureState")
	add(req.ClosureState != nil, "closureState")
	// != nil, not len > 0: an explicit JSON null is stored by the repository as
	// the literal null (like hasStoredProjectFields), so it must be refused here
	// too rather than treated as "not provided".
	add(req.SuspensionProcessState != nil, "suspensionProcessState")
	add(req.SuspensionProcessOverridden != nil, "suspensionProcessOverridden")
	add(req.OnboardingStatus != nil, "onboardingStatus")
	add(req.OnboardingOwner != nil, "onboardingOwner")
	add(req.OnboardingStartDate != nil, "onboardingStartDate")
	add(req.OnboardingGoLivePlanDate != nil, "onboardingGoLivePlanDate")
	add(req.OnboardingGoLiveDate != nil, "onboardingGoLiveDate")
	add(req.OnboardingExpiryDate != nil, "onboardingExpiryDate")
	add(req.OnboardingProductionReadinessCompletionDate != nil, "onboardingProductionReadinessCompletionDate")
	return fields
}
