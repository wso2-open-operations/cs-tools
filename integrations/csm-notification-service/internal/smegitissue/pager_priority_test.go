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

// Which priorities call: P0 always, P1 to P3 only when switched on in the
// Alert Settings SME tab (settings.priorities). One scenario per test.

package smegitissue

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/events"
)

// savedWithPriorities is savedJSON with these priorities switched on.
func savedWithPriorities(p ...string) string {
	return strings.Replace(savedJSON, `"rounds":3}`, `"rounds":3,"priorities":["`+strings.Join(p, `","`)+`"]}`, 1)
}

func withPriority(ev events.CaseGitHubIssueOpenedPayload, p string) events.CaseGitHubIssueOpenedPayload {
	ev.Priority = p
	return ev
}

// Scenario: with only P0 on (the default, saved settings with no
// priorities), a P2 issue calls nobody and leaves nothing behind, so the
// same issue raised to P0 later is scheduled as a new P0.
func TestPriority_OffByDefaultThenRaisedToP0(t *testing.T) {
	ent := &fakeEntity{saved: savedJSON}
	caller := &sayingCaller{}
	p, _, clk := setupWith(t, ent, caller)
	ctx := context.Background()
	if err := p.HandleOpened(ctx, withPriority(p0("Product B"), "P2")); err != nil {
		t.Fatal(err)
	}
	if len(ent.notes) != 0 {
		t.Fatalf("a P2 issue with P2 off wrote notes: %v", ent.notes)
	}
	if n, _ := p.rdb.Exists(ctx, pagePrefix+ladderID("example-org/integration-repo", 42)).Result(); n != 0 {
		t.Fatal("a P2 issue with P2 off left the schedule's marker, which would stop a later P0")
	}
	clk.t = opened.Add(5 * time.Minute)
	if err := p.HandleOpened(ctx, p0("Product B")); err != nil {
		t.Fatal(err)
	}
	if len(ent.notes) != 1 || !strings.Contains(ent.notes[0], "P0 Git issue") {
		t.Fatalf("notes after the P0: %v", ent.notes)
	}
	advance(t, p, clk, 45*time.Minute)
	if len(caller.said) != 3 {
		t.Fatalf("calls = %d, want 3 for the P0", len(caller.said))
	}
}

// Scenario: P2 switched on: a P2 issue is called like a P0 (same timing and
// roster), and its work notes name P2.
func TestPriority_SwitchedOnCalls(t *testing.T) {
	ent := &fakeEntity{saved: savedWithPriorities("P0", "P2")}
	caller := &sayingCaller{}
	p, _, clk := setupWith(t, ent, caller)
	if err := p.HandleOpened(context.Background(), withPriority(p0("Product B"), "P2")); err != nil {
		t.Fatal(err)
	}
	if len(ent.notes) != 1 || !strings.Contains(ent.notes[0], "scheduled for P2 Git issue") {
		t.Fatalf("schedule note %v, want it to name P2", ent.notes)
	}
	advance(t, p, clk, 31*time.Minute)
	if len(caller.said) != 3 {
		t.Fatalf("calls = %d, want 3", len(caller.said))
	}
	if end := lastNote(t, ent); !strings.Contains(end, "ended for P2 Git issue") {
		t.Fatalf("end note %q, want it to name P2", end)
	}
}

// Scenario: P3 stays off while only P2 is switched on; P1 likewise.
func TestPriority_OnlyTheSwitchedOnOnes(t *testing.T) {
	for _, prio := range []string{"P1", "P3"} {
		t.Run(prio, func(t *testing.T) {
			ent := &fakeEntity{saved: savedWithPriorities("P0", "P2")}
			caller := &sayingCaller{}
			p, _, clk := setupWith(t, ent, caller)
			if err := p.HandleOpened(context.Background(), withPriority(p0("Product B"), prio)); err != nil {
				t.Fatal(err)
			}
			advance(t, p, clk, 31*time.Minute)
			if len(caller.said) != 0 || len(ent.notes) != 0 {
				t.Fatalf("%s with only P2 on: calls %d, notes %v", prio, len(caller.said), ent.notes)
			}
		})
	}
}

// Scenario: an issue already called as P2 and then raised to P0 keeps the
// calls already running: one schedule per issue, nothing restarts. Raised
// after round 1 rang, the next round still waits for its own time (a
// restarted schedule would ring round 1 again at once), and there are 3
// calls in all.
func TestPriority_RaisedToP0KeepsTheRunningCalls(t *testing.T) {
	ent := &fakeEntity{saved: savedWithPriorities("P0", "P2")}
	caller := &sayingCaller{}
	p, _, clk := setupWith(t, ent, caller)
	ctx := context.Background()
	if err := p.HandleOpened(ctx, withPriority(p0("Product B"), "P2")); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 15*time.Minute) // round 1 (10 min) rang
	if len(caller.said) != 1 {
		t.Fatalf("calls before the raise = %d, want 1", len(caller.said))
	}
	if err := p.HandleOpened(ctx, p0("Product B")); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 19*time.Minute)
	if len(caller.said) != 1 {
		t.Fatalf("calls between the raise and round 2 = %d, want 1: the schedule restarted", len(caller.said))
	}
	advance(t, p, clk, 60*time.Minute)
	if len(caller.said) != 3 {
		t.Fatalf("calls = %d, want the P2 schedule's 3, not restarted", len(caller.said))
	}
}

// Scenario: the call says the issue's own priority: "A P two GitHub issue"
// for a P2 issue, "P zero" for a P0.
func TestPriority_TheCallSaysThePriority(t *testing.T) {
	for prio, spoken := range map[string]string{"P0": "A P zero GitHub issue", "P2": "A P two GitHub issue"} {
		t.Run(prio, func(t *testing.T) {
			ent := &fakeEntity{saved: savedWithPriorities("P0", "P2")}
			caller := &sayingCaller{}
			p, _, clk := setupWith(t, ent, caller)
			if err := p.HandleOpened(context.Background(), withPriority(p0("Product B"), prio)); err != nil {
				t.Fatal(err)
			}
			advance(t, p, clk, 11*time.Minute)
			if len(caller.said) != 1 || !strings.Contains(caller.said[0], spoken) {
				t.Fatalf("said %q, want %q", caller.said, spoken)
			}
		})
	}
}

// Scenario: a P2 issue seen on GitHub (no case) is being called; P2 is then
// switched off and the case for it arrives. The switch only stops new
// schedules: the running one adopts the case, so the case gets its notes.
func TestPriority_SwitchedOffStillAdoptsTheCase(t *testing.T) {
	ent := &fakeEntity{saved: savedWithPriorities("P0", "P2")}
	caller := &sayingCaller{}
	p, _, clk := setupWith(t, ent, caller)
	ctx := context.Background()
	if err := p.HandleOpened(ctx, withPriority(noCaseP0(), "P2")); err != nil {
		t.Fatal(err)
	}
	ent.mu.Lock()
	ent.saved = savedJSON // P2 switched off
	ent.mu.Unlock()
	clk.t = opened.Add(5 * time.Minute)
	if err := p.HandleOpened(ctx, withPriority(p0("Product B"), "P2")); err != nil {
		t.Fatal(err)
	}
	if len(ent.notes) != 1 || !strings.Contains(ent.notes[0], "already scheduled for P2 Git issue") {
		t.Fatalf("notes %v, want the case adopted into the running calls", ent.notes)
	}
	advance(t, p, clk, 31*time.Minute)
	if end := lastNote(t, ent); !strings.Contains(end, "ended for P2 Git issue") {
		t.Fatalf("end note %q, want the summary on the adopted case", end)
	}
}

// Scenario: a P2 issue seen on GitHub (no case) is calling its all-products
// lead; P2 is then switched off and the case for it arrives, naming Product
// B, which has a lead of its own. The adopted case brings its product's lead
// as it would with P2 on: the rounds from then on call the Product B lead.
func TestPriority_SwitchedOffAdoptionCallsTheCaseProductsLead(t *testing.T) {
	ent := &fakeEntity{saved: savedWithPriorities("P0", "P2")}
	p, _, clk := setupWith(t, ent, &sayingCaller{})
	ctx := context.Background()
	if err := p.HandleOpened(ctx, withPriority(noCaseP0(), "P2")); err != nil {
		t.Fatal(err)
	}
	ent.mu.Lock()
	ent.saved = savedJSON // P2 switched off
	ent.mu.Unlock()
	if err := p.HandleOpened(ctx, withPriority(p0("Product B"), "P2")); err != nil {
		t.Fatal(err)
	}
	if len(ent.notes) != 1 || !strings.Contains(ent.notes[0], "Lead B") || strings.Contains(ent.notes[0], "Lead All") {
		t.Fatalf("adoption note %v, want the Product B lead named", ent.notes)
	}
	advance(t, p, clk, 31*time.Minute)
	if len(ent.dialed) != 3 {
		t.Fatalf("rounds dialed %d, want 3", len(ent.dialed))
	}
	for i, d := range ent.dialed {
		if len(d) != 1 || d[0] != "b@example.com" {
			t.Fatalf("round %d dialed %v, want the Product B lead", i+1, d)
		}
	}
}
