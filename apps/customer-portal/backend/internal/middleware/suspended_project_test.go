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
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/entity"
)

type fakeSearcher struct {
	mu    sync.Mutex
	calls int
	last  entity.SearchProjectsRequest
	resp  entity.SearchProjectsResponse // the suspended projects (ClosureStatus "Suspended")
	// restrictedResp are the restricted projects (ClosureStatus "Restricted").
	restrictedResp entity.SearchProjectsResponse
	// allProjects, when set, is what an unfiltered search lists (each project with
	// its own closure state), as the real search does.
	allProjects []entity.ProjectView
	// allTotal is the number of projects the caller belongs to (a search with no
	// closure filter).
	allTotal int
	err      error
	// failTotal makes only the count of all the caller's projects fail.
	failTotal bool
}

func (f *fakeSearcher) SearchProjects(_ context.Context, req entity.SearchProjectsRequest) (entity.SearchProjectsResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.last = req
	if req.ClosureStatus == "Restricted" {
		return f.restrictedResp, f.err
	}
	if req.ClosureStatus == "" && f.allProjects != nil {
		return entity.SearchProjectsResponse{Total: len(f.allProjects), Projects: f.allProjects}, f.err
	}
	if req.ClosureStatus == "" {
		if f.failTotal {
			return entity.SearchProjectsResponse{}, errors.New("count failed")
		}
		return entity.SearchProjectsResponse{Total: f.allTotal}, f.err
	}
	return f.resp, f.err
}

func (f *fakeSearcher) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func guardRequest(g *SuspendedMemberGuard, userID string) (*httptest.ResponseRecorder, *bool) {
	reached := false
	h := g.Block(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reached = true
		w.WriteHeader(http.StatusOK)
	}))
	req := httptest.NewRequest(http.MethodGet, "/updates/product-update-levels", nil)
	if userID != "" {
		req = req.WithContext(WithUserInfo(req.Context(), &UserInfo{UserID: userID}))
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec, &reached
}

// The caller's only project is suspended: there is nothing they may use these
// routes for.
func TestSuspendedMemberGuard_BlocksACallerWhoseEveryProjectIsSuspended(t *testing.T) {
	for _, total := range []int{1} {
		s := &fakeSearcher{allTotal: total, resp: entity.SearchProjectsResponse{Total: 1, Projects: []entity.ProjectView{{ID: "p1"}}}}
		rec, reached := guardRequest(NewSuspendedMemberGuard(NewSuspendedProjectIndex(s), nil), "u1")
		if rec.Code != http.StatusForbidden || *reached {
			t.Fatalf("status = %d, reached = %v; want 403 and the handler not run", rec.Code, *reached)
		}
		if !strings.Contains(rec.Body.String(), "suspended") {
			t.Fatalf("body = %s", rec.Body.String())
		}
	}
}

// One suspended project among open ones: the request cannot say which project it
// is for, and the caller has an open project to use these for, so it goes through.
// The decision uses the exact totals, not the capped list of suspended ids: a
// caller with more projects than the list holds must still be judged correctly.
func TestSuspendedMemberGuard_UsesExactCountsAbovePaginationLimit(t *testing.T) {
	over := suspendedProjectsPageSize*maxSuspendedProjectsPages + 1 // one more than the list can hold
	for name, tc := range map[string]struct {
		all     int
		blocked bool
	}{
		"every project suspended":      {over, true},
		"one project is not suspended": {over + 1, false},
	} {
		s := &fakeSearcher{allTotal: tc.all, resp: entity.SearchProjectsResponse{Total: over, Projects: []entity.ProjectView{{ID: "p1"}}}}
		rec, reached := guardRequest(NewSuspendedMemberGuard(NewSuspendedProjectIndex(s), nil), "u1")
		if (rec.Code == http.StatusForbidden) != tc.blocked || *reached == tc.blocked {
			t.Errorf("%s: status = %d reached = %v, want blocked = %v", name, rec.Code, *reached, tc.blocked)
		}
	}
}

func TestSuspendedMemberGuard_LetsThroughACallerWithAnOpenProject(t *testing.T) {
	s := &fakeSearcher{allTotal: 2, resp: entity.SearchProjectsResponse{Total: 1, Projects: []entity.ProjectView{{ID: "p1"}}}}
	rec, reached := guardRequest(NewSuspendedMemberGuard(NewSuspendedProjectIndex(s), nil), "u1")
	if rec.Code != http.StatusOK || !*reached {
		t.Fatalf("status = %d, reached = %v; want it let through", rec.Code, *reached)
	}
}

// An outage on either lookup must not open what a suspension closed.
func TestSuspendedMemberGuard_FailsClosedWhenTheCountFails(t *testing.T) {
	s := &fakeSearcher{failTotal: true, resp: entity.SearchProjectsResponse{Total: 1, Projects: []entity.ProjectView{{ID: "p1"}}}}
	rec, reached := guardRequest(NewSuspendedMemberGuard(NewSuspendedProjectIndex(s), nil), "u1")
	if rec.Code != http.StatusServiceUnavailable || *reached {
		t.Fatalf("status = %d, reached = %v; want 503 and the handler not run", rec.Code, *reached)
	}
}

func TestSuspendedMemberGuard_LetsAnOrdinaryCallerThrough(t *testing.T) {
	s := &fakeSearcher{}
	rec, reached := guardRequest(NewSuspendedMemberGuard(NewSuspendedProjectIndex(s), nil), "u1")
	if rec.Code != http.StatusOK || !*reached {
		t.Fatalf("status = %d, reached = %v; want it let through", rec.Code, *reached)
	}
}

// An outage must not open what a suspension closed.
func TestSuspendedMemberGuard_FailsClosedAndDoesNotCacheTheFailure(t *testing.T) {
	s := &fakeSearcher{err: errors.New("upstream down")}
	g := NewSuspendedMemberGuard(NewSuspendedProjectIndex(s), nil)
	rec, reached := guardRequest(g, "u1")
	if rec.Code != http.StatusServiceUnavailable || *reached {
		t.Fatalf("status = %d, reached = %v; want 503 and the handler not run", rec.Code, *reached)
	}
	s.err = nil
	rec, reached = guardRequest(g, "u1")
	if rec.Code != http.StatusOK || !*reached {
		t.Fatalf("after recovery: status = %d, reached = %v; the failure must not have been cached", rec.Code, *reached)
	}
	// The failed request stopped at its first search; the recovered one listed the
	// caller's projects (none) and found nothing closed.
	if s.callCount() != 2 {
		t.Fatalf("searches = %d, want 2", s.callCount())
	}
}

// The member guard has no other check behind it, so it never trusts a cached
// answer: a reopened project unblocks at once (on every pod, whatever its cache
// holds) and a newly suspended one blocks at once.
func TestSuspendedMemberGuard_AlwaysReadsLive(t *testing.T) {
	s := &fakeSearcher{allTotal: 1, resp: entity.SearchProjectsResponse{Total: 1, Projects: []entity.ProjectView{{ID: "p1"}}}}
	g := NewSuspendedMemberGuard(NewSuspendedProjectIndex(s), nil)

	if rec, reached := guardRequest(g, "u1"); rec.Code != http.StatusForbidden || *reached {
		t.Fatalf("suspended: status = %d reached = %v", rec.Code, *reached)
	}

	s.mu.Lock()
	s.resp = entity.SearchProjectsResponse{}
	s.mu.Unlock()
	if rec, reached := guardRequest(g, "u1"); rec.Code != http.StatusOK || !*reached {
		t.Fatalf("reopened: status = %d reached = %v; the next request must be let through, with no TTL to wait out", rec.Code, *reached)
	}

	s.mu.Lock()
	s.resp = entity.SearchProjectsResponse{Total: 1, Projects: []entity.ProjectView{{ID: "p2"}}}
	s.mu.Unlock()
	if rec, reached := guardRequest(g, "u1"); rec.Code != http.StatusForbidden || *reached {
		t.Fatalf("suspended again: status = %d reached = %v; it must block at once", rec.Code, *reached)
	}
	// Four reads while blocked (the listing, then the three exact counts it falls
	// back to because this fake's listing is empty), three while open (nothing
	// closed), four again while blocked: every request is read live.
	if s.callCount() != 11 {
		t.Fatalf("searches = %d, want live reads on every request", s.callCount())
	}
}

// The cached list is a hint for the status guard: one entry per user, reused until
// the TTL ends, and only Fresh bypasses it.
func TestSuspendedProjectIndex_CacheIsAHintPerUser(t *testing.T) {
	s := &fakeSearcher{resp: entity.SearchProjectsResponse{Total: 1, Projects: []entity.ProjectView{{ID: "P1"}}}}
	idx := NewSuspendedProjectIndex(s)
	now := time.Now()
	idx.now = func() time.Time { return now }
	ctx := context.Background()

	ids, _ := idx.IDs(ctx, "u1")
	idx.IDs(ctx, "u1")
	if s.callCount() != 2 || !ids.Suspended["p1"] {
		t.Fatalf("searches = %d ids = %v; want one lookup (a suspended and a restricted search), ids lower-cased", s.callCount(), ids)
	}
	idx.IDs(ctx, "u2")
	if s.callCount() != 4 {
		t.Fatalf("searches = %d, want one lookup per user", s.callCount())
	}
	idx.Fresh(ctx, "u1")
	if s.callCount() != 6 {
		t.Fatalf("Fresh must always search, searches = %d", s.callCount())
	}
	now = now.Add(suspendedProjectsTTL + time.Second)
	idx.IDs(ctx, "u1")
	if s.callCount() != 8 {
		t.Fatalf("searches = %d, want a new lookup once the TTL has passed", s.callCount())
	}
}

func TestSuspendedMemberGuard_NoUserPassesThroughToTheHandler(t *testing.T) {
	s := &fakeSearcher{resp: entity.SearchProjectsResponse{Total: 1}}
	rec, reached := guardRequest(NewSuspendedMemberGuard(NewSuspendedProjectIndex(s), nil), "")
	if !*reached || rec.Code != http.StatusOK || s.callCount() != 0 {
		t.Fatalf("a request with no user is the handler's to refuse (401): status = %d reached = %v searches = %d", rec.Code, *reached, s.callCount())
	}
}

// What the guard asks entity-service is part of its contract: scoped to the
// caller's own memberships (so staff are asked about their own projects only) and
// with suspended projects visible (or the answer would always be "none").
func TestSuspendedMemberGuard_AsksEntityServiceTheRightQuestion(t *testing.T) {
	var gotScope, gotExclude, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/token") {
			_, _ = w.Write([]byte(`{"access_token":"t","token_type":"Bearer","expires_in":3600}`))
			return
		}
		gotPath = r.URL.Path
		gotScope = r.Header.Get("x-scope-to-memberships")
		gotExclude = r.Header.Get("x-exclude-suspended-projects")
		_, _ = w.Write([]byte(`{"projects":[],"total":0}`))
	}))
	t.Cleanup(srv.Close)
	c := entity.NewClient(entity.Config{BaseURL: srv.URL, TokenURL: srv.URL + "/token", ClientID: "c", ClientSecret: "s"})

	rec, reached := guardRequest(NewSuspendedMemberGuard(NewSuspendedProjectIndex(c), nil), "u1")
	if rec.Code != http.StatusOK || !*reached {
		t.Fatalf("status = %d", rec.Code)
	}
	if gotPath != "/projects/search" || gotScope != "true" || gotExclude != "" {
		t.Fatalf("entity-service saw path=%q scope-to-memberships=%q exclude-suspended=%q", gotPath, gotScope, gotExclude)
	}
}

// Every request asks entity-service to leave suspended projects out, except one
// the route marked AllowSuspendedProjects.
func TestAllowSuspendedProjects_ControlsTheEntityHeader(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/token") {
			_, _ = w.Write([]byte(`{"access_token":"t","token_type":"Bearer","expires_in":3600}`))
			return
		}
		got = append(got, r.Header.Get("x-exclude-suspended-projects"))
		_, _ = w.Write([]byte(`{"projects":[],"total":0}`))
	}))
	t.Cleanup(srv.Close)
	c := entity.NewClient(entity.Config{BaseURL: srv.URL, TokenURL: srv.URL + "/token", ClientID: "c", ClientSecret: "s"})

	call := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, _ = c.SearchProjects(r.Context(), entity.SearchProjectsRequest{})
	})
	req := func() *http.Request { return httptest.NewRequest(http.MethodPost, "/projects/search", nil) }

	call.ServeHTTP(httptest.NewRecorder(), req())
	AllowSuspendedProjects(call).ServeHTTP(httptest.NewRecorder(), req())

	if len(got) != 2 || got[0] != "true" || got[1] != "" {
		t.Fatalf("headers sent = %q, want the exclusion on by default and off only behind AllowSuspendedProjects", got)
	}
}

// The no-project routes (updates, security) treat a restricted project like a
// suspended one: they are refused only when every project of the caller is closed.
func TestSuspendedMemberGuard_RestrictedCountsAsClosed(t *testing.T) {
	one := func(id string) entity.SearchProjectsResponse {
		return entity.SearchProjectsResponse{Total: 1, Projects: []entity.ProjectView{{ID: id}}}
	}
	for name, tc := range map[string]struct {
		s       *fakeSearcher
		blocked bool
	}{
		"only a restricted project":                 {&fakeSearcher{allTotal: 1, restrictedResp: one("r1")}, true},
		"one suspended and one restricted, no more": {&fakeSearcher{allTotal: 2, resp: one("s1"), restrictedResp: one("r1")}, true},
		"a restricted project and an open one":      {&fakeSearcher{allTotal: 2, restrictedResp: one("r1")}, false},
		"a suspended, a restricted and an open":     {&fakeSearcher{allTotal: 3, resp: one("s1"), restrictedResp: one("r1")}, false},
	} {
		rec, reached := guardRequest(NewSuspendedMemberGuard(NewSuspendedProjectIndex(tc.s), nil), "u1")
		if (rec.Code == http.StatusForbidden) != tc.blocked || *reached == tc.blocked {
			t.Errorf("%s: status = %d reached = %v, want blocked = %v", name, rec.Code, *reached, tc.blocked)
		}
	}
}

func closedAs(id, state string) entity.ProjectView {
	v := entity.ProjectView{ID: id}
	v.ClosureState = &state
	return v
}

// The counts come from ONE listing of the caller's projects, each with its own
// state, so a project is counted once and a state change between two calls cannot
// skew them.
func TestSuspendedProjectIndex_CountsFromOneListing(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		projects    []entity.ProjectView
		closed, all int
	}{
		"none closed":              {[]entity.ProjectView{{ID: "a"}, {ID: "b"}}, 0, 2},
		"one suspended":            {[]entity.ProjectView{closedAs("a", "Suspended"), {ID: "b"}}, 1, 2},
		"suspended and restricted": {[]entity.ProjectView{closedAs("a", "SUSPENDED"), closedAs("b", " restricted "), {ID: "c"}}, 2, 3},
		"all closed":               {[]entity.ProjectView{closedAs("a", "Suspended"), closedAs("b", "Restricted")}, 2, 2},
		"other states are open":    {[]entity.ProjectView{closedAs("a", "Read Only"), closedAs("b", "Closed")}, 0, 2},
	} {
		s := &fakeSearcher{allProjects: tc.projects}
		closed, all, err := NewSuspendedProjectIndex(s).Counts(ctx)
		if err != nil || closed != tc.closed || all != tc.all || s.callCount() != 1 {
			t.Errorf("%s: closed = %d all = %d err = %v searches = %d; want %d/%d from one search", name, closed, all, err, s.callCount(), tc.closed, tc.all)
		}
	}
}

// A caller with more projects than one listing holds is judged on the exact totals.
func TestSuspendedProjectIndex_CountsFallBackToExactTotalsWhenTheListingIsCut(t *testing.T) {
	over := suspendedProjectsPageSize*maxSuspendedProjectsPages + 1
	s := &fakeSearcher{
		allTotal:       over,
		resp:           entity.SearchProjectsResponse{Total: over},
		restrictedResp: entity.SearchProjectsResponse{},
	}
	closed, all, err := NewSuspendedProjectIndex(s).Counts(context.Background())
	if err != nil || closed != over || all != over {
		t.Fatalf("closed = %d all = %d err = %v; want the exact totals %d/%d", closed, all, err, over, over)
	}
}

// entitySearchLimit is the largest page entity-service accepts on
// POST /projects/search. It is written out here, not taken from the code under
// test, so a page size that drifts above it fails these tests.
const entitySearchLimit = 50

// cappedSearcher pages through the caller's projects as entity-service does and
// refuses a page larger than entitySearchLimit.
type cappedSearcher struct {
	projects []entity.ProjectView
	calls    int
}

func (c *cappedSearcher) SearchProjects(_ context.Context, req entity.SearchProjectsRequest) (entity.SearchProjectsResponse, error) {
	c.calls++
	if req.Pagination.Limit > entitySearchLimit {
		return entity.SearchProjectsResponse{}, &apierror.Error{StatusCode: http.StatusBadRequest}
	}
	var matched []entity.ProjectView
	for _, p := range c.projects {
		if req.ClosureStatus == "" || (p.ClosureState != nil && *p.ClosureState == req.ClosureStatus) {
			matched = append(matched, p)
		}
	}
	start := min(req.Pagination.Offset, len(matched))
	end := min(start+req.Pagination.Limit, len(matched))
	return entity.SearchProjectsResponse{Total: len(matched), Projects: matched[start:end]}, nil
}

// cappedProjects builds suspended, then restricted, then open projects.
func cappedProjects(suspended, restricted, open int) []entity.ProjectView {
	var out []entity.ProjectView
	for i := 0; i < suspended+restricted+open; i++ {
		id := fmt.Sprintf("p%d", i)
		switch {
		case i < suspended:
			out = append(out, closedAs(id, "Suspended"))
		case i < suspended+restricted:
			out = append(out, closedAs(id, "Restricted"))
		default:
			out = append(out, entity.ProjectView{ID: id})
		}
	}
	return out
}

// Every page of both lookups must be within the search limit, including past the
// first page.
func TestSuspendedProjectIndex_StaysWithinTheSearchLimit(t *testing.T) {
	for name, tc := range map[string]struct{ suspended, restricted, open int }{
		"a few projects": {1, 1, 1},
		"several pages":  {120, 70, 30},
	} {
		idx := NewSuspendedProjectIndex(&cappedSearcher{projects: cappedProjects(tc.suspended, tc.restricted, tc.open)})

		got, err := idx.Fresh(context.Background(), "u1")
		if err != nil || len(got.Suspended) != tc.suspended || len(got.Restricted) != tc.restricted {
			t.Errorf("%s: Fresh = %d suspended, %d restricted, err = %v; want %d and %d",
				name, len(got.Suspended), len(got.Restricted), err, tc.suspended, tc.restricted)
		}

		closed, all, err := idx.Counts(context.Background())
		wantClosed, wantAll := tc.suspended+tc.restricted, tc.suspended+tc.restricted+tc.open
		if err != nil || closed != wantClosed || all != wantAll {
			t.Errorf("%s: Counts = %d/%d, err = %v; want %d/%d", name, closed, all, err, wantClosed, wantAll)
		}
	}
}

// The listing covers 500 projects before Counts falls back to the exact totals.
func TestSuspendedProjectIndex_ListingCoversFiveHundredProjects(t *testing.T) {
	s := &cappedSearcher{projects: cappedProjects(499, 0, 1)}
	idx := NewSuspendedProjectIndex(s)

	got, err := idx.Fresh(context.Background(), "u1")
	if err != nil || len(got.Suspended) != 499 {
		t.Fatalf("Fresh = %d suspended, err = %v; want 499", len(got.Suspended), err)
	}

	s.calls = 0
	closed, all, err := idx.Counts(context.Background())
	if err != nil || closed != 499 || all != 500 {
		t.Fatalf("Counts = %d/%d, err = %v; want 499/500", closed, all, err)
	}
	if s.calls != 10 {
		t.Fatalf("searches = %d; want the listing alone, with no fallback to exact totals", s.calls)
	}
}

// A guarded route answers on the caller's projects, not 503.
func TestSuspendedMemberGuard_AnswersWhenTheSearchLimitIsEnforced(t *testing.T) {
	for name, tc := range map[string]struct {
		open int
		want int
	}{
		"an open project": {1, http.StatusOK},
		"all closed":      {0, http.StatusForbidden},
	} {
		s := &cappedSearcher{projects: cappedProjects(60, 0, tc.open)}
		rec, _ := guardRequest(NewSuspendedMemberGuard(NewSuspendedProjectIndex(s), nil), "u1")
		if rec.Code != tc.want {
			t.Errorf("%s: status = %d, want %d", name, rec.Code, tc.want)
		}
	}
}
