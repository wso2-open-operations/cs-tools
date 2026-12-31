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

// CreateServiceRequestFromIssueRequest is the body of
// POST /github/service-requests.
//
// The same information servicenow_create_case.yml puts in its payload, minus
// everything the server can work out for itself: the account comes from the
// repository mapping, the catalog and sr_type from the title and labels. A
// caller sends what only it knows -- which issue, in which repository.
type CreateServiceRequestFromIssueRequest struct {
	Owner       string   `json:"owner"`
	Repository  string   `json:"repository"`
	IssueNumber int      `json:"issueNumber"`
	Title       string   `json:"title"`
	Body        string   `json:"body"`
	Labels      []string `json:"labels,omitempty"`
	// Author is the GitHub login that raised it, recorded as created_by.
	Author string `json:"author,omitempty"`
}

// CreateServiceRequestFromIssueResponse names the record that was created.
type CreateServiceRequestFromIssueResponse struct {
	Message string `json:"message"`
	ID      string `json:"id"`
	// Number is absent when the request matched a record that already existed:
	// this endpoint looks that up by issue number, which does not read it.
	Number string `json:"number,omitempty"`
	// Created distinguishes a new record from one that already existed, so a
	// caller retrying after a timeout can tell without parsing Message.
	Created bool `json:"created"`
}

// SetIssueSeverityRequest is the body of PUT /github/service-requests/{owner}/{repository}/{issueNumber}/severity.
type SetIssueSeverityRequest struct {
	Severity CaseSeverity `json:"severity"`
}

// SetIssueSeverityResponse names the service request whose severity was set.
type SetIssueSeverityResponse struct {
	Message  string       `json:"message"`
	ID       string       `json:"id"`
	Severity CaseSeverity `json:"severity"`
}
