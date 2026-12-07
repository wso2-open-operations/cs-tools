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

package rotareminder

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/teamschedule"
)

// The weekday rota check copies the leads of each team that takes the Evening
// and has nobody on it that day, when the Evening is short. A team "takes" it
// when one of its people was on it in the eight weeks before. The Morning and
// the weekend are the rota admins' to fill, so their emails copy no lead.

var leadABTs = []string{"alpha", "bravo", "charlie", "delta", "echo", "foxtrot", "golf"}

// leadCatalogue is the seven ABT teams and Americas, each with a lead and an
// engineer; Alpha has two leads and Americas a head above its lead.
func leadCatalogue() []teamschedule.Team {
	var teams []teamschedule.Team
	for _, k := range leadABTs {
		teams = append(teams, teamschedule.Team{Key: k, Name: strings.ToUpper(k[:1]) + k[1:], Members: []teamschedule.TeamMember{
			{Name: "Lead " + k, Email: "lead." + k + "@example.com", Role: "lead"},
			{Name: "Eng " + k, Email: "eng." + k + "@example.com", Role: "engineer"},
		}})
	}
	teams[0].Members = append(teams[0].Members, teamschedule.TeamMember{Name: "Second alpha", Email: "second.alpha@example.com", Role: "lead"})
	teams = append(teams, teamschedule.Team{Key: "americas", Name: "Americas",
		Members: []teamschedule.TeamMember{{Name: "Lead americas", Email: "lead.americas@example.com", Role: "lead"}},
		Heads:   []teamschedule.TeamMember{{Name: "Hal Head", Email: "hal@example.com", Role: "americas_team_lead"}},
	})
	return teams
}

// onShift is one person of team on code on rotaDate.
func onShift(team, code, rotaDate string) teamschedule.Assignment {
	return assignment("P "+team, "p."+team+"@example.com", team, code, rotaDate, rotaDate+" 06:00", rotaDate+" 21:00")
}

// rotationHistory is each team on code on one day of the weeks before.
func rotationHistory(code, rotaDate string, teams ...string) []teamschedule.Assignment {
	var out []teamschedule.Assignment
	for _, k := range teams {
		out = append(out, onShift(k, code, rotaDate))
	}
	return out
}

// shortEvening is Monday 7 December with Alpha, Bravo and Charlie on the
// Evening (3 of 7), every ABT team on it in the weeks before.
func shortEvening() *fakeRota {
	var day []teamschedule.Assignment
	for _, k := range leadABTs[:3] {
		day = append(day, onShift(k, "CRE_EVENING", "2026-12-07"))
	}
	return &fakeRota{assignments: day, teams: leadCatalogue(),
		history: rotationHistory("CRE_EVENING", "2026-11-30", leadABTs...)}
}

func eveningCheckConfig() Config {
	cfg := config("2026-12-05 17:00", weekdayRotations)
	cfg.WeekdayRequired = map[string]int{"CRE_EVENING": 7}
	cfg.Task = "rota_weekday_mark_check"
	cfg.Copy = []string{"copy@example.com"}
	cfg.MarkCheckCopy = []string{"markcheck@example.com"}
	return cfg
}

var leadAdmins = []teamschedule.RotaAdmin{{Name: "Ria", Email: "ria@example.com"}}

// Saturday's check of Monday: the four teams that take the Evening and have
// nobody on it are named in the table and their leads copied, after the copy
// lists. Their engineers, the leads of the teams that did mark, and Americas
// (never on the Evening) are not.
func TestMarkCheck_CopiesTheLeadsOfTeamsWithNobodyMarked(t *testing.T) {
	rota := shortEvening()
	mail := &fakeEmail{}
	if err := WeekdayMarkCheck(rota, &fakeStore{admins: leadAdmins}, mail, eveningCheckConfig())(context.Background()); err != nil {
		t.Fatalf("handler: %v", err)
	}
	if rota.historyFrom != "2026-10-12" || rota.historyTo != "2026-12-06" {
		t.Errorf("history read %s..%s, want the eight weeks before Monday: 2026-10-12..2026-12-06", rota.historyFrom, rota.historyTo)
	}
	if len(mail.sent) != 1 {
		t.Fatalf("sent %d emails, want one: %+v", len(mail.sent), mail.sent)
	}
	got := mail.sent[0]
	if strings.Join(got.to, ",") != "ria@example.com" {
		t.Errorf("to %v, want the rota admin only", got.to)
	}
	if want := "copy@example.com,markcheck@example.com,lead.delta@example.com,lead.echo@example.com,lead.foxtrot@example.com,lead.golf@example.com"; strings.Join(got.cc, ",") != want {
		t.Errorf("cc = %v\nwant %s", got.cc, want)
	}
	for _, s := range []string{
		`<th align="left">Teams not marked</th>`,
		row("Monday, 7 December", "Evening Rotation", "3", "7", "Delta, Echo, Foxtrot, Golf"),
		"This email goes to the CRE rota admins, copied to the leads of the teams not marked.",
	} {
		if !strings.Contains(got.body, s) {
			t.Errorf("body lacks %q\n%s", s, got.body)
		}
	}
}

// A lead who is a rota admin is not copied as well, and a person leading two
// short teams is copied once.
func TestMarkCheck_EachLeadIsAddressedOnce(t *testing.T) {
	rota := shortEvening()
	for i := range rota.teams {
		if rota.teams[i].Key == "foxtrot" {
			rota.teams[i].Members[0].Email = "LEAD.echo@example.com" // Echo's lead leads Foxtrot too
		}
	}
	store := &fakeStore{admins: []teamschedule.RotaAdmin{{Name: "Ria", Email: "ria@example.com"}, {Name: "Lead golf", Email: "lead.golf@example.com"}}}
	mail := &fakeEmail{}
	if err := WeekdayMarkCheck(rota, store, mail, eveningCheckConfig())(context.Background()); err != nil {
		t.Fatalf("handler: %v", err)
	}
	if len(mail.sent) != 1 {
		t.Fatalf("sent %d emails", len(mail.sent))
	}
	if want := "copy@example.com,markcheck@example.com,lead.delta@example.com,lead.echo@example.com"; strings.Join(mail.sent[0].cc, ",") != want {
		t.Errorf("cc = %v\nwant %s", mail.sent[0].cc, want)
	}
}

// When the weeks before cannot be read, the rota admins are still warned, as
// before, with no team named and no lead copied.
func TestMarkCheck_AFailedHistoryReadStillWarnsTheAdmins(t *testing.T) {
	rota := shortEvening()
	rota.history, rota.historyErr = nil, errors.New("entity-service down")
	mail := &fakeEmail{}
	if err := WeekdayMarkCheck(rota, &fakeStore{admins: leadAdmins}, mail, eveningCheckConfig())(context.Background()); err != nil {
		t.Fatalf("handler: %v, want the warning sent anyway", err)
	}
	if len(mail.sent) != 1 {
		t.Fatalf("sent %d emails", len(mail.sent))
	}
	got := mail.sent[0]
	if strings.Join(got.cc, ",") != "copy@example.com,markcheck@example.com" {
		t.Errorf("cc = %v, want the copy lists only", got.cc)
	}
	if !strings.Contains(got.body, row("Monday, 7 December", "Evening Rotation", "3", "7", "-")) ||
		!strings.Contains(got.body, "This email goes to the CRE rota admins.") {
		t.Errorf("body:\n%s", got.body)
	}
}

// A fully marked day sends nothing and does not read the weeks before.
func TestMarkCheck_AFullyMarkedDayReadsNoHistory(t *testing.T) {
	rota := shortEvening()
	for _, k := range leadABTs[3:] {
		rota.assignments = append(rota.assignments, onShift(k, "CRE_EVENING", "2026-12-07"))
	}
	mail := &fakeEmail{}
	if err := WeekdayMarkCheck(rota, &fakeStore{admins: leadAdmins}, mail, eveningCheckConfig())(context.Background()); err != nil {
		t.Fatalf("handler: %v", err)
	}
	if len(mail.sent) != 0 || rota.historyTo != "" {
		t.Errorf("sent %d emails, history read to %q; want neither", len(mail.sent), rota.historyTo)
	}
}

// With the reminders redirected to a test inbox, nobody is copied; the leads
// are named among the intended recipients.
func TestMarkCheck_ARedirectedRunCopiesNoLead(t *testing.T) {
	cfg := eveningCheckConfig()
	cfg.RedirectTo = []string{"inbox@example.com"}
	mail := &fakeEmail{}
	if err := WeekdayMarkCheck(shortEvening(), &fakeStore{admins: leadAdmins}, mail, cfg)(context.Background()); err != nil {
		t.Fatalf("handler: %v", err)
	}
	if len(mail.sent) != 1 || strings.Join(mail.sent[0].to, ",") != "inbox@example.com" || len(mail.sent[0].cc) != 0 ||
		!strings.Contains(mail.sent[0].body, "lead.delta@example.com") {
		t.Fatalf("sent %+v", mail.sent)
	}
}

// Only the Evening names teams and copies their leads. A Morning that is
// short too (when a minimum is set for it) is listed as before, with "-", and
// the teams that usually take it are not copied.
func TestMarkCheck_OnlyTheEveningCopiesTeamLeads(t *testing.T) {
	rota := shortEvening()
	rota.history = append(rota.history, rotationHistory("CRE_MORNING", "2026-11-30", "alpha", "bravo")...)
	cfg := eveningCheckConfig()
	cfg.WeekdayRequired = map[string]int{"CRE_MORNING": 2, "CRE_EVENING": 7}
	mail := &fakeEmail{}
	if err := WeekdayMarkCheck(rota, &fakeStore{admins: leadAdmins}, mail, cfg)(context.Background()); err != nil {
		t.Fatalf("handler: %v", err)
	}
	if len(mail.sent) != 1 {
		t.Fatalf("sent %d emails", len(mail.sent))
	}
	got := mail.sent[0]
	if want := "copy@example.com,markcheck@example.com,lead.delta@example.com,lead.echo@example.com,lead.foxtrot@example.com,lead.golf@example.com"; strings.Join(got.cc, ",") != want {
		t.Errorf("cc = %v\nwant %s", got.cc, want)
	}
	for _, s := range []string{
		row("Monday, 7 December", "Morning Rotation", "0", "2", "-"),
		row("Monday, 7 December", "Evening Rotation", "3", "7", "Delta, Echo, Foxtrot, Golf"),
	} {
		if !strings.Contains(got.body, s) {
			t.Errorf("body lacks %q\n%s", s, got.body)
		}
	}
}

// A short Morning alone copies no lead, names no team and does not read the
// weeks before.
func TestMarkCheck_AShortMorningAloneCopiesNoLead(t *testing.T) {
	rota := shortEvening()
	rota.history = rotationHistory("CRE_MORNING", "2026-11-30", "alpha", "bravo")
	cfg := eveningCheckConfig()
	cfg.WeekdayRequired = map[string]int{"CRE_MORNING": 2}
	mail := &fakeEmail{}
	if err := WeekdayMarkCheck(rota, &fakeStore{admins: leadAdmins}, mail, cfg)(context.Background()); err != nil {
		t.Fatalf("handler: %v", err)
	}
	if len(mail.sent) != 1 || strings.Join(mail.sent[0].cc, ",") != "copy@example.com,markcheck@example.com" ||
		!strings.Contains(mail.sent[0].body, row("Monday, 7 December", "Morning Rotation", "0", "2", "-")) ||
		!strings.Contains(mail.sent[0].body, "This email goes to the CRE rota admins.") {
		t.Fatalf("sent %+v", mail.sent)
	}
	if rota.historyTo != "" {
		t.Errorf("read the weeks before (to %s) for a Morning", rota.historyTo)
	}
}

// shortWeekend is 12-13 December: Saturday's LK Weekend has Alpha and Bravo
// (2 of 3), Sunday's Americas Weekend nobody. In the weeks before, every ABT
// team took the LK Weekend and Americas the Americas Weekend.
func shortWeekend() *fakeRota {
	day := []teamschedule.Assignment{
		onShift("alpha", "CRE_WEEKEND", "2026-12-12"), onShift("bravo", "CRE_WEEKEND", "2026-12-12"),
		onShift("echo", "CRE_WEEKEND", "2026-12-13"), onShift("foxtrot", "CRE_WEEKEND", "2026-12-13"), onShift("golf", "CRE_WEEKEND", "2026-12-13"),
		assignment("Amy", "amy@example.com", "americas", "CRE_WEEKEND_NIGHT", "2026-12-12", "2026-12-12 21:00", "2026-12-13 06:00"),
	}
	history := append(rotationHistory("CRE_WEEKEND", "2026-11-28", leadABTs...),
		rotationHistory("CRE_WEEKEND_NIGHT", "2026-11-28", "americas")...)
	return &fakeRota{assignments: day, teams: leadCatalogue(), history: history}
}

func shortWeekendConfig(now, task string) Config {
	cfg := weekendConfig(now, task)
	cfg.Copy = []string{"copy@example.com"}
	return cfg
}

// The weekend is the rota admins' to fill: Monday's notice about a short
// weekend goes to them as before, with no team column and no lead copied, and
// the weeks before are not read.
func TestWeekendNotice_CopiesNoTeamLead(t *testing.T) {
	rota := shortWeekend()
	mail := &fakeEmail{}
	if err := WeekendNotice(rota, &fakeStore{admins: leadAdmins}, mail, shortWeekendConfig("2026-12-07 09:00", "rota_weekend_notice"))(context.Background()); err != nil {
		t.Fatalf("handler: %v", err)
	}
	if len(mail.sent) != 1 {
		t.Fatalf("sent %d emails, want only the admin email", len(mail.sent))
	}
	got := mail.sent[0]
	if strings.Join(got.cc, ",") != "copy@example.com" {
		t.Errorf("cc = %v, want the copy list only", got.cc)
	}
	if strings.Contains(got.body, "Teams not marked") || !strings.Contains(got.body, row("Saturday, 12 December", "LK Weekend Rotation", "2", "3")) ||
		!strings.Contains(got.body, "This email goes to the CRE rota admins.") {
		t.Errorf("body:\n%s", got.body)
	}
	if rota.historyTo != "" {
		t.Errorf("read the weeks before (to %s) for the weekend", rota.historyTo)
	}
}

// Friday's email to the rota admins copies no lead either.
func TestWeekendReminder_FridayCopiesNoTeamLead(t *testing.T) {
	mail := &fakeEmail{}
	if err := WeekendReminder(shortWeekend(), &fakeStore{admins: leadAdmins}, mail, shortWeekendConfig("2026-12-11 09:00", "rota_weekend_reminder"))(context.Background()); err != nil {
		t.Fatalf("handler: %v", err)
	}
	admin := emailWith(t, mail.sent, "Action needed")
	if strings.Join(admin.cc, ",") != "copy@example.com" || strings.Contains(admin.body, "Teams not marked") {
		t.Errorf("admin email cc %v\n%s", admin.cc, admin.body)
	}
}

func TestTeamLeads_LeavesOutAddressesThatAreNotPlain(t *testing.T) {
	team := teamschedule.Team{
		Key: "alpha",
		Members: []teamschedule.TeamMember{
			{Email: "lead.ok@example.com", Role: "lead"},
			{Email: "a@example.com, b@example.com", Role: "lead"},
			{Email: "lead@example.com\r\nBcc: x@example.com", Role: "lead"},
			{Email: "Name <named@example.com>", Role: "lead"},
			{Email: "engineer@example.com", Role: "engineer"},
		},
		Heads: []teamschedule.TeamMember{{Email: " head@example.com "}, {Email: ""}},
	}
	got := teamLeads(team)
	want := []string{"lead.ok@example.com", "head@example.com"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("teamLeads = %v, want %v", got, want)
	}
}

// A lead or head who has left stays on the team in the catalogue (the roster
// still shows them) but is marked inactive, and is not copied. An
// entity-service that does not say yet is read as active, so either service
// can be deployed first.
func TestTeamLeads_LeavesOutLeadsWhoAreNotActive(t *testing.T) {
	no, yes := false, true
	team := teamschedule.Team{
		Key: "alpha",
		Members: []teamschedule.TeamMember{
			{Email: "lead.left@example.com", Role: "lead", IsActive: &no},
			{Email: "lead.here@example.com", Role: "lead", IsActive: &yes},
			{Email: "lead.unsaid@example.com", Role: "lead"},
		},
		Heads: []teamschedule.TeamMember{
			{Email: "head.left@example.com", IsActive: &no},
			{Email: "head.here@example.com"},
		},
	}
	got := teamLeads(team)
	want := []string{"lead.here@example.com", "lead.unsaid@example.com", "head.here@example.com"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("teamLeads = %v, want %v", got, want)
	}
}

// The catalogue's leads name every lead of a team, including one who also
// holds a management role on another team and so is in neither members nor
// heads. When sent it is the whole answer; members and heads are read only
// from an entity-service that does not send it yet.
func TestTeamLeads_ReadsTheTeamsLeadsWhenSent(t *testing.T) {
	no := false
	team := teamschedule.Team{
		Key:     "alpha",
		Members: []teamschedule.TeamMember{{Email: "lead.member@example.com", Role: "lead"}},
		Heads:   []teamschedule.TeamMember{{Email: "head@example.com", Role: "americas_team_lead"}},
		Leads: []teamschedule.TeamMember{
			{Email: "lead.member@example.com", Role: "lead"},
			{Email: "lead.manager@example.com", Role: "lead"},
			{Email: "head@example.com", Role: "americas_team_lead"},
			{Email: "lead.left@example.com", Role: "lead", IsActive: &no},
			{Email: "Name <named@example.com>", Role: "lead"},
		},
	}
	want := []string{"lead.member@example.com", "lead.manager@example.com", "head@example.com"}
	if got := teamLeads(team); !reflect.DeepEqual(got, want) {
		t.Fatalf("teamLeads = %v, want %v", got, want)
	}
	// Sent and empty: the team has no lead, whatever members say.
	team.Leads = []teamschedule.TeamMember{}
	if got := teamLeads(team); len(got) != 0 {
		t.Fatalf("teamLeads with no leads = %v, want none", got)
	}
}

// A copy address with spaces around it is the same address as the lead's,
// so the lead is copied once; a blank entry is nobody.
func TestWithout_TrimsEachAddress(t *testing.T) {
	got := without([]string{" lead@example.com ", "LEAD@example.com", "  ", "other@example.com"}, []string{" Other@example.com"})
	want := []string{"lead@example.com"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("without = %q, want %q", got, want)
	}
}
