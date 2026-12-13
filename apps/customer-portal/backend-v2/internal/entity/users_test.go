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

package entity

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func patchMeBody(t *testing.T, req PatchUserMeRequest) map[string]any {
	t.Helper()
	var got map[string]any
	mux := http.NewServeMux()
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"t","token_type":"Bearer","expires_in":3600}`))
	})
	mux.HandleFunc("PATCH /users/me", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(b, &got); err != nil {
			t.Errorf("decode: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"message":"ok","user":{"id":"u"}}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c := NewClient(Config{BaseURL: srv.URL, TokenURL: srv.URL + "/token", ClientID: "c", ClientSecret: "s"})
	if _, err := c.PatchMe(context.Background(), req); err != nil {
		t.Fatalf("PatchMe: %v", err)
	}
	return got
}

func TestPatchMe_TimeZoneOnlyOmitsPhoneKey(t *testing.T) {
	tz := "Asia/Colombo"
	got := patchMeBody(t, PatchUserMeRequest{TimeZone: &tz})
	if _, has := got["phone"]; has {
		t.Fatalf("phone key sent: %v", got)
	}
	if got["timeZone"] != tz {
		t.Fatalf("body = %v", got)
	}
}

func TestPatchMe_PhoneOnlyOmitsTimeZoneAndKeepsEmptyPhone(t *testing.T) {
	empty := ""
	got := patchMeBody(t, PatchUserMeRequest{Phone: &empty})
	if _, has := got["timeZone"]; has {
		t.Fatalf("timeZone key sent: %v", got)
	}
	if v, has := got["phone"]; !has || v != "" {
		t.Fatalf("empty phone must be sent, body = %v", got)
	}
}

func TestScopeToMembershipsHeader(t *testing.T) {
	var projectsHeader, meHeader string
	mux := http.NewServeMux()
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"t","token_type":"Bearer","expires_in":3600}`))
	})
	mux.HandleFunc("POST /projects/search", func(w http.ResponseWriter, r *http.Request) {
		projectsHeader = r.Header.Get("x-scope-to-memberships")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"projects":[]}`))
	})
	mux.HandleFunc("GET /users/me", func(w http.ResponseWriter, r *http.Request) {
		meHeader = r.Header.Get("x-scope-to-memberships")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"u","roles":[]}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c := NewClient(Config{BaseURL: srv.URL, TokenURL: srv.URL + "/token", ClientID: "c", ClientSecret: "s"})

	if _, err := c.SearchProjects(context.Background(), SearchProjectsRequest{}); err != nil {
		t.Fatal(err)
	}
	if projectsHeader != "" {
		t.Errorf("header sent without the marker: %q", projectsHeader)
	}
	scoped := WithScopeToMemberships(context.Background())
	if _, err := c.SearchProjects(scoped, SearchProjectsRequest{}); err != nil {
		t.Fatal(err)
	}
	if projectsHeader != "true" {
		t.Errorf("header = %q, want true", projectsHeader)
	}
	if _, err := c.GetMe(scoped); err != nil {
		t.Fatal(err)
	}
	if meHeader != "" {
		t.Errorf("GetMe must never be member-scoped, header = %q", meHeader)
	}
}

// TestPortalViewHeader pins that the view rides on every kind of call (one
// shared request path), and that the caller's own profile never carries it.
func TestPortalViewHeader(t *testing.T) {
	seen := map[string]string{}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"t","token_type":"Bearer","expires_in":3600}`))
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		seen[r.Method+" "+r.URL.Path] = r.Header.Get("x-portal-view")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c := NewClient(Config{BaseURL: srv.URL, TokenURL: srv.URL + "/token", ClientID: "c", ClientSecret: "s"})

	calls := map[string]func(ctx context.Context){
		"POST /projects/search":    func(ctx context.Context) { _, _ = c.SearchProjects(ctx, SearchProjectsRequest{}) },
		"GET /projects/p-1":        func(ctx context.Context) { _, _ = c.GetProject(ctx, "p-1") },
		"GET /cases/c-1":           func(ctx context.Context) { _, _ = c.GetCase(ctx, "c-1") },
		"POST /deployments/search": func(ctx context.Context) { _, _ = c.SearchDeployments(ctx, SearchDeploymentsRequest{}) },
	}
	for route, call := range calls {
		call(context.Background())
		if seen[route] != "" {
			t.Errorf("%s: header sent without a view: %q", route, seen[route])
		}
		call(WithPortalView(context.Background(), PortalViewAll))
		if seen[route] != PortalViewAll {
			t.Errorf("%s: header = %q, want all", route, seen[route])
		}
	}

	if _, err := c.GetMe(WithPortalView(context.Background(), PortalViewAll)); err != nil {
		t.Fatal(err)
	}
	if got := seen["GET /users/me"]; got != "" {
		t.Errorf("GetMe must never carry a view, header = %q", got)
	}
}
