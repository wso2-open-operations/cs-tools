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
// KIND, either express or implied. See the License for the
// specific language governing permissions and limitations
// under the License.

package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

const (
	// maxBulkMemberships bounds one bulk request. Each membership is its own
	// transaction with Salesforce calls inside it, run one after another, and
	// the whole request lives under the per-request timeout.
	maxBulkMemberships = 10
	// bulkItemTimeout is the most one membership write may take. It is
	// enforced on the write's own context, so a slow Salesforce call cannot
	// run on to the request's deadline and take the earlier results with it.
	bulkItemTimeout = 20 * time.Second
	// bulkResponseMargin is kept back for writing the results. A membership is
	// started only while more than bulkItemTimeout + bulkResponseMargin remains,
	// so a started item always finishes, and the answer is always sent, inside
	// the request's deadline; the rest are reported skipped.
	bulkResponseMargin = 5 * time.Second
)

// bulkUUIDPattern is the canonical 8-4-4-4-12 form membership row ids have.
var bulkUUIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// BulkProjectMemberships handles POST /projects/{id}/memberships/bulk: one
// action (change roles, deactivate, resend the invitation) applied to several
// memberships. It is the single-membership writes in a loop, so every check,
// lock and Salesforce step of each one is unchanged and each membership is
// all-or-nothing on its own; the batch as a whole is not atomic, which the
// per-item outcomes make explicit. Memberships are handled one at a time in
// request order. When the request runs short of time the rest are reported
// "skipped", not attempted.
func (h *ProjectMembershipHandler) BulkProjectMemberships(w http.ResponseWriter, r *http.Request) {
	extendWriteDeadline(w, r)
	var req domain.BulkMembershipRequest
	if !decodeRequest(w, r, &req) {
		return
	}
	ids, err := validateBulkMembershipRequest(&req)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	projectID := r.PathValue("id")
	resp := domain.BulkMembershipResponse{Results: make([]domain.BulkMembershipItem, 0, len(ids))}
	for _, id := range ids {
		item := domain.BulkMembershipItem{ProjectContactID: id}
		if !bulkHasTime(r.Context()) {
			item.Status = "skipped"
			resp.Skipped++
			resp.Results = append(resp.Results, item)
			continue
		}
		itemCtx, cancel := context.WithTimeout(r.Context(), bulkItemTimeout)
		err := h.applyBulkAction(itemCtx, projectID, id, &req)
		cancel()
		if err != nil {
			item.Status = "failed"
			item.Code, item.Message = bulkFailure(err)
			resp.Failed++
		} else {
			item.Status = "ok"
			resp.Succeeded++
		}
		resp.Results = append(resp.Results, item)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func (h *ProjectMembershipHandler) applyBulkAction(ctx context.Context, projectID, id string, req *domain.BulkMembershipRequest) error {
	switch req.Action {
	case domain.BulkMembershipUpdateRoles:
		_, err := h.svc.UpdateRolesByID(ctx, projectID, id, domain.UpdateProjectMembershipRolesRequest{Roles: req.Roles})
		return err
	case domain.BulkMembershipDeactivate:
		return h.svc.DeactivateByID(ctx, projectID, id)
	default:
		return h.svc.ResendInvitationByID(ctx, projectID, id)
	}
}

// validateBulkMembershipRequest checks the body and returns the ids to act on:
// trimmed, each once (case-insensitively, first spelling kept), in order.
func validateBulkMembershipRequest(req *domain.BulkMembershipRequest) ([]string, error) {
	switch req.Action {
	case domain.BulkMembershipUpdateRoles:
		roles := make([]string, 0, len(req.Roles))
		for _, role := range req.Roles {
			if role = strings.TrimSpace(role); role != "" {
				roles = append(roles, role)
			}
		}
		if len(roles) == 0 {
			return nil, &apierror.ValidationError{Msg: "roles: at least one role is required for update_roles"}
		}
		req.Roles = roles
	case domain.BulkMembershipDeactivate, domain.BulkMembershipResendInvitation:
		if req.Roles != nil {
			return nil, &apierror.ValidationError{Msg: "roles: only valid for update_roles"}
		}
	default:
		return nil, apierror.InvalidValue("action", req.Action, "action", []string{
			domain.BulkMembershipUpdateRoles, domain.BulkMembershipDeactivate, domain.BulkMembershipResendInvitation})
	}
	seen := make(map[string]bool, len(req.ProjectContactIDs))
	ids := make([]string, 0, len(req.ProjectContactIDs))
	for _, id := range req.ProjectContactIDs {
		id = strings.TrimSpace(id)
		if id == "" {
			return nil, &apierror.ValidationError{Msg: "projectContactIds: an id is empty"}
		}
		if !bulkUUIDPattern.MatchString(id) {
			return nil, &apierror.ValidationError{Msg: "projectContactIds: every id must be a UUID"}
		}
		if key := strings.ToLower(id); !seen[key] {
			seen[key] = true
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil, &apierror.ValidationError{Msg: "projectContactIds: at least one id is required"}
	}
	if len(ids) > maxBulkMemberships {
		return nil, &apierror.ValidationError{Msg: "projectContactIds: at most 10 memberships per request"}
	}
	return ids, nil
}

// bulkHasTime reports whether another membership may be started and still
// finish, with room left to send the results.
func bulkHasTime(ctx context.Context) bool {
	if ctx.Err() != nil {
		return false
	}
	deadline, ok := ctx.Deadline()
	return !ok || time.Until(deadline) > bulkItemTimeout+bulkResponseMargin
}

// bulkFailure turns one membership's error into the status and reason its
// single write would have answered. Only the refusals whose messages are safe
// to return are spelled out; anything else (a database or Salesforce fault)
// is a generic 500 so no internal detail reaches the caller.
func bulkFailure(err error) (int, string) {
	var (
		ve  *apierror.ValidationError
		nfe *apierror.NotFoundError
		fe  *apierror.ForbiddenError
		ce  *apierror.ConflictError
		tme *apierror.TooManyRequestsError
		sue *apierror.ServiceUnavailableError
	)
	switch {
	case errors.As(err, &ve):
		return http.StatusBadRequest, ve.Msg
	case errors.As(err, &fe):
		return http.StatusForbidden, fe.Msg
	case errors.As(err, &nfe):
		return http.StatusNotFound, nfe.Msg
	case errors.As(err, &ce):
		return http.StatusConflict, ce.Msg
	case errors.As(err, &tme):
		return http.StatusTooManyRequests, tme.Msg
	case errors.As(err, &sue):
		return http.StatusServiceUnavailable, "service temporarily unavailable, please try again later"
	case errors.Is(err, context.DeadlineExceeded):
		return http.StatusRequestTimeout, "request timed out"
	default:
		return http.StatusInternalServerError, "internal server error"
	}
}
