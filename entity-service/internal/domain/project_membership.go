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

package domain

// Salesforce Project_Contact__c states, as stored in Salesforce State__c and
// in project_contact.state (project_contact_state_enum).
const (
	MembershipStateInvited     = "INVITED"
	MembershipStateRegistered  = "REGISTERED"
	MembershipStateReInvited   = "RE-INVITED"
	MembershipStateDeactivated = "DEACTIVATED"
)

// Salesforce Contact_Type__c values on Project_Contact__c.
const (
	MembershipTypeOwnContact     = "OWN CONTACT"
	MembershipTypePartnerContact = "PARTNER CONTACT"
)

// SalesforceMembershipUpsert is one Salesforce Project_Contact__c, mapped and
// resolved by the ingest service, ready to be written by
// repository.ProjectMembershipRepository.Upsert. The repository resolves the
// existing rows by natural keys (project key / sf_id, account sf_id, contact
// email) and stamps every Salesforce id it touches, so a replay of the same
// membership is idempotent. GlobalRoles / ProjectGroups / ManagedAdminRoles
// are already mapped from the Salesforce roles by the service (see
// mapGlobalRoles / mapProjectGroups) — the repository only resolves names to
// rows.
type SalesforceMembershipUpsert struct {
	MembershipSfID string
	State          string
	Type           string
	// Email is the invited address stored on project_contact.email.
	Email string

	// Actor is created_by/updated_by for every row this write touches.
	// Empty defaults to SalesforceSyncActor, which is what the ingest wants;
	// the portal writes set PortalMembershipWriteActor.
	Actor string

	// ProjectID short-circuits the repository's project resolution when the
	// caller already holds the CSM project id (the portal writes address a
	// project by its UUID, not by its Salesforce key). Empty falls back to
	// the ingest's own natural-key resolution, ProjectKey then ProjectSfID.
	ProjectID string

	ContactSfID         string
	ContactEmail        string
	ContactName         string
	ContactFirstName    string
	ContactLastName     string
	ContactAccountSfID  string
	IsCsAdmin           bool
	IsCsIntegrationUser bool

	ProjectSfID string
	ProjectKey  string

	// KeepStaleProjectGroups skips the removal of the membership's project
	// groups that ProjectGroups does not list, so the write only adds rows.
	// Only the admin resync sets it (it never deletes anything).
	KeepStaleProjectGroups bool

	// IsPrimaryContact is the contact's Salesforce primary_contact__c,
	// written to account_contact.is_primary_contact on insert and update.
	// nil (the portal writes, or a Sales Entity response without the key)
	// inserts FALSE and leaves an existing row's value alone.
	IsPrimaryContact *bool

	// GlobalRoles are the role.name values the user must hold after the upsert
	// (e.g. external, customer). Roles not listed here and not in
	// ManagedGlobalRoles or ManagedAdminRoles are left untouched.
	GlobalRoles []string
	// ManagedGlobalRoles is the {customer, partner} pair when the contact's
	// account classification is known: every role in it that GlobalRoles
	// does not list is revoked, so a reclassified account flips the role
	// instead of accumulating both. Empty revokes nothing.
	ManagedGlobalRoles []string
	// ManagedAdminRoles are the role.name values the ingest owns exclusively
	// (customer_admin, partner_admin). Exactly one of them is granted when
	// the user turns out to be an admin, and every one of them that is not
	// AdminRoleName is revoked. Every other role the user holds is left
	// alone.
	ManagedAdminRoles []string
	// AdminRoleName is which of ManagedAdminRoles this contact would hold if
	// they are an admin: partner_admin when the contact's account is
	// classified Partner, customer_admin otherwise, and empty for an
	// integration user (which gets no global roles at all).
	//
	// WHETHER they hold it is NOT decided from the membership being written.
	// Admin is a project role now, and the account-level role is derived: the
	// repository re-reads every membership this user has, after this one has
	// been written, and grants the role when ANY of them carries the project
	// ADMIN role (or the contact's own Salesforce isCsAdmin flag is set).
	// Deciding it from the one membership in hand is what used to strip a
	// user's admin everywhere the moment a single non-admin membership was
	// processed.
	AdminRoleName string
	// ProjectGroups are the project_group."group" names the membership must be
	// in after the upsert; every other group membership of this project
	// contact is removed.
	ProjectGroups []string

	// DeferredSalesforceWrite, when set, makes the repository record a
	// salesforce_write_request row in the transaction that writes these
	// rows: the Salesforce half did not run (sales-entity-service was
	// unavailable), the sf_id columns stay NULL, and the request row is what
	// the asynchronous consumer later carries out. Portal writes only.
	DeferredSalesforceWrite *DeferredSalesforceWrite
	// CompletesSalesforceWriteRequestID, when set, is the
	// salesforce_write_request row this upsert fulfils: it is marked
	// SUCCEEDED in the same transaction that stamps the Salesforce ids, so
	// the request and the rows can never disagree about whether the write
	// happened. Set only by the deferred-write consumer.
	CompletesSalesforceWriteRequestID string
	// AdoptProjectContactID, when set, is the project_contact row a deferred
	// write committed with NULL ids, which this upsert must stamp rather
	// than match afresh. The deferred row sits under the project's account;
	// Salesforce may place the contact on another account (a partner's), in
	// which case the ordinary (account, user) and (project, account_contact)
	// lookups would miss the row and insert a second membership. With this
	// set, the row's account_contact is moved to the resolved account and
	// the row itself is updated in place. Set only by the deferred-write
	// completion.
	AdoptProjectContactID string // CancelsSalesforceWriteRequestID, when set, is the salesforce_write_request
	// row a local-only deactivation closes as CANCELLED in the same
	// transaction: the row was FAILED or never published, so there is no
	// Salesforce half to undo and nothing may pick the request up later.
	CancelsSalesforceWriteRequestID string
	// TargetProjectContactID, when set, is the project_contact row of the
	// project a write keyed by row id names. The upsert then writes that row
	// rather than matching one afresh from the Salesforce ids (which can name
	// another row when two rows share a membership id), and the deactivation
	// fallback touches only it. Empty for every other caller.
	TargetProjectContactID string
}

// SalesforceMembershipUpsertResult reports what the upsert resolved or created.
type SalesforceMembershipUpsertResult struct {
	ProjectID             string
	AccountID             string
	UserID                string
	AccountContactID      string
	ProjectContactID      string
	CreatedUser           bool
	CreatedAccountContact bool
	CreatedProjectContact bool
	// PreviousState is the project_contact.state the row carried BEFORE this
	// upsert overwrote it, empty when the row was created here. It is the
	// echo-suppression signal the Salesforce ingest gates on: a portal write
	// has already stored the new state by the time its own echo arrives, so
	// PreviousState then equals the incoming state and the ingest stays
	// silent, while a state Salesforce itself moved (DEACTIVATED to
	// RE-INVITED, say) differs and is published.
	PreviousState string
	// IsAccountAdmin is the derived account-level admin decision the upsert
	// just applied: true when at least one of this user's live memberships
	// carries the project ADMIN role (or the contact's Salesforce isCsAdmin
	// flag is set), which is exactly when AdminRoleName is held.
	IsAccountAdmin bool
	// EmailChanged is true when this write replaced an existing user's email
	// with a different address; PreviousEmail is the address it replaced. The
	// caller uses them to drop the cached profile under both addresses once the
	// transaction has committed. Never logged: they are personal data.
	EmailChanged  bool
	PreviousEmail string
	// InviteMembership is the membership an address change is announced through
	// (see SalesforceContactUpsertResult.InviteMembership).
	InviteMembership *ProjectMembershipRow
	// SalesforceWriteRequestID is the id of the salesforce_write_request row
	// written for DeferredSalesforceWrite, "" when the write was not deferred.
	SalesforceWriteRequestID string
}

// SalesforceContactUpsert is the Contact writer's input: one Salesforce
// Contact, resolved to its CSM account, written to "user", account_contact
// and the contact-derived part of user_role in one transaction. It exists so
// a contact with no project membership (a commercial or billing contact) is
// still represented in CSM, and so a contact edit is applied once rather
// than once per membership.
type SalesforceContactUpsert struct {
	ContactSfID string
	// Email is the contact's address, lower-cased; it resolves the user when
	// no row carries ContactSfID yet.
	Email     string
	Name      string
	FirstName string
	LastName  string
	// AccountID is the CSM id of the contact's account (EnsureAccount has
	// already resolved or created it); AccountSfID is its Salesforce Id.
	AccountID   string
	AccountSfID string
	// IsPrimaryContact is written to account_contact.is_primary_contact; nil
	// keeps the stored value (FALSE on insert).
	IsPrimaryContact    *bool
	IsCsAdmin           bool
	IsCsIntegrationUser bool

	// The role fields mean what they mean on SalesforceMembershipUpsert.
	GlobalRoles        []string
	ManagedGlobalRoles []string
	ManagedAdminRoles  []string
	AdminRoleName      string
}

// SalesforceContactUpsertResult reports what the Contact writer resolved or
// changed.
type SalesforceContactUpsertResult struct {
	UserID                string
	AccountContactID      string
	CreatedUser           bool
	CreatedAccountContact bool
	// DeactivatedAccountContacts counts the account_contact rows on other
	// accounts that this write deactivated because the contact moved away
	// from them.
	DeactivatedAccountContacts int64
	// IsAccountAdmin is the derived admin decision, as on
	// SalesforceMembershipUpsertResult.
	IsAccountAdmin bool
	// EmailChanged and PreviousEmail, as on SalesforceMembershipUpsertResult.
	EmailChanged  bool
	PreviousEmail string
	// InviteMembership is the changed contact's most recently changed live
	// membership that has a Salesforce id, read inside the transaction that
	// applied the address change (so a failed read rolls the change back and the
	// event is retried with the change still pending). nil when the address did
	// not change, the user is an integration user, or the contact has no such
	// membership.
	InviteMembership *ProjectMembershipRow
}

// AffectedUser names a user a write changed, so the caller can drop that
// user's cached profile once the write has committed. Either field may be
// empty when the write could not resolve it.
type AffectedUser struct {
	ID    string
	Email string
}

// MembershipWriteTarget is the project (and its account) a portal membership
// write lands on, read inside the write's own transaction before the
// Salesforce half runs. The Salesforce ids are what the Salesforce calls need;
// the UUIDs are what the rows need.
type MembershipWriteTarget struct {
	ProjectID   string
	ProjectKey  string
	ProjectName string
	ProjectSfID string
	AccountID   string
	AccountSfID string
	// AccountIsInternal is account.is_internal: no Salesforce record, so nothing goes to Salesforce.
	AccountIsInternal bool
}

// InternalInvite is an invitation to a project that has no Salesforce record.
type InternalInvite struct {
	ProjectID, Email, FirstName, LastName string
	// Groups are the project groups the roles map to.
	Groups []string
	Actor  string
}

// InternalMember is the result of inviting someone to a project that has no
// Salesforce record.
type InternalMember struct {
	ProjectID        string
	ProjectContactID string
	UserID           string
	// Email is the address stored on the contact row, filled by the change
	// operations (SetInternalMemberGroups*, DeactivateInternalMember*).
	Email       string
	State       string
	ProjectName string
	ProjectKey  string
	// FirstName and LastName are the user's stored name (empty if none), which
	// may differ from the name typed on the invitation.
	FirstName string
	LastName  string
}

// RegisteredInternalMembership is an invitation to a project with no
// Salesforce record that has just been accepted.
type RegisteredInternalMembership struct {
	ProjectContactID string
	ProjectName      string
	ProjectKey       string
	GivenName        string
	FamilyName       string
}

// InternalMembershipKey is the id the onboarding events and steps use for a
// membership that has no Salesforce id.
func InternalMembershipKey(projectContactID string) string {
	return InternalSfIDPrefix + projectContactID
}

// ProjectMembership is one customer's membership of one project, as returned
// by the portal write endpoints. It is deliberately a different shape from
// ProjectContact (the read model the contacts search returns): this one is
// about the write that just happened, and carries the Salesforce ids the
// caller needs to correlate the onboarding ledger.
type ProjectMembership struct {
	ProjectID        string `json:"projectId"`
	ProjectContactID string `json:"projectContactId"`
	MembershipSfID   string `json:"membershipSfId"`
	ContactSfID      string `json:"contactSfId"`
	// UserID is the "user" row the membership resolved to. Always set: the
	// write creates the user row when no match exists.
	UserID string `json:"userId"`
	Email  string `json:"email"`
	// State is a project_contact_state_enum value (INVITED / REGISTERED /
	// RE-INVITED / DEACTIVATED).
	State string `json:"state"`
	// Roles are the raw Salesforce Role__c labels the membership now carries
	// ("Portal user", "Admin", ...), exactly as they were written to
	// Salesforce — not the derived project_role/project_group values.
	Roles []string `json:"roles"`
	// SalesforceSync is "" when the membership is in Salesforce, PENDING
	// while its Salesforce write is still owed (sales-entity-service was
	// unavailable at invitation time and the write was deferred), FAILED
	// when that deferred write gave up. MembershipSfID and ContactSfID are
	// empty while it is PENDING or FAILED.
	SalesforceSync string `json:"salesforceSync,omitempty"`
}

// CreateProjectMembershipRequest is the body of POST /projects/{id}/contacts:
// invite someone to a project. FirstName/LastName are used only when the
// Salesforce contact has to be created; an existing contact keeps its own
// name. Roles are raw Salesforce Role__c labels.
type CreateProjectMembershipRequest struct {
	Email     string   `json:"email"`
	FirstName string   `json:"firstName"`
	LastName  string   `json:"lastName"`
	Roles     []string `json:"roles"`
	// IsCsIntegrationUser marks a machine account: it gets its database row
	// and its Salesforce records like anyone else, but no Asgardeo identity
	// and no invitation e-mail, because nobody ever signs in as it. Only
	// honoured when the Salesforce contact is created by this request; an
	// existing contact keeps whatever Salesforce already says, which is the
	// authority on what kind of contact it is.
	IsCsIntegrationUser bool `json:"isCsIntegrationUser,omitempty"`
	// InviterEmail is the address of the person sending the invitation, set
	// by the Customer Portal backend from the signed-in user's verified token
	// (never from its own request body). When present, the invitation is
	// checked the way the project-contact onboarding service checked it:
	// the inviter's account must own or partner the project, and the allowed
	// email domains start from that account. The CSM Portal leaves it empty.
	// Trusted only because every caller of this route is an allow-listed
	// internal client.
	InviterEmail string `json:"inviterEmail,omitempty"`
}

// ValidateProjectMembershipRequest is the body of
// POST /projects/{id}/contacts/validate: the invitation to check, without
// making it. InviterEmail means exactly what it means on
// CreateProjectMembershipRequest.
type ValidateProjectMembershipRequest struct {
	Email        string `json:"email"`
	InviterEmail string `json:"inviterEmail,omitempty"`
}

// Reasons a ProjectMembershipValidation gives for refusing an invitation.
// Each names the status the invitation itself would have been refused with,
// so a caller can keep answering its own users the way it did before.
const (
	// MembershipValidationConflict: the address is already an active contact
	// on the project, or Salesforce holds more than one contact for it (409).
	MembershipValidationConflict = "CONFLICT"
	// MembershipValidationForbidden: the invitation is not allowed, e.g. a
	// public email domain, a domain outside the allowed list, or an inviter
	// whose account neither owns nor partners the project (403).
	MembershipValidationForbidden = "FORBIDDEN"
	// MembershipValidationInvalid: the invitation cannot be made as it
	// stands, e.g. the account has no domain list defined (400).
	MembershipValidationInvalid = "INVALID"
)

// ProjectMembershipValidation is the answer of
// POST /projects/{id}/contacts/validate. A refused invitation is an ordinary
// answer here (Valid false, with Reason and Message), not an error status:
// the error statuses are kept for the call itself failing, so a caller can
// tell "this person may not be invited" apart from "the check could not run".
type ProjectMembershipValidation struct {
	Valid bool `json:"valid"`
	// Reason is one of the MembershipValidation* constants. Empty when Valid.
	Reason string `json:"reason,omitempty"`
	// Message says why, in words safe to show the person who is inviting:
	// the wording the project-contact onboarding service used.
	Message string `json:"message,omitempty"`
	// ExistingMembershipState is the state of the membership this project
	// already holds for the address, when there is one. On a valid answer it
	// can only be DEACTIVATED, meaning the invitation would bring it back.
	ExistingMembershipState string `json:"existingMembershipState,omitempty"`
	// ExistingContact is the Salesforce contact the invitation would adopt,
	// when one already exists. Set only on a valid answer.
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

// UpdateProjectMembershipRolesRequest is the body of
// PATCH /projects/{id}/contacts/{email}: replace the membership's Salesforce
// roles. An empty list is allowed and means "no roles" — it removes every
// project group, it does not leave the current set alone.
type UpdateProjectMembershipRolesRequest struct {
	Roles []string `json:"roles"`
}

// RemoveProjectMembershipRequest is the body of
// POST /projects/{id}/internal-contacts/remove: the address is in the body, not
// the URL, so it stays out of access logs.
type RemoveProjectMembershipRequest struct {
	Email string `json:"email"`
}

// UpdateInternalMembershipRolesRequest is the body of
// POST /projects/{id}/internal-contacts/roles: replace the roles of an existing
// contact of an internal project. The address is in the body, not the URL.
type UpdateInternalMembershipRolesRequest struct {
	Email string   `json:"email"`
	Roles []string `json:"roles"`
}

// ProjectMembershipRow is an existing membership as read back by the write
// path, keyed by (project, email). Roles are the raw Salesforce labels
// reconstructed from the membership's project groups, so a role change can be
// expressed as a replacement of the whole picklist.
type ProjectMembershipRow struct {
	ProjectContactID string
	MembershipSfID   string
	ContactSfID      string
	UserID           string
	Email            string
	State            string
	ProjectGroups    []string
	// The rest is what re-publishing an invitation needs without a second
	// query or a Salesforce round trip: csm-notification-service addresses
	// the person and names the project from the event payload alone.
	FirstName   string
	LastName    string
	ProjectKey  string
	ProjectName string
	// Type is the Salesforce Contact_Type__c equivalent, derived rather than
	// stored: project_contact carries no type column, so a contact whose
	// account_contact hangs off a different account than the project's is a
	// PARTNER CONTACT and anything else an OWN CONTACT.
	Type              string
	IsIntegrationUser bool
}
