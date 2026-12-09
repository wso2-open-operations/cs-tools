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
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/mail"
	"regexp"
	"strings"
)

// The incident API the Super App backend calls when an on-call engineer taps Acknowledge on a CSM
// incident notification (opensuperapp backend/modules/actions/sre_acknowledge.bal):
//
//	GET  /superapp/incidents/{id}             → {id, number, state, acknowledgedBy}
//	POST /superapp/incidents/{id}/acknowledge  {acknowledgedBy: email} → same shape
//
// {id} is the incident UUID or its number (INC…). Incidents have no "acknowledged" state of their
// own, so acknowledging claims the incident the way the CSM webapp does: the acknowledger becomes
// the assignee and a NEW incident moves to IN_PROGRESS. state is "resolved" for a finished
// incident, "acknowledged" for an assigned one and "open" otherwise. An incident someone already
// has is never taken over.

type entitySuperAppIncidentClient interface {
	GetIncident(ctx context.Context, id string) ([]byte, error)
	SearchIncidents(ctx context.Context, body []byte) ([]byte, error)
	UpdateIncident(ctx context.Context, id string, body []byte) ([]byte, error)
	SearchUsers(ctx context.Context, body []byte) ([]byte, error)
}

type SuperAppIncidentHandler struct {
	entity entitySuperAppIncidentClient
}

func NewSuperAppIncidentHandler(entity entitySuperAppIncidentClient) *SuperAppIncidentHandler {
	return &SuperAppIncidentHandler{entity: entity}
}

const (
	superAppStateOpen         = "open"
	superAppStateAcknowledged = "acknowledged"
	superAppStateResolved     = "resolved"

	errMsgInvalidIncidentID      = "Invalid incident ID: expected an incident UUID or number."
	errMsgInvalidAcknowledgedBy  = "The 'acknowledgedBy' field must be an email address."
	errMsgAcknowledgerNotFound   = "No CSM user has the email in 'acknowledgedBy'."
	errMsgAcknowledgerAmbiguous  = "More than one active CSM user has the email in 'acknowledgedBy'."
	errMsgAcknowledgeFailed      = "Failed to acknowledge incident."
	errMsgGetSuperAppIncidentErr = "Failed to retrieve incident."
)

var (
	incidentNumberRe = regexp.MustCompile(`(?i)^INC\d{1,32}$`)

	// Incident states in which the incident is finished.
	terminalIncidentStates = map[string]bool{"RESOLVED": true, "CLOSED": true, "CANCELLED": true}

	errInvalidIncidentID = errors.New("invalid incident id")
	errIncidentNotFound  = errors.New("incident not found")
)

// superAppIncident is the incident shape the Super App backend reads.
type superAppIncident struct {
	ID             string  `json:"id"`
	Number         string  `json:"number,omitempty"`
	State          string  `json:"state"`
	AcknowledgedBy *string `json:"acknowledgedBy"`
}

// entityIncident is the part of entity-service's IncidentView this handler needs.
type entityIncident struct {
	ID         string `json:"id"`
	Number     string `json:"number"`
	State      string `json:"state"`
	AssignedTo *struct {
		ID string `json:"id"`
	} `json:"assignedTo"`
}

func (i entityIncident) assigneeID() string {
	if i.AssignedTo == nil {
		return ""
	}
	return i.AssignedTo.ID
}

func (h *SuperAppIncidentHandler) GetIncident(w http.ResponseWriter, r *http.Request) {
	incident, ok := h.loadIncident(w, r)
	if !ok {
		return
	}

	view := superAppIncident{ID: incident.ID, Number: incident.Number, State: superAppStateOf(incident)}
	if assignee := incident.assigneeID(); assignee != "" {
		view.AcknowledgedBy = h.userEmail(r.Context(), assignee)
	}
	writeSuperAppIncident(w, view)
}

func (h *SuperAppIncidentHandler) AcknowledgeIncident(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, ErrMsgTooLarge)
			return
		}
		writeError(w, http.StatusBadRequest, errMsgReadBody)
		return
	}
	var req struct {
		AcknowledgedBy string `json:"acknowledgedBy"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}
	email, ok := normalizeEmail(req.AcknowledgedBy)
	if !ok {
		writeError(w, http.StatusBadRequest, errMsgInvalidAcknowledgedBy)
		return
	}

	incident, ok := h.loadIncident(w, r)
	if !ok {
		return
	}

	// Already finished or already someone's: report it as it is rather than taking it over.
	if state := superAppStateOf(incident); state != superAppStateOpen {
		view := superAppIncident{ID: incident.ID, Number: incident.Number, State: state}
		if assignee := incident.assigneeID(); assignee != "" {
			view.AcknowledgedBy = h.userEmail(r.Context(), assignee)
		}
		writeSuperAppIncident(w, view)
		return
	}

	userID, err := h.userIDByEmail(r.Context(), email)
	if errors.Is(err, errAmbiguousUser) {
		writeError(w, http.StatusUnprocessableEntity, errMsgAcknowledgerAmbiguous)
		return
	}
	if err != nil {
		slog.ErrorContext(r.Context(), "entity SearchUsers failed", "err", summarizeErr(err))
		mapUpstreamError(w, err, errMsgAcknowledgeFailed)
		return
	}
	if userID == "" {
		writeError(w, http.StatusUnprocessableEntity, errMsgAcknowledgerNotFound)
		return
	}

	patch := map[string]string{
		"assignedEngineerId": userID,
		// This service calls entity-service as itself, so the change is attributed to the
		// system; the work note records who actually acknowledged.
		"workNotes": fmt.Sprintf("Acknowledged by %s via the Super App.", email),
	}
	if incident.State == "NEW" {
		patch["state"] = "IN_PROGRESS"
	}
	patchBody, err := json.Marshal(patch)
	if err != nil {
		writeError(w, http.StatusInternalServerError, errMsgAcknowledgeFailed)
		return
	}
	if _, err := h.entity.UpdateIncident(r.Context(), incident.ID, patchBody); err != nil {
		slog.ErrorContext(r.Context(), "entity UpdateIncident failed", "incidentID", incident.ID, "err", summarizeErr(err))
		mapUpstreamError(w, err, errMsgAcknowledgeFailed)
		return
	}

	slog.InfoContext(r.Context(), "incident acknowledged from the Super App", "incidentID", incident.ID)
	writeSuperAppIncident(w, superAppIncident{
		ID:             incident.ID,
		Number:         incident.Number,
		State:          superAppStateAcknowledged,
		AcknowledgedBy: &email,
	})
}

// loadIncident resolves the {id} path value and reads the incident, writing the error response
// itself when that fails.
func (h *SuperAppIncidentHandler) loadIncident(w http.ResponseWriter, r *http.Request) (entityIncident, bool) {
	id, err := h.resolveIncidentID(r.Context(), r.PathValue("id"))
	switch {
	case errors.Is(err, errInvalidIncidentID):
		writeError(w, http.StatusBadRequest, errMsgInvalidIncidentID)
		return entityIncident{}, false
	case errors.Is(err, errIncidentNotFound):
		writeError(w, http.StatusNotFound, ErrMsgNotFound)
		return entityIncident{}, false
	case err != nil:
		slog.ErrorContext(r.Context(), "entity SearchIncidents failed", "err", summarizeErr(err))
		mapUpstreamError(w, err, errMsgGetSuperAppIncidentErr)
		return entityIncident{}, false
	}

	raw, err := h.entity.GetIncident(r.Context(), id)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity GetIncident failed", "incidentID", id, "err", summarizeErr(err))
		mapUpstreamError(w, err, errMsgGetSuperAppIncidentErr)
		return entityIncident{}, false
	}
	var incident entityIncident
	if err := json.Unmarshal(raw, &incident); err != nil || incident.ID == "" {
		slog.ErrorContext(r.Context(), "entity GetIncident returned an unexpected body", "incidentID", id)
		writeError(w, http.StatusInternalServerError, errMsgGetSuperAppIncidentErr)
		return entityIncident{}, false
	}
	return incident, true
}

// resolveIncidentID turns an incident UUID or number into the UUID entity-service reads by.
func (h *SuperAppIncidentHandler) resolveIncidentID(ctx context.Context, raw string) (string, error) {
	switch {
	case uuidRe.MatchString(raw):
		return raw, nil
	case incidentNumberRe.MatchString(raw):
	default:
		return "", errInvalidIncidentID
	}

	body, err := json.Marshal(map[string]any{
		"filters":    map[string]string{"number": strings.ToUpper(raw)},
		"pagination": map[string]int{"limit": 1},
	})
	if err != nil {
		return "", err
	}
	result, err := h.entity.SearchIncidents(ctx, body)
	if err != nil {
		return "", err
	}
	var found struct {
		Incidents []struct {
			ID string `json:"id"`
		} `json:"incidents"`
	}
	if err := json.Unmarshal(result, &found); err != nil {
		return "", fmt.Errorf("decode incident search: %w", err)
	}
	if len(found.Incidents) == 0 || found.Incidents[0].ID == "" {
		return "", errIncidentNotFound
	}
	return found.Incidents[0].ID, nil
}

// errAmbiguousUser is userIDByEmail's answer when more than one active user has the email.
var errAmbiguousUser = errors.New("more than one active user has the email")

// userIDByEmail returns the UUID of the one active platform user with an email, or "" when
// there is none. Emails are not unique on users, so it never picks among several: more than
// one is errAmbiguousUser, and the incident is not assigned to a guess.
func (h *SuperAppIncidentHandler) userIDByEmail(ctx context.Context, email string) (string, error) {
	users, err := h.searchUsers(ctx, map[string]any{"emails": []string{email}, "active": true}, 2)
	if err != nil || len(users) == 0 {
		return "", err
	}
	if len(users) > 1 {
		return "", errAmbiguousUser
	}
	return users[0].ID, nil
}

// userEmail returns a user's email, or nil when it cannot be looked up; acknowledgedBy is
// informational, so a failed lookup does not fail the request.
func (h *SuperAppIncidentHandler) userEmail(ctx context.Context, userID string) *string {
	users, err := h.searchUsers(ctx, map[string]any{"userIds": []string{userID}}, 1)
	if err != nil {
		slog.WarnContext(ctx, "entity SearchUsers failed; acknowledgedBy left empty", "err", summarizeErr(err))
		return nil
	}
	if len(users) == 0 || users[0].Email == "" {
		return nil
	}
	return &users[0].Email
}

type entityUser struct {
	ID    string `json:"id"`
	Email string `json:"email"`
}

func (h *SuperAppIncidentHandler) searchUsers(ctx context.Context, filters map[string]any, limit int) ([]entityUser, error) {
	body, err := json.Marshal(map[string]any{
		"filters":    filters,
		"pagination": map[string]int{"limit": limit},
	})
	if err != nil {
		return nil, err
	}
	result, err := h.entity.SearchUsers(ctx, body)
	if err != nil {
		return nil, err
	}
	var found struct {
		Users []entityUser `json:"users"`
	}
	if err := json.Unmarshal(result, &found); err != nil {
		return nil, fmt.Errorf("decode user search: %w", err)
	}
	return found.Users, nil
}

func superAppStateOf(incident entityIncident) string {
	switch {
	case terminalIncidentStates[incident.State]:
		return superAppStateResolved
	case incident.assigneeID() != "":
		return superAppStateAcknowledged
	default:
		return superAppStateOpen
	}
}

// normalizeEmail accepts a bare email address ("a@b.c", not "Name <a@b.c>"), lower-cased.
func normalizeEmail(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > 254 {
		return "", false
	}
	addr, err := mail.ParseAddress(trimmed)
	if err != nil || addr.Address != trimmed || addr.Name != "" {
		return "", false
	}
	return strings.ToLower(trimmed), true
}

func writeSuperAppIncident(w http.ResponseWriter, view superAppIncident) {
	body, err := json.Marshal(view)
	if err != nil {
		writeError(w, http.StatusInternalServerError, ErrMsgInternal)
		return
	}
	writeJSON(w, http.StatusOK, body)
}
