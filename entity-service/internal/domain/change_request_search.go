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
