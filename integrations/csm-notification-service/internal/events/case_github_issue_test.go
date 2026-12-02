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
	"strings"
	"testing"
)

func TestValidate_CaseGitHubIssueOpened(t *testing.T) {
	good := `{"caseId":"c1","caseNumber":"CS0001","repository":"example-org/integration-repo","issueNumber":42,` +
		`"issueUrl":"https://github.com/example-org/integration-repo/issues/42","priority":"P0",` +
		`"openedBy":"engineer@example.com","openedOn":"2026-12-01T10:00:00Z"}`
	if err := Validate("c1", TypeCaseGitHubIssueOpened, []byte(good)); err != nil {
		t.Fatalf("valid payload refused: %v", err)
	}
	if !TypeCaseGitHubIssueOpened.IsKnown() {
		t.Fatal("type not in KnownTypes")
	}
	for name, tc := range map[string]struct{ entity, raw string }{
		"unknown field":    {"c1", strings.Replace(good, `"priority"`, `"surprise":1,"priority"`, 1)},
		"other case":       {"c2", good},
		"no case number":   {"c1", strings.Replace(good, `"caseNumber":"CS0001",`, "", 1)},
		"bad repository":   {"c1", strings.Replace(good, `example-org/integration-repo","issueNumber"`, `integration-repo","issueNumber"`, 1)},
		"number zero":      {"c1", strings.Replace(good, `"issueNumber":42`, `"issueNumber":0`, 1)},
		"not a GitHub url": {"c1", strings.Replace(good, "https://github.com/", "https://example.com/", 1)},
		"bad time":         {"c1", strings.Replace(good, "2026-12-01T10:00:00Z", "yesterday", 1)},
	} {
		t.Run(name, func(t *testing.T) {
			if err := Validate(tc.entity, TypeCaseGitHubIssueOpened, []byte(tc.raw)); err == nil {
				t.Fatal("accepted; want an error")
			}
		})
	}
}

// Scenario: a P0 issue seen on GitHub with no case: caseId and caseNumber are
// empty and the entityId is the issue's own key, and it is accepted. A case
// id with no case number is still refused.
func TestValidate_CaseGitHubIssueOpened_NoCase(t *testing.T) {
	raw := `{"caseId":"","caseNumber":"","repository":"example-org/integration-repo","issueNumber":42,` +
		`"issueUrl":"https://github.com/example-org/integration-repo/issues/42","priority":"P0",` +
		`"openedBy":"github:reporter","openedOn":"2026-12-01T10:00:00Z"}`
	if err := Validate("6f1c2b3a-0000-4000-8000-000000000042", TypeCaseGitHubIssueOpened, []byte(raw)); err != nil {
		t.Fatalf("case-less payload refused: %v", err)
	}
	half := strings.Replace(raw, `"caseId":""`, `"caseId":"c1"`, 1)
	if err := Validate("c1", TypeCaseGitHubIssueOpened, []byte(half)); err == nil {
		t.Fatal("a case id with no case number was accepted")
	}
}
