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

package slaengine

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"reflect"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

// The engine's own tests (engine_test.go) run against an in-memory
// fakeStore, which keeps them about Engine's own logic rather than about
// go-redis or Lua. These cover the other half: that Store's real Lua
// scripts (setClockScript in particular) actually implement the
// incarnation-aware contract fakeStore only simulates in Go — the thing
// standing between a severity-revised clock and a tier whose alert gets
// silently swallowed forever (see setClockScript's own doc comment).
//
// Skipped unless a Redis is reachable, so `go test ./...` stays
// dependency-free on a laptop and in CI. To run them:
//
//	docker run --rm -p 6379:6379 redis
//	go test ./internal/slaengine/ -run TestStore -v
//
// REDIS_URL takes precedence, then REDIS_ADDR — same order as
// internal/paging's own testStore and this service's own main.go.
func testStore(t *testing.T) (*Store, func()) {
	t.Helper()
	var rdb *redis.Client
	addr := "localhost:6379"
	if url := os.Getenv("REDIS_URL"); url != "" {
		opts, err := redis.ParseURL(url)
		if err != nil {
			t.Skip("REDIS_URL is set but does not parse; skipping")
		}
		addr = opts.Addr
		rdb = redis.NewClient(opts)
	} else {
		if a := os.Getenv("REDIS_ADDR"); a != "" {
			addr = a
		}
		rdb = redis.NewClient(&redis.Options{Addr: addr})
	}

	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	if err := rdb.Ping(ctx).Err(); err != nil {
		_ = rdb.Close()
		t.Skipf("no Redis at %s; skipping (docker run --rm -p 6379:6379 redis)", addr)
	}
	return NewStore(rdb), func() { _ = rdb.Close() }
}

func testCaseID(t *testing.T) string {
	t.Helper()
	return "slaengine-test-" + t.Name() + "-" + time.Now().Format("150405.000000000")
}

// TestStore_SetClock_PreservesAlertedTierAcrossReplayOfSameIncarnation
// confirms the existing, pre-this-change protection is untouched: a replay
// of the identical case.created event (same startedAt) must never reset a
// clock's progress.
func TestStore_SetClock_PreservesAlertedTierAcrossReplayOfSameIncarnation(t *testing.T) {
	store, closeStore := testStore(t)
	defer closeStore()
	ctx := context.Background()
	caseID := testCaseID(t)
	defer func() { _ = store.rdb.Del(ctx, clockKey(caseID, ClockResponse)) }()

	startedAt := time.Now().Truncate(time.Second)
	meta := ClockMeta{CaseNumber: "CS0001", Priority: "CATASTROPHIC", StartedAt: startedAt}
	if err := store.SetClock(ctx, caseID, ClockResponse, meta); err != nil {
		t.Fatalf("SetClock() error = %v", err)
	}
	if _, err := store.AdvanceAlertedTier(ctx, caseID, ClockResponse, 100, time.Time{}); err != nil {
		t.Fatalf("AdvanceAlertedTier() error = %v", err)
	}

	// Replay: identical startedAt, as a redelivered/retried case.created
	// would send.
	if err := store.SetClock(ctx, caseID, ClockResponse, meta); err != nil {
		t.Fatalf("SetClock() (replay) error = %v", err)
	}

	got, found, err := store.GetClock(ctx, caseID, ClockResponse)
	if err != nil || !found {
		t.Fatalf("GetClock() = (%+v, %v, %v)", got, found, err)
	}
	if got.AlertedTier != 100 {
		t.Errorf("AlertedTier = %d, want 100 preserved across a same-incarnation replay", got.AlertedTier)
	}
}

// TestStore_SetClock_ResetsAlertedTierOnNewIncarnation is the direct
// regression test for the CodeRabbit-flagged bug: a genuinely different
// startedAt (a severity revision's fresh clock, as Engine.Reconcile would
// observe) must reset alertedTier to 0 — otherwise a tier already alerted
// under the OLD incarnation permanently blocks the NEW incarnation's own
// tiers from ever alerting (processDueMember's "AlertedTier >= tier" check
// has no notion of "that was a different clock").
func TestStore_SetClock_ResetsAlertedTierOnNewIncarnation(t *testing.T) {
	store, closeStore := testStore(t)
	defer closeStore()
	ctx := context.Background()
	caseID := testCaseID(t)
	defer func() { _ = store.rdb.Del(ctx, clockKey(caseID, ClockWorkaround)) }()

	oldStartedAt := time.Now().Add(-48 * time.Hour).Truncate(time.Second)
	if err := store.SetClock(ctx, caseID, ClockWorkaround, ClockMeta{Priority: "CATASTROPHIC", StartedAt: oldStartedAt}); err != nil {
		t.Fatalf("SetClock() (old incarnation) error = %v", err)
	}
	if _, err := store.AdvanceAlertedTier(ctx, caseID, ClockWorkaround, 100, time.Time{}); err != nil {
		t.Fatalf("AdvanceAlertedTier() error = %v", err)
	}

	// A severity revision: entity-service cancels the old clock and
	// registers a brand new one with a fresh start_on. Reconcile (or any
	// future ReviseCaseClocks-equivalent hook) observes this as a new
	// startedAt for the same (caseID, clockType) key.
	newStartedAt := time.Now().Truncate(time.Second)
	if err := store.SetClock(ctx, caseID, ClockWorkaround, ClockMeta{Priority: "HIGH", StartedAt: newStartedAt}); err != nil {
		t.Fatalf("SetClock() (new incarnation) error = %v", err)
	}

	got, found, err := store.GetClock(ctx, caseID, ClockWorkaround)
	if err != nil || !found {
		t.Fatalf("GetClock() = (%+v, %v, %v)", got, found, err)
	}
	if got.AlertedTier != 0 {
		t.Errorf("AlertedTier = %d, want 0 reset on a new incarnation (startedAt changed)", got.AlertedTier)
	}
	if !got.StartedAt.Equal(newStartedAt) {
		t.Errorf("StartedAt = %v, want %v", got.StartedAt, newStartedAt)
	}
}

// TestStore_ClaimTier_IsScopedPerIncarnation confirms a stale, unexpired
// tier claim from an OLD incarnation does not block the NEW incarnation's
// own, independent claim for the identical (caseID, clockType, tier) —
// the matching half of the fix above; without this, ClaimTier would report
// claimed=false for the new clock's first genuine crossing even after
// alertedTier was correctly reset to 0.
func TestStore_ClaimTier_IsScopedPerIncarnation(t *testing.T) {
	store, closeStore := testStore(t)
	defer closeStore()
	ctx := context.Background()
	caseID := testCaseID(t)
	oldStartedAt := time.Now().Add(-48 * time.Hour).Truncate(time.Second)
	newStartedAt := time.Now().Truncate(time.Second)
	defer func() {
		_ = store.rdb.Del(ctx, tierClaimKey(caseID, ClockResponse, 50, oldStartedAt))
		_ = store.rdb.Del(ctx, tierClaimKey(caseID, ClockResponse, 50, newStartedAt))
	}()

	claimedOld, err := store.ClaimTier(ctx, caseID, ClockResponse, 50, oldStartedAt)
	if err != nil || !claimedOld {
		t.Fatalf("ClaimTier() (old incarnation) = (%v, %v), want (true, nil)", claimedOld, err)
	}

	// The new incarnation's own claim for the SAME tier must succeed
	// independently — a different key, since startedAt differs.
	claimedNew, err := store.ClaimTier(ctx, caseID, ClockResponse, 50, newStartedAt)
	if err != nil || !claimedNew {
		t.Errorf("ClaimTier() (new incarnation) = (%v, %v), want (true, nil) -- a stale claim from the old incarnation must not block it", claimedNew, err)
	}

	// A second claim attempt under the SAME (new) incarnation must still
	// correctly report already-claimed -- the fix must not make every claim
	// trivially succeed.
	claimedAgain, err := store.ClaimTier(ctx, caseID, ClockResponse, 50, newStartedAt)
	if err != nil || claimedAgain {
		t.Errorf("ClaimTier() (repeat, same incarnation) = (%v, %v), want (false, nil)", claimedAgain, err)
	}
}

// TestStore_SetClock_DistinguishesIncarnationsWithinTheSameSecond is the
// direct regression test for the subsecond-precision bug: two genuinely
// different incarnations whose start times fall within the same
// wall-clock second must still be told apart -- a whole-seconds timestamp
// would make the second SetClock look like a replay of the first, wrongly
// preserving its alertedTier cursor instead of resetting it.
func TestStore_SetClock_DistinguishesIncarnationsWithinTheSameSecond(t *testing.T) {
	store, closeStore := testStore(t)
	defer closeStore()
	ctx := context.Background()
	caseID := testCaseID(t)
	defer func() { _ = store.rdb.Del(ctx, clockKey(caseID, ClockResponse)) }()

	base := time.Now().Truncate(time.Second) // deterministically the start of a Unix second
	firstStartedAt := base
	secondStartedAt := base.Add(500 * time.Millisecond) // same Unix second, different instant

	if firstStartedAt.Unix() != secondStartedAt.Unix() {
		t.Fatalf("test setup broken: the two timestamps must fall in the same Unix second (got %d and %d)", firstStartedAt.Unix(), secondStartedAt.Unix())
	}

	if err := store.SetClock(ctx, caseID, ClockResponse, ClockMeta{Priority: "CATASTROPHIC", StartedAt: firstStartedAt}); err != nil {
		t.Fatalf("SetClock() (first incarnation) error = %v", err)
	}
	if _, err := store.AdvanceAlertedTier(ctx, caseID, ClockResponse, 100, time.Time{}); err != nil {
		t.Fatalf("AdvanceAlertedTier() error = %v", err)
	}

	if err := store.SetClock(ctx, caseID, ClockResponse, ClockMeta{Priority: "HIGH", StartedAt: secondStartedAt}); err != nil {
		t.Fatalf("SetClock() (second incarnation, same Unix second) error = %v", err)
	}

	got, found, err := store.GetClock(ctx, caseID, ClockResponse)
	if err != nil || !found {
		t.Fatalf("GetClock() = (%+v, %v, %v)", got, found, err)
	}
	if got.AlertedTier != 0 {
		t.Errorf("AlertedTier = %d, want 0 -- the second incarnation (same Unix second, different instant) must not be mistaken for a replay of the first", got.AlertedTier)
	}
	if !got.StartedAt.Equal(secondStartedAt) {
		t.Errorf("StartedAt = %v, want %v", got.StartedAt, secondStartedAt)
	}
}

// TestStore_AdvanceAlertedTier_SkipsUpdateWhenIncarnationMismatches
// confirms the primitive processDueMember's own incarnation guard relies
// on: a caller-supplied incarnation that no longer matches the hash's
// current startedAt must neither report applied=true nor touch the
// stored cursor.
func TestStore_AdvanceAlertedTier_SkipsUpdateWhenIncarnationMismatches(t *testing.T) {
	store, closeStore := testStore(t)
	defer closeStore()
	ctx := context.Background()
	caseID := testCaseID(t)
	defer func() { _ = store.rdb.Del(ctx, clockKey(caseID, ClockResponse)) }()

	actualStartedAt := time.Now().Truncate(time.Second)
	staleStartedAt := actualStartedAt.Add(-time.Hour)

	if err := store.SetClock(ctx, caseID, ClockResponse, ClockMeta{Priority: "CATASTROPHIC", StartedAt: actualStartedAt}); err != nil {
		t.Fatalf("SetClock() error = %v", err)
	}

	applied, err := store.AdvanceAlertedTier(ctx, caseID, ClockResponse, 50, staleStartedAt)
	if err != nil {
		t.Fatalf("AdvanceAlertedTier() error = %v", err)
	}
	if applied {
		t.Error("applied = true, want false -- the incarnation no longer matches")
	}

	got, _, err := store.GetClock(ctx, caseID, ClockResponse)
	if err != nil {
		t.Fatalf("GetClock() error = %v", err)
	}
	if got.AlertedTier != 0 {
		t.Errorf("AlertedTier = %d, want 0 -- a mismatched-incarnation call must not touch the cursor", got.AlertedTier)
	}

	// The matching incarnation must still succeed normally.
	applied, err = store.AdvanceAlertedTier(ctx, caseID, ClockResponse, 50, actualStartedAt)
	if err != nil || !applied {
		t.Fatalf("AdvanceAlertedTier() (matching incarnation) = (%v, %v), want (true, nil)", applied, err)
	}
}

// TestStore_ShiftWake_MovesOnlyMembersStillInTheIndex is the real-Lua
// regression test for shiftWakeScript's own correctness claim: a plain
// ZINCRBY on a Redis sorted set CREATES a missing member (at score =
// the increment) rather than leaving it absent, which would wrongly
// resurrect a tier whose wake entry Tick already removed after alerting on
// it (see processDueMember). The script's own ZSCORE guard must prevent
// that — this is exactly the kind of Lua-script-level behavior
// fakeStore's plain Go simulation (engine_test.go) can't exercise. It also
// pins that the new shifted-pause baseline is recorded, and that a second
// call with the same (now stale) old baseline shifts nothing.
func TestStore_ShiftWake_MovesOnlyMembersStillInTheIndex(t *testing.T) {
	store, closeStore := testStore(t)
	defer closeStore()
	ctx := context.Background()
	caseID := testCaseID(t)
	member50 := wakeMember(caseID, ClockResponse, 50)
	member100 := wakeMember(caseID, ClockResponse, 100)
	defer func() { _ = store.rdb.ZRem(ctx, wakeKey, member50, member100) }()
	defer func() { _ = store.rdb.Del(ctx, clockKey(caseID, ClockResponse)) }()

	originalDue := time.Now().Add(time.Hour).Truncate(time.Second)
	if err := store.AddWake(ctx, member50, originalDue); err != nil {
		t.Fatalf("AddWake() error = %v", err)
	}
	// member100 is deliberately never added -- standing in for a tier
	// already alerted on and removed from the index.

	if err := store.ShiftWake(ctx, caseID, ClockResponse, 1800, 0, 5400, time.Time{}); err != nil {
		t.Fatalf("ShiftWake() error = %v", err)
	}

	score, err := store.rdb.ZScore(ctx, wakeKey, member50).Result()
	if err != nil {
		t.Fatalf("ZScore(member50) error = %v", err)
	}
	wantScore := float64(originalDue.Add(30 * time.Minute).Unix())
	if score != wantScore {
		t.Errorf("member50 score = %v, want %v (shifted by 1800s)", score, wantScore)
	}

	if exists, err := store.rdb.ZScore(ctx, wakeKey, member100).Result(); err == nil || exists != 0 {
		t.Errorf("member100 was created by ShiftWake (score %v), want it to stay absent -- a tier already alerted must never be resurrected", exists)
	}

	meta, found, err := store.GetClock(ctx, caseID, ClockResponse)
	if err != nil {
		t.Fatalf("GetClock() error = %v", err)
	}
	if !found {
		t.Fatal("GetClock() found = false, want true -- ShiftWake's HSET should have created the clock hash")
	}
	if meta.ShiftedPauseSeconds != 5400 {
		t.Errorf("ShiftedPauseSeconds = %d, want 5400", meta.ShiftedPauseSeconds)
	}
}

// TestStore_ShiftWake_StaleBaselineShiftsNothing pins the compare-and-set: a
// second resume diffing against the same old baseline (a redelivered event, or
// a racing consumer) must not shift the entries again.
func TestStore_ShiftWake_StaleBaselineShiftsNothing(t *testing.T) {
	store, closeStore := testStore(t)
	defer closeStore()
	ctx := context.Background()
	caseID := testCaseID(t)
	member50 := wakeMember(caseID, ClockResponse, 50)
	defer func() { _ = store.rdb.ZRem(ctx, wakeKey, member50) }()
	defer func() { _ = store.rdb.Del(ctx, clockKey(caseID, ClockResponse)) }()

	originalDue := time.Now().Add(time.Hour).Truncate(time.Second)
	if err := store.AddWake(ctx, member50, originalDue); err != nil {
		t.Fatalf("AddWake() error = %v", err)
	}
	if err := store.ShiftWake(ctx, caseID, ClockResponse, 1800, 0, 1800, time.Time{}); err != nil {
		t.Fatalf("first ShiftWake() error = %v", err)
	}
	if err := store.ShiftWake(ctx, caseID, ClockResponse, 1800, 0, 1800, time.Time{}); !errors.Is(err, errBaselineMoved) {
		t.Fatalf("second ShiftWake() error = %v, want errBaselineMoved", err)
	}
	score, err := store.rdb.ZScore(ctx, wakeKey, member50).Result()
	if err != nil {
		t.Fatalf("ZScore() error = %v", err)
	}
	if want := float64(originalDue.Add(30 * time.Minute).Unix()); score != want {
		t.Errorf("score = %v, want %v (shifted exactly once)", score, want)
	}
}

// TestStore_WipeAll_ClearsWakeClocksAndClaims confirms WipeAll's SCAN-based
// delete actually removes every key family it's documented to -- the wake
// index, a clock hash, and a tier claim -- not just the ones a plain DEL on
// a fixed key list would catch.
func TestStore_WipeAll_ClearsWakeClocksAndClaims(t *testing.T) {
	store, closeStore := testStore(t)
	defer closeStore()
	ctx := context.Background()
	caseID := testCaseID(t)

	startedAt := time.Now().Truncate(time.Second)
	if err := store.SetClock(ctx, caseID, ClockResponse, ClockMeta{CaseNumber: "CS0001", StartedAt: startedAt}); err != nil {
		t.Fatalf("SetClock() error = %v", err)
	}
	if err := store.AddWake(ctx, wakeMember(caseID, ClockResponse, 50), time.Now().Add(time.Hour)); err != nil {
		t.Fatalf("AddWake() error = %v", err)
	}
	if _, err := store.ClaimTier(ctx, caseID, ClockResponse, 50, startedAt); err != nil {
		t.Fatalf("ClaimTier() error = %v", err)
	}

	if err := store.WipeAll(ctx); err != nil {
		t.Fatalf("WipeAll() error = %v", err)
	}

	if _, found, err := store.GetClock(ctx, caseID, ClockResponse); err != nil {
		t.Fatalf("GetClock() error = %v", err)
	} else if found {
		t.Error("clock hash still exists after WipeAll")
	}
	if score, err := store.rdb.ZScore(ctx, wakeKey, wakeMember(caseID, ClockResponse, 50)).Result(); err == nil {
		t.Errorf("wake member still exists after WipeAll (score %v)", score)
	}
	if claimed, err := store.ClaimTier(ctx, caseID, ClockResponse, 50, startedAt); err != nil {
		t.Fatalf("ClaimTier() (post-wipe) error = %v", err)
	} else if !claimed {
		t.Error("ClaimTier() after WipeAll = false, want true -- the prior claim should have been deleted")
	}
	_ = store.ReleaseTier(ctx, caseID, ClockResponse, 50, startedAt)
}

// GetClocks reads each clock exactly as GetClock does, across pipeline
// chunks, with a missing clock found=false and a failed read failing only
// its own entry.
func TestStore_GetClocksMatchesGetClock(t *testing.T) {
	store, closeStore := testStore(t)
	defer closeStore()
	ctx := context.Background()
	caseID := testCaseID(t)
	started := time.Now().Truncate(time.Millisecond)
	clocks := map[string]ClockMeta{
		ClockResponse: {CaseNumber: "CS0001", WSO2CaseID: "WSO2-1", CaseTitle: "Down", CaseType: "CASE",
			EngagementType: "", Product: "API Manager", Team: "Draco", Priority: "CRITICAL",
			StartedAt: started, Schedule: "24 x 7", SLAID: "sla-r"},
		ClockWorkaround: {CaseNumber: "CS0001", Priority: "HIGH", StartedAt: started.Add(-time.Hour),
			Schedule: "WSO2 Business days", SLAID: "sla-w", EngagementType: "migration"},
		ClockResolution: {CaseNumber: "CS0001", StartedAt: started.Add(-2 * time.Hour)},
	}
	var cleanup []string
	defer func() { _ = store.rdb.Del(ctx, cleanup...) }()
	for ct, m := range clocks {
		cleanup = append(cleanup, clockKey(caseID, ct))
		if err := store.SetClock(ctx, caseID, ct, m); err != nil {
			t.Fatalf("SetClock(%s) error = %v", ct, err)
		}
	}
	if _, err := store.SetPaused(ctx, caseID, ClockWorkaround, true, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AdvanceAlertedTier(ctx, caseID, ClockResponse, 75, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetShiftedPauseSeconds(ctx, caseID, ClockWorkaround, 420); err != nil {
		t.Fatal(err)
	}
	// A key of the wrong type fails its own read only.
	wrongID := caseID + "-wrong|" + ClockResponse
	cleanup = append(cleanup, clockKeyPrefix+wrongID)
	if err := store.rdb.Set(ctx, clockKeyPrefix+wrongID, "x", time.Minute).Err(); err != nil {
		t.Fatal(err)
	}

	// Missing clocks pad the list past two chunk boundaries, with the real
	// ones spread over the chunks.
	var ids []string
	for i := 0; i < 2*getClocksChunk+3; i++ {
		ids = append(ids, caseID+"-missing-"+strconv.Itoa(i)+"|"+ClockResponse)
	}
	ids[0] = caseID + "|" + ClockResponse
	ids[getClocksChunk-1] = wrongID
	ids[getClocksChunk] = caseID + "|" + ClockWorkaround
	ids[len(ids)-1] = caseID + "|" + ClockResolution

	got := store.GetClocks(ctx, ids)
	if len(got) != len(ids) {
		t.Fatalf("GetClocks returned %d results for %d ids", len(got), len(ids))
	}
	for i, id := range ids {
		cid, ct, _ := splitClockKey(id)
		meta, found, err := store.GetClock(ctx, cid, ct)
		if id == wrongID {
			if got[i].Err == nil || err == nil {
				t.Errorf("wrong-type key: GetClocks err = %v, GetClock err = %v, want both failed", got[i].Err, err)
			}
			continue
		}
		if err != nil || got[i].Err != nil {
			t.Fatalf("%s: GetClock err = %v, GetClocks err = %v", id, err, got[i].Err)
		}
		if got[i].Found != found || !reflect.DeepEqual(got[i].Meta, meta) {
			t.Errorf("%s: GetClocks = (%+v, %v), GetClock = (%+v, %v)", id, got[i].Meta, got[i].Found, meta, found)
		}
	}
	for _, i := range []int{0, getClocksChunk, len(ids) - 1} {
		if !got[i].Found {
			t.Errorf("%s not found", ids[i])
		}
	}
	if w := got[getClocksChunk].Meta; !w.Paused || w.ShiftedPauseSeconds != 420 || w.EngagementType != "migration" {
		t.Errorf("workaround clock = %+v, want paused, 420s shifted, migration", w)
	}
	if r := got[0].Meta; r.AlertedTier != 75 || !r.StartedAt.Equal(started) || r.Team != "Draco" {
		t.Errorf("response clock = %+v, want tier 75, its startedAt and team", r)
	}
	if got[1].Found || got[1].Err != nil {
		t.Errorf("missing clock = %+v, want not found, no error", got[1])
	}
}

// miniredisStore is a Store over an in-process Redis that runs the real Lua
// scripts, so the race tests below exercise the claim scripts themselves and
// need no external Redis.
func miniredisStore(t *testing.T) *Store {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	return NewStore(rdb)
}

// wakeScore reads one tier's wake score back as a time.
func wakeScore(t *testing.T, store *Store, caseID, clockType string, tier int) time.Time {
	t.Helper()
	score, err := store.rdb.ZScore(context.Background(), wakeKey, wakeMember(caseID, clockType, tier)).Result()
	if err != nil {
		t.Fatalf("ZScore(%d%%) error = %v", tier, err)
	}
	return time.Unix(int64(score), 0)
}

// hookedEntity answers like fakeEntityClockStatus and runs onCall once, right
// after the answer is computed: the point in a tick between its clock read and
// its wake write.
type hookedEntity struct {
	*fakeEntityClockStatus
	onCall func()
}

func (h *hookedEntity) GetClockState(ctx context.Context, caseID, clockType, slaID string) (clockState, error) {
	state, err := h.fakeEntityClockStatus.GetClockState(ctx, caseID, clockType, slaID)
	if h.onCall != nil {
		hook := h.onCall
		h.onCall = nil
		hook()
	}
	return state, err
}

// TestStore_ResumeMidShift_RealignmentWaitsInsteadOfDoubleShifting is the
// regression test for a resume and a realignment racing. A resume is two
// Redis steps: move the baseline 0 -> 10h, then shift the wake scores by 10h.
// A tick between them reads the already-moved baseline, so its realignment's
// baseline claim succeeded and wrote the wakes at 22h/28h/34h, and the
// pending shift then added another 10h (32h/38h/44h). The in-flight stamp
// makes the realignment back off, leaving the shift to land alone.
func TestStore_ResumeMidShift_RealignmentWaitsInsteadOfDoubleShifting(t *testing.T) {
	store := miniredisStore(t)
	ctx := context.Background()
	const caseID = "case-1"
	startedOn := weekdayDaytime.Add(-13 * time.Hour)
	duration := 24 * time.Hour
	pause := 10 * time.Hour
	key := clockKey(caseID, ClockWorkaround)

	if err := store.SetClock(ctx, caseID, ClockWorkaround, ClockMeta{CaseNumber: "CS0001", StartedAt: startedOn, Schedule: "24 x 7"}); err != nil {
		t.Fatalf("SetClock() error = %v", err)
	}
	for _, tier := range tierSequence {
		if err := store.AddWake(ctx, wakeMember(caseID, ClockWorkaround, tier), startedOn.Add(tierFraction(duration, tier))); err != nil {
			t.Fatalf("AddWake() error = %v", err)
		}
	}

	// The resume's first step, as ShiftWake makes it.
	outcome, heldUntil, err := store.claimBaseline(ctx, key, 0, int64(pause.Seconds()), startedOn)
	if err != nil || outcome != claimWon {
		t.Fatalf("resume claimBaseline() = (%v, %v), want claimWon", outcome, err)
	}

	// A tick finds the 50% wake due (the shift has not landed) while
	// entity-service already reports the 10h pause.
	chat := &fakeChat{}
	e := newTestEngine(store, chat, &fakePublisher{})
	e.entity = &fakeEntityClockStatus{states: map[string]clockState{
		caseID + "|workaround": {
			Found: true, IsActive: true, Stage: "IN_PROGRESS",
			StartedOn: &startedOn, DurationSeconds: int64(duration.Seconds()),
			PauseDurationSeconds: int64(pause.Seconds()),
		},
	}}
	if err := e.Tick(ctx, weekdayDaytime); err != nil {
		t.Fatalf("Tick() error = %v", err)
	}
	if len(chat.calls) != 0 {
		t.Fatalf("chat calls = %+v, want none", chat.calls)
	}

	// The resume's second step.
	if err := store.shiftAndEndClaim(ctx, key, caseID, ClockWorkaround, int64(pause.Seconds()), 0, int64(pause.Seconds()), heldUntil, startedOn); err != nil {
		t.Fatalf("shiftAndEndClaim() error = %v", err)
	}
	for _, tier := range tierSequence {
		want := startedOn.Add(tierFraction(duration, tier) + pause)
		if got := wakeScore(t, store, caseID, ClockWorkaround, tier); !got.Equal(want) {
			t.Errorf("%d%% wake = %v, want %v (shifted by the pause once)", tier, got, want)
		}
	}
	meta, _, _ := store.GetClock(ctx, caseID, ClockWorkaround)
	if meta.ShiftedPauseSeconds != int64(pause.Seconds()) {
		t.Errorf("ShiftedPauseSeconds = %d, want %d", meta.ShiftedPauseSeconds, int64(pause.Seconds()))
	}

	// With the resume done the stamp is cleared: a realignment goes through.
	if err := store.SetWakeAbsolute(ctx, caseID, ClockWorkaround, map[int]time.Time{50: startedOn.Add(30 * time.Hour)}, int64(pause.Seconds()), int64(pause.Seconds()), startedOn); err != nil {
		t.Fatalf("SetWakeAbsolute() after the resume error = %v", err)
	}
	if got, want := wakeScore(t, store, caseID, ClockWorkaround, 50), startedOn.Add(30*time.Hour); !got.Equal(want) {
		t.Errorf("50%% wake after a realignment with no resume in flight = %v, want %v", got, want)
	}
}

// TestStore_ReplacedClock_StaleRealignmentWritesNothing is the regression test
// for a realignment overwriting a replacement clock. The tick reads the clock,
// the clock is then replaced (a new startedAt; the wake member names are
// reused and both baselines are 0), and the tick's write used to pass the
// baseline claim and put the old clock's wakes and baseline on the new one.
// The claim now carries the incarnation the tick read.
func TestStore_ReplacedClock_StaleRealignmentWritesNothing(t *testing.T) {
	store := miniredisStore(t)
	ctx := context.Background()
	const caseID = "case-1"
	oldStart := weekdayDaytime.Add(-13 * time.Hour)
	newStart := weekdayDaytime.Add(-time.Hour)
	duration := 24 * time.Hour
	pause := 10 * time.Hour

	register := func(startedOn time.Time) {
		if err := store.SetClock(ctx, caseID, ClockWorkaround, ClockMeta{CaseNumber: "CS0001", StartedAt: startedOn, Schedule: "24 x 7"}); err != nil {
			t.Fatalf("SetClock() error = %v", err)
		}
		for _, tier := range tierSequence {
			if err := store.AddWake(ctx, wakeMember(caseID, ClockWorkaround, tier), startedOn.Add(tierFraction(duration, tier))); err != nil {
				t.Fatalf("AddWake() error = %v", err)
			}
		}
	}
	register(oldStart)

	chat := &fakeChat{}
	e := newTestEngine(store, chat, &fakePublisher{})
	e.entity = &hookedEntity{
		fakeEntityClockStatus: &fakeEntityClockStatus{states: map[string]clockState{
			caseID + "|workaround": {
				Found: true, IsActive: true, Stage: "IN_PROGRESS",
				StartedOn: &oldStart, DurationSeconds: int64(duration.Seconds()),
				PauseDurationSeconds: int64(pause.Seconds()),
			},
		}},
		onCall: func() { register(newStart) },
	}
	if err := e.Tick(ctx, weekdayDaytime); err != nil {
		t.Fatalf("Tick() error = %v", err)
	}
	if len(chat.calls) != 0 {
		t.Fatalf("chat calls = %+v, want none", chat.calls)
	}

	for _, tier := range tierSequence {
		want := newStart.Add(tierFraction(duration, tier))
		if got := wakeScore(t, store, caseID, ClockWorkaround, tier); !got.Equal(want) {
			t.Errorf("%d%% wake = %v, want the replacement's own %v", tier, got, want)
		}
	}
	meta, _, _ := store.GetClock(ctx, caseID, ClockWorkaround)
	if meta.ShiftedPauseSeconds != 0 {
		t.Errorf("ShiftedPauseSeconds = %d, want 0 (the replacement's, not the old clock's %d)", meta.ShiftedPauseSeconds, int64(pause.Seconds()))
	}
}

// replyLostHook runs every script that names the wake index to completion on
// the server and then reports a client-side error, the shape of a timeout or
// a lost reply: the write happened, the caller cannot tell.
type replyLostHook struct{}

func (replyLostHook) DialHook(next redis.DialHook) redis.DialHook { return next }
func (replyLostHook) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}
func (replyLostHook) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		err := next(ctx, cmd)
		if args := cmd.Args(); err == nil && len(args) > 3 && args[3] == wakeKey {
			return errors.New("i/o timeout")
		}
		return err
	}
}

// TestStore_WakeWriteReplyLost_KeepsTheClaimedBaseline is the regression test
// for restoring the baseline after an ambiguous failure. The wake write ran
// but its reply was lost; putting the baseline back over scores that already
// carry the pause made the next resume shift them by the whole pause again.
func TestStore_WakeWriteReplyLost_KeepsTheClaimedBaseline(t *testing.T) {
	const caseID = "case-1"
	startedOn := weekdayDaytime.Add(-13 * time.Hour)
	pause := int64((10 * time.Hour).Seconds())
	for name, write := range map[string]func(*Store) error{
		"ShiftWake": func(s *Store) error {
			return s.ShiftWake(context.Background(), caseID, ClockWorkaround, pause, 0, pause, startedOn)
		},
		"SetWakeAbsolute": func(s *Store) error {
			return s.SetWakeAbsolute(context.Background(), caseID, ClockWorkaround,
				map[int]time.Time{50: startedOn.Add(22 * time.Hour)}, 0, pause, startedOn)
		},
	} {
		t.Run(name, func(t *testing.T) {
			store := miniredisStore(t)
			ctx := context.Background()
			if err := store.SetClock(ctx, caseID, ClockWorkaround, ClockMeta{CaseNumber: "CS0001", StartedAt: startedOn}); err != nil {
				t.Fatalf("SetClock() error = %v", err)
			}
			if err := store.AddWake(ctx, wakeMember(caseID, ClockWorkaround, 50), startedOn.Add(12*time.Hour)); err != nil {
				t.Fatalf("AddWake() error = %v", err)
			}
			store.rdb.AddHook(replyLostHook{})

			if err := write(store); err == nil {
				t.Fatal("write error = nil, want the lost-reply error")
			}
			if got, want := wakeScore(t, store, caseID, ClockWorkaround, 50), startedOn.Add(22*time.Hour); !got.Equal(want) {
				t.Fatalf("50%% wake = %v, want %v (the write did run)", got, want)
			}
			meta, _, _ := store.GetClock(ctx, caseID, ClockWorkaround)
			if meta.ShiftedPauseSeconds != pause {
				t.Errorf("ShiftedPauseSeconds = %d, want %d: the scores carry the pause, so the baseline must too", meta.ShiftedPauseSeconds, pause)
			}
		})
	}
}

// registerFenced writes a clock the way registration does: hash, fence, then
// the three tier wakes at their unshifted instants.
func registerFenced(t *testing.T, store *Store, caseID string, startedOn time.Time, duration time.Duration) {
	t.Helper()
	ctx := context.Background()
	if err := store.SetClock(ctx, caseID, ClockWorkaround, ClockMeta{CaseNumber: "CS0001", StartedAt: startedOn, Schedule: "24 x 7"}); err != nil {
		t.Fatalf("SetClock() error = %v", err)
	}
	if err := store.SetFence(ctx, caseID, ClockWorkaround, startedOn); err != nil {
		t.Fatalf("SetFence() error = %v", err)
	}
	for _, tier := range tierSequence {
		if err := store.AddWake(ctx, wakeMember(caseID, ClockWorkaround, tier), startedOn.Add(tierFraction(duration, tier))); err != nil {
			t.Fatalf("AddWake() error = %v", err)
		}
	}
}

// TestStore_DelayedShift_AfterARealignment_MovesNothing is the regression test
// for a resume's wake write that starts after its in-flight stamp expired. A
// realignment claims the same baseline, writes absolute scores that already
// include the pause, and the late shift used to add the pause again
// (32h/38h/44h). The scores carry the pause they include (base member), so
// the late shift's delta is zero.
func TestStore_DelayedShift_AfterARealignment_MovesNothing(t *testing.T) {
	store := miniredisStore(t)
	ctx := context.Background()
	const caseID = "case-1"
	startedOn := weekdayDaytime.Add(-13 * time.Hour)
	duration := 24 * time.Hour
	pause := 10 * time.Hour
	secs := int64(pause.Seconds())
	key := clockKey(caseID, ClockWorkaround)
	registerFenced(t, store, caseID, startedOn, duration)

	outcome, heldUntil, err := store.claimBaseline(ctx, key, 0, secs, startedOn)
	if err != nil || outcome != claimWon {
		t.Fatalf("resume claimBaseline() = (%v, %v), want claimWon", outcome, err)
	}
	// The resume stalls past its stamp.
	if err := store.rdb.HSet(ctx, key, "claimHeldUntil", "1").Err(); err != nil {
		t.Fatalf("HSet() error = %v", err)
	}
	realigned := map[int]time.Time{}
	for _, tier := range tierSequence {
		realigned[tier] = startedOn.Add(tierFraction(duration, tier) + pause)
	}
	if err := store.SetWakeAbsolute(ctx, caseID, ClockWorkaround, realigned, secs, secs, startedOn); err != nil {
		t.Fatalf("SetWakeAbsolute() error = %v", err)
	}

	if err := store.shiftAndEndClaim(ctx, key, caseID, ClockWorkaround, secs, 0, secs, heldUntil, startedOn); err != nil {
		t.Fatalf("late shiftAndEndClaim() error = %v", err)
	}
	for _, tier := range tierSequence {
		if got, want := wakeScore(t, store, caseID, ClockWorkaround, tier), realigned[tier]; !got.Equal(want) {
			t.Errorf("%d%% wake = %v, want %v (the late shift must add nothing)", tier, got, want)
		}
	}

	// A later 2h segment shifts from what the scores include, not from zero.
	if err := store.ShiftWake(ctx, caseID, ClockWorkaround, 2*3600, secs, secs+2*3600, startedOn); err != nil {
		t.Fatalf("ShiftWake() error = %v", err)
	}
	if got, want := wakeScore(t, store, caseID, ClockWorkaround, 50), realigned[50].Add(2*time.Hour); !got.Equal(want) {
		t.Errorf("50%% wake after the next resume = %v, want %v", got, want)
	}
}

// beforeWakeWrite runs fn once, just before the first command that names the
// wake index as its first key (the wake-index script call of a claimed write).
type beforeWakeWrite struct{ fn func() }

func (h *beforeWakeWrite) DialHook(next redis.DialHook) redis.DialHook { return next }
func (h *beforeWakeWrite) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}
func (h *beforeWakeWrite) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		if args := cmd.Args(); h.fn != nil && len(args) > 3 && args[3] == wakeKey {
			fn := h.fn
			h.fn = nil
			fn()
		}
		return next(ctx, cmd)
	}
}

// TestStore_ReplacementBetweenClaimAndScoreWrite_IsNotOverwritten is the
// regression test for a stale score write landing on a replacement clock. The
// baseline claim checks the incarnation, but the replacement registers after
// it and before the score write; only the write itself can refuse. The fence
// member in the wake index is checked inside the write script.
func TestStore_ReplacementBetweenClaimAndScoreWrite_IsNotOverwritten(t *testing.T) {
	store := miniredisStore(t)
	ctx := context.Background()
	const caseID = "case-1"
	oldStart := weekdayDaytime.Add(-13 * time.Hour)
	newStart := weekdayDaytime.Add(-time.Hour)
	duration := 24 * time.Hour
	secs := int64((10 * time.Hour).Seconds())
	registerFenced(t, store, caseID, oldStart, duration)
	store.rdb.AddHook(&beforeWakeWrite{fn: func() { registerFenced(t, store, caseID, newStart, duration) }})

	stale := map[int]time.Time{}
	for _, tier := range tierSequence {
		stale[tier] = oldStart.Add(tierFraction(duration, tier) + 10*time.Hour)
	}
	if err := store.SetWakeAbsolute(ctx, caseID, ClockWorkaround, stale, 0, secs, oldStart); err != nil {
		t.Fatalf("SetWakeAbsolute() error = %v", err)
	}

	for _, tier := range tierSequence {
		if got, want := wakeScore(t, store, caseID, ClockWorkaround, tier), newStart.Add(tierFraction(duration, tier)); !got.Equal(want) {
			t.Errorf("%d%% wake = %v, want the replacement's own %v", tier, got, want)
		}
	}
	wantSec, wantNs := fenceArgs(newStart)
	if sec, err := store.rdb.ZScore(ctx, wakeKey, fenceMember(caseID, ClockWorkaround)).Result(); err != nil || strconv.FormatInt(int64(sec), 10) != wantSec {
		t.Errorf("fence seconds = (%v, %v), want the replacement's %s", sec, err, wantSec)
	}
	if ns, err := store.rdb.ZScore(ctx, wakeKey, fenceNsMember(caseID, ClockWorkaround)).Result(); err != nil || strconv.FormatInt(int64(ns), 10) != wantNs {
		t.Errorf("fence nanoseconds = (%v, %v), want the replacement's %s", ns, err, wantNs)
	}
	if n, _ := store.rdb.ZCard(ctx, wakeKey).Result(); n != 5 {
		t.Errorf("wake index holds %d members, want 5 (three tiers and the two fence members): a refused write must not add a base member", n)
	}
	if meta, _, _ := store.GetClock(ctx, caseID, ClockWorkaround); meta.ShiftedPauseSeconds != 0 {
		t.Errorf("ShiftedPauseSeconds = %d, want 0: the refused claim must not leave its baseline on the replacement", meta.ShiftedPauseSeconds)
	}
}

// TestStore_ClockWithoutBookkeepingMembers_ShiftsAndRealignsAsBefore covers a
// clock registered before the fence and base members existed: no fence means
// no refusal, no base member means the caller's delta is used, and the first
// write creates the base member for the next one.
func TestStore_ClockWithoutBookkeepingMembers_ShiftsAndRealignsAsBefore(t *testing.T) {
	store := miniredisStore(t)
	ctx := context.Background()
	const caseID = "case-1"
	startedOn := weekdayDaytime.Add(-13 * time.Hour)
	duration := 24 * time.Hour
	if err := store.SetClock(ctx, caseID, ClockWorkaround, ClockMeta{CaseNumber: "CS0001", StartedAt: startedOn}); err != nil {
		t.Fatalf("SetClock() error = %v", err)
	}
	for _, tier := range tierSequence {
		if err := store.AddWake(ctx, wakeMember(caseID, ClockWorkaround, tier), startedOn.Add(tierFraction(duration, tier))); err != nil {
			t.Fatalf("AddWake() error = %v", err)
		}
	}
	if err := store.ShiftWake(ctx, caseID, ClockWorkaround, 3600, 0, 3600, startedOn); err != nil {
		t.Fatalf("ShiftWake() error = %v", err)
	}
	if got, want := wakeScore(t, store, caseID, ClockWorkaround, 50), startedOn.Add(13*time.Hour); !got.Equal(want) {
		t.Fatalf("50%% wake after an unfenced shift = %v, want %v", got, want)
	}
	if err := store.SetWakeAbsolute(ctx, caseID, ClockWorkaround, map[int]time.Time{50: startedOn.Add(20 * time.Hour)}, 3600, 7200, startedOn); err != nil {
		t.Fatalf("SetWakeAbsolute() error = %v", err)
	}
	if got, want := wakeScore(t, store, caseID, ClockWorkaround, 50), startedOn.Add(20*time.Hour); !got.Equal(want) {
		t.Fatalf("50%% wake after an unfenced realignment = %v, want %v", got, want)
	}
	if err := store.ShiftWake(ctx, caseID, ClockWorkaround, 3600, 7200, 10800, startedOn); err != nil {
		t.Fatalf("second ShiftWake() error = %v", err)
	}
	if got, want := wakeScore(t, store, caseID, ClockWorkaround, 50), startedOn.Add(21*time.Hour); !got.Equal(want) {
		t.Errorf("50%% wake after the next shift = %v, want %v (one more hour)", got, want)
	}
}

// TestStore_BookkeepingMembers_AreNeverDueNeverMalformedAndGoWithTheLastTier
// pins how fence and base members coexist with the tier members in the index.
func TestStore_BookkeepingMembers_AreNeverDueNeverMalformedAndGoWithTheLastTier(t *testing.T) {
	store := miniredisStore(t)
	ctx := context.Background()
	const caseID = "case-1"
	startedOn := weekdayDaytime.Add(-13 * time.Hour)
	registerFenced(t, store, caseID, startedOn, 24*time.Hour)
	if err := store.SetWakeAbsolute(ctx, caseID, ClockWorkaround, map[int]time.Time{50: startedOn.Add(time.Hour)}, 0, 3600, startedOn); err != nil {
		t.Fatalf("SetWakeAbsolute() error = %v", err)
	}
	if n, _ := store.rdb.ZCard(ctx, wakeKey).Result(); n != 6 {
		t.Fatalf("wake index holds %d members, want 6 (three tiers, two fence members, base)", n)
	}

	due, err := store.DueMembers(ctx, weekdayDaytime.AddDate(50, 0, 0))
	if err != nil {
		t.Fatalf("DueMembers() error = %v", err)
	}
	for _, m := range due {
		if isBookkeepingMember(m) {
			t.Errorf("DueMembers returned bookkeeping member %q", m)
		}
	}
	if len(due) != 3 {
		t.Errorf("DueMembers returned %d members, want the 3 tiers", len(due))
	}

	e := newTestEngine(store, &fakeChat{}, &fakePublisher{})
	for _, m := range []string{fenceMember(caseID, ClockWorkaround), fenceNsMember(caseID, ClockWorkaround), baseMember(caseID, ClockWorkaround)} {
		if err := e.processDueMember(ctx, m); err != nil {
			t.Fatalf("processDueMember(%q) error = %v", m, err)
		}
	}
	if n, _ := store.rdb.ZCard(ctx, wakeKey).Result(); n != 6 {
		t.Fatalf("wake index holds %d members after processing bookkeeping members, want 6 (none dropped)", n)
	}

	for _, tier := range tierSequence {
		if err := store.RemoveWake(ctx, wakeMember(caseID, ClockWorkaround, tier)); err != nil {
			t.Fatalf("RemoveWake() error = %v", err)
		}
	}
	if n, _ := store.rdb.ZCard(ctx, wakeKey).Result(); n != 0 {
		t.Errorf("wake index holds %d members after the clock's tiers were removed, want 0 (fence and base go with the last tier)", n)
	}
}

// TestStore_Claim_SeparatesAMovedBaselineFromAReplacedClock: a moved baseline
// is retryable (errBaselineMoved), a replaced clock is a final no-op (nil).
func TestStore_Claim_SeparatesAMovedBaselineFromAReplacedClock(t *testing.T) {
	store := miniredisStore(t)
	ctx := context.Background()
	const caseID = "case-1"
	startedOn := weekdayDaytime.Add(-13 * time.Hour)
	registerFenced(t, store, caseID, startedOn, 24*time.Hour)
	if err := store.ShiftWake(ctx, caseID, ClockWorkaround, 3600, 0, 3600, startedOn); err != nil {
		t.Fatalf("ShiftWake() error = %v", err)
	}
	if err := store.ShiftWake(ctx, caseID, ClockWorkaround, 7200, 0, 7200, startedOn); !errors.Is(err, errBaselineMoved) {
		t.Errorf("ShiftWake() from a moved baseline = %v, want errBaselineMoved", err)
	}
	if err := store.SetWakeAbsolute(ctx, caseID, ClockWorkaround, map[int]time.Time{50: startedOn}, 0, 7200, startedOn); !errors.Is(err, errBaselineMoved) {
		t.Errorf("SetWakeAbsolute() from a moved baseline = %v, want errBaselineMoved", err)
	}
	other := startedOn.Add(time.Hour)
	if err := store.ShiftWake(ctx, caseID, ClockWorkaround, 7200, 3600, 7200, other); err != nil {
		t.Errorf("ShiftWake() for a replaced clock = %v, want nil (final, not retried)", err)
	}
	if err := store.SetWakeAbsolute(ctx, caseID, ClockWorkaround, map[int]time.Time{50: startedOn}, 3600, 7200, other); err != nil {
		t.Errorf("SetWakeAbsolute() for a replaced clock = %v, want nil (final, not retried)", err)
	}
}

// lostReplyHook loses, at the connection layer, the reply to the first command
// that names target as its first key: the server runs the command, the client
// reads EOF and go-redis's own retry loop sends it again on a new connection.
// A hook that returned the error after that loop (replyLostHook) never
// exercises the repeat.
type lostReplyHook struct {
	mu      sync.Mutex
	target  string
	current string
	armed   bool
	// onDrop, when set, runs as the reply is lost, before the client retries:
	// the test makes the server answer the retry with an error reply.
	onDrop func()
	// afterError runs when a command finally fails, so a test can lift the
	// server error before the caller's cleanup commands.
	afterError func()
}

func (h *lostReplyHook) arm(target string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.target, h.armed = target, true
}

func (h *lostReplyHook) DialHook(next redis.DialHook) redis.DialHook {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := next(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		return &lostReplyConn{Conn: conn, h: h}, nil
	}
}
func (h *lostReplyHook) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}
func (h *lostReplyHook) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		h.mu.Lock()
		h.current = ""
		if args := cmd.Args(); len(args) > 3 {
			h.current, _ = args[3].(string)
		}
		mine := h.current == h.target
		h.mu.Unlock()
		err := next(ctx, cmd)
		if err != nil && mine && h.afterError != nil {
			h.afterError()
		}
		return err
	}
}

type lostReplyConn struct {
	net.Conn
	h *lostReplyHook
}

func (c *lostReplyConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	c.h.mu.Lock()
	drop := c.h.armed && c.h.current == c.h.target
	if drop {
		c.h.armed = false
	}
	c.h.mu.Unlock()
	if drop && err == nil {
		if c.h.onDrop != nil {
			c.h.onDrop()
		}
		_ = c.Conn.Close()
		return 0, io.EOF
	}
	return n, err
}

// TestStore_WakeWrites_SurviveAClientRetryAfterALostReply is the regression
// test for go-redis re-sending a command whose reply was lost (its default is
// three retries on EOF), which runs the script a second time. A repeated claim
// used to find its own baseline move and answer "moved", so the resume failed
// with the scores unshifted; a repeated score write must leave the scores as
// the first run did. Each case loses the reply once, at the connection.
func TestStore_WakeWrites_SurviveAClientRetryAfterALostReply(t *testing.T) {
	const caseID = "case-1"
	startedOn := weekdayDaytime.Add(-13 * time.Hour)
	duration := 24 * time.Hour
	pause := 10 * time.Hour
	secs := int64(pause.Seconds())
	clockKeyName := clockKey(caseID, ClockWorkaround)
	absolute := map[int]time.Time{}
	for _, tier := range tierSequence {
		absolute[tier] = startedOn.Add(tierFraction(duration, tier) + pause)
	}
	for name, tc := range map[string]struct {
		lose  string
		fence bool
		write func(*Store) error
	}{
		"ShiftWake, claim reply lost": {lose: clockKeyName, fence: true, write: func(s *Store) error {
			return s.ShiftWake(context.Background(), caseID, ClockWorkaround, secs, 0, secs, startedOn)
		}},
		"ShiftWake, score write reply lost": {lose: wakeKey, fence: true, write: func(s *Store) error {
			return s.ShiftWake(context.Background(), caseID, ClockWorkaround, secs, 0, secs, startedOn)
		}},
		"ShiftWake on a clock without fence or base members, score write reply lost": {lose: wakeKey, fence: false, write: func(s *Store) error {
			return s.ShiftWake(context.Background(), caseID, ClockWorkaround, secs, 0, secs, startedOn)
		}},
		"SetWakeAbsolute, claim reply lost": {lose: clockKeyName, fence: true, write: func(s *Store) error {
			return s.SetWakeAbsolute(context.Background(), caseID, ClockWorkaround, absolute, 0, secs, startedOn)
		}},
		"SetWakeAbsolute, score write reply lost": {lose: wakeKey, fence: true, write: func(s *Store) error {
			return s.SetWakeAbsolute(context.Background(), caseID, ClockWorkaround, absolute, 0, secs, startedOn)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			mr := miniredis.RunT(t)
			hook := &lostReplyHook{}
			rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
			rdb.AddHook(hook)
			t.Cleanup(func() { _ = rdb.Close() })
			store := NewStore(rdb)
			ctx := context.Background()
			if tc.fence {
				registerFenced(t, store, caseID, startedOn, duration)
			} else {
				if err := store.SetClock(ctx, caseID, ClockWorkaround, ClockMeta{CaseNumber: "CS0001", StartedAt: startedOn}); err != nil {
					t.Fatalf("SetClock() error = %v", err)
				}
				for _, tier := range tierSequence {
					if err := store.AddWake(ctx, wakeMember(caseID, ClockWorkaround, tier), startedOn.Add(tierFraction(duration, tier))); err != nil {
						t.Fatalf("AddWake() error = %v", err)
					}
				}
			}
			// Scripts loaded, so each call is one EVALSHA and the loss lands on it.
			for _, sc := range []*redis.Script{claimBaselineScript, shiftWakeScript, setWakeAbsoluteScript, endClaimScript} {
				if err := sc.Load(ctx, rdb).Err(); err != nil {
					t.Fatalf("Script.Load() error = %v", err)
				}
			}
			hook.arm(tc.lose)

			if err := tc.write(store); err != nil {
				t.Fatalf("write error = %v, want nil: the client's retry must not turn a won write into a failure", err)
			}
			for _, tier := range tierSequence {
				if got, want := wakeScore(t, store, caseID, ClockWorkaround, tier), startedOn.Add(tierFraction(duration, tier)+pause); !got.Equal(want) {
					t.Errorf("%d%% wake = %v, want %v (shifted by the pause exactly once)", tier, got, want)
				}
			}
			meta, _, _ := store.GetClock(ctx, caseID, ClockWorkaround)
			if meta.ShiftedPauseSeconds != secs {
				t.Errorf("ShiftedPauseSeconds = %d, want %d", meta.ShiftedPauseSeconds, secs)
			}
			if hook.armed {
				t.Error("the reply was never lost: the test did not reach the command it targets")
			}
		})
	}
}

// TestStore_ReplacementInTheSameMillisecond_StaleWritesAreRefused: two
// incarnations a nanosecond apart share a millisecond, which an
// epoch-millisecond fence could not tell apart. The fence holds seconds and
// the nanosecond remainder, so a score write for the older one is refused for
// both writes.
func TestStore_ReplacementInTheSameMillisecond_StaleWritesAreRefused(t *testing.T) {
	const caseID = "case-1"
	oldStart := weekdayDaytime.Add(-13*time.Hour + 100*time.Nanosecond)
	newStart := oldStart.Add(time.Nanosecond)
	duration := 24 * time.Hour
	secs := int64((10 * time.Hour).Seconds())
	if oldStart.UnixMilli() != newStart.UnixMilli() {
		t.Fatal("fixture error: the two incarnations must share a millisecond")
	}
	stale := map[int]time.Time{}
	for _, tier := range tierSequence {
		stale[tier] = oldStart.Add(tierFraction(duration, tier) + 10*time.Hour)
	}
	for name, write := range map[string]func(*Store) error{
		"SetWakeAbsolute": func(s *Store) error {
			return s.SetWakeAbsolute(context.Background(), caseID, ClockWorkaround, stale, 0, secs, oldStart)
		},
		"ShiftWake": func(s *Store) error {
			return s.ShiftWake(context.Background(), caseID, ClockWorkaround, secs, 0, secs, oldStart)
		},
	} {
		t.Run(name, func(t *testing.T) {
			store := miniredisStore(t)
			registerFenced(t, store, caseID, oldStart, duration)
			store.rdb.AddHook(&beforeWakeWrite{fn: func() { registerFenced(t, store, caseID, newStart, duration) }})

			if err := write(store); err != nil {
				t.Fatalf("write error = %v", err)
			}
			for _, tier := range tierSequence {
				if got, want := wakeScore(t, store, caseID, ClockWorkaround, tier), newStart.Add(tierFraction(duration, tier)).Truncate(time.Second); !got.Equal(want) {
					t.Errorf("%d%% wake = %v, want the replacement's own %v", tier, got, want)
				}
			}
		})
	}
}

// TestStore_RestoreAfterReplacement_DoesNotTouchTheReplacementsBaseline: a
// refused write puts its claimed baseline back only while the claim still owns
// its token. A replacement that cleared the token and stored its own baseline,
// equal by chance to the claimed one, keeps it.
func TestStore_RestoreAfterReplacement_DoesNotTouchTheReplacementsBaseline(t *testing.T) {
	store := miniredisStore(t)
	ctx := context.Background()
	const caseID = "case-1"
	oldStart := weekdayDaytime.Add(-13 * time.Hour)
	newStart := weekdayDaytime.Add(-time.Hour)
	secs := int64(3600)
	key := clockKey(caseID, ClockWorkaround)
	registerFenced(t, store, caseID, oldStart, 24*time.Hour)

	outcome, token, err := store.claimBaseline(ctx, key, 0, secs, oldStart)
	if err != nil || outcome != claimWon {
		t.Fatalf("claimBaseline() = (%v, %v)", outcome, err)
	}
	registerFenced(t, store, caseID, newStart, 24*time.Hour)
	if err := store.SetShiftedPauseSeconds(ctx, caseID, ClockWorkaround, secs); err != nil {
		t.Fatalf("SetShiftedPauseSeconds() error = %v", err)
	}

	store.restoreBaseline(ctx, key, token, 0, secs)

	if meta, _, _ := store.GetClock(ctx, caseID, ClockWorkaround); meta.ShiftedPauseSeconds != secs {
		t.Errorf("ShiftedPauseSeconds = %d, want %d: the replacement's own baseline", meta.ShiftedPauseSeconds, secs)
	}
}

// TestStore_StaleAbsoluteWrite_IsRejectedAfterANewerShift: a realignment
// claims 10h and stalls past its stamp, a resume applies 11h, and the delayed
// realignment must write nothing (it used to put every pending score and the
// applied marker back to 10h). A fresh realignment at 11h then goes through.
func TestStore_StaleAbsoluteWrite_IsRejectedAfterANewerShift(t *testing.T) {
	store := miniredisStore(t)
	ctx := context.Background()
	const caseID = "case-1"
	startedOn := weekdayDaytime.Add(-13 * time.Hour)
	duration := 24 * time.Hour
	ten, eleven := int64((10 * time.Hour).Seconds()), int64((11 * time.Hour).Seconds())
	key := clockKey(caseID, ClockWorkaround)
	registerFenced(t, store, caseID, startedOn, duration)
	store.rdb.AddHook(&beforeWakeWrite{fn: func() {
		if err := store.rdb.HSet(ctx, key, "claimHeldUntil", "1").Err(); err != nil {
			t.Errorf("HSet() error = %v", err)
		}
		if err := store.ShiftWake(ctx, caseID, ClockWorkaround, eleven, ten, eleven, startedOn); err != nil {
			t.Errorf("resume ShiftWake() error = %v", err)
		}
	}})

	older := map[int]time.Time{}
	newer := map[int]time.Time{}
	for _, tier := range tierSequence {
		older[tier] = startedOn.Add(tierFraction(duration, tier) + 10*time.Hour)
		newer[tier] = startedOn.Add(tierFraction(duration, tier) + 11*time.Hour)
	}
	if err := store.SetWakeAbsolute(ctx, caseID, ClockWorkaround, older, 0, ten, startedOn); !errors.Is(err, errBaselineMoved) {
		t.Fatalf("delayed SetWakeAbsolute() error = %v, want errBaselineMoved", err)
	}
	for _, tier := range tierSequence {
		if got := wakeScore(t, store, caseID, ClockWorkaround, tier); !got.Equal(newer[tier]) {
			t.Errorf("%d%% wake = %v, want %v (the resume's 11h, untouched)", tier, got, newer[tier])
		}
	}
	if meta, _, _ := store.GetClock(ctx, caseID, ClockWorkaround); meta.ShiftedPauseSeconds != eleven {
		t.Errorf("ShiftedPauseSeconds = %d, want %d", meta.ShiftedPauseSeconds, eleven)
	}

	// A repeat of the current write (equal baseline) and a fresh one both pass.
	fresh := map[int]time.Time{50: startedOn.Add(30 * time.Hour)}
	if err := store.SetWakeAbsolute(ctx, caseID, ClockWorkaround, fresh, eleven, eleven, startedOn); err != nil {
		t.Fatalf("fresh SetWakeAbsolute() error = %v", err)
	}
	if got := wakeScore(t, store, caseID, ClockWorkaround, 50); !got.Equal(fresh[50]) {
		t.Errorf("50%% wake = %v, want %v", got, fresh[50])
	}
}

// TestStore_LostReplyThenErrorReply_KeepsTheClaimedBaseline: the score write
// runs, its reply is lost at the connection, and go-redis's retry then gets an
// error reply from Redis. The final error says nothing about the first attempt,
// which applied the write, so the baseline must stay with the scores.
func TestStore_LostReplyThenErrorReply_KeepsTheClaimedBaseline(t *testing.T) {
	const caseID = "case-1"
	startedOn := weekdayDaytime.Add(-13 * time.Hour)
	duration := 24 * time.Hour
	pause := 10 * time.Hour
	secs := int64(pause.Seconds())
	absolute := map[int]time.Time{}
	for _, tier := range tierSequence {
		absolute[tier] = startedOn.Add(tierFraction(duration, tier) + pause)
	}
	for name, write := range map[string]func(*Store) error{
		"ShiftWake": func(s *Store) error {
			return s.ShiftWake(context.Background(), caseID, ClockWorkaround, secs, 0, secs, startedOn)
		},
		"SetWakeAbsolute": func(s *Store) error {
			return s.SetWakeAbsolute(context.Background(), caseID, ClockWorkaround, absolute, 0, secs, startedOn)
		},
	} {
		t.Run(name, func(t *testing.T) {
			mr := miniredis.RunT(t)
			hook := &lostReplyHook{
				onDrop:     func() { mr.SetError("ERR simulated failure") },
				afterError: func() { mr.SetError("") },
			}
			rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
			rdb.AddHook(hook)
			t.Cleanup(func() { _ = rdb.Close() })
			store := NewStore(rdb)
			ctx := context.Background()
			registerFenced(t, store, caseID, startedOn, duration)
			for _, sc := range []*redis.Script{claimBaselineScript, shiftWakeScript, setWakeAbsoluteScript, endClaimScript} {
				if err := sc.Load(ctx, rdb).Err(); err != nil {
					t.Fatalf("Script.Load() error = %v", err)
				}
			}
			hook.arm(wakeKey)

			err := write(store)
			var serverErr redis.Error
			if !errors.As(err, &serverErr) {
				t.Fatalf("write error = %v, want the Redis error reply of the retry", err)
			}
			for _, tier := range tierSequence {
				if got, want := wakeScore(t, store, caseID, ClockWorkaround, tier), startedOn.Add(tierFraction(duration, tier)+pause); !got.Equal(want) {
					t.Errorf("%d%% wake = %v, want %v (the first attempt applied)", tier, got, want)
				}
			}
			if meta, _, _ := store.GetClock(ctx, caseID, ClockWorkaround); meta.ShiftedPauseSeconds != secs {
				t.Errorf("ShiftedPauseSeconds = %d, want %d: the scores carry the pause, so the baseline must too", meta.ShiftedPauseSeconds, secs)
			}
		})
	}
}

// flakyRegistrationStore fails SetFence and/or SetClock on demand over a real
// Store, so a replacement can fail half way against an existing clock.
type flakyRegistrationStore struct {
	*Store
	failFence bool
	failClock bool
}

func (f *flakyRegistrationStore) SetFence(ctx context.Context, caseID, clockType string, incarnation time.Time) error {
	if f.failFence {
		return errors.New("set fence failed")
	}
	return f.Store.SetFence(ctx, caseID, clockType, incarnation)
}

func (f *flakyRegistrationStore) SetClock(ctx context.Context, caseID, clockType string, meta ClockMeta) error {
	if f.failClock {
		return errors.New("set clock failed")
	}
	return f.Store.SetClock(ctx, caseID, clockType, meta)
}

// TestReplacement_FenceWriteFails_LeavesThePreviousClockConsistent: an old
// incarnation exists with its hash, fence and wakes. A replacement whose fence
// write fails must replace nothing: with the hash replaced and the old fence
// left, every later resume or realignment for the new clock was refused by the
// old fence and nothing scheduled a repair. Both registration and reconcile.
func TestReplacement_FenceWriteFails_LeavesThePreviousClockConsistent(t *testing.T) {
	const caseID = "case-1"
	oldStart := weekdayDaytime.Add(-13 * time.Hour)
	newStart := weekdayDaytime.Add(-time.Hour)
	duration := 24 * time.Hour
	secs := int64((10 * time.Hour).Seconds())

	for name, replace := range map[string]func(*Engine){
		"reconcile": func(e *Engine) {
			ok := e.reconcileClock(context.Background(), activeSLAClock{
				CaseID: caseID, ClockType: ClockWorkaround, Priority: "LOW",
				StartedOn: timePtr(newStart), DurationSeconds: int64(duration.Seconds()),
			}, newStart)
			if ok {
				t.Error("reconcileClock() = true, want false so the repair pass retries it")
			}
		},
		"registration": func(e *Engine) {
			e.entity = &fakeEntityClockStatus{states: map[string]clockState{
				caseID + "|workaround": {Found: true, IsActive: true, Stage: "IN_PROGRESS", StartedOn: &newStart, DurationSeconds: int64(duration.Seconds())},
			}}
			e.RegisterClocks(context.Background(), caseID, "CATASTROPHIC", newStart, "CS0001", "WSO2-1", "Title", "CASE", "", "API Manager", "Team Nova")
		},
	} {
		t.Run(name, func(t *testing.T) {
			store := &flakyRegistrationStore{Store: miniredisStore(t), failFence: true}
			ctx := context.Background()
			registerFenced(t, store.Store, caseID, oldStart, duration)
			e := newTestEngine(store, &fakeChat{}, &fakePublisher{})

			replace(e)

			meta, _, _ := store.GetClock(ctx, caseID, ClockWorkaround)
			if !meta.StartedAt.Equal(oldStart) {
				t.Fatalf("clock StartedAt = %v, want the previous incarnation's %v: nothing may be replaced when the fence cannot be written", meta.StartedAt, oldStart)
			}
			if err := store.ShiftWake(ctx, caseID, ClockWorkaround, secs, 0, secs, oldStart); err != nil {
				t.Fatalf("ShiftWake() error = %v", err)
			}
			if got, want := wakeScore(t, store.Store, caseID, ClockWorkaround, 50), oldStart.Add(12*time.Hour+10*time.Hour); !got.Equal(want) {
				t.Errorf("50%% wake = %v, want %v: the previous clock must still accept its writes", got, want)
			}
		})
	}
}

// TestReplacement_ClockWriteFailsAfterTheFence_RetryRecovers: the reverse
// failure. The fence is the replacement's and the hash write fails; the
// retry (the next reconcile) completes the replacement and its writes apply.
func TestReplacement_ClockWriteFailsAfterTheFence_RetryRecovers(t *testing.T) {
	const caseID = "case-1"
	oldStart := weekdayDaytime.Add(-13 * time.Hour)
	newStart := weekdayDaytime.Add(-time.Hour)
	duration := 24 * time.Hour
	secs := int64((10 * time.Hour).Seconds())
	store := &flakyRegistrationStore{Store: miniredisStore(t), failClock: true}
	ctx := context.Background()
	registerFenced(t, store.Store, caseID, oldStart, duration)
	e := newTestEngine(store, &fakeChat{}, &fakePublisher{})
	clock := activeSLAClock{
		CaseID: caseID, ClockType: ClockWorkaround, Priority: "LOW",
		StartedOn: timePtr(newStart), DurationSeconds: int64(duration.Seconds()),
	}

	if e.reconcileClock(ctx, clock, newStart) {
		t.Fatal("reconcileClock() = true, want false while the clock write fails")
	}
	store.failClock = false
	if !e.reconcileClock(ctx, clock, newStart) {
		t.Fatal("retried reconcileClock() = false, want true")
	}
	if err := store.ShiftWake(ctx, caseID, ClockWorkaround, secs, 0, secs, newStart); err != nil {
		t.Fatalf("ShiftWake() for the replacement error = %v", err)
	}
	if got, want := wakeScore(t, store.Store, caseID, ClockWorkaround, 50), newStart.Add(12*time.Hour+10*time.Hour); !got.Equal(want) {
		t.Errorf("50%% wake = %v, want %v: the replacement's writes must apply", got, want)
	}
}
