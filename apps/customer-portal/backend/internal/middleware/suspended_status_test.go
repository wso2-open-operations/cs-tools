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
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/entity"
)

const (
	suspendedID = "11111111-1111-1111-1111-111111111111"
	activeID    = "22222222-2222-2222-2222-222222222222"
	resourceID  = "33333333-3333-3333-3333-333333333333"
)

type fakeOwners struct {
	project string // the project every resource belongs to
	err     error
	calls   int
}

func (f *fakeOwners) GetCase(context.Context, string) (entity.CaseView, error) {
	f.calls++
	return entity.CaseView{ProjectDetails: entity.EntityRef{ID: f.project}}, f.err
}
func (f *fakeOwners) GetConversation(context.Context, string) (entity.ConversationDetails, error) {
	f.calls++
	return entity.ConversationDetails{Project: &entity.EntityRef{ID: f.project}}, f.err
}
func (f *fakeOwners) GetChangeRequest(context.Context, string) (entity.ChangeRequest, error) {
	f.calls++
	var cr entity.ChangeRequest
	cr.Project = entity.EntityRef{ID: f.project}
	return cr, f.err
}
func (f *fakeOwners) SearchDeployments(_ context.Context, req entity.SearchDeploymentsRequest) (entity.SearchDeploymentsResponse, error) {
	f.calls++
	if f.err != nil {
		return entity.SearchDeploymentsResponse{}, f.err
	}
	return entity.SearchDeploymentsResponse{Deployments: []entity.DeploymentView{{ID: req.IDs[0], Project: entity.EntityRef{ID: f.project}}}}, nil
}

// serveStatus runs one request through the status guard in front of a handler
// that answers with downstream (status and body), and returns the response and
// whether the handler ran.
func serveStatus(t *testing.T, g *SuspendedStatusGuard, method, path string, downstream int) (*httptest.ResponseRecorder, bool) {
	t.Helper()
	ran := false
	h := g.Wrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		ran = true
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(downstream)
		_, _ = w.Write([]byte(`{"message":"downstream"}`))
	}))
	req := httptest.NewRequest(method, path, nil)
	req = req.WithContext(WithUserInfo(req.Context(), &UserInfo{UserID: "u1"}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec, ran
}

func statusGuard(suspended []string, owners *fakeOwners) *SuspendedStatusGuard {
	var projects []entity.ProjectView
	for _, id := range suspended {
		projects = append(projects, entity.ProjectView{ID: id})
	}
	s := &fakeSearcher{resp: entity.SearchProjectsResponse{Total: len(projects), Projects: projects}}
	return NewSuspendedStatusGuard(NewSuspendedProjectIndex(s), owners)
}

func TestSuspendedStatusGuard_ProjectPathsAre403BeforeAnythingRuns(t *testing.T) {
	g := statusGuard([]string{suspendedID}, &fakeOwners{})
	for _, tc := range []struct{ method, path string }{
		{"POST", "/projects/" + suspendedID + "/cases/search"},
		{"GET", "/projects/" + suspendedID + "/contacts"},
		{"POST", "/projects/" + suspendedID + "/deployments"},
		{"PATCH", "/projects/" + suspendedID},
		{"GET", "/projects/" + suspendedID + "/stats"},
	} {
		rec, ran := serveStatus(t, g, tc.method, tc.path, http.StatusOK)
		if rec.Code != http.StatusForbidden || ran || !strings.Contains(rec.Body.String(), "suspended") {
			t.Errorf("%s %s: status = %d ran = %v body = %s; want 403 and the handler not run", tc.method, tc.path, rec.Code, ran, rec.Body.String())
		}
	}
}

func TestSuspendedStatusGuard_TheSuspendedPageReadsStayOpen(t *testing.T) {
	g := statusGuard([]string{suspendedID}, &fakeOwners{})
	for _, path := range []string{"/projects/" + suspendedID, "/projects/" + suspendedID + "/filters", "/projects/" + suspendedID + "/features"} {
		rec, ran := serveStatus(t, g, "GET", path, http.StatusOK)
		if rec.Code != http.StatusOK || !ran {
			t.Errorf("GET %s: status = %d ran = %v; the suspended-project page needs it", path, rec.Code, ran)
		}
	}
}

func TestSuspendedStatusGuard_AnActiveProjectIsUntouched(t *testing.T) {
	g := statusGuard([]string{suspendedID}, &fakeOwners{})
	rec, ran := serveStatus(t, g, "POST", "/projects/"+activeID+"/cases/search", http.StatusOK)
	if rec.Code != http.StatusOK || !ran {
		t.Fatalf("status = %d ran = %v", rec.Code, ran)
	}
}

func TestSuspendedStatusGuard_A404ForASuspendedProjectsResourceBecomes403(t *testing.T) {
	for _, path := range []string{
		"/cases/" + resourceID, "/cases/" + resourceID + "/comments", "/conversations/" + resourceID,
		"/change-requests/" + resourceID, "/deployments/" + resourceID + "/instances/search",
	} {
		g := statusGuard([]string{suspendedID}, &fakeOwners{project: suspendedID})
		rec, _ := serveStatus(t, g, "GET", path, http.StatusNotFound)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "suspended") || strings.Contains(rec.Body.String(), "downstream") {
			t.Errorf("%s: status = %d body = %s; want the 404 replaced by the suspended 403", path, rec.Code, rec.Body.String())
		}
	}
}

// The guard only changes the status of what was refused: a real 404 (another
// project's resource, or one that does not exist) stays a 404, and so does any
// other status.
func TestSuspendedStatusGuard_OtherAnswersAreLeftAlone(t *testing.T) {
	path := "/cases/" + resourceID

	g := statusGuard([]string{suspendedID}, &fakeOwners{project: activeID})
	if rec, _ := serveStatus(t, g, "GET", path, http.StatusNotFound); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "downstream") {
		t.Errorf("a case in an active project: status = %d body = %s; want the original 404", rec.Code, rec.Body.String())
	}

	g = statusGuard([]string{suspendedID}, &fakeOwners{err: errors.New("not found")})
	if rec, _ := serveStatus(t, g, "GET", path, http.StatusNotFound); rec.Code != http.StatusNotFound {
		t.Errorf("an unresolvable case: status = %d; want the original 404", rec.Code)
	}

	g = statusGuard([]string{suspendedID}, &fakeOwners{project: suspendedID})
	if rec, _ := serveStatus(t, g, "GET", path, http.StatusOK); rec.Code != http.StatusOK {
		t.Errorf("a 200 must pass untouched, got %d", rec.Code)
	}
	if rec, _ := serveStatus(t, g, "GET", path, http.StatusInternalServerError); rec.Code != http.StatusInternalServerError {
		t.Errorf("a 500 must pass untouched, got %d", rec.Code)
	}
}

// A caller with no suspended project, or a failed lookup, costs nothing and
// changes nothing.
func TestSuspendedStatusGuard_NoSuspendedProjectOrFailedLookupDoesNothing(t *testing.T) {
	owners := &fakeOwners{project: suspendedID}
	g := statusGuard(nil, owners)
	if rec, ran := serveStatus(t, g, "GET", "/cases/"+resourceID, http.StatusNotFound); rec.Code != http.StatusNotFound || !ran || owners.calls != 0 {
		t.Errorf("no suspended project: status = %d ran = %v lookups = %d; want the original 404 and no lookup", rec.Code, ran, owners.calls)
	}

	failing := &fakeSearcher{err: errors.New("down")}
	g = NewSuspendedStatusGuard(NewSuspendedProjectIndex(failing), owners)
	if rec, ran := serveStatus(t, g, "POST", "/projects/"+suspendedID+"/cases/search", http.StatusOK); rec.Code != http.StatusOK || !ran {
		t.Errorf("a failed lookup must leave the request to entity-service: status = %d ran = %v", rec.Code, ran)
	}
}

// Every 403 says why in the log, and a request that is not blocked logs nothing.
// Not parallel: it swaps the process-wide default logger.
func TestSuspendedGuards_LogTheReason(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	g := statusGuard([]string{suspendedID}, &fakeOwners{project: suspendedID})
	serveStatus(t, g, "POST", "/projects/"+suspendedID+"/cases/search", http.StatusOK)
	serveStatus(t, g, "GET", "/cases/"+resourceID, http.StatusNotFound)
	if got := strings.Count(buf.String(), "project is suspended"); got != 2 {
		t.Fatalf("reason logged %d times, want once per blocked request:\n%s", got, buf.String())
	}
	if !strings.Contains(buf.String(), "projectID="+suspendedID) || !strings.Contains(buf.String(), "level=WARN") {
		t.Fatalf("the log line should name the project at WARN:\n%s", buf.String())
	}

	buf.Reset()
	other := statusGuard([]string{suspendedID}, &fakeOwners{project: activeID})
	serveStatus(t, other, "GET", "/cases/"+resourceID, http.StatusNotFound)
	serveStatus(t, other, "POST", "/projects/"+activeID+"/cases/search", http.StatusOK)
	if buf.Len() != 0 {
		t.Fatalf("a request that was not blocked must not log a block:\n%s", buf.String())
	}

	buf.Reset()
	s := &fakeSearcher{resp: entity.SearchProjectsResponse{Total: 1, Projects: []entity.ProjectView{{ID: suspendedID}}}}
	guardRequest(NewSuspendedMemberGuard(NewSuspendedProjectIndex(s)), "u1")
	if !strings.Contains(buf.String(), "project is suspended") {
		t.Fatalf("the member guard's 403 should log the reason too:\n%s", buf.String())
	}
}

// The scenario with several pods: this pod's cache still lists a project that was
// reopened. A stale hint must never block it; the live lookup decides.
func TestSuspendedStatusGuard_AStaleCacheNeverBlocksAReopenedProject(t *testing.T) {
	searcher := &fakeSearcher{resp: entity.SearchProjectsResponse{Total: 1, Projects: []entity.ProjectView{{ID: suspendedID}}}}
	owners := &fakeOwners{project: suspendedID}
	g := NewSuspendedStatusGuard(NewSuspendedProjectIndex(searcher), owners)

	// A first request fills this pod's cache while the project is suspended.
	if rec, _ := serveStatus(t, g, "POST", "/projects/"+suspendedID+"/cases/search", http.StatusOK); rec.Code != http.StatusForbidden {
		t.Fatalf("suspended: status = %d, want 403", rec.Code)
	}

	// The project is reopened (possibly through another pod); this pod's cache is stale.
	searcher.mu.Lock()
	searcher.resp = entity.SearchProjectsResponse{}
	searcher.mu.Unlock()

	rec, ran := serveStatus(t, g, "POST", "/projects/"+suspendedID+"/cases/search", http.StatusOK)
	if rec.Code != http.StatusOK || !ran {
		t.Fatalf("reopened: status = %d ran = %v; a stale cache entry must not block it", rec.Code, ran)
	}

	// A genuine 404 on the reopened project's resource stays a 404 too.
	searcher.mu.Lock()
	searcher.resp = entity.SearchProjectsResponse{Total: 1, Projects: []entity.ProjectView{{ID: suspendedID}}}
	searcher.mu.Unlock()
	serveStatus(t, g, "GET", "/cases/"+resourceID, http.StatusNotFound) // refreshes the cache: suspended
	searcher.mu.Lock()
	searcher.resp = entity.SearchProjectsResponse{}
	searcher.mu.Unlock()
	if rec, _ := serveStatus(t, g, "GET", "/cases/"+resourceID, http.StatusNotFound); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "downstream") {
		t.Fatalf("reopened resource: status = %d body = %s; want the original 404", rec.Code, rec.Body.String())
	}
}
