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

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/notifications"
)

// Scenario: an admin stops an issue's calls by hand (paging.stop_requested).
// No round rings after the stop, the case gets the end summary with who and
// why, and the issue's marker stays, so the same event does not call again.
func TestScenario_ManualStopEndsTheCalls(t *testing.T) {
	ctx := context.Background()
	checker := &countingChecker{}
	p, ent, call, clk := setup(t, checker)
	ev := p0("Product B")
	if err := p.HandleOpened(ctx, ev); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 11*time.Minute)
	if call.calls != 1 {
		t.Fatalf("calls before the stop = %d, want 1", call.calls)
	}
	id := strings.ToUpper(ladderID(ev.Repository, ev.IssueNumber))
	if err := p.Stop(ctx, id, "by Ana Perera: wrong repository", p.now()); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 40*time.Minute)
	if call.calls != 1 {
		t.Fatalf("calls = %d, want 1 (none after the stop)", call.calls)
	}
	if got := lastNote(t, ent); !strings.Contains(got, "stopped manually by Ana Perera: wrong repository") {
		t.Fatalf("summary = %q", got)
	}
	if n, _ := p.rdb.Exists(ctx, statePrefix+ladderID(ev.Repository, ev.IssueNumber), stopPrefix+ladderID(ev.Repository, ev.IssueNumber)).Result(); n != 0 {
		t.Errorf("%d schedule keys left after the stop", n)
	}
	if err := p.HandleOpened(ctx, ev); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 80*time.Minute)
	if call.calls != 1 {
		t.Errorf("calls = %d after the same event again; the issue was handled", call.calls)
	}
}

// A stop for an issue with no calls running stores nothing, so a later P0
// for that issue still calls.
func TestScenario_ManualStopWithNothingRunningHoldsNothingBack(t *testing.T) {
	ctx := context.Background()
	p, _, call, clk := setup(t, &countingChecker{})
	ev := p0("Product B")
	if err := p.Stop(ctx, ladderID(ev.Repository, ev.IssueNumber), "by Ana: nothing yet", p.now()); err != nil {
		t.Fatal(err)
	}
	if n, _ := p.rdb.Exists(ctx, stopPrefix+ladderID(ev.Repository, ev.IssueNumber)).Result(); n != 0 {
		t.Fatal("a stop with nothing running left a mark")
	}
	if err := p.HandleOpened(ctx, ev); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 11*time.Minute)
	if call.calls != 1 {
		t.Fatalf("calls = %d, want the first round", call.calls)
	}
}

// Scenario: with a stop link set, every round card links to the portal's
// stop page for this issue's schedule id.
func TestChatScenario_RoundCardLinksToTheStopPage(t *testing.T) {
	p, ent, _, clk := setup(t, nil)
	chat := &fakeChat{}
	p.WithChat(chat, caseLinkFor).WithStopLink(func(id string) string { return "stop:" + id })
	ent.saved = withChannel(savedJSON, "both")
	ent.roster("L1=l1@example.com")
	if err := p.HandleOpened(context.Background(), p0("Product B")); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 11*time.Minute)
	if len(chat.rounds) == 0 || chat.rounds[0].StopLink != "stop:example-org/integration-repo#42" {
		t.Fatalf("round cards = %+v", chat.rounds)
	}
}

// stoppingChecker stops the issue's calls while GitHub is being checked.
type stoppingChecker struct {
	p     *Pager
	id    string
	clk   *clock
	after time.Time
}

func (c *stoppingChecker) Check(ctx context.Context, _ string, _ int, _ time.Time) (IssueStatus, error) {
	if c.p != nil && !c.clk.now().Before(c.after) {
		_ = c.p.Stop(ctx, c.id, "stopped during the check", c.p.now())
		c.p = nil
	}
	return IssueStatus{}, nil
}

// A stop that lands while GitHub is being checked ends the calls before the
// round is placed: nobody is rung after it.
func TestScenario_StopDuringTheCheckRingsNobody(t *testing.T) {
	ctx := context.Background()
	checker := &stoppingChecker{}
	p, ent, call, clk := setup(t, checker)
	ev := p0("Product B")
	if err := p.HandleOpened(ctx, ev); err != nil {
		t.Fatal(err)
	}
	// The stop lands in the check made when the first round is due.
	checker.p, checker.id, checker.clk, checker.after = p, ladderID(ev.Repository, ev.IssueNumber), clk, opened.Add(10*time.Minute)
	advance(t, p, clk, 11*time.Minute)
	if call.calls != 0 {
		t.Fatalf("calls = %d, want none after a stop during the check", call.calls)
	}
	if got := lastNote(t, ent); !strings.Contains(got, "stopped during the check") {
		t.Errorf("summary = %q", got)
	}
}

// stopOnCall stops the issue's calls while its nth call is being placed.
type stopOnCall struct {
	p     *Pager
	id    string
	n     int
	calls int
}

func (c *stopOnCall) MakeCall(ctx context.Context, _ string, _ string) (notifications.Call, error) {
	c.calls++
	if c.calls == c.n {
		_ = c.p.Stop(ctx, c.id, "by Ana Perera: stopped during the last round", c.p.now())
	}
	return notifications.Call{SID: "CA1"}, nil
}

// A stop made while the last round is ringing is not lost when that round
// ends the schedule: the summary carries the stop's reason, not the ordinary
// "all rounds completed".
func TestScenario_StopDuringTheLastRoundKeepsItsReason(t *testing.T) {
	ctx := context.Background()
	caller := &stopOnCall{n: 3}
	p, _, clk := setupWith(t, &fakeEntity{saved: savedJSON}, caller)
	ent := p.entity.(*fakeEntity)
	ev := p0("Product B")
	caller.p, caller.id = p, ladderID(ev.Repository, ev.IssueNumber)
	if err := p.HandleOpened(ctx, ev); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 40*time.Minute)
	if caller.calls != 3 {
		t.Fatalf("calls = %d, want 3 (one per round)", caller.calls)
	}
	got := lastNote(t, ent)
	if !strings.Contains(got, "stopped manually by Ana Perera: stopped during the last round") {
		t.Fatalf("summary = %q, want the stop's reason", got)
	}
}

// A stop mark that cannot be read holds the step back instead of ringing:
// the claim lapses and the step is tried again, so an accepted stop is never
// skipped by one failed read.
func TestScenario_UnreadableStopMarkRingsNobody(t *testing.T) {
	ctx := context.Background()
	p, _, call, clk := setup(t, &countingChecker{})
	ev := p0("Product B")
	if err := p.HandleOpened(ctx, ev); err != nil {
		t.Fatal(err)
	}
	// A key of the wrong type makes every GET of the mark fail.
	mark := stopPrefix + ladderID(ev.Repository, ev.IssueNumber)
	if err := p.rdb.HSet(ctx, mark, "x", "y").Err(); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 11*time.Minute)
	if call.calls != 0 {
		t.Fatalf("calls = %d with an unreadable stop mark, want none", call.calls)
	}
	if err := p.rdb.Del(ctx, mark).Err(); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 20*time.Minute)
	if call.calls == 0 {
		t.Fatal("the round never rang once the mark could be read")
	}
}
