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
package handler

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/service"
)

// AuditLogAdminHandler serves the CSM portal's audit log screen: searching the log
// and asking for, approving or turning down changes to which tables are audited. The
// service decides who may.
type AuditLogAdminHandler struct {
	svc service.AuditLogAdminService
}

// NewAuditLogAdminHandler constructs an AuditLogAdminHandler.
func NewAuditLogAdminHandler(svc service.AuditLogAdminService) *AuditLogAdminHandler {
	return &AuditLogAdminHandler{svc: svc}
}

func writeAuditJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	// Audit rows hold old and new field values; no cache keeps a copy.
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(v)
}

// Search handles POST /audit-log/search.
func (h *AuditLogAdminHandler) Search(w http.ResponseWriter, r *http.Request) {
	var req domain.AuditLogSearchRequest
	if !decodeOptionalRequest(w, r, &req) {
		return
	}
	resp, err := h.svc.Search(r.Context(), req)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeAuditJSON(w, resp)
}

// ListTables handles GET /audit-log/tables.
func (h *AuditLogAdminHandler) ListTables(w http.ResponseWriter, r *http.Request) {
	resp, err := h.svc.ListTables(r.Context())
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeAuditJSON(w, resp)
}

// ListColumns handles GET /audit-log/tables/{table}/columns.
func (h *AuditLogAdminHandler) ListColumns(w http.ResponseWriter, r *http.Request) {
	resp, err := h.svc.ListColumns(r.Context(), r.PathValue("table"))
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeAuditJSON(w, resp)
}

// CreateRequest handles POST /audit-log/requests.
func (h *AuditLogAdminHandler) CreateRequest(w http.ResponseWriter, r *http.Request) {
	var req domain.CreateAuditChangeRequest
	if !decodeRequest(w, r, &req) {
		return
	}
	resp, err := h.svc.CreateChangeRequest(r.Context(), req)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(resp)
}

// ListRequests handles GET /audit-log/requests.
func (h *AuditLogAdminHandler) ListRequests(w http.ResponseWriter, r *http.Request) {
	resp, err := h.svc.ListChangeRequests(r.Context(), r.URL.Query().Get("status"))
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeAuditJSON(w, resp)
}

// Approve handles POST /audit-log/requests/{id}/approve.
func (h *AuditLogAdminHandler) Approve(w http.ResponseWriter, r *http.Request) {
	h.decide(w, r, h.svc.ApproveChangeRequest)
}

// Reject handles POST /audit-log/requests/{id}/reject.
func (h *AuditLogAdminHandler) Reject(w http.ResponseWriter, r *http.Request) {
	h.decide(w, r, h.svc.RejectChangeRequest)
}

// Cancel handles POST /audit-log/requests/{id}/cancel.
func (h *AuditLogAdminHandler) Cancel(w http.ResponseWriter, r *http.Request) {
	h.decide(w, r, h.svc.CancelChangeRequest)
}

func (h *AuditLogAdminHandler) decide(w http.ResponseWriter, r *http.Request,
	call func(ctx context.Context, id, note string) (domain.AuditChangeRequest, error)) {
	var body domain.DecideAuditChangeRequest
	if !decodeOptionalRequest(w, r, &body) {
		return
	}
	resp, err := call(r.Context(), r.PathValue("id"), body.Note)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeAuditJSON(w, resp)
}
