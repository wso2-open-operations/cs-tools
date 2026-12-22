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
	"fmt"
	"strings"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/auth"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/middleware"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// validChangeRequestState/validChangeRequestImpact (shared_helpers.go) and
// validChangeRequestPriority/validChangeRequestRisk (below) restrict to the
// labels of change_request_state_enum/_impact_enum/_priority_enum/_risk_enum
// (migration 0043) -- each domain enum matches its
// column 1:1 (case-folded), except that the priority column also holds
// PLANNING (migration 0100), which is read back but never set. The category
// column is checked by the repository (changeRequestCategoryPGLabels).

type changeRequestService struct {
	// imageLinker validates and links the inline images of the description (nil: none).
	imageLinker InlineImageLinker
	repo        repository.ChangeRequestRepository
	// userRepo resolves the calling user's UUID from their x-user-id-token
	// for DecideChangeRequestApproval -- approval_stage_approver.
	// approver_user_id is a "user".id FK, not an email, so the JWT's email
	// alone isn't enough to match a row. See currentUser's own doc comment.
	userRepo repository.UserRepository
	// standardChanges is the standard change catalogue, set by
	// WithStandardChangeTemplates: a standard change is then raised from a
	// template. See prepareStandardChange.
	standardChanges standardChangeTemplateReader
}

// NewChangeRequestService constructs a ChangeRequestService backed by
// Postgres.
func NewChangeRequestService(repo repository.ChangeRequestRepository, userRepo repository.UserRepository) ChangeRequestService {
	return &changeRequestService{repo: repo, userRepo: userRepo}
}

// currentUser resolves the caller's full user record from their
// x-user-id-token -- same mechanism as timeCardService.currentUserID
// (case_service.go's CreateCaseComment originates it), except this returns
// the whole domain.User rather than just the id: DecideChangeRequestApproval
// needs both the id (to match approval_stage_approver.approver_user_id) and
// the email (to stamp updated_by, matching PatchChangeRequest's own
// actorEmail convention) from a single lookup.
func (s *changeRequestService) currentUser(ctx context.Context) (domain.User, error) {
	token := middleware.UserIDTokenFromContext(ctx)
	if token == "" {
		return domain.User{}, &apierror.UnauthorizedError{Msg: "x-user-id-token header is required"}
	}
	email, err := emailFromJWT(token)
	if err != nil {
		return domain.User{}, &apierror.ValidationError{Msg: "x-user-id-token: " + err.Error()}
	}
	return s.userRepo.GetUserByEmail(ctx, email)
}

func validateChangeRequestFilters(f domain.SearchChangeRequestsFilters) error {
	if err := validateUUIDs("filters.projectIds", f.ProjectIDs); err != nil {
		return err
	}
	for _, s := range f.States {
		if !validChangeRequestState[s] {
			return &apierror.ValidationError{Msg: "filters.states contains invalid value: " + string(s)}
		}
	}
	for _, i := range f.Impacts {
		if !validChangeRequestImpact[i] {
			return &apierror.ValidationError{Msg: "filters.impacts contains invalid value: " + string(i)}
		}
	}
	if err := validateSearchQuery(f.SearchQuery); err != nil {
		return err
	}
	return nil
}

// SearchChangeRequests implements ChangeRequestService.
func (s *changeRequestService) SearchChangeRequests(ctx context.Context, req domain.SearchChangeRequestsRequest) (domain.SearchChangeRequestsResponse, error) {
	if err := normalizePagination(&req.Pagination); err != nil {
		return domain.SearchChangeRequestsResponse{}, err
	}
	if err := validateChangeRequestFilters(req.Filters); err != nil {
		return domain.SearchChangeRequestsResponse{}, err
	}
	// Reuses validChangeRequestSortField/validChangeRequestSortOrder so an invalid sortBy is a 400
	// instead of silently falling back to created_on DESC here.
	if req.SortBy.Field != "" && !validChangeRequestSortField[req.SortBy.Field] && !postgresOnlyChangeRequestSortField[req.SortBy.Field] {
		return domain.SearchChangeRequestsResponse{}, &apierror.ValidationError{Msg: "sortBy.field contains invalid value: " + string(req.SortBy.Field)}
	}
	if req.SortBy.Order != "" && !validChangeRequestSortOrder[req.SortBy.Order] {
		return domain.SearchChangeRequestsResponse{}, &apierror.ValidationError{Msg: "sortBy.order contains invalid value: " + string(req.SortBy.Order)}
	}
	parsed, err := ParseChangeRequestFieldFilters(req.Filters.Filters, time.Now().UTC())
	if err != nil {
		return domain.SearchChangeRequestsResponse{}, err
	}
	if parsed.CreatedStartDate != nil && parsed.CreatedEndDate != nil && parsed.CreatedEndDate.Before(*parsed.CreatedStartDate) {
		return domain.SearchChangeRequestsResponse{}, &apierror.ValidationError{Msg: "filters: createdOn lte bound must not be before its gte bound"}
	}

	if err := applyChangeRequestListFilters(ctx, &req.Filters, parsed); err != nil {
		return domain.SearchChangeRequestsResponse{}, err
	}

	views, total, err := s.repo.SearchChangeRequests(ctx, req, parsed.CreatedStartDate, parsed.CreatedEndDate, parsed.Approval, parsed.AssignmentGroupIDs)
	if err != nil {
		return domain.SearchChangeRequestsResponse{}, err
	}

	return domain.SearchChangeRequestsResponse{
		ChangeRequests: views,
		Total:          total,
		Limit:          req.Pagination.Limit,
		Offset:         req.Pagination.Offset,
	}, nil
}

const defaultChangeRequestMaxGroups = 10

// postgresOnlyChangeRequestSortField: sort fields this data source accepts
// beyond the base set.
var postgresOnlyChangeRequestSortField = map[domain.ChangeRequestSortField]bool{
	domain.ChangeRequestSortFieldPlannedStartOn: true,
	domain.ChangeRequestSortFieldPlannedEndOn:   true,
}

// applyChangeRequestTagFilter hands the parsed "tag" filter to the repository
// (through the request's internal Tags / ExcludeTags). Tags are staff
// bookkeeping a customer never sees (GetChangeRequestByID leaves them null for a
// restricted caller), so filtering by them is refused for anyone but an
// Unrestricted caller: a customer's result would otherwise tell them which tags
// their change requests carry.
func applyChangeRequestTagFilter(ctx context.Context, f *domain.SearchChangeRequestsFilters, parsed parsedChangeRequestFilters) error {
	if len(parsed.Tags) == 0 && len(parsed.ExcludeTags) == 0 {
		return nil
	}
	if scope, ok := repository.CallerIdentityFromContext(ctx); !ok || !scope.Unrestricted {
		return &apierror.ForbiddenError{Msg: "filters: field \"tag\" is only available to internal callers"}
	}
	f.Tags = parsed.Tags
	f.ExcludeTags = parsed.ExcludeTags
	return nil
}

// applyChangeRequestListFilters hands every parsed filter the PostgreSQL search
// applies to the repository, through the request's internal fields. The tag
// filter is internal callers only (applyChangeRequestTagFilter).
func applyChangeRequestListFilters(ctx context.Context, f *domain.SearchChangeRequestsFilters, parsed parsedChangeRequestFilters) error {
	if err := applyChangeRequestTagFilter(ctx, f, parsed); err != nil {
		return err
	}
	if err := parseChangeRequestAnyOfPostgres(ctx, f); err != nil {
		return err
	}
	for _, t := range parsed.Types {
		if !repository.IsFilterableChangeRequestType(t) {
			return &apierror.ValidationError{Msg: "filters: type contains a value with no equivalent on this data source: " + string(t)}
		}
	}
	for _, b := range [][2]*time.Time{
		{parsed.UpdatedStart, parsed.UpdatedEnd},
		{parsed.PlannedStartFrom, parsed.PlannedStartTo},
		{parsed.PlannedEndFrom, parsed.PlannedEndTo},
	} {
		if b[0] != nil && b[1] != nil && b[1].Before(*b[0]) {
			return &apierror.ValidationError{Msg: "filters: a lte bound must not be before its gte bound"}
		}
	}
	f.AssignmentGroupIDs = parsed.AssignmentGroupIDs
	f.AssignedUserIDs = parsed.AssignedUserIDs
	f.UpdatedStart, f.UpdatedEnd = parsed.UpdatedStart, parsed.UpdatedEnd
	f.PlannedStartFrom, f.PlannedStartTo = parsed.PlannedStartFrom, parsed.PlannedStartTo
	f.PlannedEndFrom, f.PlannedEndTo = parsed.PlannedEndFrom, parsed.PlannedEndTo
	f.Types = parsed.Types
	return nil
}

// AggregateChangeRequests implements ChangeRequestService.
func (s *changeRequestService) AggregateChangeRequests(ctx context.Context, req domain.AggregateChangeRequestsRequest) (domain.AggregateResponse, error) {
	if err := validateChangeRequestFilters(req.Filters); err != nil {
		return domain.AggregateResponse{}, err
	}
	if req.GroupBy == "" {
		return domain.AggregateResponse{}, &apierror.ValidationError{Msg: "groupBy is required"}
	}
	maxGroups := req.MaxGroups
	if maxGroups <= 0 {
		maxGroups = defaultChangeRequestMaxGroups
	}
	parsed, err := ParseChangeRequestFieldFilters(req.Filters.Filters, time.Now().UTC())
	if err != nil {
		return domain.AggregateResponse{}, err
	}

	if err := applyChangeRequestListFilters(ctx, &req.Filters, parsed); err != nil {
		return domain.AggregateResponse{}, err
	}

	return s.repo.AggregateChangeRequests(ctx, req, req.GroupBy, maxGroups, parsed.CreatedStartDate, parsed.CreatedEndDate, parsed.Approval)
}

// GetChangeRequest implements ChangeRequestService.
func (s *changeRequestService) GetChangeRequest(ctx context.Context, id string) (domain.ChangeRequest, error) {
	if err := validateUUIDs("id", []string{id}); err != nil {
		return domain.ChangeRequest{}, err
	}
	return s.repo.GetChangeRequestByID(ctx, id)
}

// PatchChangeRequest implements ChangeRequestService.
func (s *changeRequestService) PatchChangeRequest(ctx context.Context, id string, req domain.PatchChangeRequestRequest) (domain.PatchChangeRequestResponse, error) {
	if err := validateUUIDs("id", []string{id}); err != nil {
		return domain.PatchChangeRequestResponse{}, err
	}
	// customerGroupId / environmentIds are no longer accepted (the Customer
	// Group is derived from the project's registered contacts; a deployment
	// carries its environment): refused before anything else is looked at.
	if err := repository.RejectRemovedPatchFields(req); err != nil {
		return domain.PatchChangeRequestResponse{}, err
	}
	ids := []string{}
	for _, pp := range []**string{req.RequestedByID} {
		if pp != nil && *pp != nil {
			ids = append(ids, **pp)
		}
	}
	for _, ptr := range []*string{req.ProjectID, req.CaseID, req.DeploymentID, req.DeployedProductID, req.ServiceID, req.ServiceOfferingID, req.AssignedEngineerID} {
		if ptr != nil {
			ids = append(ids, *ptr)
		}
	}
	if err := validateUUIDs("id", ids); err != nil {
		return domain.PatchChangeRequestResponse{}, err
	}
	if err := validateChangeRequestScopeLists(derefStrings(req.DeploymentIDs), derefStrings(req.DeploymentProductIDs)); err != nil {
		return domain.PatchChangeRequestResponse{}, err
	}
	if err := s.refuseBecomingStandard(ctx, id, req.Type); err != nil {
		return domain.PatchChangeRequestResponse{}, err
	}
	if req.Comment != nil && strings.TrimSpace(*req.Comment) == "" {
		return domain.PatchChangeRequestResponse{}, &apierror.ValidationError{Msg: "comment must not be empty"}
	}
	if req.WorkNote != nil && strings.TrimSpace(*req.WorkNote) == "" {
		return domain.PatchChangeRequestResponse{}, &apierror.ValidationError{Msg: "workNote must not be empty"}
	}
	if req.Impact != nil && !validChangeRequestImpact[*req.Impact] {
		return domain.PatchChangeRequestResponse{}, &apierror.ValidationError{Msg: "impact contains invalid value: " + string(*req.Impact)}
	}
	if req.State != nil && !validChangeRequestState[*req.State] {
		return domain.PatchChangeRequestResponse{}, &apierror.ValidationError{Msg: "state contains invalid value: " + string(*req.State)}
	}
	if req.Priority != nil && *req.Priority != nil {
		if err := validateChangeRequestPriority(**req.Priority); err != nil {
			return domain.PatchChangeRequestResponse{}, err
		}
	}
	if req.Title == nil && req.Description == nil && req.ProjectID == nil && req.CaseID == nil &&
		req.DeploymentID == nil && req.DeployedProductID == nil && req.ServiceID == nil &&
		req.ServiceOfferingID == nil && req.AssignedEngineerID == nil &&
		req.AssignedTeamID == nil && req.PlannedStartOn == nil && req.PlannedEndOn == nil &&
		req.Impact == nil && req.State == nil && req.Type == nil && req.Justification == nil &&
		req.ImpactDescription == nil && req.ServiceOutage == nil && req.CommunicationPlan == nil &&
		req.RollbackPlan == nil && req.TestPlan == nil && req.IsCustomerApproved == nil &&
		req.IsCustomerReviewed == nil && req.RequestApproval == nil &&
		req.IsPlanningVisibleToCustomers == nil &&
		req.ImplementationPlan == nil && req.Priority == nil && req.Category == nil &&
		req.RequestedByID == nil && req.AffectedServicesText == nil && req.AffectedComponentsText == nil &&
		req.RollbackDurationText == nil && req.ImplementationDeviation == nil &&
		req.OnHold == nil && req.OnHoldReason == nil &&
		req.CustomerApprovalRequired == nil && req.CustomerReviewRequired == nil &&
		req.ConfirmCustomerUpdatedDate == nil &&
		req.DeploymentIDs == nil && req.DeploymentProductIDs == nil &&
		req.Comment == nil && req.WorkNote == nil && req.DurationInput == nil {
		return domain.PatchChangeRequestResponse{}, &apierror.ValidationError{Msg: "at least one field must be provided"}
	}
	// Accepted by the contract but with no Postgres column behind it: reject
	// rather than silently drop it.
	if req.DurationInput != nil {
		return domain.PatchChangeRequestResponse{}, &apierror.ValidationError{Msg: "durationInput is not supported on this data source"}
	}

	token := middleware.UserIDTokenFromContext(ctx)
	if token == "" {
		return domain.PatchChangeRequestResponse{}, &apierror.UnauthorizedError{Msg: "x-user-id-token header is required"}
	}
	email, err := emailFromJWT(token)
	if err != nil {
		return domain.PatchChangeRequestResponse{}, &apierror.ValidationError{Msg: "x-user-id-token: " + err.Error()}
	}

	cr, err := s.repo.PatchChangeRequest(ctx, id, req, email)
	if err != nil {
		return domain.PatchChangeRequestResponse{}, err
	}

	return domain.PatchChangeRequestResponse{
		Message:       "Change request updated successfully",
		ChangeRequest: cr,
	}, nil
}

// CreateChangeRequest implements ChangeRequestService; see
// createChangeRequestPortal.
func (s *changeRequestService) CreateChangeRequest(ctx context.Context, req domain.CreateChangeRequestRequest) (domain.CreateChangeRequestResponse, error) {
	// customerGroupId / environmentIds are no longer accepted (see
	// repository.RejectRemovedCreateFields); refused before anything else.
	if err := repository.RejectRemovedCreateFields(req); err != nil {
		return domain.CreateChangeRequestResponse{}, err
	}
	// A standard change is raised from a standard change template, whose content
	// is filled in here: before every other check (they then judge the rendered
	// values) and before ServiceNow is called.
	req, err := s.prepareStandardChange(ctx, req)
	if err != nil {
		return domain.CreateChangeRequestResponse{}, err
	}
	if err := validateCreateChangeRequestLevels(req); err != nil {
		return domain.CreateChangeRequestResponse{}, err
	}
	// Inline images of the description were uploaded as drafts of the project;
	// checked before anything is created, linked once the record exists.
	projectID, description := "", ""
	if req.ProjectID != nil {
		projectID = *req.ProjectID
	}
	if req.Description != nil {
		description = *req.Description
	}
	email, err := validateDescriptionImages(ctx, s.imageLinker, projectID, description)
	if err != nil {
		return domain.CreateChangeRequestResponse{}, err
	}
	resp, err := s.createChangeRequestPortal(ctx, req)
	if err == nil {
		linkDescriptionImages(ctx, s.imageLinker, resp.ChangeRequest.ID, projectID, email, description)
	}
	return resp, err
}

// WithChangeRequestInlineImageLinker attaches the linker that validates and
// links the inline images of a change request's description on create. A no-op
// if svc is not a *changeRequestService or l is nil.
func WithChangeRequestInlineImageLinker(svc ChangeRequestService, l InlineImageLinker) ChangeRequestService {
	if cs, ok := svc.(*changeRequestService); ok && l != nil {
		cs.imageLinker = l
	}
	return svc
}

// validChangeRequestRisk is change_request_risk_enum's label set (migration
// 0043), as the domain spells it.
var validChangeRequestRisk = map[domain.ChangeRequestRisk]bool{
	domain.ChangeRequestRiskHigh:     true,
	domain.ChangeRequestRiskModerate: true,
	domain.ChangeRequestRiskLow:      true,
}

// validChangeRequestPriority is the allow-list for CreateChangeRequestRequest.Priority
// and PatchChangeRequestRequest.Priority.
var validChangeRequestPriority = map[domain.ChangeRequestPriority]bool{
	domain.ChangeRequestPriorityCritical: true,
	domain.ChangeRequestPriorityHigh:     true,
	domain.ChangeRequestPriorityModerate: true,
	domain.ChangeRequestPriorityLow:      true,
}

// validateChangeRequestPriority refuses a priority this API does not set, on
// create and on PATCH alike: anything but critical, high, moderate or low,
// spelled exactly so. planning is refused too. change_request_priority_enum
// holds PLANNING (migration 0100) for rows migrated from the previous system,
// which read back "planning", but no write of this API sets it.
func validateChangeRequestPriority(p domain.ChangeRequestPriority) error {
	if !validChangeRequestPriority[p] {
		return &apierror.ValidationError{Msg: "priority must be one of critical, high, moderate or low"}
	}
	return nil
}

// validateCreateChangeRequestLevels checks a create's priority, impact and risk
// against the values this API sets, before anything is written to PostgreSQL.
func validateCreateChangeRequestLevels(req domain.CreateChangeRequestRequest) error {
	if req.Priority != nil {
		if err := validateChangeRequestPriority(*req.Priority); err != nil {
			return err
		}
	}
	if req.Impact != nil && !validChangeRequestImpact[*req.Impact] {
		return &apierror.ValidationError{Msg: "impact must be one of high, medium or low"}
	}
	if req.Risk != nil && !validChangeRequestRisk[*req.Risk] {
		return &apierror.ValidationError{Msg: "risk must be one of high, moderate or low"}
	}
	return nil
}

// createChangeRequestPortal implements CreateChangeRequest -- numbered by
// migration 0140's next_portal_work_item_number() (see CLAUDE.md, "CreateCase
// and case numbers"). createdBy is resolved from the caller's own JWT email
// claim (middleware.UserIDTokenFromContext + emailFromJWT).
func (s *changeRequestService) createChangeRequestPortal(ctx context.Context, req domain.CreateChangeRequestRequest) (domain.CreateChangeRequestResponse, error) {
	token := middleware.UserIDTokenFromContext(ctx)
	if token == "" {
		return domain.CreateChangeRequestResponse{}, &apierror.UnauthorizedError{Msg: "x-user-id-token header is required"}
	}
	createdBy, err := emailFromJWT(token)
	if err != nil {
		return domain.CreateChangeRequestResponse{}, &apierror.ValidationError{Msg: "x-user-id-token: " + err.Error()}
	}
	// The type is mandatory and must be standard/normal/emergency: it decides
	// the whole approval flow (see repository.ValidateCreateChangeRequestType).
	if err := repository.ValidateCreateChangeRequestType(req.Type); err != nil {
		return domain.CreateChangeRequestResponse{}, err
	}
	if !repository.ChangeRequestTypeSupported(*req.Type) {
		return domain.CreateChangeRequestResponse{}, &apierror.ValidationError{Msg: fmt.Sprintf("type %q is not supported on the PostgreSQL data source", *req.Type)}
	}
	// An Emergency change takes no customer step.
	if err := repository.ValidateCreateChangeRequestCustomerGates(req.Type, req.CustomerApprovalRequired, req.CustomerReviewRequired); err != nil {
		return domain.CreateChangeRequestResponse{}, err
	}
	if err := validateChangeRequestCreateScope(req); err != nil {
		return domain.CreateChangeRequestResponse{}, err
	}
	return s.repo.CreateChangeRequest(ctx, req, createdBy)
}

// GetChangeRequestApprovals implements ChangeRequestService.
func (s *changeRequestService) GetChangeRequestApprovals(ctx context.Context, id string) (domain.ChangeRequestApprovals, error) {
	if err := validateUUIDs("id", []string{id}); err != nil {
		return domain.ChangeRequestApprovals{}, err
	}
	return s.repo.GetChangeRequestApprovals(s.withApprovalViewer(ctx), id)
}

// withApprovalViewer makes sure the caller identity on ctx names the person
// reading the approvals, so the repository can compute each approver row's
// CanDecide for them.
//
// AccessService.ResolveScope only fills SearchScope.ViewerEmail on some
// branches (a customer-scoped user, or the CSM portal backend client with a
// matching-domain user). An internal user resolved from the user token alone
// (scopeForUser's internal branch), or any caller behind an M2M client id,
// comes back Unrestricted with an EMPTY ViewerEmail -- and the repository's
// markCanDecide treats an empty ViewerEmail as "viewer unknown" and leaves
// every canDecide false, so the portal rendered Approve/Reject disabled for
// the very approver the row belongs to. DecideChangeRequestApproval
// identifies its caller from the x-user-id-token (currentUser), so the same
// source is used here, keeping "may decide" and "decided" consistent.
//
// Only fills a missing email and never invents an identity: with none on ctx
// the repository still fails closed. ViewerEmail on an Unrestricted scope has
// no effect on row visibility.
func (s *changeRequestService) withApprovalViewer(ctx context.Context) context.Context {
	scope, ok := repository.CallerIdentityFromContext(ctx)
	if !ok || strings.TrimSpace(scope.ViewerEmail) != "" {
		return ctx
	}
	email := auth.IdentityFromContext(ctx).UserEmail
	if email == "" {
		if token := middleware.UserIDTokenFromContext(ctx); token != "" {
			email, _ = emailFromJWT(token)
		}
	}
	if strings.TrimSpace(email) == "" {
		return ctx
	}
	scope.ViewerEmail = email
	return repository.WithCallerIdentity(ctx, scope)
}

// DecideChangeRequestApproval implements ChangeRequestService.
func (s *changeRequestService) DecideChangeRequestApproval(ctx context.Context, id, decision string) (domain.ChangeRequestApprovalDecisionResponse, error) {
	if err := validateUUIDs("id", []string{id}); err != nil {
		return domain.ChangeRequestApprovalDecisionResponse{}, err
	}
	// Only "approved"/"rejected" are accepted, and approval_stage_approver.state (renamed from status by migration
	// 0138, values UPPER_SNAKE_CASE) stores them uppercased -- the repository
	// does that one conversion (strings.ToUpper at the UPDATE) -- so there is
	// no separate translation table to keep in lockstep here.
	if !changeRequestApprovalDecisions[decision] {
		return domain.ChangeRequestApprovalDecisionResponse{}, &apierror.ValidationError{Msg: fmt.Sprintf("invalid decision %q", decision)}
	}

	user, err := s.currentUser(ctx)
	if err != nil {
		return domain.ChangeRequestApprovalDecisionResponse{}, err
	}

	approvalID, err := s.repo.DecideChangeRequestApproval(ctx, id, user.ID, decision, user.Email)
	if err != nil {
		return domain.ChangeRequestApprovalDecisionResponse{}, err
	}

	return domain.ChangeRequestApprovalDecisionResponse{
		ID:    approvalID,
		State: decision,
	}, nil
}

// GetChangeRequestLinkOptions implements ChangeRequestService.
func (s *changeRequestService) GetChangeRequestLinkOptions(ctx context.Context, req domain.ChangeRequestLinkOptionsRequest) (domain.ChangeRequestLinkOptionsResponse, error) {
	if strings.TrimSpace(req.ProjectID) == "" {
		return domain.ChangeRequestLinkOptionsResponse{}, &apierror.ValidationError{Msg: "projectId is required"}
	}
	if err := validateUUIDs("projectId", []string{req.ProjectID}); err != nil {
		return domain.ChangeRequestLinkOptionsResponse{}, err
	}
	if err := validateChangeRequestScopeLists(req.DeploymentIDs, nil); err != nil {
		return domain.ChangeRequestLinkOptionsResponse{}, err
	}
	return s.repo.GetChangeRequestLinkOptions(ctx, req)
}

// maxChangeRequestScopeIDs caps each id list of the customer-scope fields.
const maxChangeRequestScopeIDs = 100

func derefStrings(p *[]string) []string {
	if p == nil {
		return nil
	}
	return *p
}

// validateChangeRequestScopeLists checks the shape of the deployment,
// and deployment-product id lists: UUIDs, bounded. Whether they
// fit together is the repository's to judge.
func validateChangeRequestScopeLists(deploymentIDs, deploymentProductIDs []string) error {
	for _, l := range []struct {
		field string
		ids   []string
	}{{"deploymentIds", deploymentIDs}, {"deploymentProductIds", deploymentProductIDs}} {
		if len(l.ids) > maxChangeRequestScopeIDs {
			return &apierror.ValidationError{Msg: fmt.Sprintf("%s must contain at most %d entries", l.field, maxChangeRequestScopeIDs)}
		}
		if err := validateUUIDs(l.field, l.ids); err != nil {
			return err
		}
	}
	return nil
}

// validateChangeRequestCreateScope checks the shape of the create request's
// customer-scope fields (the repository judges how they fit together).
func validateChangeRequestCreateScope(req domain.CreateChangeRequestRequest) error {
	if req.ProjectID != nil {
		if err := validateUUIDs("projectId", []string{*req.ProjectID}); err != nil {
			return err
		}
	}
	return validateChangeRequestScopeLists(req.DeploymentIDs, req.DeploymentProductIDs)
}
