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

package service

import (
	"slices"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/auth"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// A customer portal request that asks for suspended projects to be left out gets
// a scope without them, and the scope says so, so row level security leaves them
// out too.
func TestAccessService_ExcludeSuspendedProjects(t *testing.T) {
	const email = "jane@example.com"
	projects := []string{"p-open", "p-suspended", "p-open-2"}
	repo := func() *fakeAccessRepo {
		return &fakeAccessRepo{users: []repository.AccessUser{userOf("EXTERNAL", true)}, projects: projects, suspended: []string{"p-suspended"}}
	}

	t.Run("a customer without the header keeps every registered project", func(t *testing.T) {
		r := repo()
		scope, err := NewAccessService(r, testClientConfig).ResolveScope(idCtx(auth.Identity{Validated: true, ClientID: "customer-portal", UserEmail: email}))
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(scope.ProjectIDs, projects) || len(scope.ExcludedClosureStates) > 0 {
			t.Fatalf("scope = %+v, want every project and no exclusion", scope)
		}
		if r.notSuspendedCalls != 0 {
			t.Fatalf("the suspended-excluding read ran without the header")
		}
	})

	t.Run("a customer with the header loses the suspended project", func(t *testing.T) {
		r := repo()
		scope, err := NewAccessService(r, testClientConfig).ResolveScope(idCtx(auth.Identity{Validated: true, ClientID: "customer-portal", UserEmail: email, ExcludeSuspendedProjects: true}))
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(scope.ProjectIDs, []string{"p-open", "p-open-2"}) {
			t.Fatalf("ProjectIDs = %v, want the suspended project left out", scope.ProjectIDs)
		}
		if len(scope.ExcludedClosureStates) == 0 {
			t.Fatal("the scope must record the exclusion so row level security applies it too")
		}
		if !slices.Equal(scope.ContactProjectIDs, scope.ProjectIDs) {
			t.Fatalf("ContactProjectIDs = %v, want the same list", scope.ContactProjectIDs)
		}
	})

	t.Run("a customer whose every project is suspended gets an empty, non-nil list", func(t *testing.T) {
		r := &fakeAccessRepo{users: []repository.AccessUser{userOf("EXTERNAL", true)}, projects: []string{"p1"}, suspended: []string{"p1"}}
		scope, err := NewAccessService(r, testClientConfig).ResolveScope(idCtx(auth.Identity{Validated: true, ClientID: "customer-portal", UserEmail: email, ExcludeSuspendedProjects: true}))
		if err != nil {
			t.Fatal(err)
		}
		if scope.Unrestricted || scope.ProjectIDs == nil || len(scope.ProjectIDs) != 0 {
			t.Fatalf("scope = %+v, want an empty list, never an unrestricted scope", scope)
		}
	})

	t.Run("an internal user scoped to their memberships loses it too", func(t *testing.T) {
		r := &fakeAccessRepo{users: []repository.AccessUser{userOf("INTERNAL", true)}, projects: projects, suspended: []string{"p-suspended"}}
		scope, err := NewAccessService(r, testClientConfig).ResolveScope(idCtx(auth.Identity{Validated: true, ClientID: "customer-portal", UserEmail: email, ScopeToMemberships: true, ExcludeSuspendedProjects: true}))
		if err != nil {
			t.Fatal(err)
		}
		if scope.Unrestricted || slices.Contains(scope.ProjectIDs, "p-suspended") || len(scope.ExcludedClosureStates) == 0 {
			t.Fatalf("scope = %+v", scope)
		}
	})

	t.Run("staff with an unrestricted scope are not narrowed by it", func(t *testing.T) {
		r := &fakeAccessRepo{users: []repository.AccessUser{userOf("INTERNAL", true)}, projects: projects, suspended: []string{"p-suspended"}}
		scope, err := NewAccessService(r, testClientConfig).ResolveScope(idCtx(auth.Identity{Validated: true, ClientID: "customer-portal", UserEmail: email, ExcludeSuspendedProjects: true}))
		if err != nil {
			t.Fatal(err)
		}
		if !scope.Unrestricted || len(scope.ExcludedClosureStates) > 0 {
			t.Fatalf("scope = %+v, want staff left unrestricted", scope)
		}
	})

	t.Run("another client id ignores the header", func(t *testing.T) {
		for _, id := range []auth.Identity{
			{Validated: true, ClientID: "csm-portal", UserEmail: "agent@wso2.com", ExcludeSuspendedProjects: true},
			{Validated: true, ClientID: "integration", ExcludeSuspendedProjects: true},
		} {
			r := repo()
			scope, err := NewAccessService(r, testClientConfig).ResolveScope(idCtx(id))
			if err != nil {
				t.Fatal(err)
			}
			if !scope.Unrestricted || len(scope.ExcludedClosureStates) > 0 || r.notSuspendedCalls != 0 {
				t.Fatalf("%s: scope = %+v, want it unchanged", id.ClientID, scope)
			}
		}
	})

	t.Run("with no client id at all a customer is not narrowed either", func(t *testing.T) {
		r := repo()
		scope, err := NewAccessService(r, testClientConfig).ResolveScope(idCtx(auth.Identity{Validated: true, UserEmail: email, ExcludeSuspendedProjects: true}))
		if err != nil {
			t.Fatal(err)
		}
		if len(scope.ExcludedClosureStates) > 0 || !slices.Equal(scope.ProjectIDs, projects) {
			t.Fatalf("scope = %+v: only the customer portal backend may ask for this", scope)
		}
	})
}

// A restricted project can be read but not changed: the write flag (set by the
// server for a write) leaves restricted projects out as well, and the scope says
// so for row level security.
func TestAccessService_ExcludeRestrictedProjectsOnWrites(t *testing.T) {
	const email = "jane@example.com"
	projects := []string{"p-open", "p-suspended", "p-restricted"}
	newRepo := func() *fakeAccessRepo {
		return &fakeAccessRepo{users: []repository.AccessUser{userOf("EXTERNAL", true)}, projects: projects,
			suspended: []string{"p-suspended"}, restricted: []string{"p-restricted"}}
	}

	t.Run("a read keeps a restricted project", func(t *testing.T) {
		r := newRepo()
		scope, err := NewAccessService(r, testClientConfig).ResolveScope(idCtx(auth.Identity{Validated: true, ClientID: "customer-portal", UserEmail: email, ExcludeSuspendedProjects: true}))
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(scope.ProjectIDs, []string{"p-open", "p-restricted"}) || !slices.Equal(scope.ExcludedClosureStates, []string{"SUSPENDED"}) {
			t.Fatalf("scope = %+v, want only the suspended project left out", scope)
		}
	})

	t.Run("a write loses the restricted project too", func(t *testing.T) {
		r := newRepo()
		scope, err := NewAccessService(r, testClientConfig).ResolveScope(idCtx(auth.Identity{Validated: true, ClientID: "customer-portal", UserEmail: email, ExcludeSuspendedProjects: true, ExcludeRestrictedProjects: true}))
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(scope.ProjectIDs, []string{"p-open"}) || !slices.Equal(scope.ExcludedClosureStates, []string{"SUSPENDED", "RESTRICTED"}) {
			t.Fatalf("scope = %+v, want both closed states left out", scope)
		}
	})

	t.Run("the write flag alone does nothing: it only narrows a request that asked for exclusion", func(t *testing.T) {
		r := newRepo()
		scope, err := NewAccessService(r, testClientConfig).ResolveScope(idCtx(auth.Identity{Validated: true, ClientID: "customer-portal", UserEmail: email, ExcludeRestrictedProjects: true}))
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(scope.ProjectIDs, projects) || len(scope.ExcludedClosureStates) != 0 {
			t.Fatalf("scope = %+v, want nothing excluded", scope)
		}
	})

	t.Run("staff and other clients are not narrowed", func(t *testing.T) {
		for _, id := range []auth.Identity{
			{Validated: true, ClientID: "customer-portal", UserEmail: email, ExcludeSuspendedProjects: true, ExcludeRestrictedProjects: true},
			{Validated: true, ClientID: "csm-portal", UserEmail: "agent@wso2.com", ExcludeSuspendedProjects: true, ExcludeRestrictedProjects: true},
		} {
			r := &fakeAccessRepo{users: []repository.AccessUser{userOf("INTERNAL", true)}, projects: projects, restricted: []string{"p-restricted"}}
			scope, err := NewAccessService(r, testClientConfig).ResolveScope(idCtx(id))
			if err != nil {
				t.Fatal(err)
			}
			if !scope.Unrestricted || len(scope.ExcludedClosureStates) != 0 {
				t.Fatalf("%s: scope = %+v, want unrestricted", id.ClientID, scope)
			}
		}
	})
}
