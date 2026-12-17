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
// KIND, either express or implied. See the License for the
// specific language governing permissions and limitations
// under the License.

package engineeringentity

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/github"
)

const testSecret = "secret-example-value"

type harness struct {
	srv        *httptest.Server
	tokenForms []map[string][]string
	tokens     atomic.Int32
	issueCalls atomic.Int32
	issuePath  string
	issueAuth  []string
	issueBody  map[string]any
	// issueStatus decides the answer per call (1-based).
	issueStatus func(call int) int
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{issueStatus: func(int) int { return http.StatusCreated }}
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		h.tokenForms = append(h.tokenForms, r.PostForm)
		n := h.tokens.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "token-" + string(rune('0'+n)), "expires_in": 3600})
	})
	mux.HandleFunc("/engineering/", func(w http.ResponseWriter, r *http.Request) {
		call := int(h.issueCalls.Add(1))
		h.issuePath = r.URL.Path
		h.issueAuth = append(h.issueAuth, r.Header.Get("Authorization"))
		h.issueBody = map[string]any{}
		_ = json.NewDecoder(r.Body).Decode(&h.issueBody)
		status := h.issueStatus(call)
		w.WriteHeader(status)
		if status >= 300 {
			_, _ = w.Write([]byte(`{"message":"upstream detail that must not leak"}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":1,"nodeId":"n","number":42,"state":"open","title":"t"}`))
	})
	h.srv = httptest.NewServer(mux)
	t.Cleanup(h.srv.Close)
	return h
}

func (h *harness) client(scopes string) *Client {
	return New(h.srv.URL+"/engineering/", ClientCredentialsConfig{
		TokenURL: h.srv.URL + "/token", ClientID: "client-id-example", ClientSecret: testSecret, Scopes: scopes,
	})
}

func TestCreateIssue_Success(t *testing.T) {
	h := newHarness(t)
	got, err := h.client("").CreateIssue(t.Context(), "wso2-enterprise", "choreo", "INC0000001 title", "body", []string{"Env/Production"})
	if err != nil {
		t.Fatalf("CreateIssue: %v", err)
	}
	if got.Number != 42 || got.HTMLURL != "https://github.com/wso2-enterprise/choreo/issues/42" {
		t.Errorf("got %+v", got)
	}
	if h.issuePath != "/engineering/orgs/wso2-enterprise/repos/wso2-enterprise/choreo/issues" {
		t.Errorf("path = %q", h.issuePath)
	}
	if h.issueAuth[0] != "Bearer token-1" {
		t.Errorf("auth header = %q", h.issueAuth[0])
	}
	if h.issueBody["title"] != "INC0000001 title" || h.issueBody["body"] != "body" {
		t.Errorf("body = %v", h.issueBody)
	}
	if l, _ := h.issueBody["labels"].([]any); len(l) != 1 || l[0] != "Env/Production" {
		t.Errorf("labels = %v", h.issueBody["labels"])
	}
}

func TestCreateIssue_TokenIsCached(t *testing.T) {
	h := newHarness(t)
	c := h.client("")
	for i := 0; i < 2; i++ {
		if _, err := c.CreateIssue(t.Context(), "o", "r", "t", "b", nil); err != nil {
			t.Fatal(err)
		}
	}
	if h.tokens.Load() != 1 {
		t.Errorf("token requests = %d, want 1", h.tokens.Load())
	}
}

func TestCreateIssue_ScopesOptional(t *testing.T) {
	h := newHarness(t)
	if _, err := h.client("").CreateIssue(t.Context(), "o", "r", "t", "b", nil); err != nil {
		t.Fatal(err)
	}
	if _, has := h.tokenForms[0]["scope"]; has {
		t.Errorf("unset scopes sent a scope field: %v", h.tokenForms[0]["scope"])
	}
	if h.tokenForms[0]["grant_type"][0] != "client_credentials" {
		t.Errorf("grant_type = %v", h.tokenForms[0]["grant_type"])
	}

	h2 := newHarness(t)
	if _, err := h2.client("  issues:write   issues:read ").CreateIssue(t.Context(), "o", "r", "t", "b", nil); err != nil {
		t.Fatal(err)
	}
	if got := h2.tokenForms[0]["scope"]; len(got) != 1 || got[0] != "issues:write issues:read" {
		t.Errorf("scope = %v", got)
	}

	h3 := newHarness(t)
	if _, err := h3.client("   ").CreateIssue(t.Context(), "o", "r", "t", "b", nil); err != nil {
		t.Fatal(err)
	}
	if _, has := h3.tokenForms[0]["scope"]; has {
		t.Error("blank scopes sent a scope field")
	}
}

func TestCreateIssue_RefreshesTokenOn401(t *testing.T) {
	h := newHarness(t)
	h.issueStatus = func(call int) int {
		if call == 1 {
			return http.StatusUnauthorized
		}
		return http.StatusCreated
	}
	got, err := h.client("").CreateIssue(t.Context(), "o", "r", "t", "b", nil)
	if err != nil || got.Number != 42 {
		t.Fatalf("got %+v, %v", got, err)
	}
	if h.tokens.Load() != 2 || h.issueAuth[1] != "Bearer token-2" {
		t.Errorf("tokens=%d auth=%v", h.tokens.Load(), h.issueAuth)
	}
}

func TestCreateIssue_PersistentUnauthorized(t *testing.T) {
	h := newHarness(t)
	h.issueStatus = func(int) int { return http.StatusUnauthorized }
	_, err := h.client("").CreateIssue(t.Context(), "o", "r", "t", "b", nil)
	var ghErr *github.Error
	if !errors.As(err, &ghErr) || ghErr.StatusCode != http.StatusUnauthorized {
		t.Fatalf("err = %v", err)
	}
	if h.issueCalls.Load() != 2 {
		t.Errorf("calls = %d, want 2", h.issueCalls.Load())
	}
}

func TestCreateIssue_NonSuccessIsGithubError(t *testing.T) {
	for _, status := range []int{403, 404, 422, 500, 502} {
		h := newHarness(t)
		h.issueStatus = func(int) int { return status }
		_, err := h.client("").CreateIssue(t.Context(), "o", "r", "t", "b", nil)
		var ghErr *github.Error
		if !errors.As(err, &ghErr) || ghErr.StatusCode != status {
			t.Fatalf("status %d: err = %v", status, err)
		}
		for _, leak := range []string{testSecret, "token-1", "must not leak"} {
			if strings.Contains(err.Error(), leak) {
				t.Errorf("status %d: error text leaks %q: %v", status, leak, err)
			}
		}
	}
}

func TestCreateIssue_TokenFailureDoesNotLeakSecret(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid_client"}`))
	}))
	defer srv.Close()
	c := New(srv.URL, ClientCredentialsConfig{TokenURL: srv.URL + "/token", ClientID: "client-id-example", ClientSecret: testSecret})
	_, err := c.CreateIssue(t.Context(), "o", "r", "t", "b", nil)
	if err == nil || strings.Contains(err.Error(), testSecret) {
		t.Fatalf("err = %v", err)
	}
}

func TestCreateIssue_Validation(t *testing.T) {
	c := New("https://engineering.example.com", ClientCredentialsConfig{})
	if _, err := c.CreateIssue(t.Context(), "", "r", "t", "b", nil); err == nil {
		t.Error("empty owner accepted")
	}
	if _, err := c.CreateIssue(t.Context(), "o", "r", " ", "b", nil); err == nil {
		t.Error("blank title accepted")
	}
}
