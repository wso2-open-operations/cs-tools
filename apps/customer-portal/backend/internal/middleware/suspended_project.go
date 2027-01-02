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
// reached in practice. The page size must not exceed the entity service's search
// limit (50): a larger page is refused and every lookup fails.
const (
	suspendedProjectsPageSize = 50
	maxSuspendedProjectsPages = 10
)

// Closure states (the project's overall state, as the project search spells them)
// the guards act on.
const (
	closureSuspended  = "Suspended"
	closureRestricted = "Restricted"
)

// ClosedProjects are the caller's own projects in a closed state, by lower-cased
// id: SUSPENDED projects are closed to everything, RESTRICTED ones to writes.
type ClosedProjects struct {
	Suspended  map[string]bool
	Restricted map[string]bool
}

// Any reports whether the caller has a suspended or a restricted project.
func (c ClosedProjects) Any() bool { return len(c.Suspended) > 0 || len(c.Restricted) > 0 }

// SuspendedProjectIndex answers which of the caller's own projects are suspended
// or restricted. The cache is per process and has no cross-pod invalidation, which
// is why it is only a hint.
type SuspendedProjectIndex struct {
	projects ProjectSearcher
	ttl      time.Duration
	now      func() time.Time

	mu    sync.Mutex
	cache map[string]suspendedProjectsEntry
}

type suspendedProjectsEntry struct {
	closed    ClosedProjects
	expiresAt time.Time
}

// NewSuspendedProjectIndex builds the index. projects is the entity client.
func NewSuspendedProjectIndex(projects ProjectSearcher) *SuspendedProjectIndex {
	return &SuspendedProjectIndex{projects: projects, ttl: suspendedProjectsTTL, now: time.Now, cache: map[string]suspendedProjectsEntry{}}
}

// IDs returns the caller's suspended and restricted projects from a cache that
// lives for the TTL in this process only. Treat it as a HINT: it can be up to the
// TTL stale, and every pod has its own copy, so a decision that blocks a request
// must be confirmed with Fresh. The hint is what keeps a caller with no closed
// project (nearly everyone) from costing any extra call.
func (x *SuspendedProjectIndex) IDs(ctx context.Context, userID string) (ClosedProjects, error) {
	now := x.now()
	x.mu.Lock()
	if e, ok := x.cache[userID]; ok && now.Before(e.expiresAt) {
		x.mu.Unlock()
		return e.closed, nil
	}
	x.mu.Unlock()
	return x.Fresh(ctx, userID)
}

// Fresh asks entity-service now, ignoring the cache, and refreshes the cache with
// the answer. The searches are scoped to the caller's own memberships, so staff
// (who see every project) are asked about their own projects only, and they ask
// with suspended projects visible, or the answer would always be "none". A failed
// lookup is returned, never cached.
func (x *SuspendedProjectIndex) Fresh(ctx context.Context, userID string) (ClosedProjects, error) {
	now := x.now()
	scoped := entity.WithScopeToMemberships(entity.WithSuspendedProjectsVisible(ctx))
	list := func(status string) (map[string]bool, error) {
		ids := map[string]bool{}
		for page := 0; page < maxSuspendedProjectsPages; page++ {
			resp, err := x.projects.SearchProjects(scoped, entity.SearchProjectsRequest{
				Pagination:    entity.Pagination{Limit: suspendedProjectsPageSize, Offset: page * suspendedProjectsPageSize},
				ClosureStatus: status,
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
		return ids, nil
	}
	suspended, err := list(closureSuspended)
	if err != nil {
		return ClosedProjects{}, err
	}
	restricted, err := list(closureRestricted)
	if err != nil {
		return ClosedProjects{}, err
	}
	closed := ClosedProjects{Suspended: suspended, Restricted: restricted}

	x.mu.Lock()
	defer x.mu.Unlock()
	for uid, e := range x.cache {
		if now.After(e.expiresAt) {
			delete(x.cache, uid)
		}
	}
	x.cache[userID] = suspendedProjectsEntry{closed: closed, expiresAt: now.Add(x.ttl)}
	return closed, nil
}

// Counts returns how many of the caller's projects are suspended or restricted and
// how many they are a registered contact of in all, read live (nothing is cached).
// It counts both closed states from ONE listing of the caller's projects (each
// project carries its own state, so none is counted twice and a state change
// between two calls cannot skew the result). A caller with more projects than the
// listing holds falls back to the exact totals entity-service reports for one-row
// searches: a decision must not compare a full count with a truncated list.
func (x *SuspendedProjectIndex) Counts(ctx context.Context) (closed, all int, err error) {
	scoped := entity.WithScopeToMemberships(entity.WithSuspendedProjectsVisible(ctx))
	listed, total := 0, 0
	for page := 0; page < maxSuspendedProjectsPages; page++ {
		resp, err := x.projects.SearchProjects(scoped, entity.SearchProjectsRequest{
			Pagination: entity.Pagination{Limit: suspendedProjectsPageSize, Offset: page * suspendedProjectsPageSize},
		})
		if err != nil {
			return 0, 0, err
		}
		total = resp.Total
		for _, p := range resp.Projects {
			listed++
			if isClosedState(p.ClosureState) {
				closed++
			}
		}
		if len(resp.Projects) < suspendedProjectsPageSize {
			break
		}
	}
	if listed >= total {
		return closed, listed, nil
	}
	return x.exactCounts(scoped)
}

// exactCounts reads the three totals separately, for a caller with more projects
// than one listing holds. The count of all projects is read only when one is closed.
func (x *SuspendedProjectIndex) exactCounts(scoped context.Context) (closed, all int, err error) {
	count := func(status string) (int, error) {
		resp, err := x.projects.SearchProjects(scoped, entity.SearchProjectsRequest{Pagination: entity.Pagination{Limit: 1}, ClosureStatus: status})
		if err != nil {
			return 0, err
		}
		return max(resp.Total, len(resp.Projects)), nil
	}
	suspended, err := count(closureSuspended)
	if err != nil {
		return 0, 0, err
	}
	restricted, err := count(closureRestricted)
	if err != nil {
		return 0, 0, err
	}
	closed = suspended + restricted
	if closed == 0 {
		return 0, 0, nil
	}
	all, err = count("")
	return closed, all, err
}

// isClosedState reports whether a project's overall closure state is Suspended or
// Restricted.
func isClosedState(state *string) bool {
	if state == nil {
		return false
	}
	s := strings.TrimSpace(*state)
	return strings.EqualFold(s, closureSuspended) || strings.EqualFold(s, closureRestricted)
}

// SuspendedMemberGuard blocks the routes that have no project in them at all
// (product updates, security vulnerabilities) for a caller whose projects are ALL
// suspended or restricted. Those routes cannot be tied to one project, so the caller decides: a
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

// CallerIsStaff is false when no checker is set or the check fails: an unknown
// caller is treated as a customer, so a failed check can only narrow access.
func CallerIsStaff(ctx context.Context, c StaffChecker) bool {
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
// suspended. The answer is always read live (SuspendedProjectIndex.Counts): these routes are rare
// and have no other check behind them, so a reopened project must unblock at once
// on every pod, and a newly suspended one must block at once. When the lookup
// fails the request is refused (503), never let through: an outage must not open
// what a suspension closed.
func (g *SuspendedMemberGuard) Block(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user := UserInfoFromContext(r.Context())
		if user == nil || CallerIsStaff(r.Context(), g.staff) {
			next.ServeHTTP(w, r)
			return
		}
		closed, all, err := g.index.Counts(r.Context())
		if err != nil {
			slog.ErrorContext(r.Context(), "could not check whether the caller's projects are suspended", "userID", user.UserID, "err", summarizeRoleErr(err))
			writeSuspendedBlock(w, http.StatusServiceUnavailable, "Unable to verify project status. Please try again shortly.")
			return
		}
		if closed == 0 || all > closed {
			// No suspended or restricted project, or at least one that is neither:
			// let the request through.
			next.ServeHTTP(w, r)
			return
		}
		// The request is not tied to one project, so the log carries the counts.
		slog.WarnContext(r.Context(), "request blocked: project is suspended or restricted (all of the caller's projects are)",
			"userID", user.UserID, "closedProjects", closed, "totalProjects", all, "method", r.Method, "path", r.URL.Path)
		writeSuspendedBlock(w, http.StatusForbidden, "This is not available while all of your projects are suspended or restricted.")
	})
}

func writeSuspendedBlock(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(authErrorBody{Message: message})
}
