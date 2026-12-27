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

package handler

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/dto"
	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/entity"
	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/middleware"
)

const (
	// maxBulkMemberships is entity-service's own per-request limit.
	maxBulkMemberships = 20
	// bulkBatchSize is how many memberships go to entity-service in one call.
	// Entity-service writes them one after another, each with Salesforce calls
	// inside it, so a small batch keeps every call well inside the entity
	// client's timeout; a larger selection is sent as several calls.
	bulkBatchSize = 5
	// bulkStartBudget is how long after the request started a new batch may
	// still be sent. Later ones are reported "skipped", never half done.
	bulkStartBudget = 45 * time.Second
	// bulkOverallTimeout bounds the detached context the batches run on, and
	// bulkWriteDeadline is how long the response may take to be sent.
	bulkOverallTimeout = 90 * time.Second
	bulkWriteDeadline  = 100 * time.Second
)

// bulkMembershipsClient is the one extra entity-service call the bulk route
// needs; kept apart from membershipsClient so a client without it simply
// answers 404 for the route.
type bulkMembershipsClient interface {
	BulkProjectMemberships(ctx context.Context, projectID string, req entity.BulkProjectMembershipsRequest) (entity.BulkProjectMembershipsResponse, error)
}

// BulkProjectMemberships handles POST /projects/{id}/memberships/bulk: change
// the roles of, remove, or resend the invitation to several contacts at once.
//
// The caller is authorized once, exactly as for a single write
// (requireProjectAdmin), and entity-service then applies the action to each
// membership as its own write, so every membership is all-or-nothing and the
// batch is not. The answer is 200 whatever the mix, with one item per
// membership. Only available on the database-backed contacts path, like the
// other /memberships routes.
func (h *ContactHandler) BulkProjectMemberships(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}
	bulker, ok := h.memberships.(bulkMembershipsClient)
	if !h.portalContactsEnabled || !ok {
		writeError(w, http.StatusNotFound, "Membership routes are not available.")
		return
	}
	projectID := r.PathValue("id")
	if projectID == "" || !uuidRe.MatchString(projectID) {
		writeError(w, http.StatusBadRequest, ErrMsgInvalidUUID)
		return
	}
	body, ok := readJSONBody(w, r)
	if !ok {
		return
	}
	var req dto.BulkMembershipRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}
	ids, roles, msg := dto.ValidateBulkMembershipRequest(&req, maxBulkMemberships, uuidRe.MatchString)
	if msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	if !h.requireProjectAdmin(w, r, user, projectID) {
		return
	}

	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(bulkWriteDeadline))
	started := time.Now()
	wctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), bulkOverallTimeout)
	defer cancel()

	resp := dto.BulkMembershipResponse{Results: make([]dto.BulkMembershipItem, 0, len(ids))}
	for start := 0; start < len(ids); start += bulkBatchSize {
		batch := ids[start:min(start+bulkBatchSize, len(ids))]
		if time.Since(started) > bulkStartBudget {
			resp.Add(skippedItems(batch)...)
			continue
		}
		out, err := bulker.BulkProjectMemberships(wctx, projectID, entity.BulkProjectMembershipsRequest{
			Action: req.Action, ProjectContactIDs: batch, Roles: roles,
		})
		if err != nil {
			slog.ErrorContext(r.Context(), "entity BulkProjectMemberships failed", "userID", user.UserID, "projectID", projectID, "err", summarizeErr(err))
			// Nothing was written when entity-service refused the first batch
			// outright (a body or permission refusal): say so with that status.
			if start == 0 && !invitationOutcomeUnknown(err) {
				writeUpstreamMessage(w, err, "Failed to update project contacts.")
				return
			}
			resp.Add(failedItems(batch, err)...)
			continue
		}
		resp.Add(entityItems(batch, out)...)
	}
	writeJSONValue(w, http.StatusOK, resp)
}

func skippedItems(ids []string) []dto.BulkMembershipItem {
	items := make([]dto.BulkMembershipItem, 0, len(ids))
	for _, id := range ids {
		items = append(items, dto.BulkMembershipItem{MembershipID: id, Status: dto.BulkStatusSkipped})
	}
	return items
}

// failedItems reports a batch whose call failed as a whole. When the outcome
// is unknown (timeout, dropped connection) it says so, because the memberships
// may have been changed; the webapp refreshes the list.
func failedItems(ids []string, err error) []dto.BulkMembershipItem {
	code, msg := http.StatusInternalServerError, "The change could not be made."
	var apiErr *apierror.Error
	switch {
	case invitationOutcomeUnknown(err):
		code, msg = http.StatusGatewayTimeout, "The result is not known yet. Refresh the list to see what changed."
	case errors.As(err, &apiErr) && apiErr.StatusCode >= 400 && apiErr.StatusCode <= 599:
		code = apiErr.StatusCode
		if apiErr.Body != "" {
			msg = apiErr.Body
		}
	}
	items := make([]dto.BulkMembershipItem, 0, len(ids))
	for _, id := range ids {
		items = append(items, dto.BulkMembershipItem{MembershipID: id, Status: dto.BulkStatusFailed, Code: code, Message: msg})
	}
	return items
}

// entityItems maps entity-service's per-membership results back to the ids
// that were sent, in the order sent. An id entity-service did not answer for
// is reported failed rather than assumed done.
func entityItems(ids []string, out entity.BulkProjectMembershipsResponse) []dto.BulkMembershipItem {
	byID := make(map[string]entity.BulkProjectMembershipItem, len(out.Results))
	for _, it := range out.Results {
		byID[strings.ToLower(it.ProjectContactID)] = it
	}
	items := make([]dto.BulkMembershipItem, 0, len(ids))
	for _, id := range ids {
		it, found := byID[strings.ToLower(id)]
		if !found {
			items = append(items, dto.BulkMembershipItem{MembershipID: id, Status: dto.BulkStatusFailed, Code: http.StatusBadGateway, Message: "No result was returned for this contact."})
			continue
		}
		items = append(items, dto.BulkMembershipItem{MembershipID: id, Status: it.Status, Code: it.Code, Message: it.Message})
	}
	return items
}
