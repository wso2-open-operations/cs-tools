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
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/schedule"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/teamschedule"
)

func TestComingMonday(t *testing.T) {
	for _, c := range []struct{ today, want string }{
		{"2026-10-16", "2026-10-19"}, // Friday: the default run, three days ahead
		{"2026-10-17", "2026-10-19"}, // Saturday
		{"2026-10-18", "2026-10-19"}, // Sunday
		{"2026-10-19", "2026-10-26"}, // Monday: this Monday is under way, so next week's
		{"2026-10-15", "2026-10-19"}, // Thursday
		{"2026-12-31", "2027-01-04"}, // across a year end
	} {
		if got := ComingMonday(day(c.today)).Format(dateLayout); got != c.want {
			t.Errorf("ComingMonday(%s) = %s, want %s", c.today, got, c.want)
		}
	}
}

// mondayRota is Monday 19 October's Morning (with its on-call person) and
// Evening, plus a Friday Evening and a Tuesday Morning the Friday run must not
// announce: Friday's is Thursday's run's, Tuesday's is Monday's.
func mondayRota() *fakeRota {
	return &fakeRota{assignments: []teamschedule.Assignment{
		assignment("Fay", "fay@example.com", "vega", "CRE_EVENING", "2026-10-16", "2026-10-16 18:00", "2026-10-16 21:00"),
		assignment("Ann", "ann@example.com", "vega", "CRE_MORNING", "2026-10-19", "2026-10-19 06:00", "2026-10-19 09:00"),
		assignment("Ben", "ben@example.com", "nova", "CRE_MORNING_OC", "2026-10-19", "2026-10-19 06:00", "2026-10-19 09:00"),
		assignment("Dee", "dee@example.com", "nova", "CRE_EVENING", "2026-10-19", "2026-10-19 18:00", "2026-10-19 21:00"),
		assignment("Tim", "tim@example.com", "orion", "CRE_MORNING", "2026-10-20", "2026-10-20 06:00", "2026-10-20 09:00"),
	}}
}

// Like Sunday's reminder, Friday's copies the rota admins on each window's
// email, never as guests of the event, and a tryout copies nobody.
func TestMondayReminder_CopiesTheRotaAdmins(t *testing.T) {
	cfg := config("2026-10-16 09:00", weekdayRotations)
	cfg.Invites, cfg.OrganizerEmail = true, "rota@example.com"
	cfg.Admins = fakeAdmins{admins: []teamschedule.RotaAdmin{{Name: "Ria", Email: "ria@example.com"}}}
	mail := &fakeEmail{}
	if err := MondayReminder(mondayRota(), mail, cfg)(context.Background()); err != nil {
		t.Fatalf("handler: %v", err)
	}
	if len(mail.sent) != 2 {
		t.Fatalf("sent %d emails, want Monday's Morning and Evening: %+v", len(mail.sent), mail.sent)
	}
	for _, e := range mail.sent {
		if strings.Join(e.cc, ",") != "ria@example.com" {
			t.Errorf("%q cc %v, want the rota admin", e.subject, e.cc)
		}
		if len(e.attachments) != 1 || strings.Contains(string(e.attachments[0].Content), "ria@example.com") {
			t.Errorf("%q: want one invitation without the rota admin as a guest", e.subject)
		}
	}

	mail = &fakeEmail{}
	if err := MondayReminder(mondayRota(), mail, AsTryout(cfg, []string{"debug@example.com"}))(context.Background()); err != nil {
		t.Fatalf("tryout: %v", err)
	}
	for _, e := range mail.sent {
		if strings.Join(e.to, ",") != "debug@example.com" || len(e.cc) != 0 {
			t.Errorf("tryout %q to %v cc %v; want the debug list only", e.subject, e.to, e.cc)
		}
	}
}

// Friday 09:00 sends Monday's two windows again, as an advance notice, one
// email per window to its own people: the extra reminder before the weekend,
// on top of Sunday's.
func TestMondayReminder_FridayAnnouncesMonday(t *testing.T) {
	rota := mondayRota()
	mail := &fakeEmail{}
	if err := MondayReminder(rota, mail, config("2026-10-16 09:00", weekdayRotations))(context.Background()); err != nil {
		t.Fatalf("handler: %v", err)
	}
	if rota.from != "2026-10-19" || rota.to != "2026-10-19" || rota.family != "CRE" {
		t.Fatalf("read %s..%s family %q, want Monday 2026-10-19 only, for CRE", rota.from, rota.to, rota.family)
	}
	if len(mail.sent) != 2 {
		t.Fatalf("sent %d emails, want Monday's Morning and Evening: %+v", len(mail.sent), mail.sent)
	}
	morning, evening := mail.sent[0], mail.sent[1]
	if strings.Join(morning.to, ",") != "ann@example.com,ben@example.com" ||
		morning.subject != "[CRE] Morning Rotation – Monday, 19 October 2026 (06:00–09:00 IST)" ||
		!strings.Contains(morning.body, "<p>This is an advance notice that you are rostered for the Morning rotation on Monday, 19 October 2026, 06:00&#8211;09:00 IST.</p>") {
		t.Errorf("Morning = %+v", morning)
	}
	if strings.Join(evening.to, ",") != "dee@example.com" ||
		evening.subject != "[CRE] Evening Rotation – Monday, 19 October 2026 (18:00–21:00 IST)" ||
		!strings.Contains(evening.body, "advance notice that you are rostered for the Evening rotation on Monday, 19 October 2026") {
		t.Errorf("Evening = %+v", evening)
	}
	for _, e := range mail.sent {
		if strings.Contains(e.body, "Fay") || strings.Contains(e.body, "Tim") {
			t.Errorf("%q names somebody who is not on Monday's rota", e.subject)
		}
	}
}

// The invitation is the same event Sunday's reminder sends, so Sunday's comes
// as an update of Friday's rather than a second calendar entry.
func TestMondayReminder_SameEventAsSundays(t *testing.T) {
	cfg := config("2026-10-16 09:00", weekdayRotations)
	cfg.Invites, cfg.OrganizerEmail = true, "rota@example.com"
	mail := &fakeEmail{}
	if err := MondayReminder(mondayRota(), mail, cfg)(context.Background()); err != nil {
		t.Fatalf("handler: %v", err)
	}
	if len(mail.sent) != 2 || len(mail.sent[0].attachments) != 1 {
		t.Fatalf("sent = %+v, want two emails, each with its invitation", mail.sent)
	}
	uid := "UID:" + cfg.inviteUID("2026-10-19", "CRE_MORNING")
	if !strings.Contains(string(mail.sent[0].attachments[0].Content), uid) {
		t.Errorf("Morning invitation lacks %q:\n%s", uid, mail.sent[0].attachments[0].Content)
	}
}

// A retry counts from Friday's run (Anchor), not the clock: retried on
// Saturday it still announces this Monday, not next week's.
func TestMondayReminder_RetryKeepsItsMonday(t *testing.T) {
	rota := mondayRota()
	mail := &fakeEmail{}
	cfg := config("2026-10-17 10:00", weekdayRotations)
	cfg.Anchor = func() time.Time { return at("2026-10-16 09:00") }
	if err := MondayReminder(rota, mail, cfg)(context.Background()); err != nil {
		t.Fatalf("handler: %v", err)
	}
	if rota.from != "2026-10-19" || len(mail.sent) != 2 {
		t.Fatalf("read %s, sent %d; want Monday 2026-10-19, two emails", rota.from, len(mail.sent))
	}
}

// The weekday switch on the Rota Access card turns it off, and nothing saved
// sends nothing, as for Sunday's reminder; the rota is not even read.
func TestMondayReminder_FollowsTheWeekdaySwitch(t *testing.T) {
	off := savedSettings()
	off.WeekdayEnabled = false
	for name, s := range map[string]fakeSettings{"switched off": {s: off}, "nothing saved": {}} {
		rota := mondayRota()
		mail := &fakeEmail{}
		cfg := config("2026-10-16 09:00", weekdayRotations)
		cfg.Settings = s
		if err := MondayReminder(rota, mail, cfg)(context.Background()); err != nil || len(mail.sent) != 0 || rota.reads != 0 {
			t.Errorf("%s: err %v, sent %d, rota read %d times; want nothing", name, err, len(mail.sent), rota.reads)
		}
	}
	on := savedSettings()
	on.WeekendEnabled = false // the weekend switch has no say in it
	mail := &fakeEmail{}
	cfg := config("2026-10-16 09:00", weekdayRotations)
	cfg.Settings = fakeSettings{s: on}
	if err := MondayReminder(mondayRota(), mail, cfg)(context.Background()); err != nil || len(mail.sent) != 2 {
		t.Errorf("weekday on, weekend off: err %v, sent %d; want two", err, len(mail.sent))
	}
}

// Nobody on Monday's windows: a quiet success.
func TestMondayReminder_NobodyRostered(t *testing.T) {
	mail := &fakeEmail{}
	if err := MondayReminder(&fakeRota{}, mail, config("2026-10-16 09:00", weekdayRotations))(context.Background()); err != nil || len(mail.sent) != 0 {
		t.Fatalf("err %v, sent %+v; want nothing", err, mail.sent)
	}
}

// Under the engine the day is counted from the period it claimed, not from
// the clock-derived Anchor: a tick that claimed last Friday's period but ran
// the handler after this Friday's 03:30 UTC must still announce last
// Friday's Monday, or the next claim would send the next Monday twice.
func TestMondayReminder_UsesTheClaimedPeriod(t *testing.T) {
	rota := mondayRota()
	mail := &fakeEmail{}
	cfg := config("2026-10-16 09:05", weekdayRotations)
	cfg.Anchor = func() time.Time { return at("2026-10-23 09:00") } // the clock's newer period
	ctx := schedule.WithPeriod(context.Background(), at("2026-10-16 09:00"))
	if err := MondayReminder(rota, mail, cfg)(ctx); err != nil {
		t.Fatalf("handler: %v", err)
	}
	if rota.from != "2026-10-19" || len(mail.sent) != 2 {
		t.Fatalf("read %s, sent %d; want Monday 2026-10-19 from the claimed period, two emails", rota.from, len(mail.sent))
	}
}

// The same holds for the weekday reminder: a claimed Thursday announces
// Friday even when the clock's period is already Friday's.
func TestWeekdayReminder_UsesTheClaimedPeriod(t *testing.T) {
	rota := &fakeRota{assignments: []teamschedule.Assignment{
		assignment("Dee", "dee@example.com", "nova", "CRE_EVENING", "2026-10-16", "2026-10-16 18:00", "2026-10-16 21:00"),
	}}
	mail := &fakeEmail{}
	cfg := config("2026-10-15 09:05", weekdayRotations)
	cfg.Anchor = func() time.Time { return at("2026-10-16 09:00") }
	ctx := schedule.WithPeriod(context.Background(), at("2026-10-15 09:00"))
	if err := WeekdayReminder(rota, mail, cfg)(ctx); err != nil {
		t.Fatalf("handler: %v", err)
	}
	if rota.from != "2026-10-16" || len(mail.sent) != 1 {
		t.Fatalf("read %s, sent %d; want Friday 2026-10-16 from the claimed Thursday", rota.from, len(mail.sent))
	}
}
