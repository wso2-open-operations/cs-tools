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
	"encoding/json"
	"net/http"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/service"
)

// ApprovalRequestHandler serves the requests to approve content (banners,
// announcements) and the decisions on them.
type ApprovalRequestHandler struct {
	svc service.ApprovalRequestService
}

// NewApprovalRequestHandler constructs an ApprovalRequestHandler.
func NewApprovalRequestHandler(svc service.ApprovalRequestService) *ApprovalRequestHandler {
	return &ApprovalRequestHandler{svc: svc}
}

// writeApprovalJSON never lets a browser or gateway keep a request: its status
// changes when it is decided.
func writeApprovalJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// CreateApprovalRequest handles POST /approval-requests.
func (h *ApprovalRequestHandler) CreateApprovalRequest(w http.ResponseWriter, r *http.Request) {
	var req domain.CreateApprovalRequestRequest
	if !decodeRequest(w, r, &req) {
		return
	}
	row, err := h.svc.Create(r.Context(), req)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeApprovalJSON(w, http.StatusCreated, row)
}

// GetApprovalRequest handles GET /approval-requests/{id}.
func (h *ApprovalRequestHandler) GetApprovalRequest(w http.ResponseWriter, r *http.Request) {
	row, err := h.svc.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeApprovalJSON(w, http.StatusOK, row)
}

// SearchApprovalRequests handles POST /approval-requests/search.
func (h *ApprovalRequestHandler) SearchApprovalRequests(w http.ResponseWriter, r *http.Request) {
	var req domain.SearchApprovalRequestsRequest
	if !decodeOptionalRequest(w, r, &req) {
		return
	}
	resp, err := h.svc.Search(r.Context(), req)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeApprovalJSON(w, http.StatusOK, resp)
}

// ApproveApprovalRequest handles POST /approval-requests/{id}/approve.
func (h *ApprovalRequestHandler) ApproveApprovalRequest(w http.ResponseWriter, r *http.Request) {
	var req domain.ApprovalDecisionRequest
	if !decodeOptionalRequest(w, r, &req) {
		return
	}
	row, err := h.svc.Approve(r.Context(), r.PathValue("id"), req.Note)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeApprovalJSON(w, http.StatusOK, row)
}

// RejectApprovalRequest handles POST /approval-requests/{id}/reject.
func (h *ApprovalRequestHandler) RejectApprovalRequest(w http.ResponseWriter, r *http.Request) {
	var req domain.ApprovalDecisionRequest
	if !decodeOptionalRequest(w, r, &req) {
		return
	}
	row, err := h.svc.Reject(r.Context(), r.PathValue("id"), req.Note)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeApprovalJSON(w, http.StatusOK, row)
}

// CancelApprovalRequest handles POST /approval-requests/{id}/cancel.
func (h *ApprovalRequestHandler) CancelApprovalRequest(w http.ResponseWriter, r *http.Request) {
	row, err := h.svc.Cancel(r.Context(), r.PathValue("id"))
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeApprovalJSON(w, http.StatusOK, row)
}
