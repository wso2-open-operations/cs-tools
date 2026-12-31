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
