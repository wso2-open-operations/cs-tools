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
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

const (
	spaceDraco   = "aaaaaaaa-0000-0000-0000-000000000001"
	spaceAmerica = "aaaaaaaa-0000-0000-0000-000000000002" // every ABT
	spaceWeekend = "aaaaaaaa-0000-0000-0000-000000000003" // every ABT
)

var testABTs = []string{"atlas", "castor", "draco", "phoenix", "rigel", "sirius", "vega"}

// fakeABTRepo keeps spaces in memory.
type fakeABTRepo struct {
	rules    map[string]*repository.ABTAlertRuleRow
	order    []string
	webhooks map[string]string
	// webhookSetAt is each URL's version, as webhook_set_at is.
	webhookSetAt map[string]time.Time
	actor        string
	nextID       int
	// retired are keys no longer CRE ABTs (reclassified teams).
	retired map[string]bool
	// urlTests is when each URL hash last had a test (abt_alert_test_cooldown).
	urlTests map[string]time.Time
}

func abtTeamName(key string) string { return strings.ToUpper(key[:1]) + key[1:] }

func newFakeABTRepo() *fakeABTRepo {
	f := &fakeABTRepo{rules: map[string]*repository.ABTAlertRuleRow{}, webhooks: map[string]string{},
		webhookSetAt: map[string]time.Time{}, retired: map[string]bool{}}
	f.put(spaceAmerica, "")
	f.put(spaceWeekend, "")
	f.put(spaceDraco, "draco")
	return f
}

func (f *fakeABTRepo) put(id, teamKey string) {
	r := &repository.ABTAlertRuleRow{ID: id, Options: []domain.ABTAlertOption{{Kind: "case_new"}, {Kind: "case_wow"}}}
	f.setTeam(r, teamKey)
	hint := "spaces/X · …abcd"
	r.WebhookHint = &hint
	f.rules[id] = r
	f.order = append(f.order, id)
	f.setWebhook(id, testChatWebhook)
}

// setWebhook saves a URL with a new version.
func (f *fakeABTRepo) setWebhook(id, url string) {
	f.webhooks[id] = url
	f.webhookSetAt[id] = f.webhookSetAt[id].Add(time.Second)
}

func (f *fakeABTRepo) setTeam(r *repository.ABTAlertRuleRow, key string) {
	r.TeamKey, r.TeamName = key, ""
	if key != "" {
		r.TeamName = abtTeamName(key)
	}
}

func (f *fakeABTRepo) AmericasTeamKeys(context.Context) ([]string, error) {
	return []string{"americas"}, nil
}

// isABT is whether key is a CRE ABT now, as the repository's write
// transaction checks it.
func (f *fakeABTRepo) isABT(key string) bool {
	return slices.Contains(testABTs, key) && !f.retired[key]
}

func (f *fakeABTRepo) ABTTeams(context.Context) ([]domain.ABTAlertTeam, error) {
	out := []domain.ABTAlertTeam{}
	for _, k := range testABTs {
		if f.retired[k] {
			continue
		}
		out = append(out, domain.ABTAlertTeam{Key: k, Name: abtTeamName(k)})
	}
	return out, nil
}

func (f *fakeABTRepo) ListRules(context.Context) ([]repository.ABTAlertRuleRow, error) {
	out := []repository.ABTAlertRuleRow{}
	for _, id := range f.order {
		if r, ok := f.rules[id]; ok {
			out = append(out, *r)
		}
	}
	return out, nil
}

func (f *fakeABTRepo) GetRule(_ context.Context, id string) (*repository.ABTAlertRuleRow, error) {
	r, ok := f.rules[id]
	if !ok {
		return nil, nil
	}
	c := *r
	return &c, nil
}

// errHintTooLong is the database refusing a hint longer than webhook_hint's
// VARCHAR(64).
var errHintTooLong = errors.New("value too long for type character varying(64)")

func checkHint(hint string) error {
	if utf8.RuneCountInString(hint) > 64 {
		return errHintTooLong
	}
	return nil
}

func (f *fakeABTRepo) CreateRule(
	_ context.Context, actor string, w repository.ABTAlertRuleWrite, url, hint string,
) (repository.ABTAlertRuleRow, error) {
	if err := checkHint(hint); err != nil {
		return repository.ABTAlertRuleRow{}, err
	}
	if w.TeamKey != "" && !f.isABT(w.TeamKey) {
		return repository.ABTAlertRuleRow{}, repository.ErrABTTeamNotABT
	}
	f.actor = actor
	f.nextID++
	id := "bbbbbbbb-0000-0000-0000-00000000000" + string(rune('0'+f.nextID))
	r := &repository.ABTAlertRuleRow{ID: id, Options: w.Options, WebhookHint: &hint, NoABT: w.NoABT}
	f.setTeam(r, w.TeamKey)
	f.rules[id] = r
	f.order = append(f.order, id)
	f.setWebhook(id, url)
	return *r, nil
}

func (f *fakeABTRepo) UpdateRule(
	ctx context.Context, actor, id string, change repository.ABTAlertRuleChange, url, hint string,
) (*repository.ABTAlertRuleRow, error) {
	if _, ok := f.rules[id]; !ok {
		return nil, nil
	}
	abts, _ := f.ABTTeams(ctx)
	return f.updateRule(actor, id, change, url, hint, abts)
}

// updateRule is UpdateRule with the ABTs as read after the space's lock.
func (f *fakeABTRepo) updateRule(
	actor, id string, change repository.ABTAlertRuleChange, url, hint string, abts []domain.ABTAlertTeam,
) (*repository.ABTAlertRuleRow, error) {
	r, ok := f.rules[id]
	if !ok {
		return nil, nil
	}
	w, err := change(*r, abts)
	if err != nil {
		return nil, err
	}
	if w.TeamKey != "" && w.TeamKey != r.TeamKey && !f.isABT(w.TeamKey) {
		return nil, repository.ErrABTTeamNotABT
	}
	if url != "" {
		if err := checkHint(hint); err != nil {
			return nil, err
		}
	}
	f.actor = actor
	r.UpdatedOn = r.UpdatedOn.Add(time.Second)
	r.Options = w.Options
	r.NoABT = w.NoABT
	f.setTeam(r, w.TeamKey)
	if url != "" {
		r.WebhookHint, r.LastTestStatus = &hint, nil
		f.setWebhook(id, url)
	}
	c := *r
	return &c, nil
}

func (f *fakeABTRepo) DeleteRule(_ context.Context, actor, id string, check repository.ABTAlertRuleCheck) (bool, error) {
	r, ok := f.rules[id]
	if ok && check != nil {
		if err := check(*r); err != nil {
			return false, err
		}
	}
	f.actor = actor
	delete(f.rules, id)
	delete(f.webhooks, id)
	delete(f.webhookSetAt, id)
	return ok, nil
}

func (f *fakeABTRepo) Webhook(ctx context.Context, id string) (repository.ABTAlertWebhook, error) {
	space, _ := f.GetRule(ctx, id)
	if space == nil {
		return repository.ABTAlertWebhook{}, nil
	}
	return repository.ABTAlertWebhook{URL: f.webhooks[id], SetAt: f.webhookSetAt[id], Space: space}, nil
}

func (f *fakeABTRepo) RuntimeSnapshot(ctx context.Context) (repository.ABTAlertRuntimeSnapshot, error) {
	rules, _ := f.ListRules(ctx)
	teams, _ := f.ABTTeams(ctx)
	return repository.ABTAlertRuntimeSnapshot{Rules: rules, Webhooks: maps.Clone(f.webhooks), Teams: teams}, nil
}

func (f *fakeABTRepo) ClaimTest(
	_ context.Context, _ string, id string, setAt time.Time, urlHash []byte, at, notBefore time.Time,
) (repository.ABTTestClaim, error) {
	r, ok := f.rules[id]
	switch {
	case !ok:
		return repository.ABTTestNoSpace, nil
	case !f.webhookSetAt[id].Equal(setAt):
		return repository.ABTTestWebhookChanged, nil
	case r.LastTestAt != nil && r.LastTestAt.After(notBefore):
		return repository.ABTTestTooSoon, nil
	}
	if f.urlTests == nil {
		f.urlTests = map[string]time.Time{}
	}
	if last, seen := f.urlTests[string(urlHash)]; seen && last.After(notBefore) {
		return repository.ABTTestTooSoon, nil
	}
	f.urlTests[string(urlHash)] = at
	r.LastTestAt, r.LastTestStatus = &at, nil
	return repository.ABTTestClaimed, nil
}

func (f *fakeABTRepo) RecordTest(_ context.Context, _ string, id string, setAt time.Time, status string, at time.Time) (bool, error) {
	r, ok := f.rules[id]
	if !ok || !f.webhookSetAt[id].Equal(setAt) || r.LastTestAt == nil || !r.LastTestAt.Equal(at) {
		return false, nil
	}
	r.LastTestStatus = &status
	return true, nil
}

func abtPeople() *stubPagingRepo {
	type pm = repository.PagingCallerMembership
	return &stubPagingRepo{callers: map[string]repository.PagingCaller{
		"portal@example.com":       {GlobalRoles: []string{"admin"}},
		"cre.rota@example.com":     {GlobalRoles: []string{"cre_rota_admin"}},
		"sre.rota@example.com":     {GlobalRoles: []string{"sre_rota_admin"}},
		"crehead@example.com":      {Memberships: []pm{{TeamKey: "cre-leadership", Role: "cre_head"}}},
		"cshead@example.com":       {Memberships: []pm{{TeamKey: "cre-leadership", Role: "cs_head"}}},
		"draco.lead@example.com":   {Memberships: []pm{{TeamKey: "draco", Role: "lead"}}},
		"draco.sub@example.com":    {Memberships: []pm{{TeamKey: "draco", Role: "sub_lead"}}},
		"america@example.com":      {Memberships: []pm{{TeamKey: "americas", Role: "americas_team_lead"}}},
		"americas.tl@example.com":  {Memberships: []pm{{TeamKey: "americas", Role: "lead"}}},
		"americas.eng@example.com": {Memberships: []pm{{TeamKey: "americas", Role: "engineer"}}},
		"apollo.lead@example.com":  {Memberships: []pm{{TeamKey: "apollo", Role: "lead"}}},
		"draco.eng@example.com":    {Memberships: []pm{{TeamKey: "draco", Role: "engineer"}}},
		// The America lead role given on teams other than Americas.
		"america.draco@example.com":  {Memberships: []pm{{TeamKey: "draco", Role: "americas_team_lead"}}},
		"america.apollo@example.com": {Memberships: []pm{{TeamKey: "apollo", Role: "americas_team_lead"}}},
		"america.draco.vega.lead@example.com": {Memberships: []pm{
			{TeamKey: "draco", Role: "americas_team_lead"}, {TeamKey: "vega", Role: "lead"}}},
		"america.upper@example.com": {Memberships: []pm{{TeamKey: "AMERICAS", Role: "americas_team_lead"}}},
	}}
}

func newABTRules(repo *fakeABTRepo) (*abtAlertRuleService, *fakeChatPoster) {
	svc := NewABTAlertRuleService(repo, abtPeople(), alwaysUnrestrictedAccess{}, ABTAlertRuleConfig{
		AdminRoles: []string{"cs_admin"}, RuntimeClientIDs: []string{"csm-notification-service"},
	}).(*abtAlertRuleService)
	poster := &fakeChatPoster{}
	svc.poster = poster
	return svc, poster
}

// opts builds a request's options.
func opts(o ...domain.ABTAlertOption) *[]domain.ABTAlertOption { return &o }

func kindsOf(o []domain.ABTAlertOption) []string {
	var out []string
	for _, x := range o {
		out = append(out, x.Kind)
	}
	return out
}

// The people who manage CRE's alert settings see and change every space.
func TestABTAlertRules_WhoManages(t *testing.T) {
	for name, ctx := range map[string]context.Context{
		"CSM admin by token role": asPerson("someone@example.com", "cs_admin"),
		"portal admin":            asPerson("portal@example.com"),
		"CRE rota admin":          asPerson("cre.rota@example.com"),
		"CRE head":                asPerson("crehead@example.com"),
		"CS head":                 asPerson("cshead@example.com"),
	} {
		t.Run(name, func(t *testing.T) {
			svc, _ := newABTRules(newFakeABTRepo())
			resp, err := svc.List(ctx)
			if err != nil {
				t.Fatalf("List: %v", err)
			}
			if len(resp.Rules) != 3 {
				t.Errorf("saw %d spaces, want all 3", len(resp.Rules))
			}
			if len(resp.ABTTeams) != 7 {
				t.Errorf("ABT teams = %d, want the 7 CRE ABTs", len(resp.ABTTeams))
			}
			if !resp.CanManageEveryABT {
				t.Error("a CRE alert-settings manager cannot manage every-ABT spaces")
			}
			for _, r := range resp.Rules {
				if !r.CanEdit {
					t.Errorf("space %s is read-only for a manager", r.ID)
				}
			}
			if err := svc.Delete(ctx, spaceDraco); err != nil {
				t.Fatalf("Delete: %v", err)
			}
		})
	}
}

// An ABT's Team lead who manages nothing more sees every space but manages
// only their own ABT's: not another ABT's, the every-ABT or the no-ABT ones.
func TestABTAlertRules_TeamLead(t *testing.T) {
	const spaceVega = "aaaaaaaa-0000-0000-0000-000000000009"
	newRepo := func() *fakeABTRepo {
		repo := newFakeABTRepo()
		repo.put(spaceVega, "vega")
		repo.putNoABT(spaceNoABT)
		return repo
	}
	create := func(team *string, noABT *bool) domain.SaveABTAlertRuleRequest {
		return domain.SaveABTAlertRuleRequest{TeamKey: team, NoABT: noABT,
			Options: opts(domain.ABTAlertOption{Kind: "case_new"}), WebhookURL: strp(testChatWebhook)}
	}
	for name, tc := range map[string]struct {
		email string
		own   []string
	}{
		"Draco's Team lead": {"draco.lead@example.com", []string{"draco"}},
		// The America lead role on an ABT, not Americas, adds nothing.
		"America lead role on Draco, Vega's Team lead": {"america.draco.vega.lead@example.com", []string{"vega"}},
	} {
		lead := asPerson(tc.email)
		own, other := spaceDraco, spaceVega
		ownKey, otherKey := "draco", "vega"
		if tc.own[0] == "vega" {
			own, other, ownKey, otherKey = spaceVega, spaceDraco, "vega", "draco"
		}
		t.Run(name+": sees every space, may edit only its own ABT's", func(t *testing.T) {
			svc, _ := newABTRules(newRepo())
			resp, err := svc.List(lead)
			if err != nil {
				t.Fatalf("List: %v", err)
			}
			edit := map[string]bool{}
			for _, r := range resp.Rules {
				edit[r.ID] = r.CanEdit
			}
			want := map[string]bool{own: true, other: false, spaceAmerica: false, spaceWeekend: false, spaceNoABT: false}
			if !maps.Equal(edit, want) {
				t.Errorf("spaces (id: canEdit) = %v, want %v", edit, want)
			}
			var keys []string
			for _, a := range resp.ABTTeams {
				keys = append(keys, a.Key)
			}
			if !resp.CanView || resp.CanManageEveryABT || !slices.Equal(keys, tc.own) {
				t.Errorf("canView = %v, canManageEveryAbt = %v, ABTs = %v; want true, false and only %v",
					resp.CanView, resp.CanManageEveryABT, keys, tc.own)
			}
		})
		t.Run(name+": manages its own ABT's space", func(t *testing.T) {
			repo := newRepo()
			svc, poster := newABTRules(repo)
			created, err := svc.Create(lead, create(strp(ownKey), nil))
			if err != nil || !created.CanEdit {
				t.Fatalf("Create for its own ABT: %+v, %v", created, err)
			}
			if _, err := svc.Update(lead, own, domain.SaveABTAlertRuleRequest{
				Options: opts(domain.ABTAlertOption{Kind: "escalation"}), WebhookURL: strp(testChatWebhook),
			}); err != nil {
				t.Fatalf("Update its own space: %v", err)
			}
			// Naming its own team again is no move.
			if _, err := svc.Update(lead, own, domain.SaveABTAlertRuleRequest{TeamKey: strp(ownKey), NoABT: ptr(false)}); err != nil {
				t.Fatalf("Update its own space to its own team: %v", err)
			}
			if _, err := svc.SendTestCard(lead, own); err != nil || poster.posts != 1 {
				t.Fatalf("SendTestCard: %v, posts %d", err, poster.posts)
			}
			if err := svc.Delete(lead, own); err != nil {
				t.Fatalf("Delete its own space: %v", err)
			}
			if _, ok := repo.rules[own]; ok {
				t.Error("its own space was not deleted")
			}
		})
		t.Run(name+": may not add a space for another ABT, every ABT or no ABT", func(t *testing.T) {
			for what, req := range map[string]domain.SaveABTAlertRuleRequest{
				"another ABT": create(strp(otherKey), nil),
				"every ABT":   create(strp(""), nil),
				"no ABT":      create(nil, ptr(true)),
			} {
				repo := newRepo()
				svc, _ := newABTRules(repo)
				_, err := svc.Create(lead, req)
				wantAPIError[*apierror.ForbiddenError](t, err, "Create for "+what)
				if len(repo.rules) != 5 {
					t.Errorf("Create for %s saved a space", what)
				}
			}
		})
		t.Run(name+": may not change, delete or test another space", func(t *testing.T) {
			for _, id := range []string{other, spaceAmerica, spaceNoABT} {
				repo := newRepo()
				svc, poster := newABTRules(repo)
				before := *repo.rules[id]
				_, err := svc.Update(lead, id, domain.SaveABTAlertRuleRequest{
					Options: opts(domain.ABTAlertOption{Kind: "escalation"}), WebhookURL: strp(chatWebhookFor(2)),
				})
				wantAPIError[*apierror.ForbiddenError](t, err, "Update "+id)
				// Not even onto its own ABT.
				_, err = svc.Update(lead, id, domain.SaveABTAlertRuleRequest{TeamKey: strp(ownKey)})
				wantAPIError[*apierror.ForbiddenError](t, err, "move "+id+" to its own ABT")
				wantAPIError[*apierror.ForbiddenError](t, svc.Delete(lead, id), "Delete "+id)
				_, err = svc.SendTestCard(lead, id)
				wantAPIError[*apierror.ForbiddenError](t, err, "SendTestCard "+id)
				got := repo.rules[id]
				if got == nil || got.TeamKey != before.TeamKey || got.NoABT != before.NoABT ||
					len(got.Options) != 2 || repo.webhooks[id] != testChatWebhook || repo.actor != "" || poster.posts != 0 {
					t.Errorf("a refused call changed, removed or tested %s: %+v", id, got)
				}
			}
		})
		t.Run(name+": may not move its own space away", func(t *testing.T) {
			for what, req := range map[string]domain.SaveABTAlertRuleRequest{
				"another ABT": {TeamKey: strp(otherKey)},
				"every ABT":   {TeamKey: strp("")},
				"no ABT":      {NoABT: ptr(true)},
			} {
				repo := newRepo()
				svc, _ := newABTRules(repo)
				_, err := svc.Update(lead, own, req)
				wantAPIError[*apierror.ForbiddenError](t, err, "move to "+what)
				if got := repo.rules[own]; got.TeamKey != ownKey || got.NoABT || repo.actor != "" {
					t.Errorf("move to %s was written: %+v", what, got)
				}
			}
		})
	}
	t.Run("the space's team is checked as it is under the lock", func(t *testing.T) {
		repo := newFailingABTRepo()
		repo.put(spaceVega, "vega")
		svc, _ := newFailingABTRules(repo)
		// A manager moves Draco's space to Vega after the lead opened it.
		repo.beforeUpdate = func() { repo.setTeam(repo.rules[spaceDraco], "vega") }
		_, err := svc.Update(asPerson("draco.lead@example.com"), spaceDraco,
			domain.SaveABTAlertRuleRequest{Options: opts(domain.ABTAlertOption{Kind: "escalation"})})
		wantAPIError[*apierror.ForbiddenError](t, err, "Update a space moved away meanwhile")
		if got := repo.rules[spaceDraco]; len(got.Options) != 2 || repo.actor != "" {
			t.Errorf("the change was written: %+v", got)
		}
	})
}

// The America lead and the Americas team's Team leads manage every space, as
// a CRE alert-settings manager does. The America lead role on another team
// does not count (TestABTAlertRules_TeamLead, TestABTAlertRules_RefusedCallers).
func TestABTAlertRules_Americas(t *testing.T) {
	for name, email := range map[string]string{
		"America lead":                         "america@example.com",
		"America lead, team key in other case": "america.upper@example.com",
		"Americas Team lead":                   "americas.tl@example.com",
	} {
		t.Run(name, func(t *testing.T) {
			who := asPerson(email)
			repo := newFakeABTRepo()
			repo.putNoABT(spaceNoABT)
			svc, poster := newABTRules(repo)
			resp, err := svc.List(who)
			if err != nil || !resp.CanManageEveryABT || len(resp.Rules) != 4 || len(resp.ABTTeams) != len(testABTs) {
				t.Fatalf("List: %+v, %v", resp, err)
			}
			for _, r := range resp.Rules {
				if !r.CanEdit {
					t.Errorf("space %s is read-only", r.ID)
				}
			}
			for what, req := range map[string]domain.SaveABTAlertRuleRequest{
				"every ABT": {TeamKey: strp("")},
				"no ABT":    {NoABT: ptr(true)},
				"Vega":      {TeamKey: strp("vega")},
			} {
				req.Options, req.WebhookURL = opts(domain.ABTAlertOption{Kind: "case_new"}), strp(testChatWebhook)
				if _, err := svc.Create(who, req); err != nil {
					t.Fatalf("Create for %s: %v", what, err)
				}
			}
			if _, err := svc.Update(who, spaceDraco, domain.SaveABTAlertRuleRequest{
				Options: opts(domain.ABTAlertOption{Kind: "escalation"}),
			}); err != nil {
				t.Fatalf("Update Draco's space: %v", err)
			}
			if _, err := svc.Update(who, spaceNoABT, domain.SaveABTAlertRuleRequest{TeamKey: strp("sirius")}); err != nil {
				t.Fatalf("move the no-ABT space to Sirius: %v", err)
			}
			if _, err := svc.SendTestCard(who, spaceWeekend); err != nil || poster.posts != 1 {
				t.Fatalf("SendTestCard: %v, posts %d", err, poster.posts)
			}
			if err := svc.Delete(who, spaceAmerica); err != nil {
				t.Fatalf("Delete an every-ABT space: %v", err)
			}
		})
	}
}

// Sub leads, engineers (an ABT's or Americas'), SRE and service credentials
// are refused everywhere.
func TestABTAlertRules_RefusedCallers(t *testing.T) {
	cases := []struct {
		name string
		ctx  context.Context
		// listRefused: the list is refused (403), not answered empty.
		listRefused bool
	}{
		{"Draco sub lead", asPerson("draco.sub@example.com"), false},
		{"Americas engineer", asPerson("americas.eng@example.com"), false},
		{"America lead role on an ABT, not Americas", asPerson("america.draco@example.com"), false},
		{"America lead role on another team", asPerson("america.apollo@example.com"), false},
		{"engineer", asPerson("draco.eng@example.com"), false},
		{"SRE rota admin", asPerson("sre.rota@example.com"), false},
		{"SRE lead", asPerson("apollo.lead@example.com"), false},
		{"unknown person", asPerson("nobody@example.com"), false},
		{"service credential", asService("csm-notification-service"), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := newFakeABTRepo()
			svc, poster := newABTRules(repo)
			// A person who may not manage the spaces gets an empty 200 with
			// canView false; a service credential is refused.
			list, err := svc.List(tc.ctx)
			if tc.listRefused {
				wantAPIError[*apierror.ForbiddenError](t, err, "List")
			} else if err != nil || list.CanView || len(list.Rules) != 0 || len(list.ABTTeams) != 0 || list.Rules == nil {
				t.Errorf("List = %+v, %v; want an empty answer with canView false", list, err)
			}
			_, err = svc.Create(tc.ctx, domain.SaveABTAlertRuleRequest{
				TeamKey: strp("draco"), Options: opts(domain.ABTAlertOption{Kind: "case_new"}), WebhookURL: strp(testChatWebhook),
			})
			wantAPIError[*apierror.ForbiddenError](t, err, "Create")
			_, err = svc.Update(tc.ctx, spaceDraco, domain.SaveABTAlertRuleRequest{
				Options: opts(domain.ABTAlertOption{Kind: "escalation"}),
			})
			wantAPIError[*apierror.ForbiddenError](t, err, "Update")
			wantAPIError[*apierror.ForbiddenError](t, svc.Delete(tc.ctx, spaceDraco), "Delete")
			_, err = svc.SendTestCard(tc.ctx, spaceDraco)
			wantAPIError[*apierror.ForbiddenError](t, err, "SendTestCard")
			if len(repo.rules) != 3 || len(repo.rules[spaceDraco].Options) != 2 || poster.posts != 0 {
				t.Error("a refused caller changed or tested a space")
			}
		})
	}
	t.Run("customer", func(t *testing.T) {
		repo := newFakeABTRepo()
		svc := NewABTAlertRuleService(repo, abtPeople(), customerAccess{}, ABTAlertRuleConfig{})
		if _, err := svc.List(asPerson("customer@example.com")); err == nil {
			t.Fatal("a customer saw the spaces")
		}
	})
}

func TestABTAlertRules_Create(t *testing.T) {
	t.Run("any three SLA levels", func(t *testing.T) {
		repo := newFakeABTRepo()
		svc, _ := newABTRules(repo)
		rule, err := svc.Create(asPerson("cre.rota@example.com"), domain.SaveABTAlertRuleRequest{
			TeamKey: strp("vega"),
			// Three levels, one listed twice.
			Options:    opts(domain.ABTAlertOption{Kind: "case_sla", SLALevels: []int{90, 100, 10, 90}}),
			WebhookURL: strp(testChatWebhook),
		})
		if err != nil {
			t.Fatalf("Create: %v", err)
		}
		if got := rule.Options[0].SLALevels; !slices.Equal(got, []int{10, 90, 100}) {
			t.Errorf("SLA levels = %v, want de-duplicated and ascending", got)
		}
	})

	t.Run("one ABT", func(t *testing.T) {
		repo := newFakeABTRepo()
		svc, _ := newABTRules(repo)
		rule, err := svc.Create(asPerson("cre.rota@example.com"), domain.SaveABTAlertRuleRequest{
			TeamKey: strp(" vega "),
			Options: opts(
				domain.ABTAlertOption{Kind: "escalation"},
				domain.ABTAlertOption{Kind: "CASE_SLA", Severities: []string{"s1", "S0"}, SLALevels: []int{100, 75, 100}},
				domain.ABTAlertOption{Kind: "case_new", Severities: []string{"s2", "S0", "S1"}},
				domain.ABTAlertOption{Kind: "security_report_sla", SLALevels: []int{50}},
			),
			WebhookURL: strp(testChatWebhook),
		})
		if err != nil {
			t.Fatalf("Create: %v", err)
		}
		if rule.Team == nil || rule.Team.Key != "vega" || rule.Team.Name != "Vega" {
			t.Errorf("team = %+v, want Vega", rule.Team)
		}
		wantKinds := []string{"case_new", "case_sla", "security_report_sla", "escalation"}
		if got := kindsOf(rule.Options); !slices.Equal(got, wantKinds) {
			t.Errorf("kinds %v, want normalized and in the dialog's order", got)
		}
		if o := rule.Options[0]; !slices.Equal(o.Severities, []string{"S0", "S1", "S2"}) || len(o.SLALevels) != 0 {
			t.Errorf("case_new = %+v, want severities S0-S2 and no SLA levels", o)
		}
		if o := rule.Options[1]; !slices.Equal(o.Severities, []string{"S0", "S1"}) ||
			!slices.Equal(o.SLALevels, []int{75, 100}) {
			t.Errorf("case_sla = %+v, want S0, S1 at 75 and 100", o)
		}
		if o := rule.Options[3]; o.Severities == nil || len(o.Severities) != 0 || o.SLALevels == nil {
			t.Errorf("escalation = %+v, want empty (not null) lists", o)
		}
		if !rule.HasWebhook || rule.WebhookHint == "" || repo.actor != "cre.rota@example.com" {
			t.Errorf("webhook hint %q, actor %q", rule.WebhookHint, repo.actor)
		}
		raw, _ := json.Marshal(rule)
		if strings.Contains(string(raw), "fake-token") {
			t.Fatalf("the space as returned carries the webhook URL: %s", raw)
		}
	})
	t.Run("every ABT, and another space for the same choice", func(t *testing.T) {
		repo := newFakeABTRepo()
		svc, _ := newABTRules(repo)
		for range 2 {
			rule, err := svc.Create(asPerson("portal@example.com"), domain.SaveABTAlertRuleRequest{
				TeamKey: strp(""), Options: opts(domain.ABTAlertOption{Kind: "case_new"}), WebhookURL: strp(testChatWebhook),
			})
			if err != nil {
				t.Fatalf("Create: %v", err)
			}
			if rule.Team != nil {
				t.Errorf("team = %+v, want nil (every ABT)", rule.Team)
			}
		}
		if len(repo.rules) != 5 {
			t.Errorf("spaces = %d, want 5: a choice may have any number of spaces", len(repo.rules))
		}
	})
}

func TestABTAlertRules_CreateRefused(t *testing.T) {
	ok := func() domain.SaveABTAlertRuleRequest {
		return domain.SaveABTAlertRuleRequest{
			TeamKey: strp("draco"), Options: opts(domain.ABTAlertOption{Kind: "case_new"}), WebhookURL: strp(testChatWebhook),
		}
	}
	cases := []struct {
		name   string
		change func(*domain.SaveABTAlertRuleRequest)
	}{
		{"a CRE team that is not an ABT", func(r *domain.SaveABTAlertRuleRequest) { r.TeamKey = strp("americas") }},
		{"an SRE team", func(r *domain.SaveABTAlertRuleRequest) { r.TeamKey = strp("apollo") }},
		{"no alert", func(r *domain.SaveABTAlertRuleRequest) { r.Options = opts() }},
		{"unknown kind", func(r *domain.SaveABTAlertRuleRequest) {
			r.Options = opts(domain.ABTAlertOption{Kind: "case_new"}, domain.ABTAlertOption{Kind: "incident"})
		}},
		{"a kind twice", func(r *domain.SaveABTAlertRuleRequest) {
			r.Options = opts(domain.ABTAlertOption{Kind: "case_new"}, domain.ABTAlertOption{Kind: "CASE_NEW"})
		}},
		{"unknown severity", func(r *domain.SaveABTAlertRuleRequest) {
			r.Options = opts(domain.ABTAlertOption{Kind: "case_new", Severities: []string{"P1"}})
		}},
		{"a severity on a security report", func(r *domain.SaveABTAlertRuleRequest) {
			r.Options = opts(domain.ABTAlertOption{Kind: "security_report_new", Severities: []string{"S1"}})
		}},
		{"a severity on an escalation", func(r *domain.SaveABTAlertRuleRequest) {
			r.Options = opts(domain.ABTAlertOption{Kind: "escalation", Severities: []string{"S1"}})
		}},
		{"an SLA alert with no level", func(r *domain.SaveABTAlertRuleRequest) {
			r.Options = opts(domain.ABTAlertOption{Kind: "case_sla"})
		}},
		{"an SLA level off the 5% steps", func(r *domain.SaveABTAlertRuleRequest) {
			r.Options = opts(domain.ABTAlertOption{Kind: "security_report_sla", SLALevels: []int{62}})
		}},
		{"an SLA level below 10%", func(r *domain.SaveABTAlertRuleRequest) {
			r.Options = opts(domain.ABTAlertOption{Kind: "case_sla", SLALevels: []int{5}})
		}},
		{"an SLA level past 100%", func(r *domain.SaveABTAlertRuleRequest) {
			r.Options = opts(domain.ABTAlertOption{Kind: "case_sla", SLALevels: []int{105}})
		}},
		{"four SLA levels", func(r *domain.SaveABTAlertRuleRequest) {
			r.Options = opts(domain.ABTAlertOption{Kind: "case_sla", SLALevels: []int{50, 75, 90, 100}})
		}},
		{"SLA levels on a new-case alert", func(r *domain.SaveABTAlertRuleRequest) {
			r.Options = opts(domain.ABTAlertOption{Kind: "case_new", SLALevels: []int{50}})
		}},
		{"no webhook", func(r *domain.SaveABTAlertRuleRequest) { r.WebhookURL = nil }},
		{"no team, not even every ABT", func(r *domain.SaveABTAlertRuleRequest) { r.TeamKey = nil }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := newFakeABTRepo()
			svc, _ := newABTRules(repo)
			req := ok()
			tc.change(&req)
			_, err := svc.Create(asPerson("portal@example.com"), req)
			wantAPIError[*apierror.ValidationError](t, err, "Create")
			if len(repo.rules) != 3 {
				t.Errorf("a refused space was saved")
			}
		})
	}
}

// A refused webhook URL is not quoted back: each fixture carries its own
// synthetic token, and the error must not contain it.
func TestABTAlertRules_RefusedWebhookNotQuoted(t *testing.T) {
	cases := []struct{ name, url, marker string }{
		{"a webhook elsewhere", "https://evil.example/v1/spaces/A/messages?key=k&token=SECRETMARKER1", "SECRETMARKER1"},
		{"a webhook over http", "http://chat.googleapis.com/v1/spaces/A/messages?key=k&token=SECRETMARKER2", "SECRETMARKER2"},
		{"not a space's webhook", "https://chat.googleapis.com/v1/rooms/A/messages?key=k&token=SECRETMARKER3", "SECRETMARKER3"},
		{"no key", "https://chat.googleapis.com/v1/spaces/A/messages?token=SECRETMARKER4", "SECRETMARKER4"},
		{"a space id too long", "https://chat.googleapis.com/v1/spaces/" + strings.Repeat("A", 65) +
			"/messages?key=k&token=SECRETMARKER5", "SECRETMARKER5"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := newFakeABTRepo()
			svc, _ := newABTRules(repo)
			_, err := svc.Create(asPerson("portal@example.com"), domain.SaveABTAlertRuleRequest{
				TeamKey: strp("draco"), Options: opts(domain.ABTAlertOption{Kind: "case_new"}), WebhookURL: strp(tc.url),
			})
			// Checked before anything prints the error, which would put the
			// marker in the log.
			if err != nil && strings.Contains(err.Error(), tc.marker) {
				t.Fatal("Create: the error quotes the refused webhook URL")
			}
			wantAPIError[*apierror.ValidationError](t, err, "Create")
			_, err = svc.Update(asPerson("portal@example.com"), spaceDraco,
				domain.SaveABTAlertRuleRequest{WebhookURL: strp(tc.url)})
			if err != nil && strings.Contains(err.Error(), tc.marker) {
				t.Fatal("Update: the error quotes the refused webhook URL")
			}
			wantAPIError[*apierror.ValidationError](t, err, "Update")
			if len(repo.rules) != 3 || repo.webhooks[spaceDraco] != testChatWebhook {
				t.Error("a refused URL was saved")
			}
		})
	}
}

func TestABTAlertRules_Update(t *testing.T) {
	t.Run("an empty change is refused and stamps nothing", func(t *testing.T) {
		repo := newFakeABTRepo()
		svc, _ := newABTRules(repo)
		before := *repo.rules[spaceDraco]
		_, err := svc.Update(asPerson("cre.rota@example.com"), spaceDraco,
			domain.SaveABTAlertRuleRequest{WebhookURL: strp(" ")})
		wantAPIError[*apierror.ValidationError](t, err, "Update")
		if got := *repo.rules[spaceDraco]; got.UpdatedBy != before.UpdatedBy || !got.UpdatedOn.Equal(before.UpdatedOn) {
			t.Errorf("an empty change stamped the space: %+v", got)
		}
	})
	t.Run("absent fields and a blank webhook keep their values", func(t *testing.T) {
		repo := newFakeABTRepo()
		svc, _ := newABTRules(repo)
		rule, err := svc.Update(asPerson("cre.rota@example.com"), spaceDraco, domain.SaveABTAlertRuleRequest{
			Options: opts(domain.ABTAlertOption{Kind: "case_wow", Severities: []string{"S0", "S1"}}), WebhookURL: strp(" "),
		})
		if err != nil {
			t.Fatalf("Update: %v", err)
		}
		if rule.Team == nil || rule.Team.Key != "draco" || len(rule.Options) != 1 ||
			!slices.Equal(rule.Options[0].Severities, []string{"S0", "S1"}) {
			t.Errorf("space = %+v", rule)
		}
		if repo.webhooks[spaceDraco] != testChatWebhook {
			t.Error("a blank webhook replaced the saved URL")
		}
	})
	t.Run("moves a space to every ABT and back", func(t *testing.T) {
		svc, _ := newABTRules(newFakeABTRepo())
		rule, err := svc.Update(asPerson("cre.rota@example.com"), spaceDraco,
			domain.SaveABTAlertRuleRequest{TeamKey: strp("")})
		if err != nil || rule.Team != nil {
			t.Fatalf("to every ABT: %+v, %v", rule, err)
		}
		rule, err = svc.Update(asPerson("cre.rota@example.com"), spaceDraco,
			domain.SaveABTAlertRuleRequest{TeamKey: strp("rigel")})
		if err != nil || rule.Team == nil || rule.Team.Key != "rigel" {
			t.Fatalf("to Rigel: %+v, %v", rule, err)
		}
		_, err = svc.Update(asPerson("cre.rota@example.com"), spaceDraco,
			domain.SaveABTAlertRuleRequest{TeamKey: strp("americas")})
		wantAPIError[*apierror.ValidationError](t, err, "to a team that is not an ABT")
	})
	t.Run("a space whose team is no longer an ABT can still be edited, not moved to another non-ABT", func(t *testing.T) {
		repo := newFakeABTRepo()
		const legacy = "019a0000-0000-7000-8000-0000000000aa"
		repo.put(legacy, "legacy")
		svc, _ := newABTRules(repo)
		rule, err := svc.Update(asPerson("cre.rota@example.com"), legacy, domain.SaveABTAlertRuleRequest{
			TeamKey: strp("legacy"), Options: opts(domain.ABTAlertOption{Kind: "escalation"}),
		})
		if err != nil || len(rule.Options) != 1 {
			t.Fatalf("edit: %+v, %v", rule, err)
		}
		_, err = svc.Update(asPerson("cre.rota@example.com"), legacy,
			domain.SaveABTAlertRuleRequest{TeamKey: strp("americas")})
		wantAPIError[*apierror.ValidationError](t, err, "to another team that is not an ABT")
	})
	t.Run("a new webhook replaces the URL and clears the last test's result", func(t *testing.T) {
		repo := newFakeABTRepo()
		at := time.Now()
		status := "delivered"
		repo.rules[spaceDraco].LastTestAt, repo.rules[spaceDraco].LastTestStatus = &at, &status
		svc, _ := newABTRules(repo)
		other := strings.Replace(testChatWebhook, "AAAAtest01", "BBBBtest02", 1)
		if _, err := svc.Update(asPerson("cre.rota@example.com"), spaceDraco,
			domain.SaveABTAlertRuleRequest{WebhookURL: strp(other)}); err != nil {
			t.Fatalf("Update: %v", err)
		}
		r := repo.rules[spaceDraco]
		if repo.webhooks[spaceDraco] != other || r.LastTestStatus != nil {
			t.Error("webhook not replaced, or the old URL's test result kept")
		}
		// When it was sent stays, so the two-minute cooldown is not reset.
		if r.LastTestAt == nil || !r.LastTestAt.Equal(at) {
			t.Errorf("last test time = %v, want it kept", r.LastTestAt)
		}
	})
	t.Run("no such space, and a malformed id", func(t *testing.T) {
		svc, _ := newABTRules(newFakeABTRepo())
		_, err := svc.Update(asPerson("portal@example.com"), "aaaaaaaa-0000-0000-0000-00000000ffff",
			domain.SaveABTAlertRuleRequest{Options: opts(domain.ABTAlertOption{Kind: "escalation"})})
		wantAPIError[*apierror.NotFoundError](t, err, "Update unknown")
		_, err = svc.Update(asPerson("portal@example.com"), "not-a-uuid", domain.SaveABTAlertRuleRequest{})
		wantAPIError[*apierror.ValidationError](t, err, "Update malformed id")
	})
}

func TestABTAlertRules_Delete(t *testing.T) {
	repo := newFakeABTRepo()
	svc, _ := newABTRules(repo)
	if err := svc.Delete(asPerson("crehead@example.com"), spaceWeekend); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, ok := repo.rules[spaceWeekend]; ok || repo.actor != "crehead@example.com" {
		t.Error("space not deleted, or the actor not recorded")
	}
	wantAPIError[*apierror.NotFoundError](t, svc.Delete(asPerson("crehead@example.com"), spaceWeekend), "Delete twice")
	wantAPIError[*apierror.ValidationError](t, svc.Delete(asPerson("crehead@example.com"), "not-a-uuid"), "Delete malformed id")
}

func TestABTAlertRules_SendTestCard(t *testing.T) {
	repo := newFakeABTRepo()
	svc, poster := newABTRules(repo)
	now := time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return now }

	resp, err := svc.SendTestCard(asPerson("cre.rota@example.com"), spaceDraco)
	if err != nil || resp.LastTestStatus != "delivered" {
		t.Fatalf("SendTestCard = %+v, %v", resp, err)
	}
	if poster.posts != 1 || poster.webhook != testChatWebhook || !strings.Contains(poster.text, "Draco") {
		t.Errorf("posted %d to the wrong place or text %q", poster.posts, poster.text)
	}
	_, err = svc.SendTestCard(asPerson("cre.rota@example.com"), spaceDraco)
	wantAPIError[*apierror.TooManyRequestsError](t, err, "second test within two minutes")

	// Another URL: the wait is per space and per URL.
	repo.setWebhook(spaceAmerica, strings.Replace(testChatWebhook, "AAAAtest01", "AAAAtest02", 1))
	if _, err := svc.SendTestCard(asPerson("cre.rota@example.com"), spaceAmerica); err != nil {
		t.Fatalf("SendTestCard every ABT: %v", err)
	}
	if !strings.Contains(poster.text, "All ABT teams") {
		t.Errorf("text %q, want it to name All ABT teams", poster.text)
	}

	now = now.Add(3 * time.Minute)
	poster.fail = errors.New("the webhook answered 404")
	resp, err = svc.SendTestCard(asPerson("cre.rota@example.com"), spaceDraco)
	if err != nil || resp.LastTestStatus != "failed" {
		t.Fatalf("a failed post is recorded, not an error: %+v, %v", resp, err)
	}
}

// rotatingPoster saves a new URL for the space while the card is sending.
type rotatingPoster struct {
	fakeChatPoster
	rotate func()
}

func (p *rotatingPoster) Post(ctx context.Context, webhook, text string) error {
	p.rotate()
	return p.fakeChatPoster.Post(ctx, webhook, text)
}

// A test card's result is for the URL it went to: when a new URL is saved
// while it sends, the result is not recorded against the new URL, and the
// two-minute wait still applies.
func TestABTAlertRules_SendTestCardWebhookChangedWhileSending(t *testing.T) {
	repo := newFakeABTRepo()
	svc, _ := newABTRules(repo)
	now := time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return now }
	other := strings.Replace(testChatWebhook, "AAAAtest01", "BBBBtest02", 1)
	poster := &rotatingPoster{rotate: func() {
		if _, err := svc.Update(asPerson("cre.rota@example.com"), spaceDraco,
			domain.SaveABTAlertRuleRequest{WebhookURL: strp(other)}); err != nil {
			t.Fatalf("Update while sending: %v", err)
		}
	}}
	svc.poster = poster

	_, err := svc.SendTestCard(asPerson("cre.rota@example.com"), spaceDraco)
	wantAPIError[*apierror.ConflictError](t, err, "a test whose URL changed while sending")
	if poster.posts != 1 || poster.webhook != testChatWebhook {
		t.Errorf("posted %d times to %q, want once to the URL read before sending", poster.posts, poster.webhook)
	}
	if r := repo.rules[spaceDraco]; r.LastTestStatus != nil {
		t.Errorf("last test status = %q, want none: the new URL was never tested", *r.LastTestStatus)
	}
	now = now.Add(time.Minute)
	_, err = svc.SendTestCard(asPerson("cre.rota@example.com"), spaceDraco)
	wantAPIError[*apierror.TooManyRequestsError](t, err, "a second test within two minutes of the unrecorded one")
}

// A test that outlives the cooldown does not overwrite a newer test's result:
// only the latest claim is recorded.
func TestABTAlertRules_SendTestCardSupersededWhileSending(t *testing.T) {
	repo := newFakeABTRepo()
	svc, _ := newABTRules(repo)
	first := time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC)
	now := first
	svc.now = func() time.Time { return now }
	nested := false
	poster := &rotatingPoster{}
	poster.rotate = func() {
		if nested {
			return
		}
		nested = true
		now = first.Add(3 * time.Minute)
		if resp, err := svc.SendTestCard(asPerson("cre.rota@example.com"), spaceDraco); err != nil ||
			resp.LastTestStatus != caseAlertTestDelivered {
			t.Fatalf("the later test: %+v, %v", resp, err)
		}
		// The earlier test's own post, sent after this, fails: its result
		// must not replace the later one's.
		poster.fail = errors.New("the webhook answered 404")
	}
	svc.poster = poster

	_, err := svc.SendTestCard(asPerson("cre.rota@example.com"), spaceDraco)
	wantAPIError[*apierror.ConflictError](t, err, "a test superseded while sending")
	if poster.posts != 2 {
		t.Fatalf("posted %d cards, want the two tests'", poster.posts)
	}
	r := repo.rules[spaceDraco]
	if r.LastTestAt == nil || !r.LastTestAt.Equal(first.Add(3*time.Minute)) {
		t.Errorf("last test at = %v, want the later test's %v", r.LastTestAt, first.Add(3*time.Minute))
	}
	if r.LastTestStatus == nil || *r.LastTestStatus != caseAlertTestDelivered {
		t.Errorf("last test status = %v, want the later test's result (delivered), not the earlier one's failure",
			r.LastTestStatus)
	}
}

func TestABTAlertRules_Runtime(t *testing.T) {
	repo := newFakeABTRepo()
	// A space left with no URL is never handed out.
	repo.put("aaaaaaaa-0000-0000-0000-000000000009", "vega")
	delete(repo.webhooks, "aaaaaaaa-0000-0000-0000-000000000009")
	svc, _ := newABTRules(repo)

	got, err := svc.Runtime(asService("csm-notification-service"))
	if err != nil {
		t.Fatalf("Runtime: %v", err)
	}
	if len(got.Rules) != 3 {
		t.Fatalf("spaces = %d, want 3 (the one with no URL left out)", len(got.Rules))
	}
	byID := map[string]domain.ABTAlertRuntimeRule{}
	for _, r := range got.Rules {
		if r.WebhookURL != testChatWebhook {
			t.Errorf("space %s: want its URL", r.ID)
		}
		byID[r.ID] = r
	}
	if d := byID[spaceDraco]; d.Name != "Draco" || !slices.Equal(d.Teams, []string{"Draco"}) ||
		!slices.Equal(kindsOf(d.Options), []string{"case_new", "case_wow"}) {
		t.Errorf("Draco space = %+v, want its one ABT by name", d)
	}
	all := byID[spaceAmerica]
	if all.Name != "All ABT teams" || len(all.Teams) != 7 || all.Teams[0] != "Atlas" {
		t.Errorf("every-ABT space = %+v, want every ABT's name", all)
	}

	_, err = svc.Runtime(asPerson("portal@example.com"))
	wantAPIError[*apierror.ForbiddenError](t, err, "a person")
	_, err = svc.Runtime(asService("some-other-client"))
	wantAPIError[*apierror.ForbiddenError](t, err, "a client not on the list")

	// No list at all lets nobody in (Case Alerts' read would let any client).
	open := NewABTAlertRuleService(repo, abtPeople(), alwaysUnrestrictedAccess{}, ABTAlertRuleConfig{})
	_, err = open.Runtime(asService("csm-notification-service"))
	wantAPIError[*apierror.ForbiddenError](t, err, "an empty client list")
}

// A blank team key is refused, never read as every ABT; "" still means every
// ABT and " vega " is Vega.
func TestABTAlertRules_BlankTeamKey(t *testing.T) {
	admin := asPerson("portal@example.com")
	for _, blank := range []string{" ", "\t", "  \n"} {
		repo := newFakeABTRepo()
		svc, _ := newABTRules(repo)
		_, err := svc.Create(admin, domain.SaveABTAlertRuleRequest{
			TeamKey: strp(blank), Options: opts(domain.ABTAlertOption{Kind: "case_new"}), WebhookURL: strp(testChatWebhook),
		})
		wantAPIError[*apierror.ValidationError](t, err, "Create with a blank team")
		_, err = svc.Update(admin, spaceDraco, domain.SaveABTAlertRuleRequest{TeamKey: strp(blank)})
		wantAPIError[*apierror.ValidationError](t, err, "Update with a blank team")
		if len(repo.rules) != 3 || repo.rules[spaceDraco].TeamKey != "draco" {
			t.Errorf("a blank team key %q changed the spaces", blank)
		}
	}
	svc, _ := newABTRules(newFakeABTRepo())
	rule, err := svc.Update(admin, spaceDraco, domain.SaveABTAlertRuleRequest{TeamKey: strp(" vega ")})
	if err != nil || rule.Team == nil || rule.Team.Key != "vega" {
		t.Errorf("Update to \" vega \" = %+v, %v; want Vega", rule, err)
	}
}

// A space whose team stopped being a CRE ABT is kept for a manager to fix,
// but csm-notification-service gets no cards for it.
func TestABTAlertRules_RuntimeLeavesOutAFormerABT(t *testing.T) {
	const legacy = "aaaaaaaa-0000-0000-0000-00000000000a"
	repo := newFakeABTRepo()
	repo.put(legacy, "legacy")
	svc, _ := newABTRules(repo)
	got, err := svc.Runtime(asService("csm-notification-service"))
	if err != nil {
		t.Fatalf("Runtime: %v", err)
	}
	for _, r := range got.Rules {
		if r.ID == legacy {
			t.Errorf("a space for a team that is no longer a CRE ABT was handed out: %+v", r)
		}
	}
	if len(got.Rules) != 3 {
		t.Errorf("runtime spaces = %d, want the other 3", len(got.Rules))
	}
	list, err := svc.List(asPerson("portal@example.com"))
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	listed := false
	for _, r := range list.Rules {
		listed = listed || r.ID == legacy
	}
	if !listed {
		t.Error("the former ABT's space is gone from the list, so nobody can fix it")
	}
}

// chatWebhookFor is a webhook URL for a space id of n characters.
func chatWebhookFor(n int) string {
	return "https://chat.googleapis.com/v1/spaces/" + strings.Repeat("A", n) + "/messages?key=k&token=tok-wxyz"
}

// Every URL the check accepts can be saved: a long space id is cut short in
// the hint, which must fit webhook_hint (64 characters), and the URL is kept
// whole.
func TestABTAlertRules_LongSpaceIDHintFits(t *testing.T) {
	admin := asPerson("portal@example.com")
	for _, n := range []int{48, 49, 50, 54, 64} {
		url := chatWebhookFor(n)
		repo := newFakeABTRepo()
		svc, _ := newABTRules(repo)
		rule, err := svc.Create(admin, domain.SaveABTAlertRuleRequest{
			TeamKey: strp("vega"), Options: opts(domain.ABTAlertOption{Kind: "case_new"}), WebhookURL: strp(url),
		})
		if err != nil {
			t.Fatalf("space id of %d: Create: %v", n, err)
		}
		if got := utf8.RuneCountInString(rule.WebhookHint); got > 64 || !strings.HasSuffix(rule.WebhookHint, " · …wxyz") ||
			!strings.HasPrefix(rule.WebhookHint, "spaces/AAAA") {
			t.Errorf("space id of %d: hint %q (%d characters), want at most 64 ending with the token's tail",
				n, rule.WebhookHint, got)
		}
		if repo.webhooks[rule.ID] != url {
			t.Errorf("space id of %d: the saved URL was changed", n)
		}
		// A new URL with a long space id can replace the saved one.
		if _, err := svc.Update(admin, spaceDraco, domain.SaveABTAlertRuleRequest{WebhookURL: strp(url)}); err != nil {
			t.Fatalf("space id of %d: Update: %v", n, err)
		}
		if repo.webhooks[spaceDraco] != url {
			t.Errorf("space id of %d: the URL was not replaced whole", n)
		}
	}
	fits := "spaces/" + strings.Repeat("A", 49) + " · …wxyz"
	if got := fitABTWebhookHint(fits); got != fits {
		t.Errorf("a hint that fits was changed: %q", got)
	}
}

const spaceNoABT = "aaaaaaaa-0000-0000-0000-00000000000b"

// putNoABT adds a space for cases with no ABT.
func (f *fakeABTRepo) putNoABT(id string) {
	f.put(id, "")
	f.rules[id].NoABT = true
}

// A space may be for cases with no ABT: its own scope, neither a team nor
// every ABT, chosen with noAbt.
func TestABTAlertRules_NoABTCreate(t *testing.T) {
	admin := asPerson("portal@example.com")
	base := func() domain.SaveABTAlertRuleRequest {
		return domain.SaveABTAlertRuleRequest{
			Options: opts(domain.ABTAlertOption{Kind: "case_new"}), WebhookURL: strp(testChatWebhook),
		}
	}
	t.Run("noAbt alone, or with an empty teamKey", func(t *testing.T) {
		for _, team := range []*string{nil, strp("")} {
			repo := newFakeABTRepo()
			svc, _ := newABTRules(repo)
			req := base()
			req.NoABT, req.TeamKey = ptr(true), team
			rule, err := svc.Create(admin, req)
			if err != nil {
				t.Fatalf("Create: %v", err)
			}
			if !rule.NoABT || rule.Team != nil {
				t.Errorf("space = %+v, want noAbt with no team", rule)
			}
			if r := repo.rules[rule.ID]; !r.NoABT || r.TeamKey != "" {
				t.Errorf("saved %+v, want no_abt and no team", r)
			}
			raw, _ := json.Marshal(rule)
			if !strings.Contains(string(raw), `"noAbt":true`) {
				t.Errorf("wire = %s, want noAbt true", raw)
			}
		}
	})
	t.Run("a team space says noAbt false", func(t *testing.T) {
		svc, _ := newABTRules(newFakeABTRepo())
		req := base()
		req.TeamKey, req.NoABT = strp("draco"), ptr(false)
		rule, err := svc.Create(admin, req)
		if err != nil || rule.NoABT || rule.Team == nil || rule.Team.Key != "draco" {
			t.Fatalf("Create = %+v, %v", rule, err)
		}
		raw, _ := json.Marshal(rule)
		if !strings.Contains(string(raw), `"noAbt":false`) {
			t.Errorf("wire = %s, want noAbt false", raw)
		}
	})
	refused := map[string]func(*domain.SaveABTAlertRuleRequest){
		"noAbt with a team":       func(r *domain.SaveABTAlertRuleRequest) { r.NoABT, r.TeamKey = ptr(true), strp("draco") },
		"noAbt with a blank team": func(r *domain.SaveABTAlertRuleRequest) { r.NoABT, r.TeamKey = ptr(true), strp(" ") },
		"noAbt false and no team": func(r *domain.SaveABTAlertRuleRequest) { r.NoABT = ptr(false) },
		"neither":                 func(*domain.SaveABTAlertRuleRequest) {},
	}
	for name, change := range refused {
		t.Run(name, func(t *testing.T) {
			repo := newFakeABTRepo()
			svc, _ := newABTRules(repo)
			req := base()
			change(&req)
			_, err := svc.Create(admin, req)
			wantAPIError[*apierror.ValidationError](t, err, "Create")
			if len(repo.rules) != 3 {
				t.Error("a refused space was saved")
			}
		})
	}
}

// Moving a space to or from no ABT is a scope change, merged under the lock.
func TestABTAlertRules_NoABTUpdate(t *testing.T) {
	lead := asPerson("americas.tl@example.com")
	t.Run("team to no ABT, then back to a team and to every ABT", func(t *testing.T) {
		repo := newFakeABTRepo()
		svc, _ := newABTRules(repo)
		rule, err := svc.Update(lead, spaceDraco, domain.SaveABTAlertRuleRequest{NoABT: ptr(true)})
		if err != nil || !rule.NoABT || rule.Team != nil || repo.rules[spaceDraco].TeamKey != "" {
			t.Fatalf("to no ABT: %+v, %v", rule, err)
		}
		// Other fields keep the scope.
		rule, err = svc.Update(lead, spaceDraco,
			domain.SaveABTAlertRuleRequest{Options: opts(domain.ABTAlertOption{Kind: "escalation"})})
		if err != nil || !rule.NoABT {
			t.Fatalf("options change: %+v, %v", rule, err)
		}
		rule, err = svc.Update(lead, spaceDraco, domain.SaveABTAlertRuleRequest{TeamKey: strp("vega")})
		if err != nil || rule.NoABT || rule.Team == nil || rule.Team.Key != "vega" {
			t.Fatalf("to Vega: %+v, %v", rule, err)
		}
		if err := func() error {
			_, err := svc.Update(lead, spaceDraco, domain.SaveABTAlertRuleRequest{NoABT: ptr(true)})
			return err
		}(); err != nil {
			t.Fatalf("to no ABT again: %v", err)
		}
		rule, err = svc.Update(lead, spaceDraco, domain.SaveABTAlertRuleRequest{TeamKey: strp(""), NoABT: ptr(false)})
		if err != nil || rule.NoABT || rule.Team != nil {
			t.Fatalf("to every ABT: %+v, %v", rule, err)
		}
	})
	t.Run("from no ABT, a team must be a CRE ABT", func(t *testing.T) {
		repo := newFakeABTRepo()
		repo.putNoABT(spaceNoABT)
		svc, _ := newABTRules(repo)
		_, err := svc.Update(lead, spaceNoABT, domain.SaveABTAlertRuleRequest{TeamKey: strp("americas")})
		wantAPIError[*apierror.ValidationError](t, err, "to a team that is not an ABT")
		if !repo.rules[spaceNoABT].NoABT {
			t.Error("a refused change moved the space")
		}
	})
	t.Run("a space whose team is no longer an ABT can move to no ABT", func(t *testing.T) {
		repo := newFakeABTRepo()
		repo.put(spaceNoABT, "legacy")
		svc, _ := newABTRules(repo)
		rule, err := svc.Update(lead, spaceNoABT, domain.SaveABTAlertRuleRequest{NoABT: ptr(true)})
		if err != nil || !rule.NoABT {
			t.Fatalf("Update: %+v, %v", rule, err)
		}
	})
	refused := map[string]domain.SaveABTAlertRuleRequest{
		"noAbt with a team":       {NoABT: ptr(true), TeamKey: strp("vega")},
		"noAbt false alone":       {NoABT: ptr(false)},
		"noAbt false and options": {NoABT: ptr(false), Options: opts(domain.ABTAlertOption{Kind: "escalation"})},
	}
	for name, req := range refused {
		t.Run(name, func(t *testing.T) {
			repo := newFakeABTRepo()
			svc, _ := newABTRules(repo)
			before := *repo.rules[spaceDraco]
			_, err := svc.Update(lead, spaceDraco, req)
			wantAPIError[*apierror.ValidationError](t, err, "Update")
			if got := repo.rules[spaceDraco]; got.TeamKey != before.TeamKey || got.NoABT || repo.actor != "" {
				t.Errorf("a refused change was written: %+v", got)
			}
		})
	}
}

// A no-ABT space is handed out with no teams and noAbt true, not dropped as a
// former ABT's; every-ABT spaces stay every ABT's and do not take it on.
func TestABTAlertRules_NoABTRuntime(t *testing.T) {
	repo := newFakeABTRepo()
	repo.putNoABT(spaceNoABT)
	svc, _ := newABTRules(repo)
	got, err := svc.Runtime(asService("csm-notification-service"))
	if err != nil {
		t.Fatalf("Runtime: %v", err)
	}
	byID := map[string]domain.ABTAlertRuntimeRule{}
	for _, r := range got.Rules {
		byID[r.ID] = r
	}
	n, ok := byID[spaceNoABT]
	if !ok {
		t.Fatalf("the no-ABT space is missing from %+v", got.Rules)
	}
	if !n.NoABT || n.Teams == nil || len(n.Teams) != 0 || n.Name != "No ABT assigned" || n.WebhookURL != testChatWebhook {
		t.Errorf("no-ABT space = %+v", n)
	}
	raw, _ := json.Marshal(n)
	if !strings.Contains(string(raw), `"teams":[]`) || !strings.Contains(string(raw), `"noAbt":true`) {
		t.Errorf("wire = %s, want teams [] and noAbt true", raw)
	}
	if all := byID[spaceAmerica]; all.NoABT || len(all.Teams) != 7 {
		t.Errorf("every-ABT space = %+v, want every ABT and noAbt false", all)
	}
	if d := byID[spaceDraco]; d.NoABT {
		t.Errorf("Draco space = %+v, want noAbt false", d)
	}

	// With no CRE ABT at all, the no-ABT space is still handed out.
	for _, k := range testABTs {
		repo.retired[k] = true
	}
	got, err = svc.Runtime(asService("csm-notification-service"))
	if err != nil {
		t.Fatalf("Runtime: %v", err)
	}
	if len(got.Rules) != 1 || got.Rules[0].ID != spaceNoABT {
		t.Errorf("runtime with no ABTs = %+v, want only the no-ABT space", got.Rules)
	}
}

// The test card names a no-ABT space as such.
func TestABTAlertRules_NoABTTestCard(t *testing.T) {
	repo := newFakeABTRepo()
	repo.putNoABT(spaceNoABT)
	svc, poster := newABTRules(repo)
	if _, err := svc.SendTestCard(asPerson("americas.tl@example.com"), spaceNoABT); err != nil {
		t.Fatalf("SendTestCard: %v", err)
	}
	if !strings.Contains(poster.text, "No ABT assigned") {
		t.Errorf("text %q, want it to name No ABT assigned", poster.text)
	}
	list, err := svc.List(asPerson("americas.tl@example.com"))
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	i := slices.IndexFunc(list.Rules, func(r domain.ABTAlertRule) bool { return r.ID == spaceNoABT })
	if i < 0 {
		t.Fatalf("the no-ABT space is not listed: %+v", list.Rules)
	}
	if r := list.Rules[i]; !r.NoABT || r.Team != nil || !r.CanEdit {
		t.Errorf("listed no-ABT space = %+v, want noAbt, no team and editable", r)
	}
}

// A change made from a stale copy of the space (expectedUpdatedOn older than
// the saved space) is refused with nothing written; a current one, or none,
// is saved.
func TestABTAlertRules_UpdateExpectedUpdatedOn(t *testing.T) {
	repo := newFakeABTRepo()
	svc, _ := newABTRules(repo)
	ctx := asPerson("cre.rota@example.com")
	opened := time.Date(2026, 11, 18, 10, 0, 0, 123456000, time.UTC)
	repo.rules[spaceDraco].UpdatedOn = opened

	// Someone else saves first, from the same copy.
	saved, err := svc.Update(ctx, spaceDraco, domain.SaveABTAlertRuleRequest{
		Options: opts(domain.ABTAlertOption{Kind: "escalation"}), ExpectedUpdatedOn: &opened})
	if err != nil {
		t.Fatalf("an edit from the current copy: %v", err)
	}
	if saved.UpdatedOn.Equal(opened) {
		t.Fatal("the fake did not move updatedOn")
	}

	repo.actor = ""
	before := *repo.rules[spaceDraco]
	_, err = svc.Update(asPerson("crehead@example.com"), spaceDraco, domain.SaveABTAlertRuleRequest{
		Options: opts(domain.ABTAlertOption{Kind: "case_new"}), WebhookURL: strp(strings.Replace(testChatWebhook,
			"AAAAtest01", "CCCCtest03", 1)), ExpectedUpdatedOn: &opened})
	wantAPIError[*apierror.ConflictError](t, err, "an edit from a stale copy")
	if !strings.Contains(err.Error(), "changed by someone else") {
		t.Errorf("message = %q", err.Error())
	}
	after := repo.rules[spaceDraco]
	if repo.actor != "" || !after.UpdatedOn.Equal(before.UpdatedOn) || !slices.Equal(kindsOf(after.Options), []string{"escalation"}) ||
		repo.webhooks[spaceDraco] != testChatWebhook {
		t.Errorf("a refused edit wrote something: %+v, webhook changed %v", after, repo.webhooks[spaceDraco] != testChatWebhook)
	}

	// Without expectedUpdatedOn the change is merged, as before.
	if _, err := svc.Update(ctx, spaceDraco, domain.SaveABTAlertRuleRequest{
		Options: opts(domain.ABTAlertOption{Kind: "case_new"})}); err != nil {
		t.Fatalf("an edit without expectedUpdatedOn: %v", err)
	}
	// The same instant in another zone is the same updatedOn.
	cur := repo.rules[spaceDraco].UpdatedOn.In(time.FixedZone("IST", 5*3600+1800))
	if _, err := svc.Update(ctx, spaceDraco, domain.SaveABTAlertRuleRequest{
		Options: opts(domain.ABTAlertOption{Kind: "case_wow"}), ExpectedUpdatedOn: &cur}); err != nil {
		t.Fatalf("an edit from the current copy, in another zone: %v", err)
	}
}

// The two-minute wait is per URL too: another space saved with the same URL,
// or the space removed and added again, gets no test card within it.
func TestABTAlertRules_SendTestCardWaitsPerURL(t *testing.T) {
	repo := newFakeABTRepo()
	svc, poster := newABTRules(repo)
	now := time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return now }
	if _, err := svc.SendTestCard(asPerson("cre.rota@example.com"), spaceDraco); err != nil {
		t.Fatalf("first test: %v", err)
	}
	// spaceAmerica has the same URL (newFakeABTRepo saves one for every space).
	_, err := svc.SendTestCard(asPerson("cre.rota@example.com"), spaceAmerica)
	wantAPIError[*apierror.TooManyRequestsError](t, err, "another space with the same URL")
	// Removed and added again: a new space, the same URL.
	delete(repo.rules, spaceDraco)
	repo.put(spaceDraco, "draco")
	_, err = svc.SendTestCard(asPerson("cre.rota@example.com"), spaceDraco)
	wantAPIError[*apierror.TooManyRequestsError](t, err, "the space added again")
	if poster.posts != 1 {
		t.Errorf("posts = %d, want 1: one card per URL in two minutes", poster.posts)
	}
	now = now.Add(2 * time.Minute)
	if _, err := svc.SendTestCard(asPerson("cre.rota@example.com"), spaceAmerica); err != nil {
		t.Errorf("after two minutes: %v, want the test sent", err)
	}
}
