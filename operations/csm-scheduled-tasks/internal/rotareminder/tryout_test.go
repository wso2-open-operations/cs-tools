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
	"slices"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/schedule"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/teamschedule"
)

// A "Send now" keeps the anchor it was given (manualWeekendAnchor) even under
// the engine, which hands the manual task its own claimed period: from a
// Saturday a weekend request is this weekend, not the next.
func TestManual_SaturdayWeekendKeepsItsAnchorUnderTheEngine(t *testing.T) {
	weekday, weekend := manualConfigs("2026-10-24 05:00")
	queue := &fakeQueue{waiting: []teamschedule.ReminderRequest{{ID: "r1", Kind: "weekend"}}}
	rota := &fakeRota{assignments: fullWeekend()}
	ctx := schedule.WithPeriod(context.Background(), at("2026-10-24 05:00"))
	if err := ManualReminder(rota, &fakeStore{}, queue, &fakeEmail{}, weekday, weekend)(ctx); err != nil {
		t.Fatal(err)
	}
	if rota.from != "2026-10-24" || !strings.HasPrefix(queue.reports[0], "r1 SENT") {
		t.Fatalf("read %s, reports %v; want this weekend, 2026-10-24", rota.from, queue.reports)
	}
}

// AsTryout is "Send a test to me" aimed at a tryout's debug list: everything,
// alerts included, goes to that list, nothing is copied.
func TestAsTryout(t *testing.T) {
	cfg := weekendConfig("2026-10-19 09:00", "rota_weekend_notice")
	cfg.Copy, cfg.WeekendCopy, cfg.InviteCopy = []string{"lead@example.com"}, []string{"wk@example.com"}, []string{"inv@example.com"}
	cfg.AlertTo, cfg.AlertCc = []string{"ops@example.com"}, []string{"ops-cc@example.com"}
	cfg.MarkCheckCopy, cfg.AdminCopy = []string{"mark@example.com"}, []string{"ria@example.com"}
	cfg.Admins = fakeAdmins{admins: []teamschedule.RotaAdmin{{Email: "ria@example.com"}}}
	debug := []string{"debug@example.com", "debug2@example.com"}
	got := AsTryout(cfg, debug)
	if !got.Test || !slices.Equal(got.RedirectTo, debug) || !slices.Equal(got.AlertTo, debug) ||
		got.AlertCc != nil || got.Copy != nil || got.WeekendCopy != nil || got.InviteCopy != nil {
		t.Fatalf("AsTryout = Test %v, RedirectTo %v, AlertTo %v, AlertCc %v, copies %v %v %v",
			got.Test, got.RedirectTo, got.AlertTo, got.AlertCc, got.Copy, got.WeekendCopy, got.InviteCopy)
	}
	// The rota admins and the rota-mark Cc list are not copied either.
	if got.MarkCheckCopy != nil || got.AdminCopy != nil || got.Admins != nil {
		t.Fatalf("AsTryout still copies: mark-check %v, admins %v / %+v", got.MarkCheckCopy, got.AdminCopy, got.Admins)
	}
}

// A tryout of the weekend notice neither reads nor writes the weekend's send
// record, so the real notice still goes out later, and every email reaches the
// debug list only, marked as a test.
func TestWeekendNotice_TryoutKeepsTheRecordUntouched(t *testing.T) {
	cfg := AsTryout(weekendConfig("2026-10-19 09:00", "rota_weekend_notice"), []string{"debug@example.com"})
	store := &fakeStore{records: map[string]*teamschedule.ReminderRecord{"2026-10-24": nil}}
	mail := &fakeEmail{}
	if err := WeekendNotice(&fakeRota{assignments: fullWeekend()}, store, mail, cfg)(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(store.recorded) != 0 {
		t.Errorf("recorded %+v; a tryout must not write the live record", store.recorded)
	}
	if len(mail.sent) == 0 {
		t.Fatal("sent nothing; want the summary and invitations to the debug list")
	}
	for _, e := range mail.sent {
		if strings.Join(e.to, ",") != "debug@example.com" || len(e.cc) != 0 || !strings.HasPrefix(e.subject, "[Test] ") {
			t.Errorf("email to %v cc %v subject %q; want the debug list only, marked [Test]", e.to, e.cc, e.subject)
		}
	}
}
