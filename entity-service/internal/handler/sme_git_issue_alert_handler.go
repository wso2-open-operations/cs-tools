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

// SMEGitIssueAlertHandler serves /team-schedule/sme-git-issue-alerts.
type SMEGitIssueAlertHandler struct {
	svc service.SMEGitIssueAlertService
}

// NewSMEGitIssueAlertHandler constructs the handler.
func NewSMEGitIssueAlertHandler(svc service.SMEGitIssueAlertService) *SMEGitIssueAlertHandler {
	return &SMEGitIssueAlertHandler{svc: svc}
}

func writeJSONStatus(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// Get handles GET /team-schedule/sme-git-issue-alerts.
func (h *SMEGitIssueAlertHandler) Get(w http.ResponseWriter, r *http.Request) {
	resp, err := h.svc.Get(r.Context())
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSONStatus(w, http.StatusOK, resp)
}

// SetLead handles PUT /team-schedule/sme-git-issue-alerts/teams/{teamKey}/leads/{userId}.
func (h *SMEGitIssueAlertHandler) SetLead(w http.ResponseWriter, r *http.Request) {
	var req domain.SetSMEGitIssueLeadRequest
	if !decodeRequest(w, r, &req) {
		return
	}
	team, err := h.svc.SetLead(r.Context(), r.PathValue("teamKey"), r.PathValue("userId"), req)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSONStatus(w, http.StatusOK, team)
}

// RemoveLead handles DELETE /team-schedule/sme-git-issue-alerts/teams/{teamKey}/leads/{userId}.
func (h *SMEGitIssueAlertHandler) RemoveLead(w http.ResponseWriter, r *http.Request) {
	if err := h.svc.RemoveLead(r.Context(), r.PathValue("teamKey"), r.PathValue("userId")); err != nil {
		writeServiceError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// UpdateSettings handles PUT /team-schedule/sme-git-issue-alerts/settings.
func (h *SMEGitIssueAlertHandler) UpdateSettings(w http.ResponseWriter, r *http.Request) {
	var req domain.UpdateSMEGitIssueSettingsRequest
	if !decodeRequest(w, r, &req) {
		return
	}
	s, err := h.svc.UpdateSettings(r.Context(), req)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSONStatus(w, http.StatusOK, s)
}
