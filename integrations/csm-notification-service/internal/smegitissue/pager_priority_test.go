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
// calls already running: one schedule per issue, nothing restarts, so the
// rounds stay at the P2 schedule's times (3 calls in all).
func TestPriority_RaisedToP0KeepsTheRunningCalls(t *testing.T) {
	ent := &fakeEntity{saved: savedWithPriorities("P0", "P2")}
	caller := &sayingCaller{}
	p, _, clk := setupWith(t, ent, caller)
	ctx := context.Background()
	if err := p.HandleOpened(ctx, withPriority(p0("Product B"), "P2")); err != nil {
		t.Fatal(err)
	}
	clk.t = opened.Add(15 * time.Minute) // after round 1
	if err := p.HandleOpened(ctx, p0("Product B")); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 60*time.Minute)
	if len(caller.said) != 3 {
		t.Fatalf("calls = %d, want the P2 schedule's 3, not restarted", len(caller.said))
	}
}
