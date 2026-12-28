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
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/events"
)

// The Call alerts tab: every change to a running case or incident chain is
// reported to entity-service as a snapshot (levels, who, outcome), names only.

type fakeChainReports struct {
	mu   sync.Mutex
	sent []CallAlertChainReport
}

func (f *fakeChainReports) Report(r CallAlertChainReport) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, r)
}

func (f *fakeChainReports) last(t *testing.T) CallAlertChainReport {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.sent) == 0 {
		t.Fatal("no chain snapshot was reported")
	}
	return f.sent[len(f.sent)-1]
}

func reportPlan(at time.Time) LadderState {
	plan := Plan{
		Trigger: Trigger{IncidentID: "6f1c2a9e-1b2c-4d5e-8f90-1234567890ab", Number: "INC-1016",
			Priority: "P2", Record: RecordIncident, At: at},
		Channel: ChannelBoth,
		Calls: []PlannedCall{
			{Level: Level0, Ordinal: 1, At: at, Recipient: Recipient{Name: "Rae Example", Email: "rae@example.com"}},
			{Level: Level0, Ordinal: 2, At: at.Add(5 * time.Minute), Recipient: Recipient{Name: "Rae Example", Email: "rae@example.com"}},
			{Level: Level1, Ordinal: 1, At: at.Add(10 * time.Minute), Recipient: Recipient{Name: "Quin Example", Email: "quin@example.com"}},
			{Level: Level1, Ordinal: 1, At: at.Add(10 * time.Minute), Recipient: Recipient{Name: "", Email: "noname@example.com"}},
			{Level: Level2, Ordinal: 1, At: at.Add(20 * time.Minute), Recipient: Recipient{Name: "Kit Example", Email: "kit@example.com"}, HoldCall: true},
		},
		Issues: []PlanIssue{{Level: Level2, At: at.Add(20 * time.Minute), Reason: "NO_NUMBER", Detail: "nonumber@example.com"}},
	}
	return LadderState{Plan: plan, Placed: []bool{true, true, true, false, false}, Failed: []string{"", "", "", "", ""}}
}

func TestChainReport_RunningSnapshot(t *testing.T) {
	at := time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)
	now := at.Add(12 * time.Minute)
	r := chainReportOf(LadderSRE, reportPlan(at), chainRunning, "", nil, now)

	// Milliseconds, so two chains started within one second keep their own ids.
	if r.ChainID != "SRE:incident:6f1c2a9e-1b2c-4d5e-8f90-1234567890ab:"+itoa(at.UnixMilli()) {
		t.Errorf("chain id = %q", r.ChainID)
	}
	if r.TargetType != "incident" || r.Ladder != "SRE" || r.Status != "running" || r.Reference != "INC-1016" || r.Priority != "P2" {
		t.Errorf("header = %+v", r)
	}
	if !r.StartedAt.Equal(at) || !r.ReportedAt.Equal(now) || r.EndedAt != nil {
		t.Errorf("times: started %v reported %v ended %v", r.StartedAt, r.ReportedAt, r.EndedAt)
	}
	if r.NextAt == nil || !r.NextAt.Equal(at.Add(10*time.Minute)) {
		t.Errorf("next call = %v; want the unplaced L2 call at +10m", r.NextAt)
	}
	// The SRE ladder names its rungs from L1.
	if len(r.Levels) != 3 || r.Levels[0].Level != "L1" || r.Levels[1].Level != "L2" || r.Levels[2].Level != "L3" {
		t.Fatalf("levels = %+v", r.Levels)
	}
	// And names their roles the SRE way, not with the CRE ladder's names.
	if r.Levels[0].Role != "L1 Support" || r.Levels[1].Role != "L2 Support" || r.Levels[2].Role != "L3 Support" {
		t.Errorf("roles = %q, %q, %q; want the SRE names", r.Levels[0].Role, r.Levels[1].Role, r.Levels[2].Role)
	}
	if got := r.Levels[0]; len(got.Calls) != 2 || got.Calls[0].Outcome != "called" || got.Calls[1].Attempt != 2 || !got.At.Equal(at) {
		t.Errorf("first level = %+v", got)
	}
	second := r.Levels[1]
	if second.Calls[0].Outcome != "called" || second.Calls[1].Outcome != "scheduled" || second.Calls[1].Name != "Unnamed" {
		t.Errorf("second level = %+v", second)
	}
	third := r.Levels[2]
	if third.Calls[0].Outcome != "scheduled" || !third.Calls[0].Held {
		t.Errorf("a held call = %+v; want scheduled and held", third.Calls[0])
	}
	if len(third.Issues) != 1 || third.Issues[0] != "NO_NUMBER" {
		t.Errorf("issues = %v; want the reason only", third.Issues)
	}
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "@") || strings.Contains(string(b), "chainId") {
		t.Errorf("the snapshot carries an email or its own id: %s", b)
	}
}

func TestChainReport_EndedChainCancelsWhatNeverRang(t *testing.T) {
	at := time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)
	st := reportPlan(at)
	st.Placed[1] = false
	st.Failed[1] = "invalid number"
	ended := at.Add(12 * time.Minute)
	r := chainReportOf(LadderCRE, st, chainStopped, "Stopped manually: false alarm", &ended, ended)
	if r.Ladder != "CRE" || r.Status != "stopped" || r.EndReason != "Stopped manually: false alarm" {
		t.Errorf("header = %+v", r)
	}
	if r.EndedAt == nil || !r.EndedAt.Equal(ended) || r.NextAt != nil {
		t.Errorf("ended %v next %v", r.EndedAt, r.NextAt)
	}
	// The CRE ladder counts from L0.
	if r.Levels[0].Level != "L0" || r.Levels[0].Calls[1].Outcome != "failed" {
		t.Errorf("first level = %+v", r.Levels[0])
	}
	if got := r.Levels[1].Calls[1].Outcome; got != "cancelled" {
		t.Errorf("a call that never rang on a stopped chain = %q; want cancelled", got)
	}
}

func TestChainReport_ChatOnlyIsPosted(t *testing.T) {
	at := time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)
	st := reportPlan(at)
	st.Plan.Channel = ChannelChat
	r := chainReportOf(LadderSRE, st, chainRunning, "", nil, at)
	if got := r.Levels[0].Calls[0].Outcome; got != "posted" {
		t.Errorf("a chat-only rung = %q; want posted", got)
	}
	if r.Channel != "chat" {
		t.Errorf("channel = %q", r.Channel)
	}
}

func TestChainStatusFor(t *testing.T) {
	cases := []struct {
		reason cancelReason
		want   chainStatus
	}{
		{cancelReason(manualStopPrefix + " by Ana: oops"), chainStopped},
		{cancelAcknowledged, chainAcknowledged},
		{cancelAssigned, chainAcknowledged},
		{cancelStateChange, chainAcknowledged},
		{cancelCaseAcknowledged, chainAcknowledged},
		{cancelAssigneeComment, chainAcknowledged},
		{cancelEngineerComment, chainAcknowledged},
		{cancelCaseClosed, chainEnded},
		{cancelEscalatedToSME, chainEnded},
		{"", chainEnded},
	}
	for _, c := range cases {
		if got := chainStatusFor(c.reason); got != c.want {
			t.Errorf("chainStatusFor(%q) = %q; want %q", c.reason, got, c.want)
		}
	}
}

// The engine reports a snapshot when a chain starts, after every rung and
// when it stops; an SME page (stored under its own key) is not reported.
func TestEngine_ReportsCaseChainFromStartToStop(t *testing.T) {
	ctx := context.Background()
	chat, store := &fakeChat{}, newMemStore()
	e := ladderEngine(LadderCRE, chat, store)
	reports := &fakeChainReports{}
	e.WithChainReporter(reports)

	handle(t, e, caseCreated(t, "Atlas", "CRITICAL"))
	first := reports.last(t)
	if first.Status != "running" || first.TargetType != "case" || first.TargetID != testIncidentID || first.Ladder != "CRE" {
		t.Fatalf("snapshot at start = %+v", first)
	}
	started := len(reports.sent)
	// The first call on this case is at +6 minutes.
	if err := e.Tick(ctx, testClock.Add(7*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if len(reports.sent) == started {
		t.Fatal("no snapshot after a rung rang")
	}
	if got := reports.last(t); got.ChainID != first.ChainID || got.Status != "running" {
		t.Errorf("snapshot after a rung = %+v", got)
	}
	handle(t, e, stopRecord(t, events.StopTargetCase, "paged by mistake"))
	end := reports.last(t)
	if end.Status != "stopped" || end.EndedAt == nil || !strings.Contains(end.EndReason, "paged by mistake") {
		t.Errorf("snapshot at the stop = %+v", end)
	}
	for _, r := range reports.sent {
		b, _ := json.Marshal(r)
		if strings.Contains(string(b), "@") {
			t.Fatalf("a snapshot carries an email: %s", b)
		}
	}
}

func TestEngine_ReportsFinishedChain(t *testing.T) {
	ctx := context.Background()
	store, notes := newMemStore(), &fakeNotes{}
	e := testEngine(store, &fakeCaller{}, notes, enabled())
	reports := &fakeChainReports{}
	e.WithChainReporter(reports)
	handle(t, e, createdEvent(t, "CRITICAL", testClock))
	for m := 1; m <= 240; m++ {
		if err := e.Tick(ctx, testClock.Add(time.Duration(m)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	if _, found, _ := store.Get(ctx, testIncidentID); found {
		t.Fatal("the chain did not run to its end")
	}
	if got := reports.last(t); got.Status != "finished" || got.EndedAt == nil || got.TargetType != "incident" {
		t.Errorf("snapshot at the end = %+v", got)
	}
}

// No reporter configured: the engine runs exactly as before.
func TestEngine_NoReporterIsANoOp(t *testing.T) {
	chat, store := &fakeChat{}, newMemStore()
	e := ladderEngine(LadderCRE, chat, store)
	handle(t, e, caseCreated(t, "Atlas", "CRITICAL"))
	if _, found, _ := store.Get(context.Background(), testIncidentID); !found {
		t.Fatal("no chain without a reporter")
	}
}

type fakeChainPutter struct {
	mu    sync.Mutex
	calls []string
	fail  []error
}

func (f *fakeChainPutter) PutCallAlertChain(_ context.Context, chainID string, _ []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, chainID)
	if len(f.fail) > 0 {
		err := f.fail[0]
		f.fail = f.fail[1:]
		return err
	}
	return nil
}

func (f *fakeChainPutter) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// The reporter sends in order, retries a transient failure, gives up at once
// on a 4xx, and never blocks the caller.
func TestChainReporter_RetriesTransientNotRejected(t *testing.T) {
	putter := &fakeChainPutter{fail: []error{
		errors.New("connection reset"),
		&apierror.Error{StatusCode: http.StatusBadRequest},
	}}
	r := NewChainReporter(putter)
	r.retryDelay = time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go r.Run(ctx)
	r.Report(CallAlertChainReport{ChainID: "a"})
	r.Report(CallAlertChainReport{ChainID: "b"})
	waitFor(t, func() bool { return putter.count() >= 3 })
	putter.mu.Lock()
	got := strings.Join(putter.calls, ",")
	putter.mu.Unlock()
	if got != "a,a,b" {
		t.Errorf("puts = %s; want a retried once, b rejected without a retry", got)
	}
}

func TestChainReporter_FullQueueDropsWithoutBlocking(t *testing.T) {
	r := NewChainReporter(&fakeChainPutter{})
	done := make(chan struct{})
	go func() {
		for i := 0; i < chainReportQueue+10; i++ {
			r.Report(CallAlertChainReport{ChainID: "x"})
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Report blocked with nobody draining the queue")
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// Two chains for one record started within the same second get two ids.
func TestChainReport_IDsOfChainsWithinOneSecondDiffer(t *testing.T) {
	at := time.Date(2026, 12, 9, 8, 0, 0, 100_000_000, time.UTC)
	a := chainReportOf(LadderSRE, reportPlan(at), chainRunning, "", nil, at)
	b := chainReportOf(LadderSRE, reportPlan(at.Add(700*time.Millisecond)), chainRunning, "", nil, at)
	if a.ChainID == b.ChainID {
		t.Errorf("both chains are %q", a.ChainID)
	}
}

// A level with more planned calls than entity-service keeps is cut to the
// bound and says so, rather than the whole snapshot being refused.
func TestChainReport_LargeLevelIsTrimmedAndSaysSo(t *testing.T) {
	at := time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)
	st := reportPlan(at)
	st.Plan.Calls, st.Plan.Issues, st.Placed, st.Failed = nil, nil, nil, nil
	for i := 0; i < chainReportMaxCalls+5; i++ {
		st.Plan.Calls = append(st.Plan.Calls, PlannedCall{Level: Level0, Ordinal: i%3 + 1, At: at,
			Recipient: Recipient{Name: "Person " + itoa(int64(i/3))}})
	}
	r := chainReportOf(LadderSRE, st, chainRunning, "", nil, at)
	lv := r.Levels[0]
	if len(lv.Calls) != chainReportMaxCalls {
		t.Errorf("calls = %d, want %d", len(lv.Calls), chainReportMaxCalls)
	}
	if len(lv.Issues) != 1 || lv.Issues[0] != "MORE_CALLS_NOT_SHOWN" {
		t.Errorf("issues = %v, want MORE_CALLS_NOT_SHOWN", lv.Issues)
	}
	small := chainReportOf(LadderSRE, reportPlan(at), chainRunning, "", nil, at)
	for _, l := range small.Levels {
		for _, is := range l.Issues {
			if is == "MORE_CALLS_NOT_SHOWN" {
				t.Errorf("a small level says calls were left out: %+v", l)
			}
		}
	}
}

// With CALL_SENDING_ENABLED=false nobody is contacted: the snapshot says the
// chain is log only, so the tab reads its steps as logged, not called.
func TestEngine_SendingDisabledReportsLogOnly(t *testing.T) {
	store := newMemStore()
	e := testEngine(store, &fakeCaller{}, &fakeNotes{}, EngineConfig{CallSendingEnabled: false})
	reports := &fakeChainReports{}
	e.WithChainReporter(reports)
	handle(t, e, createdEvent(t, "CRITICAL", testClock))
	if got := reports.last(t); got.Channel != string(ChannelLog) {
		t.Errorf("channel = %q, want log", got.Channel)
	}
}

// A large level with many missing numbers still fits entity-service's
// bounds: each issue code is listed once (the tab shows one chip per code),
// at most chainReportMaxIssues of them, and the "calls left out" marker
// always has its place.
func TestChainReport_IssuesAreListedOnceWithinTheLimit(t *testing.T) {
	at := time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)
	st := reportPlan(at)
	st.Plan.Calls, st.Plan.Issues, st.Placed, st.Failed = nil, nil, nil, nil
	for i := 0; i < chainReportMaxCalls+4; i++ {
		st.Plan.Calls = append(st.Plan.Calls, PlannedCall{Level: Level0, Ordinal: 1, At: at,
			Recipient: Recipient{Name: "Person " + itoa(int64(i))}})
	}
	for i := 0; i < chainReportMaxIssues; i++ {
		st.Plan.Issues = append(st.Plan.Issues, PlanIssue{Level: Level0, At: at, Reason: "NO_NUMBER"})
	}
	// More distinct codes than the limit allows.
	for i := 0; i < chainReportMaxIssues+3; i++ {
		st.Plan.Issues = append(st.Plan.Issues, PlanIssue{Level: Level0, At: at, Reason: "CODE_" + itoa(int64(i))})
	}
	r := chainReportOf(LadderSRE, st, chainRunning, "", nil, at)
	lv := r.Levels[0]
	if len(lv.Issues) > chainReportMaxIssues {
		t.Fatalf("issues = %d, want at most %d", len(lv.Issues), chainReportMaxIssues)
	}
	seen := map[string]bool{}
	for _, is := range lv.Issues {
		if seen[is] {
			t.Fatalf("issue %q listed twice: %v", is, lv.Issues)
		}
		seen[is] = true
	}
	if !seen[chainCallsNotShown] || !seen["NO_NUMBER"] {
		t.Fatalf("issues = %v, want NO_NUMBER and %s kept", lv.Issues, chainCallsNotShown)
	}
}
