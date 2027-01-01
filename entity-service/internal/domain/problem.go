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
