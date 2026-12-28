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

package holidayreminder

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/teamschedule"
)

type fakeClient struct {
	due      []teamschedule.DueHolidayReminder
	asked    string
	recorded []string
	admins   []teamschedule.RotaAdmin
	// recordErr fails RecordHolidayReminder; adminsErr fails RotaAdmins and
	// adminCalls counts its calls.
	recordErr  error
	adminsErr  error
	adminCalls int
}

// DueHolidayReminders notes the day it was asked about and returns the canned reminders.
func (f *fakeClient) DueHolidayReminders(_ context.Context, today string) ([]teamschedule.DueHolidayReminder, error) {
	f.asked = today
	return f.due, nil
}

// RecordHolidayReminder stores the team, date and stage it was given, or returns the configured error.
func (f *fakeClient) RecordHolidayReminder(_ context.Context, team, date, stage string) error {
	if f.recordErr != nil {
		return f.recordErr
	}
	f.recorded = append(f.recorded, team+" "+date+" "+stage)
	return nil
}

// RotaAdmins counts the call and returns the canned rota admins, or the configured error.
func (f *fakeClient) RotaAdmins(context.Context, string) ([]teamschedule.RotaAdmin, error) {
	f.adminCalls++
	if f.adminsErr != nil {
		return nil, f.adminsErr
	}
	return f.admins, nil
}

type sent struct {
	to, cc        []string
	subject, body string
}

type fakeSender struct {
	mails []sent
	fail  bool
}

// SendEmail records the mail it was given, or fails when the fake is set to fail.
func (f *fakeSender) SendEmail(_ context.Context, to, cc []string, subject, body string) error {
	if f.fail {
		return errors.New("down")
	}
	f.mails = append(f.mails, sent{to, cc, subject, body})
	return nil
}

// reminder builds a due notice for the Atlas team's holiday, addressed to the given recipients.
func reminder(recipients ...teamschedule.HolidayRecipient) teamschedule.DueHolidayReminder {
	return teamschedule.DueHolidayReminder{
		Stage: "notice", DaysBefore: 14,
		Availability: teamschedule.HolidayAvailability{
			TeamKey: "atlas", TeamName: "Atlas", Date: "2026-11-30",
			Titles: []string{"Il Full Moon Poya Day"}, Countries: []string{"Sri Lanka"},
			Members: []teamschedule.HolidayMember{
				{Name: "Ann <b>", Status: "TAGGED"}, {Name: "Ben", Status: "AVAILABLE"}, {Name: "Cal", Status: "AWAY", AwayKind: "AL"},
			},
			Uncovered: []teamschedule.HolidayTurn{{ShiftLabel: "Morning", Name: "Ann <b>"}},
		},
		Recipients: recipients,
	}
}

var lead = teamschedule.HolidayRecipient{Name: "Lead One", Email: "lead@example.com", Role: "lead"}

var colombo = func() *time.Location { z, _ := time.LoadLocation("Asia/Colombo"); return z }()

// TestRun_SendsAndRecordsEachNotice pins that a due notice is emailed to its lead with the holiday details, asks
// for the tag to be removed from whoever works with no confirmation step, and is then recorded once.
func TestRun_SendsAndRecordsEachNotice(t *testing.T) {
	c := &fakeClient{due: []teamschedule.DueHolidayReminder{reminder(lead)}}
	s := &fakeSender{}
	// 03:30 UTC is 09:00 in Colombo, the same calendar day.
	anchor := time.Date(2026, 11, 16, 3, 30, 0, 0, time.UTC)
	err := Run(c, s, Config{EmailsEnabled: true, Zone: colombo, Anchor: func() time.Time { return anchor },
		ScheduleURL: "https://portal.example.com/team-schedule"})(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if c.asked != "2026-11-16" {
		t.Errorf("asked for %s", c.asked)
	}
	if len(s.mails) != 1 || s.mails[0].to[0] != "lead@example.com" {
		t.Fatalf("mails %+v", s.mails)
	}
	m := s.mails[0]
	if !strings.Contains(m.subject, "Monday, 30 November 2026") || !strings.Contains(m.subject, "Atlas") {
		t.Errorf("subject %q", m.subject)
	}
	for _, want := range []string{"Dear Lead One,", "Ann &lt;b&gt;", "Off (Public holiday)", "Working", "Away (AL)",
		"Morning (Ann &lt;b&gt;)", "remove the Public holiday tag", "No confirmation is needed",
		"https://portal.example.com/team-schedule"} {
		if !strings.Contains(m.body, want) {
			t.Errorf("body lacks %q", want)
		}
	}
	// There is nothing to confirm any more, and nothing follows the notice.
	for _, gone := range []string{"Confirm team availability", "no more reminders", "Reminder"} {
		if strings.Contains(m.body, gone) || strings.Contains(m.subject, gone) {
			t.Errorf("mail still says %q", gone)
		}
	}
	if len(c.recorded) != 1 || c.recorded[0] != "atlas 2026-11-30 notice" {
		t.Errorf("recorded %v", c.recorded)
	}
}

// TestRun_CopiesTheCRERotaAdmins pins that every notice is copied (Cc) to the CRE rota admins, read once per
// run, never to an admin who is already a recipient, and not twice for the same address.
func TestRun_CopiesTheCRERotaAdmins(t *testing.T) {
	second := reminder(teamschedule.HolidayRecipient{Name: "Nova Lead", Email: "nova@example.com"})
	second.Availability.TeamKey, second.Availability.TeamName = "nova", "Nova"
	c := &fakeClient{
		due: []teamschedule.DueHolidayReminder{reminder(lead), second},
		admins: []teamschedule.RotaAdmin{
			{Name: "Admin", Email: "admin@example.com"}, {Name: "Lead One", Email: "LEAD@example.com"},
			{Name: "Admin again", Email: "Admin@Example.com"}, {Name: "No address", Email: " "},
		},
	}
	s := &fakeSender{}
	if err := Run(c, s, Config{EmailsEnabled: true})(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(s.mails) != 2 {
		t.Fatalf("mails %+v", s.mails)
	}
	if !slices.Equal(s.mails[0].cc, []string{"admin@example.com"}) {
		t.Errorf("Atlas cc %v, want the admin only (the lead is already in To)", s.mails[0].cc)
	}
	if !slices.Equal(s.mails[1].cc, []string{"admin@example.com", "LEAD@example.com"}) {
		t.Errorf("Nova cc %v, want both admins", s.mails[1].cc)
	}
	if c.adminCalls != 1 {
		t.Errorf("RotaAdmins called %d times, want 1 per run", c.adminCalls)
	}
}

// TestRun_UnreadableRotaAdminsStillSendsToTheLeads pins that a failed rota admins read does not hold back a
// team that has its own leads: the notice goes without the copy and is recorded, as the weekday rota reminders do.
func TestRun_UnreadableRotaAdminsStillSendsToTheLeads(t *testing.T) {
	c := &fakeClient{due: []teamschedule.DueHolidayReminder{reminder(lead)}, adminsErr: errors.New("timeout")}
	s := &fakeSender{}
	if err := Run(c, s, Config{EmailsEnabled: true})(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(s.mails) != 1 || s.mails[0].to[0] != "lead@example.com" || len(s.mails[0].cc) != 0 {
		t.Fatalf("mails %+v, want one to the lead without a copy", s.mails)
	}
	if len(c.recorded) != 1 {
		t.Errorf("recorded %v, want the notice recorded", c.recorded)
	}
}

// TestRun_NoLeadGoesToRotaAdmins_RedirectAndFailures pins that a team with no lead goes to the rota admins
// (not also copied to them), that the redirect inbox is honoured, that a failed send fails the run unrecorded,
// and that disabled emails do nothing.
func TestRun_NoLeadGoesToRotaAdmins_RedirectAndFailures(t *testing.T) {
	c := &fakeClient{due: []teamschedule.DueHolidayReminder{reminder()},
		admins: []teamschedule.RotaAdmin{{Name: "Admin", Email: "admin@example.com"}}}
	s := &fakeSender{}
	err := Run(c, s, Config{EmailsEnabled: true, RedirectTo: []string{"test@example.com"}})(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if s.mails[0].to[0] != "test@example.com" || !strings.Contains(s.mails[0].body, "admin@example.com") {
		t.Errorf("redirect: %+v", s.mails[0])
	}
	if len(s.mails[0].cc) != 0 {
		t.Errorf("cc %v: a redirected notice copies nobody", s.mails[0].cc)
	}

	direct := &fakeClient{due: []teamschedule.DueHolidayReminder{reminder()},
		admins: []teamschedule.RotaAdmin{{Name: "Admin", Email: "admin@example.com"}}}
	ds := &fakeSender{}
	if err := Run(direct, ds, Config{EmailsEnabled: true})(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(ds.mails[0].to, []string{"admin@example.com"}) || len(ds.mails[0].cc) != 0 {
		t.Errorf("no lead: to %v cc %v, want the admins in To and nobody copied", ds.mails[0].to, ds.mails[0].cc)
	}

	failing := &fakeClient{due: []teamschedule.DueHolidayReminder{reminder(teamschedule.HolidayRecipient{Email: "l@example.com"})}}
	if err := Run(failing, &fakeSender{fail: true}, Config{EmailsEnabled: true})(context.Background()); err == nil {
		t.Fatal("a failed send did not fail the run")
	}
	if len(failing.recorded) != 0 {
		t.Error("a failed send was recorded")
	}

	off := &fakeClient{due: []teamschedule.DueHolidayReminder{reminder()}}
	if err := Run(off, &fakeSender{}, Config{EmailsEnabled: false})(context.Background()); err != nil || off.asked != "" {
		t.Error("ALERTS_ENABLED=false still asked or sent")
	}
}

// TestRun_SentButNotRecordedFailsTheRun pins that a notice sent but not recorded fails the run with an error saying so.
func TestRun_SentButNotRecordedFailsTheRun(t *testing.T) {
	c := &fakeClient{due: []teamschedule.DueHolidayReminder{reminder(teamschedule.HolidayRecipient{Email: "l@example.com"})},
		recordErr: errors.New("entity service down")}
	s := &fakeSender{}
	err := Run(c, s, Config{EmailsEnabled: true})(context.Background())
	if err == nil {
		t.Fatal("a notice sent but not recorded did not fail the run")
	}
	if !strings.Contains(err.Error(), "sent but not recorded") {
		t.Errorf("error %q does not say it was sent but not recorded", err)
	}
	if len(s.mails) != 1 {
		t.Errorf("mails %d, want 1 (the send happened)", len(s.mails))
	}
}

// TestRun_UnreadableRotaAdminsIsNamedAndTriedAgain pins that a team with nobody but the rota admins to send to
// fails the run naming the failed read, and that the read is tried again for the next such team.
func TestRun_UnreadableRotaAdminsIsNamedAndTriedAgain(t *testing.T) {
	second := reminder()
	second.Availability.TeamKey, second.Availability.TeamName = "nova", "Nova"
	c := &fakeClient{due: []teamschedule.DueHolidayReminder{reminder(), second}, adminsErr: errors.New("timeout")}
	err := Run(c, &fakeSender{}, Config{EmailsEnabled: true})(context.Background())
	if err == nil {
		t.Fatal("unreadable rota admins did not fail the run")
	}
	if !strings.Contains(err.Error(), "CRE rota admins unreadable: timeout") || strings.Contains(err.Error(), "nobody to send to") {
		t.Errorf("error %q hides the read failure", err)
	}
	if c.adminCalls < 2 {
		t.Errorf("RotaAdmins called %d times, want it tried again for the second team", c.adminCalls)
	}
}

// TestSubjectAndStageLine_OlderStagesReadAsTheNotice pins that a follow-up stage an older entity-service may
// still return reads as the single notice (no "Reminder" wording, which promised a confirmation step).
func TestSubjectAndStageLine_OlderStagesReadAsTheNotice(t *testing.T) {
	for _, stage := range []string{"notice", "week", "two_days", "one_day"} {
		r := reminder(lead)
		r.Stage, r.DaysBefore = stage, 3
		if got := Subject(r); !strings.HasPrefix(got, "[CRE] Public holiday on Monday, 30 November 2026") {
			t.Errorf("%s: subject %q", stage, got)
		}
		if got := Render(r, "all", ""); !strings.Contains(got, "The holiday is in 3 days.") {
			t.Errorf("%s: body lacks the days left", stage)
		}
	}
}

// TestRun_TryoutRecordsNothing pins that a tryout sends to its redirect list
// and records no stage, so the real audience still gets that reminder later.
func TestRun_TryoutRecordsNothing(t *testing.T) {
	c := &fakeClient{due: []teamschedule.DueHolidayReminder{
		reminder(teamschedule.HolidayRecipient{Name: "Lead One", Email: "lead@example.com", Role: "lead"}),
	}}
	s := &fakeSender{}
	anchor := time.Date(2026, 11, 16, 3, 30, 0, 0, time.UTC)
	err := Run(c, s, Config{EmailsEnabled: true, Zone: colombo, Anchor: func() time.Time { return anchor },
		RedirectTo: []string{"debug@example.com"}, Tryout: true})(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(s.mails) != 1 || s.mails[0].to[0] != "debug@example.com" {
		t.Fatalf("mails %+v; want one, to the debug list", s.mails)
	}
	if len(c.recorded) != 0 {
		t.Errorf("recorded %v; a tryout must not consume the stage", c.recorded)
	}
}
