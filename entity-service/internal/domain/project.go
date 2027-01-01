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

import (
	"encoding/json"
	"time"
)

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
	// ProductIDs, ProductVersionIDs and DeploymentTypes keep the projects that
	// have an active deployment running an active deployed product that matches
	// ALL the lists that are set, on the SAME deployment (so "IS 5.2.0 in a
	// primary production deployment" does not match a project that has IS 5.2.0 in
	// QA and some other product in production). Within one list any value matches.
	// ProductIDs are product ids, ProductVersionIDs product version ids, and
	// DeploymentTypes the lower-case deployment types (DeploymentType*), matched
	// ignoring case. With only DeploymentTypes set, a project matches when it has
	// an active deployment of that type, whether or not it runs a product. A
	// deactivated deployment or deployed product never counts. Postgres only.
	ProductIDs        []string `json:"productIds,omitempty"`
	ProductVersionIDs []string `json:"productVersionIds,omitempty"`
	DeploymentTypes   []string `json:"deploymentTypes,omitempty"`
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
