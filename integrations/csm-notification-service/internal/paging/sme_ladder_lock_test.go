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

package paging

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/events"
)

// A newer press replaces a stored SME ladder that a close covers, and the
// old ladder can be in the middle of its own stop (a tick found the close)
// at that moment. The old ladder's key, and its wake members, are the new
// one's too, so the two are serialised by the SME ladder lock: a stop works
// only on the ladder it read, and the replacement waits for the stop.

// hookStore runs afterSave once, after the first Save that match accepts.
type hookStore struct {
	*memStore
	match     func(key string, st LadderState) bool
	afterSave func()
}

func (h *hookStore) Save(ctx context.Context, key string, st LadderState) error {
	if err := h.memStore.Save(ctx, key, st); err != nil {
		return err
	}
	if h.afterSave != nil && h.match(key, st) {
		run := h.afterSave
		h.afterSave = nil
		run()
	}
	return nil
}

// noLockWait makes a busy SME ladder lock fail at once, so a test can run the
// two sides of a race one after the other.
func noLockWait(t *testing.T) {
	t.Helper()
	wait := smeLadderLockWait
	smeLadderLockWait = 0
	t.Cleanup(func() { smeLadderLockWait = wait })
}

// newerPress is the same SME team pressed again at, after the first one.
func newerPress(at time.Time) events.IncidentSpecialOpsAlertPayload {
	p := handoff("Apollo", "asgardeo", "asgardeo", at)
	p.ChangedOn = at.Format(time.RFC3339Nano)
	return p
}

// Scenario (CodeRabbit, PR 3751): a tick is stopping the covered ladder when
// the newer press arrives. The stop has saved the ladder as cancelled and is
// still to remove its calls and delete it. The press must not store its
// ladder in between, or the stop's removal and delete would take the new
// ladder's calls and state, and its page would stay open with nobody called.
func TestSMELadderLock_PressDuringAStopDoesNotLoseTheNewLadder(t *testing.T) {
	noLockWait(t)
	ctx := context.Background()
	e, mem, smeChat, _ := smeRaised(t, testClock)
	key := smeLadderKey(testIncidentID, "asgardeo")
	if _, err := mem.CloseSMEPages(ctx, testIncidentID, testClock.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	newer := testClock.Add(2 * time.Minute)
	var pressErr error
	pressed := false
	e.store = &hookStore{
		memStore: mem,
		match:    func(k string, st LadderState) bool { return k == key && st.Cancelled != nil },
		afterSave: func() {
			pressed = true
			p := newerPress(newer)
			pressErr = e.HandleSpecialOpsAlert(ctx, p.IncidentID, p)
		},
	}
	if err := e.Tick(ctx, testClock.Add(20*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if !pressed {
		t.Fatal("the tick never stopped the covered ladder")
	}
	if pressErr != nil {
		// The press waited for the stop and gave up; Kafka delivers it again.
		raise(t, e, newerPress(newer))
	}
	st, found, _ := mem.Get(ctx, key)
	if !found || !st.Plan.Trigger.At.Equal(newer) {
		t.Fatalf("stored SME ladder found=%v at=%v; want the newer press's", found, st.Plan.Trigger.At)
	}
	if st.Cancelled != nil {
		t.Fatalf("the newer press's ladder is cancelled (%s)", st.CancelReason)
	}
	if len(pendingMembers(key, st)) > 0 {
		if _, ok := mem.wakes[wakeMember(key, 1)]; !ok {
			t.Fatalf("the newer press's next call has no wake entry; wakes=%v", mem.wakes)
		}
	}
	before := len(smeChat.posted)
	if err := e.Tick(ctx, newer.Add(20*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if len(smeChat.posted) <= before {
		t.Fatalf("%d SME cards; the newer press must keep ringing", len(smeChat.posted))
	}
}

// Scenario: a stop holding a copy read before the newer press replaced the
// ladder finds the newer ladder under the key. It leaves it alone: no save,
// no removed calls, no delete, no summary.
func TestSMELadderLock_StopOfAReplacedLadderLeavesTheNewOneAlone(t *testing.T) {
	ctx := context.Background()
	e, mem, _, notes := smeRaised(t, testClock)
	key := smeLadderKey(testIncidentID, "asgardeo")
	old, _, _ := mem.Get(ctx, key)
	if _, err := mem.CloseSMEPages(ctx, testIncidentID, testClock.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	newer := testClock.Add(2 * time.Minute)
	raise(t, e, newerPress(newer)) // retires the old ladder, stores its own
	cur, _, _ := mem.Get(ctx, key)
	if !cur.Plan.Trigger.At.Equal(newer) {
		t.Fatalf("setup: stored ladder at %v; want the newer press's", cur.Plan.Trigger.At)
	}
	wakes := len(mem.wakes)
	summaries := len(notesWith(notes, string(cancelSMEClosed)))

	if err := e.stopLadder(ctx, key, old, cancelSMEClosed); err != nil {
		t.Fatal(err)
	}
	after, found, _ := mem.Get(ctx, key)
	if !found || !after.Plan.Trigger.At.Equal(newer) || after.Cancelled != nil {
		t.Fatalf("after the stale stop: found=%v at=%v cancelled=%v; the newer ladder must be untouched",
			found, after.Plan.Trigger.At, after.Cancelled != nil)
	}
	if len(mem.wakes) != wakes {
		t.Errorf("wake entries %d -> %d; the stale stop removed the newer ladder's calls", wakes, len(mem.wakes))
	}
	if got := len(notesWith(notes, string(cancelSMEClosed))); got != summaries {
		t.Errorf("summaries naming the close %d -> %d; the stale stop wrote one", summaries, got)
	}
}

// Scenario: the ladder's last call has been recorded and the tick is writing
// its summary when a newer press replaces it. The tick's delete must not take
// the newer ladder.
func TestSMELadderLock_FinishedLadderDeleteKeepsAReplacement(t *testing.T) {
	ctx := context.Background()
	e, mem, _, _ := smeRaised(t, testClock)
	key := smeLadderKey(testIncidentID, "asgardeo")
	newer := testClock.Add(2 * time.Minute)
	var replacement LadderState
	e.store = &hookStore{
		memStore: mem,
		match:    func(k string, st LadderState) bool { return k == key && st.Cancelled == nil && st.AllSettled() },
		afterSave: func() {
			replacement = mem.states[key]
			replacement.Plan.Trigger.At = newer
			replacement.Placed = make([]bool, len(replacement.Plan.Calls))
			replacement.Failed = nil
			mem.states[key] = replacement
		},
	}
	if err := e.Tick(ctx, testClock.Add(6*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if replacement.Plan.Trigger.At.IsZero() {
		t.Fatal("the ladder never finished")
	}
	st, found, _ := mem.Get(ctx, key)
	if !found || !st.Plan.Trigger.At.Equal(newer) {
		t.Fatalf("stored SME ladder found=%v at=%v; the finished ladder's delete took its replacement", found, st.Plan.Trigger.At)
	}
}

// Scenario: the tick finds a covered ladder while another replica holds its
// lock. The tick does not stop it this time: the ladder and its next call
// stay, and the next tick stops it once the lock is free.
func TestSMELadderLock_TickLeavesALockedLadderForTheNextTick(t *testing.T) {
	ctx := context.Background()
	e, mem, smeChat, notes := smeRaised(t, testClock)
	key := smeLadderKey(testIncidentID, "asgardeo")
	if _, err := mem.CloseSMEPages(ctx, testIncidentID, testClock.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if ok, _ := mem.LockLadder(ctx, key, "other-replica", time.Minute); !ok {
		t.Fatal("setup: could not take the lock")
	}
	if err := e.Tick(ctx, testClock.Add(20*time.Minute)); err == nil {
		t.Fatal("the tick stopped a ladder another replica holds")
	}
	st, found, _ := mem.Get(ctx, key)
	if !found || st.Cancelled != nil {
		t.Fatalf("found=%v cancelled=%v; the locked ladder must be left as it was", found, found && st.Cancelled != nil)
	}
	if len(smeChat.posted) != 1 {
		t.Fatalf("%d SME cards; a covered ladder must not call", len(smeChat.posted))
	}
	if err := mem.UnlockLadder(ctx, key, "other-replica"); err != nil {
		t.Fatal(err)
	}
	if err := e.Tick(ctx, testClock.Add(21*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, found, _ := mem.Get(ctx, key); found {
		t.Error("the ladder is still stored once the lock was free")
	}
	if got := notesWith(notes, string(cancelSMEClosed)); len(got) != 1 {
		t.Errorf("summaries naming the close = %v; want one", got)
	}
}

// Scenario: the lock was left by a replica that died mid-stop. A newer press
// waits for it to lapse and then replaces the covered ladder.
func TestSMELadderLock_PressWaitsOutALockLeftByADeadReplica(t *testing.T) {
	wait, poll := smeLadderLockWait, smeLadderLockPoll
	smeLadderLockWait, smeLadderLockPoll = 2*time.Second, 5*time.Millisecond
	t.Cleanup(func() { smeLadderLockWait, smeLadderLockPoll = wait, poll })
	ctx := context.Background()
	e, mem, _, _ := smeRaised(t, testClock)
	key := smeLadderKey(testIncidentID, "asgardeo")
	if _, err := mem.CloseSMEPages(ctx, testIncidentID, testClock.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if ok, _ := mem.LockLadder(ctx, key, "dead-replica", 50*time.Millisecond); !ok {
		t.Fatal("setup: could not take the lock")
	}
	newer := testClock.Add(2 * time.Minute)
	raise(t, e, newerPress(newer))
	st, found, _ := mem.Get(ctx, key)
	if !found || !st.Plan.Trigger.At.Equal(newer) {
		t.Fatalf("stored SME ladder found=%v at=%v; want the newer press's", found, st.Plan.Trigger.At)
	}
}

// Scenario: a press whose ladder lock stays busy past the wait fails, so
// Kafka delivers it again, and its page is released so that redelivery is
// not taken for a duplicate.
func TestSMELadderLock_PressGivesUpOnALockThatStaysBusy(t *testing.T) {
	noLockWait(t)
	ctx := context.Background()
	e, mem, _, _ := smeRaised(t, testClock)
	key := smeLadderKey(testIncidentID, "asgardeo")
	if _, err := mem.CloseSMEPages(ctx, testIncidentID, testClock.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if ok, _ := mem.LockLadder(ctx, key, "other-replica", time.Minute); !ok {
		t.Fatal("setup: could not take the lock")
	}
	newer := testClock.Add(2 * time.Minute)
	p := newerPress(newer)
	if err := e.HandleSpecialOpsAlert(ctx, p.IncidentID, p); err == nil {
		t.Fatal("the press succeeded while the ladder's lock was held")
	}
	if err := mem.UnlockLadder(ctx, key, "other-replica"); err != nil {
		t.Fatal(err)
	}
	raise(t, e, p)
	st, _, _ := mem.Get(ctx, key)
	if !st.Plan.Trigger.At.Equal(newer) {
		t.Fatalf("stored SME ladder at %v; the redelivered press must store its own", st.Plan.Trigger.At)
	}
}

// The Redis side: the lock is one key, taken by one holder at a time, freed
// only by its own token, and lapses after its ttl; the conditional delete
// removes the state only while it is still what the caller saved.
func TestStore_LadderLockAndConditionalDelete(t *testing.T) {
	ctx := context.Background()
	mr := miniredis.RunT(t)
	s := NewStore(redis.NewClient(&redis.Options{Addr: mr.Addr()}))
	key := smeLadderKey(testIncidentID, "asgardeo")

	if ok, err := s.LockLadder(ctx, key, "a", time.Minute); err != nil || !ok {
		t.Fatalf("first lock ok=%v err=%v", ok, err)
	}
	if ok, _ := s.LockLadder(ctx, key, "b", time.Minute); ok {
		t.Fatal("a second holder took a held lock")
	}
	if err := s.UnlockLadder(ctx, key, "b"); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.LockLadder(ctx, key, "b", time.Minute); ok {
		t.Fatal("another holder's token freed the lock")
	}
	mr.FastForward(2 * time.Minute)
	if ok, _ := s.LockLadder(ctx, key, "b", time.Minute); !ok {
		t.Fatal("the lock did not lapse after its ttl")
	}
	if err := s.UnlockLadder(ctx, key, "b"); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.LockLadder(ctx, key, "c", time.Minute); !ok {
		t.Fatal("the holder's own unlock did not free the lock")
	}
	if mr.Exists(s.stateKey(key)) {
		t.Fatal("the lock lives under the ladder's own state key")
	}

	saved := LadderState{Plan: Plan{Trigger: Trigger{IncidentID: testIncidentID, At: testClock}}, Placed: []bool{true}}
	if err := s.Save(ctx, key, saved); err != nil {
		t.Fatal(err)
	}
	other := saved
	other.Plan.Trigger.At = testClock.Add(time.Minute)
	if deleted, err := s.DeleteIfUnchanged(ctx, key, other); err != nil || deleted {
		t.Fatalf("delete of another ladder deleted=%v err=%v; want kept", deleted, err)
	}
	if _, found, _ := s.Get(ctx, key); !found {
		t.Fatal("the conditional delete removed a ladder it did not save")
	}
	if deleted, err := s.DeleteIfUnchanged(ctx, key, saved); err != nil || !deleted {
		t.Fatalf("delete of the saved ladder deleted=%v err=%v; want deleted", deleted, err)
	}
	if _, found, _ := s.Get(ctx, key); found {
		t.Fatal("the saved ladder is still stored")
	}
	if deleted, err := s.DeleteIfUnchanged(ctx, key, saved); err != nil || deleted {
		t.Fatalf("delete of a missing ladder deleted=%v err=%v", deleted, err)
	}
}
