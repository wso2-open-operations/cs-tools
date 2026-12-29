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
	"log/slog"
	"net/http"
	"regexp"
	"strings"

	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/entity"
)

// ProjectOwnerLookup resolves a resource id to the project that owns it, for the
// resources a caller addresses by their own id.
type ProjectOwnerLookup interface {
	GetCase(ctx context.Context, id string) (entity.CaseView, error)
	GetConversation(ctx context.Context, id string) (entity.ConversationDetails, error)
	GetChangeRequest(ctx context.Context, id string) (entity.ChangeRequest, error)
	SearchDeployments(ctx context.Context, req entity.SearchDeploymentsRequest) (entity.SearchDeploymentsResponse, error)
}

const suspendedProjectMessage = "This project is suspended."

var uuidSegmentRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// SuspendedStatusGuard makes the answer for a suspended project 403 "This project
// is suspended." instead of entity-service's 404. entity-service already refuses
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
// costs no extra call. A failed lookup leaves the answer as it was (404).
type SuspendedStatusGuard struct {
	index  *SuspendedProjectIndex
	owners ProjectOwnerLookup
}

// NewSuspendedStatusGuard builds the guard on a shared index.
func NewSuspendedStatusGuard(index *SuspendedProjectIndex, owners ProjectOwnerLookup) *SuspendedStatusGuard {
	return &SuspendedStatusGuard{index: index, owners: owners}
}

// Wrap puts the guard in front of next.
func (g *SuspendedStatusGuard) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user := UserInfoFromContext(r.Context())
		if user == nil {
			next.ServeHTTP(w, r)
			return
		}
		ids, err := g.index.IDs(r.Context(), user.UserID)
		if err != nil || len(ids) == 0 {
			next.ServeHTTP(w, r)
			return
		}

		segs := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		if len(segs) >= 2 && segs[0] == "projects" && uuidSegmentRe.MatchString(segs[1]) {
			if ids[segs[1]] && !suspendedPageRead(r.Method, segs) {
				logSuspendedBlock(r, user.UserID, segs[1])
				writeSuspendedBlock(w, http.StatusForbidden, suspendedProjectMessage)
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
		sw.finish(func() bool {
			project, ok := g.ownerOf(entity.WithSuspendedProjectsVisible(r.Context()), segs)
			if !ok || !ids[strings.ToLower(project)] {
				return false
			}
			logSuspendedBlock(r, user.UserID, project)
			return true
		})
	})
}

// logSuspendedBlock records why a request was answered 403, so a support engineer
// reading the log sees the reason and not a bare status. Ids only, no personal data.
func logSuspendedBlock(r *http.Request, userID, projectID string) {
	slog.WarnContext(r.Context(), "request blocked: project is suspended",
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

// finish writes what was held: a 403 when replace says the resource belongs to a
// suspended project, the original 404 otherwise.
func (h *holdNotFoundWriter) finish(replace func() bool) {
	if !h.held {
		return
	}
	if replace() {
		h.ResponseWriter.Header().Del("Content-Length")
		writeSuspendedBlock(h.ResponseWriter, http.StatusForbidden, suspendedProjectMessage)
		return
	}
	h.ResponseWriter.WriteHeader(http.StatusNotFound)
	_, _ = h.ResponseWriter.Write(h.body.Bytes())
}
