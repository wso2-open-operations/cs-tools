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

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/middleware"
)

// callAlertStopClient is the entity-service calls behind "Stop call alerts"
// (satisfied by *entity.CustomerEntityClient).
type callAlertStopClient interface {
	GetCallAlertStopPermission(ctx context.Context, targetType string) ([]byte, error)
	StopCallAlerts(ctx context.Context, body []byte) ([]byte, error)
	ListCallAlertChains(ctx context.Context, targetType, targetID string) ([]byte, error)
}

// CallAlertStopHandler serves /call-alert-stops: stopping a running call
// chain by hand (a case's or incident's, an SME Git issue's, an alert email
// rule's), and /call-alert-chains, the case or incident page's Call alerts
// tab. entity-service decides who may (the portal admin and the CRE and CS
// heads anywhere; a CRE rota admin or the Americas Team Lead a case's calls,
// an SRE rota admin an incident's; any rota admin a Git issue's or an alert
// email's; no other team lead), records the stop with
// its reason and publishes it; its 400/403 reason is shown, since it is the
// only way the dialog can say why a stop was refused.
type CallAlertStopHandler struct {
	entity callAlertStopClient
}

// NewCallAlertStopHandler constructs the handler.
func NewCallAlertStopHandler(c callAlertStopClient) *CallAlertStopHandler {
	return &CallAlertStopHandler{entity: c}
}

// GetPermission handles GET /call-alert-stops/permission[?targetType=]:
// {"canStop": bool} for that kind of target (any, when left out), so the
// portal shows the Call alerts tab only to those who may use it.
func (h *CallAlertStopHandler) GetPermission(w http.ResponseWriter, r *http.Request) {
	if middleware.UserInfoFromContext(r.Context()) == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}
	targetType := r.URL.Query().Get("targetType")
	switch targetType {
	case "", "case", "incident", "git_issue", "mail_alert":
	default:
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}
	result, err := h.entity.GetCallAlertStopPermission(r.Context(), targetType)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity GetCallAlertStopPermission failed", smeErrAttrs(err)...)
		mapUpstreamErrorGeneric(w, err, "Failed to check whether you can stop call alerts.")
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// Stop handles POST /call-alert-stops {targetType, targetId, reason}: 202 once
// the stop is recorded and sent; the chain ends within seconds.
func (h *CallAlertStopHandler) Stop(w http.ResponseWriter, r *http.Request) {
	body, caller, ok := readScheduleBody(w, r)
	if !ok {
		return
	}
	if !isJSONObject(body) {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}
	result, err := h.entity.StopCallAlerts(r.Context(), body)
	if err != nil {
		// The status only: the request carries a free-text reason.
		slog.ErrorContext(r.Context(), "entity StopCallAlerts failed", append([]any{"userID", caller}, smeErrAttrs(err)...)...)
		mapScheduleRefusalError(w, err, "Failed to stop the call alerts.")
		return
	}
	writeJSON(w, http.StatusAccepted, result)
}

// ListChains handles GET /call-alert-chains?targetType=case|incident&targetId=
// <uuid>: the record's call chains, newest first, for the Call alerts tab.
// Only the people who may stop calls may read them; entity-service decides.
func (h *CallAlertStopHandler) ListChains(w http.ResponseWriter, r *http.Request) {
	if middleware.UserInfoFromContext(r.Context()) == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}
	q := r.URL.Query()
	targetType, targetID := q.Get("targetType"), q.Get("targetId")
	if (targetType != "case" && targetType != "incident") || !uuidRe.MatchString(targetID) {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}
	result, err := h.entity.ListCallAlertChains(r.Context(), targetType, targetID)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity ListCallAlertChains failed", smeErrAttrs(err)...)
		mapUpstreamErrorGeneric(w, err, "Failed to load the call alerts.")
		return
	}
	writeJSON(w, http.StatusOK, result)
}
