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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"regexp"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/middleware"
)

// entityAuditLogClient is the entity-service calls the admin "Audit log" screen needs.
type entityAuditLogClient interface {
	SearchAuditLog(ctx context.Context, body []byte) ([]byte, error)
	ListAuditTables(ctx context.Context) ([]byte, error)
	ListAuditTableColumns(ctx context.Context, table string) ([]byte, error)
	CreateAuditChangeRequest(ctx context.Context, body []byte) ([]byte, error)
	ListAuditChangeRequests(ctx context.Context, status string) ([]byte, error)
	DecideAuditChangeRequest(ctx context.Context, id, decision string, body []byte) ([]byte, error)
}

// auditTableNameRe is a Postgres identifier as the audit schema's tables use it. The
// real check is entity-service looking the table up; this keeps an obviously wrong path
// from being forwarded.
var auditTableNameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,62}$`)

// AuditLogAdminHandler proxies the audit log screen: searching the log, listing which
// tables are audited, and asking for, approving or turning down a change to that. The routes are PermAdmin
// and entity-service accepts only this backend acting for the signed-in person, so
// this checks only the shape of the request. Responses are passed through as they
// came; the log holds old and new values, so nothing here caches or logs them.
type AuditLogAdminHandler struct {
	entity entityAuditLogClient
}

// NewAuditLogAdminHandler creates an AuditLogAdminHandler.
func NewAuditLogAdminHandler(entity entityAuditLogClient) *AuditLogAdminHandler {
	return &AuditLogAdminHandler{entity: entity}
}

// optionalJSONBody reads the body when there is one. A request with none is valid (the
// default search, the default columns, an approval): it is forwarded empty, and
// entity-service accepts that. "None" means no bytes, so a body of unknown length that
// turns out to be empty counts too. A body that is present must be JSON.
func optionalJSONBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	if r.ContentLength == 0 || r.Body == nil || r.Body == http.NoBody {
		return nil, true
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		if _, ok := err.(*http.MaxBytesError); ok {
			writeError(w, http.StatusRequestEntityTooLarge, ErrMsgTooLarge)
			return nil, false
		}
		writeError(w, http.StatusBadRequest, errMsgReadBody)
		return nil, false
	}
	if len(body) == 0 {
		return nil, true
	}
	if !isAuditJSONObject(body) {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return nil, false
	}
	return body, true
}

// isAuditJSONObject is whether body is valid JSON whose top level is an object. Every audit
// call takes an object; entity-service reads `null` as an empty one, so it is refused here.
func isAuditJSONObject(body []byte) bool {
	trimmed := bytes.TrimSpace(body)
	return len(trimmed) > 0 && trimmed[0] == '{' && json.Valid(trimmed)
}

// requiredJSONObject reads a body that must be present and be a JSON object.
func requiredJSONObject(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	body, ok := readJSONBody(w, r)
	if !ok {
		return nil, false
	}
	if !isAuditJSONObject(body) {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return nil, false
	}
	return body, true
}

func writeAuditJSON(w http.ResponseWriter, status int, body []byte) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, status, body)
}

// Search handles POST /audit-log/search.
func (h *AuditLogAdminHandler) Search(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}
	body, ok := optionalJSONBody(w, r)
	if !ok {
		return
	}
	result, err := h.entity.SearchAuditLog(r.Context(), body)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity SearchAuditLog failed", "userID", user.UserID, "err", err)
		// A refused search names what to fix (the period, the limit), so the reason is passed on.
		mapUpstreamError(w, err, "Failed to search the audit log.")
		return
	}
	writeAuditJSON(w, http.StatusOK, result)
}

// ListTables handles GET /audit-log/tables.
func (h *AuditLogAdminHandler) ListTables(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}
	result, err := h.entity.ListAuditTables(r.Context())
	if err != nil {
		slog.ErrorContext(r.Context(), "entity ListAuditTables failed", "userID", user.UserID, "err", err)
		mapUpstreamErrorGeneric(w, err, "Failed to load the audited tables.")
		return
	}
	writeAuditJSON(w, http.StatusOK, result)
}

// tableFromPath returns the {table} path value, or writes a 400.
func tableFromPath(w http.ResponseWriter, r *http.Request) (string, bool) {
	table := r.PathValue("table")
	if !auditTableNameRe.MatchString(table) {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return "", false
	}
	return table, true
}

// ListColumns handles GET /audit-log/tables/{table}/columns.
func (h *AuditLogAdminHandler) ListColumns(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}
	table, ok := tableFromPath(w, r)
	if !ok {
		return
	}
	result, err := h.entity.ListAuditTableColumns(r.Context(), table)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity ListAuditTableColumns failed", "userID", user.UserID, "table", table, "err", err)
		mapUpstreamErrorGeneric(w, err, "Failed to load the table's columns.")
		return
	}
	writeAuditJSON(w, http.StatusOK, result)
}

var (
	auditRequestIDRe     = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	auditRequestStatusRe = regexp.MustCompile(`^[A-Za-z]{1,12}$`)
)

// CreateRequest handles POST /audit-log/requests: ask for a change to what is audited
// (start, edit, stop or turn back on). Nothing changes until another admin approves it.
// The refusals worth explaining (a column that does not exist, a missing reason, a table
// that already has a request waiting) keep entity-service's own wording, which carries
// no internals; everything else is a fixed message.
func (h *AuditLogAdminHandler) CreateRequest(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}
	body, ok := requiredJSONObject(w, r)
	if !ok {
		return
	}
	result, err := h.entity.CreateAuditChangeRequest(r.Context(), body)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity CreateAuditChangeRequest failed", "userID", user.UserID, "err", err)
		mapUpstreamError(w, err, "Failed to send the request. Try again in a moment.")
		return
	}
	writeAuditJSON(w, http.StatusCreated, result)
}

// ListRequests handles GET /audit-log/requests?status=.
func (h *AuditLogAdminHandler) ListRequests(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}
	status := r.URL.Query().Get("status")
	if status != "" && !auditRequestStatusRe.MatchString(status) {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}
	result, err := h.entity.ListAuditChangeRequests(r.Context(), status)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity ListAuditChangeRequests failed", "userID", user.UserID, "err", err)
		mapUpstreamErrorGeneric(w, err, "Failed to load the requests.")
		return
	}
	writeAuditJSON(w, http.StatusOK, result)
}

// Approve handles POST /audit-log/requests/{id}/approve: another admin makes the change.
func (h *AuditLogAdminHandler) Approve(w http.ResponseWriter, r *http.Request) {
	h.decide(w, r, "approve", "Failed to approve the request. If the table is busy, try again in a moment.", false)
}

// Reject handles POST /audit-log/requests/{id}/reject.
func (h *AuditLogAdminHandler) Reject(w http.ResponseWriter, r *http.Request) {
	h.decide(w, r, "reject", "Failed to reject the request.", true)
}

// Cancel handles POST /audit-log/requests/{id}/cancel: the person who asked withdraws it.
func (h *AuditLogAdminHandler) Cancel(w http.ResponseWriter, r *http.Request) {
	h.decide(w, r, "cancel", "Failed to cancel the request.", false)
}

// decide forwards an approve, reject or cancel. Who may do which is entity-service's rule
// (not the person who asked for an approval or rejection, only that person for a cancel),
// so its refusal is explained to the caller: those messages are fixed text with no internals.
// This is a deliberate exception to the fixed 403 of the shared mapping (`mapUpstreamError`),
// made only here: an admin who is refused has to be told why (it is the asker, or not the asker).
// A rejection needs a note, so its body is required; an approval or cancellation may have none.
func (h *AuditLogAdminHandler) decide(w http.ResponseWriter, r *http.Request, decision, fallbackMsg string, bodyRequired bool) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}
	id := r.PathValue("id")
	if !auditRequestIDRe.MatchString(id) {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}
	var body []byte
	var ok bool
	if bodyRequired {
		body, ok = requiredJSONObject(w, r)
	} else {
		body, ok = optionalJSONBody(w, r)
	}
	if !ok {
		return
	}
	result, err := h.entity.DecideAuditChangeRequest(r.Context(), id, decision, body)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity DecideAuditChangeRequest failed", "userID", user.UserID, "request", id, "decision", decision, "err", err)
		var apiErr *apierror.Error
		if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusForbidden {
			writeErrorCode(w, http.StatusForbidden, upstreamErrorMessage(apiErr.Body, ErrMsgForbidden), upstreamErrorCode(apiErr.Body))
			return
		}
		mapUpstreamError(w, err, fallbackMsg)
		return
	}
	writeAuditJSON(w, http.StatusOK, result)
}
