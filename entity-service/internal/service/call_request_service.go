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
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/middleware"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

type callRequestService struct {
	repo     repository.CallRequestRepository
	userRepo repository.UserRepository
}

// NewCallRequestService constructs a CallRequestService backed by Postgres
// (customer_call, migration 0073).
func NewCallRequestService(repo repository.CallRequestRepository, userRepo repository.UserRepository) CallRequestService {
	return &callRequestService{repo: repo, userRepo: userRepo}
}

// callerEmail resolves the caller's email from their x-user-id-token -- the
// same mechanism every other Postgres write path uses (there is no other
// notion of who is calling on this data source). customer_call.created_by/
// updated_by are plain VARCHAR audit strings holding the email, matching
// comment.created_by and the rest of this schema.
func callerEmail(ctx context.Context) (string, error) {
	token := middleware.UserIDTokenFromContext(ctx)
	if token == "" {
		return "", &apierror.UnauthorizedError{Msg: "x-user-id-token header is required"}
	}
	email, err := emailFromJWT(token)
	if err != nil {
		return "", &apierror.ValidationError{Msg: "x-user-id-token: " + err.Error()}
	}
	return email, nil
}

// resolveCreateCallRequestState picks the row's starting state.
// A nil state means the field was omitted: the customer raised the request, so
// it waits on WSO2. A supplied value is checked before any repository call.
// Only pending_on_customer is accepted (an agent-raised request). An empty
// string and every other state are refused.
func resolveCreateCallRequestState(state *domain.CallRequestStateType) (domain.CallRequestStateType, error) {
	if state == nil {
		return domain.CallRequestStatePendingOnWSO2, nil
	}
	if *state == domain.CallRequestStatePendingOnCustomer {
		return domain.CallRequestStatePendingOnCustomer, nil
	}
	return "", &apierror.ValidationError{Msg: "state on create must be omitted or pending_on_customer"}
}

// CreateCallRequest implements CallRequestService.
func (s *callRequestService) CreateCallRequest(ctx context.Context, req domain.CreateCallRequestRequest) (domain.CreateCallRequestResponse, error) {
	if req.CaseID == "" {
		return domain.CreateCallRequestResponse{}, &apierror.ValidationError{Msg: "caseId is required"}
	}
	if err := validateUUIDs("caseId", []string{req.CaseID}); err != nil {
		return domain.CreateCallRequestResponse{}, err
	}
	if req.Reason == "" {
		return domain.CreateCallRequestResponse{}, &apierror.ValidationError{Msg: "reason is required"}
	}
	if len(req.UTCTimes) == 0 {
		return domain.CreateCallRequestResponse{}, &apierror.ValidationError{Msg: "utcTimes must not be empty"}
	}
	if req.DurationMinutes <= 0 {
		return domain.CreateCallRequestResponse{}, &apierror.ValidationError{Msg: "durationInMinutes must be positive"}
	}
	state, err := resolveCreateCallRequestState(req.State)
	if err != nil {
		return domain.CreateCallRequestResponse{}, err
	}
	req.State = &state

	email, err := callerEmail(ctx)
	if err != nil {
		return domain.CreateCallRequestResponse{}, err
	}
	user, err := s.userRepo.GetUserByEmail(ctx, email)
	if err != nil {
		return domain.CreateCallRequestResponse{}, err
	}

	return s.repo.CreateCallRequest(ctx, req, user.ID, email)
}

// SearchCallRequests implements CallRequestService.
func (s *callRequestService) SearchCallRequests(ctx context.Context, req domain.SearchCallRequestsRequest) (domain.SearchCallRequestsResponse, error) {
	if err := normalizePagination(&req.Pagination); err != nil {
		return domain.SearchCallRequestsResponse{}, err
	}
	if req.CaseID == "" {
		return domain.SearchCallRequestsResponse{}, &apierror.ValidationError{Msg: "caseId is required"}
	}
	if err := validateUUIDs("caseId", []string{req.CaseID}); err != nil {
		return domain.SearchCallRequestsResponse{}, err
	}
	var states []domain.CallRequestStateType
	if req.Filters != nil {
		for _, st := range req.Filters.States {
			if _, ok := validCallRequestStates[st]; !ok {
				return domain.SearchCallRequestsResponse{}, &apierror.ValidationError{Msg: fmt.Sprintf("invalid state %q", st)}
			}
		}
		states = req.Filters.States
	}

	views, total, err := s.repo.SearchCallRequests(ctx, req.CaseID, states, req.Pagination)
	if err != nil {
		return domain.SearchCallRequestsResponse{}, err
	}
	return domain.SearchCallRequestsResponse{
		CallRequests: views,
		Total:        total,
		Limit:        req.Pagination.Limit,
		Offset:       req.Pagination.Offset,
	}, nil
}

// SearchAllCallRequests implements CallRequestService.
func (s *callRequestService) SearchAllCallRequests(ctx context.Context, req domain.SearchAllCallRequestsRequest) (domain.SearchCallRequestsResponse, error) {
	if err := normalizePagination(&req.Pagination); err != nil {
		return domain.SearchCallRequestsResponse{}, err
	}
	if err := validateUUIDs("filters.assignedUserIds", req.Filters.AssignedUserIDs); err != nil {
		return domain.SearchCallRequestsResponse{}, err
	}
	// The parent case's team is its account's CRE team on this data source; the
	// repository binds these as uuid[], so a malformed id is rejected here
	// (a 400 naming the field) rather than surfacing as a database cast error.
	if err := validateUUIDs("filters.assignmentTeamIds", req.Filters.AssignmentTeamIDs); err != nil {
		return domain.SearchCallRequestsResponse{}, err
	}
	for _, st := range req.Filters.States {
		if _, ok := validCallRequestStates[st]; !ok {
			return domain.SearchCallRequestsResponse{}, &apierror.ValidationError{Msg: fmt.Sprintf("invalid state %q", st)}
		}
	}
	for _, st := range req.Filters.CaseStates {
		if !validCaseState[st] {
			return domain.SearchCallRequestsResponse{}, &apierror.ValidationError{Msg: "filters.caseStates contains invalid value: " + string(st)}
		}
	}
	for _, st := range req.Filters.ExcludeCaseStates {
		if !validCaseState[st] {
			return domain.SearchCallRequestsResponse{}, &apierror.ValidationError{Msg: "filters.excludeCaseStates contains invalid value: " + string(st)}
		}
	}

	if req.SortBy.Field == "" {
		req.SortBy.Field = domain.CallRequestSortFieldUpdatedOn
	} else if !validCallRequestSortField[req.SortBy.Field] {
		return domain.SearchCallRequestsResponse{}, &apierror.ValidationError{Msg: "sortBy.field must be one of: createdOn, updatedOn, scheduleTime"}
	}
	if req.SortBy.Order == "" {
		req.SortBy.Order = domain.CallRequestSortOrderDesc
	} else if !validCallRequestSortOrder[req.SortBy.Order] {
		return domain.SearchCallRequestsResponse{}, &apierror.ValidationError{Msg: "sortBy.order must be one of: asc, desc"}
	}

	views, total, err := s.repo.SearchAllCallRequests(ctx, req.Filters, req.SortBy, req.Pagination)
	if err != nil {
		return domain.SearchCallRequestsResponse{}, err
	}
	return domain.SearchCallRequestsResponse{
		CallRequests: views,
		Total:        total,
		Offset:       req.Pagination.Offset,
		Limit:        req.Pagination.Limit,
	}, nil
}

// UpdateCallRequest implements CallRequestService. Input rules: per-state
// required fields (a conclude needs no notes -- see below); req.Assignee is
// interpreted as the assignee's email, resolved to a user id.
// CancellationReason is stored in customer_call.reject_reason -- a distinct
// column from the request's own "reason" (migration 0073, set once at
// creation): this one is captured later, whenever a call is rejected or
// canceled, and must not overwrite that original value.
func (s *callRequestService) UpdateCallRequest(ctx context.Context, req domain.UpdateCallRequestRequest) (domain.UpdateCallRequestResponse, error) {
	if err := validateUUIDs("id", []string{req.ID}); err != nil {
		return domain.UpdateCallRequestResponse{}, err
	}
	if _, ok := validCallRequestStates[req.State]; !ok {
		return domain.UpdateCallRequestResponse{}, &apierror.ValidationError{Msg: fmt.Sprintf("invalid state %q", req.State)}
	}
	if req.DurationMinutes != nil && *req.DurationMinutes <= 0 {
		return domain.UpdateCallRequestResponse{}, &apierror.ValidationError{Msg: "durationInMinutes must be positive"}
	}
	if req.UTCTimes != nil && len(req.UTCTimes) == 0 {
		return domain.UpdateCallRequestResponse{}, &apierror.ValidationError{Msg: "utcTimes must not be empty when provided"}
	}
	if req.MeetingDate != nil {
		if _, err := time.Parse(time.RFC3339, *req.MeetingDate); err != nil {
			return domain.UpdateCallRequestResponse{}, &apierror.ValidationError{Msg: "meetingDate must be a valid RFC3339 timestamp"}
		}
	}
	if req.ActualDurationMin != nil && *req.ActualDurationMin <= 0 {
		return domain.UpdateCallRequestResponse{}, &apierror.ValidationError{Msg: "actualDurationMin must be positive"}
	}
	switch req.State {
	case domain.CallRequestStateScheduled:
		if req.MeetingDate == nil || strings.TrimSpace(*req.MeetingDate) == "" {
			return domain.UpdateCallRequestResponse{}, &apierror.ValidationError{Msg: "meetingDate is required when state is scheduled"}
		}
		if req.DurationMinutes == nil {
			return domain.UpdateCallRequestResponse{}, &apierror.ValidationError{Msg: "durationInMinutes is required when state is scheduled"}
		}
	}
	// A conclude with blank notes is a conclude with none: dropping them here (rather
	// than storing "   ") keeps "Mark as completed" from overwriting the call's real
	// notes.
	if req.State == domain.CallRequestStateConcluded && req.Notes != nil && strings.TrimSpace(*req.Notes) == "" {
		req.Notes = nil
	}
	// concluded needs no notes here: "Mark as completed" is a one-click action that
	// concludes a call without writing any (digiops-cs#3350), and "Send call notes"
	// still collects them in the UI. What keeps a notes-less conclude safe is the
	// repository, which only applies it to a call that is scheduled or notes pending.
	if req.CaseID != "" {
		if err := validateUUIDs("caseId", []string{req.CaseID}); err != nil {
			return domain.UpdateCallRequestResponse{}, err
		}
	}

	email, err := callerEmail(ctx)
	if err != nil {
		return domain.UpdateCallRequestResponse{}, err
	}

	var assigneeID *string
	if req.Assignee != nil && strings.TrimSpace(*req.Assignee) != "" {
		user, err := s.userRepo.GetUserByEmail(ctx, strings.TrimSpace(*req.Assignee))
		if err != nil {
			return domain.UpdateCallRequestResponse{}, err
		}
		assigneeID = &user.ID
	}

	resp, err := s.repo.UpdateCallRequest(ctx, req, assigneeID, email)
	if err != nil {
		return domain.UpdateCallRequestResponse{}, err
	}

	return resp, nil
}
