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
	"log/slog"
	"net/http"
	"net/mail"
	"strings"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/middleware"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/scim"
)

// entityInternalAccountClient abstracts the entity service calls that set up
// accounts and projects with no Salesforce record.
type entityInternalAccountClient interface {
	CreateAccount(ctx context.Context, body []byte) ([]byte, error)
	CreateAccountProject(ctx context.Context, accountID string, body []byte) ([]byte, error)
	InviteProjectContact(ctx context.Context, projectID string, body []byte) ([]byte, error)
	ProjectIsInternal(ctx context.Context, projectID string) (bool, error)
	RemoveProjectContact(ctx context.Context, projectID, email string) error
	UpdateProjectContactRoles(ctx context.Context, projectID, email string, roles []string) error
}

// identityLookup finds a person in the identity provider (SCIM).
type identityLookup interface {
	SearchUser(ctx context.Context, email string) (*scim.UserInfo, error)
}

// InternalAccountHandler handles the admin routes for internal accounts: the
// entity service does the work and checks the inputs, so bodies pass through.
type InternalAccountHandler struct {
	entity entityInternalAccountClient
	// identity supplies the name of a person invited to an internal project.
	// Nil leaves the invitation as sent.
	identity identityLookup
}

// NewInternalAccountHandler creates an InternalAccountHandler backed by the given entity client.
func NewInternalAccountHandler(entity entityInternalAccountClient) *InternalAccountHandler {
	return &InternalAccountHandler{entity: entity}
}

// WithIdentityLookup makes an invitation to an internal project take the
// person's name from the identity provider, as Add User does.
func (h *InternalAccountHandler) WithIdentityLookup(identity identityLookup) *InternalAccountHandler {
	h.identity = identity
	return h
}

// CreateAccount handles POST /accounts.
func (h *InternalAccountHandler) CreateAccount(w http.ResponseWriter, r *http.Request) {
	h.forward(w, r, "", "Failed to create account.", func(ctx context.Context, _ string, body []byte) ([]byte, error) {
		return h.entity.CreateAccount(ctx, body)
	})
}

// CreateAccountProject handles POST /accounts/{id}/projects.
func (h *InternalAccountHandler) CreateAccountProject(w http.ResponseWriter, r *http.Request) {
	h.forward(w, r, "id", "Failed to create project.", h.entity.CreateAccountProject)
}

// InviteProjectContact handles POST /projects/{id}/contacts. On an internal
// project the person's first and last name come from the identity provider, as
// in Add User, unless the caller sent one. Any other project is forwarded as is.
func (h *InternalAccountHandler) InviteProjectContact(w http.ResponseWriter, r *http.Request) {
	h.forward(w, r, "id", "Failed to invite contact.", func(ctx context.Context, id string, body []byte) ([]byte, error) {
		body, err := h.withIdentityName(ctx, id, body)
		if err != nil {
			return nil, err
		}
		return h.entity.InviteProjectContact(ctx, id, body)
	})
}

// identityNameError is a refusal whose message is safe to show the admin.
type identityNameError string

func (e identityNameError) Error() string { return string(e) }

// withIdentityName adds the identity provider's first and last name to an
// invitation body that carries neither, on an internal project only.
func (h *InternalAccountHandler) withIdentityName(ctx context.Context, projectID string, body []byte) ([]byte, error) {
	if h.identity == nil {
		return body, nil
	}
	var in map[string]any
	if err := json.Unmarshal(body, &in); err != nil {
		return body, nil
	}
	// The upstream decoder matches keys case-insensitively, so every spelling counts.
	emails, okEmail := foldedStrings(in, "email")
	firsts, okFirst := foldedStrings(in, "firstName")
	lasts, okLast := foldedStrings(in, "lastName")
	if !okEmail || !okFirst || !okLast {
		return nil, identityNameError("email, firstName and lastName must be text.")
	}
	if len(emails) > 1 {
		return nil, identityNameError("email must be given once.")
	}
	if len(emails) == 0 || emails[0] == "" || strings.Join(firsts, "") != "" || strings.Join(lasts, "") != "" {
		return body, nil
	}
	email := emails[0]
	internal, err := h.entity.ProjectIsInternal(ctx, projectID)
	if err != nil || !internal {
		return body, err
	}
	info, err := h.identity.SearchUser(ctx, email)
	if err != nil {
		slog.ErrorContext(ctx, "InviteProjectContact: scim SearchUser failed", "err", scimFailureCause(err))
		return nil, identityNameError("Could not look up this email in the identity provider. Please try again.")
	}
	if info == nil {
		return nil, identityNameError("No matching user was found in the identity provider for this email. Please verify the email address.")
	}
	first, last := strings.TrimSpace(info.FirstName), strings.TrimSpace(info.LastName)
	if first == "" && last == "" {
		return nil, identityNameError("The identity provider has no name on file for this email.")
	}
	deleteFolded(in, "firstName")
	deleteFolded(in, "lastName")
	in["firstName"], in["lastName"] = first, last
	return json.Marshal(in)
}

// foldedStrings returns the trimmed text under every key that equals name
// ignoring case. ok is false when one of them holds something other than text
// or null.
func foldedStrings(m map[string]any, name string) (vals []string, ok bool) {
	for k, v := range m {
		if !strings.EqualFold(k, name) {
			continue
		}
		switch t := v.(type) {
		case string:
			vals = append(vals, strings.TrimSpace(t))
		case nil:
		default:
			return nil, false
		}
	}
	return vals, true
}

// deleteFolded removes every key that equals name ignoring case.
func deleteFolded(m map[string]any, name string) {
	for k := range m {
		if strings.EqualFold(k, name) {
			delete(m, k)
		}
	}
}

// RemoveProjectContact handles POST /projects/{id}/contacts/remove with {"email": ...}.
// The address is in the body, not the URL, so it stays out of access logs and browser
// history. The entity service marks the contact DEACTIVATED (the row stays) and refuses a
// project that is linked to Salesforce, so this route cannot touch a customer project.
func (h *InternalAccountHandler) RemoveProjectContact(w http.ResponseWriter, r *http.Request) {
	user, id, in, ok := h.readContactChange(w, r)
	if !ok {
		return
	}
	// Only an internal project: removing a customer's contact would go to Salesforce,
	// and nothing in this portal does that from here. This is a fast early refusal;
	// entity-service re-checks in the same transaction as the change and is the
	// authoritative guard.
	if !h.requireInternalProject(w, r, user.UserID, id, "Users can only be removed here from an internal project.", "Failed to remove contact.") {
		return
	}
	if err := h.entity.RemoveProjectContact(r.Context(), id, in.Email); err != nil {
		slog.ErrorContext(r.Context(), "Failed to remove contact.", "userID", user.UserID, "id", id, "cause", scimFailureCause(err))
		mapUpstreamError(w, err, "Failed to remove contact.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// UpdateProjectContactRoles handles POST /projects/{id}/contacts/roles with
// {"email": ..., "roles": [...]}: it replaces the person's roles on an internal project.
// The address is in the body for the same reason as Remove. At least one role is
// required, because entity-service reads an empty list as "no roles at all" and a
// contact with none could not open the project; entity-service validates the names.
func (h *InternalAccountHandler) UpdateProjectContactRoles(w http.ResponseWriter, r *http.Request) {
	user, id, in, ok := h.readContactChange(w, r)
	if !ok {
		return
	}
	if len(in.Roles) == 0 {
		writeError(w, http.StatusBadRequest, "At least one role is required.")
		return
	}
	if !h.requireInternalProject(w, r, user.UserID, id, "Roles can only be changed here on an internal project.", "Failed to update contact roles.") {
		return
	}
	if err := h.entity.UpdateProjectContactRoles(r.Context(), id, in.Email, in.Roles); err != nil {
		slog.ErrorContext(r.Context(), "Failed to update contact roles.", "userID", user.UserID, "id", id, "cause", scimFailureCause(err))
		mapUpstreamError(w, err, "Failed to update contact roles.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// contactChange is the body of the remove and roles routes.
type contactChange struct {
	Email string   `json:"email"`
	Roles []string `json:"roles"`
}

// readContactChange checks the caller, the project id and the body shared by the
// remove and roles routes. It writes the error response itself and reports ok=false.
func (h *InternalAccountHandler) readContactChange(w http.ResponseWriter, r *http.Request) (*middleware.UserInfo, string, contactChange, bool) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return nil, "", contactChange{}, false
	}
	id := r.PathValue("id")
	if !uuidRe.MatchString(id) {
		writeError(w, http.StatusBadRequest, ErrMsgInvalidUUID)
		return nil, "", contactChange{}, false
	}
	raw, ok := readJSONBody(w, r)
	if !ok {
		return nil, "", contactChange{}, false
	}
	var in contactChange
	if err := json.Unmarshal(raw, &in); err != nil {
		writeError(w, http.StatusBadRequest, "A valid contact email is required.")
		return nil, "", contactChange{}, false
	}
	in.Email = strings.TrimSpace(in.Email)
	if addr, err := mail.ParseAddress(in.Email); err != nil || addr.Address != in.Email {
		writeError(w, http.StatusBadRequest, "A valid contact email is required.")
		return nil, "", contactChange{}, false
	}
	return user, id, in, true
}

// requireInternalProject answers 400 (refusalMsg) for a project with a Salesforce record.
func (h *InternalAccountHandler) requireInternalProject(w http.ResponseWriter, r *http.Request, userID, id, refusalMsg, failMsg string) bool {
	internal, err := h.entity.ProjectIsInternal(r.Context(), id)
	if err != nil {
		slog.ErrorContext(r.Context(), "Failed to read project.", "userID", userID, "id", id, "cause", scimFailureCause(err))
		mapUpstreamErrorGeneric(w, err, failMsg)
		return false
	}
	if !internal {
		writeError(w, http.StatusBadRequest, refusalMsg)
		return false
	}
	return true
}

// forward reads the JSON body, checks the optional path id and relays the
// entity service's answer as a 201. A refusal keeps the entity service's own
// message (mapUpstreamError), so the form can say why.
func (h *InternalAccountHandler) forward(
	w http.ResponseWriter,
	r *http.Request,
	pathParam, failMsg string,
	call func(ctx context.Context, id string, body []byte) ([]byte, error),
) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}

	id := ""
	if pathParam != "" {
		id = r.PathValue(pathParam)
		if !uuidRe.MatchString(id) {
			writeError(w, http.StatusBadRequest, ErrMsgInvalidUUID)
			return
		}
	}

	body, ok := readJSONBody(w, r)
	if !ok {
		return
	}

	result, err := call(r.Context(), id, body)
	if err != nil {
		var nameErr identityNameError
		if errors.As(err, &nameErr) {
			writeError(w, http.StatusBadRequest, nameErr.Error())
			return
		}
		slog.ErrorContext(r.Context(), failMsg, "userID", user.UserID, "id", id, "err", err)
		// The entity service's 400/409 reason (a repeated name or key, a domain that
		// is not allowed) is what the admin needs to fix the form, so it is shown.
		mapUpstreamError(w, err, failMsg)
		return
	}

	writeJSON(w, http.StatusCreated, result)
}
