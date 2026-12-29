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

package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/auth"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/service"
)

// stubAccess answers ResolveScope with a fixed scope or error; every other method of
// the interface is left nil (a call would panic, which these tests never make).
type stubAccess struct {
	service.AccessService
	scope service.AccessScope
	err   error
}

func (s stubAccess) ResolveScope(context.Context) (service.AccessScope, error) {
	return s.scope, s.err
}

// run sends one request through callerIdentityMiddleware and reports what the next
// handler saw in its context.
func runIdentityMiddleware(t *testing.T, access service.AccessService) (scope repository.SearchScope, attached, called bool) {
	t.Helper()
	next := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		called = true
		scope, attached = repository.CallerIdentityFromContext(r.Context())
	})
	callerIdentityMiddleware(access)(next).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	return scope, attached, called
}

// The customer view of the data source that talks to the previous system directly (a customer never gets New, Assess or
// Authorize change requests) is decided from the scope this middleware attaches, and the
// router tests of that rule run without a database, where a customer's scope can never
// be resolved at all (a customer is then the caller with nothing attached). The case
// where a customer's scope IS resolved (a deployment of that data source that also has a
// database to look the user up in) is this one: the middleware must hand the scope on
// exactly as resolved, restricted stays restricted.
func TestCallerIdentityMiddleware_AResolvedCustomerScopeStaysRestricted(t *testing.T) {
	want := service.AccessScope{ViewerEmail: "dana@customer.example", ProjectIDs: []string{"00000000-0000-4000-8000-000000000001"}}

	got, attached, called := runIdentityMiddleware(t, stubAccess{scope: want})

	if !called {
		t.Fatal("the next handler was not called")
	}
	if !attached {
		t.Fatal("a resolved scope was not attached to the context")
	}
	if got.Unrestricted {
		t.Error("a customer's scope came out unrestricted: every customer would get the staff view of change requests on the data source that talks to the previous system directly")
	}
	if got.ViewerEmail != want.ViewerEmail || !slices.Equal(got.ProjectIDs, want.ProjectIDs) {
		t.Errorf("scope = %+v, want %+v", got, want)
	}
}

func TestCallerIdentityMiddleware_AResolvedStaffScopeStaysUnrestricted(t *testing.T) {
	got, attached, _ := runIdentityMiddleware(t, stubAccess{scope: service.AccessScope{Unrestricted: true, HasInternalAccess: true}})

	if !attached || !got.Unrestricted || !got.HasInternalAccess {
		t.Errorf("scope = %+v (attached %v), want the unrestricted staff scope as resolved", got, attached)
	}
}

// A request whose scope cannot be resolved still reaches its handler, with nothing
// attached: that is what makes every consumer fail closed (the customer view applies to
// a request with no resolved scope).
func TestCallerIdentityMiddleware_AnUnresolvedScopeAttachesNothing(t *testing.T) {
	_, attached, called := runIdentityMiddleware(t, stubAccess{err: errors.New("no verified identity")})

	if !called {
		t.Fatal("the next handler was not called: the middleware must never reject")
	}
	if attached {
		t.Error("a scope was attached for a request whose scope could not be resolved")
	}
}

// A read-only caller (an account owner's "owned" view) may read but not change: a
// request that is not a read is refused before any handler runs, and a read
// goes through with the scope attached.
func TestCallerIdentityMiddleware_ReadOnlyCallerMayOnlyRead(t *testing.T) {
	access := stubAccess{scope: service.AccessScope{ReadOnly: true, ProjectIDs: []string{"p1"}}}
	for _, tc := range []struct {
		method, path string
		want         int
	}{
		{http.MethodGet, "/cases/1", http.StatusOK},
		{http.MethodPost, "/cases/search", http.StatusOK},
		{http.MethodPost, "/projects/aggregate", http.StatusOK},
		{http.MethodPost, "/cases/volume-trend", http.StatusOK},
		{http.MethodPost, "/attachments/locate", http.StatusOK},
		{http.MethodPost, "/attachments/upload", http.StatusForbidden},
		{http.MethodPost, "/attachments/delete", http.StatusForbidden},
		{http.MethodPost, "/cases", http.StatusForbidden},
		{http.MethodPost, "/cases/1/comments", http.StatusForbidden},
		{http.MethodPatch, "/cases/1", http.StatusForbidden},
		{http.MethodPut, "/cases/1", http.StatusForbidden},
		{http.MethodDelete, "/cases/1", http.StatusForbidden},
	} {
		called := false
		next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true })
		rec := httptest.NewRecorder()
		callerIdentityMiddleware(access)(next).ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, nil))
		if rec.Code != tc.want {
			t.Errorf("%s %s = %d, want %d", tc.method, tc.path, rec.Code, tc.want)
		}
		if called != (tc.want == http.StatusOK) {
			t.Errorf("%s %s: handler called = %v", tc.method, tc.path, called)
		}
	}
}

// Everyone else is untouched: only a ReadOnly scope is limited to reads.
func TestCallerIdentityMiddleware_OtherCallersMayWrite(t *testing.T) {
	for name, scope := range map[string]service.AccessScope{
		"customer": {ViewerEmail: "a@customer.example", ProjectIDs: []string{"p1"}},
		"staff":    {Unrestricted: true},
	} {
		called := false
		next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true })
		rec := httptest.NewRecorder()
		callerIdentityMiddleware(stubAccess{scope: scope})(next).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/cases", nil))
		if !called || rec.Code != http.StatusOK {
			t.Errorf("%s: POST /cases = %d, handler called = %v, want it to pass", name, rec.Code, called)
		}
	}
}

// An account owner's view-all header applies to reads only: a write is resolved
// as a customer scoped to the caller's contact projects, so they can act on a
// project they are a contact of and nowhere else.
func TestCallerIdentityMiddleware_OwnerWriteResolvesAsCustomer(t *testing.T) {
	for _, tc := range []struct {
		method, path               string
		wantReadOnly, wantMemberOf bool
	}{
		{http.MethodGet, "/cases/1", true, false},
		{http.MethodPost, "/cases/search", true, false},
		{http.MethodPatch, "/cases/1", false, true},
		{http.MethodPost, "/cases/1/comments", false, true},
	} {
		var got auth.Identity
		access := identityEchoAccess{got: &got}
		next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
		req := httptest.NewRequest(tc.method, tc.path, nil)
		req = req.WithContext(auth.WithIdentity(req.Context(), auth.Identity{ViewAllReadOnly: true}))
		callerIdentityMiddleware(access)(next).ServeHTTP(httptest.NewRecorder(), req)
		if got.ViewAllReadOnly != tc.wantReadOnly || got.ScopeToMemberships != tc.wantMemberOf {
			t.Errorf("%s %s: identity viewAllReadOnly=%v scopeToMemberships=%v, want %v/%v",
				tc.method, tc.path, got.ViewAllReadOnly, got.ScopeToMemberships, tc.wantReadOnly, tc.wantMemberOf)
		}
	}
}

// identityEchoAccess records the identity ResolveScope was asked about.
type identityEchoAccess struct {
	service.AccessService
	got *auth.Identity
}

func (s identityEchoAccess) ResolveScope(ctx context.Context) (service.AccessScope, error) {
	*s.got = auth.IdentityFromContext(ctx)
	return service.AccessScope{}, nil
}

// A restricted project can be read but not changed: a write that already leaves
// suspended projects out leaves restricted ones out too, and a read never does.
func TestCallerIdentityMiddleware_RestrictedProjectsAreLeftOutOnlyOfWrites(t *testing.T) {
	for _, tc := range []struct {
		method, path string
		header       bool
		want         bool
	}{
		{http.MethodGet, "/cases/1", true, false},
		{http.MethodPost, "/cases/search", true, false},
		{http.MethodPost, "/projects/1/instances/metrics/search", true, false},
		{http.MethodPatch, "/cases/1", true, true},
		{http.MethodPost, "/cases", true, true},
		{http.MethodPost, "/cases/1/comments", true, true},
		{http.MethodDelete, "/registry-tokens/1", true, true},
		// Without the header nothing is asked for, and nothing is added.
		{http.MethodPatch, "/cases/1", false, false},
		{http.MethodPost, "/cases", false, false},
	} {
		var got auth.Identity
		next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
		req := httptest.NewRequest(tc.method, tc.path, nil)
		req = req.WithContext(auth.WithIdentity(req.Context(), auth.Identity{ExcludeSuspendedProjects: tc.header}))
		callerIdentityMiddleware(identityEchoAccess{got: &got})(next).ServeHTTP(httptest.NewRecorder(), req)
		if got.ExcludeRestrictedProjects != tc.want {
			t.Errorf("%s %s (header=%v): ExcludeRestrictedProjects = %v, want %v", tc.method, tc.path, tc.header, got.ExcludeRestrictedProjects, tc.want)
		}
	}
}
