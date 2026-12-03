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
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/service"
)

// smeSvcSpy is the SME service behind the handler: it records the calls.
type smeSvcSpy struct {
	service.SMEGitIssueAlertService
	calls []string
}

func (s *smeSvcSpy) SetLead(_ context.Context, key, user string, _ domain.SetSMEGitIssueLeadRequest) (domain.SMEGitIssueTeam, error) {
	s.calls = append(s.calls, "lead "+key+" "+user)
	return domain.SMEGitIssueTeam{Key: key}, nil
}
func (s *smeSvcSpy) UpdateSettings(context.Context, domain.UpdateSMEGitIssueSettingsRequest) (domain.SMEGitIssueSettings, error) {
	s.calls = append(s.calls, "settings")
	return domain.SMEGitIssueSettings{}, nil
}
func (s *smeSvcSpy) CreateTeam(context.Context, domain.CreateSMEGitIssueTeamRequest) (domain.SMEGitIssueTeam, error) {
	s.calls = append(s.calls, "create")
	return domain.SMEGitIssueTeam{}, nil
}
func (s *smeSvcSpy) UpdateTeam(_ context.Context, key string, _ domain.UpdateSMEGitIssueTeamRequest) (domain.SMEGitIssueTeam, error) {
	s.calls = append(s.calls, "patch "+key)
	return domain.SMEGitIssueTeam{}, nil
}

// Scenario: a body that is valid JSON but not an object (null above all,
// which would decode into "all products" for a lead) is a 400 on every SME
// write, and the service is never called; {} is still a valid lead body.
func TestSMEGitIssueAlertHandler_RefusesNonObjectBodies(t *testing.T) {
	req := func(method, body, key, user string) *http.Request {
		r := httptest.NewRequest(method, "/x", strings.NewReader(body))
		r.SetPathValue("teamKey", key)
		r.SetPathValue("userId", user)
		return r
	}
	for _, body := range []string{`null`, `[]`, `"x"`, `1`, ``} {
		spy := &smeSvcSpy{}
		h := NewSMEGitIssueAlertHandler(spy)
		for name, call := range map[string]func(http.ResponseWriter){
			"lead":     func(w http.ResponseWriter) { h.SetLead(w, req(http.MethodPut, body, "integration", "u1")) },
			"settings": func(w http.ResponseWriter) { h.UpdateSettings(w, req(http.MethodPut, body, "", "")) },
			"create":   func(w http.ResponseWriter) { h.CreateTeam(w, req(http.MethodPost, body, "", "")) },
			"patch":    func(w http.ResponseWriter) { h.UpdateTeam(w, req(http.MethodPatch, body, "integration", "")) },
		} {
			w := httptest.NewRecorder()
			call(w)
			if w.Code != http.StatusBadRequest {
				t.Errorf("%s with body %q: %d, want 400", name, body, w.Code)
			}
		}
		if len(spy.calls) != 0 {
			t.Fatalf("body %q reached the service: %v", body, spy.calls)
		}
	}
	spy := &smeSvcSpy{}
	w := httptest.NewRecorder()
	NewSMEGitIssueAlertHandler(spy).SetLead(w, req(http.MethodPut, ` {} `, "integration", "u1"))
	if w.Code != http.StatusOK || len(spy.calls) != 1 {
		t.Fatalf("{}: %d, calls %v", w.Code, spy.calls)
	}
}
