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
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/businessdays"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/notifications"
)

// fakeStore is an in-memory implementation of the store interface —
// everything this package's tests need, with no real Redis.
type fakeStore struct {
	wake          map[string]time.Time
	clocks        map[string]ClockMeta
	claims        map[string]bool
	failClaim     bool
	failAdd       bool
	failAdvance   bool
	failSetPaused bool
	failWipe      bool
	// failWipeAttempts, when > 0, fails exactly that many WipeAll calls
	// before letting one through -- simulates a transient Redis blip that
	// withRedisRetry's own retry clears, distinct from failWipe's "always
	// fails" (retries exhausted).
	failWipeAttempts int
	wipeCalls        int
	// failAddAttempts, when > 0, fails exactly that many AddWake calls
	// (counted across the whole fakeStore, in call order) before letting
	// one through -- mirrors failWipeAttempts, for simulating a clock that
	// fails RecalculateFromEntity's first pass and succeeds on its repair
	// pass retry.
	failAddAttempts int
	addWakeCalls    int
	// failListClockKeys/failDeleteClock simulate a failure in
	// RecalculateFromEntity's own cleanup step (cleanupStaleClocks).
	failListClockKeys bool
	failDeleteClock   bool
	// afterListClockKeys, when set, runs immediately after ListClockKeys has
	// already captured its own snapshot (but before returning it) -- lets a
	// test simulate a clock being registered concurrently, in the narrow
	// window between RecalculateFromEntity's own pre-recalculation snapshot
	// and the rest of the call.
	afterListClockKeys func()
	// busyShifts, when > 0, makes that many ShiftWake calls fail with
	// errClockBusy (a realignment holding the claim), running onBusy first.
	busyShifts int
	onBusy     func()
	// failSetFence makes SetFence fail, as a Redis error would.
	failSetFence bool
	// beforeWrite runs once, at the top of the next ShiftWake or
	// SetWakeAbsolute: what another writer does between the caller's read and
	// its claim.
	beforeWrite func()
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		wake:   map[string]time.Time{},
		clocks: map[string]ClockMeta{},
		claims: map[string]bool{},
	}
}

func (s *fakeStore) AddWake(_ context.Context, member string, at time.Time) error {
	s.addWakeCalls++
	if s.failAdd || s.addWakeCalls <= s.failAddAttempts {
		return errors.New("add wake failed")
	}
	s.wake[member] = at
	return nil
}

func (s *fakeStore) runBeforeWrite() {
	if f := s.beforeWrite; f != nil {
		s.beforeWrite = nil
		f()
	}
}

func (s *fakeStore) SetFence(context.Context, string, string, time.Time) error {
	if s.failSetFence {
		return errors.New("set fence failed")
	}
	return nil
}

func (s *fakeStore) RemoveWake(_ context.Context, member string) error {
	delete(s.wake, member)
	return nil
}

func (s *fakeStore) DueMembers(_ context.Context, now time.Time) ([]string, error) {
	var out []string
	for m, at := range s.wake {
		if !at.After(now) {
			out = append(out, m)
		}
	}
	return out, nil
}

// SetClock mirrors the real Store's own setClockScript semantics: display
// fields always overwrite, but state/paused/alertedTier only initialize on
// the first call for this key -- a later call (simulating a case.created
// retry/replay) must never reset them -- UNLESS StartedAt genuinely
// changed (a new incarnation, e.g. a severity revision's fresh clock seen
// via Reconcile), in which case alertedTier resets to 0 same as the real
// setClockScript. See redis.go's own doc comment on both.
func (s *fakeStore) SetClock(_ context.Context, caseID, clockType string, meta ClockMeta) error {
	key := caseID + "|" + clockType
	if existing, ok := s.clocks[key]; ok {
		meta.State = existing.State
		meta.Paused = existing.Paused
		if existing.StartedAt.Equal(meta.StartedAt) {
			meta.AlertedTier = existing.AlertedTier
		}
	}
	s.clocks[key] = meta
	return nil
}

func (s *fakeStore) GetClock(_ context.Context, caseID, clockType string) (ClockMeta, bool, error) {
	meta, ok := s.clocks[caseID+"|"+clockType]
	return meta, ok, nil
}

func (s *fakeStore) SetPaused(_ context.Context, caseID, clockType string, paused bool, slaID string) (bool, error) {
	if s.failSetPaused {
		return false, errors.New("set paused failed")
	}
	key := caseID + "|" + clockType
	meta := s.clocks[key]
	// Mirrors setPausedIfMatchScript: skip only when both sides are
	// non-empty and disagree -- a confirmed replacement since slaID was
	// captured.
	if meta.SLAID != "" && slaID != "" && meta.SLAID != slaID {
		return false, nil
	}
	meta.Paused = paused
	s.clocks[key] = meta
	return true, nil
}

// ShiftWake mirrors the real Store: the baseline is claimed against the
// expected old value first (a stale caller shifts nothing), then only a
// member already present in wake is moved, same "never resurrect an
// already-alerted tier" guard the real ZSCORE check gives.
func (s *fakeStore) ShiftWake(_ context.Context, caseID, clockType string, deltaSeconds, oldBaselineSeconds, newBaselineSeconds int64, incarnation time.Time) error {
	s.runBeforeWrite()
	if s.busyShifts > 0 {
		s.busyShifts--
		if s.onBusy != nil {
			s.onBusy()
		}
		return errClockBusy
	}
	if c := s.clocks[caseID+"|"+clockType]; !c.StartedAt.Equal(incarnation) {
		return nil
	} else if c.ShiftedPauseSeconds != oldBaselineSeconds {
		return errBaselineMoved
	}
	if deltaSeconds != 0 {
		for _, tier := range tierSequence {
			member := wakeMember(caseID, clockType, tier)
			if at, ok := s.wake[member]; ok {
				s.wake[member] = at.Add(time.Duration(deltaSeconds) * time.Second)
			}
		}
	}
	key := caseID + "|" + clockType
	meta := s.clocks[key]
	meta.ShiftedPauseSeconds = newBaselineSeconds
	s.clocks[key] = meta
	return nil
}

func (s *fakeStore) SetWakeAbsolute(_ context.Context, caseID, clockType string, wakes map[int]time.Time, oldBaselineSeconds, newBaselineSeconds int64, incarnation time.Time) error {
	s.runBeforeWrite()
	if c := s.clocks[caseID+"|"+clockType]; !c.StartedAt.Equal(incarnation) {
		return nil
	} else if c.ShiftedPauseSeconds != oldBaselineSeconds {
		return errBaselineMoved
	}
	for tier, at := range wakes {
		member := wakeMember(caseID, clockType, tier)
		if _, ok := s.wake[member]; ok {
			s.wake[member] = at
		}
	}
	key := caseID + "|" + clockType
	meta := s.clocks[key]
	meta.ShiftedPauseSeconds = newBaselineSeconds
	s.clocks[key] = meta
	return nil
}

func (s *fakeStore) SetShiftedPauseSeconds(_ context.Context, caseID, clockType string, seconds int64) error {
	key := caseID + "|" + clockType
	meta := s.clocks[key]
	meta.ShiftedPauseSeconds = seconds
	s.clocks[key] = meta
	return nil
}

func (s *fakeStore) SetState(_ context.Context, caseID, clockType, state string) error {
	key := caseID + "|" + clockType
	meta := s.clocks[key]
	meta.State = state
	s.clocks[key] = meta
	return nil
}

func (s *fakeStore) AdvanceAlertedTier(_ context.Context, caseID, clockType string, tier int, incarnation time.Time) (bool, error) {
	if s.failAdvance {
		return false, errors.New("advance failed")
	}
	key := caseID + "|" + clockType
	meta := s.clocks[key]
	if !incarnation.IsZero() && !meta.StartedAt.IsZero() && !meta.StartedAt.Equal(incarnation) {
		return false, nil
	}
	if tier > meta.AlertedTier {
		meta.AlertedTier = tier
	}
	s.clocks[key] = meta
	return true, nil
}

func (s *fakeStore) ClaimTier(_ context.Context, caseID, clockType string, tier int, startedAt time.Time) (bool, error) {
	if s.failClaim {
		return false, errors.New("claim failed")
	}
	key := tierClaimKey(caseID, clockType, tier, startedAt)
	if s.claims[key] {
		return false, nil
	}
	s.claims[key] = true
	return true, nil
}

func (s *fakeStore) ReleaseTier(_ context.Context, caseID, clockType string, tier int, startedAt time.Time) error {
	delete(s.claims, tierClaimKey(caseID, clockType, tier, startedAt))
	return nil
}

func (s *fakeStore) WipeAll(_ context.Context) error {
	s.wipeCalls++
	if s.failWipe || s.wipeCalls <= s.failWipeAttempts {
		return errors.New("redis: wipe failed")
	}
	s.wake = map[string]time.Time{}
	s.clocks = map[string]ClockMeta{}
	s.claims = map[string]bool{}
	return nil
}

// failListClockKeys simulates a listing failure in RecalculateFromEntity's
// own cleanup step -- mirrors the real Store.ListClockKeys' error path.
func (s *fakeStore) ListClockKeys(_ context.Context) ([]string, error) {
	if s.failListClockKeys {
		return nil, errors.New("list clock keys failed")
	}
	ids := make([]string, 0, len(s.clocks))
	for id := range s.clocks {
		ids = append(ids, id)
	}
	if s.afterListClockKeys != nil {
		s.afterListClockKeys()
	}
	return ids, nil
}

// DeleteClockIfMatch mirrors the real Store.DeleteClockIfMatch: skips
// entirely (applied=false) when the tracked clock's own SLAID disagrees
// with the given one -- same compare-and-delete semantics as
// deleteClockHashIfMatchScript -- otherwise removes the clock hash and
// every tier's wake entry (a delete on an absent wake member is a no-op,
// same as the real RemoveWake).
func (s *fakeStore) DeleteClockIfMatch(_ context.Context, caseID, clockType, slaID string) (bool, error) {
	if s.failDeleteClock {
		return false, errors.New("delete clock failed")
	}
	key := caseID + "|" + clockType
	if meta, ok := s.clocks[key]; ok && meta.SLAID != "" && slaID != "" && meta.SLAID != slaID {
		return false, nil
	}
	delete(s.clocks, key)
	for _, tier := range tierSequence {
		delete(s.wake, wakeMember(caseID, clockType, tier))
	}
	return true, nil
}

// fakeChat is a chatSender test double.
type fakeChat struct {
	calls         []fakeChatCall
	incidentCalls []fakeIncidentChatCall
	failFor       map[string]bool // audience -> fail
	spaces        map[string]bool
}

type fakeIncidentChatCall struct {
	audience string
	alert    notifications.IncidentSLAAlert
}

func (f *fakeChat) SendIncidentSLAAlert(_ context.Context, audience string, a notifications.IncidentSLAAlert) error {
	f.incidentCalls = append(f.incidentCalls, fakeIncidentChatCall{audience, a})
	if f.failFor != nil && f.failFor[audience] {
		return errors.New("chat send failed")
	}
	return nil
}

type fakeChatCall struct {
	audience, clockType, tier, caseNumber, wso2CaseID, caseTitle, caseType, product, team, teamLeadName, severity, state, openedAt, caseLink string
}

func (f *fakeChat) SendSLABreachAlert(_ context.Context, audience, clockType, tier, caseNumber, wso2CaseID, caseTitle, caseType, productName, team, teamLeadName, severity, state, openedAt, caseLink string) error {
	f.calls = append(f.calls, fakeChatCall{audience, clockType, tier, caseNumber, wso2CaseID, caseTitle, caseType, productName, team, teamLeadName, severity, state, openedAt, caseLink})
	if f.failFor != nil && f.failFor[audience] {
		return errors.New("chat send failed")
	}
	return nil
}

func (f *fakeChat) HasAudienceSpace(audience string) bool {
	if f.spaces == nil {
		return audience == "Incident Monitor"
	}
	return f.spaces[audience]
}

// fakeEmail is an emailSender test double.
type fakeEmail struct {
	calls   []fakeEmailCall
	failErr error
}

type fakeEmailCall struct {
	to                []string
	subject, htmlBody string
}

func (f *fakeEmail) SendEmail(_ context.Context, to, _, _, _ []string, subject, htmlBody string, _ []notifications.EmailAttachment) error {
	f.calls = append(f.calls, fakeEmailCall{to: to, subject: subject, htmlBody: htmlBody})
	return f.failErr
}

// fakePublisher is an eventPublisher test double.
type fakePublisher struct {
	calls   int
	failErr error
}

func (p *fakePublisher) Publish(_ context.Context, _, _ []byte) error {
	p.calls++
	return p.failErr
}

// fakeLinks is a linkResolver test double.
type fakeLinks struct{}

func (fakeLinks) CSMLink(caseID string) string { return "https://csm.example.com/cases/" + caseID }

func (fakeLinks) IncidentLink(incidentID string) string {
	return "https://csm.example.com/incidents/" + incidentID
}

// weekdayDaytime is a Wednesday at 11:00 IST, outside both the Americas
// (21:00-06:00 IST) and weekend coverage windows, so chataudience.Resolve
// adds no audience that depends on when the test happens to run.
var weekdayDaytime = time.Date(2026, time.October, 14, 5, 30, 0, 0, time.UTC)

func newTestEngine(st store, chat *fakeChat, pub *fakePublisher) *Engine {
	return &Engine{store: st, pub: pub, chat: chat, links: fakeLinks{}, slaEmailSendingEnabled: true, incidentSLAAlerts: true,
		now: func() time.Time { return weekdayDaytime }}
}

// entityWithCatastrophicDurations returns a fakeEntityClockStatus answering
// every clock type for caseID as Found, with CATASTROPHIC's own
// response/workaround/resolution durations (15m/4h/48h) — the shared
// default most RegisterClocks-driven tests in this file use as scaffolding
// (RegisterClocks now fetches each clock's real duration live from
// entity-service, per clock type, rather than a static severity-keyed table
// — see that function's own doc comment), so each test only needs to say
// what's different from it.
func entityWithCatastrophicDurations(caseID string) *fakeEntityClockStatus {
	return &fakeEntityClockStatus{states: map[string]clockState{
		caseID + "|" + ClockResponse:   {Found: true, DurationSeconds: int64((15 * time.Minute).Seconds())},
		caseID + "|" + ClockWorkaround: {Found: true, DurationSeconds: int64((4 * time.Hour).Seconds())},
		caseID + "|" + ClockResolution: {Found: true, DurationSeconds: int64((48 * time.Hour).Seconds())},
	}}
}

// --- RegisterClocks ---

func TestRegisterClocks_RegistersEveryClockThePolicyHasForThisSeverity(t *testing.T) {
	st := newFakeStore()
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})
	createdAt := time.Date(2026, 1, 5, 10, 0, 0, 0, time.UTC) // a Monday

	e.entity = entityWithCatastrophicDurations("case-1")
	e.RegisterClocks(context.Background(), "case-1", "CATASTROPHIC", createdAt, "CS0001", "WSO2-1", "Title", "CASE", "", "API Manager", "Team Nova")

	for _, ct := range []string{ClockResponse, ClockWorkaround, ClockResolution} {
		meta, found, _ := st.GetClock(context.Background(), "case-1", ct)
		if !found {
			t.Fatalf("clock %s not registered", ct)
		}
		if meta.CaseNumber != "CS0001" || meta.Team != "Team Nova" || meta.Priority != "CATASTROPHIC" {
			t.Errorf("clock %s meta = %+v, missing expected display fields", ct, meta)
		}
		for _, tier := range tierSequence {
			if _, ok := st.wake[wakeMember("case-1", ct, tier)]; !ok {
				t.Errorf("no wake entry for %s/%s/%d", "case-1", ct, tier)
			}
		}
	}
}

// TestRegisterClocks_FenceWriteFails_SchedulesNoWakes: with the fence not
// written, the new wakes would sit under the previous incarnation's fence, and
// a later score write would be refused for good. Registration leaves the clock
// to the next reconciliation instead.
func TestRegisterClocks_FenceWriteFails_SchedulesNoWakes(t *testing.T) {
	st := newFakeStore()
	st.failSetFence = true
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})
	e.entity = entityWithCatastrophicDurations("case-1")

	e.RegisterClocks(context.Background(), "case-1", "CATASTROPHIC", time.Date(2026, 1, 5, 10, 0, 0, 0, time.UTC), "CS0001", "WSO2-1", "Title", "CASE", "", "API Manager", "Team Nova")

	if len(st.wake) != 0 {
		t.Errorf("wake entries = %v, want none", st.wake)
	}
}

// TestReconcileClock_FenceWriteFails_ReportsNotRebuilt: the repair pass
// retries a clock reconcileClock reports false for.
func TestReconcileClock_FenceWriteFails_ReportsNotRebuilt(t *testing.T) {
	st := newFakeStore()
	st.failSetFence = true
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})
	startedAt := time.Date(2026, 1, 2, 9, 0, 0, 0, time.UTC)

	ok := e.reconcileClock(context.Background(), activeSLAClock{
		CaseID: "case-1", ClockType: ClockResolution, Priority: "LOW",
		StartedOn: timePtr(startedAt), DurationSeconds: int64((48 * time.Hour).Seconds()),
	}, startedAt)

	if ok {
		t.Error("reconcileClock() = true, want false so the repair pass retries it")
	}
	if len(st.wake) != 0 {
		t.Errorf("wake entries = %v, want none", st.wake)
	}
}

// TestRegisterClocks_SkipsClockTypesThePolicyHasNoEntryFor verifies a case
// whose entity-service record has a duration for RESPONSE only (the real
// shape a LOW/S4 case takes against the live table today) registers exactly
// one clock, not all three — RegisterClocks fetches each clock type's
// duration independently, so a Found=false answer for workaround/resolution
// simply skips those, the same "no fallback duration" posture the old
// static table's absent entry had.
func TestRegisterClocks_SkipsClockTypesThePolicyHasNoEntryFor(t *testing.T) {
	st := newFakeStore()
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})
	e.entity = &fakeEntityClockStatus{states: map[string]clockState{
		"case-1|" + ClockResponse: {Found: true, DurationSeconds: int64((24 * time.Hour).Seconds())},
	}}
	e.RegisterClocks(context.Background(), "case-1", "LOW", time.Now(), "CS0001", "", "", "CASE", "", "", "")

	if _, found, _ := st.GetClock(context.Background(), "case-1", ClockResponse); !found {
		t.Error("response clock not registered for LOW")
	}
	if _, found, _ := st.GetClock(context.Background(), "case-1", ClockWorkaround); found {
		t.Error("workaround clock registered for LOW, want absent")
	}
	if _, found, _ := st.GetClock(context.Background(), "case-1", ClockResolution); found {
		t.Error("resolution clock registered for LOW, want absent")
	}
}

// TestRegisterClocks_NoEntityClient_RegistersNothing covers what "unknown
// severity" used to mean under the old static table: with no entity-service
// client configured at all (or, equivalently, one that reports Found=false
// for every clock type), there is nothing to compute a due date from, so
// nothing registers.
func TestRegisterClocks_NoEntityClient_RegistersNothing(t *testing.T) {
	st := newFakeStore()
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})
	e.RegisterClocks(context.Background(), "case-1", "UNKNOWN", time.Now(), "CS0001", "", "", "CASE", "", "", "")

	if len(st.clocks) != 0 {
		t.Errorf("clocks registered with no entity-service client configured: %+v", st.clocks)
	}
}

// TestRegisterClocks_EntityReportsNoPolicy_RegistersNothing is the same
// outcome via the other route: an entity-service client IS configured, but
// it reports Found=false for every clock type (no sla_policy currently
// resolves for this case) — same "no fallback duration" result.
func TestRegisterClocks_EntityReportsNoPolicy_RegistersNothing(t *testing.T) {
	st := newFakeStore()
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})
	e.entity = &fakeEntityClockStatus{} // no states configured -- every lookup reports Found: false
	e.RegisterClocks(context.Background(), "case-1", "ANNOUNCEMENT", time.Now(), "CS0001", "", "", "ANNOUNCEMENT", "", "", "")

	if len(st.clocks) != 0 {
		t.Errorf("clocks registered when entity-service has no applicable policy: %+v", st.clocks)
	}
}

// TestRegisterClocks_Replay_DoesNotResetPausedOrAlertedTier is the
// regression guard for a real bug: dispatch.handleCaseCreated's own
// email/Chat reactions can fail and retry the whole record, and a
// dead-lettered record gets a fresh retry pass with the identical
// case.created payload -- both redeliver the same event to RegisterClocks
// again. A clock already force-completed (e.g. by CompleteResponseClock)
// or paused (by ApplyStateEffects) in response to a LATER event must not
// be silently reset back to "never alerted, never paused" by a replay of
// the ORIGINAL case.created.
func TestRegisterClocks_Replay_DoesNotResetPausedOrAlertedTier(t *testing.T) {
	st := newFakeStore()
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})
	createdAt := time.Now()
	e.entity = entityWithCatastrophicDurations("case-1")
	e.RegisterClocks(context.Background(), "case-1", "CATASTROPHIC", createdAt, "CS0001", "", "", "CASE", "", "", "")

	// A later event completes the response clock and pauses workaround --
	// simulating CompleteResponseClock/ApplyStateEffects having already run
	// before the replay below. entity-service's own record is configured to
	// report workaround/resolution as paused, same as the real sequencing
	// (its own pause_condition evaluation lands before this Kafka consumer
	// sees the event).
	e.CompleteResponseClock(context.Background(), "case-1")
	e.entity = &fakeEntityClockStatus{states: map[string]clockState{
		"case-1|" + ClockWorkaround: {Found: true, IsPaused: true},
		"case-1|" + ClockResolution: {Found: true, IsPaused: true},
	}}
	e.ApplyStateEffects(context.Background(), "case-1", "Awaiting Info")

	// case.created is redelivered (retry or DLQ replay) with the identical
	// payload.
	e.entity = entityWithCatastrophicDurations("case-1")
	e.RegisterClocks(context.Background(), "case-1", "CATASTROPHIC", createdAt, "CS0001", "", "", "CASE", "", "", "")

	if meta, _, _ := st.GetClock(context.Background(), "case-1", ClockResponse); meta.AlertedTier != 100 {
		t.Errorf("response AlertedTier = %d after replay, want 100 (must not reset)", meta.AlertedTier)
	}
	if meta, _, _ := st.GetClock(context.Background(), "case-1", ClockWorkaround); !meta.Paused {
		t.Error("workaround Paused = false after replay, want true (must not reset)")
	}
}

// TestRegisterClocks_MediumResolution_AvoidsWeekendDueDate verifies the
// resolution clock's 100% wake entry rolls forward off a weekend, while
// response/workaround (not "1 Business Week" durations) do not.
func TestRegisterClocks_MediumResolution_AvoidsWeekendDueDate(t *testing.T) {
	st := newFakeStore()
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})
	// 7 days after this Monday 10:00 lands on a Monday too (not a weekend),
	// so pick a start that makes the resolution due date land on a Saturday
	// absent the roll: Jan 5 2026 is a Monday; +7 days = Jan 12 (Monday) --
	// use Jan 3 (Saturday) + ... actually simplest: start Thursday so due
	// (+7d) is also Thursday -- use a start where +7d lands on Saturday by
	// picking a Saturday start.
	createdAt := time.Date(2026, 1, 3, 10, 0, 0, 0, time.UTC) // a Saturday
	e.entity = &fakeEntityClockStatus{states: map[string]clockState{
		"case-1|" + ClockResponse:   {Found: true, DurationSeconds: int64((6 * time.Hour).Seconds())},
		"case-1|" + ClockWorkaround: {Found: true, DurationSeconds: int64((72 * time.Hour).Seconds())},
		"case-1|" + ClockResolution: {Found: true, DurationSeconds: int64((7 * 24 * time.Hour).Seconds())},
	}}
	e.RegisterClocks(context.Background(), "case-1", "MEDIUM", createdAt, "CS0001", "", "", "CASE", "", "", "")

	due100 := st.wake[wakeMember("case-1", ClockResolution, 100)]
	if due100.Weekday() == time.Saturday || due100.Weekday() == time.Sunday {
		t.Errorf("resolution 100%% due date = %v (%s), want rolled off the weekend", due100, due100.Weekday())
	}
	due100Response := st.wake[wakeMember("case-1", ClockResponse, 100)]
	wantResponseDue := createdAt.Add(6 * time.Hour)
	if !due100Response.Equal(wantResponseDue) {
		t.Errorf("response 100%% due date = %v, want %v (never weekend-rolled)", due100Response, wantResponseDue)
	}
}

// TestRegisterClocks_BusinessDaySchedule_WakesAtTheBusinessDayAdjustedInstant
// is the regression test for the code-review-found bug: a 'WSO2 Business
// days' RESOLUTION clock must be woken at the real business-day-adjusted
// instant (skipping weekends), not at flat calendar time -- a 240h
// (10-business-day) clock starting on a Friday was previously woken at
// Friday+240h calendar time (ten calendar days later, landing on the
// following Monday) instead of the correct instant two business weeks
// later, which skips two weekends and therefore lands twelve calendar days
// out.
func TestRegisterClocks_BusinessDaySchedule_WakesAtTheBusinessDayAdjustedInstant(t *testing.T) {
	st := newFakeStore()
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})

	createdAt := time.Date(2026, 1, 2, 9, 0, 0, 0, time.UTC) // a Friday
	duration := 240 * time.Hour                              // 10 business days
	e.entity = &fakeEntityClockStatus{states: map[string]clockState{
		"case-1|" + ClockResolution: {Found: true, DurationSeconds: int64(duration.Seconds()), Schedule: "WSO2 Business days"},
	}}
	e.RegisterClocks(context.Background(), "case-1", "LOW", createdAt, "CS0001", "", "", "CASE", "", "", "")

	due100, ok := st.wake[wakeMember("case-1", ClockResolution, 100)]
	if !ok {
		t.Fatal("no wake entry for the resolution 100% tier")
	}
	wrongFlatDue := createdAt.Add(duration)
	if due100.Equal(wrongFlatDue) {
		t.Errorf("due100 = %v, equals the WRONG flat-wall-clock due date %v -- business-day math was not applied", due100, wrongFlatDue)
	}
	// The correct, business-day-adjusted due date: from Jan 2 09:00 UTC
	// (04:00 America/New_York, a Friday), the remaining 20h of that Friday
	// plus Jan 5-9 (120h) plus Jan 12-15 (96h) totals 236h, leaving 4h into
	// Jan 16 (a Friday) -- 04:00 NY = 09:00 UTC.
	wantDue := time.Date(2026, 1, 16, 9, 0, 0, 0, time.UTC)
	if !due100.Equal(wantDue) {
		t.Errorf("due100 = %v, want %v", due100, wantDue)
	}
	// The 50% tier (120h of business time) must also be business-day-aware,
	// not simply half of the flat wall-clock span.
	due50, ok := st.wake[wakeMember("case-1", ClockResolution, 50)]
	if !ok {
		t.Fatal("no wake entry for the resolution 50% tier")
	}
	wrongFlatHalf := createdAt.Add(duration / 2)
	if due50.Equal(wrongFlatHalf) {
		t.Errorf("due50 = %v, equals the WRONG flat-wall-clock half-point %v", due50, wrongFlatHalf)
	}
}

// TestReconcileClock_BusinessDaySchedule_WakesAtTheBusinessDayAdjustedInstant
// is reconcileClock's own counterpart to the RegisterClocks regression test
// above -- the Redis-rebuild path must apply the identical business-day math.
func TestReconcileClock_BusinessDaySchedule_WakesAtTheBusinessDayAdjustedInstant(t *testing.T) {
	st := newFakeStore()
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})

	startedAt := time.Date(2026, 1, 2, 9, 0, 0, 0, time.UTC) // a Friday
	duration := 240 * time.Hour
	now := startedAt // reconcile immediately, before anything is due

	e.reconcileClock(context.Background(), activeSLAClock{
		CaseID: "case-1", ClockType: ClockResolution, Priority: "LOW",
		StartedOn: timePtr(startedAt), DurationSeconds: int64(duration.Seconds()),
		Schedule: "WSO2 Business days",
	}, now)

	due100, ok := st.wake[wakeMember("case-1", ClockResolution, 100)]
	if !ok {
		t.Fatal("no wake entry for the resolution 100% tier")
	}
	wrongFlatDue := startedAt.Add(duration)
	if due100.Equal(wrongFlatDue) {
		t.Errorf("due100 = %v, equals the WRONG flat-wall-clock due date %v", due100, wrongFlatDue)
	}
	wantDue := time.Date(2026, 1, 16, 9, 0, 0, 0, time.UTC)
	if !due100.Equal(wantDue) {
		t.Errorf("due100 = %v, want %v", due100, wantDue)
	}
}

// TestReconcileClock_BusinessDayClockPausedAcrossAWeekend_75TierIsOnTheBusinessInstant
// is the regression for a live case: a 120h business-day resolution clock
// paused twice (Solution Proposed), once across a weekend, then rebuilt by a
// startup reconcile. The flat pause total (104:27:35) counts the weekend the
// business arithmetic already skips, which pushed the 75% wake to the Sunday
// after the clock had been achieved, so the alert never fired. The business
// pause (56:27:35) puts it where entity-service's own verdict does, Friday
// about 11:02 UTC.
func TestReconcileClock_BusinessDayClockPausedAcrossAWeekend_75TierIsOnTheBusinessInstant(t *testing.T) {
	st := newFakeStore()
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})

	startedAt := time.Date(2026, 12, 3, 8, 33, 57, 916978000, time.UTC) // a Thursday
	now := time.Date(2026, 12, 10, 9, 30, 0, 0, time.UTC)               // after the 50% point
	flatPause := int64(376055)                                          // 104:27:35, weekend included
	businessPause := int64(203255)                                      // 56:27:35

	e.reconcileClock(context.Background(), activeSLAClock{
		CaseID: "case-1", ClockType: ClockResolution, Priority: "MEDIUM",
		StartedOn: timePtr(startedAt), DurationSeconds: int64((120 * time.Hour).Seconds()),
		Schedule:                     "WSO2 Business days",
		PauseDurationSeconds:         flatPause,
		BusinessPauseDurationSeconds: &businessPause,
	}, now)

	got, ok := st.wake[wakeMember("case-1", ClockResolution, 75)]
	if !ok {
		t.Fatal("no wake entry for the resolution 75% tier")
	}
	want := time.Date(2026, 12, 11, 11, 2, 0, 0, time.UTC)
	if got.Before(want.Add(-2*time.Minute)) || got.After(want.Add(2*time.Minute)) {
		t.Errorf("75%% tier due at %v, want about %v (the flat pause pushed it to the Sunday)", got, want)
	}
	if got.Weekday() == time.Saturday || got.Weekday() == time.Sunday {
		t.Errorf("75%% tier due at %v, a weekend", got)
	}
	if base := st.clocks["case-1|"+ClockResolution].ShiftedPauseSeconds; base != businessPause {
		t.Errorf("shifted-pause baseline = %d, want the business pause %d", base, businessPause)
	}
}

// TestReconcileClock_BusinessDayClockWithoutBusinessPause_AsksTheSingleClock
// covers a bulk row from an entity-service that predates the field while the
// clock has a completed pause: rebuilding with zero would put every tier too
// early and a tier already past is pre-completed without being sent, losing a
// real upcoming alert. The single-clock state supplies the figure instead.
func TestReconcileClock_BusinessDayClockWithoutBusinessPause_AsksTheSingleClock(t *testing.T) {
	st := newFakeStore()
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})
	startedAt := time.Date(2026, 12, 3, 8, 33, 57, 0, time.UTC)
	e.entity = &fakeEntityClockStatus{states: map[string]clockState{
		"case-1|" + ClockResolution: {Found: true, BusinessPauseDurationSeconds: 203255},
	}}

	ok := e.reconcileClock(context.Background(), activeSLAClock{
		CaseID: "case-1", ClockType: ClockResolution, Priority: "MEDIUM",
		StartedOn: timePtr(startedAt), DurationSeconds: int64((120 * time.Hour).Seconds()),
		Schedule: "WSO2 Business days", PauseDurationSeconds: 376055,
	}, time.Date(2026, 12, 10, 9, 30, 0, 0, time.UTC))
	if !ok {
		t.Fatal("reconcileClock reported the clock not rebuilt")
	}
	got := st.wake[wakeMember("case-1", ClockResolution, 75)]
	want := businessdays.AddBusinessDuration(startedAt, 90*time.Hour+203255*time.Second)
	if !got.Equal(want) {
		t.Errorf("75%% tier due at %v, want %v", got, want)
	}
}

// TestReconcileClock_BusinessDayClockWithUnknownBusinessPause_IsLeftUnchanged:
// when the figure cannot be had either, the clock is neither rebuilt nor
// pre-completed, and is reported not rebuilt so the repair pass retries it.
func TestReconcileClock_BusinessDayClockWithUnknownBusinessPause_IsLeftUnchanged(t *testing.T) {
	st := newFakeStore()
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})
	startedAt := time.Date(2026, 12, 3, 8, 33, 57, 0, time.UTC)

	ok := e.reconcileClock(context.Background(), activeSLAClock{
		CaseID: "case-1", ClockType: ClockResolution, Priority: "MEDIUM",
		StartedOn: timePtr(startedAt), DurationSeconds: int64((120 * time.Hour).Seconds()),
		Schedule: "WSO2 Business days", PauseDurationSeconds: 376055,
	}, time.Date(2026, 12, 10, 9, 30, 0, 0, time.UTC))
	if ok {
		t.Error("reconcileClock reported success for a clock it could not rebuild")
	}
	if _, found, _ := st.GetClock(context.Background(), "case-1", ClockResolution); found {
		t.Error("clock metadata was written")
	}
	if len(st.wake) != 0 {
		t.Errorf("wake entries were written: %v", st.wake)
	}
}

// TestRefreshAndReconcileClock_CopiesTheBusinessPause: the repair adapter
// rebuilds from a fresh clock state, so it must carry that state's business
// pause (a genuine zero included) rather than the stale bulk value.
func TestRefreshAndReconcileClock_CopiesTheBusinessPause(t *testing.T) {
	st := newFakeStore()
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})
	startedAt := time.Date(2026, 12, 3, 8, 33, 57, 0, time.UTC)
	e.entity = &fakeEntityClockStatus{states: map[string]clockState{
		"case-1|" + ClockResolution: {
			Found: true, ID: "sla-1", Stage: "IN_PROGRESS", StartedOn: timePtr(startedAt),
			DurationSeconds: int64((120 * time.Hour).Seconds()), Schedule: "WSO2 Business days",
			PauseDurationSeconds: 376055, BusinessPauseDurationSeconds: 203255,
		},
	}}
	stale := int64(0)
	found, ok := e.refreshAndReconcileClock(context.Background(), activeSLAClock{
		CaseID: "case-1", ClockType: ClockResolution, Priority: "MEDIUM", BusinessPauseDurationSeconds: &stale,
	}, time.Date(2026, 12, 10, 9, 30, 0, 0, time.UTC))
	if !found || !ok {
		t.Fatalf("found=%v ok=%v", found, ok)
	}
	got := st.wake[wakeMember("case-1", ClockResolution, 75)]
	want := businessdays.AddBusinessDuration(startedAt, 90*time.Hour+203255*time.Second)
	if !got.Equal(want) {
		t.Errorf("75%% tier due at %v, want %v (built from the fresh business pause, not the stale 0)", got, want)
	}
}

// TestReconcileClock_FlatScheduleKeepsTheFlatPause pins that only the business
// schedule changed: a 24x7 clock still adds the whole wall-clock pause.
func TestReconcileClock_FlatScheduleKeepsTheFlatPause(t *testing.T) {
	st := newFakeStore()
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})

	startedAt := time.Date(2026, 12, 3, 8, 0, 0, 0, time.UTC)
	e.reconcileClock(context.Background(), activeSLAClock{
		CaseID: "case-1", ClockType: ClockResolution, Priority: "LOW",
		StartedOn: timePtr(startedAt), DurationSeconds: int64((48 * time.Hour).Seconds()),
		Schedule: "24 x 7", PauseDurationSeconds: int64((10 * time.Hour).Seconds()),
	}, startedAt)

	got := st.wake[wakeMember("case-1", ClockResolution, 100)]
	want := startedAt.Add(58 * time.Hour)
	if !got.Equal(want) {
		t.Errorf("100%% tier due at %v, want %v", got, want)
	}
}

// --- ApplyStateEffects ---

// TestApplyStateEffects_AwaitingInfo_PausesWorkaroundAndResolution confirms
// ApplyStateEffects applies whatever pause status entity-service's own
// record reports for each clock — it is entity-service's answer, not the
// literal status string "Awaiting Info", that decides pause/resume now (see
// ApplyStateEffects' own doc comment for why the old hardcoded status-string
// list was removed).
func TestApplyStateEffects_AwaitingInfo_PausesWorkaroundAndResolution(t *testing.T) {
	st := newFakeStore()
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})
	e.entity = entityWithCatastrophicDurations("case-1")
	e.RegisterClocks(context.Background(), "case-1", "CATASTROPHIC", time.Now(), "CS0001", "", "", "CASE", "", "", "")

	// entity-service's own pause_condition already evaluated this case's new
	// status to "paused" for both clocks by the time this event is
	// processed (its own pause/resume effects apply synchronously, in the
	// same request that published case.status_changed).
	e.entity = &fakeEntityClockStatus{states: map[string]clockState{
		"case-1|" + ClockWorkaround: {Found: true, IsPaused: true},
		"case-1|" + ClockResolution: {Found: true, IsPaused: true},
	}}
	e.ApplyStateEffects(context.Background(), "case-1", "Awaiting Info")

	if meta, _, _ := st.GetClock(context.Background(), "case-1", ClockWorkaround); !meta.Paused {
		t.Error("workaround clock not paused on Awaiting Info")
	}
	if meta, _, _ := st.GetClock(context.Background(), "case-1", ClockResolution); !meta.Paused {
		t.Error("resolution clock not paused on Awaiting Info")
	}
	if meta, _, _ := st.GetClock(context.Background(), "case-1", ClockResponse); meta.Paused {
		t.Error("response clock paused -- it should never be touched by ApplyStateEffects")
	}
}

func TestApplyStateEffects_Closed_CompletesResolutionAndResponseAndPausesWorkaround(t *testing.T) {
	st := newFakeStore()
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})
	e.entity = entityWithCatastrophicDurations("case-1")
	e.RegisterClocks(context.Background(), "case-1", "CATASTROPHIC", time.Now(), "CS0001", "", "", "CASE", "", "", "")

	e.ApplyStateEffects(context.Background(), "case-1", "Closed")

	meta, _, _ := st.GetClock(context.Background(), "case-1", ClockResolution)
	if meta.AlertedTier != 100 {
		t.Errorf("resolution AlertedTier = %d, want 100 (force-completed on close)", meta.AlertedTier)
	}
	if wMeta, _, _ := st.GetClock(context.Background(), "case-1", ClockWorkaround); !wMeta.Paused {
		t.Error("workaround clock not paused on close")
	}
	// Regression for a real reported bug: a case that
	// closes without ever getting a qualifying support-engineer reply
	// (CompleteResponseClock never called -- a work note doesn't qualify,
	// and neither does a comment whose author didn't resolve as a
	// recognized CS-engineer role) used to leave the response clock
	// neither paused nor completed, so its Redis wake entries stayed live
	// and a breach alert fired well after the case had already closed.
	rMeta, _, _ := st.GetClock(context.Background(), "case-1", ClockResponse)
	if rMeta.AlertedTier != 100 {
		t.Errorf("response AlertedTier = %d, want 100 (force-completed on close, same as resolution)", rMeta.AlertedTier)
	}
}

// TestApplyStateEffects_Closed_WithoutAQualifyingReply_NeverAlertsOnResponse
// is the end-to-end regression for a real reported bug: a case closes with no
// CompleteResponseClock ever called (no qualifying support-engineer reply --
// only a work note was added), and a Tick long after close must not fire a
// response-clock breach alert.
func TestApplyStateEffects_Closed_WithoutAQualifyingReply_NeverAlertsOnResponse(t *testing.T) {
	st := newFakeStore()
	chat := &fakeChat{}
	e := newTestEngine(st, chat, &fakePublisher{})
	start := time.Now().Add(-2 * time.Hour)
	e.entity = entityWithCatastrophicDurations("case-1")
	e.RegisterClocks(context.Background(), "case-1", "CATASTROPHIC", start, "CS0001", "", "", "CASE", "", "", "")

	// The case closes with no qualifying support-engineer reply ever having
	// completed the response clock -- matching the issue's own repro (a
	// comment and a work note were added, neither of which qualifies).
	e.ApplyStateEffects(context.Background(), "case-1", "Closed")

	// Now time passes well beyond every tier's original due date (the
	// issue's own "wait more than 1 hour" step) and a tick runs.
	if err := e.Tick(context.Background(), time.Now().Add(1*time.Hour)); err != nil {
		t.Fatalf("Tick: %v", err)
	}

	for _, c := range chat.calls {
		if c.clockType == ClockResponse {
			t.Fatalf("a response-clock breach alert was sent after the case closed with no qualifying reply: %+v", c)
		}
	}
}

// TestApplyStateEffects_Closed_NoClockTypeAlertsAfterClose is the same proof
// as the response-only test above, but for all three clock types at once,
// closing a case directly from "Open" (no intermediate pause) with no
// WorkaroundProvided-equivalent signal and no qualifying reply ever having
// run -- the worst case for every clock. Workaround is only paused on
// close (not completed, a documented accepted gap -- see ApplyStateEffects'
// own doc comment), but processDueMember drops a paused clock's wake entry
// without alerting regardless of tier, so it must be just as silent as the
// two force-completed clocks here.
func TestApplyStateEffects_Closed_NoClockTypeAlertsAfterClose(t *testing.T) {
	st := newFakeStore()
	chat := &fakeChat{}
	e := newTestEngine(st, chat, &fakePublisher{})
	start := time.Now().Add(-2 * time.Hour)
	e.entity = entityWithCatastrophicDurations("case-1")
	e.RegisterClocks(context.Background(), "case-1", "CATASTROPHIC", start, "CS0001", "", "", "CASE", "", "", "")

	e.ApplyStateEffects(context.Background(), "case-1", "Closed")

	if err := e.Tick(context.Background(), time.Now().Add(1*time.Hour)); err != nil {
		t.Fatalf("Tick: %v", err)
	}

	if len(chat.calls) != 0 {
		t.Fatalf("expected no breach alerts of any clock type after close, got: %+v", chat.calls)
	}
}

func TestApplyStateEffects_ResumesOnAnyOtherStatus(t *testing.T) {
	st := newFakeStore()
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})
	e.entity = entityWithCatastrophicDurations("case-1")
	e.RegisterClocks(context.Background(), "case-1", "CATASTROPHIC", time.Now(), "CS0001", "", "", "CASE", "", "", "")
	e.entity = &fakeEntityClockStatus{states: map[string]clockState{
		"case-1|" + ClockWorkaround: {Found: true, IsPaused: true},
		"case-1|" + ClockResolution: {Found: true, IsPaused: true},
	}}
	e.ApplyStateEffects(context.Background(), "case-1", "Awaiting Info")

	// entity-service now reports both clocks resumed.
	e.entity = &fakeEntityClockStatus{states: map[string]clockState{
		"case-1|" + ClockWorkaround: {Found: true, IsPaused: false},
		"case-1|" + ClockResolution: {Found: true, IsPaused: false},
	}}
	e.ApplyStateEffects(context.Background(), "case-1", "Work In Progress")

	if meta, _, _ := st.GetClock(context.Background(), "case-1", ClockWorkaround); meta.Paused {
		t.Error("workaround clock still paused after resuming status")
	}
	if meta, _, _ := st.GetClock(context.Background(), "case-1", ClockResolution); meta.Paused {
		t.Error("resolution clock still paused after resuming status")
	}
}

// TestApplyStateEffects_Resume_ShiftsWakeEntriesByTheNewPauseSegment is the
// end-to-end regression for the real incident this package's own
// resumeShift exists to fix: a clock paused across one of its own tiers
// used to lose that tier's alert forever (see processDueMember's old
// behavior, pinned until this change by
// TestTick_PausedClock_DropsWakeEntryWithoutAlerting). Now a resume reads
// entity-service's own accumulated pause_duration and pushes every
// not-yet-alerted tier forward by the newly-completed segment's length.
func TestApplyStateEffects_Resume_ShiftsWakeEntriesByTheNewPauseSegment(t *testing.T) {
	st := newFakeStore()
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})
	createdAt := time.Now()
	e.entity = entityWithCatastrophicDurations("case-1")
	e.RegisterClocks(context.Background(), "case-1", "CATASTROPHIC", createdAt, "CS0001", "", "", "CASE", "", "", "")

	before := map[string]time.Time{
		ClockWorkaround: st.wake[wakeMember("case-1", ClockWorkaround, 50)],
		ClockResolution: st.wake[wakeMember("case-1", ClockResolution, 50)],
	}

	e.ApplyStateEffects(context.Background(), "case-1", "Awaiting Info")
	// entity-service's own CSM-native engine has, by the time this Kafka
	// event is processed, already accumulated 2 hours of pause_duration for
	// this clock in its own durable row.
	e.entity = &fakeEntityClockStatus{states: map[string]clockState{
		"case-1|workaround": {Found: true, PauseDurationSeconds: 7200},
		"case-1|resolution": {Found: true, PauseDurationSeconds: 7200},
	}}

	e.ApplyStateEffects(context.Background(), "case-1", "Work In Progress")

	for _, ct := range []string{ClockWorkaround, ClockResolution} {
		got := st.wake[wakeMember("case-1", ct, 50)]
		want := before[ct].Add(2 * time.Hour)
		if !got.Equal(want) {
			t.Errorf("%s 50%% tier due at %v after resume, want %v (shifted by the 2h pause)", ct, got, want)
		}
		meta, _, _ := st.GetClock(context.Background(), "case-1", ct)
		if meta.ShiftedPauseSeconds != 7200 {
			t.Errorf("%s ShiftedPauseSeconds = %d, want 7200", ct, meta.ShiftedPauseSeconds)
		}
		if meta.Paused {
			t.Errorf("%s still marked paused after resume", ct)
		}
	}
	// response is never touched by ApplyStateEffects at all.
	if _, exists := st.clocks["case-1|response"]; !exists {
		t.Fatal("response clock missing from fake store")
	}
}

// TestApplyStateEffects_Resume_BusinessDayClock_RecomputesWakeTimesRatherThanShiftingFlat
// is the regression test for a real, PR-review-found bug: a business-day
// clock's wake entries used to be shifted by a FLAT wall-clock pause delta
// (ShiftWake's own ZINCRBY), while entity-service computes a business-day
// clock's real due instant as AddBusinessDuration(start, duration +
// businessPause) -- a flat increment and a business-day-aware recomputation
// disagree by however much of the pause segment actually fell on a weekend.
// This clock is registered with a 116-hour ('WSO2 Business days') resolution
// duration, started Monday 2024-01-08 00:00 America/New_York, and paused
// across a weekend-spanning segment; the 100% tier's wake time after resume
// must equal AddBusinessDuration(start, duration+businessPause), not
// start+duration shifted by the pause's flat wall-clock length.
func TestApplyStateEffects_Resume_BusinessDayClock_RecomputesWakeTimesRatherThanShiftingFlat(t *testing.T) {
	st := newFakeStore()
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})
	startedAt := time.Date(2024, 1, 8, 0, 0, 0, 0, mustLoadLocation(t, "America/New_York")) // a Monday
	duration := 116 * time.Hour

	e.entity = &fakeEntityClockStatus{states: map[string]clockState{
		"case-1|" + ClockResolution: {Found: true, DurationSeconds: int64(duration.Seconds()), Schedule: slaScheduleWSO2BusinessDays},
	}}
	e.RegisterClocks(context.Background(), "case-1", "CATASTROPHIC", startedAt, "CS0001", "", "", "CASE", "", "", "")

	e.ApplyStateEffects(context.Background(), "case-1", "Awaiting Info")
	// entity-service's own CSM-native engine has, by the time this Kafka
	// event is processed, already accumulated a business-hours-aware pause
	// total for this clock -- spanning a weekend, so it differs from the
	// flat wall-clock pause length.
	businessPause := 8 * time.Hour
	e.entity = &fakeEntityClockStatus{states: map[string]clockState{
		"case-1|" + ClockResolution: {
			Found: true, DurationSeconds: int64(duration.Seconds()), Schedule: slaScheduleWSO2BusinessDays,
			BusinessPauseDurationSeconds: int64(businessPause.Seconds()),
		},
	}}

	e.ApplyStateEffects(context.Background(), "case-1", "Work In Progress")

	got := st.wake[wakeMember("case-1", ClockResolution, 100)]
	want := businessdays.AddBusinessDuration(startedAt, duration+businessPause)
	if !got.Equal(want) {
		t.Errorf("resolution 100%% tier due at %v after resume, want %v (business-day-recomputed, not flat-shifted)", got, want)
	}

	meta, _, _ := st.GetClock(context.Background(), "case-1", ClockResolution)
	if meta.ShiftedPauseSeconds != int64(businessPause.Seconds()) {
		t.Errorf("ShiftedPauseSeconds = %d, want %d (the business pause total, not a flat delta)", meta.ShiftedPauseSeconds, int64(businessPause.Seconds()))
	}
}

func mustLoadLocation(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatalf("time.LoadLocation(%q): %v", name, err)
	}
	return loc
}

// TestApplyStateEffects_Resume_NoEntityClient_SkipsShiftWithoutPanicking
// confirms the fail-safe posture documented on resumeShift/entityPauseStatus:
// with no entity client wired up, a status change that would otherwise
// resume a currently-paused clock still clears the paused flag (fail-open
// default) and resumeShift's own pause-duration lookup is skipped without
// panicking.
func TestApplyStateEffects_Resume_NoEntityClient_SkipsShiftWithoutPanicking(t *testing.T) {
	st := newFakeStore()
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})
	e.entity = entityWithCatastrophicDurations("case-1")
	e.RegisterClocks(context.Background(), "case-1", "CATASTROPHIC", time.Now(), "CS0001", "", "", "CASE", "", "", "")
	// Pause the clock directly (bypassing ApplyStateEffects' own
	// entity-based pause detection, which is not what this test is about)
	// to set up the "currently paused" precondition a resume needs.
	if _, err := st.SetPaused(context.Background(), "case-1", ClockWorkaround, true, ""); err != nil {
		t.Fatalf("seed pause: %v", err)
	}

	e.entity = nil
	e.ApplyStateEffects(context.Background(), "case-1", "Work In Progress")

	if meta, _, _ := st.GetClock(context.Background(), "case-1", ClockWorkaround); meta.Paused {
		t.Error("workaround clock still paused after resuming with no entity client wired up")
	}
}

// --- CompleteResponseClock ---

func TestCompleteResponseClock_AdvancesToTier100(t *testing.T) {
	st := newFakeStore()
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})
	e.entity = entityWithCatastrophicDurations("case-1")
	e.RegisterClocks(context.Background(), "case-1", "CATASTROPHIC", time.Now(), "CS0001", "", "", "CASE", "", "", "")

	e.CompleteResponseClock(context.Background(), "case-1")

	meta, _, _ := st.GetClock(context.Background(), "case-1", ClockResponse)
	if meta.AlertedTier != 100 {
		t.Errorf("response AlertedTier = %d, want 100", meta.AlertedTier)
	}
}

// --- PauseWorkaroundClock ---

// TestPauseWorkaroundClock_SetsPaused is the regression test for a real,
// reported bug found reviewing entity-service's own matching fix: this
// engine used to force-complete (AdvanceAlertedTier to 100 -- a one-way
// ratchet nothing can undo) the workaround clock on workaroundProvided:true,
// matching entity-service's own now-fixed CompleteWorkaroundClock hook. The
// real WORKAROUND-target policies pause this clock on that same signal,
// they don't complete it, so this engine's independent copy of the same old
// mistake had to be fixed the same way: PAUSE, not complete.
func TestPauseWorkaroundClock_SetsPaused(t *testing.T) {
	st := newFakeStore()
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})
	e.entity = entityWithCatastrophicDurations("case-1")
	e.RegisterClocks(context.Background(), "case-1", "CATASTROPHIC", time.Now(), "CS0001", "", "", "CASE", "", "", "")

	if err := e.PauseWorkaroundClock(context.Background(), "case-1"); err != nil {
		t.Fatalf("PauseWorkaroundClock() error = %v", err)
	}

	meta, _, _ := st.GetClock(context.Background(), "case-1", ClockWorkaround)
	if !meta.Paused {
		t.Error("workaround clock Paused = false, want true")
	}
	if meta.AlertedTier != 0 {
		t.Errorf("workaround AlertedTier = %d, want 0 -- a pause must not touch the alerted-tier cursor the way the old force-complete did", meta.AlertedTier)
	}
}

// TestPauseWorkaroundClock_StoreFailure_ReturnsError confirms a store
// failure here is still returned, not just logged, so
// dispatch.handleWorkaroundProvided can fail the record for a retry instead
// of silently acknowledging a pause that was never actually applied.
func TestPauseWorkaroundClock_StoreFailure_ReturnsError(t *testing.T) {
	st := newFakeStore()
	st.failSetPaused = true
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})
	e.entity = entityWithCatastrophicDurations("case-1")
	e.RegisterClocks(context.Background(), "case-1", "CATASTROPHIC", time.Now(), "CS0001", "", "", "CASE", "", "", "")

	if err := e.PauseWorkaroundClock(context.Background(), "case-1"); err == nil {
		t.Fatal("expected PauseWorkaroundClock() to return an error on a store failure, got nil")
	}
}

// --- Tick / processDueMember ---

func TestTick_AlertsADueTierAndRemovesTheWakeEntry(t *testing.T) {
	st := newFakeStore()
	chat := &fakeChat{}
	pub := &fakePublisher{}
	e := newTestEngine(st, chat, pub)

	past := time.Now().Add(-time.Minute)
	st.clocks["case-1|response"] = ClockMeta{CaseNumber: "CS0001", Team: "Team Nova", StartedAt: past}
	st.wake[wakeMember("case-1", "response", 50)] = past

	if err := e.Tick(context.Background(), time.Now()); err != nil {
		t.Fatalf("Tick() error = %v, want nil", err)
	}

	if pub.calls != 1 {
		t.Errorf("publish calls = %d, want 1", pub.calls)
	}
	if len(chat.calls) != 1 || chat.calls[0].tier != "50" {
		t.Fatalf("chat calls = %+v, want exactly one call for tier 50", chat.calls)
	}
	if _, stillWaiting := st.wake[wakeMember("case-1", "response", 50)]; stillWaiting {
		t.Error("wake entry not removed after a successful alert")
	}
	meta, _, _ := st.GetClock(context.Background(), "case-1", "response")
	if meta.AlertedTier != 50 {
		t.Errorf("AlertedTier = %d, want 50 after alerting", meta.AlertedTier)
	}
}

// TestTick_BreachAlert_IncidentMonitorFallbackRetargetsToSLADefault is the
// regression test for the SLA-breach-alert-specific webhook split: a case
// with no team-specific Chat space resolves to chataudience.IncidentMonitor
// (fakeChat's default HasAudienceSpace), but sendBreachAlert must post it
// under chataudience.SLADefault instead -- a separate incoming webhook into
// the same Google Chat space, not a different space -- so the shared
// Incident Monitor webhook no longer carries SLA breach traffic at all.
func TestTick_BreachAlert_IncidentMonitorFallbackRetargetsToSLADefault(t *testing.T) {
	st := newFakeStore()
	chat := &fakeChat{}
	pub := &fakePublisher{}
	e := newTestEngine(st, chat, pub)

	past := time.Now().Add(-time.Minute)
	st.clocks["case-1|response"] = ClockMeta{CaseNumber: "CS0001", StartedAt: past}
	st.wake[wakeMember("case-1", "response", 50)] = past

	if err := e.Tick(context.Background(), time.Now()); err != nil {
		t.Fatalf("Tick() error = %v, want nil", err)
	}
	if len(chat.calls) != 1 {
		t.Fatalf("chat calls = %+v, want exactly one", chat.calls)
	}
	if got := chat.calls[0].audience; got != "SLA Default" {
		t.Errorf("audience = %q, want %q (the Incident Monitor fallback must retarget to the SLA webhook)", got, "SLA Default")
	}
}

// TestTick_BreachAlert_RealTeamAudienceIsNotRetargeted confirms the
// retargeting above is scoped to the literal IncidentMonitor fallback only
// -- a case whose team has its own configured Chat space must still post
// there under the team's own name, unaffected by the SLADefault split.
func TestTick_BreachAlert_RealTeamAudienceIsNotRetargeted(t *testing.T) {
	st := newFakeStore()
	chat := &fakeChat{spaces: map[string]bool{"Team Nova": true}}
	pub := &fakePublisher{}
	e := newTestEngine(st, chat, pub)

	past := time.Now().Add(-time.Minute)
	st.clocks["case-1|response"] = ClockMeta{CaseNumber: "CS0001", Team: "Team Nova", StartedAt: past}
	st.wake[wakeMember("case-1", "response", 50)] = past

	if err := e.Tick(context.Background(), time.Now()); err != nil {
		t.Fatalf("Tick() error = %v, want nil", err)
	}
	if len(chat.calls) != 1 {
		t.Fatalf("chat calls = %+v, want exactly one", chat.calls)
	}
	if got := chat.calls[0].audience; got != "Team Nova" {
		t.Errorf("audience = %q, want %q (a real team's own space must not be retargeted)", got, "Team Nova")
	}
}

// TestTick_BreachAlert_OnboardingProjectRoutesToBothTeamAndOnboarding is the
// regression test for a real, reported gap: sendBreachAlert used to call
// chataudience.Resolve with isEvaluationAccount/onboardingStatus hardcoded
// to false/"", so an onboarding-stage case's SLA breach Chat alert never
// reached the Onboarding space at all, regardless of the project's real
// onboarding_status. Those two facts now come from the same GetClockState
// call already made for the stale-alert check (state.IsEvaluationAccount/
// state.ProjectOnboardingStatus) -- and chataudience.Resolve now adds the
// Onboarding space on top of the case's own team space (both the team
// actually working the case and whoever is running the onboarding should
// see the alert -- see that function's own doc comment).
func TestTick_BreachAlert_OnboardingProjectRoutesToBothTeamAndOnboarding(t *testing.T) {
	st := newFakeStore()
	chat := &fakeChat{spaces: map[string]bool{"Team Nova": true, "Onboarding": true}}
	pub := &fakePublisher{}
	e := newTestEngine(st, chat, pub)
	past := time.Now().Add(-time.Minute)
	e.entity = &fakeEntityClockStatus{states: map[string]clockState{
		"case-1|response": {Found: true, Stage: "IN_PROGRESS", StartedOn: &past, ProjectOnboardingStatus: "IN_PROGRESS"},
	}}

	st.clocks["case-1|response"] = ClockMeta{CaseNumber: "CS0001", Team: "Team Nova", StartedAt: past}
	st.wake[wakeMember("case-1", "response", 50)] = past

	if err := e.Tick(context.Background(), time.Now()); err != nil {
		t.Fatalf("Tick() error = %v, want nil", err)
	}
	if len(chat.calls) != 2 {
		t.Fatalf("chat calls = %+v, want exactly two (the team's own space and Onboarding)", chat.calls)
	}
	gotAudiences := map[string]bool{chat.calls[0].audience: true, chat.calls[1].audience: true}
	if !gotAudiences["Team Nova"] || !gotAudiences["Onboarding"] {
		t.Errorf("audiences = %v, want both %q and %q", gotAudiences, "Team Nova", "Onboarding")
	}
}

// TestTick_ServiceRequestBreach_SkipsChatAndEmailButKeepsPublishAndCursor
// guards the product decision that a service request's SLA breach stays
// UI-only: the account's default CRE team (ClockMeta.Team) is often not the
// SRE group actually working the SR, so a chat/email alert here was a
// reported false-signal problem. The tier is still claimed, published and
// advanced exactly as for any other case type -- only the Chat card and the
// two breach emails are suppressed.
func TestTick_ServiceRequestBreach_SkipsChatAndEmailButKeepsPublishAndCursor(t *testing.T) {
	st := newFakeStore()
	chat := &fakeChat{}
	pub := &fakePublisher{}
	email := &fakeEmail{}
	e := newTestEngine(st, chat, pub)
	e.email = email
	past := time.Now().Add(-time.Minute)
	e.entity = &fakeEntityClockStatus{states: map[string]clockState{
		"case-1|response": {
			Found: true, IsActive: true, Stage: "IN_PROGRESS", StartedOn: &past,
			AssigneeName: "Jane Doe", AssigneeEmail: "jane@example.com",
			TeamEmail: "team-nova@example.com", BusinessElapsedPercent: 50,
		},
	}}

	st.clocks["case-1|response"] = ClockMeta{CaseNumber: "CS0001", Team: "Team Nova", CaseType: "SERVICE_REQUEST", StartedAt: past}
	st.wake[wakeMember("case-1", "response", 50)] = past

	if err := e.Tick(context.Background(), time.Now()); err != nil {
		t.Fatalf("Tick() error = %v, want nil", err)
	}
	if len(chat.calls) != 0 {
		t.Errorf("chat calls = %+v, want none for a service request", chat.calls)
	}
	if len(email.calls) != 0 {
		t.Errorf("email calls = %+v, want none for a service request", email.calls)
	}
	if pub.calls != 1 {
		t.Errorf("publish calls = %d, want 1 -- sla.tier_reached still publishes, the UI still reflects the breach", pub.calls)
	}
	if _, stillWaiting := st.wake[wakeMember("case-1", "response", 50)]; stillWaiting {
		t.Error("wake entry not removed")
	}
	meta, _, _ := st.GetClock(context.Background(), "case-1", "response")
	if meta.AlertedTier != 50 {
		t.Errorf("AlertedTier = %d, want 50 -- bookkeeping is unaffected by the chat/email suppression", meta.AlertedTier)
	}
}

// TestTick_MigrationEngagementBreach_SkipsChatAndEmailButKeepsPublishAndCursor
// guards the product decision that a migration engagement's SLA breach is
// frustration-detection-only: a clock can get attached to an engagement via
// entity-service's own clock re-evaluation (no case_type gate there, unlike
// clock registration at creation), and once that happens its breach must
// not also page the case's team Chat space/inbox the normal way. Same
// bookkeeping-unaffected shape as the SERVICE_REQUEST skip.
func TestTick_MigrationEngagementBreach_SkipsChatAndEmailButKeepsPublishAndCursor(t *testing.T) {
	st := newFakeStore()
	chat := &fakeChat{}
	pub := &fakePublisher{}
	email := &fakeEmail{}
	e := newTestEngine(st, chat, pub)
	e.email = email
	past := time.Now().Add(-time.Minute)
	e.entity = &fakeEntityClockStatus{states: map[string]clockState{
		"case-1|response": {
			Found: true, IsActive: true, Stage: "IN_PROGRESS", StartedOn: &past,
			AssigneeName: "Jane Doe", AssigneeEmail: "jane@example.com",
			TeamEmail: "team-nova@example.com", BusinessElapsedPercent: 50,
		},
	}}

	st.clocks["case-1|response"] = ClockMeta{CaseNumber: "CS0001", Team: "Team Nova", CaseType: "ENGAGEMENT", EngagementType: "migration", StartedAt: past}
	st.wake[wakeMember("case-1", "response", 50)] = past

	if err := e.Tick(context.Background(), time.Now()); err != nil {
		t.Fatalf("Tick() error = %v, want nil", err)
	}
	if len(chat.calls) != 0 {
		t.Errorf("chat calls = %+v, want none for a migration engagement", chat.calls)
	}
	if len(email.calls) != 0 {
		t.Errorf("email calls = %+v, want none for a migration engagement", email.calls)
	}
	if pub.calls != 1 {
		t.Errorf("publish calls = %d, want 1 -- sla.tier_reached still publishes, the UI still reflects the breach", pub.calls)
	}
	if _, stillWaiting := st.wake[wakeMember("case-1", "response", 50)]; stillWaiting {
		t.Error("wake entry not removed")
	}
	meta, _, _ := st.GetClock(context.Background(), "case-1", "response")
	if meta.AlertedTier != 50 {
		t.Errorf("AlertedTier = %d, want 50 -- bookkeeping is unaffected by the chat/email suppression", meta.AlertedTier)
	}
}

// TestTick_SLANotificationsDisabled_SkipsChatButKeepsPublishAndCursor guards
// SLA_EMAIL_SENDING_ENABLED=false: no Chat card, but verifyTierStillDue's
// own entity-service lookup still happens (it runs in processDueMember,
// before sendBreachAlert ever checks the flag — this tier must be confirmed
// genuinely due before it's published/logged as reached at all, regardless
// of whether notifications are even enabled), and once confirmed, the event
// is still published and the tier is still marked alerted and removed from
// the wake index, so re-enabling cannot replay it.
func TestTick_SLANotificationsDisabled_SkipsChatButKeepsPublishAndCursor(t *testing.T) {
	st := newFakeStore()
	chat := &fakeChat{}
	pub := &fakePublisher{}
	ent := &fakeEntityClockStatus{}
	e := newTestEngine(st, chat, pub)
	e.slaEmailSendingEnabled = false
	e.entity = ent

	past := time.Now().Add(-time.Minute)
	st.clocks["case-1|response"] = ClockMeta{CaseNumber: "CS0001", Team: "Team Nova", StartedAt: past}
	st.wake[wakeMember("case-1", "response", 50)] = past

	if err := e.Tick(context.Background(), time.Now()); err != nil {
		t.Fatalf("Tick() error = %v, want nil", err)
	}
	if len(chat.calls) != 0 {
		t.Errorf("chat calls = %+v, want none when SLA notifications are disabled", chat.calls)
	}
	if len(ent.calls) != 1 {
		t.Errorf("entity lookups = %v, want exactly one -- verifyTierStillDue runs regardless of the notifications flag", ent.calls)
	}
	if pub.calls != 1 {
		t.Errorf("publish calls = %d, want 1 (entity-service had no record of this clock, which fails open and still publishes)", pub.calls)
	}
	if _, stillWaiting := st.wake[wakeMember("case-1", "response", 50)]; stillWaiting {
		t.Error("wake entry not removed")
	}
	meta, _, _ := st.GetClock(context.Background(), "case-1", "response")
	if meta.AlertedTier != 50 {
		t.Errorf("AlertedTier = %d, want 50 (cursor advances so re-enable does not flood)", meta.AlertedTier)
	}
}

// fakeEntityClockStatus is an entityClockStatusClient test double.
type fakeEntityClockStatus struct {
	// states, keyed by "<caseID>|<clockType>", answers GetClockState; a key
	// this map doesn't mention defaults to clockState{Found: false} (never
	// registered in entity-service), so a test only needs to name the clock
	// it specifically cares about.
	states map[string]clockState
	// statesBySLAID, keyed by slaID alone, is checked FIRST when the caller
	// passes a non-empty slaID -- models the real entity-service behavior a
	// non-empty slaId query parameter narrows to (an exact row), as opposed
	// to states' own "whichever row is most recently started" default,
	// which real GetClockState falls back to only for an empty slaID. Lets
	// a test simulate two policies backing the same (caseID, clockType) --
	// one terminal, one still genuinely due -- and prove the right one is
	// consulted when the caller knows which row it means.
	statesBySLAID map[string]clockState
	err           error
	calls         []string // "<caseID>|<clockType>", in call order
	// slaIDs records the slaID each GetClockState call was made with, in
	// the same order as calls -- lets a test assert that the right call
	// site passed meta.SLAID through (or passed "" where it deliberately
	// should, e.g. refreshAndReconcileClock's own discovery lookup).
	slaIDs []string
}

func (f *fakeEntityClockStatus) GetClockState(_ context.Context, caseID, clockType, slaID string) (clockState, error) {
	f.calls = append(f.calls, caseID+"|"+clockType)
	f.slaIDs = append(f.slaIDs, slaID)
	if f.err != nil {
		return clockState{}, f.err
	}
	if slaID != "" {
		// Mirrors the real entity-service: a non-empty slaId that matches no
		// row for this (workItemId, target) reports Found=false, never the
		// case/type default -- a test that passes a wrong or stale slaID
		// must see a miss, not have it silently pass by matching whatever
		// the ambiguous default happens to be.
		state, ok := f.statesBySLAID[slaID]
		if !ok {
			return clockState{Found: false}, nil
		}
		return state, nil
	}
	return f.states[caseID+"|"+clockType], nil
}

// flakyThenFoundEntityClockStatus answers "not found" for the first
// notFoundCalls lookups of a given (caseID, clockType), then found -- a
// fixture for the entity-service-hasn't-registered-the-clock-yet race
// getClockStateWithRetry exists to close.
type flakyThenFoundEntityClockStatus struct {
	notFoundCalls int
	calls         int
	found         clockState
}

func (f *flakyThenFoundEntityClockStatus) GetClockState(_ context.Context, caseID, clockType, slaID string) (clockState, error) {
	f.calls++
	if f.calls <= f.notFoundCalls {
		return clockState{Found: false}, nil
	}
	return f.found, nil
}

func TestGetClockStateWithRetry(t *testing.T) {
	t.Run("found on the first attempt makes no extra calls", func(t *testing.T) {
		entity := &flakyThenFoundEntityClockStatus{notFoundCalls: 0, found: clockState{Found: true, DurationSeconds: 900}}
		state, err := getClockStateWithRetry(context.Background(), entity, "case-1", "response", "")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !state.Found || entity.calls != 1 {
			t.Errorf("state.Found=%v calls=%d, want Found=true calls=1", state.Found, entity.calls)
		}
	})

	t.Run("not found once then found succeeds within the retry budget", func(t *testing.T) {
		entity := &flakyThenFoundEntityClockStatus{notFoundCalls: 1, found: clockState{Found: true, DurationSeconds: 900}}
		start := time.Now()
		state, err := getClockStateWithRetry(context.Background(), entity, "case-1", "response", "")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !state.Found {
			t.Error("state.Found = false, want true after the retry catches up")
		}
		if entity.calls != entityClockStateRetryAttempts {
			t.Errorf("calls = %d, want exactly %d (found on the last allowed attempt)", entity.calls, entityClockStateRetryAttempts)
		}
		if elapsed := time.Since(start); elapsed < entityClockStateRetryDelay {
			t.Errorf("elapsed = %v, want at least one retry delay (%v)", elapsed, entityClockStateRetryDelay)
		}
	})

	t.Run("never found returns the last not-found answer after exhausting retries", func(t *testing.T) {
		entity := &flakyThenFoundEntityClockStatus{notFoundCalls: 1000}
		state, err := getClockStateWithRetry(context.Background(), entity, "case-1", "response", "")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if state.Found {
			t.Error("state.Found = true, want false -- this clock genuinely never registers")
		}
		if entity.calls != entityClockStateRetryAttempts {
			t.Errorf("calls = %d, want exactly %d (the full retry budget, then give up)", entity.calls, entityClockStateRetryAttempts)
		}
	})

	t.Run("a lookup error is returned immediately, never retried", func(t *testing.T) {
		entity := &fakeEntityClockStatus{err: errors.New("entity-service unreachable")}
		_, err := getClockStateWithRetry(context.Background(), entity, "case-1", "response", "")
		if err == nil {
			t.Fatal("expected an error")
		}
		if len(entity.calls) != 1 {
			t.Errorf("calls = %d, want exactly 1 (an error is not retried by this helper)", len(entity.calls))
		}
	})
}

// TestRegisterClocks_ClockNotYetRegistered_RetriesAndThenRegistersIt is the
// regression test for the publish-before-register race: entity-service
// publishes case.created before its own SLA engine has registered the
// case's clocks (see sn_case_service.go's own CreateCase), so this Kafka
// consumer's very first GetClockState read can land before that write has
// happened. RegisterClocks must not give up on the first "not found".
func TestRegisterClocks_ClockNotYetRegistered_RetriesAndThenRegistersIt(t *testing.T) {
	st := newFakeStore()
	e := newTestEngine(st, nil, nil)
	e.entity = &flakyThenFoundEntityClockStatus{
		notFoundCalls: 1,
		found:         clockState{Found: true, DurationSeconds: int64((15 * time.Minute).Seconds())},
	}

	e.RegisterClocks(context.Background(), "case-1", "CATASTROPHIC", time.Now(), "CS001", "WSO2-1", "Title", "case", "", "API Manager", "Team Nova")

	meta, found, err := st.GetClock(context.Background(), "case-1", ClockResponse)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !found {
		t.Fatal("expected the response clock to be registered once the retry sees it as found")
	}
	if meta.CaseNumber != "CS001" {
		t.Errorf("CaseNumber = %q, want CS001", meta.CaseNumber)
	}
}

// TestTick_EntityServiceReportsClockAlreadyResolved_SuppressesTheAlert is the
// regression guard for the real, reproduced incident this check exists for:
// this engine's own Redis copy of a clock (AlertedTier still 0) disagreeing
// with entity-service's own durable record (the clock has actually already
// completed, e.g. a case closed or a qualifying comment landed, but the
// Redis-side AdvanceAlertedTier write that should have recorded that was
// lost) must not produce a false breach alert. verifyTierStillDue runs
// BEFORE alertTier, so a confirmed-stale tier publishes no Kafka
// sla.tier_reached event and logs no "sla tier reached" line either -- only
// the bookkeeping that marks the tier done (AdvanceAlertedTier, RemoveWake)
// still happens, so a later tier for the same clock isn't re-checked and
// re-suppressed from scratch.
func TestTick_EntityServiceReportsClockAlreadyResolved_SuppressesTheAlert(t *testing.T) {
	st := newFakeStore()
	chat := &fakeChat{}
	pub := &fakePublisher{}
	e := newTestEngine(st, chat, pub)
	past := time.Now().Add(-time.Minute)
	e.entity = &fakeEntityClockStatus{states: map[string]clockState{
		"case-1|response": {Found: true, IsActive: false, Stage: "ACHIEVED", HasBreached: false, StartedOn: &past},
	}}

	st.clocks["case-1|response"] = ClockMeta{CaseNumber: "CS0001", Team: "Team Nova", StartedAt: past}
	st.wake[wakeMember("case-1", "response", 100)] = past

	if err := e.Tick(context.Background(), time.Now()); err != nil {
		t.Fatalf("Tick() error = %v, want nil", err)
	}

	if len(chat.calls) != 0 {
		t.Errorf("chat calls = %+v, want none -- entity-service reports this clock already resolved with no breach", chat.calls)
	}
	if pub.calls != 0 {
		t.Errorf("publish calls = %d, want 0 -- a confirmed-stale tier must publish no sla.tier_reached event either, not just skip the chat send", pub.calls)
	}
	if _, stillWaiting := st.wake[wakeMember("case-1", "response", 100)]; stillWaiting {
		t.Error("wake entry not removed even though the alert was suppressed")
	}
	meta, _, _ := st.GetClock(context.Background(), "case-1", "response")
	if meta.AlertedTier != 100 {
		t.Errorf("AlertedTier = %d, want 100 -- a confirmed-resolved clock must still be marked done so a later tier for the same clock isn't re-checked and re-suppressed from scratch", meta.AlertedTier)
	}
}

// TestTick_EntityServicePausedButRedisDidNotKnow_DefersRatherThanFinishing is
// the regression guard for a CodeRabbit-caught bug: an earlier version of
// this check finished (AdvanceAlertedTier + RemoveWake) a tier suppressed for
// ANY reason, including a clock entity-service reports as currently paused —
// permanently losing that tier's alert, since the clock will genuinely reach
// it later once resumed. The fix: a paused clock's tier claim is released and
// its wake entry left exactly where it is, so the real crossing is still
// caught once resumeShift (triggered separately, by the eventual resume
// event) recomputes its due instant.
func TestTick_EntityServicePausedButRedisDidNotKnow_DefersRatherThanFinishing(t *testing.T) {
	st := newFakeStore()
	chat := &fakeChat{}
	pub := &fakePublisher{}
	e := newTestEngine(st, chat, pub)
	past := time.Now().Add(-time.Minute)
	e.entity = &fakeEntityClockStatus{states: map[string]clockState{
		"case-1|response": {Found: true, IsPaused: true, HasBreached: false, StartedOn: &past},
	}}

	st.clocks["case-1|response"] = ClockMeta{CaseNumber: "CS0001", StartedAt: past}
	wakeAt := time.Now().Add(-time.Minute)
	st.wake[wakeMember("case-1", "response", 50)] = wakeAt

	if err := e.Tick(context.Background(), time.Now()); err != nil {
		t.Fatalf("Tick() error = %v, want nil", err)
	}
	if len(chat.calls) != 0 {
		t.Errorf("chat calls = %+v, want none -- the clock is currently paused", chat.calls)
	}
	if pub.calls != 0 {
		t.Errorf("publish calls = %d, want 0", pub.calls)
	}
	gotWakeAt, stillPresent := st.wake[wakeMember("case-1", "response", 50)]
	if !stillPresent {
		t.Fatal("wake entry was removed, want it left pending for the real crossing once the clock resumes")
	}
	if !gotWakeAt.Equal(wakeAt) {
		t.Errorf("wake entry due time = %v, want unchanged %v -- a paused clock's wake entry is only ever moved by resumeShift", gotWakeAt, wakeAt)
	}
	meta, _, _ := st.GetClock(context.Background(), "case-1", "response")
	if meta.AlertedTier != 0 {
		t.Errorf("AlertedTier = %d, want 0 -- this tier was never actually reached, it must not be finalized", meta.AlertedTier)
	}
	if !meta.Paused {
		t.Error("meta.Paused = false, want true -- the self-heal must still correct this engine's own redis copy")
	}
	if st.claims[tierClaimKey("case-1", "response", 50, past)] {
		t.Error("tier claim still held, want it released so a future tick (once resumed) can claim it for real")
	}
}

// TestTick_EntityServiceDurationMathShowsTierNotYetDue_DefersAndReschedules
// is the regression guard for the second CodeRabbit finding on the same
// check: comparing against entity-service's own live elapsed PERCENTAGE
// could not distinguish a genuinely-0% fresh clock from a percentage that
// just wasn't populated, risking a suppressed genuine alert. The fix checks
// real time math instead -- StartedOn plus this tier's own fraction of the
// real policy duration plus the clock's completed pause total -- and, when
// that puts the real due instant still in the future, reschedules the wake
// entry there rather than just leaving a stale, premature one in place.
func TestTick_EntityServiceDurationMathShowsTierNotYetDue_DefersAndReschedules(t *testing.T) {
	st := newFakeStore()
	chat := &fakeChat{}
	pub := &fakePublisher{}
	e := newTestEngine(st, chat, pub)
	startedOn := time.Now().Add(-10 * time.Minute)
	duration := 4 * time.Hour
	e.entity = &fakeEntityClockStatus{statesBySLAID: map[string]clockState{
		"row-1": {
			Found: true, IsActive: true, Stage: "IN_PROGRESS", HasBreached: false,
			StartedOn: &startedOn, DurationSeconds: int64(duration.Seconds()),
		},
	}}

	st.clocks["case-1|response"] = ClockMeta{CaseNumber: "CS0001", SLAID: "row-1", StartedAt: startedOn}
	staleWakeAt := time.Now().Add(-time.Minute)
	st.wake[wakeMember("case-1", "response", 50)] = staleWakeAt

	if err := e.Tick(context.Background(), time.Now()); err != nil {
		t.Fatalf("Tick() error = %v, want nil", err)
	}
	if len(chat.calls) != 0 {
		t.Errorf("chat calls = %+v, want none -- the real due instant for tier 50 is still in the future", chat.calls)
	}
	if pub.calls != 0 {
		t.Errorf("publish calls = %d, want 0", pub.calls)
	}
	wantDueAt := startedOn.Add(duration / 2)
	gotDueAt, stillPresent := st.wake[wakeMember("case-1", "response", 50)]
	if !stillPresent {
		t.Fatal("wake entry was removed, want it rescheduled to its real due instant")
	}
	if diff := gotDueAt.Sub(wantDueAt); diff < -time.Second || diff > time.Second {
		t.Errorf("rescheduled wake due time = %v, want %v (startedOn + tier's fraction of the real duration)", gotDueAt, wantDueAt)
	}
	if !gotDueAt.After(staleWakeAt) {
		t.Errorf("rescheduled wake due time = %v, want later than the stale original %v", gotDueAt, staleWakeAt)
	}
	meta, _, _ := st.GetClock(context.Background(), "case-1", "response")
	if meta.AlertedTier != 0 {
		t.Errorf("AlertedTier = %d, want 0 -- this tier was never actually reached, it must not be finalized", meta.AlertedTier)
	}
	if st.claims[tierClaimKey("case-1", "response", 50, startedOn)] {
		t.Error("tier claim still held, want it released so the rescheduled wake can be claimed for real once it comes due")
	}
}

// TestTick_NotYetDueReschedule_ThenResume_ShiftsOnlyByTheNewPauseSegment is
// the regression test for a real production delay: a 50% wake found early
// (an earlier resume's shift had not landed) was rescheduled to its real due
// instant -- start plus half the duration plus the pause total so far -- but
// the clock's shifted-pause baseline was left behind. The next resume diffed
// entity-service's new total against that stale baseline and pushed the
// already-realigned wake forward by the whole earlier pause a second time:
// the 50% alert went out about nine and a half hours late, and the 75% wake
// landed past the instant the workaround was provided, so it never fired.
// The reschedule now writes the baseline with the scores and brings the
// other pending tiers along, so a resume afterwards moves every wake by the
// new segment only.
func TestTick_NotYetDueReschedule_ThenResume_ShiftsOnlyByTheNewPauseSegment(t *testing.T) {
	st := newFakeStore()
	chat := &fakeChat{}
	e := newTestEngine(st, chat, &fakePublisher{})
	now := weekdayDaytime
	startedOn := now.Add(-20 * time.Hour)
	duration := 24 * time.Hour
	pausedSoFar := 10 * time.Hour
	running := clockState{
		Found: true, IsActive: true, Stage: "IN_PROGRESS",
		StartedOn: &startedOn, DurationSeconds: int64(duration.Seconds()),
		PauseDurationSeconds: int64(pausedSoFar.Seconds()),
	}
	entity := &fakeEntityClockStatus{statesBySLAID: map[string]clockState{"row-1": running}}
	e.entity = entity

	// The 50% wake is due now although the clock has 10h of pause behind it;
	// 75% and 100% still sit where registration put them (never shifted
	// either).
	st.clocks["case-1|workaround"] = ClockMeta{CaseNumber: "CS0001", SLAID: "row-1", StartedAt: startedOn, Schedule: "24 x 7"}
	st.wake[wakeMember("case-1", ClockWorkaround, 50)] = now.Add(-time.Minute)
	st.wake[wakeMember("case-1", ClockWorkaround, 75)] = startedOn.Add(duration * 3 / 4)
	st.wake[wakeMember("case-1", ClockWorkaround, 100)] = startedOn.Add(duration)

	if err := e.Tick(context.Background(), now); err != nil {
		t.Fatalf("Tick() error = %v", err)
	}
	if len(chat.calls) != 0 {
		t.Fatalf("chat calls = %+v, want none: the real 50%% instant is still 2h away", chat.calls)
	}
	for tier, want := range map[int]time.Time{
		50:  startedOn.Add(duration/2 + pausedSoFar),
		75:  startedOn.Add(duration*3/4 + pausedSoFar),
		100: startedOn.Add(duration + pausedSoFar),
	} {
		if got := st.wake[wakeMember("case-1", ClockWorkaround, tier)]; !got.Equal(want) {
			t.Errorf("after the reschedule, %d%% wake = %v, want %v", tier, got, want)
		}
	}
	meta, _, _ := st.GetClock(context.Background(), "case-1", ClockWorkaround)
	if meta.ShiftedPauseSeconds != int64(pausedSoFar.Seconds()) {
		t.Fatalf("ShiftedPauseSeconds after the reschedule = %d, want %d (the pause the new scores already carry)", meta.ShiftedPauseSeconds, int64(pausedSoFar.Seconds()))
	}
	if meta.AlertedTier != 0 {
		t.Fatalf("AlertedTier = %d, want 0", meta.AlertedTier)
	}

	// A later 30-minute pause ends: entity-service reports the whole total,
	// and the resume must move every wake by that segment only.
	segment := 30 * time.Minute
	running.PauseDurationSeconds = int64((pausedSoFar + segment).Seconds())
	entity.statesBySLAID["row-1"] = running
	e.ApplyStateEffects(context.Background(), "case-1", "Work In Progress")

	for tier, want := range map[int]time.Time{
		50:  startedOn.Add(duration/2 + pausedSoFar + segment),
		75:  startedOn.Add(duration*3/4 + pausedSoFar + segment),
		100: startedOn.Add(duration + pausedSoFar + segment),
	} {
		if got := st.wake[wakeMember("case-1", ClockWorkaround, tier)]; !got.Equal(want) {
			t.Errorf("after the resume, %d%% wake = %v, want %v (shifted by the 30m segment only, not by the 10h again)", tier, got, want)
		}
	}
	meta, _, _ = st.GetClock(context.Background(), "case-1", ClockWorkaround)
	if meta.ShiftedPauseSeconds != int64((pausedSoFar + segment).Seconds()) {
		t.Errorf("ShiftedPauseSeconds after the resume = %d, want %d", meta.ShiftedPauseSeconds, int64((pausedSoFar+segment).Seconds()))
	}
}

// TestTick_NotYetDueReschedule_LeavesAnAlertedTierAlone covers the
// reschedule of a later tier: with 50% already alerted (its member gone), an
// early 75% wake realigns 75% and 100% only, and the removed 50% member is
// not brought back.
func TestTick_NotYetDueReschedule_LeavesAnAlertedTierAlone(t *testing.T) {
	st := newFakeStore()
	chat := &fakeChat{}
	e := newTestEngine(st, chat, &fakePublisher{})
	now := weekdayDaytime
	startedOn := now.Add(-20 * time.Hour)
	duration := 24 * time.Hour
	pausedSoFar := 4 * time.Hour
	e.entity = &fakeEntityClockStatus{statesBySLAID: map[string]clockState{
		"row-1": {
			Found: true, IsActive: true, Stage: "IN_PROGRESS",
			StartedOn: &startedOn, DurationSeconds: int64(duration.Seconds()),
			PauseDurationSeconds: int64(pausedSoFar.Seconds()),
		},
	}}
	st.clocks["case-1|workaround"] = ClockMeta{CaseNumber: "CS0001", SLAID: "row-1", StartedAt: startedOn, AlertedTier: 50}
	st.wake[wakeMember("case-1", ClockWorkaround, 75)] = now.Add(-time.Minute)
	st.wake[wakeMember("case-1", ClockWorkaround, 100)] = startedOn.Add(duration)

	if err := e.Tick(context.Background(), now); err != nil {
		t.Fatalf("Tick() error = %v", err)
	}
	if len(chat.calls) != 0 {
		t.Fatalf("chat calls = %+v, want none", chat.calls)
	}
	if _, back := st.wake[wakeMember("case-1", ClockWorkaround, 50)]; back {
		t.Error("the already-alerted 50% member was resurrected")
	}
	for tier, want := range map[int]time.Time{
		75:  startedOn.Add(duration*3/4 + pausedSoFar),
		100: startedOn.Add(duration + pausedSoFar),
	} {
		if got := st.wake[wakeMember("case-1", ClockWorkaround, tier)]; !got.Equal(want) {
			t.Errorf("%d%% wake = %v, want %v", tier, got, want)
		}
	}
	meta, _, _ := st.GetClock(context.Background(), "case-1", ClockWorkaround)
	if meta.AlertedTier != 50 || meta.ShiftedPauseSeconds != int64(pausedSoFar.Seconds()) {
		t.Errorf("meta = alertedTier %d, shiftedPause %d; want 50 and %d", meta.AlertedTier, meta.ShiftedPauseSeconds, int64(pausedSoFar.Seconds()))
	}
}

// TestTick_NotYetDueReschedule_EmptySLAID_SiblingClock_LeavesWakesAlone: a
// clock tracked without an SLAID has an unqualified lookup that returns the
// most recently started row, here a 48h sibling policy's clock started one
// second later (inside the incarnation tolerance). Realigning from it would
// move the tracked 24h clock's 75% and 100% wakes to the sibling's schedule,
// so the pending wakes must stay exactly where they are.
func TestTick_NotYetDueReschedule_EmptySLAID_SiblingClock_LeavesWakesAlone(t *testing.T) {
	st := newFakeStore()
	chat := &fakeChat{}
	e := newTestEngine(st, chat, &fakePublisher{})
	now := weekdayDaytime
	startedOn := now.Add(-20 * time.Hour)
	siblingStartedOn := startedOn.Add(time.Second)
	duration := 24 * time.Hour
	e.entity = &fakeEntityClockStatus{states: map[string]clockState{
		"case-1|workaround": {
			Found: true, IsActive: true, Stage: "IN_PROGRESS",
			StartedOn: &siblingStartedOn, DurationSeconds: int64((48 * time.Hour).Seconds()),
		},
	}}
	st.clocks["case-1|workaround"] = ClockMeta{CaseNumber: "CS0001", StartedAt: startedOn, AlertedTier: 50}
	wake75 := now.Add(-time.Minute)
	wake100 := startedOn.Add(duration)
	st.wake[wakeMember("case-1", ClockWorkaround, 75)] = wake75
	st.wake[wakeMember("case-1", ClockWorkaround, 100)] = wake100

	if err := e.Tick(context.Background(), now); err != nil {
		t.Fatalf("Tick() error = %v", err)
	}
	if len(chat.calls) != 0 {
		t.Fatalf("chat calls = %+v, want none", chat.calls)
	}
	for tier, want := range map[int]time.Time{75: wake75, 100: wake100} {
		if got := st.wake[wakeMember("case-1", ClockWorkaround, tier)]; !got.Equal(want) {
			t.Errorf("%d%% wake = %v, want %v (unchanged)", tier, got, want)
		}
	}
}

// TestTick_NotYetDueReschedule_BusinessDayClock_RecordsTheBusinessPauseAsBaseline
// covers the 'WSO2 Business days' schedule: the realigned scores come from
// AddBusinessDuration(start, fraction + businessPause), the formula
// resumeShiftBusinessDays uses, and the baseline recorded with them is the
// business pause (the unit that path reads back), not the flat wall-clock
// total -- so the resume that follows recomputes from the right figure.
func TestTick_NotYetDueReschedule_BusinessDayClock_RecordsTheBusinessPauseAsBaseline(t *testing.T) {
	st := newFakeStore()
	chat := &fakeChat{}
	e := newTestEngine(st, chat, &fakePublisher{})
	now := weekdayDaytime // a Wednesday
	startedOn := time.Date(2026, time.October, 12, 12, 0, 0, 0, time.UTC) // the Monday before
	duration := 72 * time.Hour
	businessPause := 6 * time.Hour
	flatPause := 54 * time.Hour // spans the weekend before, so it differs from the business figure
	running := clockState{
		Found: true, IsActive: true, Stage: "IN_PROGRESS", Schedule: slaScheduleWSO2BusinessDays,
		StartedOn: &startedOn, DurationSeconds: int64(duration.Seconds()),
		PauseDurationSeconds: int64(flatPause.Seconds()), BusinessPauseDurationSeconds: int64(businessPause.Seconds()),
	}
	entity := &fakeEntityClockStatus{statesBySLAID: map[string]clockState{"row-1": running}}
	e.entity = entity
	st.clocks["case-1|resolution"] = ClockMeta{CaseNumber: "CS0001", SLAID: "row-1", StartedAt: startedOn, Schedule: slaScheduleWSO2BusinessDays}
	st.wake[wakeMember("case-1", ClockResolution, 50)] = now.Add(-time.Minute)
	st.wake[wakeMember("case-1", ClockResolution, 100)] = businessdays.AddBusinessDuration(startedOn, duration)

	if err := e.Tick(context.Background(), now); err != nil {
		t.Fatalf("Tick() error = %v", err)
	}
	if len(chat.calls) != 0 {
		t.Fatalf("chat calls = %+v, want none", chat.calls)
	}
	if got, want := st.wake[wakeMember("case-1", ClockResolution, 50)], businessdays.AddBusinessDuration(startedOn, duration/2+businessPause); !got.Equal(want) {
		t.Errorf("50%% wake = %v, want %v", got, want)
	}
	meta, _, _ := st.GetClock(context.Background(), "case-1", ClockResolution)
	if meta.ShiftedPauseSeconds != int64(businessPause.Seconds()) {
		t.Fatalf("ShiftedPauseSeconds = %d, want %d (the business pause, not the flat %d)", meta.ShiftedPauseSeconds, int64(businessPause.Seconds()), int64(flatPause.Seconds()))
	}

	moreBusinessPause := 2 * time.Hour
	running.BusinessPauseDurationSeconds = int64((businessPause + moreBusinessPause).Seconds())
	running.PauseDurationSeconds = int64((flatPause + moreBusinessPause).Seconds())
	entity.statesBySLAID["row-1"] = running
	e.ApplyStateEffects(context.Background(), "case-1", "Work In Progress")

	for tier, want := range map[int]time.Time{
		50:  businessdays.AddBusinessDuration(startedOn, duration/2+businessPause+moreBusinessPause),
		100: businessdays.AddBusinessDuration(startedOn, duration+businessPause+moreBusinessPause),
	} {
		if got := st.wake[wakeMember("case-1", ClockResolution, tier)]; !got.Equal(want) {
			t.Errorf("after the resume, %d%% wake = %v, want %v", tier, got, want)
		}
	}
}

// TestTick_NotYetDueReschedule_MediumResolution_UsesTheWeekendRolledSpan
// pins that the realignment and the due check use the span registration used:
// a MEDIUM resolution clock on a flat schedule that starts on a Saturday
// registers its tiers over 216h (168h rolled to the Monday), not 168h. With
// 30h of pause the tiers are due at 138h/192h/246h; computing them from the
// unrolled 168h gave 114h/156h/198h, which also let the 50% wake be
// confirmed as reached at 116h.
func TestTick_NotYetDueReschedule_MediumResolution_UsesTheWeekendRolledSpan(t *testing.T) {
	st := newFakeStore()
	chat := &fakeChat{}
	e := newTestEngine(st, chat, &fakePublisher{})
	startedOn := time.Date(2026, time.October, 10, 4, 0, 0, 0, time.UTC) // a Saturday
	now := startedOn.Add(116 * time.Hour)
	e.now = func() time.Time { return now }
	duration := 168 * time.Hour
	span := 216 * time.Hour
	pause := 30 * time.Hour
	e.entity = &fakeEntityClockStatus{statesBySLAID: map[string]clockState{
		"row-1": {
			Found: true, IsActive: true, Stage: "IN_PROGRESS",
			StartedOn: &startedOn, DurationSeconds: int64(duration.Seconds()),
			PauseDurationSeconds: int64(pause.Seconds()),
		},
	}}
	st.clocks["case-1|resolution"] = ClockMeta{CaseNumber: "CS0001", SLAID: "row-1", Priority: "MEDIUM", StartedAt: startedOn}
	st.wake[wakeMember("case-1", ClockResolution, 50)] = now.Add(-time.Minute)
	st.wake[wakeMember("case-1", ClockResolution, 75)] = startedOn.Add(span * 3 / 4)
	st.wake[wakeMember("case-1", ClockResolution, 100)] = startedOn.Add(span)

	if err := e.Tick(context.Background(), now); err != nil {
		t.Fatalf("Tick() error = %v", err)
	}
	if len(chat.calls) != 0 {
		t.Fatalf("chat calls = %+v, want none: the real 50%% instant (138h) is still 22h away", chat.calls)
	}
	for tier, want := range map[int]time.Time{
		50:  startedOn.Add(span/2 + pause),
		75:  startedOn.Add(span*3/4 + pause),
		100: startedOn.Add(span + pause),
	} {
		if got := st.wake[wakeMember("case-1", ClockResolution, tier)]; !got.Equal(want) {
			t.Errorf("%d%% wake = %v, want %v", tier, got, want)
		}
	}
}

// TestResumeShift_BusyClaim_RetriesWithFreshState pins that a resume refused
// because a realignment holds the clock's claim is retried, and that the retry
// re-reads the clock and entity-service rather than reusing its first delta:
// while the claim was held the pause total grew from 10h to 11h.
func TestResumeShift_BusyClaim_RetriesWithFreshState(t *testing.T) {
	old := resumeShiftBusyDelay
	resumeShiftBusyDelay = time.Millisecond
	defer func() { resumeShiftBusyDelay = old }()

	st := newFakeStore()
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})
	startedOn := weekdayDaytime.Add(-13 * time.Hour)
	state := clockState{
		Found: true, IsActive: true, Stage: "IN_PROGRESS",
		StartedOn: &startedOn, DurationSeconds: int64((24 * time.Hour).Seconds()),
		PauseDurationSeconds: int64((10 * time.Hour).Seconds()),
	}
	entity := &fakeEntityClockStatus{states: map[string]clockState{"case-1|workaround": state}}
	e.entity = entity
	st.clocks["case-1|workaround"] = ClockMeta{CaseNumber: "CS0001", StartedAt: startedOn, Schedule: "24 x 7"}
	member := wakeMember("case-1", ClockWorkaround, 50)
	st.wake[member] = startedOn.Add(12 * time.Hour)
	st.busyShifts = 1
	st.onBusy = func() {
		state.PauseDurationSeconds = int64((11 * time.Hour).Seconds())
		entity.states["case-1|workaround"] = state
	}

	e.resumeShift(context.Background(), "case-1", ClockWorkaround)

	if got, want := st.wake[member], startedOn.Add(12*time.Hour+11*time.Hour); !got.Equal(want) {
		t.Errorf("50%% wake = %v, want %v (shifted once by the fresh 11h total)", got, want)
	}
	if got := st.clocks["case-1|workaround"].ShiftedPauseSeconds; got != int64((11 * time.Hour).Seconds()) {
		t.Errorf("ShiftedPauseSeconds = %d, want 39600", got)
	}
	if len(entity.calls) != 2 {
		t.Errorf("entity-service lookups = %d, want 2 (one per attempt)", len(entity.calls))
	}
}

// resumeRetryFixture is a flat 24h workaround clock registered 13h ago with
// its wakes at registration time and nothing shifted yet.
func resumeRetryFixture(t *testing.T, pause time.Duration) (*Engine, *fakeStore, *fakeEntityClockStatus, time.Time) {
	t.Helper()
	old := resumeShiftBusyDelay
	resumeShiftBusyDelay = time.Millisecond
	t.Cleanup(func() { resumeShiftBusyDelay = old })
	st := newFakeStore()
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})
	startedOn := weekdayDaytime.Add(-13 * time.Hour)
	entity := &fakeEntityClockStatus{states: map[string]clockState{"case-1|workaround": {
		Found: true, IsActive: true, Stage: "IN_PROGRESS",
		StartedOn: &startedOn, DurationSeconds: int64((24 * time.Hour).Seconds()),
		PauseDurationSeconds: int64(pause.Seconds()),
	}}}
	e.entity = entity
	st.clocks["case-1|workaround"] = ClockMeta{CaseNumber: "CS0001", StartedAt: startedOn, Schedule: "24 x 7"}
	for _, tier := range tierSequence {
		st.wake[wakeMember("case-1", ClockWorkaround, tier)] = startedOn.Add(tierFraction(24*time.Hour, tier))
	}
	return e, st, entity, startedOn
}

// TestResumeShift_BaselineMovedByARealignment_RetriesForTheRemainingSegment: a
// resume reads baseline 0 and a 10h+1s total; a realignment then writes the
// scores for 10h and sets the baseline to 10h, so the resume's claim is
// refused as stale. The retry re-reads and applies the 1s that is left; it
// used to give up and leave that second out of the scores.
func TestResumeShift_BaselineMovedByARealignment_RetriesForTheRemainingSegment(t *testing.T) {
	e, st, entity, startedOn := resumeRetryFixture(t, 10*time.Hour+time.Second)
	st.beforeWrite = func() {
		for _, tier := range tierSequence {
			st.wake[wakeMember("case-1", ClockWorkaround, tier)] = startedOn.Add(tierFraction(24*time.Hour, tier) + 10*time.Hour)
		}
		meta := st.clocks["case-1|workaround"]
		meta.ShiftedPauseSeconds = int64((10 * time.Hour).Seconds())
		st.clocks["case-1|workaround"] = meta
	}

	e.resumeShift(context.Background(), "case-1", ClockWorkaround)

	for _, tier := range tierSequence {
		want := startedOn.Add(tierFraction(24*time.Hour, tier) + 10*time.Hour + time.Second)
		if got := st.wake[wakeMember("case-1", ClockWorkaround, tier)]; !got.Equal(want) {
			t.Errorf("%d%% wake = %v, want %v (the realigned 10h plus the remaining 1s)", tier, got, want)
		}
	}
	if got := st.clocks["case-1|workaround"].ShiftedPauseSeconds; got != 36001 {
		t.Errorf("ShiftedPauseSeconds = %d, want 36001", got)
	}
	if len(entity.calls) != 2 {
		t.Errorf("entity-service lookups = %d, want 2", len(entity.calls))
	}
}

// TestResumeShift_AlreadyAppliedElsewhere_RetriesOnceAndChangesNothing: the
// baseline the resume read was already moved, with the scores, by an
// identical resume; the retry sees no remaining delta and writes nothing.
func TestResumeShift_AlreadyAppliedElsewhere_RetriesOnceAndChangesNothing(t *testing.T) {
	e, st, entity, startedOn := resumeRetryFixture(t, 10*time.Hour)
	shifted := map[string]time.Time{}
	st.beforeWrite = func() {
		for _, tier := range tierSequence {
			m := wakeMember("case-1", ClockWorkaround, tier)
			st.wake[m] = startedOn.Add(tierFraction(24*time.Hour, tier) + 10*time.Hour)
			shifted[m] = st.wake[m]
		}
		meta := st.clocks["case-1|workaround"]
		meta.ShiftedPauseSeconds = int64((10 * time.Hour).Seconds())
		st.clocks["case-1|workaround"] = meta
	}

	e.resumeShift(context.Background(), "case-1", ClockWorkaround)

	for m, want := range shifted {
		if got := st.wake[m]; !got.Equal(want) {
			t.Errorf("%s = %v, want %v (unchanged)", m, got, want)
		}
	}
	if len(entity.calls) != 2 {
		t.Errorf("entity-service lookups = %d, want 2 (the read, then one retry that exits)", len(entity.calls))
	}
}

// TestResumeShift_BaselineMovedOnABusinessDayClock_Retries is the same for the
// 'WSO2 Business days' path, which writes absolute scores.
func TestResumeShift_BaselineMovedOnABusinessDayClock_Retries(t *testing.T) {
	old := resumeShiftBusyDelay
	resumeShiftBusyDelay = time.Millisecond
	defer func() { resumeShiftBusyDelay = old }()
	st := newFakeStore()
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})
	startedOn := time.Date(2026, time.October, 12, 12, 0, 0, 0, time.UTC)
	duration := 72 * time.Hour
	e.entity = &fakeEntityClockStatus{states: map[string]clockState{"case-1|resolution": {
		Found: true, IsActive: true, Stage: "IN_PROGRESS", Schedule: slaScheduleWSO2BusinessDays,
		StartedOn: &startedOn, DurationSeconds: int64(duration.Seconds()),
		BusinessPauseDurationSeconds: int64((7 * time.Hour).Seconds()),
	}}}
	st.clocks["case-1|resolution"] = ClockMeta{CaseNumber: "CS0001", StartedAt: startedOn, Schedule: slaScheduleWSO2BusinessDays}
	for _, tier := range []int{50, 100} {
		st.wake[wakeMember("case-1", ClockResolution, tier)] = businessdays.AddBusinessDuration(startedOn, tierFraction(duration, tier))
	}
	st.beforeWrite = func() {
		for _, tier := range []int{50, 100} {
			st.wake[wakeMember("case-1", ClockResolution, tier)] = businessdays.AddBusinessDuration(startedOn, tierFraction(duration, tier)+6*time.Hour)
		}
		meta := st.clocks["case-1|resolution"]
		meta.ShiftedPauseSeconds = int64((6 * time.Hour).Seconds())
		st.clocks["case-1|resolution"] = meta
	}
	st.busyShifts = 0

	e.resumeShift(context.Background(), "case-1", ClockResolution)

	for _, tier := range []int{50, 100} {
		want := businessdays.AddBusinessDuration(startedOn, tierFraction(duration, tier)+7*time.Hour)
		if got := st.wake[wakeMember("case-1", ClockResolution, tier)]; !got.Equal(want) {
			t.Errorf("%d%% wake = %v, want %v (the full 7h business pause)", tier, got, want)
		}
	}
	if got := st.clocks["case-1|resolution"].ShiftedPauseSeconds; got != int64((7 * time.Hour).Seconds()) {
		t.Errorf("ShiftedPauseSeconds = %d, want 25200", got)
	}
}

// TestResumeShift_ReplacedClock_IsNotRetried: a refusal for a replaced clock
// is final, the resume was about a clock that no longer exists.
func TestResumeShift_ReplacedClock_IsNotRetried(t *testing.T) {
	e, st, entity, startedOn := resumeRetryFixture(t, 10*time.Hour)
	st.beforeWrite = func() {
		meta := st.clocks["case-1|workaround"]
		meta.StartedAt = startedOn.Add(time.Hour)
		st.clocks["case-1|workaround"] = meta
	}

	e.resumeShift(context.Background(), "case-1", ClockWorkaround)

	if len(entity.calls) != 1 {
		t.Errorf("entity-service lookups = %d, want 1 (no retry)", len(entity.calls))
	}
}

// TestResumeShift_BusyClaim_GivesUpAfterTheBoundedAttempts pins the bound.
func TestResumeShift_BusyClaim_GivesUpAfterTheBoundedAttempts(t *testing.T) {
	old := resumeShiftBusyDelay
	resumeShiftBusyDelay = time.Millisecond
	defer func() { resumeShiftBusyDelay = old }()

	st := newFakeStore()
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})
	startedOn := weekdayDaytime.Add(-13 * time.Hour)
	entity := &fakeEntityClockStatus{states: map[string]clockState{"case-1|workaround": {
		Found: true, IsActive: true, StartedOn: &startedOn, DurationSeconds: 86400, PauseDurationSeconds: 3600,
	}}}
	e.entity = entity
	st.clocks["case-1|workaround"] = ClockMeta{StartedAt: startedOn}
	st.busyShifts = 100

	e.resumeShift(context.Background(), "case-1", ClockWorkaround)

	if len(entity.calls) != resumeShiftBusyAttempts {
		t.Errorf("attempts = %d, want %d", len(entity.calls), resumeShiftBusyAttempts)
	}
}

// TestTick_EntityServiceConfirmsClockStillActive_StillSendsTheAlert proves
// the new check is not a blanket suppression -- a clock entity-service
// still considers live (the overwhelmingly common case: a real, ongoing
// SLA warning or breach) must alert exactly as before this check existed.
func TestTick_EntityServiceConfirmsClockStillActive_StillSendsTheAlert(t *testing.T) {
	st := newFakeStore()
	chat := &fakeChat{}
	pub := &fakePublisher{}
	e := newTestEngine(st, chat, pub)
	past := time.Now().Add(-time.Minute)
	e.entity = &fakeEntityClockStatus{states: map[string]clockState{
		"case-1|response": {Found: true, IsActive: true, Stage: "IN_PROGRESS", StartedOn: &past, BusinessElapsedPercent: 50},
	}}

	st.clocks["case-1|response"] = ClockMeta{CaseNumber: "CS0001", StartedAt: past}
	st.wake[wakeMember("case-1", "response", 50)] = past

	if err := e.Tick(context.Background(), time.Now()); err != nil {
		t.Fatalf("Tick() error = %v, want nil", err)
	}
	if len(chat.calls) == 0 {
		t.Error("chat calls = none, want at least one -- entity-service confirms this clock is still active")
	}
}

// TestTick_BreachEmail_SendsToAssigneeAndTeam is the regression test for the
// restored SLA breach email reaction: once GetClockState resolves an
// assignee and a team email for this clock (the same call sendBreachAlert
// already makes for its own stale-alert check), sendBreachEmails sends one
// email to each, on top of the Chat card.
func TestTick_BreachEmail_SendsToAssigneeAndTeam(t *testing.T) {
	st := newFakeStore()
	chat := &fakeChat{}
	pub := &fakePublisher{}
	email := &fakeEmail{}
	e := newTestEngine(st, chat, pub)
	e.email = email
	past := time.Now().Add(-time.Minute)
	e.entity = &fakeEntityClockStatus{states: map[string]clockState{
		"case-1|response": {
			Found: true, IsActive: true, Stage: "IN_PROGRESS", StartedOn: &past,
			AssigneeName: "Jane Doe", AssigneeEmail: "jane@example.com",
			TeamEmail: "team-nova@example.com", TeamLeadName: "Lead Person",
			BusinessElapsedPercent: 50,
		},
	}}

	st.clocks["case-1|response"] = ClockMeta{CaseNumber: "CS0001", Team: "Team Nova", StartedAt: past}
	st.wake[wakeMember("case-1", "response", 50)] = past

	if err := e.Tick(context.Background(), time.Now()); err != nil {
		t.Fatalf("Tick() error = %v, want nil", err)
	}
	if len(email.calls) != 2 {
		t.Fatalf("email calls = %+v, want exactly 2 (assignee + team)", email.calls)
	}
	if got := email.calls[0].to; len(got) != 1 || got[0] != "jane@example.com" {
		t.Errorf("first email to = %v, want [jane@example.com]", got)
	}
	if got := email.calls[1].to; len(got) != 1 || got[0] != "team-nova@example.com" {
		t.Errorf("second email to = %v, want [team-nova@example.com]", got)
	}
}

// americasWindowInstant is a Wednesday at 22:30 IST (within the 9 PM-6 AM
// overnight coverage window, chataudience.isAmericasCoverageWindow), the
// same base day as weekdayDaytime so it's unambiguously not a weekend.
var americasWindowInstant = time.Date(2026, time.October, 14, 17, 0, 0, 0, time.UTC)

// TestTick_BreachEmail_AmericasWindowAlsoEmailsTheConfiguredAmericasTeam
// confirms sendBreachEmails sends a third, separate email to
// slaBreachAmericasTeamKey's resolved group_email during the Americas
// overnight coverage window, alongside (not instead of) the assignee/team
// emails.
func TestTick_BreachEmail_AmericasWindowAlsoEmailsTheConfiguredAmericasTeam(t *testing.T) {
	st := newFakeStore()
	chat := &fakeChat{}
	pub := &fakePublisher{}
	email := &fakeEmail{}
	e := newTestEngine(st, chat, pub)
	e.now = func() time.Time { return americasWindowInstant }
	e.email = email
	e.SetTeamGroupEmails(map[string]string{"americas_cre_team": "americas-cre@example.test"})
	past := time.Now().Add(-time.Minute)
	e.entity = &fakeEntityClockStatus{states: map[string]clockState{
		"case-1|response": {
			Found: true, IsActive: true, Stage: "IN_PROGRESS", StartedOn: &past,
			AssigneeName: "Jane Doe", AssigneeEmail: "jane@example.com",
			TeamEmail: "team-nova@example.com", TeamLeadName: "Lead Person",
			BusinessElapsedPercent: 50,
		},
	}}

	st.clocks["case-1|response"] = ClockMeta{CaseNumber: "CS0001", Team: "Team Nova", StartedAt: past}
	st.wake[wakeMember("case-1", "response", 50)] = past

	if err := e.Tick(context.Background(), time.Now()); err != nil {
		t.Fatalf("Tick() error = %v, want nil", err)
	}
	if len(email.calls) != 3 {
		t.Fatalf("email calls = %+v, want exactly 3 (assignee + team + americas)", email.calls)
	}
	if got := email.calls[2].to; len(got) != 1 || got[0] != "americas-cre@example.test" {
		t.Errorf("third email to = %v, want [americas-cre@example.test]", got)
	}
}

// TestTick_BreachEmail_OutsideAmericasWindow_NoThirdEmail confirms the same
// setup sends only the usual two emails outside the overnight window.
func TestTick_BreachEmail_OutsideAmericasWindow_NoThirdEmail(t *testing.T) {
	st := newFakeStore()
	chat := &fakeChat{}
	pub := &fakePublisher{}
	email := &fakeEmail{}
	e := newTestEngine(st, chat, pub) // now defaults to weekdayDaytime, outside the window
	e.email = email
	e.SetTeamGroupEmails(map[string]string{"americas_cre_team": "americas-cre@example.test"})
	past := time.Now().Add(-time.Minute)
	e.entity = &fakeEntityClockStatus{states: map[string]clockState{
		"case-1|response": {
			Found: true, IsActive: true, Stage: "IN_PROGRESS", StartedOn: &past,
			AssigneeName: "Jane Doe", AssigneeEmail: "jane@example.com",
			TeamEmail: "team-nova@example.com", TeamLeadName: "Lead Person",
			BusinessElapsedPercent: 50,
		},
	}}

	st.clocks["case-1|response"] = ClockMeta{CaseNumber: "CS0001", Team: "Team Nova", StartedAt: past}
	st.wake[wakeMember("case-1", "response", 50)] = past

	if err := e.Tick(context.Background(), time.Now()); err != nil {
		t.Fatalf("Tick() error = %v, want nil", err)
	}
	if len(email.calls) != 2 {
		t.Fatalf("email calls = %+v, want exactly 2 (assignee + team, no americas outside the window)", email.calls)
	}
}

// TestTick_BreachEmail_AmericasWindow_CasesOwnTeamIsTheAmericasTeam_NoDuplicate
// confirms a case whose own team already resolves to the configured
// Americas team's email is not sent the identical breach email twice.
func TestTick_BreachEmail_AmericasWindow_CasesOwnTeamIsTheAmericasTeam_NoDuplicate(t *testing.T) {
	st := newFakeStore()
	chat := &fakeChat{}
	pub := &fakePublisher{}
	email := &fakeEmail{}
	e := newTestEngine(st, chat, pub)
	e.now = func() time.Time { return americasWindowInstant }
	e.email = email
	e.SetTeamGroupEmails(map[string]string{"americas_cre_team": "team-nova@example.com"})
	past := time.Now().Add(-time.Minute)
	e.entity = &fakeEntityClockStatus{states: map[string]clockState{
		"case-1|response": {
			Found: true, IsActive: true, Stage: "IN_PROGRESS", StartedOn: &past,
			AssigneeName: "Jane Doe", AssigneeEmail: "jane@example.com",
			TeamEmail: "team-nova@example.com", TeamLeadName: "Lead Person",
			BusinessElapsedPercent: 50,
		},
	}}

	st.clocks["case-1|response"] = ClockMeta{CaseNumber: "CS0001", Team: "Team Nova", StartedAt: past}
	st.wake[wakeMember("case-1", "response", 50)] = past

	if err := e.Tick(context.Background(), time.Now()); err != nil {
		t.Fatalf("Tick() error = %v, want nil", err)
	}
	if len(email.calls) != 2 {
		t.Fatalf("email calls = %+v, want exactly 2 -- the americas team IS the case's own team, no duplicate", email.calls)
	}
}

// TestTick_BreachEmail_OnboardingSendsToBothCRETeamAndOnboardingTeam is the
// regression test for a CodeRabbit-caught gap in an earlier version of the
// onboarding fix: that version swapped TeamEmail/TeamLeadName to the
// Customer Onboarding team entirely for an onboarding-stage case, which
// paired the ONBOARDING team's lead with the CRE team's own displayed name
// (meta.Team/the Chat card) -- a real, confirmed mismatch. TeamEmail/
// TeamLeadName must always stay the case's real CRE team; OnboardingTeamEmail
// is a genuinely additional "to" address, present only for an onboarding
// project, with no lead-name swap of its own.
func TestTick_BreachEmail_OnboardingSendsToBothCRETeamAndOnboardingTeam(t *testing.T) {
	st := newFakeStore()
	chat := &fakeChat{}
	pub := &fakePublisher{}
	email := &fakeEmail{}
	e := newTestEngine(st, chat, pub)
	e.email = email
	past := time.Now().Add(-time.Minute)
	e.entity = &fakeEntityClockStatus{states: map[string]clockState{
		"case-1|response": {
			Found: true, IsActive: true, Stage: "IN_PROGRESS", StartedOn: &past,
			AssigneeName: "Jane Doe", AssigneeEmail: "jane@example.com",
			TeamEmail: "team-nova@example.com", TeamLeadName: "CRE Lead",
			OnboardingTeamEmail: "onboarding@example.com", ProjectOnboardingStatus: "IN_PROGRESS",
			BusinessElapsedPercent: 50,
		},
	}}

	st.clocks["case-1|response"] = ClockMeta{CaseNumber: "CS0001", Team: "Team Nova", StartedAt: past}
	st.wake[wakeMember("case-1", "response", 50)] = past

	if err := e.Tick(context.Background(), time.Now()); err != nil {
		t.Fatalf("Tick() error = %v, want nil", err)
	}
	if len(email.calls) != 2 {
		t.Fatalf("email calls = %+v, want exactly 2 (assignee + team)", email.calls)
	}
	gotTeamTo := map[string]bool{}
	for _, addr := range email.calls[1].to {
		gotTeamTo[addr] = true
	}
	if len(email.calls[1].to) != 2 || !gotTeamTo["team-nova@example.com"] || !gotTeamTo["onboarding@example.com"] {
		t.Errorf("team email to = %v, want exactly [team-nova@example.com onboarding@example.com]", email.calls[1].to)
	}
}

// TestTick_BreachEmail_UnresolvedRecipientsAreSkipped confirms a case with
// no assignee and a team with no configured group_email sends no email at
// all -- a normal state, not an error.
func TestTick_BreachEmail_UnresolvedRecipientsAreSkipped(t *testing.T) {
	st := newFakeStore()
	chat := &fakeChat{}
	pub := &fakePublisher{}
	email := &fakeEmail{}
	e := newTestEngine(st, chat, pub)
	e.email = email
	past := time.Now().Add(-time.Minute)
	e.entity = &fakeEntityClockStatus{states: map[string]clockState{
		"case-1|response": {Found: true, IsActive: true, Stage: "IN_PROGRESS", StartedOn: &past},
	}}

	st.clocks["case-1|response"] = ClockMeta{CaseNumber: "CS0001", StartedAt: past}
	st.wake[wakeMember("case-1", "response", 50)] = past

	if err := e.Tick(context.Background(), time.Now()); err != nil {
		t.Fatalf("Tick() error = %v, want nil", err)
	}
	if len(email.calls) != 0 {
		t.Errorf("email calls = %+v, want none -- neither recipient resolved", email.calls)
	}
}

// TestTick_BreachEmail_NoEmailClientConfigured_IsANoOp confirms a
// deployment that never wired an email client into the engine (e.email ==
// nil, the zero value every other existing test's own Engine literal
// already leaves it at) sends no email and does not panic, even when
// entity-service resolves a real assignee/team.
func TestTick_BreachEmail_NoEmailClientConfigured_IsANoOp(t *testing.T) {
	st := newFakeStore()
	chat := &fakeChat{}
	pub := &fakePublisher{}
	e := newTestEngine(st, chat, pub)
	past := time.Now().Add(-time.Minute)
	e.entity = &fakeEntityClockStatus{states: map[string]clockState{
		"case-1|response": {Found: true, IsActive: true, Stage: "IN_PROGRESS", StartedOn: &past, AssigneeEmail: "jane@example.com", BusinessElapsedPercent: 50},
	}}

	st.clocks["case-1|response"] = ClockMeta{CaseNumber: "CS0001", StartedAt: past}
	st.wake[wakeMember("case-1", "response", 50)] = past

	if err := e.Tick(context.Background(), time.Now()); err != nil {
		t.Fatalf("Tick() error = %v, want nil", err)
	}
	if len(chat.calls) == 0 {
		t.Error("chat calls = none, want at least one -- the Chat side must be unaffected by no email client being configured")
	}
}

// TestTick_BreachEmail_DebugModeRedirectsToDebugRecipients confirms
// EMAIL_DEBUG_MODE redirects both the assignee and the team email to
// e.emailDebugRecipients instead of the real resolved addresses, with the
// body naming the real intended recipient -- same posture as
// dispatch.Dispatcher's own EMAIL_DEBUG_MODE handling for case.* emails.
func TestTick_BreachEmail_DebugModeRedirectsToDebugRecipients(t *testing.T) {
	st := newFakeStore()
	chat := &fakeChat{}
	pub := &fakePublisher{}
	email := &fakeEmail{}
	e := newTestEngine(st, chat, pub)
	e.email = email
	e.emailDebugMode = true
	e.emailDebugRecipients = []string{"debug@example.com"}
	past := time.Now().Add(-time.Minute)
	e.entity = &fakeEntityClockStatus{states: map[string]clockState{
		"case-1|response": {
			Found: true, IsActive: true, Stage: "IN_PROGRESS", StartedOn: &past,
			AssigneeEmail: "jane@example.com", TeamEmail: "team-nova@example.com",
			BusinessElapsedPercent: 50,
		},
	}}

	st.clocks["case-1|response"] = ClockMeta{CaseNumber: "CS0001", StartedAt: past}
	st.wake[wakeMember("case-1", "response", 50)] = past

	if err := e.Tick(context.Background(), time.Now()); err != nil {
		t.Fatalf("Tick() error = %v, want nil", err)
	}
	if len(email.calls) != 2 {
		t.Fatalf("email calls = %+v, want exactly 2", email.calls)
	}
	for i, c := range email.calls {
		if len(c.to) != 1 || c.to[0] != "debug@example.com" {
			t.Errorf("email.calls[%d].to = %v, want [debug@example.com]", i, c.to)
		}
	}
	if !strings.Contains(email.calls[0].htmlBody, "jane@example.com") {
		t.Error("debug-redirected assignee email body does not name the real intended recipient")
	}
}

// TestTick_BreachEmail_TeamResolvedButNoGroupEmail_DebugModeShowsTeamName
// confirms the one exception to "unresolved recipient is skipped": in debug
// mode, a team that resolved (meta.Team non-empty) but has no group_email
// configured still sends to the debug recipients, naming the team rather
// than being silently skipped -- so team routing itself can be verified in
// a test environment with incomplete team data.
func TestTick_BreachEmail_TeamResolvedButNoGroupEmail_DebugModeShowsTeamName(t *testing.T) {
	st := newFakeStore()
	chat := &fakeChat{}
	pub := &fakePublisher{}
	email := &fakeEmail{}
	e := newTestEngine(st, chat, pub)
	e.email = email
	e.emailDebugMode = true
	e.emailDebugRecipients = []string{"debug@example.com"}
	past := time.Now().Add(-time.Minute)
	e.entity = &fakeEntityClockStatus{states: map[string]clockState{
		"case-1|response": {Found: true, IsActive: true, Stage: "IN_PROGRESS", StartedOn: &past, BusinessElapsedPercent: 50},
	}}

	st.clocks["case-1|response"] = ClockMeta{CaseNumber: "CS0001", Team: "Team Nova", StartedAt: past}
	st.wake[wakeMember("case-1", "response", 50)] = past

	if err := e.Tick(context.Background(), time.Now()); err != nil {
		t.Fatalf("Tick() error = %v, want nil", err)
	}
	if len(email.calls) != 1 {
		t.Fatalf("email calls = %+v, want exactly 1 (team only -- no assignee resolved at all)", email.calls)
	}
	if !strings.Contains(email.calls[0].htmlBody, "Team Nova") {
		t.Error("debug-mode team email body does not name the unresolved team")
	}
}

// TestTick_BreachEmail_SLAEmailSendingDisabled_SendsNoEmailEither confirms
// SLA_EMAIL_SENDING_ENABLED=false (slaEmailSendingEnabled) suppresses the
// breach email exactly as it already suppresses the Chat card -- the same
// single killswitch covers both, per that field's own doc comment.
func TestTick_BreachEmail_SLAEmailSendingDisabled_SendsNoEmailEither(t *testing.T) {
	st := newFakeStore()
	chat := &fakeChat{}
	pub := &fakePublisher{}
	email := &fakeEmail{}
	e := newTestEngine(st, chat, pub)
	e.email = email
	e.slaEmailSendingEnabled = false
	past := time.Now().Add(-time.Minute)
	e.entity = &fakeEntityClockStatus{states: map[string]clockState{
		"case-1|response": {Found: true, IsActive: true, Stage: "IN_PROGRESS", StartedOn: &past, AssigneeEmail: "jane@example.com"},
	}}

	st.clocks["case-1|response"] = ClockMeta{CaseNumber: "CS0001", StartedAt: past}
	st.wake[wakeMember("case-1", "response", 50)] = past

	if err := e.Tick(context.Background(), time.Now()); err != nil {
		t.Fatalf("Tick() error = %v, want nil", err)
	}
	if len(chat.calls) != 0 || len(email.calls) != 0 {
		t.Errorf("chat calls = %d, email calls = %d, want 0/0 -- SLA_EMAIL_SENDING_ENABLED=false suppresses both", len(chat.calls), len(email.calls))
	}
}

// TestTick_EntityServiceReportsResolvedButBreached_StillSendsTheAlert proves
// the suppression is specific to a clean, no-breach resolution -- a clock
// that genuinely DID breach before it was later completed (e.g. an
// engineer's reply came in long after the deadline) is a real violation
// worth reporting, not the false-alarm case this feature exists to catch.
func TestTick_EntityServiceReportsResolvedButBreached_StillSendsTheAlert(t *testing.T) {
	st := newFakeStore()
	chat := &fakeChat{}
	pub := &fakePublisher{}
	e := newTestEngine(st, chat, pub)
	past := time.Now().Add(-time.Minute)
	e.entity = &fakeEntityClockStatus{states: map[string]clockState{
		"case-1|response": {Found: true, IsActive: false, Stage: "ACHIEVED", HasBreached: true, StartedOn: &past},
	}}

	st.clocks["case-1|response"] = ClockMeta{CaseNumber: "CS0001", StartedAt: past}
	st.wake[wakeMember("case-1", "response", 100)] = past

	if err := e.Tick(context.Background(), time.Now()); err != nil {
		t.Fatalf("Tick() error = %v, want nil", err)
	}
	if len(chat.calls) == 0 {
		t.Error("chat calls = none, want at least one -- a resolved clock that genuinely breached is a real violation, not a false alarm")
	}
}

// TestTick_EntityServiceHasNoRecordOfClock_SendsAnywayFailOpen is the
// regression guard for a CodeRabbit-caught gap in an earlier version of this
// check: entity-service's own CSM clock registration is itself best-effort,
// on a different trigger than this engine's Redis registration, so "no row
// found" must never be read as "confirmed resolved" -- it's exactly as
// unconfirmed as a lookup error.
func TestTick_EntityServiceHasNoRecordOfClock_SendsAnywayFailOpen(t *testing.T) {
	st := newFakeStore()
	chat := &fakeChat{}
	pub := &fakePublisher{}
	e := newTestEngine(st, chat, pub)
	e.entity = &fakeEntityClockStatus{} // no states configured -- every lookup reports Found: false

	past := time.Now().Add(-time.Minute)
	st.clocks["case-1|response"] = ClockMeta{CaseNumber: "CS0001", StartedAt: past}
	st.wake[wakeMember("case-1", "response", 50)] = past

	if err := e.Tick(context.Background(), time.Now()); err != nil {
		t.Fatalf("Tick() error = %v, want nil", err)
	}
	if len(chat.calls) == 0 {
		t.Error("chat calls = none, want at least one -- no record in entity-service is unconfirmed, not evidence of resolution")
	}
}

// TestTick_EntityServiceReportsADifferentIncarnation_SendsAnywayFailOpen is
// the regression guard for the other CodeRabbit-caught gap: a severity
// revision cancels the old clock and registers a fresh one for the same
// (case, clockType) pair. entity-service reporting that NEW, currently-active,
// NON-terminal incarnation must not be read as confirming the OLD,
// Redis-tracked incarnation (the one this wake entry is actually about) is
// resolved -- there is nothing conclusive to go on, so this still fails open.
// (A terminal new incarnation is the different, now-fixed case covered by
// TestTick_EntityServiceReportsADifferentIncarnation_ButTerminal_Suppresses
// below -- that one IS conclusive, regardless of which incarnation it is.)
func TestTick_EntityServiceReportsADifferentIncarnation_SendsAnywayFailOpen(t *testing.T) {
	st := newFakeStore()
	chat := &fakeChat{}
	pub := &fakePublisher{}
	e := newTestEngine(st, chat, pub)

	redisStartedAt := time.Now().Add(-4 * time.Hour)
	// entity-service's own row started far more recently than Redis's own
	// copy of this clock -- a different incarnation, well outside
	// clockIncarnationTolerance -- and its stage is still live (IN_PROGRESS,
	// not terminal), so there is genuinely nothing conclusive here.
	entityStartedOn := time.Now().Add(-time.Minute)
	e.entity = &fakeEntityClockStatus{states: map[string]clockState{
		"case-1|response": {Found: true, IsActive: true, Stage: "IN_PROGRESS", HasBreached: false, StartedOn: &entityStartedOn},
	}}

	st.clocks["case-1|response"] = ClockMeta{CaseNumber: "CS0001", StartedAt: redisStartedAt}
	st.wake[wakeMember("case-1", "response", 50)] = redisStartedAt

	if err := e.Tick(context.Background(), time.Now()); err != nil {
		t.Fatalf("Tick() error = %v, want nil", err)
	}
	if len(chat.calls) == 0 {
		t.Error("chat calls = none, want at least one -- a mismatched, still-live incarnation must not confirm this wake entry's own clock is resolved")
	}
}

// TestTick_EntityServiceReportsADifferentIncarnation_ButTerminal_Suppresses
// is the regression guard for a real production false alert: a clock
// cancelled at 59% business-elapsed (a severity change replaced it with a
// fresh incarnation) still sent a 75% breach Chat alert, because the old
// verifyTierStillDue branch ordering let an incarnation mismatch win and
// fail open before the terminal-stage check ever ran. A terminal,
// non-breached stage is conclusive regardless of which incarnation it
// belongs to -- there is no live clock left to alert about either way -- so
// this must suppress even though entity-service's row is a different
// incarnation from this wake entry's own.
//
// meta.SLAID is set here, matching the real production scenario: by the
// time a severity change's own ReviseClocks call has run (synchronously, in
// the same Handle call that triggered it), the clock's own SLAID is already
// known, so GetClockState is asked about this EXACT row, not entity-service's
// ambiguous "most recently started" default -- see
// TestTick_EmptySLAID_DifferentIncarnationButTerminal_StillFailsOpen for the
// (deliberately different) empty-SLAID case this does NOT cover.
func TestTick_EntityServiceReportsADifferentIncarnation_ButTerminal_Suppresses(t *testing.T) {
	st := newFakeStore()
	chat := &fakeChat{}
	pub := &fakePublisher{}
	e := newTestEngine(st, chat, pub)

	const rowID = "the-cancelled-row"
	redisStartedAt := time.Now().Add(-4 * time.Hour)
	entityStartedOn := time.Now().Add(-time.Minute)
	e.entity = &fakeEntityClockStatus{statesBySLAID: map[string]clockState{
		rowID: {Found: true, IsActive: false, Stage: "CANCELLED", HasBreached: false, StartedOn: &entityStartedOn, ID: rowID},
	}}

	st.clocks["case-1|response"] = ClockMeta{CaseNumber: "CS0001", StartedAt: redisStartedAt, SLAID: rowID}
	st.wake[wakeMember("case-1", "response", 50)] = redisStartedAt

	if err := e.Tick(context.Background(), time.Now()); err != nil {
		t.Fatalf("Tick() error = %v, want nil", err)
	}
	if len(chat.calls) != 0 {
		t.Errorf("chat calls = %d, want 0 -- a cancelled, non-breached clock must never alert, whatever incarnation it is", len(chat.calls))
	}
	if pub.calls != 0 {
		t.Errorf("publisher calls = %d, want 0", pub.calls)
	}
}

// TestTick_EmptySLAID_DifferentIncarnationButTerminal_StillFailsOpen is the
// regression guard for a second CodeRabbit-caught gap in the fix above: the
// terminal-check-first branch only applies when meta.SLAID is non-empty --
// for a clock Redis hasn't learned an SLAID for yet (predates this field, or
// was registered before its first reconciliation), GetClockState falls back
// to entity-service's own ambiguous "most recently started" row. entity-service
// genuinely lets two policies both have a live clock on the same target at
// once (confirmed live, not theoretical), so that ambiguous row could be a
// terminal SIBLING policy's, not the one this wake entry is actually about.
// Without this guard, the terminal check would wrongly finalize a
// still-genuinely-due tier and lose its alert permanently (finishTier
// advances the cursor). This must instead fall through to the
// incarnation-mismatch check and fail open -- exactly the behavior this
// whole verifyTierStillDue check had before the SLAID mechanism existed, so
// an empty-SLAID clock is no worse off than it always was.
func TestTick_EmptySLAID_DifferentIncarnationButTerminal_StillFailsOpen(t *testing.T) {
	st := newFakeStore()
	chat := &fakeChat{}
	pub := &fakePublisher{}
	e := newTestEngine(st, chat, pub)

	redisStartedAt := time.Now().Add(-4 * time.Hour)
	entityStartedOn := time.Now().Add(-time.Minute)
	e.entity = &fakeEntityClockStatus{states: map[string]clockState{
		// The slaID-less default answers with a terminal row -- but since
		// meta.SLAID is empty below, this must NOT be trusted as "this
		// wake entry's own clock is resolved": it could be an unrelated
		// sibling policy's row.
		"case-1|response": {Found: true, IsActive: false, Stage: "CANCELLED", HasBreached: false, StartedOn: &entityStartedOn},
	}}

	st.clocks["case-1|response"] = ClockMeta{CaseNumber: "CS0001", StartedAt: redisStartedAt} // SLAID left empty
	st.wake[wakeMember("case-1", "response", 50)] = redisStartedAt

	if err := e.Tick(context.Background(), time.Now()); err != nil {
		t.Fatalf("Tick() error = %v, want nil", err)
	}
	if len(chat.calls) == 0 {
		t.Error("chat calls = none, want at least one -- with no SLAID to disambiguate, a terminal row must not be trusted as this wake entry's own clock; must fail open")
	}
}

// TestTick_TwoPoliciesOnTheSameTarget_SLAIDPicksTheRightOne is the
// regression guard for the CodeRabbit-flagged gap in the fix above:
// GetClockState's own "most recently started row" default cannot tell two
// policies that both have a genuinely open clock on the same (case,
// clockType) target apart -- confirmed live, not theoretical (staging and
// production both show RESPONSE/RESOLUTION cases with more than one
// simultaneously-active policy). Without a row id, a terminal SIBLING
// policy's row answering for the whole target would make the fix above
// wrongly finalize a tier that belongs to a DIFFERENT, still genuinely due
// policy. meta.SLAID (threaded through to GetClockState's own slaID
// parameter) closes this: the live policy's own row is asked for by its
// exact id, never entity-service's ambiguous default.
func TestTick_TwoPoliciesOnTheSameTarget_SLAIDPicksTheRightOne(t *testing.T) {
	st := newFakeStore()
	chat := &fakeChat{}
	pub := &fakePublisher{}
	e := newTestEngine(st, chat, pub)

	const liveRowID = "live-policy-row"
	redisStartedAt := time.Now().Add(-4 * time.Hour)
	liveStartedOn := redisStartedAt // same incarnation as the wake entry

	e.entity = &fakeEntityClockStatus{
		// The ambiguous, slaID-less default answers with a DIFFERENT
		// policy's row -- terminal, no breach -- simulating "most recently
		// started" picking the wrong sibling.
		states: map[string]clockState{
			"case-1|response": {Found: true, IsActive: false, Stage: "CANCELLED", HasBreached: false, StartedOn: &liveStartedOn},
		},
		// The EXACT row this wake entry's own clock is tracking, reachable
		// only by its own id -- still genuinely live, same incarnation.
		statesBySLAID: map[string]clockState{
			liveRowID: {Found: true, IsActive: true, Stage: "IN_PROGRESS", HasBreached: false, StartedOn: &liveStartedOn, ID: liveRowID},
		},
	}

	st.clocks["case-1|response"] = ClockMeta{CaseNumber: "CS0001", StartedAt: redisStartedAt, SLAID: liveRowID}
	st.wake[wakeMember("case-1", "response", 50)] = redisStartedAt

	if err := e.Tick(context.Background(), time.Now()); err != nil {
		t.Fatalf("Tick() error = %v, want nil", err)
	}
	if len(chat.calls) == 0 {
		t.Error("chat calls = none, want at least one -- the live policy's own clock (asked for by its exact id) was genuinely due, a terminal SIBLING policy's row must not suppress it")
	}
}

// TestTick_EntityServiceCheckFails_SendsAnywayFailOpen proves a transient
// failure of the new verification call (entity-service briefly unreachable,
// a network error) does not suppress a real alert -- silently losing a
// genuine breach notification over a failed double-check would be worse
// than the occasional false positive this whole feature exists to reduce.
func TestTick_EntityServiceCheckFails_SendsAnywayFailOpen(t *testing.T) {
	st := newFakeStore()
	chat := &fakeChat{}
	pub := &fakePublisher{}
	e := newTestEngine(st, chat, pub)
	e.entity = &fakeEntityClockStatus{err: errors.New("entity-service unreachable")}

	past := time.Now().Add(-time.Minute)
	st.clocks["case-1|response"] = ClockMeta{CaseNumber: "CS0001", StartedAt: past}
	st.wake[wakeMember("case-1", "response", 50)] = past

	if err := e.Tick(context.Background(), time.Now()); err != nil {
		t.Fatalf("Tick() error = %v, want nil", err)
	}
	if len(chat.calls) == 0 {
		t.Error("chat calls = none, want at least one -- a failed verification must fail open, not silently drop a real alert")
	}
}

// TestTick_PausedClock_LeavesWakeEntryForResumeToReschedule pins the fixed
// behavior: a tier due while paused is no longer dropped (see
// processDueMember's own doc comment) — it stays in the wake index,
// unaltered and unalerted, until Engine.resumeShift pushes it forward once
// the clock actually resumes. This replaces the old
// TestTick_PausedClock_DropsWakeEntryWithoutAlerting, which pinned the
// now-fixed "known gap" (dropped outright, permanently losing the tier).
func TestTick_PausedClock_LeavesWakeEntryForResumeToReschedule(t *testing.T) {
	st := newFakeStore()
	chat := &fakeChat{}
	pub := &fakePublisher{}
	e := newTestEngine(st, chat, pub)

	past := time.Now().Add(-time.Minute)
	st.clocks["case-1|workaround"] = ClockMeta{Paused: true}
	st.wake[wakeMember("case-1", "workaround", 50)] = past

	if err := e.Tick(context.Background(), time.Now()); err != nil {
		t.Fatalf("Tick() error = %v, want nil", err)
	}
	if pub.calls != 0 || len(chat.calls) != 0 {
		t.Error("alerted a paused clock")
	}
	at, stillWaiting := st.wake[wakeMember("case-1", "workaround", 50)]
	if !stillWaiting {
		t.Fatal("wake entry for a paused clock was removed; it must survive for resumeShift to reschedule")
	}
	if !at.Equal(past) {
		t.Errorf("wake entry's due time changed while still paused: got %v, want unchanged %v", at, past)
	}
}

func TestTick_AlreadyAlertedTier_DropsWakeEntryWithoutDoubleAlerting(t *testing.T) {
	st := newFakeStore()
	chat := &fakeChat{}
	pub := &fakePublisher{}
	e := newTestEngine(st, chat, pub)

	past := time.Now().Add(-time.Minute)
	// CompleteResponseClock (or an earlier tick) already advanced past 50.
	st.clocks["case-1|response"] = ClockMeta{AlertedTier: 100}
	st.wake[wakeMember("case-1", "response", 50)] = past

	if err := e.Tick(context.Background(), time.Now()); err != nil {
		t.Fatalf("Tick() error = %v, want nil", err)
	}
	if pub.calls != 0 || len(chat.calls) != 0 {
		t.Error("alerted a tier already covered by an early completion")
	}
}

func TestTick_UnregisteredClock_DropsStrayWakeEntry(t *testing.T) {
	st := newFakeStore()
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})
	st.wake[wakeMember("case-1", "response", 50)] = time.Now().Add(-time.Minute)

	if err := e.Tick(context.Background(), time.Now()); err != nil {
		t.Fatalf("Tick() error = %v, want nil", err)
	}
	if _, stillWaiting := st.wake[wakeMember("case-1", "response", 50)]; stillWaiting {
		t.Error("stray wake entry (no registered clock) not removed")
	}
}

// TestTick_PublishFailure_LeavesWakeEntryForRetry is the regression guard
// for the one real retry path: a Kafka publish failure must not lose the
// tier -- the wake entry stays, and the claim is released so a later tick
// can try again.
func TestTick_PublishFailure_LeavesWakeEntryForRetry(t *testing.T) {
	st := newFakeStore()
	pub := &fakePublisher{failErr: errors.New("event hub unreachable")}
	e := newTestEngine(st, &fakeChat{}, pub)

	past := time.Now().Add(-time.Minute)
	st.clocks["case-1|response"] = ClockMeta{}
	st.wake[wakeMember("case-1", "response", 50)] = past

	if err := e.Tick(context.Background(), time.Now()); err == nil {
		t.Fatal("expected an error from a publish failure")
	}
	if _, stillWaiting := st.wake[wakeMember("case-1", "response", 50)]; !stillWaiting {
		t.Error("wake entry removed despite a publish failure -- it should be retried")
	}
	if st.claims[tierClaimKey("case-1", "response", 50, time.Time{})] {
		t.Error("tier claim not released after a publish failure")
	}
}

// TestTick_ChatFailure_StillRemovesWakeEntryAndAdvancesCursor is the
// regression guard for the explicit "don't retry a Chat failure" decision
// — see Engine.sendBreachAlert's own doc comment.
func TestTick_ChatFailure_StillRemovesWakeEntryAndAdvancesCursor(t *testing.T) {
	st := newFakeStore()
	chat := &fakeChat{failFor: map[string]bool{"SLA Default": true}}
	pub := &fakePublisher{}
	e := newTestEngine(st, chat, pub)

	past := time.Now().Add(-time.Minute)
	st.clocks["case-1|response"] = ClockMeta{}
	st.wake[wakeMember("case-1", "response", 50)] = past

	if err := e.Tick(context.Background(), time.Now()); err != nil {
		t.Fatalf("Tick() error = %v, want nil (a chat failure must not fail the tick)", err)
	}
	if _, stillWaiting := st.wake[wakeMember("case-1", "response", 50)]; stillWaiting {
		t.Error("wake entry not removed despite the publish succeeding")
	}
	meta, _, _ := st.GetClock(context.Background(), "case-1", "response")
	if meta.AlertedTier != 50 {
		t.Errorf("AlertedTier = %d, want 50 even though the chat send failed", meta.AlertedTier)
	}
}

func TestTick_ClaimLost_DropsWakeEntryWithoutAlerting(t *testing.T) {
	st := newFakeStore()
	chat := &fakeChat{}
	pub := &fakePublisher{}
	e := newTestEngine(st, chat, pub)

	past := time.Now().Add(-time.Minute)
	st.clocks["case-1|response"] = ClockMeta{}
	st.wake[wakeMember("case-1", "response", 50)] = past
	// Simulate a concurrent replica (or an earlier attempt) already holding
	// the claim.
	st.claims[tierClaimKey("case-1", "response", 50, time.Time{})] = true

	if err := e.Tick(context.Background(), time.Now()); err != nil {
		t.Fatalf("Tick() error = %v, want nil", err)
	}
	if pub.calls != 0 || len(chat.calls) != 0 {
		t.Error("alerted despite losing the claim race")
	}
	if _, stillWaiting := st.wake[wakeMember("case-1", "response", 50)]; stillWaiting {
		t.Error("wake entry not removed after losing the claim race")
	}
}

func TestTick_MalformedMember_DropsIt(t *testing.T) {
	st := newFakeStore()
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})
	st.wake["not-a-valid-member"] = time.Now().Add(-time.Minute)

	if err := e.Tick(context.Background(), time.Now()); err != nil {
		t.Fatalf("Tick() error = %v, want nil", err)
	}
	if _, stillThere := st.wake["not-a-valid-member"]; stillThere {
		t.Error("malformed wake member not dropped")
	}
}

// --- helpers ---

func TestAvoidWeekend(t *testing.T) {
	sat := time.Date(2026, 1, 3, 10, 0, 0, 0, time.UTC)
	if got := avoidWeekend(sat); got.Weekday() != time.Monday {
		t.Errorf("avoidWeekend(Saturday) weekday = %v, want Monday", got.Weekday())
	}
	sun := time.Date(2026, 1, 4, 10, 0, 0, 0, time.UTC)
	if got := avoidWeekend(sun); got.Weekday() != time.Monday {
		t.Errorf("avoidWeekend(Sunday) weekday = %v, want Monday", got.Weekday())
	}
	mon := time.Date(2026, 1, 5, 10, 0, 0, 0, time.UTC)
	if got := avoidWeekend(mon); !got.Equal(mon) {
		t.Errorf("avoidWeekend(Monday) = %v, want unchanged", got)
	}
}

func TestParseWakeMember(t *testing.T) {
	caseID, clockType, tier, ok := parseWakeMember(wakeMember("case-1", "response", 75))
	if !ok || caseID != "case-1" || clockType != "response" || tier != 75 {
		t.Errorf("parseWakeMember() = (%q, %q, %d, %v), want (case-1, response, 75, true)", caseID, clockType, tier, ok)
	}
	if _, _, _, ok := parseWakeMember("missing-parts"); ok {
		t.Error("parseWakeMember(malformed) ok = true, want false")
	}
}

// --- Reconcile ---

// fakeActiveClocksClient is an entityActiveClocksClient test double.
type fakeActiveClocksClient struct {
	clocks        []activeSLAClock
	err           error
	clockStateErr error
	// clockStateStage, when set, is reported as every matched clock's own
	// Stage in GetClockState -- lets a test simulate a clock that reached a
	// terminal stage (ACHIEVED/CANCELLED/COMPLETED) sometime after it was
	// still returned by GetActiveCSMSLAClocks/listed in f.clocks.
	clockStateStage string
	// clocksOnSecondCall, when non-nil, is returned by the SECOND
	// GetActiveCSMSLAClocks call instead of clocks -- lets a test simulate
	// entity-service's own data changing between RecalculateFromEntity's
	// main pass and its settle pass (e.g. a clock registered by a genuine,
	// concurrent case update that landed too late for the main pass to see).
	clocksOnSecondCall []activeSLAClock
	getActiveCallCount int
	// extraClockStates, keyed by "caseID|clockType", answers GetClockState
	// for a clock that is NOT in f.clocks at all -- lets a test simulate
	// entity-service's own single-clock lookup confirming a clock is still
	// live even though OFFSET-based pagination skipped it out of the bulk
	// GetActiveCSMSLAClocks list (checked before falling back to the
	// f.clocks-derived behavior below).
	extraClockStates map[string]clockState
}

func (f *fakeActiveClocksClient) GetActiveCSMSLAClocks(context.Context) ([]activeSLAClock, error) {
	f.getActiveCallCount++
	if f.getActiveCallCount == 2 && f.clocksOnSecondCall != nil {
		return f.clocksOnSecondCall, f.err
	}
	return f.clocks, f.err
}

// GetClockState lets fakeActiveClocksClient also serve as Engine.entity
// (declared as entityClockStatusClient) in RecalculateFromEntity's/
// ReviseClocks' own tests, which need a value satisfying both interfaces
// the way the real *entity.CustomerEntityClient does. Derives its answer
// from f.clocks (matched by caseID/clockType) rather than a separate,
// parallel fixture: refreshAndReconcileClock re-fetches this per clock
// before rebuilding it (the repair pass's/ReviseClocks' own "ask
// entity-service again, don't trust a stale snapshot" behavior), so a test
// that sets up f.clocks for one case/type also gets a matching
// GetClockState answer for free.
func (f *fakeActiveClocksClient) GetClockState(_ context.Context, caseID, clockType, slaID string) (clockState, error) {
	if f.clockStateErr != nil {
		return clockState{}, f.clockStateErr
	}
	if f.extraClockStates != nil {
		if state, ok := f.extraClockStates[caseID+"|"+clockType]; ok {
			return state, nil
		}
	}
	for _, c := range f.clocks {
		if c.CaseID == caseID && c.ClockType == clockType {
			return clockState{
				Found:                true,
				Stage:                f.clockStateStage,
				StartedOn:            c.StartedOn,
				PausedOn:             c.PausedOn,
				PauseDurationSeconds: c.PauseDurationSeconds,
				IsPaused:             c.IsPaused,
				DurationSeconds:      c.DurationSeconds,
				Schedule:             c.Schedule,
			}, nil
		}
	}
	return clockState{Found: false}, nil
}

func timePtr(t time.Time) *time.Time { return &t }

// TestReconcileClock_PastTiersAreClaimedNotAlerted is the core regression
// guard for the whole reconciliation feature: a clock whose response window
// closed well before "now" (as it would after a real Redis wipe) must NOT
// get a wake entry for that already-past tier -- scheduling one would have
// the very next Tick immediately alert on stale history. The past tier is
// pre-claimed via AlertedTier instead, and a still-future tier still gets a
// real wake entry so normal ticking resumes.
func TestReconcileClock_PastTiersAreClaimedNotAlerted(t *testing.T) {
	st := newFakeStore()
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})

	now := time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)
	// CATASTROPHIC response = 15m. Started 2h ago: all three tiers (50/75/100%
	// of 15m) are long past.
	startedAt := now.Add(-2 * time.Hour)

	e.reconcileClock(context.Background(), activeSLAClock{
		CaseID: "case-1", ClockType: ClockResponse, Priority: "CATASTROPHIC",
		StartedOn: timePtr(startedAt), CaseNumber: "CS0001", Team: "Team Nova",
		DurationSeconds: int64((15 * time.Minute).Seconds()),
	}, now)

	meta, found, _ := st.GetClock(context.Background(), "case-1", ClockResponse)
	if !found {
		t.Fatal("clock not registered")
	}
	if meta.AlertedTier != 100 {
		t.Errorf("AlertedTier = %d, want 100 (every tier already past)", meta.AlertedTier)
	}
	if meta.CaseNumber != "CS0001" || meta.Team != "Team Nova" {
		t.Errorf("meta = %+v, missing expected display fields", meta)
	}
	for _, tier := range tierSequence {
		if _, ok := st.wake[wakeMember("case-1", ClockResponse, tier)]; ok {
			t.Errorf("wake entry scheduled for already-past tier %d, want none (would cause an immediate stale alert)", tier)
		}
	}
}

// TestReconcileClock_FutureTiersGetRealWakeEntries confirms the opposite
// case: a clock that just started has every tier still ahead, so all three
// get real wake entries and none are pre-claimed.
func TestReconcileClock_FutureTiersGetRealWakeEntries(t *testing.T) {
	st := newFakeStore()
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})

	now := time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)
	startedAt := now.Add(-1 * time.Minute) // CATASTROPHIC response = 15m, barely started

	e.reconcileClock(context.Background(), activeSLAClock{
		CaseID: "case-1", ClockType: ClockResponse, Priority: "CATASTROPHIC",
		StartedOn: timePtr(startedAt), DurationSeconds: int64((15 * time.Minute).Seconds()),
	}, now)

	meta, found, _ := st.GetClock(context.Background(), "case-1", ClockResponse)
	if !found {
		t.Fatal("clock not registered")
	}
	if meta.AlertedTier != 0 {
		t.Errorf("AlertedTier = %d, want 0 (nothing past yet)", meta.AlertedTier)
	}
	for _, tier := range tierSequence {
		if _, ok := st.wake[wakeMember("case-1", ClockResponse, tier)]; !ok {
			t.Errorf("no wake entry for still-future tier %d", tier)
		}
	}
}

// TestReconcileClock_MixOfPastAndFutureTiers confirms a clock straddling
// "now" (50%/75% already past, 100% still ahead) splits correctly: the
// past tiers are claimed via the single highest-past-tier value (75, which
// already covers 50 — see processDueMember's own ">=" comparison), and only
// the 100% tier gets a real wake entry.
func TestReconcileClock_MixOfPastAndFutureTiers(t *testing.T) {
	st := newFakeStore()
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})

	now := time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)
	// CATASTROPHIC response = 15m: 50%=7.5m, 75%=11.25m, 100%=15m.
	// Started 12m ago: 50%/75% are past, 100% is still ~3m away.
	startedAt := now.Add(-12 * time.Minute)

	e.reconcileClock(context.Background(), activeSLAClock{
		CaseID: "case-1", ClockType: ClockResponse, Priority: "CATASTROPHIC",
		StartedOn: timePtr(startedAt), DurationSeconds: int64((15 * time.Minute).Seconds()),
	}, now)

	meta, _, _ := st.GetClock(context.Background(), "case-1", ClockResponse)
	if meta.AlertedTier != 75 {
		t.Errorf("AlertedTier = %d, want 75", meta.AlertedTier)
	}
	if _, ok := st.wake[wakeMember("case-1", ClockResponse, 100)]; !ok {
		t.Error("no wake entry for the still-future 100%% tier")
	}
	for _, tier := range []int{50, 75} {
		if _, ok := st.wake[wakeMember("case-1", ClockResponse, tier)]; ok {
			t.Errorf("wake entry scheduled for already-past tier %d, want none", tier)
		}
	}
}

// TestReconcileClock_PausedSetsPausedFlag confirms a Postgres row reported
// as PAUSED (stage='PAUSED') carries that through to Redis, so Tick's own
// "drop if paused" check (see processDueMember) takes effect immediately
// rather than only after the next real pause event.
func TestReconcileClock_PausedSetsPausedFlag(t *testing.T) {
	st := newFakeStore()
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})

	e.reconcileClock(context.Background(), activeSLAClock{
		CaseID: "case-1", ClockType: ClockWorkaround, Priority: "CATASTROPHIC",
		StartedOn: timePtr(time.Now()), IsPaused: true, DurationSeconds: int64((4 * time.Hour).Seconds()),
	}, time.Now())

	meta, found, _ := st.GetClock(context.Background(), "case-1", ClockWorkaround)
	if !found || !meta.Paused {
		t.Errorf("meta = %+v (found=%v), want Paused=true", meta, found)
	}
}

// TestReconcileClock_PauseDurationShiftsDueTimes confirms a clock's
// accumulated pause time (entity-service's own pause_duration, carried on
// activeSLAClock.PauseDurationSeconds) is folded into every tier's due time
// during reconciliation — a clock that spent an hour paused should have its
// still-future tiers pushed an hour later than a flat start+duration
// calculation would give, and the shifted-pause baseline recorded so a
// later real resume diffs against the right starting point.
func TestReconcileClock_PauseDurationShiftsDueTimes(t *testing.T) {
	st := newFakeStore()
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})

	now := time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)
	// CATASTROPHIC response = 15m, started 5m ago -- with no pause at all,
	// every tier would still be in the future (50% due at +7.5m).
	startedAt := now.Add(-5 * time.Minute)
	pausedFor := int64(3600) // one hour, already resumed (not IsPaused)

	e.reconcileClock(context.Background(), activeSLAClock{
		CaseID: "case-1", ClockType: ClockResponse, Priority: "CATASTROPHIC",
		StartedOn: timePtr(startedAt), PauseDurationSeconds: pausedFor,
		DurationSeconds: int64((15 * time.Minute).Seconds()),
	}, now)

	wantAt := startedAt.Add(7*time.Minute + 30*time.Second).Add(time.Hour)
	gotAt, ok := st.wake[wakeMember("case-1", ClockResponse, 50)]
	if !ok {
		t.Fatal("no wake entry for the 50% tier")
	}
	if !gotAt.Equal(wantAt) {
		t.Errorf("50%% tier due at %v, want %v (startedAt + 7.5m + 1h pause)", gotAt, wantAt)
	}

	meta, found, _ := st.GetClock(context.Background(), "case-1", ClockResponse)
	if !found {
		t.Fatal("clock not registered")
	}
	if meta.ShiftedPauseSeconds != pausedFor {
		t.Errorf("ShiftedPauseSeconds = %d, want %d (the baseline a later resume diffs against)", meta.ShiftedPauseSeconds, pausedFor)
	}
}

// TestReconcileClock_OpenPauseIsFoldedIntoDueTimesAndTheBaseline covers a
// clock that is STILL paused at the moment reconciliation runs: the
// already-open segment (now - PausedOn) must push the due times out (so a
// tick right after an eventual resume doesn't immediately fire a tier whose
// due time never accounted for the ongoing pause) AND must be folded into
// ShiftedPauseSeconds too (a CodeRabbit-caught double-count bug: an earlier
// version excluded the open segment from the baseline on the reasoning that
// it "hasn't completed yet," but it's already baked into the due times
// above regardless of whether it has completed — excluding it from the
// baseline just means the real resume's diff re-applies the same segment a
// second time, delaying every tier by its length).
func TestReconcileClock_OpenPauseIsFoldedIntoDueTimesAndTheBaseline(t *testing.T) {
	st := newFakeStore()
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})

	now := time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)
	startedAt := now.Add(-5 * time.Minute)
	pausedOn := now.Add(-30 * time.Minute) // the clock has been paused for the last 30m
	completedPause := int64(3600)          // plus an hour from earlier, already-resumed segments

	e.reconcileClock(context.Background(), activeSLAClock{
		CaseID: "case-1", ClockType: ClockResponse, Priority: "CATASTROPHIC",
		StartedOn: timePtr(startedAt), IsPaused: true, PausedOn: timePtr(pausedOn),
		PauseDurationSeconds: completedPause, DurationSeconds: int64((15 * time.Minute).Seconds()),
	}, now)

	wantAt := startedAt.Add(7*time.Minute + 30*time.Second).Add(time.Hour).Add(30 * time.Minute)
	gotAt, ok := st.wake[wakeMember("case-1", ClockResponse, 50)]
	if !ok {
		t.Fatal("no wake entry for the 50% tier")
	}
	if !gotAt.Equal(wantAt) {
		t.Errorf("50%% tier due at %v, want %v (startedAt + 7.5m + 1h completed + 30m open pause)", gotAt, wantAt)
	}

	wantBaseline := completedPause + 1800 // the completed total plus the 30m open segment
	meta, _, _ := st.GetClock(context.Background(), "case-1", ClockResponse)
	if meta.ShiftedPauseSeconds != wantBaseline {
		t.Errorf("ShiftedPauseSeconds = %d, want %d (completed total + the still-open segment, matching what was baked into the due times above)", meta.ShiftedPauseSeconds, wantBaseline)
	}
	if !meta.Paused {
		t.Error("Paused = false, want true")
	}
}

// TestReconcileClock_UnknownSeverityOrClockType_SkipsGracefully confirms a
// row this engine's duration policy doesn't cover (e.g. a severity it was
// never fetched for) is skipped, not a panic or a half-written clock.
func TestReconcileClock_UnknownSeverityOrClockType_SkipsGracefully(t *testing.T) {
	st := newFakeStore()
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})

	e.reconcileClock(context.Background(), activeSLAClock{
		CaseID: "case-1", ClockType: ClockResponse, Priority: "UNKNOWN", StartedOn: timePtr(time.Now()),
	}, time.Now())
	e.reconcileClock(context.Background(), activeSLAClock{
		CaseID: "case-2", ClockType: ClockWorkaround, Priority: "LOW", StartedOn: timePtr(time.Now()),
	}, time.Now())
	e.reconcileClock(context.Background(), activeSLAClock{
		CaseID: "case-3", ClockType: ClockResponse, Priority: "CATASTROPHIC", StartedOn: nil,
	}, time.Now())

	if len(st.clocks) != 0 {
		t.Errorf("clocks = %+v, want none registered", st.clocks)
	}
}

// TestEngine_Reconcile_ProcessesEveryClockFromTheClient is the end-to-end
// path: Reconcile fetches the client's full list and rebuilds each one.
func TestEngine_Reconcile_ProcessesEveryClockFromTheClient(t *testing.T) {
	st := newFakeStore()
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})
	client := &fakeActiveClocksClient{clocks: []activeSLAClock{
		{CaseID: "case-1", ClockType: ClockResponse, Priority: "CATASTROPHIC", StartedOn: timePtr(time.Now()), DurationSeconds: int64((15 * time.Minute).Seconds())},
		{CaseID: "case-2", ClockType: ClockWorkaround, Priority: "CATASTROPHIC", StartedOn: timePtr(time.Now()), IsPaused: true, DurationSeconds: int64((4 * time.Hour).Seconds())},
	}}

	if err := e.Reconcile(context.Background(), client); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	if _, found, _ := st.GetClock(context.Background(), "case-1", ClockResponse); !found {
		t.Error("case-1 response clock not rebuilt")
	}
	meta, found, _ := st.GetClock(context.Background(), "case-2", ClockWorkaround)
	if !found || !meta.Paused {
		t.Errorf("case-2 workaround clock = %+v (found=%v), want Paused=true", meta, found)
	}
}

// TestEngine_Reconcile_ClientErrorPropagates confirms a fetch failure is
// returned (so main.go can log it) rather than silently swallowed.
func TestEngine_Reconcile_ClientErrorPropagates(t *testing.T) {
	st := newFakeStore()
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})
	client := &fakeActiveClocksClient{err: errors.New("entity-service unreachable")}

	if err := e.Reconcile(context.Background(), client); err == nil {
		t.Fatal("Reconcile() error = nil, want the client's error propagated")
	}
}

// TestRecalculationProgressLogInterval confirms the interval scales with
// the total clock count instead of staying flat -- a flat "every 50" would
// be one log line per clock for a small staging set and tens of thousands
// of lines for a large production one (checked live at over 100,000
// clocks).
func TestRecalculationProgressLogInterval(t *testing.T) {
	tests := []struct {
		total int
		want  int
	}{
		{0, slaRecalculationProgressLogMinInterval},
		{1, slaRecalculationProgressLogMinInterval},
		{500, slaRecalculationProgressLogMinInterval}, // 500/20 = 25, below the floor
		{1000, 50},     // 1000/20 = 50, right at the floor
		{128409, 6420}, // 128409/20 = 6420 (integer division)
	}
	for _, tt := range tests {
		if got := recalculationProgressLogInterval(tt.total); got != tt.want {
			t.Errorf("recalculationProgressLogInterval(%d) = %d, want %d", tt.total, got, tt.want)
		}
	}
}

// TestEngine_RecalculateFromEntity_CleanupRemovesStaleClocksNoLongerActive
// confirms the admin recalculation action both rebuilds every clock the
// client's current list reports AND removes, via its own cleanup diff (not
// a blanket wipe -- see RecalculateFromEntity's own doc comment for why),
// any clock Redis still held for a case the client no longer reports at all
// (case-stale here).
func TestEngine_RecalculateFromEntity_CleanupRemovesStaleClocksNoLongerActive(t *testing.T) {
	st := newFakeStore()
	// Pre-existing Redis state for a clock the client will NOT report as
	// active any more -- simulates the exact scenario this action exists
	// for (entity-service's own data changed out from under Redis).
	if err := st.SetClock(context.Background(), "case-stale", ClockResponse, ClockMeta{CaseNumber: "CS0000"}); err != nil {
		t.Fatalf("SetClock() error = %v", err)
	}

	client := &fakeActiveClocksClient{clocks: []activeSLAClock{
		{CaseID: "case-fresh", ClockType: ClockResponse, Priority: "CATASTROPHIC", StartedOn: timePtr(time.Now()), DurationSeconds: int64((15 * time.Minute).Seconds())},
	}}
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})
	e.entity = client

	if err := e.RecalculateFromEntity(context.Background()); err != nil {
		t.Fatalf("RecalculateFromEntity() error = %v", err)
	}

	if _, found, _ := st.GetClock(context.Background(), "case-stale", ClockResponse); found {
		t.Error("case-stale's clock hash survived RecalculateFromEntity's own cleanup pass, want it removed")
	}
	if _, found, _ := st.GetClock(context.Background(), "case-fresh", ClockResponse); !found {
		t.Error("case-fresh's clock was not rebuilt by RecalculateFromEntity")
	}
}

// TestEngine_RecalculateFromEntity_NoEntityClientConfigured_ReturnsError
// confirms a misconfigured Engine (entity unset, or set to something that
// doesn't also satisfy entityActiveClocksClient) fails loudly rather than
// silently doing nothing.
func TestEngine_RecalculateFromEntity_NoEntityClientConfigured_ReturnsError(t *testing.T) {
	e := newTestEngine(newFakeStore(), &fakeChat{}, &fakePublisher{})
	if err := e.RecalculateFromEntity(context.Background()); err == nil {
		t.Fatal("RecalculateFromEntity() error = nil, want an error for a nil entity client")
	}
}

// TestEngine_RecalculateFromEntity_FetchFailure_LeavesRedisUntouched
// confirms the main pass's own fetch failure stops RecalculateFromEntity
// before anything is written or removed -- a case this matters for
// specifically because the old design used to wipe Redis before fetching at
// all (a CodeRabbit-caught ordering bug), leaving the engine with nothing to
// rebuild from on a fetch failure; the current design never wipes anything
// up front, but a fetch failure must still leave existing clocks exactly as
// they were, not attempt a cleanup pass against an empty/partial fresh set.
func TestEngine_RecalculateFromEntity_FetchFailure_LeavesRedisUntouched(t *testing.T) {
	st := newFakeStore()
	if err := st.SetClock(context.Background(), "case-untouched", ClockResponse, ClockMeta{CaseNumber: "CS0000"}); err != nil {
		t.Fatalf("SetClock() error = %v", err)
	}
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})
	e.entity = &fakeActiveClocksClient{err: errors.New("entity-service unreachable")}

	if err := e.RecalculateFromEntity(context.Background()); err == nil {
		t.Fatal("RecalculateFromEntity() error = nil, want the fetch failure propagated")
	}
	if _, found, _ := st.GetClock(context.Background(), "case-untouched", ClockResponse); !found {
		t.Error("RecalculateFromEntity touched Redis despite the active-clock fetch failing")
	}
}

// TestEngine_RecalculateFromEntity_SettlePassCatchesClockMissedByMainPass is
// the regression test for the whole reason the settle (second) pass exists:
// a clock registered by a genuine, concurrent case update that lands too
// late for the main pass's own snapshot to include it must still be picked
// up by this same recalculation, not left with no Redis entry at all until
// the next one.
func TestEngine_RecalculateFromEntity_SettlePassCatchesClockMissedByMainPass(t *testing.T) {
	st := newFakeStore()
	client := &fakeActiveClocksClient{
		clocks: []activeSLAClock{
			{CaseID: "case-1", ClockType: ClockResponse, Priority: "CATASTROPHIC", StartedOn: timePtr(time.Now()), DurationSeconds: int64((15 * time.Minute).Seconds())},
		},
		// case-2 only shows up on the settle pass's own re-fetch -- as if it
		// were registered live, by a real case update, sometime during the
		// main pass.
		clocksOnSecondCall: []activeSLAClock{
			{CaseID: "case-1", ClockType: ClockResponse, Priority: "CATASTROPHIC", StartedOn: timePtr(time.Now()), DurationSeconds: int64((15 * time.Minute).Seconds())},
			{CaseID: "case-2", ClockType: ClockResponse, Priority: "HIGH", StartedOn: timePtr(time.Now()), DurationSeconds: int64((time.Hour).Seconds())},
		},
	}
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})
	e.entity = client

	if err := e.RecalculateFromEntity(context.Background()); err != nil {
		t.Fatalf("RecalculateFromEntity() error = %v", err)
	}
	if _, found, _ := st.GetClock(context.Background(), "case-2", ClockResponse); !found {
		t.Error("case-2's clock, only visible on the settle pass's re-fetch, was never rebuilt")
	}
}

// TestEngine_RecalculateFromEntity_CleanupListFailureIsNonFatal confirms a
// failure listing Redis's own existing clock keys (the cleanup step's first
// call) skips cleanup for this run but never fails the recalculation itself
// -- every clock the settle pass reconciled is already correct regardless.
func TestEngine_RecalculateFromEntity_CleanupListFailureIsNonFatal(t *testing.T) {
	st := newFakeStore()
	st.failListClockKeys = true
	client := &fakeActiveClocksClient{clocks: []activeSLAClock{
		{CaseID: "case-fresh", ClockType: ClockResponse, Priority: "CATASTROPHIC", StartedOn: timePtr(time.Now()), DurationSeconds: int64((15 * time.Minute).Seconds())},
	}}
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})
	e.entity = client

	if err := e.RecalculateFromEntity(context.Background()); err != nil {
		t.Fatalf("RecalculateFromEntity() error = %v, want nil (a cleanup listing failure is logged, not fatal)", err)
	}
	if _, found, _ := st.GetClock(context.Background(), "case-fresh", ClockResponse); !found {
		t.Error("case-fresh's clock was not rebuilt despite the cleanup listing failure")
	}
}

// TestEngine_RecalculateFromEntity_CleanupDeleteFailureIsNonFatal confirms
// one stale clock's delete failing during cleanup is logged and skipped,
// not allowed to fail the whole recalculation -- the clocks the settle pass
// actually rebuilt are unaffected either way.
func TestEngine_RecalculateFromEntity_CleanupDeleteFailureIsNonFatal(t *testing.T) {
	st := newFakeStore()
	if err := st.SetClock(context.Background(), "case-stale", ClockResponse, ClockMeta{CaseNumber: "CS0000"}); err != nil {
		t.Fatalf("SetClock() error = %v", err)
	}
	st.failDeleteClock = true
	client := &fakeActiveClocksClient{clocks: []activeSLAClock{
		{CaseID: "case-fresh", ClockType: ClockResponse, Priority: "CATASTROPHIC", StartedOn: timePtr(time.Now()), DurationSeconds: int64((15 * time.Minute).Seconds())},
	}}
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})
	e.entity = client

	if err := e.RecalculateFromEntity(context.Background()); err != nil {
		t.Fatalf("RecalculateFromEntity() error = %v, want nil (a cleanup delete failure is logged, not fatal)", err)
	}
	if _, found, _ := st.GetClock(context.Background(), "case-fresh", ClockResponse); !found {
		t.Error("case-fresh's clock was not rebuilt despite the cleanup delete failure for an unrelated stale clock")
	}
}

// TestEngine_RecalculateFromEntity_CleanupNeverDeletesAClockRegisteredAfterTheSnapshot
// is the regression test for a CodeRabbit-caught gap: an earlier version
// took the cleanup candidate snapshot (Store.ListClockKeys) AFTER the settle
// pass, so a clock registered live (RegisterClocks, on case.created,
// independent of this recalculation's own guard) in the window between that
// snapshot and the settle pass's own fetch -- not yet visible to
// entity-service's bulk list either -- would be in Redis but missing from
// fresh, and cleanup would delete a clock that was never stale at all. The
// snapshot is now taken BEFORE the main pass even starts, so a clock that
// didn't exist in Redis yet at that moment is never a cleanup candidate in
// the first place, no matter what happens afterward.
func TestEngine_RecalculateFromEntity_CleanupNeverDeletesAClockRegisteredAfterTheSnapshot(t *testing.T) {
	st := newFakeStore()
	client := &fakeActiveClocksClient{} // entity-service reports nothing active at all, either pass
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})
	e.entity = client

	// Simulates RegisterClocks firing from a live case.created event right
	// after RecalculateFromEntity's own pre-pass ListClockKeys snapshot --
	// a clock entity-service's own bulk list doesn't report either, exactly
	// the race this fix protects against.
	st.afterListClockKeys = func() {
		if err := st.SetClock(context.Background(), "case-new", ClockResponse, ClockMeta{CaseNumber: "CS0099"}); err != nil {
			t.Fatalf("SetClock() error = %v", err)
		}
	}

	if err := e.RecalculateFromEntity(context.Background()); err != nil {
		t.Fatalf("RecalculateFromEntity() error = %v", err)
	}
	if _, found, _ := st.GetClock(context.Background(), "case-new", ClockResponse); !found {
		t.Error("case-new's clock was deleted despite being registered after the pre-recalculation snapshot was taken")
	}
}

// TestEngine_RecalculateFromEntity_CleanupSkipsACandidateEntityServiceStillConfirmsActive
// is the regression test for a second CodeRabbit-caught gap in the same
// cleanup step: OFFSET-based pagination (GetActiveCSMSLAClocks) can skip a
// row if a clock closes between two pages, independently of anything this
// engine does -- the skipped clock is still genuinely active, but absent
// from both passes' own fetched lists through no fault of its own.
// cleanupStaleClocks must double-check a candidate directly against
// entity-service's own single-clock lookup before deleting it, and skip the
// delete when that lookup still reports it Found and not in a terminal
// stage.
func TestEngine_RecalculateFromEntity_CleanupSkipsACandidateEntityServiceStillConfirmsActive(t *testing.T) {
	st := newFakeStore()
	if err := st.SetClock(context.Background(), "case-skipped", ClockResponse, ClockMeta{CaseNumber: "CS0001"}); err != nil {
		t.Fatalf("SetClock() error = %v", err)
	}
	client := &fakeActiveClocksClient{
		// Neither pass's own bulk list reports case-skipped at all -- as if
		// OFFSET pagination skipped it -- but entity-service's own
		// single-clock lookup still confirms it is genuinely active.
		extraClockStates: map[string]clockState{
			"case-skipped|" + ClockResponse: {Found: true, Stage: "IN_PROGRESS"},
		},
	}
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})
	e.entity = client

	if err := e.RecalculateFromEntity(context.Background()); err != nil {
		t.Fatalf("RecalculateFromEntity() error = %v", err)
	}
	if _, found, _ := st.GetClock(context.Background(), "case-skipped", ClockResponse); !found {
		t.Error("case-skipped's clock was deleted despite entity-service's own lookup still confirming it active")
	}
}

// TestEngine_RecalculateFromEntity_FailedClockRepairsOnFreshContext is the
// regression test for a CodeRabbit-caught gap: a clock that fails to
// rebuild on the main pass (for any reason, context exhaustion included --
// see RecalculateFromEntity's own doc comment) must get a real second
// chance on a FRESH context, not be left half-rebuilt (a clock hash with no
// wake entry, in this case) until the next recalculation or a restart.
func TestEngine_RecalculateFromEntity_FailedClockRepairsOnFreshContext(t *testing.T) {
	st := newFakeStore()
	st.failAddAttempts = 1 // the only AddWake call in the main pass fails; the repair pass's own succeeds
	client := &fakeActiveClocksClient{clocks: []activeSLAClock{
		{CaseID: "case-1", ClockType: ClockResponse, Priority: "CATASTROPHIC", StartedOn: timePtr(time.Now()), DurationSeconds: int64((15 * time.Minute).Seconds())},
	}}
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})
	e.entity = client

	if err := e.RecalculateFromEntity(context.Background()); err != nil {
		t.Fatalf("RecalculateFromEntity() error = %v", err)
	}
	meta, found, err := st.GetClock(context.Background(), "case-1", ClockResponse)
	if err != nil {
		t.Fatalf("GetClock() error = %v", err)
	}
	if !found {
		t.Fatal("case-1's clock hash was not written at all")
	}
	if _, wakeFound := st.wake[wakeMember("case-1", ClockResponse, 50)]; !wakeFound {
		t.Errorf("case-1's wake entry is still missing after the repair pass; clock = %+v", meta)
	}
}

// TestEngine_RecalculateFromEntity_SkipsWhenAlreadyRunning confirms the
// recalculating guard rejects a second call while one is already marked
// in-flight, rather than racing a second wipe against it.
func TestEngine_RecalculateFromEntity_SkipsWhenAlreadyRunning(t *testing.T) {
	st := newFakeStore()
	if err := st.SetClock(context.Background(), "case-untouched", ClockResponse, ClockMeta{CaseNumber: "CS0000"}); err != nil {
		t.Fatalf("SetClock() error = %v", err)
	}
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})
	e.entity = &fakeActiveClocksClient{}
	e.recalculating.Store(true)

	if err := e.RecalculateFromEntity(context.Background()); err != nil {
		t.Fatalf("RecalculateFromEntity() error = %v, want nil (skip, not fail)", err)
	}
	if _, found, _ := st.GetClock(context.Background(), "case-untouched", ClockResponse); !found {
		t.Error("RecalculateFromEntity wiped Redis despite recalculating already being true")
	}
}

// TestRefreshAndReconcileClock_UsesFreshStateNotTheGivenDisplaySnapshot is
// the regression test for an offline-review-caught gap in
// RecalculateFromEntity's own repair pass: between the main pass's one-time
// fetch and the repair pass running (up to slaRecalculationTimeout later),
// a live case update can genuinely pause or resume the same clock.
// Reapplying the stale snapshot's own IsPaused as-is would silently
// clobber that newer, real state. refreshAndReconcileClock must always ask
// entity-service again rather than trust whatever pause state its own
// display argument happens to carry.
func TestRefreshAndReconcileClock_UsesFreshStateNotTheGivenDisplaySnapshot(t *testing.T) {
	st := newFakeStore()
	client := &fakeActiveClocksClient{clocks: []activeSLAClock{
		// entity-service's own CURRENT, real answer: resumed.
		{CaseID: "case-1", ClockType: ClockResponse, Priority: "CATASTROPHIC", StartedOn: timePtr(time.Now()), DurationSeconds: int64((15 * time.Minute).Seconds()), IsPaused: false},
	}}
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})
	e.entity = client

	// A stale snapshot claiming the clock is still paused -- exactly what
	// the repair pass's own "failed" slice would hold if this clock paused,
	// was fetched, and then resumed again before the repair pass ran.
	stale := activeSLAClock{CaseID: "case-1", ClockType: ClockResponse, IsPaused: true}
	found, ok := e.refreshAndReconcileClock(context.Background(), stale, time.Now())
	if !found || !ok {
		t.Fatalf("refreshAndReconcileClock() = (%v, %v), want (true, true)", found, ok)
	}
	meta, clockFound, err := st.GetClock(context.Background(), "case-1", ClockResponse)
	if err != nil {
		t.Fatalf("GetClock() error = %v", err)
	}
	if !clockFound {
		t.Fatal("clock was not written")
	}
	if meta.Paused {
		t.Error("refreshAndReconcileClock wrote Paused=true, want the fresh (resumed) value -- it trusted the stale display snapshot instead of re-fetching")
	}
}

// TestRefreshAndReconcileClock_DoesNotRebuildATerminalClock is the
// regression test for a CodeRabbit-caught gap: GetClockState returns a row
// "regardless of whether it's currently active" (unlike
// GetActiveCSMSLAClocks), so Found alone does not mean "still live". A
// clock already ACHIEVED/CANCELLED/COMPLETED must not be written back into
// Redis as a live one with fresh future wake entries.
func TestRefreshAndReconcileClock_DoesNotRebuildATerminalClock(t *testing.T) {
	st := newFakeStore()
	client := &fakeActiveClocksClient{
		clocks: []activeSLAClock{
			{CaseID: "case-1", ClockType: ClockResponse, StartedOn: timePtr(time.Now()), DurationSeconds: int64((15 * time.Minute).Seconds())},
		},
		clockStateStage: "COMPLETED",
	}
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})
	e.entity = client

	found, ok := e.refreshAndReconcileClock(context.Background(), activeSLAClock{CaseID: "case-1", ClockType: ClockResponse}, time.Now())
	if found || !ok {
		t.Fatalf("refreshAndReconcileClock() = (%v, %v), want (false, true) -- a terminal clock is \"nothing to rebuild\", not an error", found, ok)
	}
	if _, clockFound, _ := st.GetClock(context.Background(), "case-1", ClockResponse); clockFound {
		t.Error("a COMPLETED clock was written back into Redis as if it were still live")
	}
}

// TestEngine_ReviseClocks_RemovesStaleWakeEntriesForATerminalClock confirms
// ReviseClocks' own stale-cleanup path (normally for a clock type the new
// severity has no policy for at all) also fires for a clock that reached a
// terminal stage on its own -- the same CodeRabbit-caught gap as the test
// above, exercised through ReviseClocks specifically.
func TestEngine_ReviseClocks_RemovesStaleWakeEntriesForATerminalClock(t *testing.T) {
	st := newFakeStore()
	if err := st.SetClock(context.Background(), "case-1", ClockResponse, ClockMeta{CaseNumber: "CS0001", StartedAt: time.Now().Add(-time.Hour)}); err != nil {
		t.Fatalf("SetClock() error = %v", err)
	}
	if err := st.AddWake(context.Background(), wakeMember("case-1", ClockResponse, 50), time.Now().Add(time.Hour)); err != nil {
		t.Fatalf("AddWake() error = %v", err)
	}
	client := &fakeActiveClocksClient{
		clocks: []activeSLAClock{
			{CaseID: "case-1", ClockType: ClockResponse, StartedOn: timePtr(time.Now()), DurationSeconds: int64((15 * time.Minute).Seconds())},
		},
		clockStateStage: "ACHIEVED",
	}
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})
	e.entity = client

	e.ReviseClocks(context.Background(), "case-1", "HIGH", "CS0001", "WSO2-1", "Something broke", "api-manager", "Phoenix", "", "")

	if _, stillThere := st.wake[wakeMember("case-1", ClockResponse, 50)]; stillThere {
		t.Error("stale wake entry survived ReviseClocks for a clock that had already reached a terminal stage")
	}
}

// TestEngine_RecalculateFromEntity_StillFailedAfterRepair_ReturnsError is
// the regression test for an offline-review-caught gap: a recalculation
// whose repair pass STILL leaves clocks broken must report that as an
// error, not log "recalculation complete" as if it fully succeeded.
func TestEngine_RecalculateFromEntity_StillFailedAfterRepair_ReturnsError(t *testing.T) {
	st := newFakeStore()
	st.failAdd = true // every AddWake call fails, main pass and repair pass alike
	client := &fakeActiveClocksClient{clocks: []activeSLAClock{
		{CaseID: "case-1", ClockType: ClockResponse, Priority: "CATASTROPHIC", StartedOn: timePtr(time.Now()), DurationSeconds: int64((15 * time.Minute).Seconds())},
	}}
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})
	e.entity = client

	err := e.RecalculateFromEntity(context.Background())
	if err == nil {
		t.Fatal("RecalculateFromEntity() error = nil, want an error -- the clock is still broken after the repair pass")
	}
}

// TestEngine_ReviseClocks_RebuildsFromNewSeverity confirms a priority
// change that leaves this clock type still covered by some policy gets
// rebuilt from entity-service's own current (new-severity) state --
// closing a real, reported gap: before ReviseClocks existed, nothing here
// ever reacted to case.severity_changed at all, so Redis kept ticking down
// the OLD severity's clock, under its OLD duration, indefinitely.
func TestEngine_ReviseClocks_RebuildsFromNewSeverity(t *testing.T) {
	st := newFakeStore()
	client := &fakeActiveClocksClient{clocks: []activeSLAClock{
		{CaseID: "case-1", ClockType: ClockResponse, StartedOn: timePtr(time.Now()), DurationSeconds: int64(time.Hour.Seconds())},
	}}
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})
	e.entity = client

	e.ReviseClocks(context.Background(), "case-1", "HIGH", "CS0001", "WSO2-1", "Something broke", "api-manager", "Phoenix", "", "")

	meta, found, err := st.GetClock(context.Background(), "case-1", ClockResponse)
	if err != nil {
		t.Fatalf("GetClock() error = %v", err)
	}
	if !found {
		t.Fatal("case-1's response clock was not rebuilt")
	}
	if meta.Priority != "HIGH" || meta.CaseNumber != "CS0001" {
		t.Errorf("meta = %+v, want the new severity and the event's own display fields", meta)
	}
}

// TestEngine_ReviseClocks_RemovesStaleWakeEntriesForAClockTypeNoLongerCovered
// confirms a clock type the NEW severity's policy set has no policy for at
// all (unlike RecalculateFromEntity's own repair pass, there is no
// preceding wipe here to already clear this) gets its stale wake entries
// actively removed, not left ticking down toward an alert for a clock that
// no longer exists under any policy.
func TestEngine_ReviseClocks_RemovesStaleWakeEntriesForAClockTypeNoLongerCovered(t *testing.T) {
	st := newFakeStore()
	startedAt := time.Now().Add(-time.Hour)
	if err := st.SetClock(context.Background(), "case-1", ClockWorkaround, ClockMeta{CaseNumber: "CS0001", StartedAt: startedAt}); err != nil {
		t.Fatalf("SetClock() error = %v", err)
	}
	if err := st.AddWake(context.Background(), wakeMember("case-1", ClockWorkaround, 50), time.Now().Add(time.Hour)); err != nil {
		t.Fatalf("AddWake() error = %v", err)
	}
	// The new severity's client has NO entry for case-1/workaround at all --
	// entity-service's own GetClockState reports not-found for it.
	client := &fakeActiveClocksClient{}
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})
	e.entity = client

	e.ReviseClocks(context.Background(), "case-1", "LOW", "CS0001", "WSO2-1", "Something broke", "api-manager", "Phoenix", "", "")

	if _, stillThere := st.wake[wakeMember("case-1", ClockWorkaround, 50)]; stillThere {
		t.Error("stale workaround wake entry survived ReviseClocks despite the new severity having no policy for it")
	}
}

// TestEngine_ReviseClocks_PreservesDisplayFieldsFromExistingRedisMeta
// confirms CaseType/State -- carried by neither the severity-changed event
// nor GetClockState -- are read back from whatever this clock's own Redis
// hash already held from before the revision, so a rebuilt clock's Chat
// card still shows them correctly rather than going blank.
func TestEngine_ReviseClocks_PreservesDisplayFieldsFromExistingRedisMeta(t *testing.T) {
	st := newFakeStore()
	if err := st.SetClock(context.Background(), "case-1", ClockResponse, ClockMeta{CaseNumber: "CS0001", CaseType: "CASE", State: "Work In Progress", StartedAt: time.Now()}); err != nil {
		t.Fatalf("SetClock() error = %v", err)
	}
	client := &fakeActiveClocksClient{clocks: []activeSLAClock{
		{CaseID: "case-1", ClockType: ClockResponse, StartedOn: timePtr(time.Now()), DurationSeconds: int64(time.Hour.Seconds())},
	}}
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})
	e.entity = client

	e.ReviseClocks(context.Background(), "case-1", "HIGH", "CS0001", "WSO2-1", "Something broke", "api-manager", "Phoenix", "", "")

	meta, found, err := st.GetClock(context.Background(), "case-1", ClockResponse)
	if err != nil {
		t.Fatalf("GetClock() error = %v", err)
	}
	if !found {
		t.Fatal("clock was not rebuilt")
	}
	if meta.CaseType != "CASE" || meta.State != "Work In Progress" {
		t.Errorf("meta = %+v, want CaseType/State carried forward from the pre-revision hash", meta)
	}
}

// TestEngine_ReviseClocks_CaseTypeTransfer_UpdatesCaseTypeMetadata guards a
// CodeRabbit-caught gap: ReviseClocks used to always preserve whatever
// CaseType was already in Redis, which is correct for a plain severity
// change (no type involved) but wrong for a genuine case-type transfer --
// the clock kept its stale pre-transfer type forever, so sendBreachAlert's
// own CaseType=="SERVICE_REQUEST" guard could never catch a case that
// transferred INTO a service request, and this engine would happily page a
// team for what is now an SR's SLA breach. newType ("service_request",
// entity-service's own raw, lowercase case type) must override the old
// Redis value, uppercased to match the convention every other CaseType
// value in this engine already uses.
func TestEngine_ReviseClocks_CaseTypeTransfer_UpdatesCaseTypeMetadata(t *testing.T) {
	st := newFakeStore()
	if err := st.SetClock(context.Background(), "case-1", ClockResponse, ClockMeta{CaseNumber: "CS0001", CaseType: "CASE", StartedAt: time.Now()}); err != nil {
		t.Fatalf("SetClock() error = %v", err)
	}
	client := &fakeActiveClocksClient{clocks: []activeSLAClock{
		{CaseID: "case-1", ClockType: ClockResponse, StartedOn: timePtr(time.Now()), DurationSeconds: int64(time.Hour.Seconds())},
	}}
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})
	e.entity = client

	e.ReviseClocks(context.Background(), "case-1", "", "CS0001", "WSO2-1", "Need an upgrade", "api-manager", "Phoenix", "service_request", "")

	meta, found, err := st.GetClock(context.Background(), "case-1", ClockResponse)
	if err != nil {
		t.Fatalf("GetClock() error = %v", err)
	}
	if !found {
		t.Fatal("clock was not rebuilt")
	}
	if meta.CaseType != "SERVICE_REQUEST" {
		t.Errorf("meta.CaseType = %q, want %q -- the transfer's own new type must override the stale pre-transfer value", meta.CaseType, "SERVICE_REQUEST")
	}
}

// TestEngine_ReviseClocks_EngagementTypeTransfer_UpdatesEngagementTypeMetadata
// is the regression test for the CodeRabbit-caught follow-up gap: a case
// transferring INTO a migration engagement must have its Redis-held
// EngagementType updated the same way CaseType already is just above --
// otherwise sendBreachAlert's CaseType=="ENGAGEMENT" &&
// EngagementType=="migration" suppression check keeps reading the stale
// pre-transfer value ("") forever, and never actually suppresses anything
// for the exact case this feature exists for.
func TestEngine_ReviseClocks_EngagementTypeTransfer_UpdatesEngagementTypeMetadata(t *testing.T) {
	st := newFakeStore()
	if err := st.SetClock(context.Background(), "case-1", ClockResponse, ClockMeta{CaseNumber: "CS0001", CaseType: "CASE", EngagementType: "", StartedAt: time.Now()}); err != nil {
		t.Fatalf("SetClock() error = %v", err)
	}
	client := &fakeActiveClocksClient{clocks: []activeSLAClock{
		{CaseID: "case-1", ClockType: ClockResponse, StartedOn: timePtr(time.Now()), DurationSeconds: int64(time.Hour.Seconds())},
	}}
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})
	e.entity = client

	e.ReviseClocks(context.Background(), "case-1", "", "CS0001", "WSO2-1", "Migrate us", "api-manager", "Phoenix", "engagement", "migration")

	meta, found, err := st.GetClock(context.Background(), "case-1", ClockResponse)
	if err != nil {
		t.Fatalf("GetClock() error = %v", err)
	}
	if !found {
		t.Fatal("clock was not rebuilt")
	}
	if meta.CaseType != "ENGAGEMENT" || meta.EngagementType != "migration" {
		t.Errorf("meta = {CaseType: %q, EngagementType: %q}, want {ENGAGEMENT, migration} -- the transfer's own new engagement type must override the stale pre-transfer value", meta.CaseType, meta.EngagementType)
	}
}

// TestEngine_ReviseClocks_SeverityChangeOnly_PreservesEngagementType confirms
// a plain severity change (newType/newEngagementType both "") never resets
// an already-set EngagementType back to "" -- the same preservation
// CaseType already gets via TestEngine_ReviseClocks_PreservesDisplayFieldsFromExistingRedisMeta.
func TestEngine_ReviseClocks_SeverityChangeOnly_PreservesEngagementType(t *testing.T) {
	st := newFakeStore()
	if err := st.SetClock(context.Background(), "case-1", ClockResponse, ClockMeta{CaseNumber: "CS0001", CaseType: "ENGAGEMENT", EngagementType: "migration", StartedAt: time.Now()}); err != nil {
		t.Fatalf("SetClock() error = %v", err)
	}
	client := &fakeActiveClocksClient{clocks: []activeSLAClock{
		{CaseID: "case-1", ClockType: ClockResponse, StartedOn: timePtr(time.Now()), DurationSeconds: int64(time.Hour.Seconds())},
	}}
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})
	e.entity = client

	e.ReviseClocks(context.Background(), "case-1", "HIGH", "CS0001", "WSO2-1", "Migrate us", "api-manager", "Phoenix", "", "")

	meta, found, err := st.GetClock(context.Background(), "case-1", ClockResponse)
	if err != nil {
		t.Fatalf("GetClock() error = %v", err)
	}
	if !found {
		t.Fatal("clock was not rebuilt")
	}
	if meta.CaseType != "ENGAGEMENT" || meta.EngagementType != "migration" {
		t.Errorf("meta = {CaseType: %q, EngagementType: %q}, want {ENGAGEMENT, migration} -- a plain severity change must not reset the engagement type", meta.CaseType, meta.EngagementType)
	}
}

// raceSimulatingStore wraps fakeStore and, right after a ClaimTier call
// succeeds for a chosen (caseID, clockType), simulates a concurrent
// registration replacing that clock with a new incarnation -- the exact
// race window between processDueMember's own GetClock read and its later
// AdvanceAlertedTier/RemoveWake calls that a CodeRabbit review caught: a
// second replica (or an overlapping Reconcile pass) landing a severity
// revision's fresh clock in that window.
type raceSimulatingStore struct {
	*fakeStore
	caseID, clockType string
	replacement       ClockMeta
	replacementWakeAt time.Time
}

func (r *raceSimulatingStore) ClaimTier(ctx context.Context, caseID, clockType string, tier int, startedAt time.Time) (bool, error) {
	claimed, err := r.fakeStore.ClaimTier(ctx, caseID, clockType, tier, startedAt)
	if claimed && err == nil && caseID == r.caseID && clockType == r.clockType {
		r.fakeStore.clocks[caseID+"|"+clockType] = r.replacement
		r.fakeStore.wake[wakeMember(caseID, clockType, tier)] = r.replacementWakeAt
	}
	return claimed, err
}

// TestEngine_ProcessDueMember_IncarnationChangedMidFlight_DoesNotClobberNewClock
// is the direct regression test for the CodeRabbit-flagged race: a tick
// that already won its (incarnation-scoped) claim under an OLD clock must
// not let its own AdvanceAlertedTier/RemoveWake calls afterward corrupt a
// DIFFERENT, NEWER incarnation that was registered for the identical
// (caseID, clockType) in the meantime -- neither clobbering its
// just-reset alerted-tier cursor nor deleting its own, independently
// scheduled wake entry.
func TestEngine_ProcessDueMember_IncarnationChangedMidFlight_DoesNotClobberNewClock(t *testing.T) {
	base := newFakeStore()
	oldStartedAt := time.Now().Add(-time.Hour)
	newStartedAt := time.Now().Add(time.Minute) // a genuinely different incarnation
	newWakeAt := time.Now().Add(time.Hour)      // the new clock's own, still-future tier-50 due time

	base.clocks["case-1|response"] = ClockMeta{StartedAt: oldStartedAt, Priority: "CATASTROPHIC"}
	base.wake[wakeMember("case-1", "response", 50)] = time.Now().Add(-time.Minute) // due now, under the OLD incarnation

	raceStore := &raceSimulatingStore{
		fakeStore:         base,
		caseID:            "case-1",
		clockType:         "response",
		replacement:       ClockMeta{StartedAt: newStartedAt, Priority: "HIGH"},
		replacementWakeAt: newWakeAt,
	}
	e := &Engine{store: raceStore, pub: &fakePublisher{}, chat: &fakeChat{}, links: fakeLinks{}, slaEmailSendingEnabled: true}

	if err := e.Tick(context.Background(), time.Now()); err != nil {
		t.Fatalf("Tick() error = %v", err)
	}

	got := base.clocks["case-1|response"]
	if !got.StartedAt.Equal(newStartedAt) {
		t.Fatalf("test setup broken: clock is not the new incarnation (got StartedAt = %v)", got.StartedAt)
	}
	if got.AlertedTier != 0 {
		t.Errorf("new incarnation's AlertedTier = %d, want 0 -- the stale tick must not advance a cursor that isn't its own", got.AlertedTier)
	}
	gotWakeAt, stillPresent := base.wake[wakeMember("case-1", "response", 50)]
	if !stillPresent {
		t.Fatal("new incarnation's own wake entry was removed by the stale tick -- its real future alert is now lost")
	}
	if !gotWakeAt.Equal(newWakeAt) {
		t.Errorf("wake entry due time = %v, want the new incarnation's own %v (unchanged)", gotWakeAt, newWakeAt)
	}
}

// --- isSameClockIncarnation / isTerminalSLAStage ---

func TestIsSameClockIncarnation(t *testing.T) {
	base := time.Date(2026, 1, 5, 10, 0, 0, 0, time.UTC)

	cases := []struct {
		name            string
		entityStartedOn *time.Time
		redisStartedAt  time.Time
		want            bool
	}{
		{"identical instant", &base, base, true},
		{"a few seconds apart (ordinary processing lag)", ptrTime(base.Add(2 * time.Second)), base, true},
		{"just inside the tolerance", ptrTime(base.Add(clockIncarnationTolerance - time.Second)), base, true},
		{"just outside the tolerance", ptrTime(base.Add(clockIncarnationTolerance + time.Second)), base, false},
		{"entity-service's own instant is EARLIER (clock skew), still close", ptrTime(base.Add(-2 * time.Second)), base, true},
		{"a genuinely new incarnation, hours later", ptrTime(base.Add(4 * time.Hour)), base, false},
		{"entity-service reports no startedOn at all", nil, base, true},
		{"redis has no startedAt at all (defensive, shouldn't happen for a real wake entry)", &base, time.Time{}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := isSameClockIncarnation(c.entityStartedOn, c.redisStartedAt); got != c.want {
				t.Errorf("isSameClockIncarnation(%v, %v) = %v, want %v", c.entityStartedOn, c.redisStartedAt, got, c.want)
			}
		})
	}
}

func ptrTime(t time.Time) *time.Time { return &t }

func TestIsTerminalSLAStage(t *testing.T) {
	cases := map[string]bool{
		"ACHIEVED":    true,
		"CANCELLED":   true,
		"COMPLETED":   true,
		"achieved":    true, // case-insensitive
		"IN_PROGRESS": false,
		"BREACHED":    false, // deliberately not terminal -- see isTerminalSLAStage's own doc comment
		"PAUSED":      false,
		"":            false,
	}
	for stage, want := range cases {
		if got := isTerminalSLAStage(stage); got != want {
			t.Errorf("isTerminalSLAStage(%q) = %v, want %v", stage, got, want)
		}
	}
}

// --- Redis retry + degraded-fallback deferral (processDueMemberFallback) ---

// alwaysFailingGetClockStore wraps fakeStore and fails every GetClock call,
// simulating Redis being unreachable for that one operation (e.g. a
// partial/transient outage) while DueMembers itself still worked (the wake
// member was found, which is how processDueMember ever gets this far).
type alwaysFailingGetClockStore struct {
	*fakeStore
	getClockCalls int
}

func (s *alwaysFailingGetClockStore) GetClock(ctx context.Context, caseID, clockType string) (ClockMeta, bool, error) {
	s.getClockCalls++
	return ClockMeta{}, false, errors.New("redis unavailable")
}

// TestTick_RedisUnavailable_DefersRatherThanSendingADegradedAlert is the
// end-to-end regression for the simplified fallback: when Redis's GetClock
// fails even after withRedisRetry's bounded retries, Tick no longer sends a
// degraded alert from entity-service's own live state -- it logs and leaves
// the wake entry exactly where it was, so the next tick (once Redis
// recovers) handles it through the normal, idempotent processDueMember
// path. Tick itself reports no error (a Redis-unreachable GetClock is a
// handled, not a failed, outcome) and the wake entry survives untouched.
func TestTick_RedisUnavailable_DefersRatherThanSendingADegradedAlert(t *testing.T) {
	base := newFakeStore()
	wakeAt := time.Now().Add(-time.Minute)
	base.wake[wakeMember("case-1", ClockResponse, 50)] = wakeAt
	st := &alwaysFailingGetClockStore{fakeStore: base}

	chat := &fakeChat{}
	e := newTestEngine(st, chat, &fakePublisher{})
	e.entity = &fakeEntityClockStatus{states: map[string]clockState{
		"case-1|response": {Found: true, BusinessElapsedPercent: 62, Stage: "IN_PROGRESS"},
	}}

	if err := e.Tick(context.Background(), time.Now()); err != nil {
		t.Fatalf("Tick() error = %v, want nil (a Redis-unreachable member is deferred, not failed)", err)
	}
	if st.getClockCalls != redisRetryAttempts {
		t.Errorf("GetClock calls = %d, want %d (every retry attempt)", st.getClockCalls, redisRetryAttempts)
	}
	if len(chat.calls) != 0 {
		t.Fatalf("chat calls = %+v, want none -- no alert should be sent while Redis is unreachable", chat.calls)
	}
	gotWakeAt, stillPresent := base.wake[wakeMember("case-1", ClockResponse, 50)]
	if !stillPresent {
		t.Fatal("wake entry was removed, want it left in place for the next tick to re-examine once Redis recovers")
	}
	if !gotWakeAt.Equal(wakeAt) {
		t.Errorf("wake entry due time = %v, want unchanged %v", gotWakeAt, wakeAt)
	}
}

// TestTick_RedisUnavailable_MultipleDueMembers_NoneAlertAndAllSurvive covers
// the shape that used to risk a duplicate send under the old fallback design
// (both the 50% and 75% wake members due in the same tick, e.g. after a
// prolonged outage): with no degraded send at all, both are simply left for
// the next successful tick, which is what actually claims and sends each
// tier exactly once via the normal path.
func TestTick_RedisUnavailable_MultipleDueMembers_NoneAlertAndAllSurvive(t *testing.T) {
	base := newFakeStore()
	base.wake[wakeMember("case-1", ClockResponse, 50)] = time.Now().Add(-time.Minute)
	base.wake[wakeMember("case-1", ClockResponse, 75)] = time.Now().Add(-30 * time.Second)
	st := &alwaysFailingGetClockStore{fakeStore: base}

	chat := &fakeChat{}
	e := newTestEngine(st, chat, &fakePublisher{})

	if err := e.Tick(context.Background(), time.Now()); err != nil {
		t.Fatalf("Tick() error = %v, want nil", err)
	}
	if len(chat.calls) != 0 {
		t.Fatalf("chat calls = %+v, want none", chat.calls)
	}
	for _, tier := range []int{50, 75} {
		if _, ok := base.wake[wakeMember("case-1", ClockResponse, tier)]; !ok {
			t.Errorf("wake entry for tier %d was removed, want it left for the next tick", tier)
		}
	}
}

// --- ApplyStateEffects pause status is wired from entity-service, not a
// --- hardcoded state list ---

// TestApplyStateEffects_PauseStatus_DrivenByEntityService_NotByStatusString
// is the direct regression for the removed hardcoded pause-state list: a
// status string that was NEVER in that old list ("Pending Customer Update")
// still pauses the clock, as long as entity-service's own record says so --
// proving pause/resume is no longer decided by matching the status string
// at all.
func TestApplyStateEffects_PauseStatus_DrivenByEntityService_NotByStatusString(t *testing.T) {
	st := newFakeStore()
	e := newTestEngine(st, &fakeChat{}, &fakePublisher{})
	e.entity = entityWithCatastrophicDurations("case-1")
	e.RegisterClocks(context.Background(), "case-1", "CATASTROPHIC", time.Now(), "CS0001", "", "", "CASE", "", "", "")

	e.entity = &fakeEntityClockStatus{states: map[string]clockState{
		"case-1|" + ClockWorkaround: {Found: true, IsPaused: true},
		"case-1|" + ClockResolution: {Found: true, IsPaused: true},
	}}
	e.ApplyStateEffects(context.Background(), "case-1", "Pending Customer Update")

	if meta, _, _ := st.GetClock(context.Background(), "case-1", ClockWorkaround); !meta.Paused {
		t.Error("workaround clock not paused for a status entity-service reports as paused, even though that status string was never in the old hardcoded list")
	}
	if meta, _, _ := st.GetClock(context.Background(), "case-1", ClockResolution); !meta.Paused {
		t.Error("resolution clock not paused for a status entity-service reports as paused")
	}

	// The converse: "Awaiting Info" -- the status that USED to always mean
	// pause under the old hardcoded list -- does NOT pause when
	// entity-service's own record says this clock is not paused (e.g. a
	// policy whose pause_condition doesn't include this state at all).
	e.entity = &fakeEntityClockStatus{states: map[string]clockState{
		"case-1|" + ClockWorkaround: {Found: true, IsPaused: false},
		"case-1|" + ClockResolution: {Found: true, IsPaused: false},
	}}
	e.ApplyStateEffects(context.Background(), "case-1", "Awaiting Info")

	if meta, _, _ := st.GetClock(context.Background(), "case-1", ClockWorkaround); meta.Paused {
		t.Error("workaround clock paused on \"Awaiting Info\" even though entity-service's own record says it is not paused -- the old hardcoded list must no longer decide this")
	}
}

func TestEntityPauseStatus_NoEntityClient_DefaultsToNotPaused(t *testing.T) {
	e := &Engine{}
	if got, _ := e.entityPauseStatus(context.Background(), "case-1", ClockWorkaround); got {
		t.Error("entityPauseStatus() = true with no entity client, want false (fail open toward sending, not suppressing)")
	}
}

func TestEntityPauseStatus_LookupFailure_DefaultsToNotPaused(t *testing.T) {
	e := &Engine{entity: &fakeEntityClockStatus{err: errors.New("unreachable")}}
	if got, _ := e.entityPauseStatus(context.Background(), "case-1", ClockWorkaround); got {
		t.Error("entityPauseStatus() = true on a lookup failure, want false (fail open)")
	}
}

func TestEntityPauseStatus_NotFound_DefaultsToNotPaused(t *testing.T) {
	e := &Engine{entity: &fakeEntityClockStatus{}} // no states -- Found: false
	if got, _ := e.entityPauseStatus(context.Background(), "case-1", ClockWorkaround); got {
		t.Error("entityPauseStatus() = true when entity-service has no record, want false")
	}
}
