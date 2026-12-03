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
	"errors"
	"log/slog"
	"net/http"
	"regexp"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/middleware"
)

// smeErrAttrs is what an entity-service failure logs: its status, never its
// body. A refusal's body is written for the editor and can name a person (a
// stale settings save names who saved last); the editor still gets it.
func smeErrAttrs(err error) []any {
	var ae *apierror.Error
	if errors.As(err, &ae) {
		return []any{"status", ae.StatusCode}
	}
	return []any{"err", err}
}

// isJSONObject: the SME writes take a JSON object; [] or null is valid JSON
// but no request either endpoint accepts, so it is refused here.
func isJSONObject(body []byte) bool {
	b := bytes.TrimSpace(body)
	return len(b) > 0 && b[0] == '{'
}

// smeGitIssueAlertsClient is the entity-service calls of the Alert Settings
// SME tab (satisfied by *entity.CustomerEntityClient).
type smeGitIssueAlertsClient interface {
	GetSMEGitIssueAlerts(ctx context.Context) ([]byte, error)
	PutSMEGitIssueLead(ctx context.Context, teamKey, userID string, body []byte) ([]byte, error)
	DeleteSMEGitIssueLead(ctx context.Context, teamKey, userID string) error
	PutSMEGitIssueSettings(ctx context.Context, body []byte) ([]byte, error)
	CreateSMEGitIssueTeam(ctx context.Context, body []byte) ([]byte, error)
	PatchSMEGitIssueTeam(ctx context.Context, teamKey string, body []byte) ([]byte, error)
	PutSMEGitIssueMember(ctx context.Context, teamKey, userID string) ([]byte, error)
	DeleteSMEGitIssueMember(ctx context.Context, teamKey, userID string) error
}

// SMEGitIssueAlertsHandler serves /team-schedule/sme-git-issue-alerts: who is
// called for a P0 Git issue opened from a CRE case, and the settings. The
// entity service decides who may change what; its 400/403/409 reason is kept
// (mapScheduleRefusalError, a documented exception in CLAUDE.md): it is the
// only way the tab can say why a change was refused, or that someone else
// saved the settings first.
type SMEGitIssueAlertsHandler struct {
	entity smeGitIssueAlertsClient
}

// NewSMEGitIssueAlertsHandler constructs the handler.
func NewSMEGitIssueAlertsHandler(c smeGitIssueAlertsClient) *SMEGitIssueAlertsHandler {
	return &SMEGitIssueAlertsHandler{entity: c}
}

// smeTeamKeyRe is a Team Schedule team key.
var smeTeamKeyRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// Get handles GET /team-schedule/sme-git-issue-alerts.
func (h *SMEGitIssueAlertsHandler) Get(w http.ResponseWriter, r *http.Request) {
	if middleware.UserInfoFromContext(r.Context()) == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}
	result, err := h.entity.GetSMEGitIssueAlerts(r.Context())
	if err != nil {
		slog.ErrorContext(r.Context(), "entity GetSMEGitIssueAlerts failed", smeErrAttrs(err)...)
		mapUpstreamErrorGeneric(w, err, "Failed to load the SME alert chain.")
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// leadPath reads and checks {teamKey} and {userId}; false when it has already
// answered.
func leadPath(w http.ResponseWriter, r *http.Request) (string, string, bool) {
	teamKey, userID := r.PathValue("teamKey"), r.PathValue("userId")
	if !smeTeamKeyRe.MatchString(teamKey) || !uuidRe.MatchString(userID) {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return "", "", false
	}
	return teamKey, userID, true
}

// PutLead handles PUT /team-schedule/sme-git-issue-alerts/teams/{teamKey}/leads/{userId}.
func (h *SMEGitIssueAlertsHandler) PutLead(w http.ResponseWriter, r *http.Request) {
	// Who is asking comes first: an anonymous request is a 401, never a 400
	// for its path.
	if middleware.UserInfoFromContext(r.Context()) == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}
	teamKey, userID, ok := leadPath(w, r)
	if !ok {
		return
	}
	body, caller, ok := readScheduleBody(w, r)
	if !ok {
		return
	}
	if !isJSONObject(body) {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}
	result, err := h.entity.PutSMEGitIssueLead(r.Context(), teamKey, userID, body)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity PutSMEGitIssueLead failed", append([]any{"userID", caller}, smeErrAttrs(err)...)...)
		mapScheduleRefusalError(w, err, "Failed to save the SME lead.")
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// DeleteLead handles DELETE /team-schedule/sme-git-issue-alerts/teams/{teamKey}/leads/{userId}.
func (h *SMEGitIssueAlertsHandler) DeleteLead(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}
	teamKey, userID, ok := leadPath(w, r)
	if !ok {
		return
	}
	if err := h.entity.DeleteSMEGitIssueLead(r.Context(), teamKey, userID); err != nil {
		slog.ErrorContext(r.Context(), "entity DeleteSMEGitIssueLead failed", append([]any{"userID", user.UserID}, smeErrAttrs(err)...)...)
		mapScheduleRefusalError(w, err, "Failed to remove the SME lead.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// PutSettings handles PUT /team-schedule/sme-git-issue-alerts/settings.
func (h *SMEGitIssueAlertsHandler) PutSettings(w http.ResponseWriter, r *http.Request) {
	body, caller, ok := readScheduleBody(w, r)
	if !ok {
		return
	}
	if !isJSONObject(body) {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}
	result, err := h.entity.PutSMEGitIssueSettings(r.Context(), body)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity PutSMEGitIssueSettings failed", append([]any{"userID", caller}, smeErrAttrs(err)...)...)
		mapScheduleRefusalError(w, err, "Failed to save the SME alert settings.")
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// CreateTeam handles POST /team-schedule/sme-git-issue-alerts/teams.
func (h *SMEGitIssueAlertsHandler) CreateTeam(w http.ResponseWriter, r *http.Request) {
	body, caller, ok := readScheduleBody(w, r)
	if !ok {
		return
	}
	if !isJSONObject(body) {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}
	result, err := h.entity.CreateSMEGitIssueTeam(r.Context(), body)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity CreateSMEGitIssueTeam failed", append([]any{"userID", caller}, smeErrAttrs(err)...)...)
		mapScheduleRefusalError(w, err, "Failed to add the SME team.")
		return
	}
	writeJSON(w, http.StatusCreated, result)
}

// PatchTeam handles PATCH /team-schedule/sme-git-issue-alerts/teams/{teamKey}.
func (h *SMEGitIssueAlertsHandler) PatchTeam(w http.ResponseWriter, r *http.Request) {
	if middleware.UserInfoFromContext(r.Context()) == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}
	teamKey := r.PathValue("teamKey")
	if !smeTeamKeyRe.MatchString(teamKey) {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}
	body, caller, ok := readScheduleBody(w, r)
	if !ok {
		return
	}
	if !isJSONObject(body) {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}
	result, err := h.entity.PatchSMEGitIssueTeam(r.Context(), teamKey, body)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity PatchSMEGitIssueTeam failed", append([]any{"userID", caller}, smeErrAttrs(err)...)...)
		mapScheduleRefusalError(w, err, "Failed to change the SME team.")
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// PutMember handles PUT /team-schedule/sme-git-issue-alerts/teams/{teamKey}/members/{userId}.
func (h *SMEGitIssueAlertsHandler) PutMember(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}
	teamKey, userID, ok := leadPath(w, r)
	if !ok {
		return
	}
	result, err := h.entity.PutSMEGitIssueMember(r.Context(), teamKey, userID)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity PutSMEGitIssueMember failed", append([]any{"userID", user.UserID}, smeErrAttrs(err)...)...)
		mapScheduleRefusalError(w, err, "Failed to add the SME team member.")
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// DeleteMember handles DELETE /team-schedule/sme-git-issue-alerts/teams/{teamKey}/members/{userId}.
func (h *SMEGitIssueAlertsHandler) DeleteMember(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}
	teamKey, userID, ok := leadPath(w, r)
	if !ok {
		return
	}
	if err := h.entity.DeleteSMEGitIssueMember(r.Context(), teamKey, userID); err != nil {
		slog.ErrorContext(r.Context(), "entity DeleteSMEGitIssueMember failed", append([]any{"userID", user.UserID}, smeErrAttrs(err)...)...)
		mapScheduleRefusalError(w, err, "Failed to remove the SME team member.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
