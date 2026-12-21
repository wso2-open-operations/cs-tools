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

package slaengine

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/businessdays"
)

// End-to-end scenarios for a clock whose wake schedule is stale when
// entity-service already reports a completed pause: the real Engine on the
// real Store (the Lua scripts, on miniredis), a controllable clock and a fake
// entity-service. Every expected instant is computed here from the fixture
// (start + fraction of the duration + the pause total), never read back from
// the engine.

// e2eEntity is entity-service for one clock. hook runs once, on the hookAt-th
// GetClockState call, after that call's answer has been computed and before it
// is returned: the window between a read and the write that follows it.
type e2eEntity struct {
	clockType string
	state     clockState
	calls     int
	hookAt    int
	hook      func()
}

func (f *e2eEntity) GetClockState(_ context.Context, _, clockType, slaID string) (clockState, error) {
	f.calls++
	if clockType != f.clockType || (slaID != "" && slaID != f.state.ID) {
		return clockState{Found: false}, nil
	}
	answer := f.state
	if f.hook != nil && f.calls == f.hookAt {
		h := f.hook
		f.hook = nil
		h()
	}
	return answer, nil
}

type e2eAlert struct {
	tier string
	at   time.Time
}

type e2eHarness struct {
	t         *testing.T
	store     *Store
	engine    *Engine
	entity    *e2eEntity
	chat      *fakeChat
	clk       time.Time
	start     time.Time
	duration  time.Duration
	clockType string
	pub       *fakePublisher
	alerted   int
}

const e2eCase = "case-1"

// e2eStart is a Wednesday morning UTC.
var e2eStart = time.Date(2026, time.October, 14, 5, 30, 0, 0, time.UTC)

func newE2EHarness(t *testing.T, clockType, schedule string, start time.Time, duration time.Duration) *e2eHarness {
	t.Helper()
	old := resumeShiftBusyDelay
	resumeShiftBusyDelay = time.Millisecond
	t.Cleanup(func() { resumeShiftBusyDelay = old })

	h := &e2eHarness{t: t, store: miniredisStore(t), chat: &fakeChat{}, pub: &fakePublisher{}, clk: start, start: start, duration: duration, clockType: clockType}
	h.entity = &e2eEntity{clockType: clockType, state: clockState{
		Found: true, ID: "row-1", IsActive: true, Stage: "IN_PROGRESS",
		StartedOn: &start, DurationSeconds: int64(duration.Seconds()), Schedule: schedule,
	}}
	h.engine = &Engine{store: h.store, pub: h.pub, chat: h.chat, links: fakeLinks{}, slaEmailSendingEnabled: true,
		entity: h.entity, now: func() time.Time { return h.clk }}
	return h
}

func (h *e2eHarness) register() {
	h.t.Helper()
	h.engine.RegisterClocks(context.Background(), e2eCase, "HIGH", h.start, "CS0001", "W-1", "Fictional case", "CASE", "", "Fictional product", "Team Nova")
	meta, found, err := h.store.GetClock(context.Background(), e2eCase, h.clockType)
	if err != nil || !found {
		h.t.Fatalf("clock not registered: found=%v err=%v", found, err)
	}
	if meta.SLAID != "row-1" {
		h.t.Fatalf("registered SLAID = %q, want row-1", meta.SLAID)
	}
	h.entity.calls = 0
}

// tickAt moves the clock to at and ticks, returning the alerts that went out.
func (h *e2eHarness) tickAt(at time.Time) []e2eAlert {
	h.t.Helper()
	h.clk = at
	before := len(h.chat.calls)
	if err := h.engine.Tick(context.Background(), at); err != nil {
		h.t.Fatalf("Tick(%v) error = %v", at, err)
	}
	// One alert can fan out to several Chat audiences, so count distinct tiers
	// per tick; the publisher (one sla.tier_reached event per alert) is
	// cross-checked in assertAlerts.
	var out []e2eAlert
	seen := map[string]bool{}
	for _, c := range h.chat.calls[before:] {
		if !seen[c.tier] {
			seen[c.tier] = true
			out = append(out, e2eAlert{tier: c.tier, at: at})
		}
	}
	h.alerted += len(out)
	return out
}

// run ticks every step from from to to inclusive and collects every alert.
func (h *e2eHarness) run(from, to time.Time, step time.Duration) []e2eAlert {
	h.t.Helper()
	var out []e2eAlert
	for at := from; !at.After(to); at = at.Add(step) {
		out = append(out, h.tickAt(at)...)
	}
	return out
}

func (h *e2eHarness) score(tier int) (time.Time, bool) {
	h.t.Helper()
	s, err := h.store.rdb.ZScore(context.Background(), wakeKey, wakeMember(e2eCase, h.clockType, tier)).Result()
	if errors.Is(err, redis.Nil) {
		return time.Time{}, false
	}
	if err != nil {
		h.t.Fatalf("ZScore(%d%%) error = %v", tier, err)
	}
	return time.Unix(int64(s), 0).UTC(), true
}

func (h *e2eHarness) baseline() int64 {
	h.t.Helper()
	meta, found, err := h.store.GetClock(context.Background(), e2eCase, h.clockType)
	if err != nil || !found {
		h.t.Fatalf("GetClock found=%v err=%v", found, err)
	}
	return meta.ShiftedPauseSeconds
}

func (h *e2eHarness) assertScores(label string, want map[int]time.Time) {
	h.t.Helper()
	for tier, w := range want {
		got, ok := h.score(tier)
		if !ok {
			h.t.Errorf("%s: %d%% wake member missing, want %v", label, tier, w)
			continue
		}
		if !got.Equal(w) {
			h.t.Errorf("%s: %d%% wake = %v, want %v (off by %v)", label, tier, got, w, got.Sub(w))
		}
	}
}

func (h *e2eHarness) assertAbsent(label string, tiers ...int) {
	h.t.Helper()
	for _, tier := range tiers {
		if got, ok := h.score(tier); ok {
			h.t.Errorf("%s: %d%% wake member exists (%v), want it gone", label, tier, got)
		}
	}
}

// assertAlerts requires exactly one alert per entry of want, at exactly that instant.
func (h *e2eHarness) assertAlerts(label string, got []e2eAlert, want map[string]time.Time) {
	h.t.Helper()
	if h.pub.calls != h.alerted {
		h.t.Errorf("%s: %d sla.tier_reached events published for %d alerts seen", label, h.pub.calls, h.alerted)
	}
	seen := map[string]int{}
	for _, a := range got {
		seen[a.tier]++
		w, ok := want[a.tier]
		if !ok {
			h.t.Errorf("%s: unexpected %s%% alert at %v", label, a.tier, a.at)
			continue
		}
		if !a.at.Equal(w) {
			h.t.Errorf("%s: %s%% alert at %v, want exactly %v (off by %v)", label, a.tier, a.at, w, a.at.Sub(w))
		}
	}
	for tier := range want {
		if seen[tier] != 1 {
			h.t.Errorf("%s: %s%% alert sent %d times, want exactly once", label, tier, seen[tier])
		}
	}
}

func (h *e2eHarness) flat(tier int, pause time.Duration) time.Time {
	return h.start.Add(tierFraction(h.duration, tier) + pause)
}

func (h *e2eHarness) flatAll(pause time.Duration, tiers ...int) map[int]time.Time {
	m := map[int]time.Time{}
	for _, tier := range tiers {
		m[tier] = h.flat(tier, pause)
	}
	return m
}

func (h *e2eHarness) setPause(d time.Duration) {
	h.entity.state.PauseDurationSeconds = int64(d.Seconds())
}

func (h *e2eHarness) resume() {
	h.engine.ApplyStateEffects(context.Background(), e2eCase, "Work In Progress")
}

// S1: the reported shape. A 24x7 workaround clock, a completed 10h14m pause
// the wake schedule never absorbed, the early 50% wake realigned at its stale
// instant, then one more 30m pause segment resumed.
func TestE2E_S1_StaleWake_RealignThenResume_NoDoubleShift(t *testing.T) {
	h := newE2EHarness(t, ClockWorkaround, "24 x 7", e2eStart, 24*time.Hour)
	h.register()
	h.assertScores("registered", h.flatAll(0, 50, 75, 100))

	pause1 := 10*time.Hour + 14*time.Minute
	h.setPause(pause1) // completed, but no resume shift ever ran for it

	if got := h.tickAt(h.flat(50, 0)); len(got) != 0 {
		t.Fatalf("alerts at the stale 50%% instant = %+v, want none (the real 50%% instant is 10h14m later)", got)
	}
	h.assertScores("after the realignment", h.flatAll(pause1, 50, 75, 100))
	if got, want := h.baseline(), int64(pause1.Seconds()); got != want {
		t.Errorf("baseline after the realignment = %d, want %d", got, want)
	}

	seg := 30 * time.Minute
	total := pause1 + seg
	h.setPause(total)
	h.clk = h.flat(50, 0).Add(seg)
	h.resume()
	h.assertScores("after the resume", h.flatAll(total, 50, 75, 100))
	if got, want := h.baseline(), int64(total.Seconds()); got != want {
		t.Errorf("baseline after the resume = %d, want %d", got, want)
	}

	alerts := h.run(h.clk, h.flat(100, total).Add(2*time.Hour), time.Minute)
	h.assertAlerts("S1", alerts, map[string]time.Time{
		"50": h.flat(50, total), "75": h.flat(75, total), "100": h.flat(100, total),
	})
}

// S1b: S1 with the clock ticking through the stale 50% and 75% instants
// before the next pause segment resumes, so each early wake is checked in turn
// (the reported sequence in which a later tier ended up past its real instant).
func TestE2E_S1b_StaleWakes_TwoTiersCheckedEarly_ThenResume_NoDoubleShift(t *testing.T) {
	h := newE2EHarness(t, ClockWorkaround, "24 x 7", e2eStart, 24*time.Hour)
	h.register()
	pause1 := 10*time.Hour + 14*time.Minute
	h.setPause(pause1)

	early := h.run(h.flat(50, 0), h.flat(75, 0).Add(time.Minute), time.Minute)
	if len(early) != 0 {
		t.Fatalf("alerts while the wakes are early = %+v, want none", early)
	}
	h.assertScores("after the early ticks", h.flatAll(pause1, 50, 75, 100))

	seg := 30 * time.Minute
	total := pause1 + seg
	h.setPause(total)
	h.resume()
	h.assertScores("after the resume", h.flatAll(total, 50, 75, 100))

	alerts := h.run(h.clk, h.flat(100, total).Add(2*time.Hour), time.Minute)
	h.assertAlerts("S1b", alerts, map[string]time.Time{
		"50": h.flat(50, total), "75": h.flat(75, total), "100": h.flat(100, total),
	})
}

// S2: S1 with the 50% tier alerted before the pause. Its removed member must
// stay gone.
func TestE2E_S2_Tier50AlreadyAlerted_RealignKeepsItGone(t *testing.T) {
	h := newE2EHarness(t, ClockWorkaround, "24 x 7", e2eStart, 24*time.Hour)
	h.register()

	first := h.tickAt(h.flat(50, 0)) // a genuine 50% alert: no pause yet
	h.assertAlerts("pre-pause 50%", first, map[string]time.Time{"50": h.flat(50, 0)})
	h.assertAbsent("after the 50% alert", 50)

	pause1 := 5 * time.Hour // began after the 50% alert, completed before the stale 75% instant
	h.setPause(pause1)
	if got := h.tickAt(h.flat(75, 0)); len(got) != 0 {
		t.Fatalf("alerts at the stale 75%% instant = %+v, want none", got)
	}
	h.assertAbsent("after the realignment", 50)
	h.assertScores("after the realignment", h.flatAll(pause1, 75, 100))
	if got, want := h.baseline(), int64(pause1.Seconds()); got != want {
		t.Errorf("baseline after the realignment = %d, want %d", got, want)
	}
	meta, _, _ := h.store.GetClock(context.Background(), e2eCase, ClockWorkaround)
	if meta.AlertedTier != 50 {
		t.Errorf("AlertedTier = %d, want 50", meta.AlertedTier)
	}

	seg := 30 * time.Minute
	total := pause1 + seg
	h.setPause(total)
	h.clk = h.flat(75, 0).Add(40 * time.Minute)
	h.resume()
	h.assertAbsent("after the resume", 50)
	h.assertScores("after the resume", h.flatAll(total, 75, 100))

	alerts := h.run(h.clk, h.flat(100, total).Add(2*time.Hour), time.Minute)
	h.assertAlerts("S2", alerts, map[string]time.Time{"75": h.flat(75, total), "100": h.flat(100, total)})
}

// S3: the same shape on a 'WSO2 Business days' clock, in business pause units.
func TestE2E_S3_BusinessDayClock_StaleWake_RealignThenResume(t *testing.T) {
	start := time.Date(2026, time.October, 12, 12, 0, 0, 0, time.UTC) // a Monday
	duration := 72 * time.Hour
	h := newE2EHarness(t, ClockResolution, slaScheduleWSO2BusinessDays, start, duration)
	h.register()
	at := func(tier int, pause time.Duration) time.Time {
		return businessdays.AddBusinessDuration(start, tierFraction(duration, tier)+pause)
	}
	for _, tier := range tierSequence {
		h.assertScores("registered", map[int]time.Time{tier: at(tier, 0)})
	}

	bp1 := 6 * time.Hour
	h.entity.state.BusinessPauseDurationSeconds = int64(bp1.Seconds())
	h.entity.state.PauseDurationSeconds = int64((54 * time.Hour).Seconds()) // wall-clock total spanning a weekend: not the baseline unit
	if got := h.tickAt(at(50, 0)); len(got) != 0 {
		t.Fatalf("alerts at the stale 50%% instant = %+v, want none", got)
	}
	for _, tier := range tierSequence {
		h.assertScores("after the realignment", map[int]time.Time{tier: at(tier, bp1)})
	}
	if got, want := h.baseline(), int64(bp1.Seconds()); got != want {
		t.Errorf("baseline after the realignment = %d, want %d (the business pause)", got, want)
	}

	bp2 := bp1 + 2*time.Hour
	h.entity.state.BusinessPauseDurationSeconds = int64(bp2.Seconds())
	h.entity.state.PauseDurationSeconds = int64((56 * time.Hour).Seconds())
	h.clk = at(50, 0).Add(time.Hour)
	h.resume()
	for _, tier := range tierSequence {
		h.assertScores("after the resume", map[int]time.Time{tier: at(tier, bp2)})
	}

	alerts := h.run(h.clk, at(100, bp2).Add(2*time.Hour), time.Minute)
	h.assertAlerts("S3", alerts, map[string]time.Time{"50": at(50, bp2), "75": at(75, bp2), "100": at(100, bp2)})
}

// S4: a resume lands between a realignment's entity-service read and its score
// write. The final scores must be start + fraction + the pause total, once.
func TestE2E_S4_ResumeBetweenRealignReadAndWrite_NotDoubleShifted(t *testing.T) {
	h := newE2EHarness(t, ClockWorkaround, "24 x 7", e2eStart, 24*time.Hour)
	h.register()
	pause1 := 10*time.Hour + 14*time.Minute
	total := pause1 + 30*time.Minute
	h.setPause(pause1)

	// The tick's read (its 1st lookup) still sees 10h14m; before it writes, the
	// resume for the 30m segment completes in full.
	h.entity.hookAt = 1
	h.entity.hook = func() {
		h.setPause(total)
		h.resume()
	}
	if got := h.tickAt(h.flat(50, 0)); len(got) != 0 {
		t.Fatalf("alerts at the stale 50%% instant = %+v, want none", got)
	}
	if h.entity.hook != nil {
		t.Fatal("the interleaved resume never ran")
	}
	h.assertScores("after tick+resume", h.flatAll(total, 50, 75, 100))
	if got, want := h.baseline(), int64(total.Seconds()); got != want {
		t.Errorf("baseline = %d, want %d", got, want)
	}
	// The member is still due; the next ticks must leave it where it is.
	alerts := h.run(h.clk.Add(time.Minute), h.flat(100, total).Add(2*time.Hour), time.Minute)
	h.assertAlerts("S4", alerts, map[string]time.Time{
		"50": h.flat(50, total), "75": h.flat(75, total), "100": h.flat(100, total),
	})
}

// S4b: the reverse interleaving. A resume reads the clock and entity-service,
// and before it writes a whole realignment tick completes.
func TestE2E_S4b_RealignBetweenResumeReadAndWrite_NotDoubleShifted(t *testing.T) {
	h := newE2EHarness(t, ClockWorkaround, "24 x 7", e2eStart, 24*time.Hour)
	h.register()
	total := 10*time.Hour + 44*time.Minute
	h.setPause(total)
	h.clk = h.flat(50, 0)

	// ApplyStateEffects looks up once for the pause status, then once for the
	// shift (the 2nd lookup); the tick runs between that read and the write.
	h.entity.hookAt = 2
	h.entity.hook = func() {
		if got := h.tickAt(h.clk); len(got) != 0 {
			t.Errorf("alerts from the interleaved tick = %+v, want none", got)
		}
	}
	h.resume()
	if h.entity.hook != nil {
		t.Fatal("the interleaved tick never ran")
	}
	h.assertScores("after resume+tick", h.flatAll(total, 50, 75, 100))
	if got, want := h.baseline(), int64(total.Seconds()); got != want {
		t.Errorf("baseline = %d, want %d", got, want)
	}
	alerts := h.run(h.clk.Add(time.Minute), h.flat(100, total).Add(2*time.Hour), time.Minute)
	h.assertAlerts("S4b", alerts, map[string]time.Time{
		"50": h.flat(50, total), "75": h.flat(75, total), "100": h.flat(100, total),
	})
}

// S5: a clock registered before SLAID was recorded (empty SLAID in its meta).
// The engine must not realign it from the unqualified lookup; the early wakes
// stay due and are re-checked every tick, so the alerts still go out at the
// true instants, and a later resume shifts it once, correctly.
func TestE2E_S5_EmptySLAID_NotRealigned_AlertsStillAtTrueInstants(t *testing.T) {
	h := newE2EHarness(t, ClockWorkaround, "24 x 7", e2eStart, 24*time.Hour)
	meta := ClockMeta{CaseNumber: "CS0001", CaseTitle: "Fictional case", Team: "Team Nova", Priority: "HIGH",
		StartedAt: h.start, Schedule: "24 x 7"} // no SLAID, and no fence or base member: the legacy shape
	if err := h.store.SetClock(context.Background(), e2eCase, ClockWorkaround, meta); err != nil {
		t.Fatalf("SetClock() error = %v", err)
	}
	for _, tier := range tierSequence {
		if err := h.store.AddWake(context.Background(), wakeMember(e2eCase, ClockWorkaround, tier), h.flat(tier, 0)); err != nil {
			t.Fatalf("AddWake() error = %v", err)
		}
	}
	pause1 := 10*time.Hour + 14*time.Minute
	h.setPause(pause1)

	if got := h.tickAt(h.flat(50, 0)); len(got) != 0 {
		t.Fatalf("alerts at the stale 50%% instant = %+v, want none", got)
	}
	h.assertScores("after the early tick (not realigned)", h.flatAll(0, 50, 75, 100))
	if got := h.baseline(); got != 0 {
		t.Errorf("baseline = %d, want 0 (no realignment for an empty SLAID)", got)
	}

	alerts := h.run(h.clk.Add(time.Minute), h.flat(100, pause1).Add(2*time.Hour), time.Minute)
	h.assertAlerts("S5 no resume", alerts, map[string]time.Time{
		"50": h.flat(50, pause1), "75": h.flat(75, pause1), "100": h.flat(100, pause1),
	})
}

func TestE2E_S5b_EmptySLAID_ResumeAfterEarlyTick_ShiftsOnce(t *testing.T) {
	h := newE2EHarness(t, ClockWorkaround, "24 x 7", e2eStart, 24*time.Hour)
	meta := ClockMeta{CaseNumber: "CS0001", CaseTitle: "Fictional case", Team: "Team Nova", Priority: "HIGH",
		StartedAt: h.start, Schedule: "24 x 7"}
	if err := h.store.SetClock(context.Background(), e2eCase, ClockWorkaround, meta); err != nil {
		t.Fatalf("SetClock() error = %v", err)
	}
	for _, tier := range tierSequence {
		if err := h.store.AddWake(context.Background(), wakeMember(e2eCase, ClockWorkaround, tier), h.flat(tier, 0)); err != nil {
			t.Fatalf("AddWake() error = %v", err)
		}
	}
	h.setPause(10*time.Hour + 14*time.Minute)
	h.tickAt(h.flat(50, 0))

	total := 10*time.Hour + 44*time.Minute
	h.setPause(total)
	h.clk = h.flat(50, 0).Add(40 * time.Minute)
	h.resume()
	h.assertScores("after the resume", h.flatAll(total, 50, 75, 100))
	alerts := h.run(h.clk, h.flat(100, total).Add(2*time.Hour), time.Minute)
	h.assertAlerts("S5b", alerts, map[string]time.Time{
		"50": h.flat(50, total), "75": h.flat(75, total), "100": h.flat(100, total),
	})
}
