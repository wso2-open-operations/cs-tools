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

// IncidentFilterBranch is one branch of SearchIncidentsFilters.AnyOf.
type IncidentFilterBranch struct {
	Filters []IncidentFieldFilter `json:"filters"`
}

// IncidentFilterGroup is one parsed, ANDed branch of SearchIncidentsFilters.AnyOf
// (enum values already in their column form).
type IncidentFilterGroup struct {
	States, Priorities, Categories, ServiceIDs, AssignmentGroupIDs, AssignedUserIDs []string
}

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
