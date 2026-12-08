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
	GetCallAlertStopPermission(ctx context.Context) ([]byte, error)
	StopCallAlerts(ctx context.Context, body []byte) ([]byte, error)
}

// CallAlertStopHandler serves /call-alert-stops: stopping a running call
// chain by hand (a case's or incident's, an SME Git issue's, an alert email
// rule's). entity-service decides who may (rota admins, the portal admin,
// the CRE and CS heads, CRE team leads), records the stop with its reason and
// publishes it; its 400/403 reason is shown, since it is the only way the
// dialog can say why a stop was refused.
type CallAlertStopHandler struct {
	entity callAlertStopClient
}

// NewCallAlertStopHandler constructs the handler.
func NewCallAlertStopHandler(c callAlertStopClient) *CallAlertStopHandler {
	return &CallAlertStopHandler{entity: c}
}

// GetPermission handles GET /call-alert-stops/permission: {"canStop": bool},
// so the portal shows the button only to those who may use it.
func (h *CallAlertStopHandler) GetPermission(w http.ResponseWriter, r *http.Request) {
	if middleware.UserInfoFromContext(r.Context()) == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}
	result, err := h.entity.GetCallAlertStopPermission(r.Context())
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
