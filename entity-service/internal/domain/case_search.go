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
