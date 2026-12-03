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

// P0 issues seen on GitHub with no case behind them. Shared fixtures are
// pager_test.go's.

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/events"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/notifications"
)

// sayingCaller records what each call says.
type sayingCaller struct{ said []string }

func (c *sayingCaller) MakeCall(_ context.Context, _ string, msg string) (notifications.Call, error) {
	c.said = append(c.said, msg)
	return notifications.Call{SID: "CA1"}, nil
}

// noCaseP0 is the event for the same issue as p0, seen on GitHub, no case.
func noCaseP0() events.CaseGitHubIssueOpenedPayload {
	ev := p0("")
	ev.CaseID, ev.CaseNumber, ev.OpenedBy = "", "", "github:reporter"
	return ev
}

// Scenario: a P0 issue opened on GitHub with no case is called like any
// other (the all-products lead, every round), the call names the issue, not
// a case, and no work note is attempted anywhere.
func TestGitHubIssue_NoCaseIsCalledAndOnlyLogged(t *testing.T) {
	ent := &fakeEntity{saved: savedJSON}
	caller := &sayingCaller{}
	p, _, clk := setupWith(t, ent, caller)
	if err := p.HandleOpened(context.Background(), noCaseP0()); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 31*time.Minute)
	if len(caller.said) != 3 {
		t.Fatalf("calls = %d, want 3 rounds", len(caller.said))
	}
	if !strings.Contains(caller.said[0], "on GitHub, issue number 42") || strings.Contains(caller.said[0], "from case") {
		t.Fatalf("call says %q", caller.said[0])
	}
	if len(ent.notes) != 0 {
		t.Fatalf("work notes written for an issue with no case: %v", ent.notes)
	}
}

// Scenario: the issue was seen on GitHub first and its case's event comes
// after: the calls are not scheduled twice, the case gets the "already
// scheduled" note at once, and the end summary goes on it too.
func TestGitHubIssue_CaseEventAfterwardsAdoptsTheCase(t *testing.T) {
	ent := &fakeEntity{saved: savedJSON}
	caller := &sayingCaller{}
	p, _, clk := setupWith(t, ent, caller)
	ctx := context.Background()
	if err := p.HandleOpened(ctx, noCaseP0()); err != nil {
		t.Fatal(err)
	}
	clk.t = opened.Add(2 * time.Minute)
	for i := 0; i < 2; i++ { // a repeat of the case event is noted once
		if err := p.HandleOpened(ctx, p0("Product B")); err != nil {
			t.Fatal(err)
		}
	}
	if len(ent.notes) != 1 || !strings.Contains(ent.notes[0], "already scheduled") {
		t.Fatalf("notes after the case event: %v", ent.notes)
	}
	advance(t, p, clk, 31*time.Minute)
	if len(caller.said) != 3 {
		t.Fatalf("calls = %d, want 3 (scheduled once)", len(caller.said))
	}
	if !strings.Contains(caller.said[1], "from case CS0001") {
		t.Fatalf("a call after the case came says %q", caller.said[1])
	}
	if end := lastNote(t, ent); !strings.Contains(end, "SME call alerts ended") {
		t.Fatalf("end summary not on the case: %q", end)
	}
	if n, _ := p.rdb.Exists(ctx, casePrefix+ladderID("example-org/integration-repo", 42)).Result(); n != 0 {
		t.Fatal("the adopted case link outlived the schedule")
	}
}

// Scenario: the case's event came first: the GitHub one is a repeat and
// changes nothing (one schedule, the case's notes only).
func TestGitHubIssue_SeenAfterTheCaseIsARepeat(t *testing.T) {
	ent := &fakeEntity{saved: savedJSON}
	p, call, clk := setupWith(t, ent, &fakeCaller{})
	ctx := context.Background()
	if err := p.HandleOpened(ctx, p0("Product B")); err != nil {
		t.Fatal(err)
	}
	if err := p.HandleOpened(ctx, noCaseP0()); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 31*time.Minute)
	if call.calls != 3 || len(ent.notes) != 2 {
		t.Fatalf("calls %d, notes %d; want 3 calls, scheduled + ended notes", call.calls, len(ent.notes))
	}
}

// Scenario: a case-less issue in a repository no team owns writes no note
// (there is no case) and is not retried.
func TestGitHubIssue_NoCaseNoTeamIsOnlyLogged(t *testing.T) {
	ent := &fakeEntity{saved: savedJSON}
	p, _, _ := setupWith(t, ent, &fakeCaller{})
	ev := noCaseP0()
	ev.Repository = "example-org/other-repo"
	if err := p.HandleOpened(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	if len(ent.notes) != 0 {
		t.Fatalf("notes: %v", ent.notes)
	}
}

// Scenario: the GitHub event has no product and the team has only
// product-specific leads, so nobody is called; the case's event for the same
// issue then names Product B: its lead is called (the first event did not
// block the schedule).
func TestGitHubIssue_NobodyFirstDoesNotBlockALaterSchedule(t *testing.T) {
	ent := &fakeEntity{saved: strings.Replace(savedJSON,
		`{"name":"Lead All","email":"all@example.com","products":[]},`, ``, 1)}
	caller := &sayingCaller{}
	p, _, clk := setupWith(t, ent, caller)
	ctx := context.Background()
	if err := p.HandleOpened(ctx, noCaseP0()); err != nil {
		t.Fatal(err)
	}
	if err := p.HandleOpened(ctx, p0("Product B")); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 31*time.Minute)
	if len(caller.said) != 3 {
		t.Fatalf("calls = %d, want the Product B lead called every round", len(caller.said))
	}
}

// Scenario: the GitHub event came first and scheduled the all-products lead;
// the case's event names Product B, which has a lead of its own: the rounds
// from then on call the Product B lead, and the case's note names them.
func TestGitHubIssue_AdoptedCaseCallsItsProductsLead(t *testing.T) {
	ent := &fakeEntity{saved: savedJSON}
	p, _, clk := setupWith(t, ent, &sayingCaller{})
	ctx := context.Background()
	if err := p.HandleOpened(ctx, noCaseP0()); err != nil {
		t.Fatal(err)
	}
	if err := p.HandleOpened(ctx, p0("Product B")); err != nil {
		t.Fatal(err)
	}
	if len(ent.notes) != 1 || !strings.Contains(ent.notes[0], "Lead B") || strings.Contains(ent.notes[0], "Lead All") {
		t.Fatalf("adoption note %v", ent.notes)
	}
	advance(t, p, clk, 31*time.Minute)
	for i, d := range ent.dialed {
		if len(d) != 1 || d[0] != "b@example.com" {
			t.Fatalf("round %d dialed %v, want the Product B lead", i+1, d)
		}
	}
	if len(ent.dialed) != 3 {
		t.Fatalf("rounds dialed %d, want 3", len(ent.dialed))
	}
}

// Scenario: the adopted case (with its Product B lead) can't be read when a
// round is due: the round is not placed with the GitHub event's all-products
// lead; it waits for the claim to lapse, and once the read works the Product
// B lead is called.
func TestGitHubIssue_UnreadableAdoptedCaseDefersTheRound(t *testing.T) {
	ent := &fakeEntity{saved: savedJSON}
	p, _, clk := setupWith(t, ent, &sayingCaller{})
	ctx := context.Background()
	if err := p.HandleOpened(ctx, noCaseP0()); err != nil {
		t.Fatal(err)
	}
	if err := p.HandleOpened(ctx, p0("Product B")); err != nil {
		t.Fatal(err)
	}
	key := casePrefix + ladderID("example-org/integration-repo", 42)
	link, err := p.rdb.Get(ctx, key).Result()
	if err != nil {
		t.Fatal(err)
	}
	// A key of another type makes GET fail (WRONGTYPE).
	if err := p.rdb.Del(ctx, key).Err(); err != nil {
		t.Fatal(err)
	}
	if err := p.rdb.RPush(ctx, key, "x").Err(); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 11*time.Minute)
	if len(ent.dialed) != 0 {
		t.Fatalf("dialed %v while the adopted case could not be read", ent.dialed)
	}
	if err := p.rdb.Del(ctx, key).Err(); err != nil {
		t.Fatal(err)
	}
	if err := p.rdb.Set(ctx, key, link, time.Hour).Err(); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 10*time.Minute+claimLease+time.Minute)
	if len(ent.dialed) == 0 || len(ent.dialed[0]) != 1 || ent.dialed[0][0] != "b@example.com" {
		t.Fatalf("dialed %v, want the Product B lead once the case can be read", ent.dialed)
	}
}

// Scenario: a lead removed (or deactivated, which drops them from the list)
// after the calls were scheduled is not called in later rounds.
func TestGitHubIssue_LeadNoLongerOnTheTeamIsNotCalled(t *testing.T) {
	ent := &fakeEntity{saved: savedJSON}
	p, _, clk := setupWith(t, ent, &sayingCaller{})
	if err := p.HandleOpened(context.Background(), p0("Product B")); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 11*time.Minute)
	if len(ent.dialed) != 1 {
		t.Fatalf("round 1 dialed %v", ent.dialed)
	}
	ent.saved = strings.Replace(savedJSON, `{"name":"Lead B","email":"b@example.com","products":["Product B"]}`, ``, 1)
	ent.saved = strings.Replace(ent.saved, `"products":[]},`, `"products":[]}`, 1)
	advance(t, p, clk, 31*time.Minute)
	if len(ent.dialed) != 1 {
		t.Fatalf("dialed %v after the lead left the team", ent.dialed)
	}
	if end := lastNote(t, ent); !strings.Contains(end, "none of the leads is a lead any more") {
		t.Fatalf("end note %q", end)
	}
}

// Scenario: the GitHub event scheduled the calls; the team then lost its
// leads and the case's event finds nobody: the case adopts the running
// schedule ("already scheduled"), not a "nobody is called" note.
func TestGitHubIssue_NobodyNowButAScheduleRunsAdoptsIt(t *testing.T) {
	ent := &fakeEntity{saved: savedJSON}
	p, _, _ := setupWith(t, ent, &sayingCaller{})
	ctx := context.Background()
	if err := p.HandleOpened(ctx, noCaseP0()); err != nil {
		t.Fatal(err)
	}
	ent.saved = `{"teams":[{"key":"integration","name":"Integration","repository":"example-org/integration-repo","products":["Product B"],"leads":[]}],` +
		`"settings":{"enabled":true,"channel":"call","initialWaitMinutes":10,"intervalMinutes":10,"rounds":3}}`
	if err := p.HandleOpened(ctx, p0("Product B")); err != nil {
		t.Fatal(err)
	}
	if len(ent.notes) != 1 || !strings.Contains(ent.notes[0], "already scheduled") {
		t.Fatalf("notes %v", ent.notes)
	}
}

// Scenario: the calls ended before the case's event arrived: there is no
// schedule to adopt, so no link is written and no summary is promised.
func TestGitHubIssue_NoAdoptionAfterTheCallsEnded(t *testing.T) {
	ent := &fakeEntity{saved: savedJSON}
	p, _, _ := setupWith(t, ent, &sayingCaller{})
	ctx := context.Background()
	if err := p.HandleOpened(ctx, noCaseP0()); err != nil {
		t.Fatal(err)
	}
	id := ladderID("example-org/integration-repo", 42)
	if err := p.rdb.Del(ctx, statePrefix+id).Err(); err != nil { // as finish would
		t.Fatal(err)
	}
	if err := p.HandleOpened(ctx, p0("Product B")); err != nil {
		t.Fatal(err)
	}
	if n, _ := p.rdb.Exists(ctx, casePrefix+id).Result(); n != 0 || len(ent.notes) != 0 {
		t.Fatalf("link %d, notes %v; want neither", n, ent.notes)
	}
}

// adoptDuringCheck adopts a case while the GitHub check runs, as a case
// event arriving mid-step would.
type adoptDuringCheck struct {
	p    *Pager
	once bool
}

func (c *adoptDuringCheck) Check(ctx context.Context, _ string, _ int, _ time.Time) (IssueStatus, error) {
	if !c.once {
		c.once = true
		_ = c.p.HandleOpened(ctx, p0("Product B"))
	}
	return IssueStatus{}, nil
}

// Scenario: a case adopted during the round's GitHub check is the one that
// round calls for (its Product B lead), not the schedule's earlier choice.
func TestGitHubIssue_CaseAdoptedDuringTheCheckIsUsedThatRound(t *testing.T) {
	checker := &adoptDuringCheck{}
	p, ent, _, clk := setup(t, checker)
	checker.p = p
	if err := p.HandleOpened(context.Background(), noCaseP0()); err != nil {
		t.Fatal(err)
	}
	clk.t = opened.Add(10 * time.Minute)
	checker.once = false
	advance(t, p, clk, 11*time.Minute)
	if len(ent.dialed) == 0 || strings.Join(ent.dialed[0], ",") != "b@example.com" {
		t.Fatalf("first round dialed %v, want the adopted case's Product B lead", ent.dialed)
	}
}
