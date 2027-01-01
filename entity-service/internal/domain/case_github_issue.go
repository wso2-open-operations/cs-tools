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

// CaseGithubIssueReason classifies why a GitHub issue is being filed from a case.
type CaseGithubIssueReason string

const (
	CaseGithubIssueReasonDefault   CaseGithubIssueReason = "default"
	CaseGithubIssueReasonMigration CaseGithubIssueReason = "migration"
	CaseGithubIssueReasonRDTicket  CaseGithubIssueReason = "rd_ticket"
)

// CaseGithubIssueRepoOverride explicitly overrides the product-based repo
// routing lookup for a GitHub issue.
type CaseGithubIssueRepoOverride struct {
	Owner string `json:"owner"`
	Repo  string `json:"repo"`
}

// CreateCaseGithubIssueRequest is the input for POST /cases/{id}/github-issues.
// CaseID is populated from the URL path parameter and is not part of the JSON body.
type CreateCaseGithubIssueRequest struct {
	CaseID         string                       `json:"-"`
	Reason         CaseGithubIssueReason        `json:"reason"`
	Title          string                       `json:"title"`
	Description    string                       `json:"description"`
	RepoOverride   *CaseGithubIssueRepoOverride `json:"repoOverride,omitempty"`
	UpdateLevel    *string                      `json:"updateLevel,omitempty"`
	PublicIssueURL *string                      `json:"publicIssueUrl,omitempty"`
	Regression     bool                         `json:"regression,omitempty"`
	HotFixRequired bool                         `json:"hotFixRequired,omitempty"`
	IssueTypeLabel *string                      `json:"issueTypeLabel,omitempty"`
	PriorityLevel  *string                      `json:"priorityLevel,omitempty"`
}

// CaseGithubIssueDetail holds the result of filing a GitHub issue from a case.
type CaseGithubIssueDetail struct {
	URL    string `json:"url"`
	Number int    `json:"number"`
	Repo   string `json:"repo"`
}

// CreateCaseGithubIssueResponse is the response for POST /cases/{id}/github-issues.
type CreateCaseGithubIssueResponse struct {
	Message string                `json:"message"`
	Issue   CaseGithubIssueDetail `json:"issue"`
}
