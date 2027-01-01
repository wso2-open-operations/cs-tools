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

// GroupParentRef is the parent group reference within a group.
type GroupParentRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Group is a single group entry returned in a search response.
type Group struct {
	ID     string          `json:"id"`
	Name   string          `json:"name"`
	Active bool            `json:"active"`
	Parent *GroupParentRef `json:"parent"`
}

// GroupManagerRef is the manager of a group, as shown on its detail.
type GroupManagerRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// GroupMember is one active INTERNAL member of a group, as shown on its detail.
type GroupMember struct {
	// ID is the member's "user".id.
	ID    string  `json:"id"`
	Name  string  `json:"name"`
	Email *string `json:"email"`
	// UserType is "user".user_type; always INTERNAL, as only internal users are
	// listed (the approver pools' own rule).
	UserType *string `json:"userType"`
	// Role is "lead" when the user leads the group (team_member.role) on any
	// of the membership rows that make them a member, else "member".
	Role *string `json:"role"`
}

// GroupDetail is the response for GET /groups/{id}: the "group" row and its
// active internal members (the people the approval pools can provision from),
// in name order. Total is len(Members).
type GroupDetail struct {
	ID          string           `json:"id"`
	Name        string           `json:"name"`
	Description *string          `json:"description"`
	Email       *string          `json:"email"`
	Manager     *GroupManagerRef `json:"manager"`
	Members     []GroupMember    `json:"members"`
	Total       int              `json:"total"`
}

// SearchGroupsFilters holds optional filter criteria for group searches.
type SearchGroupsFilters struct {
	SearchQuery string `json:"searchQuery,omitempty"`
	// SupportGroupsOnly limits the result to the groups an incident can be
	// created in with an explicit assignmentGroupId: active groups that are
	// the support group of at least one service. Their ids are "group" ids
	// (the ones assignmentGroupId takes), not team-registry ids, which the
	// search returns without this filter on the Postgres data source.
	SupportGroupsOnly bool `json:"supportGroupsOnly,omitempty"`
	// IncidentExtraGroupsOnly limits the result to the active groups the
	// deployment has configured as extra incident assignment groups (and none
	// when none are configured). Ids are "group" ids, as with SupportGroupsOnly.
	// The set may include a group that is also a service's support group, so it
	// can overlap SupportGroupsOnly results. It wins over SupportGroupsOnly when
	// both are set. Other data sources return an empty result.
	IncidentExtraGroupsOnly bool `json:"incidentExtraGroupsOnly,omitempty"`
}

// SearchGroupsRequest is the input for POST /groups/search.
type SearchGroupsRequest struct {
	Filters    *SearchGroupsFilters `json:"filters,omitempty"`
	Pagination Pagination           `json:"pagination"`
}

// SearchGroupsResponse is the paginated result of a groups search.
type SearchGroupsResponse struct {
	Groups []Group `json:"groups"`
	Total  int     `json:"total"`
	Offset int     `json:"offset"`
	Limit  int     `json:"limit"`
}
