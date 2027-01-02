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

import "time"

// UserType classifies a user's role within the system.
type UserType string

const (
	// UserTypeInternal identifies WSO2 or partner staff users.
	UserTypeInternal UserType = "internal"
	// UserTypeCustomer identifies end-customer users.
	UserTypeCustomer UserType = "customer"
	// UserTypeSystem identifies automated system actors.
	UserTypeSystem UserType = "system"
	// UserTypeExternal identifies a customer or partner contact. Older data used
	// "external" where Postgres emits "customer", so callers that branch on
	// staff-vs-not must treat both as non-staff.
	UserTypeExternal UserType = "external"
)

// User represents a single user entity as stored in the database.
// Phone and Timezone are optional and omitted from JSON when absent.
type User struct {
	ID        string   `json:"id"`
	UserName  string   `json:"userName"`
	FirstName string   `json:"firstName"`
	LastName  string   `json:"lastName"`
	Email     string   `json:"email"`
	Phone     *string  `json:"phone"`
	Timezone  *string  `json:"timezone"`
	UserType  UserType `json:"userType"`
	// Roles are the names of the roles assigned through user_role, sorted, and
	// always non-nil ([] when none) in a user search result. Only user search
	// fills it in; other lookups leave it nil.
	Roles     []string  `json:"roles"`
	CreatedOn time.Time `json:"createdOn"`
	UpdatedOn time.Time `json:"updatedOn"`
}

// UserRole is a role that can be assigned to a user in the backing data
// source. It is deliberately an open string type with no enumerated
// constants: this service does not validate role values. The assignable-role
// allow-list is configuration, and it lives in the caller (the portal
// backend's directory package), which is what rejects an unknown role. An
// enum here would read as validation that no longer happens.
type UserRole string

// UserSortField enumerates the columns by which user search results may be ordered.
type UserSortField string

const (
	UserSortFieldName      UserSortField = "name"
	UserSortFieldCreatedOn UserSortField = "createdOn"
	UserSortFieldUpdatedOn UserSortField = "updatedOn"
)

// UserSortOrder is the direction of a user search sort.
type UserSortOrder string

const (
	UserSortOrderAsc  UserSortOrder = "asc"
	UserSortOrderDesc UserSortOrder = "desc"
)

// SearchUsersFilters holds the optional filter criteria for a user search.
type SearchUsersFilters struct {
	SearchQuery string `json:"searchQuery"`
	// SearchQueryEmails are emails the free-text SearchQuery also matches, exactly
	// and case-insensitively (ORed with the username/email/id match). A caller that
	// can map the query to a user this database cannot -- an Asgardeo ID -- sends
	// that user's email here. Ignored when SearchQuery is empty.
	SearchQueryEmails []string   `json:"searchQueryEmails"`
	RoleIDs           []UserRole `json:"roleIds"`
	UserNames         []string   `json:"userNames"`
	Emails            []string   `json:"emails"`
	// UserIDs restricts the search to specific users. It intersects with the other
	// filters. There is no implicit active-only default; users are only filtered
	// by activeness when Active is explicitly set.
	UserIDs []string `json:"userIds"`
	// GroupIDs restricts the search to members of these groups -- on
	// ServiceNow, resolved to a user-ID set before the upstream call, since
	// that data source cannot join users against group membership in one
	// query; on Postgres, a plain EXISTS against group_member (migration
	// 0140), matched directly in the same query. These are "group" ids, not
	// `team` ids -- see TeamIDs for those.
	GroupIDs []string `json:"groupIds"`
	// TeamIDs restricts the search to members of these `team` rows (a plain
	// EXISTS against team_member.team_id). Postgres data source only.
	TeamIDs []string `json:"teamIds"`
	// GroupNames restricts the search to members of the groups with these exact display
	// names, resolved the same way GroupIDs is on each data source. It exists alongside
	// GroupIDs because the caller's team registry is keyed by group name: group ids
	// differ between environments while the names do not, and not every configured team
	// carries an id at all.
	GroupNames []string `json:"groupNames"`
	// UserTypes restricts the search to users of these types. Postgres data
	// source only: the ServiceNow user search refuses it.
	UserTypes []UserType `json:"userTypes"`
	Active    *bool      `json:"active"`
}

// UserSortBy specifies the sort field and direction for a user search.
type UserSortBy struct {
	Field UserSortField `json:"field"`
	Order UserSortOrder `json:"order"`
}

// CreateUserRequest is the input for creating a new "user" row on the
// Postgres data source. userType is never accepted here -- it is derived by
// a database trigger from is_system_user and role membership (migration
// 000007), never set directly by a caller. roles is optional; each name is
// resolved against the role table (migration 0008) and rejected with a
// ServiceUnavailableError if any is not seeded there -- the same posture
// syncGlobalRoles uses for the Salesforce membership ingest.
type CreateUserRequest struct {
	FirstName string     `json:"firstName"`
	LastName  string     `json:"lastName"`
	Email     string     `json:"email"`
	Roles     []UserRole `json:"roles"`
	// SystemProvisioned, when true, attributes this create to the fixed
	// SystemActor instead of the caller's own forwarded x-user-id-token
	// email. Honored only when the caller is verified, through
	// AccessService.ResolveScope, as apps/csm-portal/backend forwarding a
	// real WSO2-domain user token (see UserService.CreateUser) -- this is
	// what ensureUserProvisioned (that backend's own on-demand "user" row
	// provisioning for a first-time worknote/escalation author) sets, so the
	// row it creates is not self-attributed to the very person it is
	// provisioning. Ignored, with the usual token-derived actor used
	// instead, for any other caller -- it is never a caller-supplied actor
	// override.
	SystemProvisioned bool `json:"systemProvisioned,omitempty"`
}

// SearchUsersRequest is the input for a user search operation.
type SearchUsersRequest struct {
	Pagination Pagination         `json:"pagination"`
	Filters    SearchUsersFilters `json:"filters"`
	SortBy     UserSortBy         `json:"sortBy"`
}

// SearchUsersResponse is the paginated result of a postgres user search.
// HasMore is true when additional pages are available beyond the current offset.
type SearchUsersResponse struct {
	Users   []User `json:"users"`
	Total   int    `json:"total"`
	Limit   int    `json:"limit"`
	Offset  int    `json:"offset"`
	HasMore bool   `json:"hasMore"`
}

// UserGroupRef is a group the user is a member of.
type UserGroupRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// UserProjectAccess is one project-contact row for a user, reported as stored rather than
// as filtered.
//
// Rows with no linked contact record make the project, and every case on it, silently
// invisible to that user, so they are reported here with GrantsCaseAccess spelling out the
// verdict instead of being dropped. GrantsCaseAccess is the access rule applied per row:
// ContactRecordPresent AND ContactEmail matching ContactRecordEmail, compared
// case-insensitively. It is deliberately not a restatement of ContactRecordPresent -- a row
// invited under one address but linked to a contact whose own address differs is invisible
// to both people, and that does happen on genuine customer rows, not only on
// integration/system accounts. Both halves of the comparison are fields on this struct, so
// a false verdict can be explained from the row itself.
type UserProjectAccess struct {
	ProjectID   string `json:"projectId"`
	ProjectName string `json:"projectName"`
	// ProjectKey is the project's short human-readable key (e.g. "TESTPROSSUB").
	ProjectKey string `json:"projectKey"`
	// ContactEmail is the email as stored on the row itself.
	ContactEmail string `json:"contactEmail"`
	// ContactRecordPresent is false when the row has no contact record linked.
	ContactRecordPresent bool `json:"contactRecordPresent"`
	// ContactRecordEmail is the linked record's own email, which may differ from
	// ContactEmail.
	ContactRecordEmail   string   `json:"contactRecordEmail"`
	RegistrationState    string   `json:"registrationState"`
	NotificationsEnabled bool     `json:"notificationsEnabled"`
	Roles                []string `json:"roles"`
	GrantsCaseAccess     bool     `json:"grantsCaseAccess"`
}

// UserDetail is a single user's profile on the Postgres data source: the user row
// plus role, group and (for customers) project-contact information.
//
// lockedOut, timeZone and per-project notificationsEnabled are omitted: this schema
// has no column for them, and the CSM page shows "Locked out: No" whenever
// lockedOut is present, which would state something this data source cannot know.
type UserDetail struct {
	ID       string   `json:"id"`
	UserName string   `json:"userName"`
	Name     string   `json:"name"`
	Email    string   `json:"email"`
	UserType UserType `json:"userType,omitempty"`
	// Active is false only when user.is_active is explicitly FALSE (a NULL counts
	// as active, matching how the rest of this schema treats an unset flag).
	Active    bool      `json:"active"`
	CreatedOn time.Time `json:"createdOn"`
	UpdatedOn time.Time `json:"updatedOn"`
	// Phone is "user".phone (migration 0141) -- the number the incident
	// call-escalation ladder (integrations/csm-notification-service) dials.
	// Omitted when unset, same convention as ProjectAccess below.
	Phone *string `json:"phone,omitempty"`
	// SfID is "user".sf_id (migration 0076): the id of the user's contact
	// record in the external CRM, stamped by the membership sync. Omitted when
	// the user has none (staff, or a contact not yet synced).
	SfID  *string  `json:"sfId,omitempty"`
	Roles []string `json:"roles"`
	// Groups are the teams the user belongs to (team_member). Which of them are
	// registry teams is the caller's determination.
	Groups []UserGroupRef `json:"groups"`
	// ProjectAccess is populated for customers (user_type EXTERNAL) only.
	ProjectAccess []UserContactAccess `json:"projectAccess,omitempty"`
}

// UserContactAccess is one project_contact row for a customer, reported as stored
// rather than as filtered, so a caller can see why a contact does or does not
// reach a project's cases.
type UserContactAccess struct {
	ProjectID   string `json:"projectId"`
	ProjectName string `json:"projectName"`
	ProjectKey  string `json:"projectKey"`
	// ContactEmail is the email the row was invited under.
	ContactEmail string `json:"contactEmail"`
	// ContactRecordPresent is false when the row has no account_contact linked.
	ContactRecordPresent bool `json:"contactRecordPresent"`
	// ContactRecordEmail is the linked account_contact's own user name (its
	// login email), which can differ from ContactEmail (20 of 357 rows in staging).
	ContactRecordEmail string `json:"contactRecordEmail,omitempty"`
	// RegistrationState is project_contact.state (INVITED, REGISTERED, ...).
	RegistrationState string `json:"registrationState"`
	// Roles are the contact's project roles (PORTAL_USER, SECURITY_CONTACT, ...),
	// through project_contact_group -> project_group_role -> project_role.
	Roles []string `json:"roles"`
	// GrantsCaseAccess is the rule this service actually enforces when it scopes a
	// customer's projects and cases: the contact is REGISTERED.
	GrantsCaseAccess bool `json:"grantsCaseAccess"`
}

// GetUserMeResponse is the response for GET /users/me.
type GetUserMeResponse struct {
	ID        string  `json:"id"`
	Email     string  `json:"email"`
	FirstName *string `json:"firstName,omitempty"`
	LastName  string  `json:"lastName"`
	TimeZone  *string `json:"timeZone,omitempty"`
	// Phone is the user's phone number as populated by the data sync; omitted when NULL.
	Phone *string `json:"phone,omitempty"`
	// UserType distinguishes staff from customer/partner contacts -- a caller may need to tell them
	// apart -- and also drives whether Groups below is populated.
	UserType UserType `json:"userType,omitempty"`
	// OwnsAccounts is true for an INTERNAL user named in an owner column of any
	// account (customer success manager, technical owner, secondary technical
	// owner, account manager, renewal account manager). The customer portal
	// shows such a user the projects of those accounts, read only.
	OwnsAccounts bool `json:"ownsAccounts,omitempty"`
	// OwnedProjects lists, per owner role, the active projects of the accounts an
	// INTERNAL user owns: customerSuccessManager, technicalOwner,
	// secondaryTechnicalOwner, accountManager, renewalAccountManager. A role the
	// user does not hold is left out, and the field is omitted when there is none.
	OwnedProjects map[string][]string `json:"ownedProjects,omitempty"`
	Roles         []string            `json:"roles"`
	// Groups is every group the caller belongs to, which is what a caller
	// holding the team registry needs to resolve their team. Empty when the
	// membership lookup failed — it is best-effort and never fails the
	// identity response.
	Groups []UserGroupRef `json:"groups"`
}

// PatchUserMeRequest is the request body for PATCH /users/me.
//
// Both fields are optional on the Postgres data source, but at least one must be
// present. An absent (or null) field is left untouched; "absent" and null are not
// distinguished. TimeZone cannot be cleared, so an empty value counts as absent.
// Phone is trimmed, at most 32 characters, and an empty (after trimming) value
// clears it. The alternate (non-Postgres) data source applies TimeZone and accepts but
// ignores Phone (a phone-only request is a no-op there).
type PatchUserMeRequest struct {
	TimeZone string  `json:"timeZone"`
	Phone    *string `json:"phone"`
}

// UpdateUserRequest is the request body for PATCH /users/{id} -- the
// admin-targeted counterpart to PatchUserMeRequest, for a caller acting on
// someone else's profile rather than their own (see UserService.UpdateUser's
// own doc comment). Both fields are optional pointers (unlike
// PatchUserMeRequest.TimeZone, which is a plain string since it can never be
// cleared), but at least one must be present. Phone has the same
// trim/length/clear rules as PatchUserMeRequest.Phone.
type UpdateUserRequest struct {
	TimeZone *string `json:"timeZone"`
	Phone    *string `json:"phone"`
	// MakeInternal, when true, grants the "internal" role and revokes the
	// external-side role set (external/customer/partner/customer_admin/
	// partner_admin) -- the only way to actually change user_type (trigger-
	// derived from user_role membership, migration 0011). Restricted to a
	// @wso2.com target and to apps/csm-portal/backend as the caller -- see
	// UserService.UpdateUser's own doc comment. false/absent leave roles
	// untouched; there is no "make external" via this field.
	MakeInternal *bool `json:"makeInternal"`
	// Active, when present, activates (true) or deactivates (false) the user by
	// setting user.is_active. Unlike MakeInternal there is no role change. An
	// inactive user is refused by the access paths that read the user's row
	// (see AccessRepository.UsersByEmail) once no other active row shares the
	// email -- user.email is not unique, and this flips one row only -- but a
	// CSM Portal caller with a staff email is resolved without reading it; see
	// AccessService.ResolveScope.
	// Restricted to apps/csm-portal/backend as the
	// caller, and a caller may not deactivate their own account -- see
	// UserService.UpdateUser's own doc comment. Setting the value it already has
	// is a no-op success.
	Active *bool `json:"active"`
}

// UserProfileUpdate is the row state UpdateUserProfile returns after the write.
type UserProfileUpdate struct {
	UpdatedOn time.Time
	Timezone  *string
	Phone     *string
}

// PatchUserMeUpdated contains the key fields returned after a successful user update.
type PatchUserMeUpdated struct {
	ID        string `json:"id"`
	UpdatedBy string `json:"updatedBy"`
	UpdatedOn string `json:"updatedOn"`
	// TimeZone and Phone are the profile's values after the update, omitted when
	// NULL. Filled by the Postgres data source only.
	TimeZone *string `json:"timeZone,omitempty"`
	Phone    *string `json:"phone,omitempty"`
	// UserType is set only when this request's makeInternal was true -- the
	// resulting user_type (trigger-derived, migration 0011), not merely
	// echoed back. Omitted on every other PATCH /users/{id}, same as
	// TimeZone/Phone are omitted when this request didn't touch them.
	UserType UserType `json:"userType,omitempty"`
	// Active is set only when this request's active was present: the user's
	// resulting is_active.
	Active *bool `json:"active,omitempty"`
}

// PatchUserMeResponse is the response for PATCH /users/me.
type PatchUserMeResponse struct {
	Message string             `json:"message"`
	User    PatchUserMeUpdated `json:"user"`
}

type GetUsersByIDsResponse struct {
	Users []User `json:"users"`
}
