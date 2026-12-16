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

package events

// TypeCaseGitHubIssueOpened is published on the operations topic
// (SRE_EVENT_HUB_TOPIC) when a Git issue filed from a case is recorded, and
// when the GitHub webhook shows a P0 issue in an SME team's repository
// (opened with the label, or given it later), case or no case:
// csm-notification-service calls the SME leads of the team that owns the
// repository when the issue is P0. Keyed by the case id; an issue with no
// case has caseId and caseNumber empty, openedBy "github:<login>", and is
// keyed by md5("github-issue:<owner/repo>#<n>").
const TypeCaseGitHubIssueOpened Type = "case.github_issue_opened"

// CaseGitHubIssueOpenedPayload mirrors csm-notification-service's copy field
// for field (it decodes strictly; keep the two in step).
type CaseGitHubIssueOpenedPayload struct {
	CaseID     string `json:"caseId"`
	CaseNumber string `json:"caseNumber"`
	WSO2CaseID string `json:"wso2CaseId,omitempty"`
	CaseTitle  string `json:"caseTitle,omitempty"`
	// Severity is the case's severity label (e.g. CRITICAL), when it has one.
	Severity string `json:"severity,omitempty"`
	// Repository is owner/repo; IssueNumber and IssueURL name the issue.
	Repository  string `json:"repository"`
	IssueNumber int    `json:"issueNumber"`
	IssueURL    string `json:"issueUrl"`
	// IssueType is the dialog's type label (Type/Patch, ...); Priority P0-P3.
	IssueType   string `json:"issueType,omitempty"`
	Priority    string `json:"priority,omitempty"`
	ProductName string `json:"productName,omitempty"`
	// OpenedBy is the engineer who filed it (an email); OpenedOn when, RFC3339.
	OpenedBy string `json:"openedBy"`
	OpenedOn string `json:"openedOn"`
}
