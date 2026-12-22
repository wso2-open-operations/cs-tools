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
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/middleware"
)

// smeTestCatalogue: team "alpha" (SME, members u-1 and u-2, u-4 has left), "beta"
// (SME, u-3) and "castor" (CRE, u-1 as well).
const smeTestCatalogue = `{
  "zones":[{"code":"TZ1"}],"shifts":[{"code":"S1"}],"absenceKinds":[{"code":"AL"}],
  "teams":[
    {"key":"alpha","name":"Alpha","family":"SME","rotaCode":"SME_ALPHA","members":[
      {"userId":"U-1","isActive":true},{"userId":"u-2"},{"userId":"u-4","isActive":false}]},
    {"key":"beta","name":"Beta","family":"SME","rotaCode":"SME_BETA","members":[{"userId":"u-3","isActive":true}]},
    {"key":"castor","name":"Castor","family":"CRE","rotaCode":"CRE_MAIN","members":[{"userId":"u-1","isActive":true}]}
  ],
  "rotas":[{"code":"SME_ALPHA","family":"SME"},{"code":"SME_BETA","family":"SME"},{"code":"CRE_MAIN","family":"CRE"}]
}`

type fakeMe struct {
	id  string
	err error
}

func (f fakeMe) GetUserMe(context.Context) ([]byte, error) {
	if f.err != nil {
		return nil, f.err
	}
	return []byte(`{"id":"` + f.id + `"}`), nil
}

func smeHandler(client *mockEntityScheduleClient, me userMeGetter) *ScheduleHandler {
	if client.catalogueFn == nil {
		client.catalogueFn = func(context.Context) ([]byte, error) { return []byte(smeTestCatalogue), nil }
	}
	return NewScheduleHandler(client).WithSmeScope(NewAccessGuard(testAccessConfig()), me)
}

func asRoles(r *http.Request, roles ...string) *http.Request {
	user := &middleware.UserInfo{Email: "staff@example.com", UserID: "user-1", Roles: roles}
	return r.WithContext(middleware.WithUserInfo(r.Context(), user))
}

const (
	productTeamRole = "test-product-team"
	csEngineerRole  = "test-cs-engineer"
)

func TestSmeScopeFromCatalogue(t *testing.T) {
	scope, err := smeScopeFromCatalogue([]byte(smeTestCatalogue), "u-1")
	if err != nil {
		t.Fatal(err)
	}
	if !scope.hasTeam("alpha") || scope.hasTeam("beta") || scope.hasTeam("castor") {
		t.Fatalf("teams = %v; want only alpha (beta is not theirs, castor is not SME)", scope.teams)
	}
	if !scope.hasUser("u-2") || !scope.hasUser("U-1") || scope.hasUser("u-3") {
		t.Fatalf("users = %v; want everyone on alpha and nobody else", scope.users)
	}

	left, _ := smeScopeFromCatalogue([]byte(smeTestCatalogue), "u-4")
	if len(left.teams) != 0 {
		t.Fatalf("somebody who has left the team still got its schedule: %v", left.teams)
	}
}

func TestSmeScope_Catalogue(t *testing.T) {
	get := func(h *ScheduleHandler, roles ...string) (int, string) {
		w := httptest.NewRecorder()
		h.GetScheduleCatalogue(w, asRoles(httptest.NewRequest(http.MethodGet, "/team-schedule/catalogue", nil), roles...))
		return w.Code, w.Body.String()
	}

	t.Run("a product_team caller sees only their own SME teams and their rotas", func(t *testing.T) {
		code, body := get(smeHandler(&mockEntityScheduleClient{}, fakeMe{id: "u-1"}), productTeamRole)
		if code != http.StatusOK {
			t.Fatalf("status %d: %s", code, body)
		}
		var cat struct {
			Teams []struct{ Key string }  `json:"teams"`
			Rotas []struct{ Code string } `json:"rotas"`
			Zones []struct{ Code string } `json:"zones"`
		}
		if err := json.Unmarshal([]byte(body), &cat); err != nil {
			t.Fatal(err)
		}
		if len(cat.Teams) != 1 || cat.Teams[0].Key != "alpha" {
			t.Fatalf("teams = %+v; want alpha only", cat.Teams)
		}
		// Every SME rota stays, so the page can list the other teams' greyed out;
		// the CRE rota goes. No person of beta is in the body (checked below).
		if len(cat.Rotas) != 2 || cat.Rotas[0].Code != "SME_ALPHA" || cat.Rotas[1].Code != "SME_BETA" {
			t.Fatalf("rotas = %+v; want the two SME rotas", cat.Rotas)
		}
		if strings.Contains(body, "u-3") || strings.Contains(body, "castor") {
			t.Fatalf("catalogue leaks another team's people or a CRE team: %s", body)
		}
		if len(cat.Zones) != 1 {
			t.Fatalf("zones = %+v; the vocabulary must stay", cat.Zones)
		}
	})

	t.Run("a viewer who also holds product_team is narrowed all the same", func(t *testing.T) {
		cfg := testAccessConfig()
		for _, other := range [][]string{cfg.Viewer, cfg.Escalator, cfg.SecurityTeam, cfg.TimecardApprover} {
			code, body := get(smeHandler(&mockEntityScheduleClient{}, fakeMe{id: "u-1"}), other[0], productTeamRole)
			if code != http.StatusOK {
				t.Fatalf("%v: status %d", other, code)
			}
			var cat struct {
				Teams []struct{ Key string }
			}
			if err := json.Unmarshal([]byte(body), &cat); err != nil {
				t.Fatal(err)
			}
			for _, tm := range cat.Teams {
				if tm.Key == "castor" || tm.Key == "beta" {
					t.Fatalf("%v + product_team saw team %q outside their SME teams", other, tm.Key)
				}
			}
		}
	})

	t.Run("comment_updater beside product_team is not narrowed", func(t *testing.T) {
		me := &countingMe{}
		code, _ := get(smeHandler(&mockEntityScheduleClient{}, me), testAccessConfig().CommentUpdater[0], productTeamRole)
		if code != http.StatusOK || me.calls != 0 {
			t.Fatalf("status %d, /users/me calls %d: want 200 and no narrowing", code, me.calls)
		}
	})

	t.Run("a viewer without product_team is not narrowed", func(t *testing.T) {
		me := &countingMe{}
		code, body := get(smeHandler(&mockEntityScheduleClient{}, me), testAccessConfig().Viewer[0])
		if code != http.StatusOK || body != smeTestCatalogue || me.calls != 0 {
			t.Fatalf("status %d, calls %d, altered=%v", code, me.calls, body != smeTestCatalogue)
		}
	})

	t.Run("a caller with full read access gets the catalogue untouched, with no lookup", func(t *testing.T) {
		me := &countingMe{}
		code, body := get(smeHandler(&mockEntityScheduleClient{}, me), csEngineerRole, productTeamRole)
		if code != http.StatusOK || body != smeTestCatalogue {
			t.Fatalf("status %d, body altered: %s", code, body)
		}
		if me.calls != 0 {
			t.Fatal("a caller who is not narrowed must not cost a GET /users/me")
		}
	})

	t.Run("a product_team caller on no SME team sees no team", func(t *testing.T) {
		code, body := get(smeHandler(&mockEntityScheduleClient{}, fakeMe{id: "nobody"}), productTeamRole)
		if code != http.StatusOK || strings.Contains(body, "alpha") || strings.Contains(body, "beta") {
			t.Fatalf("status %d: %s", code, body)
		}
	})

	t.Run("a failed identity lookup refuses rather than showing everything", func(t *testing.T) {
		code, body := get(smeHandler(&mockEntityScheduleClient{}, fakeMe{err: errors.New("down")}), productTeamRole)
		if code != http.StatusForbidden || strings.Contains(body, "alpha") {
			t.Fatalf("status %d: %s", code, body)
		}
	})
}

type countingMe struct{ calls int }

func (c *countingMe) GetUserMe(context.Context) ([]byte, error) {
	c.calls++
	return []byte(`{"id":"u-1"}`), nil
}

func TestSmeScope_RotaSearchBodies(t *testing.T) {
	run := func(payload string, roles ...string) (int, map[string]any) {
		var forwarded map[string]any
		client := &mockEntityScheduleClient{
			assignmentsFn: func(_ context.Context, body []byte) ([]byte, error) {
				_ = json.Unmarshal(body, &forwarded)
				return []byte(`{}`), nil
			},
		}
		h := smeHandler(client, fakeMe{id: "u-1"})
		w := httptest.NewRecorder()
		h.SearchScheduleAssignments(w, asRoles(httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(payload)), roles...))
		return w.Code, forwarded
	}

	t.Run("no team named: every one of theirs, as the SME family", func(t *testing.T) {
		code, got := run(`{"from":"2026-12-01","to":"2026-12-07","family":"CRE"}`, productTeamRole)
		if code != http.StatusOK {
			t.Fatalf("status %d", code)
		}
		if got["family"] != "SME" || got["from"] != "2026-12-01" {
			t.Fatalf("forwarded %v", got)
		}
		if keys, _ := got["teamKeys"].([]any); len(keys) != 1 || keys[0] != "alpha" {
			t.Fatalf("teamKeys = %v; want [alpha]", got["teamKeys"])
		}
	})

	t.Run("one of their own teams named is kept", func(t *testing.T) {
		code, got := run(`{"from":"a","to":"b","teamKeys":["alpha"]}`, productTeamRole)
		if keys, _ := got["teamKeys"].([]any); code != http.StatusOK || len(keys) != 1 || keys[0] != "alpha" {
			t.Fatalf("status %d, forwarded %v", code, got)
		}
	})

	t.Run("another team is refused, whatever the spelling of the key", func(t *testing.T) {
		for _, payload := range []string{
			`{"from":"a","to":"b","teamKeys":["beta"]}`,
			`{"from":"a","to":"b","TEAMKEYS":["alpha","castor"]}`,
			`{"from":"a","to":"b","teamKeys":["alpha"],"teamkeys":["beta"]}`,
		} {
			code, got := run(payload, productTeamRole)
			if code != http.StatusForbidden || got != nil {
				t.Fatalf("%s: status %d, forwarded %v; want 403 and nothing sent upstream", payload, code, got)
			}
		}
	})

	t.Run("a caller with full read access is not narrowed", func(t *testing.T) {
		const payload = `{"from":"a","to":"b","family":"CRE"}`
		code, got := run(payload, csEngineerRole)
		if code != http.StatusOK || got["family"] != "CRE" || got["teamKeys"] != nil {
			t.Fatalf("status %d, forwarded %v", code, got)
		}
	})
}

func TestSmeScope_AbsencesSearchCarriesNoFamily(t *testing.T) {
	// entity-service decodes an absences search strictly and has no family
	// field on it, so a family key would turn every search into a 400.
	var forwarded map[string]any
	client := &mockEntityScheduleClient{
		absencesFn: func(_ context.Context, body []byte) ([]byte, error) {
			_ = json.Unmarshal(body, &forwarded)
			return []byte(`{}`), nil
		},
	}
	h := smeHandler(client, fakeMe{id: "u-1"})
	w := httptest.NewRecorder()
	payload := `{"from":"a","to":"b","family":"CRE"}`
	h.SearchScheduleAbsences(w, asRoles(httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(payload)), productTeamRole))
	if w.Code != http.StatusOK {
		t.Fatalf("status %d", w.Code)
	}
	if _, has := forwarded["family"]; has {
		t.Fatalf("forwarded %v; want no family key", forwarded)
	}
	if keys, _ := forwarded["teamKeys"].([]any); len(keys) != 1 || keys[0] != "alpha" {
		t.Fatalf("teamKeys = %v; want [alpha]", forwarded["teamKeys"])
	}
}

func TestSmeScope_NonObjectBodyIsRefused(t *testing.T) {
	// null decodes to a nil map, which cannot take the injected keys.
	for _, payload := range []string{`null`, `[]`, `"x"`} {
		sent := false
		client := &mockEntityScheduleClient{
			assignmentsFn: func(context.Context, []byte) ([]byte, error) { sent = true; return []byte(`{}`), nil },
			absencesFn:    func(context.Context, []byte) ([]byte, error) { sent = true; return []byte(`{}`), nil },
			allocationsFn: func(context.Context, []byte) ([]byte, error) { sent = true; return []byte(`{}`), nil },
		}
		h := smeHandler(client, fakeMe{id: "u-1"})
		for name, call := range map[string]func(http.ResponseWriter, *http.Request){
			"assignments": h.SearchScheduleAssignments,
			"absences":    h.SearchScheduleAbsences,
			"allocations": h.SearchScheduleEngagementAllocations,
		} {
			w := httptest.NewRecorder()
			call(w, asRoles(httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(payload)), productTeamRole))
			if w.Code != http.StatusBadRequest || sent {
				t.Fatalf("%s %s: status %d, sent upstream %v; want 400 and nothing sent", name, payload, w.Code, sent)
			}
		}
	}
}

func TestSmeScope_UserIDBodies(t *testing.T) {
	run := func(payload string, roles ...string) (code int, sent bool) {
		client := &mockEntityScheduleClient{
			allocationsFn: func(context.Context, []byte) ([]byte, error) { sent = true; return []byte(`{}`), nil },
			holidaysFn:    func(context.Context, []byte) ([]byte, error) { sent = true; return []byte(`{}`), nil },
		}
		h := smeHandler(client, fakeMe{id: "u-1"})
		w := httptest.NewRecorder()
		h.SearchScheduleEngagementAllocations(w, asRoles(httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(payload)), roles...))
		first, firstSent := w.Code, sent
		sent = false
		w = httptest.NewRecorder()
		h.SearchSchedulePublicHolidays(w, asRoles(httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(payload)), roles...))
		if w.Code != first || sent != firstSent {
			t.Fatalf("allocations and holidays disagree: %d/%v vs %d/%v", first, firstSent, w.Code, sent)
		}
		return first, firstSent
	}

	if code, sent := run(`{"userIds":["u-1","u-2"],"from":"a","to":"b"}`, productTeamRole); code != http.StatusOK || !sent {
		t.Fatalf("people on their own team: status %d, sent %v", code, sent)
	}
	if code, sent := run(`{"userIds":["u-2","u-3"],"from":"a","to":"b"}`, productTeamRole); code != http.StatusForbidden || sent {
		t.Fatalf("somebody on another team: status %d, sent %v", code, sent)
	}
	if code, sent := run(`{"userIds":["u-3"],"from":"a","to":"b"}`, csEngineerRole); code != http.StatusOK || !sent {
		t.Fatalf("full access: status %d, sent %v", code, sent)
	}
}

func TestSmeScope_EditMarkers(t *testing.T) {
	client := &mockEntityScheduleClient{
		markersFn: func(context.Context, string, string) ([]byte, error) {
			return []byte(`{"markers":[{"userId":"u-2","action":"CREATED"},{"userId":"u-3","action":"UPDATED"}],"count":2}`), nil
		},
	}
	h := smeHandler(client, fakeMe{id: "u-1"})
	w := httptest.NewRecorder()
	h.GetScheduleEditMarkers(w, asRoles(httptest.NewRequest(http.MethodGet, "/x?from=a&to=b", nil), productTeamRole))
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	var got struct {
		Markers []struct {
			UserID string `json:"userId"`
		} `json:"markers"`
		Count int `json:"count"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Markers) != 1 || got.Markers[0].UserID != "u-2" || got.Count != 1 {
		t.Fatalf("markers = %+v count %d; want only u-2's, recounted", got.Markers, got.Count)
	}
}

// TestSmeScope_PermissionSet pins who reaches the schedule's reads: every
// PermView holder keeps it, product_team gains it, and product_team holds
// neither PermView nor PermWrite. smeLimited narrows on product_team without
// PermWrite, so a viewer who also holds product_team is narrowed too.
func TestSmeScope_PermissionSet(t *testing.T) {
	g := NewAccessGuard(testAccessConfig())
	cfg := testAccessConfig()
	for _, role := range [][]string{cfg.Viewer, cfg.Escalator, cfg.CsEngineer, cfg.Admin, cfg.SecurityTeam} {
		if status, _ := serveWithRoles(g, PermViewSmeSchedule, role); status != http.StatusNoContent {
			t.Errorf("%v lost the schedule's reads: %d", role, status)
		}
	}
	if status, _ := serveWithRoles(g, PermViewSmeSchedule, cfg.ProductTeam); status != http.StatusNoContent {
		t.Errorf("product_team cannot read the schedule: %d", status)
	}
	if status, _ := serveWithRoles(g, PermView, cfg.ProductTeam); status != http.StatusForbidden {
		t.Errorf("product_team now holds PermView (%d): it would no longer be narrowed", status)
	}
	if status, _ := serveWithRoles(g, PermWrite, cfg.ProductTeam); status != http.StatusForbidden {
		t.Errorf("product_team must stay read-only: %d", status)
	}
	if status, _ := serveWithRoles(g, PermViewSmeSchedule, []string{"nobody"}); status != http.StatusForbidden {
		t.Errorf("an unrelated role reads the schedule: %d", status)
	}
}
