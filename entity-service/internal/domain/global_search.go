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

// --- global metadata and search ---

// FeedbackEmojiChip is a selectable follow-up option shown under a feedback emoji.
type FeedbackEmojiChip struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Value string `json:"value"`
}

// FeedbackEmoji is one of the emoji choices offered on the case feedback form.
type FeedbackEmoji struct {
	ID              string              `json:"id"`
	Name            string              `json:"name"`
	Value           string              `json:"value"`
	UnselectedImage string              `json:"unselectedImage"`
	SelectedImage   string              `json:"selectedImage"`
	Chips           []FeedbackEmojiChip `json:"chips"`
}

// SystemMetadataResponse is the response for GET /metadata — system-wide
// reference data used across the frontend (not project- or case-scoped).
type SystemMetadataResponse struct {
	TimeZones      []ChoiceListItem     `json:"timeZones"`
	ProjectTypes   []ReferenceTableItem `json:"projectTypes"`
	FeedbackEmojis []FeedbackEmoji      `json:"feedbackEmojies"`
}

// GlobalSearchFilters holds the optional filter criteria for POST /search.
// Tables restricts which entity types are searched; valid values are
// "projects" and "cases" (both are searched when omitted).
type GlobalSearchFilters struct {
	SearchQuery string   `json:"searchQuery,omitempty"`
	Tables      []string `json:"tables,omitempty"`
}

// GlobalSearchSort specifies the sort field/order for POST /search.
type GlobalSearchSort struct {
	Field string `json:"field,omitempty"`
	Order string `json:"order,omitempty"`
}

// GlobalSearchRequest is the request body for POST /search. Every field is
// optional — an empty request body is valid and searches both tables with
// default pagination, matching the Ballerina reference.
type GlobalSearchRequest struct {
	Filters            *GlobalSearchFilters `json:"filters,omitempty"`
	SortBy             *GlobalSearchSort    `json:"sortBy,omitempty"`
	ProjectsPagination *Pagination          `json:"projectsPagination,omitempty"`
	CasesPagination    *Pagination          `json:"casesPagination,omitempty"`
}

// GlobalSearchProject is a project row in a global search result.
type GlobalSearchProject struct {
	ID                  string             `json:"id"`
	Name                string             `json:"name"`
	Description         *string            `json:"description"`
	Key                 string             `json:"key"`
	Type                ReferenceTableItem `json:"type"`
	CreatedOn           string             `json:"createdOn"`
	StartDate           *string            `json:"startDate"`
	EndDate             *string            `json:"endDate"`
	HasPdpSubscription  bool               `json:"hasPdpSubscription"`
	ClosureState        *string            `json:"closureState"`
	Account             ReferenceTableItem `json:"account"`
	ActiveChatsCount    int                `json:"activeChatsCount"`
	ActionRequiredCount int                `json:"actionRequiredCount"`
	OutstandingCount    int                `json:"outstandingCount"`
}

// GlobalSearchCase is a case row in a global search result.
type GlobalSearchCase struct {
	ID               string              `json:"id"`
	InternalID       string              `json:"internalId"`
	Number           string              `json:"number"`
	Title            *string             `json:"title"`
	Description      *string             `json:"description"`
	CreatedOn        string              `json:"createdOn"`
	CreatedBy        string              `json:"createdBy"`
	UpdatedOn        string              `json:"updatedOn"`
	Project          *ReferenceTableItem `json:"project"`
	CaseType         *ReferenceTableItem `json:"caseType"`
	State            *ChoiceListItem     `json:"state"`
	Severity         *ChoiceListItem     `json:"severity"`
	AssignedEngineer *ReferenceTableItem `json:"assignedEngineer"`
	Account          ReferenceTableItem  `json:"account"`
}

// GlobalSearchResponse is the response for POST /search.
type GlobalSearchResponse struct {
	Query         string                `json:"query"`
	ProjectsTotal int                   `json:"projectsTotal"`
	CasesTotal    int                   `json:"casesTotal"`
	Projects      []GlobalSearchProject `json:"projects"`
	Cases         []GlobalSearchCase    `json:"cases"`
}
