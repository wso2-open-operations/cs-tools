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

// RecordCaseGitIssueRequest is POST /cases/{caseId}/github-issue-records:
// a Git issue the CSM portal backend has just filed from the case.
type RecordCaseGitIssueRequest struct {
	// Repository is owner/repo.
	Repository  string `json:"repository"`
	IssueNumber int    `json:"issueNumber"`
	IssueURL    string `json:"issueUrl"`
	// IssueType is the dialog's type label (Type/Patch, ...), optional.
	IssueType string `json:"issueType,omitempty"`
	// Priority is P0-P3, or the dialog's priority label
	// ("Priority/Immediate(P0)"); optional.
	Priority    string `json:"priority,omitempty"`
	ProductName string `json:"productName,omitempty"`
}

// CaseGitHubIssue is a recorded Git issue.
type CaseGitIssueRecord struct {
	ID          string `json:"id"`
	CaseID      string `json:"caseId"`
	Repository  string `json:"repository"`
	IssueNumber int    `json:"issueNumber"`
	IssueURL    string `json:"issueUrl"`
	IssueType   string `json:"issueType,omitempty"`
	Priority    string `json:"priority,omitempty"`
	ProductName string `json:"productName,omitempty"`
	OpenedBy    string `json:"openedBy"`
	OpenedOn    string `json:"openedOn"`
	// Created is false when the issue was already recorded: nothing was
	// written and no event was published.
	Created bool `json:"created"`
}
