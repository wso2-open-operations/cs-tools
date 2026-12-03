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
	"log/slog"
	"net/http"
	"regexp"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/middleware"
)

// entityAuditLogClient is the entity-service calls the admin "Audit log" screen needs.
type entityAuditLogClient interface {
	SearchAuditLog(ctx context.Context, body []byte) ([]byte, error)
	ListAuditTables(ctx context.Context) ([]byte, error)
	ListAuditTableColumns(ctx context.Context, table string) ([]byte, error)
	PutAuditTable(ctx context.Context, table string, body []byte) ([]byte, error)
	PatchAuditTable(ctx context.Context, table string, body []byte) ([]byte, error)
}

// auditTableNameRe is a Postgres identifier as the audit schema's tables use it. The
// real check is entity-service looking the table up; this keeps an obviously wrong path
// from being forwarded.
var auditTableNameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,62}$`)

// AuditLogAdminHandler proxies the audit log screen: searching the log, listing which
// tables are audited and starting or stopping auditing one. The routes are PermAdmin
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
// default search, the default columns): it is forwarded empty, and entity-service accepts
// that. A body that is present must be JSON.
func optionalJSONBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	if r.ContentLength == 0 {
		return nil, true
	}
	return readJSONBody(w, r)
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

// PutTable handles PUT /audit-log/tables/{table}: start auditing a table or change what
// is logged for it.
func (h *AuditLogAdminHandler) PutTable(w http.ResponseWriter, r *http.Request) {
	h.change(w, r, "PutAuditTable", "Failed to save the audit settings. If the table is busy, try again in a moment.",
		h.entity.PutAuditTable, false)
}

// PatchTable handles PATCH /audit-log/tables/{table}: stop auditing a table, or start it
// again.
func (h *AuditLogAdminHandler) PatchTable(w http.ResponseWriter, r *http.Request) {
	h.change(w, r, "PatchAuditTable", "Failed to change auditing for the table. If it is busy, try again in a moment.",
		h.entity.PatchAuditTable, true)
}

// change checks the path and the body, forwards them and answers 204. The refusals
// worth explaining (a column that does not exist, a missing reason) keep entity-service's
// own wording, which carries no internals; everything else is a fixed message.
func (h *AuditLogAdminHandler) change(w http.ResponseWriter, r *http.Request, op, fallbackMsg string,
	call func(ctx context.Context, table string, body []byte) ([]byte, error), bodyRequired bool) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}
	table, ok := tableFromPath(w, r)
	if !ok {
		return
	}
	var body []byte
	if bodyRequired {
		if body, ok = readJSONBody(w, r); !ok {
			return
		}
	} else if body, ok = optionalJSONBody(w, r); !ok {
		return
	}
	if _, err := call(r.Context(), table, body); err != nil {
		slog.ErrorContext(r.Context(), "entity "+op+" failed", "userID", user.UserID, "table", table, "err", err)
		mapUpstreamError(w, err, fallbackMsg)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
