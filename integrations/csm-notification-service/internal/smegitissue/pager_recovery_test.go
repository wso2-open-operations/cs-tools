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

// The recovery scenarios: what survives a crash, a failed store, or a
// replica that dies holding a claim. Shared fixtures are pager_test.go's.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/alicebob/miniredis/v2"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/flows"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/apierror"
)

// Scenario: a stored schedule always has its duplicate marker, and a failed
// store leaves no marker behind, so a redelivered event schedules the calls.
func TestRecovery_MarkerOnlyWithTheSchedule(t *testing.T) {
	p, _, _, _ := setup(t, nil)
	ctx := context.Background()
	id := ladderID("example-org/integration-repo", 42)
	if err := p.rdb.Set(ctx, wakeKey, "not a sorted set", 0).Err(); err != nil {
		t.Fatal(err)
	}
	if err := p.HandleOpened(ctx, p0("Product B")); err == nil {
		t.Fatal("want an error so the record is retried")
	}
	if n, _ := p.rdb.Exists(ctx, pagePrefix+id, statePrefix+id).Result(); n != 0 {
		t.Fatalf("a failed store left %d of the marker and schedule behind", n)
	}
	if err := p.rdb.Del(ctx, wakeKey).Err(); err != nil {
		t.Fatal(err)
	}
	if err := p.HandleOpened(ctx, p0("Product B")); err != nil {
		t.Fatal(err)
	}
	if n, _ := p.rdb.Exists(ctx, pagePrefix+id, statePrefix+id).Result(); n != 2 {
		t.Fatalf("marker and schedule: %d of 2 stored", n)
	}
	if _, err := p.rdb.ZScore(ctx, wakeKey, id).Result(); err != nil {
		t.Fatalf("wake entry: %v", err)
	}
}

// Scenario: a replica claims a due round and dies before doing anything: the
// wake entry is only leased, so the round is called once the lease ends.
func TestRecovery_ClaimedThenAbandonedRoundIsCalledAfterTheLease(t *testing.T) {
	p, _, call, clk := setup(t, nil)
	ctx := context.Background()
	if err := p.HandleOpened(ctx, p0("Product B")); err != nil {
		t.Fatal(err)
	}
	clk.t = opened.Add(10 * time.Minute)
	if !p.claim(ctx, ladderID("example-org/integration-repo", 42)) {
		t.Fatal("claim refused")
	}
	// The claiming replica is gone. Other ticks inside the lease leave it.
	advance(t, p, clk, 10*time.Minute+claimLease-30*time.Second)
	if call.calls != 0 {
		t.Fatalf("called inside another replica's lease: %d", call.calls)
	}
	advance(t, p, clk, 10*time.Minute+claimLease+30*time.Second)
	if call.calls != 1 {
		t.Fatalf("calls after the lease = %d, want the round called once", call.calls)
	}
}

// Scenario: a round was rung but its result could not be stored (a Redis
// error, or the replica died): the round is not rung again, the rounds after
// it still are, and the calls end with a summary.
func TestRecovery_UnstoredRoundIsNotRungAgainAndTheRestCarryOn(t *testing.T) {
	p, ent, call, clk := setup(t, nil)
	ctx := context.Background()
	if err := p.HandleOpened(ctx, p0("Product B")); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 11*time.Minute)
	if call.calls != 1 {
		t.Fatalf("round 1 calls = %d", call.calls)
	}
	// Round 2 is due: claimed, marked placed, rung, and then the store of its
	// result and next wake never happens.
	id := ladderID("example-org/integration-repo", 42)
	clk.t = opened.Add(20 * time.Minute)
	if !p.claim(ctx, id) {
		t.Fatal("claim refused")
	}
	raw, err := p.rdb.Get(ctx, statePrefix+id).Bytes()
	if err != nil {
		t.Fatal(err)
	}
	var l ladder
	if err := unmarshalLadder(raw, &l); err != nil {
		t.Fatal(err)
	}
	l.Round = 2
	l.Log = append(l.Log, "round 2 at 10:20 UTC: placed, result not recorded")
	if err := p.saveState(ctx, l); err != nil {
		t.Fatal(err)
	}
	call.calls++ // round 2 was rung

	advance(t, p, clk, 31*time.Minute)
	if call.calls != 3 {
		t.Fatalf("calls = %d, want rounds 1, 2 and 3 once each", call.calls)
	}
	end := lastNote(t, ent)
	if !strings.Contains(end, "all 3 rounds completed") || !strings.Contains(end, "round 2 at 10:20 UTC: placed, result not recorded") {
		t.Fatalf("end note %q", end)
	}
	if n, _ := p.rdb.ZCard(ctx, wakeKey).Result(); n != 0 {
		t.Fatalf("wake entries left: %d", n)
	}
}

// Scenario: the last round was rung and the end was not stored: the next
// tick ends the calls instead of indexing past the schedule.
func TestRecovery_LastRoundPlacedButNotEnded(t *testing.T) {
	p, ent, call, clk := setup(t, nil)
	ctx := context.Background()
	if err := p.HandleOpened(ctx, p0("Product B")); err != nil {
		t.Fatal(err)
	}
	id := ladderID("example-org/integration-repo", 42)
	raw, err := p.rdb.Get(ctx, statePrefix+id).Bytes()
	if err != nil {
		t.Fatal(err)
	}
	var l ladder
	if err := unmarshalLadder(raw, &l); err != nil {
		t.Fatal(err)
	}
	l.Round = len(l.Times)
	if err := p.saveState(ctx, l); err != nil {
		t.Fatal(err)
	}
	if err := p.rdb.ZAdd(ctx, wakeKey, redis.Z{Score: float64(opened.Unix()), Member: id}).Err(); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, time.Minute)
	if call.calls != 0 || !strings.Contains(lastNote(t, ent), "all 3 rounds completed") {
		t.Fatalf("calls %d, note %q", call.calls, lastNote(t, ent))
	}
}

// Scenario: a failure is logged by its status or kind, never its text: a
// number lookup's transport error names the leads' emails, and an upstream
// answer can carry a phone number or a body.
func TestRecovery_ErrorLogsCarryNoPersonalData(t *testing.T) {
	for name, err := range map[string]error{
		"transport": fmt.Errorf("dial numbers: %w", &url.Error{Op: "Get", URL: "https://entity/x?emails=lead%40example.com", Err: context.DeadlineExceeded}),
		"upstream":  fmt.Errorf("make call: %w", &apierror.Error{StatusCode: 400, Body: `{"message":"The 'To' number +15550000001 is not valid"}`}),
		"other":     fmt.Errorf("note for lead@example.com: %w", fmt.Errorf("boom")),
	} {
		got := fmt.Sprint(errAttrs(err)...)
		if strings.Contains(got, "@") || strings.Contains(got, "+1555") || strings.Contains(got, "message") {
			t.Errorf("%s: logged %q", name, got)
		}
	}
	if got := fmt.Sprint(errAttrs(&apierror.Error{StatusCode: 503})...); !strings.Contains(got, "503") {
		t.Errorf("upstream status missing: %q", got)
	}
}

func unmarshalLadder(raw []byte, l *ladder) error { return json.Unmarshal(raw, l) }

// Scenario: Redis fails while the calls are ending: nothing is half-removed
// and no summary is written; once Redis is back the step ends them, writing
// the summary once.
func TestRecovery_FailedEndIsRetried(t *testing.T) {
	mr := miniredis.RunT(t)
	flow, err := flows.LoadCaseGitIssues()
	if err != nil {
		t.Fatal(err)
	}
	ent, clk := &fakeEntity{saved: savedJSON}, &clock{t: opened}
	p := New(redis.NewClient(&redis.Options{Addr: mr.Addr()}), ent, &fakeCaller{}, nil, flow, true)
	p.now = clk.now
	ctx := context.Background()
	if err := p.HandleOpened(ctx, p0("Product B")); err != nil {
		t.Fatal(err)
	}
	id := ladderID("example-org/integration-repo", 42)
	raw, err := p.rdb.Get(ctx, statePrefix+id).Bytes()
	if err != nil {
		t.Fatal(err)
	}
	var l ladder
	if err := unmarshalLadder(raw, &l); err != nil {
		t.Fatal(err)
	}
	notes := len(ent.notes)
	mr.SetError("LOADING redis is loading")
	p.finish(ctx, l, "the issue was closed")
	mr.SetError("")
	if len(ent.notes) != notes {
		t.Fatalf("a summary was written although the end failed: %v", ent.notes[notes:])
	}
	if n, _ := p.rdb.Exists(ctx, statePrefix+id).Result(); n != 1 {
		t.Fatal("the schedule was removed although the end failed")
	}
	p.finish(ctx, l, "the issue was closed")
	if len(ent.notes) != notes+1 || !strings.Contains(ent.notes[notes], "the issue was closed") {
		t.Fatalf("notes after the retry: %v", ent.notes[notes:])
	}
	if n, _ := p.rdb.Exists(ctx, statePrefix+id).Result(); n != 0 {
		t.Fatal("the schedule outlived its end")
	}
}

// Scenario: a case adopts a schedule (one called from GitHub, with no case)
// after the step last read it and just before the calls end: the end reads
// the link in the same step that removes it, so that case gets the summary.
func TestRecovery_AdoptedJustBeforeEndGetsSummary(t *testing.T) {
	p, ent, _, _ := setup(t, nil)
	ctx := context.Background()
	if err := p.HandleOpened(ctx, p0("Product B")); err != nil {
		t.Fatal(err)
	}
	id := ladderID("example-org/integration-repo", 42)
	raw, err := p.rdb.Get(ctx, statePrefix+id).Bytes()
	if err != nil {
		t.Fatal(err)
	}
	var l ladder
	if err := unmarshalLadder(raw, &l); err != nil {
		t.Fatal(err)
	}
	// The step's copy has no case; the case adopts it after that read.
	l.CaseID, l.CaseNumber = "", ""
	if err := p.rdb.Set(ctx, casePrefix+id, `{"caseId":"case-9","caseNumber":"CS0009"}`, 0).Err(); err != nil {
		t.Fatal(err)
	}
	notes := len(ent.notes)
	p.finish(ctx, l, "the issue was closed")
	if len(ent.notes) != notes+1 || !strings.Contains(ent.notes[notes], "SME call alerts ended") {
		t.Fatalf("the adopting case got no summary: %v", ent.notes[notes:])
	}
	if n, _ := p.rdb.Exists(ctx, statePrefix+id, casePrefix+id).Result(); n != 0 {
		t.Fatal("the schedule or its case link outlived the end")
	}
}
