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

// Package domain defines the core data types shared across all layers of the
// entity service. No business logic lives here — only plain structs and enums.
package domain

import (
	"encoding/json"
	"strings"
	"time"
)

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

// Pagination controls which page of results is returned.
// Limit defaults to 10 and is capped at 50 by the service layer.
type Pagination struct {
	Limit  int `json:"limit"`
	Offset int `json:"offset"`
}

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

// SavedFilterListKey identifies which CSM list a filter belongs to.
// The frontend owns the query-string codec per list; this service only
// isolates stores so filters never leak across lists.
type SavedFilterListKey string

const (
	SavedFilterListKeyCases          SavedFilterListKey = "cases"
	SavedFilterListKeyIncidents      SavedFilterListKey = "incidents"
	SavedFilterListKeyChangeRequests SavedFilterListKey = "change_requests"
	SavedFilterListKeyProblems       SavedFilterListKey = "problems"
)

// MaxSavedFilterViews is the cap per (user, list_key), matching the
// previous localStorage client.
const MaxSavedFilterViews = 50

// SavedFilterMoveDirection is up/down in display order (filter_position 0 is first).
type SavedFilterMoveDirection string

const (
	SavedFilterMoveUp   SavedFilterMoveDirection = "up"
	SavedFilterMoveDown SavedFilterMoveDirection = "down"
)

// SavedFilterView is a named bookmark of a list URL query string. qs is
// opaque — the frontend already serializes/parses it; this service must not
// interpret filter fields.
type SavedFilterView struct {
	Name string `json:"name"`
	Qs   string `json:"qs"`
}

// SavedFilterViewList is the ordered list of filters for one list_key
// (array order is display order; filter_position 0 is first).
type SavedFilterViewList struct {
	Views []SavedFilterView `json:"views"`
}

// SaveSavedFilterViewRequest is PATCH /users/me/saved-filter-views. Same-name
// overwrite is case-insensitive; a new name is inserted at the front.
type SaveSavedFilterViewRequest struct {
	ListKey SavedFilterListKey `json:"listKey"`
	Name    string             `json:"name"`
	Qs      string             `json:"qs"`
}

// ReorderSavedFilterViewRequest is POST /users/me/saved-filter-views/reorder.
// Direction moves one slot. Position, when set, is the 0-based target index
// and takes precedence so a drag can jump several slots in one request.
type ReorderSavedFilterViewRequest struct {
	ListKey   SavedFilterListKey       `json:"listKey"`
	Name      string                   `json:"name"`
	Direction SavedFilterMoveDirection `json:"direction,omitempty"`
	Position  *int                     `json:"position,omitempty"`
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
	// shows such a user every project, read only.
	OwnsAccounts bool     `json:"ownsAccounts,omitempty"`
	Roles        []string `json:"roles"`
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

// SearchAccountsFilters holds the optional filter criteria for an account search.
type SearchAccountsFilters struct {
	SearchQuery string `json:"searchQuery,omitempty"`
	Active      *bool  `json:"active,omitempty"`
	Pod         string `json:"pod,omitempty"`
	// InternalOnly, when true, keeps only the accounts made by POST /accounts
	// (no Salesforce record, account.is_internal).
	InternalOnly bool `json:"internalOnly,omitempty"`
	// OwnerEmail filters to accounts where this email is the technical
	// owner, account manager, or renewal account manager (any of the
	// three) — a "my accounts" filter for whichever of those roles the
	// caller holds. Case-insensitive exact match.
	OwnerEmail     string `json:"ownerEmail,omitempty"`
	Classification string `json:"classification,omitempty"`
	// LifeCycle filters on account.life_cycle (e.g. "Customer", "Partner",
	// "Prospect", "Lost Customer", "Lost Prospect") -- exact match. This is
	// a distinct dimension from Classification (account.classification,
	// "Enterprise"/"Partner"/"Cloud"/"OEM", a business-segment axis) --
	// confirmed against the legacy system's own account-scoping rule for
	// this feature, whose "life cycle = Customer" base condition is what
	// account.life_cycle mirrors. Do not confuse the two.
	LifeCycle string `json:"lifeCycle,omitempty"`
	// HasProject, when true, additionally requires the account to have at
	// least one row in project -- an existence filter with no columns read
	// from project, matching the legacy rule's own join-existence check
	// against the account's projects, used purely to require a match
	// rather than to select anything from the join.
	HasProject bool `json:"hasProject,omitempty"`

	// The fields below serve the customer-health account list. All are
	// additive and absent by default: a request that sets none of them is
	// answered exactly as before. Postgres data source only; the ServiceNow
	// data source rejects a request that sets any of them.

	// Risks keeps accounts exhibiting ANY of the listed risk keys (OR). Keys:
	// hasNoGoLive, hasGoneLive, hasRecentCases, noSupportCases6mo,
	// hasEolProduct, hasAbandonedMigrations, hasMigrationDelays,
	// hasRecentEscalations. An unrecognized key matches nothing. Blank
	// entries are ignored; a list with only blank entries is no filter.
	Risks []string `json:"risks,omitempty"`
	// SubRegion keeps accounts whose account.sub_region (not region) equals
	// any listed value, exact match.
	SubRegion []string `json:"subRegion,omitempty"`
	// Product keeps accounts with a deployed product of this name under any of
	// their projects' deployments, active or deactivated deployment alike
	// (a deactivated deployed product does not count). Case-insensitive.
	Product string `json:"product,omitempty"`
	// AbtTeam keeps accounts whose CRE or SRE team name equals this value,
	// case-insensitive.
	AbtTeam string `json:"abtTeam,omitempty"`
	// HealthStatus keeps accounts whose aggregated project health status is
	// this value: at_risk, healthy or to_be_reviewed. Any other value matches
	// nothing. An account with no project health rows matches none of the
	// three, though it is reported as to_be_reviewed when its row carries a
	// health summary.
	HealthStatus string `json:"healthStatus,omitempty"`
	// IncludeHealthSummary adds a HealthSummary to every returned row.
	IncludeHealthSummary bool `json:"includeHealthSummary,omitempty"`
}

// Account health summary risk keys accepted by SearchAccountsFilters.Risks.
const (
	AccountRiskNoGoLive             = "hasNoGoLive"
	AccountRiskGoneLive             = "hasGoneLive"
	AccountRiskRecentCases          = "hasRecentCases"
	AccountRiskNoSupportCases6mo    = "noSupportCases6mo"
	AccountRiskEolProduct           = "hasEolProduct"
	AccountRiskAbandonedMigrations  = "hasAbandonedMigrations"
	AccountRiskMigrationDelays      = "hasMigrationDelays"
	AccountRiskRecentEscalations    = "hasRecentEscalations"
	AccountHealthStatusAtRisk       = "at_risk"
	AccountHealthStatusHealthy      = "healthy"
	AccountHealthStatusToBeReviewed = "to_be_reviewed"
)

// AccountGoLiveStatus is an account's aggregated go-live state across its
// projects. State is "success", "pending" or "failure"; IsRisk is true only
// for "failure".
type AccountGoLiveStatus struct {
	Status string `json:"status"`
	IsRisk bool   `json:"isRisk"`
	State  string `json:"state"`
}

// AccountSearchHealthSummary carries an account's customer-health flags and overall
// health status. Present on a search row only when the request set
// includeHealthSummary.
type AccountSearchHealthSummary struct {
	GoLiveStatus           AccountGoLiveStatus `json:"goLiveStatus"`
	HasRecentCases         bool                `json:"hasRecentCases"`
	HasEolProduct          bool                `json:"hasEolProduct"`
	HasAbandonedMigrations bool                `json:"hasAbandonedMigrations"`
	HasMigrationDelays     bool                `json:"hasMigrationDelays"`
	HasRecentEscalations   bool                `json:"hasRecentEscalations"`
	NoSupportCases6mo      bool                `json:"noSupportCases6mo"`
	// HealthStatus is at_risk, healthy or to_be_reviewed.
	HealthStatus string `json:"healthStatus"`
}

// AccountHealthDetail is the per-project customer-health breakdown of one
// account: the same flags the account health summary reports, computed per
// project, with the items behind each flag. Returned by
// GET /accounts/{id}/health-detail.
type AccountHealthDetail struct {
	AccountName string `json:"accountName"`
	// CustomerProjects holds every project of the account, newest first.
	CustomerProjects []ProjectHealthDetail `json:"customerProjects"`
}

// ProjectHealthDetail is one project's row of an AccountHealthDetail. Every
// list is a non-nil array, empty when nothing qualifies.
type ProjectHealthDetail struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// HasRecentCases/TotalRecentCases/DetailedRecentCases: case-like work items
	// (not announcements) created in the last 180 days, grouped by priority in
	// the order each priority first appears, newest case first.
	HasRecentCases      bool                      `json:"hasRecentCases"`
	DetailedRecentCases []HealthCasePriorityGroup `json:"detailedRecentCases"`
	TotalRecentCases    int                       `json:"totalRecentCases"`
	// HasAbandonedCases/DetailedAbandonedCases: open migration engagements
	// created at least 180 days ago.
	HasAbandonedCases      bool             `json:"hasAbandonedCases"`
	DetailedAbandonedCases []HealthCaseLink `json:"detailedAbandonedCases"`
	// IsUsingEolProduct/SoftwareModel: deployed products past their support end
	// date, one entry per product version.
	IsUsingEolProduct bool                  `json:"isUsingEolProduct"`
	SoftwareModel     []HealthEolProduct    `json:"softwareModel"`
	Deployments       []HealthDeploymentRef `json:"deployments"`
	// HasMigrationDelays/DetailedMigrationDelays: open migration engagements
	// created at least 60 days ago (a superset of the abandoned ones).
	HasMigrationDelays      bool             `json:"hasMigrationDelays"`
	DetailedMigrationDelays []HealthCaseLink `json:"detailedMigrationDelays"`
	// HasEscalatedCases/DetailedEscalatedCases: every escalation on a work item
	// of the project, newest first.
	HasEscalatedCases      bool                `json:"hasEscalatedCases"`
	DetailedEscalatedCases []HealthCaseLink    `json:"detailedEscalatedCases"`
	GoLiveStatus           AccountGoLiveStatus `json:"goLiveStatus"`
}

// HealthCasePriorityGroup is the recent cases of one priority.
type HealthCasePriorityGroup struct {
	// Priority is the case severity (catastrophic, critical, high, medium,
	// low) or "Unspecified" when the work item has none.
	Priority string           `json:"priority"`
	Count    int              `json:"count"`
	Cases    []HealthCaseInfo `json:"cases"`
}

// HealthCaseInfo is a minimal case reference.
type HealthCaseInfo struct {
	ID     string `json:"id"`
	Number string `json:"number"`
}

// HealthCaseLink is a case, or an escalation and the case it is on. ID and
// Number name the case, EscalationID and EscalationNumber the escalation; a
// field that does not apply is omitted. EscalationNumber repeats the case
// number: an escalation has no number of its own.
type HealthCaseLink struct {
	ID               string `json:"id,omitempty"`
	Number           string `json:"number,omitempty"`
	EscalationID     string `json:"escalationId,omitempty"`
	EscalationNumber string `json:"escalationNumber,omitempty"`
}

// HealthEolProduct is one end-of-life product version and the deployments
// running it. EolDate is the support end date as an RFC 3339 timestamp at
// midnight UTC.
type HealthEolProduct struct {
	Name        string                `json:"name"`
	EolDate     string                `json:"eolDate"`
	Deployments []HealthDeploymentRef `json:"deployments"`
}

// HealthDeploymentRef is a minimal deployment reference.
type HealthDeploymentRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// SearchAccountsRequest is the input for an account search operation.
type SearchAccountsRequest struct {
	Pagination Pagination            `json:"pagination"`
	Filters    SearchAccountsFilters `json:"filters,omitempty"`
}

// AccountView is the unified account search-result shape returned for all data
// sources. Both Postgres and ServiceNow responses are mapped to this type so
// callers receive the same fields regardless of which backend is active.
// Fields not available from a given data source are left nil.
// SupportTier is returned as a plain label string (no ID).
type AccountView struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Number is the account's ServiceNow-style identifier (e.g. "ACC0001") —
	// present and populated on the Postgres data source (account.number, NOT
	// NULL UNIQUE), unlike SupportTier/ArrToday below.
	Number         string  `json:"number"`
	Classification string  `json:"classification"`
	Pod            *string `json:"pod"`
	SfID           *string `json:"sfId"`
	Region         *string `json:"region"`
	// SubRegion (account.sub_region) is a finer-grained geography than
	// Region -- a distinct column, not derived from it (e.g. Region "APAC"
	// pairs with SubRegion values like "ASIA"/"SAARC"). Previously selected
	// nowhere on this search response even though the column has long been
	// read elsewhere (the Salesforce account upsert, project search's own
	// account ref) -- added for a caller that filters accounts by this
	// finer region, which Region alone cannot express.
	SubRegion *string `json:"subRegion"`
	Country   *string `json:"country"`
	City      *string `json:"city"`
	// DriveLocation is a free-text Google Drive folder reference — present
	// on the Postgres data source (account.drive_location).
	DriveLocation          *string    `json:"driveLocation"`
	SupportTier            *string    `json:"supportTier"`
	ArrToday               *string    `json:"arrToday"`
	TechnicalOwner         *PersonRef `json:"technicalOwner"`
	AccountManager         *PersonRef `json:"accountManager"`
	RenewalAccountManager  *PersonRef `json:"renewalAccountManager"`
	CustomerSuccessManager *PersonRef `json:"customerSuccessManager"`
	// CreTeam is the account's CRE (customer relationship engineering) team,
	// resolved to a named group reference -- account.cre_team_id (migration
	// 000074) on the Postgres data source. Mirrors AccountRef.CreTeam.
	CreTeam *EntityRef `json:"creTeam"`
	// SreTeam is the account's SRE team, resolved to a named group reference
	// -- account.sre_team_id (migration 0075) on the Postgres data
	// source. Mirrors AccountRef.SreTeam.
	SreTeam          *EntityRef `json:"sreTeam"`
	ActivationDate   *string    `json:"activationDate"`
	DeactivationDate *string    `json:"deactivationDate"`
	HasAgent         bool       `json:"hasAgent"`
	HasKbReferences  bool       `json:"hasKbReferences"`
	IsInternal       bool       `json:"isInternal"`
	CreatedOn        string     `json:"createdOn"`
	CreatedBy        *string    `json:"createdBy"`
	UpdatedOn        string     `json:"updatedOn"`
	// IsPartner is whether this account is itself a partner organization: ServiceNow's
	// customer_account.partner, or account.classification = 'Partner' on Postgres.
	IsPartner *bool `json:"isPartner"`
	// HasPrimaryPartner is whether this account has a primary partner account set. On
	// Postgres it is whether account.primary_partner_sf_id is set (Salesforce
	// Account.Primary_Partner_Name2__c, written by the Salesforce Account ingest).
	HasPrimaryPartner *bool `json:"hasPrimaryPartner"`
	// LifeCycle is the account's life cycle (account.life_cycle, Salesforce's
	// account status: "Customer", "Prospect", ...). Nil when unknown.
	LifeCycle *string `json:"lifeCycle"`
	// HealthSummary is set only when the search asked for it
	// (filters.includeHealthSummary); omitted otherwise.
	HealthSummary *AccountSearchHealthSummary `json:"healthSummary,omitempty"`
}

// SearchAccountsResponse is the paginated result of an account search, unified
// across data sources.
type SearchAccountsResponse struct {
	Accounts []AccountView `json:"accounts"`
	Total    int           `json:"total"`
	Limit    int           `json:"limit"`
	Offset   int           `json:"offset"`
	HasMore  bool          `json:"hasMore"`
}

// SupportTierRef is a compact reference to a support tier carrying its label.
type SupportTierRef struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// AccountDetail is the unified account detail shape returned for all data
// sources for GET /accounts/{id}. SupportTier is returned as an {id, label}
// object. Fields not available from a given data source are left nil.
type AccountDetail struct {
	ID             string          `json:"id"`
	Name           string          `json:"name"`
	Number         string          `json:"number"`
	Classification string          `json:"classification"`
	Pod            *string         `json:"pod"`
	SfID           *string         `json:"sfId"`
	Region         *string         `json:"region"`
	Country        *string         `json:"country"`
	City           *string         `json:"city"`
	DriveLocation  *string         `json:"driveLocation"`
	SupportTier    *SupportTierRef `json:"supportTier"`
	// ArrToday is the account's current ARR (Salesforce Account.ARR_TODAY__c,
	// converted to USD) as a decimal string. On Postgres: set only for internal callers on
	// an internal portal, null for everyone else and until synced.
	ArrToday               *string    `json:"arrToday"`
	TechnicalOwner         *PersonRef `json:"technicalOwner"`
	AccountManager         *PersonRef `json:"accountManager"`
	RenewalAccountManager  *PersonRef `json:"renewalAccountManager"`
	CustomerSuccessManager *PersonRef `json:"customerSuccessManager"`
	// CreTeam is the account's CRE (customer relationship engineering) team,
	// resolved to a named group reference -- account.cre_team_id (migration
	// 000074) on the Postgres data source. Mirrors AccountRef.CreTeam.
	CreTeam *EntityRef `json:"creTeam"`
	// SreTeam is the account's SRE team, resolved to a named group reference
	// -- account.sre_team_id (migration 0075) on the Postgres data
	// source. Mirrors AccountRef.SreTeam.
	SreTeam          *EntityRef `json:"sreTeam"`
	ActivationDate   *string    `json:"activationDate"`
	DeactivationDate *string    `json:"deactivationDate"`
	HasAgent         bool       `json:"hasAgent"`
	HasKbReferences  bool       `json:"hasKbReferences"`
	IsInternal       bool       `json:"isInternal"`
	CreatedOn        string     `json:"createdOn"`
	CreatedBy        *string    `json:"createdBy"`
	UpdatedOn        string     `json:"updatedOn"`
	// IsPartner is whether this account is itself a partner organization. Mirrors
	// AccountView.IsPartner.
	IsPartner *bool `json:"isPartner"`
	// HasPrimaryPartner is whether this account has a primary partner account set.
	// Mirrors AccountView.HasPrimaryPartner.
	HasPrimaryPartner *bool `json:"hasPrimaryPartner"`
	// LifeCycle mirrors AccountView.LifeCycle.
	LifeCycle *string `json:"lifeCycle"`
	// AiUseEnabled is whether the AI tools may be used for the account
	// (account.ai_tool_use_enabled, default true). Internal staff only: this
	// route is internalOnly and no customer-facing shape carries it. Absent when
	// the data source or the database does not have it.
	AiUseEnabled *bool `json:"isAiUseEnabled,omitempty"`
}

// CreateAccountRequest is the body of POST /accounts. Only the name is typed;
// the number and sf_id are generated.
type CreateAccountRequest struct {
	Name string `json:"name"`
}

// CreateAccountProjectRequest is the body of POST /accounts/{id}/projects. The
// name and key are typed; the sf_id is generated and the type is always Internal.
type CreateAccountProjectRequest struct {
	Name string `json:"name"`
	Key  string `json:"key"`
}

// CreatedProject is the project POST /accounts/{id}/projects made.
type CreatedProject struct {
	ID        string `json:"id"`
	AccountID string `json:"accountId"`
	Name      string `json:"name"`
	Key       string `json:"key"`
}

// InternalProjectTypeName is the project_type every project created in the CSM
// portal gets.
const InternalProjectTypeName = "Internal App Support"

// CloudProjectTypeNames are the project_type.name values of the cloud project
// types, matched exactly: "Cloud Support" and "Cloud Evaluation Support". A
// SERVICE product (a cloud product) is deployed without a version in them.
// Other types with "Cloud" in the name ("Managed Cloud Subscription", "Cloud
// Support - Platformer") are not in this set.
var CloudProjectTypeNames = []string{"Cloud Support", "Cloud Evaluation Support"}

// InternalProjectDeploymentName names the PRIMARY_PRODUCTION deployment every
// such project is created with.
const InternalProjectDeploymentName = "Production"

// UpdateAccountTeamsRequest is the input for PATCH /accounts/{id} (Postgres
// data source only). At least one of CreTeamID, SreTeamID or AiUseEnabled
// must be provided.
//
// A nil field leaves that team assignment unchanged, the same "pointer nil
// means don't touch this field" convention as UpdateCaseRequest's
// scalar-valued fields. Unlike UpdateCaseRequest.WatchList, there is no
// distinct signal here for "explicitly clear this to no team" -- WatchList's
// trick (nil vs. non-nil-but-empty) works because it's a slice; a single
// team ID field has no third state to spend on that without a wrapper type,
// and no existing convention in this codebase does that for a scalar field.
// If clearing a team assignment is needed later, this request shape will
// need to grow one (e.g. a documented empty-string sentinel, or a
// present-but-null wrapper).
type UpdateAccountTeamsRequest struct {
	ID string `json:"-"`
	// CreTeamID references team.id. Nil leaves the current CRE team unchanged.
	CreTeamID *string `json:"creTeamId"`
	// SreTeamID references team.id. Nil leaves the current SRE team unchanged.
	SreTeamID *string `json:"sreTeamId"`
	// AiUseEnabled turns the AI tools on or off for the account. Nil leaves
	// it unchanged. Only the CSM portal backend acting for a signed-in internal
	// person may send it; the team fields keep their own, looser rule.
	AiUseEnabled *bool `json:"isAiUseEnabled"`
}

const (
	SalesforceEventCreated   = "CREATED"
	SalesforceEventUpdated   = "UPDATED"
	SalesforceEventDeleted   = "DELETED"
	SalesforceEventRestored  = "RESTORED"
	SalesforceEventUndefined = "UNDEFINED"
	SalesforceEntityAccount  = "Account"
	// SalesforceEntityProjectContact is the Project_Contact__c custom object
	// (a contact's membership of a project). SalesforceEntityProjectContactAlt
	// is accepted too in case the publisher drops the __c suffix.
	SalesforceEntityProjectContact    = "Project_Contact__c"
	SalesforceEntityProjectContactAlt = "Project_Contact"
	SalesforceEntityContact           = "Contact"
	SalesforceEntityOpportunity       = "Opportunity"
	SalesforceEntityProject           = "Project__c"
	SalesforceSyncActor               = "salesforce-sync"
	// InternalSfIDPrefix starts the key of an internal membership (see
	// InternalMembershipKey). Accounts and projects made in the CSM portal have
	// no sf_id; account.is_internal is how the code tells them apart.
	InternalSfIDPrefix = "CSM_INTERNAL-"

	// MetadataInternalInvitationDomains is the metadata key holding the
	// comma-separated email domains that may be invited to such a project.
	MetadataInternalInvitationDomains = "internal_invitation_allowed_domains"

	// InternalRoleName is the role that makes a user internal.
	InternalRoleName = "internal"
	// SystemActor is created_by/updated_by for a "user" row created on a
	// caller's own behalf by the system rather than by a deliberate actor --
	// see CreateUserRequest.SystemProvisioned.
	SystemActor = "SYSTEM"
	// PortalMembershipWriteActor is created_by/updated_by for a membership
	// written by a portal rather than by the Salesforce ingest, so the two
	// origins stay distinguishable in the audit columns even though they
	// share the same write path.
	PortalMembershipWriteActor = "portal-membership-write"
	// PortalMembershipWriteEventType is the onboarding_step.event_type a
	// portal write records. It is deliberately not one of the Salesforce
	// event types: the step's duplicate guard only ever special-cases
	// DELETED, and this value makes a portal-originated write visible in the
	// ledger for what it is.
	PortalMembershipWriteEventType = "PORTAL_WRITE"
	// SLAEngineActor is created_by/updated_by for every "sla" row this
	// service's own in-process SLA engine writes (tagged source='CSM',
	// migration 0134's own original intent -- see
	// repository.SLAEngineRepository's own doc comment for why this must
	// never be 'SERVICENOW', the tag a real, independent external sync job
	// uses for its own rows) -- distinguishes its own rows in the audit
	// columns regardless of source value. See
	// internal/service/sla_policy_resolver.go.
	SLAEngineActor = "sla-engine"
	// ProductVulnerabilitySyncActor is created_by/updated_by for every
	// product_vulnerability row the full-replace sync writes.
	ProductVulnerabilitySyncActor = "product-vulnerability-sync"
)

// SalesforceEntityLinkedOpportunity is the Linked_Opportunity__c custom
// object (a project's link to an opportunity). The Alt spelling is accepted
// defensively, as SalesforceEntityProjectContactAlt is.
const (
	SalesforceEntityLinkedOpportunity    = "Linked_Opportunity__c"
	SalesforceEntityLinkedOpportunityAlt = "Linked_Opportunity"
)

// SalesforceEventRequest is the ASB envelope POSTed to /salesforce/events.
type SalesforceEventRequest struct {
	EventType   string `json:"eventType"`
	Entity      string `json:"entity"`
	ReferenceID string `json:"referenceId"`
}

// SalesforceAccountUpsert is the mapped Salesforce Account written to account.
// Every field is a column Salesforce owns; the CSM-only columns (cre/sre
// team, support tier and timezone, suspension state, AI flags, drive
// location, and number once set) have no field here and are never written.
type SalesforceAccountUpsert struct {
	SfID              string
	Name              string
	Number            string
	Industry          *string
	Region            *string
	GlobalPod         *string
	Phone             *string
	KeepExistingPhone bool
	SalesRegion       *string
	SubRegion         *string
	LifeCycle         *string
	NAICSIndustry     *string
	SubIndustry       *string
	Classification    *string
	TechnicalOwnerID  *string
	Street            *string
	City              *string
	StateProvince     *string
	PostalCode        *string
	Country           *string
	AccountManagerID  *string
	ActivationDate    *time.Time
	LostDate          *time.Time
	LostReason        *string
	// PrimaryPartnerSfID is the Salesforce Account Id of the primary partner
	// (primaryPartnerAccountId), nil when there is none.
	PrimaryPartnerSfID *string

	// The fields below are plain assignments in the upsert: nil clears the
	// column. For the three person references, nil is written only when
	// Salesforce sent no email; when an email was sent but no user could be
	// resolved, the matching Keep flag is set and the stored value stays.
	CustomerSuccessManagerID  *string
	SecondaryTechnicalOwnerID *string
	RenewalAccountManagerID   *string
	// KeepCustomerSuccessManager, KeepSecondaryTechnicalOwner and
	// KeepRenewalAccountManager keep the stored column instead of writing the
	// (nil) id above.
	KeepCustomerSuccessManager  bool
	KeepSecondaryTechnicalOwner bool
	KeepRenewalAccountManager   bool
	AccountVertical             *string
	LostReasonCategory          *string
	DeactivationDate            *time.Time
	// ArrToday is the account's current ARR in USD (Account.ARR_TODAY__c as
	// converted by Salesforce, Sales Entity `arrTodayInUsd`); nil clears it.
	ArrToday *float64
}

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

// OnboardingStepName is the onboarding_step.step enum: one row per membership
// per step, the latest outcome of that step.
type OnboardingStepName string

const (
	OnboardingStepIdentity     OnboardingStepName = "IDENTITY"
	OnboardingStepDatabase     OnboardingStepName = "DATABASE"
	OnboardingStepEmail        OnboardingStepName = "EMAIL"
	OnboardingStepRegistration OnboardingStepName = "REGISTRATION"
	// OnboardingStepWelcomeEmail is the Welcome email csm-notification-service
	// sends after registration.
	OnboardingStepWelcomeEmail OnboardingStepName = "WELCOME_EMAIL"
)

// OnboardingStepStatus is the onboarding_step.status enum.
type OnboardingStepStatus string

const (
	OnboardingStepSucceeded OnboardingStepStatus = "SUCCEEDED"
	OnboardingStepFailed    OnboardingStepStatus = "FAILED"
	OnboardingStepSkipped   OnboardingStepStatus = "SKIPPED"
)

// OnboardingStep is one row of onboarding_step — see migration
// 0116_onboarding_step_table for the column semantics.
type OnboardingStep struct {
	ID               string               `json:"id"`
	MembershipSfID   string               `json:"membershipSfId"`
	ContactSfID      *string              `json:"contactSfId"`
	Email            string               `json:"email"`
	ProjectID        *string              `json:"projectId"`
	ProjectContactID *string              `json:"projectContactId"`
	Step             OnboardingStepName   `json:"step"`
	Status           OnboardingStepStatus `json:"status"`
	AttemptCount     int                  `json:"attemptCount"`
	LastError        *string              `json:"lastError"`
	EventType        string               `json:"eventType"`
	EventModifiedOn  time.Time            `json:"eventModifiedOn"`
	CreatedOn        time.Time            `json:"createdOn"`
	UpdatedOn        time.Time            `json:"updatedOn"`
	RetryCount       int                  `json:"-"` // the delayed-retry job's re-runs only (its cap)
}

// UpsertOnboardingStepRequest is the body of
// PUT /onboarding-steps/{membershipSfId}/{step}. The membership id and the
// step come from the path (json:"-"). Repeating the call for the same
// membership + step updates the row and increments attemptCount.
type UpsertOnboardingStepRequest struct {
	MembershipSfID   string               `json:"-"`
	Step             OnboardingStepName   `json:"-"`
	Status           OnboardingStepStatus `json:"status"`
	LastError        *string              `json:"lastError"`
	EventType        string               `json:"eventType"`
	EventModifiedOn  time.Time            `json:"eventModifiedOn"`
	Email            string               `json:"email"`
	ContactSfID      *string              `json:"contactSfId"`
	ProjectID        *string              `json:"projectId"`
	ProjectContactID *string              `json:"projectContactId"`
	// UpdatedBy is set by the service, not the caller.
	UpdatedBy string `json:"-"`
}

// OnboardingStepFilters narrows POST /onboarding-steps/search.
type OnboardingStepFilters struct {
	ProjectID       *string                `json:"projectId"`
	MembershipSfIDs []string               `json:"membershipSfIds"`
	Statuses        []OnboardingStepStatus `json:"statuses"`
}

// SearchOnboardingStepsRequest is the body of POST /onboarding-steps/search.
type SearchOnboardingStepsRequest struct {
	Filters    OnboardingStepFilters `json:"filters"`
	Pagination Pagination            `json:"pagination"`
}

// SearchOnboardingStepsResponse is the paginated result of a step search.
type SearchOnboardingStepsResponse struct {
	Steps  []OnboardingStep `json:"steps"`
	Total  int              `json:"total"`
	Limit  int              `json:"limit"`
	Offset int              `json:"offset"`
}

// GetOnboardingStepsResponse is the body of GET /onboarding-steps/{membershipSfId}.
type GetOnboardingStepsResponse struct {
	Steps []OnboardingStep `json:"steps"`
}

// SalesforceIngestStatus is salesforce_ingest_state.status: the outcome of the
// last ingest of one Salesforce record. There is no SKIPPED — a duplicate
// event is not written to the ledger at all.
type SalesforceIngestStatus string

const (
	SalesforceIngestSucceeded SalesforceIngestStatus = "SUCCEEDED"
	SalesforceIngestFailed    SalesforceIngestStatus = "FAILED"
)

// SalesforceIngestEntityAccount is the salesforce_ingest_state.entity value
// of the Account family. Each family that records into the ledger adds its
// own constant here, named after the CSM table it writes.
const SalesforceIngestEntityAccount = "account"

// SalesforceIngestEntityOpportunity is the salesforce_ingest_state.entity
// value of the Opportunity family (table sf_opportunity).
const SalesforceIngestEntityOpportunity = "opportunity"

// SalesforceIngestEntityContact is the salesforce_ingest_state.entity value
// of the Contact writer, which owns the "user" and account_contact rows of a
// Salesforce Contact (two tables, so the ledger names the Salesforce concept).
const SalesforceIngestEntityContact = "contact"

// SalesforceIngestEntityProject is the salesforce_ingest_state.entity value
// of the Project family (table project).
const SalesforceIngestEntityProject = "project"

// SalesforceIngestEntityLinkedOpportunity is the salesforce_ingest_state.entity
// value of the Linked_Opportunity__c family (table sf_opportunity_link).
const SalesforceIngestEntityLinkedOpportunity = "linked_opportunity"

// SalesforceIngestState is one row of salesforce_ingest_state — see migration
// 0170 for the column semantics. It is the ledger the duplicate guard reads
// for every ingested object other than a membership (those use
// OnboardingStep), and the failure record the delayed-retry job re-runs.
type SalesforceIngestState struct {
	Entity          string                 `json:"entity"`
	SfID            string                 `json:"sfId"`
	EventModifiedOn time.Time              `json:"eventModifiedOn"`
	EventType       string                 `json:"eventType"`
	Status          SalesforceIngestStatus `json:"status"`
	LastError       *string                `json:"lastError"`
	AttemptCount    int                    `json:"attemptCount"`
	CreatedOn       time.Time              `json:"createdOn"`
	UpdatedOn       time.Time              `json:"updatedOn"`
	RetryCount      int                    `json:"-"` // the delayed-retry job's re-runs only (its cap)
}

// UpsertSalesforceIngestStateRequest is what an ingest writes to the ledger
// after (or alongside, in the same transaction) its row write. Repeating it
// for the same (entity, sfId) updates the row; attemptCount counts consecutive
// failures (it restarts at 1 on a success or the first failure after one).
type UpsertSalesforceIngestStateRequest struct {
	Entity          string
	SfID            string
	EventModifiedOn time.Time
	EventType       string
	Status          SalesforceIngestStatus
	// LastError is the failure text for a FAILED write; nil for SUCCEEDED.
	LastError *string
}

// SubscriptionType classifies the subscription type of a project.
type SubscriptionType string

const (
	SubscriptionTypeDevelopmentSupport       SubscriptionType = "development_support"
	SubscriptionTypeManagedCloudSubscription SubscriptionType = "managed_cloud_subscription"
	SubscriptionTypeEvaluationSubscription   SubscriptionType = "evaluation_subscription"
	SubscriptionTypeSubscription             SubscriptionType = "subscription"
	SubscriptionTypeCloudEvaluationSupport   SubscriptionType = "cloud_evaluation_support"
	SubscriptionTypeInternal                 SubscriptionType = "internal"
	SubscriptionTypeInternalAppSupport       SubscriptionType = "internal_app_support"
	SubscriptionTypePlatformerSubscription   SubscriptionType = "platformer_subscription"
	SubscriptionTypeCloudSupport             SubscriptionType = "cloud_support"
	SubscriptionTypeProfessionalServices     SubscriptionType = "professional_services"
)

// ClosureStatus represents the closure/access state of a project.
type ClosureStatus string

const (
	ClosureStatusNotify     ClosureStatus = "notify"
	ClosureStatusClosed     ClosureStatus = "closed"
	ClosureStatusOpen       ClosureStatus = "open"
	ClosureStatusReadOnly   ClosureStatus = "read_only"
	ClosureStatusRestricted ClosureStatus = "restricted"
	ClosureStatusSuspended  ClosureStatus = "suspended"
)

// Project represents a customer project linked to an account. This is an
// internal repository<->service handoff type for SearchProjects, never
// serialized directly to a caller (ProjectView is). AccountID/StartDate/
// EndDate are pointers because project.account_id/start_date/end_date
// (migration 0014) are all nullable columns and genuinely NULL on live
// data (confirmed: 14/1956, 13/1956, 14/1956 rows respectively) -- matching
// ProjectDetailsView's own StartDate/EndDate, which document the same
// "may legitimately be unset" reality.
type Project struct {
	ID               string           `json:"id"`
	AccountID        *string          `json:"accountId"`
	SfID             string           `json:"sfId"`
	Name             string           `json:"name"`
	Key              string           `json:"key"`
	SubscriptionType SubscriptionType `json:"subscriptionType"`
	ClosureStatus    *ClosureStatus   `json:"closureStatus"`
	// ProjectClosureFields carry the Title Case closure states (e.g. "Suspended").
	ProjectClosureFields
	StartDate        *time.Time               `json:"startDate"`
	EndDate          *time.Time               `json:"endDate"`
	CreatedOn        time.Time                `json:"createdOn"`
	UpdatedOn        time.Time                `json:"updatedOn"`
	Account          *ProjectSearchAccountRef `json:"account"`
	ActiveCasesCount int                      `json:"activeCasesCount"`
	OnboardingStatus *string                  `json:"onboardingStatus"`
	// VerificationEnabled gates the Pending Verification feature for this
	// project. Nullable BOOLEAN column with no default (migration 000084),
	// coalesced to false when NULL -- same convention as
	// ProjectAccountRef.AgentEnabled/KbReferencesEnabled.
	VerificationEnabled bool `json:"verificationEnabled"`
	// OnboardingOwner is the person assigned to run this project's onboarding,
	// nil when none is assigned.
	OnboardingOwner *PersonRef `json:"onboardingOwner"`
	// GoLiveDate mirrors ProjectDetailsView/ProjectEngagementFields' own
	// GoLiveDate (project.onboarding_go_live_date) -- previously selected
	// only by GetProjectByID, not SearchProjects, even though callers that
	// need to know whether a project has actually gone live (e.g. the CSM
	// portal backend's customer-health risk flags) search by account rather
	// than fetching one project at a time.
	GoLiveDate *time.Time `json:"goLiveDate"`
	// GoLivePlanDate, OnboardingExpiryDate, OnboardingStartDate and
	// ProductionReadinessCompletionDate are the project's other onboarding
	// dates (project.onboarding_go_live_plan_date, onboarding_expiry_date,
	// onboarding_start_date, onboarding_production_readiness_completion_date),
	// selected so a project list can show them without a GetProjectByID call per
	// row. Nil when not set.
	GoLivePlanDate                    *time.Time `json:"goLivePlanDate"`
	OnboardingExpiryDate              *time.Time `json:"onboardingExpiryDate"`
	OnboardingStartDate               *time.Time `json:"onboardingStartDate"`
	ProductionReadinessCompletionDate *time.Time `json:"productionReadinessCompletionDate"`
	// LicenseDownloadedOn is the recorded time the project's licence (tracking)
	// file was generated (project.consumption_tracking_file_generated_on): set
	// when it completed product-consumption setup or a secret key changed after
	// (UpdateProjectConsumption), nil when none is recorded (a legacy completed
	// project has none, so nil is not proof of no download). Selected by
	// SearchProjects; only an internal caller's view carries it
	// (ProjectView.LicenseDownloadedOn).
	LicenseDownloadedOn *time.Time `json:"licenseDownloadedOn"`
}

// ProjectAccountRef is the embedded account summary returned in project detail responses.
type ProjectAccountRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Number is the account's ServiceNow-style identifier — see
	// AccountView.Number's own doc comment for why this is populated on the
	// Postgres data source too, not just ServiceNow.
	Number              string     `json:"number"`
	ActivationDate      *time.Time `json:"activationDate"`
	Tier                string     `json:"tier"`
	Region              *string    `json:"region"`
	AgentEnabled        bool       `json:"agentEnabled"`
	KbReferencesEnabled bool       `json:"kbReferencesEnabled"`
	DeactivationDate    *time.Time `json:"deactivationDate"`
	// IsAiUseEnabled is whether the AI tools may be used for the account
	// (account.ai_tool_use_enabled, default true). Internal staff on an internal
	// portal only: a customer, and the customer portal's backend, never get it
	// (see GetProjectByID). Absent when not returned or not readable.
	IsAiUseEnabled *bool `json:"isAiUseEnabled,omitempty"`
	// OwnerEmail/TechnicalOwnerEmail are the account's owning and technical
	// contacts. They sit on the account rather than the project, matching
	// Ballerina's ProjectResponse.account and the portal's ProjectDetailsAccount.
	OwnerEmail          *string `json:"ownerEmail"`
	TechnicalOwnerEmail *string `json:"technicalOwnerEmail"`
	// IsPartner is whether this project's linked account is itself a partner organization.
	// Postgres derives it from account.classification = 'Partner'. Mirrors AccountView.IsPartner.
	IsPartner *bool `json:"isPartner"`
}

// ProjectClosureFields groups the closure-tracking fields
// shared by ProjectDetailsView and ProjectView, so the two don't drift when a
// closure field is added or renamed. Embedded anonymously; encoding/json
// promotes its fields to the parent's JSON object, so the wire shape is
// unaffected.
type ProjectClosureFields struct {
	// ClosureState is the project's closure/access state (project.wso2_closure_state,
	// migration 0014).
	ClosureState *string `json:"closureState"`
	// EndDateClosureState reflects the closure state driven by the project's end date.
	EndDateClosureState *string `json:"endDateClosureState"`
	// InvoiceDueDateClosureState reflects the closure state driven by the invoice due date.
	InvoiceDueDateClosureState *string `json:"invoiceDueDateClosureState"`
	// ComplianceViolationClosureState reflects the closure state driven by a compliance violation.
	ComplianceViolationClosureState *string `json:"complianceViolationClosureState"`
	// ComplianceViolationDate is the date (yyyy-MM-dd) a compliance violation was recorded, if any.
	ComplianceViolationDate *string `json:"complianceViolationDate"`
	// SuspensionProcessState is a free-form JSON object tracking per-dimension
	// Account Closure Process (ACP) suspension-process state (event type + action
	// results, e.g. per the "based_on_subscription_end_date"/"based_on_due_invoices"/
	// "based_on_compliance" keys). This layer does not interpret, validate, or
	// impose any schema on its contents: it is passed through opaquely as
	// written. Stored in project.suspension_process_state on Postgres data
	// sources and written by PATCH /projects/{id}.
	SuspensionProcessState json.RawMessage `json:"suspensionProcessState"`
	// SuspensionProcessOverridden is the CSM-owned "suspension process
	// overridden" flag (project.suspension_process_overridden, migration 0281).
	// When true the automatic Account Closure Process must not evaluate the
	// project. Always present, false by default. Writable on Postgres data
	// sources via PATCH /projects/{id} (ProjectUpdateRequest); always false on
	// data sources that carry no such field.
	SuspensionProcessOverridden bool `json:"suspensionProcessOverridden"`
}

// ProjectDetailsView is the enriched response shape for GET /projects/{id}.
// It embeds the linked account and uses createdOn/updatedOn for consistency
// with the ProjectView search result.
// ProjectEngagementFields carries a project's query/onboarding entitlement
// balances and onboarding milestones.
//
// Grouped and embedded like ProjectClosureFields so the JSON stays flat. Every
// field is a pointer: ServiceNow may omit any of them, and a nil balance ("not
// tracked for this project") is a different fact from a zero one ("tracked, none
// remaining") — a customer seeing 0 of 0 hours is not the same as seeing nothing.
type ProjectEngagementFields struct {
	TotalQueryHours          *float64   `json:"totalQueryHours"`
	ConsumedQueryHours       *float64   `json:"consumedQueryHours"`
	RemainingQueryHours      *float64   `json:"remainingQueryHours"`
	TotalOnboardingHours     *float64   `json:"totalOnboardingHours"`
	ConsumedOnboardingHours  *float64   `json:"consumedOnboardingHours"`
	RemainingOnboardingHours *float64   `json:"remainingOnboardingHours"`
	GoLiveDate               *time.Time `json:"goLiveDate"`
	GoLivePlanDate           *time.Time `json:"goLivePlanDate"`
	OnboardingExpiryDate     *time.Time `json:"onboardingExpiryDate"`
	// OnboardingStartDate is populated on Postgres data sources only (nil
	// elsewhere).
	OnboardingStartDate *time.Time `json:"onboardingStartDate"`
	// ProductionReadinessCompletionDate is populated on Postgres data sources
	// only (nil elsewhere).
	ProductionReadinessCompletionDate *time.Time `json:"productionReadinessCompletionDate"`
	OnboardingStatus                  *string    `json:"onboardingStatus"`
}

type ProjectDetailsView struct {
	ID               string            `json:"id"`
	Account          ProjectAccountRef `json:"account"`
	SfID             string            `json:"sfId"`
	Name             string            `json:"name"`
	Key              string            `json:"key"`
	SubscriptionType SubscriptionType  `json:"subscriptionType"`
	// StartDate/EndDate are pointers: ServiceNow may legitimately leave either
	// unset on a project, and a nil date must round-trip as JSON null rather
	// than a fabricated zero-value timestamp. Matches ProjectView's StartDate/
	// EndDate, and the other optional dates on this struct (GoLiveDate, etc.).
	StartDate *time.Time `json:"startDate"`
	EndDate   *time.Time `json:"endDate"`
	CreatedOn time.Time  `json:"createdOn"`
	UpdatedOn time.Time  `json:"updatedOn"`
	ProjectEngagementFields
	// HasSr is the backing data source's own precomputed answer to whether
	// this project is eligible to raise service requests.
	HasSr bool `json:"hasSr"`
	ProjectClosureFields
	// OnboardingOwner is the person assigned to run this project's
	// onboarding. Nil when no owner is assigned — most projects, since only
	// onboarding-enabled projects have one. Populated by every data source.
	OnboardingOwner *PersonRef `json:"onboardingOwner"`
	// OnboardingPackagePrice is what the customer paid for the project's
	// onboarding (the total price of its "WSO2 Onboarding Services" opportunity
	// line). Internal callers only: it is nil for a customer, and for a project
	// with no priced onboarding line. The amount is in USD (Salesforce converts
	// it when the line is synced). Postgres data sources only; nil on ServiceNow.
	OnboardingPackagePrice *float64 `json:"onboardingPackagePrice"`
	// VerificationEnabled gates the Pending Verification feature for this
	// project -- see domain.Project.VerificationEnabled's own doc comment.
	VerificationEnabled bool `json:"verificationEnabled"`
}

// ProjectUpdateRequest is the input for PATCH /projects/{id}. All fields are
// optional; at least one must be provided. On every data source,
// ClosureState is normally derived automatically from the three closure
// sub-state fields below by a business rule (ServiceNow's own rule on that
// data source, the identical rule re-applied in Postgres via
// wso2ClosureStateRule) — setting one of those and re-fetching the project
// is how a caller observes the resulting overall status.
//
// ClosureState itself is additionally a direct, Postgres-only override (no
// ServiceNow equivalent — see hasSNMirrorableProjectFields): an admin may set
// it straight to one of wso2_closure_state_enum's five values, bypassing the
// derivation rule entirely. This is a deliberately simple mechanism with one
// documented caveat, not hidden: a later PATCH that touches any of the three
// sub-state fields recomputes the overall state from them again, silently
// overwriting a manual override with no memory that one was ever set. Fine-
// grained "admin only" enforcement for this field lives in the BFF
// (apps/csm-portal/backend), not here — this service only authorizes the
// caller against the project itself, the same as every other field on this
// request.
//
// VerificationEnabled is likewise Postgres data source only — no ServiceNow
// equivalent — and combines freely with every other field here (no
// exclusivity rule), the same as ClosureState.
//
// SuspensionProcessOverridden is Postgres data source only as well (rejected
// on the legacy data source, which has no such field) and combines freely with
// every other field. Setting it touches no closure state, no
// suspension_process_state and recomputes nothing; it only stamps
// updated_by/updated_on like every other field. As for closureState,
// fine-grained "admin only" enforcement lives in the BFF, not here.
type ProjectUpdateRequest struct {
	HasAgent                        *bool           `json:"hasAgent,omitempty"`
	HasKbReferences                 *bool           `json:"hasKbReferences,omitempty"`
	VerificationEnabled             *bool           `json:"verificationEnabled,omitempty"`
	EndDateClosureState             *string         `json:"endDateClosureState,omitempty"`
	InvoiceDueDateClosureState      *string         `json:"invoiceDueDateClosureState,omitempty"`
	ComplianceViolationClosureState *string         `json:"complianceViolationClosureState,omitempty"`
	SuspensionProcessState          json.RawMessage `json:"suspensionProcessState,omitempty"`
	// ClosureState directly overrides project.wso2_closure_state (Postgres
	// data sources only — see this struct's own doc comment). One of
	// "OPEN"/"READ_ONLY"/"CLOSED"/"RESTRICTED"/"SUSPENDED", case-insensitive
	// and tolerant of spaces (normalized the same way the three sub-state
	// fields above already are).
	ClosureState *string `json:"closureState,omitempty"`
	// SuspensionProcessOverridden sets project.suspension_process_overridden
	// (Postgres data sources only; rejected on the legacy data source). Only a
	// boolean true or false changes it; null and omitted both leave it
	// unchanged. When true, the automatic Account Closure Process never
	// evaluates the project.
	SuspensionProcessOverridden *bool `json:"suspensionProcessOverridden,omitempty"`
	// OnboardingStatus sets the project's onboarding status. Accepts the labels
	// reads return ("Not-Started", "In-Progress", "On-Hold", "Completed",
	// "Cancelled", "Expired", "Not-Applicable"), ignoring case, hyphens,
	// underscores and spaces.
	OnboardingStatus *string `json:"onboardingStatus,omitempty"`
	// OnboardingOwner sets the project's onboarding owner to this user id.
	// Must be an active internal user. Clearing the owner is not supported:
	// null and omitted both leave it unchanged.
	OnboardingOwner *string `json:"onboardingOwner,omitempty"`
	// OnboardingStartDate, OnboardingGoLivePlanDate, OnboardingGoLiveDate,
	// OnboardingExpiryDate and OnboardingProductionReadinessCompletionDate set
	// the project's onboarding dates, as "YYYY-MM-DD"
	// (Postgres data sources only; rejected on the legacy data source). A
	// malformed date is a 400, as is any other date earlier than the (supplied
	// or stored) start date. Clearing a date is not
	// supported: null and omitted both leave it unchanged.
	OnboardingStartDate                         *string `json:"onboardingStartDate,omitempty"`
	OnboardingGoLivePlanDate                    *string `json:"onboardingGoLivePlanDate,omitempty"`
	OnboardingGoLiveDate                        *string `json:"onboardingGoLiveDate,omitempty"`
	OnboardingExpiryDate                        *string `json:"onboardingExpiryDate,omitempty"`
	OnboardingProductionReadinessCompletionDate *string `json:"onboardingProductionReadinessCompletionDate,omitempty"`
}

// ProjectUpdateResponse is the result of a project update operation.
type ProjectUpdateResponse struct {
	Message string              `json:"message"`
	Project ProjectUpdateResult `json:"project"`
}

// ProjectUpdateResult is the updated project's metadata, including the
// closure state as recomputed by ServiceNow after the update.
type ProjectUpdateResult struct {
	ID                              string          `json:"id"`
	UpdatedBy                       string          `json:"updatedBy"`
	UpdatedOn                       time.Time       `json:"updatedOn"`
	ClosureState                    *string         `json:"closureState"`
	EndDateClosureState             *string         `json:"endDateClosureState"`
	InvoiceDueDateClosureState      *string         `json:"invoiceDueDateClosureState"`
	ComplianceViolationClosureState *string         `json:"complianceViolationClosureState"`
	SuspensionProcessState          json.RawMessage `json:"suspensionProcessState"`
	VerificationEnabled             *bool           `json:"verificationEnabled,omitempty"`
	// SuspensionProcessOverridden is populated on Postgres data sources only.
	SuspensionProcessOverridden *bool `json:"suspensionProcessOverridden,omitempty"`
	// OnboardingStatus, OnboardingOwner and the onboarding dates are populated
	// on Postgres data sources only.
	OnboardingStatus *string    `json:"onboardingStatus,omitempty"`
	OnboardingOwner  *PersonRef `json:"onboardingOwner,omitempty"`
	// The onboarding dates are named as the project read names them
	// (goLiveDate, goLivePlanDate, onboardingExpiryDate).
	OnboardingStartDate               *time.Time `json:"onboardingStartDate,omitempty"`
	GoLivePlanDate                    *time.Time `json:"goLivePlanDate,omitempty"`
	GoLiveDate                        *time.Time `json:"goLiveDate,omitempty"`
	OnboardingExpiryDate              *time.Time `json:"onboardingExpiryDate,omitempty"`
	ProductionReadinessCompletionDate *time.Time `json:"productionReadinessCompletionDate,omitempty"`
}

// ProjectConsumptionStatus represents the product consumption state and keys for a project.
type ProjectConsumptionStatus struct {
	Status             int     `json:"status"`
	ApplicationID      *string `json:"applicationId,omitempty"`
	Name               *string `json:"name,omitempty"`
	Description        *string `json:"description,omitempty"`
	ConsumerKey        *string `json:"consumerKey,omitempty"`
	ConsumerSecret     *string `json:"consumerSecret,omitempty"`
	PrimarySecretKey   *string `json:"primarySecretKey,omitempty"`
	SecondarySecretKey *string `json:"secondarySecretKey,omitempty"`
	LicenseSecrets     *string `json:"licenseSecrets,omitempty"`
}

// ProjectConsumptionUpdateRequest holds the fields updated during the subscription/licensing lifecycle.
type ProjectConsumptionUpdateRequest struct {
	Status             int     `json:"status"`
	ApplicationID      *string `json:"applicationId,omitempty"`
	ConsumerKey        *string `json:"consumerKey,omitempty"`
	ConsumerSecret     *string `json:"consumerSecret,omitempty"`
	PrimarySecretKey   *string `json:"primarySecretKey,omitempty"`
	SecondarySecretKey *string `json:"secondarySecretKey,omitempty"`
	LicenseSecrets     *string `json:"licenseSecrets,omitempty"`
}

// SearchProjectsRequest is the input for a project search operation.
// SearchQuery is matched case-insensitively against name, key, and subscription_type.
type SearchProjectsRequest struct {
	Pagination  Pagination `json:"pagination"`
	SearchQuery string     `json:"searchQuery"`
	// ClosureStatus filters by overall closure state: Open, Suspended or Restricted.
	ClosureStatus string `json:"closureStatus"`
	// EndDateFrom filters projects with an end date on or after this date
	// (yyyy-MM-dd).
	EndDateFrom string `json:"endDateFrom"`
	// EndDateTo filters projects with an end date on or before this date
	// (yyyy-MM-dd).
	EndDateTo string `json:"endDateTo"`
	// SortBy is the field to sort results by: "endDate" on every data source;
	// "goLivePlanDate", "goLiveDate", "onboardingExpiryDate" and
	// "productionReadinessCompletionDate" and "licenseDownloadedOn" (when the
	// licence file was last generated) on Postgres data sources only (nulls
	// last).
	SortBy string `json:"sortBy"`
	// SortOrder is the sort direction ("asc" or "desc").
	SortOrder string `json:"sortOrder"`
	// AccountID filters to projects belonging to this account. Platform
	// UUID, applied directly against project.account_id (project_repo.go).
	AccountID string `json:"accountId"`
	// OnboardingStatus filters to projects whose onboarding status is one of
	// the given values.
	OnboardingStatus []string `json:"onboardingStatus"`
	// ArrTodayGte filters to projects whose linked account's current ARR is
	// greater than or equal to this value. Not supported: returns 400.
	ArrTodayGte string `json:"arrTodayGte"`
	// SubRegion filters to projects whose linked account is in this sub-region.
	SubRegion string `json:"subRegion"`
	// Regions keeps projects whose linked account's region is any of the
	// given values, exact but case-insensitive. A project with no account,
	// or an account with no region, matches none. Postgres data sources only;
	// rejected on the legacy data source.
	Regions []string `json:"regions,omitempty"`
	// OnboardingOwnerIDs keeps projects whose onboarding owner
	// (OnboardingOwner) is any of the given platform user UUIDs. A project
	// with no owner matches none. Postgres data sources only; rejected on the
	// legacy data source.
	OnboardingOwnerIDs []string `json:"onboardingOwnerIds,omitempty"`
	// OnboardingOwnerEmails keeps projects whose onboarding owner's email is
	// any of the given addresses, case-insensitive, for a caller that knows
	// the person but not their id. ANDed with OnboardingOwnerIDs when both are
	// set. Postgres data sources only; rejected on the legacy data source.
	OnboardingOwnerEmails []string `json:"onboardingOwnerEmails,omitempty"`
	// OnboardingOwnerTeamIDs keeps projects whose onboarding owner is a
	// current member (team_member) of any of these teams, by team id (the
	// Team Schedule's team id, as time cards' TeamIDs). A project with no
	// owner matches none. ANDed with the other owner filters. Postgres data
	// sources only; rejected on the legacy data source.
	OnboardingOwnerTeamIDs []string `json:"onboardingOwnerTeamIds,omitempty"`
	// ExcludeClosureStates filters out projects whose closure state (see
	// ProjectClosureFields.ClosureState — "Open"/"Suspended"/"Restricted") is
	// any of the given values, e.g. ["Restricted", "Suspended"]. Unlike
	// ClosureStatus above, this is applied as a SQL filter against the
	// project.wso2_closure_state column (case-insensitive -- see
	// project_repo.go's SearchProjects).
	ExcludeClosureStates []string `json:"excludeClosureStates,omitempty"`
	// ExcludeSubscriptionTypes filters out projects whose subscription type is
	// any of the given values, e.g. ["cloud_support", "cloud_evaluation_support"].
	// Applied as a real SQL filter against project_type.name (migrations 0031/0032,
	// joined via project.project_type_id) -- a project with no project_type_id set is
	// never excluded, same NULL-permissive semantics as ExcludeClosureStates (see
	// project_repo.go's SearchProjects).
	ExcludeSubscriptionTypes []SubscriptionType `json:"excludeSubscriptionTypes,omitempty"`
	// ExcludeProjectKeys filters out projects whose Key (see ProjectView.Key)
	// is any of the given values, e.g. ["APEXIA", "VERIDIAN"] — a caller-
	// supplied denylist by project key, unrelated to closure state or
	// subscription type. Applied as a real SQL filter against project.key.
	// Matching is exact and case-sensitive (project keys are opaque
	// identifiers, not display text).
	ExcludeProjectKeys []string `json:"excludeProjectKeys,omitempty"`
	// SfIDs restricts results to projects whose Salesforce id (ProjectView.SfID)
	// is any of the given values — the include-side counterpart of
	// ExcludeProjectKeys, for callers that hold Salesforce ids rather than
	// platform UUIDs. Matching is exact and case-sensitive. Applied as a real SQL
	// filter against project.sf_id.
	SfIDs []string `json:"sfIds,omitempty"`
	// ClosureStates is the include-side counterpart of ExcludeClosureStates:
	// keeps only projects whose closure state is any of the given values
	// ("Open"/"Suspended"/"Restricted"). Postgres data sources only; rejected
	// on the legacy data source. A project with no recorded closure state
	// matches none.
	ClosureStates []string `json:"closureStates,omitempty"`
	// SuspensionProcessOverridden keeps only projects whose
	// SuspensionProcessOverridden flag equals this value: true for projects the
	// automatic Account Closure Process must skip, false for the rest. Nil (field
	// absent) applies no filter. Postgres data sources only; rejected on the
	// legacy data source.
	SuspensionProcessOverridden *bool `json:"suspensionProcessOverridden,omitempty"`
	// The *From/*To fields below filter on the project's onboarding dates, as
	// inclusive yyyy-MM-dd bounds; a project with no such date never matches a
	// bound, and From must not be after To. Postgres data sources only;
	// rejected on the legacy data source.
	OnboardingStartDateFrom               string `json:"onboardingStartDateFrom"`
	OnboardingStartDateTo                 string `json:"onboardingStartDateTo"`
	GoLivePlanDateFrom                    string `json:"goLivePlanDateFrom"`
	GoLivePlanDateTo                      string `json:"goLivePlanDateTo"`
	GoLiveDateFrom                        string `json:"goLiveDateFrom"`
	GoLiveDateTo                          string `json:"goLiveDateTo"`
	OnboardingExpiryDateFrom              string `json:"onboardingExpiryDateFrom"`
	OnboardingExpiryDateTo                string `json:"onboardingExpiryDateTo"`
	ProductionReadinessCompletionDateFrom string `json:"productionReadinessCompletionDateFrom"`
	ProductionReadinessCompletionDateTo   string `json:"productionReadinessCompletionDateTo"`
	// LicenseDownloaded keeps projects whose licence (tracking) file has been
	// generated (true: project.consumption_tracking_file_generated_on is set)
	// or never was (false). Nil applies no filter; false cannot be combined
	// with a LicenseDownloadedFrom/To window (a project with no download time
	// has no date to be in it). Internal callers only; Postgres data sources
	// only, rejected on the legacy data source.
	LicenseDownloaded *bool `json:"licenseDownloaded,omitempty"`
	// LicenseDownloadedFrom/To bound the day the licence file was generated,
	// as inclusive yyyy-MM-dd UTC days; a project with no download time never
	// matches a bound, and From must not be after To. Same restrictions as
	// LicenseDownloaded.
	LicenseDownloadedFrom string `json:"licenseDownloadedFrom,omitempty"`
	LicenseDownloadedTo   string `json:"licenseDownloadedTo,omitempty"`
	// UsagePublished keeps projects that have published usage data (true: at
	// least one daily_usage_summary row for one of its nodes) or have none
	// (false), counting only rows inside UsagePublishedFrom/To and of
	// UsageSource when those are set. Setting a window or a source without it
	// reads as true. A node belongs to a project by its reported project key
	// (deployment_node.project_key). Same restrictions as LicenseDownloaded.
	UsagePublished *bool `json:"usagePublished,omitempty"`
	// UsagePublishedFrom/To bound the summary_date (UTC day) of the usage rows
	// that count, inclusive yyyy-MM-dd; From must not be after To.
	UsagePublishedFrom string `json:"usagePublishedFrom,omitempty"`
	UsagePublishedTo   string `json:"usagePublishedTo,omitempty"`
	// UsageSource limits the usage rows that count to one supply tag:
	// UsageSourceAPICall (reported live) or UsageSourceFileUpload (an uploaded
	// offline report).
	UsageSource string `json:"usageSource,omitempty"`
}

// Values of SearchProjectsRequest.UsageSource, the daily_usage_summary
// data_source tags.
const (
	UsageSourceAPICall    = "API_CALL"
	UsageSourceFileUpload = "FILE_UPLOAD"
)

// Project aggregate groupings (AggregateProjectsRequest.GroupBy).
const (
	ProjectGroupByOnboardingOwner  = "onboardingOwner"
	ProjectGroupByOnboardingStatus = "onboardingStatus"
	ProjectGroupByRegion           = "region"
	// ProjectGroupByLicenseDownloaded splits the projects into up to two
	// buckets, keys "true" (licence downloaded) and "false" (not); a bucket with
	// no projects is absent. It takes no LicenseDownloaded or LicenseDownloadedFrom/To
	// filter (400): the grouping already splits the projects by it, and a "not
	// downloaded" group inside a download window would mean "never, or outside
	// it", which no search reproduces. Internal callers only.
	ProjectGroupByLicenseDownloaded = "licenseDownloaded"
	// ProjectGroupByUsagePublished splits the projects into up to two buckets,
	// keys "true" and "false", by whether they have published usage within the
	// request's own UsagePublishedFrom/To window and UsageSource, which define
	// the buckets instead of narrowing the projects counted (so a window never
	// hides the "false" bucket; a bucket's own filter, UsagePublished true or
	// false plus the same window, opens it). It takes no UsagePublished filter
	// (400). Internal callers only.
	ProjectGroupByUsagePublished = "usagePublished"
)

// AggregateProjectsRequest is the input for POST /projects/aggregate: the
// projects POST /projects/search would match for Filters, counted per
// GroupBy value. Filters' pagination and sort are not used. A project with
// no value for the grouping (no owner, status or region) counts in
// AggregateResponse.OthersCount, never in a bucket. Postgres data sources only.
type AggregateProjectsRequest struct {
	Filters SearchProjectsRequest `json:"filters"`
	// GroupBy is one of the ProjectGroupBy* values.
	GroupBy string `json:"groupBy"`
	// MaxGroups caps the buckets returned (largest first); the rest fold into
	// OthersCount. Optional, default 10, at most 50.
	MaxGroups int `json:"maxGroups,omitempty"`
}

// ProjectSearchAccountRef is the account reference embedded in a project
// search result. Richer than EntityRef — which is reused across many
// unrelated non-account references elsewhere in this file — because the
// onboarding-scoped dashboard queries need the account's region, sub-region,
// and current ARR alongside the plain id/name every project search already
// returned. Mirrors the account fields ProjectAccountRef already carries for
// the single-project detail response; kept as its own type rather than
// reusing ProjectAccountRef directly because that type also carries
// detail-only fields (tier, agent/KB flags, owner emails) that have no place
// on a list row.
type ProjectSearchAccountRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Region/SubRegion/ArrToday are nil when no value is recorded.
	Region    *string `json:"region"`
	SubRegion *string `json:"subRegion"`
	ArrToday  *string `json:"arrToday"`
	// IsPartner is whether this project's linked account is itself a partner organization.
	// Mirrors ProjectAccountRef.IsPartner.
	IsPartner *bool `json:"isPartner"`
}

// ProjectView is the unified search result shape returned for all data sources.
// Both Postgres and ServiceNow responses are mapped to this type so callers
// receive the same fields regardless of which backend is active.
type ProjectView struct {
	ID               string           `json:"id"`
	Name             string           `json:"name"`
	Key              string           `json:"key"`
	SubscriptionType SubscriptionType `json:"subscriptionType"`
	// SfID is the project's Salesforce id, nil when none is recorded.
	SfID *string `json:"sfId"`
	// StartDate is the start of the project's current renewed period, and is nil
	// when the backing data source has no start date recorded for this project
	// (e.g. ServiceNow leaves it blank).
	StartDate *time.Time `json:"startDate"`
	// EndDate is nil when the backing data source has no end date recorded
	// for this project (e.g. ServiceNow leaves it blank).
	EndDate   *time.Time `json:"endDate"`
	CreatedOn time.Time  `json:"createdOn"`
	// ActiveCasesCount is a plain int, not a pointer: the portal's
	// ProjectListItem types it as a required number.
	ActiveCasesCount int `json:"activeCasesCount"`
	// Account is nil when the project has no linked account.
	Account *ProjectSearchAccountRef `json:"account"`
	ProjectClosureFields
	// OnboardingStatus is the project's onboarding status, nil when not
	// tracked for this project.
	OnboardingStatus *string `json:"onboardingStatus"`
	// OnboardingOwner is the person assigned to run this project's
	// onboarding. Nil when no owner is assigned — most projects, since only
	// onboarding-enabled projects have one.
	OnboardingOwner *PersonRef `json:"onboardingOwner"`
	// GoLiveDate mirrors ProjectDetailsView/ProjectEngagementFields' own
	// GoLiveDate (project.onboarding_go_live_date) -- nil when the project
	// hasn't gone live (or the date isn't tracked). Previously only
	// populated on GetProjectByID; added here so an account-scoped search
	// doesn't need one GetProjectByID call per project just to know this.
	GoLiveDate *time.Time `json:"goLiveDate"`
	// GoLivePlanDate, OnboardingExpiryDate, OnboardingStartDate and
	// ProductionReadinessCompletionDate are the project's other onboarding
	// dates, as on ProjectDetailsView. Populated on Postgres data sources
	// only; the legacy data source's project search carries none of them (nil).
	GoLivePlanDate                    *time.Time `json:"goLivePlanDate"`
	OnboardingExpiryDate              *time.Time `json:"onboardingExpiryDate"`
	OnboardingStartDate               *time.Time `json:"onboardingStartDate"`
	ProductionReadinessCompletionDate *time.Time `json:"productionReadinessCompletionDate"`
	// VerificationEnabled mirrors ProjectDetailsView's own field of the same
	// name -- see domain.Project.VerificationEnabled's own doc comment.
	// Previously selected by SearchProjects into the internal Project
	// handoff type but dropped in this view's own mapping, so a search
	// result could never tell a caller whether Pending Verification was on
	// for a project without a separate GetProjectByID call.
	VerificationEnabled bool `json:"verificationEnabled"`
	// LicenseDownloadedOn is the recorded time the project's licence (tracking)
	// file was generated (see Project.LicenseDownloadedOn), so a list filtered
	// by licence download can show the day. Set only for an internal caller on a
	// Postgres data source, and absent (not null) for anyone else and for a
	// project with none recorded: product-consumption data is internal, like the
	// licence download filters.
	LicenseDownloadedOn *time.Time `json:"licenseDownloadedOn,omitempty"`
}

// SearchProjectsResponse is the paginated result of a project search.
type SearchProjectsResponse struct {
	Projects []ProjectView `json:"projects"`
	Total    int           `json:"total"`
	Limit    int           `json:"limit"`
	Offset   int           `json:"offset"`
	HasMore  bool          `json:"hasMore"`
}

// --- opportunities, invoices, project-opportunity links ---
//
// Sourced from ServiceNow's Salesforce-sync tables (u_sf_opportunity, u_sf_invoice,
// u_sf_link_opportunity), or on Postgres from sf_opportunity, sf_invoice and
// sf_opportunity_link. Read-only: no write path is exposed for any of them.

// Opportunity is a sales opportunity, optionally linked to an account.
// Every field but ID is nilable: ServiceNow can omit any of them entirely for a
// sparsely-populated row.
type Opportunity struct {
	ID   string  `json:"id"`
	Name *string `json:"name"`
	// Account is the opportunity's linked account, nil when absent.
	Account            *EntityRef `json:"account"`
	EulaVersion        *string    `json:"eulaVersion"`
	EulaVersionDecimal *string    `json:"eulaVersionDecimal"`
	// Stage is the opportunity's sales stage (e.g. "50 - Closed Won"), nil when absent.
	Stage *string `json:"stage"`
	// SfID is the Salesforce Opportunity Id (sf_opportunity.sf_id), nil when not
	// linked.
	SfID *string `json:"sfId"`
}

// SearchOpportunitiesRequest is the input for searching opportunities.
type SearchOpportunitiesRequest struct {
	Pagination Pagination `json:"pagination"`
	// AccountID filters to opportunities linked to this account. Platform UUID, converted to
	// the backing data source's internal id before dispatch.
	AccountID string `json:"accountId"`
}

// SearchOpportunitiesResponse is the paginated result of an opportunity search.
type SearchOpportunitiesResponse struct {
	Opportunities []Opportunity `json:"opportunities"`
	Total         int           `json:"total"`
	Limit         int           `json:"limit"`
	Offset        int           `json:"offset"`
	HasMore       bool          `json:"hasMore"`
}

// Invoice is a billing invoice, optionally linked to an opportunity.
// Every field but ID is nilable: ServiceNow can omit any of them entirely for a
// sparsely-populated row.
type Invoice struct {
	ID             string  `json:"id"`
	Name           *string `json:"name"`
	InvoicedAmount *string `json:"invoicedAmount"`
	// InvoiceDate is a date-only value (YYYY-MM-DD), matching openapi.yaml's `format: date`.
	InvoiceDate *string `json:"invoiceDate"`
	// InvoicedPaidDate is the date the invoice was paid, nil if unpaid or not tracked.
	InvoicedPaidDate *string `json:"invoicedPaidDate"`
	InvoicedDueDate  *string `json:"invoicedDueDate"`
	// InvoiceOriginalDueDate is the invoice's original due date before any extension
	// (ServiceNow `u_original_invoice_due_date`).
	InvoiceOriginalDueDate *string `json:"invoiceOriginalDueDate"`
	// Opportunity is the invoice's linked opportunity, nil when absent.
	Opportunity *EntityRef `json:"opportunity"`
	// Classification is a short code (e.g. "CL"), nil when not set.
	Classification *string `json:"classification"`
	// SfID is the Salesforce record id for this invoice, nil when not linked.
	SfID *string `json:"sfId"`
}

// SearchInvoicesRequest is the input for searching invoices.
type SearchInvoicesRequest struct {
	Pagination Pagination `json:"pagination"`
	// OpportunityID filters to invoices linked to this opportunity. Platform UUID, converted
	// to the backing data source's internal id before dispatch.
	OpportunityID string `json:"opportunityId"`
}

// SearchInvoicesResponse is the paginated result of an invoice search.
type SearchInvoicesResponse struct {
	Invoices []Invoice `json:"invoices"`
	Total    int       `json:"total"`
	Limit    int       `json:"limit"`
	Offset   int       `json:"offset"`
	HasMore  bool      `json:"hasMore"`
}

// ProjectOpportunityLink links a project to an opportunity. A
// project may have more than one linked opportunity -- one row per link. Every field but ID
// is nilable: ServiceNow can omit either reference entirely for a sparsely-populated row.
type ProjectOpportunityLink struct {
	ID          string     `json:"id"`
	Project     *EntityRef `json:"project"`
	Opportunity *EntityRef `json:"opportunity"`
	// SfID is the Salesforce Linked_Opportunity__c Id (sf_opportunity_link.link_sf_id),
	// nil when not linked.
	SfID *string `json:"sfId"`
}

// SearchProjectOpportunityLinksRequest is the input for searching project-opportunity links.
// At least one of ProjectID/OpportunityID should be supplied by
// the caller; an entirely unfiltered search is allowed but returns every link row.
type SearchProjectOpportunityLinksRequest struct {
	Pagination Pagination `json:"pagination"`
	// ProjectID filters to links for this project. Platform UUID, converted to the backing
	// data source's internal id before dispatch.
	ProjectID string `json:"projectId"`
	// OpportunityID filters to links for this opportunity. Platform UUID, converted to the
	// backing data source's internal id before dispatch.
	OpportunityID string `json:"opportunityId"`
}

// SearchProjectOpportunityLinksResponse is the paginated result of a project-opportunity
// link search.
type SearchProjectOpportunityLinksResponse struct {
	Links   []ProjectOpportunityLink `json:"links"`
	Total   int                      `json:"total"`
	Limit   int                      `json:"limit"`
	Offset  int                      `json:"offset"`
	HasMore bool                     `json:"hasMore"`
}

// --- project metadata/stats ---

// ChoiceListItem is one available option for a ServiceNow choice-list field —
// used in metadata responses that enumerate the valid values for a field
// (e.g. case states, severities) rather than classify a single record, and in
// stats responses that report a count per option.
type ChoiceListItem struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Count *int   `json:"count,omitempty"`
}

// ReferenceTableItem is a reference to a row in another ServiceNow table,
// used in metadata/stats responses (e.g. case types) — richer than EntityRef:
// adds an optional record number, WSO2-internal ID, and per-item count.
type ReferenceTableItem struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	Number     *string `json:"number,omitempty"`
	InternalID *string `json:"internalId,omitempty"`
	Count      *int    `json:"count,omitempty"`
	// Abbreviation is the short reference name (e.g. "APIM" for "API Manager"),
	// present when the backing record carries one.
	Abbreviation *string `json:"abbreviation,omitempty"`
}

// ProjectFeatures is the feature-access configuration for a project.
type ProjectFeatures struct {
	ProjectType                    ReferenceTableItem `json:"projectType"`
	AcceptedSeverityValues         []ChoiceListItem   `json:"acceptedSeverityValues"`
	HasServiceRequestWriteAccess   bool               `json:"hasServiceRequestWriteAccess"`
	HasServiceRequestReadAccess    bool               `json:"hasServiceRequestReadAccess"`
	HasSraWriteAccess              bool               `json:"hasSraWriteAccess"`
	HasSraReadAccess               bool               `json:"hasSraReadAccess"`
	HasChangeRequestReadAccess     bool               `json:"hasChangeRequestReadAccess"`
	HasEngagementsReadAccess       bool               `json:"hasEngagementsReadAccess"`
	HasUpdatesReadAccess           bool               `json:"hasUpdatesReadAccess"`
	HasTimeLogsReadAccess          bool               `json:"hasTimeLogsReadAccess"`
	HasDeploymentWriteAccess       bool               `json:"hasDeploymentWriteAccess"`
	HasDeploymentReadAccess        bool               `json:"hasDeploymentReadAccess"`
	HasComponentAnalysisReadAccess bool               `json:"hasComponentAnalysisReadAccess"`
	HasUsageMetricsReadAccess      bool               `json:"hasUsageMetricsReadAccess"`
	// DefaultCaseProductCategories/SrProductCategories are plain strings, not a
	// named Go enum type, matching this file's convention for enum-like fields.
	DefaultCaseProductCategories []string `json:"defaultCaseProductCategories,omitempty"`
	SrProductCategories          []string `json:"srProductCategories,omitempty"`
}

// ProjectMetadataResponse is the response for GET /projects/{id}/metadata —
// reference data (choice lists, feature flags) for building the project's UI,
// not project-specific field values.
type ProjectMetadataResponse struct {
	CaseStates                  []ChoiceListItem     `json:"caseStates"`
	CallRequestStates           []ChoiceListItem     `json:"callRequestStates"`
	ChangeRequestStates         []ChoiceListItem     `json:"changeRequestStates"`
	ConversationStates          []ChoiceListItem     `json:"conversationStates"`
	TimeCardStates              []ChoiceListItem     `json:"timeCardStates"`
	ChangeRequestImpacts        []ChoiceListItem     `json:"changeRequestImpacts"`
	Severities                  []ChoiceListItem     `json:"severities"`
	SeverityBasedAllocationTime map[string]int       `json:"severityBasedAllocationTime"`
	IssueTypes                  []ChoiceListItem     `json:"issueTypes"`
	DeploymentTypes             []ChoiceListItem     `json:"deploymentTypes"`
	CaseTypes                   []ReferenceTableItem `json:"caseTypes"`
	EngagementTypes             []ChoiceListItem     `json:"engagementTypes"`
	EngagementPaymentTypes      []ChoiceListItem     `json:"engagementPaymentTypes"`
	// ResolutionCodes/Causes back the resolution fields PATCH /cases/{id}
	// requires when closing (or proposing a solution for) a plain "case" --
	// see UpdateCase's own comment on that requirement. ID is the value to
	// send back on resolutionCode/cause; Label is a display string.
	ResolutionCodes []ChoiceListItem `json:"resolutionCodes"`
	Causes          []ChoiceListItem `json:"causes"`
	Features        ProjectFeatures  `json:"features"`
}

// ProjectStatsOutstandingCount groups the outstanding-work-item counts
// embedded in ProjectStatsResponse.
type ProjectStatsOutstandingCount struct {
	CaseCount           int `json:"caseCount"`
	ServiceRequestCount int `json:"serviceRequestCount"`
	EngagementCount     int `json:"engagementCount"`
	SraCount            int `json:"sraCount"`
	ChangeRequestCount  int `json:"changeRequestCount"`
	AnnouncementCount   int `json:"announcementCount"`
}

// ProjectStatsResponse is the response for GET /projects/{id}/stats.
type ProjectStatsResponse struct {
	TotalHours           float64                      `json:"totalHours"`
	BillableHours        float64                      `json:"billableHours"`
	SLAStatus            string                       `json:"slaStatus"`
	DeploymentCount      int                          `json:"deploymentCount"`
	DeployedProductCount int                          `json:"deployedProductCount"`
	InstanceCount        int                          `json:"instanceCount"`
	OutstandingCount     ProjectStatsOutstandingCount `json:"outstandingCount"`
}

// ResolvedCountBreakdown groups the resolved-count breakdown shared by case
// and change-request stats responses.
type ResolvedCountBreakdown struct {
	Total          int `json:"total"`
	CurrentMonth   int `json:"currentMonth"`
	PastThirtyDays int `json:"pastThirtyDays"`
}

// ProjectCaseStatsChangeRate groups the period-over-period change-rate
// figures embedded in ProjectCaseStatsResponse.
type ProjectCaseStatsChangeRate struct {
	ResolvedEngagements float64 `json:"resolvedEngagements"`
	AverageResponseTime float64 `json:"averageResponseTime"`
}

// CasesTrend is the severity breakdown for a single time-unit bucket in a
// case-count trend series.
type CasesTrend struct {
	Period     string           `json:"period"`
	Severities []ChoiceListItem `json:"severities"`
}

// ProjectCaseStatsRequest is the input for GET /projects/{id}/cases/stats.
type ProjectCaseStatsRequest struct {
	// CaseTypes is a plain string slice, not a named Go enum type, matching
	// this file's convention for enum-like fields.
	CaseTypes []string
	CreatedBy string
}

// ProjectCaseStatsResponse is the response for GET /projects/{id}/cases/stats.
type ProjectCaseStatsResponse struct {
	TotalCount                     int                        `json:"totalCount"`
	ActiveCount                    int                        `json:"activeCount"`
	OutstandingCount               int                        `json:"outstandingCount"`
	ActionRequiredCount            int                        `json:"actionRequiredCount"`
	AverageResponseTime            float64                    `json:"averageResponseTime"`
	ResolvedCount                  ResolvedCountBreakdown     `json:"resolvedCount"`
	ChangeRate                     ProjectCaseStatsChangeRate `json:"changeRate"`
	StateCount                     []ChoiceListItem           `json:"stateCount"`
	SeverityCount                  []ChoiceListItem           `json:"severityCount"`
	OutstandingSeverityCount       []ChoiceListItem           `json:"outstandingSeverityCount"`
	EngagementTypeCount            []ChoiceListItem           `json:"engagementTypeCount"`
	OutstandingEngagementTypeCount []ChoiceListItem           `json:"outstandingEngagementTypeCount"`
	CaseTypeCount                  []ReferenceTableItem       `json:"caseTypeCount"`
	CasesTrend                     []CasesTrend               `json:"casesTrend"`
}

// ProjectConversationStatsResponse is the response for GET /projects/{id}/conversations/stats.
type ProjectConversationStatsResponse struct {
	TotalCount  int              `json:"totalCount"`
	ActiveCount int              `json:"activeCount"`
	StateCount  []ChoiceListItem `json:"stateCount"`
	// ResolvedPastThirtyDays is the number of conversations in the Resolved
	// state that were last updated in the past 30 days: a conversation has no
	// resolved-on column, so the last update stands in for it (a resolved chat
	// is rarely touched again). Present on the Postgres data source only; absent
	// on ServiceNow, whose callers then fall back to the Resolved entry of
	// StateCount, which is not limited to any period.
	ResolvedPastThirtyDays *int `json:"resolvedPastThirtyDays,omitempty"`
}

// ProjectDeploymentStatsResponse is the response for GET /projects/{id}/deployments/stats.
type ProjectDeploymentStatsResponse struct {
	TotalCount       int     `json:"totalCount"`
	LastDeploymentOn *string `json:"lastDeploymentOn"`
}

// ProjectTimeCardStatsResponse is the response for GET /projects/{id}/time-cards/stats.
type ProjectTimeCardStatsResponse struct {
	TotalHours       float64 `json:"totalHours"`
	BillableHours    float64 `json:"billableHours"`
	NonBillableHours float64 `json:"nonBillableHours"`
}

// ProjectTimeCardReportProject identifies the project a time-card report is for.
type ProjectTimeCardReportProject struct {
	ID   string  `json:"id"`
	Key  string  `json:"key"`
	Name *string `json:"name"`
}

// ProjectTimeCardReportTotals is the project-wide sum of a time-card report's
// per-case rows. All figures are minutes.
type ProjectTimeCardReportTotals struct {
	TotalMinutes       int `json:"totalMinutes"`
	BillableMinutes    int `json:"billableMinutes"`
	NonBillableMinutes int `json:"nonBillableMinutes"`
	PatchingMinutes    int `json:"patchingMinutes"`
}

// ProjectTimeCardReportCase is one case's row in a time-card report. All
// figures are minutes.
type ProjectTimeCardReportCase struct {
	CaseID             string  `json:"caseId"`
	CaseNumber         string  `json:"caseNumber"`
	ExternalCaseID     *string `json:"externalCaseId"`
	CaseType           *string `json:"caseType"`
	TotalMinutes       int     `json:"totalMinutes"`
	BillableMinutes    int     `json:"billableMinutes"`
	NonBillableMinutes int     `json:"nonBillableMinutes"`
	PatchingMinutes    int     `json:"patchingMinutes"`
}

// ProjectTimeCardReportResponse is the response for GET /projects/{id}/time-cards/report.
type ProjectTimeCardReportResponse struct {
	Project ProjectTimeCardReportProject `json:"project"`
	From    string                       `json:"from"`
	To      string                       `json:"to"`
	Totals  ProjectTimeCardReportTotals  `json:"totals"`
	Cases   []ProjectTimeCardReportCase  `json:"cases"`
}

// ProjectChangeRequestStatsResponse is the response for GET /projects/{id}/change-requests/stats.
type ProjectChangeRequestStatsResponse struct {
	TotalCount          int                    `json:"totalCount"`
	ActiveCount         int                    `json:"activeCount"`
	OutstandingCount    int                    `json:"outstandingCount"`
	ActionRequiredCount int                    `json:"actionRequiredCount"`
	StateCount          []ChoiceListItem       `json:"stateCount"`
	ResolvedCount       ResolvedCountBreakdown `json:"resolvedCount"`
}

// ProductClass classifies a product as standalone software, a managed service or an internal application.
type ProductClass string

const (
	// ProductClassSoftware identifies installable or deployable software products.
	ProductClassSoftware ProductClass = "software"
	// ProductClassService identifies managed-service or SaaS products.
	ProductClassService ProductClass = "service"
	// ProductClassInternalApp identifies products that are internal applications.
	// They have no product versions.
	ProductClassInternalApp ProductClass = "internal_app"
)

// Product represents a WSO2 product entry as stored in the database.
type Product struct {
	ID        string       `json:"id"`
	Name      string       `json:"name"`
	Class     ProductClass `json:"class"`
	CreatedOn time.Time    `json:"createdOn"`
	UpdatedOn time.Time    `json:"updatedOn"`

	// Product catalogue fields (migration 0270 onward). unit, businessUnit
	// and manufacturer are the lowercase enum values.
	Code         *string `json:"code"`
	Unit         *string `json:"unit"`
	BusinessUnit *string `json:"businessUnit"`
	Manufacturer *string `json:"manufacturer"`
	Description  *string `json:"description"`
	// VersionCount is the live (not retired) versions, RetiredVersionCount the
	// retired ones, ActiveVersionCount the live ones not discontinued.
	VersionCount        int `json:"versionCount"`
	RetiredVersionCount int `json:"retiredVersionCount"`
	ActiveVersionCount  int `json:"activeVersionCount"`
}

// SearchProductsRequest is the input for a product search operation.
// SearchQuery is matched case-insensitively against name. Class optionally
// restricts results to a single product class; the set of accepted values
// and the default applied when it is empty are set by the product service.
// Classes optionally restricts results to any of several product classes; it
// is applied in the query before pagination, so Total counts the filtered
// set. When both Class and Classes are set a product must satisfy both.
type SearchProductsRequest struct {
	Pagination  Pagination `json:"pagination"`
	SearchQuery string     `json:"searchQuery"`
	Class       string     `json:"class"`
	Classes     []string   `json:"classes,omitempty"`
}

// SearchProductsResponse is the paginated result of a product search.
// HasMore is true when additional pages are available beyond the current offset.
type SearchProductsResponse struct {
	Products []Product `json:"products"`
	Total    int       `json:"total"`
	Limit    int       `json:"limit"`
	Offset   int       `json:"offset"`
	HasMore  bool      `json:"hasMore"`
}

// SupportStatus represents the lifecycle state of a product version.
type SupportStatus string

const (
	SupportStatusAvailable    SupportStatus = "available"
	SupportStatusExtended     SupportStatus = "extended"
	SupportStatusDeprecated   SupportStatus = "deprecated"
	SupportStatusDiscontinued SupportStatus = "discontinued"
)

// ProductVersion represents a versioned release of a software product.
// SupportEOLDate and EarliestPossibleSupportEOLDate are optional.
type ProductVersion struct {
	ID        string `json:"id"`
	ProductID string `json:"productId"`
	Version   string `json:"version"`
	// CurrentSupportStatus and ReleaseDate are null when the database has no
	// value; both columns are nullable.
	CurrentSupportStatus           *SupportStatus `json:"currentSupportStatus"`
	ReleaseDate                    *time.Time     `json:"releaseDate"`
	SupportEOLDate                 *time.Time     `json:"supportEolDate"`
	EarliestPossibleSupportEOLDate *time.Time     `json:"earliestPossibleSupportEolDate"`
	// DeploymentProfile is product_version.deployment_profile (e.g. "All In
	// One"); null when the version has none.
	DeploymentProfile *string   `json:"deploymentProfile"`
	CreatedOn         time.Time `json:"createdOn"`
	UpdatedOn         time.Time `json:"updatedOn"`

	// Product catalogue fields (migrations 0270-0272). The public feeds group
	// the live rows sharing PublicID into one listing.
	ProductName                string         `json:"productName"`
	ProductCode                *string        `json:"productCode"`
	SerialNumber               *string        `json:"serialNumber"`
	SupportEOLAnnouncementDate *time.Time     `json:"supportEolAnnouncementDate"`
	PublicID                   *int64         `json:"publicId"`
	PublicName                 *string        `json:"publicName"`
	PublicAbbreviation         *string        `json:"publicAbbreviation"`
	Description                *string        `json:"description"`
	IsPublic                   bool           `json:"isPublic"`
	ShowInSupportMatrix        bool           `json:"showInSupportMatrix"`
	Tags                       []string       `json:"tags"`
	ReleaseLinks               *string        `json:"releaseLinks"`
	LegacyStatus               bool           `json:"legacyStatus"`
	ReleaseLineID              *string        `json:"releaseLineId"`
	ReleaseLineName            *string        `json:"releaseLineName"`
	Carbon                     *CatalogCarbon `json:"carbon"`
	RetiredOn                  *time.Time     `json:"retiredOn"`
}

// SearchProductVersionsRequest is the input for a product version search operation.
// ProductID is populated from the URL path parameter and is not part of the JSON body.
// SearchQuery is optional and matched case-insensitively against the version string.
type SearchProductVersionsRequest struct {
	Pagination  Pagination `json:"pagination"`
	ProductID   string     `json:"-"`
	SearchQuery string     `json:"searchQuery"`
	// DeploymentProfile restricts results to versions with this deployment
	// profile (product_version.deployment_profile), matched case-insensitively.
	// Omitted (or empty) applies no profile filter and returns every profile.
	// Postgres data source only.
	DeploymentProfile *string `json:"deploymentProfile,omitempty"`
	// ExcludeRetired leaves out retired rows. Omitted (false) returns every
	// row, retired ones included, as before the catalogue existed.
	ExcludeRetired bool `json:"excludeRetired,omitempty"`
	// Feed (support-matrix or release-matrix) restricts to the live rows with
	// a public listing on that feed. Feed and PublicID apply to both version
	// searches (POST /product-versions/search and
	// POST /products/{id}/versions/search); the CSM Portal and
	// csm-integration-service's CSM Product API use them on the first.
	Feed string `json:"feed,omitempty"`
	// PublicID restricts to the rows of one public listing.
	PublicID *int64 `json:"publicId,omitempty"`
}

// SearchProductVersionsResponse is the paginated result of a product version search.
// HasMore is true when additional pages are available beyond the current offset.
type SearchProductVersionsResponse struct {
	ProductVersions []ProductVersion `json:"productVersions"`
	Total           int              `json:"total"`
	Limit           int              `json:"limit"`
	Offset          int              `json:"offset"`
	HasMore         bool             `json:"hasMore"`
}

// DeploymentType classifies the environment role of a deployment.
type DeploymentType string

const (
	DeploymentTypePrimaryProduction DeploymentType = "primary_production"
	DeploymentTypeStaging           DeploymentType = "staging"
	DeploymentTypeQA                DeploymentType = "qa"
	DeploymentTypeStress            DeploymentType = "stress"
	DeploymentTypeUAT               DeploymentType = "uat"
	DeploymentTypeDevelopment       DeploymentType = "development"
)

// Deployment represents a project deployment environment as stored in the database.
type Deployment struct {
	ID          string         `json:"id"`
	ProjectID   string         `json:"projectId"`
	Name        string         `json:"name"`
	Type        DeploymentType `json:"type"`
	Description *string        `json:"description"`
	CreatedBy   string         `json:"createdBy"`
	CreatedOn   time.Time      `json:"createdOn"`
	UpdatedOn   time.Time      `json:"updatedOn"`
}

// DeploymentView is the enriched search result for a deployment. It embeds
// project as a named ref and uses createdOn/updatedOn naming.
type DeploymentView struct {
	ID          string         `json:"id"`
	Number      string         `json:"number"`
	Name        string         `json:"name"`
	Type        DeploymentType `json:"type"`
	Description *string        `json:"description"`
	URL         *string        `json:"url"`
	Project     EntityRef      `json:"project"`
	// ProjectSfID is the Salesforce id of the deployment's project; null when the
	// project has none (or the data source does not carry it).
	ProjectSfID *string `json:"projectSfId"`
	// Active reports whether the deployment is active; null when the data
	// source does not say.
	Active *bool `json:"active"`
	// AirGapped reports whether the deployment's products cannot reach WSO2, so
	// its licence file is issued to stop them publishing usage online; null when
	// the data source does not carry it (ServiceNow).
	AirGapped *bool     `json:"airGapped"`
	CreatedOn time.Time `json:"createdOn"`
	UpdatedOn time.Time `json:"updatedOn"`
	// DeployedProductCount is the number of deployed products in this
	// deployment, as reported by the upstream data source. Consumers rely on it
	// to tell whether a deployment has any products at all without a second
	// query — the customer portal's Usage & Metrics view filters on exactly
	// this. Matches the Ballerina entity-service's Deployment.deployedProductCount.
	DeployedProductCount int `json:"deployedProductCount"`
}

// SearchDeploymentsRequest is the input for a deployment search operation.
// All filter fields are optional. ProjectIDs scopes results to specific projects;
// DeploymentTypes filters by deployment type; SearchQuery is matched
// case-insensitively against name. IDs matches the deployment's own id
// directly -- added so a caller holding only a deployment id (no project
// context) can still resolve it, e.g. backend-v2's attachment authorization
// check for a deployment-referenced attachment.
type SearchDeploymentsRequest struct {
	Pagination      Pagination       `json:"pagination"`
	SearchQuery     string           `json:"searchQuery"`
	ProjectIDs      []string         `json:"projectIds"`
	DeploymentTypes []DeploymentType `json:"deploymentTypes"`
	IDs             []string         `json:"ids"`
	// Numbers matches deployments by their exact deployment number (e.g.
	// "DEP000002442"), the identifier an offline usage report carries.
	Numbers []string `json:"numbers,omitempty"`
	// IncludeInactive additively widens the result to also include deployments
	// with is_active = FALSE -- omitted/false reproduces today's exact
	// behavior for every existing caller (the permanent is_active = TRUE
	// filter in SearchDeployments's SQL). Added for the CSM portal backend's
	// customer-health EOL-product check, whose real ServiceNow script has no
	// such filter at all -- a deactivated deployment can still carry real EOL
	// product history that must count toward the risk flag.
	IncludeInactive bool `json:"includeInactive,omitempty"`
	// Active filters on the deployment's active state. Omitted (or true) returns
	// active deployments only -- the default; false returns deactivated ones
	// only. It cannot be combined with IncludeInactive: true (400), which widens
	// the result to both. Postgres data source only.
	Active *bool `json:"active,omitempty"`
	// ProjectSfIDs restricts results to deployments of the projects whose
	// Salesforce id is any of the given values, for callers that hold
	// Salesforce ids rather than project UUIDs. Matching is exact and
	// case-sensitive, and combines (AND) with ProjectIDs. Applied as a SQL
	// filter on the Postgres data source.
	ProjectSfIDs []string `json:"projectSfIds,omitempty"`
}

// SearchDeploymentsResponse is the paginated result of a deployment search.
// HasMore is true when additional pages are available beyond the current offset.
type SearchDeploymentsResponse struct {
	Deployments []DeploymentView `json:"deployments"`
	Total       int              `json:"total"`
	Limit       int              `json:"limit"`
	Offset      int              `json:"offset"`
	HasMore     bool             `json:"hasMore"`
}

// CreateDeploymentRequest is the input for POST /deployments.
// All four fields are required. Type uses a pointer to distinguish an omitted field from a zero value.
type CreateDeploymentRequest struct {
	ProjectID   string          `json:"projectId"`
	Name        string          `json:"name"`
	Type        *DeploymentType `json:"type"`
	Description string          `json:"description"`
}

// CreateDeploymentResponse is the response for POST /deployments.
type CreateDeploymentResponse struct {
	Message    string            `json:"message"`
	Deployment CreatedDeployment `json:"deployment"`
}

// CreatedDeployment carries the key fields of a newly created deployment.
type CreatedDeployment struct {
	ID        string    `json:"id"`
	CreatedOn time.Time `json:"createdOn"`
	CreatedBy string    `json:"createdBy"`
}

// UpdateDeploymentRequest is the input for PATCH /deployments/{id}.
// Either detail fields (Name, Type, Description) or Active (to deactivate) must be provided,
// but not both groups in the same request. Active can only be set to false.
// Description uses a pointer-to-pointer to distinguish three states:
//   - nil outer pointer: field omitted — leave description unchanged
//   - non-nil outer, nil inner (*Description == nil): explicit null — clear the description
//   - non-nil outer, non-nil inner: set description to the given value
type UpdateDeploymentRequest struct {
	ID          string          `json:"-"`
	Name        *string         `json:"name"`
	Type        *DeploymentType `json:"type"`
	Description **string        `json:"description"`
	Active      *bool           `json:"active"`
}

// SetDeploymentAirGappedRequest is the body of PUT /deployments/{id}/air-gapped.
type SetDeploymentAirGappedRequest struct {
	AirGapped *bool `json:"airGapped"`
}

// DeploymentAirGapped is a deployment's air-gapped state after it was set.
type DeploymentAirGapped struct {
	ID        string    `json:"id"`
	Number    *string   `json:"number"`
	AirGapped bool      `json:"airGapped"`
	UpdatedOn time.Time `json:"updatedOn"`
	UpdatedBy string    `json:"updatedBy"`
}

// UpdateDeploymentResponse is the response for PATCH /deployments/{id}.
type UpdateDeploymentResponse struct {
	Message    string            `json:"message"`
	Deployment UpdatedDeployment `json:"deployment"`
}

// UpdatedDeployment carries the fields of a deployment that may change after an update.
type UpdatedDeployment struct {
	ID        string    `json:"id"`
	UpdatedOn time.Time `json:"updatedOn"`
	UpdatedBy string    `json:"updatedBy"`
}

// DeployedProduct represents a product (and optional version) associated with a deployment.
type DeployedProduct struct {
	ID               string    `json:"id"`
	DeploymentID     string    `json:"deploymentId"`
	ProductID        string    `json:"productId"`
	ProductVersionID *string   `json:"productVersionId"`
	CreatedOn        time.Time `json:"createdOn"`
	UpdatedOn        time.Time `json:"updatedOn"`
}

// DeployedProductVersionRef is the version sub-object in a DeployedProductView.
type DeployedProductVersionRef struct {
	ID             string     `json:"id"`
	Name           string     `json:"name"`
	ReleasedDate   *time.Time `json:"releasedDate"`
	SupportEoLDate *time.Time `json:"supportEoLDate"`
	// DeploymentProfile is product_version.deployment_profile (e.g. "All In
	// One", "API Control Plane"); null when the version has none. Several
	// version rows can share a Name and differ only by this, so without it a
	// caller cannot tell which of them a deployed product points at.
	// Postgres data source only -- the ServiceNow version record carries no
	// profile, so it stays null there.
	DeploymentProfile *string `json:"deploymentProfile"`
}

// DeployedProductView is the enriched search result for a deployed product.
// It embeds deployment, product, and version as named refs and uses createdOn/updatedOn naming.
// Category is a lower-case code ("ms", "pc", "pdp", ...) on every data source, matching
// SearchDeployedProductsRequest.ProductCategories and the project metadata's product
// category lists.
type DeployedProductView struct {
	ID         string                     `json:"id"`
	Deployment EntityRef                  `json:"deployment"`
	Product    ProductRef                 `json:"product"`
	Version    *DeployedProductVersionRef `json:"version"`
	Cores      *int                       `json:"cores"`
	TPS        *float64                   `json:"tps"`
	Category   *string                    `json:"category"`
	// ProjectSfID is the Salesforce id of the deployed product's project
	// (deployed_product.project_id); null when it has none or the data source
	// does not carry it.
	ProjectSfID *string `json:"projectSfId"`
	// Active reports whether the deployed product is active (a missing value in
	// the database counts as active); null when the data source does not say.
	Active *bool `json:"active"`
	// Description is the customer's own free-text note about this deployed
	// product. It is editable through the update endpoint, so it has to be
	// readable here too — otherwise a client cannot show the current value
	// before changing it.
	Description *string `json:"description"`
	// Updates is the deployed product's update-level history, most-recent-first as
	// returned by the backing data source. Nil/empty when none have been recorded.
	Updates   []ProductUpdateEntry `json:"updates"`
	CreatedOn time.Time            `json:"createdOn"`
	UpdatedOn time.Time            `json:"updatedOn"`
	// DeploymentType is the type of the deployment this deployed product belongs
	// to, nil when the deployment has none or the data source does not say. It
	// is not a field of its own on the wire: MarshalJSON nests it in "deployment".
	DeploymentType *DeploymentType `json:"-"`
}

// MarshalJSON writes the deployment as {id, name, type}: EntityRef alone has no
// room for the deployment type, and widening that shared type would touch every
// endpoint that uses it. type is null when DeploymentType is nil.
func (v DeployedProductView) MarshalJSON() ([]byte, error) {
	type plain DeployedProductView // no MarshalJSON, so this does not recurse
	return json.Marshal(struct {
		plain
		// Deployment shadows plain.Deployment (same JSON name, shallower depth).
		Deployment struct {
			EntityRef
			Type *DeploymentType `json:"type"`
		} `json:"deployment"`
	}{
		plain: plain(v),
		Deployment: struct {
			EntityRef
			Type *DeploymentType `json:"type"`
		}{EntityRef: v.Deployment, Type: v.DeploymentType},
	})
}

// ProductRef is a reference to a product, carrying the short key ServiceNow
// holds alongside the display name.
//
// It exists rather than reusing EntityRef because Abbreviation is the only
// identifier the product-updates catalogue understands: that service keys its
// update levels as "wso2am"/"wso2is"/"wso2mi", while Name is the display form
// ("WSO2 API Manager"). Without this field a caller has no way to look up a
// deployed product's update levels, since the two vocabularies share nothing.
//
// It is the same key ServiceNow matches on in cmdb_software_product_model, so
// it is the product's identity rather than a convenience alias.
type ProductRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Abbreviation is product.code on the Postgres data source (e.g. "wso2am"
	// for "WSO2 API Manager") -- the exact vocabulary this field's own doc
	// comment above describes the product-updates catalogue keying on.
	Abbreviation *string `json:"abbreviation,omitempty"`
}

// ProductUpdateEntry records a single update-level change applied to a deployed product
// (e.g. a patch or upgrade applied to the running instance).
type ProductUpdateEntry struct {
	UpdateLevel int `json:"updateLevel"`
	// Date is a date-only "YYYY-MM-DD" string, matching the backing data source's wire format.
	Date string `json:"date"`
	// Details is optional free-text describing the update.
	Details *string `json:"details"`
}

// SearchDeployedProductsRequest is the input for a deployed-product search operation.
// DeploymentIDs scopes results to the given deployments. ProductCategories, when non-empty,
// additionally filters results to deployed products in one of the given categories (e.g.
// "pdp"); it is optional and combines with DeploymentIDs rather than replacing it.
type SearchDeployedProductsRequest struct {
	Pagination        Pagination `json:"pagination"`
	DeploymentIDs     []string   `json:"deploymentIds"`
	ProductCategories []string   `json:"productCategories,omitempty"`
	// ProjectSfIDs restricts results to deployed products of the projects whose
	// Salesforce id is any of the given values (deployed_product.project_id),
	// exact and case-sensitive, combining (AND) with DeploymentIDs. Postgres
	// data source only.
	ProjectSfIDs []string `json:"projectSfIds,omitempty"`
	// Active filters on the deployed product's active state. Omitted (or true)
	// returns active deployed products only -- the default; false returns
	// deactivated ones only. A missing value in the database counts as active.
	// Postgres data source only.
	Active *bool `json:"active,omitempty"`
}

// SearchDeployedProductsResponse is the paginated result of a deployed-product search.
// HasMore is true when additional pages are available beyond the current offset.
type SearchDeployedProductsResponse struct {
	DeployedProducts []DeployedProductView `json:"deployedProducts"`
	Total            int                   `json:"total"`
	Limit            int                   `json:"limit"`
	Offset           int                   `json:"offset"`
	HasMore          bool                  `json:"hasMore"`
}

// SearchProjectsByProductVersionRequest resolves which projects are running a
// given product version — the reverse of SearchDeployedProductsRequest's own
// DeploymentIDs filter, which starts from already-known deployments rather
// than a product/version. Needed for EOL/product-version-targeted
// announcements: there is no existing query path from "product X, version Y"
// back to the projects running it. Postgres resolves it directly via
// deployed_product.project_id (migration 0019's FK straight to project).
//
// The result is always restricted to projects eligible for an announcement
// at all (excluding Restricted/Suspended closure states and Cloud Support/
// Cloud Evaluation Support subscriptions) — this is not a caller-supplied
// filter. It mirrors the real ServiceNow flow this replaces ("DRY RUN -
// Create [EOL] Product Announcements"), whose own first step applies this
// exact same exclusion unconditionally, with no way for whoever triggers
// the flow to opt out of it. See SearchProjectsByProductVersion's own doc
// comment in the service layer for how it's applied.
type SearchProjectsByProductVersionRequest struct {
	Pagination       Pagination `json:"pagination"`
	ProductID        string     `json:"productId"`
	ProductVersionID string     `json:"productVersionId"`
}

// SearchProjectsByProductVersionResponse is the paginated result. Each
// project is only {id, name} — the deployment-to-project join this resolves
// from only ever carries that much. A caller needing key/account/tier for
// display can resolve those separately per project id via
// SearchProjectsRequest/GetProjectByID; enriching them here would require a
// second, more expensive call per result.
type SearchProjectsByProductVersionResponse struct {
	Projects []EntityRef `json:"projects"`
	Total    int         `json:"total"`
	Limit    int         `json:"limit"`
	Offset   int         `json:"offset"`
	HasMore  bool        `json:"hasMore"`
}

// CreateDeployedProductRequest is the input for POST /deployed-products.
// ProjectID, DeploymentID and ProductID are required. VersionID is required
// except for an INTERNAL_APP product (empty) and a SERVICE product in a Cloud
// Support or Cloud Evaluation Support project (optional: empty, or a version of
// the product).
type CreateDeployedProductRequest struct {
	ProjectID    string   `json:"projectId"`
	DeploymentID string   `json:"deploymentId"`
	ProductID    string   `json:"productId"`
	VersionID    string   `json:"versionId"`
	Cores        *int     `json:"cores"`
	TPS          *float64 `json:"tps"`
	Description  *string  `json:"description"`
	// Category is one of the lower-case deployed_product_category_enum codes
	// ("pdp", "ms", "ps", "cl", "pc" -- same vocabulary as
	// SearchDeployedProductsRequest.ProductCategories), optional.
	Category *string `json:"category,omitempty"`
}

// CreateDeployedProductResponse is the response for POST /deployed-products.
type CreateDeployedProductResponse struct {
	Message         string                 `json:"message"`
	DeployedProduct CreatedDeployedProduct `json:"deployedProduct"`
}

// CreatedDeployedProduct carries the key fields of a newly created deployed product.
type CreatedDeployedProduct struct {
	ID        string    `json:"id"`
	CreatedOn time.Time `json:"createdOn"`
	CreatedBy string    `json:"createdBy"`
}

// UpdateDeployedProductRequest is the input for PATCH /deployed-products/{id}.
// Either detail fields (Cores, TPS, Description, Updates) or Active=false must be provided,
// but not both.
// Description uses json.RawMessage to preserve three states: nil/empty = omit, "null" = clear, `"value"` = set.
// DeploymentID, when provided, scopes the update: the deployed product must belong to that
// deployment or the operation returns a NotFoundError.
// Updates, when non-nil, replaces the deployed product's entire update-history array (the
// backing data source has whole-array replace semantics: the caller fetches the current
// array, mutates it client-side, and PATCHes the full array back).
type UpdateDeployedProductRequest struct {
	ID           string               `json:"-"`
	DeploymentID *string              `json:"deploymentId,omitempty"`
	Cores        *int                 `json:"cores"`
	TPS          *float64             `json:"tps"`
	Description  json.RawMessage      `json:"description,omitempty"`
	Updates      []ProductUpdateEntry `json:"updates,omitempty"`
	Active       *bool                `json:"active"`
	// Category -- see CreateDeployedProductRequest.Category's own doc comment
	// for the vocabulary.
	Category *string `json:"category,omitempty"`
}

// UpdateDeployedProductResponse is the response for PATCH /deployed-products/{id}.
type UpdateDeployedProductResponse struct {
	Message         string                 `json:"message"`
	DeployedProduct UpdatedDeployedProduct `json:"deployedProduct"`
}

// UpdatedDeployedProduct carries the fields that may change after an update.
type UpdatedDeployedProduct struct {
	ID        string    `json:"id"`
	UpdatedOn time.Time `json:"updatedOn"`
	UpdatedBy string    `json:"updatedBy"`
	// Updates echoes back the deployed product's update-history array as it stands
	// after the write, when the backing data source returns it. Nil when the write
	// did not touch Updates and the data source omits it from the response.
	Updates []ProductUpdateEntry `json:"updates,omitempty"`
}

// CaseIssueType classifies the nature of a support case.
type CaseIssueType string

const (
	CaseIssueTypeError                  CaseIssueType = "error"
	CaseIssueTypePartialOutage          CaseIssueType = "partial_outage"
	CaseIssueTypePerformanceDegradation CaseIssueType = "performance_degradation"
	CaseIssueTypeQuestion               CaseIssueType = "question"
	CaseIssueTypeSecurityOrCompliance   CaseIssueType = "security_or_compliance"
	CaseIssueTypeTotalOutage            CaseIssueType = "total_outage"
)

// CaseSeverity represents the urgency level of a support case.
type CaseSeverity string

const (
	CaseSeverityCatastrophic CaseSeverity = "catastrophic"
	CaseSeverityCritical     CaseSeverity = "critical"
	CaseSeverityHigh         CaseSeverity = "high"
	CaseSeverityMedium       CaseSeverity = "medium"
	CaseSeverityLow          CaseSeverity = "low"
)

// CaseState represents the current workflow state of a support case.
type CaseState string

const (
	CaseStateOpen             CaseState = "open"
	CaseStateWorkInProgress   CaseState = "work_in_progress"
	CaseStateWaitingOnWSO2    CaseState = "waiting_on_wso2"
	CaseStateAwaitingInfo     CaseState = "awaiting_info"
	CaseStateReopened         CaseState = "reopened"
	CaseStateSolutionProposed CaseState = "solution_proposed"
	CaseStateClosed           CaseState = "closed"
)

// CaseWorkState represents the work sub-state of a work_in_progress case.
type CaseWorkState string

const (
	CaseWorkStateOngoing CaseWorkState = "ongoing"
	CaseWorkStatePaused  CaseWorkState = "paused"
)

// CaseResolutionCode enumerates the resolution codes for a resolved case.
type CaseResolutionCode string

const (
	CaseResolutionCodeSolvedFixedBySupportGuidanceProvided CaseResolutionCode = "SOLVED_FIXED_BY_SUPPORT_GUIDANCE_PROVIDED"
	CaseResolutionCodeSolvedFixedByClosingRelatedIncident  CaseResolutionCode = "SOLVED_FIXED_BY_CLOSING_RELATED_INCIDENT"
	CaseResolutionCodeSolvedFixedByClosingRelatedRDTicket  CaseResolutionCode = "SOLVED_FIXED_BY_CLOSING_RELATED_RD_TICKET"
	CaseResolutionCodeSolvedWorkaroundProvided             CaseResolutionCode = "SOLVED_WORKAROUND_PROVIDED"
	CaseResolutionCodeSolvedByCustomer                     CaseResolutionCode = "SOLVED_BY_CUSTOMER"
	CaseResolutionCodeConsideredForRoadmap                 CaseResolutionCode = "CONSIDERED_FOR_ROADMAP"
	CaseResolutionCodeInconclusiveOutOfScope               CaseResolutionCode = "INCONCLUSIVE_OUT_OF_SCOPE"
	CaseResolutionCodeInconclusiveCannotReproduce          CaseResolutionCode = "INCONCLUSIVE_CANNOT_REPRODUCE"
	CaseResolutionCodeInconclusiveNoWorkaround             CaseResolutionCode = "INCONCLUSIVE_NO_WORKAROUND"
	CaseResolutionCodeDuplicateIssue                       CaseResolutionCode = "DUPLICATE_ISSUE"
	CaseResolutionCodeVoidedCanceled                       CaseResolutionCode = "VOIDED_CANCELED"
	CaseResolutionCodeOnHold                               CaseResolutionCode = "ON_HOLD"
	CaseResolutionCodeConsideredForRoadmapAlt              CaseResolutionCode = "CONSIDERED_FOR_ROADMAP_ALT"
	CaseResolutionCodeSolvedFixedTheIssue                  CaseResolutionCode = "SOLVED_FIXED_THE_ISSUE"
	CaseResolutionCodeSolvedWorkaroundProvidedAlt          CaseResolutionCode = "SOLVED_WORKAROUND_PROVIDED_ALT"
	CaseResolutionCodeSolvedByContributor                  CaseResolutionCode = "SOLVED_BY_CONTRIBUTOR"
	CaseResolutionCodeSolvedByNovera                       CaseResolutionCode = "SOLVED_BY_NOVERA"
	CaseResolutionCodeAbruptlyClosedDueToNonResponsiveness CaseResolutionCode = "ABRUPTLY_CLOSED_DUE_TO_NON_RESPONSIVENESS"
)

// CaseCause enumerates the root-cause categories for a resolved case, one per
// entry in the backing data source's real "cause" choice list (verified
// against the live picklist; the previous 16-value set was a fabricated
// taxonomy that didn't correspond to any real choice in that list).
type CaseCause string

const (
	CaseCauseSolutionArchitecture          CaseCause = "SOLUTION_ARCHITECTURE"
	CaseCauseDeploymentArchitecture        CaseCause = "DEPLOYMENT_ARCHITECTURE"
	CaseCauseUserErrorConfiguration        CaseCause = "USER_ERROR_CONFIGURATION"
	CaseCauseUserErrorProductConcept       CaseCause = "USER_ERROR_PRODUCT_CONCEPT"
	CaseCauseUserErrorRuntime              CaseCause = "USER_ERROR_RUNTIME"
	CaseCauseUserErrorRecommendation       CaseCause = "USER_ERROR_RECOMMENDATION_BEST_PRACTICES"
	CaseCauseCustomizationLimitation       CaseCause = "CUSTOMIZATION_LIMITATION"
	CaseCauseCustomizationBug              CaseCause = "CUSTOMIZATION_BUG"
	CaseCauseDocumentationGap              CaseCause = "DOCUMENTATION_GAP"
	CaseCauseDocumentationError            CaseCause = "DOCUMENTATION_ERROR"
	CaseCauseProductLimitation             CaseCause = "PRODUCT_LIMITATION"
	CaseCauseProductBug                    CaseCause = "PRODUCT_BUG"
	CaseCauseProductRegression             CaseCause = "PRODUCT_REGRESSION"
	CaseCauseProductMigration              CaseCause = "PRODUCT_MIGRATION"
	CaseCauseInfrastructureDatabase        CaseCause = "INFRASTRUCTURE_DATABASE"
	CaseCauseInfrastructureOS              CaseCause = "INFRASTRUCTURE_OS"
	CaseCauseInfrastructureNetwork         CaseCause = "INFRASTRUCTURE_NETWORK"
	CaseCauseInfrastructureJDK             CaseCause = "INFRASTRUCTURE_JDK"
	CaseCauseInfrastructureLDAP            CaseCause = "INFRASTRUCTURE_LDAP"
	CaseCauseInfrastructureLoadBalancer    CaseCause = "INFRASTRUCTURE_LOAD_BALANCER"
	CaseCauseInfrastructureIAAS            CaseCause = "INFRASTRUCTURE_IAAS"
	CaseCauseInfrastructureExternalProduct CaseCause = "INFRASTRUCTURE_EXTERNAL_PRODUCT"
	CaseCauseInfrastructureProxy           CaseCause = "INFRASTRUCTURE_PROXY"
	CaseCauseInfrastructureOther           CaseCause = "INFRASTRUCTURE_OTHER"
	CaseCauseUnknown                       CaseCause = "UNKNOWN"
	// CaseCauseUserMistake (case_cause_enum, migration 0108) has no ServiceNow
	// numeric choice-value counterpart in snCauseKey (see causeChoices).
	CaseCauseUserMistake CaseCause = "USER_MISTAKE"
)

// EngagementType classifies the type of an engagement case.
type EngagementType string

const (
	EngagementTypeMigration             EngagementType = "migration"
	EngagementTypeConsultancy           EngagementType = "consultancy"
	EngagementTypeNewFeatureImprovement EngagementType = "new_feature_improvement"
	EngagementTypeFollowUp              EngagementType = "follow_up"
	EngagementTypeOnboarding            EngagementType = "onboarding"
)

// EngagementPaymentType classifies whether an engagement case is paid or
// covered free of charge.
type EngagementPaymentType string

const (
	EngagementPaymentTypePaid EngagementPaymentType = "paid"
	EngagementPaymentTypeFOC  EngagementPaymentType = "foc"
)

// CaseSortField enumerates the columns available for sorting case search results.
type CaseSortField string

const (
	CaseSortFieldCreatedOn CaseSortField = "createdOn"
	CaseSortFieldUpdatedOn CaseSortField = "updatedOn"
	CaseSortFieldSeverity  CaseSortField = "severity"
	CaseSortFieldState     CaseSortField = "state"
	CaseSortFieldAssignee  CaseSortField = "assignee"
)

// CaseSortOrder controls the sort direction.
type CaseSortOrder string

const (
	CaseSortOrderAsc  CaseSortOrder = "asc"
	CaseSortOrderDesc CaseSortOrder = "desc"
)

// CaseSort specifies the sort field and direction for case search results.
type CaseSort struct {
	Field CaseSortField `json:"field"`
	Order CaseSortOrder `json:"order"`
}

// Case represents a customer support case as stored in the database.
// ClosedOn and WorkState are the only nullable fields; all others are required.
// Used as the response for write operations (create/update).
type Case struct {
	ID     string `json:"id"`
	Number string `json:"number"`
	// InternalID (work_item.wso2_id) stays a required, non-nullable string
	// ("" when the column is NULL/blank) -- entity-service's own OpenAPI
	// spec, the customer-portal Ballerina client, and backend-v2 all
	// declare it non-nullable, so this can't become *string without a
	// coordinated cross-repo contract change. See case_repo.go's own
	// comment on this for the scan-side fix that avoids a NULL-scan panic
	// without changing this wire type.
	InternalID        string `json:"internalId"`
	CreatedBy         string `json:"createdBy"`
	ProjectID         string `json:"projectId"`
	DeploymentID      string `json:"deploymentId"`
	DeployedProductID string `json:"deployedProductId"`
	Subject           string `json:"subject"`
	Description       string `json:"description"`
	// Severity/IssueType are null in practice for most real cases (confirmed
	// against production data: ~86%/~99% of cases have no severity/issue
	// type set on "case") -- not an edge case, the common case.
	Severity  *CaseSeverity  `json:"severity"`
	IssueType *CaseIssueType `json:"issueType"`
	// State is null only for a handful of real cases, but "case".state is
	// nullable and observed null in practice, so this stays consistent with
	// Severity/IssueType rather than assuming it never happens.
	State     *CaseState     `json:"state"`
	WorkState *CaseWorkState `json:"workState"`
	CreatedOn time.Time      `json:"createdOn"`
	UpdatedOn time.Time      `json:"updatedOn"`
	ClosedOn  *time.Time     `json:"closedOn"`
	// ResolvedOn is set only by the update queries, which read it back after
	// the write; the create queries leave it nil.
	ResolvedOn *time.Time `json:"resolvedOn,omitempty"`
}

// AssignedEngineerRef is a compact reference to an assigned support engineer.
type AssignedEngineerRef struct {
	ID    string  `json:"id"`
	Name  string  `json:"name"`
	Email *string `json:"email"`
}

// CaseNumberRef is a compact reference to a case carrying its human-readable number.
type CaseNumberRef struct {
	ID     string `json:"id"`
	Number string `json:"number"`
	// Type discriminates what kind of record this reference points at
	// ("case", "incident", "change_request", "problem") -- a parent reference can
	// point at any of these, not just another case. Nil means the backing data
	// source could not resolve the referenced record's kind, so a consumer must
	// NOT fall back to treating it as a case: it may well be one of the other
	// kinds, and linking to a case detail page for it would 404.
	Type *string `json:"type"`
}

// LinkedServiceRequestRef is a compact reference to a service-request case linked to
// another case or incident as its parent (the reverse of ParentID: a case or incident
// pointed to as parent by one or more service-request cases).
type LinkedServiceRequestRef struct {
	ID     string `json:"id"`
	Number string `json:"number"`
	Name   string `json:"name"`
}

// LinkedChangeRequestRef is a compact reference to a change request raised from a
// service-request case (the reverse of PatchChangeRequestRequest.CaseID).
//
// This is a one-to-many relationship, not a single field: promoting the same change
// through each environment produces one change request per environment, all pointing
// at the same originating service request.
// Name is the change request's subject. It is a pointer because the subject can
// genuinely be absent upstream, and an absent value must be null rather than ""
// — otherwise "no subject recorded" is indistinguishable from a subject
// deliberately set to the empty string.
type LinkedChangeRequestRef struct {
	ID     string  `json:"id"`
	Number string  `json:"number"`
	Name   *string `json:"name"`
}

// AccountRef is a compact reference to an account.
type AccountRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
	// CreTeam is the account's CRE (customer relationship engineering) team,
	// resolved to a named group reference -- account.cre_team_id (migration
	// 000074) on the Postgres data source, see CaseRepository.GetCaseByID.
	CreTeam *EntityRef `json:"creTeam,omitempty"`
	// SreTeam is the account's SRE team, resolved to a named group reference
	// -- account.sre_team_id (migration 0075) on the Postgres data
	// source, see CaseRepository.GetCaseByID.
	SreTeam *EntityRef `json:"sreTeam,omitempty"`
}

// UserIDEmailRef is a compact user reference carrying only id and email.
type UserIDEmailRef struct {
	ID    string `json:"id"`
	Email string `json:"email"`
}

// EntityRef is a compact reference to a named entity (project or deployment).
type EntityRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// PersonRef is a compact reference to a person (e.g. an account's manager or
// technical owner), carrying an optional email alongside id/name. Kept
// separate from EntityRef because EntityRef is also used for many
// non-person references (projects, deployments, products, catalogs, ...)
// where an email field would be semantically meaningless.
type PersonRef struct {
	ID    string  `json:"id"`
	Name  string  `json:"name"`
	Email *string `json:"email"`
}

// UserReference is the canonical reference to a person appearing anywhere in
// this service's responses: exactly the user's id, email and display name.
// Every person-valued field is one of these, so a consumer has a single shape
// for "who did this", whichever entity it hangs off.
//
// ID is a pointer, serialized as an explicit null and never omitted, and that
// is deliberate — do not "fix" it.
//
// The backing data source hands over a user id only at the sites where it
// already had to resolve the user record for another reason (comment and
// attachment rows). Everywhere else — case creator, assignee on some
// responses, activity-feed actors, watchers — filling the id in would mean an
// extra per-row user lookup on hot list endpoints, in a data-source layer that
// is shared with a live production consumer. That cost was weighed and
// rejected: the id is left null there on purpose. Resolving it lazily inside
// this service would reintroduce exactly the per-row query that was rejected.
//
// Email and Name are the load-bearing fields and are populated at every site.
// A consumer that needs the id resolves it from the email through its own
// cached user lookup. An explicit null says "no id available here, resolve it
// yourself"; an omitted key would be indistinguishable from an older producer
// that does not populate the field at all.
type UserReference struct {
	ID    *string `json:"id"`
	Email string  `json:"email"`
	Name  string  `json:"name"`
	// IsInternal is true when the person resolved to an INTERNAL-type user
	// (WSO2 staff). Comment authors, and the creator and watch-list users of a
	// case read from PostgreSQL, set it. Absent means "not known to be
	// internal", never "known external".
	IsInternal bool `json:"isInternal,omitempty"`
}

// NewUserReference builds a UserReference for an actor. Pass the user's id when
// the data source already supplies one for that site, or "" when it does not:
// an empty id becomes an explicit JSON null rather than a fabricated value.
// Returns nil only when there is no actor at all, so a caller never emits a
// reference to nobody.
func NewUserReference(id, email, name string) *UserReference {
	if id == "" && email == "" && name == "" {
		return nil
	}
	ref := &UserReference{Email: email, Name: name}
	if id != "" {
		ref.ID = &id
	}
	return ref
}

// SystemUserReference is the author an announcement and every update posted on
// one show: the literal "system", never the real person. An announcement is
// published by the platform on behalf of WSO2, so naming the CSM who typed it
// would put a staff member's name and email in front of customers. The email is
// the "system" sentinel both portal backends already read as the platform's own
// automation account. IsInternal stays false and ID null: there is no user row.
func SystemUserReference() *UserReference {
	return &UserReference{Email: SystemAuthorLabel, Name: "System"}
}

// SystemAuthorLabel is the email of SystemUserReference, and what
// comment.created_by stores for a comment posted as system.
const SystemAuthorLabel = "system"

// NewAuthorReference is NewUserReference for a stored comment author.
// The stored "system" author becomes the system user.
func NewAuthorReference(id, email, name string) *UserReference {
	if strings.EqualFold(email, SystemAuthorLabel) {
		return SystemUserReference()
	}
	return NewUserReference(id, email, name)
}

// DeployedProductRef is a compact reference to a deployed product with a
// computed display name combining the product name and version, plus the
// product catalogue entry that instance was deployed from.
//
// Product is a genuinely different record from the deployed product itself,
// with its own id: the deployed product is one installed instance, Product is
// the catalogue entry it came from. The two often read alike because a
// catalogue name usually already embeds its version.
//
// ID and DisplayName are pointers because a case can name a catalogue product
// without naming a deployed instance of it. The reference is still emitted in
// that situation, carrying Product alone with id and displayName null, so the
// catalogue entry stays reachable.
type DeployedProductRef struct {
	ID          *string    `json:"id"`
	DisplayName *string    `json:"displayName"`
	Product     *EntityRef `json:"product"`
}

// CaseView is the enriched read representation of a case.
type CaseView struct {
	ID     string `json:"id"`
	Number string `json:"number"`
	// InternalID (work_item.wso2_id) stays a required, non-nullable string
	// -- see domain.Case's own doc comment for why.
	InternalID  string `json:"internalId"`
	Subject     string `json:"subject"`
	Description string `json:"description"`
	// Severity/IssueType/State are null in practice for a large share of
	// real cases -- see domain.Case's own doc comment for the confirmed
	// production null rates.
	Severity  *CaseSeverity  `json:"severity"`
	IssueType *CaseIssueType `json:"issueType"`
	State     *CaseState     `json:"state"`
	WorkState *CaseWorkState `json:"workState"`
	Type      *string        `json:"type"`
	// AnnouncementType is only meaningful when Type is "announcement" -- the
	// real ServiceNow classification (u_announcement_type, migrated into
	// Postgres' own announcement.announcement_type column) of "GENERAL" vs
	// "SECURITY", set at creation time from CreateCaseRequest.IsSecurityAnnouncement
	// (which already exists for a different purpose -- see that field's own
	// doc comment -- reused here rather than adding a second flag for the
	// same underlying yes/no). Nil for every other case-like type.
	AnnouncementType *string    `json:"announcementType,omitempty"`
	EngagementType   *string    `json:"engagementType"`
	CreatedOn        time.Time  `json:"createdOn"`
	UpdatedOn        time.Time  `json:"updatedOn"`
	ClosedOn         *time.Time `json:"closedOn"`
	// CreatedBy is the canonical user reference for the case creator. Its id is
	// populated only where the backing data source already supplies one, and
	// null otherwise: see UserReference.
	CreatedBy *UserReference `json:"createdBy"`
	// ProjectDetails is null for a case with no project linked -- a real,
	// valid state on the Postgres data source (work_item.project_id has no
	// NOT NULL constraint).
	ProjectDetails         *EntityRef          `json:"project"`
	DeploymentDetails      *EntityRef          `json:"deployment"`
	DeployedProductDetails *DeployedProductRef `json:"deployedProduct"`
	Catalog                *EntityRef          `json:"catalog"`
	CatalogItem            *EntityRef          `json:"catalogItem"`
	// Variables are the answers given to the catalog item's questions when the
	// service request was raised, in the order the backing data source returns
	// them. Only service-request cases carry them; the field is omitted
	// entirely for every other case type.
	Variables    []CaseVariable `json:"variables,omitempty"`
	AssignedTeam *EntityRef     `json:"assignedTeam"`
	Conversation *EntityRef     `json:"conversation"`
	// AssignedEngineer is the canonical user reference for the assigned
	// engineer. Its id is populated: the assignee's own id already arrives with
	// the response, so no extra lookup is involved. Null when the case is
	// unassigned.
	AssignedEngineer *UserReference `json:"assignedEngineer"`
	// AcknowledgedBy is the support engineer who acknowledged the case: a
	// first-write-wins claim that someone has seen it and picked it up, distinct
	// from assignment. Null until someone acknowledges, and cleared again by the
	// backing data source when the case's type or severity changes or it is
	// reopened, so that a materially changed case has to be re-acknowledged.
	AcknowledgedBy *AssignedEngineerRef `json:"acknowledgedBy"`
	// WorkaroundProvidedOn is when the case's workaround was marked provided, null
	// until marked (and cleared again on recall). Pauses the case's Workaround SLA
	// clock while set.
	WorkaroundProvidedOn *time.Time `json:"workaroundProvidedOn"`
	// WorkaroundProvidedBy is the engineer who marked the workaround as provided,
	// null until marked.
	WorkaroundProvidedBy *AssignedEngineerRef `json:"workaroundProvidedBy"`
	ParentCase           *CaseNumberRef       `json:"parentCase"`
	RelatedCase          *CaseNumberRef       `json:"relatedCase"`
	AccountDetails       *AccountRef          `json:"account"`
	// LinkedServiceRequests lists any service-request cases whose parent points to this
	// case. Populated on every case detail response, not just high-severity cases.
	LinkedServiceRequests []LinkedServiceRequestRef `json:"linkedServiceRequests"`
	// LinkedChangeRequests lists the change requests raised from this case. Only
	// service-request cases carry them; empty for every other case type.
	LinkedChangeRequests []LinkedChangeRequestRef `json:"linkedChangeRequests"`
	// Resolution fields — populated only for resolved/closed ServiceNow cases.
	ResolvedOn      *time.Time          `json:"resolvedOn"`
	ResolutionCode  *CaseResolutionCode `json:"resolutionCode"`
	Cause           *CaseCause          `json:"cause"`
	ResolutionNotes *string             `json:"resolutionNotes"`
	// WatchList is the set of users watching the case. For the Postgres data
	// source this is backed by work_item_watcher (migration 0042).
	WatchList []WatchListUser `json:"watchList,omitempty"`
	// AutoclosureStep indicates where the case sits in ServiceNow's staged auto-closure
	// sequence: DEFAULT -> FIRST_COMMENT -> ON_HOLD -> SECOND_COMMENT. Read-only —
	// informational only; the sequence itself is fully owned by ServiceNow's own flows.
	// On the Postgres data sources it is csm-sync-service's copy of u_autoclosure_step,
	// and ON_HOLD is also what AutocloseHoldUntil writes.
	AutoclosureStep *string `json:"autoclosureStep,omitempty"`
	// AutoclosureStateTime is when the auto-closure sequence next advances (e.g. the
	// "eligible again after" date for a held case). Read-only.
	AutoclosureStateTime *time.Time `json:"autoclosureStateTime,omitempty"`
	// BestCaseFixEta is the internal-only best-case fix-commitment date, as a
	// date-only "YYYY-MM-DD" string (ServiceNow u_best_case_fix_eta).
	// CSM-engineer-facing only, never shared with the customer.
	BestCaseFixEta *string `json:"bestCaseFixEta"`
	// MostLikelyFixEta is the internal-only most-likely fix-commitment date, as
	// a date-only "YYYY-MM-DD" string (ServiceNow u_most_likely_fix_eta).
	// CSM-engineer-facing only, never shared with the customer.
	MostLikelyFixEta *string `json:"mostLikelyFixEta"`
	// WorstCaseFixEta is the internal-only worst-case fix-commitment date, as a
	// date-only "YYYY-MM-DD" string (ServiceNow u_worst_case_fix_eta).
	// CSM-engineer-facing only, never shared with the customer.
	WorstCaseFixEta *string `json:"worstCaseFixEta"`
	// EtaSharedOn is when a fix ETA was last shared with the customer (the
	// "Share fix ETA with customer" action) -- nil when none has been shared
	// yet (work_item.eta_shared_on, migration 0021). Used by
	// SLAEngineService.CompleteFixEtaSharedClocks' own caller to detect a
	// newly-shared ETA and complete the workaround/resolution clocks -- see that
	// method's own doc comment.
	EtaSharedOn *time.Time `json:"etaSharedOn,omitempty"`
	// Tags are the free-text labels attached to the case via ServiceNow's generic
	// platform label/label_entry mechanism (not a case-specific column). Tags
	// themselves are managed out-of-band via AddCaseTag/RemoveCaseTag/SearchTags.
	//
	// Populated on the case detail read via a case-scoped tags-list lookup: the
	// Choreo GET /cases/{id} contract still does not inline a case's current tags, so
	// the case-detail read fetches them separately through the case-scoped "list tags
	// for this case" endpoint. That lookup is best-effort — if it fails, the case
	// detail read still succeeds and this field is left nil rather than failing the
	// whole read.
	Tags []Tag `json:"tags"`
	// Fields the upstream case response supplies that consumers read directly.
	// Nullable throughout: nil means the source gave no value, not zero.
	// Names mirror the Ballerina entity-service CaseResponse record.
	SLAResponseTime       *string    `json:"slaResponseTime"`
	ClosedBy              *EntityRef `json:"closedBy"`
	CloseNotes            *string    `json:"closeNotes"`
	HasAutoClosed         *bool      `json:"hasAutoClosed"`
	EngagementStartDate   *string    `json:"engagementStartDate"`
	EngagementEndDate     *string    `json:"engagementEndDate"`
	EngagementPaymentType *string    `json:"engagementPaymentType"`
	// Duration is the upstream's own humanised elapsed-time string
	// (e.g. "247 Days 4 Hours 31 Minutes"), passed through rather than parsed —
	// it is display text, not a computable interval.
	Duration *string `json:"duration"`
	// EscalationLevel is the level id ("0".."5"), the same vocabulary the
	// escalationLevel request filter accepts, so the value round-trips. Rendering
	// it as a label is the caller's concern.
	EscalationLevel *string `json:"escalationLevel"`
	IsEscalated     *bool   `json:"isEscalated"`
	// IsInternal is work_item.is_internal: customers and the customer portal
	// never see this case, so its events email WSO2 staff only.
	IsInternal bool `json:"isInternal"`
}

// Tag is a free-text label attached to a case via ServiceNow's generic
// label/label_entry mechanism. Color is optional because not every label in SN
// carries a display color.
type Tag struct {
	ID    string  `json:"id"`
	Label string  `json:"label"`
	Color *string `json:"color"`
}

// CaseFieldFilter is a single predicate in a case search's generic filter
// expression array: "field op values". Replaces what used to be dozens of
// individually named filter fields (types, states, severities, projectIds, ...)
// on SearchCasesFilters, so a new filtering capability no longer needs a new
// named field threaded through every layer -- see ParseCaseFieldFilters in the
// service package for the field/op enum and translation into the internal,
// per-backend representation.
type CaseFieldFilter struct {
	Field  string   `json:"field"`
	Op     string   `json:"op"`
	Values []string `json:"values,omitempty"`
}

// SearchCasesFilters is the case-search filter contract. SearchQuery stays
// special-cased (a free-text match, not a field predicate); every other
// criterion is expressed as an entry in Filters.
type SearchCasesFilters struct {
	SearchQuery string            `json:"searchQuery,omitempty"`
	Filters     []CaseFieldFilter `json:"filters,omitempty"`
	// AnyOf expresses cross-field OR: each entry is a branch whose own
	// Filters array is ANDed together; the branches themselves are OR'd
	// against each other, and the whole AnyOf result is ANDed with Filters
	// Only fields with a direct, non-subquery mapping are supported inside a
	// branch -- see service.ParseCaseFieldFilterGroups for the exact supported
	// field set.
	AnyOf []CaseFilterBranch `json:"anyOf,omitempty"`
}

// CaseFilterBranch is one branch of SearchCasesFilters.AnyOf: a set of
// CaseFieldFilter predicates ANDed together. Wrapping the predicate array in
// an object (rather than expressing a branch as a bare array) keeps the AND
// semantics of the inner array explicit and named.
type CaseFilterBranch struct {
	Filters []CaseFieldFilter `json:"filters"`
}

// ParsedCaseFilters is the internal, named-field representation that
// SearchCasesFilters.Filters is translated into by
// service.ParseCaseFieldFilters. Both CaseService backends (ServiceNow and
// Postgres) and the Postgres repository consume this shape rather than
// re-parsing the wire-level generic filter array themselves, so this is
// where the pre-redesign per-field validation and query/payload-building
// logic still lives, unchanged.
type ParsedCaseFilters struct {
	Types         []string
	ProjectIDs    []string
	DeploymentIDs []string
	// ExcludeProjectIDs filters to cases whose project is NOT one of these
	// project UUIDs (optional). Inverse of ProjectIDs, and the two are
	// independent: a request may carry either, both, or neither.
	ExcludeProjectIDs []string
	States            []CaseState
	Severities        []CaseSeverity
	IssueTypes        []CaseIssueType
	EngagementTypes   []EngagementType
	// SalesRegions filters to cases whose parent account's sales region is one of
	// these values (optional). Matched case-insensitively on trimmed values. Only
	// the relational data source supports it; the other backing data source
	// rejects it rather than dropping the predicate and widening the result set.
	SalesRegions      []string
	ClosedStartDate   *time.Time
	ClosedEndDate     *time.Time
	ResolvedStartDate *time.Time
	ResolvedEndDate   *time.Time
	StartCreatedDate  *time.Time
	EndCreatedDate    *time.Time
	StartUpdatedDate  *time.Time
	EndUpdatedDate    *time.Time
	CreatedBy         []string
	// CreatedByMe is true when the array carried a createdBy+eq current-user
	// placeholder filter. The ServiceNow backend forwards this as-is (Ballerina
	// resolves the caller itself); the Postgres backend folds the caller's
	// resolved email into CreatedBy, exactly as the old createdByMe:true
	// request field did.
	CreatedByMe     bool
	WorkStates      []CaseWorkState
	AssignedUserIDs []string
	ProductNames    []string
	// ProductVersions (productVersion in) keeps the cases whose deployed
	// product has one of these versions, exactly as product_version records
	// them ("4.3.0"). Only with ProductNames naming one product.
	ProductVersions []string
	// ExcludeProductNames (product notIn) keeps the cases whose deployed
	// product's name is none of these, including cases without a deployed
	// product. Inverse of ProductNames.
	ExcludeProductNames []string
	// Regions (region in) keeps the cases whose account's region
	// (account.region, as the account page shows it) is one of these,
	// ignoring case and surrounding spaces.
	Regions []string
	// ExcludeRegions (region notIn) keeps the cases whose account's region is
	// none of these, including cases without an account or a region. Inverse
	// of Regions.
	ExcludeRegions []string
	// ExcludeStates filters to cases whose state is NOT one of these values
	// (optional). Inverse of States, and the two are independent: a request may
	// carry either, both, or neither. Only the backing data source that models
	// case state supports it; the relational backend rejects it rather than
	// dropping the predicate, since silently ignoring an exclusion widens the
	// result set instead of narrowing it.
	ExcludeStates []CaseState
	// Tags filters cases by attached free-text label. Works end-to-end: ServiceNow's
	// CaseUtils.searchCases honors filters.tags, and Ballerina's CaseSearchFilters
	// forwards it.
	Tags []string
	// ExcludeTags filters to cases NOT carrying any of these free-text tag labels
	// (optional). Inverse of Tags. Works end-to-end: ServiceNow's CaseUtils.searchCases
	// honors filters.excludeTags, and Ballerina's CaseSearchFilters declares it.
	ExcludeTags []string
	// ParentID filters to child cases of this case (the hierarchical major-case/
	// child-case relationship set via the case PATCH parentId field). Not yet
	// available in the backing service.
	ParentID *string
	// Number filters to the case whose human-readable case number (e.g.
	// "CS0441174") exactly matches (optional). Exact match against ServiceNow's
	// `number` column, routed as a first-class filter rather than through the
	// free-text SearchQuery scan.
	Number *string
	// InternalID filters to the case whose WSO2 case id exactly matches
	// (optional). Exact match against ServiceNow's `u_wso2_case_id` column,
	// routed as a first-class filter rather than through the free-text
	// SearchQuery scan.
	InternalID *string
	// ProjectOnboardingStatuses filters to cases whose parent project's onboarding
	// status is one of these values (optional; free-text SN choice labels, e.g.
	// "Completed", "Not-Applicable" -- not a closed enum at this layer).
	ProjectOnboardingStatuses []string
	// ExcludeProjectOnboardingStatuses filters to cases whose parent project's
	// onboarding status is NOT one of these values (optional; same free-text
	// vocabulary as ProjectOnboardingStatuses). Inverse of that field --
	// e.g. values: ["In-Progress"] means "onboarding status is not in progress".
	ExcludeProjectOnboardingStatuses []string
	// ProjectTypeNames filters to cases whose parent project's type is one of
	// these project-type names, e.g. "Subscription" (optional; the backing data
	// source matches project type by name, not by id).
	ProjectTypeNames []string
	// CreTeamIDs filters to cases whose parent account's CRE (Customer Renewal &
	// Expansion) team is one of these team UUIDs (optional).
	CreTeamIDs []string
	// SreTeamIDs filters to cases whose parent account's SRE (Site Reliability
	// Engineering) team is one of these team UUIDs (optional).
	SreTeamIDs []string
	// AccountIDs filters to cases belonging to one of these customer_account UUIDs (optional).
	AccountIDs []string
	// ExcludeAccountIDs filters to cases whose parent account is NOT one of
	// these customer_account UUIDs (optional). Inverse of AccountIDs, and the
	// two are independent: a request may carry either, both, or neither.
	ExcludeAccountIDs []string
	// Unassigned, when true, filters to cases with no assigned engineer. false and
	// omitted are treated identically (optional).
	Unassigned bool
	// ResolutionNotesEmpty, when true, filters to cases with empty resolution notes.
	// false and omitted are treated identically (optional).
	ResolutionNotesEmpty bool
	// TaskSLAFilter filters cases by Task SLA businessElapsedPercent range (optional).
	// Populated from the "taskSLABusinessElapsedPercent" filter field's gte/lte bounds.
	// Implemented as an EXISTS over sla_live (case_repo.go).
	TaskSLAFilter *TaskSLAFilter
	// EscalationLevels filters cases to one of these escalation level ids ("0"-"5"),
	// from the "escalationLevel" filter field's in values (optional).
	EscalationLevels []string
	// HasActiveEscalation filters cases by whether they carry an active
	// escalation, from the "escalation" filter field's isEmpty/isNotEmpty op
	// (optional; nil means no filter on this field).
	HasActiveEscalation *bool
	// HasBreachedSLA filters cases to those with a currently-breached SLA
	// against the 10 named SLA definitions, from the "slaBreached" filter
	// field's eq value (optional; nil means no filter on this field). Wire
	// field on the SN payload: "slaBreached". Same EXISTS-over-sla_live
	// filter as TaskSLAFilter above.
	HasBreachedSLA *bool
	// HasActiveAccountEscalation filters cases to those whose parent ACCOUNT
	// has an active escalation (active_account_escalation.state IN 100,101),
	// from the "accountEscalationActive" filter field's eq value (optional;
	// nil means no filter on this field). Wire field: "accountEscalationActive".
	//
	// Distinct from HasActiveEscalation above: HasActiveEscalation filters by
	// whether the CASE ITSELF carries an active escalation; this field
	// filters by whether the case's parent ACCOUNT has one, regardless of
	// whether this specific case is escalated.
	HasActiveAccountEscalation *bool
	// OrGroups: see SearchCasesFilters.AnyOf doc comment. Each entry is one
	// parsed, ANDed branch; branches are OR'd together by the SN adapter.
	OrGroups []CaseFilterGroup

	// EnteredStateLabels (stateEntered in) keeps the cases whose logged state
	// history (work_item_activity "state" rows) has a change INTO one of these
	// states, whatever the case's state is now, and EnteredStartDate /
	// EnteredEndDate (stateEnteredOn gte / lte) bound when that change was
	// logged. Each value is the state's display label, lower-cased, as the
	// history records it ("waiting on wso2"). A case that entered a state
	// several times matches once.
	EnteredStateLabels []string
	EnteredStartDate   *time.Time
	EnteredEndDate     *time.Time
}

// CaseFilterGroup is one ANDed branch of a SearchCasesFilters.AnyOf entry.
// Deliberately narrower than ParsedCaseFilters: only fields with a direct,
// non-subquery ServiceNow field mapping are supported inside an OR branch (no
// taskSLAFilter/parentId/createdBy/date-range/
// projectOnboardingStatus/projectType/creTeam/sreTeam/resolutionNotes/
// unassigned/hasActiveEscalation) -- service.ParseCaseFieldFilterGroups
// rejects any of those fields inside a branch with a validation error, they
// remain usable only via the top-level (AND-only) Filters array.
type CaseFilterGroup struct {
	Types            []string
	States           []CaseState
	Severities       []CaseSeverity
	EngagementTypes  []EngagementType
	IssueTypes       []CaseIssueType
	WorkStates       []CaseWorkState
	ProjectIDs       []string
	DeploymentIDs    []string
	AssignedUserIDs  []string
	EscalationLevels []string
	// SalesRegions filters this branch to cases whose parent account's sales
	// region is one of these values (optional). Same semantics as
	// ParsedCaseFilters.SalesRegions, scoped to this OR branch.
	SalesRegions []string
	// Tags filters this branch to cases carrying at least one of these
	// free-text tag labels (optional). Same semantics as
	// ParsedCaseFilters.Tags, scoped to this OR branch.
	Tags []string
	// ExcludeTags filters this branch to cases NOT carrying any of these
	// free-text tag labels (optional). Same semantics as
	// ParsedCaseFilters.ExcludeTags, scoped to this OR branch.
	ExcludeTags []string
}

// TaskSLAFilter specifies a range of business-elapsed-percent values for Task SLA
// filtering. Cases are matched if they have at least one Task SLA record where
// businessElapsedPercent falls within [MinBusinessElapsedPercent,
// MaxBusinessElapsedPercent] inclusive.
type TaskSLAFilter struct {
	MinBusinessElapsedPercent *int
	MaxBusinessElapsedPercent *int
}

// SearchCasesRequest is the input for a case search operation.
// All filter fields are optional and nested under Filters. SortBy defaults to createdOn desc.
type SearchCasesRequest struct {
	Filters SearchCasesFilters `json:"filters"`
	// Parsed is populated by the service layer (service.ParseCaseFieldFilters)
	// from Filters.Filters before the request reaches a CaseService backend or
	// the Postgres repository; it carries no wire representation of its own.
	Parsed     ParsedCaseFilters `json:"-"`
	SortBy     CaseSort          `json:"sortBy"`
	Pagination Pagination        `json:"pagination"`
	// GroupBy, when set, returns aggregated counts per value of the named field
	// instead of a case list (see Groups on SearchCasesResponse). Only fields
	// backed by a small fixed enum are groupable; see the ServiceNow adapter's
	// caseGroupByFieldValues for the supported set. Requires ServiceNow data
	// source.
	GroupBy string `json:"groupBy,omitempty"`
	// SkipTotal asks the search not to count every matching record. The response's
	// total is then TotalNotComputed (-1) and only the requested page is read.
	// For callers that never show a total, such as global search. Ignored when
	// GroupBy is set (the totals are the bucket counts).
	SkipTotal bool `json:"skipTotal,omitempty"`
	// CountOnly is the mirror image of SkipTotal: the search runs only the
	// COUNT query and skips the page query entirely, returning Cases as an
	// empty slice. For a count or pie dashboard widget, whose only use for an
	// ordinary search is reading Total off it -- the page query it would
	// otherwise also pay for is never read and its one row is thrown away.
	// Rejected together with SkipTotal (there would be nothing left to
	// compute); Postgres data source only.
	CountOnly bool `json:"countOnly,omitempty"`
	// ExcludeFields names response fields to leave out of every returned row,
	// for a list that never shows them and would otherwise download them for
	// nothing (a case description can be megabytes of rich text). Only
	// SearchExcludeFieldDescription is supported; any other value is rejected.
	// An excluded field comes back null, the same as a case with no value, and
	// the Postgres data source does not read the column at all. Filtering on the
	// field (searchQuery) is unaffected. Omitted or empty changes nothing.
	ExcludeFields []string `json:"excludeFields,omitempty"`
}

// SearchExcludeFieldDescription is the one ExcludeFields value supported today.
const SearchExcludeFieldDescription = "description"

// ExcludesField reports whether name is listed in ExcludeFields.
func (r SearchCasesRequest) ExcludesField(name string) bool {
	for _, f := range r.ExcludeFields {
		if f == name {
			return true
		}
	}
	return false
}

// AggregateCasesRequest is the input for the dedicated case aggregate
// aggregation endpoint. Unlike SearchCasesRequest.GroupBy (which returns a
// bucket per value of a small fixed enum, computed client-side as one search
// per value), this drives a single server-side aggregation over an
// open-ended field such as account, capped to the top MaxGroups buckets with
// the remainder folded into AggregateResponse.OthersCount.
type AggregateCasesRequest struct {
	Filters SearchCasesFilters `json:"filters"`
	// GroupBy selects the field to aggregate by (e.g. "account", "state",
	// "severity", "type"). Required.
	GroupBy string `json:"groupBy"`
	// MaxGroups caps the number of returned buckets to the top MaxGroups by
	// count; the rest are folded into AggregateResponse.OthersCount (optional;
	// the backing service applies a default when omitted).
	MaxGroups int `json:"maxGroups,omitempty"`
}

// CaseGroup is one bucket in a grouped case-search result: Key is the group's
// field value (e.g. a CaseState string), Count is the number of matching cases.
type CaseGroup struct {
	Key   string `json:"key"`
	Count int    `json:"count"`
}

// AggregateBucket is one aggregated bucket in a server-side aggregate result.
// Key is the backing service's raw group value; Label is its human-readable
// display form (identical to Key when the grouped field has no separate
// label, e.g. an already-friendly account name). Count is the number of
// matching records whose value of the grouped field falls in this bucket.
//
// TotalMinutes is set only by POST /time-cards/aggregate (the summed time
// logged on the bucket's cards); every other aggregate leaves it nil, so
// their responses carry no such field.
type AggregateBucket struct {
	Key          string `json:"key"`
	Label        string `json:"label"`
	Count        int    `json:"count"`
	TotalMinutes *int   `json:"totalMinutes,omitempty"`
}

// AggregateResponse is the shared result shape for every resource's dedicated
// aggregate endpoint (cases, incidents, problems, change requests,
// incident tasks). Groups holds the top buckets by count, capped at the
// request's MaxGroups when set; OthersCount folds every bucket beyond that
// cap into a single count. TotalRecords is the total number of records
// matching the request's filters, and always equals the sum of Groups'
// counts plus OthersCount.
//
// OthersMinutes and TotalMinutes are the minute counterparts of OthersCount
// and TotalRecords, set (like AggregateBucket.TotalMinutes) only by
// POST /time-cards/aggregate.
type AggregateResponse struct {
	Groups        []AggregateBucket `json:"groups"`
	OthersCount   int               `json:"othersCount"`
	TotalRecords  int               `json:"totalRecords"`
	OthersMinutes *int              `json:"othersMinutes,omitempty"`
	TotalMinutes  *int              `json:"totalMinutes,omitempty"`
}

// CaseVolumeTrendRequest is the input for POST /cases/volume-trend: a count
// of cases opened and closed per day (or per week or month of a fixed
// window), for dashboard widgets. Deliberately narrow (unlike
// AggregateCasesRequest's open-ended groupBy): this backs one chart, not a
// platform, so the two series (opened, closed) are fixed.
type CaseVolumeTrendRequest struct {
	Filters SearchCasesFilters `json:"filters"`
	// Days is the size of the trailing window, ending today (UTC). Optional;
	// the service applies a default (30) when omitted and rejects a value
	// outside 1-90. Not allowed together with StartDate/EndDate.
	Days int `json:"days,omitempty"`
	// StartDate and EndDate are a fixed window instead of the trailing one:
	// both inclusive UTC calendar days, each a plain YYYY-MM-DD or a relative
	// date placeholder (__today__, __startOfMonth:-1__, ...). Optional, but
	// one needs the other.
	StartDate string `json:"startDate,omitempty"`
	EndDate   string `json:"endDate,omitempty"`
	// Bucket is how a fixed window's days are grouped into points: "day"
	// (the default, at most 90 days), "week" (Monday to Sunday, at most 54
	// weeks: a whole leap year that starts on a Sunday) or "month" (at most 24 months). Only with StartDate/EndDate.
	Bucket string `json:"bucket,omitempty"`
}

// CaseVolumeTrendPoint is one point's count in a CaseVolumeTrendSeries. Date
// is a plain YYYY-MM-DD (UTC calendar day), matching this codebase's other
// date-only wire fields. For a "week" or "month" bucket, Date is the bucket's
// first day and EndDate its last, both clipped to the requested window, so
// the two are exactly the days the count covers; EndDate is absent for a
// day point.
type CaseVolumeTrendPoint struct {
	Date    string `json:"date"`
	EndDate string `json:"endDate,omitempty"`
	Count   int    `json:"count"`
}

// CaseVolumeTrendSeries is one named line in a CaseVolumeTrendResponse
// ("Opened" or "Closed"), with one point per day (or bucket) in the
// requested window, in chronological order. A day with no matching cases is
// still present, with Count 0 -- the chart draws a continuous line.
type CaseVolumeTrendSeries struct {
	Label  string                 `json:"label"`
	Points []CaseVolumeTrendPoint `json:"points"`
}

// CaseVolumeTrendResponse is the result of a case-volume trend query: always
// exactly two series, "Opened" (by created date) and "Closed" (by closed
// date, own-type only -- see caseLikeOwnClosedOnColumn's doc comment).
type CaseVolumeTrendResponse struct {
	// Days is the number of days the window covers.
	Days int `json:"days"`
	// StartDate, EndDate and Bucket echo a fixed window's resolved bounds
	// and grouping; all absent for the trailing window.
	StartDate string                  `json:"startDate,omitempty"`
	EndDate   string                  `json:"endDate,omitempty"`
	Bucket    string                  `json:"bucket,omitempty"`
	Series    []CaseVolumeTrendSeries `json:"series"`
}

// CaseVolumeDayCount is the opened/closed count for one UTC calendar day --
// the unit CaseVolumeTrend computes and the Redis-backed cache in front of
// it stores. Lives in domain (not repository) specifically so internal/cache
// can share it without importing internal/repository, the same layering
// every other cached type (e.g. UserDetail) already follows. Not a wire
// type of its own; the service assembles CaseVolumeTrendResponse's two
// named series from a map of these, keyed by day.
type CaseVolumeDayCount struct {
	Opened int `json:"opened"`
	Closed int `json:"closed"`
}

// SearchCaseView is the unified case representation returned in search results.
// Fields absent for a given data source are nil.
type SearchCaseView struct {
	ID string `json:"id"`
	// InternalID (work_item.wso2_id) stays a required, non-nullable string
	// -- see domain.Case's own doc comment for why.
	InternalID string `json:"internalId"`
	Number     string `json:"number"`
	CreatedOn  string `json:"createdOn"`
	UpdatedOn  string `json:"updatedOn"`
	// CreatedBy is the canonical user reference for the case creator. Its id is
	// populated only where the backing data source already supplies one, and
	// null otherwise: see UserReference.
	CreatedBy      *UserReference `json:"createdBy"`
	Subject        *string        `json:"subject"`
	Description    *string        `json:"description"`
	IssueType      *string        `json:"issueType"`
	State          *string        `json:"state"`
	Severity       *string        `json:"severity"`
	Catalog        *EntityRef     `json:"catalog"`
	CatalogItem    *EntityRef     `json:"catalogItem"`
	AssignedTeam   *EntityRef     `json:"assignedTeam"`
	Product        *EntityRef     `json:"product"`
	EngagementType *string        `json:"engagementType"`
	WorkState      *string        `json:"workState"`
	Type           string         `json:"type"`
	// Project is null for a case with no project linked -- a real, valid
	// state on the Postgres data source (work_item.project_id has no NOT
	// NULL constraint).
	Project *EntityRef `json:"project"`
	// ProjectKey is the project's short human-readable key (e.g. "TESTQUERYSUB"); null when unknown.
	ProjectKey      *string    `json:"projectKey"`
	Deployment      *EntityRef `json:"deployment"`
	DeployedProduct *EntityRef `json:"deployedProduct"`
	// AssignedEngineer is the canonical user reference for the assigned
	// engineer. Its id is populated from the assignee id the response already
	// carries. Null when unassigned.
	AssignedEngineer *UserReference `json:"assignedEngineer"`
	ParentCase       *EntityRef     `json:"parentCase"`
	RelatedCase      *EntityRef     `json:"relatedCase"`
	Conversation     *EntityRef     `json:"conversation"`
	// AccountDetails is the case's account reference, including support tier
	// (Type) and the account's CRE/SRE teams where known; null when the case has
	// no account.
	AccountDetails *AccountRef `json:"account"`
	// BestCaseFixEta is the internal-only best-case fix-commitment date, as a
	// date-only "YYYY-MM-DD" string, read from work_item.best_case_eta the same way GetCaseByID
	// already does; null when unset. CSM-engineer-facing only, never shared
	// with the customer.
	BestCaseFixEta *string `json:"bestCaseFixEta"`
	// MostLikelyFixEta is the internal-only most-likely fix-commitment date, as
	// a date-only "YYYY-MM-DD" string, read from work_item.most_likely_eta the same way GetCaseByID
	// already does; null when unset. CSM-engineer-facing only, never shared
	// with the customer.
	MostLikelyFixEta *string `json:"mostLikelyFixEta"`
	// WorstCaseFixEta is the internal-only worst-case fix-commitment date, as a
	// date-only "YYYY-MM-DD" string, read from work_item.worst_case_eta the same way GetCaseByID
	// already does; null when unset. CSM-engineer-facing only, never shared
	// with the customer.
	WorstCaseFixEta *string `json:"worstCaseFixEta"`
	// EscalationLevel is the case's current escalation level -- see
	// CaseView.EscalationLevel's doc comment.
	EscalationLevel *string `json:"escalationLevel"`
	// ResolvedOn is the time the case moved to solution proposed, as a UTC
	// RFC 3339 string. Null if it never did.
	ResolvedOn *string `json:"resolvedOn"`
	// ClosedOn is the time the case was closed, as a UTC RFC 3339 string.
	// Null if it is not closed.
	ClosedOn *string `json:"closedOn"`
}

// SearchCasesResponse is the paginated result of a case search. When the
// request set GroupBy, Groups is populated instead of Cases (Cases is nil).
//
// Total means different things in the two modes. Ungrouped, it is the total
// matching record count. Grouped, it is the sum of the returned Groups' counts,
// which is the number of matching cases whose value of the grouped field is one
// of the enumerated buckets -- a case carrying a value outside that fixed set
// (a state or type added in the backing data source but not yet in the
// service's enum) is counted in no bucket and so is excluded from Total. Do not
// read a grouped Total as "all cases matching the filters"; issue the same
// search without GroupBy for that number.
type SearchCasesResponse struct {
	Cases  []SearchCaseView `json:"cases"`
	Groups []CaseGroup      `json:"groups,omitempty"`
	Total  int              `json:"total"`
	Offset int              `json:"offset"`
	Limit  int              `json:"limit"`
}

// UpdateCaseRequest is the input for PATCH /cases/{id}.
// At least one of State, Severity, WorkState, WatchList, AssigneeEmail, ParentID, RelatedCaseID,
// AutocloseHoldUntil, Subject, Description, DeploymentID, DeployedProductID,
// BestCaseFixEta, MostLikelyFixEta, or WorstCaseFixEta must be provided.
// State, Severity, WorkState, WatchList, AssigneeEmail, and ParentID are mutually exclusive of
// each other and of every other field in this request. RelatedCaseID, AutocloseHoldUntil,
// Subject, Description, DeploymentID, DeployedProductID, BestCaseFixEta, MostLikelyFixEta, and
// WorstCaseFixEta may be combined with each other in any subset within a single request.
// (AutocloseHoldUntil is supported for every case type except announcements,
// which have no auto-closure sequence.)
// An explicitly empty WatchList clears the case's watch list and counts as a provided field.
// ResolutionCode, Cause, and CloseNotes are optional resolution fields only allowed when
// State is closed or solution_proposed.
type UpdateCaseRequest struct {
	ID string `json:"-"`
	// ExpectedState, set by the service and never read from a request body, is the
	// state the service's checks were made against. The repository refuses the
	// write when the locked row is in another state, so a concurrent change cannot
	// slip past a check that skipped the resolution fields for an unchanged state.
	ExpectedState *CaseState     `json:"-"`
	State         *CaseState     `json:"state"`
	Severity      *CaseSeverity  `json:"severity"`
	WorkState     *CaseWorkState `json:"workState"`
	// Type transfers the case to another type. One of
	// "case" / "engagement" / "security_report_analysis" / "service_request" —
	// "announcement" and the hosting_* types are system-managed and are never
	// transfer targets. EngagementType and EngagementPaymentType are both required
	// alongside Type when transferring into "engagement"; CatalogID/CatalogItemID
	// (and optionally Variables) are required alongside Type when transferring into
	// "service_request". Neither combination is meaningful for any other Type
	// value and both are rejected if supplied otherwise.
	Type                  *string                `json:"type"`
	EngagementType        *EngagementType        `json:"engagementType"`
	EngagementPaymentType *EngagementPaymentType `json:"engagementPaymentType"`
	// IssueType classifies the case when transferring to type "case". Required in that
	// transfer and rejected for every other target type: the backing data source stores
	// issue type only on Incident/Query records.
	IssueType     *CaseIssueType `json:"issueType"`
	CatalogID     *string        `json:"catalogId"`
	CatalogItemID *string        `json:"catalogItemId"`
	// Variables answers the target catalog item's questions, same shape as
	// CreateCaseRequest.Variables. Optional even when transferring into
	// service_request -- a catalog item with no questions has nothing to answer.
	Variables []Variable `json:"variables"`
	// WatchList replaces the case's watch list wholesale with the given watcher
	// emails (Customer Portal / Ballerina). Platform user UUIDs are still
	// accepted and resolved to emails for CSM callers. It is a pointer so an
	// absent field and an explicitly empty list are distinguishable: nil leaves
	// the watch list untouched, while an empty list clears it.
	WatchList *[]string `json:"watchList"`
	// AddWatchers and RemoveWatchers change the watch list by delta, as platform
	// user UUIDs, instead of replacing it: the server applies them in one
	// transaction against whatever list is stored at that moment, so a caller
	// working from a stale copy cannot drop a watcher someone else added after
	// it loaded the case (WatchList can, as it is a full replacement). Adding
	// someone already watching and removing someone not watching are no-ops.
	// Same exclusivity as WatchList (not combinable with it or any other field);
	// the two may be sent together but must not name the same user. Supported
	// for the PostgreSQL data source only.
	AddWatchers    []string `json:"addWatchers"`
	RemoveWatchers []string `json:"removeWatchers"`
	// AssigneeEmail uses json.RawMessage to preserve three states: nil/empty = omit,
	// "null" = clear (unassign), `"value"` = set -- mirroring
	// UpdateAttachmentRequest.Description, since a plain *string cannot tell an omitted
	// field apart from an explicit null.
	AssigneeEmail  json.RawMessage     `json:"assigneeEmail"`
	ResolutionCode *CaseResolutionCode `json:"resolutionCode"`
	Cause          *CaseCause          `json:"cause"`
	CloseNotes     *string             `json:"closeNotes"`
	// ParentID links this case (typically a service request) to another task-derived
	// record (case, incident, change request, or problem) as its parent. Platform UUID,
	// converted to the backing data source's internal id before dispatch. This is the
	// native hierarchical "major case / child case" relationship — subject to the
	// close-gating rule that rejects closing a case with open children.
	ParentID *string `json:"parentId"`
	// RelatedCaseID links this case to another case via a looser, non-hierarchical
	// cross-link, not subject to any close-gating rule. Platform UUID.
	RelatedCaseID *string `json:"relatedCaseId"`
	// AutocloseHoldUntil places the case on hold in ServiceNow's staged auto-closure
	// sequence: internally sets u_autoclosure_step = ON_HOLD and u_autoclosure_state_time
	// to this date together, mirroring the real UX (an engineer picks a hold-until date).
	// This is the only supported write against the auto-closure sequence — the raw step
	// enum is not freely settable. Not supported for announcements (a 400: they
	// have no auto-closure sequence). It is stored in the extension table's
	// autoclosure_step/autoclosure_state_on.
	//
	// The hold is a calendar day, and the day is the UTC date of this instant: send the chosen
	// day at 00:00 UTC (2026-10-22T00:00:00Z holds until 22 Oct). An instant at the end of the
	// chosen day in a timezone west of UTC is already the next UTC day (23:59 on 22 Oct in
	// New York is 03:59 on 23 Oct UTC) and would hold a day late, so a client must not derive
	// the instant from local end-of-day.
	AutocloseHoldUntil *time.Time `json:"autocloseHoldUntil"`
	// Subject updates the case's short description/title.
	Subject *string `json:"subject"`
	// Description updates the case's full description.
	Description *string `json:"description"`
	// DeploymentID moves the case to a different deployment. Platform UUID.
	DeploymentID *string `json:"deploymentId"`
	// DeployedProductID moves the case to a different deployed product. Platform UUID.
	DeployedProductID *string `json:"deployedProductId"`
	// BestCaseFixEta sets the internal-only best-case fix-commitment date
	// (ServiceNow u_best_case_fix_eta), as a date-only "YYYY-MM-DD" string.
	BestCaseFixEta *string `json:"bestCaseFixEta"`
	// MostLikelyFixEta sets the internal-only most-likely fix-commitment date
	// (ServiceNow u_most_likely_fix_eta), as a date-only "YYYY-MM-DD" string.
	MostLikelyFixEta *string `json:"mostLikelyFixEta"`
	// WorstCaseFixEta sets the internal-only worst-case fix-commitment date
	// (ServiceNow u_worst_case_fix_eta), as a date-only "YYYY-MM-DD" string.
	WorstCaseFixEta *string `json:"worstCaseFixEta"`
	// AddPublicComment, when true and at least one of the 3 fix-ETA fields above is
	// set in the same request, posts a customer-visible comment summarizing the fix
	// ETA (built from Product + PublicTicket + the 3 ETA dates), mirroring ServiceNow's
	// "Share Fix ETA" CWF action. Ignored (no comment posted) when false or omitted,
	// but the 3 ETA fields still update either way. Currently rejected with a 400.
	AddPublicComment *bool `json:"addPublicComment"`
	// Product names the product the fix ETA applies to, echoed into the public comment.
	// Currently rejected with a 400 (not supported).
	Product *string `json:"product"`
	// PublicTicket is the public-facing ticket/issue reference (e.g. a public GitHub
	// issue) echoed into the public comment. Currently rejected with a 400 (not
	// supported).
	PublicTicket *string `json:"publicTicket"`
	// Acknowledge, when true, claims the case for the calling engineer: it records
	// them as the acknowledger if nobody has acknowledged it yet, and otherwise
	// succeeds without changing anything (the response then carries
	// AlreadyAcknowledged). Only true is accepted — there is no unacknowledge — and
	// it cannot be combined with any other field in the same request. Requires an
	// elevated support role.
	Acknowledge *bool `json:"acknowledge"`
	// WorkaroundProvided marks (true) or recalls (false) the case's workaround.
	// Unlike Acknowledge, both true and false are meaningful and accepted -- this
	// is a toggle, not a one-way claim. Marking it stamps the calling engineer as
	// the provider and pauses the case's Workaround SLA clock; recalling clears both.
	WorkaroundProvided *bool `json:"workaroundProvided"`
	// MarkFixIssued, when true, records that a fix has been issued for the case:
	// it stamps work_item.fix_issued_on with the current time if it isn't already set,
	// and otherwise succeeds without changing anything (first-write-wins, same
	// shape as Acknowledge -- there is no un-mark). Only true is accepted -- like
	// Acknowledge, there is no unmark path -- and it cannot be combined with any
	// other field in the same request.
	MarkFixIssued *bool `json:"markFixIssued"`
	// ActorEmail is set only by an M2M caller that has no x-user-id-token to
	// resolve an acting user from (e.g. a third-party consumer calling
	// through csm-integration-service's PatchCase). The handler checks the
	// caller's own x-jwt-assertion client id against the trusted M2M client
	// set (config.Config.M2MClientIDs) before honoring it -- an arbitrary
	// caller-supplied value is never trusted as-is, since that would let any
	// caller claim to be any user. Mutually exclusive with a real
	// x-user-id-token on the same request, and only meaningful alongside
	// MarkFixIssued today -- the only UpdateCase branch an M2M-only caller
	// (no forwarded end-user identity) can reach on the Postgres data source.
	// Stored verbatim (trimmed, not lowercased) as work_item_activity's
	// created_by/user_email -- despite the field's name, it is not required
	// to be a real email address; a configured display label (e.g. a team or
	// system name) is an intended use, not a misuse.
	ActorEmail *string `json:"actorEmail,omitempty"`
	// InternalSeverityWrite is set only by caseService.updateServiceRequestSeverity,
	// after it has checked the caller may set a service request's severity. The
	// repository refuses a severity write on a service request without it, so no
	// other path can reach that write. Never read from the request body.
	InternalSeverityWrite bool `json:"-"`
	// AdminReopen moves a closed case to any other state, bypassing the
	// normal state-transition table (closed has no entry in either table in
	// case_state_transitions.go -- it is otherwise terminal for every
	// caller). Only honored when the case's current state is actually
	// closed, the caller is internal (isInternalCaller in UpdateCase), AND
	// the caller's own client id is the configured CSM portal backend's
	// (CaseService.csmPortalClientID) -- isInternalCaller alone only
	// distinguishes WSO2 staff from an external/customer caller, not an
	// admin from any other internal user, so the client-id check is what
	// actually ties this bypass to apps/csm-portal/backend's own, separate
	// PermAdmin check, which is the only place the real "is this caller an
	// admin" decision is made. apps/csm-portal/backend is the only intended
	// source of this field -- it sets it itself, after its own PermAdmin
	// check, and never forwards whatever a client sent for this key
	// verbatim. Only true is meaningful; omit it rather than sending false.
	AdminReopen *bool `json:"adminReopen,omitempty"`
	// ReopenReason is an optional free-text note on why the case was
	// reopened, stored only when AdminReopen moves it out of closed. It is
	// write-only: never echoed in UpdateCaseResponse/UpdatedCase, never
	// returned by any other read of the case, and never shown in any UI.
	// Ignored unless AdminReopen is also true.
	ReopenReason *string `json:"reopenReason,omitempty"`
}

// UpdateCaseResponse is the response for PATCH /cases/{id}.
type UpdateCaseResponse struct {
	Message string      `json:"message"`
	Case    UpdatedCase `json:"case"`
	// Warnings lists non-fatal notices about what the update did that the caller
	// may want to show: the update succeeded either way. Absent when there is
	// none. Today the only one is ResponseWarningSeverityDowngraded.
	Warnings []ResponseWarning `json:"warnings,omitempty"`
}

// ResponseWarningSeverityDowngraded is the ResponseWarning code returned when a
// case moved to a service request had a severity a service request cannot hold
// (catastrophic) and was stored one level lower (critical). From and To are the
// severity values, in the wire vocabulary of CaseSeverity.
const ResponseWarningSeverityDowngraded = "SEVERITY_DOWNGRADED"

// ResponseWarning is a machine-readable, non-fatal notice attached to a
// successful response. Code is a stable identifier to build UI on; Message is
// English text for logs and fallback display; From and To are set when the
// warning describes a value that was changed.
type ResponseWarning struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	From    string `json:"from,omitempty"`
	To      string `json:"to,omitempty"`
}

// CaseLabelRef is a generic id/label pair returned by ServiceNow for choice-list fields.
type CaseLabelRef struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// UpdatedCase carries the fields of a case that may change after an update.
type UpdatedCase struct {
	ID        string        `json:"id"`
	UpdatedOn time.Time     `json:"updatedOn"`
	UpdatedBy string        `json:"updatedBy,omitempty"`
	State     *CaseState    `json:"state,omitempty"`
	Severity  *CaseSeverity `json:"severity,omitempty"`
	// Type echoes the case's new type back on a successful transfer.
	// EngagementType/CatalogID/CatalogItemID/Variables aren't echoed -- same as every
	// other field this update accepts alongside a type-defining field (subject,
	// description, deploymentId, ...), none of which echo back either.
	Type       string               `json:"type,omitempty"`
	WorkState  *CaseWorkState       `json:"workState"`
	WatchList  []WatchListUser      `json:"watchList,omitempty"`
	AssignedTo *AssignedEngineerRef `json:"assignedTo,omitempty"`
	// AssignedToUser is the canonical user reference for the new assignee, a
	// sibling of assignedTo. Present only when the update set the assignee, and
	// its id is populated from the assignee id the response already carries.
	AssignedToUser *UserReference      `json:"assignedToUser,omitempty"`
	ResolutionCode *CaseResolutionCode `json:"resolutionCode,omitempty"`
	Cause          *CaseCause          `json:"cause,omitempty"`
	CloseNotes     *string             `json:"closeNotes,omitempty"`
	ResolvedOn     *time.Time          `json:"resolvedOn,omitempty"`
	ParentCase     *CaseNumberRef      `json:"parentCase,omitempty"`
	// BestCaseFixEta echoes the updated internal-only best-case fix-commitment
	// date (u_best_case_fix_eta) back on a successful PATCH, as a date-only
	// "YYYY-MM-DD" string. Present only when the update set bestCaseFixEta.
	BestCaseFixEta *string `json:"bestCaseFixEta,omitempty"`
	// MostLikelyFixEta echoes the updated internal-only most-likely
	// fix-commitment date (u_most_likely_fix_eta) back on a successful PATCH,
	// as a date-only "YYYY-MM-DD" string. Present only when the update set
	// mostLikelyFixEta.
	MostLikelyFixEta *string `json:"mostLikelyFixEta,omitempty"`
	// WorstCaseFixEta echoes the updated internal-only worst-case
	// fix-commitment date (u_worst_case_fix_eta) back on a successful PATCH,
	// as a date-only "YYYY-MM-DD" string. Present only when the update set
	// worstCaseFixEta.
	WorstCaseFixEta *string `json:"worstCaseFixEta,omitempty"`
	// Number echoes the case's human-readable number. Present only when the update
	// acknowledged the case, whose confirmation message names the case by number.
	Number string `json:"number,omitempty"`
	// AlreadyAcknowledged reports that the case already had an acknowledger, so the
	// request changed nothing and AcknowledgedBy names whoever claimed it first.
	// Present only when the update set acknowledge.
	AlreadyAcknowledged *bool `json:"alreadyAcknowledged,omitempty"`
	// AcknowledgedBy is the engineer who now holds the acknowledgement, whether this
	// request set it or found it already set. Present only when the update set
	// acknowledge.
	AcknowledgedBy *AssignedEngineerRef `json:"acknowledgedBy,omitempty"`
	// FixIssued echoes the case's fix-issued timestamp back on a successful
	// markFixIssued update, whether this request just set it (first write) or it
	// was already set (first-write-wins no-op). Present only when the update set
	// markFixIssued -- not part of the general read model (CaseView/GetCaseByID/
	// SearchCases), which is a separate, later piece of work.
	FixIssued *time.Time `json:"fixIssued,omitempty"`
	// WorkaroundProvidedOn/WorkaroundProvidedBy are not echoed here: ServiceNow's
	// Update Case response only ever returns {id, updatedOn, updatedBy} for a plain
	// field write like this one (same as Subject/Description/the fix-ETA fields
	// above, none of which echo back either) -- the caller re-reads the case detail
	// to see the new value, same as for those.
}

// CaseVariable is one answered question on a service request: Name is the
// question as it was shown on the request form, Value the answer recorded
// against it. Both are plain strings on the backing data source, which stores
// every answer -- including numbers, dates and choice selections -- as text.
type CaseVariable struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// WatchListUser is a compact user reference within the watch list.
type WatchListUser struct {
	ID       string `json:"id"`
	UserName string `json:"userName"`
	Name     string `json:"name,omitempty"`
	Email    string `json:"email,omitempty"`
	// IsProjectContact is true for a watcher who is a REGISTERED, INVITED or
	// RE-INVITED contact of the case's project (not DEACTIVATED, not one with
	// no state), whatever their user type: the case emails send such a person the
	// customer-portal link and never the CSM one (see caseCustomerRecipients).
	// Read by fetchCaseWatchers; never part of an API response.
	IsProjectContact bool `json:"-"`
	// Locked is true for an entry fetchCaseWatchers synthesized rather than
	// read from a real work_item_watcher row: one of the case's project's
	// account's five named stakeholders (technical owner, secondary
	// technical owner, account manager, renewal account manager, and
	// customer success manager -- the same five AccountDefaultWatcherEmails
	// resolves into a case.* email's Recipients, plus, conditionally, the
	// project's own onboarding owner during active onboarding, which is a
	// project-level role and so is not one of this display's stakeholders).
	// These five are never auto-persisted into work_item_watcher (see
	// addRequestedWatchers' own doc comment) -- fetchCaseWatchers now adds
	// them to every read, always, specifically so a caller can see every
	// stakeholder associated with the case -- and this IS an enforcement
	// signal: CaseRepository.SetCaseWatchList has no way to submit one of
	// these five as an explicit watcher, so a Locked entry can never be
	// removed by an add/remove request, only by the account's own
	// stakeholder reassignment changing who resolves into this slot. A user
	// who is both a real persisted watcher and one of the five stakeholders
	// appears once, as the Locked copy.
	Locked bool `json:"locked"`
	// User is the canonical user reference for this watcher, a sibling of the
	// flat id/userName/name/email fields. Its id is always null: a watch-list
	// entry is not guaranteed to point at a user record (the list collapses
	// several upstream lists, which may also name groups), so emitting the
	// entry's own id here could hand a consumer an id that is not a user's.
	// See UserReference.
	User *UserReference `json:"user"`
}

// CreateCaseResponse is the unified response for POST /cases across all data sources.
type CreateCaseResponse struct {
	Message string            `json:"message"`
	Case    CreateCaseDetails `json:"case"`
}

// CreateCaseDetails carries the key fields of a newly created case.
type CreateCaseDetails struct {
	ID         string    `json:"id"`
	InternalID string    `json:"internalId"`
	Number     string    `json:"number"`
	CreatedBy  string    `json:"createdBy"`
	CreatedOn  time.Time `json:"createdOn"`
	State      string    `json:"state"`
}

// Variable is a key-value pair used in service request case creation.
type Variable struct {
	ID    string `json:"id"`
	Value string `json:"value"`
}

// CreateCaseRequest is the input for creating a new case.
// id, number, and internal_id are auto-generated; state defaults to open.
// CreatedBy is not accepted from the request body and will be wired from auth context later.
// For type "service_request": catalogId, catalogItemId, and variables are required.
// For type "security_report_analysis": subject, description and at least one report file
// are required. The files are uploaded BEFORE the case, as drafts of its project
// (POST /attachments/upload with type work_item and projectId), and named here in
// attachmentIds; they are linked to the case in the same request, so a case never
// exists without its report. Machine callers (no user token) are not held to the
// minimum.
type CreateCaseRequest struct {
	CreatedBy         string        `json:"-"`
	Type              string        `json:"type"`
	ProjectID         string        `json:"projectId"`
	DeploymentID      string        `json:"deploymentId"`
	DeployedProductID string        `json:"deployedProductId"`
	Subject           string        `json:"subject"`
	Description       string        `json:"description"`
	Severity          CaseSeverity  `json:"severity"`
	IssueType         CaseIssueType `json:"issueType"`
	// For service_request type
	CatalogID     string     `json:"catalogId"`
	CatalogItemID string     `json:"catalogItemId"`
	Variables     []Variable `json:"variables"`
	// AttachmentIDs are draft work item attachments the caller uploaded to ProjectID
	// before this request (see the type's comment): checked before the case is
	// created and linked to it right after. At most service.MaxCreateAttachments.
	AttachmentIDs []string `json:"attachmentIds,omitempty"`
	// ReportDraftOwnerEmail is the email AttachmentIDs were checked against, set by the
	// service (never read from the request). The plain-Postgres create links the files in
	// its own transaction as that uploader, atomically with the case.
	ReportDraftOwnerEmail string `json:"-"`
	// IsInternal creates the work item internal (work_item.is_internal): hidden
	// from customers and the customer portal. Set by the service (never read from
	// the request) for a service request raised from a staff-only catalog item.
	IsInternal bool `json:"-"`
	// Optional fields
	RelatedCaseID string `json:"relatedCaseId"`
	// ResolvedRelatedCaseID is the related-case id already checked against
	// Postgres. Nil binds NULL: the id was empty, or the target is not mirrored yet.
	ResolvedRelatedCaseID *string `json:"-"`
	ConversationID        string  `json:"conversationId"`
	// WatchList is watcher emails (Customer Portal / Ballerina). Platform user
	// UUIDs are still accepted and resolved to emails for CSM callers.
	WatchList []string `json:"watchList"`
	// For engagement type
	EngagementType        EngagementType        `json:"engagementType"`
	EngagementPaymentType EngagementPaymentType `json:"engagementPaymentType"`
	// For announcement type only -- decides the case's default audience:
	// true resolves to every project contact holding the SECURITY_CONTACT
	// project role, false to every contact holding PORTAL_USER. Ignored for
	// every other type. See publishCaseCreatedEvent's own doc comment.
	IsSecurityAnnouncement bool `json:"isSecurityAnnouncement,omitempty"`
}

// CommentType classifies the type of a case comment.
type CommentType string

const (
	CommentTypeWorkNote CommentType = "work_note"
	CommentTypeComment  CommentType = "comment"
	CommentTypeActivity CommentType = "activity"
)

// CaseComment represents a comment on a support case.
// InlineAttachment is an image embedded in a comment body. IDs are converted
// from ServiceNow sysids to UUIDs like every other inbound identifier.
type InlineAttachment struct {
	ID          string `json:"id"`
	FileName    string `json:"fileName"`
	ContentType string `json:"contentType"`
	DownloadURL string `json:"downloadUrl"`
	// CreatedOn is nil when the upstream supplied no parseable timestamp — never
	// a zero time, which would serialise as a real-looking year-one date.
	CreatedOn *time.Time `json:"createdOn,omitempty"`
	CreatedBy string     `json:"createdBy"`
}

type CaseComment struct {
	ID      string      `json:"id"`
	CaseID  string      `json:"caseId"`
	Type    CommentType `json:"type"`
	Content string      `json:"content"`
	// CreatedBy is the canonical user reference for the comment author. Its id
	// is populated when the backing data source resolved the author to a real
	// user record, and null otherwise — a comment can be written by an
	// automation or integration account that is not a user. See UserReference.
	CreatedBy *UserReference `json:"createdBy"`
	CreatedOn time.Time      `json:"createdOn"`
	// HasInlineAttachments / InlineAttachments describe images embedded in the
	// comment body. The upstream sends both; they were previously not decoded
	// here at all. InlineAttachments is nil (not empty) when there are none.
	HasInlineAttachments bool               `json:"hasInlineAttachments"`
	InlineAttachments    []InlineAttachment `json:"inlineAttachments,omitempty"`
}

// CreateCaseCommentRequest is the input for creating a new case comment.
// CaseID is populated from the URL path parameter and is not part of the JSON body.
type CreateCaseCommentRequest struct {
	CaseID    string      `json:"-"`
	CreatedBy string      `json:"-"`
	Type      CommentType `json:"type"`
	Content   string      `json:"content"`
	// ActorEmail is set only by an M2M caller that has no x-user-id-token to
	// resolve an acting user from (e.g. UMT via csm-integration-service).
	// The handler checks the caller's own x-jwt-assertion client id against
	// the trusted M2M client set (config.Config.M2MClientIDs) before
	// honoring it -- an arbitrary caller-supplied value is never trusted
	// as-is, since that would let any caller claim to be any user. Mutually
	// exclusive with a real x-user-id-token on the same request.
	ActorEmail *string `json:"actorEmail,omitempty"`
	// AsSystem stores the author as "system". Used only by the CSM portal for
	// announcement updates: ignored for other callers and non-announcements.
	AsSystem bool `json:"asSystem,omitempty"`
}

// AddCaseTagRequest is the request body for POST /cases/{id}/tags. SN's tagging is
// the generic platform label/label_entry mechanism (table-agnostic, not a case
// column).
type AddCaseTagRequest struct {
	CaseID string `json:"-"`
	Label  string `json:"label"`
	// ActorEmail is set only by an M2M caller that has no x-user-id-token to
	// resolve an acting user from (e.g. UMT via csm-integration-service).
	// The handler checks the caller's own x-jwt-assertion client id against
	// the trusted M2M client set (config.Config.M2MClientIDs) before
	// honoring it -- an arbitrary caller-supplied value is never trusted
	// as-is, since that would let any caller claim to be any user. Mutually
	// exclusive with a real x-user-id-token on the same request.
	ActorEmail *string `json:"actorEmail,omitempty"`
}

// SearchTagsFilters holds the optional filters for a tag search.
type SearchTagsFilters struct {
	// SearchQuery matches tag labels partially, case-insensitively. Empty
	// returns all known tags.
	SearchQuery string `json:"searchQuery"`
}

// SearchTagsRequest is the request body for POST /tags/search. Limit caps the
// number of results (<=0 means use the backing data source's default of 20).
type SearchTagsRequest struct {
	Filters SearchTagsFilters `json:"filters"`
	Limit   int               `json:"limit"`
}

// CreateCaseCommentResponse is the response for creating a new case comment.
type CreateCaseCommentResponse struct {
	Message string            `json:"message"`
	Comment CaseCommentDetail `json:"comment"`
}

// CaseCommentDetail holds the core fields returned after creating a comment.
type CaseCommentDetail struct {
	ID        string    `json:"id"`
	CreatedOn time.Time `json:"createdOn"`
	CreatedBy string    `json:"createdBy"`
}

// CreateCommentRequest is the input for creating a comment on any supported reference
// entity (case, conversation, change_request, deployment, incident).
type CreateCommentRequest struct {
	ReferenceID   string        `json:"referenceId"`
	ReferenceType ReferenceType `json:"referenceType"`
	Type          CommentType   `json:"type"`
	Content       string        `json:"content"`
	// CreatedBy optionally overrides the comment's author, which ServiceNow
	// otherwise derives from the caller's own x-user-id-token. Its only current
	// use is letting an AI-assistant reply be attributed to the assistant
	// rather than to the customer whose token relayed it — pass "agent" for
	// that, matching the digiops-cs entity-service contract
	// (CommentCreatePayload.createdBy) the Ballerina customer-portal backend
	// already uses. Omitted from the upstream payload when empty, so ordinary
	// callers keep the caller-attributed default.
	CreatedBy string `json:"createdBy,omitempty"`
}

// CreateCommentResponse is the response for POST /comments.
type CreateCommentResponse struct {
	Message string            `json:"message"`
	Comment CaseCommentDetail `json:"comment"`
}

// SearchCaseCommentsRequest is the input for listing comments on a case.
// CaseID is populated from the URL path parameter and is not part of the JSON body.
type SearchCaseCommentsRequest struct {
	CaseID     string          `json:"-"`
	Filters    *CommentFilters `json:"filters"`
	Pagination Pagination      `json:"pagination"`
	// ExcludeWorkNotes leaves WORK_NOTE comments out of both the rows and the
	// total. The service sets it for a customer-side caller; it is not part of
	// the request body.
	ExcludeWorkNotes bool `json:"-"`
}

// CommentFilters holds optional filter criteria for searching case comments.
type CommentFilters struct {
	Type *CommentType `json:"type"`
}

// SearchCaseCommentsResponse is the paginated result of a case comment search.
// HasMore is true when additional pages are available beyond the current offset.
type SearchCaseCommentsResponse struct {
	Comments []CaseComment `json:"comments"`
	Total    int           `json:"total"`
	Limit    int           `json:"limit"`
	Offset   int           `json:"offset"`
	HasMore  bool          `json:"hasMore"`
}

// ActivityType classifies an entry in a case activity feed.
type ActivityType string

const (
	// ActivityTypeComment is a comment or work note on the case.
	ActivityTypeComment ActivityType = "comment"
	// ActivityTypeAttachment is a file attached to the case.
	ActivityTypeAttachment ActivityType = "attachment"
	// ActivityTypeFieldChange is a recorded change to one or more case fields.
	ActivityTypeFieldChange ActivityType = "field_change"
)

// FieldChange describes a single field mutation recorded on a case.
type FieldChange struct {
	Field         string `json:"field"`
	FieldLabel    string `json:"fieldLabel"`
	PreviousValue string `json:"previousValue"`
	NewValue      string `json:"newValue"`
}

// CaseActivity is a single entry in a case activity feed. It is a discriminated
// union on Type: the shared fields are always present, while the type-specific
// fields are populated only for the matching Type (CommentType for comments;
// FileName/ContentType/SizeBytes/DownloadURL for attachments; Changes for field
// changes).
type CaseActivity struct {
	ID                 string       `json:"id"`
	Type               ActivityType `json:"type"`
	Content            string       `json:"content"`
	CreatedOn          time.Time    `json:"createdOn"`
	CreatedByFirstName string       `json:"createdByFirstName"`
	CreatedByLastName  string       `json:"createdByLastName"`
	// CreatedBy is the canonical user reference for the actor behind this
	// activity entry. Its id is always null: the activity feed carries no user
	// id. See UserReference. The actor's full display name is its name field;
	// createdByFirstName/createdByLastName remain as separate fields because a
	// full name cannot be split back into them reliably.
	CreatedBy *UserReference `json:"createdBy"`
	// CommentType is set only for Type == ActivityTypeComment.
	CommentType *CommentType `json:"commentType,omitempty"`
	// FileName, ContentType, SizeBytes, and DownloadURL are set only for
	// Type == ActivityTypeAttachment.
	FileName    string `json:"fileName,omitempty"`
	ContentType string `json:"contentType,omitempty"`
	SizeBytes   int    `json:"sizeBytes,omitempty"`
	DownloadURL string `json:"downloadUrl,omitempty"`
	// Changes is set only for Type == ActivityTypeFieldChange.
	Changes []FieldChange `json:"changes,omitempty"`
}

// SearchCaseActivitiesRequest is the input for listing the activity feed of a case.
// CaseID is populated from the URL path parameter and is not part of the JSON body.
// When IncludeFieldChanges is nil or false, only comment and attachment entries are returned.
// When ExcludeWorkNotes is true, WORK_NOTE-type comments are excluded from both the
// page and Total -- added for callers (the customer portal) that must never show an
// internal note to a customer and must not report a Total higher than what they can
// actually display (see MapSearchCaseActivities' own history in the customer-portal
// backend-v2 for the bug this closes: that BFF already filtered work notes out of the
// array client-side, but forwarded this repository's unfiltered Total unchanged).
// Nil/false preserves the original, unfiltered behavior for every other caller (the
// CSM portal, which must still see work notes and their correct count).
type SearchCaseActivitiesRequest struct {
	CaseID              string     `json:"-"`
	Pagination          Pagination `json:"pagination"`
	IncludeFieldChanges *bool      `json:"includeFieldChanges,omitempty"`
	ExcludeWorkNotes    *bool      `json:"excludeWorkNotes,omitempty"`
}

// SearchCaseActivitiesResponse is the paginated result of a case activity search.
// HasMore is true when additional pages are available beyond the current offset.
type SearchCaseActivitiesResponse struct {
	Activity []CaseActivity `json:"activity"`
	Total    int            `json:"total"`
	Limit    int            `json:"limit"`
	Offset   int            `json:"offset"`
	HasMore  bool           `json:"hasMore"`
}

// SearchIncidentActivitiesRequest is the input for listing the activity feed of an
// incident. IncidentID is populated from the URL path parameter and is not part of the
// JSON body. Shape mirrors SearchCaseActivitiesRequest exactly -- confirmed by the team
// that incidents are served by their own activities endpoint, built on the same
// underlying mechanism as the case one, though the exact response shape has not been
// exercised against a live response.
type SearchIncidentActivitiesRequest struct {
	IncidentID          string     `json:"-"`
	Pagination          Pagination `json:"pagination"`
	IncludeFieldChanges *bool      `json:"includeFieldChanges,omitempty"`
}

// SearchIncidentActivitiesResponse is the paginated result of an incident activity
// search. Shape mirrors SearchCaseActivitiesResponse exactly -- CaseActivity is reused
// as-is since an activity feed entry is not inherently case-specific.
type SearchIncidentActivitiesResponse struct {
	Activity []CaseActivity `json:"activity"`
	Total    int            `json:"total"`
	Limit    int            `json:"limit"`
	Offset   int            `json:"offset"`
	HasMore  bool           `json:"hasMore"`
}

// Comment is a generic comment associated with any reference entity type
// (case, conversation, change_request, etc.).
type Comment struct {
	ID          string      `json:"id"`
	ReferenceID string      `json:"referenceId"`
	Content     string      `json:"content"`
	Type        CommentType `json:"type"`
	CreatedOn   time.Time   `json:"createdOn"`
	// CreatedBy is the canonical user reference for the comment author. Its id
	// is populated when the backing data source resolved the author to a real
	// user record, and null otherwise. See UserReference.
	CreatedBy *UserReference `json:"createdBy"`
	// LastEditedOn is set once the comment has been edited at least once via
	// PATCH /comments/{id} (Postgres data source only -- see
	// repository.CommentRow.LastEditedAt).
	LastEditedOn *time.Time `json:"lastEditedOn,omitempty"`
	// IsDeleted reflects the comment's soft-delete state. Content is only
	// ever the caller-visible representation of a deleted comment (see
	// commentService's own visibility rule doc comment): the literal string
	// "[deleted]" for a non-admin internal caller, the real content for an
	// admin, and never returned at all to a customer caller (the row itself
	// is omitted from that caller's results).
	IsDeleted bool `json:"isDeleted,omitempty"`
	// HasInlineAttachments / InlineAttachments describe images embedded in the
	// comment body, the same shape as CaseComment's own fields above --
	// previously decoded only for the case-nested comment search
	// (SearchCaseComments), not this generic one, which silently dropped the
	// data ServiceNow already sends. InlineAttachments is nil (not empty)
	// when there are none.
	HasInlineAttachments bool               `json:"hasInlineAttachments,omitempty"`
	InlineAttachments    []InlineAttachment `json:"inlineAttachments,omitempty"`
}

// UpdateCommentRequest is the input for PATCH /comments/{id}. ID is populated
// from the URL path parameter and is not part of the JSON body.
type UpdateCommentRequest struct {
	ID      string `json:"-"`
	Content string `json:"content"`
}

// UpdateCommentResponse is the response for PATCH /comments/{id}.
type UpdateCommentResponse struct {
	Message string  `json:"message"`
	Comment Comment `json:"comment"`
}

// CommentEditHistoryEntry is one prior version of a comment's body, newest
// first, returned by GET /comments/{id}/history.
type CommentEditHistoryEntry struct {
	Body     string    `json:"body"`
	EditedBy string    `json:"editedBy"`
	EditedOn time.Time `json:"editedOn"`
}

// GetCommentEditHistoryResponse is the response for GET /comments/{id}/history.
type GetCommentEditHistoryResponse struct {
	History []CommentEditHistoryEntry `json:"history"`
}

// SearchCommentsRequest is the input for POST /comments/search.
type SearchCommentsRequest struct {
	ReferenceID   string          `json:"referenceId"`
	ReferenceType ReferenceType   `json:"referenceType"`
	Pagination    Pagination      `json:"pagination"`
	Filters       *CommentFilters `json:"filters,omitempty"`
}

// SearchCommentsResponse is the paginated result of a generic comment search.
type SearchCommentsResponse struct {
	Comments []Comment `json:"comments"`
	Total    int       `json:"total"`
	Limit    int       `json:"limit"`
	Offset   int       `json:"offset"`
	HasMore  bool      `json:"hasMore"`
}

// CaseGithubIssueReason classifies why a GitHub issue is being filed from a case.
type CaseGithubIssueReason string

const (
	CaseGithubIssueReasonDefault   CaseGithubIssueReason = "default"
	CaseGithubIssueReasonMigration CaseGithubIssueReason = "migration"
	CaseGithubIssueReasonRDTicket  CaseGithubIssueReason = "rd_ticket"
)

// CaseGithubIssueRepoOverride explicitly overrides the product-based repo
// routing lookup for a GitHub issue.
type CaseGithubIssueRepoOverride struct {
	Owner string `json:"owner"`
	Repo  string `json:"repo"`
}

// CreateCaseGithubIssueRequest is the input for POST /cases/{id}/github-issues.
// CaseID is populated from the URL path parameter and is not part of the JSON body.
type CreateCaseGithubIssueRequest struct {
	CaseID         string                       `json:"-"`
	Reason         CaseGithubIssueReason        `json:"reason"`
	Title          string                       `json:"title"`
	Description    string                       `json:"description"`
	RepoOverride   *CaseGithubIssueRepoOverride `json:"repoOverride,omitempty"`
	UpdateLevel    *string                      `json:"updateLevel,omitempty"`
	PublicIssueURL *string                      `json:"publicIssueUrl,omitempty"`
	Regression     bool                         `json:"regression,omitempty"`
	HotFixRequired bool                         `json:"hotFixRequired,omitempty"`
	IssueTypeLabel *string                      `json:"issueTypeLabel,omitempty"`
	PriorityLevel  *string                      `json:"priorityLevel,omitempty"`
}

// CaseGithubIssueDetail holds the result of filing a GitHub issue from a case.
type CaseGithubIssueDetail struct {
	URL    string `json:"url"`
	Number int    `json:"number"`
	Repo   string `json:"repo"`
}

// CreateCaseGithubIssueResponse is the response for POST /cases/{id}/github-issues.
type CreateCaseGithubIssueResponse struct {
	Message string                `json:"message"`
	Issue   CaseGithubIssueDetail `json:"issue"`
}

// AttachmentStatus is the lifecycle state of an attachment row as it is listed
// by POST /attachments/search. Only complete rows are listed.
type AttachmentStatus string

const (
	// AttachmentStatusComplete marks a row whose file is confirmed present in
	// Azure Blob Storage (or was migrated there).
	AttachmentStatusComplete AttachmentStatus = "complete"
	// AttachmentStatusDeleted marks a row a person deleted. It is listed only
	// when the CSM portal backend asks for deleted rows (see
	// SearchAttachmentsRequest.DeletedOnly); it has no file and no link.
	AttachmentStatusDeleted AttachmentStatus = "deleted"
	// AttachmentStatusExpired marks a row whose file was removed because its work
	// item stayed closed past the retention period. Listed like a deleted one, and
	// told apart from it so a client can say why the file is gone.
	AttachmentStatusExpired AttachmentStatus = "expired"
)

// Attachment represents a file attachment linked to a reference entity.
type Attachment struct {
	ID            string        `json:"id"`
	ReferenceID   string        `json:"referenceId"`
	ReferenceType ReferenceType `json:"referenceType"`
	Name          string        `json:"name"`
	Type          string        `json:"type"`
	SizeBytes     int           `json:"sizeBytes"`
	Description   *string       `json:"description"`
	// CreatedBy is the canonical user reference for whoever uploaded the
	// attachment. Its id is populated when the backing data source resolved the
	// uploader to a real user record, and null otherwise. See UserReference.
	CreatedBy   *UserReference `json:"createdBy"`
	CreatedOn   time.Time      `json:"createdOn"`
	DownloadURL *string        `json:"downloadUrl"`
	PreviewURL  *string        `json:"previewUrl"`
	// StorageKey identifies the file's location in Azure Blob Storage. Nil for a
	// row that has no file of its own recorded.
	StorageKey *string `json:"storageKey,omitempty"`
	// Status is the lifecycle state -- see AttachmentStatus.
	Status AttachmentStatus `json:"status,omitempty"`
	// DeletedOn and DeletedBy say when and by whom a deleted attachment was
	// deleted. Set only on a row whose Status is AttachmentStatusDeleted.
	DeletedOn *time.Time     `json:"deletedOn,omitempty"`
	DeletedBy *UserReference `json:"deletedBy,omitempty"`
}

// ReferenceType identifies the entity type an attachment is associated with.
type ReferenceType string

const (
	ReferenceTypeCase          ReferenceType = "case"
	ReferenceTypeConversation  ReferenceType = "conversation"
	ReferenceTypeChangeRequest ReferenceType = "change_request"
	ReferenceTypeDeployment    ReferenceType = "deployment"
	ReferenceTypeIncident      ReferenceType = "incident"
)

// SearchAttachmentsRequest is the input for POST /attachments/search.
type SearchAttachmentsRequest struct {
	ReferenceID   string        `json:"referenceId"`
	ReferenceType ReferenceType `json:"referenceType"`
	Pagination    Pagination    `json:"pagination"`
	// DeletedOnly lists the deleted attachments of the reference INSTEAD of the
	// available ones (total and paging are of the deleted rows), most recently
	// deleted first. Honoured only from the CSM portal backend (CSM_PORTAL_BACKEND_CLIENT_ID),
	// which sets it for a portal admin; from any other caller it is ignored.
	// Not read for "deployment".
	DeletedOnly bool `json:"deletedOnly,omitempty"`
}

// SearchAttachmentsResponse is the paginated result of an attachment search.
// HasMore is true when additional pages are available beyond the current offset.
type SearchAttachmentsResponse struct {
	Attachments []Attachment `json:"attachments"`
	Total       int          `json:"total"`
	Limit       int          `json:"limit"`
	Offset      int          `json:"offset"`
	HasMore     bool         `json:"hasMore"`
}

// ChangeRequestType classifies the change request type.
type ChangeRequestType string

const (
	ChangeRequestTypeStandard           ChangeRequestType = "standard"
	ChangeRequestTypeNormal             ChangeRequestType = "normal"
	ChangeRequestTypeEmergency          ChangeRequestType = "emergency"
	ChangeRequestTypeModel              ChangeRequestType = "model"
	ChangeRequestTypeSiteReliabilityOps ChangeRequestType = "site_reliability_ops"
	ChangeRequestTypeAzure              ChangeRequestType = "azure"
	// The following four have no ServiceNow-data-source equivalent today --
	// added for change_request.change_model (migration 0056), whose real
	// enum values only partially overlap this type's existing ones (see
	// changeRequestChangeModelToType in change_request_repo.go).
	ChangeRequestTypeChangeRegistration  ChangeRequestType = "change_registration"
	ChangeRequestTypeCloudInfrastructure ChangeRequestType = "cloud_infrastructure"
	ChangeRequestTypeInfra               ChangeRequestType = "infra"
	ChangeRequestTypeUnauthorizedChange  ChangeRequestType = "unauthorized_change"
)

// ChangeRequestCreatableTypes lists the only change types a change request may be
// created with: Standard, Normal and Emergency (ServiceNow's own three
// "What type of change is required?" choices). The wider ChangeRequestType
// enum still carries values (azure, infra, ...) that exist on synced legacy
// records and may be read back, but none of them can be chosen at create time.
var ChangeRequestCreatableTypes = []ChangeRequestType{
	ChangeRequestTypeStandard,
	ChangeRequestTypeNormal,
	ChangeRequestTypeEmergency,
}

// IsCreatableChangeRequestType reports whether t is one of the three types a
// change request may be created with.
func IsCreatableChangeRequestType(t ChangeRequestType) bool {
	for _, c := range ChangeRequestCreatableTypes {
		if c == t {
			return true
		}
	}
	return false
}

// Names of the approver groups the change request approval flow resolves by
// name (the "group" table has no stable key of its own; membership is mirrored
// from ServiceNow, so these names are the contract with that data).
//
//   - CABApprovalGroupName: the Change Advisory Board, the approver pool of a
//     Normal change's second (CAB) approval stage and of an Emergency change's
//     only approval stage (the previous system has no Emergency CAB: an Emergency change is
//     approved by this same group).
//   - PeerApprovalFallbackGroupName: the peer approval fallback group
//     ("Devops Approval" in the ServiceNow flow). A Normal change's peer stage
//     draws its approvers from the active internal members of the change's
//     assigned group; when there is no assigned group, or it yields nobody
//     eligible (no active internal member other than the creator), this group
//     is used. Who is experienced enough to peer-approve is decided when
//     people are added to the group, not when the stage is provisioned.
//
// CAB Approval is created by migration 0188_change_request_approval_groups.sql when
// absent (that migration also created an "ECAB Approval" group, which nothing
// resolves any more and which is left in place).
const (
	CABApprovalGroupName          = "CAB Approval"
	PeerApprovalFallbackGroupName = "Devops Approval"
)

// ChangeRequestState represents the current workflow state of a change request.
type ChangeRequestState string

const (
	ChangeRequestStateNew              ChangeRequestState = "new"
	ChangeRequestStateAssess           ChangeRequestState = "assess"
	ChangeRequestStateAuthorize        ChangeRequestState = "authorize"
	ChangeRequestStateCustomerApproval ChangeRequestState = "customer_approval"
	ChangeRequestStateScheduled        ChangeRequestState = "scheduled"
	ChangeRequestStateImplement        ChangeRequestState = "implement"
	ChangeRequestStateReview           ChangeRequestState = "review"
	ChangeRequestStateCustomerReview   ChangeRequestState = "customer_review"
	ChangeRequestStateRollback         ChangeRequestState = "rollback"
	ChangeRequestStateClosed           ChangeRequestState = "closed"
	ChangeRequestStateCanceled         ChangeRequestState = "canceled"
)

// ChangeRequestImpact represents the impact level of a change request.
type ChangeRequestImpact string

const (
	ChangeRequestImpactHigh   ChangeRequestImpact = "high"
	ChangeRequestImpactMedium ChangeRequestImpact = "medium"
	ChangeRequestImpactLow    ChangeRequestImpact = "low"
)

// ChangeRequestRisk represents the risk level of a change request.
type ChangeRequestRisk string

const (
	ChangeRequestRiskHigh     ChangeRequestRisk = "high"
	ChangeRequestRiskModerate ChangeRequestRisk = "moderate"
	ChangeRequestRiskLow      ChangeRequestRisk = "low"
)

// ChangeRequestPriority represents the priority of a change request.
type ChangeRequestPriority string

const (
	ChangeRequestPriorityCritical ChangeRequestPriority = "critical"
	ChangeRequestPriorityHigh     ChangeRequestPriority = "high"
	ChangeRequestPriorityModerate ChangeRequestPriority = "moderate"
	ChangeRequestPriorityLow      ChangeRequestPriority = "low"
)

// ChangeRequestCategory represents the category of a change request.
type ChangeRequestCategory string

const (
	ChangeRequestCategoryHardware             ChangeRequestCategory = "hardware"
	ChangeRequestCategorySoftware             ChangeRequestCategory = "software"
	ChangeRequestCategoryService              ChangeRequestCategory = "service"
	ChangeRequestCategorySystemSoftware       ChangeRequestCategory = "system_software"
	ChangeRequestCategoryApplicationsSoftware ChangeRequestCategory = "applications_software"
	ChangeRequestCategoryNetwork              ChangeRequestCategory = "network"
	ChangeRequestCategoryTelecom              ChangeRequestCategory = "telecom"
	ChangeRequestCategoryDocumentation        ChangeRequestCategory = "documentation"
	ChangeRequestCategoryOther                ChangeRequestCategory = "other"
	ChangeRequestCategoryRegularReleaseCloud  ChangeRequestCategory = "regular_release_cloud"
	ChangeRequestCategoryHotfixReleaseCloud   ChangeRequestCategory = "hotfix_release_cloud"
	ChangeRequestCategoryDevOps               ChangeRequestCategory = "devops"
	ChangeRequestCategoryCloudComputing       ChangeRequestCategory = "cloud_computing"
)

// CreateChangeRequestRequest is the input for POST /change-requests.
// Subject and Type are required; all others are optional. Priority, Impact and
// Risk must each be one of the values its type lists (planning, which a
// migrated change request can read back as its priority, is not one): anything
// else is a 400 naming the field, before anything is written.
type CreateChangeRequestRequest struct {
	Subject             string                 `json:"subject"`
	Category            *ChangeRequestCategory `json:"category,omitempty"`
	ServiceID           *string                `json:"serviceId,omitempty"`
	ServiceOfferingID   *string                `json:"serviceOfferingId,omitempty"`
	ConfigurationItemID *string                `json:"configurationItemId,omitempty"`
	Priority            *ChangeRequestPriority `json:"priority,omitempty"`
	Impact              *ChangeRequestImpact   `json:"impact,omitempty"`
	Type                *ChangeRequestType     `json:"type,omitempty"`
	State               *ChangeRequestState    `json:"state,omitempty"`
	GroupID             *string                `json:"groupId,omitempty"`
	AssignedEngineerID  *string                `json:"assignedEngineerId,omitempty"`
	Risk                *ChangeRequestRisk     `json:"risk,omitempty"`
	RequestedByID       *string                `json:"requestedById,omitempty"`
	Description         *string                `json:"description,omitempty"`
	Justification       *string                `json:"justification,omitempty"`
	ImplementationPlan  *string                `json:"implementationPlan,omitempty"`
	RiskImpactAnalysis  *string                `json:"riskImpactAnalysis,omitempty"`
	BackoutPlan         *string                `json:"backoutPlan,omitempty"`
	TestPlan            *string                `json:"testPlan,omitempty"`
	PlannedStartDate    *string                `json:"plannedStartDate,omitempty"`
	PlannedEndDate      *string                `json:"plannedEndDate,omitempty"`

	// ImplementationDeviation: see ChangeRequest.ImplementationDeviation. It is
	// meant for a clone of a change request that has one (the CSM webapp sends it
	// only then), but any staff create may carry it; a blank value (no text once
	// its markup is removed, such as an emptied editor's "<p><br></p>") is not
	// stored. The new change request then has to fold it into its implementation
	// plan and clear it before Request Approval.
	// Staff only: a create from a customer carrying one is refused (403). A
	// backing data source that cannot store it refuses a non-blank one (400),
	// and it is never mirrored to the previous system.
	ImplementationDeviation *string `json:"implementationDeviation,omitempty"`

	// Comment is the customer-visible "Additional comments" entry and WorkNote
	// the internal "Work notes" entry. On the PostgreSQL data source each
	// becomes a row in comment (type COMMENT / WORK_NOTE) written with the
	// change request; a blank value is ignored. See ChangeRequestLinks for
	// the customer-scope fields below.
	Comment  *string `json:"comment,omitempty"`
	WorkNote *string `json:"workNote,omitempty"`
	// ProjectID is the change request's Customer Project (work_item.project_id).
	// DeploymentIDs are the project's deployments the change touches: each must
	// belong to ProjectID (and be active), so DeploymentIDs requires ProjectID.
	// DeploymentProductIDs follow from the chosen deployments: Deployment
	// products are READ-ONLY -- always the deployed products of the chosen
	// deployments -- so DeploymentProductIDs, when given, must be exactly that
	// set. A deployment already carries its environment role (deployment.type),
	// so there is no separate environments field. See entity-service's
	// CLAUDE.md "Change requests" -> "Customer project and deployments".
	ProjectID     *string  `json:"projectId,omitempty"`
	DeploymentIDs []string `json:"deploymentIds,omitempty"`
	// AffectedServicesText, AffectedComponentsText, RollbackDurationText,
	// DeploymentProductIDs and DurationInput are field-parity additions -- see
	// PatchChangeRequestRequest for the shared documentation of each. On create
	// there is no prior value to clear, so none of them need tri-state handling
	// here.
	AffectedServicesText   *string  `json:"affectedServicesText,omitempty"`
	AffectedComponentsText *string  `json:"affectedComponentsText,omitempty"`
	RollbackDurationText   *string  `json:"rollbackDurationText,omitempty"`
	DeploymentProductIDs   []string `json:"deploymentProductIds,omitempty"`
	// CustomerGroupID and EnvironmentIDs are NO LONGER ACCEPTED. They exist
	// only so a client that still sends one is refused with a clear 400 rather
	// than having it silently dropped: the Customer Group is derived from the
	// Customer Project's registered contacts (ChangeRequest.CustomerContacts)
	// and a deployment already carries its environment (deployment.type).
	CustomerGroupID *string  `json:"customerGroupId,omitempty"`
	EnvironmentIDs  []string `json:"environmentIds,omitempty"`
	// DurationInput is the calendar duration in whole seconds. It is accepted
	// only when it exactly matches the effective planned window (PlannedStartDate
	// to PlannedEndDate, in this same request): the backing data source derives
	// calendar_duration nowhere else, and a divergent value would silently
	// disagree with the planned window on a column a customer-facing calendar
	// view reads.
	DurationInput *int `json:"durationInput,omitempty"`
	// IsPlanningVisibleToCustomers ("Implementation Plan visible to customers")
	// controls whether the Implementation Plan is exposed to the customer on
	// the customer-facing portal. Optional; when omitted, the backing data
	// source's own default applies.
	IsPlanningVisibleToCustomers *bool `json:"isPlanningVisibleToCustomers,omitempty"`
	// CustomerApprovalRequired / CustomerReviewRequired are the creation
	// form's "Customer Approval" and "Customer Review" checkboxes: this change
	// needs the customer's approval before it is scheduled / the customer's
	// review before it is closed. Optional; omitted means false. They are the
	// REQUIREMENT, not the customer's outcome (that is PatchChangeRequestRequest.
	// IsCustomerApproved / IsCustomerReviewed). Postgres data source only.
	CustomerApprovalRequired *bool `json:"customerApprovalRequired,omitempty"`
	CustomerReviewRequired   *bool `json:"customerReviewRequired,omitempty"`

	// StandardChangeTemplateID raises the change request from a standard change
	// template (PostgreSQL data sources only). It is required for type
	// "standard" and refused with any other type. The template must be active.
	// Everything the template specifies -- subject, description, justification,
	// the implementation, backout and test plans, the risk and impact analysis,
	// category, impact, risk, rollback duration, planning visibility and the two
	// customer gates -- comes from its current version with the parameters
	// filled in, and must not be sent. StandardChangeTemplateVersionID, when
	// sent, is the version the caller rendered: a template revised since is a
	// 409. StandardChangeParameters are the values for the version's
	// parameters, by key.
	StandardChangeTemplateID        *string           `json:"standardChangeTemplateId,omitempty"`
	StandardChangeTemplateVersionID *string           `json:"standardChangeTemplateVersionId,omitempty"`
	StandardChangeParameters        map[string]string `json:"standardChangeParameters,omitempty"`
}

// CreateChangeRequestResponse is the output for POST /change-requests.
type CreateChangeRequestResponse struct {
	Message       string `json:"message"`
	ChangeRequest struct {
		ID        string `json:"id"`
		Number    string `json:"number"`
		CreatedOn string `json:"createdOn"`
		CreatedBy string `json:"createdBy"`
	} `json:"changeRequest"`
}

// ChangeRequestSortField enumerates the columns available for sorting change request search results.
type ChangeRequestSortField string

const (
	ChangeRequestSortFieldCreatedOn ChangeRequestSortField = "createdOn"
	ChangeRequestSortFieldUpdatedOn ChangeRequestSortField = "updatedOn"
	// PostgreSQL only: the planned window. A change request with no planned
	// date sorts last in either direction.
	ChangeRequestSortFieldPlannedStartOn ChangeRequestSortField = "plannedStartOn"
	ChangeRequestSortFieldPlannedEndOn   ChangeRequestSortField = "plannedEndOn"
)

// ChangeRequestSortOrder controls the sort direction.
type ChangeRequestSortOrder string

const (
	ChangeRequestSortOrderAsc  ChangeRequestSortOrder = "asc"
	ChangeRequestSortOrderDesc ChangeRequestSortOrder = "desc"
)

// ChangeRequestSort specifies the sort field and direction for change request search results.
type ChangeRequestSort struct {
	Field ChangeRequestSortField `json:"field"`
	Order ChangeRequestSortOrder `json:"order"`
}

// ChangeRequestFieldFilter is a single predicate in a change request search's
// generic filter expression array: "field op values", mirroring
// CaseFieldFilter's contract. See service.ParseChangeRequestFieldFilters for
// the field/op enum and translation into the internal representation posted
// to ServiceNow.
type ChangeRequestFieldFilter struct {
	Field  string   `json:"field"`
	Op     string   `json:"op"`
	Values []string `json:"values,omitempty"`
}

// SearchChangeRequestsFilters holds all optional filter criteria for a change request search.
type SearchChangeRequestsFilters struct {
	ProjectIDs      []string              `json:"projectIds"`
	SearchQuery     string                `json:"searchQuery"`
	States          []ChangeRequestState  `json:"states"`
	Impacts         []ChangeRequestImpact `json:"impacts"`
	ClosedStartDate *time.Time            `json:"closedStartDate"`
	ClosedEndDate   *time.Time            `json:"closedEndDate"`
	// Number filters to the change request whose human-readable number (e.g.
	// "CHG0010001") exactly matches (optional). Exact match against
	// ServiceNow's `number` column, routed as a first-class filter rather
	// than through the free-text SearchQuery scan.
	Number *string `json:"number,omitempty"`
	// Filters is the generic field/op/values filter array, additive to the
	// named fields above. Supported fields:
	//   - "createdOn" (op gte/lte): a single RFC3339 timestamp or YYYY-MM-DD
	//     date bounding the change request's created timestamp; gte is
	//     inclusive "on or after", lte is inclusive "on or before". A lte
	//     bound earlier than its own gte bound is rejected.
	//   - "assignmentGroupId" (op in): sys_user_group UUIDs.
	//   - "approval" (op eq): ServiceNow's raw task.approval rollup on the
	//     change request. One of "not requested", "requested", "approved",
	//     "rejected". Distinct from approvedBy/approvedOn on
	//     ChangeRequestDetail, which are derived from a narrower
	//     Customer-Approval-stage record, not this CR-wide field.
	//   - "tag" (op in / notIn): tag names, matched case-insensitively; in =
	//     carries any of them, notIn = carries none. PostgreSQL only, internal
	//     callers only.
	//   - "updatedOn" / "plannedStartOn" / "plannedEndOn" (op gte/lte): same
	//     value syntax as "createdOn", on the last update / planned start /
	//     planned end. PostgreSQL only.
	//   - "type" (op in): change types (standard, normal, emergency, ...).
	//     PostgreSQL only.
	// See service.ParseChangeRequestFieldFilters.
	Filters []ChangeRequestFieldFilter `json:"filters,omitempty"`

	// Tags / ExcludeTags are the parsed "tag" filter, set by the service from
	// Filters before the repository runs. Never read from the wire.
	Tags        []string `json:"-"`
	ExcludeTags []string `json:"-"`
	// The other list filters the PostgreSQL search applies from Filters, set by
	// the service the same way. Never read from the wire.
	AssignmentGroupIDs               []string            `json:"-"`
	AssignedUserIDs                  []string            `json:"-"`
	UpdatedStart, UpdatedEnd         *time.Time          `json:"-"`
	PlannedStartFrom, PlannedStartTo *time.Time          `json:"-"`
	PlannedEndFrom, PlannedEndTo     *time.Time          `json:"-"`
	Types                            []ChangeRequestType `json:"-"`

	// AnyOf expresses cross-field OR, as on case search: each branch's Filters
	// are ANDed, the branches are OR'd, and the result is ANDed with everything
	// else. Branch fields (op in only): state, impact, projectId, type,
	// assignmentGroupId, assignedUserId, tag (tag: internal callers only).
	// PostgreSQL only.
	AnyOf []ChangeRequestFilterBranch `json:"anyOf,omitempty"`
	// OrGroups is AnyOf parsed by the PostgreSQL service. Never read from the wire.
	OrGroups []ChangeRequestFilterGroup `json:"-"`
}

// ChangeRequestFilterBranch is one branch of SearchChangeRequestsFilters.AnyOf.
type ChangeRequestFilterBranch struct {
	Filters []ChangeRequestFieldFilter `json:"filters"`
}

// ChangeRequestFilterGroup is one parsed, ANDed branch of
// SearchChangeRequestsFilters.AnyOf (enum values already in their column form).
type ChangeRequestFilterGroup struct {
	States, Impacts, ProjectIDs, ChangeModels, AssignmentGroupIDs, AssignedUserIDs, Tags []string
}

// IncidentFilterBranch is one branch of SearchIncidentsFilters.AnyOf.
type IncidentFilterBranch struct {
	Filters []IncidentFieldFilter `json:"filters"`
}

// IncidentFilterGroup is one parsed, ANDed branch of SearchIncidentsFilters.AnyOf
// (enum values already in their column form).
type IncidentFilterGroup struct {
	States, Priorities, Categories, ServiceIDs, AssignmentGroupIDs, AssignedUserIDs []string
}

// SearchChangeRequestsRequest is the input for a change request search operation.
type SearchChangeRequestsRequest struct {
	Filters    SearchChangeRequestsFilters `json:"filters"`
	SortBy     ChangeRequestSort           `json:"sortBy"`
	Pagination Pagination                  `json:"pagination"`
	// SkipTotal asks the search not to count every matching record. The response's
	// total is then TotalNotComputed (-1) and only the requested page is read.
	// For callers that never show a total, such as global search.
	SkipTotal bool `json:"skipTotal,omitempty"`
}

// AggregateChangeRequestsRequest is the input for the dedicated change request
// aggregate endpoint: a single server-side aggregation over the
// requested field, capped to the top MaxGroups buckets with the remainder
// folded into AggregateResponse.OthersCount.
type AggregateChangeRequestsRequest struct {
	Filters SearchChangeRequestsFilters `json:"filters"`
	// GroupBy selects the field to aggregate by (e.g. "state",
	// "assignmentGroup"). Required.
	GroupBy string `json:"groupBy"`
	// MaxGroups caps the number of returned buckets to the top MaxGroups by
	// count; the rest are folded into AggregateResponse.OthersCount (optional;
	// the backing service applies a default when omitted).
	MaxGroups int `json:"maxGroups,omitempty"`
}

// SearchChangeRequestView is the unified change request representation returned in search results.
type SearchChangeRequestView struct {
	ID               string     `json:"id"`
	Number           string     `json:"number"`
	Subject          *string    `json:"subject"`
	Description      *string    `json:"description"`
	Project          EntityRef  `json:"project"`
	Case             *EntityRef `json:"case"`
	Deployment       *EntityRef `json:"deployment"`
	DeployedProduct  *EntityRef `json:"deployedProduct"`
	Product          *EntityRef `json:"product"`
	Service          *EntityRef `json:"service"`
	ServiceOffering  *EntityRef `json:"serviceOffering"`
	AssignedEngineer *EntityRef `json:"assignedEngineer"`
	AssignedTeam     *EntityRef `json:"assignedTeam"`
	PlannedStartOn   *string    `json:"plannedStartOn"`
	PlannedEndOn     *string    `json:"plannedEndOn"`
	Duration         *string    `json:"duration"`
	Impact           *string    `json:"impact"`
	State            *string    `json:"state"`
	Type             *string    `json:"type"`
	// OnHold/OnHoldReason back change_request.is_on_hold/
	// on_hold_reason (migration 0178) -- see
	// PatchChangeRequestRequest.OnHold's own doc comment for the gating
	// behavior this flag drives, and entity-service's own CLAUDE.md "Change
	// requests" -> "On hold" for the ServiceNow provenance. OnHold is nil
	// only when the record predates this column ever being set at all (the
	// column has no DEFAULT); a record never placed on hold otherwise reads
	// as OnHold pointing at false, not nil, once anything has written to it.
	// OnHoldReason is display-only (no gating effect of its own) and is always
	// nil while OnHold is not true.
	OnHold       *bool   `json:"onHold"`
	OnHoldReason *string `json:"onHoldReason"`
	CreatedOn    string  `json:"createdOn"`
	UpdatedOn    string  `json:"updatedOn"`
}

// SearchChangeRequestsResponse is the paginated result of a change request search.
type SearchChangeRequestsResponse struct {
	ChangeRequests []SearchChangeRequestView `json:"changeRequests"`
	Total          int                       `json:"total"`
	Offset         int                       `json:"offset"`
	Limit          int                       `json:"limit"`
}

// CatalogItem is a reference to a catalog item within a catalog.
type CatalogItem struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Catalog represents a service catalog containing one or more catalog items.
type Catalog struct {
	ID           string        `json:"id"`
	Name         string        `json:"name"`
	CatalogItems []CatalogItem `json:"catalogItems"`
}

// SearchCatalogsRequest is the input for POST /catalogs/search.
// DeployedProductID scopes the search to catalogs available for that deployed product.
type SearchCatalogsRequest struct {
	DeployedProductID string     `json:"deployedProductId"`
	Pagination        Pagination `json:"pagination"`
}

// SearchCatalogsResponse is the paginated result of a catalog search.
type SearchCatalogsResponse struct {
	Catalogs []Catalog `json:"catalogs"`
	Total    int       `json:"total"`
	Limit    int       `json:"limit"`
	Offset   int       `json:"offset"`
}

// CatalogItemVariable describes a single variable (form field) on a catalog item.
type CatalogItemVariable struct {
	ID           string `json:"id"`
	QuestionText string `json:"questionText"`
	Order        int    `json:"order"`
	Type         string `json:"type"`
	// Choices lists the selectable options for a choice-based variable, in the
	// order the backing data source returns them. Most variables are free-text
	// and carry none, so the field is omitted entirely rather than emitted as
	// an empty list on every variable.
	Choices []CatalogVariableChoice `json:"choices,omitempty"`
	// Name is the key this variable writes into the case's variable data.
	Name *string `json:"name"`
	// Mandatory reports whether the backing data source marks this variable
	// mandatory. Not enforced on case create -- a caller intending to require it
	// must check this client-side.
	Mandatory bool `json:"mandatory"`
	// Active reports whether the variable is active on the catalog item.
	Active bool `json:"active"`
	// ReadOnly reports whether the variable is read-only on the form.
	ReadOnly bool `json:"readOnly"`
	// Hidden reports whether the variable is hidden on the form.
	Hidden bool `json:"hidden"`
	// DefaultValue is the variable's declared default, or nil if it has none.
	DefaultValue *string `json:"defaultValue"`
	// MaxLength is the declared maximum length for a text-type variable, or nil
	// if undeclared.
	MaxLength *int `json:"maxLength"`
	// ReferenceTable is the backing table name for a reference-type variable, or
	// nil for any other type.
	ReferenceTable *string `json:"referenceTable"`
	// Validation is the named validation rule the backing data source declares
	// for this variable's value, or nil if it declares none.
	Validation *CatalogVariableValidation `json:"validation"`
}

// CatalogVariableValidation is a named validation rule the backing data source declares for a
// catalog item variable's value.
type CatalogVariableValidation struct {
	Name    string `json:"name"`
	Regex   string `json:"regex"`
	Message string `json:"message"`
}

// CatalogVariableChoice is one selectable option on a choice-based catalog item
// variable: Value is what a case create submits for it, Text the label shown to
// the user, and Order its position in the list. All three are pointers because
// the backing data source can genuinely leave any of them unset, and an absent
// value must be null rather than "" or 0.
type CatalogVariableChoice struct {
	Value *string `json:"value"`
	Text  *string `json:"text"`
	Order *int    `json:"order"`
}

// GetCatalogItemVariablesResponse is the response for
// GET /catalogs/{catalogId}/items/{catalogItemId}/variables.
type GetCatalogItemVariablesResponse struct {
	Variables []CatalogItemVariable `json:"variables"`
}

// SearchContactsFilters holds the optional filter criteria for a contact search.
type SearchContactsFilters struct {
	SearchQuery string `json:"searchQuery"`
}

// ProjectContact is a contact associated with a project. For the Postgres
// data source, backed by the project_contact table (migration 0027).
type ProjectContact struct {
	// ProjectContactID is this membership row's own id (project_contact.id): the
	// key the membership writes (PATCH/DELETE /projects/{id}/memberships/{projectContactId}
	// and the resend) take. Unlike ID it exists for every row, including one
	// with no linked user, and it is unique where an address is not. Omitted
	// when the data source cannot supply it.
	ProjectContactID string `json:"projectContactId,omitempty"`
	// ID is the contact's user id, for linking a row to that user's profile. Nil when
	// the row has no contact record linked, or when the backing instance predates the
	// field -- both are normal, so callers must render the row without a link rather
	// than treating it as an error. A pointer keeps "no id" distinguishable from an
	// empty id internally; on the wire both a nil and an absent id are omitted, so the
	// published shape is unchanged.
	ID *string `json:"id,omitempty"`
	// Name is nil when the row has no contact record linked -- the name is only ever
	// known from that record.
	Name *string `json:"name"`
	// Email is the linked contact record's address, falling back to the address the row
	// was invited under when no contact record is linked, so a row whose contact record was never created stays identifiable instead
	// of carrying no name and no address at all.
	Email                string   `json:"email"`
	RegistrationState    string   `json:"registrationState"`
	NotificationsEnabled bool     `json:"notificationsEnabled"`
	IsCsIntegrationUser  bool     `json:"isCsIntegrationUser"`
	Roles                []string `json:"roles"`
	// AccountRoles are this person's account-level roles (role.name), a
	// SEPARATE list from Roles and never merged into it: Roles is what they
	// may do on THIS project, AccountRoles what they are across the account
	// they belong to. It holds only the five roles the membership write owns
	// -- external, customer/partner, and the derived customer_admin/
	// partner_admin -- so an internal role a staff account happens to hold
	// never leaks into a customer-facing contact list. Empty for a row with
	// no linked "user" row, since account roles live on the user.
	//
	// The admin entry is the point: admin is stored per project now, and a
	// user is an account admin when ANY of their memberships carries the
	// project ADMIN role. Returning it here is what lets both portals render
	// an "Admin" badge on a contact list without a second call per row.
	AccountRoles []string `json:"accountRoles"`
	// CustomerContactPresent and GrantsCaseAccess answer "can this person actually see
	// this project's cases" per row, not just "are they listed". CustomerContactPresent
	// is whether a contact record is linked at all (false is the same fault ID==nil
	// signals, restated as an explicit boolean rather than an absence a caller has to
	// notice). GrantsCaseAccess is the access rule the backing data source actually
	// applies: a linked contact record AND the address the row was invited under matching
	// that record's own address, compared case-insensitively (on Postgres, the row must
	// also be REGISTERED). Deliberately not a
	// restatement of CustomerContactPresent -- a row invited under one address but linked
	// to a contact whose own address differs is invisible to both people, and that does
	// happen on genuine customer rows, not only on integration/system accounts.
	CustomerContactPresent bool `json:"customerContactPresent"`
	GrantsCaseAccess       bool `json:"grantsCaseAccess"`
	// SalesforceSync is omitted for a membership that is in Salesforce;
	// PENDING while a deferred Salesforce write is still owed for it,
	// FAILED when that write gave up (see domain.SalesforceWriteRequest).
	SalesforceSync *string `json:"salesforceSync,omitempty"`
}

// SearchProjectContactsRequest is the input for POST /projects/{id}/contacts/search.
// Filters and Pagination are both optional.
type SearchProjectContactsRequest struct {
	Filters    SearchContactsFilters `json:"filters"`
	Pagination Pagination            `json:"pagination"`
}

// SearchProjectContactsResponse is the paginated result of a project contact search.
type SearchProjectContactsResponse struct {
	Contacts []ProjectContact `json:"contacts"`
	Total    int              `json:"total"`
	Limit    int              `json:"limit"`
	Offset   int              `json:"offset"`
}

// AccountContact is a contact associated with an account. For the Postgres
// data source, backed by the account_contact table (migration 0026).
type AccountContact struct {
	Name      string `json:"name"`
	Email     string `json:"email"`
	IsPrimary bool   `json:"isPrimary"`
}

// SearchAccountContactsRequest is the input for POST /accounts/{id}/contacts/search.
// Filters and Pagination are both optional.
type SearchAccountContactsRequest struct {
	Filters    SearchContactsFilters `json:"filters"`
	Pagination Pagination            `json:"pagination"`
}

// SearchAccountContactsResponse is the paginated result of an account contact search.
type SearchAccountContactsResponse struct {
	Contacts []AccountContact `json:"contacts"`
	Total    int              `json:"total"`
	Limit    int              `json:"limit"`
	Offset   int              `json:"offset"`
}

// PatchChangeRequestRequest is the request body for PATCH /change-requests/{id}.
// All fields are optional, but at least one must be provided. An explicit null
// clears ImplementationPlan, Priority, Category, RequestedByID,
// AffectedServicesText, AffectedComponentsText and RollbackDurationText and
// counts as a field. A null DurationInput is forwarded by the data source that
// talks to the previous system directly and refused, like any DurationInput, by
// the PostgreSQL data sources. CustomerGroupID and EnvironmentIDs refuse a null;
// on every other field a null is read as omitted.
type PatchChangeRequestRequest struct {
	Title              *string              `json:"title,omitempty"`
	Description        *string              `json:"description,omitempty"`
	ProjectID          *string              `json:"projectId,omitempty"`
	CaseID             *string              `json:"caseId,omitempty"`
	DeploymentID       *string              `json:"deploymentId,omitempty"`
	DeployedProductID  *string              `json:"deployedProductId,omitempty"`
	ServiceID          *string              `json:"serviceId,omitempty"`
	ServiceOfferingID  *string              `json:"serviceOfferingId,omitempty"`
	AssignedEngineerID *string              `json:"assignedEngineerId,omitempty"`
	AssignedTeamID     *string              `json:"assignedTeamId,omitempty"`
	PlannedStartOn     *string              `json:"plannedStartOn,omitempty"`
	PlannedEndOn       *string              `json:"plannedEndOn,omitempty"`
	Impact             *ChangeRequestImpact `json:"impact,omitempty"`
	State              *ChangeRequestState  `json:"state,omitempty"`
	Type               *ChangeRequestType   `json:"type,omitempty"`
	Justification      *string              `json:"justification,omitempty"`
	ImpactDescription  *string              `json:"impactDescription,omitempty"`
	ServiceOutage      *string              `json:"serviceOutage,omitempty"`
	CommunicationPlan  *string              `json:"communicationPlan,omitempty"`
	RollbackPlan       *string              `json:"rollbackPlan,omitempty"`
	TestPlan           *string              `json:"testPlan,omitempty"`
	// IsCustomerApproved / IsCustomerReviewed are the CUSTOMER's answer, which only
	// the customer can give (a registered contact of the change request's project,
	// in the Customer Portal): no staff action records the customer's approval or
	// review on their behalf, because it is the customer's decision and
	// ServiceNow's record of it is audited. From anyone else, on the PostgreSQL
	// data source, any value is a 400 and nothing is written. See
	// repository.refuseStaffCustomerOutcomeFlags and entity-service's CLAUDE.md.
	IsCustomerApproved *bool `json:"isCustomerApproved,omitempty"`
	IsCustomerReviewed *bool `json:"isCustomerReviewed,omitempty"`
	RequestApproval    *bool `json:"requestApproval,omitempty"`
	// ExpectedPlannedStartOn / ExpectedPlannedEndOn go with a CUSTOMER'S answer
	// (IsCustomerApproved / IsCustomerReviewed from an external caller) and
	// nothing else: the planned window the customer was shown when they gave it
	// (RFC 3339, as the change request reads). Each one sent must still equal
	// the stored bound, under the same row lock as the answer, or the answer is
	// refused with a 409 -- a page opened before the change was re-scheduled
	// cannot approve a time its reader never saw. Omitted: no check (an answer
	// sent without them is recorded as it always was). Postgres data source
	// only; refused for any other caller or request.
	ExpectedPlannedStartOn *string `json:"expectedPlannedStartOn,omitempty"`
	ExpectedPlannedEndOn   *string `json:"expectedPlannedEndOn,omitempty"`
	// ConfirmCustomerUpdatedDate is WSO2's ACCEPTANCE of the time a customer
	// proposed for the change (change_request.customer_updated_date_confirmation, the
	// confirmation of the proposed date): the only value this API takes
	// is "agree", sent by staff with the proposal's own version
	// (ExpectedCustomerUpdatedOn) and the planned window the page showed
	// (ExpectedPlannedStartOn / ExpectedPlannedEndOn, all three required). It
	// applies the customer's proposed start to the planned window (the planned
	// length is kept) and moves the change from Customer Approval straight to
	// Scheduled in one write: no CAB approval again, no second ask of the
	// customer. To decline a proposal, staff propose a different time (state
	// "authorize" with the window they want, which writes "disagree"). It goes
	// alone: with nothing but the three expected* fields. Refused for an external
	// caller (403), while no proposal is waiting and for a time that no registered
	// contact of the project is recorded as having proposed (409, errorCode
	// change_request_proposer_not_recorded). PostgreSQL data source
	// only. See repository.acceptCustomerProposal and entity-service's CLAUDE.md,
	// "A customer's proposed time".
	ConfirmCustomerUpdatedDate *string `json:"confirmCustomerUpdatedDate,omitempty"`
	// ExpectedCustomerUpdatedOn names the proposal a staff answer is about (RFC 3339,
	// as ChangeRequest.CustomerProposal.StartOn prints it): it must still be the
	// stored proposed start, under the row lock, or the answer is refused with a 409
	// -- a page opened before the customer proposed another time can never answer
	// the new one. Required with ConfirmCustomerUpdatedDate; on a staff state
	// "authorize" it is required while a proposal is waiting and refused (409) when
	// none is. Over a stored time that nobody is recorded as having proposed it is
	// optional on "authorize" (no proposal waits) and must be the stored time when sent.
	// Postgres data source only.
	ExpectedCustomerUpdatedOn *string `json:"expectedCustomerUpdatedOn,omitempty"`
	// OnHold/OnHoldReason gate change_request.is_on_hold/on_hold_reason
	// (migration 0178). Combinable with every other field
	// on this PATCH, including State -- this endpoint has no exclusive/
	// combinable grouping at all (unlike UpdateCaseRequest's state/watchList/
	// assigneeEmail/... exclusive group; see entity-service's own CLAUDE.md
	// "Change requests" -> "On hold" for why that precedent was deliberately
	// NOT followed here), so OnHold slots in as just another independently
	// settable field, same as Impact or AssignedTeamID.
	//
	// OnHold is the gate: when the change request is CURRENTLY on hold
	// (change_request.is_on_hold = true, read fresh inside the PATCH
	// transaction, not from this request), a PATCH that also sets State is
	// rejected with a ValidationError UNLESS this same PATCH is also setting
	// OnHold to false -- "take it off hold and advance in one call" is
	// explicitly allowed. Taking a record off hold (OnHold: false) is never
	// itself blocked by anything, state change or not. A PATCH that does not
	// touch State at all is never affected by this gate regardless of the
	// record's on-hold status -- editing, say, Description while on hold
	// still succeeds.
	//
	// Setting OnHold to true sets on_hold_reason to OnHoldReason if
	// provided in the same request, else NULL (a fresh hold event does not inherit a stale reason
	// from a previous hold period). Setting OnHold to false always clears
	// on_hold_reason, regardless of whether
	// OnHoldReason also accompanies this same request. OnHoldReason may also
	// be sent alone (OnHold omitted) to edit the reason text of an existing
	// hold without touching OnHold itself.
	//
	// The hold, like ServiceID and ServiceOfferingID, is PostgreSQL-only: it is
	// never mirrored to the previous system, and the data source that talks to
	// that system directly refuses a request carrying any of the four (400).
	OnHold       *bool   `json:"onHold,omitempty"`
	OnHoldReason *string `json:"onHoldReason,omitempty"`
	// IsPlanningVisibleToCustomers ("Implementation Plan visible to customers")
	// controls whether the Implementation Plan is exposed to the customer on
	// the customer-facing portal. Like IsCustomerApproved/IsCustomerReviewed
	// above, a plain *bool is sufficient here: nil means omitted, and a
	// non-nil pointer -- including one pointing at false -- is forwarded
	// as-is, so an explicit false is never confused with "not provided".
	IsPlanningVisibleToCustomers *bool `json:"isPlanningVisibleToCustomers,omitempty"`

	// CustomerApprovalRequired / CustomerReviewRequired: see
	// CreateChangeRequestRequest. Editable only until the gate they control
	// has been passed -- CustomerApprovalRequired while the change is New,
	// Assess or Authorize; CustomerReviewRequired until it leaves Review --
	// after which a change is refused with a ValidationError (a write that
	// does not change the stored value is always accepted). Distinct from
	// IsCustomerApproved / IsCustomerReviewed above, which record the
	// customer's outcome. Postgres data source only.
	CustomerApprovalRequired *bool `json:"customerApprovalRequired,omitempty"`
	CustomerReviewRequired   *bool `json:"customerReviewRequired,omitempty"`

	// ImplementationDeviation sets the "Deviation from the implementation plan"
	// (see ChangeRequest.ImplementationDeviation). nil leaves it unchanged; a
	// blank value -- no text once its markup is removed, so "<p><br></p>" too --
	// clears it (a plain *string: an explicit null is read as omitted, unlike
	// the pointer-to-pointer fields below). It is not one of the
	// approved lock's fields: it is recorded in implement, review and
	// customer_review. Before implementation a change is a 400
	// change_request_deviation_not_yet (in new, clearing one a clone carried over
	// is accepted), and in a final state (closed, canceled, rollback) a 400
	// change_request_deviation_final; resending the stored value is always
	// accepted. The state judged is the stored one, so a PATCH that closes the
	// change from review may still record the deviation, and one that moves it
	// from scheduled to implement may not. Request Approval is refused (400
	// change_request_deviation_not_incorporated) while one is stored, unless the
	// same PATCH clears it. Staff only (a customer's PATCH may not carry it).
	// A backing data source that cannot store it refuses it (400), and it is
	// never mirrored to the previous system.
	ImplementationDeviation *string `json:"implementationDeviation,omitempty"`

	// The fields below are the change-request field-parity additions.
	// ImplementationPlan, Priority, Category, RequestedByID,
	// AffectedServicesText, AffectedComponentsText, RollbackDurationText,
	// CustomerGroupID and DurationInput are pointers to pointers, to distinguish
	// three states:
	//   - nil outer pointer: field omitted -- leave the value unchanged
	//   - non-nil outer, nil inner: explicit null -- clear the value
	//   - non-nil outer, non-nil inner: set the value
	// On the wire an explicit null reaches the struct as the second state
	// through PatchChangeRequestRequest.UnmarshalJSON
	// (change_request_patch_json.go), and counts as a field: encoding/json alone
	// reads a null as an omitted field. CustomerGroupID's null is refused like
	// any other value, and so is EnvironmentIDs' (UnmarshalJSON keeps it as a
	// non-nil pointer to a nil slice). DurationInput's null clears only on the
	// data source that talks to the previous system directly; the PostgreSQL data
	// sources refuse any DurationInput (see its comment). The tags carry
	// omitempty so a marshalled request (the write-back failure record) reads
	// back the same way.
	// DeploymentProductIDs, EnvironmentIDs and DeploymentIDs use a single
	// pointer instead: nil means omitted (for the first and the last a null
	// too), and any non-nil slice (including an explicitly empty one) replaces
	// the whole list -- the same convention CreateIncidentRequest's WatchList
	// already uses, since an array field has no separate "null" state worth
	// distinguishing from "empty". Comment and WorkNote are plain pointers:
	// journal entries, append-only, which cannot be cleared (a null is read as
	// omitted).
	ImplementationPlan **string `json:"implementationPlan,omitempty"`
	// Priority is critical, high, moderate or low. Anything else is a 400,
	// planning included: rows migrated from the previous system can read back
	// "planning" (its priority 5), but it is not a value this API sets.
	Priority               **ChangeRequestPriority `json:"priority,omitempty"`
	Category               **ChangeRequestCategory `json:"category,omitempty"`
	RequestedByID          **string                `json:"requestedById,omitempty"`
	AffectedServicesText   **string                `json:"affectedServicesText,omitempty"`
	AffectedComponentsText **string                `json:"affectedComponentsText,omitempty"`
	// RollbackDurationText is a raw, unvalidated string (e.g. "2 hours");
	// parsing or normalizing it is a decision for the layer above, not this one.
	RollbackDurationText **string  `json:"rollbackDurationText,omitempty"`
	DeploymentProductIDs *[]string `json:"deploymentProductIds,omitempty"`
	// CustomerGroupID and EnvironmentIDs are NO LONGER ACCEPTED (any value,
	// null included, is a 400); see CreateChangeRequestRequest.
	CustomerGroupID **string  `json:"customerGroupId,omitempty"`
	EnvironmentIDs  *[]string `json:"environmentIds,omitempty"`
	// DeploymentIDs replaces the whole list of the project's deployments the
	// change touches (an explicitly empty array clears it, and with it the
	// deployment products that follow from it). Together
	// with ProjectID and DeploymentProductIDs it is editable
	// only until the change request is approved: once it has reached
	// customer_approval or scheduled (or any later state) a change is refused
	// with a ValidationError, while resending the stored value is accepted. The
	// relationship rules are those of CreateChangeRequestRequest.ProjectID.
	// Changing ProjectID while deployments are stored requires DeploymentIDs
	// in the same request. Cannot be combined with the single DeploymentID /
	// DeployedProductID fields. PostgreSQL data source only.
	DeploymentIDs *[]string `json:"deploymentIds,omitempty"`
	// Comment and WorkNote append a new journal entry (the customer-visible
	// "Additional comments" and the internal "Work notes"); they reject an
	// empty or whitespace-only value, and neither can be used to clear anything.
	Comment  *string `json:"comment,omitempty"`
	WorkNote *string `json:"workNote,omitempty"`
	// DurationInput is the calendar duration in whole seconds. The PostgreSQL
	// data sources have no column for it and refuse any value, null included.
	// The data source that talks to the previous system directly forwards it (a
	// null as a null) without checking it against the planned window; a
	// negative value is a 400.
	DurationInput **int `json:"durationInput,omitempty"`
}

// PatchChangeRequestResponse is the response for PATCH /change-requests/{id}.
type PatchChangeRequestResponse struct {
	Message       string        `json:"message"`
	ChangeRequest ChangeRequest `json:"changeRequest"`
}

// ChangeRequestLinkSelection is a change request's customer-scope selection as
// a caller states it: the project and, within it, the deployments the change
// touches, plus the deployment products that follow from those deployments.
// It is what the repository validates and derives from.
type ChangeRequestLinkSelection struct {
	ProjectID *string
	// AssignmentGroupID is the group the change is assigned to (the create
	// form's "Assignment group"). When stated it must be a row of "group", the
	// table work_item.assignment_group_id references and the one ServiceNow's
	// groups are mirrored into. It is checked here, ahead of the write, so a
	// group that is not one is refused in words naming the field.
	AssignmentGroupID *string
	// DeploymentIDs are the chosen deployments, in the order given.
	DeploymentIDs []string
	// DeploymentProductIDs is nil when the caller did not state them. Deployment
	// products are read-only: when stated they must equal the derived set.
	DeploymentProductIDs []string
}

// ChangeRequestLinkSet is a validated, derived ChangeRequestLinkSelection --
// exactly what is stored and returned on the change request detail.
type ChangeRequestLinkSet struct {
	ProjectID          string
	Deployments        []EntityRef
	DeploymentProducts []EntityRef
}

// ChangeRequestLinkOptionsRequest is the input for POST /change-requests/link-options:
// the lookup behind the change request form's Customer Project -> Deployments ->
// Deployment products cascade (and the read-only Customer Group).
type ChangeRequestLinkOptionsRequest struct {
	// ProjectID is the selected Customer Project (required).
	ProjectID string `json:"projectId"`
	// DeploymentIDs are the deployments chosen so far (optional). When present
	// they must belong to ProjectID and the response lists the deployment
	// products that follow from them.
	DeploymentIDs []string `json:"deploymentIds,omitempty"`
}

// ChangeRequestDeploymentOption is one selectable deployment of the project.
type ChangeRequestDeploymentOption struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Type is the deployment type, i.e. its environment role
	// (primary_production, staging, qa, ...).
	Type string `json:"type"`
}

// ChangeRequestCustomerContact is one member of a change request's Customer
// Group: a REGISTERED portal-user contact of the change request's Customer
// Project. The group is derived (never stored): see
// repository.loadProjectCustomerContacts.
type ChangeRequestCustomerContact struct {
	// ID is the project contact's id (project_contact.id).
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email,omitempty"`
}

// ChangeRequestDeploymentProductOption is one deployment product (a deployed
// product) that follows from the chosen deployments.
type ChangeRequestDeploymentProductOption struct {
	ID string `json:"id"`
	// Name is "<product> <version>".
	Name string `json:"name"`
	// Deployment is the chosen deployment this product is deployed in.
	Deployment EntityRef `json:"deployment"`
}

// ChangeRequestLinkOptionsResponse is the response for POST /change-requests/link-options.
type ChangeRequestLinkOptionsResponse struct {
	// Deployments are the project's active deployments, name order.
	Deployments []ChangeRequestDeploymentOption `json:"deployments"`
	// DeploymentProducts follow from the chosen deployments; read-only on the
	// form. Empty when none were chosen.
	DeploymentProducts []ChangeRequestDeploymentProductOption `json:"deploymentProducts"`
	// CustomerContacts are the project's registered contacts -- the read-only
	// Customer Group of a change request on it, name order; empty when it has
	// none.
	CustomerContacts []ChangeRequestCustomerContact `json:"customerContacts"`
}

// TimeCardState represents the workflow state of a time card.
type TimeCardState string

const (
	TimeCardStatePending   TimeCardState = "pending"
	TimeCardStateSubmitted TimeCardState = "submitted"
	TimeCardStateApproved  TimeCardState = "approved"
	TimeCardStateRejected  TimeCardState = "rejected"
	TimeCardStateProcessed TimeCardState = "processed"
	TimeCardStateRecalled  TimeCardState = "recalled"
)

// SearchTimeCardsFilters holds optional filter criteria for POST /time-cards/search.
type SearchTimeCardsFilters struct {
	ProjectIDs   []string        `json:"projectIds,omitempty"`
	CaseID       *string         `json:"caseId,omitempty"`
	UserID       *string         `json:"userId,omitempty"`
	ApproverID   *string         `json:"approverId,omitempty"`   // eligible approver (SN approver_list); their own cards are always excluded server-side
	ApprovedByID *string         `json:"approvedById,omitempty"` // who actually approved (SN approved_by)
	UserIDs      []string        `json:"userIds,omitempty"`      // match cards submitted by any of these users (OR semantics)
	TeamIDs      []string        `json:"teamIds,omitempty"`      // match cards submitted by a current member (team_member) of any of these teams
	StartDate    *string         `json:"startDate,omitempty"`
	EndDate      *string         `json:"endDate,omitempty"`
	States       []TimeCardState `json:"states,omitempty"`
}

// TimeCardSortField enumerates the columns available for sorting time-card search results.
type TimeCardSortField string

const (
	TimeCardSortFieldUpdatedOn TimeCardSortField = "updatedOn"
	TimeCardSortFieldWorkDate  TimeCardSortField = "workDate"
)

// TimeCardSortOrder controls the sort direction.
type TimeCardSortOrder string

const (
	TimeCardSortOrderAsc  TimeCardSortOrder = "asc"
	TimeCardSortOrderDesc TimeCardSortOrder = "desc"
)

// TimeCardSort specifies the sort field and direction for time-card search results.
type TimeCardSort struct {
	Field TimeCardSortField `json:"field"`
	Order TimeCardSortOrder `json:"order"`
}

// SearchTimeCardsRequest is the request body for POST /time-cards/search.
// SortBy defaults to updatedOn desc when its Field is left empty.
type SearchTimeCardsRequest struct {
	Filters    *SearchTimeCardsFilters `json:"filters,omitempty"`
	SortBy     TimeCardSort            `json:"sortBy"`
	Pagination Pagination              `json:"pagination"`
}

// Time card aggregate groupings (AggregateTimeCardsRequest.GroupBy).
const (
	TimeCardGroupByState   = "state"
	TimeCardGroupByUser    = "user"
	TimeCardGroupByProject = "project"
	TimeCardGroupByDay     = "day"
	TimeCardGroupByTeam    = "team"
)

// Time card aggregate measures (AggregateTimeCardsRequest.Measure): what the
// buckets are ranked by, and so which ones survive the MaxGroups cap.
const (
	TimeCardMeasureCount   = "count"
	TimeCardMeasureMinutes = "minutes"
)

// MaxTimeCardAggregateDays caps a "day" grouping's window (startDate to
// endDate, both inclusive): one bucket per day, so the window is the
// response size.
const MaxTimeCardAggregateDays = 31

// AggregateTimeCardsRequest is the request body for POST /time-cards/aggregate:
// the time cards POST /time-cards/search would match for Filters, counted and
// their logged minutes summed per value of GroupBy.
//
// GroupBy is one of the TimeCardGroupBy* values (required). "day" requires
// both Filters.StartDate and Filters.EndDate, a window of at most
// MaxTimeCardAggregateDays (both inclusive), and returns one bucket per day of
// that window in date order, including days with no cards; MaxGroups and
// Measure do not apply to it.
// "team" requires Filters.TeamIDs and returns one bucket per one of those
// teams (keyed by its id, labelled with its name, a team with no cards at
// zero): the cards of its current members, so an engineer in two of the teams
// counts in both, and the totals are the buckets' sums.
// Every other grouping returns the top MaxGroups buckets (default 10) ranked
// by Measure ("count", the default, or "minutes"), the rest folded into
// OthersCount / OthersMinutes.
type AggregateTimeCardsRequest struct {
	Filters   *SearchTimeCardsFilters `json:"filters,omitempty"`
	GroupBy   string                  `json:"groupBy"`
	Measure   string                  `json:"measure,omitempty"`
	MaxGroups int                     `json:"maxGroups,omitempty"`
}

// TimeCardRef is a lightweight reference used for user, approvedBy, and project fields.
type TimeCardRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// TimeCardCaseRef is a reference to the case associated with a time card.
type TimeCardCaseRef struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Number string `json:"number"`
}

// TimeCardView is a single time card in search results.
type TimeCardView struct {
	ID                       string           `json:"id"`
	TotalTime                float64          `json:"totalTime"`
	CreatedOn                string           `json:"createdOn"` // deprecated: same value as WorkDate; kept until callers migrate
	WorkDate                 string           `json:"workDate"`  // the date work was actually carried out (not the record's real creation timestamp)
	HasBillable              bool             `json:"hasBillable"`
	TimeAnalyzing            int              `json:"timeAnalyzing"`
	TimeSettingUp            int              `json:"timeSettingUp"`
	TimeReproducingDebugging int              `json:"timeReproducingDebugging"`
	TimeProvidingSolution    int              `json:"timeProvidingSolution"`
	TimePatching             int              `json:"timePatching"`
	IssueComplexity          *string          `json:"issueComplexity"`
	WorkLogComment           *string          `json:"workLogComment"`
	RejectionReason          *string          `json:"rejectionReason"`
	State                    *string          `json:"state"`
	Approvers                []TimeCardRef    `json:"approvers,omitempty"`
	User                     *TimeCardRef     `json:"user"`
	ApprovedBy               *TimeCardRef     `json:"approvedBy"`
	Project                  *TimeCardRef     `json:"project"`
	Case                     *TimeCardCaseRef `json:"case"`
}

// SearchTimeCardsResponse is the response for POST /time-cards/search.
type SearchTimeCardsResponse struct {
	TimeCards []TimeCardView `json:"timeCards"`
	Total     int            `json:"total"`
	Limit     int            `json:"limit"`
	Offset    int            `json:"offset"`
}

// MaxTimeCardMinutes is the most minutes one time card may carry in total
// (the sum of its five duration fields): 8 hours. The limit is per card, not
// a cumulative daily total -- a submitter may log several cards against the
// same case on the same day, each judged on its own.
const MaxTimeCardMinutes = 480

// MaxTimeCardMinutesMessage is the validation message returned when a single
// time card's total exceeds MaxTimeCardMinutes.
const MaxTimeCardMinutesMessage = "Total logged time cannot exceed 8 hours (480 minutes) per time card."

// CreateTimeCardRequest is the request body for POST /time-cards. The submitter
// is taken from the authenticated session, never from the payload; the card is
// created in the "submitted" state. approverIds populate the eligible-approver list.
type CreateTimeCardRequest struct {
	CaseID                   string   `json:"caseId"`
	ProjectID                string   `json:"projectId"`
	Date                     string   `json:"date"` // YYYY-MM-DD
	ApproverIDs              []string `json:"approverIds"`
	IsBillable               bool     `json:"isBillable"`
	IssueComplexity          *string  `json:"issueComplexity,omitempty"`
	WorkLogComment           *string  `json:"workLogComment,omitempty"`
	TimeAnalyzing            int      `json:"timeAnalyzing"`
	TimeSettingUp            int      `json:"timeSettingUp"`
	TimeReproducingDebugging int      `json:"timeReproducingDebugging"`
	TimeProvidingSolution    int      `json:"timeProvidingSolution"`
	TimePatching             int      `json:"timePatching"`
}

// UpdateTimeCardRequest is the request body for PATCH /time-cards/{id}. ID is
// injected from the path. It carries EITHER editable fields (submitter, while the
// card is submitted) OR a state transition: State="approved", or State="rejected"
// with LeadComment. SN enforces authorization (submitter for edits, an eligible
// approver in approver_list for transitions).
type UpdateTimeCardRequest struct {
	ID                       string         `json:"-"`
	State                    *TimeCardState `json:"state,omitempty"`
	LeadComment              *string        `json:"leadComment,omitempty"`
	Date                     *string        `json:"date,omitempty"`
	ApproverIDs              []string       `json:"approverIds,omitempty"`
	IsBillable               *bool          `json:"isBillable,omitempty"`
	IssueComplexity          *string        `json:"issueComplexity,omitempty"`
	WorkLogComment           *string        `json:"workLogComment,omitempty"`
	TimeAnalyzing            *int           `json:"timeAnalyzing,omitempty"`
	TimeSettingUp            *int           `json:"timeSettingUp,omitempty"`
	TimeReproducingDebugging *int           `json:"timeReproducingDebugging,omitempty"`
	TimeProvidingSolution    *int           `json:"timeProvidingSolution,omitempty"`
	TimePatching             *int           `json:"timePatching,omitempty"`
}

// TimeCardMutationResponse is returned by create and update.
type TimeCardMutationResponse struct {
	Message  string        `json:"message,omitempty"`
	TimeCard *TimeCardView `json:"timeCard,omitempty"`
}

// DeleteTimeCardRequest is the input for DELETE /time-cards/{id}.
type DeleteTimeCardRequest struct {
	ID string `json:"-"`
}

// DeleteTimeCardResponse is the output for DELETE /time-cards/{id}.
type DeleteTimeCardResponse struct {
	Message string `json:"message"`
}

// ChangeRequest is the full change request detail returned by GET /change-requests/{id}.
// It extends SearchChangeRequestView with additional fields.
type ChangeRequest struct {
	SearchChangeRequestView
	CreatedBy           string  `json:"createdBy"`
	Justification       *string `json:"justification"`
	ImpactDescription   *string `json:"impactDescription"`
	ServiceOutage       *string `json:"serviceOutage"`
	CommunicationPlan   *string `json:"communicationPlan"`
	RollbackPlan        *string `json:"rollbackPlan"`
	TestPlan            *string `json:"testPlan"`
	HasCustomerApproved bool    `json:"hasCustomerApproved"`
	HasCustomerReviewed bool    `json:"hasCustomerReviewed"`
	// CustomerApprovalRequired / CustomerReviewRequired are the creation
	// form's two checkboxes: the change needs the customer's approval before
	// it is scheduled / the customer's review before it is closed. They drive
	// LegalNextStates. Distinct from HasCustomerApproved / HasCustomerReviewed,
	// which record the customer's outcome.
	CustomerApprovalRequired bool       `json:"customerApprovalRequired"`
	CustomerReviewRequired   bool       `json:"customerReviewRequired"`
	ApprovedBy               *EntityRef `json:"approvedBy"`
	ApprovedOn               *string    `json:"approvedOn"`
	LegalNextStates          []string   `json:"legalNextStates"`

	// CustomerCanAnswer is the VIEWER-specific "may I answer this change
	// request now": true when the caller is a customer (an external caller)
	// who, at this moment, could give the customer's approval / review of it
	// (PATCH {isCustomerApproved} in Customer Approval, {isCustomerReviewed} in
	// Customer Review). In Customer Approval it is also the "may propose a new
	// implementation time" signal, apart from the change being on hold (onHold),
	// which refuses a proposal and not an answer. It is computed on the
	// PostgreSQL data source for external callers only, from the same
	// rules the answer itself is checked against (see
	// repository.customerCanAnswer): the change is in Customer Approval /
	// Customer Review, the caller is a registered PORTAL_USER contact of its
	// project who holds a REQUESTED approval on the live customer stage of that
	// state, and is not blocked from approving (the creator is). It is false for
	// every other state, for the contact who has already been superseded
	// (a sibling answered, the change moved on, the window was re-scheduled),
	// and for any customer who was not asked.
	//
	// A pointer so that "not computed" stays distinct from false: absent (nil,
	// omitted from the JSON) for staff and internal callers, and when the check
	// could not be made. A client
	// that finds it absent falls back to what it knew before the field existed.
	CustomerCanAnswer *bool `json:"customerCanAnswer,omitempty"`

	// CustomerProposal is the conversation about a time the customer proposed
	// (see ChangeRequestCustomerProposal): present on the PostgreSQL data source
	// when customer_updated_on is set, absent otherwise. It is derived from the two
	// synced columns customer_updated_on / customer_updated_date_confirmation,
	// the approver rows and the record of who proposed the time (migration 0249).
	CustomerProposal *ChangeRequestCustomerProposal `json:"customerProposal,omitempty"`

	// The fields below are change-request field-parity additions. All 20 are
	// present on GET /change-requests/{id} and the PATCH receipt (both share
	// the same mapper); none are on the search response, which was
	// deliberately left untouched.

	// Group B -- the create path already writes these; this is the first time
	// they are read back.
	ImplementationPlan *string    `json:"implementationPlan"`
	Priority           *string    `json:"priority"`
	Category           *string    `json:"category"`
	RequestedBy        *EntityRef `json:"requestedBy"`

	// ImplementationDeviation is the "Deviation from the implementation plan":
	// what the implementation or the review actually did differently from
	// ImplementationPlan (rich text). Unlike the plan, it is recorded after the
	// approval: from implement on, until the change request is closed, canceled
	// or rolled back. A clone copies it, and the clone must fold it into its plan
	// and clear it before Request Approval. Internal: null for a restricted
	// (customer) caller, the same line Tags draws. Null when the backing data
	// source has no such field.
	ImplementationDeviation *string `json:"implementationDeviation"`

	// Group C1 -- real content the shared API did not surface before.
	AffectedServicesText   *string `json:"affectedServicesText"`
	AffectedComponentsText *string `json:"affectedComponentsText"`
	RollbackDurationText   *string `json:"rollbackDurationText"`
	// DeploymentProducts follow from Deployments (see
	// CreateChangeRequestRequest.ProjectID). Always a JSON array on the
	// PostgreSQL data source (empty when none). DeploymentProducts names read
	// "<product> <version>".
	DeploymentProducts []EntityRef `json:"deploymentProducts"`
	// CustomerContacts is the change request's Customer Group: the REGISTERED
	// portal-user contacts of its Customer Project, computed live on every read
	// (nothing is stored), name order. Always a JSON array on the PostgreSQL
	// data source: empty without a project or without registered contacts.
	// Read-only -- they are the customer's approvers at Customer Approval /
	// Customer Review.
	CustomerContacts []ChangeRequestCustomerContact `json:"customerContacts"`

	// Tags are the labels attached to the change request's work_item through
	// work_item_tag -- the same rows, read by the same helper (fetchCaseTags),
	// as CaseView.Tags, and managed through the same POST /cases/{id}/tags,
	// DELETE /cases/{id}/tags/{tagId} and POST /tags/search, which take a work
	// item id and accept a change request's. Tags are internal bookkeeping:
	// an array (empty when none) for an Unrestricted (staff) caller, and null for
	// every other read -- a customer (restricted) caller, or a lookup that failed
	// (best-effort, like the case read).
	Tags []Tag `json:"tags"`

	// StandardChange names the standard change template (and version) the change
	// request was raised from, with the values its parameters were given. Staff
	// only, PostgreSQL data sources only; omitted for a change request not raised
	// from a template, and for every other reader. While it is set, the fields the
	// template specifies are read-only (errorCode
	// change_request_standard_template_field).
	StandardChange *ChangeRequestStandardChange `json:"standardChange,omitempty"`

	// Group C2 -- carried for parity, read-through only; no write path is
	// exposed for any of these seven.
	// ChangeRequestType is named to avoid colliding with the ChangeRequestType
	// enum type; it is a distinct, unvalidated choice-list value.
	ChangeRequestType            *string     `json:"changeRequestType"`
	Likelihood                   *string     `json:"likelihood"`
	IsPlanningVisibleToCustomers bool        `json:"isPlanningVisibleToCustomers"`
	ConfirmCustomerUpdatedDate   *string     `json:"confirmCustomerUpdatedDate"`
	CustomerUpdatedOn            *string     `json:"customerUpdatedOn"`
	Labels                       []string    `json:"labels"`
	Deployments                  []EntityRef `json:"deployments"`

	// Group D -- system-maintained, read-only in the dictionary.
	WorkStart    *string `json:"workStart"`
	WorkEnd      *string `json:"workEnd"`
	GitReference *string `json:"gitReference"`
}

// ChangeRequestCustomerProposal is what the change request says about a time the
// customer proposed for it. The previous system already modelled that conversation and
// the synced schema carries it: change_request.customer_updated_on is the customer's
// proposed plan START and change_request.customer_updated_date_confirmation is WSO2's
// answer, AGREE or DISAGREE (the confirmation of the proposed date). Who proposed it is
// recorded by the proposal itself (customer_proposed_by_user_id / customer_proposed_for /
// customer_proposed_on, migration 0249). The object is derived on every read.
//
// Answer is one of
//
//   - "pending":     the change is in Customer Approval, the proposed start differs from
//     the planned start, WSO2 has not answered, and no approval but the customer's own is
//     still asked -- the only state WSO2 can act on (Accept proposed time / Propose a
//     different time). The planned window (PlannedStartOn / PlannedEndOn) is still the
//     one WSO2 planned: a proposal changes nothing until WSO2 answers. A stored time that
//     nobody is recorded as having proposed is pending for a staff reader (ProposerRecorded
//     false, nothing to accept) and "unanswered" for a customer.
//   - "agreed":      WSO2 accepted it (AGREE).
//   - "disagreed":   WSO2 asked for a different time (DISAGREE).
//   - "unanswered":  history -- the change moved on, or the proposal is the planned start
//     already, without an answer.
type ChangeRequestCustomerProposal struct {
	// StartOn is the proposed plan start (customer_updated_on), RFC 3339 in UTC.
	StartOn string `json:"startOn"`
	// EndOn is the proposed end: StartOn plus the length of the planned window (a
	// proposal is a start; the planned length is kept). Present only while the answer
	// is "pending" and the planned window has a length.
	EndOn  *string `json:"endOn,omitempty"`
	Answer string  `json:"answer"`
	// ProposerRecorded says whether a registered contact of the change's project is
	// recorded as having proposed the time: while the answer is "pending", true when the
	// proposal's own record (customer_proposed_by_user_id, written with the proposal) is
	// about the stored time and names a contact who is still a registered contact of the
	// project. A later write to the change by anybody else (a work note, the hold, another
	// writer's write to the work item) does not change it; only a new round does: entering
	// Customer Approval, or a plain Re-schedule, voids it. A change with no record
	// (customer_proposed_for NULL: a time stored before migration 0249, or one written later
	// by another writer on a change that has had no proposal since it entered Customer
	// Approval) is read by the rule that held before 0249: the change's last writer
	// (work_item.updated_by) when that is a registered contact; a write that replaces that
	// writer records them first when they have a user record (migration 0250), so such a
	// proposal stays recorded whoever writes to the change after it. No comment, audit or
	// other log is read. False when nobody is recorded -- a date a WSO2 user wrote in the
	// previous system, one left over from an older cycle, a stored time another writer
	// moved off its record, a contact who has left the project or whose user was deleted.
	// A time nobody is recorded as having proposed is not a proposal WSO2 can accept
	// (CanAccept is false, Accept is refused) and the banner says the proposer is not
	// recorded; proposing a different time is the way on, and the customer then approves
	// it. Absent unless pending. A customer is only ever shown a pending time that
	// somebody is recorded as having proposed (otherwise they read "unanswered").
	ProposerRecorded *bool `json:"proposerRecorded,omitempty"`
	// ProposedByName / ProposedByEmail / ProposedOn: the proposer and the time, only
	// for a staff reader, only while pending and ProposerRecorded is true.
	ProposedByName  *string `json:"proposedByName,omitempty"`
	ProposedByEmail *string `json:"proposedByEmail,omitempty"`
	ProposedOn      *string `json:"proposedOn,omitempty"`
	// ProposedByViewer is set for an external caller (a customer) while the answer is
	// "pending": whether the proposer is the person reading. No names or emails reach a
	// customer.
	ProposedByViewer *bool `json:"proposedByViewer,omitempty"`
	// CanAccept (a staff reader, while "pending"): whether "Accept proposed time"
	// would be accepted right now; when it would not, AcceptBlockedReason says why in
	// the words of the refusal the PATCH would give (nobody is recorded as having
	// proposed the time, the proposed start has passed, the change is on hold, the
	// planned window has no length to keep). The server stays the authority: every act
	// re-checks under the row lock.
	CanAccept           *bool   `json:"canAccept,omitempty"`
	AcceptBlockedReason *string `json:"acceptBlockedReason,omitempty"`
}

// ChangeRequestApproverType is a string enum for the kind of approver assigned to an
// approval stage: a static ServiceNow group, or the change request's dynamic customer contact.
type ChangeRequestApproverType string

const (
	ChangeRequestApproverTypeStaticGroup    ChangeRequestApproverType = "STATIC_GROUP"
	ChangeRequestApproverTypeDynamicContact ChangeRequestApproverType = "DYNAMIC_CONTACT"
)

// ChangeRequestApprovalStatus is a string enum for the overall status of an approval stage.
type ChangeRequestApprovalStatus string

const (
	ChangeRequestApprovalStatusApproved ChangeRequestApprovalStatus = "APPROVED"
	ChangeRequestApprovalStatusRejected ChangeRequestApprovalStatus = "REJECTED"
	ChangeRequestApprovalStatusPending  ChangeRequestApprovalStatus = "PENDING"
)

// ChangeRequestApprover is a single approver's response within an approval stage.
// Status is an open string set (e.g. APPROVED, NOT_REQUIRED, REQUESTED, REJECTED,
// CANCELLED, NO_CONSENSUS, or an unrecognized value uppercased) rather than a fixed
// enum, so it is passed through as-is rather than validated against a closed list.
type ChangeRequestApprover struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Status      string  `json:"status"`
	CreatedOn   *string `json:"createdOn"`
	RespondedOn *string `json:"respondedOn"`
	Comments    *string `json:"comments"`
	// CanDecide is true only on the CALLING user's own approver row, and only
	// when that row is still REQUESTED and the caller may actually decide it
	// right now: they are not the change request's creator/requester, and (for
	// an internal stage: peer, CAB, review) are an active internal user,
	// and the change request is in the state the row's stage belongs to (a
	// REQUESTED row on a stage the change has moved past is false). The webapp
	// should render
	// Approve/Reject exactly when this is true. Populated by the Postgres data
	// source only; always false on every other row and under the ServiceNow
	// data source (where ServiceNow itself enforces who may decide).
	CanDecide bool `json:"canDecide"`
}

// ChangeRequestApproval represents a single approval stage (e.g. Assess, Authorize,
// Customer Approval) on a change request, along with the individual approvers within
// that stage. A change request may have zero to several stages depending on its
// current state.
type ChangeRequestApproval struct {
	Stage        string                      `json:"stage"`
	ApproverType ChangeRequestApproverType   `json:"approverType"`
	ApproverName string                      `json:"approverName"`
	Status       ChangeRequestApprovalStatus `json:"status"`
	// AssignmentGroup is the "group" row this stage was provisioned against
	// (approval_stage.assignment_group_id), so a client can open it
	// (GET /groups/{id}) and list who sits in it. null for the Customer
	// Approval / Customer Review stages (their approvers are the project's
	// registered contacts, not a group) and for any stage recorded against no
	// group. ApproverName is
	// unchanged and still carries the display name.
	AssignmentGroup *ChangeRequestApprovalGroup `json:"assignmentGroup"`
	Approvers       []ChangeRequestApprover     `json:"approvers"`
}

// ChangeRequestApprovalGroup is the id and name of the group an approval stage
// is assigned to.
type ChangeRequestApprovalGroup struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ChangeRequestApprovals is the response for GET /change-requests/{id}/approvals.
type ChangeRequestApprovals struct {
	Approvals []ChangeRequestApproval `json:"approvals"`
}

// ChangeRequestApprovalDecisionRequest is the request body for
// POST /change-requests/{id}/approvals/decision.
type ChangeRequestApprovalDecisionRequest struct {
	// Decision is the caller's decision on their own pending approval
	// ("approved" or "rejected").
	Decision string `json:"decision"`
}

// ChangeRequestApprovalDecisionResponse is the response for
// POST /change-requests/{id}/approvals/decision.
type ChangeRequestApprovalDecisionResponse struct {
	// ID is the UUID of the approval record that was decided.
	ID string `json:"id"`
	// State is the resulting state of the approval ("approved" or "rejected").
	State string `json:"state"`
}

// VulnerabilityPriority is a string enum for the priority (severity) of a product vulnerability.
type VulnerabilityPriority string

const (
	VulnerabilityPriorityInfo     VulnerabilityPriority = "info"
	VulnerabilityPriorityLow      VulnerabilityPriority = "low"
	VulnerabilityPriorityMedium   VulnerabilityPriority = "medium"
	VulnerabilityPriorityHigh     VulnerabilityPriority = "high"
	VulnerabilityPriorityCritical VulnerabilityPriority = "critical"
	VulnerabilityPriorityUnknown  VulnerabilityPriority = "unknown"
)

// SearchProductVulnerabilitiesFilters holds optional filter fields for a vulnerability search.
type SearchProductVulnerabilitiesFilters struct {
	SearchQuery    string                 `json:"searchQuery,omitempty"`
	Priority       *VulnerabilityPriority `json:"priority,omitempty"`
	ProductName    string                 `json:"productName,omitempty"`
	ProductVersion string                 `json:"productVersion,omitempty"`
	// CveID matches one CVE exactly (case- and surrounding-whitespace-insensitive,
	// no wildcards), unlike SearchQuery's substring match. A blank value means
	// "not provided".
	CveID string `json:"cveId,omitempty"`
}

// SearchProductVulnerabilitiesRequest is the input for POST /products/vulnerabilities/search.
type SearchProductVulnerabilitiesRequest struct {
	Filters    *SearchProductVulnerabilitiesFilters `json:"filters,omitempty"`
	Pagination Pagination                           `json:"pagination"`
}

// ProductVulnerabilityView is the representation of a vulnerability returned in search results
// and as the single-item GET response.
type ProductVulnerabilityView struct {
	ID              string  `json:"id"`
	CveID           string  `json:"cveId"`
	VulnerabilityID string  `json:"vulnerabilityId"`
	Priority        string  `json:"priority"`
	ProductName     *string `json:"productName"`
	ProductVersion  *string `json:"productVersion"`
	ComponentName   string  `json:"componentName"`
	Version         string  `json:"version"`
	Type            string  `json:"type"`
	ComponentType   *string `json:"componentType"`
	UpdateLevel     *string `json:"updateLevel"`
	UseCase         *string `json:"useCase"`
	Justification   *string `json:"justification"`
	Resolution      *string `json:"resolution"`
}

// SearchProductVulnerabilitiesResponse is the paginated result of a vulnerability search.
type SearchProductVulnerabilitiesResponse struct {
	ProductVulnerabilities []ProductVulnerabilityView `json:"productVulnerabilities"`
	Total                  int                        `json:"total"`
	Limit                  int                        `json:"limit"`
	Offset                 int                        `json:"offset"`
}

// ProductVulnerabilitySyncItem is one entry submitted to a full-replace sync of product
// vulnerabilities. WSO2ID is the join key used to match this item against an existing
// record (the business_key column). ScannerName is accepted for wire compatibility but has
// no column in product_vulnerability and is not stored by the Postgres data source.
type ProductVulnerabilitySyncItem struct {
	WSO2ID                 string `json:"wso2Id"`
	ComponentName          string `json:"componentName"`
	ApprovedBySecurityTeam bool   `json:"approvedBySecurityTeam"`
	ComponentType          string `json:"componentType"`
	ComponentVersion       string `json:"componentVersion"`
	CVE                    string `json:"cve"`
	Justification          string `json:"justification"`
	ProductName            string `json:"productName"`
	ProductVersion         string `json:"productVersion"`
	Resolution             string `json:"resolution"`
	ScannerName            string `json:"scannerName"`
	Severity               any    `json:"severity"`
	UpdateLevel            string `json:"updateLevel"`
	UseCase                string `json:"useCase"`
	VulnerabilityID        string `json:"vulnerabilityId"`
	WSO2Resolution         string `json:"wso2Resolution"`
}

// ProductVulnerabilitySyncResult reports the outcome of a full-replace product vulnerability
// sync. Fields are pointers because the downstream data source may omit or partially populate
// them; a nil field means the count was not reported, not that it was zero.
type ProductVulnerabilitySyncResult struct {
	InsertedRecords *int `json:"insertedRecords,omitempty"`
	UpdatedRecords  *int `json:"updatedRecords,omitempty"`
	DeletedRecords  *int `json:"deletedRecords,omitempty"`
}

// CallRequestStateType is the state of a call request as a domain string enum.
type CallRequestStateType string

const (
	CallRequestStatePendingOnCustomer CallRequestStateType = "pending_on_customer"
	CallRequestStatePendingOnWSO2     CallRequestStateType = "pending_on_wso2"
	CallRequestStateScheduled         CallRequestStateType = "scheduled"
	CallRequestStateCustomerRejected  CallRequestStateType = "customer_rejected"
	CallRequestStateWSO2Rejected      CallRequestStateType = "wso2_rejected"
	CallRequestStateCanceled          CallRequestStateType = "canceled"
	CallRequestStateNotesPending      CallRequestStateType = "notes_pending"
	CallRequestStateConcluded         CallRequestStateType = "concluded"
)

// CallRequestState holds the state of a call request.
// ID is the string state enum key (see CallRequestStateType); Label is the
// human-readable display label.
type CallRequestState struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// CallRequestCaseRef is a reference to a case embedded in a call request.
type CallRequestCaseRef struct {
	ID     string  `json:"id"`
	Name   string  `json:"name"`
	Number *string `json:"number,omitempty"`
}

// BusinessCriticality represents the criticality level of an IT service.
type BusinessCriticality string

const (
	BusinessCriticalityMostCritical     BusinessCriticality = "most_critical"
	BusinessCriticalitySomewhatCritical BusinessCriticality = "somewhat_critical"
	BusinessCriticalityLessCritical     BusinessCriticality = "less_critical"
	BusinessCriticalityNotCritical      BusinessCriticality = "not_critical"
)

// ServiceClassification represents the classification of an IT service.
type ServiceClassification string

const (
	ServiceClassificationBusinessService             ServiceClassification = "business_service"
	ServiceClassificationTechnologyManagementService ServiceClassification = "technology_management_service"
	ServiceClassificationApplicationService          ServiceClassification = "application_service"
)

// ITService is a single CMDB service entry returned in a search response.
type ITService struct {
	ID                    string                 `json:"id"`
	Name                  *string                `json:"name"`
	Class                 *string                `json:"class"`
	BusinessCriticality   *BusinessCriticality   `json:"businessCriticality"`
	ServiceClassification *ServiceClassification `json:"serviceClassification"`
	SupportGroup          *EntityRef             `json:"supportGroup"`
}

// ConfigurationItem is a single CMDB configuration item returned in a search response.
type ConfigurationItem struct {
	ID          string  `json:"id"`
	Name        *string `json:"name"`
	Description *string `json:"description"`
	Class       *string `json:"class"`
}

// SearchConfigurationItemsFilters holds optional filter criteria for configuration item searches.
type SearchConfigurationItemsFilters struct {
	SearchQuery string `json:"searchQuery,omitempty"`
}

// SearchConfigurationItemsRequest is the input for POST /configuration-items/search.
type SearchConfigurationItemsRequest struct {
	Filters    *SearchConfigurationItemsFilters `json:"filters,omitempty"`
	Pagination Pagination                       `json:"pagination"`
}

// SearchConfigurationItemsResponse is the paginated result of a configuration items search.
type SearchConfigurationItemsResponse struct {
	ConfigurationItems []ConfigurationItem `json:"configurationItems"`
	Total              int                 `json:"total"`
	Offset             int                 `json:"offset"`
	Limit              int                 `json:"limit"`
}

// GroupParentRef is the parent group reference within a group.
type GroupParentRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Group is a single group entry returned in a search response.
type Group struct {
	ID     string          `json:"id"`
	Name   string          `json:"name"`
	Active bool            `json:"active"`
	Parent *GroupParentRef `json:"parent"`
}

// GroupManagerRef is the manager of a group, as shown on its detail.
type GroupManagerRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// GroupMember is one active INTERNAL member of a group, as shown on its detail.
type GroupMember struct {
	// ID is the member's "user".id.
	ID    string  `json:"id"`
	Name  string  `json:"name"`
	Email *string `json:"email"`
	// UserType is "user".user_type; always INTERNAL, as only internal users are
	// listed (the approver pools' own rule).
	UserType *string `json:"userType"`
	// Role is "lead" when the user leads the group (team_member.role) on any
	// of the membership rows that make them a member, else "member".
	Role *string `json:"role"`
}

// GroupDetail is the response for GET /groups/{id}: the "group" row and its
// active internal members (the people the approval pools can provision from),
// in name order. Total is len(Members).
type GroupDetail struct {
	ID          string           `json:"id"`
	Name        string           `json:"name"`
	Description *string          `json:"description"`
	Email       *string          `json:"email"`
	Manager     *GroupManagerRef `json:"manager"`
	Members     []GroupMember    `json:"members"`
	Total       int              `json:"total"`
}

// SearchGroupsFilters holds optional filter criteria for group searches.
type SearchGroupsFilters struct {
	SearchQuery string `json:"searchQuery,omitempty"`
	// SupportGroupsOnly limits the result to the groups an incident can be
	// created in with an explicit assignmentGroupId: active groups that are
	// the support group of at least one service. Their ids are "group" ids
	// (the ones assignmentGroupId takes), not team-registry ids, which the
	// search returns without this filter on the Postgres data source.
	SupportGroupsOnly bool `json:"supportGroupsOnly,omitempty"`
	// IncidentExtraGroupsOnly limits the result to the active groups the
	// deployment has configured as extra incident assignment groups (and none
	// when none are configured). Ids are "group" ids, as with SupportGroupsOnly.
	// The set may include a group that is also a service's support group, so it
	// can overlap SupportGroupsOnly results. It wins over SupportGroupsOnly when
	// both are set. Other data sources return an empty result.
	IncidentExtraGroupsOnly bool `json:"incidentExtraGroupsOnly,omitempty"`
}

// SearchGroupsRequest is the input for POST /groups/search.
type SearchGroupsRequest struct {
	Filters    *SearchGroupsFilters `json:"filters,omitempty"`
	Pagination Pagination           `json:"pagination"`
}

// SearchGroupsResponse is the paginated result of a groups search.
type SearchGroupsResponse struct {
	Groups []Group `json:"groups"`
	Total  int     `json:"total"`
	Offset int     `json:"offset"`
	Limit  int     `json:"limit"`
}

// Team is one row of the `team` table as listed by POST /teams/search.
type Team struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
	// HasAccounts is true when an account names the team as its CRE or SRE team
	// (account.cre_team_id / sre_team_id), which is what tells an account-based
	// team from a rota-only one of the same type.
	HasAccounts bool `json:"hasAccounts"`
}

// SearchTeamsFilters are the optional filters of POST /teams/search.
type SearchTeamsFilters struct {
	SearchQuery string `json:"searchQuery,omitempty"`
}

// SearchTeamsRequest is the input for POST /teams/search.
type SearchTeamsRequest struct {
	Filters    *SearchTeamsFilters `json:"filters,omitempty"`
	Pagination Pagination          `json:"pagination"`
}

// SearchTeamsResponse is the paginated result of a teams search.
type SearchTeamsResponse struct {
	Teams  []Team `json:"teams"`
	Total  int    `json:"total"`
	Offset int    `json:"offset"`
	Limit  int    `json:"limit"`
}

// TeamChatWebhook is one team's own Google Chat incoming-webhook URL
// (team.chat_webhook_url, migration 0240) -- the replacement for a team's
// entry in csm-notification-service's own GOOGLE_CHAT_SPACES config. Only
// teams with a configured URL are ever included (see
// GET /teams/chat-webhooks); a team with none has nowhere specific to route
// a Chat alert, same as a team missing from that config today.
type TeamChatWebhook struct {
	Name           string `json:"name"`
	ChatWebhookURL string `json:"chatWebhookUrl"`
	// Key is the team's key (team.key): csm-notification-service keys an
	// incident's SRE team SLA space by it, the key the SRE ladder resolves an
	// assignment group to. Additive; case routing still reads Name.
	Key string `json:"key,omitempty"`
}

// ListTeamChatWebhooksResponse is the response for GET /teams/chat-webhooks
// -- internal-caller-only (see TeamService.ListChatWebhooks), since a
// webhook URL is itself a bearer credential: anyone holding it can post into
// that team's Chat space.
type ListTeamChatWebhooksResponse struct {
	Teams []TeamChatWebhook `json:"teams"`
}

// TeamGroupEmail is one team's own configured notification mailbox
// (team.group_email, migration 0117), keyed by team.key (migration 0152)
// rather than name -- a caller like csm-notification-service looks this up
// by a specific team's stable handle (e.g. "americas_cre_team"), not by its
// possibly-changing display name.
type TeamGroupEmail struct {
	Key        string `json:"key"`
	GroupEmail string `json:"groupEmail"`
}

// ListTeamGroupEmailsResponse is the response for GET /teams/group-emails --
// internal-caller-only (see TeamService.ListGroupEmails), same posture as
// GET /teams/chat-webhooks even though a group email is less sensitive than
// a webhook URL: this is still routing data for an internal notification
// feature, not something meant for general consumption.
type ListTeamGroupEmailsResponse struct {
	Teams []TeamGroupEmail `json:"teams"`
}

// TeamDetail is the response for GET /teams/{id} -- the same id/name/type
// POST /teams/search already returns for a row, plus ChatWebhookURL (nil
// when unset), the one field PATCH /teams/{id} accepts today. A single
// generic team resource (mirroring GET/PATCH /users/{id}) rather than a
// dedicated /teams/{id}/chat-webhook pair, so a second settable team field
// later is a new optional field on UpdateTeamRequest, not a new route.
// Internal-caller-only -- a webhook URL is itself a bearer credential, so
// this is never exposed through POST /teams/search.
type TeamDetail struct {
	ID             string  `json:"id"`
	Name           string  `json:"name"`
	Type           string  `json:"type"`
	ChatWebhookURL *string `json:"chatWebhookUrl"`
}

// UpdateTeamRequest is the body of PATCH /teams/{id}. ChatWebhookURL is the
// only settable field today: an empty value clears the team's own webhook, a
// non-empty one must be a well-formed https://chat.googleapis.com/... URL,
// and omitting it entirely leaves the stored value untouched -- "at least
// one field must be present" the same contract PATCH /users/{id}'s own
// UpdateUserRequest has.
type UpdateTeamRequest struct {
	ChatWebhookURL *string `json:"chatWebhookUrl"`
}

// AssignTeamLeadRequest is the body of POST /teams/{id}/lead.
type AssignTeamLeadRequest struct {
	UserID string `json:"userId"`
}

// ServiceOfferingServiceRef is the parent service reference within a service offering.
type ServiceOfferingServiceRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ServiceOffering is a single service offering entry returned in a search response.
type ServiceOffering struct {
	ID      string                     `json:"id"`
	Name    string                     `json:"name"`
	Service *ServiceOfferingServiceRef `json:"service"`
}

// SearchServiceOfferingsFilters holds optional filter criteria for service offering searches.
type SearchServiceOfferingsFilters struct {
	ServiceIDs  []string `json:"serviceIds,omitempty"`
	SearchQuery string   `json:"searchQuery,omitempty"`
}

// SearchServiceOfferingsRequest is the input for POST /service-offerings/search.
type SearchServiceOfferingsRequest struct {
	Filters    *SearchServiceOfferingsFilters `json:"filters,omitempty"`
	Pagination Pagination                     `json:"pagination"`
}

// SearchServiceOfferingsResponse is the paginated result of a service offerings search.
type SearchServiceOfferingsResponse struct {
	ServiceOfferings []ServiceOffering `json:"serviceOfferings"`
	Total            int               `json:"total"`
	Offset           int               `json:"offset"`
	Limit            int               `json:"limit"`
}

// SearchITServicesFilters holds optional filter criteria for IT service searches.
//
// IDs narrows the result to the services with those ids (the way a caller that
// holds only an id, such as a filter restored from a URL, resolves it back to a
// name). It combines with SearchQuery (both must match). Omitted or empty means
// no id filter, the same as SearchDeploymentsRequest.IDs. Only applied on the
// Postgres data source; the other data source ignores it.
type SearchITServicesFilters struct {
	SearchQuery string   `json:"searchQuery,omitempty"`
	IDs         []string `json:"ids,omitempty"`
}

// SearchITServicesRequest is the input for POST /services/search.
type SearchITServicesRequest struct {
	Filters    *SearchITServicesFilters `json:"filters,omitempty"`
	Pagination Pagination               `json:"pagination"`
}

// SearchITServicesResponse is the paginated result of a services search.
type SearchITServicesResponse struct {
	Services []ITService `json:"services"`
	Total    int         `json:"total"`
	Offset   int         `json:"offset"`
	Limit    int         `json:"limit"`
}

// CreateCallRequestRequest is the input for POST /call-requests.
// State is optional. A nil state means the field was omitted, so the request
// starts pending_on_wso2 (the customer raised it). A supplied value, including
// an empty string, is validated: only pending_on_customer is accepted, which
// is what the CSM portal sends when an agent raises the request.
type CreateCallRequestRequest struct {
	CaseID          string                `json:"caseId"`
	Reason          string                `json:"reason"`
	UTCTimes        []string              `json:"utcTimes"`
	DurationMinutes int                   `json:"durationInMinutes"`
	State           *CallRequestStateType `json:"state,omitempty"`
}

// CreateCallRequestResponse is the output for POST /call-requests.
type CreateCallRequestResponse struct {
	Message     string `json:"message"`
	CallRequest struct {
		ID        string           `json:"id"`
		CreatedOn string           `json:"createdOn"`
		CreatedBy string           `json:"createdBy"`
		State     CallRequestState `json:"state"`
	} `json:"callRequest"`
}

// SearchCallRequestsFilters holds optional filter criteria for call request searches.
type SearchCallRequestsFilters struct {
	States []CallRequestStateType `json:"states,omitempty"`
}

// SearchCallRequestsRequest is the input for POST /call-requests/search.
type SearchCallRequestsRequest struct {
	CaseID     string                     `json:"caseId"`
	Filters    *SearchCallRequestsFilters `json:"filters,omitempty"`
	Pagination Pagination                 `json:"pagination"`
}

// CallRequestView is a single call request returned in a search response.
type CallRequestView struct {
	ID                 string             `json:"id"`
	Number             string             `json:"number"`
	Case               CallRequestCaseRef `json:"case"`
	Reason             *string            `json:"reason"`
	PreferredTimes     []string           `json:"preferredTimes"`
	DurationMin        int                `json:"durationMin"`
	ScheduleTime       *string            `json:"scheduleTime"`
	MeetingLink        *string            `json:"meetingLink"`
	CreatedOn          string             `json:"createdOn"`
	UpdatedOn          string             `json:"updatedOn"`
	State              CallRequestState   `json:"state"`
	CancellationReason *string            `json:"cancellationReason,omitempty"`
	// Agent-side fields, populated once an engineer schedules or concludes the call.
	Assignee          *string `json:"assignee,omitempty"`
	Notes             *string `json:"notes,omitempty"`
	Plan              *string `json:"plan,omitempty"`
	Attendees         *string `json:"attendees,omitempty"`
	ActionItems       *string `json:"actionItems,omitempty"`
	ActualDurationMin *int    `json:"actualDurationMin,omitempty"`
}

// SearchCallRequestsResponse is the paginated result of a call request search.
type SearchCallRequestsResponse struct {
	CallRequests []CallRequestView `json:"callRequests"`
	Total        int               `json:"total"`
	Offset       int               `json:"offset"`
	Limit        int               `json:"limit"`
}

// CallRequestSortField enumerates the columns available for sorting a
// cross-case call request search.
type CallRequestSortField string

const (
	CallRequestSortFieldCreatedOn    CallRequestSortField = "createdOn"
	CallRequestSortFieldUpdatedOn    CallRequestSortField = "updatedOn"
	CallRequestSortFieldScheduleTime CallRequestSortField = "scheduleTime"
)

// CallRequestSortOrder controls the sort direction for call request search.
type CallRequestSortOrder string

const (
	CallRequestSortOrderAsc  CallRequestSortOrder = "asc"
	CallRequestSortOrderDesc CallRequestSortOrder = "desc"
)

// CallRequestSort specifies the sort field and direction for call request search results.
type CallRequestSort struct {
	Field CallRequestSortField `json:"field"`
	Order CallRequestSortOrder `json:"order"`
}

// SearchAllCallRequestsFilters holds optional filter criteria for the
// standalone (not case-scoped) call request search.
type SearchAllCallRequestsFilters struct {
	// AssignedUserIDs filters to call requests on cases assigned to one of
	// these users (optional). On the Postgres data source a call request whose
	// own assignee is one of them also matches, so a call handed to someone
	// other than the case owner still reaches them.
	AssignedUserIDs []string               `json:"assignedUserIds"`
	States          []CallRequestStateType `json:"states"`
	// CaseStates filters to call requests whose parent case is in one of these
	// states (optional). Uses the same case-state enum as the case search's
	// States filter.
	CaseStates []CaseState `json:"caseStates"`
	// ExcludeCaseStates filters to call requests whose parent case is NOT in
	// any of these states (optional). Inverse of CaseStates, and the two are
	// independent: a request may carry either, both, or neither.
	ExcludeCaseStates []CaseState `json:"excludeCaseStates"`
	// AssignmentTeamIDs filters to call requests whose parent case belongs to
	// one of these teams (optional). Same UUID convention as AssignedUserIDs.
	// On the Postgres data source the team is the case's account CRE team
	// (account.cre_team_id), the same one the case search's creTeam filter
	// takes; on ServiceNow it is the case's assignment team.
	AssignmentTeamIDs []string `json:"assignmentTeamIds"`
}

// SearchAllCallRequestsRequest is the input for POST /call-requests/search-all.
type SearchAllCallRequestsRequest struct {
	Filters    SearchAllCallRequestsFilters `json:"filters"`
	SortBy     CallRequestSort              `json:"sortBy"`
	Pagination Pagination                   `json:"pagination"`
}

// UpdateCallRequestRequest is the input for PATCH /call-requests/{id}.
// ID is injected from the URL path parameter and excluded from JSON decoding.
// CaseID is optional; when provided the SN service verifies the call request
// belongs to that case before applying the update (IDOR guard).
type UpdateCallRequestRequest struct {
	ID                 string               `json:"-"`
	CaseID             string               `json:"caseId,omitempty"`
	State              CallRequestStateType `json:"state"`
	CancellationReason *string              `json:"cancellationReason,omitempty"`
	UTCTimes           []string             `json:"utcTimes,omitempty"`
	DurationMinutes    *int                 `json:"durationInMinutes,omitempty"`
	// Agent-side fields, set when an engineer schedules or concludes the call.
	// The target state selects which of these apply.
	MeetingDate       *string `json:"meetingDate,omitempty"`
	Assignee          *string `json:"assignee,omitempty"`
	Notes             *string `json:"notes,omitempty"`
	Plan              *string `json:"plan,omitempty"`
	Attendees         *string `json:"attendees,omitempty"`
	ActionItems       *string `json:"actionItems,omitempty"`
	ActualDurationMin *int    `json:"actualDurationMin,omitempty"`
}

// UpdateCallRequestResponse is the output for PATCH /call-requests/{id}.
type UpdateCallRequestResponse struct {
	Message     string `json:"message"`
	CallRequest struct {
		ID        string `json:"id"`
		UpdatedOn string `json:"updatedOn"`
		UpdatedBy string `json:"updatedBy"`
	} `json:"callRequest"`
}

// SearchTaskSlasFilters holds optional filter criteria for POST /task-slas/search.
type SearchTaskSlasFilters struct {
	TaskIDs []string `json:"taskIds,omitempty"`
}

// SearchTaskSlasRequest is the request body for POST /task-slas/search.
type SearchTaskSlasRequest struct {
	Filters    *SearchTaskSlasFilters `json:"filters,omitempty"`
	Pagination Pagination             `json:"pagination"`
}

// TaskSlaDefinition is the SLA definition referenced by a task SLA record.
type TaskSlaDefinition struct {
	ID     *string `json:"id"`
	Name   *string `json:"name"`
	Type   *string `json:"type"`
	Target *string `json:"target"`
	// Schedule is the clock's schedule label exactly as the SLA engine reads
	// it (for example "WSO2 Business days" or "24 x 7"), so a client can tell
	// a business-day clock from a round-the-clock one. Null when the clock
	// has no schedule.
	Schedule *string `json:"schedule"`
}

// TaskSlaTaskRef is a reference to the task associated with a task SLA record.
type TaskSlaTaskRef struct {
	ID   *string `json:"id"`
	Name *string `json:"name"`
	Type *string `json:"type"`
}

// TaskSlaView is a single task SLA record in search results.
type TaskSlaView struct {
	ID                        string             `json:"id"`
	SlaDefinition             *TaskSlaDefinition `json:"slaDefinition"`
	Stage                     *string            `json:"stage"`
	Task                      *TaskSlaTaskRef    `json:"task"`
	BusinessTimeLeft          *string            `json:"businessTimeLeft"`
	BusinessElapsedTime       *string            `json:"businessElapsedTime"`
	BusinessElapsedPercentage *float64           `json:"businessElapsedPercentage"`
	StartTime                 *string            `json:"startTime"`
	EndTime                   *string            `json:"endTime"`
	// ScheduleState is computed at request time for an in-progress clock on
	// the business-days schedule only; null for every other schedule or stage.
	ScheduleState *TaskSlaScheduleState `json:"scheduleState"`
}

// TaskSlaScheduleState tells a client whether a business-day clock is
// counting right now and when that next changes, so no client has to
// hardcode the schedule's timezone or weekend rule.
type TaskSlaScheduleState struct {
	// Timezone is the IANA zone the schedule is defined in.
	Timezone string `json:"timezone"`
	// Counting is true when the current moment is on a business day.
	Counting bool `json:"counting"`
	// NextChangeOn is the next instant Counting flips (RFC 3339, UTC).
	NextChangeOn string `json:"nextChangeOn"`
}

// SearchTaskSlasResponse is the response for POST /task-slas/search.
type SearchTaskSlasResponse struct {
	TaskSlas []TaskSlaView `json:"slas"`
	Total    int           `json:"total"`
	Limit    int           `json:"limit"`
	Offset   int           `json:"offset"`
}

// TaskSlaDefinitionDetail is the extended SLA definition returned by GET /task-slas/{id}.
type TaskSlaDefinitionDetail struct {
	ID                 *string `json:"id"`
	Name               *string `json:"name"`
	Type               *string `json:"type"`
	Target             *string `json:"target"`
	Flow               *string `json:"flow"`
	Workflow           *string `json:"workflow"`
	IsEnableLogging    *bool   `json:"isEnableLogging"`
	DurationType       *string `json:"durationType"`
	Duration           *string `json:"duration"`
	ScheduleSource     *string `json:"scheduleSource"`
	Schedule           *string `json:"schedule"`
	TimezoneSource     *string `json:"timezoneSource"`
	Timezone           *string `json:"timezone"`
	StartCondition     *string `json:"startCondition"`
	IsRetroactiveStart *bool   `json:"isRetroactiveStart"`
	IsRetroactivePause *bool   `json:"isRetroactivePause"`
	WhenToCancel       *string `json:"whenToCancel"`
	CancelCondition    *string `json:"cancelCondition"`
	PauseCondition     *string `json:"pauseCondition"`
	WhenToResume       *string `json:"whenToResume"`
	StopCondition      *string `json:"stopCondition"`
	ResetCondition     *string `json:"resetCondition"`
	ResetAction        *string `json:"resetAction"`
}

// TaskSlaScheduleRef is the schedule reference returned by GET /task-slas/{id}.
type TaskSlaScheduleRef struct {
	ID       *string `json:"id"`
	Name     *string `json:"name"`
	Timezone *string `json:"timezone"`
}

// TaskSlaDetail is the full task SLA record returned by GET /task-slas/{id}.
type TaskSlaDetail struct {
	ID                        string                   `json:"id"`
	Task                      *TaskSlaTaskRef          `json:"task"`
	SlaDefinition             *TaskSlaDefinitionDetail `json:"slaDefinition"`
	Stage                     *string                  `json:"stage"`
	BusinessTimeLeft          *string                  `json:"businessTimeLeft"`
	BusinessElapsedTime       *string                  `json:"businessElapsedTime"`
	BusinessElapsedPercentage *float64                 `json:"businessElapsedPercentage"`
	StartTime                 *string                  `json:"startTime"`
	EndTime                   *string                  `json:"endTime"`
	Active                    *bool                    `json:"active"`
	Schedule                  *TaskSlaScheduleRef      `json:"schedule"`
}

// TaskSummary is a single task record in a case's task list, returned by
// POST /cases/{id}/tasks/search.
//
// State is deliberately a plain *string, not a closed Go enum/const-validated
// type: ServiceNow's task state choice-list carries raw values beyond the
// well-known ones (e.g. an undocumented raw "0" has been observed live, which
// the Ballerina layer maps to "OTHER"). A closed enum would fail deserialization
// or drop data the moment SN returns a value we haven't enumerated. Known
// values as currently mapped by the upstream integration: "OPEN", "CLOSED",
// "OTHER" (fallback for any unmapped raw value), or nil if state is unset.
type TaskSummary struct {
	ID         string     `json:"id"`
	Subject    string     `json:"subject"`
	State      *string    `json:"state"`
	DueDate    *string    `json:"dueDate"`
	AssignedTo *EntityRef `json:"assignedTo"`
	UpdatedOn  string     `json:"updatedOn"`
}

// SearchCaseTasksRequest is the request body for POST /cases/{id}/tasks/search.
type SearchCaseTasksRequest struct {
	Pagination Pagination `json:"pagination"`
}

// SearchCaseTasksResponse is the response for POST /cases/{id}/tasks/search.
type SearchCaseTasksResponse struct {
	Tasks  []TaskSummary `json:"tasks"`
	Total  int           `json:"total"`
	Offset int           `json:"offset"`
	Limit  int           `json:"limit"`
}

// TaskDetail is the full task record returned by GET /tasks/{id}.
//
// RequestType/RequestTypeLabel and Environment/EnvironmentLabel follow the same
// plain-*string rule as TaskSummary.State above: these are ServiceNow choice-list
// fields (raw key + resolved label) and must not be modeled as closed enums for
// the same reason — an unmapped raw value must degrade to nil, not break the
// response. Known RequestType values are SN-configuration-dependent (e.g. "1"
// observed live for "Log Extraction"); Environment is currently unobserved live
// (nil) but follows the identical key/label shape.
type TaskDetail struct {
	ID                string         `json:"id"`
	Subject           string         `json:"subject"`
	State             *string        `json:"state"`
	DueDate           *string        `json:"dueDate"`
	VisibleToCustomer bool           `json:"visibleToCustomer"`
	AssignedTo        *EntityRef     `json:"assignedTo"`
	RequestType       *string        `json:"requestType"`
	RequestTypeLabel  *string        `json:"requestTypeLabel"`
	Environment       *string        `json:"environment"`
	EnvironmentLabel  *string        `json:"environmentLabel"`
	Product           *EntityRef     `json:"product"`
	ParentCase        *CaseNumberRef `json:"parentCase"`
	CreatedOn         string         `json:"createdOn"`
	UpdatedOn         string         `json:"updatedOn"`
}

// CreateCaseTaskRequest is the request body for POST /cases/{id}/tasks.
//
// Not yet available in the backing service: ServiceNow/Ballerina task support is
// read-only today (SearchCaseTasks/GetTask only). No Choreo endpoint exists yet
// to create a sn_customerservice_task record. This request/the CreateCaseTask
// service method are implemented so the entity-service side is ready the moment
// Ballerina adds the corresponding endpoint; until then, calling it returns a
// downstream error.
type CreateCaseTaskRequest struct {
	CaseID            string     `json:"-"`
	Subject           string     `json:"subject"`
	DueDate           *time.Time `json:"dueDate"`
	AssignedToEmail   *string    `json:"assignedToEmail"`
	VisibleToCustomer *bool      `json:"visibleToCustomer"`
}

// UpdateTaskRequest is the request body for PATCH /tasks/{id}. Exactly one of
// State, AssignedToEmail, or DueDate must be provided per request, following the
// same convention as UpdateCaseRequest.
//
// Not yet available in the backing service: same gap as CreateCaseTaskRequest
// above — no Choreo write endpoint exists yet for sn_customerservice_task.
type UpdateTaskRequest struct {
	ID              string     `json:"-"`
	State           *string    `json:"state"`
	AssignedToEmail *string    `json:"assignedToEmail"`
	DueDate         *time.Time `json:"dueDate"`
}

// TaskState represents the state of a task.
type TaskState string

const (
	TaskStateOpen   TaskState = "OPEN"
	TaskStateClosed TaskState = "CLOSED"
	TaskStateOther  TaskState = "OTHER"
)

// TaskSortField enumerates the columns available for sorting task search results.
type TaskSortField string

const (
	TaskSortFieldCreatedOn TaskSortField = "createdOn"
	TaskSortFieldUpdatedOn TaskSortField = "updatedOn"
)

// TaskSortOrder controls the sort direction for task search.
type TaskSortOrder string

const (
	TaskSortOrderAsc  TaskSortOrder = "asc"
	TaskSortOrderDesc TaskSortOrder = "desc"
)

// TaskSort specifies the sort field and direction for task search results.
type TaskSort struct {
	Field TaskSortField `json:"field"`
	Order TaskSortOrder `json:"order"`
}

// SearchTasksFilters holds all optional filter criteria for a task search.
type SearchTasksFilters struct {
	States          []TaskState `json:"states"`
	Types           []string    `json:"types"`
	AssignedUserIDs []string    `json:"assignedUserIds"`
	DueDateStart    *time.Time  `json:"dueDateStart"`
	DueDateEnd      *time.Time  `json:"dueDateEnd"`
}

// SearchTasksRequest is the input for POST /tasks/search.
type SearchTasksRequest struct {
	Filters    SearchTasksFilters `json:"filters"`
	SortBy     TaskSort           `json:"sortBy"`
	Pagination Pagination         `json:"pagination"`
}

// SearchTasksResponse is the paginated result of a task search.
type SearchTasksResponse struct {
	Tasks  []TaskSummary `json:"tasks"`
	Total  int           `json:"total"`
	Offset int           `json:"offset"`
	Limit  int           `json:"limit"`
}

// IncidentPriority represents the priority level of an incident.
type IncidentPriority string

const (
	IncidentPriorityCritical IncidentPriority = "CRITICAL"
	IncidentPriorityHigh     IncidentPriority = "HIGH"
	IncidentPriorityModerate IncidentPriority = "MODERATE"
	IncidentPriorityLow      IncidentPriority = "LOW"
	IncidentPriorityPlanning IncidentPriority = "PLANNING"
)

// IncidentSortField enumerates the columns available for sorting incident search results.
type IncidentSortField string

const (
	IncidentSortFieldCreatedOn IncidentSortField = "createdOn"
	IncidentSortFieldUpdatedOn IncidentSortField = "updatedOn"
	IncidentSortFieldOpenedOn  IncidentSortField = "openedOn"
)

// IncidentSortOrder controls the sort direction for incident search.
type IncidentSortOrder string

const (
	IncidentSortOrderAsc  IncidentSortOrder = "asc"
	IncidentSortOrderDesc IncidentSortOrder = "desc"
)

// IncidentSort specifies the sort field and direction for incident search results.
type IncidentSort struct {
	Field IncidentSortField `json:"field"`
	Order IncidentSortOrder `json:"order"`
}

// IncidentFieldFilter is a single predicate in an incident search's generic
// filter expression array: "field op values", mirroring CaseFieldFilter's
// contract. See service.ParseIncidentFieldFilters for the field/op enum and
// translation into the internal representation posted to ServiceNow.
type IncidentFieldFilter struct {
	Field  string   `json:"field"`
	Op     string   `json:"op"`
	Values []string `json:"values,omitempty"`
}

// SearchIncidentsFilters holds all optional filter criteria for an incident search.
type SearchIncidentsFilters struct {
	SearchQuery string             `json:"searchQuery"`
	Priorities  []IncidentPriority `json:"priorities"`
	ParentIDs   []string           `json:"parentIds"`
	// ParentIncidentIDs filters to the child incidents of these incidents:
	// incident.parent_incident_id (ServiceNow's parent_incident), not the
	// generic work_item.parent_id ParentIDs matches. UUIDs. PostgreSQL only;
	// the ServiceNow data source rejects it.
	ParentIncidentIDs []string `json:"parentIncidentIds,omitempty"`
	// Number filters to the incident whose human-readable number (e.g.
	// "INC0010001") exactly matches (optional). Exact match against
	// ServiceNow's `number` column, routed as a first-class filter rather
	// than through the free-text SearchQuery scan.
	Number *string `json:"number,omitempty"`
	// CorrelationID filters to the incident whose ServiceNow `correlation_id`
	// exactly matches (optional). Lets an external system (e.g. a monitoring
	// integration) look up an incident it previously created by the same
	// caller-supplied key it passed to CreateIncidentRequest.CorrelationID,
	// without depending on free-text SearchQuery matching visible fields like
	// Subject or WorkNotes.
	CorrelationID *string `json:"correlationId,omitempty"`
	// SmartOnly keeps the smart incidents (one per root-cause group of a window of SRE alerts), told apart by their
	// [smart:...] correlation id. PostgreSQL only; the ServiceNow data source rejects it.
	SmartOnly bool `json:"smartOnly,omitempty"`
	// Filters is the generic field/op/values filter array. Supported fields:
	//   - "state" (op in): domain IncidentState enum values (NEW,
	//     IN_PROGRESS, ON_HOLD, RESOLVED, CLOSED, CANCELLED), translated to
	//     ServiceNow's raw incident_state numeric keys.
	//   - "assignmentGroupId" (op in): sys_user_group UUIDs.
	//   - "businessServiceId" (op in): business_service sys_id UUIDs.
	//   - "category" (op in): incident category labels (e.g. "SOFTWARE"),
	//     case-insensitive. PostgreSQL only.
	//   - "updatedOn" (op gte/lte): same syntax as "createdOn", on the
	//     incident's last update. PostgreSQL only.
	//   - "createdOn" (op gte/lte): RFC3339 timestamp, YYYY-MM-DD date, or a
	//     relative-date placeholder (e.g. "__daysAgo:90__"), same syntax as
	//     case search's own "createdOn" filter.
	//   - "slaViolated" (op eq): a single boolean value; restricts to
	//     incidents with (or without) at least one breached SLA record.
	//   - "madeSla" (op eq): a single boolean value; restricts to incidents
	//     matching ServiceNow's raw `made_sla` field. Deliberately kept
	//     separate from "slaViolated" above: "slaViolated" is derived from
	//     task_sla.has_breached and is the reliable signal; "madeSla" is
	//     ServiceNow's own less-reliable raw field, kept only for exact
	//     parity with SN's native incident dashboards. Prefer "slaViolated"
	//     unless dashboard parity is the explicit goal.
	//   - "productName" (op in): one or more product names, matched as a
	//     union against the name of the incident's service (its backing
	//     business_service), trimmed and case-insensitive. An incident with no
	//     service never matches.
	//   - "incidentStateKeys" (op in): one or more raw ServiceNow
	//     `incident_state` numeric keys, passed through unmapped (unlike
	//     "state" above, which translates the domain IncidentState enum to
	//     SN's raw `state` numeric key). Deliberately separate from "state":
	//     `incident_state` is a distinct field that exists independently on
	//     the same incident row. Kept only for exact parity with SN's native
	//     incident dashboards; prefer "state" for general-purpose state
	//     filtering. On the Postgres data source there is no such separate
	//     column, so the keys (1 New, 2 In Progress, 3 On Hold, 6 Resolved,
	//     7 Closed, 8 Canceled) are applied to `state`, ANDed with any "state"
	//     filter; a key with no state is a 400.
	//   - "slaBreached" (op eq): a single boolean value; identical in meaning
	//     to "slaViolated" (restricts to incidents with, or without, a
	//     currently-breached SLA record) under the name every work-item type
	//     shares. Supplying both with different values is a 400.
	//   - "taskSLABusinessElapsedPercent" (op gte/lte): a non-negative
	//     integer; restricts to incidents having an SLA record whose
	//     business-elapsed percentage is within the bound(s) (both bounds
	//     apply to the same SLA record). Uncapped above.
	// See service.ParseIncidentFieldFilters.
	Filters []IncidentFieldFilter `json:"filters,omitempty"`
	// ParsedTaskSLA is populated by the service layer from the
	// "taskSLABusinessElapsedPercent" filter before the request reaches the
	// Postgres repository; it carries no wire representation of its own.
	ParsedTaskSLA *TaskSLAFilter `json:"-"`

	// AssignmentGroupIDs / Categories / UpdatedStart / UpdatedEnd are the parsed
	// "assignmentGroupId", "category" and "updatedOn" filters, set by the
	// Postgres incident service from Filters before the repository runs. Never
	// read from the wire.
	AssignmentGroupIDs []string   `json:"-"`
	Categories         []string   `json:"-"`
	UpdatedStart       *time.Time `json:"-"`
	UpdatedEnd         *time.Time `json:"-"`
	// ProductNames are the values of the "productName" filter, trimmed and
	// lower-cased, set by the Postgres incident service from Filters. An incident
	// has no product of its own: it matches when its service's name is one of them.
	ProductNames []string `json:"-"`

	// AnyOf expresses cross-field OR, as on case search: each branch's Filters
	// are ANDed, the branches are OR'd, and the result is ANDed with everything
	// else. Branch fields (op in only): state, priority, category,
	// businessServiceId, assignmentGroupId, assignedUserId. PostgreSQL only.
	AnyOf []IncidentFilterBranch `json:"anyOf,omitempty"`
	// OrGroups is AnyOf parsed by the PostgreSQL incident service. Never read
	// from the wire.
	OrGroups []IncidentFilterGroup `json:"-"`
}

// SearchIncidentsRequest is the input for POST /incidents/search.
type SearchIncidentsRequest struct {
	Filters    SearchIncidentsFilters `json:"filters"`
	SortBy     IncidentSort           `json:"sortBy"`
	Pagination Pagination             `json:"pagination"`
	// SkipTotal asks the search not to count every matching record. The response's
	// total is then TotalNotComputed (-1) and only the requested page is read.
	// For callers that never show a total, such as global search.
	SkipTotal bool `json:"skipTotal,omitempty"`
}

// AggregateIncidentsRequest is the input for the dedicated incident aggregate
// aggregation endpoint: a single server-side aggregation over the requested
// field, capped to the top MaxGroups buckets with the remainder folded into
// AggregateResponse.OthersCount.
type AggregateIncidentsRequest struct {
	Filters SearchIncidentsFilters `json:"filters"`
	// GroupBy selects the field to aggregate by (e.g. "state",
	// "assignmentGroup", "businessService"). Required.
	GroupBy string `json:"groupBy"`
	// MaxGroups caps the number of returned buckets to the top MaxGroups by
	// count; the rest are folded into AggregateResponse.OthersCount (optional;
	// the backing service applies a default when omitted).
	MaxGroups int `json:"maxGroups,omitempty"`
}

// SearchIncidentView is the unified incident representation returned in search results.
type SearchIncidentView struct {
	ID              *string    `json:"id"`
	Number          *string    `json:"number"`
	OpenedOn        *string    `json:"openedOn"`
	Subject         *string    `json:"subject"`
	Caller          *EntityRef `json:"caller"`
	Priority        *string    `json:"priority"`
	State           *string    `json:"state"`
	Category        *string    `json:"category"`
	Parent          *EntityRef `json:"parent"`
	ParentIncident  *EntityRef `json:"parentIncident"`
	AssignmentGroup *EntityRef `json:"assignmentGroup"`
	AssignedTo      *EntityRef `json:"assignedTo"`
	// Service is the incident's service (incident.service_id), null when it has none.
	Service   *EntityRef `json:"service"`
	CreatedOn string     `json:"createdOn"`
	CreatedBy string     `json:"createdBy"`
	UpdatedOn string     `json:"updatedOn"`
	UpdatedBy string     `json:"updatedBy"`
	// Smart is true for a smart incident.
	Smart bool `json:"smart"`
}

// SearchIncidentsResponse is the paginated result of an incident search.
type SearchIncidentsResponse struct {
	Incidents []SearchIncidentView `json:"incidents"`
	Total     int                  `json:"total"`
	Offset    int                  `json:"offset"`
	Limit     int                  `json:"limit"`
}

// IncidentState represents the workflow state of an incident.
type IncidentState string

const (
	IncidentStateNew        IncidentState = "NEW"
	IncidentStateInProgress IncidentState = "IN_PROGRESS"
	IncidentStateOnHold     IncidentState = "ON_HOLD"
	IncidentStateResolved   IncidentState = "RESOLVED"
	IncidentStateClosed     IncidentState = "CLOSED"
	IncidentStateCancelled  IncidentState = "CANCELLED"
)

// Ends reports whether an incident in this state is over (resolved, closed or
// cancelled): no outage may stay open under it.
func (s IncidentState) Ends() bool {
	return s == IncidentStateResolved || s == IncidentStateClosed || s == IncidentStateCancelled
}

// ProblemState represents the workflow state of a problem.
type ProblemState string

const (
	ProblemStateNew               ProblemState = "NEW"
	ProblemStateAssess            ProblemState = "ASSESS"
	ProblemStateRootCauseAnalysis ProblemState = "ROOT_CAUSE_ANALYSIS"
	ProblemStateFixInProgress     ProblemState = "FIX_IN_PROGRESS"
	ProblemStateResolved          ProblemState = "RESOLVED"
	ProblemStateClosed            ProblemState = "CLOSED"
)

// IncidentCategory represents the category of an incident.
type IncidentCategory string

const (
	IncidentCategoryInquiry             IncidentCategory = "INQUIRY"
	IncidentCategoryServiceInterruption IncidentCategory = "SERVICE_INTERRUPTION"
	IncidentCategorySecurity            IncidentCategory = "SECURITY"
)

// IncidentSubcategory represents the subcategory of an incident.
type IncidentSubcategory string

const (
	IncidentSubcategoryDHCP                  IncidentSubcategory = "DHCP"
	IncidentSubcategoryOracle                IncidentSubcategory = "ORACLE"
	IncidentSubcategoryCPU                   IncidentSubcategory = "CPU"
	IncidentSubcategoryKeyboard              IncidentSubcategory = "KEYBOARD"
	IncidentSubcategoryDOSDDOS               IncidentSubcategory = "DOS_DDOS"
	IncidentSubcategoryPrivilegeEscalations  IncidentSubcategory = "PRIVILEGE_ESCALATIONS"
	IncidentSubcategoryThreatIntelligence    IncidentSubcategory = "THREAT_INTELLIGENCE"
	IncidentSubcategoryScansAndProbes        IncidentSubcategory = "SCANS_AND_PROBES"
	IncidentSubcategoryApplicationSecurity   IncidentSubcategory = "APPLICATION_SECURITY"
	IncidentSubcategoryConfigChangeRequest   IncidentSubcategory = "CONFIG_CHANGE_REQUEST"
	IncidentSubcategoryIPAddress             IncidentSubcategory = "IP_ADDRESS"
	IncidentSubcategoryFullOutage            IncidentSubcategory = "FULL_OUTAGE"
	IncidentSubcategorySQLServer             IncidentSubcategory = "SQL_SERVER"
	IncidentSubcategorySlowness              IncidentSubcategory = "SLOWNESS"
	IncidentSubcategoryMemory                IncidentSubcategory = "MEMORY"
	IncidentSubcategoryMouse                 IncidentSubcategory = "MOUSE"
	IncidentSubcategoryPrivacy               IncidentSubcategory = "PRIVACY"
	IncidentSubcategoryDataBreach            IncidentSubcategory = "DATA_BREACH"
	IncidentSubcategorySystemCompromises     IncidentSubcategory = "SYSTEM_COMPROMISES"
	IncidentSubcategoryDNS                   IncidentSubcategory = "DNS"
	IncidentSubcategoryOS                    IncidentSubcategory = "OS"
	IncidentSubcategoryDisk                  IncidentSubcategory = "DISK"
	IncidentSubcategoryVPN                   IncidentSubcategory = "VPN"
	IncidentSubcategoryMalware               IncidentSubcategory = "MALWARE"
	IncidentSubcategoryVulnerability         IncidentSubcategory = "VULNERABILITY"
	IncidentSubcategoryUnauthorizedAccess    IncidentSubcategory = "UNAUTHORIZED_ACCESS"
	IncidentSubcategoryIdentityProtection    IncidentSubcategory = "IDENTITY_PROTECTION"
	IncidentSubcategoryPhishing              IncidentSubcategory = "PHISHING"
	IncidentSubcategoryImproperConfiguration IncidentSubcategory = "IMPROPER_CONFIGURATION"
	IncidentSubcategoryInformationRequest    IncidentSubcategory = "INFORMATION_REQUEST"
	IncidentSubcategoryDB2                   IncidentSubcategory = "DB2"
	IncidentSubcategoryPartialOutage         IncidentSubcategory = "PARTIAL_OUTAGE"
	IncidentSubcategoryEmail                 IncidentSubcategory = "EMAIL"
	IncidentSubcategoryMonitor               IncidentSubcategory = "MONITOR"
	IncidentSubcategoryWireless              IncidentSubcategory = "WIRELESS"
)

// IncidentContactType represents the contact type of an incident.
type IncidentContactType string

const (
	IncidentContactTypeSelfService   IncidentContactType = "SELF_SERVICE"
	IncidentContactTypeEmail         IncidentContactType = "EMAIL"
	IncidentContactTypeWalkIn        IncidentContactType = "WALK_IN"
	IncidentContactTypeAzure         IncidentContactType = "AZURE"
	IncidentContactTypeEmailInternal IncidentContactType = "EMAIL_INTERNAL"
	IncidentContactTypeSite247       IncidentContactType = "SITE_247"
	IncidentContactTypeDirect        IncidentContactType = "DIRECT"
	IncidentContactTypePhone         IncidentContactType = "PHONE"
	IncidentContactTypeSentinel      IncidentContactType = "SENTINEL"
	IncidentContactTypeVirtualAgent  IncidentContactType = "VIRTUAL_AGENT"
	IncidentContactTypeChat          IncidentContactType = "CHAT"
	IncidentContactTypeEmailExternal IncidentContactType = "EMAIL_EXTERNAL"
)

// IncidentImpact represents the impact level of an incident.
type IncidentImpact string

const (
	IncidentImpactHigh   IncidentImpact = "HIGH"
	IncidentImpactMedium IncidentImpact = "MEDIUM"
	IncidentImpactLow    IncidentImpact = "LOW"
)

// IncidentUrgency represents the urgency level of an incident.
type IncidentUrgency string

const (
	IncidentUrgencyHigh   IncidentUrgency = "HIGH"
	IncidentUrgencyMedium IncidentUrgency = "MEDIUM"
	IncidentUrgencyLow    IncidentUrgency = "LOW"
)

// IncidentResolutionCode represents the resolution code recorded when closing an incident.
// A friendly domain key, mapped to the data source's own close-code value via
// snIncidentResolutionCodeKeyMap before being sent downstream -- same convention as
// IncidentCategory/IncidentImpact/etc.
type IncidentResolutionCode string

const (
	IncidentResolutionCodeSolvedWorkaround         IncidentResolutionCode = "SOLVED_WORKAROUND"
	IncidentResolutionCodeSolvedPermanently        IncidentResolutionCode = "SOLVED_PERMANENTLY"
	IncidentResolutionCodeNotSolvedNotReproducible IncidentResolutionCode = "NOT_SOLVED_NOT_REPRODUCIBLE"
	IncidentResolutionCodeFalseAlarm               IncidentResolutionCode = "FALSE_ALARM"
	IncidentResolutionCodeDuplicate                IncidentResolutionCode = "DUPLICATE"
	IncidentResolutionCodeNotActionable            IncidentResolutionCode = "NOT_ACTIONABLE"
)

// CreateIncidentRequest is the input for POST /incidents.
type CreateIncidentRequest struct {
	CallerID            string               `json:"callerId"`
	Category            IncidentCategory     `json:"category"`
	Subcategory         *IncidentSubcategory `json:"subcategory,omitempty"`
	ServiceID           string               `json:"serviceId"`
	ServiceOfferingID   *string              `json:"serviceOfferingId,omitempty"`
	ConfigurationItemID *string              `json:"configurationItemId,omitempty"`
	ContactType         *IncidentContactType `json:"contactType,omitempty"`
	Impact              IncidentImpact       `json:"impact"`
	Urgency             IncidentUrgency      `json:"urgency"`
	// AssignmentGroupID is optional. The incident service decides the group
	// once, before either create path runs (resolveAssignmentGroup), the same
	// way for every caller:
	//   - sent: used if it is an active group that is the support group of at
	//     least one service, else 400 (blank counts as not sent);
	//   - not sent: the service's support group;
	//   - the service has none: the support group of the default service
	//     (INCIDENT_DEFAULT_SERVICE_ID), logged as a warning;
	//   - no default group either: unassigned, logged as an error.
	// A creation work note records which of these chose the group.
	AssignmentGroupID  *string  `json:"assignmentGroupId,omitempty"`
	AssignedEngineerID *string  `json:"assignedEngineerId,omitempty"`
	Subject            string   `json:"subject"`
	WatchList          []string `json:"watchList,omitempty"`
	AdditionalComments *string  `json:"additionalComments,omitempty"`
	WorkNotes          *string  `json:"workNotes,omitempty"`
	ParentID           *string  `json:"parentId,omitempty"`
	ParentIncidentID   *string  `json:"parentIncidentId,omitempty"`
	ChangeRequestID    *string  `json:"changeRequestId,omitempty"`
	ProblemID          *string  `json:"problemId,omitempty"`
	CausedByID         *string  `json:"causedById,omitempty"`
	// CorrelationID is an optional caller-supplied external-system key, stored
	// on ServiceNow's stock `correlation_id` field. Lets a monitoring
	// integration find an incident it already created (SearchIncidentsFilters.
	// CorrelationID) without depending on free-text search over Subject or
	// WorkNotes, and without exposing an internal dedup tag in either of
	// those human-visible fields.
	CorrelationID *string `json:"correlationId,omitempty"`
	// Environment is an optional caller-supplied label (e.g. "Staging",
	// "Production") identifying the environment the source alert fired
	// against. Maps to ServiceNow's own custom incident.u_enviroment field
	// (max length 40; name kept as ServiceNow spells it, misspelling
	// included). Also persisted on this service's own Postgres incident row.
	Environment *string `json:"environment,omitempty"`
	// SuppressPaging marks incident.created so csm-notification-service places no call and starts no call ladder for
	// it. Set only in process, by the smart incident flow while ALERT_SMART_INCIDENT_BY_CALL is off: a smart incident
	// groups alerts whose own incidents already paged. Never read from a request body.
	SuppressPaging bool `json:"-"`
}

// IncidentCreateDefaults is the output for GET /incidents/create-defaults:
// what POST /incidents falls back to when the incident's service has no
// support group. DefaultServiceID is INCIDENT_DEFAULT_SERVICE_ID (null when
// unset); DefaultGroup is that service's support group (null when the
// variable is unset, the service does not exist or it has no support group).
type IncidentCreateDefaults struct {
	DefaultServiceID *string    `json:"defaultServiceId"`
	DefaultGroup     *EntityRef `json:"defaultGroup"`
}

// CreateIncidentResponse is the output for POST /incidents.
type CreateIncidentResponse struct {
	Message  string `json:"message"`
	Incident struct {
		ID        string `json:"id"`
		Number    string `json:"number"`
		CreatedOn string `json:"createdOn"`
		CreatedBy string `json:"createdBy"`
		// Priority is derived from impact x urgency (ServiceNow's priority lookup), e.g. CRITICAL.
		Priority string `json:"priority,omitempty"`
	} `json:"incident"`
}

// UpdateIncidentRequest is the input for PATCH /incidents/{id}. All fields are optional,
// but at least one must be provided.
type UpdateIncidentRequest struct {
	ID             string                  `json:"-"`
	Subject        *string                 `json:"subject,omitempty"`
	Priority       *IncidentPriority       `json:"priority,omitempty"`
	State          *IncidentState          `json:"state,omitempty"`
	Category       *IncidentCategory       `json:"category,omitempty"`
	Subcategory    *IncidentSubcategory    `json:"subcategory,omitempty"`
	ContactType    *IncidentContactType    `json:"contactType,omitempty"`
	Impact         *IncidentImpact         `json:"impact,omitempty"`
	Urgency        *IncidentUrgency        `json:"urgency,omitempty"`
	ResolutionCode *IncidentResolutionCode `json:"resolutionCode,omitempty"`
	ParentID       *string                 `json:"parentId,omitempty"`
	// ParentIncidentID: nil leaves the parent incident as it is, a non-nil
	// pointer holding nil (an explicit `null`) clears it, as Environment.
	// See UnmarshalJSON.
	ParentIncidentID    **string  `json:"parentIncidentId,omitempty"`
	AssignmentGroupID   *string   `json:"assignmentGroupId,omitempty"`
	AssignedEngineerID  *string   `json:"assignedEngineerId,omitempty"`
	ServiceID           *string   `json:"serviceId,omitempty"`
	ServiceOfferingID   *string   `json:"serviceOfferingId,omitempty"`
	ConfigurationItemID *string   `json:"configurationItemId,omitempty"`
	ChangeRequestID     *string   `json:"changeRequestId,omitempty"`
	ProblemID           *string   `json:"problemId,omitempty"`
	CausedByID          *string   `json:"causedById,omitempty"`
	ResolvedByID        *string   `json:"resolvedById,omitempty"`
	ResolutionNotes     *string   `json:"resolutionNotes,omitempty"`
	IncidentReport      *string   `json:"incidentReport,omitempty"`
	AdditionalComments  *string   `json:"additionalComments,omitempty"`
	WorkNotes           *string   `json:"workNotes,omitempty"`
	WatchList           *[]string `json:"watchList,omitempty"`
	// AddWatchers and RemoveWatchers change the watch list by delta (platform
	// user UUIDs) instead of replacing it: they are applied in the update's own
	// transaction against the list stored at that moment, so a caller working
	// from a stale copy cannot drop a watcher someone else added since it
	// loaded the incident (WatchList can, as it replaces the whole list).
	// Adding someone already watching and removing someone not watching are
	// no-ops, and removing the last watcher is allowed. They may be sent
	// together, and with the record's other fields, but not with WatchList,
	// and a user may not be in both. PostgreSQL data source only.
	AddWatchers    []string `json:"addWatchers,omitempty"`
	RemoveWatchers []string `json:"removeWatchers,omitempty"`
	// CloseOutages names the open outages of this incident to close in the same
	// transaction as the state change, each at its own end time. Only valid
	// with a state of RESOLVED, CLOSED or CANCELLED. An incident cannot be
	// ended while one of its outages is still open, so every open outage has
	// to be listed here (or closed beforehand), or the update is refused with
	// a 409 naming the outage.
	CloseOutages []IncidentOutageClose `json:"closeOutages,omitempty"`
	// Environment: see CreateIncidentRequest.Environment doc comment. Double
	// pointer distinguishes "omitted" (nil) from an explicit `null` clear
	// (non-nil outer, nil inner) from a new value (non-nil, non-nil) -- a
	// single *string can't tell omitted apart from explicit null on decode,
	// same convention as ChangeRequest's CustomerGroupID. encoding/json alone
	// decodes a `null` as omitted; UnmarshalJSON is what makes it a clear.
	Environment **string `json:"environment"`
}

// IncidentOutageClose is one entry of UpdateIncidentRequest.CloseOutages.
// End is when service recovered (RFC3339 or "YYYY-MM-DD HH:mm:ss", like an
// outage's own begin and end); omitted means now.
type IncidentOutageClose struct {
	OutageID string  `json:"outageId"`
	End      *string `json:"end,omitempty"`
}

// UpdateIncidentResponse is the output for PATCH /incidents/{id}.
type UpdateIncidentResponse struct {
	Message  string       `json:"message"`
	Incident IncidentView `json:"incident"`
}

// IncidentWatchListItem represents a user on the incident watch list.
type IncidentWatchListItem struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

// IncidentProjectRef is an incident's linked project: EntityRef's id/name plus
// the project's own `key` column and its derived SubscriptionType (see that
// type's own doc comment -- the same project_type.name -> SubscriptionType
// mapping ProjectView.SubscriptionType already uses, via the repository's own
// projectTypeNameToSubscriptionType). CaseView.ProjectDetails (a plain
// EntityRef) carries only id/name because nothing downstream of it needs
// either; this one does -- see IncidentView.Project's own doc comment.
//
// Name is a pointer because project.name is nullable in the schema (unlike
// project.key, which is NOT NULL UNIQUE): a linked project with no name
// serialises as `"name": null` rather than an empty string that looks like
// a real, blank name.
type IncidentProjectRef struct {
	ID   string  `json:"id"`
	Name *string `json:"name"`
	Key  string  `json:"key"`
	// SubscriptionType is nil (JSON null) when the project has no project
	// type recorded (project.project_type_id is nullable), so "no type" is
	// not collapsed into an empty string.
	SubscriptionType *SubscriptionType `json:"subscriptionType"`
}

// IncidentView is the full detail representation returned by GET /incidents/{id}.
type IncidentView struct {
	ID                *string    `json:"id"`
	Number            *string    `json:"number"`
	OpenedOn          *string    `json:"openedOn"`
	Subject           *string    `json:"subject"`
	Caller            *EntityRef `json:"caller"`
	Priority          *string    `json:"priority"`
	State             *string    `json:"state"`
	Category          *string    `json:"category"`
	Subcategory       *string    `json:"subcategory"`
	Parent            *EntityRef `json:"parent"`
	ParentIncident    *EntityRef `json:"parentIncident"`
	AssignmentGroup   *EntityRef `json:"assignmentGroup"`
	AssignedTo        *EntityRef `json:"assignedTo"`
	Service           *EntityRef `json:"service"`
	ServiceOffering   *EntityRef `json:"serviceOffering"`
	ConfigurationItem *EntityRef `json:"configurationItem"`
	// Project is the incident's linked project (id, name, key), resolved via
	// work_item.project_id -- the same column every other work_item type
	// already carries, incident included (incident.id = work_item.id). Nil
	// when the incident has no project linked, a valid pre-existing state
	// (same as CaseView.ProjectDetails). Added so apps/csm-portal/backend's
	// project-scoped incident-comment restriction can match an incident to
	// its project's key without a second lookup -- see that repo's own
	// CLAUDE.md for the consumer side.
	Project            *IncidentProjectRef     `json:"project"`
	ContactType        *string                 `json:"contactType"`
	Impact             *string                 `json:"impact"`
	Urgency            *string                 `json:"urgency"`
	Environment        *string                 `json:"environment"`
	ChangeRequest      *EntityRef              `json:"changeRequest"`
	Problem            *EntityRef              `json:"problem"`
	CausedBy           *EntityRef              `json:"causedBy"`
	AdditionalComments *string                 `json:"additionalComments"`
	WorkNotes          *string                 `json:"workNotes"`
	WatchList          []IncidentWatchListItem `json:"watchList"`
	// LinkedServiceRequests lists any service-request cases whose parent points to this
	// incident.
	LinkedServiceRequests []LinkedServiceRequestRef `json:"linkedServiceRequests"`
	CreatedOn             string                    `json:"createdOn"`
	CreatedBy             string                    `json:"createdBy"`
	UpdatedOn             string                    `json:"updatedOn"`
	UpdatedBy             string                    `json:"updatedBy"`
	// Resolution fields — populated only for resolved/closed ServiceNow incidents.
	ResolutionCode  *string `json:"resolutionCode"`
	ResolutionNotes *string `json:"resolutionNotes"`
	ResolvedBy      *string `json:"resolvedBy"`
	ResolvedOn      *string `json:"resolvedOn"`
	// ClosedOn / ClosedBy are when the incident entered Closed and who it is
	// attributed to (the closer's name), read from incident.closed_on /
	// closed_by_id (migration 0273) on the Postgres data sources. Null for an
	// incident closed before that migration, and when incidents are not read from
	// Postgres (DATA_SOURCE=servicenow).
	ClosedOn *string `json:"closedOn"`
	ClosedBy *string `json:"closedBy"`
	// ResolvedWithParent is true when the incident was resolved because its
	// parent incident was (ServiceNow's "Update Child Incidents" rule, ported
	// to UpdateIncidentLifecycle), and false once it is resolved on its own.
	// Always false on the ServiceNow data source.
	ResolvedWithParent bool    `json:"resolvedWithParent"`
	IncidentReport     *string `json:"incidentReport"`
	// Description is ServiceNow's incident.description field (separate from Subject, which
	// maps to the shorter short_description), read from work_item.description -- the same
	// column every other work_item type already uses for its own long-form description.
	Description *string `json:"description"`
	// SpecialistHandoff is the derived summary of a specialist-group handoff, null when the
	// incident has never been handed off. Nothing is persisted for it: the backing data
	// source recomputes it at read time, so a handoff performed through its own native UI
	// reads identically to one performed through HandOffIncidentToSpecialist.
	SpecialistHandoff *IncidentSpecialistHandoffSummary `json:"specialistHandoff"`
	// CanHandOffToSpecialist is whether the "Escalate to specialist team"
	// action applies right now -- ServiceNow's canEscalateToSpecialOps, which
	// decides when the form loads whether to show the button: the incident
	// is In Progress, its service has a default specialist route, and it is
	// not already with that route's group. Nil when the data source does not
	// say (ServiceNow), so a caller keeps offering the action.
	CanHandOffToSpecialist *bool `json:"canHandOffToSpecialist,omitempty"`
}

// IncidentSpecialistHandoffReasonCode is why an incident could not be resolved through the
// runbook, supplied on a specialist handoff request.
type IncidentSpecialistHandoffReasonCode string

const (
	IncidentSpecialistHandoffReasonNoRunbook         IncidentSpecialistHandoffReasonCode = "no-runbook"
	IncidentSpecialistHandoffReasonRunbookNotWorking IncidentSpecialistHandoffReasonCode = "runbook-not-working"
)

// IncidentSpecialistHandoffEscalationTeam is a specialist sub-team; only meaningful when the
// incident routes to the specialist group family that has sub-teams, ignored otherwise.
type IncidentSpecialistHandoffEscalationTeam string

const (
	IncidentSpecialistHandoffTeamChoreoRuntime IncidentSpecialistHandoffEscalationTeam = "choreo-runtime-team"
	IncidentSpecialistHandoffTeamChoreoAPIM    IncidentSpecialistHandoffEscalationTeam = "choreo-apim-team"
)

// HandOffIncidentToSpecialistRequest is the input for
// POST /incidents/{id}/specialist-handoffs: hands the incident off to its specialist group in
// one atomic call -- moves the incident to the specialist group for its business service,
// clears the assignee, opens a runbook-gap task, and (by default) files an internal issue for
// the receiving team.
type HandOffIncidentToSpecialistRequest struct {
	IncidentID string `json:"-"`
	// ReasonCode is required: why the incident could not be resolved through the runbook.
	ReasonCode IncidentSpecialistHandoffReasonCode `json:"reasonCode"`
	// EscalationTeam is optional and only meaningful for a Choreo-routed handoff.
	EscalationTeam *IncidentSpecialistHandoffEscalationTeam `json:"escalationTeam,omitempty"`
	// CreateGithubIssue defaults to true upstream when omitted; set false to suppress the
	// internal issue, e.g. on a re-handoff or when one already exists.
	CreateGithubIssue *bool `json:"createGithubIssue,omitempty"`
}

// SpecialistHandoffTeam is a sub-team a specialist handoff can name: Key is
// sent as HandOffIncidentToSpecialistRequest.EscalationTeam, Label is shown.
type SpecialistHandoffTeam struct {
	Key   string `json:"key"`
	Label string `json:"label"`
}

// SpecialistHandoffTeamsResponse is the response for GET /specialist-handoff-teams.
type SpecialistHandoffTeamsResponse struct {
	Teams []SpecialistHandoffTeam `json:"teams"`
}

// IncidentSpecialistHandoffTask is the runbook-gap task opened for the specialist team as
// part of a handoff.
type IncidentSpecialistHandoffTask struct {
	ID      string `json:"id"`
	Number  string `json:"number"`
	Subject string `json:"subject"`
}

// IncidentSpecialistHandoffGithubIssue is the internal issue filed for the receiving
// specialist team, present only when creation was requested and succeeded.
type IncidentSpecialistHandoffGithubIssue struct {
	URL    string `json:"url"`
	Number int    `json:"number"`
	Repo   string `json:"repo"`
}

// IncidentSpecialistHandoffResult is the "handoff" object within
// HandOffIncidentToSpecialistResponse.
type IncidentSpecialistHandoffResult struct {
	AssignmentGroup         EntityRef                                `json:"assignmentGroup"`
	PreviousAssignmentGroup *EntityRef                               `json:"previousAssignmentGroup"`
	ReasonCode              IncidentSpecialistHandoffReasonCode      `json:"reasonCode"`
	ReasonDescription       string                                   `json:"reasonDescription"`
	EscalationTeam          *IncidentSpecialistHandoffEscalationTeam `json:"escalationTeam"`
	Task                    IncidentSpecialistHandoffTask            `json:"task"`
	GithubIssue             *IncidentSpecialistHandoffGithubIssue    `json:"githubIssue"`
	// GithubIssueError explains why the internal issue could not be created, when creation
	// was requested but failed. The handoff itself still succeeds -- callers must surface
	// this rather than report a clean success when it is non-nil.
	GithubIssueError *string      `json:"githubIssueError"`
	Incident         IncidentView `json:"incident"`
}

// HandOffIncidentToSpecialistResponse is the response for
// POST /incidents/{id}/specialist-handoffs.
type HandOffIncidentToSpecialistResponse struct {
	Message string                          `json:"message"`
	Handoff IncidentSpecialistHandoffResult `json:"handoff"`
}

// IncidentSpecialistHandoffSummaryTask is the linked runbook-gap task referenced from
// IncidentSpecialistHandoffSummary.
type IncidentSpecialistHandoffSummaryTask struct {
	Number     string  `json:"number"`
	Subject    string  `json:"subject"`
	State      *string `json:"state"`
	StateLabel *string `json:"stateLabel"`
}

// IncidentSpecialistHandoffSummary is the derived summary of a specialist handoff, surfaced
// on IncidentView.SpecialistHandoff. Nothing is persisted for it: it is recomputed at read
// time from the incident's own journal, assignment group, and linked runbook task, so a
// handoff performed through the backing data source's own native UI reads identically to one
// performed through HandOffIncidentToSpecialist.
type IncidentSpecialistHandoffSummary struct {
	ReasonCode        IncidentSpecialistHandoffReasonCode      `json:"reasonCode"`
	ReasonDescription string                                   `json:"reasonDescription"`
	EscalationTeam    *IncidentSpecialistHandoffEscalationTeam `json:"escalationTeam"`
	HandedOffAt       string                                   `json:"handedOffAt"`
	HandedOffBy       *string                                  `json:"handedOffBy"`
	AssignmentGroup   EntityRef                                `json:"assignmentGroup"`
	Task              IncidentSpecialistHandoffSummaryTask     `json:"task"`
	GithubIssueURL    *string                                  `json:"githubIssueUrl"`
	// GithubIssueExpected is whether the incident's product files a GitHub
	// issue on a handoff: true only for a product with a repository in
	// SPECIALIST_HANDOFF_CONFIG. Absent when the summary comes from
	// ServiceNow.
	GithubIssueExpected *bool `json:"githubIssueExpected,omitempty"`
}

// ProblemFieldFilter is a single predicate in a problem search's generic
// filter expression array: "field op values", mirroring IncidentFieldFilter's
// contract. See service.ParseProblemFieldFilters for the field/op enum and
// translation into the internal representation posted to ServiceNow.
type ProblemFieldFilter struct {
	Field  string   `json:"field"`
	Op     string   `json:"op"`
	Values []string `json:"values,omitempty"`
}

// SearchProblemsFilters holds all optional filter criteria for a problem search.
type SearchProblemsFilters struct {
	SearchQuery string `json:"searchQuery"`
	// Number filters to the problem whose human-readable number (e.g.
	// "PRB0010001") exactly matches (optional). Exact match against
	// ServiceNow's `number` column, routed as a first-class filter rather
	// than through the free-text SearchQuery scan.
	Number *string `json:"number,omitempty"`
	// Filters is the generic field/op/values filter array. Supported fields:
	//   - "state" (op in): domain ProblemState enum values, translated to
	//     ServiceNow's raw problem_state numeric keys.
	//   - "assignmentGroupId" (op in): sys_user_group UUIDs.
	//   - "serviceId" (op in): service UUIDs; matches the problem's own service,
	//     else its primary incident's.
	// See service.ParseProblemFieldFilters.
	Filters []ProblemFieldFilter `json:"filters,omitempty"`
}

// SearchProblemsRequest is the input for POST /problems/search.
type SearchProblemsRequest struct {
	Filters    SearchProblemsFilters `json:"filters"`
	Pagination Pagination            `json:"pagination"`
	// SkipTotal asks the search not to count every matching record. The response's
	// total is then TotalNotComputed (-1) and only the requested page is read.
	// For callers that never show a total, such as global search.
	SkipTotal bool `json:"skipTotal,omitempty"`
}

// AggregateProblemsRequest is the input for the dedicated problem aggregate
// aggregation endpoint: a single server-side aggregation over the requested
// field, capped to the top MaxGroups buckets with the remainder folded into
// AggregateResponse.OthersCount.
type AggregateProblemsRequest struct {
	Filters SearchProblemsFilters `json:"filters"`
	// GroupBy selects the field to aggregate by (e.g. "state",
	// "assignmentGroup"). Required.
	GroupBy string `json:"groupBy"`
	// MaxGroups caps the number of returned buckets to the top MaxGroups by
	// count; the rest are folded into AggregateResponse.OthersCount (optional;
	// the backing service applies a default when omitted).
	MaxGroups int `json:"maxGroups,omitempty"`
}

// SearchProblemView is the problem representation returned in search results.
type SearchProblemView struct {
	ID              *string    `json:"id"`
	Number          *string    `json:"number"`
	Subject         *string    `json:"subject"`
	State           *string    `json:"state"`
	AssignmentGroup *EntityRef `json:"assignmentGroup"`
	AssignedTo      *EntityRef `json:"assignedTo"`
	// Service is the problem's own service, else its primary incident's.
	Service *EntityRef `json:"service"`
}

// SearchProblemsResponse is the paginated result of a problem search.
type SearchProblemsResponse struct {
	Problems []SearchProblemView `json:"problems"`
	Total    int                 `json:"total"`
	Offset   int                 `json:"offset"`
	Limit    int                 `json:"limit"`
}

// ProblemDetail is the full detail representation returned by GET /problems/{id}.
//
// State and ResolutionCode are plain, unvalidated passthrough strings from the
// data source rather than closed enums. Known State values at the time of writing:
// NEW | ASSESS | ROOT_CAUSE_ANALYSIS | FIX_IN_PROGRESS | RESOLVED | CLOSED. Do not
// add strict validation against this list — it is not guaranteed exhaustive.
type ProblemDetail struct {
	ID                  *string         `json:"id"`
	Number              *string         `json:"number"`
	Subject             *string         `json:"subject"`
	Description         *string         `json:"description"`
	State               *string         `json:"state"`
	Priority            *string         `json:"priority"`
	Category            *string         `json:"category"`
	Subcategory         *string         `json:"subcategory"`
	OriginCase          *CaseNumberRef  `json:"originCase"`
	PrimaryIncident     *CaseNumberRef  `json:"primaryIncident"`
	LinkedIncidents     []CaseNumberRef `json:"linkedIncidents"`
	LinkedChangeRequest *CaseNumberRef  `json:"linkedChangeRequest"`
	AssignedTo          *EntityRef      `json:"assignedTo"`
	AssignmentGroup     *EntityRef      `json:"assignmentGroup"`
	ResolutionCode      *string         `json:"resolutionCode"`
	CauseNotes          *string         `json:"causeNotes"`
	FixNotes            *string         `json:"fixNotes"`
	Workaround          *string         `json:"workaround"`
	ResolvedOn          *string         `json:"resolvedOn"`
	ResolvedBy          *EntityRef      `json:"resolvedBy"`
	OpenedOn            *string         `json:"openedOn"`
	ClosedOn            *string         `json:"closedOn"`
}

// CreateProblemRequest is the request body for POST /problems. Subject is required;
// Description, Category, Subcategory, OriginCaseID, and PrimaryIncidentID are optional.
// OriginCaseID and PrimaryIncidentID are UUIDs from the caller's perspective.
//
// Description is persisted on work_item.description.
type CreateProblemRequest struct {
	Subject           string  `json:"subject"`
	Description       *string `json:"description,omitempty"`
	Category          *string `json:"category,omitempty"`
	Subcategory       *string `json:"subcategory,omitempty"`
	OriginCaseID      *string `json:"originCaseId,omitempty"`
	PrimaryIncidentID *string `json:"primaryIncidentId,omitempty"`
}

// UpdateProblemRequest is the input for PATCH /problems/{id}. All fields are optional, but
// at least one must be provided. A Transition request may also carry any of the plain-field
// keys in the same body (e.g. attaching an owner and requesting "assess" together).
//
// Transition is a plain, unvalidated passthrough string -- one of "assess", "confirm", "fix",
// "resolve", "close" per the data source's own server-side validation -- rather than a closed
// enum. Do not add strict validation against this list here: the data source's own "Invalid
// transition" error names the valid values, and a Go-side closed check would swallow that
// message with a generic one instead, the same mistake the Ballerina layer made and reverted
// (see CHANGES-problem-update.md).
type UpdateProblemRequest struct {
	ID                   string  `json:"-"`
	Transition           *string `json:"transition,omitempty"`
	AssignedToID         *string `json:"assignedToId,omitempty"`
	AssignmentGroupID    *string `json:"assignmentGroupId,omitempty"`
	CauseNotes           *string `json:"causeNotes,omitempty"`
	FixNotes             *string `json:"fixNotes,omitempty"`
	Workaround           *string `json:"workaround,omitempty"`
	TargetResolutionDate *string `json:"targetResolutionDate,omitempty"`
}

// UpdateProblemResponse is the output for PATCH /problems/{id}.
type UpdateProblemResponse struct {
	Message string            `json:"message"`
	Problem UpdateProblemView `json:"problem"`
}

// UpdateProblemView is the problem representation returned by the update (PATCH) operation --
// deliberately narrower than ProblemDetail: only the fields the update response actually
// carries. State and ResolutionCode always reflect the real post-write state, not the caller's
// requested transition -- the data source's own business rules can force- or fail-promote the
// state as a side effect (see CHANGES-problem-update.md).
type UpdateProblemView struct {
	ID              *string    `json:"id"`
	UpdatedOn       *string    `json:"updatedOn"`
	UpdatedBy       *string    `json:"updatedBy"`
	State           *string    `json:"state"`
	ResolutionCode  *string    `json:"resolutionCode"`
	AssignedTo      *EntityRef `json:"assignedTo"`
	AssignmentGroup *EntityRef `json:"assignmentGroup"`
}

// IncidentTaskFieldFilter is a single predicate in an incident-task search's
// generic filter expression array: "field op values", mirroring
// ProblemFieldFilter's contract. See service.ParseIncidentTaskFieldFilters
// for the field/op enum and translation into the internal representation
// posted to the backing data source.
type IncidentTaskFieldFilter struct {
	Field  string   `json:"field"`
	Op     string   `json:"op"`
	Values []string `json:"values,omitempty"`
}

// SearchIncidentTasksFilters holds all optional filter criteria for an
// incident-task search.
type SearchIncidentTasksFilters struct {
	SearchQuery string `json:"searchQuery"`
	// Number filters to the incident task whose human-readable number (e.g.
	// "TASK0082453") exactly matches (optional). Exact match, not part of
	// the free-text SearchQuery scan.
	Number *string `json:"number,omitempty"`
	// Filters is the generic field/op/values filter array. Supported fields:
	//   - "state" (op in): a raw integer state value, NOT a domain enum.
	//     Deliberate: incident_task shares its state choice list with the
	//     data source's base task table, and that choice list is
	//     inconsistent across task subtypes (overlapping/ambiguous values),
	//     so there is no confirmed-complete, unambiguous enum to translate
	//     through. Callers pass the raw integer directly.
	//   - "assignmentGroupId" (op in): sys_user_group UUIDs.
	//   - "incidentId" (op in): parent incident UUIDs.
	// See service.ParseIncidentTaskFieldFilters.
	Filters []IncidentTaskFieldFilter `json:"filters,omitempty"`
}

// SearchIncidentTasksRequest is the input for POST /incident-tasks/search.
type SearchIncidentTasksRequest struct {
	Filters    SearchIncidentTasksFilters `json:"filters"`
	Pagination Pagination                 `json:"pagination"`
}

// AggregateIncidentTasksRequest is the input for the dedicated incident task
// aggregate endpoint: a single server-side aggregation over the
// requested field, capped to the top MaxGroups buckets with the remainder
// folded into AggregateResponse.OthersCount.
type AggregateIncidentTasksRequest struct {
	Filters SearchIncidentTasksFilters `json:"filters"`
	// GroupBy selects the field to aggregate by (e.g. "state",
	// "assignmentGroup"). Required.
	GroupBy string `json:"groupBy"`
	// MaxGroups caps the number of returned buckets to the top MaxGroups by
	// count; the rest are folded into AggregateResponse.OthersCount (optional;
	// the backing service applies a default when omitted).
	MaxGroups int `json:"maxGroups,omitempty"`
}

// IncidentTask is the incident-task representation returned in search results.
type IncidentTask struct {
	ID              *string        `json:"id"`
	Number          *string        `json:"number"`
	Subject         *string        `json:"subject"`
	State           *string        `json:"state"`
	StateLabel      *string        `json:"stateLabel"`
	Incident        *CaseNumberRef `json:"incident"`
	AssignmentGroup *EntityRef     `json:"assignmentGroup"`
	AssignedTo      *EntityRef     `json:"assignedTo"`
}

// SearchIncidentTasksResponse is the paginated result of an incident-task search.
type SearchIncidentTasksResponse struct {
	IncidentTasks []IncidentTask `json:"incidentTasks"`
	Total         int            `json:"total"`
	Offset        int            `json:"offset"`
	Limit         int            `json:"limit"`
}

// IncidentTaskClosedStates are incident_task_state_enum's closed labels
// (ServiceNow's SYSTEM_INACTIVE_STATES 3, 4, 7). A task in any other state
// (PENDING, OPEN, WORK_IN_PROGRESS) is still open, and is closed for it when
// its incident is closed or canceled.
var IncidentTaskClosedStates = map[string]bool{
	"CLOSED_COMPLETE":   true,
	"CLOSED_INCOMPLETE": true,
	"CLOSED_SKIPPED":    true,
}

// UpdateIncidentTaskRequest is the input for PATCH /incident-tasks/{id}.
// At least one field must be set. State is an incident_task_state_enum label.
type UpdateIncidentTaskRequest struct {
	ID         string  `json:"-"`
	State      *string `json:"state,omitempty"`
	CloseNotes *string `json:"closeNotes,omitempty"`
}

// IncidentTaskDetail is the full detail representation returned by
// GET /incident-tasks/{id}.
//
// State is a plain, unvalidated passthrough string from the data source
// rather than a closed enum -- see SearchIncidentTasksFilters.Filters' doc
// comment on why "state" has no domain enum for incident_task.
type IncidentTaskDetail struct {
	ID              *string        `json:"id"`
	Number          *string        `json:"number"`
	Subject         *string        `json:"subject"`
	State           *string        `json:"state"`
	StateLabel      *string        `json:"stateLabel"`
	Incident        *CaseNumberRef `json:"incident"`
	AssignmentGroup *EntityRef     `json:"assignmentGroup"`
	AssignedTo      *EntityRef     `json:"assignedTo"`
	Description     *string        `json:"description"`
	Priority        *string        `json:"priority"`
	OpenedOn        *string        `json:"openedOn"`
	ClosedOn        *string        `json:"closedOn"`
	// CloseNotes is incident_task.close_notes; always nil on the ServiceNow
	// data source.
	CloseNotes *string `json:"closeNotes"`
}

// ConversationState represents the state of a conversation. All six values are
// accepted as SearchConversationsFilters.States values — every state the SN
// choice list offers must be filterable, or a state present in the dropdown
// silently returns an unfiltered search. Writes are narrower: the five
// transition states (excluding OPEN) are accepted as
// UpdateConversationRequest.State, the allow-list PATCH /conversations/{id}
// enforces, matching the Ballerina reference's SN state keys 2-6 respectively.
// OPEN (SN state key 1) is a read-only state a conversation starts in and is
// never PATCHed back to.
type ConversationState string

const (
	ConversationStateOpen      ConversationState = "OPEN"
	ConversationStateActive    ConversationState = "ACTIVE"
	ConversationStateResolved  ConversationState = "RESOLVED"
	ConversationStateConverted ConversationState = "CONVERTED"
	ConversationStateAbandoned ConversationState = "ABANDONED"
	ConversationStateClosed    ConversationState = "CLOSED"
)

// ConversationSortField enumerates the columns available for sorting conversation search results.
type ConversationSortField string

const (
	ConversationSortFieldCreatedOn ConversationSortField = "createdOn"
	ConversationSortFieldUpdatedOn ConversationSortField = "updatedOn"
)

// ConversationSortOrder controls the sort direction for conversation search.
type ConversationSortOrder string

const (
	ConversationSortOrderAsc  ConversationSortOrder = "asc"
	ConversationSortOrderDesc ConversationSortOrder = "desc"
)

// ConversationSort specifies the sort field and direction for conversation search results.
type ConversationSort struct {
	Field ConversationSortField `json:"field"`
	Order ConversationSortOrder `json:"order"`
}

// SearchConversationsFilters holds all optional filter criteria for a conversation search.
type SearchConversationsFilters struct {
	ProjectIDs  []string            `json:"projectIds"`
	States      []ConversationState `json:"states"`
	SearchQuery string              `json:"searchQuery"`
	// Number filters to the conversation whose human-readable number (e.g.
	// "CHAT0000012345") exactly matches (optional). Exact match against the
	// backing data source's number field, routed as a first-class filter
	// rather than through the free-text SearchQuery scan.
	Number      *string `json:"number,omitempty"`
	CreatedByMe bool    `json:"createdByMe"`
	// CreatedBy filters to conversations initiated by any of these email
	// addresses (optional). Independent of CreatedByMe, which always scopes
	// to the caller.
	CreatedBy []string `json:"createdBy,omitempty"`
	// StartUpdatedDate / EndUpdatedDate bound the conversation's last update
	// time, inclusive (optional). A conversation has no resolved-on column, so
	// "resolved in the last 30 days" is States [resolved] with a
	// StartUpdatedDate 30 days back, the same definition
	// ProjectConversationStatsResponse.ResolvedPastThirtyDays counts.
	StartUpdatedDate *time.Time `json:"startUpdatedDate,omitempty"`
	EndUpdatedDate   *time.Time `json:"endUpdatedDate,omitempty"`
}

// TotalNotComputed is the total a search response reports when the request set
// SkipTotal and the count was skipped: there is no total to report. It is not a
// lower bound; callers that asked to skip it must not display it. Not every
// search honours SkipTotal (a grouped case search and the announcement
// registry report a total regardless), so a response only carries it where the
// repository skipped the count.
const TotalNotComputed = -1

// SearchConversationsRequest is the input for POST /conversations/search.
type SearchConversationsRequest struct {
	Filters    SearchConversationsFilters `json:"filters"`
	SortBy     ConversationSort           `json:"sortBy"`
	Pagination Pagination                 `json:"pagination"`
	// SkipTotal asks the search not to count every matching record. The response's
	// total is then TotalNotComputed (-1) and only the requested page is read.
	// For callers that never show a total, such as global search.
	SkipTotal bool `json:"skipTotal,omitempty"`
}

// SearchConversationView is the conversation representation returned in search results.
type SearchConversationView struct {
	ID             *string        `json:"id"`
	Number         *string        `json:"number"`
	InitialMessage *string        `json:"initialMessage"`
	MessageCount   int            `json:"messageCount"`
	Project        *EntityRef     `json:"project"`
	Case           *EntityRef     `json:"case"`
	State          *string        `json:"state"`
	CreatedOn      string         `json:"createdOn"`
	CreatedBy      *UserReference `json:"createdBy"`
}

// AlertView is the full detail representation returned by GET /alerts/{id}.
type AlertView struct {
	ID          *string `json:"id"`
	Number      *string `json:"number"`
	Environment *string `json:"environment"`
	MetricName  *string `json:"metricName"`
	Source      *string `json:"source"`
	Category    *string `json:"category"`
	Severity    *string `json:"severity"`
	// Description is an opaque, free-form string and is passed through unparsed.
	Description *string `json:"description"`
	// IncidentID/ServiceID reference the linked incident/service, if any.
	IncidentID *string `json:"incidentId"`
	ServiceID  *string `json:"serviceId"`
	CreatedOn  string  `json:"createdOn"`
}

// SmartAlertView is the full detail representation returned by GET /smart-alerts/{id}.
type SmartAlertView struct {
	ID               *string `json:"id"`
	AlertID          *string `json:"alertId"`
	SourceAlertID    *string `json:"sourceAlertId"`
	AlertStatus      *string `json:"alertStatus"`
	WindowStatus     *string `json:"windowStatus"`
	Severity         *string `json:"severity"`
	Urgency          *string `json:"urgency"`
	Impact           *string `json:"impact"`
	Category         *string `json:"category"`
	Source           *string `json:"source"`
	Environment      *string `json:"environment"`
	ResourceName     *string `json:"resourceName"`
	ShortDescription *string `json:"shortDescription"`
	// Details is an opaque, free-form string and is passed through unparsed.
	Details    *string `json:"details"`
	MonitorURL *string `json:"monitorUrl"`
	FiredAt    *string `json:"firedAt"`
	ReceivedAt *string `json:"receivedAt"`
	FireCount  *int    `json:"fireCount"`
	// IncidentID references the linked incident, if any.
	IncidentID *string `json:"incidentId"`
}

// SearchConversationsResponse is the paginated result of a conversation search.
type SearchConversationsResponse struct {
	Conversations []SearchConversationView `json:"conversations"`
	Total         int                      `json:"total"`
	Offset        int                      `json:"offset"`
	Limit         int                      `json:"limit"`
}

// ---------------------------------------------------------------------------
// Outages
// ---------------------------------------------------------------------------

// OutageType classifies an outage record. The backing data source keeps its
// list of choices live (configurable independently of this platform), but
// only these three are documented and supported today; an unrecognized
// value returned by the backing service is passed through as a plain label
// rather than mapped to one of these constants.
type OutageType string

const (
	OutageTypeOutage      OutageType = "outage"
	OutageTypeDegradation OutageType = "degradation"
	OutageTypePlanned     OutageType = "planned"
)

// OutageStatus is derived by the backing data source from whether an outage
// has an end time -- it is never stored or accepted as input.
type OutageStatus string

const (
	OutageStatusInProgress OutageStatus = "in_progress"
	OutageStatusResolved   OutageStatus = "resolved"
)

// OutageCommunicationChannel is the audience for a single outage communication
// entry. "external" is the only publishing channel: when the outage's
// configuration item resolves to a monitored cloud, an external communication
// is echoed verbatim on the public status page.
type OutageCommunicationChannel string

const (
	OutageCommunicationChannelExternal   OutageCommunicationChannel = "external"
	OutageCommunicationChannelInternal   OutageCommunicationChannel = "internal"
	OutageCommunicationChannelAdditional OutageCommunicationChannel = "additional"
)

// OutageSortField enumerates the columns available for sorting outage search results.
type OutageSortField string

const (
	OutageSortFieldBegin     OutageSortField = "begin"
	OutageSortFieldEnd       OutageSortField = "end"
	OutageSortFieldNumber    OutageSortField = "number"
	OutageSortFieldCreatedOn OutageSortField = "createdOn"
	OutageSortFieldUpdatedOn OutageSortField = "updatedOn"
)

// OutageSortOrder controls the sort direction for an outage search.
type OutageSortOrder string

const (
	OutageSortOrderAsc  OutageSortOrder = "asc"
	OutageSortOrderDesc OutageSortOrder = "desc"
)

// OutageSort specifies the sort field and direction for outage search results.
type OutageSort struct {
	Field OutageSortField `json:"field"`
	Order OutageSortOrder `json:"order"`
}

// OutageConfigurationItemRef is a compact reference to a configuration item as
// seen from an outage: it carries ClassName in addition to id/name because the
// publication-safety logic (see Outage.PublishesToStatusPage) depends on the
// CI's class, and callers benefit from seeing it without a second lookup.
type OutageConfigurationItemRef struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	ClassName string `json:"className"`
}

// OutageIncidentRef is a compact reference to the incident an outage is linked to.
type OutageIncidentRef struct {
	ID               string  `json:"id"`
	Number           string  `json:"number"`
	ShortDescription string  `json:"shortDescription"`
	State            *string `json:"state"`
}

// Outage is the full outage representation returned on create, update, and
// search. PublishesToStatusPage and StatusPageCloud are computed by the
// backing data source, never stored, and must be surfaced exactly as
// received -- they are the only signal that an outage is publicly visible.
type Outage struct {
	ID                         string                       `json:"id"`
	Number                     string                       `json:"number"`
	Type                       *string                      `json:"type"`
	Status                     *string                      `json:"status"`
	Begin                      string                       `json:"begin"`
	End                        *string                      `json:"end"`
	Duration                   *string                      `json:"duration"`
	ShortDescription           string                       `json:"shortDescription"`
	ConfigurationItem          *OutageConfigurationItemRef  `json:"configurationItem"`
	Incident                   *OutageIncidentRef           `json:"incident"`
	AffectedConfigurationItems []OutageConfigurationItemRef `json:"affectedConfigurationItems"`
	PublishesToStatusPage      bool                         `json:"publishesToStatusPage"`
	StatusPageCloud            *string                      `json:"statusPageCloud"`
	// The two notification opt-ins and the two values the outage-communication
	// email prints. See CreateOutageRequest.NotifyInternalStakeholders.
	NotifyInternalStakeholders bool    `json:"notifyInternalStakeholders"`
	OutageCommunication        bool    `json:"outageCommunication"`
	Impact                     *string `json:"impact"`
	State                      *string `json:"state"`
	CreatedOn                  string  `json:"createdOn"`
	CreatedBy                  string  `json:"createdBy"`
	UpdatedOn                  string  `json:"updatedOn"`
	UpdatedBy                  string  `json:"updatedBy"`
}

// OutageCommunicationCounts summarizes the number of communication entries on
// an outage per channel. Only present on the single-outage detail view.
type OutageCommunicationCounts struct {
	External   int `json:"external"`
	Internal   int `json:"internal"`
	Additional int `json:"additional"`
}

// OutageDetail is the response for GET /outages/{id}: the full outage shape
// plus per-channel communication counts.
type OutageDetail struct {
	Outage
	CommunicationCounts OutageCommunicationCounts `json:"communicationCounts"`
}

// CreateOutageRequest is the input for POST /outages. Type, Begin, and
// ShortDescription are required. AcknowledgePublicPublication is required
// only when ConfigurationItemID resolves to a monitored cloud; the backing
// data source enforces that, not this layer.
type CreateOutageRequest struct {
	Type                         OutageType `json:"type"`
	Begin                        string     `json:"begin"`
	End                          *string    `json:"end,omitempty"`
	ShortDescription             string     `json:"shortDescription"`
	ConfigurationItemID          *string    `json:"configurationItemId,omitempty"`
	IncidentID                   *string    `json:"incidentId,omitempty"`
	ExternalCommunication        *string    `json:"externalCommunication,omitempty"`
	InternalCommunication        *string    `json:"internalCommunication,omitempty"`
	AcknowledgePublicPublication *bool      `json:"acknowledgePublicPublication,omitempty"`
	// *** THE TWO OPT-INS THE OUTAGE EMAILS ARE GATED ON. *** ServiceNow's
	// outage form has a checkbox for each, and its flows mail only for outages
	// someone ticked: NotifyInternalStakeholders drives the internal-stakeholder
	// notification (Declared/Update/Resolved), OutageCommunication drives the
	// SRE declaration/resolution pair. Omitted means false, as an unticked box.
	NotifyInternalStakeholders *bool `json:"notifyInternalStakeholders,omitempty"`
	OutageCommunication        *bool `json:"outageCommunication,omitempty"`
	// Impact and State are the "Impact:" and "Current Status:" lines of the
	// outage-communication email. Free text (40 characters, the column width):
	// ServiceNow's choice lists for them have not been captured.
	Impact *string `json:"impact,omitempty"`
	State  *string `json:"state,omitempty"`
	// AffectedConfigurationItemIDs are the service offerings this outage also
	// affects (ServiceNow's Affected CIs, cmdb_outage_ci_mtom). They drive the
	// status-page monitors and availability for each. Adding one that is on
	// the status page needs acknowledgePublicPublication, as the main CI does.
	AffectedConfigurationItemIDs []string `json:"affectedConfigurationItemIds,omitempty"`
}

// CreateOutageResponse is the response for POST /outages.
type CreateOutageResponse struct {
	Message string `json:"message"`
	Outage  Outage `json:"outage"`
}

// PatchOutageRequest is the input for PATCH /outages/{id}. At least one field
// must be provided. End uses a pointer-to-pointer to distinguish three states:
//   - nil outer pointer: field omitted -- leave end unchanged
//   - non-nil outer, nil inner (*End == nil): explicit null -- reopen the outage
//   - non-nil outer, non-nil inner: close (or move) the end time
//
// Closing an outage is done by setting End; there is no separate state field
// or close verb.
type PatchOutageRequest struct {
	ID                           string      `json:"-"`
	Type                         *OutageType `json:"type,omitempty"`
	Begin                        *string     `json:"begin,omitempty"`
	End                          **string    `json:"end"`
	ShortDescription             *string     `json:"shortDescription,omitempty"`
	ConfigurationItemID          *string     `json:"configurationItemId,omitempty"`
	IncidentID                   *string     `json:"incidentId,omitempty"`
	AcknowledgePublicPublication *bool       `json:"acknowledgePublicPublication,omitempty"`
	// See CreateOutageRequest. Omitted leaves a field alone; for Impact and
	// State an empty string clears it.
	NotifyInternalStakeholders *bool   `json:"notifyInternalStakeholders,omitempty"`
	OutageCommunication        *bool   `json:"outageCommunication,omitempty"`
	Impact                     *string `json:"impact,omitempty"`
	State                      *string `json:"state,omitempty"`
	// AffectedConfigurationItemIDs replaces the whole set when present ([]
	// clears it); omitted leaves it alone. Only newly added offerings that
	// publish need acknowledgePublicPublication.
	AffectedConfigurationItemIDs *[]string `json:"affectedConfigurationItemIds,omitempty"`
}

// PatchOutageResponse is the response for PATCH /outages/{id}.
type PatchOutageResponse struct {
	Message string `json:"message"`
	Outage  Outage `json:"outage"`
}

// SearchOutagesFilters holds the optional filter criteria for an outage search.
type SearchOutagesFilters struct {
	Types                []OutageType   `json:"types,omitempty"`
	Statuses             []OutageStatus `json:"statuses,omitempty"`
	ConfigurationItemIDs []string       `json:"configurationItemIds,omitempty"`
	IncidentIDs          []string       `json:"incidentIds,omitempty"`
	// BeginFrom/BeginTo bound the search window. When BeginFrom is omitted, the
	// backing data source defaults it to six months back and reports the
	// applied bound on SearchOutagesResponse -- the table is otherwise
	// dominated by a historical bulk load.
	BeginFrom     *string `json:"beginFrom,omitempty"`
	BeginTo       *string `json:"beginTo,omitempty"`
	PublishedOnly *bool   `json:"publishedOnly,omitempty"`
	SearchTerm    string  `json:"searchTerm,omitempty"`
}

// SearchOutagesRequest is the input for POST /outages/search.
type SearchOutagesRequest struct {
	Filters    SearchOutagesFilters `json:"filters"`
	SortBy     OutageSort           `json:"sortBy"`
	Pagination Pagination           `json:"pagination"`
}

// SearchOutagesResponse is the paginated result of an outage search.
// AppliedBeginFrom and BeginFromDefaulted report what begin-date bound was
// actually used, so a caller never has to guess whether an implicit default
// was applied.
type SearchOutagesResponse struct {
	Outages            []Outage `json:"outages"`
	Total              int      `json:"total"`
	Limit              int      `json:"limit"`
	Offset             int      `json:"offset"`
	AppliedBeginFrom   string   `json:"appliedBeginFrom"`
	BeginFromDefaulted bool     `json:"beginFromDefaulted"`
}

// AddOutageCommunicationRequest is the input for POST /outages/{id}/communications.
// AcknowledgePublicPublication mirrors the same gate CreateOutageRequest uses:
// it is required only when Channel is external and the outage is publicly
// visible; the backing data source enforces that, not this layer.
type AddOutageCommunicationRequest struct {
	OutageID                     string                     `json:"-"`
	Channel                      OutageCommunicationChannel `json:"channel"`
	Body                         string                     `json:"body"`
	AcknowledgePublicPublication *bool                      `json:"acknowledgePublicPublication,omitempty"`
}

// OutageCommunication is a single communication journal entry on an outage.
// IsPublic is true only for the external channel, whose entries are echoed
// verbatim on the public status page when the outage publishes.
type OutageCommunication struct {
	ID        string                     `json:"id"`
	Channel   OutageCommunicationChannel `json:"channel"`
	Body      string                     `json:"body"`
	IsPublic  bool                       `json:"isPublic"`
	CreatedOn string                     `json:"createdOn"`
	CreatedBy string                     `json:"createdBy"`
}

// AddOutageCommunicationResponse is the response for POST /outages/{id}/communications.
type AddOutageCommunicationResponse struct {
	Message       string              `json:"message"`
	Communication OutageCommunication `json:"communication"`
}

// SearchOutageCommunicationsRequest is the input for POST /outages/{id}/communications/search.
type SearchOutageCommunicationsRequest struct {
	OutageID   string                       `json:"-"`
	Channels   []OutageCommunicationChannel `json:"channels,omitempty"`
	Pagination Pagination                   `json:"pagination"`
}

// SearchOutageCommunicationsResponse is the paginated result of an outage
// communication search.
type SearchOutageCommunicationsResponse struct {
	Communications []OutageCommunication `json:"communications"`
	Total          int                   `json:"total"`
	Limit          int                   `json:"limit"`
	Offset         int                   `json:"offset"`
}

// OutageChoice is a single selectable value in outage metadata, e.g. a type or
// status choice.
type OutageChoice struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// OutageCommunicationChannelMeta describes one communication channel and
// whether entries written to it are publicly visible. Value carries the same
// wire value as OutageCommunicationChannel (external/internal/additional).
type OutageCommunicationChannelMeta struct {
	Value    string `json:"value"`
	Label    string `json:"label"`
	IsPublic bool   `json:"isPublic"`
}

// OutageMetadataResponse is the response for GET /outages/metadata: the live
// choice lists a caller needs to render an outage create/edit form, including
// the monitored-cloud list so the caller can warn about public visibility
// before a save rather than after a 409.
type OutageMetadataResponse struct {
	Types                 []OutageChoice                   `json:"types"`
	Statuses              []OutageChoice                   `json:"statuses"`
	CommunicationChannels []OutageCommunicationChannelMeta `json:"communicationChannels"`
	StatusPageClouds      []string                         `json:"statusPageClouds"`
}

// ConversationDetails is the response for GET /conversations/{id}.
type ConversationDetails struct {
	ID             string     `json:"id"`
	Number         *string    `json:"number"`
	InitialMessage *string    `json:"initialMessage"`
	MessageCount   int        `json:"messageCount"`
	Project        *EntityRef `json:"project"`
	Case           *EntityRef `json:"case"`
	State          *string    `json:"state"`
	CreatedOn      string     `json:"createdOn"`
	CreatedBy      string     `json:"createdBy"`
	UpdatedOn      string     `json:"updatedOn"`
	UpdatedBy      string     `json:"updatedBy"`
}

// CreateConversationRequest is the request body for POST /conversations.
type CreateConversationRequest struct {
	ProjectID      string `json:"projectId"`
	InitialMessage string `json:"initialMessage"`
}

// CreatedConversation is the conversation summary returned after creation.
type CreatedConversation struct {
	ID        string  `json:"id"`
	Number    string  `json:"number"`
	CreatedBy string  `json:"createdBy"`
	CreatedOn string  `json:"createdOn"`
	State     *string `json:"state"`
}

// CreateConversationResponse is the response for POST /conversations.
type CreateConversationResponse struct {
	Message      string              `json:"message"`
	Conversation CreatedConversation `json:"conversation"`
}

// UpdateConversationRequest is the request body for PATCH /conversations/{id}.
// State must be one of ACTIVE, RESOLVED, CONVERTED, ABANDONED, or CLOSED —
// the same allow-list the Ballerina reference enforces inline (SN state keys
// 2-6), translated here to this package's string-enum convention rather than
// exposing the raw SN integer.
type UpdateConversationRequest struct {
	State ConversationState `json:"state"`
}

// UpdatedConversation is the conversation summary returned after an update.
type UpdatedConversation struct {
	ID        string  `json:"id"`
	Number    *string `json:"number"`
	UpdatedOn string  `json:"updatedOn"`
	UpdatedBy string  `json:"updatedBy"`
	State     *string `json:"state"`
}

// UpdateConversationResponse is the response for PATCH /conversations/{id}.
type UpdateConversationResponse struct {
	Message      string              `json:"message"`
	Conversation UpdatedConversation `json:"conversation"`
}

// --- global metadata and search ---

// FeedbackEmojiChip is a selectable follow-up option shown under a feedback emoji.
type FeedbackEmojiChip struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Value string `json:"value"`
}

// FeedbackEmoji is one of the emoji choices offered on the case feedback form.
type FeedbackEmoji struct {
	ID              string              `json:"id"`
	Name            string              `json:"name"`
	Value           string              `json:"value"`
	UnselectedImage string              `json:"unselectedImage"`
	SelectedImage   string              `json:"selectedImage"`
	Chips           []FeedbackEmojiChip `json:"chips"`
}

// SystemMetadataResponse is the response for GET /metadata — system-wide
// reference data used across the frontend (not project- or case-scoped).
type SystemMetadataResponse struct {
	TimeZones      []ChoiceListItem     `json:"timeZones"`
	ProjectTypes   []ReferenceTableItem `json:"projectTypes"`
	FeedbackEmojis []FeedbackEmoji      `json:"feedbackEmojies"`
}

// GlobalSearchFilters holds the optional filter criteria for POST /search.
// Tables restricts which entity types are searched; valid values are
// "projects" and "cases" (both are searched when omitted).
type GlobalSearchFilters struct {
	SearchQuery string   `json:"searchQuery,omitempty"`
	Tables      []string `json:"tables,omitempty"`
}

// GlobalSearchSort specifies the sort field/order for POST /search.
type GlobalSearchSort struct {
	Field string `json:"field,omitempty"`
	Order string `json:"order,omitempty"`
}

// GlobalSearchRequest is the request body for POST /search. Every field is
// optional — an empty request body is valid and searches both tables with
// default pagination, matching the Ballerina reference.
type GlobalSearchRequest struct {
	Filters            *GlobalSearchFilters `json:"filters,omitempty"`
	SortBy             *GlobalSearchSort    `json:"sortBy,omitempty"`
	ProjectsPagination *Pagination          `json:"projectsPagination,omitempty"`
	CasesPagination    *Pagination          `json:"casesPagination,omitempty"`
}

// GlobalSearchProject is a project row in a global search result.
type GlobalSearchProject struct {
	ID                  string             `json:"id"`
	Name                string             `json:"name"`
	Description         *string            `json:"description"`
	Key                 string             `json:"key"`
	Type                ReferenceTableItem `json:"type"`
	CreatedOn           string             `json:"createdOn"`
	StartDate           *string            `json:"startDate"`
	EndDate             *string            `json:"endDate"`
	HasPdpSubscription  bool               `json:"hasPdpSubscription"`
	ClosureState        *string            `json:"closureState"`
	Account             ReferenceTableItem `json:"account"`
	ActiveChatsCount    int                `json:"activeChatsCount"`
	ActionRequiredCount int                `json:"actionRequiredCount"`
	OutstandingCount    int                `json:"outstandingCount"`
}

// GlobalSearchCase is a case row in a global search result.
type GlobalSearchCase struct {
	ID               string              `json:"id"`
	InternalID       string              `json:"internalId"`
	Number           string              `json:"number"`
	Title            *string             `json:"title"`
	Description      *string             `json:"description"`
	CreatedOn        string              `json:"createdOn"`
	CreatedBy        string              `json:"createdBy"`
	UpdatedOn        string              `json:"updatedOn"`
	Project          *ReferenceTableItem `json:"project"`
	CaseType         *ReferenceTableItem `json:"caseType"`
	State            *ChoiceListItem     `json:"state"`
	Severity         *ChoiceListItem     `json:"severity"`
	AssignedEngineer *ReferenceTableItem `json:"assignedEngineer"`
	Account          ReferenceTableItem  `json:"account"`
}

// GlobalSearchResponse is the response for POST /search.
type GlobalSearchResponse struct {
	Query         string                `json:"query"`
	ProjectsTotal int                   `json:"projectsTotal"`
	CasesTotal    int                   `json:"casesTotal"`
	Projects      []GlobalSearchProject `json:"projects"`
	Cases         []GlobalSearchCase    `json:"cases"`
}

// VulnerabilityMetaResponse is the response for GET /products/vulnerabilities/meta.
type VulnerabilityMetaResponse struct {
	Severities []ChoiceListItem `json:"severities"`
	// Products lists every distinct product name found in the vulnerability
	// data, each with its distinct versions, both sorted ascending. The values
	// are the exact strings the search filters match on, so any option is
	// guaranteed to be selectable. Always a JSON array, empty when the backing
	// data source has no such query.
	Products []VulnerabilityProductOption `json:"products"`
}

// VulnerabilityProductOption is one product name with the distinct versions
// the vulnerability data carries for it.
type VulnerabilityProductOption struct {
	Name     string   `json:"name"`
	Versions []string `json:"versions"`
}

// --- case feedback ---

// SubmitCaseFeedbackRequest is the request body for POST /cases/{id}/feedback.
type SubmitCaseFeedbackRequest struct {
	EmojiID           string   `json:"emojiId"`
	ChipIDs           []string `json:"chipIds,omitempty"`
	AdditionalComment *string  `json:"additionalComment,omitempty"`
}

// CaseFeedbackResult is the feedback record created by a submission.
type CaseFeedbackResult struct {
	ID           string `json:"id"`
	AssessmentID string `json:"assessmentId"`
	CaseID       string `json:"caseId"`
	CreatedBy    string `json:"createdBy"`
	CreatedOn    string `json:"createdOn"`
}

// SubmitCaseFeedbackResponse is the response for POST /cases/{id}/feedback.
type SubmitCaseFeedbackResponse struct {
	Message  string             `json:"message"`
	Feedback CaseFeedbackResult `json:"feedback"`
}

// CaseFeedbackEmojiRef is the emoji reference embedded in GET /cases/{id}/feedback.
type CaseFeedbackEmojiRef struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	SelectedImage string `json:"selectedImage"`
}

// CaseFeedback is the response for GET /cases/{id}/feedback.
type CaseEmojiFeedback struct {
	ID                string               `json:"id"`
	Emoji             CaseFeedbackEmojiRef `json:"emoji"`
	ChipIDs           []string             `json:"chips"`
	AssessmentID      string               `json:"assessmentId"`
	CreatedBy         string               `json:"createdBy"`
	CreatedOn         string               `json:"createdOn"`
	AdditionalComment *string              `json:"additionalComment"`
}

// --- deployed product metrics ---

// DeployedProductMetricsRequest is the request body for
// POST /deployed-products/{id}/metrics/search. All fields are required;
// StartDate/EndDate use YYYY-MM-DD format, must be strictly ordered, and must
// not span more than one year (see validateDateRange in the service layer).
type DeployedProductMetricsRequest struct {
	DeploymentID string `json:"deploymentId"`
	StartDate    string `json:"startDate"`
	EndDate      string `json:"endDate"`
}

// DeployedProductMetricsInstance is a single instance's contribution to a
// metrics chart entry.
type DeployedProductMetricsInstance struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Cores int    `json:"cores"`
}

// DeployedProductMetricsChartEntry is one date's worth of core-count data.
type DeployedProductMetricsChartEntry struct {
	Date          string                           `json:"date"`
	InstanceCount int                              `json:"instanceCount"`
	TotalCores    int                              `json:"totalCores"`
	MinCores      int                              `json:"minCores"`
	MaxCores      int                              `json:"maxCores"`
	AvgCores      float64                          `json:"avgCores"`
	Instances     []DeployedProductMetricsInstance `json:"instances"`
}

// DeployedProductMetricsDateRange is the queried date range echoed back in a summary.
type DeployedProductMetricsDateRange struct {
	Start string `json:"start"`
	End   string `json:"end"`
}

// DeployedProductInstanceCountStats is how many instances reported per day
// over the queried range: the lowest, highest and mean (rounded to a whole
// instance) of the chart's daily instanceCount values.
type DeployedProductInstanceCountStats struct {
	Min int `json:"min"`
	Max int `json:"max"`
	Avg int `json:"avg"`
}

// DeployedProductMetricsSummary is the summary statistics for a metrics query.
// The core figures are per instance per day, the same basis as the chart's
// avgCores series. InstanceCount is nil when no day has a reading.
type DeployedProductMetricsSummary struct {
	DateRange      DeployedProductMetricsDateRange    `json:"dateRange"`
	TotalInstances int                                `json:"totalInstances"`
	MinCores       *int                               `json:"minCores"`
	MaxCores       *int                               `json:"maxCores"`
	AvgCores       *float64                           `json:"avgCores"`
	InstanceCount  *DeployedProductInstanceCountStats `json:"instanceCount"`
}

// DeployedProductMetricsResponse is the response for
// POST /deployed-products/{id}/metrics/search.
type DeployedProductMetricsResponse struct {
	DeployedProduct ReferenceTableItem                 `json:"deployedProduct"`
	Summary         DeployedProductMetricsSummary      `json:"summary"`
	ChartData       []DeployedProductMetricsChartEntry `json:"chartData"`
}

// DeployedProductUsageCountsRequest is the request body for
// POST /deployed-products/{id}/metrics/usage-counts/search. Same shape and
// date-range validation as DeployedProductMetricsRequest.
type DeployedProductUsageCountsRequest struct {
	DeployedProductMetricsRequest
}

// UsageCountInstance is a single instance's contribution to a usage-count entry.
type UsageCountInstance struct {
	ID    string  `json:"id"`
	Name  string  `json:"name"`
	Value float64 `json:"value"`
}

// UsageCountEntry is one count type's aggregated value on a single date.
type UsageCountEntry struct {
	Value       float64              `json:"value"`
	Aggregation string               `json:"aggregation"`
	Instances   []UsageCountInstance `json:"instances"`
}

// DeployedProductUsageCountsChartEntry is one date's worth of usage-count
// data. Counts is keyed by count-type name — ServiceNow defines an open set
// of count types, not a fixed enum, so this stays a map rather than a struct.
type DeployedProductUsageCountsChartEntry struct {
	Date   string                     `json:"date"`
	Counts map[string]UsageCountEntry `json:"counts"`
}

// CountTypeAggregation is the summary statistics for a single count type over
// the queried date range. Min, Max and Avg are over single instance-day
// readings. Headline is the one number a portal shows for the count type, so
// no portal picks among them itself: Min or Avg when Aggregation names one of
// them, otherwise Max.
type CountTypeAggregation struct {
	Aggregation string  `json:"aggregation"`
	Min         float64 `json:"min"`
	Max         float64 `json:"max"`
	Avg         float64 `json:"avg"`
	Headline    float64 `json:"headline"`
}

// DeployedProductUsageCountsSummary is the summary statistics for a
// usage-counts query. CountTypes is keyed by count-type name, same rationale
// as DeployedProductUsageCountsChartEntry.Counts.
type DeployedProductUsageCountsSummary struct {
	DateRange  DeployedProductMetricsDateRange `json:"dateRange"`
	CountTypes map[string]CountTypeAggregation `json:"countTypes"`
}

// DeployedProductUsageCountsResponse is the response for
// POST /deployed-products/{id}/metrics/usage-counts/search.
type DeployedProductUsageCountsResponse struct {
	DeployedProduct ReferenceTableItem                     `json:"deployedProduct"`
	Summary         DeployedProductUsageCountsSummary      `json:"summary"`
	ChartData       []DeployedProductUsageCountsChartEntry `json:"chartData"`
}

// --- escalations ---

// EscalationAction identifies whether an escalation request escalates or
// de-escalates a case.
type EscalationAction string

const (
	EscalationActionEscalate   EscalationAction = "ESCALATE"
	EscalationActionDeescalate EscalationAction = "DEESCALATE"
)

// CreateEscalationRequest is the request body for POST /escalations. Action
// defaults to ESCALATE when omitted (matched case-insensitively); Reason is
// required when the (defaulted) action is ESCALATE.
type CreateEscalationRequest struct {
	CaseID string            `json:"caseId"`
	Reason *string           `json:"reason,omitempty"`
	Action *EscalationAction `json:"action,omitempty"`
}

// EscalationNotifiedUser is a user notified about an escalation.
type EscalationNotifiedUser struct {
	ID       string  `json:"id"`
	UserName string  `json:"userName"`
	Name     *string `json:"name"`
	Email    *string `json:"email"`
}

// CreatedEscalation holds the escalation details returned after creation.
// Unlike Escalation (search results), it has no UpdatedOn — the create
// response doesn't carry one, matching the Ballerina reference.
type CreatedEscalation struct {
	ID                 string                   `json:"id"`
	Case               ReferenceTableItem       `json:"case"`
	CurrentLevel       ChoiceListItem           `json:"currentLevel"`
	PreviousLevel      ChoiceListItem           `json:"previousLevel"`
	CreatedBy          string                   `json:"createdBy"`
	CreatedOn          string                   `json:"createdOn"`
	Reason             *string                  `json:"reason"`
	NotificationSentTo []EscalationNotifiedUser `json:"notificationSentTo"`
}

// CreateEscalationResponse is the response for POST /escalations.
type CreateEscalationResponse struct {
	Message    string            `json:"message"`
	Escalation CreatedEscalation `json:"escalation"`
}

// Escalation is a single escalation row in search results.
type Escalation struct {
	ID                 string                   `json:"id"`
	Case               ReferenceTableItem       `json:"case"`
	CurrentLevel       ChoiceListItem           `json:"currentLevel"`
	PreviousLevel      ChoiceListItem           `json:"previousLevel"`
	CreatedBy          string                   `json:"createdBy"`
	CreatedOn          string                   `json:"createdOn"`
	UpdatedOn          string                   `json:"updatedOn"`
	Reason             *string                  `json:"reason"`
	NotificationSentTo []EscalationNotifiedUser `json:"notificationSentTo"`
}

// SearchEscalationsFilters holds the optional filter criteria for POST /escalations/search.
type SearchEscalationsFilters struct {
	CaseIDs       []string `json:"caseIds,omitempty"`
	CurrentLevels []int    `json:"currentLevels,omitempty"`
}

// EscalationSortField enumerates the columns available for sorting escalation search results.
type EscalationSortField string

const (
	EscalationSortFieldCreatedOn EscalationSortField = "createdOn"
	EscalationSortFieldUpdatedOn EscalationSortField = "updatedOn"
)

// EscalationSortOrder controls the sort direction for escalation search results.
type EscalationSortOrder string

const (
	EscalationSortOrderAsc  EscalationSortOrder = "asc"
	EscalationSortOrderDesc EscalationSortOrder = "desc"
)

// EscalationSort specifies the sort field/order for POST /escalations/search.
type EscalationSort struct {
	Field EscalationSortField `json:"field"`
	Order EscalationSortOrder `json:"order"`
}

// SearchEscalationsRequest is the request body for POST /escalations/search.
type SearchEscalationsRequest struct {
	Filters    *SearchEscalationsFilters `json:"filters,omitempty"`
	SortBy     *EscalationSort           `json:"sortBy,omitempty"`
	Pagination Pagination                `json:"pagination"`
}

// SearchEscalationsResponse is the paginated result of an escalation search.
type SearchEscalationsResponse struct {
	Escalations []Escalation `json:"escalations"`
	Total       int          `json:"total"`
	Offset      int          `json:"offset"`
	Limit       int          `json:"limit"`
}

// CaseEscalationHistory is the response for GET /cases/{id}/escalations: a
// single case's full escalation history (newest first), who was notified of
// its current level, and the team leads who may de-escalate it.
type CaseEscalationHistory struct {
	Escalations []Escalation `json:"escalations"`
	Total       int          `json:"total"`
	// CurrentNotifiedUsers is the NotifiedUsers list of the most recent
	// record in Escalations (i.e. who was notified about the case's current
	// escalation level). Always present (an empty array, never omitted/null)
	// when the case has never been escalated.
	CurrentNotifiedUsers []EscalationNotifiedUser `json:"currentNotifiedUsers"`
	// TeamLeads are the leads of the case's account's CRE (ABT) team
	// (team_member role 'lead' on account.cre_team_id) -- the only internal
	// users who may de-escalate the case. Always present, an empty array when
	// the account has no CRE team, the team has no lead, or the data source
	// cannot resolve them.
	TeamLeads []EscalationNotifiedUser `json:"teamLeads"`
	// Deescalators are the active internal users an admin has named as
	// allowed to de-escalate any case (role case_deescalator), besides the
	// case's own team leads. Always present, an empty array when none is
	// named or the data source cannot resolve them.
	Deescalators []EscalationNotifiedUser `json:"deescalators"`
}

// --- case-grouped time cards ---

// CaseTimeCardBillingInfo is a billable/non-billable time breakdown.
type CaseTimeCardBillingInfo struct {
	TotalTime float64 `json:"totalTime"`
	Count     int     `json:"count"`
}

// CaseTimeCardCaseRef is the case reference embedded in a case time-card summary.
type CaseTimeCardCaseRef struct {
	ID        string     `json:"id"`
	Number    string     `json:"number"`
	Name      string     `json:"name"`
	UpdatedOn string     `json:"updatedOn"`
	Project   *EntityRef `json:"project"`
	// Audit fields the upstream supplies for the case behind a time-card
	// rollup. Nullable rather than empty-string per the optional-field
	// convention; UpdatedOn above predates it and is left as-is.
	CreatedOn *string `json:"createdOn"`
	CreatedBy *string `json:"createdBy"`
	UpdatedBy *string `json:"updatedBy"`
}

// CaseTimeCardSummary is the time-card rollup for a single case.
type CaseTimeCardSummary struct {
	Case        CaseTimeCardCaseRef     `json:"case"`
	TotalTime   float64                 `json:"totalTime"`
	TotalCount  int                     `json:"totalCount"`
	Billable    CaseTimeCardBillingInfo `json:"billable"`
	NonBillable CaseTimeCardBillingInfo `json:"nonBillable"`
}

// SearchCaseTimeCardsResponse is the response for POST /cases/time-cards/search
// — time cards grouped and rolled up by case, rather than the flat
// per-time-card rows POST /time-cards/search returns. Uses the same request
// type as that endpoint (SearchTimeCardsRequest) since the upstream SN
// payload shape is identical between the two.
type SearchCaseTimeCardsResponse struct {
	Cases  []CaseTimeCardSummary `json:"cases"`
	Total  int                   `json:"total"`
	Offset int                   `json:"offset"`
	Limit  int                   `json:"limit"`
}

// --- instances / metrics ---

// InstanceSearchFilters holds the optional filter criteria for
// POST /instances/search. ProjectIDs, DeploymentIDs, and DeployedProductIDs
// are mutually exclusive — at most one may be non-empty.
type InstanceSearchFilters struct {
	StartDate          *string  `json:"startDate,omitempty"`
	EndDate            *string  `json:"endDate,omitempty"`
	ProjectIDs         []string `json:"projectIds,omitempty"`
	DeploymentIDs      []string `json:"deploymentIds,omitempty"`
	DeployedProductIDs []string `json:"deployedProductIds,omitempty"`
}

// SearchInstancesRequest is the request body for POST /instances/search.
// Unlike the other 4 instance endpoints, Filters (including its dates) is
// entirely optional.
type SearchInstancesRequest struct {
	Filters    *InstanceSearchFilters `json:"filters,omitempty"`
	Pagination Pagination             `json:"pagination"`
}

// InstanceMetadata is the metadata block embedded in an Instance.
type InstanceMetadata struct {
	ID                 string         `json:"id"`
	CoreCount          *int           `json:"coreCount"`
	Updates            *int           `json:"updates"`
	JDKVersion         *string        `json:"jdkVersion"`
	DeploymentMetadata map[string]any `json:"deploymentMetadata"`
	CreatedOn          string         `json:"createdOn"`
	UpdatedOn          string         `json:"updatedOn"`
	CustomCreatedOn    *string        `json:"customCreatedOn"`
	CustomUpdatedOn    *string        `json:"customUpdatedOn"`
}

// Instance is a single instance row.
type Instance struct {
	ID              string              `json:"id"`
	Key             string              `json:"key"`
	Project         *ReferenceTableItem `json:"project"`
	Deployment      *ReferenceTableItem `json:"deployment"`
	Product         *ReferenceTableItem `json:"product"`
	DeployedProduct *ReferenceTableItem `json:"deployedProduct"`
	CreatedOn       string              `json:"createdOn"`
	UpdatedOn       string              `json:"updatedOn"`
	Metadata        *InstanceMetadata   `json:"metadata"`
}

// SearchInstancesResponse is the response for POST /instances/search.
type SearchInstancesResponse struct {
	Instances []Instance `json:"instances"`
	Total     int        `json:"total"`
	Offset    int        `json:"offset"`
	Limit     int        `json:"limit"`
}

// InstanceDateRangeFilters is the shared filter shape for
// POST /instances/metrics/search and POST /instances/usages/search.
// StartDate/EndDate are required; ProjectIDs, DeploymentIDs, and
// DeployedProductIDs are mutually exclusive — at most one may be non-empty.
type InstanceDateRangeFilters struct {
	StartDate          string   `json:"startDate"`
	EndDate            string   `json:"endDate"`
	ProjectIDs         []string `json:"projectIds,omitempty"`
	DeploymentIDs      []string `json:"deploymentIds,omitempty"`
	DeployedProductIDs []string `json:"deployedProductIds,omitempty"`
}

// InstanceMetricsRequest is the request body for POST /instances/metrics/search.
type InstanceMetricsRequest struct {
	Filters InstanceDateRangeFilters `json:"filters"`
}

// InstanceDataPoint is a single metric snapshot for an instance.
type InstanceDataPoint struct {
	Date               string         `json:"date"`
	CreatedOn          string         `json:"createdOn"`
	CoreCount          *int           `json:"coreCount"`
	JDKVersion         *string        `json:"jdkVersion"`
	Updates            *int           `json:"updates"`
	DeploymentMetadata map[string]any `json:"deploymentMetadata"`
}

// InstanceMetric is one instance's metric time series, ordered newest to oldest.
type InstanceMetric struct {
	InstanceID      string              `json:"instanceId"`
	InstanceKey     string              `json:"instanceKey"`
	Project         *ReferenceTableItem `json:"project"`
	Deployment      *ReferenceTableItem `json:"deployment"`
	Product         *ReferenceTableItem `json:"product"`
	DeployedProduct *ReferenceTableItem `json:"deployedProduct"`
	DataPoints      []InstanceDataPoint `json:"dataPoints"`
}

// InstanceMetricsResponse is the response for POST /instances/metrics/search.
type InstanceMetricsResponse struct {
	Metrics        []InstanceMetric `json:"metrics"`
	TotalInstances int              `json:"totalInstances"`
	StartDate      string           `json:"startDate"`
	EndDate        string           `json:"endDate"`
}

// InstanceUsageRequest is the request body for POST /instances/usages/search.
type InstanceUsageRequest struct {
	Filters InstanceDateRangeFilters `json:"filters"`
}

// InstanceSummary is one period's usage counts for an instance, keyed by an
// open set of count-type names (e.g. "TOTAL_USERS", "TRANSACTION_COUNT").
type InstanceSummary struct {
	Period string         `json:"period"`
	Counts map[string]int `json:"counts"`
}

// InstanceUsageEntry is one instance's usage time series.
type InstanceUsageEntry struct {
	InstanceID      string              `json:"instanceId"`
	InstanceKey     string              `json:"instanceKey"`
	Project         *ReferenceTableItem `json:"project"`
	Deployment      *ReferenceTableItem `json:"deployment"`
	Product         *ReferenceTableItem `json:"product"`
	DeployedProduct *ReferenceTableItem `json:"deployedProduct"`
	PeriodSummaries []InstanceSummary   `json:"periodSummaries"`
}

// InstanceUsageResponse is the response for POST /instances/usages/search.
type InstanceUsageResponse struct {
	Usages         []InstanceUsageEntry `json:"usages"`
	TotalInstances int                  `json:"totalInstances"`
	StartDate      string               `json:"startDate"`
	EndDate        string               `json:"endDate"`
}

// InstanceStatsFilters extends InstanceDateRangeFilters with an optional
// dataSource discriminator, used by the two .../stats/search endpoints only.
type InstanceStatsFilters struct {
	InstanceDateRangeFilters
	// DataSource filters by how the data point was recorded: 1 = API Call, 2 = File Upload.
	DataSource *int `json:"dataSource,omitempty"`
}

// InstanceMetricsStatsRequest is the request body for POST /instances/metrics/stats/search.
type InstanceMetricsStatsRequest struct {
	Filters InstanceStatsFilters `json:"filters"`
}

// InstanceMetricSummary is the current/min/max/avg summary for a
// metrics-stats query.
type InstanceMetricSummary struct {
	Current float64 `json:"current"`
	Min     float64 `json:"min"`
	Max     float64 `json:"max"`
	Avg     float64 `json:"avg"`
}

// InstanceMetricsStatsResponse is the response for
// POST /instances/metrics/stats/search. Stats is keyed by date, then by
// metric name (e.g. "TOTAL_CORES") — an open set defined by ServiceNow, not
// a fixed enum.
type InstanceMetricsStatsResponse struct {
	Stats     map[string]map[string]int `json:"stats"`
	Summary   InstanceMetricSummary     `json:"summary"`
	Total     int                       `json:"total"`
	StartDate string                    `json:"startDate"`
	EndDate   string                    `json:"endDate"`
}

// InstanceUsageStatsRequest is the request body for POST /instances/usages/stats/search.
type InstanceUsageStatsRequest struct {
	Filters InstanceStatsFilters `json:"filters"`
}

// InstanceUsageStatsResponse is the response for POST /instances/usages/stats/search.
// Stats is keyed by date, then by metric name, same rationale as
// InstanceMetricsStatsResponse.Stats.
type InstanceUsageStatsResponse struct {
	Stats     map[string]map[string]int `json:"stats"`
	Total     int                       `json:"total"`
	StartDate string                    `json:"startDate"`
	EndDate   string                    `json:"endDate"`
}

// EventPublishFailure is a durable record that a backend's publish to the
// event bus was never acknowledged by Event Hub — e.g. csm-portal-backend
// tried to publish a case.comment_added event and Event Hub didn't ack it.
// It replaces what used to be called event_outbox: that table existed to
// close a race between a caller's immediate-dispatch HTTP call to
// csm-notification-service and that service's own polling fallback, both of
// which could try to publish the same logical event. Neither exists anymore
// — csm-notification-service is a pure Kafka consumer now, with no HTTP
// ingest endpoint and no database client — so there is no contention here
// at all: exactly one writer (the publishing backend) ever creates or
// resolves a given row. This exists purely for visibility and manual
// remediation of a publish that never made it onto the bus, not as a queue
// anything polls.
//
// Unlike every other entity in this file, this has no ServiceNow equivalent
// — it is this service's own operational bookkeeping, not platform data. It
// is always backed by Postgres (see
// internal/db/postgres.go).
type EventPublishFailure struct {
	ID        string          `json:"id"`
	EventType string          `json:"eventType"`
	EntityID  string          `json:"entityId"`
	Payload   json.RawMessage `json:"payload"`
	// Error is the caller-supplied reason Event Hub didn't ack the publish
	// (e.g. a timeout or broker error message) — for a human triaging this
	// table, not machine-parsed by anything.
	Error      string     `json:"error"`
	CreatedOn  time.Time  `json:"createdOn"`
	ResolvedOn *time.Time `json:"resolvedOn,omitempty"`
}

// CreateEventPublishFailureRequest is the request body for
// POST /event-publish-failures.
type CreateEventPublishFailureRequest struct {
	EventType string          `json:"eventType"`
	EntityID  string          `json:"entityId"`
	Payload   json.RawMessage `json:"payload"`
	Error     string          `json:"error"`
}

// SearchEventPublishFailuresFilters holds the optional filter criteria for
// an event_publish_failures search. Resolved lets a caller ask for only the
// unresolved backlog (false) or only resolved history (true); omitted,
// every row matches regardless of resolution state.
type SearchEventPublishFailuresFilters struct {
	Resolved *bool `json:"resolved"`
}

// SearchEventPublishFailuresRequest is the input for
// POST /event-publish-failures/search. Results are ordered newest-first
// (createdOn descending) — this is an operator-triage view, not a work
// queue, so the most recent failures are what's usually relevant first.
type SearchEventPublishFailuresRequest struct {
	Pagination Pagination                        `json:"pagination"`
	Filters    SearchEventPublishFailuresFilters `json:"filters"`
}

// SearchEventPublishFailuresResponse is the paginated result of an
// event_publish_failures search.
type SearchEventPublishFailuresResponse struct {
	Failures []EventPublishFailure `json:"failures"`
	Total    int                   `json:"total"`
	Limit    int                   `json:"limit"`
	Offset   int                   `json:"offset"`
	HasMore  bool                  `json:"hasMore"`
}

// SLAStatus is one case-like work item's current standing against one SLA
// policy target (response/workaround/resolution), read live from the "sla"
// table ServiceNow's own SLA engine populates via sync — not a value this
// service computes or schedules itself. Replaces the old, hand-registered
// "sla_clocks" table (a stand-in built before real SLA data existed in
// Postgres, using a hardcoded severity->duration guess): see CLAUDE.md's
// "SLA status now reads the real sla table" section for the full history.
//
// ClockType is "response"/"workaround"/"resolution" — sla_policy.target
// lower-cased, kept as a plain string (not a fixed Go enum) so it stays the
// same wire vocabulary integrations/csm-notification-service's own
// clockType handling already expects.
type SLAStatus struct {
	CaseID string `json:"caseId"`
	// ID is this exact "sla" row's own primary key -- added so a caller
	// that remembers it (csm-notification-service's own Redis-held
	// ClockMeta) can later ask GetClockState for THIS SPECIFIC row again,
	// rather than "whichever row is most recently started" for (CaseID,
	// ClockType), which is ambiguous whenever two policies both have a
	// genuinely open clock on the same target at once -- see
	// SLAStatusRepository.GetClockState's own doc comment for the full
	// reasoning this closes.
	ID                     string  `json:"id,omitempty"`
	ClockType              string  `json:"clockType"`
	BusinessElapsedPercent float64 `json:"businessElapsedPercent"`
	// HasBreached mirrors sla.has_breached, ServiceNow's own verdict — not
	// re-derived from BusinessElapsedPercent here, even though the two agree
	// in every row checked so far (>=100% exactly where has_breached is
	// true): this field is what should be trusted if that ever changes.
	HasBreached bool `json:"hasBreached"`
	// IsPaused is sla.stage = 'PAUSED' (is_active stays true while paused —
	// see the "sla" table's own migration comment on the stage enum).
	IsPaused bool `json:"isPaused"`
	// StartedOn is sla.start_on — nullable because ServiceNow leaves it unset
	// on some real rows. No omitempty: absent must serialize as JSON null.
	StartedOn *time.Time `json:"startedOn"`
	// PausedOn is sla.paused_on — when the clock is CURRENTLY paused, the
	// instant that pause began; nil otherwise. Only ever non-nil alongside
	// IsPaused=true.
	PausedOn *time.Time `json:"pausedOn"`
	// PauseDurationSeconds is sla.pause_duration, the clock's total
	// accumulated time spent paused across every completed pause/resume
	// cycle so far (NOT including any currently-open pause — see PausedOn
	// for that) — whole seconds, not an ISO-8601 duration: a plain integer
	// needs no parsing. On a row this service's own SLA engine registered, this is
	// written by SLAEngineRepository.SetPaused, accumulated on every
	// resume; an externally-synced row carries whatever the sync writes. 0
	// for a clock
	// that has never been paused, not absent — this is what lets a caller
	// tell "never paused" (0) apart from "paused right now"
	// (IsPaused=true, PausedOn set) without a third state.
	PauseDurationSeconds int64 `json:"pauseDurationSeconds"`
	// BusinessPauseDurationSeconds is sla.business_pause_duration, the part of
	// PauseDurationSeconds that falls on business days: for a 'WSO2 Business
	// days' clock it is what a consumer adds to the policy duration to find the
	// real due instant (the flat total also counts weekends, which the business
	// arithmetic already skips). 0 for any other schedule, and for a clock never
	// paused.
	BusinessPauseDurationSeconds int64 `json:"businessPauseDurationSeconds"`
	// DurationSeconds is the resolved policy's own duration in whole
	// seconds (sla.duration) — added so csm-notification-service's SLA
	// breach engine can schedule its own tier checkpoints directly from
	// each clock's real, resolved policy at reconciliation time, with no
	// static duration table of its own left to consult (GET
	// /sla-duration-policy was removed — see entity-service's own
	// CLAUDE.md). 0 when the row has no duration recorded.
	DurationSeconds int64 `json:"durationSeconds"`
	// Schedule is the bound policy's own sla_policy.schedule value verbatim
	// (e.g. "WSO2 Business days", "24 x 7", or "" when the policy sets
	// none) — added so csm-notification-service can schedule its own tier/
	// breach wake-ups with the same business-day-aware due-instant
	// calculation this service's own engine uses (internal/businessdays)
	// instead of flat wall-clock Add(duration) math for a non-24x7 clock.
	// Every value other than "WSO2 Business days" is treated as plain 24x7
	// flat time by every reader of this field, same as this service's own
	// businessDayElapsedSnapshot does -- see slaScheduleWSO2BusinessDays's
	// own doc comment in internal/repository/sla_engine_repo.go.
	Schedule string `json:"schedule"`
	// The eight fields below are the same display-only shape SLAClock's
	// retired display fields carried, still populated live off the case's
	// current data (not a point-in-time snapshot, unlike the old design) —
	// see SearchSLAStatusResponse's own doc comment for why csm-notification-service
	// still needs them supplied here rather than looking them up itself.
	CaseNumber string `json:"caseNumber,omitempty"`
	WSO2CaseID string `json:"wso2CaseId,omitempty"`
	CaseTitle  string `json:"caseTitle,omitempty"`
	CaseType   string `json:"caseType,omitempty"`
	// EngagementType mirrors CaseCreatedPayload.EngagementType's own
	// convention (engagement.engagement_type, lowercased, e.g. "migration";
	// "" for every non-engagement case-like type) -- exists so
	// csm-notification-service's startup reconciliation (Engine.Reconcile,
	// GetActiveCSMSLAClocks) can rebuild a clock's Redis-held EngagementType
	// from this same durable source instead of silently dropping it to ""
	// on every restart, the identical reasoning CaseType itself already has
	// here.
	EngagementType string `json:"engagementType,omitempty"`
	Product        string `json:"product,omitempty"`
	// Team is the case's account's CRE team display name (account.cre_team_id
	// joined to "group") -- "" when the case has no account, or the account
	// has no CRE team assigned.
	Team     string `json:"team,omitempty"`
	Priority string `json:"priority,omitempty"`
	State    string `json:"state,omitempty"`
	// ProjectOnboardingStatus/IsEvaluationAccount exist purely for
	// csm-notification-service's own SLA breach-alert Chat-audience
	// routing, the same team/onboarding/evaluation facts case.created's own
	// Chat alert uses (see that payload's own doc comment on the
	// csm-notification-service side). ProjectOnboardingStatus is the
	// case's project.onboarding_status raw enum label (e.g. "IN_PROGRESS"),
	// "" when the case has no project or the column is unset.
	// IsEvaluationAccount is true when the project's project_type is
	// "Evaluation Subscription" (matched by project_type.name, not a
	// hardcoded id -- see evaluationSubscriptionProjectTypeName's own doc
	// comment). Both are best-effort display/routing enrichment, not part
	// of the SLA clock itself.
	ProjectOnboardingStatus string `json:"projectOnboardingStatus,omitempty"`
	IsEvaluationAccount     bool   `json:"isEvaluationAccount,omitempty"`
	// AssigneeName/AssigneeEmail/TeamEmail/TeamLeadName exist purely for
	// csm-notification-service's own SLA breach-alert EMAIL reaction (the
	// Chat alert above needs none of these) -- one email to the case's
	// assigned engineer, one to the case's team email group, both
	// addressed by these fields. AssigneeName/AssigneeEmail resolve
	// work_item.assigned_to_id the same way GetCaseByID's own
	// AssignedEngineer join does; "" when the case has no assignee.
	// TeamEmail is NOT the "group" row Team's own display name comes from
	// (account.cre_team_id -> "group") -- it is team.group_email, on the
	// team row with the SAME id (team.id and "group".id coincide for a
	// properly-synced CRE team -- see TeamLeadName's own doc comment
	// below), since "group".group_email and team.group_email are two
	// different, independently-synced values for the same team and
	// team.group_email is the one other proven code (TeamGroupEmails,
	// migration_case_report_repo.go) already relies on. "" when the case
	// has no account, the account has no CRE team, or that team has no
	// group_email set. TeamLeadName does NOT come from that same "group"
	// row at all either -- "group".manager_id is an unrelated field (a real,
	// reported bug: an earlier version of this resolved TeamLeadName from
	// it, which for most teams simply isn't set, and for any team where it
	// is set names the wrong person). The real team lead is
	// team_member.role = 'lead' on the team whose id is
	// account.cre_team_id -- the identical join CaseTeamLeads already uses
	// for the escalation ladder's own team-lead notifications
	// (escalation_repo.go), just picking one (oldest membership first) for
	// this single-string field, since a team can genuinely have more than
	// one lead (team_member.role has no uniqueness constraint for 'lead',
	// unlike the one-per-team 'americas_team_lead' role). All four are
	// best-effort display/routing enrichment, not part of the SLA clock
	// itself.
	AssigneeName  string `json:"assigneeName,omitempty"`
	AssigneeEmail string `json:"assigneeEmail,omitempty"`
	TeamEmail     string `json:"teamEmail,omitempty"`
	TeamLeadName  string `json:"teamLeadName,omitempty"`
}

// SearchSLAStatusResponse is the response for GET /sla-status — every
// currently-active (sla.is_active = true) clock across every case-like work
// item, paginated. An earlier design had integrations/csm-notification-service
// poll this continuously and diff BusinessElapsedPercent against what it
// already alerted on — abandoned (see that repo's own internal/slaengine/
// client.go doc comment: a single page measured 6-34+ seconds against real
// data, reliably tripping the gateway timeout) in favor of a Redis-based
// engine that tracks and alerts on its own, reacting to case.* events
// instead of polling this endpoint at all. That engine does still call this
// endpoint once, at process startup, with ?source=csm — a reconciliation
// pass that rebuilds its own Redis state from this durable record if Redis
// was ever wiped (see this field's own `source` query param doc comment).
// This service still has no scheduling of its own: the "sla" row this reads
// already reflects ServiceNow's own SLA computation for a source=SERVICENOW
// row, pauses included, with no separate due-date arithmetic of its own to
// get out of sync; a source=CSM row is this service's own CSM-native engine
// writing the same shape (see that engine's own CLAUDE.md section).
type SearchSLAStatusResponse struct {
	Statuses []SLAStatus `json:"statuses"`
	Total    int         `json:"total"`
	Limit    int         `json:"limit"`
	Offset   int         `json:"offset"`
}

// SLA elapsed-percentage bucket keys -- GET /sla-status's own elapsedBucket
// query param, and SLAStatusFilters.ElapsedBucket's accepted values. Fixed,
// named ranges rather than an open gte/lte pair (unlike the unrelated,
// generic taskSLABusinessElapsedPercent case-search filter in
// internal/service/sla_filters.go): the CSM Portal's SLA Engine admin table
// offers exactly these eleven buckets, not an arbitrary range. Ten percent
// wide each (0-10, 10-20, ... 90-100), plus a final open-ended "over100" for
// an already-breached clock whose elapsed time keeps climbing past its own
// duration -- replaced the original four coarser buckets (under50/50to75/
// 75to100/over100) at explicit request for finer-grained filtering. Each
// bucket's own lower bound is inclusive, its upper bound exclusive, except
// the final 90to100 bucket (inclusive of exactly 100%) and over100 (strictly
// greater than 100%) -- same boundary convention the original four buckets
// already used, just applied at every ten-point step instead of only three.
const (
	SLAElapsedBucketUnder10 = "under10"
	SLAElapsedBucket10To20  = "10to20"
	SLAElapsedBucket20To30  = "20to30"
	SLAElapsedBucket30To40  = "30to40"
	SLAElapsedBucket40To50  = "40to50"
	SLAElapsedBucket50To60  = "50to60"
	SLAElapsedBucket60To70  = "60to70"
	SLAElapsedBucket70To80  = "70to80"
	SLAElapsedBucket80To90  = "80to90"
	SLAElapsedBucket90To100 = "90to100"
	SLAElapsedBucketOver100 = "over100"
)

// SLA status/stage filter keys -- GET /sla-status's own status query param,
// and SLAStatusFilters.Stage's accepted values. Named after the same three
// states the CSM Portal's SLA Engine table already renders as status chips
// (scanSLAStatus's own IsPaused/HasBreached fields) rather than the raw
// sla_stage_enum label: a clock can be IsPaused AND HasBreached at once (a
// clock paused after its own wall-clock time ran out), which the UI already
// shows as both chips together -- StatusPaused/StatusBreached are therefore
// not mutually exclusive filter matches against the same row, same as the
// chips aren't mutually exclusive display states.
const (
	SLAStatusInProgress = "in_progress"
	SLAStatusPaused     = "paused"
	SLAStatusBreached   = "breached"
)

// SLAStatusFilters narrows GET /sla-status's result set for the CSM Portal's
// SLA Engine admin table. Every field's zero value ("") means "don't filter
// on this" -- a caller passing none of them gets exactly
// SearchActiveSLAStatuses' previous, unfiltered behavior, so this is purely
// additive for every existing caller (csm-notification-service's own
// startup reconciliation included).
type SLAStatusFilters struct {
	// Severity is one of CaseSeverity's own values (catastrophic/critical/
	// high/medium/low) -- a case-like row whose type carries no severity at
	// all (service_request/announcement) never matches a non-empty value.
	Severity CaseSeverity
	// CaseType is one of the five case-like work_item_type_enum labels,
	// uppercase (CASE/ENGAGEMENT/SERVICE_REQUEST/SECURITY_REPORT_ANALYSIS/
	// ANNOUNCEMENT).
	CaseType string
	// Search matches ONLY the case's own id (exact), number, or WSO2 case id
	// (both substring, case-insensitive) -- deliberately never title,
	// product, or any other field: this is a case-identity lookup, not a
	// general-purpose search box.
	Search string
	// ElapsedBucket is one of the SLAElapsedBucket* constants above, or ""
	// for no bucket filter. Applied AFTER the same business-day correction
	// scanSLAStatus already applies to BusinessElapsedPercent -- see
	// SLAStatusRepository.SearchActiveSLAStatuses's own doc comment for why
	// this can't be a plain SQL WHERE/HAVING clause.
	ElapsedBucket string
	// Stage is one of the SLAStatus* constants above, or "" for no status
	// filter. Matched against IsPaused/HasBreached, not the raw sla_stage_enum
	// column, for the same reason ElapsedBucket isn't matched against the
	// raw business_elapsed_percentage column -- see SearchActiveSLAStatuses'
	// own doc comment.
	Stage string
}

// SLAClockState is GET /sla-status/clock-state's response — the full,
// current state of exactly one (work item, clock target) "sla" row,
// regardless of whether it is currently "active" (unlike SLAStatus/
// SearchSLAStatusResponse, which only ever lists active rows at all).
// Added for csm-notification-service's own pre-alert verification: its
// Redis-held completion state for a clock can fall out of sync with this
// service's own durable record (see repository.SLAStatusRepository.
// GetClockState's own doc comment for the full reasoning), and an
// active-only list can't tell "this clock genuinely, cleanly finished" apart
// from "this clock was never registered here at all" or "a newer
// incarnation of this clock now exists" — both of which also come back as
// "not in the active list." This type carries enough to make all three
// distinguishable: Found (a row exists at all), IsActive/Stage/HasBreached
// (its current disposition), and StartedOn (the clock's own start instant,
// compared against csm-notification-service's own Redis-held value to tell
// one incarnation of a clock apart from another after a severity revision).
type SLAClockState struct {
	// Found is false, with every other field at its zero value, when no
	// "sla" row exists at all for the requested (work item, target, source).
	Found bool `json:"found"`
	// ID is this exact "sla" row's own primary key, the same column
	// SLAStatus.ID exposes -- a caller that already knows which specific
	// row it means (via GetClockState's own slaID parameter) gets it back
	// unchanged here; a caller that let this method pick "whichever row
	// is most recently started" gets whichever row that turned out to be,
	// so it can remember it for next time.
	ID          string     `json:"id,omitempty"`
	IsActive    bool       `json:"isActive"`
	Stage       string     `json:"stage"`
	HasBreached bool       `json:"hasBreached"`
	StartedOn   *time.Time `json:"startedOn"`
	// PausedOn/PauseDurationSeconds mirror SLAStatus's own fields of the
	// same name — see that type's doc comments. Added so a caller that
	// needs to rebuild its own notion of elapsed/remaining time from this
	// one row (csm-notification-service's own Redis-down recovery path,
	// Engine.Reconcile) has the accumulated pause total available without
	// a second round trip to GET /sla-status.
	PausedOn             *time.Time `json:"pausedOn"`
	PauseDurationSeconds int64      `json:"pauseDurationSeconds"`
	// IsPaused is Stage == "PAUSED", spelled out as its own bool (mirroring
	// SLAStatus.IsPaused) so a caller doesn't have to string-compare Stage
	// itself — added so csm-notification-service's own ApplyStateEffects can
	// derive a clock's real pause status from here instead of guessing it
	// from a hardcoded list of case states, which disagreed with the real,
	// per-policy pause_condition the condition-driven SLA engine
	// (internal/slacondition) now evaluates: not every policy pauses on the
	// identical set of states.
	IsPaused bool `json:"isPaused"`
	// BusinessElapsedPercent mirrors SLAStatus.BusinessElapsedPercent (same
	// name, same uncapped-past-100 convention, not capped/rounded). For a
	// still-running (IN_PROGRESS/BREACHED) clock backed by a 'WSO2 Business
	// days' policy, this is computed fresh, live, through
	// internal/businessdays — not read off sla_live's own stored/view
	// value, which has no business-day calendar of its own and would
	// otherwise show flat wall-clock time (see
	// repository.SLAStatusRepository.GetClockState's own doc comment).
	// Every other case (24x7, or PAUSED/terminal regardless of schedule)
	// reads sla_live's own live_elapsed_percentage directly, which is
	// already correct for those.
	BusinessElapsedPercent float64 `json:"businessElapsedPercent"`
	// DurationSeconds is the resolved policy's own duration in whole
	// seconds (sla.duration) — added so a caller can schedule its own tier
	// checkpoints directly from this clock's real, resolved policy, per
	// clock, rather than a flat severity-keyed table (see
	// SLADurationPolicyItem's own doc comment for the bulk-fetch
	// equivalent, SLAStatus.DurationSeconds). 0 when the row has no
	// duration recorded.
	DurationSeconds int64 `json:"durationSeconds"`
	// Schedule mirrors SLAStatus.Schedule -- see that field's own doc
	// comment for the full reasoning (business-day-aware wake-up
	// scheduling on the consumer side).
	Schedule string `json:"schedule"`
	// BusinessPauseDurationSeconds is sla.business_pause_duration -- the
	// clock's total business-hours-aware pause time accumulated across
	// every completed pause/resume cycle so far, distinct from
	// PauseDurationSeconds' own flat wall-clock total. A caller correcting
	// a business-day clock's own wake-up schedule after a resume (see
	// csm-notification-service's own Engine.resumeShift) needs THIS value,
	// not PauseDurationSeconds, to recompute the real due instant via
	// businessdays.AddBusinessDuration -- shifting by the flat pause
	// duration instead produced wake times off by as much as the number of
	// weekends/holidays the pause spanned. Always 0 for a 24x7-scheduled
	// clock (nothing ever writes this column for one).
	BusinessPauseDurationSeconds int64 `json:"businessPauseDurationSeconds"`
	// AssigneeName/AssigneeEmail/TeamEmail/TeamLeadName mirror SLAStatus's
	// own fields of the same name and the SAME resolution -- see that
	// type's own doc comment, in particular for why TeamLeadName is NOT
	// the account's CRE "group" row's own manager_id (a real, fixed bug)
	// but team_member.role = 'lead' on the team whose id is
	// account.cre_team_id, the same join CaseTeamLeads already uses.
	// Added so csm-notification-service's SLA breach email reaction can
	// read all four from the exact same read it already makes right
	// before sending a breach alert (GetClockState, for its own
	// stale-alert suppression check) rather than needing a second round
	// trip to GET /sla-status. "" when not resolvable (no assignee, no
	// team, or the team has no group_email/lead set) -- same as
	// SLAStatus's own posture.
	AssigneeName  string `json:"assigneeName,omitempty"`
	AssigneeEmail string `json:"assigneeEmail,omitempty"`
	TeamEmail     string `json:"teamEmail,omitempty"`
	TeamLeadName  string `json:"teamLeadName,omitempty"`
	// ProjectOnboardingStatus/IsEvaluationAccount mirror SLAStatus's own
	// fields of the same name and the same resolution (project.onboarding_status,
	// project_type.name = "Evaluation Subscription") -- added so
	// csm-notification-service's SLA breach Chat-alert routing can read real
	// team/onboarding/evaluation facts from this same call (GetClockState,
	// made right before sending a breach alert) instead of the hardcoded
	// false/"" it used to pass to chataudience.Resolve, now that
	// case.created no longer carries either fact itself.
	ProjectOnboardingStatus string `json:"projectOnboardingStatus,omitempty"`
	IsEvaluationAccount     bool   `json:"isEvaluationAccount,omitempty"`
	// OnboardingTeamEmail is the Customer Onboarding team's own group_email
	// (team.key = "customer_onboarding_team"), populated only when
	// ProjectOnboardingStatus is IN_PROGRESS/NOT_STARTED -- "" otherwise,
	// including when that team has no group_email configured. TeamEmail
	// above is always the case's real CRE team, never swapped for this one
	// -- csm-notification-service's breach email is meant to reach BOTH
	// inboxes for an onboarding-stage case (the team actually working the
	// case, and whoever is running the onboarding), not one in place of the
	// other, so it sends to TeamEmail and OnboardingTeamEmail together
	// rather than this service picking one.
	OnboardingTeamEmail string `json:"onboardingTeamEmail,omitempty"`
	// AssignmentGroupName is an incident's assignment group as it is now
	// (empty for every other work item type): csm-notification-service routes
	// an incident's SLA alert by it, so a reassigned incident alerts its new
	// group, whose group_email/manager TeamEmail/TeamLeadName already carry.
	AssignmentGroupName string `json:"assignmentGroupName,omitempty"`
	// AssignmentGroupTeamKey is the key of the team whose id the incident's
	// current assignment group has (empty when none, and for every other
	// type): a specialist handoff escalates an incident to its SME team's
	// group, which shares that team's id (EnsureTeamGroups), so an incident
	// escalated to an SME team names that team here.
	AssignmentGroupTeamKey string `json:"assignmentGroupTeamKey,omitempty"`
	// ABTTeam and NoABT route the clock's ABT case alert SLA cards, as on
	// case events: the CRE team (ABT) name of the account (the project's, else
	// the work item's), "" when unknown or none; NoABT only when that account
	// was found and has no CRE team.
	ABTTeam string `json:"abtTeam,omitempty"`
	NoABT   bool   `json:"noAbt,omitempty"`
}

// SLADurationPolicyItem is one (severity, clockType) duration row, computed
// live from the real, decoded sla_policy table (see
// service.SLADurationPolicyService's own doc comment for exactly how) —
// not a static reference table any more (the one that used to back this,
// sla_duration_policy, migration 0192, was dropped by migration 0261 once
// this endpoint stopped reading it). integrations/csm-notification-service's
// internal/paging rung-escalation email fetches the full set once at
// startup to display each case's own "response SLA remaining time" — the
// one remaining live consumer of this endpoint.
//
// Severity is the same uppercase English word every case.* event's own
// Priority field already carries (e.g. "CATASTROPHIC") — not the raw
// case_severity_enum label ("S0") sla_policy itself stores — so a consumer
// can match this response directly against a case.created payload's
// Priority with no translation of its own.
type SLADurationPolicyItem struct {
	Severity string `json:"severity"`
	// ClockType is "response" / "workaround" / "resolution" — matches
	// sla_policy.target's own lower-cased vocabulary (see SLAStatus.ClockType
	// above), so a consumer already matching on that string needs no second
	// vocabulary for this endpoint.
	ClockType string `json:"clockType"`
	// DurationSeconds is the resolved policy's duration in whole seconds —
	// not a formatted string (contrast TaskSlaDefinitionDetail.Duration
	// above) and not an ISO-8601 duration, since the one real consumer
	// (csm-notification-service) only ever needs to feed this straight into
	// a time.Duration, and a plain integer needs no parsing to get there.
	DurationSeconds int64 `json:"durationSeconds"`
}

// SLADurationPolicyResponse is the response for GET /sla-duration-policy —
// one row per (severity, clockType) pair a real sla_policy condition
// currently resolves for a plain, brand-new case at that severity,
// unpaginated (at most 15 rows: 5 severities × up to 3 clock types each).
type SLADurationPolicyResponse struct {
	Policies []SLADurationPolicyItem `json:"policies"`
}

// AnnouncementRequestState is the lifecycle state of an announcement_requests
// row. Like SLAClock and EventPublishFailure, this entity has no ServiceNow
// equivalent and is always backed by Postgres.
//
//	draft             Editable. May have a recorded dry run (see
//	                   AnnouncementRequest.DryRunCaseID) but nothing has been
//	                   sent for approval yet.
//	pending_approval  Content locked; ResolvedProjectIDs is frozen (taken at
//	                   the moment of submission — not re-resolved later).
//	                   Approval itself happens entirely outside this
//	                   service, over email; this state only means "waiting
//	                   for that reply." Editing while in this state reverts
//	                   to draft (see AnnouncementRequestService.Update) —
//	                   the content is out for real review, so a silent
//	                   change under the reviewer isn't safe.
//	approved          A human has said yes over email and whoever is
//	                   working the request called Approve. Unlike
//	                   pending_approval, editing here does NOT revert state
//	                   — subject/description may still be tweaked in place
//	                   (the frozen ResolvedProjectIDs snapshot never
//	                   changes) since the decision has already been made.
//	published         MarkPublished has been called. This service never
//	                   creates the real per-project cases itself — that
//	                   fan-out is the caller's job, unchanged from before
//	                   this entity existed. This state only records that it
//	                   happened, by whom, and when.
type AnnouncementRequestState string

const (
	AnnouncementRequestStateDraft           AnnouncementRequestState = "draft"
	AnnouncementRequestStatePendingApproval AnnouncementRequestState = "pending_approval"
	AnnouncementRequestStateApproved        AnnouncementRequestState = "approved"
	AnnouncementRequestStatePublished       AnnouncementRequestState = "published"
)

// AnnouncementRequestKind distinguishes which of the two announcement create
// flows an announcement_requests row backs — the audience is resolved
// completely differently for each (see AnnouncementRequest.AudienceDefinition),
// but the state machine and every other field is shared.
type AnnouncementRequestKind string

const (
	AnnouncementRequestKindCustomer AnnouncementRequestKind = "customer"
	AnnouncementRequestKindEOL      AnnouncementRequestKind = "eol"
)

// AnnouncementRequest is a draft, in-review, or approved announcement that
// has not yet been published. It exists purely to carry an announcement
// through draft -> pending_approval -> approved -> published while the real
// approval decision happens over email, outside this service entirely (see
// AnnouncementRequestState's own doc comment for the full state machine).
//
// AudienceDefinition is whichever shape the caller's own create form
// already builds — {scope, excludeCloudTypes, excludeClosedStates,
// projectIds} for the customer flow, {productId, productVersionId} for EOL
// — stored opaquely (this service does not interpret it) so a draft can be
// re-opened and re-edited without re-deriving anything. ResolvedProjectIDs
// is a *different* thing: the actual resolved project id list, computed and
// frozen by the caller (with whatever exclusions it applies) at the moment
// of Submit — never re-resolved later, since that's the version the
// dry-run link and the approval email actually describe.
type AnnouncementRequest struct {
	ID                     string                   `json:"id"`
	Kind                   AnnouncementRequestKind  `json:"kind"`
	State                  AnnouncementRequestState `json:"state"`
	Subject                string                   `json:"subject"`
	Description            string                   `json:"description"`
	IsSecurityAnnouncement bool                     `json:"isSecurityAnnouncement"`
	AudienceDefinition     json.RawMessage          `json:"audienceDefinition"`
	// ResolvedProjectIDs and ResolvedProjectCount are nil/unset until Submit
	// has been called — see the struct's own doc comment.
	ResolvedProjectIDs   []string   `json:"resolvedProjectIds,omitempty"`
	ResolvedProjectCount *int       `json:"resolvedProjectCount,omitempty"`
	DryRunCaseID         *string    `json:"dryRunCaseId,omitempty"`
	DryRunAt             *time.Time `json:"dryRunAt,omitempty"`
	DryRunBy             *string    `json:"dryRunBy,omitempty"`
	CreatedBy            string     `json:"createdBy"`
	// CreatedByEmail/SubmittedByEmail/ApprovedByEmail/PublishedByEmail are
	// display-only companions to their own *By id field (the IdP's stable
	// per-account "userid", opaque and not human-readable — see
	// csm-portal-backend's middleware.UserInfo.UserID) — captured from that
	// same actor's resolved email at the moment of each action, purely so
	// the portal can show something readable instead of that raw id. The
	// *By field itself remains the actual identity used for every
	// creator-only check (Publish/AddUpdate) and must never be replaced by
	// email — an address can change ownership or get reused in a way a
	// stable account id can't. Nil for any row written before this field
	// existed, or if the caller didn't supply one.
	CreatedByEmail   *string    `json:"createdByEmail,omitempty"`
	CreatedAt        time.Time  `json:"createdAt"`
	UpdatedAt        time.Time  `json:"updatedAt"`
	SubmittedBy      *string    `json:"submittedBy,omitempty"`
	SubmittedByEmail *string    `json:"submittedByEmail,omitempty"`
	SubmittedAt      *time.Time `json:"submittedAt,omitempty"`
	ApprovedBy       *string    `json:"approvedBy,omitempty"`
	ApprovedByEmail  *string    `json:"approvedByEmail,omitempty"`
	ApprovedAt       *time.Time `json:"approvedAt,omitempty"`
	PublishedBy      *string    `json:"publishedBy,omitempty"`
	PublishedByEmail *string    `json:"publishedByEmail,omitempty"`
	PublishedAt      *time.Time `json:"publishedAt,omitempty"`
	// PublishedCaseIDs is nil/unset until MarkPublished — the real case id
	// created for each project in ResolvedProjectIDs, self-reported by the
	// same creator-only caller MarkPublished restricts this transition to
	// (see that method's own doc comment). This is what lets a later update
	// (see AnnouncementRequestUpdate) target the exact cases this
	// announcement actually created, instead of re-deriving them.
	PublishedCaseIDs []string `json:"publishedCaseIds,omitempty"`
	// DueOn is set once, automatically, by Submit (now + one month) — purely
	// informational display in this slice, never enforced or acted on by
	// this service. Nil for any row that hasn't been submitted yet.
	DueOn *time.Time `json:"dueOn,omitempty"`
	// ScheduledFor is set/cleared only via Schedule, never by Update — when
	// non-nil and this row is approved, operations/csm-scheduled-tasks'
	// "publish_scheduled_announcements" sub-cron publishes it automatically
	// once this time arrives, exactly as if a human had clicked Publish.
	// Left as-is after MarkPublished (a harmless historical value — the
	// ReadyForScheduledPublish search filter already excludes anything not
	// approved).
	ScheduledFor *time.Time `json:"scheduledFor,omitempty"`
}

// CreateAnnouncementRequestRequest creates a new announcement_requests row
// in state draft. CreatedBy is the caller-resolved actor id — this service
// is called server-to-server (by csm-portal-backend, which is the one that
// actually authenticates the browser user), so unlike the CSM-native
// entities reachable directly from a browser (cases, comments, attachments),
// there is no token to resolve an actor from here; the caller supplies it
// directly, the same convention SLAClock/ScheduledTaskRun/EventPublishFailure
// already established for this class of entity.
type CreateAnnouncementRequestRequest struct {
	Kind                   AnnouncementRequestKind `json:"kind"`
	Subject                string                  `json:"subject"`
	Description            string                  `json:"description"`
	IsSecurityAnnouncement bool                    `json:"isSecurityAnnouncement"`
	AudienceDefinition     json.RawMessage         `json:"audienceDefinition"`
	CreatedBy              string                  `json:"createdBy"`
	// CreatedByEmail is optional — see AnnouncementRequest.CreatedByEmail's
	// own doc comment for what it's for. A caller that can't resolve one
	// (or an older caller not yet updated for this field) simply leaves it
	// empty; CreatedBy remains the real, required identity.
	CreatedByEmail string `json:"createdByEmail,omitempty"`
}

// UpdateAnnouncementRequestRequest edits an announcement_requests row's own
// content. Every field is optional — only non-nil fields are applied. What
// actually happens depends entirely on the row's *current* state when this
// arrives (see AnnouncementRequestService.Update's own doc comment); the
// caller does not choose the behavior, the current state does.
type UpdateAnnouncementRequestRequest struct {
	Subject                *string         `json:"subject,omitempty"`
	Description            *string         `json:"description,omitempty"`
	IsSecurityAnnouncement *bool           `json:"isSecurityAnnouncement,omitempty"`
	AudienceDefinition     json.RawMessage `json:"audienceDefinition,omitempty"`
	// ActorID is who performed this edit — recorded nowhere on the row
	// itself today (there's no "last edited by" field), but required so a
	// future audit addition doesn't need a wire-contract change, and so a
	// pending_approval -> draft revert (see Update's doc comment) has a
	// consistent actor-required shape with every other transition below.
	ActorID string `json:"actorId"`
}

// ScheduleAnnouncementRequestRequest sets or clears an approved request's
// automatic-publish time — a dedicated action endpoint, not folded into the
// generic Update, so it never interacts with that method's own
// state-branching logic (see AnnouncementRequestService.Update's doc
// comment). ScheduledFor nil unambiguously means "clear the schedule" here,
// since setting/clearing that one field is this endpoint's entire job —
// unlike Update, where nil already means "leave unchanged" for every field.
type ScheduleAnnouncementRequestRequest struct {
	ScheduledFor *time.Time `json:"scheduledFor"`
	ActorID      string     `json:"actorId"`
	ActorEmail   string     `json:"actorEmail,omitempty"`
}

// RecordAnnouncementDryRunRequest records that a dry run has been completed
// for this request — CaseID is the real case id the caller's own dry-run
// mechanism already created (this service does not create it, does not
// validate that it exists, and does not know what "dry run" even means
// beyond "a case id the caller is vouching for"). Recording one is what
// Submit's own precondition checks for (see AnnouncementRequestService.Submit).
type RecordAnnouncementDryRunRequest struct {
	CaseID  string `json:"caseId"`
	ActorID string `json:"actorId"`
}

// SubmitAnnouncementRequestRequest moves a draft to pending_approval.
// ResolvedProjectIDs is the audience snapshot to freeze — computed and
// exclusion-filtered by the caller (see the BFF's own submit handler, which
// applies the mandatory excluded-project-key denylist before calling this),
// never re-derived by this service from AudienceDefinition. An empty slice
// is rejected (a submission with nothing to send to is not a valid state).
type SubmitAnnouncementRequestRequest struct {
	ResolvedProjectIDs []string `json:"resolvedProjectIds"`
	ActorID            string   `json:"actorId"`
	// NotifyEmails are the approvers to email about the new approval request,
	// resolved by csm-portal-backend. Optional: with none, nobody is emailed.
	NotifyEmails []string `json:"notifyEmails,omitempty"`
	// ActorEmail is optional — see AnnouncementRequest.CreatedByEmail's own
	// doc comment for what it's for.
	ActorEmail string `json:"actorEmail,omitempty"`
}

// AnnouncementRequestActorRequest is the minimal request shape for a
// transition that needs nothing but who's performing it — Approve uses
// this. MarkPublished does not (see PublishAnnouncementRequestRequest):
// it needs the created case ids too.
type AnnouncementRequestActorRequest struct {
	ActorID string `json:"actorId"`
	// ActorEmail is optional — see AnnouncementRequest.CreatedByEmail's own
	// doc comment for what it's for.
	ActorEmail string `json:"actorEmail,omitempty"`
}

// PublishAnnouncementRequestRequest moves approved -> published.
// CaseIDs is the real case id created for each project in the request's own
// ResolvedProjectIDs, from the caller's own fan-out (see
// domain.AnnouncementRequest.PublishedCaseIDs's own doc comment for the
// trust model). A ValidationError is returned if it's empty — a "published"
// request this service can't later target with an update is not a useful
// state to be in.
type PublishAnnouncementRequestRequest struct {
	ActorID string   `json:"actorId"`
	CaseIDs []string `json:"caseIds"`
	// ActorEmail is optional — see AnnouncementRequest.CreatedByEmail's own
	// doc comment for what it's for.
	ActorEmail string `json:"actorEmail,omitempty"`
}

// AnnouncementRequestUpdate is one dated follow-up comment applied, after
// the fact, to every case a published announcement request created — e.g.
// a correction the CS/Security team asks to have appended. Mirrors
// ServiceNow's own "Announcement Update with Comments" flow (see that
// flow's own doc reference), except targeting AnnouncementRequest's real,
// stored PublishedCaseIDs instead of a fragile short-description/
// created-date-range match. Append-only — there is no edit/delete for one
// of these once posted, the same audit-log shape comment/work_item_activity
// already use elsewhere in this schema.
type AnnouncementRequestUpdate struct {
	ID                    string `json:"id"`
	AnnouncementRequestID string `json:"announcementRequestId"`
	Content               string `json:"content"`
	CreatedBy             string `json:"createdBy"`
	// CreatedByEmail is optional — see AnnouncementRequest.CreatedByEmail's
	// own doc comment for what it's for.
	CreatedByEmail *string `json:"createdByEmail,omitempty"`
	// CreatedOn (not CreatedAt) -- this is a new type, added after this
	// codebase's timestamp fields were standardized on the "On" suffix for
	// both the DB column and the JSON wire field (see CLAUDE.md's "Domain
	// types" section) -- unlike AnnouncementRequest's own older CreatedAt
	// etc., which only got the DB-column half of that fix to avoid an
	// unrelated wire-contract break.
	CreatedOn time.Time `json:"createdOn"`
}

// CreateAnnouncementRequestUpdateRequest posts a new AnnouncementRequestUpdate.
// This only records that the update happened, by whom and when, and what it
// said — same "does not itself create any cases/comments" separation of
// concerns as MarkPublished; the caller's own fan-out is what actually
// applies Content as a comment on every PublishedCaseIDs case, separately,
// after this call succeeds.
type CreateAnnouncementRequestUpdateRequest struct {
	Content string `json:"content"`
	ActorID string `json:"actorId"`
	// ActorEmail is optional — see AnnouncementRequest.CreatedByEmail's own
	// doc comment for what it's for.
	ActorEmail string `json:"actorEmail,omitempty"`
}

// SearchAnnouncementRequestUpdatesResponse lists every update posted for one
// announcement request, newest first. No pagination: an announcement
// realistically receives at most a handful of these over its lifetime, not
// a volume that needs paging through.
type SearchAnnouncementRequestUpdatesResponse struct {
	Updates []AnnouncementRequestUpdate `json:"updates"`
}

// SearchAnnouncementRequestsRequest filters announcement_requests. State,
// States and CreatedBy are all optional; omitting all of them returns every
// row (subject to pagination) — there is no default filter, unlike some
// other search endpoints in this service, since every caller of this
// endpoint so far (the registry page's "Pending" tab) needs to choose its
// own filter explicitly rather than inherit an implicit one.
type SearchAnnouncementRequestsRequest struct {
	State *AnnouncementRequestState `json:"state,omitempty"`
	// States matches a row in any of the listed states, in one paginated
	// result (so Total/HasMore describe the merged list, not one state).
	// State stays for single-state callers (the registry's published-requests
	// lookup); the two are mutually exclusive -- naming both is rejected even
	// when States is an explicit empty list. On its own, an empty/omitted
	// States means "no state filter," same as an omitted State.
	States    []AnnouncementRequestState `json:"states,omitempty"`
	CreatedBy *string                    `json:"createdBy,omitempty"`
	// ReadyForScheduledPublish, when true, ignores State and instead matches
	// every approved row whose ScheduledFor is set and has already arrived
	// (scheduled_for <= now()) — the one query
	// operations/csm-scheduled-tasks' "publish_scheduled_announcements"
	// sub-cron needs. Mutually exclusive with State and States (ambiguous
	// otherwise), including an explicit empty States list.
	ReadyForScheduledPublish bool       `json:"readyForScheduledPublish,omitempty"`
	Pagination               Pagination `json:"pagination"`
}

type SearchAnnouncementRequestsResponse struct {
	Requests []AnnouncementRequest `json:"requests"`
	Total    int                   `json:"total"`
	Limit    int                   `json:"limit"`
	Offset   int                   `json:"offset"`
	HasMore  bool                  `json:"hasMore"`
}

// AnnouncementRegistryRow kinds.
const (
	// AnnouncementRegistryRowKindBatch is one published announcement request,
	// standing for every case it delivered.
	AnnouncementRegistryRowKindBatch = "batch"
	// AnnouncementRegistryRowKindCase is an announcement case that no
	// published request owns (sent before requests existed, or by another path).
	AnnouncementRegistryRowKindCase = "case"
)

// AnnouncementRegistryCaseMember is one case within a batch row.
type AnnouncementRegistryCaseMember struct {
	CaseID      string `json:"caseId"`
	CaseNumber  string `json:"caseNumber"`
	WSO2CaseID  string `json:"wso2CaseId"`
	ProjectName string `json:"projectName"`
}

// AnnouncementRegistryRow is one row of the grouped announcement registry:
// either a "batch" or a "case" (see the Kind constants). Kind says which of
// the per-kind fields are populated; the others are omitted from the JSON.
type AnnouncementRegistryRow struct {
	Kind      string `json:"kind"`
	Subject   string `json:"subject"`
	CreatedBy string `json:"createdBy,omitempty"`
	CreatedOn string `json:"createdOn,omitempty"`
	UpdatedOn string `json:"updatedOn,omitempty"`

	// Batch-only.
	AnnouncementRequestID  string                           `json:"announcementRequestId,omitempty"`
	ProjectCount           int                              `json:"projectCount,omitempty"`
	Cases                  []AnnouncementRegistryCaseMember `json:"cases,omitempty"`
	IsSecurityAnnouncement bool                             `json:"isSecurityAnnouncement,omitempty"`

	// Case-only.
	CaseID      string `json:"caseId,omitempty"`
	CaseNumber  string `json:"caseNumber,omitempty"`
	WSO2CaseID  string `json:"wso2CaseId,omitempty"`
	State       string `json:"state,omitempty"`
	ProjectName string `json:"projectName,omitempty"`
}

// SearchAnnouncementRegistryRowsResponse is the response for POST
// /announcements/registry/rows. Total counts grouped rows, not cases.
type SearchAnnouncementRegistryRowsResponse struct {
	Rows    []AnnouncementRegistryRow `json:"rows"`
	Total   int                       `json:"total"`
	Limit   int                       `json:"limit"`
	Offset  int                       `json:"offset"`
	HasMore bool                      `json:"hasMore"`
}

// AnnouncementRequestDeliveryStatus is the outcome of one project's attempt
// within an announcement request's Publish fan-out. There is no "pending"
// value — a project with no recorded delivery yet simply has no row (see
// AnnouncementRequestDelivery's own doc comment).
type AnnouncementRequestDeliveryStatus string

const (
	// AnnouncementRequestDeliveryStatusSucceeded means the case was created
	// and (for a security announcement) its mandatory tag attached.
	AnnouncementRequestDeliveryStatusSucceeded AnnouncementRequestDeliveryStatus = "succeeded"
	// AnnouncementRequestDeliveryStatusTagFailed means the case was created
	// but attaching the mandatory security-announcement tag failed — the
	// case is real (CaseID is set), but a retry must reattach the tag
	// directly rather than creating a second case for the same project.
	AnnouncementRequestDeliveryStatusTagFailed AnnouncementRequestDeliveryStatus = "tag_failed"
	// AnnouncementRequestDeliveryStatusFailed means the case itself was
	// never created — a retry must attempt case creation again.
	AnnouncementRequestDeliveryStatusFailed AnnouncementRequestDeliveryStatus = "failed"
)

// AnnouncementRequestDelivery is the durable record of one project's outcome
// within an announcement request's own Publish fan-out — see this table's
// own migration (000081) doc comment for the full "why" (replacing purely
// in-memory retry tracking that was lost if the dialog closed mid-retry).
// No ServiceNow equivalent — always backed by Postgres.
type AnnouncementRequestDelivery struct {
	ID                    string `json:"id"`
	AnnouncementRequestID string `json:"announcementRequestId"`
	ProjectID             string `json:"projectId"`
	// CaseID is set for Succeeded and TagFailed (the case is real either
	// way), nil for Failed.
	CaseID       *string                           `json:"caseId,omitempty"`
	Status       AnnouncementRequestDeliveryStatus `json:"status"`
	ErrorMessage *string                           `json:"errorMessage,omitempty"`
	CreatedOn    time.Time                         `json:"createdOn"`
	UpdatedOn    time.Time                         `json:"updatedOn"`
}

// RecordAnnouncementRequestDeliveryInput is one project's outcome within a
// RecordAnnouncementRequestDeliveriesRequest batch.
type RecordAnnouncementRequestDeliveryInput struct {
	ProjectID    string                            `json:"projectId"`
	CaseID       *string                           `json:"caseId,omitempty"`
	Status       AnnouncementRequestDeliveryStatus `json:"status"`
	ErrorMessage *string                           `json:"errorMessage,omitempty"`
}

// RecordAnnouncementRequestDeliveriesRequest records (upserts) the outcome
// of one Publish fan-out pass — one input per project attempted in that
// pass, not the full resolved audience (a pass that only retried failures
// need not resend every already-succeeded project's own unchanged row).
// Batched into one call per pass (not one call per project) because the
// scenario this exists to fix is the dialog closing *between* passes, not a
// mid-pass browser crash — see the hook using this for the full reasoning.
type RecordAnnouncementRequestDeliveriesRequest struct {
	ActorID    string                                   `json:"actorId"`
	Deliveries []RecordAnnouncementRequestDeliveryInput `json:"deliveries"`
}

// SearchAnnouncementRequestDeliveriesResponse lists every delivery recorded
// for one announcement request — at most one row per resolved project, no
// particular order guaranteed beyond what the repository returns. No
// pagination: a request's own resolved audience is already bounded by
// whatever practical limit an announcement's project count has.
type SearchAnnouncementRequestDeliveriesResponse struct {
	Deliveries []AnnouncementRequestDelivery `json:"deliveries"`
}

// ScheduledTaskRun is the durable record of one attempted period of a
// registered sub-cron running inside operations/csm-scheduled-tasks — a
// single Choreo Scheduled Task that internally fans out to any number of
// independently-scheduled jobs. See that component's own CLAUDE.md for the
// full design ("period keys", "supersede"); this service only stores the
// result. Like SLAClock and EventPublishFailure, this has no ServiceNow
// equivalent and is always backed by Postgres.
//
// TaskName is a caller-defined registry key, not a fixed enum — same
// reasoning as SLAClock.ClockType: which sub-crons exist, and on what
// schedule, is a policy decision made entirely by operations/csm-scheduled-tasks'
// own registry, not something this service tracks.
//
// There is no stored status column, the same choice SLAClock makes for the
// same reason: status is always derivable from which timestamp is set, and
// each timestamp is independently useful on its own:
//   - SucceededOn set → done, forever, for this period.
//   - SupersededOn set → abandoned: the next period came due before this
//     one ever succeeded, so it stopped being retried.
//   - Neither set, NextRetryOn set and not in the future → eligible for
//     another attempt right now.
//   - Neither set, NextRetryOn nil → currently claimed: some caller is
//     either actively running the handler, or crashed before reporting
//     back via Complete/Fail — see ClaimScheduledTaskRunRequest's own doc
//     comment for how Attempt tells those two cases apart.
//
// By construction there is at most one row per TaskName with neither
// SucceededOn nor SupersededOn set at any given time — ScheduledTaskRunRepository.Attempt
// enforces this by superseding any such row before claiming a new period.
//
// Backed by the scheduled_task_run table (singular — the one intentional
// exception to every other table in this schema being plural).
type ScheduledTaskRun struct {
	ID       string `json:"id"`
	TaskName string `json:"taskName"`
	// PeriodKey is the sub-cron's own most-recent-scheduled-firing time at
	// the moment this row was created — not when the row was created
	// itself. It stays fixed for the row's whole lifetime, which is what
	// lets every retry (however many days it spans) resolve to this same
	// row instead of a new one.
	PeriodKey        time.Time  `json:"periodKey"`
	AttemptCount     int        `json:"attemptCount"`
	LastError        *string    `json:"lastError"`
	NextRetryOn      *time.Time `json:"nextRetryOn"`
	FirstAttemptedOn time.Time  `json:"firstAttemptedOn"`
	LastAttemptedOn  time.Time  `json:"lastAttemptedOn"`
	SucceededOn      *time.Time `json:"succeededOn"`
	SupersededOn     *time.Time `json:"supersededOn"`
}

// ClaimScheduledTaskRunRequest is the request body for
// POST /scheduled-task-runs/attempt.
type ClaimScheduledTaskRunRequest struct {
	TaskName  string    `json:"taskName"`
	PeriodKey time.Time `json:"periodKey"`
	// StaleClaimAfterSeconds bounds how long a row that looks
	// currently-claimed (SucceededOn, SupersededOn, and NextRetryOn all
	// unset) is trusted before Attempt treats it as an orphaned claim — the
	// caller that made it crashed before ever calling Complete or Fail —
	// and allows another attempt. Defaults to 3600 (1 hour) when zero. The
	// caller (the scheduled task's own engine) knows its own driver cadence
	// and should generally pass a small multiple of it, not a fixed value
	// shared across every deployment.
	StaleClaimAfterSeconds int `json:"staleClaimAfterSeconds,omitempty"`
}

// ClaimScheduledTaskRunResponse is the response body for
// POST /scheduled-task-runs/attempt. Allowed is the actual decision the
// caller must act on; Run is the row's resulting state either way, so a
// denied caller can still tell *why* — already SucceededOn, already
// SupersededOn, a NextRetryOn still in the future, or genuinely claimed by
// another still-live attempt.
type ClaimScheduledTaskRunResponse struct {
	Allowed bool             `json:"allowed"`
	Run     ScheduledTaskRun `json:"run"`
}

// ScheduledTaskRunAttemptStatus is the value of
// UpdateScheduledTaskRunAttemptRequest.Status — the outcome the caller is
// reporting for the attempt it claimed. Modeled as an enum, not a bare
// boolean, so a future third outcome (if one is ever needed) doesn't force
// a breaking change to this request's shape.
type ScheduledTaskRunAttemptStatus string

const (
	ScheduledTaskRunAttemptSucceeded ScheduledTaskRunAttemptStatus = "succeeded"
	ScheduledTaskRunAttemptFailed    ScheduledTaskRunAttemptStatus = "failed"
)

// UpdateScheduledTaskRunAttemptRequest is the request body for
// PATCH /scheduled-tasks/attempts/{id} — the single endpoint reporting an
// attempt's outcome, replacing what used to be two separate
// action-style endpoints (POST .../complete and POST .../fail). Status
// picks which outcome is being reported; Error/NextRetryOn are used (and
// required) only when Status is "failed" — ignored otherwise.
//
// AttemptCount must match the value
// ClaimScheduledTaskRunResponse.Run.AttemptCount reported when this
// caller's own Attempt call claimed the run — see
// ScheduledTaskRunRepository.Complete's own doc comment for why this binds
// the report to that specific claim rather than to the row's identity
// alone. NextRetryOn is supplied by the caller, not computed here — this
// service has no opinion on backoff policy, the same way it has no opinion
// on SLA clock durations.
type UpdateScheduledTaskRunAttemptRequest struct {
	AttemptCount int                           `json:"attemptCount"`
	Status       ScheduledTaskRunAttemptStatus `json:"status"`
	Error        string                        `json:"error,omitempty"`
	NextRetryOn  *time.Time                    `json:"nextRetryOn,omitempty"`
}

// ListScheduledTaskRunsResponse is the response body for
// GET /scheduled-task-runs. Unlike this file's SearchXxxResponse types,
// this is a plain, unpaginated list — monitoring only, not used by the
// engine's own claim/retry logic, and by construction there is at most one
// open row per TaskName, so the result set stays small regardless of how
// many sub-crons are registered.
type ListScheduledTaskRunsResponse struct {
	Runs []ScheduledTaskRun `json:"runs"`
}

// DeleteScheduledTaskRunsResponse is the response body for
// DELETE /scheduled-task-runs?resolvedBefore=<RFC3339 timestamp>.
type DeleteScheduledTaskRunsResponse struct {
	DeletedCount int `json:"deletedCount"`
}

// Kb articles are the knowledge-base articles that can be created, reviewed, and published in postgresql.

type KBArticleState string

const (
	KBArticleStateDraft         KBArticleState = "draft"
	KBArticleStatePendingReview KBArticleState = "pending_review"
	KBArticleStatePublished     KBArticleState = "published"
	KBArticleStateRetired       KBArticleState = "retired"
)

type KBArticle struct {
	ID               string         `json:"id"`
	KnowledgeBaseID  string         `json:"knowledgeBaseId"`
	Title            string         `json:"title"`
	Body             string         `json:"body"`
	State            KBArticleState `json:"state"`
	AuthorID         string         `json:"authorId"`
	RevisedByID      *string        `json:"revisedById"`
	SourceCaseID     *string        `json:"sourceCaseId"`
	RejectionComment *string        `json:"rejectionComment"`
	// UpdatedBy is the user who most recently edited or transitioned this
	// article -- null only for an article that has never been touched
	// since creation (shouldn't normally happen, since create sets it too).
	UpdatedBy *string `json:"updatedBy"`
	// Number is a human-readable reference number, matching the real
	// table's "number" column -- optional, no current code sets it.
	Number *string `json:"number,omitempty"`
	// BaseVersionID/Latest implement history: editing an article creates
	// a NEW row linked back to the FIRST row in its lineage via
	// BaseVersionID (nil on that first row itself), with exactly one row
	// per lineage having Latest=true -- see kb-tables.sql's doc comment.
	BaseVersionID *string    `json:"baseVersionId,omitempty"`
	Latest        bool       `json:"latest"`
	CreatedOn     time.Time  `json:"createdOn"`
	UpdatedOn     time.Time  `json:"updatedOn"`
	PublishedOn   *time.Time `json:"publishedOn"`
	RetiredOn     *time.Time `json:"retiredOn"`
	// ScheduledPublishOn/GeneratedWithAI/AIGeneratedBy/HelpfulCount/
	// Rating/UseCount/ViewCount all exist on the real table but have no
	// current code using them -- omitted here until something needs them.
}

type CreateKBArticleRequest struct {
	KnowledgeBaseID string  `json:"knowledgeBaseId"`
	Title           string  `json:"title"`
	Body            string  `json:"body"`
	AuthorID        string  `json:"authorId"`
	TeamKey         *string `json:"teamKey,omitempty"`
}

type UpdateKBArticleStateRequest struct {
	State            KBArticleState `json:"state"`
	RejectionComment *string        `json:"rejectionComment,omitempty"`
	UpdatedBy        string         `json:"updatedBy"`
	// CurrentState is set by the service layer for optimistic locking.
	CurrentState KBArticleState `json:"-"`
}

type SearchKBArticlesRequest struct {
	KnowledgeBaseID string           `json:"knowledgeBaseId,omitempty"`
	States          []KBArticleState `json:"states,omitempty"`
	AuthorID        string           `json:"authorId,omitempty"`
	TeamKeys        []string         `json:"teamKeys,omitempty"`
	SearchQuery     string           `json:"searchQuery,omitempty"`
	// PublicOnly restricts results to published articles of active, public
	// knowledge bases (knowledge_base.is_public), whatever States says. Set
	// by the public Knowledge Portal; staff callers leave it false.
	PublicOnly bool       `json:"publicOnly,omitempty"`
	Pagination Pagination `json:"pagination"`
}

type SearchKBArticlesResponse struct {
	Articles []KBArticle `json:"articles"`
	Total    int         `json:"total"`
	Limit    int         `json:"limit"`
	Offset   int         `json:"offset"`
	HasMore  bool        `json:"hasMore"`
}

type CreateKBArticleResponse struct {
	Article KBArticle `json:"article"`
}

type UpdateKBArticleStateResponse struct {
	Article KBArticle `json:"article"`
}

type KBManagerUser struct {
	ID              string    `json:"id"`
	KnowledgeBaseID string    `json:"knowledgeBaseId"`
	UserID          string    `json:"userId"`
	CreatedOn       time.Time `json:"createdOn"`
}

// KBManagerGroup grants every member of a group manager access to a
// knowledge base -- see knowledge_base_manager_group's own doc comment
// (kb-tables.sql) for why GroupID has no local FK.
type KBManagerGroup struct {
	ID              string    `json:"id"`
	KnowledgeBaseID string    `json:"knowledgeBaseId"`
	GroupID         string    `json:"groupId"`
	GroupName       *string   `json:"groupName"`
	CreatedOn       time.Time `json:"createdOn"`
}

type SearchKBManagerUsersRequest struct {
	KnowledgeBaseID string `json:"knowledgeBaseId,omitempty"`
	UserID          string `json:"userId,omitempty"`
}

type SearchKBManagerUsersResponse struct {
	Managers []KBManagerUser `json:"managers"`
}

type SearchKBManagerGroupsRequest struct {
	KnowledgeBaseID string `json:"knowledgeBaseId,omitempty"`
	GroupID         string `json:"groupId,omitempty"`
}

type SearchKBManagerGroupsResponse struct {
	Managers []KBManagerGroup `json:"managers"`
}

type UpdateKBArticleContentRequest struct {
	Title     string `json:"title"`
	Body      string `json:"body"`
	UpdatedBy string `json:"updatedBy"`
}

type KnowledgeBase struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Active bool   `json:"active"`
	// IsPublic marks a knowledge base the public Knowledge Portal may serve.
	// False by default; the CSM Portal ignores it.
	IsPublic  bool      `json:"isPublic"`
	CreatedOn time.Time `json:"createdOn"`
	UpdatedOn time.Time `json:"updatedOn"`
}

type ListKnowledgeBasesResponse struct {
	KnowledgeBases []KnowledgeBase `json:"knowledgeBases"`
}

type KBArticleHistoryEntry struct {
	ID          string         `json:"id"`
	KBArticleID string         `json:"kbArticleId"`
	Title       string         `json:"title"`
	Body        string         `json:"body"`
	State       KBArticleState `json:"state"`
	ChangedBy   string         `json:"changedBy"`
	CreatedOn   time.Time      `json:"createdOn"`
}

type ListKBArticleHistoryResponse struct {
	History []KBArticleHistoryEntry `json:"history"`
}

type GetUsersByIDsResponse struct {
	Users []User `json:"users"`
}

type CreateKnowledgeBaseRequest struct {
	// ProductID is optional -- a knowledge base doesn't have to be tied to
	// a specific product (per the Sep 11 call, "we might have knowledge
	// bases without the product or with multiple products").
	ProductID *string `json:"productId,omitempty"`
	Name      string  `json:"name"`
}

type UpdateKnowledgeBaseRequest struct {
	Name string `json:"name"`
}

type UpdateKnowledgeBaseActiveRequest struct {
	IsActive bool `json:"isActive"`
}

type CreateKBManagerUserRequest struct {
	KnowledgeBaseID string `json:"knowledgeBaseId"`
	UserID          string `json:"userId"`
}

type CreateKBManagerGroupRequest struct {
	KnowledgeBaseID string  `json:"knowledgeBaseId"`
	GroupID         string  `json:"groupId"`
	GroupName       *string `json:"groupName,omitempty"`
}

// AlertIncidentMappingView is the durable record of one monitoring alert
// that was grouped onto a CSM incident — e.g. a firing event and a later
// resolved event for the same underlying condition both map onto the same
// incident rather than each creating its own. Like SLAClock and
// ScheduledTaskRun, this is CSM-native data with no ServiceNow equivalent
// and is always backed by Postgres.
//
// Source/UniqueIdentifier together identify the correlation key a caller
// uses to find prior alerts for the same underlying condition (see
// LookupAlertIncidentMappingsRequest); which sources exist and how they
// derive UniqueIdentifier is a policy decision made entirely by whatever
// ingests the alert, not something this service tracks.
type AlertIncidentMappingView struct {
	ID          string `json:"id"`
	AlertNumber string `json:"alertNumber"`
	Source      string `json:"source"`
	// UniqueIdentifier is the correlation key within Source used to group
	// related alerts (e.g. the monitoring system's own alert group/fingerprint
	// id) — optional, since not every source can supply one.
	UniqueIdentifier *string `json:"uniqueIdentifier,omitempty"`
	Service          *string `json:"service,omitempty"`
	MetricName       *string `json:"metricName,omitempty"`
	AlertStatus      string  `json:"alertStatus"`
	IncidentID       string  `json:"incidentId"`
	IncidentNumber   *string `json:"incidentNumber,omitempty"`
	CreatedOn        string  `json:"createdOn"`
}

// CreateAlertIncidentMappingRequest is the request body for
// POST /alert-incident-mappings.
type CreateAlertIncidentMappingRequest struct {
	AlertNumber      string  `json:"alertNumber"`
	Source           string  `json:"source"`
	UniqueIdentifier *string `json:"uniqueIdentifier,omitempty"`
	Service          *string `json:"service,omitempty"`
	MetricName       *string `json:"metricName,omitempty"`
	AlertStatus      string  `json:"alertStatus"`
	IncidentID       string  `json:"incidentId"`
	IncidentNumber   *string `json:"incidentNumber,omitempty"`
}

// LookupAlertIncidentMappingsRequest is the request body for
// POST /alert-incident-mappings/lookup — finds every alert already grouped
// onto an incident for the same (Source, UniqueIdentifier) correlation key.
type LookupAlertIncidentMappingsRequest struct {
	Source           string `json:"source"`
	UniqueIdentifier string `json:"uniqueIdentifier"`
}

// LookupAlertIncidentMappingsResponse is the response body for
// POST /alert-incident-mappings/lookup. Mappings is most-recent-first
// (ORDER BY created_on DESC) and empty (never null) when nothing matches —
// absence is a valid result for a lookup, not a 404.
type LookupAlertIncidentMappingsResponse struct {
	Mappings []AlertIncidentMappingView `json:"mappings"`
}

// PendingVerificationAddedReason is how a pending_verification entry entered
// the list.
type PendingVerificationAddedReason string

const (
	PendingVerificationAddedReasonAutoClosed PendingVerificationAddedReason = "AUTO_CLOSED"
	PendingVerificationAddedReasonManual     PendingVerificationAddedReason = "MANUAL"
)

// PendingVerificationPreviousStatus is the work item's state immediately
// before an auto-closed entry was added. Only ever set when AddedReason is
// AUTO_CLOSED — a manually-added entry always has this nil, since manual
// entries are only ever created from a work item that's already Closed (not
// a state this enum covers) and there is no staged sequence to record a
// "previous" state for.
type PendingVerificationPreviousStatus string

const (
	PendingVerificationPreviousStatusSolutionProposed PendingVerificationPreviousStatus = "SOLUTION_PROPOSED"
	PendingVerificationPreviousStatusAwaitingInfo     PendingVerificationPreviousStatus = "AWAITING_INFO"
	// PendingVerificationPreviousStatusWorkInProgress covers the CSM portal's
	// own close flow (apps/csm-portal/backend's state machine only ever
	// reaches Closed from Work In Progress or Solution Proposed), added
	// (migration 0269) once that backend needed to record an auto-closed
	// entry's real previous state instead of falling back to a manual entry.
	PendingVerificationPreviousStatusWorkInProgress PendingVerificationPreviousStatus = "WORK_IN_PROGRESS"
)

// PendingVerification is a single entry in a project's Pending Verification
// list — a work item (Case, Engagement, Security Report, Service Request,
// Announcement, or Change Request) flagged as needing formal customer
// sign-off before being considered done, either because the system
// auto-closed it while it was Solution Proposed/Awaiting Info, or because
// the customer manually flagged an already-Closed record.
//
// Like EventPublishFailure/SLAClock, this has no ServiceNow equivalent and
// is always backed by Postgres. WorkItemID is a
// real foreign key into work_item(id) — every in-scope record type is a
// work_item row (case-like types via the shared "case" extension table,
// Change Request via its own work_item extension), so this one FK covers
// all of them uniformly.
//
// RecordID/RecordNumber/RecordTitle/Severity/RecordType are never stored on
// this table — they're joined from work_item (and "case" where the record
// is case-like) at read time, so this list can never show a stale title or
// severity if the underlying record is later edited.
type PendingVerification struct {
	ID           string `json:"id"`
	WorkItemID   string `json:"workItemId"`
	RecordNumber string `json:"recordNumber"`
	// InternalID (work_item.wso2_id) is the record's own internal/WSO2 id
	// (e.g. "CUPRSUB-1170", a per-project prefix + counter), distinct from
	// RecordNumber (the record's human-readable number, e.g. "CS0441731") --
	// the same pairing Case.InternalID/Number already carries. Unlike
	// Case.InternalID (which stays a required, non-nullable string for
	// cross-repo contract reasons -- see that field's own doc comment), this
	// is a brand-new wire type with no existing contract to preserve, so it
	// stays nil/omitted rather than "" when the joined work_item row has no
	// wso2_id.
	InternalID     *string                            `json:"internalId,omitempty"`
	RecordTitle    string                             `json:"recordTitle"`
	Severity       *string                            `json:"severity"`
	RecordType     string                             `json:"recordType"`
	AddedReason    PendingVerificationAddedReason     `json:"addedReason"`
	PreviousStatus *PendingVerificationPreviousStatus `json:"previousStatus"`
	AddedOn        time.Time                          `json:"addedOn"`
	AddedBy        string                             `json:"addedBy"`
	VerifiedOn     *time.Time                         `json:"verifiedOn"`
	VerifiedBy     *string                            `json:"verifiedBy"`
	Note           *string                            `json:"note"`
}

// CreatePendingVerificationRequest is the input for
// POST /pending-verifications. AddedBy is never accepted from the caller —
// the service resolves it from the caller's own authenticated
// x-user-id-token, the same way CreateComment/CreateTimeCard already do,
// since a client-supplied value would let one caller attribute an entry to
// someone else.
type CreatePendingVerificationRequest struct {
	WorkItemID     string                             `json:"workItemId"`
	AddedReason    PendingVerificationAddedReason     `json:"addedReason"`
	PreviousStatus *PendingVerificationPreviousStatus `json:"previousStatus,omitempty"`
	Note           *string                            `json:"note,omitempty"`
	AddedBy        string                             `json:"-"`
}

// CreatePendingVerificationResponse is the response for
// POST /pending-verifications.
type CreatePendingVerificationResponse struct {
	Message             string              `json:"message"`
	PendingVerification PendingVerification `json:"pendingVerification"`
}

// VerifyPendingVerificationRequest is the input for
// PATCH /pending-verifications/{id}. VerifiedBy is never accepted
// from the caller, same reasoning as CreatePendingVerificationRequest.AddedBy.
type VerifyPendingVerificationRequest struct {
	ID         string `json:"-"`
	VerifiedBy string `json:"-"`
}

// VerifyPendingVerificationResponse is the response for
// PATCH /pending-verifications/{id}.
type VerifyPendingVerificationResponse struct {
	Message             string              `json:"message"`
	PendingVerification PendingVerification `json:"pendingVerification"`
}

// PendingVerificationSearchFilters holds the optional filter criteria for
// searching pending_verification entries. ProjectID is required — the
// Pending Verification list is always project-scoped. WorkItemID narrows to
// a single record's entries (used both by the Case Detail "is this pending
// verification?" check and by the Verifications tab history, the latter via
// IncludeVerified=true). WorkItemTypes narrows to one or more record types
// (the list page's type filter); a caller restricted to a subset of types
// (e.g. a Security-role user who may only ever see SRA records) enforces
// that by only ever sending the types it's allowed to ask for — this
// service has no identity/role layer of its own to enforce it independently.
// Kept on the wire for backward compatibility with callers still sending it,
// but the feature is now scoped to Case only (product decision, 2026-10-06):
// every search unconditionally returns CASE rows regardless of this field's
// value -- see buildSearchWhere's own hardcoded wi.type predicate. Remove
// this field once every caller has stopped sending it.
// VerifiedOnly, when true, overrides IncludeVerified entirely and narrows to
// one row per work_item_id — that work item's LATEST verification cycle
// (by added_on, not verified_on) — INCLUDED only when that latest cycle is
// itself verified. This is deliberately not "any work item ever verified":
// a case re-added for a second cycle after already being verified once
// (re-add-after-verified) must disappear from this set the moment the new
// cycle starts, even though its earlier, now-superseded cycle is still a
// verified row in the table — it belongs in the Unverified set until the
// new cycle is verified too, never in both at once. Added so the list
// page's Verified tab can paginate independently of the Unverified tab and
// show one entry per case rather than one per historical add-and-verify
// round. Every count field (Total/AutoClosedCount/ManualCount/TypeCounts) is
// computed against that same set. A work item's full multi-round history is
// still available, undeduped, via IncludeVerified=true (what the
// Verifications tab history panel uses).
type PendingVerificationSearchFilters struct {
	ProjectID     string   `json:"projectId"`
	WorkItemID    *string  `json:"workItemId,omitempty"`
	WorkItemTypes []string `json:"workItemTypes,omitempty"`
	// AddedReason narrows to entries added for this one reason (AUTO_CLOSED
	// or MANUAL) — backs the Support page's Auto-closed/Manual stat boxes,
	// which link straight into a pre-filtered view of the list rather than
	// landing on the unfiltered Unverified tab.
	AddedReason     *PendingVerificationAddedReason `json:"addedReason,omitempty"`
	SearchQuery     string                          `json:"searchQuery,omitempty"`
	IncludeVerified bool                            `json:"includeVerified,omitempty"`
	VerifiedOnly    bool                            `json:"verifiedOnly,omitempty"`
}

// SearchPendingVerificationsRequest is the input for
// POST /pending-verifications/search.
type SearchPendingVerificationsRequest struct {
	Pagination Pagination                       `json:"pagination"`
	Filters    PendingVerificationSearchFilters `json:"filters"`
}

// PendingVerificationTypeCount is one row of the per-type breakdown used to
// show a count next to each record type in the list page's type filter
// dropdown — computed against every filter except WorkItemTypes itself, so
// selecting one type doesn't hide the counts the others would have yielded.
type PendingVerificationTypeCount struct {
	RecordType string `json:"recordType"`
	Count      int    `json:"count"`
}

// SearchPendingVerificationsResponse is the paginated result of a
// pending_verification search. AutoClosedCount/ManualCount back the "Auto
// Marked"/"Manually Marked" summary tiles and, like Total, are computed
// against the current filters (not global counts).
type SearchPendingVerificationsResponse struct {
	PendingVerifications []PendingVerification          `json:"pendingVerifications"`
	Total                int                            `json:"total"`
	AutoClosedCount      int                            `json:"autoClosedCount"`
	ManualCount          int                            `json:"manualCount"`
	TypeCounts           []PendingVerificationTypeCount `json:"typeCounts"`
	Limit                int                            `json:"limit"`
	Offset               int                            `json:"offset"`
	HasMore              bool                           `json:"hasMore"`
}

// CreateServiceRequestFromIssueRequest is the body of
// POST /github/service-requests.
//
// The same information servicenow_create_case.yml puts in its payload, minus
// everything the server can work out for itself: the account comes from the
// repository mapping, the catalog and sr_type from the title and labels. A
// caller sends what only it knows -- which issue, in which repository.
type CreateServiceRequestFromIssueRequest struct {
	Owner       string   `json:"owner"`
	Repository  string   `json:"repository"`
	IssueNumber int      `json:"issueNumber"`
	Title       string   `json:"title"`
	Body        string   `json:"body"`
	Labels      []string `json:"labels,omitempty"`
	// Author is the GitHub login that raised it, recorded as created_by.
	Author string `json:"author,omitempty"`
}

// CreateServiceRequestFromIssueResponse names the record that was created.
type CreateServiceRequestFromIssueResponse struct {
	Message string `json:"message"`
	ID      string `json:"id"`
	// Number is absent when the request matched a record that already existed:
	// this endpoint looks that up by issue number, which does not read it.
	Number string `json:"number,omitempty"`
	// Created distinguishes a new record from one that already existed, so a
	// caller retrying after a timeout can tell without parsing Message.
	Created bool `json:"created"`
}

// SetIssueSeverityRequest is the body of PUT /github/service-requests/{owner}/{repository}/{issueNumber}/severity.
type SetIssueSeverityRequest struct {
	Severity CaseSeverity `json:"severity"`
}

// SetIssueSeverityResponse names the service request whose severity was set.
type SetIssueSeverityResponse struct {
	Message  string       `json:"message"`
	ID       string       `json:"id"`
	Severity CaseSeverity `json:"severity"`
}

// TeamMember is one member of a team's roster (GET /teams/{id}/members).
// Mirrors team_member joined to "user" (migrations 000028/000029). Role is
// team_member.role -- "member" or "lead" only (a fixed two-value check
// constraint), narrower than ServiceNow's free-form u_role on
// sys_user_grmember, but always populated (NOT NULL with a default).
type TeamMember struct {
	ID    string  `json:"id"`
	Name  string  `json:"name"`
	Email *string `json:"email"`
	Role  *string `json:"role"`
}

// GetTeamMembersResponse is the response for GET /teams/{id}/members.
type GetTeamMembersResponse struct {
	Members []TeamMember `json:"members"`
}

// --- customer health risk tracking ---
//
// Migrated off a standalone MySQL database (apps/csm-portal/backend's own
// internal/risk package) -- see migrations/0219_customer_health_risk_tables.sql.
// project_id/account_id are real foreign keys into project(id)/account(id),
// resolved server-side from the project/risk record itself rather than
// accepted from the caller, unlike the old MySQL version's request bodies
// (which carried an independently-supplied account identifier since the two
// systems had no real join available).

// ProjectHealthStatusValue enumerates a project's health-review status.
type ProjectHealthStatusValue string

const (
	ProjectHealthStatusToBeReviewed ProjectHealthStatusValue = "TO_BE_REVIEWED"
	ProjectHealthStatusHealthy      ProjectHealthStatusValue = "HEALTHY"
	ProjectHealthStatusAtRisk       ProjectHealthStatusValue = "AT_RISK"
)

// ProjectRiskStatus enumerates a project risk record's lifecycle state.
type ProjectRiskStatus string

const (
	ProjectRiskStatusOpen   ProjectRiskStatus = "OPEN"
	ProjectRiskStatusClosed ProjectRiskStatus = "CLOSED"
)

// RiskActionItemPriority enumerates a risk action item's priority.
type RiskActionItemPriority string

const (
	RiskActionItemPriorityHigh   RiskActionItemPriority = "HIGH"
	RiskActionItemPriorityMedium RiskActionItemPriority = "MEDIUM"
	RiskActionItemPriorityLow    RiskActionItemPriority = "LOW"
)

// RiskActionItemStatus enumerates a risk action item's lifecycle state.
type RiskActionItemStatus string

const (
	RiskActionItemStatusOpen       RiskActionItemStatus = "OPEN"
	RiskActionItemStatusInProgress RiskActionItemStatus = "IN_PROGRESS"
	RiskActionItemStatusResolved   RiskActionItemStatus = "RESOLVED"
	RiskActionItemStatusCancelled  RiskActionItemStatus = "CANCELLED"
)

// ProjectHealthStatus is a project's current health-review status (table
// project_health_status, one row per project).
type ProjectHealthStatus struct {
	ID              string                   `json:"id"`
	ProjectID       string                   `json:"projectId"`
	AccountID       string                   `json:"accountId"`
	Status          ProjectHealthStatusValue `json:"status"`
	ReviewedByEmail *string                  `json:"reviewedByEmail"`
	ReviewedOn      *string                  `json:"reviewedOn"`
}

// ProjectRisk is a project's risk record, open or closed, together with its
// action items (table project_risk).
type ProjectRisk struct {
	ID            string            `json:"id"`
	ProjectID     string            `json:"projectId"`
	AccountID     string            `json:"accountId"`
	Status        ProjectRiskStatus `json:"status"`
	OpenedComment string            `json:"openedComment"`
	OpenedByEmail string            `json:"openedByEmail"`
	OpenedOn      string            `json:"openedOn"`
	ClosedComment *string           `json:"closedComment"`
	ClosedByEmail *string           `json:"closedByEmail"`
	ClosedOn      *string           `json:"closedOn"`
	ActionItems   []RiskActionItem  `json:"actionItems"`
}

// ProjectHealthWithOpenRisk pairs a project's health status with its
// currently open risk, if any -- the shape GET
// /accounts/{id}/project-health-statuses returns one of per project.
type ProjectHealthWithOpenRisk struct {
	ProjectID    string              `json:"projectId"`
	HealthStatus ProjectHealthStatus `json:"healthStatus"`
	OpenRisk     *ProjectRisk        `json:"openRisk"`
}

// AccountHealthSummary is an account's aggregated overall health status,
// derived from its projects' individual health statuses.
type AccountHealthSummary struct {
	AccountID     string                   `json:"accountId"`
	OverallStatus ProjectHealthStatusValue `json:"overallStatus"`
}

// RiskActionItem is an action item attached to a project risk (table
// risk_action_item).
type RiskActionItem struct {
	ID                string                 `json:"id"`
	RiskID            string                 `json:"riskId"`
	ProjectID         string                 `json:"projectId"`
	AccountID         string                 `json:"accountId"`
	Title             string                 `json:"title"`
	Description       *string                `json:"description"`
	Priority          RiskActionItemPriority `json:"priority"`
	Status            RiskActionItemStatus   `json:"status"`
	AssignedToEmail   *string                `json:"assignedToEmail"`
	DueDate           *string                `json:"dueDate"`
	ResolutionComment *string                `json:"resolutionComment"`
	ResolvedByEmail   *string                `json:"resolvedByEmail"`
	ResolvedOn        *string                `json:"resolvedOn"`
	CreatedByEmail    string                 `json:"createdByEmail"`
	CreatedOn         string                 `json:"createdOn"`
	UpdatedOn         string                 `json:"updatedOn"`
	CommentCount      int                    `json:"commentCount"`
}

// ActionItemComment is a comment posted on a risk action item (table
// action_item_comment).
type ActionItemComment struct {
	ID             string `json:"id"`
	ActionItemID   string `json:"actionItemId"`
	Comment        string `json:"comment"`
	CreatedByEmail string `json:"createdByEmail"`
	CreatedOn      string `json:"createdOn"`
}

// OpenProjectRiskRequest is the request body for POST /projects/{id}/risk.
type OpenProjectRiskRequest struct {
	Comment string `json:"comment"`
}

// CloseProjectRiskRequest is the request body for PUT /risks/{id}/close.
type CloseProjectRiskRequest struct {
	Comment string `json:"comment"`
}

// MarkProjectHealthyRequest is the request body for POST
// /projects/{id}/mark-healthy.
type MarkProjectHealthyRequest struct {
	Comment *string `json:"comment,omitempty"`
}

// CreateRiskActionItemRequest is the request body for POST
// /risks/{id}/action-items. The item's project/account are taken from the
// risk record itself, not accepted from the caller.
type CreateRiskActionItemRequest struct {
	Title           string                 `json:"title"`
	Description     *string                `json:"description,omitempty"`
	Priority        RiskActionItemPriority `json:"priority"`
	AssignedToEmail *string                `json:"assignedToEmail,omitempty"`
	DueDate         string                 `json:"dueDate"`
}

// UpdateRiskActionItemStatusRequest is the request body for PUT
// /action-items/{id}/status.
type UpdateRiskActionItemStatusRequest struct {
	Status            RiskActionItemStatus `json:"status"`
	ResolutionComment *string              `json:"resolutionComment,omitempty"`
}

// UpdateRiskActionItemRequest is the request body for PUT /action-items/{id}.
type UpdateRiskActionItemRequest struct {
	Title           string                 `json:"title"`
	Description     *string                `json:"description,omitempty"`
	Priority        RiskActionItemPriority `json:"priority"`
	AssignedToEmail *string                `json:"assignedToEmail,omitempty"`
	DueDate         *string                `json:"dueDate,omitempty"`
}

// CreateActionItemCommentRequest is the request body for POST
// /action-items/{id}/comments.
type CreateActionItemCommentRequest struct {
	Comment string `json:"comment"`
}

// InitProjectHealthTrackingRequest is the request body for POST
// /accounts/{id}/init-health-tracking. Seeds a TO_BE_REVIEWED health-status
// row for every listed project id that doesn't already have one; existing
// rows are left untouched.
type InitProjectHealthTrackingRequest struct {
	ProjectIDs []string `json:"projectIds"`
}

// BatchAccountHealthSummariesRequest is the request body for POST
// /accounts/health-summaries/search.
type BatchAccountHealthSummariesRequest struct {
	AccountIDs []string `json:"accountIds"`
}

// BatchAccountHealthSummariesResponse maps each requested account id to its
// overall health status.
type BatchAccountHealthSummariesResponse struct {
	Summaries map[string]ProjectHealthStatusValue `json:"summaries"`
}

// AccountsByHealthStatusRequest is the request body for POST
// /accounts/by-health-status/search.
type AccountsByHealthStatusRequest struct {
	Status ProjectHealthStatusValue `json:"status"`
}

// AccountsByHealthStatusResponse lists the account ids matching the
// requested health status.
type AccountsByHealthStatusResponse struct {
	AccountIDs []string `json:"accountIds"`
}

// GetAccountProjectHealthStatusesResponse is the response for GET
// /accounts/{id}/project-health-statuses.
type GetAccountProjectHealthStatusesResponse struct {
	Projects []ProjectHealthWithOpenRisk `json:"projects"`
}

// GetProjectRiskHistoryResponse is the response for GET
// /projects/{id}/risk-history.
type GetProjectRiskHistoryResponse struct {
	Risks []ProjectRisk `json:"risks"`
}

// GetRiskActionItemsResponse is the response for GET
// /risks/{id}/action-items and GET /accounts/{id}/action-items.
type GetRiskActionItemsResponse struct {
	ActionItems []RiskActionItem `json:"actionItems"`
}

// GetActionItemCommentsResponse is the response for GET
// /action-items/{id}/comments.
type GetActionItemCommentsResponse struct {
	Comments []ActionItemComment `json:"comments"`
}

// ACPReopenActor is updated_by on a project the ACP reopen check sets back to
// Open (internal/service/acp_reopen.go).
const ACPReopenActor = "acp-reopen"

// ACPReopenProject is what the ACP reopen check reads of a CSM project. The
// three closure sub-states and ClosureState are the raw enum labels
// ("CLOSED", "SUSPENDED", "OPEN"), nil when unset.
type ACPReopenProject struct {
	ID                              string
	SfID                            string
	Name                            string
	Key                             string
	EndDateClosureState             *string
	InvoiceDueDateClosureState      *string
	ComplianceViolationClosureState *string
	ClosureState                    *string
	SuspensionProcessState          json.RawMessage
}

// ACPReopenWrite is one reopen of an ACP-suspended project: which tracks go
// back to OPEN and the suspensionProcessState to store with them.
// SectionsOnly writes the suspensionProcessState with no track change: the
// daily check finishing a project a person already set back to Open.
type ACPReopenWrite struct {
	ReopenEndDate          bool
	ReopenInvoice          bool
	SectionsOnly           bool
	SuspensionProcessState json.RawMessage
}

// ACPReopenOutcome is the project after an ACPReopenWrite: Open reports that
// the overall closure state (recomputed from the three sub-states) is OPEN.
type ACPReopenOutcome struct {
	ClosureState *string
	Open         bool
}

// ACPReopenCheckRequest is the body of POST /acp/reopen-check, the daily
// safety net over every project ACP suspended. Projects are taken in id
// order after Cursor (empty: from the start), at most Limit of them (default
// 10, at most 50); a call that runs short of time stops early.
type ACPReopenCheckRequest struct {
	Cursor string `json:"cursor,omitempty"`
	Limit  int    `json:"limit,omitempty"`
}

// ACPReopenCheckResponse reports one page of the daily check. Checked is
// every project looked at; Reopened those with a track set back to Open;
// Finished those a person had already set back to Open, now finished
// (Salesforce Open; the email queued only for a suspension in the last 7
// days); SkippedSetByHand those left alone as set by hand (to anything but
// Open, or to Open while a track ACP suspended is still due; one set to Open
// and now renewed or paid is reopened and counted in Reopened); FailedProjectIDs those whose check
// failed (the error is logged). More is true while projects are left: call
// again with NextCursor as the cursor. More false means every project is done.
type ACPReopenCheckResponse struct {
	Checked          int      `json:"checked"`
	Reopened         int      `json:"reopened"`
	Finished         int      `json:"finished"`
	SkippedSetByHand int      `json:"skippedSetByHand"`
	Failed           int      `json:"failed"`
	FailedProjectIDs []string `json:"failedProjectIds"`
	NextCursor       string   `json:"nextCursor"`
	More             bool     `json:"more"`
}
