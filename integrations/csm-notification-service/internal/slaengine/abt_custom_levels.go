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
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/abtalerts"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/notifications"
)

// ABTLevelChecker posts the ABT case alert card at the custom SLA levels an
// ABT space picks (any checkpoint but 50, 75 and 100). It only reads the
// engine's clocks and keeps its own claims and notes, so the engine's own
// alerts are untouched. A run is idle until a space saves a custom level; then,
// for each clock with a pending custom level:
//
//  1. A clock looked up before has a note (abtLevelNote): the soonest it can
//     reach its next level. Business time never runs faster than wall time, so
//     a note is never late. It is not looked up before then unless a space has
//     added a level the note does not cover.
//  2. A clock never looked up is placed from the engine's 100% wake time. On a
//     24x7 response or workaround clock that estimate is never behind (pauses
//     only push the wake later), so a clock not yet at its level is skipped;
//     on other clocks it only orders the lookups.
//  3. The lookup takes entity-service's BusinessElapsedPercent (GetClockState),
//     so pauses and business days are not redone here. A finished clock is
//     done; a missing, paused or other-incarnation one is asked again after a
//     few runs, and a failed lookup next run.
//  4. Each reached level is claimed once per clock incarnation (ClaimABTLevel).
//     Within abtLevelSlack it posts; passed long ago it is claimed silently, so
//     nobody gets a stale "30%" for a case at 70%.
//
// A run looks up at most maxLookups clocks, most urgent first, and stops once
// half the interval has gone on lookups (after at least abtLevelMinLookups).
// Cards are logged and not retried, and can be up to one interval late.
type ABTLevelChecker struct {
	store      abtLevelStore
	entity     entityClockStatusClient
	rules      abtLevelRules
	cards      abtCardSender
	links      linkResolver
	enabled    bool
	interval   time.Duration
	maxLookups int
	now        func() time.Time
	// failed counts this run's failed lookups, and lastFailure says why the
	// last one failed: one summary line per run, not one per clock.
	failed      int
	lastFailure string
}

// abtLevelRules abstracts abtalerts.Store for tests.
type abtLevelRules interface {
	Match(a abtalerts.Alert) []string
	Space(audience string) string
	CustomLevels(a abtalerts.Alert) []int
	CustomLevelsAnyTeam(a abtalerts.Alert) []int
	HasCustomLevels() bool
}

// abtLevelStore is the part of Store the checker uses.
type abtLevelStore interface {
	ListClockKeys(ctx context.Context) ([]string, error)
	GetClocks(ctx context.Context, ids []string) []ClockRead
	ClaimABTLevel(ctx context.Context, caseID, clockType string, level int, startedAt time.Time) (bool, error)
	ReleaseABTLevel(ctx context.Context, caseID, clockType string, level int, startedAt time.Time) error
	ABTLevelNotes(ctx context.Context) (map[string]string, error)
	SetABTLevelNote(ctx context.Context, inc, note string) error
	DropABTLevelNotes(ctx context.Context, incs []string) error
	WakeScores(ctx context.Context, members []string) (map[string]float64, error)
}

const (
	// DefaultABTLevelMaxLookups bounds the entity-service lookups of one run
	// (ABT_SLA_CUSTOM_LEVELS_MAX_LOOKUPS): one small, indexed read each, about
	// one a second at the default 5-minute interval.
	DefaultABTLevelMaxLookups = 300
	// abtLevelLookupTimeout bounds one lookup.
	abtLevelLookupTimeout = 10 * time.Second
	// abtLevelMinSlack is the least slack, in percentage points, a level may
	// be passed by and still post its card (see abtLevelSlack).
	abtLevelMinSlack = 10.0
	// abtLevelMinLookups is how many lookups a run makes whatever its time
	// budget (up to maxLookups).
	abtLevelMinLookups = 10
	// abtLevelBackoffRuns is how many runs a paused clock, or one
	// entity-service holds as another incarnation, waits before it is asked
	// about again.
	abtLevelBackoffRuns = 3
)

// NewABTLevelChecker builds the checker. slaAlertsEnabled is
// SLA_EMAIL_SENDING_ENABLED; interval is how often Run checks, normally
// SLA_TICK_INTERVAL; maxLookups bounds a run's lookups (0 or less is
// DefaultABTLevelMaxLookups).
func NewABTLevelChecker(
	store abtLevelStore, entity entityClockStatusClient, rules abtLevelRules, cards abtCardSender,
	links linkResolver, slaAlertsEnabled bool, interval time.Duration, maxLookups int,
) *ABTLevelChecker {
	if maxLookups <= 0 {
		maxLookups = DefaultABTLevelMaxLookups
	}
	return &ABTLevelChecker{
		store: store, entity: entity, rules: rules, cards: cards, links: links,
		enabled: slaAlertsEnabled, interval: interval, maxLookups: maxLookups, now: time.Now,
	}
}

// Run calls Check every interval until ctx ends. A run that takes longer
// than the interval delays the next; runs never overlap.
func (c *ABTLevelChecker) Run(ctx context.Context) {
	slog.InfoContext(ctx, "slaengine: abt custom sla level check started",
		"interval", c.interval, "maxLookups", c.maxLookups)
	ticker := time.NewTicker(c.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := c.Check(ctx, time.Now()); err != nil {
				slog.ErrorContext(ctx, "slaengine: abt custom sla level check failed", "err", err)
			}
		}
	}
}

// abtLevelCandidate is a clock a run may look up.
type abtLevelCandidate struct {
	key, caseID, clockType, inc string
	meta                        ClockMeta
	levels                      []int
	due                         time.Time // zero: most urgent (no note, no estimate)
}

// abtLevelNote is a clock incarnation's note: when to look it up next
// (zero: never again, the clock is done) and the levels it was worked out
// for. Stored as "<epoch seconds>|<levels>" or "done|<levels>".
type abtLevelNote struct {
	next   time.Time
	done   bool
	levels []int
}

func (n abtLevelNote) String() string {
	parts := make([]string, len(n.levels))
	for i, l := range n.levels {
		parts[i] = strconv.Itoa(l)
	}
	when := "done"
	if !n.done {
		when = strconv.FormatInt(n.next.Unix(), 10)
	}
	return when + "|" + strings.Join(parts, ",")
}

func parseABTLevelNote(s string) (abtLevelNote, bool) {
	when, levels, ok := strings.Cut(s, "|")
	if !ok {
		return abtLevelNote{}, false
	}
	var n abtLevelNote
	if when == "done" {
		n.done = true
	} else {
		sec, err := strconv.ParseInt(when, 10, 64)
		if err != nil {
			return abtLevelNote{}, false
		}
		n.next = time.Unix(sec, 0)
	}
	for _, f := range strings.Split(levels, ",") {
		if f == "" {
			continue
		}
		l, err := strconv.Atoi(f)
		if err != nil {
			return abtLevelNote{}, false
		}
		n.levels = append(n.levels, l)
	}
	return n, true
}

// covers reports whether the note was worked out for every one of levels: a
// level added since (a new space, a lower checkpoint) makes it stale.
func (n abtLevelNote) covers(levels []int) bool {
	for _, l := range levels {
		if !slices.Contains(n.levels, l) {
			return false
		}
	}
	return true
}

// Check runs one pass (see ABTLevelChecker). Not safe to call concurrently.
func (c *ABTLevelChecker) Check(ctx context.Context, now time.Time) error {
	if !c.enabled || c.rules == nil || c.cards == nil || c.entity == nil || c.links == nil {
		return nil
	}
	if !c.rules.HasCustomLevels() {
		// Nothing to remember for: drop the notes, so a level saved later
		// starts from fresh estimates.
		if err := c.store.DropABTLevelNotes(ctx, nil); err != nil {
			return fmt.Errorf("slaengine: abt custom sla levels: drop notes: %w", err)
		}
		return nil
	}
	keys, err := c.store.ListClockKeys(ctx)
	if err != nil {
		return fmt.Errorf("slaengine: abt custom sla levels: list clocks: %w", err)
	}
	rawNotes, err := c.store.ABTLevelNotes(ctx)
	if err != nil {
		return fmt.Errorf("slaengine: abt custom sla levels: read notes: %w", err)
	}
	// Every clock is read in pipelined chunks, not one round trip each: this
	// runs on every replica, over every clock, each interval.
	keys = slices.DeleteFunc(keys, func(key string) bool {
		_, _, ok := splitClockKey(key)
		return !ok
	})
	reads := c.store.GetClocks(ctx, keys)
	seen := map[string]bool{}
	var pending []abtLevelCandidate
	var errs []error
	for i, key := range keys {
		caseID, clockType, _ := splitClockKey(key)
		meta, found, err := reads[i].Meta, reads[i].Found, reads[i].Err
		if err != nil {
			// Its incarnation is unknown, so every note of this clock is kept:
			// a read blip must not cost the clock its note.
			for inc := range rawNotes {
				if strings.HasPrefix(inc, key+"|") {
					seen[inc] = true
				}
			}
			errs = append(errs, fmt.Errorf("%s: %w", key, err))
			continue
		}
		if !found || meta.StartedAt.IsZero() {
			continue
		}
		inc := key + "|" + strconv.FormatInt(meta.StartedAt.UnixNano(), 10)
		levels := c.pendingLevels(meta)
		if len(levels) == 0 {
			continue
		}
		seen[inc] = true
		cand := abtLevelCandidate{
			key: key, caseID: caseID, clockType: clockType, inc: inc, meta: meta, levels: levels,
		}
		if note, ok := parseABTLevelNote(rawNotes[inc]); ok && note.covers(levels) {
			if note.done || note.next.After(now.Add(c.dueSlack())) {
				continue
			}
			cand.due = note.next
		} else {
			cand.due = time.Time{} // estimated below
		}
		pending = append(pending, cand)
	}
	due, err := c.estimate(ctx, now, pending, rawNotes)
	if err != nil {
		errs = append(errs, err)
	}
	// The most urgent first; key order breaks ties.
	slices.SortFunc(due, func(a, b abtLevelCandidate) int {
		if d := a.due.Compare(b.due); d != 0 {
			return d
		}
		return strings.Compare(a.key, b.key)
	})
	c.failed, c.lastFailure = 0, ""
	// The time budget counts lookups only, not the reads above, and a run
	// always makes at least abtLevelMinLookups, so a slow scan cannot stop
	// every run before its first lookup.
	started, budget := c.now(), c.interval/2
	for i, cand := range due {
		overBudget := budget > 0 && i >= min(abtLevelMinLookups, c.maxLookups) &&
			c.now().Sub(started) > budget
		if i == c.maxLookups || overBudget {
			slog.InfoContext(ctx,
				"slaengine: abt custom sla levels: run stopped at its limit, the rest wait for the next run",
				"lookedUp", i, "waiting", len(due)-i)
			break
		}
		if err := c.checkClock(ctx, now, cand); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", cand.key, err))
		}
	}
	if c.failed > 0 {
		slog.WarnContext(ctx,
			"slaengine: abt custom sla levels: clock state lookups failed this run, trying them again next run",
			"failed", c.failed, "lastErr", c.lastFailure)
	}
	// Notes of clocks this run did not see are dropped. Another replica whose
	// rules are a refresh behind may drop a note this one still uses; that
	// costs a lookup, never a card (the level claims are what post once).
	var gone []string
	for inc := range rawNotes {
		if !seen[inc] {
			gone = append(gone, inc)
		}
	}
	if len(gone) > 0 {
		if err := c.store.DropABTLevelNotes(ctx, gone); err != nil {
			errs = append(errs, fmt.Errorf("slaengine: abt custom sla levels: drop notes: %w", err))
		}
	}
	return joinCapped(errs)
}

// maxJoinedErrors is how many of a run's errors Check returns in full; the
// rest are only counted, so a Redis outage over many clocks logs one line of
// bounded size.
const maxJoinedErrors = 3

// joinCapped joins errs, keeping the first maxJoinedErrors and the count.
func joinCapped(errs []error) error {
	if len(errs) <= maxJoinedErrors {
		return errors.Join(errs...)
	}
	return fmt.Errorf("%d errors, the first %d: %w",
		len(errs), maxJoinedErrors, errors.Join(errs[:maxJoinedErrors]...))
}

// dueSlack is how early a note's or estimate's time may be and still count
// as due this run: a tenth of the interval, so a ticker firing a little
// before the time a previous run noted (now + interval) does not push the
// clock a whole run later.
func (c *ABTLevelChecker) dueSlack() time.Duration {
	return c.interval / 10
}

// estimate places the candidates with no usable note (ABTLevelChecker, step
// 2) by when they reach their lowest pending level. A clock with no wake to go
// by stays most urgent; candidates with a note are returned as they are.
func (c *ABTLevelChecker) estimate(
	ctx context.Context, now time.Time, cands []abtLevelCandidate, rawNotes map[string]string,
) ([]abtLevelCandidate, error) {
	var members []string
	for _, cand := range cands {
		if !cand.due.IsZero() {
			continue
		}
		members = append(members, wakeMember(cand.caseID, cand.clockType, 100))
	}
	scores, err := c.store.WakeScores(ctx, members)
	if err != nil {
		// Without wake times, every clock with no note counts as most urgent.
		scores, err = map[string]float64{}, fmt.Errorf("slaengine: abt custom sla levels: read wake times: %w", err)
	}
	out := cands[:0]
	for _, cand := range cands {
		if !cand.due.IsZero() {
			out = append(out, cand)
			continue
		}
		sc, ok := scores[wakeMember(cand.caseID, cand.clockType, 100)]
		if !ok {
			out = append(out, cand)
			continue
		}
		start := cand.meta.StartedAt
		span := time.Unix(int64(sc), 0).Sub(start)
		if span <= 0 {
			out = append(out, cand)
			continue
		}
		at := start.Add(time.Duration(float64(span) * float64(cand.levels[0]) / 100))
		exact := cand.meta.Schedule != slaScheduleWSO2BusinessDays && cand.clockType != ClockResolution
		if exact && at.After(now.Add(c.dueSlack())) {
			continue
		}
		cand.due = at
		out = append(out, cand)
	}
	return out, err
}

// splitClockKey splits a ListClockKeys entry ("<caseId>|<clockType>").
func splitClockKey(key string) (caseID, clockType string, ok bool) {
	i := strings.LastIndex(key, "|")
	if i <= 0 || i == len(key)-1 {
		return "", "", false
	}
	return key[:i], key[i+1:], true
}

// abtSLATeam is the team an SLA clock's ABT cards match, and whether it is a
// confirmed no-ABT case: the clock-state lookup's abtTeam when it names one,
// else the team the clock was registered with, else a no-ABT match only when
// the lookup said noAbt. With none of these the team is unknown and matches
// no rule. The lookup's noAbt never overrides a registered team: a clock
// registered with a team is that team's (the lookup may predate the team, or
// be another row's answer).
func abtSLATeam(meta ClockMeta, state clockState) (team string, noABT bool) {
	if state.Found {
		if t := strings.TrimSpace(state.ABTTeam); t != "" {
			return t, false
		}
	}
	if t := strings.TrimSpace(meta.Team); t != "" {
		return t, false
	}
	return "", state.Found && state.NoABT
}

// abtSLAKind is the ABT SLA alert kind for a clock's case type. sendBreachAlert
// and the custom level check both use it.
func abtSLAKind(caseType string) (kind abtalerts.Kind, securityReport bool) {
	if caseType == "SECURITY_REPORT_ANALYSIS" {
		return abtalerts.KindSecurityReportSLA, true
	}
	return abtalerts.KindCaseSLA, false
}

// pendingLevels is the custom levels, ascending, some space may want for
// this clock, before its lookup says its ABT; nil for a clock it never posts
// for. Only the lookup knows the clock's ABT: one registered with no team may
// have one (or be a confirmed no-ABT case), and one registered with a team
// may since have moved to another (abtSLATeam prefers the lookup's abtTeam,
// as sendBreachAlert's cards do). So every clock takes every rule's levels
// (CustomLevelsAnyTeam), and checkClock keeps only its team's (wantedLevels).
// Levels already claimed come back too: their claim says so at the next
// lookup (see abtLevelNote.covers).
func (c *ABTLevelChecker) pendingLevels(meta ClockMeta) []int {
	if meta.AlertedTier >= 100 || meta.Paused || meta.CaseType == CaseTypeIncident ||
		abtalerts.NotACase(meta.CaseType) {
		return nil
	}
	kind, _ := abtSLAKind(meta.CaseType)
	return c.rules.CustomLevelsAnyTeam(abtalerts.Alert{Kind: kind, Severity: meta.Priority})
}

// wantedLevels is the pending levels the clock's spaces want once the lookup
// said its ABT (abtSLATeam).
func (c *ABTLevelChecker) wantedLevels(meta ClockMeta, state clockState, pending []int) []int {
	kind, _ := abtSLAKind(meta.CaseType)
	team, noABT := abtSLATeam(meta, state)
	levels := c.rules.CustomLevels(abtalerts.Alert{Team: team, NoABT: noABT, Kind: kind, Severity: meta.Priority})
	var wanted []int
	for _, l := range pending {
		if slices.Contains(levels, l) {
			wanted = append(wanted, l)
		}
	}
	return wanted
}

// pausedBackoff is how long a paused clock waits before it is asked again:
// abtLevelBackoffRuns runs, but no longer than its slack less one run, so a
// clock that resumes just after the lookup is asked again before it is past
// a level's slack (a 1-hour clock on 5-minute runs moves 25 points in three
// runs, past the 16.7 points of slack). Never less than one run.
func (c *ABTLevelChecker) pausedBackoff(durationSeconds int64) time.Duration {
	backoff := abtLevelBackoffRuns * c.interval
	if durationSeconds <= 0 {
		return backoff
	}
	slack := time.Duration(c.abtLevelSlack(durationSeconds) / 100 * float64(durationSeconds) * float64(time.Second))
	return max(c.interval, min(backoff, slack-c.interval))
}

// abtLevelSlack is how far past a level, in percentage points, a clock may be
// and still post that level's card: two runs' worth of the clock, at least
// abtLevelMinSlack.
func (c *ABTLevelChecker) abtLevelSlack(durationSeconds int64) float64 {
	if durationSeconds <= 0 {
		return abtLevelMinSlack
	}
	return max(abtLevelMinSlack, 2*c.interval.Seconds()/float64(durationSeconds)*100)
}

// checkClock asks entity-service for one clock's live percentage, handles
// each pending level it has reached, and writes the clock's note (when to
// ask next, for which levels). A lookup failure is logged and left for the
// next run; a claim or note failure is returned.
func (c *ABTLevelChecker) checkClock(ctx context.Context, now time.Time, cand abtLevelCandidate) error {
	caseID, clockType, meta, inc := cand.caseID, cand.clockType, cand.meta, cand.inc
	lookupCtx, cancel := context.WithTimeout(ctx, abtLevelLookupTimeout)
	state, err := c.entity.GetClockState(lookupCtx, caseID, clockType, meta.SLAID)
	cancel()
	note := abtLevelNote{levels: cand.levels}
	if err != nil {
		// Asked again next run, behind the clocks that are due, so one that
		// keeps failing does not take the front of every run.
		c.failed, c.lastFailure = c.failed+1, apierror.StatusSummary(err)
		slog.DebugContext(ctx, "slaengine: abt custom sla levels: clock state lookup failed, trying again next run",
			"caseId", caseID, "clockType", clockType, "err", c.lastFailure)
		note.next = now.Add(c.interval)
		return c.store.SetABTLevelNote(ctx, inc, note.String())
	}
	// The same order as verifyTierStillDue: without this clock's own sla row
	// id (a clock from before ClockMeta.SLAID), entity-service answers for
	// the most recently started row on the target, which may be another
	// policy's, so "finished" is trusted only for this row or this
	// incarnation, and "not found" is asked again rather than taken as gone.
	switch {
	case !state.Found:
		note.next = now.Add(abtLevelBackoffRuns * c.interval)
		return c.store.SetABTLevelNote(ctx, inc, note.String())
	case meta.SLAID != "" && isTerminalSLAStage(state.Stage) && !state.HasBreached:
		note.done = true // finished: none of its levels can come
		return c.store.SetABTLevelNote(ctx, inc, note.String())
	case !isSameClockIncarnation(state.StartedOn, meta.StartedAt):
		note.next = now.Add(abtLevelBackoffRuns * c.interval)
		return c.store.SetABTLevelNote(ctx, inc, note.String())
	case isTerminalSLAStage(state.Stage) && !state.HasBreached:
		note.done = true
		return c.store.SetABTLevelNote(ctx, inc, note.String())
	case state.IsPaused && !state.HasBreached:
		note.next = now.Add(c.pausedBackoff(state.DurationSeconds))
		return c.store.SetABTLevelNote(ctx, inc, note.String())
	}
	// Every clock was a candidate for every rule's levels; now that the
	// lookup named its ABT, only its spaces' count. With none, it is asked
	// again after the backoff (a team may be set or changed later).
	wanted := c.wantedLevels(meta, state, cand.levels)
	if len(wanted) == 0 {
		note.next = now.Add(abtLevelBackoffRuns * c.interval)
		return c.store.SetABTLevelNote(ctx, inc, note.String())
	}
	elapsed := state.BusinessElapsedPercent
	if state.HasBreached {
		elapsed = max(elapsed, 100)
	}
	slack := c.abtLevelSlack(state.DurationSeconds)
	// Done only once every candidate level is behind the clock, not only its
	// ABT's: the note covers all of cand.levels, so a level another ABT picks
	// is asked about when the clock reaches it, by which time this ABT may
	// have picked it too or the case may have moved to that ABT.
	note.done = true
	for _, level := range cand.levels {
		if elapsed < float64(level) {
			note.done, note.next = false, nextABTLevelCheck(now, level, elapsed, state.DurationSeconds)
			break
		}
	}
	for _, level := range wanted {
		if elapsed < float64(level) {
			break
		}
		claimed, err := c.store.ClaimABTLevel(ctx, caseID, clockType, level, meta.StartedAt)
		if err != nil {
			return fmt.Errorf("claim %d%%: %w", level, err)
		}
		if !claimed {
			continue
		}
		if elapsed >= 100 || elapsed >= float64(level)+slack {
			slog.InfoContext(ctx, "slaengine: abt custom sla level passed too long ago, not posting",
				"caseId", caseID, "clockType", clockType, "level", level, "elapsedPercent", elapsed)
			continue
		}
		if c.post(ctx, caseID, clockType, meta, state, level) {
			continue
		}
		// No space got the card and at least one failed: give the level back
		// and ask about the clock again next run, while the level is still
		// within its slack (past it, the claim is kept without a card). A
		// space that did get it is never sent it twice: then nothing is given
		// back.
		if err := c.store.ReleaseABTLevel(ctx, caseID, clockType, level, meta.StartedAt); err != nil {
			return fmt.Errorf("release %d%%: %w", level, err)
		}
		slog.InfoContext(ctx, "slaengine: abt custom sla level card reached no space, trying again next run",
			"caseId", caseID, "clockType", clockType, "level", level)
		if retry := now.Add(c.interval); note.done || note.next.After(retry) {
			note.done, note.next = false, retry
		}
	}
	return c.store.SetABTLevelNote(ctx, inc, note.String())
}

// nextABTLevelCheck is the soonest a clock at elapsed percent can reach
// level: the share left of its duration, from now (never late; see
// ABTLevelChecker, step 1). With no duration known it is now.
func nextABTLevelCheck(now time.Time, level int, elapsed float64, durationSeconds int64) time.Time {
	if durationSeconds <= 0 {
		return now
	}
	left := (float64(level) - elapsed) / 100 * float64(durationSeconds)
	return now.Add(time.Duration(left * float64(time.Second)))
}

// post sends the level's card to every space that takes it, at once, and logs
// each outcome. settled is false only when no space got the card and at
// least one failed (a removed space is not a failure): checkClock then gives
// the level back so the next run tries again.
func (c *ABTLevelChecker) post(
	ctx context.Context, caseID, clockType string, meta ClockMeta, state clockState, level int,
) (settled bool) {
	kind, securityReport := abtSLAKind(meta.CaseType)
	team, noABT := abtSLATeam(meta, state)
	caseNumber := meta.CaseNumber
	if caseNumber == "" {
		caseNumber = caseID
	}
	card := notifications.ABTSLAAlert(clockType, tierLabel(level), securityReport, meta.Priority,
		team, meta.Product, caseNumber, meta.WSO2CaseID, meta.CaseTitle, c.links.CSMLink(caseID))
	audiences := c.rules.Match(abtalerts.Alert{
		Team: team, NoABT: noABT, Kind: kind, Severity: meta.Priority, SLALevel: level,
	})
	results := abtalerts.PostAll(ctx, audiences, func(ctx context.Context, audience string) error {
		return c.cards.SendABTCaseAlert(ctx, audience, card)
	})
	sent, failed := false, false
	for _, audience := range audiences {
		if errors.Is(results[audience], notifications.ErrNoABTSpace) {
			slog.InfoContext(ctx, "slaengine: abt custom sla level card skipped, the space was just removed",
				"caseId", caseID, "clockType", clockType, "level", level,
				"chatSpace", audience, "space", c.rules.Space(audience))
			continue
		}
		if err := results[audience]; err != nil {
			failed = true
			slog.ErrorContext(ctx, "slaengine: failed to send abt custom sla level card",
				"caseId", caseID, "clockType", clockType, "level", level,
				"chatSpace", audience, "space", c.rules.Space(audience), "err", apierror.StatusSummary(err))
			continue
		}
		sent = true
		slog.InfoContext(ctx, "slaengine: abt custom sla level card sent",
			"caseId", caseID, "clockType", clockType, "level", level,
			"chatSpace", audience, "space", c.rules.Space(audience))
	}
	return sent || !failed
}
