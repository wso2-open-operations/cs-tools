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

package middleware

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/entity"
)

// AllowSuspendedProjects marks a request so that its entity-service calls still
// see the caller's suspended projects. Every other request asks entity-service to
// leave suspended projects out (entity.WithSuspendedProjectsVisible), which makes
// their cases, deployments, conversations and the rest unreachable even to a
// caller who goes around the web UI. Only the reads the suspended-project page
// itself makes use this: the profile, the project, its filters and features, and
// the project list.
func AllowSuspendedProjects(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(entity.WithSuspendedProjectsVisible(r.Context())))
	})
}

// suspendedProjectsTTL is how long a caller's list of suspended projects is
// reused as a hint (see SuspendedProjectIndex.IDs). Nothing that blocks a request
// relies on it alone, so a reopened project is never blocked because of it.
const suspendedProjectsTTL = 30 * time.Second

// suspendedProjectsPageSize and maxSuspendedProjectsPages bound the lookup. A
// caller is a contact of a handful of projects, so a list this long is never
// reached in practice.
const (
	suspendedProjectsPageSize = 100
	maxSuspendedProjectsPages = 5
)

// SuspendedProjectIndex answers which of the caller's own projects are suspended.
// The cache is per process and has no cross-pod invalidation, which is why it is
// only a hint.
type SuspendedProjectIndex struct {
	projects ProjectSearcher
	ttl      time.Duration
	now      func() time.Time

	mu    sync.Mutex
	cache map[string]suspendedProjectsEntry
}

type suspendedProjectsEntry struct {
	ids       map[string]bool
	expiresAt time.Time
}

// NewSuspendedProjectIndex builds the index. projects is the entity client.
func NewSuspendedProjectIndex(projects ProjectSearcher) *SuspendedProjectIndex {
	return &SuspendedProjectIndex{projects: projects, ttl: suspendedProjectsTTL, now: time.Now, cache: map[string]suspendedProjectsEntry{}}
}

// IDs returns the lower-cased ids of the projects the caller is a registered
// contact of whose closure state is Suspended, from a cache that lives for the TTL
// in this process only. Treat it as a HINT: it can be up to the TTL stale, and
// every pod has its own copy, so a decision that blocks a request must be
// confirmed with Fresh. The hint is what keeps a caller with no suspended project
// (nearly everyone) from costing any extra call.
func (x *SuspendedProjectIndex) IDs(ctx context.Context, userID string) (map[string]bool, error) {
	now := x.now()
	x.mu.Lock()
	if e, ok := x.cache[userID]; ok && now.Before(e.expiresAt) {
		x.mu.Unlock()
		return e.ids, nil
	}
	x.mu.Unlock()
	return x.Fresh(ctx, userID)
}

// Fresh asks entity-service now, ignoring the cache, and refreshes the cache with
// the answer. The search is scoped to the caller's own memberships, so staff (who
// see every project) are asked about their own projects only, and it asks with
// suspended projects visible, or the answer would always be "none". A failed
// lookup is returned, never cached.
func (x *SuspendedProjectIndex) Fresh(ctx context.Context, userID string) (map[string]bool, error) {
	now := x.now()
	scoped := entity.WithScopeToMemberships(entity.WithSuspendedProjectsVisible(ctx))
	ids := map[string]bool{}
	for page := 0; page < maxSuspendedProjectsPages; page++ {
		resp, err := x.projects.SearchProjects(scoped, entity.SearchProjectsRequest{
			Pagination:    entity.Pagination{Limit: suspendedProjectsPageSize, Offset: page * suspendedProjectsPageSize},
			ClosureStatus: "Suspended",
		})
		if err != nil {
			return nil, err
		}
		for _, p := range resp.Projects {
			ids[strings.ToLower(p.ID)] = true
		}
		if len(resp.Projects) < suspendedProjectsPageSize {
			break
		}
	}

	x.mu.Lock()
	defer x.mu.Unlock()
	for uid, e := range x.cache {
		if now.After(e.expiresAt) {
			delete(x.cache, uid)
		}
	}
	x.cache[userID] = suspendedProjectsEntry{ids: ids, expiresAt: now.Add(x.ttl)}
	return ids, nil
}

// TotalProjects returns how many projects the caller is a registered contact of,
// suspended or not, read live (nothing is cached). It is asked only after Fresh
// found a suspended project, to tell "some of my projects are suspended" from
// "all of them are".
func (x *SuspendedProjectIndex) TotalProjects(ctx context.Context) (int, error) {
	scoped := entity.WithScopeToMemberships(entity.WithSuspendedProjectsVisible(ctx))
	resp, err := x.projects.SearchProjects(scoped, entity.SearchProjectsRequest{Pagination: entity.Pagination{Limit: 1}})
	if err != nil {
		return 0, err
	}
	return resp.Total, nil
}

// SuspendedMemberGuard blocks the routes that have no project in them at all
// (product updates, security vulnerabilities) for a caller whose projects are ALL
// suspended. Those routes cannot be tied to one project, so the caller decides: a
// caller with at least one project that is not suspended keeps them (the request
// cannot say which project it is for), a caller whose every project is suspended
// has nothing they may use them for. The per-project routes are blocked by
// entity-service (see AllowSuspendedProjects) and answered with 403 by
// SuspendedStatusGuard.
type SuspendedMemberGuard struct {
	index *SuspendedProjectIndex
	staff StaffChecker
}

// StaffChecker tells WSO2 staff, whom entity-service leaves unrestricted, from
// customers. The suspended-project guards exempt staff, as entity-service does:
// a staff user who is also a contact of a suspended project is not a customer of
// it for this purpose.
type StaffChecker interface {
	IsStaff(ctx context.Context) (bool, error)
}

// isStaff is false when no checker is set or the check fails: an unknown caller is
// treated as a customer, so a failed check can only narrow access.
func isStaff(ctx context.Context, c StaffChecker) bool {
	if c == nil {
		return false
	}
	ok, err := c.IsStaff(ctx)
	return err == nil && ok
}

// NewSuspendedMemberGuard builds the guard on a shared index. staff may be nil.
func NewSuspendedMemberGuard(index *SuspendedProjectIndex, staff StaffChecker) *SuspendedMemberGuard {
	return &SuspendedMemberGuard{index: index, staff: staff}
}

// Block wraps next so it runs unless every one of the caller's projects is
// suspended. The answer is always read live (SuspendedProjectIndex.Fresh): these routes are rare
// and have no other check behind them, so a reopened project must unblock at once
// on every pod, and a newly suspended one must block at once. When the lookup
// fails the request is refused (503), never let through: an outage must not open
// what a suspension closed.
func (g *SuspendedMemberGuard) Block(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user := UserInfoFromContext(r.Context())
		if user == nil || isStaff(r.Context(), g.staff) {
			next.ServeHTTP(w, r)
			return
		}
		ids, err := g.index.Fresh(r.Context(), user.UserID)
		if err != nil {
			slog.ErrorContext(r.Context(), "could not check whether the caller is a member of a suspended project", "userID", user.UserID, "err", summarizeRoleErr(err))
			writeSuspendedBlock(w, http.StatusServiceUnavailable, "Unable to verify project status. Please try again shortly.")
			return
		}
		if len(ids) == 0 {
			next.ServeHTTP(w, r)
			return
		}
		total, err := g.index.TotalProjects(r.Context())
		if err != nil {
			slog.ErrorContext(r.Context(), "could not count the caller's projects", "userID", user.UserID, "err", summarizeRoleErr(err))
			writeSuspendedBlock(w, http.StatusServiceUnavailable, "Unable to verify project status. Please try again shortly.")
			return
		}
		if total > len(ids) {
			// At least one project is not suspended: let the request through.
			next.ServeHTTP(w, r)
			return
		}
		slog.WarnContext(r.Context(), "request blocked: project is suspended (all of the caller's projects are suspended)",
			"userID", user.UserID, "suspendedProjects", len(ids), "method", r.Method, "path", r.URL.Path)
		writeSuspendedBlock(w, http.StatusForbidden, "This is not available while all of your projects are suspended.")
	})
}

func writeSuspendedBlock(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(authErrorBody{Message: message})
}
