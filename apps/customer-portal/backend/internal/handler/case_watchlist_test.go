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
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/apierror"

	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/entity"
)

// fakeWatchListEntityClient records what CreateCase/UpdateCase were actually
// called with, and answers SearchUsers from a fixed email->id fixture -- the
// same shape every other fake in this package uses (embed the interface,
// override only what the test needs).
type fakeWatchListEntityClient struct {
	entityCaseClient
	usersByEmail   map[string]string
	searchUsersErr error
	searchCalls    int
	searched       []string
	secondUser     map[string]string
	deadlines      []time.Time

	gotCreateCaseReq entity.CreateCaseRequest
	gotUpdateCaseReq entity.UpdateCaseRequest
}

func (f *fakeWatchListEntityClient) SearchUsers(ctx context.Context, req entity.SearchUsersRequest) (entity.SearchUsersResponse, error) {
	f.searchCalls++
	f.searched = append(f.searched, req.Filters.Emails...)
	deadline, _ := ctx.Deadline()
	f.deadlines = append(f.deadlines, deadline)
	if f.searchUsersErr != nil {
		return entity.SearchUsersResponse{}, f.searchUsersErr
	}
	// The limits entity-service enforces on a user search.
	if len(req.Filters.Emails) > 50 || req.Pagination.Limit > 50 {
		return entity.SearchUsersResponse{}, &apierror.Error{StatusCode: http.StatusBadRequest, Body: "limit cannot exceed 50"}
	}
	var users []entity.UserSummary
	for _, email := range req.Filters.Emails {
		if id, ok := f.usersByEmail[email]; ok {
			users = append(users, entity.UserSummary{ID: id, Email: email})
		}
		if id, ok := f.secondUser[email]; ok {
			users = append(users, entity.UserSummary{ID: id, Email: email})
		}
	}
	// One page of the matching rows, as entity-service returns them.
	start := min(req.Pagination.Offset, len(users))
	end := min(start+req.Pagination.Limit, len(users))
	return entity.SearchUsersResponse{Users: users[start:end], HasMore: end < len(users)}, nil
}

func (f *fakeWatchListEntityClient) GetProject(ctx context.Context, id string) (entity.ProjectDetailsView, error) {
	return entity.ProjectDetailsView{ID: id}, nil
}

func (f *fakeWatchListEntityClient) CreateCase(ctx context.Context, req entity.CreateCaseRequest) (entity.CreateCaseResponse, error) {
	f.gotCreateCaseReq = req
	return entity.CreateCaseResponse{}, nil
}

func (f *fakeWatchListEntityClient) UpdateCase(ctx context.Context, id string, req entity.UpdateCaseRequest) (entity.UpdateCaseResponse, error) {
	f.gotUpdateCaseReq = req
	return entity.UpdateCaseResponse{}, nil
}

func TestResolveWatchListUserIDs_ResolvesKnownEmailsAndDropsUnknown(t *testing.T) {
	fake := &fakeWatchListEntityClient{
		usersByEmail: map[string]string{
			"alice@example.com": "11111111-1111-1111-1111-111111111111",
			"bob@example.com":   "22222222-2222-2222-2222-222222222222",
		},
	}
	h := NewCaseHandler(fake)

	got, err := h.resolveWatchListUserIDs(context.Background(), []string{
		"alice@example.com", "unknown@example.com", "bob@example.com",
	}, false)
	if err != nil {
		t.Fatalf("resolveWatchListUserIDs() error = %v, want nil", err)
	}

	want := []string{"11111111-1111-1111-1111-111111111111", "22222222-2222-2222-2222-222222222222"}
	if len(got) != len(want) {
		t.Fatalf("resolveWatchListUserIDs() = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("resolveWatchListUserIDs()[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestResolveWatchListUserIDs_EmptyInputSkipsUpstreamCall(t *testing.T) {
	fake := &fakeWatchListEntityClient{
		searchUsersErr: errors.New("SearchUsers must not be called for an empty watch list"),
	}
	h := NewCaseHandler(fake)

	got, err := h.resolveWatchListUserIDs(context.Background(), nil, false)
	if err != nil {
		t.Fatalf("resolveWatchListUserIDs(nil) error = %v, want nil", err)
	}
	if got != nil {
		t.Fatalf("resolveWatchListUserIDs(nil) = %v, want nil", got)
	}
}

// TestResolveWatchListUserIDs_UpstreamErrorIsPropagated is the regression
// test for a CodeRabbit finding on this fix's own PR: an upstream SearchUsers
// failure used to be swallowed and returned as an empty (but non-error)
// result, indistinguishable from "nobody matched" -- which let CreateCase
// silently create a case with no requested watchers, and let PatchCase
// silently forward a no-op update, both while still reporting success. The
// error must now come back to the caller instead.
func TestResolveWatchListUserIDs_UpstreamErrorIsPropagated(t *testing.T) {
	fake := &fakeWatchListEntityClient{searchUsersErr: errors.New("boom")}
	h := NewCaseHandler(fake)

	got, err := h.resolveWatchListUserIDs(context.Background(), []string{"alice@example.com"}, false)
	if err == nil {
		t.Fatal("resolveWatchListUserIDs() error = nil, want a propagated error")
	}
	if got != nil {
		t.Fatalf("resolveWatchListUserIDs() = %v, want nil alongside the error", got)
	}
}

// TestCreateCase_WatchList_ForwardsEmailsAsIs: create sends the caller's
// watch-list emails to entity-service untouched and makes no user lookup.
// entity-service resolves emails itself on create; a lookup here only turned
// them into ids that entity-service had to turn back into emails (and the
// user search it used for that is gated to internal roles).
func TestCreateCase_WatchList_ForwardsEmailsAsIs(t *testing.T) {
	fake := &fakeWatchListEntityClient{
		usersByEmail: map[string]string{
			"alice@example.com": "11111111-1111-1111-1111-111111111111",
		},
	}
	h := NewCaseHandler(fake)

	reqBody := `{"projectId":"33333333-3333-3333-3333-333333333333","title":"Test Case","description":"Details","watchList":["alice@example.com","bob@example.com"]}`
	req := authedRequest(http.MethodPost, "/cases", reqBody)
	rec := httptest.NewRecorder()

	h.CreateCase(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 Created, got %d: %s", rec.Code, rec.Body.String())
	}
	want := []string{"alice@example.com", "bob@example.com"}
	got := fake.gotCreateCaseReq.WatchList
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("entity CreateCaseRequest.WatchList = %v, want %v (raw emails)", got, want)
	}
	if fake.searchCalls != 0 {
		t.Fatalf("SearchUsers called %d times on create, want 0", fake.searchCalls)
	}
}

// TestPatchCase_WatchList_ResolvesEmailsToUserIDs is the same regression,
// for the PATCH /cases/{id} path — this is the one a real user hit live
// ("watchList contains invalid UUID") when editing an existing case's watch
// list from the case details page.
func TestPatchCase_WatchList_ResolvesEmailsToUserIDs(t *testing.T) {
	fake := &fakeWatchListEntityClient{
		usersByEmail: map[string]string{
			"alice@example.com": "11111111-1111-1111-1111-111111111111",
			"bob@example.com":   "22222222-2222-2222-2222-222222222222",
		},
	}
	h := NewCaseHandler(fake)

	mux := http.NewServeMux()
	mux.HandleFunc("PATCH /cases/{id}", h.PatchCase)

	reqBody := `{"watchList":["alice@example.com","bob@example.com"]}`
	req := authedRequest(http.MethodPatch, "/cases/33333333-3333-3333-3333-333333333333", reqBody)
	rec := httptest.NewRecorder()

	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d: %s", rec.Code, rec.Body.String())
	}
	want := []string{"11111111-1111-1111-1111-111111111111", "22222222-2222-2222-2222-222222222222"}
	got := fake.gotUpdateCaseReq.WatchList
	if len(got) != len(want) {
		t.Fatalf("entity UpdateCaseRequest.WatchList = %v, want %v (resolved UUIDs, not raw emails)", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("entity UpdateCaseRequest.WatchList[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

// TestPatchCase_WatchList_AllUnresolved_Rejects400 is the regression test for
// the CodeRabbit finding that a patch whose every submitted email fails to
// resolve must be rejected explicitly, rather than silently forwarding an
// empty watchList that satisfies neither this endpoint's nor entity-service's
// "exactly one of stateKey/watchList" requirement.
func TestPatchCase_WatchList_AllUnresolved_Rejects400(t *testing.T) {
	fake := &fakeWatchListEntityClient{usersByEmail: map[string]string{}}
	h := NewCaseHandler(fake)

	mux := http.NewServeMux()
	mux.HandleFunc("PATCH /cases/{id}", h.PatchCase)

	reqBody := `{"watchList":["unknown1@example.com","unknown2@example.com"]}`
	req := authedRequest(http.MethodPatch, "/cases/33333333-3333-3333-3333-333333333333", reqBody)
	rec := httptest.NewRecorder()

	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 Bad Request, got %d: %s", rec.Code, rec.Body.String())
	}
	if fake.gotUpdateCaseReq.ID != "" {
		t.Fatalf("entity UpdateCase must not be called when every watch-list email is unresolved, got %+v", fake.gotUpdateCaseReq)
	}
}

// TestPatchCase_WatchDelta_ResolvesBothListsAndNeverSendsAWholeList: the delta
// fields carry emails like watchList does, so each is resolved to ids, and the
// entity request holds only the delta -- no WatchList that would replace (and
// drop a concurrently added watcher from) the stored list.
func TestPatchCase_WatchDelta_ResolvesBothListsAndNeverSendsAWholeList(t *testing.T) {
	fake := &fakeWatchListEntityClient{
		usersByEmail: map[string]string{
			"alice@example.com": "11111111-1111-1111-1111-111111111111",
			"bob@example.com":   "22222222-2222-2222-2222-222222222222",
		},
	}
	h := NewCaseHandler(fake)
	mux := http.NewServeMux()
	mux.HandleFunc("PATCH /cases/{id}", h.PatchCase)

	req := authedRequest(http.MethodPatch, "/cases/33333333-3333-3333-3333-333333333333",
		`{"addWatchers":["alice@example.com"],"removeWatchers":["bob@example.com"]}`)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d: %s", rec.Code, rec.Body.String())
	}
	got := fake.gotUpdateCaseReq
	if len(got.AddWatchers) != 1 || got.AddWatchers[0] != "11111111-1111-1111-1111-111111111111" {
		t.Fatalf("AddWatchers = %v, want alice's id", got.AddWatchers)
	}
	if len(got.RemoveWatchers) != 1 || got.RemoveWatchers[0] != "22222222-2222-2222-2222-222222222222" {
		t.Fatalf("RemoveWatchers = %v, want bob's id", got.RemoveWatchers)
	}
	if len(got.WatchList) != 0 {
		t.Fatalf("WatchList = %v, want none: a whole list would overwrite concurrent changes", got.WatchList)
	}
}

// A remove-only request is valid, and it is how the last watcher goes (a
// watchList replace cannot be empty).
func TestPatchCase_WatchDelta_RemoveOnly(t *testing.T) {
	fake := &fakeWatchListEntityClient{
		usersByEmail: map[string]string{"bob@example.com": "22222222-2222-2222-2222-222222222222"},
	}
	h := NewCaseHandler(fake)
	mux := http.NewServeMux()
	mux.HandleFunc("PATCH /cases/{id}", h.PatchCase)

	req := authedRequest(http.MethodPatch, "/cases/33333333-3333-3333-3333-333333333333", `{"removeWatchers":["bob@example.com"]}`)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d: %s", rec.Code, rec.Body.String())
	}
	if len(fake.gotUpdateCaseReq.RemoveWatchers) != 1 || len(fake.gotUpdateCaseReq.AddWatchers) != 0 {
		t.Fatalf("got %+v", fake.gotUpdateCaseReq)
	}
}

func TestPatchCase_WatchDelta_Refusals(t *testing.T) {
	cases := map[string]struct {
		body  string
		users map[string]string
	}{
		"with a state change":    {`{"stateKey":1,"addWatchers":["a@example.com"]}`, map[string]string{"a@example.com": "11111111-1111-1111-1111-111111111111"}},
		"with watchList":         {`{"watchList":["a@example.com"],"addWatchers":["a@example.com"]}`, map[string]string{"a@example.com": "11111111-1111-1111-1111-111111111111"}},
		"every email is unknown": {`{"addWatchers":["x@example.com"],"removeWatchers":["y@example.com"]}`, map[string]string{}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			fake := &fakeWatchListEntityClient{usersByEmail: tc.users}
			h := NewCaseHandler(fake)
			mux := http.NewServeMux()
			mux.HandleFunc("PATCH /cases/{id}", h.PatchCase)
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, authedRequest(http.MethodPatch, "/cases/33333333-3333-3333-3333-333333333333", tc.body))
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("expected 400, got %d: %s", rec.Code, rec.Body.String())
			}
			if fake.gotUpdateCaseReq.ID != "" {
				t.Fatalf("entity UpdateCase must not be called, got %+v", fake.gotUpdateCaseReq)
			}
		})
	}
}

func TestResolveWatchListUserIDs_BatchesLongLists(t *testing.T) {
	fake := &fakeWatchListEntityClient{usersByEmail: map[string]string{}}
	emails := make([]string, 0, 120)
	for i := range 120 {
		email := fmt.Sprintf("watcher%d@example.com", i)
		emails = append(emails, email)
		fake.usersByEmail[email] = fmt.Sprintf("00000000-0000-0000-0000-%012d", i)
	}

	got, err := NewCaseHandler(fake).resolveWatchListUserIDs(context.Background(), emails, false)
	if err != nil {
		t.Fatalf("resolveWatchListUserIDs() error = %v, want nil", err)
	}
	if fake.searchCalls != 3 {
		t.Errorf("search calls = %d, want 3", fake.searchCalls)
	}
	if len(got) != len(emails) {
		t.Fatalf("resolved %d watchers, want %d", len(got), len(emails))
	}
	for i, id := range got {
		if want := fake.usersByEmail[emails[i]]; id != want {
			t.Fatalf("id[%d] = %q, want %q", i, id, want)
		}
	}
}

func patchWatchers(t *testing.T, fake *fakeWatchListEntityClient, body map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	payload, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("PATCH /cases/{id}", NewCaseHandler(fake).PatchCase)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, authedRequest(http.MethodPatch, "/cases/"+testCaseID, string(payload)))
	return rec
}

func watcherEmails(prefix string, n int) []string {
	emails := make([]string, n)
	for i := range emails {
		emails[i] = fmt.Sprintf("%s%d@example.com", prefix, i)
	}
	return emails
}

func TestPatchCase_WatcherChangeOverLimitRefusedBeforeAnyLookup(t *testing.T) {
	for name, body := range map[string]map[string]any{
		"watchList":       {"watchList": watcherEmails("a", 201)},
		"add plus remove": {"addWatchers": watcherEmails("a", 101), "removeWatchers": watcherEmails("r", 100)},
	} {
		fake := &fakeWatchListEntityClient{}
		rec := patchWatchers(t, fake, body)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "more than 200") {
			t.Errorf("%s: got %d %s, want the 400 limit refusal", name, rec.Code, rec.Body.String())
		}
		if fake.searchCalls != 0 {
			t.Errorf("%s: %d upstream searches, want none", name, fake.searchCalls)
		}
	}

	fake := &fakeWatchListEntityClient{usersByEmail: map[string]string{"a0@example.com": "11111111-1111-1111-1111-111111111111"}}
	if rec := patchWatchers(t, fake, map[string]any{"watchList": watcherEmails("a", 200)}); rec.Code != http.StatusOK {
		t.Errorf("200 watchers: got %d %s, want 200", rec.Code, rec.Body.String())
	}
}

// entity-service matches emails exactly, so only the stored spelling finds the
// user, wherever it comes in the request.
func TestResolveWatchListUserIDs_CaseVariantsAllLookedUp(t *testing.T) {
	const id = "11111111-1111-1111-1111-111111111111"
	fake := &fakeWatchListEntityClient{usersByEmail: map[string]string{"Alice@Example.com": id}}
	got, err := NewCaseHandler(fake).resolveWatchListUserIDs(context.Background(),
		[]string{"alice@example.com", "Alice@Example.com", "alice@example.com"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != id {
		t.Fatalf("resolved %v, want the one user", got)
	}
	if len(fake.searched) != 2 {
		t.Errorf("searched %v, want each spelling once", fake.searched)
	}
}

func TestResolveWatchListUserIDs_SharedEmailDoesNotCrowdOutOthers(t *testing.T) {
	emails := watcherEmails("w", 50)
	fake := &fakeWatchListEntityClient{usersByEmail: map[string]string{}}
	for i, email := range emails {
		fake.usersByEmail[email] = fmt.Sprintf("00000000-0000-0000-0000-%012d", i)
	}
	// A second user on the first address makes 51 rows for 50 emails.
	fake.secondUser = map[string]string{emails[0]: "99999999-9999-9999-9999-999999999999"}

	got, err := NewCaseHandler(fake).resolveWatchListUserIDs(context.Background(), emails, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(emails) {
		t.Fatalf("resolved %d watchers, want %d", len(got), len(emails))
	}
}

func TestPatchCase_WatcherLookupsShareOneDeadline(t *testing.T) {
	fake := &fakeWatchListEntityClient{usersByEmail: map[string]string{"a0@example.com": "11111111-1111-1111-1111-111111111111"}}
	rec := patchWatchers(t, fake, map[string]any{"addWatchers": watcherEmails("a", 60), "removeWatchers": watcherEmails("r", 60)})
	if rec.Code != http.StatusOK {
		t.Fatalf("got %d %s", rec.Code, rec.Body.String())
	}
	if len(fake.deadlines) != 4 {
		t.Fatalf("searches = %d, want 4", len(fake.deadlines))
	}
	for _, d := range fake.deadlines {
		if d.IsZero() || !d.Equal(fake.deadlines[0]) {
			t.Fatalf("lookups do not share one deadline: %v", fake.deadlines)
		}
	}
}

// Two users can share an email. entity-service returns the newest first: an add
// or a replace takes that one, and a removal names them all, since either may be
// the one watching.
func TestPatchCase_SharedEmail_ForwardedIDs(t *testing.T) {
	const (
		email = "jane.doe@example.com"
		newer = "00000000-0000-0000-0000-000000000002"
		older = "00000000-0000-0000-0000-000000000001"
	)
	for name, tc := range map[string]struct {
		field string
		want  []string
		got   func(entity.UpdateCaseRequest) []string
	}{
		"add":       {"addWatchers", []string{newer}, func(r entity.UpdateCaseRequest) []string { return r.AddWatchers }},
		"remove":    {"removeWatchers", []string{newer, older}, func(r entity.UpdateCaseRequest) []string { return r.RemoveWatchers }},
		"watchList": {"watchList", []string{newer}, func(r entity.UpdateCaseRequest) []string { return r.WatchList }},
	} {
		t.Run(name, func(t *testing.T) {
			fake := &fakeWatchListEntityClient{
				usersByEmail: map[string]string{email: newer},
				secondUser:   map[string]string{email: older},
			}
			rec := patchWatchers(t, fake, map[string]any{tc.field: []string{email}})
			if rec.Code != http.StatusOK {
				t.Fatalf("got %d %s, want 200", rec.Code, rec.Body.String())
			}
			if got := tc.got(fake.gotUpdateCaseReq); !slices.Equal(got, tc.want) {
				t.Fatalf("%s = %v, want %v", tc.field, got, tc.want)
			}
		})
	}
}
