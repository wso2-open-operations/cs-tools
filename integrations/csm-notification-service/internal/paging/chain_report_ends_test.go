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
	"net/http"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/eventbus"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/events"
)

// Each way a call chain ends is reported to entity-service once, with the
// status the tab shows. The recording sink is chain_report_test.go's.

func (f *fakeChainReports) all() []CallAlertChainReport {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]CallAlertChainReport(nil), f.sent...)
}

// ends are the reports that are not running snapshots.
func (f *fakeChainReports) ends() []CallAlertChainReport {
	var out []CallAlertChainReport
	for _, r := range f.all() {
		if r.Status != string(chainRunning) {
			out = append(out, r)
		}
	}
	return out
}

// wantOneEnd checks exactly one end was reported, with status and reason.
func wantOneEnd(t *testing.T, reports *fakeChainReports, status chainStatus, reason string) CallAlertChainReport {
	t.Helper()
	ends := reports.ends()
	if len(ends) != 1 {
		t.Fatalf("%d ended snapshots reported (%+v); want exactly 1", len(ends), ends)
	}
	got := ends[0]
	if got.Status != string(status) || got.EndReason != reason {
		t.Errorf("ended snapshot = status %q reason %q; want %q / %q", got.Status, got.EndReason, status, reason)
	}
	if got.EndedAt == nil {
		t.Error("an ended snapshot carries no endedAt")
	}
	if last := reports.last(t); last.Status != got.Status {
		t.Errorf("the last snapshot is %q; the end must be the last thing reported", last.Status)
	}
	return got
}

// incidentRig is a CRE engine over a started incident chain (voice, so the
// calls are real), reporting to the returned sink.
func incidentRig(t *testing.T, cfg EngineConfig) (*Engine, *memStore, *fakeChainReports, *fakeCaller) {
	t.Helper()
	store, caller := newMemStore(), &fakeCaller{}
	e := testEngine(store, caller, &fakeNotes{}, cfg)
	reports := &fakeChainReports{}
	e.WithChainReporter(reports)
	handle(t, e, createdEvent(t, "CRITICAL", testClock))
	return e, store, reports, caller
}

func eitherGesture() EngineConfig {
	no := false
	cfg := enabled()
	cfg.Ladder.Acknowledgement.RequireBoth = &no
	return cfg
}

func incidentMovedOutOfNew(t *testing.T) eventbus.Record {
	return record(t, events.TypeIncidentAcknowledged, events.IncidentAcknowledgedPayload{PreviousState: "NEW", NewState: "IN_PROGRESS"})
}

// sreVoiceEngine is an SRE engine that places real (fake) calls over the
// morning rota, every on-duty person reachable on a test number.
func sreVoiceEngine(caller callPlacer, store *memStore) *Engine {
	e := ladderEngine(LadderSRE, &fakeChat{}, store)
	e.cfg.Channel = ChannelCall
	e.resolver = sreResolver(morningRota()).WithPhoneBook(PhoneBook{TestCallTo: "+94770000000"})
	// The lead pool is not under test: let the calls go without it.
	e.cfg.Ladder.Safety.CallWithoutVerifiedLeads = true
	e.notifiers = []notifier{voiceNotifier{calls: caller}}
	return e
}

// 1. An incident acknowledged by both gestures ends as acknowledged; with one
// of the two it is a running snapshot and the chain keeps going.
func TestChainEnds_IncidentFullyAcknowledged(t *testing.T) {
	e, _, reports, _ := incidentRig(t, enabled())
	handle(t, e, record(t, events.TypeIncidentAcknowledged, events.IncidentAcknowledgedPayload{PreviousState: "NEW", NewState: "IN_PROGRESS"}))
	if len(reports.ends()) != 0 {
		t.Fatalf("half an acknowledgement reported an end: %+v", reports.ends())
	}
	handle(t, e, record(t, events.TypeIncidentCommentAdded, events.IncidentCommentAddedPayload{CommentID: "c-1", IsPublic: true}))
	got := wantOneEnd(t, reports, chainAcknowledged, string(cancelAcknowledged))
	if first := reports.all()[0]; got.ChainID != first.ChainID {
		t.Errorf("the end is chain %q; the chain started as %q", got.ChainID, first.ChainID)
	}
}

func TestChainEnds_IncidentHalfAcknowledgedIsARunningSnapshot(t *testing.T) {
	for name, rec := range map[string]func(*testing.T) eventbus.Record{
		"moved out of NEW only": incidentMovedOutOfNew,
		"public comment only": func(t *testing.T) eventbus.Record {
			return record(t, events.TypeIncidentCommentAdded, events.IncidentCommentAddedPayload{CommentID: "c-1", IsPublic: true})
		},
	} {
		t.Run(name, func(t *testing.T) {
			e, store, reports, _ := incidentRig(t, enabled())
			before := len(reports.all())
			if err := e.Handle(context.Background(), rec(t)); err != nil {
				t.Fatal(err)
			}
			if len(reports.all()) != before+1 {
				t.Fatalf("%d snapshots after the half acknowledgement; want one more than %d", len(reports.all()), before)
			}
			got := reports.last(t)
			if got.Status != "running" || got.EndedAt != nil || got.EndReason != "" {
				t.Errorf("snapshot = %+v; want a running one", got)
			}
			if _, found, _ := store.Get(context.Background(), testIncidentID); !found {
				t.Error("half an acknowledgement stopped the chain")
			}
		})
	}
}

// 3. A public comment alone stops a chain that needs one gesture; it is
// reported as acknowledged with the comment as the reason.
func TestChainEnds_IncidentPublicCommentStop(t *testing.T) {
	e, _, reports, _ := incidentRig(t, eitherGesture())
	handle(t, e, record(t, events.TypeIncidentCommentAdded, events.IncidentCommentAddedPayload{CommentID: "c-1", IsPublic: true}))
	wantOneEnd(t, reports, chainAcknowledged, string(cancelPublicComment))
}

func TestChainEnds_IncidentMovedOutOfNewStopWhenOneGestureIsEnough(t *testing.T) {
	e, _, reports, _ := incidentRig(t, eitherGesture())
	handle(t, e, incidentMovedOutOfNew(t))
	wantOneEnd(t, reports, chainAcknowledged, string(cancelStateChange))
}

// A work note is not a gesture: nothing is reported.
func TestChainEnds_IncidentWorkNoteReportsNothing(t *testing.T) {
	e, _, reports, _ := incidentRig(t, eitherGesture())
	before := len(reports.all())
	handle(t, e, record(t, events.TypeIncidentCommentAdded, events.IncidentCommentAddedPayload{CommentID: "c-1"}))
	if len(reports.all()) != before {
		t.Errorf("a work note reported %d snapshot(s)", len(reports.all())-before)
	}
}

// 2. Case chains: an assignee on the SRE ladder, both gestures on the CRE
// one, and an engineer's or the assignee's comment after a severity change.
func TestChainEnds_CaseAcknowledgedWhenAssigneeAnswers(t *testing.T) {
	e, store, reports := caseRig(t, LadderCRE, caseCreated(t, "Atlas", "CRITICAL"))
	handle(t, e, caseAssigned(t, "eng@example.com"))
	if len(reports.ends()) != 0 {
		t.Fatalf("an assignment alone reported an end: %+v", reports.ends())
	}
	handle(t, e, caseComment(t, "eng@example.com", false, false))
	got := wantOneEnd(t, reports, chainAcknowledged, string(cancelCaseAcknowledged))
	if got.TargetType != "case" || got.Ladder != "CRE" {
		t.Errorf("end = %+v", got)
	}
	if _, found, _ := store.Get(context.Background(), testIncidentID); found {
		t.Error("the chain is still stored")
	}
}

func TestChainEnds_CaseAssignedStopsTheSRELadder(t *testing.T) {
	e, _, reports := caseRig(t, LadderSRE, caseCreated(t, "Atlas", "CATASTROPHIC"))
	handle(t, e, caseAssigned(t, "eng@example.com"))
	got := wantOneEnd(t, reports, chainAcknowledged, string(cancelAssigned))
	if got.Ladder != "SRE" || got.TargetType != "case" {
		t.Errorf("end = %+v", got)
	}
}

func TestChainEnds_CaseEngineerCommentAfterSeverityChange(t *testing.T) {
	changed := testClock.Add(time.Hour)
	e, _, reports := caseRig(t, LadderCRE, caseCreated(t, "Atlas", "HIGH"))
	handle(t, e, severityChangedAt(t, "HIGH", "CRITICAL", changed))
	if len(reports.ends()) != 0 {
		t.Fatalf("a severity change reported an end: %+v", reports.ends())
	}
	handle(t, e, caseCommentAt(t, "eng@example.com", true, false, changed.Add(time.Minute)))
	wantOneEnd(t, reports, chainAcknowledged, string(cancelEngineerComment))
}

func TestChainEnds_CaseAssigneeCommentAfterSeverityChange(t *testing.T) {
	changed := testClock.Add(time.Hour)
	e, _, reports := caseRig(t, LadderCRE, caseCreated(t, "Atlas", "HIGH"))
	handle(t, e, severityChangedAt(t, "HIGH", "CRITICAL", changed))
	handle(t, e, caseAssigned(t, "eng@example.com"))
	if len(reports.ends()) != 0 {
		t.Fatalf("an assignment reported an end: %+v", reports.ends())
	}
	handle(t, e, caseCommentAt(t, "eng@example.com", false, false, changed.Add(time.Minute)))
	wantOneEnd(t, reports, chainAcknowledged, string(cancelEngineerComment))
}

// caseRig is a chat-only engine of the ladder with the case created and
// reported.
func caseRig(t *testing.T, kind Ladder, created eventbus.Record) (*Engine, *memStore, *fakeChainReports) {
	t.Helper()
	store := newMemStore()
	e := ladderEngine(kind, &fakeChat{}, store)
	reports := &fakeChainReports{}
	e.WithChainReporter(reports)
	handle(t, e, created)
	if _, found, _ := store.Get(context.Background(), testIncidentID); !found {
		t.Fatal("no chain started for the case")
	}
	return e, store, reports
}

// 4. A closed case ends the chain as "ended" (not acknowledged).
func TestChainEnds_CaseClosed(t *testing.T) {
	e, _, reports := caseRig(t, LadderCRE, caseCreated(t, "Atlas", "CRITICAL"))
	handle(t, e, caseStatus(t, "Closed"))
	if chainStatusFor(cancelCaseClosed) != chainEnded {
		t.Fatal("the code no longer maps a closed case to ended")
	}
	wantOneEnd(t, reports, chainEnded, string(cancelCaseClosed))
}

// 5. An incident handed to an SME team: the SRE chain ends as "ended" with the
// handoff as the reason; the SME page itself is not reported.
func TestChainEnds_IncidentHandedToSME(t *testing.T) {
	ladderChat, smeChat, store, notes := &fakeChat{}, &fakeChat{}, newMemStore(), &fakeNotes{}
	e := smeEngine(rotaReader(true), store, notes, ladderChat, smeChat, smeOn)
	reports := &fakeChainReports{}
	e.WithChainReporter(reports)
	handle(t, e, created(t, "Apollo", "HIGH"))
	started := len(reports.all())
	raise(t, e, handoff("Apollo", "asgardeo", "asgardeo", testClock))
	got := wantOneEnd(t, reports, chainEnded, string(cancelEscalatedToSME))
	if got.Ladder != "SRE" || got.TargetType != "incident" {
		t.Errorf("end = %+v", got)
	}
	// Only the SRE chain's own reports: the SME page is never one.
	for _, r := range reports.all() {
		if r.ChainID != reports.all()[0].ChainID {
			t.Errorf("snapshot of another chain %q reported (SME page?)", r.ChainID)
		}
	}
	if started < 1 {
		t.Error("the SRE chain's start was not reported")
	}
}

// 6. An incident stopped by hand is reported as stopped with the reason.
func TestChainEnds_IncidentStoppedByHand(t *testing.T) {
	store := newMemStore()
	e := ladderEngine(LadderSRE, &fakeChat{}, store)
	reports := &fakeChainReports{}
	e.WithChainReporter(reports)
	handle(t, e, created(t, "Apollo", "HIGH"))
	handle(t, e, stopRecord(t, events.StopTargetIncident, "false alarm"))
	got := wantOneEnd(t, reports, chainStopped, "Stopped manually: false alarm")
	if got.TargetType != "incident" || got.Ladder != "SRE" {
		t.Errorf("end = %+v", got)
	}
}

// 7. A severity change replaces a running chain: the new chain is reported
// running under its own id. This service sends nothing for the old one (the
// row is closed as "replaced" by entity-service).
func TestChainEnds_SeverityChangeReplacesARunningChain(t *testing.T) {
	changed := testClock.Add(time.Hour)
	e, store, reports := caseRig(t, LadderCRE, caseCreated(t, "Atlas", "CRITICAL"))
	old := reports.last(t)
	// The new chain starts when the engine's clock says; move it on.
	e.clock = func() time.Time { return changed }
	handle(t, e, severityChangedAt(t, "CRITICAL", "CATASTROPHIC", changed))
	got := reports.last(t)
	if got.Status != "running" || got.EndedAt != nil {
		t.Errorf("the replacing chain = %+v; want running", got)
	}
	if got.ChainID == old.ChainID {
		t.Errorf("the new chain reuses the old chain's id %q", got.ChainID)
	}
	if !got.StartedAt.Equal(changed) {
		t.Errorf("the new chain starts at %v; want the change at %v", got.StartedAt, changed)
	}
	for _, r := range reports.all() {
		if r.Status != "running" {
			t.Errorf("a %q snapshot was sent for the replaced chain: %+v", r.Status, r)
		}
	}
	if st, _, _ := store.Get(context.Background(), testIncidentID); st.Plan.Trigger.Priority != "CATASTROPHIC" {
		t.Errorf("stored chain priority = %q", st.Plan.Trigger.Priority)
	}
}

// 8. What is never reported.
func TestChainEnds_NeverReported(t *testing.T) {
	at := testClock
	base := func() LadderState { return reportPlan(at) }
	cases := map[string]struct {
		kind Ladder
		mod  func(*LadderState)
	}{
		"an SME page chain":        {LadderSRE, func(st *LadderState) { st.Plan.Trigger.Routing.SMETeam = "choreo-sme" }},
		"the SME ladder kind":      {LadderSME, func(*LadderState) {}},
		"an unknown ladder kind":   {Ladder("OTHER"), func(*LadderState) {}},
		"an empty incident id":     {LadderSRE, func(st *LadderState) { st.Plan.Trigger.IncidentID = "" }},
		"an empty id on CRE":       {LadderCRE, func(st *LadderState) { st.Plan.Trigger.IncidentID = "" }},
		"an SME page on CRE":       {LadderCRE, func(st *LadderState) { st.Plan.Trigger.Routing.SMETeam = "choreo-sme" }},
		"a stopped SME page chain": {LadderSRE, func(st *LadderState) { st.Plan.Trigger.Routing.SMETeam = "x"; st.CancelReason = "Stopped manually: r" }},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			reports := &fakeChainReports{}
			e := &Engine{cfg: EngineConfig{Kind: c.kind, CallSendingEnabled: true}, clock: func() time.Time { return at }}
			e.WithChainReporter(reports)
			st := base()
			c.mod(&st)
			e.reportChain(st, chainRunning, "", nil)
			e.reportChain(st, chainFinished, "", nil)
			e.reportEnded(st)
			if got := reports.all(); len(got) != 0 {
				t.Errorf("%d snapshot(s) reported: %+v", len(got), got)
			}
		})
	}
	// And the control: the same state on a CRE or SRE chain is reported.
	for _, kind := range []Ladder{LadderCRE, LadderSRE} {
		reports := &fakeChainReports{}
		e := &Engine{cfg: EngineConfig{Kind: kind, CallSendingEnabled: true}, clock: func() time.Time { return at }}
		e.WithChainReporter(reports)
		e.reportChain(base(), chainRunning, "", nil)
		if len(reports.all()) != 1 {
			t.Errorf("%s: a plain chain was not reported", kind)
		}
	}
}

// 8 (engine level). A raised SME page with no SRE chain under it reports nothing.
func TestChainEnds_SMEPageAloneReportsNothing(t *testing.T) {
	store := newMemStore()
	e := smeEngine(rotaReader(true), store, &fakeNotes{}, &fakeChat{}, &fakeChat{}, smeOn)
	reports := &fakeChainReports{}
	e.WithChainReporter(reports)
	raise(t, e, handoff("Apollo", "asgardeo", "asgardeo", testClock))
	if got := reports.all(); len(got) != 0 {
		t.Errorf("an SME page reported %d snapshot(s): %+v", len(got), got)
	}
}

// 9. The SRE engine end to end: start snapshot, a placed call, a manual stop.
func TestChainEnds_SREEndToEnd(t *testing.T) {
	ctx := context.Background()
	caller, store := &fakeCaller{}, newMemStore()
	e := sreVoiceEngine(caller, store)
	reports := &fakeChainReports{}
	e.WithChainReporter(reports)

	handle(t, e, created(t, "Apollo", "HIGH"))
	start := reports.last(t)
	if start.Status != "running" || start.Ladder != "SRE" || start.TargetType != "incident" || start.Reference != "INC0099001" {
		t.Fatalf("start snapshot = %+v", start)
	}
	if start.NextAt == nil || len(start.Levels) == 0 {
		t.Fatalf("start snapshot has no next call or levels: %+v", start)
	}
	for _, l := range start.Levels {
		for _, c := range l.Calls {
			if c.Outcome != "scheduled" {
				t.Fatalf("a call at the start is %q; want scheduled", c.Outcome)
			}
		}
	}

	if err := e.Tick(ctx, testClock); err != nil {
		t.Fatal(err)
	}
	if len(caller.placed) == 0 {
		t.Fatal("no call was placed")
	}
	after := reports.last(t)
	if after.Status != "running" || after.ChainID != start.ChainID {
		t.Fatalf("snapshot after the call = %+v", after)
	}
	if got := after.Levels[0].Calls[0].Outcome; got != "called" {
		t.Errorf("first call outcome = %q; want called", got)
	}

	handle(t, e, stopRecord(t, events.StopTargetIncident, "handled elsewhere"))
	end := wantOneEnd(t, reports, chainStopped, "Stopped manually: handled elsewhere")
	if end.ChainID != start.ChainID {
		t.Errorf("the stop is chain %q; started as %q", end.ChainID, start.ChainID)
	}
	if got := end.Levels[0].Calls[0].Outcome; got != "called" {
		t.Errorf("a call placed before the stop = %q on the ended snapshot; want called", got)
	}
	for _, l := range end.Levels {
		for _, c := range l.Calls[1:] {
			if c.Outcome == "scheduled" {
				t.Errorf("an unplaced call still reads scheduled on a stopped chain: %+v", c)
			}
		}
	}
}

// 10. A failed call on a running chain is reported with outcome "failed".
func TestChainEnds_FailedCallIsReported(t *testing.T) {
	store, caller := newMemStore(), &fakeCaller{err: &apierror.Error{StatusCode: http.StatusBadRequest}}
	e := testEngine(store, caller, &fakeNotes{}, enabled())
	reports := &fakeChainReports{}
	e.WithChainReporter(reports)
	handle(t, e, createdEvent(t, "CRITICAL", testClock))
	if err := e.Tick(context.Background(), testClock.Add(7*time.Minute)); err != nil {
		t.Fatal(err)
	}
	got := reports.last(t)
	if got.Status != "running" {
		t.Fatalf("status = %q; want running", got.Status)
	}
	var failed int
	for _, l := range got.Levels {
		for _, c := range l.Calls {
			if c.Outcome == "failed" {
				failed++
			}
		}
	}
	if failed == 0 {
		t.Errorf("no call reads failed on %+v", got.Levels)
	}
}

// 11. A redelivery of the starting event sends no second start snapshot.
func TestChainEnds_RedeliveredStartSendsNoSecondSnapshot(t *testing.T) {
	store := newMemStore()
	e := testEngine(store, &fakeCaller{}, &fakeNotes{}, enabled())
	reports := &fakeChainReports{}
	e.WithChainReporter(reports)
	rec := createdEvent(t, "CRITICAL", testClock)
	handle(t, e, rec)
	if len(reports.all()) != 1 {
		t.Fatalf("%d snapshots at the start; want 1", len(reports.all()))
	}
	handle(t, e, rec)
	if len(reports.all()) != 1 {
		t.Errorf("a redelivery sent %d more snapshot(s)", len(reports.all())-1)
	}
}

// The status table, including every reason the engine records for a stop.
func TestChainStatusFor_EveryCancelReason(t *testing.T) {
	cases := []struct {
		reason cancelReason
		want   chainStatus
	}{
		{cancelStateChange, chainAcknowledged},
		{cancelPublicComment, chainAcknowledged},
		{cancelAcknowledged, chainAcknowledged},
		{cancelAssigned, chainAcknowledged},
		{cancelCaseAcknowledged, chainAcknowledged},
		{cancelAssigneeComment, chainAcknowledged},
		{cancelEngineerComment, chainAcknowledged},
		{cancelCaseClosed, chainEnded},
		{cancelEscalatedToSME, chainEnded},
		{cancelReason("Stopped manually: no reason given"), chainStopped},
		{cancelReason("Stopped manually"), chainStopped},
		{cancelReason("something new"), chainEnded},
	}
	for _, c := range cases {
		if got := chainStatusFor(c.reason); got != c.want {
			t.Errorf("chainStatusFor(%q) = %q; want %q", c.reason, got, c.want)
		}
	}
}
