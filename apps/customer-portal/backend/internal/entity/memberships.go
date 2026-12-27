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

package entity

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
)

// The four membership write endpoints entity-service owns. Each one updates
// Postgres and Salesforce together or neither: the Postgres transaction stays
// open across the Salesforce call and commits last, so a Salesforce failure
// rolls the database back and surfaces here as an error. That is why the
// portal no longer writes Salesforce itself through a second service.
//
// NOTE: entity-service registers these routes only when it is deployed with
// CSM_MIGRATION_PORTAL_WRITES_ENABLED=true, a database
// and a complete SALES_ENTITY_* connection. Any other deployment 404s, which
// is deliberate: a portal built against them fails loudly rather than writing
// one system and not the other. The caller keeps the pre-cutover path behind
// its own flag for exactly that reason.

// CreateProjectMembershipRequest is the body of POST /projects/{id}/contacts.
// Roles are the raw Salesforce Role__c labels ("Portal user", "Admin", ...),
// not the portal's own booleans — see dto.RolesFromOnboardRequest for the
// mapping and why it lives there.
type CreateProjectMembershipRequest struct {
	Email     string   `json:"email"`
	FirstName string   `json:"firstName"`
	LastName  string   `json:"lastName"`
	Roles     []string `json:"roles"`
	// IsCsIntegrationUser marks a machine account: it gets its database row
	// and its Salesforce records like anyone else, but no Asgardeo identity
	// and no invitation e-mail, because nobody ever signs in as it.
	IsCsIntegrationUser bool `json:"isCsIntegrationUser,omitempty"`
	// InviterEmail is the signed-in user's address, from their verified
	// token. It makes entity-service apply the onboarding checks on who may
	// invite, and start the allowed email domains from the inviter's own
	// account, exactly as the pre-cutover onboarding service did.
	InviterEmail string `json:"inviterEmail,omitempty"`
}

// UpdateProjectMembershipRolesRequest is the body of
// PATCH /projects/{id}/contacts/{email}. The role set is replaced wholesale,
// never merged, so the caller sends the complete picklist it wants.
type UpdateProjectMembershipRolesRequest struct {
	Roles []string `json:"roles"`
}

// ProjectMembership is what the invite and role-update endpoints return.
type ProjectMembership struct {
	ProjectID        string `json:"projectId"`
	ProjectContactID string `json:"projectContactId"`
	MembershipSfID   string `json:"membershipSfId"`
	ContactSfID      string `json:"contactSfId"`
	UserID           string `json:"userId"`
	Email            string `json:"email"`
	// State is INVITED / REGISTERED / RE-INVITED / DEACTIVATED.
	State string `json:"state"`
	// Roles are the raw Salesforce labels the membership now carries, exactly
	// as they were written to Salesforce.
	Roles []string `json:"roles"`
}

// membershipPath builds /projects/{id}/contacts/{email}. The address is
// path-escaped because it is a path segment, not a query value: an unescaped
// "+" in shayan+test@wso2.com would otherwise be ambiguous, and entity-service
// relies on net/http's own decoding of the segment.
func membershipPath(projectID, email string) string {
	return fmt.Sprintf("/projects/%s/contacts/%s", url.PathEscape(projectID), url.PathEscape(email))
}

// CreateProjectMembership calls POST /projects/{id}/contacts, inviting email
// to the project. projectID is this platform's project UUID, not the
// project's Salesforce Id.
func (c *Client) CreateProjectMembership(ctx context.Context, projectID string, req CreateProjectMembershipRequest) (ProjectMembership, error) {
	var out ProjectMembership
	err := c.postJSON(ctx, fmt.Sprintf("/projects/%s/contacts", url.PathEscape(projectID)), req, &out)
	return out, err
}

// UpdateProjectMembershipRoles calls PATCH /projects/{id}/contacts/{email},
// replacing the membership's whole role set.
func (c *Client) UpdateProjectMembershipRoles(ctx context.Context, projectID, email string, req UpdateProjectMembershipRolesRequest) (ProjectMembership, error) {
	var out ProjectMembership
	err := c.patchJSON(ctx, membershipPath(projectID, email), req, &out)
	return out, err
}

// DeactivateProjectMembership calls DELETE /projects/{id}/contacts/{email}.
// The membership is deactivated, never deleted, so the history of who had
// access survives. Returns 204 with no body.
func (c *Client) DeactivateProjectMembership(ctx context.Context, projectID, email string) error {
	_, err := c.do(ctx, http.MethodDelete, membershipPath(projectID, email), nil)
	return err
}

// ResendProjectMembershipInvitation calls
// POST /projects/{id}/contacts/{email}/resend-invitation. entity-service
// republishes the same invitation event with a resend marker, which makes
// csm-notification-service bypass its duplicate-invitation guard and send a
// short reminder instead of the first-time wording. Returns 204 with no body.
func (c *Client) ResendProjectMembershipInvitation(ctx context.Context, projectID, email string) error {
	_, err := c.do(ctx, http.MethodPost, membershipPath(projectID, email)+"/resend-invitation", nil)
	return err
}

// membershipIDPath builds /projects/{id}/memberships/{projectContactId}. The
// id is the membership row's UUID, so no address ever reaches the URL.
func membershipIDPath(projectID, projectContactID string) string {
	return fmt.Sprintf("/projects/%s/memberships/%s", url.PathEscape(projectID), url.PathEscape(projectContactID))
}

// UpdateProjectMembershipRolesByID calls
// PATCH /projects/{id}/memberships/{projectContactId}, replacing the whole
// role set of exactly that membership row. An id that belongs to another
// project, or to no row, is a 404; a malformed one is a 400.
func (c *Client) UpdateProjectMembershipRolesByID(ctx context.Context, projectID, projectContactID string, req UpdateProjectMembershipRolesRequest) (ProjectMembership, error) {
	var out ProjectMembership
	err := c.patchJSON(ctx, membershipIDPath(projectID, projectContactID), req, &out)
	return out, err
}

// DeactivateProjectMembershipByID calls
// DELETE /projects/{id}/memberships/{projectContactId}. Returns 204.
func (c *Client) DeactivateProjectMembershipByID(ctx context.Context, projectID, projectContactID string) error {
	_, err := c.do(ctx, http.MethodDelete, membershipIDPath(projectID, projectContactID), nil)
	return err
}

// ResendProjectMembershipInvitationByID calls
// POST /projects/{id}/memberships/{projectContactId}/resend-invitation.
// Returns 204.
func (c *Client) ResendProjectMembershipInvitationByID(ctx context.Context, projectID, projectContactID string) error {
	_, err := c.do(ctx, http.MethodPost, membershipIDPath(projectID, projectContactID)+"/resend-invitation", nil)
	return err
}

// ValidateProjectMembershipRequest is the body of
// POST /projects/{id}/contacts/validate, the invitation's dry run.
type ValidateProjectMembershipRequest struct {
	Email string `json:"email"`
	// InviterEmail is the signed-in user's address, exactly as on
	// CreateProjectMembershipRequest: it turns on the checks about who may
	// invite and starts the allowed domains from the inviter's account.
	InviterEmail string `json:"inviterEmail,omitempty"`
}

// The reasons entity-service gives for refusing an invitation in a dry run.
// Each names the status the invitation itself would have been refused with.
const (
	// MembershipValidationConflict: already an active contact on the
	// project, or more than one Salesforce contact for the address (409).
	MembershipValidationConflict = "CONFLICT"
	// MembershipValidationForbidden: e.g. a public or unlisted email domain,
	// or an inviter whose account neither owns nor partners the project (403).
	MembershipValidationForbidden = "FORBIDDEN"
	// MembershipValidationInvalid: e.g. no domain list defined for the
	// account (400).
	MembershipValidationInvalid = "INVALID"
)

// ProjectMembershipValidation is what POST /projects/{id}/contacts/validate
// returns. A refused invitation is a 200 with Valid false, a Reason and a
// Message written to be shown to the person inviting; an error status means
// the check itself could not be made.
type ProjectMembershipValidation struct {
	Valid   bool   `json:"valid"`
	Reason  string `json:"reason,omitempty"`
	Message string `json:"message,omitempty"`
	// ExistingMembershipState is set when the project already has a
	// membership for the address; on a valid answer only DEACTIVATED.
	ExistingMembershipState string `json:"existingMembershipState,omitempty"`
	// ExistingContact is the Salesforce contact the invitation would adopt.
	// Only on a valid answer.
	ExistingContact *ValidatedInvitee `json:"existingContact,omitempty"`
}

// ValidatedInvitee is the existing Salesforce contact an invitation would
// adopt rather than create.
type ValidatedInvitee struct {
	ContactSfID           string  `json:"contactSfId"`
	Email                 string  `json:"email"`
	FirstName             string  `json:"firstName,omitempty"`
	LastName              string  `json:"lastName,omitempty"`
	IsCsAdmin             bool    `json:"isCsAdmin"`
	IsCsIntegrationUser   bool    `json:"isCsIntegrationUser"`
	AccountSfID           *string `json:"accountSfId,omitempty"`
	AccountClassification *string `json:"accountClassification,omitempty"`
	IsPartnerAccount      *bool   `json:"isPartnerAccount,omitempty"`
}

// ValidateProjectMembership calls POST /projects/{id}/contacts/validate:
// entity-service runs the same checks as the invitation and writes nothing.
// Registered and gated exactly like CreateProjectMembership.
func (c *Client) ValidateProjectMembership(ctx context.Context, projectID string, req ValidateProjectMembershipRequest) (ProjectMembershipValidation, error) {
	var out ProjectMembershipValidation
	err := c.postJSON(ctx, fmt.Sprintf("/projects/%s/contacts/validate", url.PathEscape(projectID)), req, &out)
	return out, err
}

// projectContactsPageLimit is entity-service's own maximum page size for
// POST /projects/{id}/contacts/search; a larger limit is rejected with 400.
const projectContactsPageLimit = 50

// maxProjectContactPages stops ListProjectContacts from paging forever if
// entity-service ever reports a total it never reaches. 40 pages of 50 is far
// beyond any real project's contact list.
const maxProjectContactPages = 40

// ProjectContact is one row of POST /projects/{id}/contacts/search, read from
// the CSM database rather than Salesforce.
type ProjectContact struct {
	// ProjectContactID is the membership row's own id (project_contact.id),
	// present on every row, including one with no linked user. It is what the
	// id-keyed write routes address.
	ProjectContactID string `json:"projectContactId,omitempty"`
	// ID is the contact's user id. Nil when the row has no user linked.
	ID *string `json:"id,omitempty"`
	// Name is the user's full name, nil when no user is linked.
	Name  *string `json:"name"`
	Email string  `json:"email"`
	// RegistrationState is INVITED / REGISTERED / RE-INVITED / DEACTIVATED.
	RegistrationState string `json:"registrationState"`
	// Roles are the project roles the membership's groups grant:
	// PORTAL_USER, SECURITY_CONTACT, LEAD_USER, ADMIN, BUSINESS_CONTACT.
	Roles []string `json:"roles"`
	// AccountRoles are the contact's account-level roles, restricted by
	// entity-service to external, customer, partner, customer_admin and
	// partner_admin.
	AccountRoles []string `json:"accountRoles,omitempty"`

	IsCsIntegrationUser bool `json:"isCsIntegrationUser"`
}

type searchProjectContactsRequest struct {
	Pagination struct {
		Limit  int `json:"limit"`
		Offset int `json:"offset"`
	} `json:"pagination"`
}

type searchProjectContactsResponse struct {
	Contacts []ProjectContact `json:"contacts"`
	Total    int              `json:"total"`
}

// ListProjectContacts returns every contact of the project from
// POST /projects/{id}/contacts/search, paging through entity-service's
// 50-row limit. projectID is the project UUID.
func (c *Client) ListProjectContacts(ctx context.Context, projectID string) ([]ProjectContact, error) {
	path := fmt.Sprintf("/projects/%s/contacts/search", url.PathEscape(projectID))
	var all []ProjectContact
	for page := 0; page < maxProjectContactPages; page++ {
		var req searchProjectContactsRequest
		req.Pagination.Limit = projectContactsPageLimit
		req.Pagination.Offset = page * projectContactsPageLimit
		var out searchProjectContactsResponse
		if err := c.postJSON(ctx, path, req, &out); err != nil {
			return nil, err
		}
		all = append(all, out.Contacts...)
		if len(out.Contacts) < projectContactsPageLimit || len(all) >= out.Total {
			return all, nil
		}
	}
	return nil, fmt.Errorf("entity: project %s contact list exceeds %d pages", projectID, maxProjectContactPages)
}

// The actions of entity-service's POST /projects/{id}/memberships/bulk.
const (
	BulkMembershipUpdateRoles      = "update_roles"
	BulkMembershipDeactivate       = "deactivate"
	BulkMembershipResendInvitation = "resend_invitation"
)

// BulkProjectMembershipsRequest is the body of
// POST /projects/{id}/memberships/bulk: one action over memberships named by
// their row ids. Roles is the raw Salesforce label set, for update_roles only.
type BulkProjectMembershipsRequest struct {
	Action            string   `json:"action"`
	ProjectContactIDs []string `json:"projectContactIds"`
	Roles             []string `json:"roles,omitempty"`
}

// BulkProjectMembershipItem is one membership's outcome: Status is "ok",
// "failed" (Code and Message say why) or "skipped" (never started).
type BulkProjectMembershipItem struct {
	ProjectContactID string `json:"projectContactId"`
	Status           string `json:"status"`
	Code             int    `json:"code,omitempty"`
	Message          string `json:"message,omitempty"`
}

// BulkProjectMembershipsResponse lists every requested membership once.
type BulkProjectMembershipsResponse struct {
	Results []BulkProjectMembershipItem `json:"results"`
}

// BulkProjectMemberships calls POST /projects/{id}/memberships/bulk. Each
// membership is its own all-or-nothing write upstream; the batch is not.
func (c *Client) BulkProjectMemberships(ctx context.Context, projectID string, req BulkProjectMembershipsRequest) (BulkProjectMembershipsResponse, error) {
	var out BulkProjectMembershipsResponse
	err := c.postJSON(ctx, fmt.Sprintf("/projects/%s/memberships/bulk", url.PathEscape(projectID)), req, &out)
	return out, err
}
