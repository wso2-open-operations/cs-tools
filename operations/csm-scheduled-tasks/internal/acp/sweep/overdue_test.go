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
package sweep

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

// overdueProject is an Open project whose end date passed three days before
// day0Now, with the given saved suspensionProcessState.
func overdueProject(state string) project {
	end := time.Date(2026, 7, 25, 0, 0, 0, 0, time.UTC)
	p := project{
		ID: "p1", Name: "Example Project", ProjectKey: "EXAMPLE", SfID: strPtr("a0dSF1"),
		Account: &projectAccountRef{ID: "a1"}, EndDate: &end,
		ClosureState: strPtr("Open"), EndDateClosureState: strPtr("Open"),
	}
	if state != "" {
		p.SuspensionProcessState = json.RawMessage(state)
	}
	return p
}

func businessContactReader() *mockEntityReader {
	return &mockEntityReader{
		searchProjectContactsFn: func(context.Context, string, []byte) ([]byte, error) {
			return []byte(`{"contacts":[{"name":"John Roe","email":"john.roe@example.com","roles":["BUSINESS_CONTACT"]}]}`), nil
		},
	}
}

const (
	compliance     = `"based_on_compliance":{"event_type":"open","note":"a < b & c"}`
	onSchedule7    = `{"based_on_subscription_end_date":{"event_type":"7_days_notice","actionSendEmailNotification":"SUCCESSFUL"}}`
	dayZeroRetry   = `{"based_on_subscription_end_date":{"event_type":"suspend_notice"}}`
	warnedOnPrefix = `{"based_on_subscription_end_date":{"event_type":"7_days_notice","overdue_warned_on":"`
)

func warnedState(date string) string { return warnedOnPrefix + date + `"}}` }

// lastSavedState is the suspensionProcessState of the last write that had one.
func lastSavedState(t *testing.T, calls []updateCall) map[string]json.RawMessage {
	t.Helper()
	var last map[string]json.RawMessage
	for _, c := range calls {
		var body map[string]json.RawMessage
		if err := json.Unmarshal(c.body, &body); err != nil {
			t.Fatal(err)
		}
		if raw, ok := body["suspensionProcessState"]; ok {
			last = nil
			if err := json.Unmarshal(raw, &last); err != nil {
				t.Fatal(err)
			}
		}
	}
	return last
}

func TestOverdueGate(t *testing.T) {
	for _, tc := range []struct {
		name        string
		state       string
		grace       *int
		now         time.Time
		wantWarn    bool // an internal-only overdue warning, recorded with a date, no suspension
		wantSuspend bool
		wantNotices int
		wantNothing bool // no notice, no write
	}{
		{name: "case A: no record at all", state: "", wantWarn: true, wantNotices: 1},
		{name: "case A: only a 90-day notice recorded", state: `{"based_on_subscription_end_date":{"event_type":"90_days_notice"}}`, wantWarn: true, wantNotices: 1},
		{name: "case A: a 15-day notice is not a 7-day notice", state: `{"based_on_subscription_end_date":{"event_type":"15_days_notice"}}`, wantWarn: true, wantNotices: 1},
		{name: "case A: an open track", state: `{"based_on_subscription_end_date":{"event_type":"open"}}`, wantWarn: true, wantNotices: 1},
		{name: "case B: warned 3 days ago, grace 7: wait", state: warnedState("2026-07-25"), wantNothing: true},
		{name: "case B: warned 6 days ago, grace 7: wait", state: warnedState("2026-07-22"), wantNothing: true},
		{name: "case B: warned 7 days ago, grace 7: suspend with the customer notice", state: warnedState("2026-07-21"), wantSuspend: true, wantNotices: 2},
		{name: "case B: warned long ago: suspend", state: warnedState("2026-06-01"), wantSuspend: true, wantNotices: 2},
		{name: "case B: grace 0, warned today: not the same run, but a later run may", state: warnedState("2026-07-28"), grace: intPtr(0), wantSuspend: true, wantNotices: 2},
		{name: "case B: grace 3, warned 3 days ago", state: warnedState("2026-07-25"), grace: intPtr(3), wantSuspend: true, wantNotices: 2},
		{name: "case B: grace 30, warned 20 days ago: wait", state: warnedState("2026-07-08"), grace: intPtr(30), wantNothing: true},
		{name: "normal flow: an undated 7-day notice suspends at once", state: onSchedule7, wantSuspend: true, wantNotices: 2},
		{name: "normal flow: an undated day-0 notice retries the suspension", state: dayZeroRetry, wantSuspend: true, wantNotices: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			proj := overdueProject(tc.state)
			updater, ntf := &mockProjectUpdater{}, delivering()
			od := &overdueRun{GraceDays: DefaultOverdueGraceDays}
			if tc.grace != nil {
				od.GraceDays = *tc.grace
			}
			var res Result
			od.result = &res
			if _, err := processProject(context.Background(), businessContactReader(), updater, ntf, day0Now, proj, od); err != nil {
				t.Fatalf("processProject() error = %v", err)
			}
			suspended := wroteField(updater.calls, "endDateClosureState")
			if suspended != tc.wantSuspend || len(updater.sfSuspendCalls) != btoi(tc.wantSuspend) {
				t.Errorf("suspended=%v salesforce=%d, want suspended=%v", suspended, len(updater.sfSuspendCalls), tc.wantSuspend)
			}
			if len(ntf.sent) != tc.wantNotices {
				t.Fatalf("sent %d notices, want %d: %+v", len(ntf.sent), tc.wantNotices, ntf.sent)
			}
			if tc.wantNothing && (len(updater.calls) != 0 || len(updater.checks) != 0) {
				t.Errorf("writes=%d probes=%d, want none while the grace runs", len(updater.calls), len(updater.checks))
			}
			if res.ProjectsOverdueWarned != btoi(tc.wantWarn) {
				t.Errorf("ProjectsOverdueWarned = %d, want %d", res.ProjectsOverdueWarned, btoi(tc.wantWarn))
			}
			if tc.wantWarn {
				n := ntf.sent[0]
				if !strings.HasPrefix(n.Subject, "[ACP] Overdue Project Warning") || len(n.Recipients.Customers) != 0 {
					t.Errorf("notice %q to %d customers, want the internal overdue warning only", n.Subject, len(n.Recipients.Customers))
				}
				if !strings.Contains(n.Body, "past its end date") || !strings.Contains(n.Body, "on or after 2026-08-04") {
					t.Errorf("body does not say it is overdue and when it is suspended:\n%s", n.Body)
				}
				state := lastSavedState(t, updater.calls)
				var section map[string]string
				if err := json.Unmarshal(state["based_on_subscription_end_date"], &section); err != nil {
					t.Fatal(err)
				}
				if section["event_type"] != "7_days_notice" || section["overdue_warned_on"] != "2026-07-28" || section["actionSendEmailNotification"] != "SUCCESSFUL" {
					t.Errorf("recorded %v, want the 7-day window with the date", section)
				}
			}
			if tc.wantSuspend && tc.wantNotices == 2 {
				if len(ntf.sent[0].Recipients.Customers) != 0 || len(ntf.sent[1].Recipients.Customers) == 0 {
					t.Errorf("want the internal suspension notice then the customer one: %+v", ntf.sent)
				}
			}
		})
	}
}

func intPtr(n int) *int { return &n }

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// A run that warns never suspends, even with no grace; the next run does.
func TestOverdueGate_GraceZeroWarnsThenSuspendsInTheNextRun(t *testing.T) {
	proj := overdueProject("")
	updater, ntf := &mockProjectUpdater{}, delivering()
	od := &overdueRun{GraceDays: 0}
	if _, err := processProject(context.Background(), businessContactReader(), updater, ntf, day0Now, proj, od); err != nil {
		t.Fatal(err)
	}
	if wroteField(updater.calls, "endDateClosureState") || len(updater.sfSuspendCalls) != 0 {
		t.Fatal("the warning run suspended the project")
	}
	next := overdueProject("")
	next.SuspensionProcessState = mustSaved(t, updater.calls)
	updater2, ntf2 := &mockProjectUpdater{}, delivering()
	if _, err := processProject(context.Background(), businessContactReader(), updater2, ntf2, day0Now.AddDate(0, 0, 1), next, od); err != nil {
		t.Fatal(err)
	}
	if !wroteField(updater2.calls, "endDateClosureState") || len(ntf2.sent) != 2 {
		t.Errorf("next run: suspended=%v notices=%d, want the suspension with both notices", wroteField(updater2.calls, "endDateClosureState"), len(ntf2.sent))
	}
}

func mustSaved(t *testing.T, calls []updateCall) json.RawMessage {
	t.Helper()
	var last json.RawMessage
	for _, c := range calls {
		var body map[string]json.RawMessage
		if err := json.Unmarshal(c.body, &body); err != nil {
			t.Fatal(err)
		}
		if raw, ok := body["suspensionProcessState"]; ok {
			last = raw
		}
	}
	return last
}

// The warning's write keeps the other keys of the saved state (the wire body
// is compacted by the update's own marshalling, as for every notice record;
// byte-for-byte preservation is tested in suspensionstate).
func TestOverdueGate_WarningKeepsOtherKeys(t *testing.T) {
	proj := overdueProject(`{` + compliance + `}`)
	updater := &mockProjectUpdater{}
	if _, err := processProject(context.Background(), businessContactReader(), updater, delivering(), day0Now, proj, nil); err != nil {
		t.Fatal(err)
	}
	var got map[string]string
	if err := json.Unmarshal(lastSavedState(t, updater.calls)["based_on_compliance"], &got); err != nil {
		t.Fatal(err)
	}
	if got["event_type"] != "open" || got["note"] != "a < b & c" {
		t.Errorf("based_on_compliance = %v, want it unchanged", got)
	}
}

// A project the other track already closed is not warned about.
func TestOverdueGate_AlreadyClosedProjectGetsNoWarning(t *testing.T) {
	proj := overdueProject("")
	proj.ClosureState = strPtr("Suspended")
	updater, ntf := &mockProjectUpdater{}, delivering()
	if _, err := processProject(context.Background(), businessContactReader(), updater, ntf, day0Now, proj, nil); err != nil {
		t.Fatal(err)
	}
	if len(ntf.sent) != 0 || len(updater.calls) != 0 {
		t.Errorf("sent=%d writes=%d, want none", len(ntf.sent), len(updater.calls))
	}
}

func TestOverdueGate_UnreadableWarningDateIsADataError(t *testing.T) {
	_, err := processProject(context.Background(), businessContactReader(), &mockProjectUpdater{}, delivering(), day0Now, overdueProject(warnedState("last week")), nil)
	var bad *dataError
	if !errors.As(err, &bad) {
		t.Fatalf("err = %v, want a dataError", err)
	}
}

// A renewal moves the end date out past 90 days: the warning is cleared with
// the rest of the track.
func TestOverdueGate_RenewalClearsTheWarning(t *testing.T) {
	proj := renewalProject(120, "7_days_notice", "open")
	proj.SuspensionProcessState = json.RawMessage(`{"based_on_subscription_end_date":{"event_type":"7_days_notice","overdue_warned_on":"2026-10-20"}}`)
	updater := &mockProjectUpdater{}
	if _, err := processProject(context.Background(), &mockEntityReader{}, updater, delivering(), renewalNow, proj, nil); err != nil {
		t.Fatal(err)
	}
	state := lastSavedState(t, updater.calls)
	if string(state["based_on_subscription_end_date"]) != `{"event_type":"open"}` {
		t.Errorf("section = %s, want it reset to open", state["based_on_subscription_end_date"])
	}
}

func listedOverdue(state string) *mockEntityReader {
	r := businessContactReader()
	end := time.Date(2026, 7, 25, 0, 0, 0, 0, time.UTC).Format(time.RFC3339)
	st := ""
	if state != "" {
		st = `,"suspensionProcessState":` + state
	}
	body := `{"suspensionProcessOverridden": false, "id":"p1","name":"Example Project","endDate":"` + end + `","closureState":"Open","endDateClosureState":"Open"` + st + `}`
	r.getProjectFn = func(context.Context, string) ([]byte, error) { return []byte(body), nil }
	r.searchProjectsFn = func(context.Context, []byte) ([]byte, error) {
		return []byte(`{"projects":[` + body + `],"total":1,"hasMore":false}`), nil
	}
	return r
}

// The sweep counts the warnings, on the single-project path too, and the grace
// option reaches the gate.
func TestRunWith_CountsOverdueWarningsAndHonoursTheGraceOption(t *testing.T) {
	for _, scoped := range []string{"", "p1"} {
		reader := listedOverdue("")
		updater, ntf := &mockProjectUpdater{}, delivering()
		res, err := RunWith(context.Background(), reader, CSMDetails(reader), updater, ntf, day0Now, scoped, nil, Options{})
		if err != nil {
			t.Fatal(err)
		}
		if res.ProjectsOverdueWarned != 1 || res.ProjectsActed != 1 || len(res.Failures) != 0 || wroteField(updater.calls, "endDateClosureState") {
			t.Errorf("scoped=%q warned=%d acted=%d failures=%d suspended=%v, want a warning and no suspension", scoped, res.ProjectsOverdueWarned, res.ProjectsActed, len(res.Failures), wroteField(updater.calls, "endDateClosureState"))
		}
	}
	// A warning dated 3 days ago: the default grace (7) waits, a grace of 3 suspends.
	for _, tc := range []struct {
		grace       *int
		wantSuspend bool
	}{{nil, false}, {intPtr(3), true}} {
		reader := listedOverdue(warnedState("2026-07-25"))
		updater := &mockProjectUpdater{}
		_, err := RunWith(context.Background(), reader, CSMDetails(reader), updater, delivering(), day0Now, "p1", nil, Options{OverdueGraceDays: tc.grace})
		if err != nil {
			t.Fatal(err)
		}
		if got := wroteField(updater.calls, "endDateClosureState"); got != tc.wantSuspend {
			t.Errorf("grace %v: suspended=%v, want %v", tc.grace, got, tc.wantSuspend)
		}
	}
}
