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

// ConversationState represents the state of a conversation. All six values are
// accepted as SearchConversationsFilters.States values — every state the SN
// choice list offers must be filterable, or a state present in the dropdown
// silently returns an unfiltered search. Writes are narrower: the five
// transition states (excluding OPEN) are accepted as
// UpdateConversationRequest.State, the allow-list PATCH /conversations/{id}
// enforces, matching the Ballerina reference's SN state keys 2-6 respectively.
// OPEN (SN state key 1) is a read-only state a conversation starts in and is
// never PATCHed back to.
type ConversationState string

const (
	ConversationStateOpen      ConversationState = "OPEN"
	ConversationStateActive    ConversationState = "ACTIVE"
	ConversationStateResolved  ConversationState = "RESOLVED"
	ConversationStateConverted ConversationState = "CONVERTED"
	ConversationStateAbandoned ConversationState = "ABANDONED"
	ConversationStateClosed    ConversationState = "CLOSED"
)

// ConversationSortField enumerates the columns available for sorting conversation search results.
type ConversationSortField string

const (
	ConversationSortFieldCreatedOn ConversationSortField = "createdOn"
	ConversationSortFieldUpdatedOn ConversationSortField = "updatedOn"
)

// ConversationSortOrder controls the sort direction for conversation search.
type ConversationSortOrder string

const (
	ConversationSortOrderAsc  ConversationSortOrder = "asc"
	ConversationSortOrderDesc ConversationSortOrder = "desc"
)

// ConversationSort specifies the sort field and direction for conversation search results.
type ConversationSort struct {
	Field ConversationSortField `json:"field"`
	Order ConversationSortOrder `json:"order"`
}

// SearchConversationsFilters holds all optional filter criteria for a conversation search.
type SearchConversationsFilters struct {
	ProjectIDs  []string            `json:"projectIds"`
	States      []ConversationState `json:"states"`
	SearchQuery string              `json:"searchQuery"`
	// Number filters to the conversation whose human-readable number (e.g.
	// "CHAT0000012345") exactly matches (optional). Exact match against the
	// backing data source's number field, routed as a first-class filter
	// rather than through the free-text SearchQuery scan.
	Number      *string `json:"number,omitempty"`
	CreatedByMe bool    `json:"createdByMe"`
	// CreatedBy filters to conversations initiated by any of these email
	// addresses (optional). Independent of CreatedByMe, which always scopes
	// to the caller.
	CreatedBy []string `json:"createdBy,omitempty"`
	// StartUpdatedDate / EndUpdatedDate bound the conversation's last update
	// time, inclusive (optional). A conversation has no resolved-on column, so
	// "resolved in the last 30 days" is States [resolved] with a
	// StartUpdatedDate 30 days back, the same definition
	// ProjectConversationStatsResponse.ResolvedPastThirtyDays counts.
	StartUpdatedDate *time.Time `json:"startUpdatedDate,omitempty"`
	EndUpdatedDate   *time.Time `json:"endUpdatedDate,omitempty"`
}

// SearchConversationsRequest is the input for POST /conversations/search.
type SearchConversationsRequest struct {
	Filters    SearchConversationsFilters `json:"filters"`
	SortBy     ConversationSort           `json:"sortBy"`
	Pagination Pagination                 `json:"pagination"`
	// SkipTotal asks the search not to count every matching record. The response's
	// total is then TotalNotComputed (-1) and only the requested page is read.
	// For callers that never show a total, such as global search.
	SkipTotal bool `json:"skipTotal,omitempty"`
}

// SearchConversationView is the conversation representation returned in search results.
type SearchConversationView struct {
	ID             *string        `json:"id"`
	Number         *string        `json:"number"`
	InitialMessage *string        `json:"initialMessage"`
	MessageCount   int            `json:"messageCount"`
	Project        *EntityRef     `json:"project"`
	Case           *EntityRef     `json:"case"`
	State          *string        `json:"state"`
	CreatedOn      string         `json:"createdOn"`
	CreatedBy      *UserReference `json:"createdBy"`
}

// SearchConversationsResponse is the paginated result of a conversation search.
type SearchConversationsResponse struct {
	Conversations []SearchConversationView `json:"conversations"`
	Total         int                      `json:"total"`
	Offset        int                      `json:"offset"`
	Limit         int                      `json:"limit"`
}

// ConversationDetails is the response for GET /conversations/{id}.
type ConversationDetails struct {
	ID             string     `json:"id"`
	Number         *string    `json:"number"`
	InitialMessage *string    `json:"initialMessage"`
	MessageCount   int        `json:"messageCount"`
	Project        *EntityRef `json:"project"`
	Case           *EntityRef `json:"case"`
	State          *string    `json:"state"`
	CreatedOn      string     `json:"createdOn"`
	CreatedBy      string     `json:"createdBy"`
	UpdatedOn      string     `json:"updatedOn"`
	UpdatedBy      string     `json:"updatedBy"`
}

// CreateConversationRequest is the request body for POST /conversations.
type CreateConversationRequest struct {
	ProjectID      string `json:"projectId"`
	InitialMessage string `json:"initialMessage"`
}

// CreatedConversation is the conversation summary returned after creation.
type CreatedConversation struct {
	ID        string  `json:"id"`
	Number    string  `json:"number"`
	CreatedBy string  `json:"createdBy"`
	CreatedOn string  `json:"createdOn"`
	State     *string `json:"state"`
}

// CreateConversationResponse is the response for POST /conversations.
type CreateConversationResponse struct {
	Message      string              `json:"message"`
	Conversation CreatedConversation `json:"conversation"`
}

// UpdateConversationRequest is the request body for PATCH /conversations/{id}.
// State must be one of ACTIVE, RESOLVED, CONVERTED, ABANDONED, or CLOSED —
// the same allow-list the Ballerina reference enforces inline (SN state keys
// 2-6), translated here to this package's string-enum convention rather than
// exposing the raw SN integer.
type UpdateConversationRequest struct {
	State ConversationState `json:"state"`
}

// UpdatedConversation is the conversation summary returned after an update.
type UpdatedConversation struct {
	ID        string  `json:"id"`
	Number    *string `json:"number"`
	UpdatedOn string  `json:"updatedOn"`
	UpdatedBy string  `json:"updatedBy"`
	State     *string `json:"state"`
}

// UpdateConversationResponse is the response for PATCH /conversations/{id}.
type UpdateConversationResponse struct {
	Message      string              `json:"message"`
	Conversation UpdatedConversation `json:"conversation"`
}
