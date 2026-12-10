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

package mailpaging

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

// Scenario: an alert email's ladder stopped by hand after its first level.
// No later level is called; an alert of the same rule received after the
// stop starts its own ladder as usual.
func TestManualStop_EndsTheRulesRunningLadders(t *testing.T) {
	e, st, cl, now := newTestEngine(t, true)
	ctx := context.Background()
	if err := e.HandleAlert(ctx, alert); err != nil {
		t.Fatal(err)
	}
	_ = e.Tick(ctx)
	if len(cl.calls) != 1 {
		t.Fatalf("calls before the stop = %v, want R1", cl.calls)
	}
	removed, err := e.StopRule(ctx, "SRE", now.Add(time.Minute))
	if err != nil || removed != 1 {
		t.Fatalf("StopRule = %d, %v; want the pending R2 removed", removed, err)
	}
	*now = now.Add(time.Hour)
	_ = e.Tick(ctx)
	if len(cl.calls) != 1 {
		t.Fatalf("calls after the stop = %v, want R1 only", cl.calls)
	}
	if pending, _ := st.Pending(ctx); len(pending) != 0 {
		t.Fatalf("pending after the stop = %v", pending)
	}

	later := alert
	later.MessageID, later.DedupeKey = "m2", "m2/sre"
	if err := e.HandleAlert(ctx, later); err != nil {
		t.Fatal(err)
	}
	_ = e.Tick(ctx)
	if len(cl.calls) != 2 {
		t.Fatalf("calls for an alert after the stop = %v, want its R1", cl.calls)
	}
}

// A level being called at the moment of the stop (already leased, so not in
// the pending scan's way) schedules no next level.
func TestManualStop_LevelInFlightSchedulesNoNext(t *testing.T) {
	e, st, cl, now := newTestEngine(t, true)
	ctx := context.Background()
	if err := e.HandleAlert(ctx, alert); err != nil {
		t.Fatal(err)
	}
	pending, _ := st.Pending(ctx)
	if err := st.MarkRuleStopped(ctx, "sre", *now); err != nil {
		t.Fatal(err)
	}
	if !e.run(ctx, pending[0]) {
		t.Fatal("a stopped level must count as finished")
	}
	if left, _ := st.Pending(ctx); len(left) != 1 || len(cl.calls) != 0 {
		t.Fatalf("pending %v, calls %v: the stopped level must call nobody and schedule nothing", left, cl.calls)
	}
}

// A stop for another rule leaves this one's ladder alone.
func TestManualStop_OtherRuleUntouched(t *testing.T) {
	e, _, cl, now := newTestEngine(t, true)
	ctx := context.Background()
	if err := e.HandleAlert(ctx, alert); err != nil {
		t.Fatal(err)
	}
	if removed, err := e.StopRule(ctx, "db", *now); err != nil || removed != 0 {
		t.Fatalf("StopRule(db) = %d, %v", removed, err)
	}
	_ = e.Tick(ctx)
	*now = now.Add(3 * time.Minute)
	_ = e.Tick(ctx)
	if len(cl.calls) != 3 {
		t.Fatalf("calls = %v, want R1 and R2", cl.calls)
	}
}

// The Redis store's stop mark round-trips, keyed ignoring case, and expires.
func TestRedisStore_StopMark(t *testing.T) {
	mr := miniredis.RunT(t)
	s := NewRedisStore(redis.NewClient(&redis.Options{Addr: mr.Addr()}))
	ctx := context.Background()
	at := time.Date(2026, 12, 8, 7, 0, 0, 0, time.UTC)
	if _, ok, err := s.RuleStoppedAt(ctx, "SRE"); ok || err != nil {
		t.Fatalf("before a stop: %v %v", ok, err)
	}
	if err := s.MarkRuleStopped(ctx, "SRE", at); err != nil {
		t.Fatal(err)
	}
	if got, ok, err := s.RuleStoppedAt(ctx, "sre"); !ok || err != nil || !got.Equal(at) {
		t.Fatalf("stop mark = %v %v %v", got, ok, err)
	}
	mr.FastForward(stoppedTTL + time.Second)
	if _, ok, _ := s.RuleStoppedAt(ctx, "sre"); ok {
		t.Fatal("the stop mark must expire")
	}
}

// The stop mark outlives the longest wait between levels: a next level
// scheduled by a level in flight at the stop is still dropped when it comes due.
func TestStopMark_OutlivesTheLongestLevelWait(t *testing.T) {
	ctx := context.Background()
	mr := miniredis.RunT(t)
	s := NewRedisStore(redis.NewClient(&redis.Options{Addr: mr.Addr()}))
	at := time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)
	if err := s.MarkRuleStopped(ctx, "sre", at); err != nil {
		t.Fatal(err)
	}
	mr.FastForward(maxLevelWait + leaseTTL)
	if _, ok, err := s.RuleStoppedAt(ctx, "sre"); err != nil || !ok {
		t.Fatalf("stop mark gone after the longest wait (ok %v, err %v)", ok, err)
	}
}

// The stop and the alert's receive time are compared to the millisecond: an
// alert received later in the stop's own second starts a ladder the stop
// leaves alone; one received earlier in that second is stopped. A stop time
// in whole seconds (an older entity-service) still covers its whole second.
func TestManualStop_SubSecondOrder(t *testing.T) {
	sec := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name     string
		received time.Time
		stop     time.Time
		removed  int
	}{
		{"alert after the stop in its second", sec.Add(900 * time.Millisecond), sec.Add(100 * time.Millisecond), 0},
		{"alert before the stop in its second", sec.Add(50 * time.Millisecond), sec.Add(100 * time.Millisecond), 1},
		{"whole-second stop covers its second", sec.Add(500 * time.Millisecond), sec, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, st, _, now := newTestEngine(t, true)
			*now = tc.received.Add(time.Second)
			ctx := context.Background()
			a := alert
			a.ReceivedAt = tc.received.Format(time.RFC3339Nano)
			if err := e.HandleAlert(ctx, a); err != nil {
				t.Fatal(err)
			}
			removed, err := e.StopRule(ctx, "sre", tc.stop)
			if err != nil || removed != tc.removed {
				t.Fatalf("StopRule = %d, %v; want %d removed", removed, err, tc.removed)
			}
			// The level-in-flight check reads the same rule.
			pending, _ := st.Pending(ctx)
			for _, m := range pending {
				var s step
				if err := json.Unmarshal([]byte(m), &s); err != nil {
					t.Fatal(err)
				}
				if e.stoppedByHand(ctx, s) {
					t.Fatal("a level the stop left pending is dropped when it comes due")
				}
			}
		})
	}
}

// A step an older build scheduled has no recorded start: it was running when
// the stop was asked, so the stop removes it and drops it when it comes due.
func TestManualStop_StepWithNoRecordedStartIsStopped(t *testing.T) {
	e, st, _, _ := newTestEngine(t, true)
	ctx := context.Background()
	sec := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	old, _ := json.Marshal(step{AlertID: "old", Rule: "sre", Subject: "x"})
	if err := st.Schedule(ctx, string(old), sec); err != nil {
		t.Fatal(err)
	}
	if e.stoppedByHand(ctx, step{AlertID: "old", Rule: "sre"}) {
		t.Fatal("no stop yet: the level must call")
	}
	if removed, err := e.StopRule(ctx, "sre", sec.Add(100*time.Millisecond)); err != nil || removed != 1 {
		t.Fatalf("StopRule = %d, %v; want the old step removed", removed, err)
	}
	if !e.stoppedByHand(ctx, step{AlertID: "old", Rule: "sre", Level: 1}) {
		t.Fatal("a next level of the old ladder must be dropped")
	}
}

// The stored step is exactly the member main's build writes, so an older and
// a newer replica sharing Redis schedule one member per level, never two
// (ZADD NX). A field added to step would split a ladder during a rollout.
func TestStep_MemberIsTheSameAsBeforeTheStop(t *testing.T) {
	e, st, _, _ := newTestEngine(t, true)
	ctx := context.Background()
	if err := e.HandleAlert(ctx, alert); err != nil {
		t.Fatal(err)
	}
	pending, _ := st.Pending(ctx)
	if len(pending) != 1 {
		t.Fatalf("pending = %v, want one", pending)
	}
	want := `{"a":"` + alert.DedupeKey + `","r":"` + alert.RuleName + `","s":"` + alert.Subject + `","l":0}`
	if pending[0] != want {
		t.Fatalf("member = %s\nwant     %s", pending[0], want)
	}
	if _, ok, _ := st.StartOf(ctx, alert.DedupeKey); !ok {
		t.Fatal("the ladder's start must be recorded beside the step")
	}
}

// The Redis stop mark keeps milliseconds, and a mark stored in seconds by an
// older build still reads.
func TestRedisStore_StopMarkMilliseconds(t *testing.T) {
	mr := miniredis.RunT(t)
	s := NewRedisStore(redis.NewClient(&redis.Options{Addr: mr.Addr()}))
	ctx := context.Background()
	at := time.Date(2026, 12, 8, 7, 0, 0, 250*int(time.Millisecond), time.UTC)
	if err := s.MarkRuleStopped(ctx, "sre", at); err != nil {
		t.Fatal(err)
	}
	if got, ok, err := s.RuleStoppedAt(ctx, "sre"); !ok || err != nil || !got.Equal(at) {
		t.Fatalf("stop mark = %v %v %v; want %v", got, ok, err, at)
	}
	mr.Set(stoppedKeyPrefix+"db", "1765177200")
	if got, ok, err := s.RuleStoppedAt(ctx, "db"); !ok || err != nil || !got.Equal(time.Unix(1765177200, 0)) {
		t.Fatalf("old seconds mark = %v %v %v", got, ok, err)
	}
}

// Without a receive time, the ladder's start is fixed once per alert in
// Redis: a retry, from this replica or another, gets the same start, so it
// schedules the identical step.
func TestRedisStore_FirstStartIsFixedOnce(t *testing.T) {
	mr := miniredis.RunT(t)
	s := NewRedisStore(redis.NewClient(&redis.Options{Addr: mr.Addr()}))
	ctx := context.Background()
	first := time.Date(2026, 12, 8, 7, 0, 0, 123*int(time.Millisecond), time.UTC)
	got, err := s.FirstStart(ctx, "m1/sre", first)
	if err != nil || !got.Equal(first) {
		t.Fatalf("FirstStart = %v, %v; want %v", got, err, first)
	}
	if got, err := s.FirstStart(ctx, "m1/sre", first.Add(7*time.Second)); err != nil || !got.Equal(first) {
		t.Fatalf("second FirstStart = %v, %v; want the first %v", got, err, first)
	}
	if got, ok, err := s.StartOf(ctx, "m1/sre"); err != nil || !ok || !got.Equal(first) {
		t.Fatalf("StartOf = %v, %v, %v; want %v", got, ok, err, first)
	}
	if _, ok, err := s.StartOf(ctx, "none"); err != nil || ok {
		t.Fatalf("StartOf(none) = %v, %v; want not found", ok, err)
	}
	if ttl := mr.TTL(firstStartPrefix + "m1/sre"); ttl <= 0 {
		t.Fatalf("first-start key has no expiry (%v)", ttl)
	}
}
