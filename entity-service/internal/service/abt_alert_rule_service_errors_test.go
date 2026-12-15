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
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

var errABTRepoDown = errors.New("abt repo down")

// failingABTRepo is fakeABTRepo with chosen methods failing (fail) or, for the
// writes, finding no row (gone), as when another request deleted the space
// between the service's read and its write.
type failingABTRepo struct {
	*fakeABTRepo
	fail map[string]bool
	gone map[string]bool
	// noTeams makes ABTTeams answer an empty list.
	noTeams bool
	// beforeUpdate runs inside UpdateRule before the change is merged, as a
	// concurrent change that committed first would.
	beforeUpdate func()
	// afterRead runs once, after the first read of a space (GetRule or
	// Webhook), as a change committed between two reads would.
	afterRead func()
	// afterTeams runs once, after the first read of the ABTs, as a sync
	// reclassifying a team before the write would.
	afterTeams func()
}

func (f *failingABTRepo) readDone() {
	if f.afterRead != nil {
		run := f.afterRead
		f.afterRead = nil
		run()
	}
}

func newFailingABTRepo(fail ...string) *failingABTRepo {
	f := &failingABTRepo{fakeABTRepo: newFakeABTRepo(), fail: map[string]bool{}, gone: map[string]bool{}}
	for _, m := range fail {
		f.fail[m] = true
	}
	return f
}

func (f *failingABTRepo) ABTTeams(ctx context.Context) ([]domain.ABTAlertTeam, error) {
	if f.fail["ABTTeams"] {
		return nil, errABTRepoDown
	}
	if f.noTeams {
		return nil, nil
	}
	if run := f.afterTeams; run != nil {
		f.afterTeams = nil
		defer run()
	}
	return f.fakeABTRepo.ABTTeams(ctx)
}

func (f *failingABTRepo) AmericasTeamKeys(ctx context.Context) ([]string, error) {
	if f.fail["AmericasTeamKeys"] {
		return nil, errABTRepoDown
	}
	return f.fakeABTRepo.AmericasTeamKeys(ctx)
}

func (f *failingABTRepo) ListRules(ctx context.Context) ([]repository.ABTAlertRuleRow, error) {
	if f.fail["ListRules"] {
		return nil, errABTRepoDown
	}
	return f.fakeABTRepo.ListRules(ctx)
}

func (f *failingABTRepo) GetRule(ctx context.Context, id string) (*repository.ABTAlertRuleRow, error) {
	if f.fail["GetRule"] {
		return nil, errABTRepoDown
	}
	defer f.readDone()
	return f.fakeABTRepo.GetRule(ctx, id)
}

func (f *failingABTRepo) CreateRule(
	ctx context.Context, actor string, w repository.ABTAlertRuleWrite, url, hint string,
) (repository.ABTAlertRuleRow, error) {
	if f.fail["CreateRule"] {
		return repository.ABTAlertRuleRow{}, errABTRepoDown
	}
	row, err := f.fakeABTRepo.CreateRule(ctx, actor, w, url, hint)
	if f.fail["GetRuleAfterWrite"] {
		f.fail["GetRule"] = true
	}
	return row, err
}

func (f *failingABTRepo) UpdateRule(
	ctx context.Context, actor, id string, change repository.ABTAlertRuleChange, url, hint string,
) (*repository.ABTAlertRuleRow, error) {
	if f.fail["UpdateRule"] {
		return nil, errABTRepoDown
	}
	if f.gone["UpdateRule"] {
		return nil, nil
	}
	if f.beforeUpdate != nil {
		f.beforeUpdate()
	}
	if f.fail["GetRuleAfterWrite"] {
		defer func() { f.fail["GetRule"] = true }()
	}
	if _, ok := f.rules[id]; !ok {
		return nil, nil
	}
	// The ABTs as this repository reads them, failing or empty when set so.
	abts, err := f.ABTTeams(ctx)
	if err != nil {
		return nil, err
	}
	return f.updateRule(actor, id, change, url, hint, abts)
}

func (f *failingABTRepo) DeleteRule(ctx context.Context, actor, id string, check repository.ABTAlertRuleCheck) (bool, error) {
	if f.fail["DeleteRule"] {
		return false, errABTRepoDown
	}
	if f.gone["DeleteRule"] {
		return false, nil
	}
	return f.fakeABTRepo.DeleteRule(ctx, actor, id, check)
}

func (f *failingABTRepo) Webhook(ctx context.Context, id string) (repository.ABTAlertWebhook, error) {
	if f.fail["Webhook"] {
		return repository.ABTAlertWebhook{}, errABTRepoDown
	}
	defer f.readDone()
	return f.fakeABTRepo.Webhook(ctx, id)
}

func (f *failingABTRepo) RuntimeSnapshot(ctx context.Context) (repository.ABTAlertRuntimeSnapshot, error) {
	if f.fail["RuntimeSnapshot"] {
		return repository.ABTAlertRuntimeSnapshot{}, errABTRepoDown
	}
	snap, err := f.fakeABTRepo.RuntimeSnapshot(ctx)
	if f.noTeams {
		snap.Teams = nil
	}
	return snap, err
}

func (f *failingABTRepo) ClaimTest(
	ctx context.Context, actor, id string, setAt time.Time, urlHash []byte, at, notBefore time.Time,
) (repository.ABTTestClaim, error) {
	if f.fail["ClaimTest"] {
		return 0, errABTRepoDown
	}
	if f.gone["ClaimTest"] {
		return repository.ABTTestTooSoon, nil
	}
	return f.fakeABTRepo.ClaimTest(ctx, actor, id, setAt, urlHash, at, notBefore)
}

func (f *failingABTRepo) RecordTest(
	ctx context.Context, actor, id string, setAt time.Time, status string, at time.Time,
) (bool, error) {
	if f.fail["RecordTest"] {
		return false, errABTRepoDown
	}
	return f.fakeABTRepo.RecordTest(ctx, actor, id, setAt, status, at)
}

// failingPeople fails the caller lookup.
type failingPeople struct{ *stubPagingRepo }

func (failingPeople) CallerAuthority(context.Context, string) (repository.PagingCaller, error) {
	return repository.PagingCaller{}, errABTRepoDown
}

func newFailingABTRules(repo *failingABTRepo) (*abtAlertRuleService, *fakeChatPoster) {
	svc := NewABTAlertRuleService(repo, abtPeople(), alwaysUnrestrictedAccess{}, ABTAlertRuleConfig{
		AdminRoles: []string{"cs_admin"}, RuntimeClientIDs: []string{"csm-notification-service"},
	}).(*abtAlertRuleService)
	poster := &fakeChatPoster{}
	svc.poster = poster
	return svc, poster
}

func wantRepoDown(t *testing.T, err error, what string) {
	t.Helper()
	if !errors.Is(err, errABTRepoDown) {
		t.Errorf("%s: err = %v, want the repository's error passed up", what, err)
	}
}

// A failed read while deciding who is asking refuses nothing by mistake and
// grants nothing by mistake: the error is passed up (a 500), never read as
// "may not manage" (an empty list) or "may manage".
func TestABTAlertRules_WhoIsAskingReadFails(t *testing.T) {
	cases := []struct {
		name, who, fail string
	}{
		{"the ABT list, for a Team lead", "draco.lead@example.com", "ABTTeams"},
		{"the Americas team, for its Team lead", "americas.tl@example.com", "AmericasTeamKeys"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, _ := newFailingABTRules(newFailingABTRepo(tc.fail))
			_, err := svc.List(asPerson(tc.who))
			wantRepoDown(t, err, "List")
			wantRepoDown(t, svc.Delete(asPerson(tc.who), spaceDraco), "Delete")
		})
	}
	t.Run("the caller's roles", func(t *testing.T) {
		svc := NewABTAlertRuleService(newFakeABTRepo(), failingPeople{abtPeople()}, alwaysUnrestrictedAccess{},
			ABTAlertRuleConfig{})
		_, err := svc.List(asPerson("cre.rota@example.com"))
		wantRepoDown(t, err, "List")
	})
	t.Run("an admin role skips the lookups", func(t *testing.T) {
		svc := NewABTAlertRuleService(newFakeABTRepo(), failingPeople{abtPeople()}, alwaysUnrestrictedAccess{},
			ABTAlertRuleConfig{AdminRoles: []string{"cs_admin"}})
		if resp, err := svc.List(asPerson("someone@example.com", "cs_admin")); err != nil || !resp.CanView {
			t.Errorf("List = %+v, %v; want the spaces", resp, err)
		}
	})
}

func TestABTAlertRules_RepositoryErrorsPassUp(t *testing.T) {
	admin := asPerson("portal@example.com")
	create := domain.SaveABTAlertRuleRequest{
		TeamKey: strp("draco"), Options: opts(domain.ABTAlertOption{Kind: "case_new"}), WebhookURL: strp(testChatWebhook),
	}
	change := domain.SaveABTAlertRuleRequest{Options: opts(domain.ABTAlertOption{Kind: "escalation"})}
	cases := []struct {
		fail string
		call func(*abtAlertRuleService) error
	}{
		{"ABTTeams", func(s *abtAlertRuleService) error { _, err := s.List(admin); return err }},
		{"ListRules", func(s *abtAlertRuleService) error { _, err := s.List(admin); return err }},
		{"ABTTeams", func(s *abtAlertRuleService) error { _, err := s.Create(admin, create); return err }},
		{"CreateRule", func(s *abtAlertRuleService) error { _, err := s.Create(admin, create); return err }},
		{"ABTTeams", func(s *abtAlertRuleService) error { _, err := s.Update(admin, spaceDraco, change); return err }},
		{"UpdateRule", func(s *abtAlertRuleService) error { _, err := s.Update(admin, spaceDraco, change); return err }},
		{"DeleteRule", func(s *abtAlertRuleService) error { return s.Delete(admin, spaceDraco) }},
		{"Webhook", func(s *abtAlertRuleService) error { _, err := s.SendTestCard(admin, spaceDraco); return err }},
		{"ClaimTest", func(s *abtAlertRuleService) error { _, err := s.SendTestCard(admin, spaceDraco); return err }},
		{"RecordTest", func(s *abtAlertRuleService) error { _, err := s.SendTestCard(admin, spaceDraco); return err }},
		{"RuntimeSnapshot", func(s *abtAlertRuleService) error {
			_, err := s.Runtime(asService("csm-notification-service"))
			return err
		}},
	}
	for _, tc := range cases {
		svc, _ := newFailingABTRules(newFailingABTRepo(tc.fail))
		wantRepoDown(t, tc.call(svc), tc.fail)
	}
	// Delete reads nothing first: the delete itself tells whether the space was there.
	svc, _ := newFailingABTRules(newFailingABTRepo("GetRule"))
	if err := svc.Delete(admin, spaceDraco); err != nil {
		t.Errorf("Delete with GetRule failing: %v, want it not read first", err)
	}
}

// A space deleted by someone else between the service's read and its write is
// a 404, not a success.
func TestABTAlertRules_SpaceGoneBeforeTheWrite(t *testing.T) {
	admin := asPerson("portal@example.com")
	repo := newFailingABTRepo()
	repo.gone["UpdateRule"], repo.gone["DeleteRule"] = true, true
	svc, _ := newFailingABTRules(repo)
	_, err := svc.Update(admin, spaceDraco, domain.SaveABTAlertRuleRequest{Options: opts(domain.ABTAlertOption{Kind: "escalation"})})
	wantAPIError[*apierror.NotFoundError](t, err, "Update")
	wantAPIError[*apierror.NotFoundError](t, svc.Delete(admin, spaceDraco), "Delete")
}

func TestABTAlertRules_UpdateRefusesABadWebhook(t *testing.T) {
	repo := newFakeABTRepo()
	svc, _ := newABTRules(repo)
	_, err := svc.Update(asPerson("portal@example.com"), spaceDraco,
		domain.SaveABTAlertRuleRequest{WebhookURL: strp("https://example.com/v1/spaces/X/messages")})
	wantAPIError[*apierror.ValidationError](t, err, "Update")
	if repo.webhooks[spaceDraco] != testChatWebhook {
		t.Error("a refused URL replaced the saved one")
	}
}

func TestABTAlertRules_SendTestCardRefusals(t *testing.T) {
	admin := asPerson("portal@example.com")
	t.Run("a caller who may not manage the spaces", func(t *testing.T) {
		svc, poster := newABTRules(newFakeABTRepo())
		_, err := svc.SendTestCard(asPerson("draco.eng@example.com"), spaceDraco)
		wantAPIError[*apierror.ForbiddenError](t, err, "SendTestCard")
		if poster.posts != 0 {
			t.Error("posted for a refused caller")
		}
	})
	t.Run("no such space", func(t *testing.T) {
		svc, _ := newABTRules(newFakeABTRepo())
		_, err := svc.SendTestCard(admin, "aaaaaaaa-0000-0000-0000-00000000ffff")
		wantAPIError[*apierror.NotFoundError](t, err, "SendTestCard")
	})
	t.Run("no webhook saved", func(t *testing.T) {
		repo := newFakeABTRepo()
		delete(repo.webhooks, spaceDraco)
		svc, poster := newABTRules(repo)
		_, err := svc.SendTestCard(admin, spaceDraco)
		wantAPIError[*apierror.ConflictError](t, err, "SendTestCard")
		if poster.posts != 0 {
			t.Error("posted with no webhook")
		}
	})
	t.Run("another click claimed the test first", func(t *testing.T) {
		repo := newFailingABTRepo()
		repo.gone["ClaimTest"] = true
		svc, poster := newFailingABTRules(repo)
		_, err := svc.SendTestCard(admin, spaceDraco)
		wantAPIError[*apierror.TooManyRequestsError](t, err, "SendTestCard")
		if poster.posts != 0 {
			t.Error("posted after losing the claim")
		}
	})
}

// The list shows who set the webhook and the last test's result, and an
// empty ABT list is [] on the wire, not null.
func TestABTAlertRules_ListFields(t *testing.T) {
	repo := newFailingABTRepo()
	repo.noTeams = true
	by, status := "cre.rota@example.com", "failed"
	repo.rules[spaceDraco].WebhookSetBy, repo.rules[spaceDraco].LastTestStatus = &by, &status
	svc, _ := newFailingABTRules(repo)
	resp, err := svc.List(asPerson("portal@example.com"))
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if resp.ABTTeams == nil || len(resp.ABTTeams) != 0 {
		t.Errorf("abtTeams = %#v, want an empty, non-nil list", resp.ABTTeams)
	}
	i := slices.IndexFunc(resp.Rules, func(r domain.ABTAlertRule) bool { return r.ID == spaceDraco })
	if i < 0 {
		t.Fatalf("rules = %+v, want Draco's space listed", resp.Rules)
	}
	if r := resp.Rules[i]; r.WebhookSetBy != by || r.LastTestStatus != status || !r.HasWebhook {
		t.Errorf("Draco space = %+v, want who set the webhook and the last test's result", r)
	}
}

// With no ABTs, an every-ABT space matches no team and Draco is no longer
// one, so the runtime read hands out nothing rather than a space with an
// empty team list.
func TestABTAlertRules_RuntimeWithNoABTs(t *testing.T) {
	repo := newFailingABTRepo()
	repo.noTeams = true
	svc, _ := newFailingABTRules(repo)
	got, err := svc.Runtime(asService("csm-notification-service"))
	if err != nil {
		t.Fatalf("Runtime: %v", err)
	}
	if got.Rules == nil || len(got.Rules) != 0 {
		t.Errorf("rules = %+v, want an empty list", got.Rules)
	}
}

func TestABTAlertRules_RuntimeRefusesACustomer(t *testing.T) {
	svc := NewABTAlertRuleService(newFakeABTRepo(), abtPeople(), customerAccess{},
		ABTAlertRuleConfig{RuntimeClientIDs: []string{"csm-notification-service"}})
	if _, err := svc.Runtime(asPerson("customer@example.com")); err == nil {
		t.Fatal("a customer read the runtime spaces")
	}
}

// A write that committed is reported as saved, even when a later read would
// fail: the client must not retry and make a second space.
func TestABTAlertRules_SavedWriteNotReadAgain(t *testing.T) {
	admin := asPerson("portal@example.com")
	repo := newFailingABTRepo("GetRuleAfterWrite")
	svc, _ := newFailingABTRules(repo)
	rule, err := svc.Create(admin, domain.SaveABTAlertRuleRequest{
		TeamKey: strp("vega"), Options: opts(domain.ABTAlertOption{Kind: "case_new"}), WebhookURL: strp(testChatWebhook),
	})
	if err != nil || rule.ID == "" || rule.Team == nil || rule.Team.Key != "vega" || !rule.CanEdit {
		t.Fatalf("Create = %+v, %v; want the saved space", rule, err)
	}
	if len(repo.rules) != 4 {
		t.Errorf("spaces = %d, want 4", len(repo.rules))
	}

	repo = newFailingABTRepo("GetRuleAfterWrite")
	svc, _ = newFailingABTRules(repo)
	rule, err = svc.Update(admin, spaceDraco, domain.SaveABTAlertRuleRequest{
		Options: opts(domain.ABTAlertOption{Kind: "escalation"})})
	if err != nil || len(rule.Options) != 1 || rule.Options[0].Kind != "escalation" {
		t.Fatalf("Update = %+v, %v; want the saved space", rule, err)
	}
}

// A change that leaves a field out keeps that field as it is when the change
// is written, not as it was when the request began.
func TestABTAlertRules_UpdateMergesWithTheSavedSpace(t *testing.T) {
	admin := asPerson("portal@example.com")
	t.Run("options only keeps a team another change just set", func(t *testing.T) {
		repo := newFailingABTRepo()
		repo.beforeUpdate = func() { repo.setTeam(repo.rules[spaceDraco], "vega") }
		svc, _ := newFailingABTRules(repo)
		rule, err := svc.Update(admin, spaceDraco, domain.SaveABTAlertRuleRequest{
			Options: opts(domain.ABTAlertOption{Kind: "escalation"})})
		if err != nil {
			t.Fatalf("Update: %v", err)
		}
		if got := repo.rules[spaceDraco]; got.TeamKey != "vega" || len(got.Options) != 1 || rule.Team.Key != "vega" {
			t.Errorf("space = %+v, want Vega (the other change) with the new options", got)
		}
	})
	t.Run("a team only keeps options another change just set", func(t *testing.T) {
		repo := newFailingABTRepo()
		repo.beforeUpdate = func() {
			repo.rules[spaceDraco].Options = []domain.ABTAlertOption{{Kind: "escalation"}}
		}
		svc, _ := newFailingABTRules(repo)
		if _, err := svc.Update(admin, spaceDraco, domain.SaveABTAlertRuleRequest{TeamKey: strp("")}); err != nil {
			t.Fatalf("Update: %v", err)
		}
		if got := repo.rules[spaceDraco]; got.TeamKey != "" || len(got.Options) != 1 || got.Options[0].Kind != "escalation" {
			t.Errorf("space = %+v, want every ABT with the other change's options", got)
		}
	})
	t.Run("a team that stopped being an ABT while the change waited is refused", func(t *testing.T) {
		repo := newFailingABTRepo()
		// Vega is reclassified by a change that commits while this one
		// waits for the space's lock.
		repo.beforeUpdate = func() { repo.retired["vega"] = true }
		svc, _ := newFailingABTRules(repo)
		_, err := svc.Update(admin, spaceDraco, domain.SaveABTAlertRuleRequest{TeamKey: strp("vega")})
		wantAPIError[*apierror.ValidationError](t, err, "Update to a team no longer an ABT")
		if got := repo.rules[spaceDraco]; got.TeamKey != "draco" {
			t.Errorf("space moved to %q, want it left on Draco", got.TeamKey)
		}
	})
	t.Run("the team is re-checked only when it differs from the saved one", func(t *testing.T) {
		repo := newFailingABTRepo()
		repo.put("aaaaaaaa-0000-0000-0000-00000000000a", "vega")
		// Another change moved the space to a team that is no longer an ABT.
		repo.beforeUpdate = func() { repo.setTeam(repo.rules["aaaaaaaa-0000-0000-0000-00000000000a"], "legacy") }
		svc, _ := newFailingABTRules(repo)
		if _, err := svc.Update(admin, "aaaaaaaa-0000-0000-0000-00000000000a",
			domain.SaveABTAlertRuleRequest{TeamKey: strp("legacy")}); err != nil {
			t.Errorf("re-saving the saved team: %v", err)
		}
	})
}

// The runtime read takes the spaces, their URLs and the ABTs from one
// snapshot, never from separate reads that a change could fall between.
func TestABTAlertRules_RuntimeReadsOneSnapshot(t *testing.T) {
	repo := newFailingABTRepo("ListRules", "Webhook", "ABTTeams")
	svc, _ := newFailingABTRules(repo)
	got, err := svc.Runtime(asService("csm-notification-service"))
	if err != nil || len(got.Rules) != 3 {
		t.Fatalf("Runtime = %+v, %v; want the 3 spaces from the snapshot", got, err)
	}
}

// A test card names the ABT of the same revision of the space as the URL it
// goes to. A change of both after the read sends nothing: the claim finds a
// newer URL, so no card goes to the replaced one and no cooldown starts; a
// retry sends the new ABT's name to the new URL.
func TestABTAlertRules_SendTestCardOneRevision(t *testing.T) {
	repo := newFailingABTRepo()
	svc, poster := newFailingABTRules(repo)
	other := strings.Replace(testChatWebhook, "AAAAtest01", "BBBBtest02", 1)
	status := caseAlertTestFailed
	repo.rules[spaceDraco].LastTestStatus = &status
	repo.afterRead = func() {
		repo.setTeam(repo.rules[spaceDraco], "vega")
		repo.setWebhook(spaceDraco, other)
	}
	_, err := svc.SendTestCard(asPerson("cre.rota@example.com"), spaceDraco)
	wantAPIError[*apierror.ConflictError](t, err, "a test whose URL changed after it was read")
	if poster.posts != 0 {
		t.Fatalf("posted %d cards to %q, want none: the URL read was replaced", poster.posts, poster.webhook)
	}
	if r := repo.rules[spaceDraco]; r.LastTestAt != nil || r.LastTestStatus == nil || *r.LastTestStatus != status {
		t.Errorf("last test %v at %v, want both untouched by a refused claim", r.LastTestStatus, r.LastTestAt)
	}
	if _, err := svc.SendTestCard(asPerson("cre.rota@example.com"), spaceDraco); err != nil {
		t.Fatalf("retry: %v; want sent, no cooldown from the refused claim", err)
	}
	if poster.posts != 1 || poster.webhook != other || !strings.Contains(poster.text, "Vega") {
		t.Errorf("retry posted %d to the new URL %v with text %q, want one card naming Vega",
			poster.posts, poster.webhook == other, poster.text)
	}
}

// A claim clears the last result while the card sends: it described an
// earlier attempt, not this one.
func TestABTAlertRules_SendTestCardClaimClearsTheLastResult(t *testing.T) {
	repo := newFakeABTRepo()
	svc, _ := newABTRules(repo)
	status := caseAlertTestDelivered
	repo.rules[spaceDraco].LastTestStatus = &status
	var during *string
	svc.poster = &rotatingPoster{rotate: func() { during = repo.rules[spaceDraco].LastTestStatus }}
	if _, err := svc.SendTestCard(asPerson("cre.rota@example.com"), spaceDraco); err != nil {
		t.Fatalf("SendTestCard: %v", err)
	}
	if during != nil {
		t.Errorf("last test status while sending = %q, want none", *during)
	}
}

// A team that a sync reclassifies after the service read the ABTs is refused
// by the write's own check, for a create and for a change of team, with the
// same 400 the service gives; nothing is saved.
func TestABTAlertRules_TeamReclassifiedBeforeTheWrite(t *testing.T) {
	admin := asPerson("portal@example.com")
	t.Run("create", func(t *testing.T) {
		repo := newFailingABTRepo()
		repo.afterTeams = func() { repo.retired["vega"] = true }
		svc, _ := newFailingABTRules(repo)
		_, err := svc.Create(admin, domain.SaveABTAlertRuleRequest{
			TeamKey: strp("vega"), Options: opts(domain.ABTAlertOption{Kind: "case_new"}), WebhookURL: strp(testChatWebhook),
		})
		wantAPIError[*apierror.ValidationError](t, err, "Create")
		if len(repo.rules) != 3 {
			t.Errorf("spaces = %d, want 3: nothing saved", len(repo.rules))
		}
	})
	t.Run("change of team", func(t *testing.T) {
		repo := newFailingABTRepo()
		repo.afterTeams = func() { repo.retired["vega"] = true }
		svc, _ := newFailingABTRules(repo)
		_, err := svc.Update(admin, spaceDraco, domain.SaveABTAlertRuleRequest{TeamKey: strp("vega")})
		wantAPIError[*apierror.ValidationError](t, err, "Update")
		if got := repo.rules[spaceDraco].TeamKey; got != "draco" {
			t.Errorf("team = %q, want Draco kept", got)
		}
	})
	t.Run("an unchanged team stays editable", func(t *testing.T) {
		repo := newFailingABTRepo()
		repo.afterTeams = func() { repo.retired["draco"] = true }
		svc, _ := newFailingABTRules(repo)
		if _, err := svc.Update(admin, spaceDraco, domain.SaveABTAlertRuleRequest{
			TeamKey: strp("draco"), Options: opts(domain.ABTAlertOption{Kind: "escalation"}),
		}); err != nil {
			t.Errorf("Update keeping Draco: %v", err)
		}
	})
}
