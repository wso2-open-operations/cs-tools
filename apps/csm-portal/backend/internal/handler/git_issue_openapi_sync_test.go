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

package handler

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// TestOpenAPI_CreateCaseGithubIssue_IdempotencyAndErrorResponses: the spec for
// POST /cases/{id}/github-issues describes the derived idempotency key the code
// uses, and documents the 409, 422 and 503 the git-internals path can return.
func TestOpenAPI_CreateCaseGithubIssue_IdempotencyAndErrorResponses(t *testing.T) {
	src, err := os.ReadFile("../../openapi.yaml")
	if err != nil {
		t.Fatalf("read openapi.yaml: %v", err)
	}
	s := string(src)
	start := strings.Index(s, "operationId: createCaseGithubIssue")
	if start < 0 {
		t.Fatal("createCaseGithubIssue not found in openapi.yaml")
	}
	op := s[start:]
	if end := strings.Index(op, "\n  /"); end >= 0 {
		op = op[:end]
	}
	if strings.Contains(op, "generates a new key per request") {
		t.Error("Idempotency-Key description still says the backend generates a new key per request")
	}
	if !strings.Contains(op, "derive") {
		t.Error("Idempotency-Key description does not say the key is derived")
	}
	for _, code := range []string{`"409":`, `"422":`, `"503":`} {
		if !strings.Contains(op, "\n        "+code) {
			t.Errorf("responses lack %s", code)
		}
	}
}

// TestOpenAPI_HotFixReasonEnumMatchesTheHandler: the hotFixReason enum in the
// spec lists exactly the reasons validateGitHubIssueChoices accepts.
func TestOpenAPI_HotFixReasonEnumMatchesTheHandler(t *testing.T) {
	src, err := os.ReadFile("../../openapi.yaml")
	if err != nil {
		t.Fatalf("read openapi.yaml: %v", err)
	}
	s := string(src)
	start := strings.Index(s, "\n        hotFixReason:\n")
	if start < 0 {
		t.Fatal("hotFixReason not found in openapi.yaml")
	}
	block := s[start+1:]
	enum := strings.Index(block, "          enum:\n")
	next := regexp.MustCompile(`\n {8}\S`).FindStringIndex(block) // the next property at the same depth
	if enum < 0 || (next != nil && enum > next[0]) {
		t.Fatal("hotFixReason has no enum")
	}
	var got []string
	for _, line := range strings.Split(block[enum+len("          enum:\n"):], "\n") {
		v, ok := strings.CutPrefix(line, "            - ")
		if !ok {
			break
		}
		got = append(got, v)
	}
	if strings.Join(got, "|") != strings.Join(gitHubHotfixReasons, "|") {
		t.Errorf("hotFixReason enum = %q, want %q", got, gitHubHotfixReasons)
	}
}
