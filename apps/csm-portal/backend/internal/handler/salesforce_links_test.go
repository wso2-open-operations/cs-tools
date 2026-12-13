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
	"strings"
	"testing"
)

const testSFBase = "https://example.lightning.force.com"

func TestSalesforceRecordURL(t *testing.T) {
	tests := []struct {
		name, base, object, id, want string
	}{
		{"account", testSFBase, "Account", "001000000000001AAA", testSFBase + "/lightning/r/Account/001000000000001AAA/view"},
		{"project", testSFBase, "Project__c", "a01000000000001AAA", testSFBase + "/lightning/r/Project__c/a01000000000001AAA/view"},
		{"contact", testSFBase, "Contact", "003000000000001AAA", testSFBase + "/lightning/r/Contact/003000000000001AAA/view"},
		{"unset base", "", "Account", "001000000000001AAA", ""},
		{"blank base", "   ", "Account", "001000000000001AAA", ""},
		{"missing id", testSFBase, "Account", "", ""},
		{"whitespace id", testSFBase, "Account", "  ", ""},
		{"trailing slash", testSFBase + "/", "Account", "X1", testSFBase + "/lightning/r/Account/X1/view"},
		{"many trailing slashes", testSFBase + "//", "Account", "X1", testSFBase + "/lightning/r/Account/X1/view"},
		{"odd characters", testSFBase, "Account", "a/b?c#d e%", testSFBase + "/lightning/r/Account/a%2Fb%3Fc%23d%20e%25/view"},
		{"id is trimmed", testSFBase, "Account", " X1 ", testSFBase + "/lightning/r/Account/X1/view"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := newSalesforceLinks(tt.base).recordURL(tt.object, tt.id); got != tt.want {
				t.Errorf("recordURL = %q, want %q", got, tt.want)
			}
		})
	}
}

func decodeObj(t *testing.T, b []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("not a JSON object: %v: %s", err, b)
	}
	return m
}

func TestSalesforceAnnotateObject(t *testing.T) {
	l := newSalesforceLinks(testSFBase)

	m := decodeObj(t, l.annotateObject([]byte(`{"id":"1","sfId":"X1","big":12345678901234567890}`), "Account"))
	if m["salesforceUrl"] != testSFBase+"/lightning/r/Account/X1/view" || m["id"] != "1" {
		t.Errorf("unexpected body: %v", m)
	}

	for name, body := range map[string]string{
		"no sfId":      `{"id":"1"}`,
		"null sfId":    `{"id":"1","sfId":null}`,
		"empty sfId":   `{"id":"1","sfId":""}`,
		"numeric sfId": `{"id":"1","sfId":5}`,
		"array":        `[1]`,
		"null":         `null`,
		"not json":     `oops`,
	} {
		if got := string(l.annotateObject([]byte(body), "Account")); got != body {
			t.Errorf("%s: body changed to %s", name, got)
		}
	}

	// A caller-controlled upstream cannot plant its own link when there is no sfId.
	m = decodeObj(t, l.annotateObject([]byte(`{"sfId":"","salesforceUrl":"https://evil.example"}`), "Account"))
	if _, ok := m["salesforceUrl"]; ok {
		t.Errorf("stale salesforceUrl kept: %v", m)
	}

	off := newSalesforceLinks("")
	body := `{"sfId":"X1"}`
	if got := string(off.annotateObject([]byte(body), "Account")); got != body {
		t.Errorf("feature off changed body: %s", got)
	}
}

func TestSalesforceAnnotateList(t *testing.T) {
	l := newSalesforceLinks(testSFBase)
	out := decodeObj(t, l.annotateList([]byte(`{"accounts":[{"id":"1","sfId":"X1"},{"id":"2"},"junk"],"total":2}`), "accounts", "Account"))
	rows := out["accounts"].([]any)
	if len(rows) != 3 || out["total"] != float64(2) {
		t.Fatalf("shape changed: %v", out)
	}
	if rows[0].(map[string]any)["salesforceUrl"] != testSFBase+"/lightning/r/Account/X1/view" {
		t.Errorf("row 0: %v", rows[0])
	}
	if _, ok := rows[1].(map[string]any)["salesforceUrl"]; ok {
		t.Errorf("row 1 should have no link: %v", rows[1])
	}
	for _, body := range []string{`{"accounts":null,"total":0}`, `{"total":0}`, `[]`, `x`} {
		if got := string(l.annotateList([]byte(body), "accounts", "Account")); got != body {
			t.Errorf("body %q changed to %s", body, got)
		}
	}
}

func TestSalesforceLinkOnHandlers(t *testing.T) {
	get := func(t *testing.T, call func(w http.ResponseWriter, r *http.Request), path string) map[string]any {
		t.Helper()
		r := withUser(httptest.NewRequest(http.MethodGet, path, nil))
		r.SetPathValue("id", "11111111-1111-1111-1111-111111111111")
		w := httptest.NewRecorder()
		call(w, r)
		assertStatus(t, w, http.StatusOK)
		return decodeJSON[map[string]any](t, w)
	}
	acct := &mockEntityAccountClient{
		getAccountFn: func(context.Context, string) ([]byte, error) { return []byte(`{"sfId":"A1"}`), nil },
		searchAccountsFn: func(context.Context, []byte) ([]byte, error) {
			return []byte(`{"accounts":[{"sfId":"A1"}]}`), nil
		},
	}
	proj := &mockEntityProjectClient{
		getProjectFn: func(context.Context, string) ([]byte, error) { return []byte(`{"sfId":"P1"}`), nil },
	}

	on := NewAccountHandler(acct).WithSalesforceBaseURL(testSFBase)
	if got := get(t, on.GetAccount, "/accounts/x")["salesforceUrl"]; got != testSFBase+"/lightning/r/Account/A1/view" {
		t.Errorf("account detail link = %v", got)
	}
	r := withUser(httptest.NewRequest(http.MethodPost, "/accounts/search", strings.NewReader(`{}`)))
	w := httptest.NewRecorder()
	on.SearchAccounts(w, r)
	rows := decodeJSON[map[string]any](t, w)["accounts"].([]any)
	if rows[0].(map[string]any)["salesforceUrl"] != testSFBase+"/lightning/r/Account/A1/view" {
		t.Errorf("search row link = %v", rows[0])
	}
	if got := get(t, NewProjectHandler(proj).WithSalesforceBaseURL(testSFBase).GetProject, "/projects/x")["salesforceUrl"]; got != testSFBase+"/lightning/r/Project__c/P1/view" {
		t.Errorf("project detail link = %v", got)
	}

	if _, ok := get(t, NewAccountHandler(acct).GetAccount, "/accounts/x")["salesforceUrl"]; ok {
		t.Error("account link present with feature off")
	}
	if _, ok := get(t, NewProjectHandler(proj).GetProject, "/projects/x")["salesforceUrl"]; ok {
		t.Error("project link present with feature off")
	}
}

func TestSalesforceLinkOnUserDetail(t *testing.T) {
	const userID = "00000000-0000-0000-0000-000000000000"
	entity := &mockEntityUserClient{
		getUserFn: func(context.Context, string) ([]byte, error) {
			return []byte(`{"id":"` + userID + `","userName":"jane.doe@example.com","userType":"customer","sfId":"003000000000001AAA","groups":[]}`), nil
		},
	}
	get := func(t *testing.T, h *UsersHandler) map[string]any {
		t.Helper()
		r := withUser(httptest.NewRequest(http.MethodGet, "/users/"+userID, nil))
		r.SetPathValue("id", userID)
		w := httptest.NewRecorder()
		h.GetUser(w, r)
		assertStatus(t, w, http.StatusOK)
		return decodeJSON[map[string]any](t, w)
	}

	// The link must survive the teams, external-account and portal-role
	// enrichments, which re-shape the body before it is annotated.
	got := get(t, NewUsersHandler(&mockSCIMClient{}, entity, testDirectory(t), nil).WithSalesforceBaseURL(testSFBase))
	if got["salesforceUrl"] != testSFBase+"/lightning/r/Contact/003000000000001AAA/view" || got["sfId"] != "003000000000001AAA" {
		t.Errorf("user detail link = %v (sfId %v)", got["salesforceUrl"], got["sfId"])
	}

	off := get(t, NewUsersHandler(&mockSCIMClient{}, entity, testDirectory(t), nil))
	if _, ok := off["salesforceUrl"]; ok {
		t.Error("user link present with feature off")
	}
	if off["sfId"] != "003000000000001AAA" {
		t.Errorf("sfId must pass through with the feature off, got %v", off["sfId"])
	}
}
