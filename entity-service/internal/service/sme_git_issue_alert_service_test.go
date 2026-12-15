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
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/auth"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

const smeLeadUser = "3f1c2b3a-1111-4c2d-9e8f-000000000001"

type fakeSMERepo struct {
	team      domain.SMEGitIssueTeam
	upserted  []string
	settings  domain.SMEGitIssueSettings
	deleteHit bool
	created   *domain.CreateSMEGitIssueTeamRequest
	updated   []*string // name, repository of the last UpdateTeam
	teamErr   error     // CreateTeam / UpdateTeam answer it
}

func (f *fakeSMERepo) CreateTeam(_ context.Context, _ string, req domain.CreateSMEGitIssueTeamRequest) error {
	if f.teamErr != nil {
		return f.teamErr
	}
	f.created = &req
	f.team = domain.SMEGitIssueTeam{Key: req.Key, Name: req.Name, Repository: req.Repository,
		Products: []string{}, Leads: []domain.SMEGitIssueLead{}, Members: []domain.SMEGitIssueMember{}}
	return nil
}
func (f *fakeSMERepo) UpdateTeam(_ context.Context, _, key string, name, repo *string) error {
	if f.teamErr != nil {
		return f.teamErr
	}
	if !strings.EqualFold(key, f.team.Key) {
		return &apierror.NotFoundError{Msg: "no team"}
	}
	f.updated = []*string{name, repo}
	if name != nil {
		f.team.Name = *name
	}
	if repo != nil {
		f.team.Repository = *repo
	}
	return nil
}
func (f *fakeSMERepo) UpsertMember(_ context.Context, _, key, userID string) error {
	if !strings.EqualFold(key, f.team.Key) {
		return &apierror.NotFoundError{Msg: "no team"}
	}
	for _, m := range f.team.Members {
		if m.UserID == userID {
			return nil
		}
	}
	f.team.Members = append(f.team.Members, domain.SMEGitIssueMember{UserID: userID})
	return nil
}
func (f *fakeSMERepo) DeleteMember(_ context.Context, _, key, userID string) (bool, bool, error) {
	if !strings.EqualFold(key, f.team.Key) {
		return false, false, nil
	}
	for _, l := range f.team.Leads {
		if l.UserID == userID {
			return false, true, nil
		}
	}
	for i, m := range f.team.Members {
		if m.UserID == userID {
			f.team.Members = append(f.team.Members[:i], f.team.Members[i+1:]...)
			return true, false, nil
		}
	}
	return false, false, nil
}

func (f *fakeSMERepo) ListTeams(context.Context) ([]domain.SMEGitIssueTeam, error) {
	return []domain.SMEGitIssueTeam{f.team}, nil
}
func (f *fakeSMERepo) GetTeam(_ context.Context, key string) (domain.SMEGitIssueTeam, error) {
	if !strings.EqualFold(key, f.team.Key) {
		return domain.SMEGitIssueTeam{}, &apierror.NotFoundError{Msg: "no team"}
	}
	return f.team, nil
}
func (f *fakeSMERepo) UpsertLead(_ context.Context, _, _, _ string, products []string) error {
	f.upserted = products
	return nil
}
func (f *fakeSMERepo) DeleteLead(context.Context, string, string) (bool, error) {
	return f.deleteHit, nil
}
func (f *fakeSMERepo) GetSettings(context.Context) (domain.SMEGitIssueSettings, error) {
	return f.settings, nil
}
func (f *fakeSMERepo) UpdateSettings(_ context.Context, actor string, s domain.SMEGitIssueSettings, expected *time.Time) (domain.SMEGitIssueSettings, bool, error) {
	if expected != nil {
		stored, _ := time.Parse(time.RFC3339Nano, f.settings.UpdatedOn)
		if !stored.Equal(*expected) {
			return f.settings, true, nil
		}
	}
	s.UpdatedBy = actor
	// As the repository's COALESCE: no priorities sent keeps the stored ones.
	if s.Priorities == nil {
		s.Priorities = f.settings.Priorities
		if s.Priorities == nil {
			s.Priorities = []string{"P0"}
		}
	}
	f.settings = s
	return s, false, nil
}

type fakeSMECallers map[string]repository.PagingCaller

func (f fakeSMECallers) CallerAuthority(_ context.Context, email string) (repository.PagingCaller, error) {
	return f[email], nil
}

func newSMEService(repo *fakeSMERepo) SMEGitIssueAlertService {
	return NewSMEGitIssueAlertService(repo, fakeSMECallers{
		"smeadmin@example.com": {GlobalRoles: []string{"sme_rota_admin"}},
		"admin@example.com":    {GlobalRoles: []string{"admin"}},
		"cshead@example.com":   {Memberships: []repository.PagingCallerMembership{{TeamKey: "cre-leadership", Role: "cs_head"}}},
		"crerota@example.com":  {GlobalRoles: []string{"cre_rota_admin"}},
		"eng@example.com":      {Memberships: []repository.PagingCallerMembership{{TeamKey: "vega", Role: "engineer"}}},
	}, alwaysUnrestrictedAccess{}, []string{"cs_admin"})
}

func integrationTeam() domain.SMEGitIssueTeam {
	return domain.SMEGitIssueTeam{
		Key: "integration", Name: "Integration", Repository: "example-org/integration-repo",
		Products: []string{"WSO2 Enterprise Integrator", "WSO2 Integrator", "WSO2 Integrator: BI"},
		Leads:    []domain.SMEGitIssueLead{},
		Members:  []domain.SMEGitIssueMember{{UserID: smeLeadUser, Name: "Lead Person", Email: "lead@example.com"}},
	}
}

func TestSMEGitIssueAlerts_WhoMayEdit(t *testing.T) {
	for _, tc := range []struct {
		caller string
		allow  bool
	}{
		{"smeadmin@example.com", true},
		{"admin@example.com", true},
		{"cshead@example.com", true},
		{"crerota@example.com", false},
		{"eng@example.com", false},
	} {
		t.Run(tc.caller, func(t *testing.T) {
			svc := newSMEService(&fakeSMERepo{team: integrationTeam()})
			got, err := svc.Get(pagingCaller(tc.caller))
			if err != nil {
				t.Fatalf("Get: %v", err)
			}
			if got.CanEdit != tc.allow {
				t.Fatalf("canEdit = %v, want %v", got.CanEdit, tc.allow)
			}
			_, err = svc.SetLead(pagingCaller(tc.caller), "integration", smeLeadUser, domain.SetSMEGitIssueLeadRequest{})
			var forbidden *apierror.ForbiddenError
			if tc.allow && err != nil {
				t.Fatalf("SetLead refused: %v", err)
			}
			if !tc.allow && !errors.As(err, &forbidden) {
				t.Fatalf("SetLead err = %v, want ForbiddenError", err)
			}
		})
	}
}

func TestSMEGitIssueAlerts_MachineCallerCannotEdit(t *testing.T) {
	svc := newSMEService(&fakeSMERepo{team: integrationTeam()})
	got, err := svc.Get(context.Background())
	if err != nil || got.CanEdit {
		t.Fatalf("Get = %+v, %v; want readable and not editable", got.CanEdit, err)
	}
	var forbidden *apierror.ForbiddenError
	if _, err := svc.SetLead(context.Background(), "integration", smeLeadUser, domain.SetSMEGitIssueLeadRequest{}); !errors.As(err, &forbidden) {
		t.Fatalf("SetLead err = %v, want ForbiddenError", err)
	}
}

func TestSMEGitIssueAlerts_LeadProducts(t *testing.T) {
	for _, tc := range []struct {
		name    string
		in      []string
		want    []string
		invalid bool
	}{
		{"empty is all products", nil, []string{}, false},
		{"team spelling, once each", []string{" wso2 integrator: bi ", "WSO2 Integrator: BI"}, []string{"WSO2 Integrator: BI"}, false},
		// A blank entry is refused, not dropped: dropping it could empty the
		// list, which means all products, and widen the lead's scope.
		{"blank entry refused", []string{"", "WSO2 Integrator"}, nil, true},
		{"another team's product refused", []string{"WSO2 API Manager"}, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &fakeSMERepo{team: integrationTeam()}
			_, err := newSMEService(repo).SetLead(pagingCaller("smeadmin@example.com"), "integration", smeLeadUser,
				domain.SetSMEGitIssueLeadRequest{Products: tc.in})
			var invalid *apierror.ValidationError
			if tc.invalid {
				if !errors.As(err, &invalid) {
					t.Fatalf("err = %v, want ValidationError", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("SetLead: %v", err)
			}
			if !reflect.DeepEqual(repo.upserted, tc.want) {
				t.Fatalf("stored %q, want %q", repo.upserted, tc.want)
			}
		})
	}
}

func TestSMEGitIssueAlerts_BadIDsAndUnknownTeam(t *testing.T) {
	svc := newSMEService(&fakeSMERepo{team: integrationTeam()})
	var invalid *apierror.ValidationError
	if _, err := svc.SetLead(pagingCaller("smeadmin@example.com"), "integration", "not-a-uuid", domain.SetSMEGitIssueLeadRequest{}); !errors.As(err, &invalid) {
		t.Fatalf("bad user id: err = %v, want ValidationError", err)
	}
	var notFound *apierror.NotFoundError
	if _, err := svc.SetLead(pagingCaller("smeadmin@example.com"), "moesif", smeLeadUser, domain.SetSMEGitIssueLeadRequest{}); !errors.As(err, &notFound) {
		t.Fatalf("unknown team: err = %v, want NotFoundError", err)
	}
	if err := svc.RemoveLead(pagingCaller("smeadmin@example.com"), "integration", smeLeadUser); !errors.As(err, &notFound) {
		t.Fatalf("remove a non-lead: err = %v, want NotFoundError", err)
	}
}

func TestSMEGitIssueAlerts_Settings(t *testing.T) {
	b := func(v bool) *bool { return &v }
	s := func(v string) *string { return &v }
	ok := domain.UpdateSMEGitIssueSettingsRequest{Enabled: b(true), Channel: s(" Both "), InitialWaitMinutes: intp(10), IntervalMinutes: intp(10), Rounds: intp(3)}
	repo := &fakeSMERepo{team: integrationTeam()}
	got, err := newSMEService(repo).UpdateSettings(pagingCaller("smeadmin@example.com"), ok)
	if err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}
	want := domain.SMEGitIssueSettings{Enabled: true, Channel: "both", InitialWaitMinutes: 10, IntervalMinutes: 10, Rounds: 3,
		Priorities: []string{"P0"}, UpdatedBy: "smeadmin@example.com"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	// The calls are the roster's three levels, L1 to L3, so rounds is not a
	// setting: left out, or sent by an older page with any value, 3 is stored.
	for name, rounds := range map[string]*int{"left out": nil, "two": intp(2), "eleven": intp(11)} {
		t.Run("rounds "+name, func(t *testing.T) {
			req := ok
			req.Rounds = rounds
			got, err := newSMEService(&fakeSMERepo{team: integrationTeam()}).UpdateSettings(pagingCaller("smeadmin@example.com"), req)
			if err != nil || got.Rounds != 3 {
				t.Fatalf("rounds %v: got %+v, %v; want 3 stored", rounds, got, err)
			}
		})
	}
	for name, mutate := range map[string]func(*domain.UpdateSMEGitIssueSettingsRequest){
		"missing field":    func(r *domain.UpdateSMEGitIssueSettingsRequest) { r.IntervalMinutes = nil },
		"chat-only":        func(r *domain.UpdateSMEGitIssueSettingsRequest) { r.Channel = s("chat") },
		"wait over 60":     func(r *domain.UpdateSMEGitIssueSettingsRequest) { r.InitialWaitMinutes = intp(61) },
		"interval zero":    func(r *domain.UpdateSMEGitIssueSettingsRequest) { r.IntervalMinutes = intp(0) },
		"negative wait":    func(r *domain.UpdateSMEGitIssueSettingsRequest) { r.InitialWaitMinutes = intp(-1) },
		"interval over 30": func(r *domain.UpdateSMEGitIssueSettingsRequest) { r.IntervalMinutes = intp(31) },
	} {
		t.Run(name, func(t *testing.T) {
			req := ok
			mutate(&req)
			var invalid *apierror.ValidationError
			if _, err := newSMEService(&fakeSMERepo{}).UpdateSettings(pagingCaller("smeadmin@example.com"), req); !errors.As(err, &invalid) {
				t.Fatalf("err = %v, want ValidationError", err)
			}
		})
	}
}

// The priorities that call: P0 always, P1 to P3 as switched on in Settings.
// A save that leaves them out (an older page) keeps what is stored; one that
// sends them stores P0 plus each valid one once, in order; anything that is
// not P0 to P3 is refused.
func TestSMEGitIssueAlerts_SettingsPriorities(t *testing.T) {
	b := func(v bool) *bool { return &v }
	s := func(v string) *string { return &v }
	req := func(p *[]string) domain.UpdateSMEGitIssueSettingsRequest {
		return domain.UpdateSMEGitIssueSettingsRequest{Enabled: b(true), Channel: s("call"), InitialWaitMinutes: intp(10),
			IntervalMinutes: intp(10), Priorities: p}
	}
	list := func(v ...string) *[]string { return &v }
	for name, tc := range map[string]struct {
		stored []string
		sent   *[]string
		want   []string
	}{
		"left out, nothing stored":   {nil, nil, []string{"P0"}},
		"left out keeps the stored":  {[]string{"P0", "P2"}, nil, []string{"P0", "P2"}},
		"P0 is always kept":          {[]string{"P0", "P2"}, list(), []string{"P0"}},
		"sorted, trimmed, once each": {nil, list(" p2", "P1", "P2", "P0"), []string{"P0", "P1", "P2"}},
		"P0 added when not sent":     {nil, list("P3"), []string{"P0", "P3"}},
		"all four":                   {nil, list("P3", "P2", "P1", "P0"), []string{"P0", "P1", "P2", "P3"}},
	} {
		t.Run(name, func(t *testing.T) {
			repo := &fakeSMERepo{team: integrationTeam(), settings: domain.SMEGitIssueSettings{Priorities: tc.stored}}
			got, err := newSMEService(repo).UpdateSettings(pagingCaller("smeadmin@example.com"), req(tc.sent))
			if err != nil || !reflect.DeepEqual(got.Priorities, tc.want) {
				t.Fatalf("got %v, %v; want %v", got.Priorities, err, tc.want)
			}
		})
	}
	for name, bad := range map[string][]string{
		"P4":      {"P4"},
		"a label": {"Priority/High(P1)"},
		"blank":   {""},
		"word":    {"high"},
	} {
		t.Run("refused "+name, func(t *testing.T) {
			var invalid *apierror.ValidationError
			if _, err := newSMEService(&fakeSMERepo{}).UpdateSettings(pagingCaller("smeadmin@example.com"), req(&bad)); !errors.As(err, &invalid) {
				t.Fatalf("err = %v, want ValidationError", err)
			}
		})
	}
}

// A CSM admin whose admin status comes only from an AUTH_ADMIN_ROLES token
// role (no stored admin role) may edit; the match is exact, as in
// csm-portal-backend, so another casing is not admin.
func TestSMEGitIssueAlerts_TokenOnlyAdmin(t *testing.T) {
	tokenCaller := func(roles ...string) context.Context {
		return auth.WithIdentity(context.Background(), auth.Identity{Validated: true, UserEmail: "tokenadmin@example.com", Roles: roles})
	}
	svc := newSMEService(&fakeSMERepo{team: integrationTeam()})
	got, err := svc.Get(tokenCaller("cs_admin"))
	if err != nil || !got.CanEdit {
		t.Fatalf("token admin: canEdit = %v, %v; want true", got.CanEdit, err)
	}
	if _, err := svc.SetLead(tokenCaller("cs_admin"), "integration", smeLeadUser, domain.SetSMEGitIssueLeadRequest{}); err != nil {
		t.Fatalf("token admin SetLead: %v", err)
	}
	var forbidden *apierror.ForbiddenError
	if _, err := svc.SetLead(tokenCaller("CS_ADMIN"), "integration", smeLeadUser, domain.SetSMEGitIssueLeadRequest{}); !errors.As(err, &forbidden) {
		t.Fatalf("other casing: err = %v, want ForbiddenError", err)
	}
}

// A blank team key is refused before the lookup: the repository reads an
// empty key as every team, so " " would add the lead to the first team.
func TestSMEGitIssueAlerts_BlankTeamKey(t *testing.T) {
	repo := &fakeSMERepo{team: integrationTeam(), deleteHit: true}
	svc := newSMEService(repo)
	var invalid *apierror.ValidationError
	if _, err := svc.SetLead(pagingCaller("smeadmin@example.com"), " ", smeLeadUser, domain.SetSMEGitIssueLeadRequest{}); !errors.As(err, &invalid) {
		t.Fatalf("SetLead blank key: err = %v, want ValidationError", err)
	}
	if repo.upserted != nil {
		t.Fatalf("a lead was written for a blank key: %v", repo.upserted)
	}
	if err := svc.RemoveLead(pagingCaller("smeadmin@example.com"), "  ", smeLeadUser); !errors.As(err, &invalid) {
		t.Fatalf("RemoveLead blank key: err = %v, want ValidationError", err)
	}
}

// A save based on settings someone else changed since is refused with 409;
// one based on the current settings, or with no expectedUpdatedOn, saves.
func TestSMEGitIssueAlerts_StaleSettingsSave(t *testing.T) {
	b := func(v bool) *bool { return &v }
	s := func(v string) *string { return &v }
	const current = "2026-12-02T08:00:00.123456Z"
	req := func(expected *string) domain.UpdateSMEGitIssueSettingsRequest {
		return domain.UpdateSMEGitIssueSettingsRequest{Enabled: b(false), Channel: s("log"), InitialWaitMinutes: intp(10),
			IntervalMinutes: intp(10), Rounds: intp(3), ExpectedUpdatedOn: expected}
	}
	stored := domain.SMEGitIssueSettings{Enabled: true, Channel: "call", InitialWaitMinutes: 10, IntervalMinutes: 15,
		Rounds: 3, UpdatedOn: current, UpdatedBy: "other.admin@example.com"}

	repo := &fakeSMERepo{settings: stored}
	_, err := newSMEService(repo).UpdateSettings(pagingCaller("smeadmin@example.com"), req(s("2026-12-02T07:59:00Z")))
	var conflict *apierror.ConflictError
	if !errors.As(err, &conflict) || conflict.Code != "sme_settings_changed" || !strings.Contains(conflict.Msg, "other.admin@example.com") {
		t.Fatalf("stale save: err = %v, want ConflictError sme_settings_changed naming the other admin", err)
	}
	if !reflect.DeepEqual(repo.settings, stored) {
		t.Fatalf("a stale save changed the settings: %+v", repo.settings)
	}

	for name, expected := range map[string]*string{"current": s(current), "none": nil, "empty": s("")} {
		t.Run(name, func(t *testing.T) {
			repo := &fakeSMERepo{settings: stored}
			if _, err := newSMEService(repo).UpdateSettings(pagingCaller("smeadmin@example.com"), req(expected)); err != nil {
				t.Fatalf("save: %v", err)
			}
			if repo.settings.Enabled || repo.settings.Channel != "log" {
				t.Fatalf("not saved: %+v", repo.settings)
			}
		})
	}

	var invalid *apierror.ValidationError
	if _, err := newSMEService(&fakeSMERepo{settings: stored}).UpdateSettings(pagingCaller("smeadmin@example.com"), req(s("yesterday"))); !errors.As(err, &invalid) {
		t.Fatalf("bad expectedUpdatedOn: err = %v, want ValidationError", err)
	}
}
