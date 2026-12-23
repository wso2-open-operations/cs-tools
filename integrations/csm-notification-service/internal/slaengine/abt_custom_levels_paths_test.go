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
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/abtalerts"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/notifications"
)

// faultyLevelStore is levelStore with Redis failures on the reads and drops
// the checker does outside a lookup.
type faultyLevelStore struct {
	*levelStore
	failNotes     bool
	failDrop      bool
	failGetClock  string // clock key whose read in GetClocks fails
	dropAllCalled bool
}

func (s *faultyLevelStore) ABTLevelNotes(ctx context.Context) (map[string]string, error) {
	if s.failNotes {
		return nil, errors.New("redis down")
	}
	return s.levelStore.ABTLevelNotes(ctx)
}

func (s *faultyLevelStore) DropABTLevelNotes(ctx context.Context, incs []string) error {
	if len(incs) == 0 {
		s.dropAllCalled = true
	}
	if s.failDrop {
		return errors.New("redis down")
	}
	return s.levelStore.DropABTLevelNotes(ctx, incs)
}

func (s *faultyLevelStore) GetClocks(ctx context.Context, ids []string) []ClockRead {
	if s.failGetClock != "" {
		s.failRead[s.failGetClock] = true
	}
	return s.levelStore.GetClocks(ctx, ids)
}

func newFaultyLevelHarness(clocks map[string]ClockMeta) (*levelHarness, *faultyLevelStore) {
	h := newLevelHarness(clocks)
	fs := &faultyLevelStore{levelStore: h.store}
	h.checker.store = fs
	return h, fs
}

// abtCardsWithErrors answers SendABTCaseAlert with a set error per audience.
type abtCardsWithErrors struct {
	mu    sync.Mutex
	errs  map[string]error
	calls []fakeABTCard
}

func (f *abtCardsWithErrors) SendABTCaseAlert(_ context.Context, audience string, a notifications.ABTCaseAlert) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, fakeABTCard{audience, a})
	return f.errs[audience]
}

func TestParseABTLevelNote(t *testing.T) {
	for _, bad := range []string{"", "1800000000", "soon|30", "1800000000|30,x"} {
		if _, ok := parseABTLevelNote(bad); ok {
			t.Errorf("parseABTLevelNote(%q) ok, want refused", bad)
		}
	}
	n, ok := parseABTLevelNote("1800000000|")
	if !ok || n.done || len(n.levels) != 0 || !n.next.Equal(time.Unix(1_800_000_000, 0)) {
		t.Errorf("parseABTLevelNote(no levels) = %+v, %v", n, ok)
	}
	if n, ok := parseABTLevelNote("done|30,90"); !ok || !n.done || !slices.Equal(n.levels, []int{30, 90}) {
		t.Errorf("parseABTLevelNote(done) = %+v, %v", n, ok)
	}
}

// A malformed note is treated as no note: the clock is looked up.
func TestABTLevelChecker_MalformedNoteIsIgnored(t *testing.T) {
	meta := levelClock(9*time.Hour + 6*time.Minute)
	h := newLevelHarness(map[string]ClockMeta{"CASE-1|response": meta})
	h.store.notes[incOf("CASE-1|response", meta)] = "garbage"
	h.entity.statesBySLAID["sla-1"] = liveState(meta, 91)
	h.check(t)
	if n := len(h.cards.calls); n != 2 {
		t.Errorf("cards = %d, want 90%% to two spaces", n)
	}
}

// Redis failures outside a lookup are returned, and a clock whose read fails
// does not stop the others.
func TestABTLevelChecker_StoreFailures(t *testing.T) {
	ctx := context.Background()
	meta := levelClock(9*time.Hour + 6*time.Minute)

	t.Run("drop all notes", func(t *testing.T) {
		h, fs := newFaultyLevelHarness(map[string]ClockMeta{"CASE-1|response": meta})
		var none abtalerts.Store
		none.Replace(abtalerts.NewSet(nil))
		h.checker.rules = &none
		fs.failDrop = true
		if err := h.checker.Check(ctx, levelNow); err == nil || !fs.dropAllCalled {
			t.Errorf("Check = %v (drop all called %v), want the drop's error", err, fs.dropAllCalled)
		}
	})
	t.Run("list clocks", func(t *testing.T) {
		h, _ := newFaultyLevelHarness(map[string]ClockMeta{"CASE-1|response": meta})
		h.store.failListClockKeys = true
		if err := h.checker.Check(ctx, levelNow); err == nil {
			t.Error("a failed clock list was not reported")
		}
	})
	t.Run("read notes", func(t *testing.T) {
		h, fs := newFaultyLevelHarness(map[string]ClockMeta{"CASE-1|response": meta})
		fs.failNotes = true
		if err := h.checker.Check(ctx, levelNow); err == nil || len(h.entity.calls) != 0 {
			t.Errorf("Check = %v with %d lookups, want the error and no lookup", err, len(h.entity.calls))
		}
	})
	t.Run("one clock read", func(t *testing.T) {
		other := meta
		other.SLAID = "sla-2"
		h, fs := newFaultyLevelHarness(map[string]ClockMeta{"CASE-1|response": meta, "CASE-2|response": other})
		h.entity.statesBySLAID["sla-1"] = liveState(meta, 91)
		h.entity.statesBySLAID["sla-2"] = liveState(other, 91)
		fs.failGetClock = "CASE-1|response"
		err := h.checker.Check(ctx, levelNow)
		if err == nil || !strings.Contains(err.Error(), "CASE-1|response") {
			t.Errorf("Check = %v, want the failed clock named", err)
		}
		if got := h.entity.calls; !slices.Equal(got, []string{"CASE-2|response"}) {
			t.Errorf("lookups = %v, want the other clock still looked up", got)
		}
	})
	t.Run("drop gone notes", func(t *testing.T) {
		h, fs := newFaultyLevelHarness(map[string]ClockMeta{"CASE-1|response": meta})
		h.entity.statesBySLAID["sla-1"] = liveState(meta, 91)
		h.store.notes["CASE-GONE|response|1"] = "done|30"
		fs.failDrop = true
		if err := h.checker.Check(ctx, levelNow); err == nil {
			t.Error("a failed note drop was not reported")
		}
		if n := len(h.cards.calls); n != 2 {
			t.Errorf("cards = %d, want the live clock's cards before the drop", n)
		}
	})
}

// Clock keys that do not split, and clocks with no start, are passed over.
func TestABTLevelChecker_SkipsUnusableClocks(t *testing.T) {
	unstarted := levelClock(9*time.Hour + 6*time.Minute)
	unstarted.StartedAt = time.Time{}
	h := newLevelHarness(map[string]ClockMeta{
		"no-separator": levelClock(time.Hour), "CASE-1|": levelClock(time.Hour), "CASE-2|response": unstarted,
	})
	h.check(t)
	if len(h.entity.calls) != 0 || len(h.cards.calls) != 0 {
		t.Errorf("%d lookups, %d cards, want none", len(h.entity.calls), len(h.cards.calls))
	}
	for _, key := range []string{"", "|response", "CASE-1|"} {
		if _, _, ok := splitClockKey(key); ok {
			t.Errorf("splitClockKey(%q) ok, want refused", key)
		}
	}
}

// An engine wake at or before the clock's start gives no estimate: the clock
// stays most urgent and is looked up.
func TestABTLevelChecker_WakeBeforeStartIsNoEstimate(t *testing.T) {
	meta := levelClock(time.Hour) // a 24x7 response clock at 10%
	h := newLevelHarness(map[string]ClockMeta{"CASE-1|response": meta})
	h.store.wakes["CASE-1|response|100"] = float64(meta.StartedAt.Add(-time.Hour).Unix())
	h.entity.statesBySLAID["sla-1"] = liveState(meta, 10)
	h.check(t)
	if n := len(h.entity.calls); n != 1 {
		t.Errorf("lookups = %d, want 1: a bad wake must not skip the clock", n)
	}
}

// With no duration reported, the next lookup is the next run, and a level is
// still posted within the minimum slack.
func TestABTLevelChecker_NoDurationReported(t *testing.T) {
	meta := levelClock(9 * time.Hour)
	h := newLevelHarness(map[string]ClockMeta{"CASE-1|response": meta})
	st := liveState(meta, 25)
	st.DurationSeconds = 0
	h.entity.statesBySLAID["sla-1"] = st
	h.check(t)
	h.check(t)
	if n := len(h.entity.calls); n != 2 {
		t.Fatalf("lookups = %d, want 2: no duration gives no wait", n)
	}
	st = liveState(meta, 91)
	st.DurationSeconds = 0
	h.entity.statesBySLAID["sla-1"] = st
	h.check(t)
	if got, want := h.posted(), []string{audienceAt(levelSpace30, "90%"), audienceAt(levelSpace90, "90%")}; !slices.Equal(got, want) {
		t.Errorf("posted %v, want %v (30%% is past the 10-point slack)", got, want)
	}
}

// A legacy clock (no sla row id) that entity-service reports finished for
// this same incarnation is done, and is not asked about again.
func TestABTLevelChecker_LegacyClockFinishedForThisIncarnation(t *testing.T) {
	meta := levelClock(9*time.Hour + 6*time.Minute)
	meta.SLAID = ""
	h := newLevelHarness(map[string]ClockMeta{"CASE-1|response": meta})
	st := liveState(meta, 91)
	st.Stage = "ACHIEVED"
	h.entity.states["CASE-1|response"] = st
	h.check(t)
	if note := h.store.notes[incOf("CASE-1|response", meta)]; !strings.HasPrefix(note, "done") {
		t.Fatalf("note = %q, want done", note)
	}
	h.checkAt(t, levelNow.Add(time.Hour))
	if n := len(h.entity.calls); n != 1 || len(h.cards.calls) != 0 {
		t.Errorf("%d lookups, %d cards, want 1 lookup and no card", n, len(h.cards.calls))
	}
}

// A level another replica already claimed is not posted again.
func TestABTLevelChecker_LevelClaimedElsewhere(t *testing.T) {
	meta := levelClock(9*time.Hour + 6*time.Minute)
	h := newLevelHarness(map[string]ClockMeta{"CASE-1|response": meta})
	h.store.claims[abtLevelClaimKey("CASE-1", ClockResponse, 90, meta.StartedAt)] = true
	h.entity.statesBySLAID["sla-1"] = liveState(meta, 91)
	h.check(t)
	if got := h.posted(); got != nil {
		t.Errorf("posted %v, want none: 90%% was claimed, 30%% passed long ago", got)
	}
}

// One space failing, or removed mid-refresh, does not stop the card reaching
// the others; a clock with no case number shows its case id. A card that
// reached no space (one failed, the other was removed) is tried again next
// run; once a space gets it, it is not posted again.
func TestABTLevelChecker_PostOutcomes(t *testing.T) {
	meta := levelClock(9*time.Hour + 6*time.Minute)
	meta.CaseNumber = ""
	h := newLevelHarness(map[string]ClockMeta{"CASE-1|response": meta})
	h.entity.statesBySLAID["sla-1"] = liveState(meta, 91)
	cards := &abtCardsWithErrors{errs: map[string]error{
		abtalerts.AudienceFor(levelSpace30): notifications.ErrNoABTSpace,
		abtalerts.AudienceFor(levelSpace90): &apierror.Error{StatusCode: 500},
	}}
	h.checker.cards = cards
	h.check(t)
	if n := len(cards.calls); n != 2 {
		t.Fatalf("posts = %d, want both spaces tried", n)
	}
	for _, c := range cards.calls {
		if c.alert.CaseNumber != "CASE-1" {
			t.Errorf("case number = %q, want the case id when the clock has none", c.alert.CaseNumber)
		}
	}
	if note := h.store.notes[incOf("CASE-1|response", meta)]; strings.HasPrefix(note, "done") {
		t.Errorf("note = %q, want the clock asked again next run", note)
	}
	h.checkAt(t, levelNow.Add(5*time.Minute))
	if n := len(cards.calls); n != 4 {
		t.Fatalf("posts = %d after another run, want 4: no space got the card, so it is tried again", n)
	}
	cards.mu.Lock()
	cards.errs = map[string]error{}
	cards.mu.Unlock()
	h.checkAt(t, levelNow.Add(10*time.Minute))
	if n := len(cards.calls); n != 6 {
		t.Fatalf("posts = %d on the third run, want 6: tried again, and both spaces got it", n)
	}
	h.checkAt(t, levelNow.Add(15*time.Minute))
	if n := len(cards.calls); n != 6 {
		t.Errorf("posts = %d after the card was delivered, want 6: never posted twice", n)
	}
}

// Run checks on every tick until its context ends, and a failed check does
// not stop it.
func TestABTLevelChecker_Run(t *testing.T) {
	meta := levelClock(9*time.Hour + 6*time.Minute)
	h := newLevelHarness(map[string]ClockMeta{"CASE-1|response": meta})
	// Run checks at time.Now; a live state at 91% posts whenever it runs.
	h.entity.statesBySLAID["sla-1"] = liveState(meta, 91)
	h.checker.interval = 5 * time.Millisecond

	h.store.failListClockKeys = true
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	h.checker.Run(ctx)
	cancel()
	if len(h.cards.calls) != 0 {
		t.Fatalf("cards = %d while the clock list failed, want none", len(h.cards.calls))
	}

	h.store.failListClockKeys = false
	ctx, cancel = context.WithTimeout(context.Background(), 30*time.Millisecond)
	h.checker.Run(ctx)
	cancel()
	if n := len(h.cards.calls); n != 2 {
		t.Errorf("cards = %d after Run, want 90%% to two spaces, once", n)
	}
}

// The Redis calls report a Redis that cannot be reached, and WakeScores with
// no members makes no call at all.
func TestStore_ABTLevelsUnreachableRedis(t *testing.T) {
	rdb := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1", MaxRetries: -1, DialTimeout: 200 * time.Millisecond})
	defer func() { _ = rdb.Close() }()
	store := NewStore(rdb)
	ctx := context.Background()
	if err := store.DropABTLevelNotes(ctx, nil); err == nil {
		t.Error("DropABTLevelNotes(all) = nil against an unreachable Redis")
	}
	if got, err := store.WakeScores(ctx, nil); err != nil || len(got) != 0 {
		t.Errorf("WakeScores(none) = %v, %v, want empty and no call", got, err)
	}
	if _, err := store.WakeScores(ctx, []string{"CASE-1|response|100"}); err == nil {
		t.Error("WakeScores = nil error against an unreachable Redis")
	}
}

// The engine's ABT SLA card: a space that fails, or was removed mid-refresh,
// is logged and does not stop the card reaching the others.
func TestTick_SLABreach_ABTPostOutcomes(t *testing.T) {
	st := newFakeStore()
	chat := &fakeChat{spaces: map[string]bool{"Draco": true}}
	america := abtalerts.AudienceFor("https://chat.googleapis.com/v1/spaces/america")
	reports := abtalerts.AudienceFor("https://chat.googleapis.com/v1/spaces/reports")
	cards := &abtCardsWithErrors{errs: map[string]error{america: &apierror.Error{StatusCode: 403}}}
	e := newTestEngine(st, chat, &fakePublisher{})
	e.now = func() time.Time { return weekdayNoonIST }
	// america takes Draco's 50% case SLA cards; the removed space below
	// stands for one dropped between the refresh's two steps.
	var rules abtalerts.Store
	rules.Replace(abtalerts.NewSet([]abtalerts.Rule{
		{ID: "america", Teams: []string{"Draco"}, WebhookURL: "https://chat.googleapis.com/v1/spaces/america",
			Options: []abtalerts.Option{{Kind: "case_sla", SLALevels: []int{50}}}},
		{ID: "reports", Teams: []string{"Draco"}, WebhookURL: "https://chat.googleapis.com/v1/spaces/reports",
			Options: []abtalerts.Option{{Kind: "case_sla", SLALevels: []int{50}}}},
	}))
	cards.errs[reports] = notifications.ErrNoABTSpace
	withABTAlerts(t, e, &rules, cards)
	past := time.Now().Add(-time.Minute)
	e.entity = &fakeEntityClockStatus{states: map[string]clockState{
		"case-1|response": {Found: true, IsActive: true, Stage: "IN_PROGRESS", StartedOn: &past, BusinessElapsedPercent: 50},
	}}
	st.clocks["case-1|response"] = ClockMeta{CaseNumber: "CS0001", CaseType: "CASE", Team: "Draco",
		Priority: "HIGH", StartedAt: past}
	st.wake[wakeMember("case-1", "response", 50)] = past
	if err := e.Tick(context.Background(), time.Now()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	e.waitABTPosts()
	var got []string
	for _, c := range cards.calls {
		got = append(got, c.audience)
	}
	slices.Sort(got)
	if want := []string{america, reports}; !slices.Equal(got, want) {
		t.Errorf("ABT posts = %v, want both spaces tried once", got)
	}
}

// A clock whose read fails keeps its note: its incarnation is unknown that
// run, so the note must not be dropped as "not seen".
func TestABTLevelChecker_FailedClockReadKeepsItsNote(t *testing.T) {
	meta := levelClock(9*time.Hour + 6*time.Minute)
	h, fs := newFaultyLevelHarness(map[string]ClockMeta{"CASE-1|response": meta})
	inc := incOf("CASE-1|response", meta)
	h.store.notes[inc] = "done|30,90"
	fs.failGetClock = "CASE-1|response"
	if err := h.checker.Check(context.Background(), levelNow); err == nil {
		t.Fatal("the failed clock read was not reported")
	}
	if _, ok := h.store.notes[inc]; !ok {
		t.Error("the note of a clock whose read failed was dropped")
	}
}

// A note due a little after now (ticker jitter, under a tenth of the
// interval) counts as due this run rather than a whole run later.
func TestABTLevelChecker_NoteDueWithinSlackIsLookedUp(t *testing.T) {
	meta := levelClock(9*time.Hour + 6*time.Minute)
	h := newLevelHarness(map[string]ClockMeta{"CASE-1|response": meta})
	inc := incOf("CASE-1|response", meta)
	h.entity.statesBySLAID["sla-1"] = liveState(meta, 91)
	h.store.notes[inc] = abtLevelNote{next: levelNow.Add(time.Second), levels: []int{30, 90}}.String()
	h.check(t)
	if n := len(h.entity.calls); n != 1 {
		t.Errorf("lookups = %d, want 1: a note due 1s ahead is within the slack", n)
	}
	// Past the slack it waits for its time.
	h2 := newLevelHarness(map[string]ClockMeta{"CASE-1|response": meta})
	h2.entity.statesBySLAID["sla-1"] = liveState(meta, 91)
	h2.store.notes[inc] = abtLevelNote{next: levelNow.Add(time.Minute), levels: []int{30, 90}}.String()
	h2.check(t)
	if n := len(h2.entity.calls); n != 0 {
		t.Errorf("lookups = %d, want 0: a note due 1m ahead (interval 5m) is not due", n)
	}
}

// Check returns at most maxJoinedErrors errors in full, with the count.
func TestJoinCapped(t *testing.T) {
	var errs []error
	for i := range 10 {
		errs = append(errs, errors.New("e"+string(rune('0'+i))))
	}
	err := joinCapped(errs)
	if !strings.HasPrefix(err.Error(), "10 errors, the first 3:") ||
		strings.Contains(err.Error(), "e3") || !errors.Is(err, errs[0]) {
		t.Errorf("joinCapped = %q", err)
	}
	if got := joinCapped(errs[:2]); !errors.Is(got, errs[1]) || strings.Contains(got.Error(), "errors, the first") {
		t.Errorf("joinCapped(2) = %q, want both in full", got)
	}
	if joinCapped(nil) != nil {
		t.Error("joinCapped(nil) != nil")
	}
}
