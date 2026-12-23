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
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/middleware"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/registry"
	"golang.org/x/oauth2"
)

type fakeRegistryProject struct {
	body []byte
	err  error
}

func (f *fakeRegistryProject) GetProject(context.Context, string) ([]byte, error) {
	return f.body, f.err
}

type fakeRegistrySearcher struct {
	tokens []registry.Token
	err    error
	got    registry.SearchPayload
	called bool
}

func (f *fakeRegistrySearcher) SearchTokens(_ context.Context, p registry.SearchPayload) ([]registry.Token, error) {
	f.called, f.got = true, p
	return f.tokens, f.err
}

func TestGetProjectRegistryTokens(t *testing.T) {
	const projectID = "11111111-1111-1111-1111-111111111111"
	const accountID = "22222222-2222-2222-2222-222222222222"
	projectBody := []byte(`{"id":"` + projectID + `","account":{"id":"` + accountID + `"}}`)
	str := func(s string) *string { return &s }
	i64 := func(n int64) *int64 { return &n }

	serve := func(h *RegistryTokenHandler, id string, withAuth bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "/projects/"+id+"/registry-tokens", nil)
		r.SetPathValue("id", id)
		if withAuth {
			r = withUser(r)
		}
		w := httptest.NewRecorder()
		h.GetProjectRegistryTokens(w, r)
		return w
	}

	t.Run("requires authenticated user", func(t *testing.T) {
		w := serve(NewRegistryTokenHandler(&fakeRegistryProject{body: projectBody}, &fakeRegistrySearcher{}), projectID, false)
		assertStatus(t, w, http.StatusUnauthorized)
	})

	t.Run("invalid project id", func(t *testing.T) {
		for _, id := range []string{"", "not-a-uuid"} {
			s := &fakeRegistrySearcher{}
			w := serve(NewRegistryTokenHandler(&fakeRegistryProject{body: projectBody}, s), id, true)
			assertStatus(t, w, http.StatusBadRequest)
			assertErrorMessage(t, w, ErrMsgInvalidUUID)
			if s.called {
				t.Errorf("registry was called for invalid id %q", id)
			}
		}
	})

	t.Run("lists every token unfiltered, with the account id from the project", func(t *testing.T) {
		s := &fakeRegistrySearcher{tokens: []registry.Token{
			{ID: i64(1), Name: "robot$one", TokenType: str("Service"), CreatedBy: str("jane.doe@example.com"), ExpiresAt: i64(1900000000), Duration: 365, Permissions: []registry.Permission{{Namespace: "ns-a"}}},
			{ID: i64(2), Name: "robot$two", TokenType: str("SomethingNew"), ExpiresAt: i64(-1), Disable: true},
		}}
		w := serve(NewRegistryTokenHandler(&fakeRegistryProject{body: projectBody}, s), projectID, true)
		assertStatus(t, w, http.StatusOK)
		assertContentType(t, w, "application/json")

		if s.got.AccountID != accountID || s.got.ProjectID != projectID || !s.got.IsAdmin {
			t.Errorf("search payload = %+v", s.got)
		}
		var resp struct {
			Tokens []map[string]any `json:"tokens"`
			Total  int              `json:"total"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if resp.Total != 2 || len(resp.Tokens) != 2 {
			t.Fatalf("total=%d len=%d, want 2 and 2", resp.Total, len(resp.Tokens))
		}
		if resp.Tokens[1]["tokenType"] != "SomethingNew" || resp.Tokens[1]["disable"] != true {
			t.Errorf("unknown type / disabled token not passed through: %v", resp.Tokens[1])
		}
		if perms, ok := resp.Tokens[1]["permissions"].([]any); !ok || len(perms) != 0 {
			t.Errorf("nil permissions must serialise as [], got %v", resp.Tokens[1]["permissions"])
		}
		for _, banned := range []string{"description", "secret"} {
			if strings.Contains(w.Body.String(), banned) {
				t.Errorf("response contains %q", banned)
			}
		}
	})

	t.Run("no tokens is an empty list", func(t *testing.T) {
		w := serve(NewRegistryTokenHandler(&fakeRegistryProject{body: projectBody}, &fakeRegistrySearcher{}), projectID, true)
		assertStatus(t, w, http.StatusOK)
		if !strings.Contains(w.Body.String(), `"tokens":[]`) {
			t.Errorf("body = %s", w.Body.String())
		}
	})

	t.Run("project not found", func(t *testing.T) {
		s := &fakeRegistrySearcher{}
		p := &fakeRegistryProject{err: &apierror.Error{StatusCode: http.StatusNotFound, Body: "{}"}}
		w := serve(NewRegistryTokenHandler(p, s), projectID, true)
		assertStatus(t, w, http.StatusNotFound)
		assertErrorMessage(t, w, ErrMsgNotFound)
		if s.called {
			t.Error("registry was called for an unknown project")
		}
	})

	t.Run("project without account id", func(t *testing.T) {
		s := &fakeRegistrySearcher{}
		w := serve(NewRegistryTokenHandler(&fakeRegistryProject{body: []byte(`{"id":"x"}`)}, s), projectID, true)
		assertStatus(t, w, http.StatusInternalServerError)
		if s.called {
			t.Error("registry was called without an account id")
		}
	})

	t.Run("upstream registry errors are errors, never an empty list", func(t *testing.T) {
		cases := []struct {
			name string
			err  error
			want int
		}{
			{"500", &apierror.Error{StatusCode: 500, Body: "internal detail"}, http.StatusInternalServerError},
			{"503", &apierror.Error{StatusCode: 503}, http.StatusServiceUnavailable},
			{"registry 401 is not the caller's", &apierror.Error{StatusCode: 401}, http.StatusBadGateway},
			{"registry 403 is not the caller's", &apierror.Error{StatusCode: 403}, http.StatusBadGateway},
			{"registry 404 is not a missing project", &apierror.Error{StatusCode: 404}, http.StatusBadGateway},
			{"transport failure", errors.New("dial tcp: refused"), http.StatusInternalServerError},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				w := serve(NewRegistryTokenHandler(&fakeRegistryProject{body: projectBody}, &fakeRegistrySearcher{err: tc.err}), projectID, true)
				assertStatus(t, w, tc.want)
				assertErrorMessage(t, w, "Failed to retrieve registry tokens.")
				if strings.Contains(w.Body.String(), "internal detail") || strings.Contains(w.Body.String(), `"tokens"`) {
					t.Errorf("body leaks upstream detail or an empty list: %s", w.Body.String())
				}
			})
		}
	})

	t.Run("not configured", func(t *testing.T) {
		w := serve(NewRegistryTokenHandler(&fakeRegistryProject{body: projectBody}, nil), projectID, true)
		assertStatus(t, w, http.StatusServiceUnavailable)
		assertErrorMessage(t, w, ErrMsgRegistryNotConfigured)
	})
}

// TestRegistryTokensRoute_PermViewGate pins the route's permission: PermView,
// the same floor as the project metadata and onboarding-status reads. A caller
// holding no role that grants it is refused before the handler runs.
func TestRegistryTokensRoute_PermViewGate(t *testing.T) {
	g := NewAccessGuard(testAccessConfig())
	for _, tc := range []struct {
		name  string
		roles []string
		want  int
	}{
		{"viewer", []string{"test-viewer"}, http.StatusNoContent},
		{"cs engineer", []string{"test-cs-engineer"}, http.StatusNoContent},
		{"sales solutions (shared-entity reads only)", []string{"test-sales-solutions"}, http.StatusForbidden},
		{"no roles", nil, http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reached := false
			h := g.Require(PermView, func(w http.ResponseWriter, _ *http.Request) {
				reached = true
				w.WriteHeader(http.StatusNoContent)
			})
			user := &middleware.UserInfo{Email: "staff@example.com", UserID: "user-1", Roles: tc.roles}
			req := httptest.NewRequest(http.MethodGet, "/projects/x/registry-tokens", nil)
			w := httptest.NewRecorder()
			h(w, req.WithContext(middleware.WithUserInfo(req.Context(), user)))
			if w.Code != tc.want || reached != (tc.want == http.StatusNoContent) {
				t.Errorf("status=%d reached=%v, want %d", w.Code, reached, tc.want)
			}
		})
	}
}

func TestRegistryLogError_DropsUpstreamBody(t *testing.T) {
	up := &apierror.Error{StatusCode: http.StatusInternalServerError, Body: `{"email":"jane.doe@example.com"}`}
	got := upstreamLogError(fmt.Errorf("wrapped: %w", up))
	text := fmt.Sprint(got)
	if strings.Contains(text, "jane.doe@example.com") {
		t.Fatalf("upstream body leaked into the log value: %q", text)
	}
	if !strings.Contains(text, "500") {
		t.Fatalf("expected the upstream status in the log value, got %q", text)
	}

	plain := errors.New("dial tcp: timeout")
	if upstreamLogError(plain) != plain {
		t.Fatal("a non-upstream error should be logged as is")
	}
}

func TestRegistryLogError_DropsTokenEndpointBody(t *testing.T) {
	tokenErr := &oauth2.RetrieveError{
		Response:         &http.Response{StatusCode: http.StatusUnauthorized},
		Body:             []byte("secret-detail"),
		ErrorDescription: "secret-detail",
	}
	got := upstreamLogError(fmt.Errorf("registry: search tokens: %w", tokenErr))
	if got != "token endpoint returned 401" {
		t.Fatalf("want status only, got %v", got)
	}
}
