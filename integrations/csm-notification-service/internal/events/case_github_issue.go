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

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// TypeCaseGitHubIssueOpened is published by entity-service on the operations
// topic (sre-events) when a Git issue filed from a case is recorded, and when
// a P0 issue is seen on GitHub in an SME team's repository (opened with the
// label or given it later), case or no case; a P0 one calls the SME leads of
// the team that owns its repository (flows/sme.flow.yaml).
const TypeCaseGitHubIssueOpened Type = "case.github_issue_opened"

// CaseGitHubIssueOpenedPayload mirrors entity-service's
// internal/events/case_github_issue.go field for field (decoded strictly;
// keep the two in step). The envelope's entityId is the case id. An issue
// seen on GitHub with no case behind it has caseId and caseNumber empty, and
// an entityId of its own; openedBy is then "github:<login>".
type CaseGitHubIssueOpenedPayload struct {
	CaseID      string `json:"caseId"`
	CaseNumber  string `json:"caseNumber"`
	WSO2CaseID  string `json:"wso2CaseId,omitempty"`
	CaseTitle   string `json:"caseTitle,omitempty"`
	Severity    string `json:"severity,omitempty"`
	Repository  string `json:"repository"`
	IssueNumber int    `json:"issueNumber"`
	IssueURL    string `json:"issueUrl"`
	IssueType   string `json:"issueType,omitempty"`
	Priority    string `json:"priority,omitempty"`
	ProductName string `json:"productName,omitempty"`
	OpenedBy    string `json:"openedBy"`
	OpenedOn    string `json:"openedOn"`
}

var gitIssueRepositoryRe = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)

func validateCaseGitHubIssueOpened(entityID string, p CaseGitHubIssueOpenedPayload) error {
	t := TypeCaseGitHubIssueOpened
	if p.Repository == "" || p.IssueURL == "" || p.OpenedBy == "" || p.OpenedOn == "" ||
		(p.CaseID != "" && p.CaseNumber == "") {
		return fmt.Errorf("events: missing required field for %s", t)
	}
	if p.CaseID != "" && entityID != "" && entityID != p.CaseID {
		return fmt.Errorf("events: %s entityId does not match payload caseId", t)
	}
	if !gitIssueRepositoryRe.MatchString(p.Repository) || p.IssueNumber <= 0 {
		return fmt.Errorf("events: %s repository or issue number is not valid", t)
	}
	if !strings.HasPrefix(p.IssueURL, "https://github.com/") {
		return fmt.Errorf("events: %s issueUrl is not a GitHub link", t)
	}
	if _, err := time.Parse(time.RFC3339, p.OpenedOn); err != nil {
		return fmt.Errorf("events: %s openedOn %q is not RFC3339", t, p.OpenedOn)
	}
	return nil
}
