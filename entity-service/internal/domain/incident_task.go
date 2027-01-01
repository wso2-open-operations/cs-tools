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
