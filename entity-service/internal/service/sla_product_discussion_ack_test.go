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

package service

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/slacalendar"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/slacondition"
)

// The conditions migration 0312 seeds for the RESPONSE (acknowledgement) clocks.
const (
	pdSeedAckStartP1 = "priority=P1^stateNOT INRESOLVED,CLOSED^acknowledgedISEMPTY"
	pdSeedAckStop    = "acknowledgedISNOTEMPTY^ORstateINRESOLVED,CLOSED"
)

// TestProductDiscussionSLA_Migration0311ConditionsParse: the SQL file carries these strings,
// each parses with no unknown clause (an unknown field silently never matches), and each
// evaluates as the policy intends.
func TestProductDiscussionSLA_Migration0311ConditionsParse(t *testing.T) {
	raw, err := os.ReadFile("../../migrations/0312_product_discussions.sql")
	if err != nil {
		t.Fatal(err)
	}
	sql := string(raw)
	for _, pr := range []string{"P0", "P1", "P2", "P3"} {
		c := "priority=" + pr + "^stateNOT INRESOLVED,CLOSED^acknowledgedISEMPTY"
		if !strings.Contains(sql, "'"+c+"'") {
			t.Errorf("migration lacks the start condition %q", c)
		}
		if u := slacondition.Parse(c).UnknownClauses(); len(u) != 0 {
			t.Errorf("%q has unknown clauses %v", c, u)
		}
	}
	for _, c := range []string{pdSeedAckStop, pdSeedStop, pdSeedPause} {
		if !strings.Contains(sql, "'"+c+"'") {
			t.Errorf("migration lacks the condition %q", c)
		}
		if u := slacondition.Parse(c).UnknownClauses(); len(u) != 0 {
			t.Errorf("%q has unknown clauses %v", c, u)
		}
	}
	f := func(state, ack string) productDiscussionFacts {
		return productDiscussionFacts{priority: "P1", state: state, waitsOn: "PRODUCT_TEAM", githubState: "OPEN", acknowledged: ack}
	}
	for _, tc := range []struct {
		cond  string
		facts productDiscussionFacts
		want  bool
	}{
		{pdSeedAckStartP1, f("OPEN", ""), true},
		{pdSeedAckStartP1, f("WAITING_ON_CS", ""), true},
		{pdSeedAckStartP1, f("OPEN", "TRUE"), false},
		{pdSeedAckStartP1, f("RESOLVED", ""), false},
		{pdSeedAckStartP1, f("CLOSED", ""), false},
		{pdSeedAckStop, f("OPEN", ""), false},
		{pdSeedAckStop, f("OPEN", "TRUE"), true},
		{pdSeedAckStop, f("RESOLVED", ""), true},
		{pdSeedAckStop, f("CLOSED", ""), true},
		{pdSeedAckStop, f("RESOLVED", "TRUE"), true},
	} {
		if got := slacondition.Parse(tc.cond).Evaluate(tc.facts); got != tc.want {
			t.Errorf("%q on %+v = %v, want %v", tc.cond, tc.facts, got, tc.want)
		}
	}
	// identityFacts clears acknowledged: an acknowledged issue's RESPONSE policy stays relevant.
	id := f("RESOLVED", "TRUE").identityFacts()
	if !slacondition.Parse(pdSeedAckStartP1).Evaluate(id) {
		t.Error("the response policy must stay relevant by identity for an acknowledged, resolved issue")
	}
	if v, ok := f("OPEN", "TRUE").Field("acknowledged"); v != "TRUE" || !ok {
		t.Errorf("Field(acknowledged) = %q %v", v, ok)
	}
	if _, ok := f("OPEN", "").Field("acknowledged"); ok {
		t.Error("an unacknowledged issue must answer the field as absent")
	}
}

func pdAckPolicy(schedule string, d time.Duration) repository.SLAPolicyRef {
	return repository.SLAPolicyRef{Schedule: schedule, Duration: d, StopCondition: pdSeedAckStop, PauseCondition: pdSeedPause}
}

// TestProductDiscussionSegments_Acknowledged: the acknowledgement flips `acknowledged` in
// timeline order (after events of the same instant).
func TestProductDiscussionSegments_Acknowledged(t *testing.T) {
	cur := productDiscussionFacts{priority: "P1"}
	ack := pdAt(6, 13, 0)
	flags := func(segs []pdSegment) string {
		var b strings.Builder
		for _, s := range segs {
			if s.facts.acknowledged == "TRUE" {
				b.WriteString("A")
			} else {
				b.WriteString("-")
			}
		}
		return b.String()
	}
	t.Run("between two events", func(t *testing.T) {
		segs := productDiscussionSegments(cur, []repository.ProductDiscussionStatusEvent{
			pdBoard("IN_PROGRESS", pdAt(6, 12, 0)), pdBoard("WAITING_ON_CS", pdAt(6, 14, 0)),
		}, &ack)
		if got := flags(segs); got != "--AA" {
			t.Fatalf("flags = %s", got)
		}
		if !segs[2].from.Equal(ack) || segs[2].facts.state != "IN_PROGRESS" || segs[3].facts.state != "WAITING_ON_CS" {
			t.Errorf("segments = %+v", segs)
		}
	})
	t.Run("same instant as an event: the event first", func(t *testing.T) {
		segs := productDiscussionSegments(cur, []repository.ProductDiscussionStatusEvent{pdBoard("WAITING_ON_CS", ack)}, &ack)
		if got := flags(segs); got != "--A" || segs[1].facts.state != "WAITING_ON_CS" || segs[2].facts.state != "WAITING_ON_CS" {
			t.Errorf("flags = %s segments = %+v", got, segs)
		}
	})
	t.Run("after every event, and with no events", func(t *testing.T) {
		if got := flags(productDiscussionSegments(cur, []repository.ProductDiscussionStatusEvent{pdBoard("IN_PROGRESS", pdAt(6, 11, 0))}, &ack)); got != "--A" {
			t.Errorf("flags = %s", got)
		}
		if got := flags(productDiscussionSegments(cur, nil, &ack)); got != "-A" {
			t.Errorf("flags = %s", got)
		}
	})
	t.Run("not acknowledged", func(t *testing.T) {
		if got := flags(productDiscussionSegments(cur, []repository.ProductDiscussionStatusEvent{pdBoard("IN_PROGRESS", pdAt(6, 11, 0))}, nil)); got != "--" {
			t.Errorf("flags = %s", got)
		}
	})
}

// TestRebuildProductDiscussionClock_Acknowledgement: the RESPONSE clock on the 24x7 calendar
// (8 hours) from creation on Friday 2026-03-06 10:00 UTC.
func TestRebuildProductDiscussionClock_Acknowledgement(t *testing.T) {
	hr := time.Hour
	pol := pdAckPolicy(slacalendar.CS24x7, 8*hr)
	created := pdAt(6, 10, 0)
	cur := productDiscussionFacts{priority: "P1"}
	build := func(now time.Time, ack *time.Time, events ...repository.ProductDiscussionStatusEvent) repository.ProductDiscussionClockState {
		// The current facts are those the timeline ends in (the link agrees with it).
		segs := productDiscussionSegments(cur, events, ack)
		c := segs[len(segs)-1].facts
		segs = pdWithCurrentState(segs, c, events, created, now, nil, nil, ack)
		return rebuildProductDiscussionClock(pol, created, now, segs)
	}
	at := func(d time.Time) *time.Time { return &d }

	t.Run("ack while running: ACHIEVED at the comment", func(t *testing.T) {
		st := build(pdAt(20, 0, 0), at(pdAt(6, 13, 0)))
		if st.Stage != "ACHIEVED" || st.EndOn == nil || !st.EndOn.Equal(pdAt(6, 13, 0)) || st.BusinessDuration != 3*hr || st.HasBreached || st.RemainingDuration != 5*hr {
			t.Errorf("got %+v end=%v", st, st.EndOn)
		}
	})
	t.Run("ack after a pause: time to ack minus the pause", func(t *testing.T) {
		st := build(pdAt(20, 0, 0), at(pdAt(6, 16, 0)),
			pdBoard("WAITING_ON_CS", pdAt(6, 11, 0)), pdBoard("IN_PROGRESS", pdAt(6, 13, 0)))
		if st.Stage != "ACHIEVED" || !st.EndOn.Equal(pdAt(6, 16, 0)) || st.PauseDuration != 2*hr || st.BusinessDuration != 4*hr || st.HasBreached {
			t.Errorf("got %+v", st)
		}
	})
	t.Run("ack during a WOC pause: ACHIEVED at the comment, the pause so far excluded", func(t *testing.T) {
		st := build(pdAt(20, 0, 0), at(pdAt(6, 12, 0)), pdBoard("WAITING_ON_CS", pdAt(6, 11, 0)))
		if st.Stage != "ACHIEVED" || !st.EndOn.Equal(pdAt(6, 12, 0)) || st.PauseDuration != 1*hr || st.BusinessDuration != 1*hr || st.HasBreached {
			t.Errorf("got %+v", st)
		}
	})
	t.Run("a late comment breaches", func(t *testing.T) {
		st := build(pdAt(20, 0, 0), at(pdAt(6, 20, 0)))
		if st.Stage != "ACHIEVED" || st.BusinessDuration != 10*hr || !st.HasBreached || st.RemainingDuration != 0 {
			t.Errorf("got %+v", st)
		}
	})
	t.Run("resolved before any ack: ACHIEVED at the resolve", func(t *testing.T) {
		st := build(pdAt(20, 0, 0), nil, pdBoard("RESOLVED", pdAt(6, 12, 0)))
		if st.Stage != "ACHIEVED" || !st.EndOn.Equal(pdAt(6, 12, 0)) || st.BusinessDuration != 2*hr {
			t.Errorf("got %+v", st)
		}
	})
	t.Run("ack after the resolve: unchanged, ended at the resolve", func(t *testing.T) {
		st := build(pdAt(20, 0, 0), at(pdAt(6, 15, 0)), pdBoard("RESOLVED", pdAt(6, 12, 0)))
		if st.Stage != "ACHIEVED" || !st.EndOn.Equal(pdAt(6, 12, 0)) || st.BusinessDuration != 2*hr {
			t.Errorf("got %+v", st)
		}
	})
	t.Run("ack at exactly creation", func(t *testing.T) {
		st := build(pdAt(20, 0, 0), at(created))
		if st.Stage != "ACHIEVED" || !st.EndOn.Equal(created) || st.BusinessDuration != 0 || st.HasBreached {
			t.Errorf("got %+v", st)
		}
	})
	t.Run("not acknowledged: keeps running", func(t *testing.T) {
		st := build(pdAt(6, 15, 0), nil)
		if st.Stage != "IN_PROGRESS" || st.BusinessDuration != 5*hr {
			t.Errorf("got %+v", st)
		}
	})
	t.Run("the synthetic current-state segment never starts before the ack", func(t *testing.T) {
		// Closed per the link only (no CLOSED event), acknowledged after the last board event.
		c := productDiscussionFacts{priority: "P1", state: "CLOSED", githubState: "CLOSED", acknowledged: "TRUE"}
		ev := []repository.ProductDiscussionStatusEvent{pdBoard("IN_PROGRESS", pdAt(6, 11, 0))}
		ack := pdAt(6, 13, 0)
		segs := pdWithCurrentState(productDiscussionSegments(c, ev, &ack), c, ev, created, pdAt(20, 0, 0), nil, nil, &ack)
		if last := segs[len(segs)-1]; last.from.Before(ack) {
			t.Errorf("synthetic segment starts at %v, before the ack", last.from)
		}
	})
}

// A closed-on-GitHub issue whose timeline has no status events (a backfill): the synthetic
// CLOSED segment starts at github_closed_on (10:00) even when the acknowledgement came later
// (11:00); the acknowledgement segment then carries the current state. Both clocks end at 10:00.
func TestProductDiscussionSegments_BackfilledClosedIssueAcknowledgedAfterTheClose(t *testing.T) {
	hr := time.Hour
	created := pdAt(6, 8, 0)
	closedOn := pdAt(6, 10, 0)
	now := pdAt(20, 0, 0)
	cur := productDiscussionFacts{priority: "P1", state: "CLOSED", waitsOn: "NOBODY", githubState: "CLOSED", acknowledged: "TRUE"}
	build := func(ack time.Time) []pdSegment {
		return pdWithCurrentState(productDiscussionSegments(cur, nil, &ack), cur, nil, created, now, &closedOn, nil, &ack)
	}
	res := pdPolicy(slacalendar.CS24x7, 24*hr)
	resp := pdAckPolicy(slacalendar.CS24x7, 8*hr)

	t.Run("ack after the close", func(t *testing.T) {
		segs := build(pdAt(6, 11, 0))
		if len(segs) != 3 || segs[1].facts.state != "CLOSED" || segs[1].facts.acknowledged != "" || !segs[1].from.Equal(closedOn) ||
			segs[2].facts.state != "CLOSED" || segs[2].facts.acknowledged != "TRUE" || !segs[2].from.Equal(pdAt(6, 11, 0)) {
			t.Fatalf("segments = %+v", segs)
		}
		if st := rebuildProductDiscussionClock(res, created, now, segs); st.Stage != "ACHIEVED" || !st.EndOn.Equal(closedOn) || st.BusinessDuration != 2*hr {
			t.Errorf("resolution = %+v end=%v", st, st.EndOn)
		}
		if st := rebuildProductDiscussionClock(resp, created, now, segs); st.Stage != "ACHIEVED" || !st.EndOn.Equal(closedOn) || st.BusinessDuration != 2*hr || st.HasBreached {
			t.Errorf("response = %+v end=%v", st, st.EndOn)
		}
	})
	t.Run("ack before the close: the response ends at the comment", func(t *testing.T) {
		segs := build(pdAt(6, 9, 0))
		if len(segs) != 3 || segs[2].facts.state != "CLOSED" || segs[2].facts.acknowledged != "TRUE" || !segs[2].from.Equal(closedOn) {
			t.Fatalf("segments = %+v", segs)
		}
		if st := rebuildProductDiscussionClock(resp, created, now, segs); st.Stage != "ACHIEVED" || !st.EndOn.Equal(pdAt(6, 9, 0)) || st.BusinessDuration != 1*hr {
			t.Errorf("response = %+v end=%v", st, st.EndOn)
		}
		if st := rebuildProductDiscussionClock(res, created, now, segs); st.Stage != "ACHIEVED" || !st.EndOn.Equal(closedOn) || st.BusinessDuration != 2*hr {
			t.Errorf("resolution = %+v end=%v", st, st.EndOn)
		}
	})
}
