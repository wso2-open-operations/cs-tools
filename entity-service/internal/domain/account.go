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
