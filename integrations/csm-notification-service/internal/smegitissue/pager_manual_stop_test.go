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
	if err := p.Stop(ctx, id, "wrong repository"); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 40*time.Minute)
	if call.calls != 1 {
		t.Fatalf("calls = %d, want 1 (none after the stop)", call.calls)
	}
	if got := lastNote(t, ent); !strings.Contains(got, "stopped manually: wrong repository") {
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
	if err := p.Stop(ctx, ladderID(ev.Repository, ev.IssueNumber), "nothing yet"); err != nil {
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
		_ = c.p.Stop(ctx, c.id, "stopped during the check")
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
