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
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

// The SME roster scenarios: each of the three rounds is a level (L1 at 10
// min, L2 at 20, L3 at 30) and calls whoever holds that level on the team's
// SME roster at that moment. The team's leads (for the product, else its
// all-products leads; savedJSON's product B lead is b@example.com) are the
// fallback when nobody is rostered at all, when nobody holds L3, or when the
// roster cannot be read.

func dialedEmails(ent *fakeEntity) []string {
	ent.mu.Lock()
	defer ent.mu.Unlock()
	out := make([]string, 0, len(ent.dialed))
	for _, d := range ent.dialed {
		out = append(out, strings.Join(d, ","))
	}
	return out
}

// Scenario: each level calls its own holder, at its own time, and the
// roster is read at that time for the issue's team.
func TestRotaScenario_EachLevelCallsItsHolderAtItsTime(t *testing.T) {
	p, ent, call, clk := setup(t, nil)
	ent.roster("L1=l1@example.com", "L2=l2@example.com", "L3=l3@example.com")
	if err := p.HandleOpened(context.Background(), p0("Product B")); err != nil {
		t.Fatal(err)
	}
	start := ent.notes[0]
	if !strings.Contains(start, "L1 at 10 min, L2 at 20 min and L3 at 30 min") ||
		!strings.Contains(start, "assigned and In Progress") || strings.Contains(start, "comment from") {
		t.Fatalf("start note = %q", start)
	}
	advance(t, p, clk, 31*time.Minute)
	if got := dialedEmails(ent); !slices.Equal(got, []string{"l1@example.com", "l2@example.com", "l3@example.com"}) {
		t.Fatalf("dialed %v, want L1, then L2, then L3", got)
	}
	if call.calls != 3 {
		t.Fatalf("calls = %d", call.calls)
	}
	if !slices.Equal(ent.rotaReads, []string{"integration@10:10", "integration@10:20", "integration@10:30"}) {
		t.Fatalf("roster reads = %v", ent.rotaReads)
	}
	end := lastNote(t, ent)
	for _, want := range []string{"round 1 (L1) at 10:10 UTC: 1 called", "round 2 (L2) at 10:20 UTC", "round 3 (L3) at 10:30 UTC", "all 3 rounds completed"} {
		if !strings.Contains(end, want) {
			t.Fatalf("summary %q lacks %q", end, want)
		}
	}
}

// Scenario: nobody rostered on any level: the leads are called at every
// level, as before the roster.
func TestRotaScenario_NobodyRosteredCallsTheLeadsAtEachLevel(t *testing.T) {
	p, ent, _, clk := setup(t, nil)
	if err := p.HandleOpened(context.Background(), p0("Product B")); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 31*time.Minute)
	if got := dialedEmails(ent); !slices.Equal(got, []string{"b@example.com", "b@example.com", "b@example.com"}) {
		t.Fatalf("dialed %v, want the product lead at each level", got)
	}
	if end := lastNote(t, ent); !strings.Contains(end, "round 2 (L2, nobody is rostered: the leads)") {
		t.Fatalf("summary = %q", end)
	}
}

// Scenario: an empty L2 while L1 and L3 are rostered is skipped: nobody is
// called at 20 min, and L3 is still called at 30.
func TestRotaScenario_AnEmptyL2IsSkippedWhileOthersAreOn(t *testing.T) {
	p, ent, _, clk := setup(t, nil)
	ent.roster("L1=l1@example.com", "L3=l3@example.com")
	if err := p.HandleOpened(context.Background(), p0("Product B")); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 31*time.Minute)
	if got := dialedEmails(ent); !slices.Equal(got, []string{"l1@example.com", "l3@example.com"}) {
		t.Fatalf("dialed %v", got)
	}
	if end := lastNote(t, ent); !strings.Contains(end, "round 2 (L2) at 10:20 UTC: nobody holds L2; skipped") {
		t.Fatalf("summary = %q", end)
	}
}

// Scenario: nobody holds L3: the leads are called in its place.
func TestRotaScenario_AnEmptyL3CallsTheLeads(t *testing.T) {
	p, ent, _, clk := setup(t, nil)
	ent.roster("L1=l1@example.com", "L2=l2@example.com")
	if err := p.HandleOpened(context.Background(), p0("Product B")); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 31*time.Minute)
	if got := dialedEmails(ent); !slices.Equal(got, []string{"l1@example.com", "l2@example.com", "b@example.com"}) {
		t.Fatalf("dialed %v, want the lead in place of L3", got)
	}
	if end := lastNote(t, ent); !strings.Contains(end, "round 3 (L3, nobody holds L3: the leads)") {
		t.Fatalf("summary = %q", end)
	}
}

// Scenario: the roster is read when the level is called, not when the issue
// opened: a turn changed in between is the one called.
func TestRotaScenario_TheRosterIsReadAtCallTime(t *testing.T) {
	p, ent, _, clk := setup(t, nil)
	ent.roster("L1=before@example.com")
	if err := p.HandleOpened(context.Background(), p0("Product B")); err != nil {
		t.Fatal(err)
	}
	ent.roster("L1=after@example.com", "L3=l3@example.com")
	advance(t, p, clk, 11*time.Minute)
	if got := dialedEmails(ent); !slices.Equal(got, []string{"after@example.com"}) {
		t.Fatalf("dialed %v", got)
	}
}

// Scenario: everyone holding the level is called together.
func TestRotaScenario_EveryoneOnALevelIsCalled(t *testing.T) {
	p, ent, call, clk := setup(t, nil)
	ent.roster("L1=a@example.com,c@example.com", "L3=l3@example.com")
	if err := p.HandleOpened(context.Background(), p0("Product B")); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 11*time.Minute)
	if got := dialedEmails(ent); !slices.Equal(got, []string{"a@example.com,c@example.com"}) || call.calls != 2 {
		t.Fatalf("dialed %v, calls %d", got, call.calls)
	}
}

// Scenario: the roster cannot be read: the leads are called, so a failed
// read never silences a P0 level.
func TestRotaScenario_AnUnreadableRosterCallsTheLeads(t *testing.T) {
	p, ent, _, clk := setup(t, nil)
	ent.holdersErr = errors.New("entity-service down")
	if err := p.HandleOpened(context.Background(), p0("Product B")); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 31*time.Minute)
	if got := dialedEmails(ent); !slices.Equal(got, []string{"b@example.com", "b@example.com", "b@example.com"}) {
		t.Fatalf("dialed %v", got)
	}
	if end := lastNote(t, ent); !strings.Contains(end, "the roster could not be read: the leads") {
		t.Fatalf("summary = %q", end)
	}
}

// Scenario: a team with no SME lead still calls its roster.
func TestRotaScenario_ATeamWithNoLeadCallsItsRoster(t *testing.T) {
	p, ent, call, clk := setup(t, nil)
	ent.saved = strings.Replace(savedJSON, `{"name":"Lead All","email":"all@example.com","products":[]},`, "", 1)
	ent.roster("L1=l1@example.com", "L2=l2@example.com", "L3=l3@example.com")
	if err := p.HandleOpened(context.Background(), p0("Product A")); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 31*time.Minute)
	if call.calls != 3 {
		t.Fatalf("calls = %d, want L1, L2 and L3", call.calls)
	}
}

// Scenario: the call asks for what stops the calls now: assigned and In
// Progress, not a comment.
func TestRotaScenario_TheCallNamesTheStopRule(t *testing.T) {
	p, ent, _, clk := setup(t, nil)
	caller := &sayingCaller{}
	p.caller = caller
	ent.roster("L1=l1@example.com")
	if err := p.HandleOpened(context.Background(), p0("Product B")); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 11*time.Minute)
	if len(caller.said) != 1 || !strings.Contains(caller.said[0], "set it to In Progress") || strings.Contains(caller.said[0], "comment on it") {
		t.Fatalf("said %q", caller.said)
	}
}

// Scenario: a schedule stored by the version before the roster (no team key)
// carries on calling its own leads every round: an upgrade mid-ladder
// changes nobody's calls.
func TestRotaScenario_AScheduleFromBeforeTheRosterKeepsItsLeads(t *testing.T) {
	ctx := context.Background()
	p, ent, _, clk := setup(t, nil)
	if err := p.HandleOpened(ctx, p0("Product B")); err != nil {
		t.Fatal(err)
	}
	id := ladderID("example-org/integration-repo", 42)
	raw, err := p.rdb.Get(ctx, statePrefix+id).Bytes()
	if err != nil {
		t.Fatal(err)
	}
	var old map[string]any
	if err := json.Unmarshal(raw, &old); err != nil {
		t.Fatal(err)
	}
	delete(old, "teamKey")
	raw, _ = json.Marshal(old)
	if err := p.rdb.Set(ctx, statePrefix+id, raw, stateTTL).Err(); err != nil {
		t.Fatal(err)
	}
	ent.roster("L1=l1@example.com", "L2=l2@example.com", "L3=l3@example.com")
	advance(t, p, clk, 31*time.Minute)
	if got := dialedEmails(ent); !slices.Equal(got, []string{"b@example.com", "b@example.com", "b@example.com"}) {
		t.Fatalf("dialed %v, want the scheduled leads", got)
	}
	if len(ent.rotaReads) != 0 {
		t.Fatalf("read the roster for an old schedule: %v", ent.rotaReads)
	}
}
