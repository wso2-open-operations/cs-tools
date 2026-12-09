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
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/notifications"
)

type fakePush struct {
	sent []notifications.PushEvent
	// failures is how many sends fail (with err) before they succeed.
	failures int
	err      error
}

func (f *fakePush) SendPushEvent(_ context.Context, ev notifications.PushEvent) error {
	if f.failures > 0 {
		f.failures--
		return f.err
	}
	f.sent = append(f.sent, ev)
	return nil
}

// overlapRota is the 12:00-15:00 IST overlap: Apollo has an L1 in both TZ1
// and TZ2, and one L2 and L3.
func overlapRota() *stubScheduleReader {
	return &stubScheduleReader{
		onDuty: []onDutyAssignment{
			held("a-l1-tz2", "apollo", "SRE_TZ2_L1", ""),
			held("a-l1-tz1", "apollo", "SRE_TZ1_L1", ""),
			held("a-l2", "apollo", "SRE_TZ1", "L2"),
			held("a-l3", "apollo", "SRE_TZ1", "L3"),
			held("r-l1", "artemis", "SRE_TZ1_L1", ""),
		},
		members: leads(),
	}
}

// pushEngine is a chat-only SRE engine over rota with a push sender.
func pushEngine(rota *stubScheduleReader, push *fakePush, store *memStore, now *time.Time) *Engine {
	e := ladderEngine(LadderSRE, &fakeChat{}, store)
	e.resolver = sreResolver(rota)
	e.pushes = push
	e.pushSending = RungPushSending{Enabled: true}
	e.clock = func() time.Time { return *now }
	return e
}

func pushTargets(evs []notifications.PushEvent) [][]string {
	out := make([][]string, 0, len(evs))
	for _, ev := range evs {
		out = append(out, ev.Target.Users)
	}
	return out
}

// tickAt moves the clock to at and ticks, as the ticker would.
func tickAt(t *testing.T, e *Engine, now *time.Time, at time.Time) {
	t.Helper()
	*now = at
	if err := e.Tick(context.Background(), at); err != nil {
		t.Fatal(err)
	}
}

// One push per rung when it opens -- L1 at once, L2 at +5m, L3 at +10m -- and
// the L1 push reaches both zones' L1 in the overlap, where the call reaches one.
func TestRungPush_EachRungWhenItOpensToEveryTierHolder(t *testing.T) {
	ctx := context.Background()
	push, store, now := &fakePush{}, newMemStore(), testClock
	e := pushEngine(overlapRota(), push, store, &now)
	if err := e.Handle(ctx, created(t, "Apollo", "HIGH")); err != nil {
		t.Fatal(err)
	}

	tickAt(t, e, &now, testClock)
	want := [][]string{{"a-l1-tz1@example.com", "a-l1-tz2@example.com"}}
	if got := pushTargets(push.sent); !reflect.DeepEqual(got, want) {
		t.Fatalf("at once: pushes %v; want %v", got, want)
	}
	tickAt(t, e, &now, testClock.Add(4*time.Minute))
	if len(push.sent) != 1 {
		t.Fatalf("L2 pushed before its rung opened: %v", pushTargets(push.sent))
	}
	tickAt(t, e, &now, testClock.Add(5*time.Minute))
	tickAt(t, e, &now, testClock.Add(10*time.Minute))
	want = append(want, []string{"a-l2@example.com"}, []string{"a-l3@example.com"})
	if got := pushTargets(push.sent); !reflect.DeepEqual(got, want) {
		t.Fatalf("pushes %v; want %v", got, want)
	}

	first, later := push.sent[0], push.sent[1]
	if first.Source != "csm" || first.Context.IncidentID != testIncidentID {
		t.Errorf("source/incident = %q/%q", first.Source, first.Context.IncidentID)
	}
	if first.Context.Title != "New incident · HIGH" || !strings.HasPrefix(first.Context.Body, "INC0099001 · ") {
		t.Errorf("L1 push = %q / %q", first.Context.Title, first.Context.Body)
	}
	if later.Context.Title != "Incident still unassigned · HIGH" || !strings.HasSuffix(later.Context.Body, "Escalated to L2 Support") {
		t.Errorf("L2 push = %q / %q", later.Context.Title, later.Context.Body)
	}
}

// An assignment stops the pushes with the calls.
func TestRungPush_AssignmentStopsThePushes(t *testing.T) {
	ctx := context.Background()
	push, store, now := &fakePush{}, newMemStore(), testClock
	e := pushEngine(overlapRota(), push, store, &now)
	if err := e.Handle(ctx, created(t, "Apollo", "HIGH")); err != nil {
		t.Fatal(err)
	}
	tickAt(t, e, &now, testClock)
	if err := e.Handle(ctx, assigned(t)); err != nil {
		t.Fatal(err)
	}
	tickAt(t, e, &now, testClock.Add(10*time.Minute))
	if len(push.sent) != 1 {
		t.Errorf("pushes after the assignment: %v; want only the L1 push", pushTargets(push.sent))
	}
}

// A redelivered incident and a repeated tick push once.
func TestRungPush_RedeliveryAndDoubleTicksPushOnce(t *testing.T) {
	ctx := context.Background()
	push, store, now := &fakePush{}, newMemStore(), testClock
	e := pushEngine(overlapRota(), push, store, &now)
	for range 2 {
		if err := e.Handle(ctx, created(t, "Apollo", "HIGH")); err != nil {
			t.Fatal(err)
		}
	}
	tickAt(t, e, &now, testClock)
	tickAt(t, e, &now, testClock)
	if len(push.sent) != 1 {
		t.Errorf("pushes %v; want one", pushTargets(push.sent))
	}
}

// A transient failure retries on the next tick; a permanent one gives up, and
// the ladder still settles.
func TestRungPush_RetriesTransientGivesUpPermanent(t *testing.T) {
	ctx := context.Background()
	push, store, now := &fakePush{failures: 1, err: &apierror.Error{StatusCode: http.StatusServiceUnavailable}}, newMemStore(), testClock
	e := pushEngine(overlapRota(), push, store, &now)
	if err := e.Handle(ctx, created(t, "Apollo", "HIGH")); err != nil {
		t.Fatal(err)
	}
	_ = e.Tick(ctx, testClock)
	if len(push.sent) != 0 {
		t.Fatal("the failed push was recorded as sent")
	}
	tickAt(t, e, &now, testClock.Add(time.Minute))
	if len(push.sent) != 1 {
		t.Fatalf("pushes %v; want the L1 push retried", pushTargets(push.sent))
	}

	push.failures, push.err = 2, &apierror.Error{StatusCode: http.StatusBadRequest}
	tickAt(t, e, &now, testClock.Add(5*time.Minute))
	st, _, _ := store.Get(ctx, testIncidentID)
	if !st.pushDone(1) {
		t.Error("a permanently rejected push was not given up on")
	}
}

// PUSH_SENDING_ENABLED off: nothing is sent, and the rungs still settle.
func TestRungPush_SendingDisabledSendsNothing(t *testing.T) {
	ctx := context.Background()
	push, store, now := &fakePush{}, newMemStore(), testClock
	e := pushEngine(overlapRota(), push, store, &now)
	e.pushSending.Enabled = false
	if err := e.Handle(ctx, created(t, "Apollo", "HIGH")); err != nil {
		t.Fatal(err)
	}
	tickAt(t, e, &now, testClock)
	if len(push.sent) != 0 {
		t.Errorf("sent %v with sending disabled", pushTargets(push.sent))
	}
	if st, _, _ := store.Get(ctx, testIncidentID); !st.pushDone(0) {
		t.Error("the L1 push was not settled")
	}
}

// No push sender, no pushes: the ladder is the calls alone.
func TestRungPush_OffWithoutASender(t *testing.T) {
	ctx := context.Background()
	store, now := newMemStore(), testClock
	e := pushEngine(overlapRota(), &fakePush{}, store, &now)
	e.pushes = nil
	if err := e.Handle(ctx, created(t, "Apollo", "HIGH")); err != nil {
		t.Fatal(err)
	}
	if st, _, _ := store.Get(ctx, testIncidentID); len(st.Plan.Pushes) != 0 {
		t.Errorf("planned %d pushes with no sender", len(st.Plan.Pushes))
	}
}

// Only SRE incidents: never the CRE ladder, nor a case on the SRE ladder.
func TestRungPush_OnlySREIncidents(t *testing.T) {
	now := testClock
	e := pushEngine(overlapRota(), &fakePush{}, newMemStore(), &now)
	if !e.rungPushesOn(Trigger{}) {
		t.Error("an SRE incident gets no push")
	}
	if e.rungPushesOn(Trigger{Record: RecordCase}) {
		t.Error("a case on the SRE ladder gets a push")
	}
	e.cfg.Kind = LadderCRE
	if e.rungPushesOn(Trigger{}) {
		t.Error("the CRE ladder pushes")
	}
}

// TierHolders is every holder of the rung's tier, the one Resolve calls
// first; nobody for a rung with no tier.
func TestTierHolders_EveryHolderPickFirst(t *testing.T) {
	r := sreResolver(overlapRota())
	rc := RoutingContext{AssignedCRETeam: "Apollo", Ladder: LadderSRE, At: testClock}
	got, err := r.TierHolders(context.Background(), Level0, rc)
	if err != nil || len(got) != 2 {
		t.Fatalf("L1 holders = %v, %v; want both zones' L1", emails(got), err)
	}
	if pick := resolveSRE(t, r, Level0, "Apollo"); len(pick) != 1 || pick[0] != got[0].Email {
		t.Errorf("the call's pick %v is not the first holder %v", pick, emails(got))
	}
	if got, _ := r.TierHolders(context.Background(), Level3, rc); len(got) != 0 {
		t.Errorf("L4 holders = %v; want nobody", emails(got))
	}
}

// A rung's push goes to whoever holds its tier when the rung opens, as the
// rung's call does: across a handover, the incoming L2 and not the one who
// has gone off.
func TestRungPush_TierHoldersWhenTheRungOpens(t *testing.T) {
	ctx := context.Background()
	push, store, now := &fakePush{}, newMemStore(), testClock
	e := pushEngine(overlapRota(), push, store, &now)
	e.resolver = NewTeamScheduleResolver(handoverReader{
		stubScheduleReader: overlapRota(),
		handover:           testClock.Add(5 * time.Minute),
		after: []onDutyAssignment{
			held("a-l1-tz2", "apollo", "SRE_TZ2_L1", ""),
			held("a-l2-new", "apollo", "SRE_TZ2", "L2"),
			held("a-l3", "apollo", "SRE_TZ2", "L3"),
		},
	}, sreTeams, nil)
	if err := e.Handle(ctx, created(t, "Apollo", "HIGH")); err != nil {
		t.Fatal(err)
	}
	tickAt(t, e, &now, testClock)
	tickAt(t, e, &now, testClock.Add(5*time.Minute))
	if len(push.sent) != 2 {
		t.Fatalf("pushes %v; want the L1 and L2 pushes", pushTargets(push.sent))
	}
	if got := push.sent[1].Target.Users; !reflect.DeepEqual(got, []string{"a-l2-new@example.com"}) {
		t.Errorf("L2 push to %v; want only the incoming L2", got)
	}
}

// A plan with pushes but no calls is as long as its last push, so the stale
// check does not drop it while a push is still due.
func TestPlan_LastScheduledCountsPushes(t *testing.T) {
	last := testClock.Add(10 * time.Minute)
	p := Plan{Pushes: []PlannedPush{{Level: Level0, At: testClock}, {Level: Level2, At: last}}}
	if got := p.lastScheduled(); !got.Equal(last) {
		t.Errorf("lastScheduled = %v; want the last push, %v", got, last)
	}
	if got := (Plan{}).lastScheduled(); !got.IsZero() {
		t.Errorf("empty plan lastScheduled = %v; want zero", got)
	}
}
