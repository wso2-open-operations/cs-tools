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
