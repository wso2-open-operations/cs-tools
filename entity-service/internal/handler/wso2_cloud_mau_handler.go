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
	"net/http"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/service"
)

// WSO2CloudMAUHandler serves WSO2 Cloud orgs' monthly active users.
type WSO2CloudMAUHandler struct {
	svc service.WSO2CloudMAUService
}

// NewWSO2CloudMAUHandler constructs a WSO2CloudMAUHandler.
func NewWSO2CloudMAUHandler(svc service.WSO2CloudMAUService) *WSO2CloudMAUHandler {
	return &WSO2CloudMAUHandler{svc: svc}
}

// RecordWSO2CloudMAU handles POST /wso2-cloud/monthly-active-users: one batch of a month's counts, posted by
// csm-scheduled-tasks' wso2_cloud_mau job.
func (h *WSO2CloudMAUHandler) RecordWSO2CloudMAU(w http.ResponseWriter, r *http.Request) {
	var req domain.RecordWSO2CloudMAURequest
	if !decodeRequest(w, r, &req) {
		return
	}
	out, err := h.svc.Record(r.Context(), req)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeWSO2CloudRequestJSON(w, http.StatusOK, out)
}

// GetWSO2CloudOrgMAU handles GET /wso2-cloud/organizations/{orgId}/monthly-active-users?months=12.
func (h *WSO2CloudMAUHandler) GetWSO2CloudOrgMAU(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.OrgMonths(r.Context(), r.PathValue("orgId"), r.URL.Query().Get("months"))
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeWSO2CloudRequestJSON(w, http.StatusOK, out)
}
