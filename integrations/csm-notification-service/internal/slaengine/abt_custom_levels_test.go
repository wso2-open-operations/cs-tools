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
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/abtalerts"
)

// levelStore adds ClaimABTLevel to fakeStore. claims may be shared between
// two checkers to stand for a restart.
type levelStore struct {
	*fakeStore
	claims    map[string]bool
	failClaim bool
	reads     int
	// batches counts GetClocks calls; failRead fails those clocks' reads.
	batches   int
	failRead  map[string]bool
	notes     map[string]string
	wakes     map[string]float64
	failWakes bool
}

func (s *levelStore) ABTLevelNotes(context.Context) (map[string]string, error) {
	out := map[string]string{}
	for k, v := range s.notes {
		out[k] = v
	}
	return out, nil
}

func (s *levelStore) SetABTLevelNote(_ context.Context, inc, note string) error {
	s.notes[inc] = note
	return nil
}

func (s *levelStore) DropABTLevelNotes(_ context.Context, incs []string) error {
	if len(incs) == 0 {
		clear(s.notes)
	}
	for _, inc := range incs {
		delete(s.notes, inc)
	}
	return nil
}

func (s *levelStore) WakeScores(_ context.Context, members []string) (map[string]float64, error) {
	if s.failWakes {
		return nil, errors.New("redis down")
	}
	out := map[string]float64{}
	for _, m := range members {
		if sc, ok := s.wakes[m]; ok {
			out[m] = sc
		}
	}
	return out, nil
}

func (s *levelStore) GetClocks(ctx context.Context, ids []string) []ClockRead {
	s.batches++
	out := make([]ClockRead, len(ids))
	for i, id := range ids {
		s.reads++
		if s.failRead[id] {
			out[i].Err = errors.New("redis down")
			continue
		}
		caseID, clockType, _ := splitClockKey(id)
		out[i].Meta, out[i].Found, out[i].Err = s.fakeStore.GetClock(ctx, caseID, clockType)
	}
	return out
}

func (s *levelStore) ReleaseABTLevel(_ context.Context, caseID, clockType string, level int, startedAt time.Time) error {
	if s.failClaim {
		return errors.New("redis down")
	}
	delete(s.claims, abtLevelClaimKey(caseID, clockType, level, startedAt))
	return nil
}

func (s *levelStore) ClaimABTLevel(
	_ context.Context, caseID, clockType string, level int, startedAt time.Time,
) (bool, error) {
	if s.failClaim {
		return false, errors.New("redis down")
	}
	key := abtLevelClaimKey(caseID, clockType, level, startedAt)
	if s.claims[key] {
		return false, nil
	}
	s.claims[key] = true
	return true, nil
}

const (
	levelSpace90  = "https://chat.googleapis.com/v1/spaces/NINETY/messages?key=k&token=t"
	levelSpace30  = "https://chat.googleapis.com/v1/spaces/THIRTY/messages?key=k&token=t"
	levelSpaceStd = "https://chat.googleapis.com/v1/spaces/STANDARD/messages?key=k&token=t"
	levelReports  = "https://chat.googleapis.com/v1/spaces/REPORTS/messages?key=k&token=t"
)

// levelRules: Draco wants case SLA cards at 90% (S0-S2) in one space and at
// 30% and 90% in another; a third space takes only the engine's levels;
// security reports post at 60%.
func levelRules() *abtalerts.Store {
	var st abtalerts.Store
	st.Replace(abtalerts.NewSet([]abtalerts.Rule{
		{ID: "ninety", Teams: []string{"Draco"}, WebhookURL: levelSpace90,
			Options: []abtalerts.Option{{Kind: "case_sla", Severities: []string{"S0", "S1", "S2"}, SLALevels: []int{90, 100}}}},
		{ID: "thirty", Teams: []string{"Draco"}, WebhookURL: levelSpace30,
			Options: []abtalerts.Option{{Kind: "case_sla", SLALevels: []int{30, 90}}}},
		{ID: "standard", Teams: []string{"Draco", "Vega"}, WebhookURL: levelSpaceStd,
			Options: []abtalerts.Option{{Kind: "case_sla", SLALevels: []int{50, 75, 100}}}},
		{ID: "reports", Teams: []string{"Draco"}, WebhookURL: levelReports,
			Options: []abtalerts.Option{{Kind: "security_report_sla", SLALevels: []int{60}}}},
	}))
	return &st
}

var levelNow = time.Date(2026, 11, 18, 6, 0, 0, 0, time.UTC)

// levelClock is a 10-hour response clock on a Draco CRITICAL case, started
// startedAgo before levelNow.
func levelClock(startedAgo time.Duration) ClockMeta {
	return ClockMeta{CaseNumber: "CS0001", WSO2CaseID: "WSO2-1", CaseTitle: "Gateway down", CaseType: "CASE",
		Product: "API Manager", Team: "Draco", Priority: "CRITICAL", StartedAt: levelNow.Add(-startedAgo), SLAID: "sla-1"}
}

// liveState is entity-service's answer for meta at elapsed percent.
func liveState(meta ClockMeta, elapsed float64) clockState {
	started := meta.StartedAt
	return clockState{Found: true, ID: meta.SLAID, IsActive: true, Stage: "IN_PROGRESS", StartedOn: &started,
		BusinessElapsedPercent: elapsed, DurationSeconds: int64((10 * time.Hour).Seconds())}
}

type levelHarness struct {
	store   *levelStore
	entity  *fakeEntityClockStatus
	cards   *fakeABTCards
	checker *ABTLevelChecker
}

func newLevelHarness(clocks map[string]ClockMeta) *levelHarness {
	fs := newFakeStore()
	for k, m := range clocks {
		fs.clocks[k] = m
	}
	h := &levelHarness{
		store: &levelStore{
			fakeStore: fs, claims: map[string]bool{}, notes: map[string]string{}, wakes: map[string]float64{},
			failRead: map[string]bool{},
		},
		entity: &fakeEntityClockStatus{states: map[string]clockState{}, statesBySLAID: map[string]clockState{}},
		cards:  &fakeABTCards{},
	}
	h.checker = NewABTLevelChecker(h.store, h.entity, levelRules(), h.cards, fakeLinks{}, true, 5*time.Minute, 0)
	return h
}

func (h *levelHarness) check(t *testing.T) { t.Helper(); h.checkAt(t, levelNow) }

func (h *levelHarness) checkAt(t *testing.T, now time.Time) {
	t.Helper()
	if err := h.checker.Check(context.Background(), now); err != nil {
		t.Fatalf("Check: %v", err)
	}
}

func (h *levelHarness) posted() []string {
	h.cards.mu.Lock()
	defer h.cards.mu.Unlock()
	var out []string
	for _, c := range h.cards.calls {
		out = append(out, c.audience+" "+c.alert.Detail)
	}
	slices.Sort(out)
	return out
}

func audienceAt(url, detail string) string { return abtalerts.AudienceFor(url) + " " + detail }

// A clock that reaches 90% posts the 90% card to the spaces that picked 90,
// once: not again on the next run, nor after a restart.
func TestABTLevelChecker_PostsACustomLevelOnce(t *testing.T) {
	meta := levelClock(9*time.Hour + 6*time.Minute)
	h := newLevelHarness(map[string]ClockMeta{"CASE-1|response": meta})
	h.entity.statesBySLAID["sla-1"] = liveState(meta, 91)

	h.check(t)
	want := []string{audienceAt(levelSpace30, "90%"), audienceAt(levelSpace90, "90%")}
	if got := h.posted(); !slices.Equal(got, want) {
		t.Fatalf("posted %v, want %v (30%% passed long ago is claimed without a card)", got, want)
	}
	c := h.cards.calls[0].alert
	if c.Heading != "Response SLA at Risk" || c.CaseNumber != "CS0001" || c.Team != "Draco" || c.CaseLink == "" {
		t.Errorf("card = %+v, want the engine's ABT SLA card at 90%%", c)
	}

	h.check(t)
	if n := len(h.cards.calls); n != 2 {
		t.Errorf("second run posted again: %d cards", n)
	}
	if n := len(h.entity.calls); n != 1 {
		t.Errorf("second run asked entity-service again: %d lookups", n)
	}

	restarted := NewABTLevelChecker(h.store, h.entity, levelRules(), h.cards, fakeLinks{}, true, 5*time.Minute, 0)
	if err := restarted.Check(context.Background(), levelNow); err != nil {
		t.Fatal(err)
	}
	if n := len(h.cards.calls); n != 2 {
		t.Errorf("a restart posted again: %d cards", n)
	}
}

// Below the level nothing is claimed; the run after it is crossed posts.
func TestABTLevelChecker_WaitsForTheLevel(t *testing.T) {
	meta := levelClock(9 * time.Hour)
	h := newLevelHarness(map[string]ClockMeta{"CASE-1|response": meta})
	h.entity.statesBySLAID["sla-1"] = liveState(meta, 25)
	h.check(t)
	if got := h.posted(); got != nil {
		t.Fatalf("posted %v below every level", got)
	}
	h.entity.statesBySLAID["sla-1"] = liveState(meta, 31)
	// 25% of a 10-hour clock: 30% is at least 30 minutes away.
	h.checkAt(t, levelNow.Add(29*time.Minute))
	if n := len(h.entity.calls); n != 1 {
		t.Fatalf("lookups = %d before the clock could reach 30%%, want 1", n)
	}
	h.checkAt(t, levelNow.Add(31*time.Minute))
	if got, want := h.posted(), []string{audienceAt(levelSpace30, "30%")}; !slices.Equal(got, want) {
		t.Errorf("posted %v, want %v", got, want)
	}
}

// Once a clock's duration is known, a clock whose wall-clock time cannot
// have reached the lowest pending level is not looked up.
func TestABTLevelChecker_SkipsAClockThatCannotHaveReachedTheLevel(t *testing.T) {
	meta := levelClock(4 * time.Hour) // 40% of wall-clock time at most
	h := newLevelHarness(map[string]ClockMeta{"CASE-1|response": meta})
	h.entity.statesBySLAID["sla-1"] = liveState(meta, 32)
	h.check(t) // learns the duration, posts 30%
	if n := len(h.entity.calls); n != 1 {
		t.Fatalf("lookups = %d, want 1", n)
	}
	h.check(t) // only 90% is left; 40% of wall time cannot be 90%
	if n := len(h.entity.calls); n != 1 {
		t.Errorf("lookups = %d, want still 1: the clock cannot be at 90%%", n)
	}
}

// A level passed by more than the slack (the service was down, or the level
// was added late) is claimed without a card; so is one past 100%.
func TestABTLevelChecker_DoesNotPostAStaleLevel(t *testing.T) {
	for _, elapsed := range []float64{99, 120} {
		meta := levelClock(9*time.Hour + 54*time.Minute)
		h := newLevelHarness(map[string]ClockMeta{"CASE-1|response": meta})
		st := liveState(meta, elapsed)
		st.HasBreached = elapsed >= 100
		h.entity.statesBySLAID["sla-1"] = st
		h.check(t)
		want := []string{audienceAt(levelSpace30, "90%"), audienceAt(levelSpace90, "90%")}
		if elapsed >= 100 {
			want = nil
		}
		if got := h.posted(); !slices.Equal(got, want) {
			t.Errorf("at %v%%: posted %v, want %v", elapsed, got, want)
		}
		if len(h.store.claims) != 2 {
			t.Errorf("at %v%%: claims = %v, want 30 and 90 claimed", elapsed, h.store.claims)
		}
	}
}

// Clocks the checker never posts for are not looked up at all.
func TestABTLevelChecker_Skips(t *testing.T) {
	base := levelClock(9*time.Hour + 6*time.Minute)
	with := func(f func(*ClockMeta)) ClockMeta { m := base; f(&m); return m }
	tests := map[string]ClockMeta{
		"paused":            with(func(m *ClockMeta) { m.Paused = true }),
		"alerted to 100":    with(func(m *ClockMeta) { m.AlertedTier = 100 }),
		"an incident":       with(func(m *ClockMeta) { m.CaseType = CaseTypeIncident }),
		"a service request": with(func(m *ClockMeta) { m.CaseType = "SERVICE_REQUEST" }),
		"an engagement":     with(func(m *ClockMeta) { m.CaseType = "ENGAGEMENT" }),
	}
	for name, meta := range tests {
		h := newLevelHarness(map[string]ClockMeta{"CASE-1|response": meta})
		h.entity.statesBySLAID["sla-1"] = liveState(meta, 91)
		h.check(t)
		if len(h.entity.calls) != 0 || len(h.cards.calls) != 0 {
			t.Errorf("%s: %d lookups, %d cards, want none", name, len(h.entity.calls), len(h.cards.calls))
		}
	}
}

// entity-service's word on the clock wins: paused, finished, or another
// incarnation posts nothing and claims nothing.
func TestABTLevelChecker_TrustsEntityService(t *testing.T) {
	meta := levelClock(9*time.Hour + 6*time.Minute)
	other := meta.StartedAt.Add(-time.Hour)
	tests := map[string]func(*clockState){
		"paused":              func(s *clockState) { s.IsPaused = true },
		"achieved":            func(s *clockState) { s.Stage = "ACHIEVED" },
		"not found":           func(s *clockState) { s.Found = false },
		"another incarnation": func(s *clockState) { s.StartedOn = &other },
	}
	for name, change := range tests {
		h := newLevelHarness(map[string]ClockMeta{"CASE-1|response": meta})
		st := liveState(meta, 91)
		change(&st)
		h.entity.statesBySLAID["sla-1"] = st
		h.check(t)
		if len(h.cards.calls) != 0 || len(h.store.claims) != 0 {
			t.Errorf("%s: %d cards, claims %v, want none", name, len(h.cards.calls), h.store.claims)
		}
	}
}

// A severity change's new clock (another start) posts its levels afresh.
func TestABTLevelChecker_NewIncarnationStartsAfresh(t *testing.T) {
	meta := levelClock(9*time.Hour + 6*time.Minute)
	h := newLevelHarness(map[string]ClockMeta{"CASE-1|response": meta})
	h.entity.statesBySLAID["sla-1"] = liveState(meta, 91)
	h.check(t)
	revised := levelClock(9*time.Hour + 7*time.Minute)
	revised.SLAID = "sla-2"
	h.store.clocks["CASE-1|response"] = revised
	h.entity.statesBySLAID["sla-2"] = liveState(revised, 92)
	h.check(t)
	if n := len(h.cards.calls); n != 4 {
		t.Errorf("cards = %d, want 2 per incarnation", n)
	}
}

// A security report's clock uses the security report SLA option.
func TestABTLevelChecker_SecurityReport(t *testing.T) {
	meta := levelClock(6*time.Hour + 6*time.Minute)
	meta.CaseType = "SECURITY_REPORT_ANALYSIS"
	h := newLevelHarness(map[string]ClockMeta{"SR-1|resolution": meta})
	h.entity.statesBySLAID["sla-1"] = liveState(meta, 61)
	h.check(t)
	if got, want := h.posted(), []string{audienceAt(levelReports, "60%")}; !slices.Equal(got, want) {
		t.Fatalf("posted %v, want %v", got, want)
	}
	if c := h.cards.calls[0].alert; c.Heading != "Security Report · Resolution SLA at Risk" {
		t.Errorf("heading = %q", c.Heading)
	}
}

// SLA_EMAIL_SENDING_ENABLED=false sends no ABT SLA card, custom ones included.
func TestABTLevelChecker_OffWithSLAAlerts(t *testing.T) {
	meta := levelClock(9*time.Hour + 6*time.Minute)
	h := newLevelHarness(map[string]ClockMeta{"CASE-1|response": meta})
	h.entity.statesBySLAID["sla-1"] = liveState(meta, 91)
	h.checker.enabled = false
	h.check(t)
	if len(h.entity.calls) != 0 || len(h.cards.calls) != 0 {
		t.Errorf("%d lookups, %d cards, want none", len(h.entity.calls), len(h.cards.calls))
	}
}

// At most maxLookups clocks are looked up per run; the next run goes on from
// where it stopped, so every clock gets its turn.
func TestABTLevelChecker_LookupCap(t *testing.T) {
	a, b := levelClock(9*time.Hour+6*time.Minute), levelClock(9*time.Hour+6*time.Minute)
	a.SLAID, b.SLAID = "sla-a", "sla-b"
	h := newLevelHarness(map[string]ClockMeta{"CASE-A|response": a, "CASE-B|response": b})
	h.entity.statesBySLAID["sla-a"] = liveState(a, 25)
	h.entity.statesBySLAID["sla-b"] = liveState(b, 25)
	h.checker.maxLookups = 1
	h.check(t)
	h.check(t)
	if got := h.entity.calls; !slices.Equal(got, []string{"CASE-A|response", "CASE-B|response"}) {
		t.Errorf("lookups = %v, want A then B", got)
	}
}

// A failed lookup is left for the next run; a failed claim posts nothing.
func TestABTLevelChecker_Failures(t *testing.T) {
	meta := levelClock(9*time.Hour + 6*time.Minute)
	h := newLevelHarness(map[string]ClockMeta{"CASE-1|response": meta})
	h.entity.err = errors.New("entity down")
	h.check(t)
	h.entity.err = nil
	h.entity.statesBySLAID["sla-1"] = liveState(meta, 91)
	// A failed lookup waits a run, so it does not take the front of the next.
	h.checkAt(t, levelNow.Add(time.Minute))
	if n := len(h.entity.calls); n != 1 {
		t.Fatalf("lookups = %d within a run of the failure, want 1", n)
	}
	h.store.failClaim = true
	if err := h.checker.Check(context.Background(), levelNow.Add(5*time.Minute)); err == nil {
		t.Error("a failed claim was not reported")
	}
	if len(h.cards.calls) != 0 {
		t.Errorf("posted %d cards without a claim", len(h.cards.calls))
	}
	h.store.failClaim = false
	h.checkAt(t, levelNow.Add(5*time.Minute))
	if n := len(h.cards.calls); n != 2 {
		t.Errorf("cards = %d after Redis came back, want 2", n)
	}
}

// The real claim is once per (clock incarnation, level), with a TTL, and
// never collides with the engine's own tier claims. Needs a Redis (testStore).
func TestStore_ClaimABTLevel(t *testing.T) {
	store, closeStore := testStore(t)
	defer closeStore()
	ctx := context.Background()
	caseID := testCaseID(t)
	started := time.Now().Truncate(time.Second)
	later := started.Add(time.Hour)
	keys := []string{
		abtLevelClaimKey(caseID, ClockResponse, 90, started),
		abtLevelClaimKey(caseID, ClockResponse, 90, later),
		abtLevelClaimKey(caseID, ClockResponse, 30, started),
	}
	defer func() { _ = store.rdb.Del(ctx, keys...) }()

	for _, step := range []struct {
		level   int
		started time.Time
		want    bool
	}{{90, started, true}, {90, started, false}, {90, later, true}, {30, started, true}} {
		got, err := store.ClaimABTLevel(ctx, caseID, ClockResponse, step.level, step.started)
		if err != nil || got != step.want {
			t.Errorf("ClaimABTLevel(%d, %v) = (%v, %v), want %v", step.level, step.started, got, err, step.want)
		}
	}
	if ttl := store.rdb.TTL(ctx, keys[0]).Val(); ttl <= 0 || ttl > clockTTL {
		t.Errorf("claim TTL = %v, want up to %v", ttl, clockTTL)
	}
	if claimed, err := store.ClaimTier(ctx, caseID, ClockResponse, 90, started); err != nil || !claimed {
		t.Errorf("a custom level's claim blocked the engine's tier claim: (%v, %v)", claimed, err)
	}
	keys = append(keys, tierClaimKey(caseID, ClockResponse, 90, started))
	// A level given back (its card reached no space) can be claimed again;
	// the others stay claimed.
	if err := store.ReleaseABTLevel(ctx, caseID, ClockResponse, 90, started); err != nil {
		t.Fatalf("ReleaseABTLevel: %v", err)
	}
	if got, err := store.ClaimABTLevel(ctx, caseID, ClockResponse, 90, started); err != nil || !got {
		t.Errorf("claim after release = (%v, %v), want claimed again", got, err)
	}
	if got, _ := store.ClaimABTLevel(ctx, caseID, ClockResponse, 30, started); got {
		t.Error("another level was released too")
	}
}

// No space with a custom level: a run reads no clock at all.
func TestABTLevelChecker_IdleWithoutCustomLevels(t *testing.T) {
	meta := levelClock(9*time.Hour + 6*time.Minute)
	h := newLevelHarness(map[string]ClockMeta{"CASE-1|response": meta})
	var st abtalerts.Store
	st.Replace(abtalerts.NewSet([]abtalerts.Rule{{ID: "std", Teams: []string{"Draco"}, WebhookURL: levelSpaceStd,
		Options: []abtalerts.Option{{Kind: "case_sla", SLALevels: []int{50, 75, 100}}}}}))
	h.checker.rules = &st
	h.check(t)
	if h.store.reads != 0 || len(h.entity.calls) != 0 {
		t.Errorf("%d clock reads, %d lookups, want none", h.store.reads, len(h.entity.calls))
	}
}

// A clock entity-service reports finished is asked about once.
func TestABTLevelChecker_FinishedClockAskedOnce(t *testing.T) {
	for name, change := range map[string]func(*clockState){
		"achieved": func(s *clockState) { s.Stage = "ACHIEVED" },
	} {
		meta := levelClock(9*time.Hour + 6*time.Minute)
		h := newLevelHarness(map[string]ClockMeta{"CASE-1|response": meta})
		st := liveState(meta, 91)
		change(&st)
		h.entity.statesBySLAID["sla-1"] = st
		h.check(t)
		h.checkAt(t, levelNow.Add(time.Hour))
		if n := len(h.entity.calls); n != 1 {
			t.Errorf("%s: lookups = %d, want 1", name, n)
		}
	}
}

// A paused clock is asked about again after the back-off, not every run.
func TestABTLevelChecker_PausedClockBacksOff(t *testing.T) {
	meta := levelClock(9*time.Hour + 6*time.Minute)
	h := newLevelHarness(map[string]ClockMeta{"CASE-1|response": meta})
	st := liveState(meta, 91)
	st.IsPaused = true
	h.entity.statesBySLAID["sla-1"] = st
	h.check(t)
	h.checkAt(t, levelNow.Add(5*time.Minute))
	if n := len(h.entity.calls); n != 1 {
		t.Fatalf("lookups = %d within the back-off, want 1", n)
	}
	h.entity.statesBySLAID["sla-1"] = liveState(meta, 92)
	h.checkAt(t, levelNow.Add(16*time.Minute))
	if n := len(h.cards.calls); n != 2 {
		t.Errorf("cards = %d after the clock resumed, want 2 (90%% to two spaces)", n)
	}
}

// A paused short clock is asked again within its slack, not after the full
// three-run back-off: a 1-hour clock that resumes just after the lookup moves
// 25 points in three 5-minute runs, past 90%'s slack, and its card would be
// claimed without being posted.
func TestABTLevelChecker_PausedShortClockBacksOffWithinItsSlack(t *testing.T) {
	meta := levelClock(50 * time.Minute)
	h := newLevelHarness(map[string]ClockMeta{"CASE-1|response": meta})
	st := liveState(meta, 85)
	st.IsPaused = true
	st.DurationSeconds = int64(time.Hour.Seconds())
	h.entity.statesBySLAID["sla-1"] = st
	h.check(t)
	note, ok := parseABTLevelNote(h.store.notes[incOf("CASE-1|response", meta)])
	if !ok || note.done {
		t.Fatalf("note = %q, want a next lookup", h.store.notes[incOf("CASE-1|response", meta)])
	}
	if got, want := note.next.Sub(levelNow), 5*time.Minute; got > want {
		t.Errorf("next lookup in %v, want within %v (the slack less one run)", got, want)
	}
	// Resumed just after the lookup: one run later it is at 92%, inside the
	// slack, and 90% posts.
	resumed := liveState(meta, 92)
	resumed.DurationSeconds = st.DurationSeconds
	h.entity.statesBySLAID["sla-1"] = resumed
	h.checkAt(t, levelNow.Add(5*time.Minute))
	if n := len(h.cards.calls); n != 2 {
		t.Errorf("cards = %d after the clock resumed, want 2 (90%% to two spaces)", n)
	}
}

// Clocks that can never post do not hold up one that is about to: each is
// asked about once, so a short clock gets its turn within a few runs and
// posts on time.
func TestABTLevelChecker_StuckClocksDoNotStarveAShortOne(t *testing.T) {
	clocks := map[string]ClockMeta{}
	h := newLevelHarness(clocks)
	for _, id := range []string{"CASE-A", "CASE-B", "CASE-C", "CASE-D"} {
		m := levelClock(9*time.Hour + 6*time.Minute)
		m.SLAID = "sla-" + id
		h.store.clocks[id+"|response"] = m
		st := liveState(m, 91)
		st.Stage = "ACHIEVED"
		h.entity.statesBySLAID[m.SLAID] = st
	}
	short := levelClock(9*time.Hour + 6*time.Minute)
	short.SLAID = "sla-short"
	h.store.clocks["CASE-Z|response"] = short
	h.entity.statesBySLAID["sla-short"] = liveState(short, 91)
	h.checker.maxLookups = 2
	for run := range 3 {
		h.checkAt(t, levelNow.Add(time.Duration(run)*5*time.Minute))
	}
	if n := len(h.cards.calls); n != 2 {
		t.Fatalf("cards = %d after three runs, want the short clock's 90%% to two spaces", n)
	}
	before := len(h.entity.calls)
	h.checkAt(t, levelNow.Add(15*time.Minute))
	if n := len(h.entity.calls) - before; n != 0 {
		t.Errorf("a fourth run made %d lookups, want 0: every clock is handled", n)
	}
}

// A space that adds a lower level after a clock was looked up is not missed:
// the clock's note does not cover the new level, so it is looked up again.
func TestABTLevelChecker_LowerLevelAddedLater(t *testing.T) {
	meta := levelClock(time.Hour) // 10% of 10 hours
	h := newLevelHarness(map[string]ClockMeta{"CASE-1|response": meta})
	only := func(levels ...int) *abtalerts.Store {
		var st abtalerts.Store
		st.Replace(abtalerts.NewSet([]abtalerts.Rule{{ID: "a", Teams: []string{"Draco"}, WebhookURL: levelSpace30,
			Options: []abtalerts.Option{{Kind: "case_sla", SLALevels: levels}}}}))
		return &st
	}
	h.checker.rules = only(60)
	h.entity.statesBySLAID["sla-1"] = liveState(meta, 10)
	h.check(t) // note: not before 60% (5 hours away)
	h.checker.rules = only(20, 60)
	h.entity.statesBySLAID["sla-1"] = liveState(meta, 21)
	h.checkAt(t, levelNow.Add(66*time.Minute))
	if got, want := h.posted(), []string{audienceAt(levelSpace30, "20%")}; !slices.Equal(got, want) {
		t.Errorf("posted %v, want the new 20%% on time", got)
	}
}

// A never-looked-up 24x7 response clock is placed by the engine's 100% wake:
// one that cannot be at its level yet is not looked up; a business-day one,
// whose estimate could run behind, always is.
func TestABTLevelChecker_EstimateFromTheEngineWake(t *testing.T) {
	flat := levelClock(time.Hour) // 10% of 10 hours; 30% is 2 hours away
	biz := levelClock(time.Hour)
	biz.SLAID, biz.Schedule = "sla-biz", slaScheduleWSO2BusinessDays
	h := newLevelHarness(map[string]ClockMeta{"CASE-F|response": flat, "CASE-B|response": biz})
	due := float64(flat.StartedAt.Add(10 * time.Hour).Unix())
	h.store.wakes["CASE-F|response|100"] = due
	h.store.wakes["CASE-B|response|100"] = due
	h.entity.statesBySLAID["sla-1"] = liveState(flat, 10)
	h.entity.statesBySLAID["sla-biz"] = liveState(biz, 10)
	h.check(t)
	if got := h.entity.calls; !slices.Equal(got, []string{"CASE-B|response"}) {
		t.Errorf("lookups = %v, want only the business-day clock", got)
	}
}

// Never-looked-up clocks are taken most urgent first, not in key order.
func TestABTLevelChecker_MostUrgentFirst(t *testing.T) {
	slow, fast := levelClock(time.Hour), levelClock(time.Hour)
	slow.SLAID, fast.SLAID = "sla-slow", "sla-fast"
	// Resolution clocks are only ordered by the estimate, never skipped.
	h := newLevelHarness(map[string]ClockMeta{"CASE-A|resolution": slow, "CASE-Z|resolution": fast})
	h.store.wakes["CASE-A|resolution|100"] = float64(slow.StartedAt.Add(100 * time.Hour).Unix())
	h.store.wakes["CASE-Z|resolution|100"] = float64(fast.StartedAt.Add(2 * time.Hour).Unix())
	h.entity.statesBySLAID["sla-slow"] = liveState(slow, 1)
	h.entity.statesBySLAID["sla-fast"] = liveState(fast, 25)
	h.checker.maxLookups = 1
	h.check(t)
	if got := h.entity.calls; !slices.Equal(got, []string{"CASE-Z|resolution"}) {
		t.Errorf("lookups = %v, want the clock near its level first", got)
	}
}

// Notes live in the store, so a restarted checker does not ask again.
func TestABTLevelChecker_NotesSurviveARestart(t *testing.T) {
	meta := levelClock(9 * time.Hour)
	h := newLevelHarness(map[string]ClockMeta{"CASE-1|response": meta})
	h.entity.statesBySLAID["sla-1"] = liveState(meta, 25)
	h.check(t)
	restarted := NewABTLevelChecker(h.store, h.entity, levelRules(), h.cards, fakeLinks{}, true, 5*time.Minute, 0)
	if err := restarted.Check(context.Background(), levelNow.Add(5*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if n := len(h.entity.calls); n != 1 {
		t.Errorf("lookups = %d after a restart, want 1", n)
	}
}

// A run stops looking up once half its interval has gone on lookups, but
// always makes abtLevelMinLookups first; reading the clocks does not count.
func TestABTLevelChecker_RunTimeBudget(t *testing.T) {
	clocks := map[string]ClockMeta{}
	h := newLevelHarness(clocks)
	for i := range 12 {
		m := levelClock(9*time.Hour + 6*time.Minute)
		m.SLAID = fmt.Sprintf("sla-%02d", i)
		h.store.clocks[fmt.Sprintf("CASE-%02d|response", i)] = m
		h.entity.statesBySLAID[m.SLAID] = liveState(m, 25)
	}
	clock := levelNow
	// Each reading of the clock moves it 3 minutes: past the 2.5-minute budget
	// at the first check after the minimum.
	h.checker.now = func() time.Time { clock = clock.Add(3 * time.Minute); return clock }
	h.check(t)
	if n := len(h.entity.calls); n != abtLevelMinLookups {
		t.Errorf("lookups = %d, want the minimum %d once over budget", n, abtLevelMinLookups)
	}
}

// The notes and wake reads against a real Redis (testStore). Only this test's
// own fields and members are touched.
func TestStore_ABTLevelNotesAndWakeScores(t *testing.T) {
	store, closeStore := testStore(t)
	defer closeStore()
	ctx := context.Background()
	inc := testCaseID(t) + "|response|1"
	member := testCaseID(t) + "|response|100"
	defer func() {
		_ = store.DropABTLevelNotes(ctx, []string{inc})
		_ = store.RemoveWake(ctx, member)
	}()
	note := abtLevelNote{next: time.Unix(1_800_000_000, 0), levels: []int{30, 90}}.String()
	if err := store.SetABTLevelNote(ctx, inc, note); err != nil {
		t.Fatal(err)
	}
	notes, err := store.ABTLevelNotes(ctx)
	if err != nil || notes[inc] != note {
		t.Fatalf("notes[%s] = %q (%v), want %q", inc, notes[inc], err, note)
	}
	if got, ok := parseABTLevelNote(notes[inc]); !ok || !got.next.Equal(time.Unix(1_800_000_000, 0)) ||
		!slices.Equal(got.levels, []int{30, 90}) {
		t.Errorf("parsed note = %+v, %v", got, ok)
	}
	if err := store.AddWake(ctx, member, time.Unix(1_800_000_100, 0)); err != nil {
		t.Fatal(err)
	}
	scores, err := store.WakeScores(ctx, []string{member, member + "-missing"})
	if err != nil || scores[member] != 1_800_000_100 || len(scores) != 1 {
		t.Errorf("WakeScores = %v (%v), want only the one member", scores, err)
	}
	if err := store.DropABTLevelNotes(ctx, []string{inc}); err != nil {
		t.Fatal(err)
	}
	if notes, _ := store.ABTLevelNotes(ctx); notes[inc] != "" {
		t.Errorf("note still there after drop")
	}
}

// A clock with no sla row id of its own (from before ClockMeta.SLAID) is not
// done because entity-service reports another policy's row on the target as
// finished, and "not found" is asked again later, as verifyTierStillDue does.
func TestABTLevelChecker_LegacyClockIsNotEndedByAnotherRow(t *testing.T) {
	meta := levelClock(9*time.Hour + 6*time.Minute)
	meta.SLAID = ""
	h := newLevelHarness(map[string]ClockMeta{"CASE-1|response": meta})
	other := liveState(meta, 100)
	earlier := meta.StartedAt.Add(-2 * time.Hour)
	other.StartedOn, other.Stage = &earlier, "ACHIEVED"
	h.entity.states["CASE-1|response"] = other
	h.check(t)
	if note := h.store.notes[incOf("CASE-1|response", meta)]; strings.HasPrefix(note, "done") {
		t.Fatalf("note = %q: another row's finished stage ended this clock", note)
	}
	h.entity.states["CASE-1|response"] = liveState(meta, 91)
	h.checkAt(t, levelNow.Add(16*time.Minute))
	if n := len(h.cards.calls); n != 2 {
		t.Errorf("cards = %d once its own row answered, want 2", n)
	}

	h2 := newLevelHarness(map[string]ClockMeta{"CASE-2|response": meta})
	h2.check(t) // not found
	if note := h2.store.notes[incOf("CASE-2|response", meta)]; strings.HasPrefix(note, "done") {
		t.Errorf("note = %q: not found was taken as gone", note)
	}
}

// A 24x7 response clock whose estimate from the engine's wake says it has
// reached its level is looked up (and posts), not skipped.
func TestABTLevelChecker_EstimatePastIsLookedUp(t *testing.T) {
	meta := levelClock(9*time.Hour + 6*time.Minute)
	h := newLevelHarness(map[string]ClockMeta{"CASE-1|response": meta})
	h.store.wakes["CASE-1|response|100"] = float64(meta.StartedAt.Add(10 * time.Hour).Unix())
	h.entity.statesBySLAID["sla-1"] = liveState(meta, 91)
	h.check(t)
	if n := len(h.cards.calls); n != 2 {
		t.Errorf("cards = %d, want 90%% to two spaces", n)
	}
}

// Without the wake times every clock counts as most urgent and is still looked up.
func TestABTLevelChecker_WakeReadFailure(t *testing.T) {
	meta := levelClock(9*time.Hour + 6*time.Minute)
	h := newLevelHarness(map[string]ClockMeta{"CASE-1|response": meta})
	h.store.failWakes = true
	h.entity.statesBySLAID["sla-1"] = liveState(meta, 91)
	if err := h.checker.Check(context.Background(), levelNow); err == nil {
		t.Error("the failed wake read was not reported")
	}
	if n := len(h.cards.calls); n != 2 {
		t.Errorf("cards = %d, want 90%% to two spaces", n)
	}
}

// Notes go when their clock goes, and all of them when no space has a
// custom level any more.
func TestABTLevelChecker_NotesAreDropped(t *testing.T) {
	meta := levelClock(9 * time.Hour)
	h := newLevelHarness(map[string]ClockMeta{"CASE-1|response": meta})
	h.entity.statesBySLAID["sla-1"] = liveState(meta, 25)
	h.store.notes["CASE-GONE|response|1"] = "done|30"
	h.check(t)
	if _, ok := h.store.notes["CASE-GONE|response|1"]; ok {
		t.Error("a gone clock's note was kept")
	}
	if len(h.store.notes) != 1 {
		t.Fatalf("notes = %v, want the live clock's", h.store.notes)
	}
	var none abtalerts.Store
	none.Replace(abtalerts.NewSet(nil))
	h.checker.rules = &none
	h.check(t)
	if len(h.store.notes) != 0 {
		t.Errorf("notes = %v with no custom level saved, want none", h.store.notes)
	}
}

// A "done" note is stale once a space adds a level it does not cover.
func TestABTLevelChecker_DoneNoteGoesStaleOnANewLevel(t *testing.T) {
	meta := levelClock(9*time.Hour + 6*time.Minute)
	h := newLevelHarness(map[string]ClockMeta{"CASE-1|response": meta})
	h.store.notes[incOf("CASE-1|response", meta)] = "done|30"
	h.entity.statesBySLAID["sla-1"] = liveState(meta, 91)
	h.check(t) // levelRules wants 30 and 90: 90 is not covered
	if n := len(h.entity.calls); n != 1 {
		t.Errorf("lookups = %d, want 1: the note does not cover 90", n)
	}
}

func incOf(key string, meta ClockMeta) string {
	return key + "|" + strconv.FormatInt(meta.StartedAt.UnixNano(), 10)
}

// A clock's ABT for custom levels is the lookup's abtTeam when set, else the
// registered team, else a no-ABT space only when the lookup says noAbt (never
// over a registered team). A clock registered with no team is looked
// up whenever any space picks a custom level, since only the lookup names its
// ABT; an unknown answer posts nothing.
func TestABTLevelChecker_NoABTSpace(t *testing.T) {
	var st abtalerts.Store
	st.Replace(abtalerts.NewSet([]abtalerts.Rule{
		{ID: "draco", Teams: []string{"Draco"}, WebhookURL: levelSpace30,
			Options: []abtalerts.Option{{Kind: "case_sla", SLALevels: []int{90}}}},
		{ID: "noabt", NoABT: true, WebhookURL: levelSpace90,
			Options: []abtalerts.Option{{Kind: "case_sla", SLALevels: []int{90}}}},
	}))
	noTeam := levelClock(9*time.Hour + 6*time.Minute)
	noTeam.Team = ""
	draco := levelClock(9*time.Hour + 6*time.Minute)
	tests := []struct {
		name     string
		meta     ClockMeta
		abtTeam  string
		noABT    bool
		want     []string
		wantTeam string
	}{
		{"no team, lookup says no ABT", noTeam, "", true, []string{audienceAt(levelSpace90, "90%")}, ""},
		{"no team, lookup names Draco", noTeam, "Draco", false, []string{audienceAt(levelSpace30, "90%")}, "Draco"},
		{"no team, lookup answers unknown", noTeam, "", false, nil, ""},
		{"Draco, lookup answers unknown: registered team", draco, "", false, []string{audienceAt(levelSpace30, "90%")}, "Draco"},
		{"Draco, lookup names Draco", draco, "Draco", false, []string{audienceAt(levelSpace30, "90%")}, "Draco"},
		{"Draco, lookup says no ABT: registered team wins", draco, "", true, []string{audienceAt(levelSpace30, "90%")}, "Draco"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newLevelHarness(map[string]ClockMeta{"CASE-1|response": tt.meta})
			h.checker.rules = &st
			state := liveState(tt.meta, 91)
			state.ABTTeam, state.NoABT = tt.abtTeam, tt.noABT
			h.entity.statesBySLAID["sla-1"] = state
			h.check(t)
			if len(h.entity.calls) != 1 {
				t.Errorf("%d lookups, want 1", len(h.entity.calls))
			}
			if got := h.posted(); !slices.Equal(got, tt.want) {
				t.Errorf("posted %v, want %v", got, tt.want)
			}
			for _, c := range h.cards.calls {
				if c.alert.Team != tt.wantTeam {
					t.Errorf("card team = %q, want %q", c.alert.Team, tt.wantTeam)
				}
			}
		})
	}

	// A clock with no team, under rules with no custom level a no-team clock
	// could reach, is still looked up (any team's level counts), and posts
	// nothing when the lookup answers unknown.
	h := newLevelHarness(map[string]ClockMeta{"CASE-1|response": noTeam})
	h.entity.statesBySLAID["sla-1"] = liveState(noTeam, 91)
	h.check(t)
	if len(h.cards.calls) != 0 {
		t.Errorf("unknown team under Draco-only rules: %d cards, want none", len(h.cards.calls))
	}
	// Asked again only after the backoff, not every run.
	h.check(t)
	if n := len(h.entity.calls); n != 1 {
		t.Errorf("unknown team asked %d times in two runs, want 1 (backoff)", n)
	}
}

// A clock registered with one ABT whose lookup names another (the account
// moved) posts the custom level to the looked-up ABT's spaces only, as
// sendBreachAlert's 50/75/100 cards do, whether or not the registered ABT
// picks that level too. A clock whose own team picks no custom level is still
// looked up, since only the lookup names its ABT, and with none wanted is
// asked again only after the backoff.
func TestABTLevelChecker_TeamMovedAfterRegistration(t *testing.T) {
	const orion90 = "https://chat.googleapis.com/v1/spaces/ORION/messages?key=k&token=t"
	orion := abtalerts.Rule{ID: "orion", Teams: []string{"Orion"}, WebhookURL: orion90,
		Options: []abtalerts.Option{{Kind: "case_sla", SLALevels: []int{90}}}}
	dracoStd := abtalerts.Rule{ID: "draco-std", Teams: []string{"Draco"}, WebhookURL: levelSpaceStd,
		Options: []abtalerts.Option{{Kind: "case_sla", SLALevels: []int{50, 75, 100}}}}
	draco90 := abtalerts.Rule{ID: "draco-90", Teams: []string{"Draco"}, WebhookURL: levelSpace90,
		Options: []abtalerts.Option{{Kind: "case_sla", SLALevels: []int{90}}}}
	draco := levelClock(9*time.Hour + 6*time.Minute)
	tests := []struct {
		name    string
		rules   []abtalerts.Rule
		abtTeam string
		lookups int
		want    []string
	}{
		{"Draco picks no custom level, lookup names Orion", []abtalerts.Rule{dracoStd, orion}, "Orion", 1,
			[]string{audienceAt(orion90, "90%")}},
		{"Draco picks 90 too, lookup names Orion", []abtalerts.Rule{draco90, orion}, "Orion", 1,
			[]string{audienceAt(orion90, "90%")}},
		{"lookup names Draco, only Orion picks 90", []abtalerts.Rule{dracoStd, orion}, "Draco", 1, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var st abtalerts.Store
			st.Replace(abtalerts.NewSet(tt.rules))
			h := newLevelHarness(map[string]ClockMeta{"CASE-1|response": draco})
			h.checker.rules = &st
			state := liveState(draco, 91)
			state.ABTTeam = tt.abtTeam
			h.entity.statesBySLAID["sla-1"] = state
			h.check(t)
			if got := h.posted(); !slices.Equal(got, tt.want) {
				t.Errorf("posted %v, want %v", got, tt.want)
			}
			for _, c := range h.cards.calls {
				if c.alert.Team != tt.abtTeam {
					t.Errorf("card team = %q, want %q", c.alert.Team, tt.abtTeam)
				}
			}
			// The next run asks again only after the backoff (none wanted) or
			// not at all (done).
			h.check(t)
			if n := len(h.entity.calls); n != tt.lookups {
				t.Errorf("%d lookups in two runs, want %d", n, tt.lookups)
			}
		})
	}
}

// A clock whose ABT's levels are all behind it is not done while another
// ABT's level is still ahead: at that level it is asked again, so a level its
// ABT picks later, or a move to the other ABT, still posts.
func TestABTLevelChecker_NotDoneWhileAnotherABTLevelIsAhead(t *testing.T) {
	const orionURL = "https://chat.googleapis.com/v1/spaces/ORION/messages?key=k&token=t"
	const draco90URL = "https://chat.googleapis.com/v1/spaces/DRACO90/messages?key=k&token=t"
	orion := func(levels ...int) abtalerts.Rule {
		return abtalerts.Rule{ID: "orion", Teams: []string{"Orion"}, WebhookURL: orionURL,
			Options: []abtalerts.Option{{Kind: "case_sla", SLALevels: levels}}}
	}
	draco90 := abtalerts.Rule{ID: "draco-90", Teams: []string{"Draco"}, WebhookURL: draco90URL,
		Options: []abtalerts.Option{{Kind: "case_sla", SLALevels: []int{90}}}}
	tests := []struct {
		name      string
		later     []abtalerts.Rule // the spaces once the clock passed 30%
		laterTeam string           // the lookup's abtTeam at 91%
		want      []string
	}{
		{"its ABT picks 90 later", []abtalerts.Rule{orion(30, 90), draco90}, "Orion",
			[]string{audienceAt(orionURL, "30%"), audienceAt(orionURL, "90%")}},
		{"the case moves to the ABT that picked 90", []abtalerts.Rule{orion(30), draco90}, "Draco",
			[]string{audienceAt(draco90URL, "90%"), audienceAt(orionURL, "30%")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			meta := levelClock(3*time.Hour + 6*time.Minute) // 31% of 10 hours
			meta.Team = "Orion"
			var st abtalerts.Store
			st.Replace(abtalerts.NewSet([]abtalerts.Rule{orion(30), draco90}))
			h := newLevelHarness(map[string]ClockMeta{"CASE-1|response": meta})
			h.checker.rules = &st
			at31 := liveState(meta, 31)
			at31.ABTTeam = "Orion"
			h.entity.statesBySLAID["sla-1"] = at31
			h.check(t)
			if got := h.posted(); !slices.Equal(got, []string{audienceAt(orionURL, "30%")}) {
				t.Fatalf("at 31%% posted %v, want Orion's 30%% only", got)
			}
			if note := h.store.notes[incOf("CASE-1|response", meta)]; strings.HasPrefix(note, "done") {
				t.Fatalf("note = %q: Draco's 90%% is still ahead, so the clock is not done", note)
			}
			// Before 90% nothing is asked.
			h.checkAt(t, levelNow.Add(time.Hour))
			if n := len(h.entity.calls); n != 1 {
				t.Errorf("%d lookups before 90%%, want 1", n)
			}
			st.Replace(abtalerts.NewSet(tt.later))
			at91 := liveState(meta, 91)
			at91.ABTTeam = tt.laterTeam
			h.entity.statesBySLAID["sla-1"] = at91
			h.checkAt(t, levelNow.Add(6*time.Hour))
			want := slices.Sorted(slices.Values(tt.want))
			if got := h.posted(); !slices.Equal(got, want) {
				t.Errorf("posted %v, want %v", got, want)
			}
			if note := h.store.notes[incOf("CASE-1|response", meta)]; !strings.HasPrefix(note, "done") {
				t.Errorf("note = %q, want done once every level is behind the clock", note)
			}
		})
	}
}

// A run reads every clock in one batched call, not one read per clock; a
// clock whose read fails keeps its notes and is reported, and the others
// carry on.
func TestABTLevelChecker_ReadsClocksInOneBatch(t *testing.T) {
	a, b, c := levelClock(9*time.Hour+6*time.Minute), levelClock(9*time.Hour+6*time.Minute), levelClock(9*time.Hour)
	a.SLAID, b.SLAID, c.SLAID = "sla-a", "sla-b", "sla-c"
	h := newLevelHarness(map[string]ClockMeta{"CASE-A|response": a, "CASE-B|response": b, "CASE-C|response": c})
	h.store.fakeStore.clocks["malformed"] = ClockMeta{} // no "|": never read
	h.entity.statesBySLAID["sla-a"] = liveState(a, 25)
	h.entity.statesBySLAID["sla-b"] = liveState(b, 25)
	h.entity.statesBySLAID["sla-c"] = liveState(c, 25)
	h.store.failRead["CASE-C|response"] = true
	cNote := "CASE-C|response|" + strconv.FormatInt(c.StartedAt.UnixNano(), 10)
	h.store.notes[cNote] = "done|30"
	h.store.notes["CASE-C|response|1"] = "done|30" // an older incarnation's: kept too
	h.store.notes["CASE-GONE|response|1"] = "done|30"

	err := h.checker.Check(context.Background(), levelNow)
	if err == nil || !strings.Contains(err.Error(), "CASE-C|response") {
		t.Errorf("Check() error = %v, want CASE-C's failed read", err)
	}
	if h.store.batches != 1 || h.store.reads != 3 {
		t.Errorf("%d batched reads of %d clocks, want 1 of 3", h.store.batches, h.store.reads)
	}
	calls := slices.Clone(h.entity.calls)
	slices.Sort(calls)
	if !slices.Equal(calls, []string{"CASE-A|response", "CASE-B|response"}) {
		t.Errorf("lookups = %v, want A and B only", calls)
	}
	for _, inc := range []string{cNote, "CASE-C|response|1"} {
		if _, ok := h.store.notes[inc]; !ok {
			t.Errorf("note %s of a clock whose read failed was dropped", inc)
		}
	}
	if _, ok := h.store.notes["CASE-GONE|response|1"]; ok {
		t.Error("a gone clock's note was kept")
	}
}
