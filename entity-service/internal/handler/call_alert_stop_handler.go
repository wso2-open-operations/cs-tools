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

// CallAlertStopHandler serves the manual stop of a running call alert.
type CallAlertStopHandler struct {
	svc service.CallAlertStopService
}

// NewCallAlertStopHandler constructs a CallAlertStopHandler.
func NewCallAlertStopHandler(svc service.CallAlertStopService) *CallAlertStopHandler {
	return &CallAlertStopHandler{svc: svc}
}

// GetPermission handles GET /call-alert-stops/permission[?targetType=]: whether
// the caller may stop that kind of target's call alerts (any, when the type is
// left out), so the portal shows the Call alerts tab only to them.
func (h *CallAlertStopHandler) GetPermission(w http.ResponseWriter, r *http.Request) {
	resp, err := h.svc.Permission(r.Context(), r.URL.Query().Get("targetType"))
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(resp)
}

// Stop handles POST /call-alert-stops. 202: the calls are stopped by
// csm-notification-service, after this returns.
func (h *CallAlertStopHandler) Stop(w http.ResponseWriter, r *http.Request) {
	var req domain.CallAlertStopRequest
	if !decodeRequest(w, r, &req) {
		return
	}
	resp, err := h.svc.Stop(r.Context(), req)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(resp)
}
