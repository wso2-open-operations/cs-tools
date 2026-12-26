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
	"io"
	"log/slog"
	"net/http"
	"strings"
	"syscall"
	"time"

	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/dto"
	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/entity"
	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/middleware"
	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/scim"
	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/usermanagement"
)

// entityWriteTimeout bounds an entity-service membership write that runs on a
// context detached from the request (see entityWriteContext). It sits above
// the entity client's own 25-second timeout, so in practice that timeout
// fires first; this one only guarantees the detached call cannot run forever.
const entityWriteTimeout = 30 * time.Second

// entityWriteContext returns the context an entity-service membership write
// runs on: the request's values (user token, correlation id) without its
// cancellation, and with its own deadline. A write updates Salesforce and
// then commits Postgres, so abandoning it halfway because the admin closed
// the tab or the connection dropped would leave Salesforce written and the
// database not. Letting it finish is the safer outcome in every case.
func entityWriteContext(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(r.Context()), entityWriteTimeout)
}

// invitationOutcomeUnknown reports whether an invite failed in a way that
// says nothing about whether entity-service committed it:
//
//   - The portal's own client stopped waiting (context.DeadlineExceeded).
//   - The connection dropped before an answer arrived (EOF, reset).
//   - A gateway in front of entity-service answered 502 or 504 because its
//     backend went quiet. entity-service never answers either status
//     itself; its own failures are 4xx, 500 or 503, which stay errors.
func invitationOutcomeUnknown(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, io.EOF) ||
		errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, syscall.ECONNRESET) {
		return true
	}
	var apiErr *apierror.Error
	return errors.As(err, &apiErr) &&
		(apiErr.StatusCode == http.StatusBadGateway || apiErr.StatusCode == http.StatusGatewayTimeout)
}

// invitationProcessingResponse is the 202 body CreateProjectContact returns
// when the portal stopped waiting before entity-service answered.
type invitationProcessingResponse struct {
	Message string `json:"message"`
	Status  string `json:"status"`
}

// invitationStatusProcessing is invitationProcessingResponse.Status: the
// webapp keeps the row pending and refreshes the list until it appears.
const invitationStatusProcessing = "PROCESSING"

// membershipStateDeactivated is the membership state that no longer grants
// anything, compared case-insensitively against the contact list's status.
const membershipStateDeactivated = "DEACTIVATED"

// membershipStateRegistered is the state entity-service scopes a caller to.
const membershipStateRegistered = "REGISTERED"

// entityProjectResolver is the subset of the entity client ContactHandler
// needs — just enough to resolve a project's Salesforce ID for the
// downstream project-contact onboarding service, which is keyed on it.
type entityProjectResolver interface {
	GetProject(ctx context.Context, id string) (entity.ProjectDetailsView, error)
}

// membershipsClient is the entity-service side of the same operations. It
// replaces contactsClient after cutover: entity-service updates Postgres and
// Salesforce in one transaction, so the portal no longer needs a second
// service that writes Salesforce on its own. Keyed on the project UUID, not
// the project's Salesforce Id.
type membershipsClient interface {
	CreateProjectMembership(ctx context.Context, projectID string, req entity.CreateProjectMembershipRequest) (entity.ProjectMembership, error)
	UpdateProjectMembershipRoles(ctx context.Context, projectID, email string, req entity.UpdateProjectMembershipRolesRequest) (entity.ProjectMembership, error)
	DeactivateProjectMembership(ctx context.Context, projectID, email string) error
	ResendProjectMembershipInvitation(ctx context.Context, projectID, email string) error
	// The same three writes keyed by the membership row id, so no address
	// travels in a URL. entity-service looks the id up inside projectID only.
	UpdateProjectMembershipRolesByID(ctx context.Context, projectID, membershipID string, req entity.UpdateProjectMembershipRolesRequest) (entity.ProjectMembership, error)
	DeactivateProjectMembershipByID(ctx context.Context, projectID, membershipID string) error
	ResendProjectMembershipInvitationByID(ctx context.Context, projectID, membershipID string) error
	// ValidateProjectMembership is the invitation's dry run: the same checks
	// CreateProjectMembership makes, with nothing written.
	ValidateProjectMembership(ctx context.Context, projectID string, req entity.ValidateProjectMembershipRequest) (entity.ProjectMembershipValidation, error)
	ListProjectContacts(ctx context.Context, projectID string) ([]entity.ProjectContact, error)
	// GetMe answers which account roles the caller holds, for the admin check.
	GetMe(ctx context.Context) (entity.GetUserMeResponse, error)
}

// contactsClient abstracts the project-contact onboarding service operations
// used by ContactHandler.
type contactsClient interface {
	GetProjectContacts(ctx context.Context, projectID string) ([]usermanagement.Contact, error)
	CreateProjectContact(ctx context.Context, projectID string, req usermanagement.OnBoardContactPayload) (usermanagement.Membership, error)
	RemoveProjectContact(ctx context.Context, projectID, contactEmail, adminEmail string) (usermanagement.Membership, error)
	UpdateMembershipRole(ctx context.Context, projectID, contactEmail string, req usermanagement.MembershipRolePayload) (usermanagement.Membership, error)
	ValidateProjectContact(ctx context.Context, req usermanagement.ValidationPayload) (contact *usermanagement.Contact, conflict bool, err error)
}

// identityLookup finds a person in the identity provider (SCIM).
type identityLookup interface {
	SearchUserWithName(ctx context.Context, email string) (*scim.UserInfo, error)
}

// ContactHandler handles HTTP requests for project contact/membership
// management, backed by a separate microservice (not entity-service, not
// SCIM) keyed on the project's Salesforce ID.
type ContactHandler struct {
	entity      entityProjectResolver
	contacts    contactsClient
	memberships membershipsClient
	// identity supplies the name of a person added to an Internal App Support
	// project, so the admin does not type it. Nil leaves those names as sent.
	identity identityLookup
	// portalContactsEnabled is CSM_MIGRATION_PORTAL_CONTACTS_ENABLED. On, the
	// contact list, the admin check and every write below go to
	// entity-service and the CSM database; off, they go to the pre-cutover
	// onboarding service exactly as before. Keeping both paths is what makes
	// the cutover reversible without a redeploy of anything but this flag.
	portalContactsEnabled bool
}

// NewContactHandler creates a ContactHandler backed by the given entity and
// project-contact onboarding service clients. memberships may be nil when
// portalContacts is false, which is the pre-cutover shape.
func NewContactHandler(entityClient entityProjectResolver, contactsClient contactsClient, memberships membershipsClient, portalContacts bool) *ContactHandler {
	return &ContactHandler{
		entity:                entityClient,
		contacts:              contactsClient,
		memberships:           memberships,
		portalContactsEnabled: portalContacts && memberships != nil,
	}
}

// WithIdentityLookup makes adds to an Internal App Support project take the
// person's name from the identity provider.
func (h *ContactHandler) WithIdentityLookup(identity identityLookup) *ContactHandler {
	h.identity = identity
	return h
}

// PortalContactsEnabled reports the handler's effective mode: true only when
// the flag is on and an entity-service memberships client was supplied. In that
// mode every write handler calls requireProjectAdmin before touching anything,
// so the route middleware may defer the authorization decision to it.
func (h *ContactHandler) PortalContactsEnabled() bool { return h.portalContactsEnabled }

// GetProjectContacts handles GET /projects/{id}/contacts.
func (h *ContactHandler) GetProjectContacts(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}

	projectID := r.PathValue("id")
	if projectID == "" || !uuidRe.MatchString(projectID) {
		writeError(w, http.StatusBadRequest, ErrMsgInvalidUUID)
		return
	}

	if h.portalContactsEnabled {
		contacts, err := h.memberships.ListProjectContacts(r.Context(), projectID)
		if err != nil {
			slog.ErrorContext(r.Context(), "entity ListProjectContacts failed", "userID", user.UserID, "projectID", projectID, "err", summarizeErr(err))
			mapUpstreamError(w, err, "Failed to retrieve project contacts.")
			return
		}
		writeJSONValue(w, http.StatusOK, dto.MapEntityProjectContacts(contacts))
		return
	}

	project, err := h.entity.GetProject(r.Context(), projectID)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity GetProject failed", "userID", user.UserID, "projectID", projectID, "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to retrieve project details.")
		return
	}

	result, err := h.contacts.GetProjectContacts(r.Context(), project.SfID)
	if err != nil {
		slog.ErrorContext(r.Context(), "usermanagement GetProjectContacts failed", "userID", user.UserID, "projectID", projectID, "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to retrieve project contacts.")
		return
	}

	writeJSONValue(w, http.StatusOK, dto.MapContacts(result))
}

// CreateProjectContact handles POST /projects/{id}/contacts. AdminEmail is
// always the caller's own email, never client-supplied.
func (h *ContactHandler) CreateProjectContact(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}

	projectID := r.PathValue("id")
	if projectID == "" || !uuidRe.MatchString(projectID) {
		writeError(w, http.StatusBadRequest, ErrMsgInvalidUUID)
		return
	}

	body, ok := readJSONBody(w, r)
	if !ok {
		return
	}
	var req dto.ContactOnboardRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}
	if !dto.ValidContactEmail(req.ContactEmail) {
		writeError(w, http.StatusBadRequest, "Invalid contact email format.")
		return
	}

	if h.portalContactsEnabled {
		if !h.requireProjectAdmin(w, r, user, projectID) {
			return
		}
		membershipReq := dto.BuildCreateProjectMembershipRequest(req, user.Email)
		if h.isInternalAppProject(r.Context(), user, projectID) {
			// The name comes from the identity provider, never from the browser.
			first, last, ok := h.lookupInviteeName(w, r, user, req.ContactEmail)
			if !ok {
				return
			}
			membershipReq.FirstName, membershipReq.LastName = first, last
		}
		wctx, cancel := entityWriteContext(r)
		defer cancel()
		membership, err := h.memberships.CreateProjectMembership(wctx, projectID, membershipReq)
		if invitationOutcomeUnknown(err) {
			// The answer was lost, not refused: entity-service keeps going
			// and commits, so reporting a failure here would tell the admin
			// an invitation failed when it is about to exist. A retry would
			// then be refused as a duplicate. 202 tells the webapp to keep
			// the row pending and refresh the list until it shows up.
			slog.WarnContext(r.Context(), "entity CreateProjectMembership still running when the portal stopped waiting", "userID", user.UserID, "projectID", projectID)
			writeJSONValue(w, http.StatusAccepted, invitationProcessingResponse{
				Message: "The invitation is still being processed.",
				Status:  invitationStatusProcessing,
			})
			return
		}
		if err != nil {
			slog.ErrorContext(r.Context(), "entity CreateProjectMembership failed", "userID", user.UserID, "projectID", projectID, "err", summarizeErr(err))
			writeUpstreamMessage(w, err, "Failed to add project contact.")
			return
		}
		writeJSONValue(w, http.StatusOK, dto.MapEntityMembership(membership))
		return
	}

	project, err := h.entity.GetProject(r.Context(), projectID)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity GetProject failed", "userID", user.UserID, "projectID", projectID, "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to retrieve project details.")
		return
	}

	result, err := h.contacts.CreateProjectContact(r.Context(), project.SfID, dto.BuildOnBoardContactPayload(req, user.Email))
	if err != nil {
		slog.ErrorContext(r.Context(), "usermanagement CreateProjectContact failed", "userID", user.UserID, "projectID", projectID, "err", summarizeErr(err))
		writeUpstreamMessage(w, err, "Failed to add project contact.")
		return
	}

	writeJSONValue(w, http.StatusOK, dto.MapMembership(result))
}

// contactTarget names the membership a write acts on: by the contact's
// address (the deprecated {email} routes) or by the membership row id (the
// /memberships routes). Exactly one is set.
//
// No write rule in this handler depends on the target's address: the
// authorization is about the caller (requireProjectAdmin, by the caller's own
// verified email), and the "self-removal" and "last admin" style rules, if
// any, are entity-service's and run on the row it resolves. So the id path
// needs no email lookup, and cannot skip a check the email path makes.
type contactTarget struct {
	email        string
	membershipID string
}

// RemoveProjectContact handles DELETE /projects/{id}/contacts/{email}.
//
// Deprecated: the address travels in the URL path, so it ends up in gateway
// access logs. Kept for clients that have not moved to
// DELETE /projects/{id}/memberships/{membershipId} (RemoveProjectMembership).
func (h *ContactHandler) RemoveProjectContact(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}
	email := r.PathValue("email")
	if email == "" {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}
	h.removeProjectContact(w, r, user, r.PathValue("id"), contactTarget{email: email})
}

// RemoveProjectMembership handles DELETE /projects/{id}/memberships/{membershipId}.
// Same behaviour as RemoveProjectContact, addressed by the membership row id.
// Only available on the database-backed contacts path.
func (h *ContactHandler) RemoveProjectMembership(w http.ResponseWriter, r *http.Request) {
	user, target, ok := h.membershipRouteTarget(w, r)
	if !ok {
		return
	}
	h.removeProjectContact(w, r, user, r.PathValue("id"), target)
}

// membershipRouteTarget is the entry shared by the three /memberships
// routes: authentication first, then the flag, then the two path ids. With the
// database-backed contacts path off the routes answer 404, as the resend route
// does: there is no pre-cutover equivalent of a row id.
func (h *ContactHandler) membershipRouteTarget(w http.ResponseWriter, r *http.Request) (*middleware.UserInfo, contactTarget, bool) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return nil, contactTarget{}, false
	}
	if !h.portalContactsEnabled {
		writeError(w, http.StatusNotFound, "Membership routes are not available.")
		return nil, contactTarget{}, false
	}
	projectID, membershipID := r.PathValue("id"), r.PathValue("membershipId")
	if projectID == "" || !uuidRe.MatchString(projectID) || membershipID == "" || !uuidRe.MatchString(membershipID) {
		writeError(w, http.StatusBadRequest, ErrMsgInvalidUUID)
		return nil, contactTarget{}, false
	}
	return user, contactTarget{membershipID: membershipID}, true
}

func (h *ContactHandler) removeProjectContact(w http.ResponseWriter, r *http.Request, user *middleware.UserInfo, projectID string, target contactTarget) {
	if projectID == "" || !uuidRe.MatchString(projectID) {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}

	if h.portalContactsEnabled {
		if !h.requireProjectAdmin(w, r, user, projectID) {
			return
		}
		wctx, cancel := entityWriteContext(r)
		defer cancel()
		var err error
		if target.membershipID != "" {
			err = h.memberships.DeactivateProjectMembershipByID(wctx, projectID, target.membershipID)
		} else {
			err = h.memberships.DeactivateProjectMembership(wctx, projectID, target.email)
		}
		if err != nil {
			slog.ErrorContext(r.Context(), "entity DeactivateProjectMembership failed", "userID", user.UserID, "projectID", projectID, "err", summarizeErr(err))
			writeUpstreamMessage(w, err, "Failed to remove project contact.")
			return
		}
		writeJSONValue(w, http.StatusOK, map[string]string{"message": "Project contact removed successfully!"})
		return
	}

	project, err := h.entity.GetProject(r.Context(), projectID)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity GetProject failed", "userID", user.UserID, "projectID", projectID, "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to retrieve project details.")
		return
	}

	result, err := h.contacts.RemoveProjectContact(r.Context(), project.SfID, target.email, user.Email)
	if err != nil {
		slog.ErrorContext(r.Context(), "usermanagement RemoveProjectContact failed", "userID", user.UserID, "projectID", projectID, "err", summarizeErr(err))
		writeUpstreamMessage(w, err, "Failed to remove project contact.")
		return
	}

	_ = result // this endpoint returns a fixed success message here, not the membership details.
	writeJSONValue(w, http.StatusOK, map[string]string{"message": "Project contact removed successfully!"})
}

// UpdateProjectContactRole handles PATCH /projects/{id}/contacts/{email}.
//
// Deprecated: the address travels in the URL path, so it ends up in gateway
// access logs. Kept for clients that have not moved to
// PATCH /projects/{id}/memberships/{membershipId} (UpdateProjectMembership).
func (h *ContactHandler) UpdateProjectContactRole(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}

	projectID := r.PathValue("id")
	email := r.PathValue("email")
	if projectID == "" || !uuidRe.MatchString(projectID) || email == "" {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}

	body, ok := readJSONBody(w, r)
	if !ok {
		return
	}
	var req dto.MembershipRoleUpdateRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}
	h.updateProjectContactRole(w, r, user, projectID, contactTarget{email: email}, req)
}

// UpdateProjectMembership handles PATCH /projects/{id}/memberships/{membershipId}.
// Same behaviour and body as UpdateProjectContactRole, addressed by the
// membership row id. Only available on the database-backed contacts path.
func (h *ContactHandler) UpdateProjectMembership(w http.ResponseWriter, r *http.Request) {
	user, target, ok := h.membershipRouteTarget(w, r)
	if !ok {
		return
	}
	body, ok := readJSONBody(w, r)
	if !ok {
		return
	}
	var req dto.MembershipRoleUpdateRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}
	h.updateProjectContactRole(w, r, user, r.PathValue("id"), target, req)
}

func (h *ContactHandler) updateProjectContactRole(w http.ResponseWriter, r *http.Request, user *middleware.UserInfo, projectID string, target contactTarget, req dto.MembershipRoleUpdateRequest) {
	if h.portalContactsEnabled {
		if !h.requireProjectAdmin(w, r, user, projectID) {
			return
		}
		wctx, cancel := entityWriteContext(r)
		defer cancel()
		entityReq := entity.UpdateProjectMembershipRolesRequest{Roles: dto.RolesFromRoleUpdateRequest(req)}
		var (
			membership entity.ProjectMembership
			err        error
		)
		if target.membershipID != "" {
			membership, err = h.memberships.UpdateProjectMembershipRolesByID(wctx, projectID, target.membershipID, entityReq)
		} else {
			membership, err = h.memberships.UpdateProjectMembershipRoles(wctx, projectID, target.email, entityReq)
		}
		if err != nil {
			slog.ErrorContext(r.Context(), "entity UpdateProjectMembershipRoles failed", "userID", user.UserID, "projectID", projectID, "err", summarizeErr(err))
			writeUpstreamMessage(w, err, "Failed to update project contact.")
			return
		}
		writeJSONValue(w, http.StatusOK, dto.MapEntityMembership(membership))
		return
	}

	project, err := h.entity.GetProject(r.Context(), projectID)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity GetProject failed", "userID", user.UserID, "projectID", projectID, "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to retrieve project details.")
		return
	}

	result, err := h.contacts.UpdateMembershipRole(r.Context(), project.SfID, target.email, dto.BuildMembershipRolePayload(req, user.Email))
	if err != nil {
		slog.ErrorContext(r.Context(), "usermanagement UpdateMembershipRole failed", "userID", user.UserID, "projectID", projectID, "err", summarizeErr(err))
		writeUpstreamMessage(w, err, "Failed to update project contact.")
		return
	}

	writeJSONValue(w, http.StatusOK, dto.MapMembership(result))
}

// ValidateProjectContact handles POST /projects/{id}/contacts/validate, which
// the webapp calls before it shows the invite form.
//
// With CSM_MIGRATION_PORTAL_CONTACTS_ENABLED on it asks entity-service's
// invitation dry run, which runs the very checks the invitation will (public
// email domains, the account's domain list from Salesforce, duplicate
// contacts, the inviter's account owning or partnering the project, and an
// existing active membership). The admin check the pre-cutover service made
// is requireProjectAdmin here, as for every write. Off, it asks the
// pre-cutover onboarding service. Either way the webapp sees the same
// contract: 200 with isContactValid and one of the dto.ContactValidationMsg*
// messages, 409 for somebody already on the project, and any other refusal
// as an error status whose message says why.
func (h *ContactHandler) ValidateProjectContact(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}

	projectID := r.PathValue("id")
	if projectID == "" || !uuidRe.MatchString(projectID) {
		writeError(w, http.StatusBadRequest, ErrMsgInvalidUUID)
		return
	}

	body, ok := readJSONBody(w, r)
	if !ok {
		return
	}
	var req dto.ContactValidationRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}

	if h.portalContactsEnabled {
		email := strings.TrimSpace(req.ContactEmail)
		if !dto.ValidContactEmail(email) {
			writeError(w, http.StatusBadRequest, dto.ContactValidationMsgInvalidEmail)
			return
		}
		if !h.requireProjectAdmin(w, r, user, projectID) {
			return
		}
		// A read: nothing is written, so unlike the writes this runs on the
		// request's own context and may be abandoned with it.
		result, err := h.memberships.ValidateProjectMembership(r.Context(), projectID, entity.ValidateProjectMembershipRequest{
			Email:        email,
			InviterEmail: strings.TrimSpace(user.Email),
		})
		if err != nil {
			slog.ErrorContext(r.Context(), "entity ValidateProjectMembership failed", "userID", user.UserID, "projectID", projectID, "err", summarizeErr(err))
			mapUpstreamError(w, err, "Failed to validate project contact.")
			return
		}
		if result.Valid && h.writeInternalAppInvitee(w, r, user, projectID, email) {
			return
		}
		writeEntityContactValidation(w, r, user, projectID, result)
		return
	}

	project, err := h.entity.GetProject(r.Context(), projectID)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity GetProject failed", "userID", user.UserID, "projectID", projectID, "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to retrieve project details.")
		return
	}

	contact, conflict, err := h.contacts.ValidateProjectContact(r.Context(), usermanagement.ValidationPayload{
		ProjectID:    project.SfID,
		ContactEmail: req.ContactEmail,
		AdminEmail:   user.Email,
	})
	if conflict {
		writeError(w, http.StatusConflict, dto.ContactValidationMsgConflict)
		return
	}
	if err != nil {
		slog.ErrorContext(r.Context(), "usermanagement ValidateProjectContact failed", "userID", user.UserID, "projectID", projectID, "err", summarizeErr(err))
		writeUpstreamMessage(w, err, "Failed to validate project contact.")
		return
	}

	if contact != nil {
		mapped := dto.MapContact(*contact)
		writeJSONValue(w, http.StatusOK, dto.ContactValidationResponse{
			IsContactValid: true,
			Message:        dto.ContactValidationMsgExistingContact,
			ContactDetails: &mapped,
		})
		return
	}

	writeJSONValue(w, http.StatusOK, dto.ContactValidationResponse{
		IsContactValid: true,
		Message:        dto.ContactValidationMsgNewContact,
	})
}

// isInternalAppProject reports whether the project is an Internal App Support
// project. It is false, without a read, when no identity lookup is wired. A
// failed read is logged and counts as "no", so the add keeps the flow every
// other project type has and is never blocked by this check.
func (h *ContactHandler) isInternalAppProject(ctx context.Context, user *middleware.UserInfo, projectID string) bool {
	if h.identity == nil {
		return false
	}
	project, err := h.entity.GetProject(ctx, projectID)
	if err != nil {
		slog.WarnContext(ctx, "entity GetProject failed; adding the contact without the identity provider's name", "userID", user.UserID, "projectID", projectID, "err", summarizeErr(err))
		return false
	}
	return isInternalAppSupportType(project.SubscriptionType)
}

// lookupInviteeName returns the first and last name the identity provider
// holds for email. When it cannot, it writes the 400 and reports ok=false.
func (h *ContactHandler) lookupInviteeName(w http.ResponseWriter, r *http.Request, user *middleware.UserInfo, email string) (first, last string, ok bool) {
	info, err := h.identity.SearchUserWithName(r.Context(), email)
	if err != nil {
		slog.ErrorContext(r.Context(), "scim SearchUser failed", "userID", user.UserID, "err", summarizeErr(err))
		writeError(w, http.StatusBadRequest, "Could not look up this email in the identity provider. Please try again.")
		return "", "", false
	}
	if info == nil {
		writeError(w, http.StatusBadRequest, "No matching user was found in the identity provider for this email. Please verify the email address.")
		return "", "", false
	}
	first, last = strings.TrimSpace(info.FirstName), strings.TrimSpace(info.LastName)
	if first == "" || last == "" {
		writeError(w, http.StatusBadRequest, "The identity provider has no full name on file for this email.")
		return "", "", false
	}
	return first, last, true
}

// writeInternalAppInvitee answers a valid validation of an Internal App
// Support project with the person's name, so the form shows it read-only. It
// reports true when it wrote a response, which is also the case for a failed
// lookup. For any other project type it writes nothing and reports false.
func (h *ContactHandler) writeInternalAppInvitee(w http.ResponseWriter, r *http.Request, user *middleware.UserInfo, projectID, email string) bool {
	if !h.isInternalAppProject(r.Context(), user, projectID) {
		return false
	}
	first, last, ok := h.lookupInviteeName(w, r, user, email)
	if !ok {
		return true
	}
	writeJSONValue(w, http.StatusOK, dto.ContactValidationResponse{
		IsContactValid: true,
		Message:        dto.ContactValidationMsgNewContact,
		ContactDetails: &dto.Contact{Email: email, FirstName: &first, LastName: last},
	})
	return true
}

// writeEntityContactValidation answers ValidateProjectContact from
// entity-service's dry-run verdict, in the pre-cutover response contract:
//
//   - valid, with a contact to reuse: 200, contactDetails set, so the webapp
//     prefills the name Salesforce already holds.
//   - valid, new address: 200 with no contactDetails.
//   - CONFLICT: 409 with the portal's fixed message, as before, whichever of
//     the two conflicts it was.
//   - FORBIDDEN / INVALID: 403 / 400 with entity-service's message. Those
//     messages are the onboarding service's own user-facing wording, carried
//     over for exactly this; an empty one falls back to a generic message.
func writeEntityContactValidation(w http.ResponseWriter, r *http.Request, user *middleware.UserInfo, projectID string, v entity.ProjectMembershipValidation) {
	if v.Valid {
		if v.ExistingContact != nil {
			details := dto.MapEntityValidatedInvitee(*v.ExistingContact)
			writeJSONValue(w, http.StatusOK, dto.ContactValidationResponse{
				IsContactValid: true,
				Message:        dto.ContactValidationMsgExistingContact,
				ContactDetails: &details,
			})
			return
		}
		writeJSONValue(w, http.StatusOK, dto.ContactValidationResponse{
			IsContactValid: true,
			Message:        dto.ContactValidationMsgNewContact,
		})
		return
	}

	slog.InfoContext(r.Context(), "project contact validation refused", "userID", user.UserID, "projectID", projectID, "reason", v.Reason)
	msg := strings.TrimSpace(v.Message)
	switch v.Reason {
	case entity.MembershipValidationConflict:
		writeError(w, http.StatusConflict, dto.ContactValidationMsgConflict)
	case entity.MembershipValidationForbidden:
		if msg == "" {
			msg = ErrMsgForbidden
		}
		writeError(w, http.StatusForbidden, msg)
	default:
		// INVALID, and any reason this backend does not know yet: still a
		// refusal, so still a 4xx the webapp shows, never a false "valid".
		if msg == "" {
			msg = "Failed to validate project contact."
		}
		writeError(w, http.StatusBadRequest, msg)
	}
}

// ResendProjectContactInvitation handles
// POST /projects/{id}/contacts/{email}/resend-invitation.
//
// There is no pre-cutover equivalent, so unlike the three writes above this
// has no fallback branch: with CSM_MIGRATION_PORTAL_CONTACTS_ENABLED off it
// answers 404, the same answer entity-service itself would give, rather than
// pretending to have resent something.
//
// entity-service republishes the invitation with a resend marker, which makes
// csm-notification-service bypass its duplicate-invitation guard and send the
// reminder wording. That guard exists to stop an accidental second
// invitation, and a requested resend is by definition not that.
//
// Deprecated: the address travels in the URL path, so it ends up in gateway
// access logs. Kept for clients that have not moved to
// POST /projects/{id}/memberships/{membershipId}/resend-invitation
// (ResendProjectMembershipInvitation).
func (h *ContactHandler) ResendProjectContactInvitation(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}

	if !h.portalContactsEnabled {
		writeError(w, http.StatusNotFound, "Resending invitations is not available.")
		return
	}
	projectID, email := r.PathValue("id"), r.PathValue("email")
	if projectID == "" || !uuidRe.MatchString(projectID) || email == "" {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}
	h.resendProjectContactInvitation(w, r, user, projectID, contactTarget{email: email})
}

// ResendProjectMembershipInvitation handles
// POST /projects/{id}/memberships/{membershipId}/resend-invitation. Same
// behaviour as ResendProjectContactInvitation, addressed by the membership row
// id, including the 404 when the database-backed contacts path is off.
func (h *ContactHandler) ResendProjectMembershipInvitation(w http.ResponseWriter, r *http.Request) {
	user, target, ok := h.membershipRouteTarget(w, r)
	if !ok {
		return
	}
	h.resendProjectContactInvitation(w, r, user, r.PathValue("id"), target)
}

func (h *ContactHandler) resendProjectContactInvitation(w http.ResponseWriter, r *http.Request, user *middleware.UserInfo, projectID string, target contactTarget) {
	if !h.requireProjectAdmin(w, r, user, projectID) {
		return
	}

	wctx, cancel := entityWriteContext(r)
	defer cancel()
	var err error
	if target.membershipID != "" {
		err = h.memberships.ResendProjectMembershipInvitationByID(wctx, projectID, target.membershipID)
	} else {
		err = h.memberships.ResendProjectMembershipInvitation(wctx, projectID, target.email)
	}
	if err != nil {
		slog.ErrorContext(r.Context(), "entity ResendProjectMembershipInvitation failed", "userID", user.UserID, "projectID", projectID, "err", summarizeErr(err))
		writeUpstreamMessage(w, err, "Failed to resend the invitation.")
		return
	}

	writeJSONValue(w, http.StatusOK, map[string]string{"message": "Invitation resent successfully!"})
}

// requireProjectAdmin is the authorization every entity-service write needs
// before it is sent. It writes the error response itself and reports whether
// the caller may go ahead.
//
// entity-service deliberately does not make this decision: it only checks
// that the caller is an allow-listed internal client, so whether this
// particular user may change this particular project's contacts is the
// portal's call. Two conditions, both required:
//
//   - The caller is an admin by either signal: an account admin role
//     (dto.AccountAdminRoles, from GET /users/me), which the migration
//     carries into user_role and the Salesforce ingest keeps derived from
//     there, or the project's own ADMIN role on the caller's membership.
//     On an Internal App Support project the account admin role does not
//     count (it is account-wide, so it would make the holder an admin of a
//     project they do not administer): only the project's own ADMIN does.
//   - The caller has an active membership on this project. user_role has no
//     account or project column, so without this an admin of one customer
//     could manage the contacts of any project whose id they know.
//
// Both are read by project UUID and the caller's own identity, so the answer
// does not depend on how entity-service scopes the portal's other reads.
func (h *ContactHandler) requireProjectAdmin(w http.ResponseWriter, r *http.Request, user *middleware.UserInfo, projectID string) bool {
	me, err := h.memberships.GetMe(r.Context())
	if err != nil {
		slog.ErrorContext(r.Context(), "entity GetMe failed", "userID", user.UserID, "projectID", projectID, "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to retrieve user details.")
		return false
	}
	accountAdmin := hasAccountAdminRole(me.Roles)
	if accountAdmin {
		project, err := h.entity.GetProject(r.Context(), projectID)
		if err != nil {
			slog.ErrorContext(r.Context(), "entity GetProject failed", "userID", user.UserID, "projectID", projectID, "err", summarizeErr(err))
			mapUpstreamError(w, err, "Failed to retrieve project details.")
			return false
		}
		if isInternalAppSupportType(project.SubscriptionType) {
			accountAdmin = false
		}
	}

	contacts, err := h.memberships.ListProjectContacts(r.Context(), projectID)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity ListProjectContacts failed", "userID", user.UserID, "projectID", projectID, "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to retrieve project contacts.")
		return false
	}
	if !isActiveProjectMember(contacts, user.Email) {
		slog.WarnContext(r.Context(), "project contact write refused: caller is not an active member of the project", "userID", user.UserID, "projectID", projectID)
		writeError(w, http.StatusForbidden, ErrMsgForbidden)
		return false
	}
	if !accountAdmin && !hasProjectAdminRole(contacts, user.Email) {
		slog.WarnContext(r.Context(), "project contact write refused: caller holds no admin role", "userID", user.UserID, "projectID", projectID)
		writeError(w, http.StatusForbidden, ErrMsgForbidden)
		return false
	}
	return true
}

// projectContactLister is the one membership read the Internal App Support
// admin check needs.
type projectContactLister interface {
	ListProjectContacts(ctx context.Context, projectID string) ([]entity.ProjectContact, error)
}

// internalAppProjectAdmin reports whether project is an Internal App Support
// project and, if so, whether email holds that project's own Admin role. An
// account-wide customer_admin/partner_admin does not count there: on that
// project type every admin-only action belongs to the project's Admin group.
// For any other project type it returns (false, false, nil) without reading
// the contacts, and the caller keeps its existing role-based decision.
func internalAppProjectAdmin(ctx context.Context, lister projectContactLister, project entity.ProjectDetailsView, email string) (internalApp, projectAdmin bool, err error) {
	if !isInternalAppSupportType(project.SubscriptionType) {
		return false, false, nil
	}
	contacts, err := lister.ListProjectContacts(ctx, project.ID)
	if err != nil {
		return true, false, err
	}
	return true, hasProjectAdminRole(contacts, email), nil
}

// isInternalAppSupportType reports whether the entity-service subscription type
// is Internal App Support (stored lowercase with underscores).
func isInternalAppSupportType(subscriptionType string) bool {
	return strings.EqualFold(strings.TrimSpace(subscriptionType), "internal_app_support")
}

// hasAccountAdminRole reports whether roles include one of dto.AccountAdminRoles.
func hasAccountAdminRole(roles []string) bool { return dto.HasAccountAdminRole(roles) }

// hasProjectAdminRole reports whether email has a membership on the project
// that has not been deactivated and carries the project's ADMIN role. Email
// comparison ignores case, as in isActiveProjectMember.
func hasProjectAdminRole(contacts []entity.ProjectContact, email string) bool {
	email = strings.TrimSpace(email)
	if email == "" {
		return false
	}
	for _, c := range contacts {
		if !strings.EqualFold(strings.TrimSpace(c.Email), email) {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(c.RegistrationState), membershipStateDeactivated) {
			continue
		}
		for _, r := range c.Roles {
			if strings.EqualFold(strings.TrimSpace(r), dto.ProjectRoleAdmin) {
				return true
			}
		}
	}
	return false
}

// isActiveProjectMember reports whether email has a membership on the
// project that has not been deactivated. Email comparison ignores case,
// since Salesforce does not preserve the casing the address was typed in.
func isActiveProjectMember(contacts []entity.ProjectContact, email string) bool {
	email = strings.TrimSpace(email)
	if email == "" {
		return false
	}
	for _, c := range contacts {
		if !strings.EqualFold(strings.TrimSpace(c.Email), email) {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(c.RegistrationState), membershipStateDeactivated) {
			continue
		}
		return true
	}
	return false
}
