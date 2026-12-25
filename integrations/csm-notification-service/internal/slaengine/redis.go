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
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// wakeKey is the single Redis sorted-set key this engine uses as its
// scheduling index: member = "<caseId>|<clockType>|<tier>", score = the Unix
// timestamp that member becomes due at. One key for the whole engine (not
// one per case) — the ZRANGE ... BYSCORE query below scans the whole set in
// one round trip per tick regardless of how many clocks are registered.
// Ported from the pre-poll design's own WakeIndex (see this package's own
// CLAUDE.md section for the history) — ClockMeta/the alerted-tier cursor
// below are new, replacing that design's entity-service-backed durable
// clock row.
const wakeKey = "sla:wake"

// clockKeyPrefix namespaces one HASH per (caseID, clockType) pair, holding
// everything this engine needs to know about that clock: the Chat card's
// own display fields (set once at RegisterClocks, read back unchanged at
// alert time — there is no live entity-service lookup to refresh them from
// any more), the paused flag ApplyStateEffects toggles, and the
// alertedTier cursor Tick/CompleteResponseClock/ApplyStateEffects advance.
const clockKeyPrefix = "sla:clock:"

// clockTTL bounds how long a clock's hash survives with no further write
// touching it. This engine has no explicit "case closed for good, delete
// everything" signal of its own (ApplyStateEffects' CLOSED branch still
// writes a completion, which refreshes this same TTL) — a generous TTL,
// refreshed on every touch, lets a long-finished case's hash expire on its
// own rather than accumulating forever, the same reasoning the removed
// poll design's own tierTTL gave for its cursor keys.
const clockTTL = 90 * 24 * time.Hour

// tierClaimKeyPrefix namespaces one key per (caseID, clockType, tier,
// startedAt) — claimed via ClaimTier's Redis SETNX before Engine.alertTier
// ever runs, so that if this service is ever deployed with more than one
// replica, only the replica that wins the SETNX race sends that tier's
// alert. Ported from the removed poll design's own TierStore (same
// reasoning: two replicas racing on the same due wake member must not both
// alert), with one addition: startedAt is part of the key specifically so a
// claim made under an OLD incarnation of this (caseID, clockType) pair (see
// setClockScript's own doc comment on what "incarnation" means here) can
// never suppress the alert for a genuinely new incarnation's own tier --
// without it, a stale, unexpired claim key from before a severity revision
// would make ClaimTier report claimed=false for the new clock's first real
// crossing, and processDueMember would then silently drop that wake entry
// forever, same as the matching alertedTier bug this change's sibling fix
// addresses.
const tierClaimKeyPrefix = "sla:tier-claimed:"

// ClockMeta is one (caseID, clockType) clock's full Redis-held state —
// RegisterClocks writes CaseNumber..StartedAt once; Paused/AlertedTier are
// mutated by ApplyStateEffects/CompleteResponseClock/Tick afterward.
type ClockMeta struct {
	CaseNumber string
	WSO2CaseID string
	CaseTitle  string
	CaseType   string
	// EngagementType mirrors events.CaseCreatedPayload.EngagementType (e.g.
	// "migration"; "" for every non-engagement case-like type, and for any
	// clock registered before this field existed). Lets sendBreachAlert
	// suppress the Chat/email reaction for a migration engagement the same
	// way it already does for CaseType == "SERVICE_REQUEST" — see that
	// check's own doc comment.
	EngagementType string
	Product        string
	Team           string
	Priority       string
	// State is the case's own display-label status (e.g. "Work In
	// Progress"), refreshed by ApplyStateEffects on every case.status_changed
	// — "" until the first status change, since case.created carries no
	// status field of its own (a brand-new case is always freshly Open).
	State     string
	StartedAt time.Time
	Paused    bool
	// AlertedTier is the highest tier (0/50/75/100) already alerted for, OR
	// force-completed via CompleteResponseClock/ApplyStateEffects' CLOSED
	// branch — Tick drops a due wake member outright once its own tier is
	// at or below this value, the same "already handled, don't re-alert"
	// cursor the removed poll design's own TierStore kept, just stored
	// alongside the clock's own metadata instead of as a separate key.
	AlertedTier int
	// ShiftedPauseSeconds is the cumulative pause duration (seconds,
	// matching entity-service's own domain.SLAStatus.PauseDurationSeconds)
	// this clock's wake-index entries have already been shifted forward by,
	// as of the last resume or reconciliation — Engine.resumeShift diffs
	// entity-service's freshly-reported total against this baseline on
	// every resume, so a clock paused and resumed several times is only
	// ever shifted by each new segment, never the whole running total
	// again. See Store.SetShiftedPauseSeconds/ShiftWake. For a
	// 'WSO2 Business days' clock (see Schedule below) this instead holds
	// the business-hours-aware pause total last baked into the wake
	// schedule — resumeShift recomputes absolute wake times from scratch
	// for those, rather than diffing and incrementing, so this field means
	// "the total already reflected," not "the amount already shifted by,"
	// for that schedule; see resumeShift's own doc comment.
	ShiftedPauseSeconds int64
	// Schedule mirrors entity-service's own domain.SLAClockState.Schedule
	// (e.g. "WSO2 Business days", "24 x 7", or "") — set once at
	// RegisterClocks time and never refreshed (a clock's schedule is a
	// property of its bound policy, which never changes without the whole
	// clock being replaced by a new incarnation). Engine.resumeShift reads
	// this to decide whether a resume needs flat wall-clock math or
	// business-day-aware recomputation.
	Schedule string
	// SLAID is entity-service's own "sla" row id this clock's current
	// incarnation is backed by (domain.SLAClockState.ID/SLAStatus.ID) —
	// refreshed every time SetClock runs, same as the other display
	// fields, since it changes exactly when StartedAt does (a new
	// incarnation always means a different row). Threaded back into
	// GetClockState's own slaID parameter wherever this engine re-checks
	// an ALREADY-tracked clock's live state (verifyTierStillDue,
	// resumeShift, entityPauseStatus, cleanupStaleClocks) so the answer is
	// about THIS specific row, not "whichever sla row for this target
	// happens to be most recently started" — the real fix for a clock
	// type that can have more than one policy's own row genuinely open at
	// once (confirmed live, not just a theoretical case: RESPONSE and
	// RESOLUTION both routinely carry more than one policy per case in
	// real data). "" for a clock this engine registered/reconciled before
	// this field existed, or whenever e.entity has no answer to offer —
	// GetClockState then falls back to its own original, still-ambiguous
	// "most recently started" lookup, exactly as if this field had never
	// been added, so nothing regresses for a clock this hasn't caught up
	// with yet; a Recalculate pass (Engine.RecalculateFromEntity) or this
	// clock's own next severity revision (ReviseClocks) fills it in.
	SLAID string
}

// Store wraps every Redis operation this engine needs — first Redis
// dependency in this repo (see this package's own CLAUDE.md section),
// local for now (REDIS_ADDR), Azure Cache for Redis later via the same
// protocol/client, only a connection-string/TLS change.
type Store struct {
	rdb *redis.Client
}

// NewStore constructs a Store. Connecting is lazy — go-redis dials on first
// use, not here — so a wrong addr only surfaces as an error from the first
// call below, matching every other lazy-connect client in this repo (e.g.
// eventbus.NewProducer).
func NewStore(rdb *redis.Client) *Store {
	return &Store{rdb: rdb}
}

func clockKey(caseID, clockType string) string {
	return clockKeyPrefix + caseID + "|" + clockType
}

func tierClaimKey(caseID, clockType string, tier int, startedAt time.Time) string {
	// UnixNano, not Unix -- see SetClock's own doc comment on why whole
	// seconds aren't enough to tell two genuinely different incarnations
	// apart.
	return tierClaimKeyPrefix + caseID + "|" + clockType + "|" + strconv.Itoa(tier) + "|" + strconv.FormatInt(startedAt.UnixNano(), 10)
}

// Two bookkeeping members per clock live in the wake index beside its tier
// members, so the scripts that write scores can check them atomically with
// the write while still naming only sla:wake (see claimBaselineScript for why
// a script may not also name the clock hash):
//
//   - fence|<caseID>|<clockType>|s and |ns, scores = bookkeepingScoreBase plus
//     the clock incarnation's (startedAt) Unix seconds and its nanosecond
//     remainder. Together they hold startedAt to the nanosecond, which one
//     double cannot, and each is exact. Registration writes both (SetFence),
//     so a replacement overwrites them, and a shift or absolute write that
//     carries another incarnation is refused inside the script. Absent (a clock
//     registered before this existed) means no check.
//   - base|<caseID>|<clockType>, score = bookkeepingScoreBase + the pause
//     seconds the tier scores already include. A shift moves the scores by
//     (target - applied) rather than by the caller's delta, so a resume whose
//     write ran late, after a realignment already wrote scores for that same
//     pause, adds nothing. Absent means the caller's delta is used.
//
// Both scores are far above any epoch-seconds instant, so DueMembers never
// returns them, and neither parses as a wake member (parseWakeMember).
// Removing a clock's last tier (RemoveWake) removes them too.
const (
	fenceMemberPrefix = "fence|"
	baseMemberPrefix  = "base|"
	// One above 1e13 so that no bookkeeping score is ever exactly a power of
	// ten: a reply of "1e+13" is not read back as a number by every Lua.
	bookkeepingScoreBase = 1e13 + 1
)

func fenceMember(caseID, clockType string) string {
	return fenceMemberPrefix + caseID + "|" + clockType + "|s"
}
func fenceNsMember(caseID, clockType string) string {
	return fenceMemberPrefix + caseID + "|" + clockType + "|ns"
}
func baseMember(caseID, clockType string) string { return baseMemberPrefix + caseID + "|" + clockType }

// isBookkeepingMember reports whether member is a fence or base member
// rather than a tier wake.
func isBookkeepingMember(member string) bool {
	return strings.HasPrefix(member, fenceMemberPrefix) || strings.HasPrefix(member, baseMemberPrefix)
}

// fenceArgs is an incarnation as the write scripts compare it: the two fence
// scores, "" for the zero time.
func fenceArgs(incarnation time.Time) (sec, ns string) {
	if incarnation.IsZero() {
		return "", ""
	}
	return strconv.FormatInt(int64(bookkeepingScoreBase)+incarnation.Unix(), 10),
		strconv.FormatInt(int64(bookkeepingScoreBase)+int64(incarnation.Nanosecond()), 10)
}

// setFenceScript records a clock's incarnation in the wake index and forgets
// the applied-pause marker, which described the previous incarnation's scores.
var setFenceScript = redis.NewScript(`
redis.call('ZADD', KEYS[1], ARGV[1], ARGV[3])
redis.call('ZADD', KEYS[1], ARGV[2], ARGV[4])
redis.call('ZREM', KEYS[1], ARGV[5])
return 1
`)

// SetFence is called by registration (and reconciliation) right after the
// clock hash is written and before its wake entries are, so a score write
// still carrying the previous incarnation is refused from here on, and one
// that landed before it is overwritten by the entries that follow.
func (s *Store) SetFence(ctx context.Context, caseID, clockType string, incarnation time.Time) error {
	if incarnation.IsZero() {
		return nil
	}
	sec, ns := fenceArgs(incarnation)
	return setFenceScript.Run(ctx, s.rdb, []string{wakeKey}, sec, ns,
		fenceMember(caseID, clockType), fenceNsMember(caseID, clockType), baseMember(caseID, clockType)).Err()
}

// AddWake schedules member to become due at at.
func (s *Store) AddWake(ctx context.Context, member string, at time.Time) error {
	return s.rdb.ZAdd(ctx, wakeKey, redis.Z{Score: float64(at.Unix()), Member: member}).Err()
}

// RemoveWake drops member from the index — Tick's processDueMember calls
// this exactly once per member it examines, regardless of outcome (alerted,
// already handled, paused, or malformed): see that function's own doc
// comment for why a member must never be left to be re-examined on every
// future tick forever once its due time has passed.
//
// Removing a clock's last tier also removes its fence and base members: the
// clock has nothing left to schedule.
func (s *Store) RemoveWake(ctx context.Context, member string) error {
	if caseID, clockType, tier, ok := parseWakeMember(member); ok && tier == tierSequence[len(tierSequence)-1] {
		return s.rdb.ZRem(ctx, wakeKey, member, fenceMember(caseID, clockType), fenceNsMember(caseID, clockType), baseMember(caseID, clockType)).Err()
	}
	return s.rdb.ZRem(ctx, wakeKey, member).Err()
}

// DueMembers returns every member whose score (epoch seconds) is <= now.
func (s *Store) DueMembers(ctx context.Context, now time.Time) ([]string, error) {
	return s.rdb.ZRangeArgs(ctx, redis.ZRangeArgs{
		Key:     wakeKey,
		Start:   0,
		Stop:    now.Unix(),
		ByScore: true,
	}).Result()
}

// setClockScript always (re)writes the registration-time display fields
// (safe to refresh on every call -- they're one-time facts from
// case.created, never mutated by any later event), but only ever
// INITIALIZES state/paused/alertedTier via HSETNX, never overwrites them.
//
// This matters because RegisterClocks -- and therefore SetClock -- is not
// actually called exactly once per case: dispatch.handleCaseCreated's own
// email/Chat reactions can fail and retry the whole record, and a
// dead-lettered record gets a fresh retry pass on the DLQ consumer under
// the exact same case.created payload (see recordBaseKey's own doc
// comment in internal/dispatch) -- both redeliver the identical
// case.created event to RegisterClocks again, potentially long after
// ApplyStateEffects/CompleteResponseClock have already paused or
// force-completed this clock in response to later events. A plain HSET of
// every field on that replay would silently reset alertedTier back to 0
// and paused back to false -- re-arming wake entries for a clock that was
// already genuinely finished, and firing a false breach alert the next
// time Tick finds one of them due.
//
// The one exception: a genuinely NEW incarnation of the same (caseID,
// clockType) pair -- entity-service's own ReviseCaseClocks cancels a case's
// existing clocks and registers entirely fresh ones (a new start_on, no
// relation to the old elapsed time) on a severity change, and
// Engine.Reconcile reads whichever row is currently active, so it can see a
// case's clock jump to a new startedAt with no event in between telling
// this engine so. Detected here by comparing the hash's current startedAt
// to the incoming one: a genuine change resets alertedTier to 0 (a
// replay of the SAME incarnation leaves it alone, via the HSETNX below,
// same as always) -- without this, a tier already alerted under the OLD
// incarnation would permanently block Tick from ever alerting the NEW
// incarnation's own tiers (processDueMember's own "AlertedTier >= tier"
// check has no notion of "that was a different clock"). See ClaimTier's
// own doc comment for the matching half of this fix -- a stale tier claim
// from the old incarnation needs the same treatment.
//
// slaId (ARGV[13]) is written unconditionally on every call, alongside the
// other one-time display fields -- see ClockMeta.SLAID's own doc comment
// for what it's for and why it's safe to refresh every time rather than
// HSETNX-protected like state/paused/alertedTier: it always changes in
// lockstep with startedAt (a new incarnation is, by definition, backed by
// a different "sla" row), so there is no stale-replay risk to guard
// against the way there is for those three.
var setClockScript = redis.NewScript(`
local previousStartedAt = redis.call('HGET', KEYS[1], 'startedAt')
if previousStartedAt and previousStartedAt ~= ARGV[8] then
	redis.call('HSET', KEYS[1], 'alertedTier', '0')
	redis.call('HDEL', KEYS[1], 'claimHeldUntil', 'claimToken')
	redis.call('HSET', KEYS[1], 'shiftedPauseSeconds', '0')
end
redis.call('HSET', KEYS[1],
	'caseNumber', ARGV[1], 'wso2CaseId', ARGV[2], 'caseTitle', ARGV[3],
	'caseType', ARGV[4], 'product', ARGV[5], 'team', ARGV[6], 'priority', ARGV[7],
	'startedAt', ARGV[8], 'schedule', ARGV[11], 'engagementType', ARGV[12], 'slaId', ARGV[13])
redis.call('HSETNX', KEYS[1], 'state', ARGV[9])
redis.call('HSETNX', KEYS[1], 'paused', '0')
redis.call('HSETNX', KEYS[1], 'alertedTier', '0')
redis.call('HSETNX', KEYS[1], 'shiftedPauseSeconds', '0')
redis.call('EXPIRE', KEYS[1], ARGV[10])
return 1
`)

// SetClock writes a clock's display-field set, initializing
// state/paused/alertedTier only the first time this (caseID, clockType)
// pair is ever seen -- see setClockScript's own doc comment for why a
// later call (a retry/replay of the same case.created event) must never
// reset them.
//
// startedAt is stored as UnixNano, not Unix (whole seconds) -- a
// CodeRabbit-caught gap in an earlier version of the incarnation check
// below: entity-service's ReviseCaseClocks can register a replacement
// clock within the same wall-clock second as the one it replaces (a fast
// severity re-revision, or simply two clock types of the same case
// revised back-to-back), which a whole-seconds timestamp can't tell apart
// from the original -- the incarnation check would then wrongly treat a
// genuinely new clock as a replay, preserving a stale alertedTier/tier
// claim exactly like the bug this check exists to prevent. tierClaimKey
// below uses the same precision for the identical reason.
func (s *Store) SetClock(ctx context.Context, caseID, clockType string, meta ClockMeta) error {
	key := clockKey(caseID, clockType)
	return setClockScript.Run(ctx, s.rdb, []string{key},
		meta.CaseNumber, meta.WSO2CaseID, meta.CaseTitle, meta.CaseType,
		meta.Product, meta.Team, meta.Priority, meta.StartedAt.UnixNano(),
		meta.State, int(clockTTL.Seconds()), meta.Schedule, meta.EngagementType,
		meta.SLAID,
	).Err()
}

// GetClock reads one clock's full state back. found=false means this
// engine has no record of this (caseID, clockType) pair at all — either it
// was never registered (e.g. a case that already existed before this
// feature deployed — see RegisterClocks' own doc comment on backfill), or
// its hash expired.
func (s *Store) GetClock(ctx context.Context, caseID, clockType string) (meta ClockMeta, found bool, err error) {
	res, err := s.rdb.HGetAll(ctx, clockKey(caseID, clockType)).Result()
	if err != nil {
		return ClockMeta{}, false, err
	}
	meta, found = clockMetaFromHash(res)
	return meta, found, nil
}

// clockMetaFromHash parses one clock hash as HGETALL returns it; an empty
// hash is found=false. Shared by GetClock and GetClocks so both read a
// clock identically.
func clockMetaFromHash(res map[string]string) (meta ClockMeta, found bool) {
	if len(res) == 0 {
		return ClockMeta{}, false
	}
	meta = ClockMeta{
		CaseNumber:     res["caseNumber"],
		WSO2CaseID:     res["wso2CaseId"],
		CaseTitle:      res["caseTitle"],
		CaseType:       res["caseType"],
		EngagementType: res["engagementType"],
		Product:        res["product"],
		Team:           res["team"],
		Priority:       res["priority"],
		State:          res["state"],
		Paused:         res["paused"] == "1",
		Schedule:       res["schedule"],
		SLAID:          res["slaId"],
	}
	if v, err := strconv.ParseInt(res["startedAt"], 10, 64); err == nil {
		meta.StartedAt = time.Unix(0, v)
	}
	if v, err := strconv.Atoi(res["alertedTier"]); err == nil {
		meta.AlertedTier = v
	}
	if v, err := strconv.ParseInt(res["shiftedPauseSeconds"], 10, 64); err == nil {
		meta.ShiftedPauseSeconds = v
	}
	return meta, true
}

// ClockRead is one clock's result from GetClocks: the same (meta, found,
// err) GetClock returns for it.
type ClockRead struct {
	Meta  ClockMeta
	Found bool
	Err   error
}

// getClocksChunk is how many clock hashes GetClocks reads per pipeline: one
// round trip each, without one huge reply buffered at once.
const getClocksChunk = 500

// GetClocks reads many clocks, given as ListClockKeys identifiers
// ("<caseID>|<clockType>"), with one pipelined round trip per
// getClocksChunk keys instead of one per clock (the ABT custom-level
// checker reads every clock each run). out[i] is ids[i]'s result, parsed
// exactly as GetClock parses it; a failed read sets that entry's Err only,
// so a pipeline that fails outright marks each of its keys failed and the
// other chunks still return.
func (s *Store) GetClocks(ctx context.Context, ids []string) []ClockRead {
	out := make([]ClockRead, len(ids))
	for start := 0; start < len(ids); start += getClocksChunk {
		end := min(start+getClocksChunk, len(ids))
		pipe := s.rdb.Pipeline()
		cmds := make([]*redis.MapStringStringCmd, 0, end-start)
		for _, id := range ids[start:end] {
			cmds = append(cmds, pipe.HGetAll(ctx, clockKeyPrefix+id))
		}
		// Exec's own error is the first failed command's; each command
		// carries its own, read below.
		_, _ = pipe.Exec(ctx)
		for i, cmd := range cmds {
			res, err := cmd.Result()
			if err != nil {
				out[start+i].Err = err
				continue
			}
			out[start+i].Meta, out[start+i].Found = clockMetaFromHash(res)
		}
	}
	return out
}

// setPausedIfMatchScript is SetPaused's own compare-and-write -- a
// CodeRabbit-caught race: Engine.entityPauseStatus reads a specific clock's
// live pause state (by its own SLAID, when known) over a real network round
// trip to entity-service, and ApplyStateEffects then writes the verdict
// with SetPaused; if ReviseClocks/refreshAndReconcileClock replaces this
// exact (caseID, clockType) hash with a fresh incarnation in that window, a
// plain, identity-blind HSET would stamp the OLD clock's pause verdict onto
// the NEW one -- which could wrongly suppress the new clock's own genuine
// alert until something else corrects it. Mirrors setClockScript's/
// AdvanceAlertedTier's own established shape: compare the hash's current
// slaId against the one the caller captured at read time, and skip the
// write entirely (return 0, not applied) only when BOTH sides are non-empty
// and they disagree -- a genuine, confirmed replacement. Either side empty
// (no identity to check: a legacy clock never given a SLAID yet, or a
// caller reacting to a live event rather than a stale snapshot, which
// passes "") always applies, preserving this method's exact prior
// (identity-blind) behavior for those callers -- nothing regresses for
// them, it just isn't guarded yet.
var setPausedIfMatchScript = redis.NewScript(`
local currentSlaId = redis.call('HGET', KEYS[1], 'slaId')
if currentSlaId and currentSlaId ~= '' and ARGV[2] ~= '' and currentSlaId ~= ARGV[2] then
	return 0
end
redis.call('HSET', KEYS[1], 'paused', ARGV[1])
redis.call('EXPIRE', KEYS[1], ARGV[3])
return 1
`)

// SetPaused toggles one clock's paused flag — ApplyStateEffects' only write
// for the AWAITING_INFO/SOLUTION_PROPOSED/resume branches. A no-op (HSET
// creates a near-empty hash) against a clock this engine never registered —
// harmless, since without a RegisterClocks call there is also no wake entry
// for Tick to ever examine against it (unaffected by slaID, which only ever
// narrows an EXISTING hash's own write).
//
// slaID, when non-empty, is the exact clock the caller means (ClockMeta.SLAID,
// as read alongside whatever live pause verdict is being applied) — see
// setPausedIfMatchScript's own doc comment for why this must match the
// hash's CURRENT slaId before writing. "" skips that check (every prior
// caller's behavior, unmodified). applied reports whether the write actually
// happened; false (identity mismatch) is not an error -- the caller's own
// verdict was about a clock that's since been replaced, so simply doing
// nothing is correct, not something to retry.
func (s *Store) SetPaused(ctx context.Context, caseID, clockType string, paused bool, slaID string) (applied bool, err error) {
	key := clockKey(caseID, clockType)
	res, err := setPausedIfMatchScript.Run(ctx, s.rdb, []string{key}, boolString(paused), slaID, int(clockTTL.Seconds())).Int()
	if err != nil {
		return false, err
	}
	return res == 1, nil
}

// SetShiftedPauseSeconds records the cumulative pause duration (seconds)
// this clock's wake-index entries have already been shifted forward by —
// see ClockMeta.ShiftedPauseSeconds's own doc comment. Always a plain
// overwrite (not an HSETNX): unlike the registration-time fields
// SetClock's own script protects, this value is meant to move forward on
// every real resume/reconciliation, not just be initialized once. Used by
// Engine.reconcileClock, which has no wake-index shift of its own to make
// atomic with this write (it bakes the pause offset directly into the AddWake
// scores instead) — see ShiftWake for the resume path, which does need that
// atomicity.
func (s *Store) SetShiftedPauseSeconds(ctx context.Context, caseID, clockType string, seconds int64) error {
	key := clockKey(caseID, clockType)
	if err := s.rdb.HSet(ctx, key, "shiftedPauseSeconds", strconv.FormatInt(seconds, 10)).Err(); err != nil {
		return err
	}
	return s.rdb.Expire(ctx, key, clockTTL).Err()
}

// claimBaselineScript moves a clock's shifted-pause baseline from the value
// the caller diffed against to the new one, and reports whether it did. It
// touches only the clock hash, so it is a single-key script.
//
// Wake-index shifts must never use a script that names both sla:wake and a
// clock hash: those keys hash to different slots, and a Redis that shards
// keys (a cluster, or a managed Redis under an OSS clustering policy)
// refuses the call with CROSSSLOT. So a shift is two single-key steps,
// ordered baseline first: a crash or error between them leaves the baseline
// advanced and the entries unshifted (a tier alerts slightly early, the
// same posture resumeShift already takes when it cannot read the pause), and
// never the reverse (entries shifted but the baseline stale, which made the
// next resume shift them a second time and delay every remaining tier).
// Comparing against the expected old value also makes a redelivered or
// racing resume a no-op: only the call that moves the baseline goes on to
// shift the entries.
//
// Two further checks close races that two single-key steps leave open:
//
//   - ARGV[4] is the clock incarnation (startedAt, UnixNano; "" when the
//     caller read none) the caller read the clock under. A clock replaced
//     since (its hash now carries another startedAt, and replacement reuses
//     the wake member names) is refused, so a stale tick or resume can never
//     write the old clock's schedule over the new one's.
//   - A successful claim also stamps claimHeldUntil (ARGV[5], epoch
//     milliseconds) and a claim made while that stamp is still in the future
//     (ARGV[6] is now) is refused as busy. The stamp covers the window
//     between the baseline move and the wake-index write that goes with it:
//     in it the baseline already says "shifted" while the scores are not, and
//     a realignment that read that baseline would write absolute scores the
//     pending shift then moves a second time. The owner clears the stamp
//     once its wake-index write is done (endClaimScript); the stamp's expiry
//     only bounds how long a crashed owner can block the clock.
//
// ARGV[7] is a token unique to one claimBaseline call. go-redis re-sends a
// command whose connection broke after the server ran it (a reply lost to an
// EOF, which its default of three retries covers), so a claim must recognise
// its own repeat: a claim whose token is the one already stored has won
// already and answers 1 again, instead of finding its own baseline move and
// answering "moved".
//
// Returns 1 claimed, 0 refused (replaced clock), 2 busy, 3 baseline moved.
var claimBaselineScript = redis.NewScript(`
if redis.call('HGET', KEYS[1], 'claimToken') == ARGV[7] then
	return 1
end
local current = redis.call('HGET', KEYS[1], 'shiftedPauseSeconds')
local startedAt = redis.call('HGET', KEYS[1], 'startedAt')
if (startedAt or '') ~= ARGV[4] then
	return 0
end
if (current or '0') ~= ARGV[1] then
	return 3
end
local held = redis.call('HGET', KEYS[1], 'claimHeldUntil')
if held and (tonumber(held) or 0) > tonumber(ARGV[6]) then
	return 2
end
redis.call('HSET', KEYS[1], 'shiftedPauseSeconds', ARGV[2], 'claimHeldUntil', ARGV[5], 'claimToken', ARGV[7])
redis.call('EXPIRE', KEYS[1], ARGV[3])
return 1
`)

// errClockBusy reports a claim refused because another claim on the same
// clock is between its baseline move and its wake-index write. Nothing was
// written; the caller's work is retried by whatever triggers it next.
var errClockBusy = errors.New("slaengine: clock has a wake-index write in flight")

// errBaselineMoved reports a claim refused because the clock's baseline is no
// longer the one the caller diffed against (another resume or a realignment
// moved it since the caller read the clock). Nothing was written. Unlike a
// refusal for a replaced clock, which returns nil, the caller's view is merely
// stale, so it should re-read and decide again.
var errBaselineMoved = errors.New("slaengine: clock baseline moved since it was read")

// claimHold is how long a claim's in-flight stamp blocks other claims if its
// owner never clears it. The write it guards is one Redis script call.
const claimHold = 30 * time.Second

type claimOutcome int

const (
	claimRefused claimOutcome = iota
	claimStale
	claimWon
	claimBusy
)

// incarnationArg is a clock incarnation as claimBaselineScript compares it:
// startedAt as UnixNano (see SetClock), "" for the zero time.
func incarnationArg(incarnation time.Time) string {
	if incarnation.IsZero() {
		return ""
	}
	return strconv.FormatInt(incarnation.UnixNano(), 10)
}

// claimBaseline runs claimBaselineScript. When it returns claimWon, token is
// the claim's token, which the caller must pass to endClaim.
func (s *Store) claimBaseline(ctx context.Context, key string, oldSeconds, newSeconds int64, incarnation time.Time) (outcome claimOutcome, token string, err error) {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return claimRefused, "", err
	}
	token = hex.EncodeToString(raw[:])
	now := time.Now()
	res, err := claimBaselineScript.Run(ctx, s.rdb, []string{key},
		strconv.FormatInt(oldSeconds, 10), strconv.FormatInt(newSeconds, 10), int64(clockTTL.Seconds()),
		incarnationArg(incarnation), now.Add(claimHold).UnixMilli(), now.UnixMilli(), token).Int()
	if err != nil {
		return claimRefused, "", err
	}
	switch res {
	case 1:
		return claimWon, token, nil
	case 2:
		return claimBusy, "", nil
	case 3:
		return claimStale, "", nil
	}
	return claimRefused, "", nil
}

// endClaimScript clears the in-flight stamp a claim set, only while the stamp
// is still that claim's own (a replaced clock's hash has none, and a stamp
// that expired may have been taken over). With ARGV[2] non-empty and the stamp
// still this claim's own, it also puts the baseline back from ARGV[2] to
// ARGV[3]: the script itself refused the write (fence, stale), so a retry of
// the same resume can shift again. A replacement that cleared the stamp keeps
// whatever baseline it stored (setClockScript resets it to 0 for a new
// incarnation).
var endClaimScript = redis.NewScript(`
local mine = redis.call('HGET', KEYS[1], 'claimToken') == ARGV[1]
if mine then
	redis.call('HDEL', KEYS[1], 'claimHeldUntil', 'claimToken')
end
if mine and ARGV[2] ~= '' and (redis.call('HGET', KEYS[1], 'shiftedPauseSeconds') or '0') == ARGV[2] then
	redis.call('HSET', KEYS[1], 'shiftedPauseSeconds', ARGV[3])
end
if mine then
	return 1
end
return 0
`)

// endClaim ends a won claim once its wake-index write is done. Best effort: if
// it fails the stamp expires on its own (claimHold).
func (s *Store) endClaim(ctx context.Context, key, token string) {
	if err := endClaimScript.Run(context.WithoutCancel(ctx), s.rdb, []string{key}, token, "", "").Err(); err != nil {
		slog.ErrorContext(ctx, "slaengine: failed to clear the in-flight stamp after a wake write", "key", key, "err", err)
	}
}

// shiftWakeScript pushes the given wake members forward by delta seconds --
// but only members that currently EXIST in the wake-index ZSET. A bare
// ZINCRBY on a sorted set creates the member (at score = the increment) if
// it's absent, which would wrongly resurrect a tier whose wake entry was
// already removed after it was alerted on (see processDueMember); checking
// ZSCORE first is what keeps an already-handled tier untouched. It names
// only sla:wake, so it is safe on a sharded Redis (see claimBaselineScript).
//
// The script also owns the two checks that must be atomic with the write: it
// refuses (returns 0) when the clock's fence member carries another
// incarnation than ARGV[1], and it moves the members by target minus the
// pause its base member says they already include (ARGV[4] is the target
// baseline, ARGV[5] the caller's own delta, used only when no base member
// exists), then records the target as applied. A resume whose write ran late,
// after a realignment rewrote the scores for that same pause, therefore
// moves nothing. ARGV[6] is bookkeepingScoreBase; ARGV[7] and [8] are the
// fence's nanosecond score and member; the members follow.
var shiftWakeScript = redis.NewScript(`
local fence = redis.call('ZSCORE', KEYS[1], ARGV[2])
if fence and (tonumber(fence) ~= (tonumber(ARGV[1]) or -1) or
		(tonumber(redis.call('ZSCORE', KEYS[1], ARGV[8])) or -1) ~= (tonumber(ARGV[7]) or -1)) then
	return 0
end
local target = tonumber(ARGV[4])
local delta = tonumber(ARGV[5])
local offset = tonumber(ARGV[6])
local applied = redis.call('ZSCORE', KEYS[1], ARGV[3])
if applied then
	delta = target - (tonumber(applied) - offset)
end
if delta < 0 then
	delta = 0
end
local moved = false
for i = 9, #ARGV do
	local member = ARGV[i]
	if redis.call('ZSCORE', KEYS[1], member) then
		moved = true
		if delta ~= 0 then
			redis.call('ZINCRBY', KEYS[1], delta, member)
		end
	end
end
if moved and (not applied or target > tonumber(applied) - offset) then
	redis.call('ZADD', KEYS[1], offset + target, ARGV[3])
end
return 1
`)

// ShiftWake pushes every still-pending wake-index entry of one
// (caseID, clockType) clock forward by deltaSeconds and records
// newBaselineSeconds as the clock's new ClockMeta.ShiftedPauseSeconds --
// called once a just-completed pause segment's true length is known
// (Engine.resumeShift), so a tier whose original due time fell during the
// pause is rescheduled for sometime after it resumes, rather than firing
// immediately (an un-shifted due time already in the past) the moment the
// next tick runs. oldBaselineSeconds is the baseline the caller diffed
// against; when the stored baseline has already moved, another resume got
// there first and nothing is shifted. incarnation is the clock's StartedAt as
// the caller read it; a replaced clock is left alone. See claimBaselineScript
// for the ordering, why the two writes are separate calls, and the in-flight
// stamp that keeps a realignment out between them.
func (s *Store) ShiftWake(ctx context.Context, caseID, clockType string, deltaSeconds, oldBaselineSeconds, newBaselineSeconds int64, incarnation time.Time) error {
	key := clockKey(caseID, clockType)
	outcome, token, err := s.claimBaseline(ctx, key, oldBaselineSeconds, newBaselineSeconds, incarnation)
	if err != nil {
		return err
	}
	switch outcome {
	case claimBusy:
		return errClockBusy
	case claimStale:
		return errBaselineMoved
	case claimRefused:
		return nil
	}
	return s.shiftAndEndClaim(ctx, key, caseID, clockType, deltaSeconds, oldBaselineSeconds, newBaselineSeconds, token, incarnation)
}

// shiftAndEndClaim is ShiftWake's second step: the ZINCRBY on the wake index,
// then the end of the claim that covered it.
func (s *Store) shiftAndEndClaim(ctx context.Context, key, caseID, clockType string, deltaSeconds, oldBaselineSeconds, newBaselineSeconds int64, token string, incarnation time.Time) error {
	args := make([]any, 0, 8+len(tierSequence))
	fenceSec, fenceNs := fenceArgs(incarnation)
	args = append(args, fenceSec, fenceMember(caseID, clockType), baseMember(caseID, clockType),
		newBaselineSeconds, deltaSeconds, int64(bookkeepingScoreBase), fenceNs, fenceNsMember(caseID, clockType))
	for _, tier := range tierSequence {
		args = append(args, wakeMember(caseID, clockType, tier))
	}
	applied, err := shiftWakeScript.Run(ctx, s.rdb, []string{wakeKey}, args...).Int()
	if err != nil {
		s.keepBaseline(ctx, key, err)
		return err
	}
	if applied == 0 {
		// Refused by the fence: the clock was replaced since the caller read
		// it, so nothing was written.
		s.restoreBaseline(ctx, key, token, oldBaselineSeconds, newBaselineSeconds)
		return nil
	}
	s.endClaim(ctx, key, token)
	return nil
}

// keepBaseline is what a failed wake write leaves behind: nothing is undone.
// Whatever the error (a timeout, a lost reply, a closed connection, even an
// error reply from Redis), an earlier attempt of the same call may have run
// the script, because go-redis re-sends a command whose reply was lost, so the
// scores may already carry the pause. Putting the baseline back over scores
// that do would make the next resume shift them by the whole pause again,
// delaying alerts. Leaving it advanced over scores that do not only leaves a
// wake at worst one pause segment early, which verifyTierStillDue corrects
// before any alert. The in-flight stamp is left to expire. Only a refusal the
// script itself returned (the fence, a stale write) proves nothing was
// written, and restoreBaseline handles those.
func (s *Store) keepBaseline(ctx context.Context, key string, writeErr error) {
	slog.WarnContext(ctx, "slaengine: wake write outcome unknown, keeping the claimed baseline", "key", key, "err", writeErr)
}

// restoreBaseline puts a claimed baseline back and ends the claim; see
// endClaimScript.
func (s *Store) restoreBaseline(ctx context.Context, key, token string, oldSeconds, newSeconds int64) {
	if err := endClaimScript.Run(context.WithoutCancel(ctx), s.rdb, []string{key},
		token, strconv.FormatInt(newSeconds, 10), strconv.FormatInt(oldSeconds, 10)).Err(); err != nil {
		slog.ErrorContext(ctx, "slaengine: failed to restore shifted-pause baseline after a failed wake shift", "key", key, "err", err)
	}
}

// setWakeAbsoluteScript writes an absolute score for each given wake member
// -- but, like shiftWakeScript, only for a member that currently EXISTS in
// the index. A bare ZADD on an absent member creates it (at the given
// score), which would wrongly resurrect a tier processDueMember already
// alerted on and removed; checking ZSCORE first is what keeps an
// already-handled tier untouched. It names only sla:wake (see
// claimBaselineScript). Like shiftWakeScript it refuses (returns 0) when the
// fence member carries another incarnation than ARGV[1], and when it wrote
// anything it records ARGV[4] as the pause the scores now include (base
// member, ARGV[5] being bookkeepingScoreBase). ARGV[6] and [7] are the fence's
// nanosecond score and member; the pairs start at ARGV[8]. A write whose
// baseline is below the one the base member already records is older than a
// shift that committed since (returns 2); an equal baseline is a repeat of the
// same write and goes through.
var setWakeAbsoluteScript = redis.NewScript(`
local fence = redis.call('ZSCORE', KEYS[1], ARGV[2])
if fence and (tonumber(fence) ~= (tonumber(ARGV[1]) or -1) or
		(tonumber(redis.call('ZSCORE', KEYS[1], ARGV[7])) or -1) ~= (tonumber(ARGV[6]) or -1)) then
	return 0
end
local applied = redis.call('ZSCORE', KEYS[1], ARGV[3])
if applied and tonumber(applied) - tonumber(ARGV[5]) > tonumber(ARGV[4]) then
	return 2
end
local wrote = false
for i = 8, #ARGV, 2 do
	local member = ARGV[i]
	local score = ARGV[i + 1]
	if redis.call('ZSCORE', KEYS[1], member) then
		redis.call('ZADD', KEYS[1], score, member)
		wrote = true
	end
end
if wrote then
	redis.call('ZADD', KEYS[1], tonumber(ARGV[5]) + tonumber(ARGV[4]), ARGV[3])
end
return 1
`)

// SetWakeAbsolute overwrites the due-at score of every (tier, at) pair in
// wakes for one (caseID, clockType) clock to an absolute instant, for tiers
// that still have a pending wake entry -- used by Engine.resumeShift's
// business-day branch, which recomputes each remaining tier's true due
// instant from scratch (via businessdays.AddBusinessDuration) rather than
// incrementing a flat delta the way ShiftWake does for a 24x7 clock.
// newBaselineSeconds is recorded as the clock's new
// ClockMeta.ShiftedPauseSeconds, claimed against oldBaselineSeconds first,
// same as ShiftWake, and incarnation is the clock incarnation (StartedAt) the
// caller read the clock under: a refused claim (replaced clock, moved
// baseline) writes nothing, and a claim made while another one's wake-index
// write is in flight returns errClockBusy, and one whose baseline moved since
// the caller read it returns errBaselineMoved.
func (s *Store) SetWakeAbsolute(ctx context.Context, caseID, clockType string, wakes map[int]time.Time, oldBaselineSeconds, newBaselineSeconds int64, incarnation time.Time) error {
	if len(wakes) == 0 {
		return nil
	}
	key := clockKey(caseID, clockType)
	outcome, token, err := s.claimBaseline(ctx, key, oldBaselineSeconds, newBaselineSeconds, incarnation)
	if err != nil {
		return err
	}
	switch outcome {
	case claimBusy:
		return errClockBusy
	case claimStale:
		return errBaselineMoved
	case claimRefused:
		return nil
	}
	args := make([]any, 0, 7+2*len(wakes))
	fenceSec, fenceNs := fenceArgs(incarnation)
	args = append(args, fenceSec, fenceMember(caseID, clockType), baseMember(caseID, clockType),
		newBaselineSeconds, int64(bookkeepingScoreBase), fenceNs, fenceNsMember(caseID, clockType))
	for tier, at := range wakes {
		args = append(args, wakeMember(caseID, clockType, tier), float64(at.Unix()))
	}
	applied, err := setWakeAbsoluteScript.Run(ctx, s.rdb, []string{wakeKey}, args...).Int()
	if err != nil {
		s.keepBaseline(ctx, key, err)
		return err
	}
	switch applied {
	case 0:
		// Refused by the fence: the clock was replaced since the caller read
		// it, so nothing was written.
		s.restoreBaseline(ctx, key, token, oldBaselineSeconds, newBaselineSeconds)
		return nil
	case 2:
		// Refused as stale: a newer write committed since the caller read the
		// clock. Nothing was written; the caller re-reads.
		s.restoreBaseline(ctx, key, token, oldBaselineSeconds, newBaselineSeconds)
		return errBaselineMoved
	}
	s.endClaim(ctx, key, token)
	return nil
}

// SetState refreshes one clock's own display State field — called from
// ApplyStateEffects on every case.status_changed, so a breach alert fired
// later shows the case's current status, not a stale "" from registration.
func (s *Store) SetState(ctx context.Context, caseID, clockType, state string) error {
	key := clockKey(caseID, clockType)
	if err := s.rdb.HSet(ctx, key, "state", state).Err(); err != nil {
		return err
	}
	return s.rdb.Expire(ctx, key, clockTTL).Err()
}

// advanceAlertedTierScript atomically sets a clock hash's alertedTier field
// to ARGV[1] only if it is currently absent or lower than ARGV[1] — never
// moving it backward. Mirrors the removed poll design's own TierStore
// advanceTierScript exactly, just against a hash field instead of a plain
// string key — see that script's own doc comment (preserved in git
// history) for the full concurrency reasoning: two callers (a Tick claim
// and CompleteResponseClock/ApplyStateEffects' CLOSED branch, say) must
// never let whichever writes second silently move the cursor backward.
//
// ARGV[3], when non-empty, scopes this update to one clock incarnation --
// a CodeRabbit-caught race in an earlier version of this engine's
// reconciliation feature: a tick that read a clock's metadata (ClaimTier's
// own incarnation-scoped claim already prevents it from double-alerting
// under a DIFFERENT clock, but a claim is not enough on its own) can still
// race a concurrent registration of a REPLACEMENT clock (entity-service's
// ReviseCaseClocks on a severity change, observed via Reconcile) for the
// same (caseID, clockType) key -- if that replacement lands between this
// tick's claim and this call, an unscoped update here would advance the
// NEW clock's own, just-reset cursor using the OLD tick's tier, based on
// work done for a clock that no longer exists. Returns 0 (no update
// applied) when ARGV[3] is given and no longer matches the hash's current
// startedAt -- the caller must treat that as "this clock has moved on,
// don't touch its state any further" (see processDueMember's own call
// site). An empty ARGV[3] (CompleteResponseClock/ApplyStateEffects' CLOSED
// branch, which have no previously-read incarnation to compare against at
// all) always applies, exactly as before this check existed.
var advanceAlertedTierScript = redis.NewScript(`
if ARGV[3] ~= '' then
	local currentStartedAt = redis.call('HGET', KEYS[1], 'startedAt')
	if currentStartedAt and currentStartedAt ~= ARGV[3] then
		return 0
	end
end
local current = redis.call('HGET', KEYS[1], 'alertedTier')
local candidate = tonumber(ARGV[1])
if (not current) or (candidate > tonumber(current)) then
	redis.call('HSET', KEYS[1], 'alertedTier', ARGV[1])
end
redis.call('EXPIRE', KEYS[1], ARGV[2])
return 1
`)

// AdvanceAlertedTier atomically records tier as the highest tier
// alerted/completed for (caseID, clockType) — but only if the currently
// stored value is absent or lower. Used both by Tick (right after a
// successful alert) and by CompleteResponseClock/ApplyStateEffects' CLOSED
// branch (passing 100 to force-complete every tier at once, matching the
// removed pre-poll design's "mark all three tiers reached" semantics for an
// early completion).
//
// incarnation should be the clock's StartedAt as this caller itself last
// observed it (from GetClock) — Tick always has one; CompleteResponseClock/
// ApplyStateEffects pass the zero time.Time{}, meaning "apply regardless of
// whatever incarnation currently exists" (they're reacting to a live event
// about the case right now, not working from a possibly-stale snapshot, so
// there's nothing to scope against). applied=false means the given
// incarnation no longer matches — see advanceAlertedTierScript's own doc
// comment for why a caller must not then touch this clock's wake entry.
func (s *Store) AdvanceAlertedTier(ctx context.Context, caseID, clockType string, tier int, incarnation time.Time) (applied bool, err error) {
	var incarnationArg string
	if !incarnation.IsZero() {
		incarnationArg = strconv.FormatInt(incarnation.UnixNano(), 10)
	}
	res, err := advanceAlertedTierScript.Run(ctx, s.rdb, []string{clockKey(caseID, clockType)}, tier, int(clockTTL.Seconds()), incarnationArg).Result()
	if err != nil {
		return false, err
	}
	n, ok := res.(int64)
	return ok && n == 1, nil
}

// ClaimTier atomically claims (caseID, clockType, tier) under the clock's
// current incarnation (startedAt — see tierClaimKeyPrefix's own doc comment
// for why this is part of the key) via Redis SETNX — claimed=true means
// this call is the one that just claimed it and should go on to alert;
// claimed=false means some other call (a concurrent replica, an earlier
// attempt, or a stale claim from the SAME incarnation already handled)
// already holds the claim. Callers pass the clock's own meta.StartedAt
// (from GetClock), not a value they compute themselves, so a claim is
// always scoped to whichever incarnation that caller actually observed.
func (s *Store) ClaimTier(ctx context.Context, caseID, clockType string, tier int, startedAt time.Time) (claimed bool, err error) {
	return s.rdb.SetNX(ctx, tierClaimKey(caseID, clockType, tier, startedAt), 1, clockTTL).Result()
}

// ReleaseTier gives back a claim made by ClaimTier — called when a claimed
// tier's alert fails to send (the Kafka publish specifically — see
// Engine.alertTier's own doc comment for why a Chat-send failure doesn't
// trigger this), so a later tick can retry it instead of losing it for
// good. startedAt must be the same incarnation value the matching ClaimTier
// call used, or this deletes nothing (a different key).
func (s *Store) ReleaseTier(ctx context.Context, caseID, clockType string, tier int, startedAt time.Time) error {
	return s.rdb.Del(ctx, tierClaimKey(caseID, clockType, tier, startedAt)).Err()
}

// wipeScanCount is the COUNT hint passed to every SCAN call WipeAll makes —
// a rough batch size, not an exact one (Redis's SCAN contract only promises
// "around" this many keys per call). Small enough that one call never
// blocks this Redis instance for long, large enough that wiping a realistic
// keyspace doesn't take an excessive number of round trips.
const wipeScanCount = 500

// WipeAll deletes every key this engine owns in Redis: the whole wake
// index, every clock hash, and every tier claim. No longer called by
// Engine.RecalculateFromEntity (which used to use this for a clean,
// from-scratch rebuild -- see that method's own doc comment for the real
// gap a blanket wipe-then-rebuild had, and ListClockKeys/DeleteClock for
// what replaced it: writing in place, then removing only the genuinely
// stale leftovers). Kept as a standalone utility for a genuine full reset.
//
// Walks clockKeyPrefix/tierClaimKeyPrefix with SCAN, never KEYS: KEYS
// blocks this Redis instance for the whole scan, and this same instance
// also serves Tick/RegisterClocks/etc. concurrently with this call — SCAN
// instead walks the keyspace in small, cursor-bounded batches, so a large
// keyspace never turns into a multi-second stall for every other caller.
func (s *Store) WipeAll(ctx context.Context) error {
	if err := s.rdb.Del(ctx, wakeKey).Err(); err != nil {
		return fmt.Errorf("slaengine: wipe: delete %s: %w", wakeKey, err)
	}
	for _, pattern := range []string{clockKeyPrefix + "*", tierClaimKeyPrefix + "*"} {
		if err := s.deleteByScan(ctx, pattern); err != nil {
			return err
		}
	}
	return nil
}

// deleteByScan deletes every key matching pattern, walking the keyspace
// with SCAN in wipeScanCount-sized batches rather than loading it all into
// memory with KEYS.
func (s *Store) deleteByScan(ctx context.Context, pattern string) error {
	var cursor uint64
	for {
		keys, next, err := s.rdb.Scan(ctx, cursor, pattern, wipeScanCount).Result()
		if err != nil {
			return fmt.Errorf("slaengine: wipe: scan %s: %w", pattern, err)
		}
		if len(keys) > 0 {
			if err := s.rdb.Del(ctx, keys...).Err(); err != nil {
				return fmt.Errorf("slaengine: wipe: delete %d keys matching %s: %w", len(keys), pattern, err)
			}
		}
		cursor = next
		if cursor == 0 {
			return nil
		}
	}
}

// ListClockKeys returns every (caseID, clockType) pair this engine currently
// holds a clock hash for, as "<caseID>|<clockType>" identifiers (clockKey's
// own suffix, with the prefix stripped) -- used by
// Engine.RecalculateFromEntity's own stale-clock cleanup, which replaced an
// up-front WipeAll with "write every currently-active clock in place, then
// remove whatever's left over that entity-service no longer reports active"
// (see that method's own doc comment for why). Walks the keyspace with SCAN,
// never KEYS -- same "don't block this Redis instance for other concurrent
// callers" reasoning deleteByScan already gives.
func (s *Store) ListClockKeys(ctx context.Context) ([]string, error) {
	var ids []string
	var cursor uint64
	for {
		keys, next, err := s.rdb.Scan(ctx, cursor, clockKeyPrefix+"*", wipeScanCount).Result()
		if err != nil {
			return nil, fmt.Errorf("slaengine: list clock keys: scan: %w", err)
		}
		for _, k := range keys {
			ids = append(ids, strings.TrimPrefix(k, clockKeyPrefix))
		}
		cursor = next
		if cursor == 0 {
			return ids, nil
		}
	}
}

// deleteClockHashIfMatchScript is DeleteClockIfMatch's own compare-and-delete
// over just the metadata hash -- same shape and same reasoning as
// setPausedIfMatchScript: a CodeRabbit-caught race where
// RecalculateFromEntity's cleanup pass verifies a clock is terminal (by its
// own SLAID, when known), then deletes it; if a registration lands in that
// window and replaces this exact (caseID, clockType) hash with a fresh,
// genuinely live incarnation, an identity-blind delete would wipe that
// live clock's tracking entirely -- its wake entries included, since
// RemoveWake/the tier-claim scan that follow a successful hash delete key
// off the same (caseID, clockType), with no way to tell which incarnation
// they belong to. Gating the WHOLE cleanup (not just the hash) behind this
// one atomic check is why it has to run first and the rest only proceeds
// when it applied.
var deleteClockHashIfMatchScript = redis.NewScript(`
local currentSlaId = redis.call('HGET', KEYS[1], 'slaId')
if currentSlaId and currentSlaId ~= '' and ARGV[1] ~= '' and currentSlaId ~= ARGV[1] then
	return 0
end
redis.call('DEL', KEYS[1])
return 1
`)

// DeleteClockIfMatch removes one (caseID, clockType) clock entirely: its
// hash, every tier's wake entry (RemoveWake on an absent member is a
// harmless no-op, so this doesn't need to know which tiers, if any, are
// still pending), and every tier-claim key under it (walked with SCAN,
// since a claim key's own suffix embeds the clock's startedAt, which isn't
// known here -- see tierClaimKey's own doc comment). Used by
// Engine.RecalculateFromEntity's own cleanup pass, once a fresh rebuild has
// confirmed entity-service no longer reports this clock active at all.
//
// slaID, when non-empty, is the exact clock the caller just verified as
// terminal (ClockMeta.SLAID) -- see deleteClockHashIfMatchScript's own doc
// comment for why the hash delete (and, transitively, everything after it)
// must be skipped entirely rather than just the hash, when the hash's
// current slaId no longer matches. "" skips that check (this method's
// original, identity-blind behavior, unchanged for a legacy clock with no
// SLAID yet). applied reports whether anything was actually deleted; false
// (identity mismatch) is not an error -- the clock this call meant to clean
// up has already been replaced by a live one, which must be left alone.
func (s *Store) DeleteClockIfMatch(ctx context.Context, caseID, clockType, slaID string) (applied bool, err error) {
	res, err := deleteClockHashIfMatchScript.Run(ctx, s.rdb, []string{clockKey(caseID, clockType)}, slaID).Int()
	if err != nil {
		return false, fmt.Errorf("slaengine: delete clock %s|%s: delete hash: %w", caseID, clockType, err)
	}
	if res != 1 {
		return false, nil
	}
	for _, tier := range tierSequence {
		if err := s.RemoveWake(ctx, wakeMember(caseID, clockType, tier)); err != nil {
			return true, fmt.Errorf("slaengine: delete clock %s|%s: remove wake tier %d: %w", caseID, clockType, tier, err)
		}
	}
	if err := s.deleteByScan(ctx, tierClaimKeyPrefix+caseID+"|"+clockType+"|*"); err != nil {
		return true, fmt.Errorf("slaengine: delete clock %s|%s: %w", caseID, clockType, err)
	}
	return true, nil
}

func boolString(b bool) string {
	if b {
		return "1"
	}
	return "0"
}
