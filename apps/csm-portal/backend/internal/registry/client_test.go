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

package registry

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/apierror"
)

// newTestClient serves both the OAuth2 token endpoint and the registry API
// from one fake server and returns a client pointed at it.
func newTestClient(t *testing.T, api http.HandlerFunc) *Client {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"test-access-token","token_type":"Bearer","expires_in":3600}`))
	})
	mux.HandleFunc("/", api)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return newClient(Config{BaseURL: srv.URL + "/", TokenURL: srv.URL + "/token", ClientID: "id", ClientSecret: "secret"})
}

func TestValidateBaseURL(t *testing.T) {
	for _, bad := range []string{"", "http://registry.example.com", "registry.example.com", "https://", "ftp://registry.example.com"} {
		if err := ValidateBaseURL(bad); err == nil {
			t.Errorf("ValidateBaseURL(%q) = nil, want an error", bad)
		}
	}
	if err := ValidateBaseURL("https://registry.example.com/v1"); err != nil {
		t.Errorf("https URL rejected: %v", err)
	}
	if _, err := NewClient(Config{BaseURL: "http://registry.example.com"}); err == nil {
		t.Error("NewClient accepted an http base URL")
	}
}

func TestSearchTokens_RequestAndUnfilteredDecode(t *testing.T) {
	var gotAuth, gotPath, gotMethod string
	var gotBody map[string]any
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		gotAuth, gotPath, gotMethod = r.Header.Get("Authorization"), r.URL.Path, r.Method
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		_, _ = w.Write([]byte(`[
			{"id":1,"name":"robot$a","displayName":"a","description":"internal##encoding","creationTime":"2026-01-02T03:04:05Z","tokenType":"Service","createdFor":"svc@example.com","createdBy":"jane.doe@example.com","expiresAt":1900000000,"disable":false,"duration":365,"permissions":[{"namespace":"ns-one"}]},
			{"id":2,"name":"robot$b","tokenType":"Legacy","expiresAt":-1,"disable":true,"duration":0,"permissions":null}
		]`))
	})

	got, err := c.SearchTokens(context.Background(), SearchPayload{
		AccountID: "00000000-0000-0000-0000-000000000001", ProjectID: "00000000-0000-0000-0000-000000000002", IsAdmin: true,
	})
	if err != nil {
		t.Fatalf("SearchTokens: %v", err)
	}
	if gotMethod != http.MethodPost || gotPath != "/robot-accounts/search" {
		t.Errorf("request = %s %s", gotMethod, gotPath)
	}
	if gotAuth != "Bearer test-access-token" {
		t.Errorf("Authorization = %q, want the client-credentials bearer", gotAuth)
	}
	if gotBody["snAccountId"] != "00000000-0000-0000-0000-000000000001" || gotBody["snProjectId"] != "00000000-0000-0000-0000-000000000002" || gotBody["isAdmin"] != true {
		t.Errorf("body = %v", gotBody)
	}
	if _, has := gotBody["userEmail"]; has {
		t.Error("userEmail must be omitted for an admin listing")
	}
	if len(got) != 2 {
		t.Fatalf("len = %d, want 2 (nothing dropped)", len(got))
	}
	if got[1].TokenType == nil || *got[1].TokenType != "Legacy" || !got[1].Disable || *got[1].ExpiresAt != -1 {
		t.Errorf("unknown-type disabled token not passed through: %+v", got[1])
	}
	if out, _ := json.Marshal(got); strings.Contains(string(out), "internal##encoding") || strings.Contains(string(out), "description") {
		t.Errorf("description leaked into the marshalled token: %s", out)
	}
}

func TestSearchTokens_UpstreamError(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`boom`))
	})
	_, err := c.SearchTokens(context.Background(), SearchPayload{AccountID: "a", ProjectID: "p", IsAdmin: true})
	apiErr, ok := err.(*apierror.Error)
	if !ok || apiErr.StatusCode != http.StatusInternalServerError {
		t.Fatalf("err = %#v, want *apierror.Error 500", err)
	}
}

func TestSearchTokens_BadJSON(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{`)) })
	if _, err := c.SearchTokens(context.Background(), SearchPayload{}); err == nil {
		t.Fatal("want a decode error, got nil")
	}
}
