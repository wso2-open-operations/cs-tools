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
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/entity"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/middleware"
)

const (
	pwiCaseID = "11111111-1111-1111-1111-111111111111"
	pwiItemID = "22222222-2222-2222-2222-222222222222"
)

func TestCreateCaseGithubIssue_GitInternalsForward(t *testing.T) {
	var gotCase string
	var gotBody []byte
	calls := 0
	mock := &mockEntityCaseClient{
		createCaseProductWorkItemFn: func(_ context.Context, caseID string, body []byte) ([]byte, error) {
			calls++
			gotCase, gotBody = caseID, body
			return []byte(`{"message":"GitHub issue created.","issue":{"url":"https://github.com/o/r/issues/7","number":7,"repo":"o/r"},"kind":"PRODUCT_DISCUSSION","workItem":{"id":"x","number":"PD0000001"}}`), nil
		},
		createCaseGithubIssueFn: func(context.Context, string, []byte) ([]byte, error) {
			t.Error("the entity service's github-issues route must not be called")
			return nil, nil
		},
	}
	post := func(h *CaseHandler, body string, hdr map[string]string) *httptest.ResponseRecorder {
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/"+pwiCaseID+"/github-issues", strings.NewReader(body)))
		r.SetPathValue("id", pwiCaseID)
		for k, v := range hdr {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		h.CreateCaseGithubIssue(w, r)
		return w
	}
	on := NewCaseHandler(mock).WithGitInternals(true).WithEngineeringClient(&mockEngineeringClient{})

	t.Run("rebuilds the body and uses the header key", func(t *testing.T) {
		calls = 0
		w := post(on, `{"title":"  Crash  ","description":"It fails.","reason":"migration","updateLevel":"U1","publicIssueUrl":"https://x/y","regression":true,"hotFixRequired":true,"issueTypeLabel":"Type/Discussion","priorityLevel":"Priority/High","onboardingInProgress":true,"repoOverride":{"owner":"a","repo":"b"},"unknownField":1}`,
			map[string]string{"Idempotency-Key": "my-key-1"})
		assertStatus(t, w, http.StatusCreated)
		if calls != 1 || gotCase != pwiCaseID {
			t.Fatalf("calls=%d case=%q", calls, gotCase)
		}
		var got map[string]any
		if err := json.Unmarshal(gotBody, &got); err != nil {
			t.Fatal(err)
		}
		want := map[string]any{"idempotencyKey": callerIdempotencyKey(testUser.UserID, "my-key-1"), "title": "Crash", "description": "It fails.", "reason": "migration", "updateLevel": "U1", "publicIssueUrl": "https://x/y", "regression": true, "hotFixRequired": true, "issueTypeLabel": "Type/Discussion", "priorityLevel": "Priority/High", "onboardingInProgress": true}
		if len(got) != len(want) {
			t.Errorf("forwarded body = %s", gotBody)
		}
		for k, v := range want {
			if got[k] != v {
				t.Errorf("%s = %v, want %v", k, got[k], v)
			}
		}
		resp := decodeJSON[map[string]any](t, w)
		if resp["kind"] != "PRODUCT_DISCUSSION" || resp["workItem"] == nil || resp["issue"] == nil {
			t.Errorf("response = %v", resp)
		}
	})

	t.Run("namespaces the header key by the signed-in user", func(t *testing.T) {
		keyFor := func(user *middleware.UserInfo) string {
			t.Helper()
			r := httptest.NewRequest(http.MethodPost, "/cases/"+pwiCaseID+"/github-issues", strings.NewReader(`{"title":"t"}`))
			r = r.WithContext(middleware.WithUserInfo(r.Context(), user))
			r.SetPathValue("id", pwiCaseID)
			r.Header.Set("Idempotency-Key", "shared-key")
			w := httptest.NewRecorder()
			on.CreateCaseGithubIssue(w, r)
			assertStatus(t, w, http.StatusCreated)
			var got struct {
				IdempotencyKey string `json:"idempotencyKey"`
			}
			if err := json.Unmarshal(gotBody, &got); err != nil {
				t.Fatal(err)
			}
			return got.IdempotencyKey
		}
		other := *testUser
		other.UserID = "another-user"
		a1, a2, b := keyFor(testUser), keyFor(testUser), keyFor(&other)
		if a1 != a2 {
			t.Errorf("same user and key gave %q and %q", a1, a2)
		}
		if a1 == b || a1 == "shared-key" || b == "shared-key" {
			t.Errorf("keys not namespaced by user: %q, %q", a1, b)
		}
		if len(a1) > 200 || !validIdempotencyKey(a1) {
			t.Errorf("forwarded key %q is not a valid key", a1)
		}
	})

	t.Run("derives a stable key from user, case and body when no header", func(t *testing.T) {
		keyOf := func(h *CaseHandler, caseID, body string) string {
			t.Helper()
			r := withUser(httptest.NewRequest(http.MethodPost, "/cases/"+caseID+"/github-issues", strings.NewReader(body)))
			r.SetPathValue("id", caseID)
			w := httptest.NewRecorder()
			h.CreateCaseGithubIssue(w, r)
			assertStatus(t, w, http.StatusCreated)
			var got struct {
				Key string `json:"idempotencyKey"`
			}
			_ = json.Unmarshal(gotBody, &got)
			return got.Key
		}
		const base = `{"title":"t","description":"d","reason":"r","updateLevel":"u","publicIssueUrl":"p","regression":false,"hotFixRequired":false,"issueTypeLabel":"Type/Discussion","priorityLevel":"Priority/High","onboardingInProgress":false}`
		k1 := keyOf(on, pwiCaseID, base)
		if !strings.HasPrefix(k1, "bff-") || len(k1) > 200 || !validIdempotencyKey(k1) {
			t.Fatalf("key = %q", k1)
		}
		if k2 := keyOf(on, pwiCaseID, base); k2 != k1 {
			t.Errorf("same request gave %q then %q", k1, k2)
		}
		// Field order and an ignored repoOverride do not change the key.
		if k := keyOf(on, pwiCaseID, `{"repoOverride":{"owner":"a","repo":"b"},"title":" t ","description":"d","reason":"r","updateLevel":"u","publicIssueUrl":"p","issueTypeLabel":"Type/Discussion","priorityLevel":"Priority/High"}`); k != k1 {
			t.Errorf("equivalent body gave a different key")
		}
		for field, changed := range map[string]string{
			"title":                `{"title":"t2","description":"d","reason":"r","updateLevel":"u","publicIssueUrl":"p","issueTypeLabel":"Type/Discussion","priorityLevel":"Priority/High"}`,
			"description":          `{"title":"t","description":"d2","reason":"r","updateLevel":"u","publicIssueUrl":"p","issueTypeLabel":"Type/Discussion","priorityLevel":"Priority/High"}`,
			"reason":               `{"title":"t","description":"d","reason":"r2","updateLevel":"u","publicIssueUrl":"p","issueTypeLabel":"Type/Discussion","priorityLevel":"Priority/High"}`,
			"updateLevel":          `{"title":"t","description":"d","reason":"r","updateLevel":"u2","publicIssueUrl":"p","issueTypeLabel":"Type/Discussion","priorityLevel":"Priority/High"}`,
			"publicIssueUrl":       `{"title":"t","description":"d","reason":"r","updateLevel":"u","publicIssueUrl":"p2","issueTypeLabel":"Type/Discussion","priorityLevel":"Priority/High"}`,
			"issueTypeLabel":       `{"title":"t","description":"d","reason":"r","updateLevel":"u","publicIssueUrl":"p","issueTypeLabel":"Type/Feature","priorityLevel":"Priority/High"}`,
			"priorityLevel":        `{"title":"t","description":"d","reason":"r","updateLevel":"u","publicIssueUrl":"p","issueTypeLabel":"Type/Discussion","priorityLevel":"Priority/Low"}`,
			"regression":           `{"title":"t","description":"d","reason":"r","updateLevel":"u","publicIssueUrl":"p","issueTypeLabel":"Type/Discussion","priorityLevel":"Priority/High","regression":true}`,
			"hotFixRequired":       `{"title":"t","description":"d","reason":"r","updateLevel":"u","publicIssueUrl":"p","issueTypeLabel":"Type/Discussion","priorityLevel":"Priority/High","hotFixRequired":true}`,
			"onboardingInProgress": `{"title":"t","description":"d","reason":"r","updateLevel":"u","publicIssueUrl":"p","issueTypeLabel":"Type/Discussion","priorityLevel":"Priority/High","onboardingInProgress":true}`,
		} {
			if keyOf(on, pwiCaseID, changed) == k1 {
				t.Errorf("changing %s did not change the key", field)
			}
		}
		if keyOf(on, "33333333-3333-3333-3333-333333333333", base) == k1 {
			t.Error("a different case did not change the key")
		}
		// A different user gets a different key.
		other := *testUser
		other.UserID = "aaaaaaaa-7067-43dc-8578-802c8623af5d"
		r := httptest.NewRequest(http.MethodPost, "/cases/"+pwiCaseID+"/github-issues", strings.NewReader(base))
		r.SetPathValue("id", pwiCaseID)
		r = r.WithContext(middleware.WithUserInfo(r.Context(), &other))
		on.CreateCaseGithubIssue(httptest.NewRecorder(), r)
		var got struct {
			Key string `json:"idempotencyKey"`
		}
		_ = json.Unmarshal(gotBody, &got)
		if got.Key == k1 || got.Key == "" {
			t.Errorf("a different user got key %q (same as %q)", got.Key, k1)
		}
	})

	t.Run("rejects an invalid header key and bad bodies before any upstream call", func(t *testing.T) {
		calls = 0
		cases := []struct {
			name string
			body string
			hdr  map[string]string
		}{
			{"key too long", `{"title":"t"}`, map[string]string{"Idempotency-Key": strings.Repeat("k", 201)}},
			{"key with tab", `{"title":"t"}`, map[string]string{"Idempotency-Key": "a\tb"}},
			{"empty title", `{"title":"  "}`, nil},
			{"long title", `{"title":"` + strings.Repeat("a", 257) + `"}`, nil},
			{"long body", `{"title":"t","description":"` + strings.Repeat("a", 65537) + `"}`, nil},
			{"not an object", `[1]`, nil},
			{"title not text", `{"title":5}`, nil},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				assertStatus(t, post(on, tc.body, tc.hdr), http.StatusBadRequest)
			})
		}
		if calls != 0 {
			t.Errorf("entity called %d times", calls)
		}
	})

	t.Run("never touches the engineering client", func(t *testing.T) {
		eng := &mockEngineeringClient{}
		h := NewCaseHandler(mock).WithGitInternals(true).WithEngineeringClient(eng)
		assertStatus(t, post(h, `{"title":"t"}`, nil), http.StatusCreated)
		if len(eng.calls) != 0 {
			t.Errorf("engineering client called %d times", len(eng.calls))
		}
	})

	t.Run("maps entity errors", func(t *testing.T) {
		for _, tc := range []struct {
			err  error
			want int
			msg  string
			code string
		}{
			{&apierror.Error{StatusCode: 400, Body: `{"message":"No GitHub repository is mapped for this product."}`}, 400, "No GitHub repository is mapped for this product.", ""},
			{&apierror.Error{StatusCode: 409, Body: `{"message":"Another attempt is still running.","errorCode":"request_in_progress"}`}, 409, "Another attempt is still running.", "request_in_progress"},
			{&apierror.Error{StatusCode: 502, Body: `{"message":"secret upstream text"}`}, 503, "Failed to create GitHub issue.", ""},
			{&apierror.Error{StatusCode: 503, Body: `{"message":"The issue was created on GitHub but could not be recorded yet. Please retry the same request."}`}, 503, "The issue was created on GitHub but could not be recorded yet. Please retry the same request.", ""},
			{&apierror.Error{StatusCode: 503, Body: `<html>gateway</html>`}, 503, "Failed to create GitHub issue.", ""},
			{&apierror.Error{StatusCode: 500, Body: `secret`}, 500, "Failed to create GitHub issue.", ""},
			{&apierror.Error{StatusCode: 403, Body: `{"message":"internal only"}`}, 403, ErrMsgForbidden, ""},
			{&apierror.Error{StatusCode: 409, Body: `<html>Bad gateway page</html>`}, 409, "The request conflicts with the current state.", ""},
			{&apierror.Error{StatusCode: 409, Body: `{"errorCode":"x"}`}, 409, "The request conflicts with the current state.", "x"},
			{errors.New("boom"), 500, "Failed to create GitHub issue.", ""},
		} {
			m := &mockEntityCaseClient{createCaseProductWorkItemFn: func(context.Context, string, []byte) ([]byte, error) { return nil, tc.err }}
			w := post(NewCaseHandler(m).WithGitInternals(true), `{"title":"t"}`, nil)
			assertStatus(t, w, tc.want)
			body := decodeJSON[map[string]string](t, w)
			if body["message"] != tc.msg || body["errorCode"] != tc.code {
				t.Errorf("%v: body = %v", tc.err, body)
			}
		}
	})

	t.Run("flag off keeps the entity-service forward and never calls the new endpoint", func(t *testing.T) {
		entityCalled := false
		m := &mockEntityCaseClient{
			createCaseGithubIssueFn: func(_ context.Context, _ string, body []byte) ([]byte, error) {
				entityCalled = true
				if string(body) != `{"title":"t","extra":1}` {
					t.Errorf("body = %s, want the raw body forwarded", body)
				}
				return []byte(`{"message":"ok"}`), nil
			},
			createCaseProductWorkItemFn: func(context.Context, string, []byte) ([]byte, error) {
				t.Error("product-work-items called with the flag off")
				return nil, nil
			},
		}
		w := post(NewCaseHandler(m).WithGitInternals(false), `{"title":"t","extra":1}`, nil)
		assertStatus(t, w, http.StatusCreated)
		if !entityCalled {
			t.Error("entity github-issues not called")
		}
	})
}

type mockProductWorkItemClient struct {
	status int
	calls  []string
	resp   []byte
	err    error
	asset  entity.StreamedAsset
}

func (m *mockProductWorkItemClient) GetProductWorkItemGitHubAsset(_ context.Context, id, assetURL string) (entity.StreamedAsset, error) {
	m.calls = append(m.calls, "asset "+id+" "+assetURL)
	if m.err != nil {
		return entity.StreamedAsset{}, m.err
	}
	return m.asset, nil
}

func (m *mockProductWorkItemClient) rec(s string) ([]byte, error) {
	m.calls = append(m.calls, s)
	return m.resp, m.err
}
func (m *mockProductWorkItemClient) ListCaseProductWorkItems(_ context.Context, c string) ([]byte, error) {
	return m.rec("list " + c)
}
func (m *mockProductWorkItemClient) GetProductWorkItem(_ context.Context, id string) ([]byte, error) {
	return m.rec("get " + id)
}
func (m *mockProductWorkItemClient) GetProductWorkItemContent(_ context.Context, id string) ([]byte, error) {
	return m.rec("content " + id)
}
func (m *mockProductWorkItemClient) SearchProductWorkItems(_ context.Context, b []byte) ([]byte, error) {
	return m.rec("search " + string(b))
}
func (m *mockProductWorkItemClient) GetProductDiscussionDashboard(_ context.Context, q url.Values) ([]byte, error) {
	return m.rec("dashboard " + q.Encode())
}
func (m *mockProductWorkItemClient) LinkCaseProductWorkItem(_ context.Context, c string, b []byte) (int, []byte, error) {
	resp, err := m.rec("link " + c + " " + string(b))
	if err != nil {
		return 0, nil, err
	}
	st := m.status
	if st == 0 {
		st = http.StatusOK
	}
	return st, resp, nil
}
func (m *mockProductWorkItemClient) act(kind, id, extra string, b []byte, key string) (int, []byte, error) {
	m.calls = append(m.calls, kind+" "+id+extra+" "+string(b)+" key="+key)
	if m.err != nil {
		return 0, nil, m.err
	}
	st := m.status
	if st == 0 {
		st = http.StatusAccepted
	}
	return st, m.resp, nil
}
func (m *mockProductWorkItemClient) CommentProductWorkItem(_ context.Context, id string, b []byte, k string) (int, []byte, error) {
	return m.act("comment", id, "", b, k)
}
func (m *mockProductWorkItemClient) SetProductWorkItemBoardStatus(_ context.Context, id string, b []byte, k string) (int, []byte, error) {
	return m.act("board", id, "", b, k)
}
func (m *mockProductWorkItemClient) CloseProductWorkItem(_ context.Context, id string, b []byte, k string) (int, []byte, error) {
	return m.act("close", id, "", b, k)
}
func (m *mockProductWorkItemClient) RetryProductWorkItemCommand(_ context.Context, id, cmd string, b []byte, k string) (int, []byte, error) {
	return m.act("retry", id, " "+cmd, b, k)
}
func (m *mockProductWorkItemClient) UnlinkCaseProductWorkItem(_ context.Context, c, w string) ([]byte, error) {
	return m.rec("unlink " + c + " " + w)
}

func TestProductWorkItemProxies(t *testing.T) {
	type route struct {
		name    string
		method  string
		path    string
		paths   map[string]string
		body    string
		call    func(h *ProductWorkItemHandler) http.HandlerFunc
		want    string
		okCode  int
		generic bool
	}
	routes := []route{
		{"list", "GET", "/cases/" + pwiCaseID + "/product-work-items", map[string]string{"id": pwiCaseID}, "", func(h *ProductWorkItemHandler) http.HandlerFunc { return h.ListCaseProductWorkItems }, "list " + pwiCaseID, 200, true},
		{"get", "GET", "/product-work-items/" + pwiItemID, map[string]string{"id": pwiItemID}, "", func(h *ProductWorkItemHandler) http.HandlerFunc { return h.GetProductWorkItem }, "get " + pwiItemID, 200, true},
		{"search", "POST", "/product-work-items/search", nil, `{"query":"PD1"}`, func(h *ProductWorkItemHandler) http.HandlerFunc { return h.SearchProductWorkItems }, `search {"query":"PD1"}`, 200, true},
		{"link", "POST", "/cases/" + pwiCaseID + "/product-work-items/links", map[string]string{"id": pwiCaseID}, `{"workItemId":"` + pwiItemID + `"}`, func(h *ProductWorkItemHandler) http.HandlerFunc { return h.LinkCaseProductWorkItem }, "link " + pwiCaseID + ` {"workItemId":"` + pwiItemID + `"}`, 200, false},
		{"unlink", "DELETE", "/cases/" + pwiCaseID + "/product-work-items/" + pwiItemID + "/link", map[string]string{"id": pwiCaseID, "workItemId": pwiItemID}, "", func(h *ProductWorkItemHandler) http.HandlerFunc { return h.UnlinkCaseProductWorkItem }, "unlink " + pwiCaseID + " " + pwiItemID, 204, false},
	}
	do := func(rt route, h *ProductWorkItemHandler, user bool, paths map[string]string, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(rt.method, rt.path, strings.NewReader(body))
		if user {
			r = withUser(r)
		}
		for k, v := range paths {
			r.SetPathValue(k, v)
		}
		w := httptest.NewRecorder()
		rt.call(h)(w, r)
		return w
	}
	for _, rt := range routes {
		t.Run(rt.name+" passes the response through", func(t *testing.T) {
			m := &mockProductWorkItemClient{resp: []byte(`{"items":[]}`)}
			w := do(rt, NewProductWorkItemHandler(m), true, rt.paths, rt.body)
			assertStatus(t, w, rt.okCode)
			if rt.okCode == 200 && w.Body.String() != `{"items":[]}` {
				t.Errorf("body = %q", w.Body.String())
			}
			if len(m.calls) != 1 || m.calls[0] != rt.want {
				t.Errorf("calls = %v, want %q", m.calls, rt.want)
			}
		})
		t.Run(rt.name+" requires a user", func(t *testing.T) {
			m := &mockProductWorkItemClient{}
			assertStatus(t, do(rt, NewProductWorkItemHandler(m), false, rt.paths, rt.body), http.StatusUnauthorized)
			if len(m.calls) != 0 {
				t.Error("upstream called")
			}
		})
		if rt.paths != nil {
			t.Run(rt.name+" rejects a non-UUID id without an upstream call", func(t *testing.T) {
				for k := range rt.paths {
					bad := map[string]string{}
					for k2, v := range rt.paths {
						bad[k2] = v
					}
					bad[k] = "not-a-uuid"
					m := &mockProductWorkItemClient{}
					w := do(rt, NewProductWorkItemHandler(m), true, bad, rt.body)
					assertStatus(t, w, http.StatusBadRequest)
					assertErrorMessage(t, w, ErrMsgInvalidUUID)
					if len(m.calls) != 0 {
						t.Error("upstream called")
					}
				}
			})
		}
		if rt.body != "" {
			t.Run(rt.name+" rejects non-object and oversized bodies", func(t *testing.T) {
				for body, want := range map[string]int{`[1]`: 400, `nope`: 400, `null`: 400, strings.Repeat("x", maxRequestBodyBytes+1): 413} {
					m := &mockProductWorkItemClient{}
					assertStatus(t, do(rt, NewProductWorkItemHandler(m), true, rt.paths, body), want)
					if len(m.calls) != 0 {
						t.Error("upstream called")
					}
				}
			})
		}
		t.Run(rt.name+" maps errors", func(t *testing.T) {
			conflict := &apierror.Error{StatusCode: 409, Body: `{"message":"Already linked to case CS1.","errorCode":"already_linked"}`}
			m := &mockProductWorkItemClient{err: conflict}
			w := do(rt, NewProductWorkItemHandler(m), true, rt.paths, rt.body)
			if rt.generic {
				assertStatus(t, w, 409)
				if body := decodeJSON[map[string]string](t, w); strings.Contains(body["message"], "Already linked") {
					t.Errorf("read route echoed the upstream reason: %v", body)
				}
			} else {
				assertStatus(t, w, 409)
				if body := decodeJSON[map[string]string](t, w); body["message"] != "Already linked to case CS1." || body["errorCode"] != "already_linked" {
					t.Errorf("body = %v", body)
				}
			}
			m = &mockProductWorkItemClient{err: &apierror.Error{StatusCode: 404}}
			assertStatus(t, do(rt, NewProductWorkItemHandler(m), true, rt.paths, rt.body), http.StatusNotFound)
			m = &mockProductWorkItemClient{err: &apierror.Error{StatusCode: 500, Body: "secret"}}
			w = do(rt, NewProductWorkItemHandler(m), true, rt.paths, rt.body)
			assertStatus(t, w, 500)
			if strings.Contains(w.Body.String(), "secret") {
				t.Error("upstream body leaked")
			}
		})
	}

	t.Run("link and unlink never echo a raw 409 body and map 403", func(t *testing.T) {
		for _, rt := range routes[3:] {
			m := &mockProductWorkItemClient{err: &apierror.Error{StatusCode: 409, Body: "<html>secret page</html>"}}
			w := do(rt, NewProductWorkItemHandler(m), true, rt.paths, rt.body)
			assertStatus(t, w, 409)
			if strings.Contains(w.Body.String(), "secret") || decodeJSON[map[string]string](t, w)["message"] != "The request conflicts with the current state." {
				t.Errorf("%s: raw body echoed or wrong fallback: %s", rt.name, w.Body.String())
			}
			m = &mockProductWorkItemClient{err: &apierror.Error{StatusCode: 403, Body: "x"}}
			w = do(rt, NewProductWorkItemHandler(m), true, rt.paths, rt.body)
			assertStatus(t, w, 403)
			assertErrorMessage(t, w, ErrMsgForbidden)
		}
	})

	t.Run("link passes the upstream 201 and 200 through", func(t *testing.T) {
		for _, st := range []int{http.StatusCreated, http.StatusOK} {
			m := &mockProductWorkItemClient{status: st, resp: []byte(`{"id":"x"}`)}
			w := do(routes[3], NewProductWorkItemHandler(m), true, routes[3].paths, routes[3].body)
			assertStatus(t, w, st)
			if w.Body.String() != `{"id":"x"}` {
				t.Errorf("status %d: body = %q", st, w.Body.String())
			}
		}
	})

	t.Run("link and unlink pass the multi-case 409 reasons through", func(t *testing.T) {
		cases := []struct {
			route int
			msg   string
			code  string
		}{
			{3, "The issue is resolved.", "issue_resolved"},
			{4, "The case this issue was raised from cannot be unlinked.", "originating_link"},
		}
		for _, tc := range cases {
			rt := routes[tc.route]
			env := `{"message":"` + tc.msg + `","errorCode":"` + tc.code + `"}`
			m := &mockProductWorkItemClient{err: &apierror.Error{StatusCode: 409, Body: env}}
			w := do(rt, NewProductWorkItemHandler(m), true, rt.paths, rt.body)
			assertStatus(t, w, 409)
			if b := decodeJSON[map[string]string](t, w); b["message"] != tc.msg || b["errorCode"] != tc.code {
				t.Errorf("%s: 409 body = %v", rt.name, b)
			}
		}
	})

	t.Run("detail redacts inline images unless the caller may download attachments", func(t *testing.T) {
		const payload = `{"conversation":[{"body":"![x](data:image/png;base64,AAAA)"}]}`
		get := routes[1]
		w := do(get, NewProductWorkItemHandler(&mockProductWorkItemClient{resp: []byte(payload)}), true, get.paths, "")
		if strings.Contains(w.Body.String(), "AAAA") {
			t.Error("nil guard must redact")
		}
		viewer := *testUser
		viewer.Roles = []string{"test-viewer"}
		h := NewProductWorkItemHandler(&mockProductWorkItemClient{resp: []byte(payload)}).WithAccessGuard(viewerAccessGuard)
		r := httptest.NewRequest("GET", get.path, nil)
		r.SetPathValue("id", pwiItemID)
		r = r.WithContext(middleware.WithUserInfo(r.Context(), &viewer))
		rec := httptest.NewRecorder()
		h.GetProductWorkItem(rec, r)
		if strings.Contains(rec.Body.String(), "AAAA") {
			t.Error("a viewer must be redacted")
		}
		// testUser holds the attachment downloader role.
		rec = httptest.NewRecorder()
		h.GetProductWorkItem(rec, withUserPath(get.path, pwiItemID))
		if !strings.Contains(rec.Body.String(), "AAAA") {
			t.Errorf("a downloader should see the image: %s", rec.Body.String())
		}
	})
}

func withUserPath(path, id string) *http.Request {
	r := withUser(httptest.NewRequest("GET", path, nil))
	r.SetPathValue("id", id)
	return r
}

func TestProductWorkItemWriteBack(t *testing.T) {
	const cmdID = "33333333-3333-3333-3333-333333333333"
	type route struct {
		name    string
		paths   map[string]string
		body    string
		emptyOK bool
		call    func(h *ProductWorkItemHandler) http.HandlerFunc
		want    string // call record for body, key "k1"
	}
	routes := []route{
		{"comments", map[string]string{"id": pwiItemID}, `{"body":"hi"}`, false, func(h *ProductWorkItemHandler) http.HandlerFunc { return h.CommentProductWorkItem }, "comment " + pwiItemID + ` {"body":"hi"} key=k1`},
		{"board-status", map[string]string{"id": pwiItemID}, `{"status":"WAITING_ON_PRODUCT_TEAM"}`, false, func(h *ProductWorkItemHandler) http.HandlerFunc { return h.SetProductWorkItemBoardStatus }, "board " + pwiItemID + ` {"status":"WAITING_ON_PRODUCT_TEAM"} key=k1`},
		{"close", map[string]string{"id": pwiItemID}, `{}`, true, func(h *ProductWorkItemHandler) http.HandlerFunc { return h.CloseProductWorkItem }, "close " + pwiItemID + ` {} key=k1`},
		{"retry", map[string]string{"id": pwiItemID, "commandId": cmdID}, `{}`, true, func(h *ProductWorkItemHandler) http.HandlerFunc { return h.RetryProductWorkItemCommand }, "retry " + pwiItemID + " " + cmdID + ` {} key=k1`},
	}
	do := func(rt route, m *mockProductWorkItemClient, user bool, paths map[string]string, body, key string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/x", strings.NewReader(body))
		if user {
			r = withUser(r)
		}
		if key != "" {
			r.Header.Set("Idempotency-Key", key)
		}
		for k, v := range paths {
			r.SetPathValue(k, v)
		}
		w := httptest.NewRecorder()
		rt.call(NewProductWorkItemHandler(m))(w, r)
		return w
	}
	for _, rt := range routes {
		t.Run(rt.name+" forwards body and key and passes 202 and 200", func(t *testing.T) {
			for _, st := range []int{202, 200} {
				m := &mockProductWorkItemClient{status: st, resp: []byte(`{"command":{"id":"c"}}`)}
				w := do(rt, m, true, rt.paths, rt.body, "k1")
				assertStatus(t, w, st)
				if w.Body.String() != `{"command":{"id":"c"}}` {
					t.Errorf("body = %q", w.Body.String())
				}
				if len(m.calls) != 1 || m.calls[0] != rt.want {
					t.Errorf("calls = %v, want %q", m.calls, rt.want)
				}
			}
		})
		t.Run(rt.name+" requires a user and valid ids and key", func(t *testing.T) {
			m := &mockProductWorkItemClient{}
			assertStatus(t, do(rt, m, false, rt.paths, rt.body, ""), http.StatusUnauthorized)
			for k := range rt.paths {
				bad := map[string]string{}
				for k2, v := range rt.paths {
					bad[k2] = v
				}
				bad[k] = "nope"
				w := do(rt, m, true, bad, rt.body, "")
				assertStatus(t, w, http.StatusBadRequest)
				assertErrorMessage(t, w, ErrMsgInvalidUUID)
			}
			assertStatus(t, do(rt, m, true, rt.paths, rt.body, "bad\nkey"), http.StatusBadRequest)
			assertStatus(t, do(rt, m, true, rt.paths, `[1]`, ""), http.StatusBadRequest)
			assertStatus(t, do(rt, m, true, rt.paths, strings.Repeat("x", maxRequestBodyBytes+1), ""), http.StatusRequestEntityTooLarge)
			if len(m.calls) != 0 {
				t.Errorf("upstream called: %v", m.calls)
			}
		})
		t.Run(rt.name+" maps upstream errors with the reason", func(t *testing.T) {
			for _, env := range []string{
				`{"message":"The issue is not waiting on CS.","errorCode":"not_waiting_on_cs"}`,
			} {
				m := &mockProductWorkItemClient{err: &apierror.Error{StatusCode: 409, Body: env}}
				w := do(rt, m, true, rt.paths, rt.body, "")
				assertStatus(t, w, 409)
				if b := decodeJSON[map[string]string](t, w); b["message"] != "The issue is not waiting on CS." || b["errorCode"] != "not_waiting_on_cs" {
					t.Errorf("409 body = %v", b)
				}
			}
			m := &mockProductWorkItemClient{err: &apierror.Error{StatusCode: 409, Body: "<html>gateway</html>"}}
			w := do(rt, m, true, rt.paths, rt.body, "")
			assertStatus(t, w, 409)
			if strings.Contains(w.Body.String(), "gateway") {
				t.Errorf("echoed a non-envelope body: %s", w.Body.String())
			}
			m = &mockProductWorkItemClient{err: &apierror.Error{StatusCode: 400, Body: `{"message":"status unsupported","errorCode":"unsupported_status"}`}}
			w = do(rt, m, true, rt.paths, rt.body, "")
			assertStatus(t, w, 400)
			if b := decodeJSON[map[string]string](t, w); b["message"] != "status unsupported" || b["errorCode"] != "unsupported_status" {
				t.Errorf("400 body = %v", b)
			}
			assertStatus(t, do(rt, &mockProductWorkItemClient{err: &apierror.Error{StatusCode: 404}}, true, rt.paths, rt.body, ""), http.StatusNotFound)
			w = do(rt, &mockProductWorkItemClient{err: &apierror.Error{StatusCode: 500, Body: "secret"}}, true, rt.paths, rt.body, "")
			assertStatus(t, w, 500)
			if strings.Contains(w.Body.String(), "secret") {
				t.Error("500 echoed upstream body")
			}
			assertStatus(t, do(rt, &mockProductWorkItemClient{err: &apierror.Error{StatusCode: 502}}, true, rt.paths, rt.body, ""), http.StatusServiceUnavailable)
		})
		if rt.emptyOK {
			t.Run(rt.name+" treats an empty body as {}", func(t *testing.T) {
				m := &mockProductWorkItemClient{}
				assertStatus(t, do(rt, m, true, rt.paths, "", ""), http.StatusAccepted)
				if len(m.calls) != 1 || !strings.Contains(m.calls[0], " {} key=") {
					t.Errorf("calls = %v", m.calls)
				}
			})
		} else {
			t.Run(rt.name+" rejects an empty body", func(t *testing.T) {
				m := &mockProductWorkItemClient{}
				assertStatus(t, do(rt, m, true, rt.paths, "", ""), http.StatusBadRequest)
			})
		}
		t.Run(rt.name+" is refused for a view-only caller by PermWrite", func(t *testing.T) {
			m := &mockProductWorkItemClient{}
			g := NewAccessGuard(testAccessConfig())
			wrapped := g.Require(PermWrite, rt.call(NewProductWorkItemHandler(m)))
			for roles, want := range map[string]int{"test-viewer": http.StatusForbidden, "test-cs-engineer": 0} {
				r := httptest.NewRequest("POST", "/x", strings.NewReader(rt.body))
				for k, v := range rt.paths {
					r.SetPathValue(k, v)
				}
				u := &middleware.UserInfo{Email: "a@example.com", UserID: "u", Roles: []string{roles}}
				w := httptest.NewRecorder()
				wrapped(w, r.WithContext(middleware.WithUserInfo(r.Context(), u)))
				if want != 0 && w.Code != want {
					t.Errorf("%s: status %d, want %d", roles, w.Code, want)
				}
				if want == 0 && w.Code == http.StatusForbidden {
					t.Errorf("%s refused", roles)
				}
			}
			if len(m.calls) != 1 {
				t.Errorf("upstream calls = %v, want exactly the engineer's", m.calls)
			}
		})
	}
}

func TestGetProductDiscussionDashboard(t *testing.T) {
	serve := func(m *mockProductWorkItemClient, rawQuery string, user bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/product-work-items/dashboard?"+rawQuery, nil)
		if user {
			r = withUser(r)
		}
		w := httptest.NewRecorder()
		NewProductWorkItemHandler(m).GetProductDiscussionDashboard(w, r)
		return w
	}
	t.Run("forwards exactly from, to, bucket and products", func(t *testing.T) {
		m := &mockProductWorkItemClient{resp: []byte(`{"totals":{}}`)}
		w := serve(m, "from=2026-01-05&to=2026-03-01&bucket=month&products=API+Manager%2CUnmapped&extra=1&caseId=x&from=2020-01-01", true)
		assertStatus(t, w, http.StatusOK)
		if w.Body.String() != `{"totals":{}}` {
			t.Errorf("body = %q", w.Body.String())
		}
		want := "dashboard bucket=month&from=2026-01-05&products=API+Manager%2CUnmapped&to=2026-03-01"
		if len(m.calls) != 1 || m.calls[0] != want {
			t.Errorf("calls = %v, want %q", m.calls, want)
		}
	})
	t.Run("no parameters forwards none", func(t *testing.T) {
		m := &mockProductWorkItemClient{resp: []byte(`{}`)}
		assertStatus(t, serve(m, "other=1", true), http.StatusOK)
		if len(m.calls) != 1 || m.calls[0] != "dashboard " {
			t.Errorf("calls = %v", m.calls)
		}
	})
	t.Run("requires a user", func(t *testing.T) {
		m := &mockProductWorkItemClient{}
		assertStatus(t, serve(m, "", false), http.StatusUnauthorized)
		if len(m.calls) != 0 {
			t.Error("upstream called")
		}
	})
	t.Run("400 passes through with the upstream reason", func(t *testing.T) {
		m := &mockProductWorkItemClient{err: &apierror.Error{StatusCode: 400, Body: `{"message":"to must be after from."}`}}
		w := serve(m, "from=2026-03-01&to=2026-01-01", true)
		assertStatus(t, w, http.StatusBadRequest)
		if got := decodeJSON[map[string]any](t, w)["message"]; got != "to must be after from." {
			t.Errorf("message = %v", got)
		}
	})
	t.Run("other upstream failures use the generic mapping", func(t *testing.T) {
		for upstream, want := range map[int]int{401: 401, 403: 403, 404: 404, 500: 500, 502: 503, 503: 503} {
			m := &mockProductWorkItemClient{err: &apierror.Error{StatusCode: upstream, Body: `{"message":"internal detail"}`}}
			w := serve(m, "", true)
			assertStatus(t, w, want)
			if strings.Contains(w.Body.String(), "internal detail") {
				t.Errorf("upstream %d leaked its body: %s", upstream, w.Body.String())
			}
		}
		m := &mockProductWorkItemClient{err: errors.New("boom")}
		assertStatus(t, serve(m, "", true), http.StatusInternalServerError)
	})
}

// TestGetProductDiscussionDashboard_AccessGuard: through the guard, only cs_lead and
// admin reach the handler; a viewer or cs_engineer gets 403 and no upstream call.
func TestGetProductDiscussionDashboard_AccessGuard(t *testing.T) {
	g := NewAccessGuard(testAccessConfig())
	for roles, want := range map[string]int{
		"test-cs-lead":     http.StatusOK,
		"test-admin":       http.StatusOK,
		"test-viewer":      http.StatusForbidden,
		"test-cs-engineer": http.StatusForbidden,
		"unrelated-role":   http.StatusForbidden,
	} {
		m := &mockProductWorkItemClient{resp: []byte(`{}`)}
		h := g.Require(PermViewProductDiscussionDashboard, NewProductWorkItemHandler(m).GetProductDiscussionDashboard)
		r := httptest.NewRequest("GET", "/product-work-items/dashboard", nil)
		r = r.WithContext(middleware.WithUserInfo(r.Context(), &middleware.UserInfo{Email: "a@example.com", UserID: "u1", Roles: []string{roles}}))
		w := httptest.NewRecorder()
		h(w, r)
		assertStatus(t, w, want)
		if (want == http.StatusOK) != (len(m.calls) == 1) {
			t.Errorf("%s: upstream calls = %v", roles, m.calls)
		}
	}
}

type closeTracker struct {
	io.Reader
	closed bool
}

func (c *closeTracker) Close() error { c.closed = true; return nil }

const pwiAssetURL = "https://github.com/user-attachments/assets/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"

func serveGitHubAsset(h http.HandlerFunc, assetURL string, user bool) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", "/product-work-items/"+pwiItemID+"/github-assets?url="+url.QueryEscape(assetURL), nil)
	if user {
		r = withUser(r)
	}
	r.SetPathValue("id", pwiItemID)
	w := httptest.NewRecorder()
	h(w, r)
	return w
}

func assetMock(contentType, filename, body string) (*mockProductWorkItemClient, *closeTracker) {
	ct := &closeTracker{Reader: strings.NewReader(body)}
	return &mockProductWorkItemClient{asset: entity.StreamedAsset{Body: ct, ContentType: contentType, ContentLength: int64(len(body)), Filename: filename}}, ct
}

func TestGetProductWorkItemGitHubAsset(t *testing.T) {
	t.Run("png is served inline with the security headers", func(t *testing.T) {
		m, ct := assetMock("image/png", "shot.png", "PNGDATA")
		w := serveGitHubAsset(NewProductWorkItemHandler(m).GetProductWorkItemGitHubAsset, pwiAssetURL, true)
		assertStatus(t, w, http.StatusOK)
		h := w.Header()
		for k, v := range map[string]string{
			"Content-Type": "image/png", "Content-Disposition": "inline", "X-Content-Type-Options": "nosniff",
			"Content-Security-Policy": "default-src 'none'; sandbox", "Cache-Control": "private, max-age=3600", "Content-Length": "7",
		} {
			if h.Get(k) != v {
				t.Errorf("%s = %q, want %q", k, h.Get(k), v)
			}
		}
		if w.Body.String() != "PNGDATA" || !ct.closed {
			t.Errorf("body = %q closed = %v", w.Body.String(), ct.closed)
		}
		if len(m.calls) != 1 || m.calls[0] != "asset "+pwiItemID+" "+pwiAssetURL {
			t.Errorf("calls = %v", m.calls)
		}
	})
	t.Run("content type parameters are dropped and case ignored", func(t *testing.T) {
		m, _ := assetMock("Image/PNG; charset=x", "a.png", "x")
		w := serveGitHubAsset(NewProductWorkItemHandler(m).GetProductWorkItemGitHubAsset, pwiAssetURL, true)
		assertStatus(t, w, http.StatusOK)
		if w.Header().Get("Content-Type") != "image/png" || w.Header().Get("Content-Disposition") != "inline" {
			t.Errorf("headers = %v", w.Header())
		}
	})
	t.Run("non-image types become attachments of an opaque type", func(t *testing.T) {
		for _, ctype := range []string{"image/svg+xml", "text/html", "video/mp4", "", "application/pdf"} {
			m, _ := assetMock(ctype, "evil.svg", "<svg/>")
			w := serveGitHubAsset(NewProductWorkItemHandler(m).GetProductWorkItemGitHubAsset, pwiAssetURL, true)
			assertStatus(t, w, http.StatusOK)
			if w.Header().Get("Content-Type") != "application/octet-stream" {
				t.Errorf("%q: Content-Type = %q", ctype, w.Header().Get("Content-Type"))
			}
			if w.Header().Get("Content-Disposition") != `attachment; filename=evil.svg` {
				t.Errorf("%q: Content-Disposition = %q", ctype, w.Header().Get("Content-Disposition"))
			}
			if w.Header().Get("X-Content-Type-Options") != "nosniff" || w.Header().Get("Content-Security-Policy") == "" {
				t.Errorf("%q: missing security headers", ctype)
			}
		}
	})
	t.Run("filename falls back to the URL's last path segment, then attachment", func(t *testing.T) {
		m, _ := assetMock("video/mp4", "", "x")
		w := serveGitHubAsset(NewProductWorkItemHandler(m).GetProductWorkItemGitHubAsset, pwiAssetURL, true)
		if got := w.Header().Get("Content-Disposition"); !strings.Contains(got, "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee") {
			t.Errorf("Content-Disposition = %q", got)
		}
	})
	t.Run("filename is sanitised", func(t *testing.T) {
		m, _ := assetMock("video/mp4", "a\"b\r\nX-Evil: 1/..\\c.mp4", "x")
		w := serveGitHubAsset(NewProductWorkItemHandler(m).GetProductWorkItemGitHubAsset, pwiAssetURL, true)
		assertStatus(t, w, http.StatusOK)
		if w.Header().Get("X-Evil") != "" {
			t.Fatal("header injection")
		}
		cd := w.Header().Get("Content-Disposition")
		if strings.ContainsAny(cd, "\r\n") || strings.Contains(cd, "/") || strings.Contains(cd, "\\\\") {
			t.Errorf("Content-Disposition = %q", cd)
		}
		if !strings.Contains(cd, "a'bX-Evil: 1_.._c.mp4") {
			t.Errorf("Content-Disposition = %q", cd)
		}
	})
	t.Run("unsupported URLs are 400 with no upstream call", func(t *testing.T) {
		for _, u := range []string{
			"", "http://github.com/user-attachments/assets/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee",
			"https://github.com/user-attachments/files/123/report.zip",
			"https://github.com/o/r/files/123/report.zip",
			"https://github.com/wso2/../assets/1/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee",
			"https://github.com/wso2/./assets/1/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee",
			"https://evil.example.com/user-attachments/assets/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee",
			"https://github.com:8443/user-attachments/assets/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee",
			"https://u:p@github.com/user-attachments/assets/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee",
			"https://github.com/user-attachments/assets/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee?x=1",
			"https://github.com/user-attachments/assets/" + strings.Repeat("a", 2100),
		} {
			m, _ := assetMock("image/png", "", "x")
			w := serveGitHubAsset(NewProductWorkItemHandler(m).GetProductWorkItemGitHubAsset, u, true)
			assertStatus(t, w, http.StatusBadRequest)
			if len(m.calls) != 0 {
				t.Errorf("%q: upstream called: %v", u, m.calls)
			}
		}
	})
	t.Run("missing url parameter is 400", func(t *testing.T) {
		m, _ := assetMock("image/png", "", "x")
		r := withUser(httptest.NewRequest("GET", "/product-work-items/"+pwiItemID+"/github-assets", nil))
		r.SetPathValue("id", pwiItemID)
		w := httptest.NewRecorder()
		NewProductWorkItemHandler(m).GetProductWorkItemGitHubAsset(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		if len(m.calls) != 0 {
			t.Errorf("upstream called: %v", m.calls)
		}
	})
	t.Run("accepted URL forms reach upstream", func(t *testing.T) {
		for _, u := range []string{
			pwiAssetURL,
			"https://github.com/wso2/repo/assets/12345/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee",
			"https://private-user-images.githubusercontent.com/1/2-aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee.png?jwt=abc",
			"https://user-images.githubusercontent.com/1/2-aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee.png",
		} {
			m, _ := assetMock("image/png", "", "x")
			assertStatus(t, serveGitHubAsset(NewProductWorkItemHandler(m).GetProductWorkItemGitHubAsset, u, true), http.StatusOK)
		}
	})
	t.Run("no user is 401, bad id is 400", func(t *testing.T) {
		m, _ := assetMock("image/png", "", "x")
		assertStatus(t, serveGitHubAsset(NewProductWorkItemHandler(m).GetProductWorkItemGitHubAsset, pwiAssetURL, false), http.StatusUnauthorized)
		r := withUser(httptest.NewRequest("GET", "/x?url="+url.QueryEscape(pwiAssetURL), nil))
		r.SetPathValue("id", "nope")
		w := httptest.NewRecorder()
		NewProductWorkItemHandler(m).GetProductWorkItemGitHubAsset(w, r)
		assertStatus(t, w, http.StatusBadRequest)
	})
	t.Run("upstream 413 and 429 are propagated", func(t *testing.T) {
		for _, st := range []int{413, 429} {
			m := &mockProductWorkItemClient{err: &apierror.Error{StatusCode: st, Body: `{"message":"internal detail"}`}}
			w := serveGitHubAsset(NewProductWorkItemHandler(m).GetProductWorkItemGitHubAsset, pwiAssetURL, true)
			assertStatus(t, w, st)
			if strings.Contains(w.Body.String(), "internal detail") {
				t.Errorf("leaked upstream body: %s", w.Body.String())
			}
		}
	})
	t.Run("other upstream failures use the generic mapping", func(t *testing.T) {
		for upstream, want := range map[int]int{400: 400, 401: 401, 403: 403, 404: 404, 500: 500, 502: 503, 503: 503} {
			m := &mockProductWorkItemClient{err: &apierror.Error{StatusCode: upstream, Body: `{"message":"internal detail"}`}}
			w := serveGitHubAsset(NewProductWorkItemHandler(m).GetProductWorkItemGitHubAsset, pwiAssetURL, true)
			assertStatus(t, w, want)
		}
		m := &mockProductWorkItemClient{err: errors.New("boom")}
		assertStatus(t, serveGitHubAsset(NewProductWorkItemHandler(m).GetProductWorkItemGitHubAsset, pwiAssetURL, true), http.StatusInternalServerError)
	})
	t.Run("Content-Length over the cap is 413, body closed, nothing streamed", func(t *testing.T) {
		ct := &closeTracker{Reader: strings.NewReader("x")}
		m := &mockProductWorkItemClient{asset: entity.StreamedAsset{Body: ct, ContentType: "image/png", ContentLength: 26214401}}
		w := serveGitHubAsset(NewProductWorkItemHandler(m).GetProductWorkItemGitHubAsset, pwiAssetURL, true)
		assertStatus(t, w, http.StatusRequestEntityTooLarge)
		if !ct.closed {
			t.Error("body not closed")
		}
		if w.Header().Get("Content-Disposition") != "" || strings.Contains(w.Body.String(), "x") && !strings.Contains(w.Body.String(), "message") {
			t.Errorf("asset bytes written: %q", w.Body.String())
		}
	})
}

func TestGetProductWorkItemGitHubAsset_AccessGuard(t *testing.T) {
	g := NewAccessGuard(testAccessConfig())
	for role, want := range map[string]int{
		"test-cs-engineer":           http.StatusOK,
		"test-admin":                 http.StatusOK,
		"test-attachment-downloader": http.StatusOK,
		"test-viewer":                http.StatusForbidden,
	} {
		m, _ := assetMock("image/png", "", "x")
		h := g.Require(PermDownloadAttachment, NewProductWorkItemHandler(m).GetProductWorkItemGitHubAsset)
		r := httptest.NewRequest("GET", "/product-work-items/"+pwiItemID+"/github-assets?url="+url.QueryEscape(pwiAssetURL), nil)
		r.SetPathValue("id", pwiItemID)
		r = r.WithContext(middleware.WithUserInfo(r.Context(), &middleware.UserInfo{Email: "a@example.com", UserID: "u1", Roles: []string{role}}))
		w := httptest.NewRecorder()
		h(w, r)
		assertStatus(t, w, want)
		if (want == http.StatusOK) != (len(m.calls) == 1) {
			t.Errorf("%s: upstream calls = %v", role, m.calls)
		}
	}
}

func TestGetProductWorkItemContent(t *testing.T) {
	const payload = `{"description":"see ![x](data:image/png;base64,AAAA)","conversation":[{"githubCommentId":1,"body":"![y](data:image/png;base64,BBBB)"},{"githubCommentId":2,"body":"plain"}],"conversationTotal":2,"stale":false}`
	serve := func(h *ProductWorkItemHandler, user *middleware.UserInfo, id string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/product-work-items/"+id+"/content", nil)
		if user != nil {
			r = r.WithContext(middleware.WithUserInfo(r.Context(), user))
		}
		r.SetPathValue("id", id)
		rec := httptest.NewRecorder()
		h.GetProductWorkItemContent(rec, r)
		return rec
	}

	t.Run("passes the 200 body through and redacts for a viewer", func(t *testing.T) {
		m := &mockProductWorkItemClient{resp: []byte(payload)}
		viewer := *testUser
		viewer.Roles = []string{"test-viewer"}
		w := serve(NewProductWorkItemHandler(m).WithAccessGuard(viewerAccessGuard), &viewer, pwiItemID)
		assertStatus(t, w, 200)
		if strings.Contains(w.Body.String(), "AAAA") || strings.Contains(w.Body.String(), "BBBB") {
			t.Errorf("description and comment bodies must be redacted: %s", w.Body.String())
		}
		if !strings.Contains(w.Body.String(), `"body":"plain"`) || !strings.Contains(w.Body.String(), `"conversationTotal":2`) {
			t.Errorf("rest of the body must pass through: %s", w.Body.String())
		}
		if len(m.calls) != 1 || m.calls[0] != "content "+pwiItemID {
			t.Errorf("calls = %v", m.calls)
		}
	})

	t.Run("a nil guard redacts", func(t *testing.T) {
		w := serve(NewProductWorkItemHandler(&mockProductWorkItemClient{resp: []byte(payload)}), testUser, pwiItemID)
		assertStatus(t, w, 200)
		if strings.Contains(w.Body.String(), "AAAA") || strings.Contains(w.Body.String(), "BBBB") {
			t.Error("nil guard must redact")
		}
	})

	t.Run("a downloader sees the images", func(t *testing.T) {
		h := NewProductWorkItemHandler(&mockProductWorkItemClient{resp: []byte(payload)}).WithAccessGuard(viewerAccessGuard)
		w := serve(h, testUser, pwiItemID)
		if !strings.Contains(w.Body.String(), "AAAA") || !strings.Contains(w.Body.String(), "BBBB") {
			t.Errorf("a downloader should see the images: %s", w.Body.String())
		}
	})

	t.Run("503 stays 503 and forwards Retry-After", func(t *testing.T) {
		m := &mockProductWorkItemClient{err: &apierror.Error{StatusCode: 503, Body: `{"errorCode":"github_unavailable"}`, RetryAfter: "30"}}
		w := serve(NewProductWorkItemHandler(m), testUser, pwiItemID)
		assertStatus(t, w, 503)
		if got := w.Header().Get("Retry-After"); got != "30" {
			t.Errorf("Retry-After = %q, want 30", got)
		}
	})

	t.Run("503 caps a large Retry-After at 3600", func(t *testing.T) {
		for ra, want := range map[string]string{"30": "30", "999999": "3600", "3600": "3600"} {
			m := &mockProductWorkItemClient{err: &apierror.Error{StatusCode: 503, RetryAfter: ra}}
			w := serve(NewProductWorkItemHandler(m), testUser, pwiItemID)
			assertStatus(t, w, 503)
			if got := w.Header().Get("Retry-After"); got != want {
				t.Errorf("RetryAfter %q: header = %q, want %q", ra, got, want)
			}
		}
	})

	t.Run("503 without or with a bad Retry-After sends none", func(t *testing.T) {
		for _, ra := range []string{"", "soon", "abc", "-1", "-5"} {
			m := &mockProductWorkItemClient{err: &apierror.Error{StatusCode: 503, RetryAfter: ra}}
			w := serve(NewProductWorkItemHandler(m), testUser, pwiItemID)
			assertStatus(t, w, 503)
			if got := w.Header().Get("Retry-After"); got != "" {
				t.Errorf("RetryAfter %q: header = %q, want none", ra, got)
			}
		}
	})

	t.Run("404, 409 and 403 pass through like the detail route", func(t *testing.T) {
		for _, code := range []int{404, 409, 403} {
			content := serve(NewProductWorkItemHandler(&mockProductWorkItemClient{err: &apierror.Error{StatusCode: code}}), testUser, pwiItemID)
			assertStatus(t, content, code)
			detailReq := withUserPath("/product-work-items/"+pwiItemID, pwiItemID)
			detail := httptest.NewRecorder()
			NewProductWorkItemHandler(&mockProductWorkItemClient{err: &apierror.Error{StatusCode: code}}).GetProductWorkItem(detail, detailReq)
			if content.Code != detail.Code {
				t.Errorf("%d: content status %d differs from detail status %d", code, content.Code, detail.Code)
			}
		}
	})

	t.Run("error codes pass through on 409, 404 and 503", func(t *testing.T) {
		cases := []struct {
			name   string
			err    *apierror.Error
			status int
			code   string
			msg    string
		}{
			{"409 link_not_active", &apierror.Error{StatusCode: 409, Body: `{"message":"the GitHub link is unlinked","errorCode":"link_not_active"}`}, 409, "link_not_active", "the GitHub link is unlinked"},
			{"404 github_issue_not_found", &apierror.Error{StatusCode: 404, Body: `{"message":"internal detail","errorCode":"github_issue_not_found"}`}, 404, "github_issue_not_found", ErrMsgNotFound},
			{"503 github_unavailable", &apierror.Error{StatusCode: 503, Body: `{"message":"internal detail","errorCode":"github_unavailable"}`, RetryAfter: "30"}, 503, "github_unavailable", "Failed to retrieve product discussion content."},
			{"409 with an HTML body shows no raw text", &apierror.Error{StatusCode: 409, Body: `<html>secret</html>`}, 409, "", "The request conflicts with the current state."},
			{"404 with an unsafe code drops it", &apierror.Error{StatusCode: 404, Body: `{"errorCode":"<b>Bad</b>"}`}, 404, "", ErrMsgNotFound},
		}
		for _, tc := range cases {
			w := serve(NewProductWorkItemHandler(&mockProductWorkItemClient{err: tc.err}), testUser, pwiItemID)
			assertStatus(t, w, tc.status)
			var b map[string]any
			if err := json.Unmarshal(w.Body.Bytes(), &b); err != nil {
				t.Fatalf("%s: body %q: %v", tc.name, w.Body.String(), err)
			}
			if got, _ := b["errorCode"].(string); got != tc.code {
				t.Errorf("%s: errorCode = %q, want %q", tc.name, got, tc.code)
			}
			if got, _ := b["message"].(string); got != tc.msg {
				t.Errorf("%s: message = %q, want %q", tc.name, got, tc.msg)
			}
			if strings.Contains(w.Body.String(), "secret") || strings.Contains(w.Body.String(), "internal detail") {
				t.Errorf("%s: upstream text leaked: %s", tc.name, w.Body.String())
			}
		}
		w := serve(NewProductWorkItemHandler(&mockProductWorkItemClient{err: cases[2].err}), testUser, pwiItemID)
		if got := w.Header().Get("Retry-After"); got != "30" {
			t.Errorf("Retry-After = %q, want 30", got)
		}
	})

	t.Run("an upstream 500 stays generic and carries no code", func(t *testing.T) {
		m := &mockProductWorkItemClient{err: &apierror.Error{StatusCode: 500, Body: `{"message":"boom","errorCode":"link_not_active"}`}}
		w := serve(NewProductWorkItemHandler(m), testUser, pwiItemID)
		assertStatus(t, w, 500)
		if strings.Contains(w.Body.String(), "errorCode") || strings.Contains(w.Body.String(), "boom") {
			t.Errorf("500 must be generic: %s", w.Body.String())
		}
	})

	t.Run("no user is 401 and a bad id is 400 without an upstream call", func(t *testing.T) {
		m := &mockProductWorkItemClient{resp: []byte(payload)}
		h := NewProductWorkItemHandler(m)
		assertStatus(t, serve(h, nil, pwiItemID), http.StatusUnauthorized)
		assertStatus(t, serve(h, testUser, "not-a-uuid"), http.StatusBadRequest)
		if len(m.calls) != 0 {
			t.Errorf("upstream called: %v", m.calls)
		}
	})
}

func TestGetProductWorkItemPassesPendingCommentsThrough(t *testing.T) {
	const payload = `{"id":"x","pendingComments":[{"commandId":"33333333-3333-3333-3333-333333333333","body":"![z](data:image/png;base64,CCCC) hi","author":"a@example.com","createdOn":"2026-01-01T00:00:00Z","status":"PENDING"}]}`
	viewer := *testUser
	viewer.Roles = []string{"test-viewer"}
	h := NewProductWorkItemHandler(&mockProductWorkItemClient{resp: []byte(payload)}).WithAccessGuard(viewerAccessGuard)
	r := httptest.NewRequest("GET", "/product-work-items/"+pwiItemID, nil)
	r.SetPathValue("id", pwiItemID)
	r = r.WithContext(middleware.WithUserInfo(r.Context(), &viewer))
	rec := httptest.NewRecorder()
	h.GetProductWorkItem(rec, r)
	assertStatus(t, rec, 200)
	if strings.Contains(rec.Body.String(), "CCCC") {
		t.Errorf("pending comment body must be redacted for a viewer: %s", rec.Body.String())
	}
	for _, want := range []string{`"pendingComments"`, `"status":"PENDING"`, `"author":"a@example.com"`, `hi`} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("missing %s in %s", want, rec.Body.String())
		}
	}

	rec = httptest.NewRecorder()
	h.GetProductWorkItem(rec, withUserPath("/product-work-items/"+pwiItemID, pwiItemID))
	if !strings.Contains(rec.Body.String(), "CCCC") {
		t.Errorf("a downloader should see the image: %s", rec.Body.String())
	}
}

// zeroReader yields n zero bytes, then EOF.
type zeroReader struct{ n int64 }

func (z *zeroReader) Read(p []byte) (int, error) {
	if z.n <= 0 {
		return 0, io.EOF
	}
	if int64(len(p)) > z.n {
		p = p[:z.n]
	}
	for i := range p {
		p[i] = 0
	}
	z.n -= int64(len(p))
	return len(p), nil
}

func TestGetProductWorkItemGitHubAsset_UnknownLengthOverLimitAborts(t *testing.T) {
	serve := func(size int64) (aborted bool) {
		m := &mockProductWorkItemClient{asset: entity.StreamedAsset{
			Body: io.NopCloser(&zeroReader{n: size}), ContentType: "video/mp4", ContentLength: -1,
		}}
		defer func() {
			if rec := recover(); rec != nil {
				if rec != http.ErrAbortHandler {
					t.Fatalf("panic = %v, want http.ErrAbortHandler", rec)
				}
				aborted = true
			}
		}()
		serveGitHubAsset(NewProductWorkItemHandler(m).GetProductWorkItemGitHubAsset, pwiAssetURL, true)
		return false
	}
	if !serve(maxGitHubAssetBytes + 1) {
		t.Error("an unknown-length asset over the limit must abort the response")
	}
	if serve(maxGitHubAssetBytes) {
		t.Error("an unknown-length asset exactly at the limit must be served")
	}
}
