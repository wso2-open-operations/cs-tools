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

// TaskSummary is a single task record in a case's task list, returned by
// POST /cases/{id}/tasks/search.
//
// State is deliberately a plain *string, not a closed Go enum/const-validated
// type: ServiceNow's task state choice-list carries raw values beyond the
// well-known ones (e.g. an undocumented raw "0" has been observed live, which
// the Ballerina layer maps to "OTHER"). A closed enum would fail deserialization
// or drop data the moment SN returns a value we haven't enumerated. Known
// values as currently mapped by the upstream integration: "OPEN", "CLOSED",
// "OTHER" (fallback for any unmapped raw value), or nil if state is unset.
type TaskSummary struct {
	ID         string     `json:"id"`
	Subject    string     `json:"subject"`
	State      *string    `json:"state"`
	DueDate    *string    `json:"dueDate"`
	AssignedTo *EntityRef `json:"assignedTo"`
	UpdatedOn  string     `json:"updatedOn"`
}

// SearchCaseTasksRequest is the request body for POST /cases/{id}/tasks/search.
type SearchCaseTasksRequest struct {
	Pagination Pagination `json:"pagination"`
}

// SearchCaseTasksResponse is the response for POST /cases/{id}/tasks/search.
type SearchCaseTasksResponse struct {
	Tasks  []TaskSummary `json:"tasks"`
	Total  int           `json:"total"`
	Offset int           `json:"offset"`
	Limit  int           `json:"limit"`
}

// TaskDetail is the full task record returned by GET /tasks/{id}.
//
// RequestType/RequestTypeLabel and Environment/EnvironmentLabel follow the same
// plain-*string rule as TaskSummary.State above: these are ServiceNow choice-list
// fields (raw key + resolved label) and must not be modeled as closed enums for
// the same reason — an unmapped raw value must degrade to nil, not break the
// response. Known RequestType values are SN-configuration-dependent (e.g. "1"
// observed live for "Log Extraction"); Environment is currently unobserved live
// (nil) but follows the identical key/label shape.
type TaskDetail struct {
	ID                string         `json:"id"`
	Subject           string         `json:"subject"`
	State             *string        `json:"state"`
	DueDate           *string        `json:"dueDate"`
	VisibleToCustomer bool           `json:"visibleToCustomer"`
	AssignedTo        *EntityRef     `json:"assignedTo"`
	RequestType       *string        `json:"requestType"`
	RequestTypeLabel  *string        `json:"requestTypeLabel"`
	Environment       *string        `json:"environment"`
	EnvironmentLabel  *string        `json:"environmentLabel"`
	Product           *EntityRef     `json:"product"`
	ParentCase        *CaseNumberRef `json:"parentCase"`
	CreatedOn         string         `json:"createdOn"`
	UpdatedOn         string         `json:"updatedOn"`
}

// CreateCaseTaskRequest is the request body for POST /cases/{id}/tasks.
//
// Not yet available in the backing service: ServiceNow/Ballerina task support is
// read-only today (SearchCaseTasks/GetTask only). No Choreo endpoint exists yet
// to create a sn_customerservice_task record. This request/the CreateCaseTask
// service method are implemented so the entity-service side is ready the moment
// Ballerina adds the corresponding endpoint; until then, calling it returns a
// downstream error.
type CreateCaseTaskRequest struct {
	CaseID            string     `json:"-"`
	Subject           string     `json:"subject"`
	DueDate           *time.Time `json:"dueDate"`
	AssignedToEmail   *string    `json:"assignedToEmail"`
	VisibleToCustomer *bool      `json:"visibleToCustomer"`
}

// UpdateTaskRequest is the request body for PATCH /tasks/{id}. Exactly one of
// State, AssignedToEmail, or DueDate must be provided per request, following the
// same convention as UpdateCaseRequest.
//
// Not yet available in the backing service: same gap as CreateCaseTaskRequest
// above — no Choreo write endpoint exists yet for sn_customerservice_task.
type UpdateTaskRequest struct {
	ID              string     `json:"-"`
	State           *string    `json:"state"`
	AssignedToEmail *string    `json:"assignedToEmail"`
	DueDate         *time.Time `json:"dueDate"`
}

// TaskState represents the state of a task.
type TaskState string

const (
	TaskStateOpen   TaskState = "OPEN"
	TaskStateClosed TaskState = "CLOSED"
	TaskStateOther  TaskState = "OTHER"
)

// TaskSortField enumerates the columns available for sorting task search results.
type TaskSortField string

const (
	TaskSortFieldCreatedOn TaskSortField = "createdOn"
	TaskSortFieldUpdatedOn TaskSortField = "updatedOn"
)

// TaskSortOrder controls the sort direction for task search.
type TaskSortOrder string

const (
	TaskSortOrderAsc  TaskSortOrder = "asc"
	TaskSortOrderDesc TaskSortOrder = "desc"
)

// TaskSort specifies the sort field and direction for task search results.
type TaskSort struct {
	Field TaskSortField `json:"field"`
	Order TaskSortOrder `json:"order"`
}

// SearchTasksFilters holds all optional filter criteria for a task search.
type SearchTasksFilters struct {
	States          []TaskState `json:"states"`
	Types           []string    `json:"types"`
	AssignedUserIDs []string    `json:"assignedUserIds"`
	DueDateStart    *time.Time  `json:"dueDateStart"`
	DueDateEnd      *time.Time  `json:"dueDateEnd"`
}

// SearchTasksRequest is the input for POST /tasks/search.
type SearchTasksRequest struct {
	Filters    SearchTasksFilters `json:"filters"`
	SortBy     TaskSort           `json:"sortBy"`
	Pagination Pagination         `json:"pagination"`
}

// SearchTasksResponse is the paginated result of a task search.
type SearchTasksResponse struct {
	Tasks  []TaskSummary `json:"tasks"`
	Total  int           `json:"total"`
	Offset int           `json:"offset"`
	Limit  int           `json:"limit"`
}
