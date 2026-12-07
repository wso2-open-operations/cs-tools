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
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/middleware"
)

// entityProjectClient abstracts the entity service project operations used by ProjectHandler.
type entityProjectClient interface {
	GetProject(ctx context.Context, id string) ([]byte, error)
	GetProjectMetadata(ctx context.Context, id string) ([]byte, error)
	SearchProjects(ctx context.Context, body []byte) ([]byte, error)
	AggregateProjects(ctx context.Context, body []byte) ([]byte, error)
	SearchProjectContacts(ctx context.Context, projectID string, body []byte) ([]byte, error)
	GetProjectContact(ctx context.Context, projectID, contactID string) ([]byte, error)
	UpdateProject(ctx context.Context, id string, body []byte) ([]byte, error)
}

// ProjectHandler handles HTTP requests for project operations, delegating to the
// entity service for data access.
type ProjectHandler struct {
	entity entityProjectClient
	access *AccessGuard
	sf     salesforceLinks
}

// WithSalesforceBaseURL turns on the salesforceUrl field on the project detail
// response. An empty base leaves the feature off.
func (h *ProjectHandler) WithSalesforceBaseURL(base string) *ProjectHandler {
	h.sf = newSalesforceLinks(base)
	return h
}

// NewProjectHandler creates a ProjectHandler backed by the given entity client.
func NewProjectHandler(entity entityProjectClient) *ProjectHandler {
	return &ProjectHandler{entity: entity}
}

// WithAccessGuard attaches the access guard UpdateProject consults to decide
// whether a caller may set closureState or suspensionProcessOverridden -- see
// projectUpdateAdminOnlyField's own doc comment. Mirrors CaseHandler.WithAccessGuard's own shape.
func (h *ProjectHandler) WithAccessGuard(g *AccessGuard) *ProjectHandler {
	h.access = g
	return h
}

// projectUpdateKeys returns the top-level keys of a PATCH /projects/{id}
// body, verbatim. Reads them as a token stream, the same way
// caseCreateTargetsAnnouncement (cases.go) does and for the identical reason:
// entity-service's decoder (encoding/json) matches a JSON key to a Go struct
// field without regard to case, so a check that only looked for one canonical
// spelling could be walked around by a body that spells the key differently.
// Callers must compare with hasProjectUpdateKey (strings.EqualFold), never
// strings.ToLower: encoding/json folds with Unicode simple folding, so a key
// like "closure\u017ftate" (long s) names closureState to the decoder but
// does not lower-case to it.
// A body this can't make sense of (not a JSON object) yields no keys;
// entity-service's own request decoding rejects it regardless.
func projectUpdateKeys(body []byte) []string {
	dec := json.NewDecoder(bytes.NewReader(body))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil
	}
	var keys []string
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return keys
		}
		key, _ := keyTok.(string)
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return keys
		}
		keys = append(keys, key)
	}
	return keys
}

// projectAdminOnlyKeys are the PATCH /projects/{id} request keys that need
// PermAdmin: suspensionProcessOverridden (the flag that exempts a project from
// the automatic Account Closure Process). closureState is gated separately, by
// PermManageProjectClosureState, so the project_state_manager role can set it.
var projectAdminOnlyKeys = []string{"suspensionProcessOverridden"}

// projectClosureStateKey is entity-service's direct override of a project's
// overall closure status (rather than letting it derive from the three closure
// sub-state fields). Setting it needs PermManageProjectClosureState.
const projectClosureStateKey = "closureState"

// projectUpdateAdminOnlyField returns the first projectAdminOnlyKeys name the
// PATCH /projects/{id} body sets, or "" when it sets none. Key matching is
// case-insensitive -- see projectUpdateKeys. Presence alone is enough to
// require admin -- even an explicit null (e.g. "closureState": null) is
// treated as targeting the field, since there is no legitimate reason a
// non-admin caller sends these fields at all.
func projectUpdateAdminOnlyField(body []byte) string {
	keys := projectUpdateKeys(body)
	for _, name := range projectAdminOnlyKeys {
		if hasProjectUpdateKey(keys, name) {
			return name
		}
	}
	return ""
}

// hasProjectUpdateKey reports whether keys contains name, matching the way
// encoding/json does (Unicode simple case folding).
func hasProjectUpdateKey(keys []string, name string) bool {
	return slices.ContainsFunc(keys, func(k string) bool { return strings.EqualFold(k, name) })
}

// projectOnboardingKeys are the PATCH /projects/{id} request keys gated by
// PermManageOnboarding: status, owner and the five onboarding dates.
var projectOnboardingKeys = []string{
	"onboardingStatus", "onboardingOwner",
	"onboardingStartDate", "onboardingGoLivePlanDate", "onboardingGoLiveDate", "onboardingExpiryDate",
	"onboardingProductionReadinessCompletionDate",
}

// projectUpdateTargets reports whether a PATCH /projects/{id} body sets any
// onboarding field (see projectOnboardingKeys) and whether it sets
// any other field. Same presence-only, case-insensitive matching as
// projectUpdateAdminOnlyField. An empty object targets neither, so it
// falls through to the PermWrite check and entity-service's own "at least one
// field" validation.
func projectUpdateTargets(body []byte) (onboarding, other bool) {
	for _, key := range projectUpdateKeys(body) {
		if strings.EqualFold(key, projectClosureStateKey) {
			// Judged on its own, by PermManageProjectClosureState.
			continue
		}
		if hasProjectUpdateKey(projectOnboardingKeys, key) {
			onboarding = true
		} else {
			other = true
		}
	}
	return onboarding, other
}

// GetProject handles GET /projects/{id}.
func (h *ProjectHandler) GetProject(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}

	id := r.PathValue("id")
	if id == "" {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}

	result, err := h.entity.GetProject(r.Context(), id)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity GetProject failed", "userID", user.UserID, "projectID", id, "err", err)
		mapUpstreamErrorGeneric(w, err, "Failed to retrieve project.")
		return
	}

	writeJSON(w, http.StatusOK, h.sf.annotateObject(result, salesforceProjectObject))
}

// GetProjectMetadata handles GET /projects/{id}/metadata.
func (h *ProjectHandler) GetProjectMetadata(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}

	id := r.PathValue("id")
	if id == "" {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}

	result, err := h.entity.GetProjectMetadata(r.Context(), id)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity GetProjectMetadata failed", "userID", user.UserID, "projectID", id, "err", err)
		mapUpstreamErrorGeneric(w, err, "Failed to retrieve project metadata.")
		return
	}

	writeJSON(w, http.StatusOK, result)
}

// SearchProjects handles POST /projects/search.
func (h *ProjectHandler) SearchProjects(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		if _, ok := err.(*http.MaxBytesError); ok {
			writeError(w, http.StatusRequestEntityTooLarge, ErrMsgTooLarge)
			return
		}
		writeError(w, http.StatusBadRequest, errMsgReadBody)
		return
	}

	if !json.Valid(body) {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}

	// TODO: Decode into a typed SearchProjectsRequest and validate fields before forwarding.

	result, err := h.entity.SearchProjects(r.Context(), body)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity SearchProjects failed", "userID", user.UserID, "err", err)
		mapUpstreamErrorGeneric(w, err, "Failed to search projects.")
		return
	}

	// TODO: Unmarshal result and filter to only the fields required by the frontend.
	writeJSON(w, http.StatusOK, result)
}

// AggregateProjects handles POST /projects/aggregate: project counts per
// onboarding owner, onboarding status or region, for dashboard widgets. The
// body ({filters, groupBy, maxGroups}) is forwarded as is and checked by the
// entity service, which also narrows the counts to what the caller may see.
func (h *ProjectHandler) AggregateProjects(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}
	body, ok := readJSONBody(w, r)
	if !ok {
		return
	}
	result, err := h.entity.AggregateProjects(r.Context(), body)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity AggregateProjects failed", "userID", user.UserID, "err", err)
		mapUpstreamErrorGeneric(w, err, "Failed to aggregate projects.")
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// SearchProjectContacts handles POST /projects/{id}/contacts/search.
// The endpoint is path-scoped, so the request body is capped and forwarded to the
// entity service as-is (no fields are injected) and the response is returned verbatim.
func (h *ProjectHandler) SearchProjectContacts(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}

	id := r.PathValue("id")
	if id == "" || !uuidRe.MatchString(id) {
		writeError(w, http.StatusBadRequest, ErrMsgInvalidUUID)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		if _, ok := err.(*http.MaxBytesError); ok {
			writeError(w, http.StatusRequestEntityTooLarge, ErrMsgTooLarge)
			return
		}
		writeError(w, http.StatusBadRequest, errMsgReadBody)
		return
	}

	if len(body) > 0 && !json.Valid(body) {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}

	result, err := h.entity.SearchProjectContacts(r.Context(), id, body)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity SearchProjectContacts failed", "userID", user.UserID, "projectID", id, "err", err)
		mapUpstreamErrorGeneric(w, err, "Failed to search project contacts.")
		return
	}

	writeJSON(w, http.StatusOK, result)
}

// GetProjectContact handles GET /projects/{id}/contacts/{contactId}.
//
// Returns one contact's attributes for a single project: their roles on it, their
// registration state and their notification preference.
func (h *ProjectHandler) GetProjectContact(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}

	id := r.PathValue("id")
	if id == "" || !uuidRe.MatchString(id) {
		writeError(w, http.StatusBadRequest, ErrMsgInvalidUUID)
		return
	}

	contactID := r.PathValue("contactId")
	if contactID == "" || !uuidRe.MatchString(contactID) {
		writeError(w, http.StatusBadRequest, ErrMsgInvalidUUID)
		return
	}

	result, err := h.entity.GetProjectContact(r.Context(), id, contactID)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity GetProjectContact failed",
			"userID", user.UserID, "projectID", id, "contactID", contactID, "err", err)
		mapUpstreamErrorGeneric(w, err, "Failed to fetch the project contact.")
		return
	}

	writeJSON(w, http.StatusOK, result)
}

// UpdateProject handles PATCH /projects/{id}.
// The endpoint is path-scoped, so the request body is capped and forwarded to the
// entity service as-is (no fields are injected) and the response is returned verbatim.
// The entity service is the source of truth for field-level validation (e.g. at
// least one field must be provided); the backend has no role-based access control
// layer for most of this route's fields, so any authenticated user may set them
// today, matching the existing convention on other PATCH endpoints in this
// codebase. closureState and suspensionProcessOverridden are the exceptions:
// the first directly overrides a project's overall closure status (bypassing
// the usual derivation from its three sub-state fields), the second exempts the
// project from the automatic Account Closure Process, so both are narrowed to
// PermAdmin in-handler --
// mirroring CaseHandler.SearchCases' own caseSearchTargetsSecurityReports
// pattern -- rather than re-gating this whole, otherwise cs_engineer-reachable
// route.
func (h *ProjectHandler) UpdateProject(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}

	id := r.PathValue("id")
	if id == "" || !uuidRe.MatchString(id) {
		writeError(w, http.StatusBadRequest, ErrMsgInvalidUUID)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		if _, ok := err.(*http.MaxBytesError); ok {
			writeError(w, http.StatusRequestEntityTooLarge, ErrMsgTooLarge)
			return
		}
		writeError(w, http.StatusBadRequest, errMsgReadBody)
		return
	}

	if !json.Valid(body) {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}

	if field := projectUpdateAdminOnlyField(body); field != "" && !(h.access != nil && h.access.Permits(PermAdmin, user.Roles)) {
		slog.WarnContext(r.Context(), "access denied: non-admin attempted to set admin-only project field "+field, "userID", user.UserID, "projectID", id)
		writeError(w, http.StatusForbidden, ErrMsgForbidden)
		return
	}

	// closureState (suspend / reactivate) has its own permission; presence alone
	// targets it, even an explicit null, same as the admin-only keys.
	closure := hasProjectUpdateKey(projectUpdateKeys(body), projectClosureStateKey)
	if closure && !(h.access != nil && h.access.Permits(PermManageProjectClosureState, user.Roles)) {
		slog.WarnContext(r.Context(), "access denied: caller lacks permission to set a project's closure state", "userID", user.UserID, "projectID", id)
		writeError(w, http.StatusForbidden, ErrMsgForbidden)
		return
	}

	onboarding, other := projectUpdateTargets(body)
	if onboarding && !(h.access != nil && h.access.Permits(PermManageOnboarding, user.Roles)) {
		slog.WarnContext(r.Context(), "access denied: caller lacks onboarding permission to set project onboarding fields", "userID", user.UserID, "projectID", id)
		writeError(w, http.StatusForbidden, ErrMsgForbidden)
		return
	}
	// A body with no recognised field also lands here (other == false and
	// onboarding == false), so a caller needs PermWrite to reach
	// entity-service's own "at least one field" rejection, as before.
	if (other || (!onboarding && !closure)) && !(h.access != nil && h.access.Permits(PermWrite, user.Roles)) {
		slog.WarnContext(r.Context(), "access denied: caller lacks write permission to update project fields", "userID", user.UserID, "projectID", id)
		writeError(w, http.StatusForbidden, ErrMsgForbidden)
		return
	}

	result, err := h.entity.UpdateProject(r.Context(), id, body)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity UpdateProject failed", "userID", user.UserID, "projectID", id, "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to update project.")
		return
	}

	writeJSON(w, http.StatusOK, result)
}
