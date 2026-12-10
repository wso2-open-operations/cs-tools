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
	"errors"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/events"
)

// An SME ladder re-reads the incident's closed watermark before each call, so
// a ladder no stop pass could reach (created after the close, its page gone
// before the stop's second pass, or its page expired) still stops when an
// assignment or a manual stop covers its alert.

// smeRaised is an SME engine with one ladder past its L1 card.
func smeRaised(t *testing.T, raisedAt time.Time) (*Engine, *memStore, *fakeChat, *fakeNotes) {
	t.Helper()
	smeChat, store, notes := &fakeChat{}, newMemStore(), &fakeNotes{}
	e := smeEngine(smeTieredReader(), store, notes, &fakeChat{}, smeChat, smeOn)
	p := handoff("Apollo", "asgardeo", "asgardeo", raisedAt)
	p.ChangedOn = raisedAt.Format(time.RFC3339Nano)
	raise(t, e, p)
	if len(smeChat.posted) != 1 {
		t.Fatalf("%d SME cards; want the L1", len(smeChat.posted))
	}
	return e, store, smeChat, notes
}

// Scenario: an assignment closed the incident's SME pages, but this ladder was
// created after both stop passes (the press read the watermark before it was
// written). Its next call finds the watermark and the ladder stops instead.
func TestSMEWatermark_LadderCreatedAfterTheCloseStopsBeforeItsNextCall(t *testing.T) {
	ctx := context.Background()
	e, store, smeChat, notes := smeRaised(t, testClock)
	// The close lands with no stop pass seeing this ladder.
	if _, err := store.CloseSMEPages(ctx, testIncidentID, testClock.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := e.Tick(ctx, testClock.Add(20*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if len(smeChat.posted) != 1 {
		t.Fatalf("%d SME cards; no call may follow the close", len(smeChat.posted))
	}
	if _, found, _ := store.Get(ctx, smeLadderKey(testIncidentID, "asgardeo")); found {
		t.Error("the SME ladder is still stored after its page was closed")
	}
	if got := notesWith(notes, string(cancelSMEClosed)); len(got) != 1 {
		t.Errorf("SME summaries naming the close = %v", got)
	}
}

// Scenario: the page expired (or a failed second pass lost it) before a
// manual stop, so the stop's listing does not find the ladder. The stop still
// writes the watermark, and the ladder stops at its next call.
func TestSMEWatermark_ManualStopReachesALadderWhosePageIsGone(t *testing.T) {
	ctx := context.Background()
	e, store, smeChat, _ := smeRaised(t, testClock)
	if err := store.CloseSMEPage(ctx, testIncidentID, "asgardeo"); err != nil { // the page expired
		t.Fatal(err)
	}
	handle(t, e, record(t, events.TypePagingStopRequested, events.PagingStopRequestedPayload{
		TargetType: events.StopTargetIncident, TargetID: testIncidentID, Reason: "SME not needed",
		RequestedBy: "Ana Perera", RequestedAt: testClock.Add(time.Minute).Format(time.RFC3339Nano)}))
	if _, found, _ := store.Get(ctx, smeLadderKey(testIncidentID, "asgardeo")); !found {
		t.Fatal("setup: the stop should not have found this ladder")
	}
	if err := e.Tick(ctx, testClock.Add(20*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if len(smeChat.posted) != 1 {
		t.Fatalf("%d SME cards; no call may follow the stop", len(smeChat.posted))
	}
	if _, found, _ := store.Get(ctx, smeLadderKey(testIncidentID, "asgardeo")); found {
		t.Error("the SME ladder is still stored after the stop")
	}
}

// A page raised after the watermark keeps ringing: the check covers only
// alerts the close or the stop answered.
func TestSMEWatermark_APageRaisedAfterTheCloseKeepsRinging(t *testing.T) {
	ctx := context.Background()
	e, store, smeChat, _ := smeRaised(t, testClock.Add(time.Minute))
	store.smeClosed = map[string]time.Time{testIncidentID: testClock}
	if err := e.Tick(ctx, testClock.Add(20*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if len(smeChat.posted) < 2 {
		t.Fatalf("%d SME cards; a page raised after the close must keep ringing", len(smeChat.posted))
	}
}

// A watermark that cannot be read places no call: the next tick tries again,
// rather than ringing past a close it could not see.
func TestSMEWatermark_UnreadableWatermarkHoldsTheCall(t *testing.T) {
	ctx := context.Background()
	e, store, smeChat, _ := smeRaised(t, testClock)
	store.smeClosedErr = errors.New("redis down")
	_ = e.Tick(ctx, testClock.Add(20*time.Minute))
	if len(smeChat.posted) != 1 {
		t.Fatalf("%d SME cards; no call while the watermark is unreadable", len(smeChat.posted))
	}
	store.smeClosedErr = nil
	if err := e.Tick(ctx, testClock.Add(21*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if len(smeChat.posted) < 2 {
		t.Fatalf("%d SME cards; the call must go once the watermark reads", len(smeChat.posted))
	}
}

// A card still owed for a call already placed posts even after the close: the
// watermark check holds back only calls not yet placed.
func TestSMEWatermark_OwedCardStillPosts(t *testing.T) {
	ctx := context.Background()
	e, store, smeChat, _ := smeRaised(t, testClock)
	key := smeLadderKey(testIncidentID, "asgardeo")
	st, found, _ := store.Get(ctx, key)
	if !found || len(st.Placed) < 2 {
		t.Fatal("setup: want an SME ladder with an L2")
	}
	// L2's call went out; only its card is owed.
	st.Placed[1] = true
	st.setCardPending(1, true)
	if err := store.Save(ctx, key, st); err != nil {
		t.Fatal(err)
	}
	store.smeClosed = map[string]time.Time{testIncidentID: testClock.Add(time.Second)}
	if err := e.Tick(ctx, testClock.Add(20*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if len(smeChat.posted) != 2 {
		t.Fatalf("%d SME cards; the owed L2 card must still post", len(smeChat.posted))
	}
}

// Scenario: a manual stop missed a ladder whose page was gone, then a newer
// press for the same team opened a new page before the old ladder's next
// call. The newer press must get its own ladder: reusing the covered one
// would have its next call stop it, leaving the new page open with nobody
// called.
func TestSMEWatermark_NewerPressReplacesACoveredLadder(t *testing.T) {
	ctx := context.Background()
	e, store, smeChat, notes := smeRaised(t, testClock)
	key := smeLadderKey(testIncidentID, "asgardeo")
	if err := store.CloseSMEPage(ctx, testIncidentID, "asgardeo"); err != nil { // the page expired
		t.Fatal(err)
	}
	handle(t, e, record(t, events.TypePagingStopRequested, events.PagingStopRequestedPayload{
		TargetType: events.StopTargetIncident, TargetID: testIncidentID, Reason: "SME not needed",
		RequestedBy: "Ana Perera", RequestedAt: testClock.Add(time.Minute).Format(time.RFC3339Nano)}))
	newer := testClock.Add(2 * time.Minute)
	p := handoff("Apollo", "asgardeo", "asgardeo", newer)
	p.ChangedOn = newer.Format(time.RFC3339Nano)
	raise(t, e, p)
	st, found, _ := store.Get(ctx, key)
	if !found || !st.Plan.Trigger.At.Equal(newer) {
		t.Fatalf("stored SME ladder found=%v at=%v; want the newer press's", found, st.Plan.Trigger.At)
	}
	if got := notesWith(notes, string(cancelSMEClosed)); len(got) != 1 {
		t.Errorf("SME summaries naming the close = %v; the covered ladder must be retired", got)
	}
	before := len(smeChat.posted)
	if err := e.Tick(ctx, newer.Add(20*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if len(smeChat.posted) <= before {
		t.Fatalf("%d SME cards; the newer press must keep ringing", len(smeChat.posted))
	}
	if got := notesWith(notes, string(cancelSMEClosed)); len(got) != 1 {
		t.Errorf("SME summaries naming the close = %v; the newer press's ladder must not be stopped", got)
	}
}
