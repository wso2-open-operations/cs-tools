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
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/auth"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

type fakeRotaWriter struct {
	calls int
	got   repository.RotaMonthWrite
	// owned is what GeneratedRows answers: the rows the generator wrote.
	owned      repository.GeneratedRowIDs
	ownerAsked string
	// crew is what NightCrew answers; crewAsked is what it was asked for.
	crew         []repository.RotaNightCrewRow
	crewAsked    [3]string
	special      [2]*string
	specialRead  [2]*string
	specialCalls int
}

func (f *fakeRotaWriter) GeneratedRows(_ context.Context, owner string, _ []string, _, _ string) (repository.GeneratedRowIDs, error) {
	f.ownerAsked = owner
	out := repository.GeneratedRowIDs{Assignments: map[string]bool{}, Absences: map[string]bool{}}
	for id := range f.owned.Assignments {
		out.Assignments[id] = true
	}
	for id := range f.owned.Absences {
		out.Absences[id] = true
	}
	return out, nil
}

func (f *fakeRotaWriter) NightCrew(_ context.Context, rotaCode, from, to string) ([]repository.RotaNightCrewRow, error) {
	f.crewAsked = [3]string{rotaCode, from, to}
	return f.crew, nil
}

func (f *fakeRotaWriter) SetSpecialRotation(_ context.Context, w repository.SpecialRotationWrite) (bool, error) {
	f.special = [2]*string{w.StartsOn, w.EndsOn}
	f.specialRead = [2]*string{w.ReadStartsOn, w.ReadEndsOn}
	f.specialCalls++
	return true, nil
}

func (f *fakeRotaWriter) ReplaceGeneratedMonth(_ context.Context, w repository.RotaMonthWrite) (repository.RotaMonthWriteResult, error) {
	f.calls++
	f.got = w
	return repository.RotaMonthWriteResult{Written: len(w.Turns), LieuWritten: len(w.Lieu), Replaced: 7}, nil
}

// saasTestCatalogue is the SaaS rota as the catalogue serves it: its shifts,
// the lieu kind, and two teams on SRE_SAAS (plus a CRE team that is not).
func saasTestCatalogue() domain.ScheduleCatalogue {
	rota := RotaSRESaaS
	cat := domain.ScheduleCatalogue{
		AbsenceKinds: []domain.ScheduleAbsenceKind{{Code: "LIEU_LEAVE"}, {Code: "ANNUAL_LEAVE"}},
	}
	for code, w := range saasTestWindows {
		cat.Shifts = append(cat.Shifts, domain.ScheduleShift{Code: code, StartMinute: w[0], EndMinute: w[1]})
	}
	for _, spec := range []struct {
		key string
		n   int
	}{{"apollo", 14}, {"artemis", 12}} {
		team := domain.ScheduleTeam{Key: spec.key, Name: spec.key, Family: "SRE", RotaCode: &rota}
		for _, m := range saasTestTeam(spec.key, spec.n) {
			role := "engineer"
			if m.IsLead {
				role = "lead"
			}
			team.Members = append(team.Members, domain.ScheduleTeamMember{
				ScheduleEngineer: domain.ScheduleEngineer{UserID: m.UserID, Name: m.Name, Email: m.Email},
				Role:             role,
			})
		}
		cat.Teams = append(cat.Teams, team)
	}
	cat.Teams = append(cat.Teams, domain.ScheduleTeam{Key: "castor", Family: "CRE",
		Members: []domain.ScheduleTeamMember{{ScheduleEngineer: domain.ScheduleEngineer{UserID: "castor-01"}, Role: "lead"}}})
	return cat
}

// saasTestNightRows marks apollo-12..14 on TZ3 regular hours every weekday
// of the read window, as a lead would on the roster.
func saasTestNightRows(from, to time.Time) []domain.ScheduleAssignment {
	var out []domain.ScheduleAssignment
	for _, id := range saasTestNight {
		for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
			if saasDow(d) < 5 {
				out = append(out, domain.ScheduleAssignment{
					Engineer: domain.ScheduleEngineer{UserID: id}, TeamKey: "apollo",
					ShiftCode: saasShiftTZ3Regular, RotaDate: saasISO(d), Source: "MANUAL",
				})
			}
		}
	}
	return out
}

func newTestRotaService(repo *fakeScheduleRepo, writer *fakeRotaWriter, now time.Time) *rotaGenerateService {
	repo.catalogue = saasTestCatalogue()
	return &rotaGenerateService{schedule: repo, writer: writer, access: alwaysUnrestrictedAccess{}, now: func() time.Time { return now }}
}

var saasTestNow = time.Date(2026, time.October, 9, 10, 0, 0, 0, time.UTC)

func generateReq(month string) domain.GenerateRotaMonthRequest {
	return domain.GenerateRotaMonthRequest{RotaCode: "SRE_SAAS", Month: month}
}

func TestGenerateMonth_WhoMayGenerate(t *testing.T) {
	cases := []struct {
		name     string
		ctx      context.Context
		ledTeams []string
		admin    []string
		want     string // "" = allowed
	}{
		{"a lead of apollo", leadCtx("apollo.lead@example.com"), []string{"apollo"}, nil, ""},
		{"a lead of artemis", leadCtx("artemis.lead@example.com"), []string{"artemis"}, nil, ""},
		{"an SRE rota admin", leadCtx("admin@example.com"), []string{}, []string{"apollo", "artemis"}, ""},
		{"a lead of a CRE team", leadCtx("castor.lead@example.com"), []string{"castor"}, nil, "forbidden"},
		{"an engineer who leads nothing", leadCtx("apollo.eng01@example.com"), []string{}, nil, "forbidden"},
		{"a service credential", auth.WithIdentity(context.Background(), auth.Identity{Validated: true, ClientID: "svc"}), []string{"apollo"}, nil, "forbidden"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &fakeScheduleRepo{ledTeams: tc.ledTeams, adminTeams: tc.admin}
			svc := newTestRotaService(repo, &fakeRotaWriter{}, saasTestNow)
			req := generateReq("2026-11")
			req.DryRun = true
			_, err := svc.GenerateMonth(tc.ctx, req)
			var forbidden *apierror.ForbiddenError
			switch tc.want {
			case "":
				if err != nil {
					t.Fatalf("want allowed, got %v", err)
				}
			case "forbidden":
				if !errors.As(err, &forbidden) {
					t.Fatalf("want 403, got %v", err)
				}
			}
		})
	}
}

func TestGenerateMonth_RefusesWhatItCannotDo(t *testing.T) {
	cases := []struct {
		name string
		edit func(*domain.GenerateRotaMonthRequest)
		want any
	}{
		{"another rota", func(r *domain.GenerateRotaMonthRequest) { r.RotaCode = "SRE_IAAS" }, &apierror.NotFoundError{}},
		{"a bad month", func(r *domain.GenerateRotaMonthRequest) { r.Month = "November" }, &apierror.ValidationError{}},
		{"a month that is over", func(r *domain.GenerateRotaMonthRequest) { r.Month = "2026-09" }, &apierror.ValidationError{}},
		{"from in the past", func(r *domain.GenerateRotaMonthRequest) { r.Month = "2026-10"; f := "2026-10-01"; r.From = &f }, &apierror.ValidationError{}},
		{"from outside the month", func(r *domain.GenerateRotaMonthRequest) { f := "2026-12-01"; r.From = &f }, &apierror.ValidationError{}},
		{"a TZ3 crew for a team not on the rota", func(r *domain.GenerateRotaMonthRequest) {
			r.NightCrew = map[string][]string{"castor": {"castor-01"}}
		}, &apierror.ValidationError{}},
		{"a TZ3 crew with someone from another team", func(r *domain.GenerateRotaMonthRequest) {
			r.NightCrew = map[string][]string{"apollo": {"apollo-01", "artemis-01"}}
		}, &apierror.ValidationError{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &fakeScheduleRepo{ledTeams: []string{"apollo"}}
			svc := newTestRotaService(repo, &fakeRotaWriter{}, saasTestNow)
			req := generateReq("2026-11")
			tc.edit(&req)
			_, err := svc.GenerateMonth(leadCtx("apollo.lead@example.com"), req)
			if err == nil || fmt.Sprintf("%T", err) != fmt.Sprintf("%T", tc.want) {
				t.Fatalf("want %T, got %v", tc.want, err)
			}
		})
	}
}

func TestGenerateMonth_DryRunWritesNothing(t *testing.T) {
	repo := &fakeScheduleRepo{ledTeams: []string{"apollo"}}
	repo.assignments = saasTestNightRows(time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC))
	writer := &fakeRotaWriter{}
	svc := newTestRotaService(repo, writer, saasTestNow)
	req := generateReq("2026-11")
	req.DryRun = true
	res, err := svc.GenerateMonth(leadCtx("apollo.lead@example.com"), req)
	if err != nil {
		t.Fatal(err)
	}
	if writer.calls != 0 {
		t.Fatal("a dry run wrote to the rota")
	}
	if !res.DryRun || res.Summary.Planned == 0 || len(res.Turns) != res.Summary.Planned-res.Summary.KeptByHand || res.Summary.Written != 0 {
		t.Fatalf("unexpected dry-run summary %+v", res.Summary)
	}
	if res.From != "2026-11-01" || res.Month != "2026-11" {
		t.Fatalf("month %s from %s", res.Month, res.From)
	}
	for _, turn := range res.Turns {
		if turn.Name == "" {
			t.Fatalf("turn has no name for the preview: %+v", turn)
		}
	}
	// It read the whole window the chain needs, every team's absences, and
	// only the SaaS teams' turns.
	if repo.gotAssignmentReq.From != "2026-10-05" || repo.gotAssignmentReq.To != "2026-12-03" {
		t.Fatalf("read window %s..%s", repo.gotAssignmentReq.From, repo.gotAssignmentReq.To)
	}
	if strings.Join(repo.gotAssignmentReq.TeamKeys, ",") != "apollo,artemis" || repo.gotAbsenceReq.TeamKeys != nil {
		t.Fatalf("read teams %v / %v", repo.gotAssignmentReq.TeamKeys, repo.gotAbsenceReq.TeamKeys)
	}
}

func TestGenerateMonth_TheCurrentMonthStartsToday(t *testing.T) {
	repo := &fakeScheduleRepo{ledTeams: []string{"apollo"}}
	svc := newTestRotaService(repo, &fakeRotaWriter{}, saasTestNow)
	req := generateReq("2026-10")
	req.DryRun = true
	res, err := svc.GenerateMonth(leadCtx("apollo.lead@example.com"), req)
	if err != nil {
		t.Fatal(err)
	}
	if res.From != "2026-10-09" {
		t.Fatalf("from = %s, want today", res.From)
	}
	for _, turn := range res.Turns {
		if turn.RotaDate < "2026-10-09" {
			t.Fatalf("turn written in the past: %+v", turn)
		}
	}
}

func TestGenerateMonth_AGeneratedMonthNeedsRegenerate(t *testing.T) {
	tier := "L1"
	generated := domain.ScheduleAssignment{
		ID:       "gen-1",
		Engineer: domain.ScheduleEngineer{UserID: "apollo-01"}, TeamKey: "apollo",
		ShiftCode: saasShiftTZ1L1, Tier: &tier, RotaDate: "2026-11-03", Source: "GENERATED",
	}
	repo := &fakeScheduleRepo{ledTeams: []string{"apollo"}, assignments: []domain.ScheduleAssignment{generated}}
	writer := &fakeRotaWriter{owned: repository.GeneratedRowIDs{Assignments: map[string]bool{"gen-1": true}}}
	svc := newTestRotaService(repo, writer, saasTestNow)

	_, err := svc.GenerateMonth(leadCtx("apollo.lead@example.com"), generateReq("2026-11"))
	var conflict *apierror.ConflictError
	if !errors.As(err, &conflict) || writer.calls != 0 {
		t.Fatalf("want a 409 and nothing written, got %v (writes %d)", err, writer.calls)
	}

	req := generateReq("2026-11")
	req.Regenerate = true
	f := "2026-11-16"
	req.From = &f
	res, err := svc.GenerateMonth(leadCtx("apollo.lead@example.com"), req)
	if err != nil {
		t.Fatal(err)
	}
	w := writer.got
	if writer.calls != 1 || w.From != "2026-11-16" || w.To != "2026-11-30" || w.ActorEmail != "apollo.lead@example.com" {
		t.Fatalf("write bounds %s..%s by %s", w.From, w.To, w.ActorEmail)
	}
	if strings.Join(w.TeamKeys, ",") != "apollo,artemis" {
		t.Fatalf("teams %v", w.TeamKeys)
	}
	if want := repository.RotaGeneratorOwner("SRE_SAAS"); w.Owner != want || writer.ownerAsked != want {
		t.Fatalf("owner written %q, asked %q, want %q", w.Owner, writer.ownerAsked, want)
	}
	// Regular hours are in its replace only because it writes SUP itself; the
	// owner keeps a lead's own marks out of it (checked against Postgres in
	// schedule_generate_repo_integration_test.go).
	if !strings.Contains(strings.Join(w.ShiftCodes, ","), saasShiftTZ3Regular) {
		t.Fatalf("its own SUP must be replaced too: %v", w.ShiftCodes)
	}
	for _, turn := range w.Turns {
		if turn.RotaDate < "2026-11-16" {
			t.Fatalf("turn before from: %+v", turn)
		}
	}
	// It owns the lieu of every weekend it writes a day of, and no other.
	wantNotes := []string{"2026-11-21", "2026-11-28"}
	if len(w.LieuNotes) != len(wantNotes) {
		t.Fatalf("lieu notes %v", w.LieuNotes)
	}
	for i, sat := range wantNotes {
		if w.LieuNotes[i] != saasLieuNote(sat) {
			t.Fatalf("lieu notes %v", w.LieuNotes)
		}
	}
	if res.Summary.Replaced != 7 || res.Summary.Written != len(w.Turns) {
		t.Fatalf("summary %+v", res.Summary)
	}
}

// A GENERATED row the generator did not write -- the local seed, a rota
// import -- is somebody else's turn: it does not make the month "already
// generated", and it is kept like a turn set by hand.
func TestGenerateMonth_GeneratedRowsItDidNotWriteAreNotItsOwn(t *testing.T) {
	tier := "L1"
	imported := domain.ScheduleAssignment{
		ID:       "import-1",
		Engineer: domain.ScheduleEngineer{UserID: "apollo-05"}, TeamKey: "apollo",
		ShiftCode: saasShiftTZ1L1, Tier: &tier, RotaDate: "2026-11-04", Source: "GENERATED",
	}
	repo := &fakeScheduleRepo{ledTeams: []string{"apollo"}, assignments: []domain.ScheduleAssignment{imported}}
	writer := &fakeRotaWriter{}
	svc := newTestRotaService(repo, writer, saasTestNow)
	res, err := svc.GenerateMonth(leadCtx("apollo.lead@example.com"), generateReq("2026-11"))
	if err != nil {
		t.Fatalf("an imported GENERATED row must not make the month already generated: %v", err)
	}
	if res.AlreadyGenerated || res.Summary.KeptByHand == 0 {
		t.Fatalf("alreadyGenerated %v, keptByHand %d", res.AlreadyGenerated, res.Summary.KeptByHand)
	}
	for _, turn := range writer.got.Turns {
		if turn.RotaDate == "2026-11-04" && turn.TeamKey == "apollo" && turn.ShiftCode == saasShiftTZ1L1 {
			t.Fatalf("generated over the imported turn: %+v", turn)
		}
	}
}

// No SUP is written over a day somebody else set for that person, and the
// generator's own earlier TZ3 SUP is not read as a lead marking them on nights.
func TestGenerateMonth_SUPLeavesDaysSetByOthersAndIsNotAMark(t *testing.T) {
	handSUP := domain.ScheduleAssignment{
		ID:       "hand-sup",
		Engineer: domain.ScheduleEngineer{UserID: "apollo-05"}, TeamKey: "apollo",
		ShiftCode: saasShiftTZ2Regular, RotaDate: "2026-11-04", Source: "MANUAL",
	}
	var ownTZ3 []domain.ScheduleAssignment
	owned := map[string]bool{}
	for d := time.Date(2026, 10, 5, 0, 0, 0, 0, time.UTC); d.Before(time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)); d = d.AddDate(0, 0, 1) {
		if saasDow(d) >= 5 {
			continue
		}
		id := "own-tz3-" + saasISO(d)
		owned[id] = true
		ownTZ3 = append(ownTZ3, domain.ScheduleAssignment{
			ID: id, Engineer: domain.ScheduleEngineer{UserID: "artemis-07"}, TeamKey: "artemis",
			ShiftCode: saasShiftTZ3Regular, RotaDate: saasISO(d), Source: "GENERATED",
		})
	}
	repo := &fakeScheduleRepo{ledTeams: []string{"apollo"}, assignments: append([]domain.ScheduleAssignment{handSUP}, ownTZ3...)}
	writer := &fakeRotaWriter{owned: repository.GeneratedRowIDs{Assignments: owned}}
	svc := newTestRotaService(repo, writer, saasTestNow)
	req := generateReq("2026-11")
	req.Regenerate = true
	if _, err := svc.GenerateMonth(leadCtx("apollo.lead@example.com"), req); err != nil {
		t.Fatal(err)
	}
	nights := 0
	for _, turn := range writer.got.Turns {
		if turn.UserID == "apollo-05" && turn.RotaDate == "2026-11-04" && turn.Tier == "" {
			t.Fatalf("a SUP written over the day a lead set: %+v", turn)
		}
		if turn.UserID == "artemis-07" && turn.ShiftCode == saasShiftTZ3 {
			nights++
		}
	}
	// Read as a mark, artemis-07 would be the team's only night person all month.
	if nights > 10 {
		t.Fatalf("its own TZ3 SUP was read as a night mark: artemis-07 has %d night turns", nights)
	}
}

func TestGenerateMonth_SlotsFilledByHandAreLeftAlone(t *testing.T) {
	tier := "L1"
	byHand := domain.ScheduleAssignment{
		Engineer: domain.ScheduleEngineer{UserID: "apollo-05"}, TeamKey: "apollo",
		ShiftCode: saasShiftTZ1L1, Tier: &tier, RotaDate: "2026-11-04", Source: "MANUAL",
	}
	repo := &fakeScheduleRepo{ledTeams: []string{"apollo"}, assignments: []domain.ScheduleAssignment{byHand}}
	writer := &fakeRotaWriter{}
	svc := newTestRotaService(repo, writer, saasTestNow)
	res, err := svc.GenerateMonth(leadCtx("apollo.lead@example.com"), generateReq("2026-11"))
	if err != nil {
		t.Fatal(err)
	}
	if res.Summary.KeptByHand == 0 {
		t.Fatal("the hand-filled slot was not counted as kept")
	}
	for _, turn := range writer.got.Turns {
		if turn.RotaDate == "2026-11-04" && turn.TeamKey == "apollo" && turn.ShiftCode == saasShiftTZ1L1 {
			t.Fatalf("generated a second TZ1 L1 over the lead's: %+v", turn)
		}
		if turn.RotaDate == "2026-11-04" && turn.UserID == "apollo-05" &&
			(turn.ShiftCode == saasShiftTZ1 || turn.ShiftCode == saasShiftTZ1L1) {
			t.Fatalf("gave apollo-05 an overlapping turn: %+v", turn)
		}
	}
}

// On a special rotation day the Day crew replaces TZ1 and TZ2. A TZ1 or TZ2
// turn a lead set by hand before it was switched on is kept, and fills its
// team's Day slot for that tier: nobody is generated on top of it, while the
// tiers it does not hold are still generated.
func TestGenerateMonth_AHandSetTurnFillsTheDaySlotOnASpecialDay(t *testing.T) {
	const day = "2026-11-04" // a Wednesday
	l1, l2 := "L1", "L2"
	repo := &fakeScheduleRepo{ledTeams: []string{"apollo"}, assignments: []domain.ScheduleAssignment{
		// TZ1 L1 on its own window, with no tier on the row: the window fixes it.
		{Engineer: domain.ScheduleEngineer{UserID: "apollo-05"}, TeamKey: "apollo", ShiftCode: saasShiftTZ1L1, RotaDate: day, Source: "MANUAL"},
		// Artemis's L2, set on TZ2.
		{Engineer: domain.ScheduleEngineer{UserID: "artemis-05"}, TeamKey: "artemis", ShiftCode: saasShiftTZ2, Tier: &l2, RotaDate: day, Source: "MANUAL"},
	}}
	writer := &fakeRotaWriter{}
	svc := newTestRotaService(repo, writer, saasTestNow)
	start, end := day, day
	repo.catalogue.Rotas = append(repo.catalogue.Rotas,
		domain.ScheduleRota{Code: "SRE_SAAS", Family: "SRE", SpecialStartsOn: &start, SpecialEndsOn: &end})
	res, err := svc.GenerateMonth(leadCtx("apollo.lead@example.com"), generateReq("2026-11"))
	if err != nil {
		t.Fatal(err)
	}
	if res.Summary.KeptByHand < 2 {
		t.Fatalf("keptByHand %d, want both hand-set turns counted", res.Summary.KeptByHand)
	}
	day1 := map[string]int{}
	for _, turn := range writer.got.Turns {
		if turn.RotaDate != day {
			continue
		}
		if turn.ShiftCode == saasShiftTZ1L1 || turn.ShiftCode == saasShiftTZ1 || turn.ShiftCode == saasShiftTZ2L1 || turn.ShiftCode == saasShiftTZ2 {
			t.Fatalf("generated a weekday turn on the special day: %+v", turn)
		}
		if turn.ShiftCode == saasShiftWeekend {
			day1[turn.TeamKey+"|"+turn.Tier]++
		}
	}
	if day1["apollo|"+l1] != 0 {
		t.Errorf("generated an Apollo Day L1 on top of the lead's TZ1 L1")
	}
	if day1["artemis|"+l2] != 0 {
		t.Errorf("generated an Artemis Day L2 on top of the lead's TZ2 L2")
	}
	for _, slot := range []string{"apollo|L2", "apollo|L3", "artemis|L1", "artemis|L3"} {
		if day1[slot] != 1 {
			t.Errorf("Day %s: %d turns, want 1 (only the hand-filled tiers are left out)", slot, day1[slot])
		}
	}
}

// Off a special rotation day a TZ1 turn stored on a Saturday covers only its
// own hours: the weekend Day crew of that tier is still generated beside it.
func TestGenerateMonth_AHandSetTZ1TurnOnAnOrdinaryWeekendFillsNoDaySlot(t *testing.T) {
	const saturday = "2026-11-07"
	l1 := "L1"
	repo := &fakeScheduleRepo{ledTeams: []string{"apollo"}, assignments: []domain.ScheduleAssignment{
		{Engineer: domain.ScheduleEngineer{UserID: "apollo-05"}, TeamKey: "apollo", ShiftCode: saasShiftTZ1L1, Tier: &l1, RotaDate: saturday, Source: "MANUAL"},
	}}
	writer := &fakeRotaWriter{}
	svc := newTestRotaService(repo, writer, saasTestNow)
	if _, err := svc.GenerateMonth(leadCtx("apollo.lead@example.com"), generateReq("2026-11")); err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, turn := range writer.got.Turns {
		if turn.RotaDate == saturday && turn.TeamKey == "apollo" && turn.ShiftCode == saasShiftWeekend && turn.Tier == saasTierL1 {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("Apollo weekend Day L1 on %s: %d turns, want 1 (the TZ1 row is no special-day stand-in)", saturday, n)
	}
}

// A special rotation over a weekend changes nothing there: a TZ1 turn stored
// on the Saturday fills no Day slot, so the weekend Day L1 -- and the lieu
// leave its on-call earns -- is generated as on any weekend.
func TestGenerateMonth_AHandSetTZ1TurnOnASpecialWeekendFillsNoDaySlot(t *testing.T) {
	const saturday, sunday = "2026-11-07", "2026-11-08"
	l1 := "L1"
	repo := &fakeScheduleRepo{ledTeams: []string{"apollo"}, assignments: []domain.ScheduleAssignment{
		{Engineer: domain.ScheduleEngineer{UserID: "apollo-05"}, TeamKey: "apollo", ShiftCode: saasShiftTZ1L1, Tier: &l1, RotaDate: saturday, Source: "MANUAL"},
	}}
	writer := &fakeRotaWriter{}
	svc := newTestRotaService(repo, writer, saasTestNow)
	start, end := saturday, sunday
	repo.catalogue.Rotas = append(repo.catalogue.Rotas,
		domain.ScheduleRota{Code: "SRE_SAAS", Family: "SRE", SpecialStartsOn: &start, SpecialEndsOn: &end})
	if _, err := svc.GenerateMonth(leadCtx("apollo.lead@example.com"), generateReq("2026-11")); err != nil {
		t.Fatal(err)
	}
	oncall := ""
	for _, turn := range writer.got.Turns {
		if turn.RotaDate == saturday && turn.TeamKey == "apollo" && turn.ShiftCode == saasShiftWeekend && turn.Tier == saasTierL1 {
			oncall = turn.UserID
		}
	}
	if oncall == "" {
		t.Fatalf("no Apollo weekend Day L1 on %s: the TZ1 row was taken as a special-day stand-in", saturday)
	}
	lieu := false
	for _, l := range writer.got.Lieu {
		if l.UserID == oncall {
			lieu = true
		}
	}
	if !lieu {
		t.Errorf("%s holds the weekend on-call but earned no lieu leave", oncall)
	}
}

// TZ3 is one crew for the whole rota: an Artemis engineer a lead put on TZ3
// L1 by hand holds that night's L1 for Apollo too, so nobody is generated
// onto it from either team.
func TestGenerateMonth_ATZ3TierSetByHandHoldsItForEveryTeam(t *testing.T) {
	tier := "L1"
	byHand := domain.ScheduleAssignment{
		Engineer: domain.ScheduleEngineer{UserID: "artemis-05"}, TeamKey: "artemis",
		ShiftCode: saasShiftTZ3, Tier: &tier, RotaDate: "2026-11-04", Source: "MANUAL",
	}
	repo := &fakeScheduleRepo{ledTeams: []string{"apollo"}, assignments: []domain.ScheduleAssignment{byHand}}
	writer := &fakeRotaWriter{}
	svc := newTestRotaService(repo, writer, saasTestNow)
	res, err := svc.GenerateMonth(leadCtx("apollo.lead@example.com"), generateReq("2026-11"))
	if err != nil {
		t.Fatal(err)
	}
	if res.Summary.KeptByHand == 0 {
		t.Fatal("the hand-filled TZ3 L1 was not counted as kept")
	}
	for _, turn := range writer.got.Turns {
		if turn.RotaDate == "2026-11-04" && turn.ShiftCode == saasShiftTZ3 && turn.Tier == saasTierL1 {
			t.Fatalf("generated a second TZ3 L1 beside the lead's: %+v", turn)
		}
	}
}

// One person works one zone a day: somebody a lead put on TZ1 by hand is
// given nothing else that day -- no TZ2 or TZ3 turn, no L3, no SUP -- and the
// slots they would have taken go to others.
func TestGenerateMonth_ADaySetByHandIsThePersonsOnlyZone(t *testing.T) {
	tier := "L1"
	byHand := domain.ScheduleAssignment{
		ID: "hand-tz1", Engineer: domain.ScheduleEngineer{UserID: "apollo-05"}, TeamKey: "apollo",
		ShiftCode: saasShiftTZ1L1, Tier: &tier, RotaDate: "2026-11-04", Source: "MANUAL",
	}
	repo := &fakeScheduleRepo{ledTeams: []string{"apollo"}, assignments: []domain.ScheduleAssignment{byHand}}
	writer := &fakeRotaWriter{}
	svc := newTestRotaService(repo, writer, saasTestNow)
	if _, err := svc.GenerateMonth(leadCtx("apollo.lead@example.com"), generateReq("2026-11")); err != nil {
		t.Fatal(err)
	}
	for _, turn := range writer.got.Turns {
		if turn.UserID == "apollo-05" && turn.RotaDate == "2026-11-04" {
			t.Fatalf("given %+v on a day already set by hand", turn)
		}
	}
	for _, zone := range []string{saasShiftTZ2, saasShiftTZ3} {
		n := 0
		for _, turn := range writer.got.Turns {
			if turn.TeamKey == "apollo" && turn.RotaDate == "2026-11-04" && turn.ShiftCode == zone && turn.Tier == saasTierL3 {
				n++
			}
		}
		if n != 1 {
			t.Fatalf("apollo %s L3 on 2026-11-04: want one, got %d", zone, n)
		}
	}
}

func TestGenerateMonth_TheChosenTZ3CrewReachesTheGenerator(t *testing.T) {
	repo := &fakeScheduleRepo{ledTeams: []string{"apollo"}}
	writer := &fakeRotaWriter{}
	svc := newTestRotaService(repo, writer, saasTestNow)
	req := generateReq("2026-11")
	req.NightCrew = map[string][]string{"apollo": {"apollo-02", "apollo-05", " apollo-05 ", "apollo-08"}}
	if _, err := svc.GenerateMonth(leadCtx("apollo.lead@example.com"), req); err != nil {
		t.Fatal(err)
	}
	crew := map[string]bool{"apollo-02": true, "apollo-05": true, "apollo-08": true}
	for _, turn := range writer.got.Turns {
		if turn.TeamKey == "apollo" && turn.ShiftCode == saasShiftTZ3 && turn.RotaDate == "2026-11-04" && !crew[turn.UserID] {
			t.Fatalf("apollo TZ3 on 4 Nov went outside the chosen crew: %+v", turn)
		}
	}
}

// A real generation records the month's TZ3 people (deduplicated, under the
// team they were chosen for); a preview records nothing; generating the month
// again with nobody chosen clears the record, which puts them back on their
// team.
func TestGenerateMonth_RecordsTheMonthsTZ3People(t *testing.T) {
	repo := &fakeScheduleRepo{ledTeams: []string{"apollo"}}
	writer := &fakeRotaWriter{}
	svc := newTestRotaService(repo, writer, saasTestNow)
	req := generateReq("2026-11")
	req.NightCrew = map[string][]string{"apollo": {"apollo-02", " apollo-02 "}, "artemis": {"artemis-05"}}

	preview := req
	preview.DryRun = true
	if _, err := svc.GenerateMonth(leadCtx("apollo.lead@example.com"), preview); err != nil {
		t.Fatal(err)
	}
	if writer.calls != 0 {
		t.Fatalf("a preview must record nothing, got %d writes", writer.calls)
	}

	if _, err := svc.GenerateMonth(leadCtx("apollo.lead@example.com"), req); err != nil {
		t.Fatal(err)
	}
	got := writer.got
	if got.RotaCode != RotaSRESaaS || got.Month != "2026-11-01" {
		t.Fatalf("crew recorded for %s %s, want SRE_SAAS 2026-11-01", got.RotaCode, got.Month)
	}
	want := []repository.RotaNightCrewRow{{UserID: "apollo-02", TeamKey: "apollo"}, {UserID: "artemis-05", TeamKey: "artemis"}}
	if fmt.Sprint(got.NightCrew) != fmt.Sprint(want) {
		t.Fatalf("night crew: got %+v, want %+v", got.NightCrew, want)
	}

	again := generateReq("2026-11")
	again.Regenerate = true
	if _, err := svc.GenerateMonth(leadCtx("apollo.lead@example.com"), again); err != nil {
		t.Fatal(err)
	}
	if writer.got.Month != "2026-11-01" || len(writer.got.NightCrew) != 0 {
		t.Fatalf("regenerating with nobody chosen must clear the month's crew, got %s %+v", writer.got.Month, writer.got.NightCrew)
	}
}

func TestNightCrew_ListsEveryMonthAskedFor(t *testing.T) {
	writer := &fakeRotaWriter{crew: []repository.RotaNightCrewRow{
		{Month: "2026-11-01", UserID: "apollo-02", TeamKey: "apollo"},
		{Month: "2026-11-01", UserID: "artemis-05", TeamKey: "artemis"},
	}}
	svc := newTestRotaService(&fakeScheduleRepo{}, writer, saasTestNow)
	res, err := svc.NightCrew(leadCtx("viewer@example.com"), "sre_saas", "2026-10", "2026-12")
	if err != nil {
		t.Fatal(err)
	}
	if writer.crewAsked != [3]string{RotaSRESaaS, "2026-10-01", "2026-12-01"} {
		t.Fatalf("asked the store for %v", writer.crewAsked)
	}
	if len(res.Months) != 3 || res.Months[0].Month != "2026-10" || len(res.Months[0].Crew) != 0 ||
		len(res.Months[1].Crew) != 2 || res.Months[1].Crew[0].UserID != "apollo-02" || len(res.Months[2].Crew) != 0 {
		t.Fatalf("months: %+v", res.Months)
	}
	if res.Months[0].Crew == nil {
		t.Fatal("a month with nobody chosen must be an empty list, not null")
	}
}

func TestNightCrew_RefusesWhatItCannotRead(t *testing.T) {
	svc := newTestRotaService(&fakeScheduleRepo{}, &fakeRotaWriter{}, saasTestNow)
	ctx := leadCtx("viewer@example.com")
	for name, c := range map[string]struct {
		code, from, to string
		want           any
	}{
		"another rota":    {"SRE_IAAS", "2026-11", "2026-11", &apierror.NotFoundError{}},
		"bad from":        {"SRE_SAAS", "2026/11", "2026-11", &apierror.ValidationError{}},
		"bad to":          {"SRE_SAAS", "2026-11", "", &apierror.ValidationError{}},
		"to before from":  {"SRE_SAAS", "2026-11", "2026-10", &apierror.ValidationError{}},
		"too many months": {"SRE_SAAS", "2026-01", "2027-01", &apierror.ValidationError{}},
	} {
		_, err := svc.NightCrew(ctx, c.code, c.from, c.to)
		if err == nil || fmt.Sprintf("%T", err) != fmt.Sprintf("%T", c.want) {
			t.Errorf("%s: got %v (%T), want %T", name, err, err, c.want)
		}
	}
}

func TestGenerateMonth_ItsOwnEarlierLieuIsNotAvailability(t *testing.T) {
	// An earlier run's lieu for the weekend of 7 November, on someone who would
	// otherwise work that Monday: regenerating must not read it as leave.
	note := saasLieuNote("2026-11-07")
	ends := "2026-11-10"
	own := domain.ScheduleAbsence{
		ID:       "lieu-own",
		Engineer: domain.ScheduleEngineer{UserID: "artemis-03"}, TeamKey: "artemis",
		KindCode: "LIEU_LEAVE", StartsOn: "2026-11-09", EndsOn: &ends, Note: &note,
	}
	other := own
	other.ID = "lieu-other"
	otherNote := "booked by the lead"
	other.Note = &otherNote
	// Lieu a lead booked by hand with the very note the generator writes is
	// still the lead's: only the generator's own rows are set aside.
	sameNote := own
	sameNote.ID = "lieu-by-hand"

	plan := func(abs ...domain.ScheduleAbsence) map[string]bool {
		repo := &fakeScheduleRepo{ledTeams: []string{"artemis"}, absences: abs}
		writer := &fakeRotaWriter{owned: repository.GeneratedRowIDs{Absences: map[string]bool{"lieu-own": true}}}
		svc := newTestRotaService(repo, writer, saasTestNow)
		req := generateReq("2026-11")
		req.DryRun = true
		res, err := svc.GenerateMonth(leadCtx("artemis.lead@example.com"), req)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]bool{}
		for _, turn := range res.Turns {
			if turn.UserID == "artemis-03" {
				out[turn.RotaDate] = true
			}
		}
		return out
	}
	// Leave a lead booked is respected; the generator's own is not leave.
	if days := plan(other); days["2026-11-09"] || days["2026-11-10"] {
		t.Fatalf("worked through leave a lead booked: %v", days)
	}
	if days := plan(sameNote); days["2026-11-09"] || days["2026-11-10"] {
		t.Fatalf("worked through lieu a lead booked with the generator's note: %v", days)
	}
	// The generator's own lieu is ignored: the month is the one it would be with
	// no absence at all.
	if fmt.Sprint(plan(own)) != fmt.Sprint(plan()) {
		t.Fatalf("the generator's own earlier lieu changed the month: %v vs %v", plan(own), plan())
	}
}

// The SaaS Night cover: people a lead moved onto it are the month's TZ3 crew
// when nobody is chosen, work nothing but TZ3 while the move lasts, and have
// their nights filed under it; a day of the month the move does not cover is
// left for a lead, not given a day zone around the crew.
func TestGenerateMonth_TheNightCoverIsTheMonthsTZ3Crew(t *testing.T) {
	repo := &fakeScheduleRepo{ledTeams: []string{"apollo"}}
	writer := &fakeRotaWriter{}
	svc := newTestRotaService(repo, writer, saasTestNow)
	rota := RotaSRESaaS
	night := "saas-night-cover"
	repo.catalogue.Teams = append(repo.catalogue.Teams, domain.ScheduleTeam{Key: night, Name: "SaaS Night cover", Family: "SRE", RotaCode: &rota})
	repo.catalogue.AbsenceKinds = append(repo.catalogue.AbsenceKinds, domain.ScheduleAbsenceKind{
		Code: "SRE_NIGHT_COVER", MovesToTeamKey: &night, WorksRotaThere: true,
	})
	move := func(id, home, from, to string) domain.ScheduleAbsence {
		h := home
		return domain.ScheduleAbsence{
			ID: "move-" + id, Engineer: domain.ScheduleEngineer{UserID: id}, TeamKey: night, HomeTeamKey: &h,
			KindCode: "SRE_NIGHT_COVER", StartsOn: from, EndsOn: &to,
		}
	}
	repo.absences = []domain.ScheduleAbsence{
		move("apollo-03", "apollo", "2026-11-01", "2026-11-30"),
		move("artemis-04", "artemis", "2026-11-01", "2027-01-31"),
		move("apollo-05", "apollo", "2026-11-16", "2027-02-28"),
	}

	if _, err := svc.GenerateMonth(leadCtx("apollo.lead@example.com"), generateReq("2026-11")); err != nil {
		t.Fatal(err)
	}
	crew := map[string]bool{"apollo-03": true, "artemis-04": true, "apollo-05": true}
	tz3 := 0
	for _, turn := range writer.got.Turns {
		if turn.ShiftCode == saasShiftTZ3 {
			tz3++
			if !crew[turn.UserID] {
				t.Fatalf("TZ3 went outside the Night cover: %+v", turn)
			}
			if turn.TeamKey != night {
				t.Fatalf("a Night cover night is filed under %s, want %s: %+v", turn.TeamKey, night, turn)
			}
			if turn.UserID == "apollo-05" && turn.RotaDate < "2026-11-16" {
				t.Fatalf("apollo-05 is on the Night cover from 16 Nov, got a night before it: %+v", turn)
			}
			continue
		}
		if crew[turn.UserID] {
			t.Fatalf("somebody on the Night cover got a day turn or day hours: %+v", turn)
		}
	}
	if tz3 == 0 {
		t.Fatal("no TZ3 turns at all; the Night cover should have worked the nights")
	}
	want := []repository.RotaNightCrewRow{
		{UserID: "apollo-03", TeamKey: "apollo"}, {UserID: "apollo-05", TeamKey: "apollo"}, {UserID: "artemis-04", TeamKey: "artemis"},
	}
	if fmt.Sprint(writer.got.NightCrew) != fmt.Sprint(want) {
		t.Fatalf("night crew recorded: got %+v, want %+v", writer.got.NightCrew, want)
	}
}

func TestSetSpecialRotation(t *testing.T) {
	s := func(v string) *string { return &v }
	cases := []struct {
		name         string
		ctx          context.Context
		starts, ends *string
		want         any
	}{
		{"on with an end", leadCtx("apollo.lead@example.com"), s("2026-12-20"), s("2027-01-05"), nil},
		{"on until switched off", leadCtx("apollo.lead@example.com"), s("2026-12-20"), nil, nil},
		{"off", leadCtx("apollo.lead@example.com"), nil, nil, nil},
		{"end before start", leadCtx("apollo.lead@example.com"), s("2026-12-20"), s("2026-12-01"), &apierror.ValidationError{}},
		{"end without start", leadCtx("apollo.lead@example.com"), nil, s("2026-12-01"), &apierror.ValidationError{}},
		{"not a date", leadCtx("apollo.lead@example.com"), s("20-12-2026"), nil, &apierror.ValidationError{}},
		{"an engineer", leadCtx("apollo.eng01@example.com"), s("2026-12-20"), nil, &apierror.ForbiddenError{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &fakeScheduleRepo{}
			if tc.want == nil {
				repo.ledTeams = []string{"apollo"}
			}
			writer := &fakeRotaWriter{}
			svc := newTestRotaService(repo, writer, saasTestNow)
			got, err := svc.SetSpecialRotation(tc.ctx, domain.SetRotaSpecialRotationRequest{RotaCode: "sre_saas", StartsOn: tc.starts, EndsOn: tc.ends})
			switch want := tc.want.(type) {
			case nil:
				if err != nil {
					t.Fatalf("want ok, got %v", err)
				}
				if writer.specialCalls != 1 {
					t.Fatalf("written %d times, want once", writer.specialCalls)
				}
				for i, c := range []struct {
					name          string
					want, written *string
					answered      *string
				}{
					{"startsOn", tc.starts, writer.special[0], got.SpecialStartsOn},
					{"endsOn", tc.ends, writer.special[1], got.SpecialEndsOn},
				} {
					if !sameDate(c.want, c.written) || !sameDate(c.want, c.answered) {
						t.Fatalf("[%d] %s: asked %v, written %v, answered %v", i, c.name, specialDate(c.want), specialDate(c.written), specialDate(c.answered))
					}
				}
			case *apierror.ValidationError:
				if !errors.As(err, &want) {
					t.Fatalf("want 400, got %v", err)
				}
				if writer.specialCalls != 0 {
					t.Fatal("a refused request was written")
				}
			case *apierror.ForbiddenError:
				if !errors.As(err, &want) {
					t.Fatalf("want 403, got %v", err)
				}
				if writer.specialCalls != 0 {
					t.Fatal("a refused request was written")
				}
			}
		})
	}
}

// Days already over are not re-read: a new start before today, or an end
// moved before yesterday, is refused; a running span keeps its own start and
// may end yesterday; a typo'd year is refused. Today is 2026-10-09.
func TestSetSpecialRotation_KeepsThePast(t *testing.T) {
	s := func(v string) *string { return &v }
	cases := []struct {
		name                     string
		storedStarts, storedEnds *string
		starts, ends             *string
		ok                       bool
	}{
		{"starts today", nil, nil, s("2026-10-09"), nil, true},
		{"a new start in the past", nil, nil, s("2026-10-01"), nil, false},
		{"a running span keeps its start, its end changed", s("2026-10-01"), nil, s("2026-10-01"), s("2026-10-20"), true},
		{"a running span ends yesterday", s("2026-10-01"), nil, s("2026-10-01"), s("2026-10-08"), true},
		{"a running span cut back over past days", s("2026-10-01"), nil, s("2026-10-01"), s("2026-10-05"), false},
		{"a running span's start moved earlier", s("2026-10-05"), nil, s("2026-10-01"), nil, false},
		{"an over span re-sent unchanged", s("2026-09-01"), s("2026-09-05"), s("2026-09-01"), s("2026-09-05"), true},
		{"an over span extended over past days", s("2026-09-01"), s("2026-09-05"), s("2026-09-01"), s("2026-10-20"), false},
		{"an over span left running", s("2026-09-01"), s("2026-09-05"), s("2026-09-01"), nil, false},
		{"a span that ended yesterday extended", s("2026-10-01"), s("2026-10-08"), s("2026-10-01"), s("2026-10-20"), true},
		{"switched off while running", s("2026-10-01"), nil, nil, nil, true},
		{"a typo'd year", nil, nil, s("9999-12-31"), nil, false},
		{"a typo'd year in the end", nil, nil, s("2026-12-20"), s("0027-01-05"), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &fakeScheduleRepo{ledTeams: []string{"apollo"}}
			writer := &fakeRotaWriter{}
			svc := newTestRotaService(repo, writer, saasTestNow)
			repo.catalogue.Rotas = append(repo.catalogue.Rotas,
				domain.ScheduleRota{Code: "SRE_SAAS", Family: "SRE", SpecialStartsOn: tc.storedStarts, SpecialEndsOn: tc.storedEnds})
			_, err := svc.SetSpecialRotation(leadCtx("apollo.lead@example.com"),
				domain.SetRotaSpecialRotationRequest{RotaCode: "SRE_SAAS", StartsOn: tc.starts, EndsOn: tc.ends})
			var ve *apierror.ValidationError
			switch {
			case tc.ok && err != nil:
				t.Fatalf("want ok, got %v", err)
			case !tc.ok && !errors.As(err, &ve):
				t.Fatalf("want 400, got %v", err)
			case !tc.ok && writer.specialCalls != 0:
				t.Fatal("a refused request was written")
			case tc.ok && (!sameDate(writer.specialRead[0], tc.storedStarts) || !sameDate(writer.specialRead[1], tc.storedEnds)):
				// The write carries the span the check read, so it can refuse
				// one another switch replaced in the meantime.
				t.Fatalf("write carried read span %v..%v, want the stored %v..%v",
					specialDate(writer.specialRead[0]), specialDate(writer.specialRead[1]),
					specialDate(tc.storedStarts), specialDate(tc.storedEnds))
			}
		})
	}
}

// specialDate prints an optional date, <nil> for none.
func specialDate(s *string) string {
	if s == nil {
		return "<nil>"
	}
	return *s
}

// sameDate compares two optional dates by value; nil only equals nil.
func sameDate(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func TestScheduleRota_SpecialOn(t *testing.T) {
	s := func(v string) *string { return &v }
	r := domain.ScheduleRota{SpecialStartsOn: s("2026-12-20"), SpecialEndsOn: s("2026-12-22")}
	for day, want := range map[string]bool{"2026-12-19": false, "2026-12-20": true, "2026-12-22": true, "2026-12-23": false} {
		if r.SpecialOn(day) != want {
			t.Errorf("%s: want %v", day, want)
		}
	}
	if (domain.ScheduleRota{}).SpecialOn("2026-12-20") {
		t.Error("off, yet on")
	}
	if !(domain.ScheduleRota{SpecialStartsOn: s("2026-12-20")}).SpecialOn("2027-06-01") {
		t.Error("open-ended span ended")
	}
}

// The write carries the span the month was planned against, so the
// repository can refuse it if the span changed before it took the rota's
// lock; with no span on, it carries none.
func TestGenerateMonth_CarriesTheSpecialRotationItWasPlannedFor(t *testing.T) {
	for _, tc := range []struct {
		name         string
		starts, ends *string
	}{
		{"on", importStr("2026-11-04"), importStr("2026-11-06")},
		{"on with no end", importStr("2026-11-04"), nil},
		{"off", nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &fakeScheduleRepo{ledTeams: []string{"apollo"}}
			writer := &fakeRotaWriter{}
			svc := newTestRotaService(repo, writer, saasTestNow)
			repo.catalogue.Rotas = append(repo.catalogue.Rotas,
				domain.ScheduleRota{Code: "SRE_SAAS", Family: "SRE", SpecialStartsOn: tc.starts, SpecialEndsOn: tc.ends})
			if _, err := svc.GenerateMonth(leadCtx("apollo.lead@example.com"), generateReq("2026-11")); err != nil {
				t.Fatal(err)
			}
			got := writer.got
			if got.RotaCode != RotaSRESaaS || optionalStr(got.SpecialStartsOn) != optionalStr(tc.starts) || optionalStr(got.SpecialEndsOn) != optionalStr(tc.ends) {
				t.Fatalf("write carried %s %q..%q, want %q..%q", got.RotaCode, optionalStr(got.SpecialStartsOn), optionalStr(got.SpecialEndsOn), optionalStr(tc.starts), optionalStr(tc.ends))
			}
		})
	}
}

func optionalStr(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
