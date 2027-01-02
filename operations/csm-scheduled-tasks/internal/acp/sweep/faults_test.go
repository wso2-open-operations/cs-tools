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

// Failures part way through a run, on the stateful CSM of lifecycle_test.go:
// what was already done when the call failed, and what the next run repeats.

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/acp/apierror"
)

const faultDay = "2027-07-01"

var errFaultDown = errors.New("connection refused")

func faultRefused(status int) error { return &apierror.Error{StatusCode: status, Body: "refused"} }

// faultOnce fails the first call of op whose target contains part.
func faultOnce(op, part string, err error) func(string, string) error {
	return faultTimes(1, op, part, err)
}

// faultTimes fails the first n calls of op whose target contains part.
func faultTimes(n int, op, part string, err error) func(string, string) error {
	return func(gotOp, target string) error {
		if n == 0 || gotOp != op || !strings.Contains(target, part) {
			return nil
		}
		n--
		return err
	}
}

// faultDue is a project whose 7-day notice is due on faultDay; faultLapsed
// one whose suspension is.
func faultDue(id, name string) *lifeProject {
	p := newLifeProject(id, name, lifeAfter(faultDay, 7))
	p.state = []byte(lifeState(lifeSub, `{"event_type":"15_days_notice"}`))
	return p
}

func faultLapsed(id, name string) *lifeProject {
	p := newLifeProject(id, name, lifeAfter(faultDay, -1))
	p.state = []byte(lifeState(lifeSub, `{"event_type":"7_days_notice"}`))
	return p
}

// faultNormal is what an untroubled run does with the project.
func faultNormal(t *testing.T, p lifeProject) []string {
	t.Helper()
	_, did, err := (&lifeCSM{projects: []*lifeProject{&p}}).run(context.Background(), lifeDay(faultDay), Options{})
	if err != nil || len(did) == 0 {
		t.Fatalf("control run: did=%v err=%v", did, err)
	}
	return did
}

func faultKind(lines []string, prefix string) []string {
	var out []string
	for _, l := range lines {
		if strings.HasPrefix(l, prefix) {
			out = append(out, l)
		}
	}
	return out
}

// A failed read sends nothing and changes nothing for that project, the others are
// still handled, and the next run does exactly what was missed.
func TestFault_ReadFailureDoesNothingThenRecovers(t *testing.T) {
	for _, op := range []string{"project", "account", "projectContacts", "accountContacts"} {
		for _, make := range []func(string, string) *lifeProject{faultDue, faultLapsed} {
			p := make("p1", "Alpha")
			p.noProjectContacts = op == "accountContacts"
			before := string(p.state)
			normal := faultNormal(t, *p)
			other := make("p2", "Beta")
			csm := &lifeCSM{projects: []*lifeProject{p, other}, fail: faultOnce(op, "p1", errFaultDown)}

			result, did, err := csm.run(context.Background(), lifeDay(faultDay), Options{})
			if err != nil || len(result.Failures) != 1 || result.Failures[0].ProjectID != "p1" {
				t.Fatalf("%s: err=%v failures=%v", op, err, result.Failures)
			}
			// The only write allowed is the probe: the saved state, unchanged.
			probe := "patch p1 " + `{"suspensionProcessState":` + before + `}`
			for _, l := range did {
				if (strings.Contains(l, "p1") && l != probe) || strings.Contains(l, "Alpha") {
					t.Errorf("%s: %q for the project whose read failed", op, l)
				}
			}
			if len(faultKind(did, "mail ")) == 0 {
				t.Errorf("%s: the other project was not handled: %v", op, did)
			}
			_, again, _ := csm.run(context.Background(), lifeDay(faultDay), Options{})
			// The suspended other project is gone from the list; the reminded one
			// has nothing left due.
			if !slices.Equal(again, normal) {
				t.Errorf("%s: next run\n got  %v\n want %v", op, again, normal)
			}
		}
	}
}

// An invoice read failure does not hold the end date track back: it is carried
// out in full, the project is reported failed, and nothing of the invoice
// track is touched.
func TestFault_InvoiceReadFailureStillRunsTheEndDateTrack(t *testing.T) {
	for op, target := range map[string]string{"links": "p1", "opportunity": "opp-p1", "invoices": "opp-p1"} {
		p := faultDue("p1", "Alpha")
		p.eula, p.invoiceDate, p.dueOn = "3.4", "2027-05-01", lifeAfter(faultDay, 7)
		endDateOnly := *p
		endDateOnly.eula = ""
		want := faultNormal(t, endDateOnly)
		csm := &lifeCSM{projects: []*lifeProject{p}, fail: faultOnce(op, target, errFaultDown)}

		result, did, err := csm.run(context.Background(), lifeDay(faultDay), Options{})
		if err != nil || len(result.Failures) != 1 {
			t.Fatalf("%s: err=%v failures=%v", op, err, result.Failures)
		}
		if !slices.Equal(did, want) {
			t.Errorf("%s:\n got  %v\n want %v", op, did, want)
		}
	}
}

func TestFault_ListFailureDoesNothing(t *testing.T) {
	csm := &lifeCSM{projects: []*lifeProject{faultDue("p1", "Alpha")}, fail: faultOnce("list", "", errFaultDown)}
	_, did, err := csm.run(context.Background(), lifeDay(faultDay), Options{})
	if err == nil || len(did) != 0 {
		t.Errorf("err=%v did=%v, want an error and nothing done", err, did)
	}
}

// The write probe before a notice: refused for this project, nothing is sent
// to it and the run goes on; refused for any project, the run stops with
// nothing sent to anyone.
func TestFault_ProbeRefused(t *testing.T) {
	for _, status := range []int{400, 404, 409, 422} {
		csm := &lifeCSM{projects: []*lifeProject{faultLapsed("p1", "Alpha"), faultDue("p2", "Beta")}}
		// The first PATCH carrying a 7-day record is p1's probe.
		csm.fail = faultOnce("patch", `"event_type":"7_days_notice"`, faultRefused(status))
		result, did, err := csm.run(context.Background(), lifeDay(faultDay), Options{})
		if err != nil || len(result.Skipped) != 1 || len(result.Failures) != 0 {
			t.Fatalf("%d: err=%v skipped=%v failures=%v", status, err, result.Skipped, result.Failures)
		}
		if len(faultKind(did, "mail bea@customer.example")) != 1 || strings.Contains(strings.Join(did, " "), "Alpha") || strings.Contains(strings.Join(did, " "), "p1") {
			t.Errorf("%d: did %v, want only the second project handled", status, did)
		}
	}
	for name, failure := range map[string]error{
		"401": faultRefused(http.StatusUnauthorized), "403": faultRefused(http.StatusForbidden),
		"429": faultRefused(http.StatusTooManyRequests), "500": faultRefused(http.StatusInternalServerError),
		"503": faultRefused(http.StatusServiceUnavailable), "no response": errFaultDown,
	} {
		csm := &lifeCSM{projects: []*lifeProject{faultLapsed("p1", "Alpha"), faultDue("p2", "Beta")}, fail: faultOnce("patch", "", failure)}
		_, did, err := csm.run(context.Background(), lifeDay(faultDay), Options{})
		if err == nil || len(did) != 0 {
			t.Errorf("%s: err=%v did=%v, want the run stopped before anything", name, err, did)
		}
	}
}

// Delivery is at least once: a notice whose record write failed is sent again
// by the next run, exactly once more, and nothing is suspended meanwhile.
func TestFault_RecordWriteFailureResendsNextRunAndNeverSuspendsUnrecorded(t *testing.T) {
	for name, tc := range map[string]struct {
		make   func(string, string) *lifeProject
		record string
		status int
		stops  bool
	}{
		"reminder, CSM down":     {faultDue, `"actionSendEmailNotification"`, 503, true},
		"reminder, refused":      {faultDue, `"actionSendEmailNotification"`, 422, false},
		"day 0 notice, CSM down": {faultLapsed, "suspend_notice", 503, true},
		"day 0 notice, refused":  {faultLapsed, "suspend_notice", 409, false},
	} {
		t.Run(name, func(t *testing.T) {
			p := tc.make("p1", "Alpha")
			normal := faultNormal(t, *p)
			fail := faultOnce("patch", tc.record, faultRefused(tc.status))
			if tc.stops {
				// Down for every retry of the record too.
				fail = faultTimes(1+len(recordRetryBackoff), "patch", tc.record, faultRefused(tc.status))
			}
			csm := &lifeCSM{projects: []*lifeProject{p, faultDue("p2", "Beta")}, fail: fail}

			_, did, err := csm.run(context.Background(), lifeDay(faultDay), Options{})
			if (err != nil) != tc.stops {
				t.Fatalf("err = %v, run stopped want %v", err, tc.stops)
			}
			if len(faultKind(did, "salesforce ")) != 0 || p.endState != "Open" {
				t.Errorf("suspended without a record: %v", did)
			}
			if got := strings.Contains(strings.Join(did, " "), "Beta"); got == tc.stops {
				t.Errorf("second project handled = %v with run stopped = %v", got, tc.stops)
			}
			sent := faultKind(did, "mail ")[:len(faultKind(normal, "mail "))]

			_, again, err := csm.run(context.Background(), lifeDay(faultDay), Options{})
			if err != nil {
				t.Fatal(err)
			}
			if got := faultKind(again, "mail "); !slices.Equal(got[:len(sent)], sent) {
				t.Errorf("next run sent %v, want %v again", got, sent)
			}
			_, third, _ := csm.run(context.Background(), lifeDay(faultDay), Options{})
			if len(third) != 0 {
				t.Errorf("third run did %v, want nothing", third)
			}
		})
	}
}

// Once the day 0 notice is recorded, a suspension that fails half way is
// finished by the next run without emailing again.
func TestFault_SuspensionFailureRetriesWithoutEmail(t *testing.T) {
	for name, fail := range map[string]func(string, string) error{
		"Salesforce down":            faultOnce("salesforce", "", errFaultDown),
		"CSM down after Salesforce":  faultOnce("patch", "endDateClosureState", faultRefused(503)),
		"CSM refuses the suspension": faultOnce("patch", "endDateClosureState", faultRefused(422)),
	} {
		t.Run(name, func(t *testing.T) {
			p := faultLapsed("p1", "Alpha")
			csm := &lifeCSM{projects: []*lifeProject{p}, fail: fail}
			_, did, _ := csm.run(context.Background(), lifeDay(faultDay), Options{})
			if len(faultKind(did, "mail ")) != 2 || p.endState != "Open" || strings.Contains(string(p.state), `"suspend"`) {
				t.Fatalf("first run: %v state %s, want the notices and no suspension record", did, p.state)
			}
			_, again, err := csm.run(context.Background(), lifeDay(faultDay), Options{})
			if err != nil || len(faultKind(again, "mail ")) != 0 || p.endState != "Closed" {
				t.Errorf("next run: %v err=%v end state %s, want the suspension only", again, err, p.endState)
			}
			if len(again) != 2 || again[0] != "salesforce a0p1 Suspended" {
				t.Errorf("next run did %v, want Salesforce then CSM", again)
			}
		})
	}
}

// A failed send records nothing and suspends nothing. When it is the customer
// copy that failed, the internal copy is sent again with it.
func TestFault_SendFailure(t *testing.T) {
	for name, tc := range map[string]struct {
		subject string
		sent    int
	}{
		"internal": {"[ACP]", 0},
		"customer": {"Project Suspension Notice - Alpha", 1},
	} {
		t.Run(name, func(t *testing.T) {
			p := faultLapsed("p1", "Alpha")
			normal := faultNormal(t, *p)
			csm := &lifeCSM{projects: []*lifeProject{p}, fail: faultOnce("mail", tc.subject, errFaultDown)}
			result, did, _ := csm.run(context.Background(), lifeDay(faultDay), Options{})
			if len(result.Failures) != 1 || len(faultKind(did, "mail ")) != tc.sent || len(faultKind(did, "salesforce ")) != 0 {
				t.Fatalf("first run: %v failures=%v", did, result.Failures)
			}
			if len(faultKind(did, "patch ")) != 1 { // the probe only
				t.Errorf("wrote %v, want only the unchanged probe", faultKind(did, "patch "))
			}
			_, again, _ := csm.run(context.Background(), lifeDay(faultDay), Options{})
			if !slices.Equal(again, normal) {
				t.Errorf("next run\n got  %v\n want %v", again, normal)
			}
		})
	}
}

// A run cancelled right after an email (a deploy, a job timeout) does nothing
// further, for this project or the next.
func TestFault_CancelledMidRun(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p := faultLapsed("p1", "Alpha")
	csm := &lifeCSM{projects: []*lifeProject{p, faultDue("p2", "Beta")}}
	mails := 0
	csm.fail = func(op, _ string) error {
		if op == "mail" {
			mails++
			if mails == 2 {
				defer cancel() // this send goes through
			}
		}
		return nil
	}
	_, did, err := csm.run(ctx, lifeDay(faultDay), Options{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want the cancellation", err)
	}
	if last := did[len(did)-1]; !strings.HasPrefix(last, "mail ") || strings.Contains(strings.Join(did, " "), "Beta") || p.endState != "Open" {
		t.Errorf("did %v, want nothing after the second email", did)
	}
}

// Current behaviour, worth knowing: a project whose account has no people and
// no contacts is suspended on day 0 with no email to anyone. Only the overdue
// warning path waits until someone was told.
func TestFault_NobodyToTellStillSuspends(t *testing.T) {
	p := faultLapsed("p1", "Alpha")
	p.nobody = true
	csm := &lifeCSM{projects: []*lifeProject{p}}
	_, did, err := csm.run(context.Background(), lifeDay(faultDay), Options{})
	if err != nil || len(faultKind(did, "mail ")) != 0 || p.endState != "Closed" {
		t.Errorf("err=%v did=%v end state %s", err, did, p.endState)
	}
	if !strings.Contains(string(p.state), `"actionSendEmailNotification":"IGNORED"`) {
		t.Errorf("state = %s, want the notice recorded as not delivered", p.state)
	}

	overdue := newLifeProject("p1", "Alpha", lifeAfter(faultDay, -40))
	overdue.nobody = true
	csm = &lifeCSM{projects: []*lifeProject{overdue}}
	result, did, err := csm.run(context.Background(), lifeDay(faultDay), Options{})
	if err != nil || result.ProjectsOverdueWarningUndelivered != 1 || len(faultKind(did, "salesforce ")) != 0 || overdue.endState != "Open" {
		t.Errorf("overdue: err=%v did=%v result=%+v, want no suspension", err, did, result)
	}
}

// Documents a gap, not a wish: the open list is paged by offset over projects
// sorted by end date. A project leaving the list between two pages (suspended
// by a person, or its date moved) shifts the rest down, and the one that moves
// onto the page already read is not evaluated by that run. The next run takes
// it: windows are thresholds, so its notice is late, not lost.
func TestFault_OffsetPagingCanMissAProjectInOneRun(t *testing.T) {
	var projects []*lifeProject
	for i := range pageSize + 2 {
		// Far from any window: listed, nothing due.
		projects = append(projects, newLifeProject("far"+string(rune('A'+i/26))+string(rune('a'+i%26)), "Far", lifeAfter(faultDay, 400+i)))
	}
	// Sorted by end date: p0, then the next 49 far projects (given early end
	// dates, nothing due) fill page one; p1 heads page two.
	first := newLifeProject("p0", "Zero", lifeAfter(faultDay, 1))
	first.state = []byte(lifeState(lifeSub, `{"event_type":"7_days_notice"}`))
	for i := range pageSize - 1 {
		projects[i].end = lifeDay(lifeAfter(faultDay, 2))
		projects[i].state = first.state
	}
	due := faultDue("p1", "Alpha")
	csm := &lifeCSM{projects: append(projects, first, due)}
	pages := 0
	csm.fail = func(op, _ string) error {
		if op == "list" {
			if pages++; pages == 2 {
				first.endState = "Closed" // someone else, between the pages
			}
		}
		return nil
	}

	result, did, err := csm.run(context.Background(), lifeDay(faultDay), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(did) != 0 || result.ProjectsEvaluated != len(csm.projects)-1 {
		t.Fatalf("first run: evaluated %d of %d, did %v; the paging gap has changed", result.ProjectsEvaluated, len(csm.projects), did)
	}
	_, did, _ = csm.run(context.Background(), lifeDay(faultDay), Options{})
	if len(faultKind(did, "mail ")) != 2 {
		t.Errorf("next run did %v, want the missed 7-day notice", did)
	}
}

// The other direction: a project appearing ahead of the page boundary pushes
// one already listed onto the next page. It is still evaluated once.
func TestFault_OffsetPagingDoesNotEvaluateTwice(t *testing.T) {
	var projects []*lifeProject
	for i := range pageSize + 1 {
		projects = append(projects, newLifeProject("far"+string(rune('A'+i/26))+string(rune('a'+i%26)), "Far", lifeAfter(faultDay, 400+i)))
	}
	late := newLifeProject("p0", "Zero", lifeAfter(faultDay, 200))
	late.endState = "Closed"
	csm := &lifeCSM{projects: append(projects, late)}
	pages := 0
	csm.fail = func(op, _ string) error {
		if op == "list" {
			if pages++; pages == 2 {
				late.endState = "Open" // reopened between the pages
			}
		}
		return nil
	}
	result, _, err := csm.run(context.Background(), lifeDay(faultDay), Options{})
	if err != nil || result.ProjectsEvaluated != len(projects) {
		t.Errorf("err=%v evaluated=%d, want each of the %d listed once", err, result.ProjectsEvaluated, len(projects))
	}
}
