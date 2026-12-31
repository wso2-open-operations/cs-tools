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
