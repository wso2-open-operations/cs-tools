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
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/middleware"
)

type fakeSMEClient struct {
	calls   []string
	putBody string
	err     error
}

func (f *fakeSMEClient) GetSMEGitIssueAlerts(context.Context) ([]byte, error) {
	f.calls = append(f.calls, "get")
	return []byte(`{"teams":[],"canEdit":true}`), f.err
}
func (f *fakeSMEClient) PutSMEGitIssueLead(_ context.Context, team, user string, body []byte) ([]byte, error) {
	f.calls = append(f.calls, "put "+team+" "+user)
	f.putBody = string(body)
	return []byte(`{"key":"` + team + `"}`), f.err
}
func (f *fakeSMEClient) DeleteSMEGitIssueLead(_ context.Context, team, user string) error {
	f.calls = append(f.calls, "delete "+team+" "+user)
	return f.err
}
func (f *fakeSMEClient) CreateSMEGitIssueTeam(_ context.Context, body []byte) ([]byte, error) {
	f.calls = append(f.calls, "create")
	f.putBody = string(body)
	return []byte(`{"key":"choreo"}`), f.err
}
func (f *fakeSMEClient) PatchSMEGitIssueTeam(_ context.Context, team string, body []byte) ([]byte, error) {
	f.calls = append(f.calls, "patch "+team)
	f.putBody = string(body)
	return []byte(`{"key":"` + team + `"}`), f.err
}
func (f *fakeSMEClient) PutSMEGitIssueMember(_ context.Context, team, user string) ([]byte, error) {
	f.calls = append(f.calls, "member "+team+" "+user)
	return []byte(`{"key":"` + team + `"}`), f.err
}
func (f *fakeSMEClient) DeleteSMEGitIssueMember(_ context.Context, team, user string) error {
	f.calls = append(f.calls, "unmember "+team+" "+user)
	return f.err
}
func (f *fakeSMEClient) PutSMEGitIssueSettings(_ context.Context, body []byte) ([]byte, error) {
	f.calls = append(f.calls, "settings")
	return body, f.err
}

func smeRequest(method, target, body string, teamKey, userID string) *http.Request {
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	r.SetPathValue("teamKey", teamKey)
	r.SetPathValue("userId", userID)
	return r.WithContext(middleware.WithUserInfo(r.Context(), &middleware.UserInfo{UserID: "u1", Email: "smeadmin@example.com"}))
}

const smeUser = "3f1c2b3a-1111-4c2d-9e8f-000000000001"

func TestSMEGitIssueAlerts_PassThrough(t *testing.T) {
	c := &fakeSMEClient{}
	h := NewSMEGitIssueAlertsHandler(c)

	w := httptest.NewRecorder()
	h.Get(w, smeRequest(http.MethodGet, "/team-schedule/sme-git-issue-alerts", "", "", ""))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"canEdit":true`) {
		t.Fatalf("get: %d %s", w.Code, w.Body.String())
	}

	w = httptest.NewRecorder()
	h.PutLead(w, smeRequest(http.MethodPut, "/x", `{"products":["WSO2 Integrator: BI"]}`, "integration", smeUser))
	if w.Code != http.StatusOK || c.putBody != `{"products":["WSO2 Integrator: BI"]}` {
		t.Fatalf("put: %d %s (forwarded %q)", w.Code, w.Body.String(), c.putBody)
	}

	w = httptest.NewRecorder()
	h.DeleteLead(w, smeRequest(http.MethodDelete, "/x", "", "integration", smeUser))
	if w.Code != http.StatusNoContent {
		t.Fatalf("delete: %d", w.Code)
	}
}

func TestSMEGitIssueAlerts_RefusesBadPathsWithoutCallingUpstream(t *testing.T) {
	for _, tc := range []struct{ team, user string }{
		{"Integration", smeUser},      // upper case is not a key
		{"../teams", smeUser},         // path tricks
		{"integration", "not-a-uuid"}, // bad id
	} {
		c := &fakeSMEClient{}
		w := httptest.NewRecorder()
		NewSMEGitIssueAlertsHandler(c).PutLead(w, smeRequest(http.MethodPut, "/x", `{}`, tc.team, tc.user))
		if w.Code != http.StatusBadRequest || len(c.calls) != 0 {
			t.Fatalf("%q/%q: %d, calls %v", tc.team, tc.user, w.Code, c.calls)
		}
	}
}

func TestSMEGitIssueAlerts_ShowsTheEntityServicesRefusal(t *testing.T) {
	c := &fakeSMEClient{err: &apierror.Error{StatusCode: http.StatusForbidden,
		Body: `{"message":"only an SME rota admin, the CS head or a portal admin can change SME Git issue alerts"}`}}
	w := httptest.NewRecorder()
	NewSMEGitIssueAlertsHandler(c).PutSettings(w, smeRequest(http.MethodPut, "/x", `{"enabled":true}`, "", ""))
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "SME rota admin") {
		t.Fatalf("got %d %s", w.Code, w.Body.String())
	}
}

// Scenario: an anonymous request is a 401 on every route, even with a path
// that would be a 400, and entity-service is never called.
func TestSMEGitIssueAlerts_AnonymousIs401BeforeThePath(t *testing.T) {
	anon := func(method string) *http.Request {
		r := httptest.NewRequest(method, "/x", strings.NewReader(`{}`))
		r.SetPathValue("teamKey", "Not A Key")
		r.SetPathValue("userId", "not-a-uuid")
		return r
	}
	c := &fakeSMEClient{}
	h := NewSMEGitIssueAlertsHandler(c)
	for name, call := range map[string]func(http.ResponseWriter){
		"get":      func(w http.ResponseWriter) { h.Get(w, anon(http.MethodGet)) },
		"put lead": func(w http.ResponseWriter) { h.PutLead(w, anon(http.MethodPut)) },
		"delete":   func(w http.ResponseWriter) { h.DeleteLead(w, anon(http.MethodDelete)) },
		"settings": func(w http.ResponseWriter) { h.PutSettings(w, anon(http.MethodPut)) },
		"create":   func(w http.ResponseWriter) { h.CreateTeam(w, anon(http.MethodPost)) },
		"patch":    func(w http.ResponseWriter) { h.PatchTeam(w, anon(http.MethodPatch)) },
		"member":   func(w http.ResponseWriter) { h.PutMember(w, anon(http.MethodPut)) },
		"unmember": func(w http.ResponseWriter) { h.DeleteMember(w, anon(http.MethodDelete)) },
	} {
		w := httptest.NewRecorder()
		call(w)
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s: %d, want 401", name, w.Code)
		}
	}
	if len(c.calls) != 0 {
		t.Fatalf("called entity-service: %v", c.calls)
	}
}

// Scenario: a stale settings save (someone else saved first) keeps its 409
// and entity-service's message, which the tab shows with Reload.
func TestSMEGitIssueAlerts_StaleSettingsSaveIs409(t *testing.T) {
	c := &fakeSMEClient{err: &apierror.Error{StatusCode: http.StatusConflict,
		Body: `{"message":"The SME call settings were changed by someone@example.com after you opened them. Reload to see the change, then save again."}`}}
	w := httptest.NewRecorder()
	NewSMEGitIssueAlertsHandler(c).PutSettings(w, smeRequest(http.MethodPut, "/x", `{"enabled":true,"expectedUpdatedOn":"2026-12-01T10:00:00.123456Z"}`, "", ""))
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "Reload to see the change") {
		t.Fatalf("got %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(c.calls[0], "settings") {
		t.Fatalf("calls %v", c.calls)
	}
}

// Scenario: the team and member routes forward to entity-service: a new team
// is a 201 with the body forwarded unchanged; a rename is forwarded under its
// key; a member is put on and taken off.
func TestSMEGitIssueAlerts_TeamsAndMembersPassThrough(t *testing.T) {
	c := &fakeSMEClient{}
	h := NewSMEGitIssueAlertsHandler(c)
	w := httptest.NewRecorder()
	h.CreateTeam(w, smeRequest(http.MethodPost, "/x", `{"name":"Choreo","key":"choreo","repository":"example-org/choreo"}`, "", ""))
	if w.Code != http.StatusCreated || c.putBody != `{"name":"Choreo","key":"choreo","repository":"example-org/choreo"}` {
		t.Fatalf("create: %d, forwarded %q", w.Code, c.putBody)
	}
	w = httptest.NewRecorder()
	h.PatchTeam(w, smeRequest(http.MethodPatch, "/x", `{"name":"Choreo SME"}`, "choreo", ""))
	if w.Code != http.StatusOK || c.calls[len(c.calls)-1] != "patch choreo" {
		t.Fatalf("patch: %d, calls %v", w.Code, c.calls)
	}
	w = httptest.NewRecorder()
	h.PutMember(w, smeRequest(http.MethodPut, "/x", "", "choreo", smeUser))
	if w.Code != http.StatusOK || c.calls[len(c.calls)-1] != "member choreo "+smeUser {
		t.Fatalf("member: %d, calls %v", w.Code, c.calls)
	}
	w = httptest.NewRecorder()
	h.DeleteMember(w, smeRequest(http.MethodDelete, "/x", "", "choreo", smeUser))
	if w.Code != http.StatusNoContent || c.calls[len(c.calls)-1] != "unmember choreo "+smeUser {
		t.Fatalf("unmember: %d, calls %v", w.Code, c.calls)
	}
}

// Scenario: a bad team key or user id on the team and member routes is a 400
// and entity-service is not called.
func TestSMEGitIssueAlerts_TeamsAndMembersRefuseBadPaths(t *testing.T) {
	c := &fakeSMEClient{}
	h := NewSMEGitIssueAlertsHandler(c)
	for name, call := range map[string]func(http.ResponseWriter){
		"patch bad key":  func(w http.ResponseWriter) { h.PatchTeam(w, smeRequest(http.MethodPatch, "/x", `{}`, "../teams", "")) },
		"member bad key": func(w http.ResponseWriter) { h.PutMember(w, smeRequest(http.MethodPut, "/x", "", "Choreo", smeUser)) },
		"member bad id": func(w http.ResponseWriter) {
			h.DeleteMember(w, smeRequest(http.MethodDelete, "/x", "", "choreo", "nope"))
		},
	} {
		w := httptest.NewRecorder()
		call(w)
		if w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", name, w.Code)
		}
	}
	if len(c.calls) != 0 {
		t.Fatalf("called entity-service: %v", c.calls)
	}
}

// Scenario: entity-service's reasons reach the tab: a key or repository
// already used (409), and a lead who cannot be taken off the team (409).
func TestSMEGitIssueAlerts_TeamAndMemberRefusalsKeepTheReason(t *testing.T) {
	c := &fakeSMEClient{err: &apierror.Error{StatusCode: http.StatusConflict,
		Body: `{"message":"The repository example-org/choreo is already used by another team"}`}}
	w := httptest.NewRecorder()
	NewSMEGitIssueAlertsHandler(c).CreateTeam(w, smeRequest(http.MethodPost, "/x", `{}`, "", ""))
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "already used by another team") {
		t.Fatalf("create: %d %s", w.Code, w.Body.String())
	}
	c.err = &apierror.Error{StatusCode: http.StatusConflict,
		Body: `{"message":"That person is an SME lead of this team: remove them as a lead first."}`}
	w = httptest.NewRecorder()
	NewSMEGitIssueAlertsHandler(c).DeleteMember(w, smeRequest(http.MethodDelete, "/x", "", "choreo", smeUser))
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "remove them as a lead first") {
		t.Fatalf("unmember: %d %s", w.Code, w.Body.String())
	}
}

// Scenario: an entity-service refusal is logged by its status, never its
// body: a stale settings save's 409 names who saved last, and that email must
// not reach the logs (the editor still gets the message).
func TestSMEGitIssueAlerts_LogsTheStatusNotTheBody(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	c := &fakeSMEClient{err: &apierror.Error{StatusCode: http.StatusConflict,
		Body: `{"message":"The SME call settings were changed by last.editor@example.com after you opened them."}`}}
	h := NewSMEGitIssueAlertsHandler(c)
	for name, call := range map[string]func(http.ResponseWriter){
		"get": func(w http.ResponseWriter) { h.Get(w, smeRequest(http.MethodGet, "/x", "", "", "")) },
		"settings": func(w http.ResponseWriter) {
			h.PutSettings(w, smeRequest(http.MethodPut, "/x", `{"enabled":true}`, "", ""))
		},
		"lead": func(w http.ResponseWriter) {
			h.PutLead(w, smeRequest(http.MethodPut, "/x", `{}`, "integration", smeUser))
		},
		"delete": func(w http.ResponseWriter) {
			h.DeleteLead(w, smeRequest(http.MethodDelete, "/x", "", "integration", smeUser))
		},
		"create": func(w http.ResponseWriter) { h.CreateTeam(w, smeRequest(http.MethodPost, "/x", `{}`, "", "")) },
		"patch": func(w http.ResponseWriter) {
			h.PatchTeam(w, smeRequest(http.MethodPatch, "/x", `{}`, "integration", ""))
		},
		"member": func(w http.ResponseWriter) {
			h.PutMember(w, smeRequest(http.MethodPut, "/x", "", "integration", smeUser))
		},
		"unmember": func(w http.ResponseWriter) {
			h.DeleteMember(w, smeRequest(http.MethodDelete, "/x", "", "integration", smeUser))
		},
	} {
		buf.Reset()
		w := httptest.NewRecorder()
		call(w)
		if strings.Contains(buf.String(), "@example.com") || !strings.Contains(buf.String(), "status=409") {
			t.Errorf("%s logged %q", name, buf.String())
		}
	}
	w := httptest.NewRecorder()
	h.PutSettings(w, smeRequest(http.MethodPut, "/x", `{"enabled":true}`, "", ""))
	if !strings.Contains(w.Body.String(), "last.editor@example.com") {
		t.Fatalf("the editor lost the message: %s", w.Body.String())
	}
}

// Scenario: a PUT body that is valid JSON but not an object ([] or null) is a
// 400 and is not forwarded; {} is still a valid lead body (all products).
func TestSMEGitIssueAlerts_RefusesNonObjectBodies(t *testing.T) {
	for _, body := range []string{`[]`, `null`, `"x"`, `1`} {
		c := &fakeSMEClient{}
		h := NewSMEGitIssueAlertsHandler(c)
		w := httptest.NewRecorder()
		h.PutSettings(w, smeRequest(http.MethodPut, "/x", body, "", ""))
		w2 := httptest.NewRecorder()
		h.PutLead(w2, smeRequest(http.MethodPut, "/x", body, "integration", smeUser))
		w3 := httptest.NewRecorder()
		h.CreateTeam(w3, smeRequest(http.MethodPost, "/x", body, "", ""))
		w4 := httptest.NewRecorder()
		h.PatchTeam(w4, smeRequest(http.MethodPatch, "/x", body, "integration", ""))
		if w.Code != http.StatusBadRequest || w2.Code != http.StatusBadRequest || w3.Code != http.StatusBadRequest ||
			w4.Code != http.StatusBadRequest || len(c.calls) != 0 {
			t.Fatalf("body %s: settings %d, lead %d, create %d, patch %d, calls %v", body, w.Code, w2.Code, w3.Code, w4.Code, c.calls)
		}
	}
	c := &fakeSMEClient{}
	w := httptest.NewRecorder()
	NewSMEGitIssueAlertsHandler(c).PutLead(w, smeRequest(http.MethodPut, "/x", ` {} `, "integration", smeUser))
	if w.Code != http.StatusOK {
		t.Fatalf("{}: %d", w.Code)
	}
}
