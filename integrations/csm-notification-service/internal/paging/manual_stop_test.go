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

package paging

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/eventbus"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/events"
)

// A call alert stopped by hand (paging.stop_requested): the running chain
// stops, with who and why on the stopped card and the summary note; nothing
// else changes, so a later event starts a new chain as usual.

func stopRecord(t *testing.T, target, reason string) eventbus.Record {
	t.Helper()
	return record(t, events.TypePagingStopRequested, events.PagingStopRequestedPayload{
		TargetType: target, TargetID: testIncidentID, Reason: reason,
		RequestedBy: "Ana Perera", RequestedAt: testClock.Add(3 * time.Minute).Format(time.RFC3339)})
}

// startedCaseChain is a CRE engine with a case chain past its first rung.
func startedCaseChain(t *testing.T) (*Engine, *memStore, *fakeChat) {
	t.Helper()
	ctx := context.Background()
	chat, store := &fakeChat{}, newMemStore()
	e := ladderEngine(LadderCRE, chat, store)
	handle(t, e, caseCreated(t, "Atlas", "CRITICAL"))
	if err := e.Tick(ctx, testClock.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, found, _ := store.Get(ctx, testIncidentID); !found {
		t.Fatal("no chain for a new S1 case")
	}
	return e, store, chat
}

func TestManualStop_StopsTheRunningCaseChain(t *testing.T) {
	ctx := context.Background()
	e, store, chat := startedCaseChain(t)
	posted := len(chat.posted)
	handle(t, e, stopRecord(t, events.StopTargetCase, "Converted case,\nalready answered"))
	if _, found, _ := store.Get(ctx, testIncidentID); found {
		t.Fatal("the chain is still stored after the manual stop")
	}
	if err := e.Tick(ctx, testClock.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if len(chat.posted) != posted {
		t.Errorf("%d rung cards after the stop; want none", len(chat.posted)-posted)
	}
	want := "Stopped manually: Converted case, already answered"
	var named int
	for _, n := range e.notes.(*fakeNotes).caseNotes {
		if strings.Contains(n, want) {
			named++
		}
	}
	if named != 1 {
		t.Errorf("case summaries naming the stop = %d; want 1 with %q", named, want)
	}
	for _, n := range e.notes.(*fakeNotes).caseNotes {
		if strings.Contains(n, "Ana Perera") {
			t.Errorf("a case note names who stopped the calls: %q", n)
		}
	}
	// The stopped card says it was stopped by hand and why, never by whom.
	w := e.stoppedWording(ctx, LadderState{}, manualStopReason(events.PagingStopRequestedPayload{
		RequestedBy: "Ana Perera", Reason: "Converted case,\nalready answered"}), nil)
	if w.Outcome != "Stopped manually" || w.Detail != want+"." || w.Answered {
		t.Errorf("stopped card wording = %+v", w)
	}
}

// Only the running chain stops: the same case's next trigger pages again.
func TestManualStop_ALaterEventStartsANewChain(t *testing.T) {
	ctx := context.Background()
	e, store, _ := startedCaseChain(t)
	handle(t, e, stopRecord(t, events.StopTargetCase, "paged by mistake"))
	handle(t, e, caseCreated(t, "Atlas", "CRITICAL"))
	if _, found, _ := store.Get(ctx, testIncidentID); !found {
		t.Fatal("a stop must not block the case's next chain")
	}
}

// A stop naming the other kind of record (a case id sent as an incident)
// leaves the chain running; a stop with nothing running is not an error.
func TestManualStop_WrongKindOrNothingRunning(t *testing.T) {
	ctx := context.Background()
	e, store, _ := startedCaseChain(t)
	handle(t, e, stopRecord(t, events.StopTargetIncident, "wrong id"))
	if _, found, _ := store.Get(ctx, testIncidentID); !found {
		t.Fatal("an incident stop stopped a case chain")
	}
	idle := ladderEngine(LadderCRE, &fakeChat{}, newMemStore())
	handle(t, idle, stopRecord(t, events.StopTargetCase, "nothing running"))
	// Git issue and alert-email stops are the dispatcher's, not the ladder's.
	handle(t, e, stopRecord(t, events.StopTargetGitIssue, "not mine"))
	if _, found, _ := store.Get(ctx, testIncidentID); !found {
		t.Fatal("a Git issue stop stopped a case chain")
	}
}

func TestManualStop_IncidentChain(t *testing.T) {
	ctx := context.Background()
	store, notes := newMemStore(), &fakeNotes{}
	e := testEngine(store, &fakeCaller{}, notes, enabled())
	handle(t, e, createdEvent(t, "CRITICAL", testClock))
	if _, found, _ := store.Get(ctx, testIncidentID); !found {
		t.Fatal("no chain for a new critical incident")
	}
	handle(t, e, stopRecord(t, events.StopTargetCase, "a case stop"))
	if _, found, _ := store.Get(ctx, testIncidentID); !found {
		t.Fatal("a case stop stopped an incident chain")
	}
	handle(t, e, stopRecord(t, events.StopTargetIncident, "test incident"))
	if _, found, _ := store.Get(ctx, testIncidentID); found {
		t.Fatal("the incident chain is still stored after the manual stop")
	}
	if got := notesWith(notes, "Stopped manually: test incident"); len(got) != 1 {
		t.Errorf("incident summaries naming the stop = %v", got)
	}
}

// An incident stop on the SRE engine also closes its SME pages raised up to
// the stop, each with the manual reason on its summary.
func TestManualStop_IncidentClosesItsSMEPages(t *testing.T) {
	ctx := context.Background()
	smeChat, store, notes := &fakeChat{}, newMemStore(), &fakeNotes{}
	e := smeEngine(smeTieredReader(), store, notes, &fakeChat{}, smeChat, smeOn)
	raise(t, e, handoff("Apollo", "asgardeo", "asgardeo", testClock))
	if len(smeChat.posted) != 1 {
		t.Fatalf("%d SME cards; want the L1", len(smeChat.posted))
	}
	handle(t, e, stopRecord(t, events.StopTargetIncident, "SME not needed"))
	if err := e.Tick(ctx, testClock.Add(20*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if len(smeChat.posted) != 1 {
		t.Fatalf("%d SME cards; the stop must end the ladder before L2", len(smeChat.posted))
	}
	if _, found, _ := store.Get(ctx, smeLadderKey(testIncidentID, "asgardeo")); found {
		t.Error("the SME ladder is still stored after the stop")
	}
	if got := notesWith(notes, "Stopped manually: SME not needed"); len(got) != 1 {
		t.Errorf("SME summaries naming the stop = %v", got)
	}
}

func TestManualStop_ReasonIsBoundedAndNeverLogged(t *testing.T) {
	r := manualStopReason(events.PagingStopRequestedPayload{RequestedBy: "ana@wso2.com", Reason: strings.Repeat("x", 400)})
	if !strings.HasPrefix(string(r), "Stopped manually: x") || strings.Contains(string(r), "@") || len([]rune(string(r))) > len("Stopped manually: ")+303 {
		t.Errorf("reason = %q", r)
	}
	// Only an admin or a head can stop calls, so the reason never names them.
	if named := manualStopReason(events.PagingStopRequestedPayload{RequestedBy: "Ana Perera", Reason: "false alarm"}); named != "Stopped manually: false alarm" {
		t.Errorf("reason = %q; want no name", named)
	}
	if loggedReason(r) != manualStopPrefix || loggedReason(cancelAssigned) != string(cancelAssigned) {
		t.Errorf("logged %q / %q", loggedReason(r), loggedReason(cancelAssigned))
	}
}

// Scenario: the stop link names the chain's own kind and id, URL-escaped,
// and a deployment with no portal URL shows none.
func TestManualStop_StopLink(t *testing.T) {
	l := PortalLinks{CSMBaseURL: "https://csm.example/"}
	if got := l.StopLink("git_issue", "example-org/repo#42"); got != "https://csm.example/operations/call-alerts/stop?id=example-org%2Frepo%2342&type=git_issue" {
		t.Fatalf("git issue link = %q", got)
	}
	caseT := Trigger{IncidentID: "c1", Record: RecordCase}
	if got := stopLinkFor(l, caseT); got != "https://csm.example/operations/call-alerts/stop?id=c1&type=case" {
		t.Fatalf("case link = %q", got)
	}
	if got := stopLinkFor(l, Trigger{IncidentID: "i1"}); got != "https://csm.example/operations/call-alerts/stop?id=i1&type=incident" {
		t.Fatalf("incident link = %q", got)
	}
	if got := (PortalLinks{}).StopLink("case", "c1"); got != "" {
		t.Fatalf("no base URL, link = %q", got)
	}
	if got := stopLinkFor(fakeLinks{}, caseT); got != "" {
		t.Fatalf("links without StopLink gave %q", got)
	}
}

// A stop delivered late (from the dead-letter topic, say) names a chain that
// already ended: a newer chain started after the stop was asked for keeps
// running.
func TestManualStop_LateStopLeavesANewerChainRunning(t *testing.T) {
	ctx := context.Background()
	e, store, _ := startedCaseChain(t)
	rec := record(t, events.TypePagingStopRequested, events.PagingStopRequestedPayload{
		TargetType: events.StopTargetCase, TargetID: testIncidentID, Reason: "old stop",
		RequestedBy: "Ana Perera", RequestedAt: testClock.Add(-time.Minute).Format(time.RFC3339)})
	handle(t, e, rec)
	if _, found, _ := store.Get(ctx, testIncidentID); !found {
		t.Fatal("a stop asked for before the chain started stopped it")
	}
}

// An incident stop whose SME ladder could not be cancelled (a store write
// failed) is retried, and the retry still finds and cancels the ladder: its
// page stays open until the ladder is stopped, so no SME round rings after
// the stop.
func TestManualStop_RetriedIncidentStopStillCancelsTheSMELadder(t *testing.T) {
	ctx := context.Background()
	smeChat, store, notes := &fakeChat{}, newMemStore(), &fakeNotes{}
	e := smeEngine(smeTieredReader(), store, notes, &fakeChat{}, smeChat, smeOn)
	raise(t, e, handoff("Apollo", "asgardeo", "asgardeo", testClock))
	rec := stopRecord(t, events.StopTargetIncident, "SME not needed")
	store.failSave = true
	if err := e.Handle(ctx, rec); err == nil {
		t.Fatal("a stop whose ladder could not be cancelled reported success")
	}
	store.failSave = false
	handle(t, e, rec)
	if _, found, _ := store.Get(ctx, smeLadderKey(testIncidentID, "asgardeo")); found {
		t.Fatal("the retried stop left the SME ladder running")
	}
	if err := e.Tick(ctx, testClock.Add(20*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if len(smeChat.posted) != 1 {
		t.Errorf("%d SME cards; the retried stop must end the ladder before L2", len(smeChat.posted))
	}
}

// The stop time carries its fraction of a second: a chain started later in
// the same second as the stop is newer than it and keeps running, while a
// whole-second stop (an older publisher) still stops a chain started within
// its second.
func TestManualStop_SubSecondStopTime(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name    string
		stopAt  func(sec time.Time) string
		running bool
	}{
		{"stop earlier in the chain's second", func(sec time.Time) string { return sec.Add(100 * time.Millisecond).Format(time.RFC3339Nano) }, true},
		{"whole-second stop in the chain's second", func(sec time.Time) string { return sec.Format(time.RFC3339) }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, store, _ := startedCaseChain(t)
			st, _, _ := store.Get(ctx, testIncidentID)
			sec := st.Plan.Trigger.At.Truncate(time.Second)
			st.Plan.Trigger.At = sec.Add(900 * time.Millisecond)
			if err := store.Save(ctx, testIncidentID, st); err != nil {
				t.Fatal(err)
			}
			handle(t, e, record(t, events.TypePagingStopRequested, events.PagingStopRequestedPayload{
				TargetType: events.StopTargetCase, TargetID: testIncidentID, Reason: "a stop",
				RequestedBy: "Ana Perera", RequestedAt: tc.stopAt(sec)}))
			if _, found, _ := store.Get(ctx, testIncidentID); found != tc.running {
				t.Fatalf("chain running = %v, want %v", found, tc.running)
			}
		})
	}
}

// An incident stop closes the SME pages raised up to the same cutoff as the
// chain's: a whole-second stop covers a page raised later in its second, a
// stop with a fraction compares exactly, and a page raised after the cutoff
// keeps ringing.
func TestManualStop_SMEPagesUseTheStopCutoff(t *testing.T) {
	ctx := context.Background()
	sec := testClock.Truncate(time.Second)
	for _, tc := range []struct {
		name    string
		raised  time.Duration
		stopAt  string
		running bool
	}{
		{"whole-second stop, page later in that second", 500 * time.Millisecond, sec.Format(time.RFC3339), false},
		{"whole-second stop, page in the next second", 1500 * time.Millisecond, sec.Format(time.RFC3339), true},
		{"fractional stop, page after it in the same second", 500 * time.Millisecond, sec.Add(100 * time.Millisecond).Format(time.RFC3339Nano), true},
		{"fractional stop, page before it", 50 * time.Millisecond, sec.Add(100 * time.Millisecond).Format(time.RFC3339Nano), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			smeChat, store, notes := &fakeChat{}, newMemStore(), &fakeNotes{}
			e := smeEngine(smeTieredReader(), store, notes, &fakeChat{}, smeChat, smeOn)
			p := handoff("Apollo", "asgardeo", "asgardeo", sec)
			p.ChangedOn = sec.Add(tc.raised).Format(time.RFC3339Nano)
			raise(t, e, p)
			if _, found, _ := store.Get(ctx, smeLadderKey(testIncidentID, "asgardeo")); !found {
				t.Fatal("no SME ladder for the page")
			}
			handle(t, e, record(t, events.TypePagingStopRequested, events.PagingStopRequestedPayload{
				TargetType: events.StopTargetIncident, TargetID: testIncidentID, Reason: "SME not needed",
				RequestedBy: "Ana Perera", RequestedAt: tc.stopAt}))
			if _, found, _ := store.Get(ctx, smeLadderKey(testIncidentID, "asgardeo")); found != tc.running {
				t.Fatalf("SME ladder running = %v, want %v", found, tc.running)
			}
		})
	}
}
