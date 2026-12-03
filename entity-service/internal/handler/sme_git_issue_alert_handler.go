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
	"encoding/json"
	"io"
	"net/http"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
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
	if !decodeSMEObject(w, r, &req) {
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
	if !decodeSMEObject(w, r, &req) {
		return
	}
	s, err := h.svc.UpdateSettings(r.Context(), req)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSONStatus(w, http.StatusOK, s)
}

// CreateTeam handles POST /team-schedule/sme-git-issue-alerts/teams.
func (h *SMEGitIssueAlertHandler) CreateTeam(w http.ResponseWriter, r *http.Request) {
	var req domain.CreateSMEGitIssueTeamRequest
	if !decodeSMEObject(w, r, &req) {
		return
	}
	team, err := h.svc.CreateTeam(r.Context(), req)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSONStatus(w, http.StatusCreated, team)
}

// UpdateTeam handles PATCH /team-schedule/sme-git-issue-alerts/teams/{teamKey}.
func (h *SMEGitIssueAlertHandler) UpdateTeam(w http.ResponseWriter, r *http.Request) {
	var req domain.UpdateSMEGitIssueTeamRequest
	if !decodeSMEObject(w, r, &req) {
		return
	}
	team, err := h.svc.UpdateTeam(r.Context(), r.PathValue("teamKey"), req)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSONStatus(w, http.StatusOK, team)
}

// AddMember handles PUT /team-schedule/sme-git-issue-alerts/teams/{teamKey}/members/{userId}.
func (h *SMEGitIssueAlertHandler) AddMember(w http.ResponseWriter, r *http.Request) {
	team, err := h.svc.AddMember(r.Context(), r.PathValue("teamKey"), r.PathValue("userId"))
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSONStatus(w, http.StatusOK, team)
}

// RemoveMember handles DELETE /team-schedule/sme-git-issue-alerts/teams/{teamKey}/members/{userId}.
func (h *SMEGitIssueAlertHandler) RemoveMember(w http.ResponseWriter, r *http.Request) {
	if err := h.svc.RemoveMember(r.Context(), r.PathValue("teamKey"), r.PathValue("userId")); err != nil {
		writeServiceError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// decodeSMEObject is decodeRequest for the SME writes, which take a JSON
// object: a null body decodes into a zero-value request without error (and
// for a lead that would mean "all products"), so anything but an object is a
// 400 before the request is decoded.
func decodeSMEObject[T any](w http.ResponseWriter, r *http.Request, dst *T) bool {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBodySize))
	if err != nil {
		apierror.WriteJSON(w, http.StatusBadRequest, decodeErrMsg(err))
		return false
	}
	if b := bytes.TrimSpace(body); len(b) == 0 || b[0] != '{' {
		apierror.WriteJSON(w, http.StatusBadRequest, "request body must be a JSON object")
		return false
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	return decodeRequest(w, r, dst)
}
