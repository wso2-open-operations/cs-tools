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
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"strings"

	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/entity"
)

// ProjectOwnerLookup resolves a resource id to the project that owns it, for the
// resources a caller addresses by their own id.
type ProjectOwnerLookup interface {
	GetProject(ctx context.Context, id string) (entity.ProjectDetailsView, error)
	GetCase(ctx context.Context, id string) (entity.CaseView, error)
	GetConversation(ctx context.Context, id string) (entity.ConversationDetails, error)
	GetChangeRequest(ctx context.Context, id string) (entity.ChangeRequest, error)
	SearchDeployments(ctx context.Context, req entity.SearchDeploymentsRequest) (entity.SearchDeploymentsResponse, error)
}

const (
	suspendedProjectMessage  = "This project is suspended."
	restrictedProjectMessage = "This project is restricted."
)

// uuidSegmentRe matches a dashed UUID in either case: the handlers accept both, and
// NormalizeSysIDs leaves an already dashed UUID as it was sent. Callers lower-case
// the path before matching so one lookup key serves both.
var uuidSegmentRe = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// SuspendedStatusGuard makes the answer for a suspended project 403 "This project
// is suspended." instead of entity-service's 404, and the answer for a WRITE to a
// restricted project 403 "This project is restricted." (a restricted project can
// be read, so a read passes untouched). entity-service already refuses
// the request (a project out of the caller's scope looks the same as one that does
// not exist), which is right for another tenant's data but wrong here: the caller
// is a contact of the project and knows it exists. It never lets anything through
// that entity-service refused; it only changes the status of what was refused.
//
//   - A path under /projects/{id} for one of the caller's suspended projects is
//     answered 403 before anything runs, except the reads the suspended-project
//     page makes (the project, its filters and features).
//   - A 404 from a route addressed by a case, conversation, change request or
//     deployment id becomes 403 when that resource belongs to one of the caller's
//     suspended projects (looked up with suspended projects visible).
//
// It does nothing for a caller with no suspended project, so the usual request
// costs no extra call. The per-process cache only says "this caller may have a
// suspended project"; a 403 is sent only after a live lookup confirms the project
// is suspended right now, so with several pods a reopened project is never
// blocked by a stale entry. A failed lookup leaves the answer as it was (404, or
// whatever entity-service decided).
type SuspendedStatusGuard struct {
	index  *SuspendedProjectIndex
	owners ProjectOwnerLookup
	staff  StaffChecker
}

// NewSuspendedStatusGuard builds the guard on a shared index. staff may be nil.
func NewSuspendedStatusGuard(index *SuspendedProjectIndex, owners ProjectOwnerLookup, staff StaffChecker) *SuspendedStatusGuard {
	return &SuspendedStatusGuard{index: index, owners: owners, staff: staff}
}

// Wrap puts the guard in front of next.
func (g *SuspendedStatusGuard) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user := UserInfoFromContext(r.Context())
		if user == nil || CallerIsStaff(r.Context(), g.staff) {
			next.ServeHTTP(w, r)
			return
		}
		segs := strings.Split(strings.ToLower(strings.Trim(r.URL.Path, "/")), "/")
		underProject := len(segs) >= 2 && segs[0] == "projects" && uuidSegmentRe.MatchString(segs[1])

		// A write under a project is checked live, never from the hint below: some
		// writes go to a service entity-service does not guard (the license and
		// registry token calls), so a project that was restricted a moment ago must
		// not slip through while this pod's hint is still empty. The cost is one
		// project read per write, and only writes pay it.
		if underProject && isWriteRequest(r) {
			msg, err := g.closedForWrites(r.Context(), segs[1])
			if err != nil {
				// Fail closed: the handler's own project read does not enforce the
				// restriction (it is a GET), so a write whose state could not be
				// confirmed must not reach a service entity-service does not guard.
				slog.ErrorContext(r.Context(), "could not confirm the project is open for writes; request refused",
					"userID", user.UserID, "projectID", segs[1], "method", r.Method, "path", r.URL.Path, "err", summarizeRoleErr(err))
				writeSuspendedBlock(w, http.StatusServiceUnavailable, "Unable to verify project status. Please try again shortly.")
				return
			}
			if msg != "" {
				logSuspendedBlock(r, user.UserID, segs[1], msg)
				writeSuspendedBlock(w, http.StatusForbidden, msg)
				return
			}
			next.ServeHTTP(w, r)
			return
		}

		// The cached lists are only a hint that this caller may have a closed
		// project. Every decision below that blocks is confirmed with a live lookup,
		// so a stale entry (this pod's cache, up to the TTL old, and the other pods
		// have their own) can never block a project that was reopened.
		hint, err := g.index.IDs(r.Context(), user.UserID)
		if err != nil || !hint.Any() {
			next.ServeHTTP(w, r)
			return
		}
		write := isWriteRequest(r)
		// closedNow is the message for a project that is closed to this request right
		// now, or "" when it is not.
		closedNow := func(project string) string {
			project = strings.ToLower(project)
			suspendedHint, restrictedHint := hint.Suspended[project], hint.Restricted[project]
			if !suspendedHint && !(restrictedHint && write) {
				return ""
			}
			live, err := g.index.Fresh(r.Context(), user.UserID)
			switch {
			case err != nil:
				return ""
			case live.Suspended[project] && suspendedHint:
				return suspendedProjectMessage
			case live.Restricted[project] && restrictedHint && write:
				return restrictedProjectMessage
			}
			return ""
		}

		if underProject {
			if msg := closedNow(segs[1]); msg != "" && !(msg == suspendedProjectMessage && suspendedPageRead(r.Method, segs)) {
				logSuspendedBlock(r, user.UserID, segs[1], msg)
				writeSuspendedBlock(w, http.StatusForbidden, msg)
				return
			}
			next.ServeHTTP(w, r)
			return
		}
		if !addressedByResourceID(segs) {
			next.ServeHTTP(w, r)
			return
		}

		sw := &holdNotFoundWriter{ResponseWriter: w}
		next.ServeHTTP(sw, r)
		sw.finish(func() (string, bool) {
			project, ok := g.ownerOf(entity.WithSuspendedProjectsVisible(r.Context()), segs)
			if !ok {
				return "", false
			}
			msg := closedNow(project)
			if msg == "" {
				return "", false
			}
			logSuspendedBlock(r, user.UserID, project, msg)
			return msg, true
		})
	})
}

// closedForWrites is the message for a project that is closed to a write right now
// (suspended or restricted), read live from entity-service with suspended projects
// visible, or "" when it is open. A read that fails is returned as an error, except
// when entity-service says the caller cannot see the project (400, 401, 403, 404):
// then the project is not theirs to write to, entity-service and the handler refuse
// the write themselves, and that refusal must reach the caller as it always did.
func (g *SuspendedStatusGuard) closedForWrites(ctx context.Context, projectID string) (string, error) {
	project, err := g.owners.GetProject(entity.WithSuspendedProjectsVisible(ctx), projectID)
	if err != nil {
		var apiErr *apierror.Error
		if errors.As(err, &apiErr) {
			switch apiErr.StatusCode {
			case http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
				return "", nil
			}
		}
		return "", err
	}
	if project.ClosureState == nil {
		return "", nil
	}
	switch strings.ToLower(strings.TrimSpace(*project.ClosureState)) {
	case "suspended":
		return suspendedProjectMessage, nil
	case "restricted":
		return restrictedProjectMessage, nil
	}
	return "", nil
}

// isWriteRequest reports whether r can change something, mirroring entity-service's
// isReadRequest: a GET, HEAD or OPTIONS is a read, and so is a POST to a
// search-style route (the filter is in the body). Anything else is a write, so a
// new write route is covered by default.
func isWriteRequest(r *http.Request) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	case http.MethodPost:
		if r.URL.Path == "/attachments/locate" {
			return false
		}
		for _, suffix := range []string{"/search", "/search-all", "/aggregate", "/volume-trend"} {
			if strings.HasSuffix(r.URL.Path, suffix) {
				return false
			}
		}
	}
	return true
}

// logSuspendedBlock records why a request was answered 403, so a support engineer
// reading the log sees the reason and not a bare status. Ids only, no personal data.
func logSuspendedBlock(r *http.Request, userID, projectID, message string) {
	reason := "project is suspended"
	if message == restrictedProjectMessage {
		reason = "project is restricted"
	}
	slog.WarnContext(r.Context(), "request blocked: "+reason,
		"userID", userID, "projectID", projectID, "method", r.Method, "path", r.URL.Path)
}

// suspendedPageRead is true for the project reads the suspended-project page makes.
func suspendedPageRead(method string, segs []string) bool {
	if method != http.MethodGet {
		return false
	}
	switch len(segs) {
	case 2:
		return true
	case 3:
		return segs[2] == "filters" || segs[2] == "features"
	}
	return false
}

// addressedByResourceID reports whether the path names a resource by its own id
// that ownerOf can resolve to a project.
func addressedByResourceID(segs []string) bool {
	if len(segs) < 2 || !uuidSegmentRe.MatchString(segs[1]) {
		return false
	}
	switch segs[0] {
	case "cases", "conversations", "change-requests", "deployments":
		return true
	}
	return false
}

// ownerOf returns the id of the project that owns the resource the path names.
func (g *SuspendedStatusGuard) ownerOf(ctx context.Context, segs []string) (string, bool) {
	id := segs[1]
	switch segs[0] {
	case "cases":
		c, err := g.owners.GetCase(ctx, id)
		return c.ProjectDetails.ID, err == nil && c.ProjectDetails.ID != ""
	case "conversations":
		c, err := g.owners.GetConversation(ctx, id)
		if err != nil || c.Project == nil {
			return "", false
		}
		return c.Project.ID, c.Project.ID != ""
	case "change-requests":
		c, err := g.owners.GetChangeRequest(ctx, id)
		return c.Project.ID, err == nil && c.Project.ID != ""
	case "deployments":
		resp, err := g.owners.SearchDeployments(ctx, entity.SearchDeploymentsRequest{
			IDs: []string{id}, IncludeInactive: true, Pagination: entity.Pagination{Limit: 1},
		})
		if err != nil {
			return "", false
		}
		for _, d := range resp.Deployments {
			if strings.EqualFold(d.ID, id) && d.Project.ID != "" {
				return d.Project.ID, true
			}
		}
	}
	return "", false
}

// holdNotFoundWriter holds back a 404 (status and body) so it can be replaced by
// a 403; every other status is written straight through.
type holdNotFoundWriter struct {
	http.ResponseWriter
	held bool
	body bytes.Buffer
}

func (h *holdNotFoundWriter) WriteHeader(code int) {
	if code == http.StatusNotFound {
		h.held = true
		return
	}
	h.ResponseWriter.WriteHeader(code)
}

func (h *holdNotFoundWriter) Write(b []byte) (int, error) {
	if h.held {
		return h.body.Write(b)
	}
	return h.ResponseWriter.Write(b)
}

// Flush passes a flush through unless a 404 is being held back.
func (h *holdNotFoundWriter) Flush() {
	if f, ok := h.ResponseWriter.(http.Flusher); ok && !h.held {
		f.Flush()
	}
}

// Unwrap lets http.NewResponseController reach the real writer.
func (h *holdNotFoundWriter) Unwrap() http.ResponseWriter { return h.ResponseWriter }

// finish writes what was held: a 403 with the message replace returns when the
// resource belongs to a project closed to this request, the original 404 otherwise.
func (h *holdNotFoundWriter) finish(replace func() (string, bool)) {
	if !h.held {
		return
	}
	if msg, ok := replace(); ok {
		h.ResponseWriter.Header().Del("Content-Length")
		writeSuspendedBlock(h.ResponseWriter, http.StatusForbidden, msg)
		return
	}
	h.ResponseWriter.WriteHeader(http.StatusNotFound)
	_, _ = h.ResponseWriter.Write(h.body.Bytes())
}
