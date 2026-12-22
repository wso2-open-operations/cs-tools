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

package smegitissue

// One test per agreed scenario of the SME call flow that pager_test.go does
// not already cover. Shared fixtures (savedJSON, setup, p0, advance, the
// fakes) are pager_test.go's.

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/flows"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/notifications"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/paging"
)

// countingChecker answers st and counts the checks.
type countingChecker struct {
	mu     sync.Mutex
	st     IssueStatus
	err    error
	checks int
}

func (c *countingChecker) Check(context.Context, string, int, time.Time) (IssueStatus, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.checks++
	return c.st, c.err
}

// lastNote is the case's latest work note.
func lastNote(t *testing.T, ent *fakeEntity) string {
	t.Helper()
	if len(ent.notes) == 0 {
		t.Fatal("no work note written")
	}
	return ent.notes[len(ent.notes)-1]
}

// Scenario: the issue is closed on GitHub: the calls stop and the summary says so.
func TestScenario_ClosedIssueStopsTheCalls(t *testing.T) {
	checker := &countingChecker{}
	p, ent, call, clk := setup(t, checker)
	if err := p.HandleOpened(context.Background(), p0("Product B")); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 11*time.Minute)
	checker.st = IssueStatus{Closed: true}
	advance(t, p, clk, 40*time.Minute)
	if call.calls != 1 {
		t.Fatalf("calls = %d, want 1 (only before it was closed)", call.calls)
	}
	if !strings.Contains(lastNote(t, ent), "the issue was closed") {
		t.Fatalf("summary = %q", lastNote(t, ent))
	}
}

// Scenario: with the stop check on, GitHub is read every minute, and the
// calls still go at 10, 20 and 30 minutes while nobody takes the issue.
func TestScenario_StopCheckEveryMinuteKeepsTheCallTimes(t *testing.T) {
	checker := &countingChecker{}
	p, _, call, clk := setup(t, checker)
	if err := p.HandleOpened(context.Background(), p0("Product B")); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 9*time.Minute+30*time.Second)
	if call.calls != 0 || checker.checks < 8 {
		t.Fatalf("before 10 min: calls %d, checks %d (want 0 calls, about one check a minute)", call.calls, checker.checks)
	}
	advance(t, p, clk, 31*time.Minute)
	if call.calls != 3 {
		t.Fatalf("calls = %d, want 3", call.calls)
	}
}

// Scenario: a failed GitHub check never stops the calls.
func TestScenario_GitHubDownStillCalls(t *testing.T) {
	p, ent, call, clk := setup(t, &countingChecker{err: errors.New("GitHub answered 502")})
	if err := p.HandleOpened(context.Background(), p0("Product B")); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 31*time.Minute)
	if call.calls != 3 || !strings.Contains(lastNote(t, ent), "all 3 rounds completed") {
		t.Fatalf("calls %d, summary %q", call.calls, lastNote(t, ent))
	}
}

// Scenario: CALL_SENDING_ENABLED=false rings nobody even on the call channel,
// and the record says "logged".
func TestScenario_CallSendingOffRingsNobody(t *testing.T) {
	p, ent, call, clk := setup(t, nil)
	p.sending = false
	if err := p.HandleOpened(context.Background(), p0("Product B")); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 31*time.Minute)
	if call.calls != 0 || !strings.Contains(lastNote(t, ent), "logged (no call placed)") {
		t.Fatalf("calls %d, summary %q", call.calls, lastNote(t, ent))
	}
}

// Scenario: the "both" channel places the calls (its Chat card is not built yet).
func TestScenario_BothChannelPlacesCalls(t *testing.T) {
	p, ent, call, clk := setup(t, nil)
	ent.saved = strings.Replace(savedJSON, `"channel":"call"`, `"channel":"both"`, 1)
	if err := p.HandleOpened(context.Background(), p0("Product B")); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 31*time.Minute)
	if call.calls != 3 {
		t.Fatalf("calls = %d, want 3", call.calls)
	}
}

// Scenario: every lead named for the product is called in the same round.
func TestScenario_SeveralProductLeadsAreAllCalled(t *testing.T) {
	p, ent, call, clk := setup(t, nil)
	ent.saved = strings.Replace(savedJSON, `{"name":"Lead B","email":"b@example.com","products":["Product B"]}`,
		`{"name":"Lead B","email":"b@example.com","products":["Product B"]},{"name":"Lead B2","email":"b2@example.com","products":["Product A","Product B"]}`, 1)
	if err := p.HandleOpened(context.Background(), p0("Product B")); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 31*time.Minute)
	if call.calls != 6 {
		t.Fatalf("calls = %d, want 6 (two product leads, three rounds)", call.calls)
	}
	if got := strings.Join(ent.dialed[0], ","); got != "b@example.com,b2@example.com" {
		t.Fatalf("round 1 dialed %s", got)
	}
}

// Scenario: the repository and the product match whatever their letter case.
func TestScenario_RepositoryAndProductMatchIgnoringCase(t *testing.T) {
	p, ent, call, clk := setup(t, nil)
	ev := p0("product b")
	ev.Repository = "Example-Org/Integration-Repo"
	if err := p.HandleOpened(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 11*time.Minute)
	if call.calls != 1 || ent.dialed[0][0] != "b@example.com" {
		t.Fatalf("calls %d, dialed %v", call.calls, ent.dialed)
	}
}

// Scenario: saved timing inside the file's limits is the schedule; a saved
// rounds value (from before it stopped being a setting) is not: there is
// always one round per level, L1, L2 and L3.
func TestScenario_SavedScheduleWithinLimitsIsUsed(t *testing.T) {
	p, ent, call, clk := setup(t, nil)
	ent.saved = strings.Replace(savedJSON, `"initialWaitMinutes":10,"intervalMinutes":10,"rounds":3`,
		`"initialWaitMinutes":5,"intervalMinutes":5,"rounds":2`, 1)
	if err := p.HandleOpened(context.Background(), p0("Product B")); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 5*time.Minute+30*time.Second)
	if call.calls != 1 {
		t.Fatalf("calls at 5 min = %d, want 1", call.calls)
	}
	advance(t, p, clk, 31*time.Minute)
	if call.calls != 3 || !strings.Contains(lastNote(t, ent), "all 3 rounds") {
		t.Fatalf("calls %d, summary %q", call.calls, lastNote(t, ent))
	}
}

// Scenario: saved settings outside the limits are ignored; the file's
// 10/20/30 is used.
func TestScenario_SavedScheduleOutsideLimitsFallsBackToTheFile(t *testing.T) {
	p, ent, call, clk := setup(t, nil)
	ent.saved = strings.Replace(savedJSON, `"initialWaitMinutes":10`, `"initialWaitMinutes":120`, 1)
	if err := p.HandleOpened(context.Background(), p0("Product B")); err != nil {
		t.Fatal(err)
	}
	// The file's first call is at 10 min, not earlier, and one call is placed then.
	advance(t, p, clk, 9*time.Minute+30*time.Second)
	if call.calls != 0 {
		t.Fatalf("calls before 10 min = %d, want 0", call.calls)
	}
	advance(t, p, clk, 10*time.Minute+30*time.Second)
	if call.calls != 1 {
		t.Fatalf("calls at 10 min = %d, want 1", call.calls)
	}
	advance(t, p, clk, 31*time.Minute)
	if call.calls != 3 {
		t.Fatalf("calls = %d, want 3 at the file's times", call.calls)
	}
}

// Scenario: a lead with no number is counted and skipped; nobody else is affected.
func TestScenario_LeadWithoutANumberIsSkipped(t *testing.T) {
	ent := &numberlessEntity{fakeEntity: &fakeEntity{saved: savedJSON}, without: "b@example.com"}
	p, call, clk := setupWith(t, ent, &fakeCaller{})
	if err := p.HandleOpened(context.Background(), p0("Product B")); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 31*time.Minute)
	if call.calls != 0 || !strings.Contains(lastNote(t, ent.fakeEntity), "1 with no number") {
		t.Fatalf("calls %d, summary %q", call.calls, lastNote(t, ent.fakeEntity))
	}
}

// Scenario: the number lookup fails: that round rings nobody, the next ones still run.
func TestScenario_NumberLookupFailureSkipsOnlyThatRound(t *testing.T) {
	ent := &numberlessEntity{fakeEntity: &fakeEntity{saved: savedJSON}, failFirst: true}
	p, call, clk := setupWith(t, ent, &fakeCaller{})
	if err := p.HandleOpened(context.Background(), p0("Product B")); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 31*time.Minute)
	if call.calls != 2 || !strings.Contains(lastNote(t, ent.fakeEntity), "numbers could not be read") {
		t.Fatalf("calls %d, summary %q", call.calls, lastNote(t, ent.fakeEntity))
	}
}

// Scenario: a call Twilio refuses is counted as failed; the rounds carry on.
func TestScenario_FailedCallIsCountedAndTheRoundsCarryOn(t *testing.T) {
	caller := &flakyCaller{failFirst: 1}
	p, _, clk := setupWith(t, &fakeEntity{saved: savedJSON}, caller)
	ent := p.entity.(*fakeEntity)
	if err := p.HandleOpened(context.Background(), p0("Product B")); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 31*time.Minute)
	if caller.attempts != 3 || !strings.Contains(lastNote(t, ent), "1 failed") {
		t.Fatalf("attempts %d, summary %q", caller.attempts, lastNote(t, ent))
	}
}

// Scenario: entity-service cannot be read: the event is retried (error), and
// nothing is claimed, so the retry schedules the calls.
func TestScenario_SettingsUnreadableIsRetried(t *testing.T) {
	ent := &numberlessEntity{fakeEntity: &fakeEntity{saved: savedJSON}, settingsErr: errors.New("entity-service 503")}
	p, call, clk := setupWith(t, ent, &fakeCaller{})
	if err := p.HandleOpened(context.Background(), p0("Product B")); err == nil {
		t.Fatal("want an error so the record is retried")
	}
	ent.settingsErr = nil
	if err := p.HandleOpened(context.Background(), p0("Product B")); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 11*time.Minute)
	if call.calls != 1 {
		t.Fatalf("calls after the retry = %d, want 1", call.calls)
	}
}

// Scenario: a failed work note never stops the calls.
func TestScenario_WorkNoteFailureDoesNotStopTheCalls(t *testing.T) {
	ent := &numberlessEntity{fakeEntity: &fakeEntity{saved: savedJSON}, noteErr: errors.New("entity-service 500")}
	p, call, clk := setupWith(t, ent, &fakeCaller{})
	if err := p.HandleOpened(context.Background(), p0("Product B")); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 31*time.Minute)
	if call.calls != 3 {
		t.Fatalf("calls = %d, want 3", call.calls)
	}
}

// Scenario: an event that arrives late is timed from when the issue was
// opened: 15 minutes late, round 1 goes at once and round 2 at 20 minutes.
func TestScenario_LateEventIsTimedFromTheIssue(t *testing.T) {
	p, _, call, clk := setup(t, nil)
	clk.t = opened.Add(15 * time.Minute)
	if err := p.HandleOpened(context.Background(), p0("Product B")); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 15*time.Minute+30*time.Second)
	if call.calls != 1 {
		t.Fatalf("calls at once = %d, want 1", call.calls)
	}
	advance(t, p, clk, 19*time.Minute+30*time.Second)
	if call.calls != 1 {
		t.Fatalf("called round 2 early: %d", call.calls)
	}
	advance(t, p, clk, 21*time.Minute)
	if call.calls != 2 {
		t.Fatalf("calls at 20 min = %d, want 2", call.calls)
	}
}

// Scenario: two replicas tick the same schedule: each round rings once.
func TestScenario_TwoReplicasCallEachRoundOnce(t *testing.T) {
	mr := miniredis.RunT(t)
	flow, err := flows.LoadCaseGitIssues()
	if err != nil {
		t.Fatal(err)
	}
	ent, call, clk := &fakeEntity{saved: savedJSON}, &fakeCaller{}, &clock{t: opened}
	a := New(redis.NewClient(&redis.Options{Addr: mr.Addr()}), ent, call, nil, flow, true)
	b := New(redis.NewClient(&redis.Options{Addr: mr.Addr()}), ent, call, nil, flow, true)
	a.now, b.now = clk.now, clk.now
	if err := a.HandleOpened(context.Background(), p0("Product B")); err != nil {
		t.Fatal(err)
	}
	if err := b.HandleOpened(context.Background(), p0("Product B")); err != nil {
		t.Fatal(err)
	}
	for clk.t.Before(opened.Add(31 * time.Minute)) {
		clk.t = clk.t.Add(30 * time.Second)
		var wg sync.WaitGroup
		for _, p := range []*Pager{a, b} {
			wg.Add(1)
			go func(p *Pager) { defer wg.Done(); _ = p.Tick(context.Background()) }(p)
		}
		wg.Wait()
	}
	if call.calls != 3 {
		t.Fatalf("calls = %d, want 3 across both replicas", call.calls)
	}
}

// Scenario: an unreadable stored schedule is dropped, not called or retried for ever.
func TestScenario_UnreadableScheduleIsDropped(t *testing.T) {
	p, _, call, clk := setup(t, nil)
	ctx := context.Background()
	if err := p.rdb.Set(ctx, statePrefix+"x#1", "{not json", time.Hour).Err(); err != nil {
		t.Fatal(err)
	}
	if err := p.rdb.ZAdd(ctx, wakeKey, redis.Z{Score: float64(opened.Unix()), Member: "x#1"}).Err(); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, time.Minute)
	if n, _ := p.rdb.ZCard(ctx, wakeKey).Result(); n != 0 || call.calls != 0 {
		t.Fatalf("wake entries %d, calls %d; want the bad schedule gone", n, call.calls)
	}
}

// Scenario: a repeat of an issue with no SME team writes its note once.
func TestScenario_NoTeamNoteIsWrittenOnce(t *testing.T) {
	p, ent, _, _ := setup(t, nil)
	ev := p0("Product B")
	ev.Repository = "example-org/other-repo"
	for i := 0; i < 2; i++ {
		if err := p.HandleOpened(context.Background(), ev); err != nil {
			t.Fatal(err)
		}
	}
	if len(ent.notes) != 1 {
		t.Fatalf("notes = %d, want 1", len(ent.notes))
	}
}

// setupWith is setup with an Entity and Caller of the test's choosing.
func setupWith(t *testing.T, ent Entity, caller Caller) (*Pager, *fakeCaller, *clock) {
	t.Helper()
	mr := miniredis.RunT(t)
	flow, err := flows.LoadCaseGitIssues()
	if err != nil {
		t.Fatal(err)
	}
	clk := &clock{t: opened}
	p := New(redis.NewClient(&redis.Options{Addr: mr.Addr()}), ent, caller, nil, flow, true)
	p.now = clk.now
	fc, _ := caller.(*fakeCaller)
	if fc == nil {
		fc = &fakeCaller{}
	}
	return p, fc, clk
}

// numberlessEntity wraps fakeEntity with the failures the scenarios need.
type numberlessEntity struct {
	*fakeEntity
	without     string // this email has no number
	empty       string // this email comes back with an empty number
	failFirst   bool   // the first number lookup fails
	settingsErr error
	noteErr     error
	lookups     int
}

func (n *numberlessEntity) SMEGitIssueAlerts(ctx context.Context) ([]byte, error) {
	if n.settingsErr != nil {
		return nil, n.settingsErr
	}
	return n.fakeEntity.SMEGitIssueAlerts(ctx)
}

func (n *numberlessEntity) DialNumbers(ctx context.Context, emails []string) (map[string]paging.DialNumber, error) {
	n.lookups++
	if n.failFirst && n.lookups == 1 {
		return nil, errors.New("entity-service 503")
	}
	out, err := n.fakeEntity.DialNumbers(ctx, emails)
	delete(out, n.without)
	if n.empty != "" {
		out[n.empty] = paging.DialNumber{}
	}
	return out, err
}

func (n *numberlessEntity) AppendCaseWorkNote(ctx context.Context, caseID, note string) error {
	_ = n.fakeEntity.AppendCaseWorkNote(ctx, caseID, note)
	return n.noteErr
}

// flakyCaller fails its first failFirst calls.
type flakyCaller struct {
	failFirst int
	attempts  int
}

func (c *flakyCaller) MakeCall(context.Context, string, string) (notifications.Call, error) {
	c.attempts++
	if c.attempts <= c.failFirst {
		return notifications.Call{}, errors.New("twilio 500")
	}
	return notifications.Call{SID: "CA1"}, nil
}

// Scenario: a lead whose number comes back empty is skipped like one with none.
func TestScenario_LeadWithAnEmptyNumberIsSkipped(t *testing.T) {
	ent := &numberlessEntity{fakeEntity: &fakeEntity{saved: savedJSON}, empty: "b@example.com"}
	p, call, clk := setupWith(t, ent, &fakeCaller{})
	if err := p.HandleOpened(context.Background(), p0("Product B")); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 31*time.Minute)
	if call.calls != 0 || !strings.Contains(lastNote(t, ent.fakeEntity), "1 with no number") {
		t.Fatalf("calls %d, summary %q", call.calls, lastNote(t, ent.fakeEntity))
	}
}

// Scenario: of two replicas that read the same due schedule, only the one
// whose claim removed it acts.
func TestScenario_OnlyOneReplicaClaimsADueSchedule(t *testing.T) {
	p, _, _, _ := setup(t, nil)
	ctx := context.Background()
	if err := p.rdb.ZAdd(ctx, wakeKey, redis.Z{Score: 1, Member: "x#1"}).Err(); err != nil {
		t.Fatal(err)
	}
	if !p.claim(ctx, "x#1") {
		t.Fatal("first claim refused")
	}
	if p.claim(ctx, "x#1") {
		t.Fatal("second claim granted; two replicas would both call")
	}
}

// Scenario: the schedule cannot be stored: the event is retried (error) and
// the issue's claim is released, so the retry schedules the calls.
func TestScenario_StoreFailureReleasesTheClaim(t *testing.T) {
	p, _, call, clk := setup(t, nil)
	ctx := context.Background()
	// A wake index of the wrong type makes the store's ZADD fail.
	if err := p.rdb.Set(ctx, wakeKey, "not a sorted set", 0).Err(); err != nil {
		t.Fatal(err)
	}
	if err := p.HandleOpened(ctx, p0("Product B")); err == nil {
		t.Fatal("want an error so the record is retried")
	}
	if err := p.rdb.Del(ctx, wakeKey).Err(); err != nil {
		t.Fatal(err)
	}
	if err := p.HandleOpened(ctx, p0("Product B")); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 11*time.Minute)
	if call.calls != 1 {
		t.Fatalf("calls after the retry = %d, want 1", call.calls)
	}
}
