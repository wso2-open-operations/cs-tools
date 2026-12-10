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
	"testing"
	"time"
)

// A stop asked for before an issue's schedule existed, delivered late (the
// stop and the issue events travel on different topics), does not end a
// schedule made after it: the stop's cutoff is compared with when the
// schedule was made, in the same step that would write the mark.
func TestScenario_LateStopLeavesANewerScheduleRunning(t *testing.T) {
	ctx := context.Background()
	p, _, call, clk := setup(t, &countingChecker{})
	ev := p0("Product B")
	stopAskedAt := clk.t.Add(-time.Minute)
	if err := p.HandleOpened(ctx, ev); err != nil {
		t.Fatal(err)
	}
	id := ladderID(ev.Repository, ev.IssueNumber)
	if err := p.Stop(ctx, id, "by Ana Perera: an older stop", stopAskedAt); err != nil {
		t.Fatal(err)
	}
	if n, _ := p.rdb.Exists(ctx, stopPrefix+id).Result(); n != 0 {
		t.Fatal("a stop older than the schedule marked it")
	}
	advance(t, p, clk, 11*time.Minute)
	if call.calls != 1 {
		t.Fatalf("calls = %d; the newer schedule must keep ringing", call.calls)
	}
}

// A stop at or after the schedule was made marks it, to the nanosecond.
func TestScenario_StopAtOrAfterTheScheduleMarksIt(t *testing.T) {
	ctx := context.Background()
	p, _, call, clk := setup(t, &countingChecker{})
	ev := p0("Product B")
	if err := p.HandleOpened(ctx, ev); err != nil {
		t.Fatal(err)
	}
	id := ladderID(ev.Repository, ev.IssueNumber)
	if err := p.Stop(ctx, id, "by Ana Perera: same instant", clk.t); err != nil {
		t.Fatal(err)
	}
	if n, _ := p.rdb.Exists(ctx, stopPrefix+id).Result(); n != 1 {
		t.Fatal("a stop at the schedule's own instant did not mark it")
	}
	advance(t, p, clk, 40*time.Minute)
	if call.calls != 0 {
		t.Fatalf("calls = %d after the stop, want none", call.calls)
	}
}

// A schedule stored by an earlier build has no record of when it was made: it
// was running when the stop was asked, so the stop marks it.
func TestScenario_StopMarksAScheduleWithNoMadeTime(t *testing.T) {
	ctx := context.Background()
	p, _, _, clk := setup(t, &countingChecker{})
	ev := p0("Product B")
	if err := p.HandleOpened(ctx, ev); err != nil {
		t.Fatal(err)
	}
	id := ladderID(ev.Repository, ev.IssueNumber)
	raw, err := p.rdb.Get(ctx, statePrefix+id).Result()
	if err != nil {
		t.Fatal(err)
	}
	var l ladder
	if err := json.Unmarshal([]byte(raw), &l); err != nil {
		t.Fatal(err)
	}
	l.ScheduledOn = ""
	old, _ := json.Marshal(l)
	if err := p.rdb.Set(ctx, statePrefix+id, old, stateTTL).Err(); err != nil {
		t.Fatal(err)
	}
	if err := p.Stop(ctx, id, "by Ana Perera: old schedule", clk.t.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if n, _ := p.rdb.Exists(ctx, stopPrefix+id).Result(); n != 1 {
		t.Fatal("a schedule with no made time was not marked")
	}
}
