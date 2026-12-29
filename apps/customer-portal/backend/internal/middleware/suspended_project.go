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

// suspendedMemberTTL is how long a caller's "is a member of a suspended project"
// answer is reused. A project that was just suspended (or reopened) takes at most
// this long to start (or stop) blocking these routes.
const suspendedMemberTTL = 30 * time.Second

// SuspendedMemberGuard blocks the routes that have no project in them at all
// (product updates, security vulnerabilities) for a caller who is a registered
// contact of a suspended project. Those routes cannot be tied to one project, so
// the caller is what decides; the per-project routes are blocked by entity-service
// (see AllowSuspendedProjects).
type SuspendedMemberGuard struct {
	projects ProjectSearcher
	ttl      time.Duration
	now      func() time.Time

	mu    sync.Mutex
	cache map[string]suspendedMemberEntry
}

type suspendedMemberEntry struct {
	blocked   bool
	expiresAt time.Time
}

// NewSuspendedMemberGuard builds the guard. projects is the entity client.
func NewSuspendedMemberGuard(projects ProjectSearcher) *SuspendedMemberGuard {
	return &SuspendedMemberGuard{projects: projects, ttl: suspendedMemberTTL, now: time.Now, cache: map[string]suspendedMemberEntry{}}
}

// Block wraps next so it runs only for a caller with no suspended project. When
// the lookup fails the request is refused (503), never let through: an outage
// must not open what a suspension closed. A failed lookup is not cached.
func (g *SuspendedMemberGuard) Block(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user := UserInfoFromContext(r.Context())
		if user == nil {
			next.ServeHTTP(w, r)
			return
		}
		blocked, err := g.isMember(r.Context(), user.UserID)
		if err != nil {
			slog.ErrorContext(r.Context(), "could not check whether the caller is a member of a suspended project", "userID", user.UserID, "err", summarizeRoleErr(err))
			writeSuspendedBlock(w, http.StatusServiceUnavailable, "Unable to verify project status. Please try again shortly.")
			return
		}
		if blocked {
			slog.WarnContext(r.Context(), "request blocked: caller is a member of a suspended project", "userID", user.UserID, "path", r.URL.Path)
			writeSuspendedBlock(w, http.StatusForbidden, "This is not available while one of your projects is suspended.")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// isMember reports whether the caller is a registered contact of a suspended
// project. The search runs scoped to the caller's own memberships, so staff (who
// see every project) are asked about their own projects only.
func (g *SuspendedMemberGuard) isMember(ctx context.Context, userID string) (bool, error) {
	now := g.now()
	g.mu.Lock()
	if e, ok := g.cache[userID]; ok && now.Before(e.expiresAt) {
		g.mu.Unlock()
		return e.blocked, nil
	}
	g.mu.Unlock()

	scoped := entity.WithScopeToMemberships(entity.WithSuspendedProjectsVisible(ctx))
	resp, err := g.projects.SearchProjects(scoped, entity.SearchProjectsRequest{
		Pagination:    entity.Pagination{Limit: 1},
		ClosureStatus: "Suspended",
	})
	if err != nil {
		return false, err
	}
	blocked := resp.Total > 0 || len(resp.Projects) > 0

	g.mu.Lock()
	defer g.mu.Unlock()
	for uid, e := range g.cache {
		if now.After(e.expiresAt) {
			delete(g.cache, uid)
		}
	}
	g.cache[userID] = suspendedMemberEntry{blocked: blocked, expiresAt: now.Add(g.ttl)}
	return blocked, nil
}

func writeSuspendedBlock(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(authErrorBody{Message: message})
}
