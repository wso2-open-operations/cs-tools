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
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

type statusSvcSpy struct {
	repo, number string
}

func (s *statusSvcSpy) Status(_ context.Context, repo, number string) (domain.SMEGitIssueStatus, error) {
	s.repo, s.number = repo, number
	if repo == "bad" {
		return domain.SMEGitIssueStatus{}, &apierror.ValidationError{Msg: "repository must be owner/name"}
	}
	return domain.SMEGitIssueStatus{Found: true, Closed: true, Assignees: []string{}}, nil
}

// Scenario: the query's repository and number reach the service and its
// answer is the body; a refused input is a 400.
func TestSMEGitIssueStatusHandler(t *testing.T) {
	spy := &statusSvcSpy{}
	h := NewSMEGitIssueStatusHandler(spy)
	w := httptest.NewRecorder()
	h.Get(w, httptest.NewRequest(http.MethodGet, "/sme-git-issues/status?repository=example-org/integration-repo&number=42", nil))
	if w.Code != http.StatusOK || spy.repo != "example-org/integration-repo" || spy.number != "42" {
		t.Fatalf("status %d, asked %q #%q", w.Code, spy.repo, spy.number)
	}
	var body domain.SMEGitIssueStatus
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || !body.Found || !body.Closed {
		t.Fatalf("body %s, %v", w.Body.String(), err)
	}
	w = httptest.NewRecorder()
	h.Get(w, httptest.NewRequest(http.MethodGet, "/sme-git-issues/status?repository=bad&number=1", nil))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("bad input: status %d", w.Code)
	}
}
