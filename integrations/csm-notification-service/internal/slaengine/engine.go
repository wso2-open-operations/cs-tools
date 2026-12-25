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
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/abtalerts"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/businessdays"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/chataudience"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/eventbus"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/events"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/notifications"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/recipientlinks"
)

// Clock types — entity-service's own sla_duration_policy.clock_type
// vocabulary (lowercase), matching sla_policy.target's existing lower-cased
// convention this package already used on the wire (see the removed poll
// design's own SLAStatus.ClockType).
const (
	ClockResponse   = "response"
	ClockWorkaround = "workaround"
	ClockResolution = "resolution"
)

// clockTypesInOrder is every clock type RegisterClocks considers, in a
// fixed order purely for deterministic logging — registration itself
// doesn't depend on the order, since each is independently looked up in
// the duration policy map.
var clockTypesInOrder = []string{ClockResponse, ClockWorkaround, ClockResolution}

// tierSequence is the fixed set of elapsed-duration checkpoints this engine
// tracks per clock — 50%, 75%, 100% of the way from a clock's own start to
// its due date. Not configurable, ported as-is from the pre-poll design.
var tierSequence = []int{50, 75, 100}

func tierLabel(tier int) string {
	return strconv.Itoa(tier)
}

// redisRetryAttempts/redisRetryDelay bound the retry this engine applies to
// its own Redis calls on the hot tick/check path — a short, transient blip
// (a brief network hiccup, a Redis failover) should not immediately fall
// back to the entity-service degraded path (processDueMemberFallback),
// which can only ever reconstruct a best-effort, metadata-poor alert.
const (
	redisRetryAttempts = 3
	redisRetryDelay    = 150 * time.Millisecond
)

// withRedisRetry runs fn up to redisRetryAttempts times, pausing
// redisRetryDelay between attempts, and returns the last error if every
// attempt fails. ctx cancellation aborts immediately between attempts.
func withRedisRetry(ctx context.Context, fn func() error) error {
	var err error
	for attempt := 1; attempt <= redisRetryAttempts; attempt++ {
		if err = fn(); err == nil {
			return nil
		}
		if attempt == redisRetryAttempts {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(redisRetryDelay):
		}
	}
	return err
}

// store abstracts Store for testability.
type store interface {
	AddWake(ctx context.Context, member string, at time.Time) error
	SetFence(ctx context.Context, caseID, clockType string, incarnation time.Time) error
	RemoveWake(ctx context.Context, member string) error
	DueMembers(ctx context.Context, now time.Time) ([]string, error)
	SetClock(ctx context.Context, caseID, clockType string, meta ClockMeta) error
	GetClock(ctx context.Context, caseID, clockType string) (ClockMeta, bool, error)
	SetPaused(ctx context.Context, caseID, clockType string, paused bool, slaID string) (applied bool, err error)
	ShiftWake(ctx context.Context, caseID, clockType string, deltaSeconds, oldBaselineSeconds, newBaselineSeconds int64, incarnation time.Time) error
	SetWakeAbsolute(ctx context.Context, caseID, clockType string, wakes map[int]time.Time, oldBaselineSeconds, newBaselineSeconds int64, incarnation time.Time) error
	SetShiftedPauseSeconds(ctx context.Context, caseID, clockType string, seconds int64) error
	SetState(ctx context.Context, caseID, clockType, state string) error
	AdvanceAlertedTier(ctx context.Context, caseID, clockType string, tier int, incarnation time.Time) (applied bool, err error)
	ClaimTier(ctx context.Context, caseID, clockType string, tier int, startedAt time.Time) (claimed bool, err error)
	ReleaseTier(ctx context.Context, caseID, clockType string, tier int, startedAt time.Time) error
	WipeAll(ctx context.Context) error
	ListClockKeys(ctx context.Context) ([]string, error)
	DeleteClockIfMatch(ctx context.Context, caseID, clockType, slaID string) (applied bool, err error)
}

// eventPublisher abstracts eventbus.Producer for testability.
type eventPublisher interface {
	Publish(ctx context.Context, key, value []byte) error
}

// chatSender abstracts notifications.GoogleChatClient's SendSLABreachAlert/
// HasAudienceSpace for testability. teamLeadName is resolved live from
// entity-service's own GetClockState response (clockState.TeamLeadName) —
// see Engine.sendBreachAlert's own doc comment.
type chatSender interface {
	SendSLABreachAlert(ctx context.Context, audience, clockType, tier, caseNumber, wso2CaseID, caseTitle, caseType, productName, team, teamLeadName, severity, state, openedAt, caseLink string) error
	SendIncidentSLAAlert(ctx context.Context, audience string, a notifications.IncidentSLAAlert) error
	HasAudienceSpace(audience string) bool
}

// linkResolver abstracts recipientlinks.Resolver's CSMLink/IncidentLink for testability.
type linkResolver interface {
	CSMLink(caseID string) string
	IncidentLink(incidentID string) string
}

// emailSender abstracts notifications.EmailClient's SendEmail for
// testability — mirrors dispatch.emailSender's own narrower shape, trimmed
// to only the one method sendBreachEmails actually calls (no SendEmailFrom/
// FromAddress: neither breach email has a from-address override).
type emailSender interface {
	SendEmail(ctx context.Context, to, cc, bcc, replyTo []string, subject, htmlBody string, attachments []notifications.EmailAttachment) error
}

// entityClockStatusClient abstracts EntityClient.GetClockState for
// testability — the final, authoritative check against entity-service's own
// durable record, done right before a breach alert is actually sent (see
// that method's own doc comment for why). A nil value (e.g. every existing
// test's own Engine literal, which doesn't set this field) skips the check
// entirely and behaves exactly as this engine always has — this is a
// deliberate, additive safety net, not something every caller must now wire
// up.
type entityClockStatusClient interface {
	GetClockState(ctx context.Context, caseID, clockType, slaID string) (clockState, error)
}

// entityClockStateRetryAttempts/entityClockStateRetryDelay bound a short
// retry around entity-service's own GetClockState when it reports a clock as
// not yet found — entity-service's SLA engine registers/applies a case's
// real clocks synchronously, inside the same request that publishes
// case.created/case.status_changed, but it does that AFTER publishing, not
// before (an ordering this package doesn't control and can't safely
// reorder — see entity-service's own sn_case_service.go, CreateCase/
// UpdateCase). A Kafka consumer reacting to that same event can therefore
// race ahead of entity-service's own registration/pause-application and see
// "not found" on its very first read, even though entity-service is a
// moment away from writing the row this read is asking about. This retries
// a couple of times, briefly, rather than accepting that first "not found"
// as final — both RegisterClocks (right after case.created) and
// entityPauseStatus (right after case.status_changed) call
// getClockStateWithRetry for exactly this reason. Kept short on purpose:
// "not found" is also the ordinary, permanent answer for a clock type a
// case's policy genuinely never registers (e.g. a LOW/S4 case with no
// workaround/resolution policy at all), which is the overwhelmingly more
// common case on every status change after the first — a long or
// many-attempt retry would pay that cost needlessly on every single one.
const (
	entityClockStateRetryAttempts = 2
	entityClockStateRetryDelay    = 300 * time.Millisecond
)

// getClockStateWithRetry calls entity.GetClockState, retrying briefly when
// the lookup itself succeeds but reports the clock as not yet found — see
// entityClockStateRetryAttempts's own doc comment for why. A transport/
// lookup error is returned immediately, unretried here: that's each
// caller's own existing, separate concern (already logged and handled by
// treating the clock as absent/not-paused). slaID is forwarded to
// GetClockState unchanged — see that method's own doc comment for what it
// narrows the lookup to; both current callers (RegisterClocks,
// entityPauseStatus) pass "" since neither is re-checking a specific row
// they already track.
func getClockStateWithRetry(ctx context.Context, entity entityClockStatusClient, caseID, clockType, slaID string) (clockState, error) {
	var state clockState
	var err error
	for attempt := 1; attempt <= entityClockStateRetryAttempts; attempt++ {
		state, err = entity.GetClockState(ctx, caseID, clockType, slaID)
		if err != nil || state.Found {
			return state, err
		}
		if attempt == entityClockStateRetryAttempts {
			break
		}
		select {
		case <-ctx.Done():
			return clockState{}, ctx.Err()
		case <-time.After(entityClockStateRetryDelay):
		}
	}
	return state, err
}

// clockIncarnationTolerance is how far apart entity-service's own
// sla.start_on and this engine's own Redis-held ClockMeta.StartedAt may be
// while still being treated as the SAME clock incarnation — the two are set
// independently, by two different services, reacting to (normally) the same
// case.created moment a few milliseconds apart, so exact equality is too
// strict. A genuinely NEW incarnation (a severity revision cancels the old
// clock and registers a fresh one) starts at a point at least as far apart
// as however long it took a human to act — realistically minutes to days,
// never mere seconds — so this stays comfortably below that while easily
// covering ordinary processing lag. See isSameClockIncarnation's own call
// site (sendBreachAlert) for why this distinction matters at all.
const clockIncarnationTolerance = 5 * time.Minute

// isSameClockIncarnation reports whether entityStartedOn (entity-service's
// own record) and redisStartedAt (this engine's own ClockMeta.StartedAt)
// are close enough to be the same registration rather than two different
// ones for the same (case, clockType) pair. A zero redisStartedAt (should
// never happen for a real wake entry, but defensively handled) can't be
// compared against anything, so this reports true rather than refusing to
// ever trust entity-service's answer for such a clock.
func isSameClockIncarnation(entityStartedOn *time.Time, redisStartedAt time.Time) bool {
	if entityStartedOn == nil || redisStartedAt.IsZero() {
		return true
	}
	diff := entityStartedOn.Sub(redisStartedAt)
	if diff < 0 {
		diff = -diff
	}
	return diff <= clockIncarnationTolerance
}

// isTerminalSLAStage reports whether stage is one of this engine's
// terminal, genuinely-finished sla.stage values — mirrors entity-service's
// own slaEngineOpenStageFilter (sla_engine_repo.go): ACHIEVED/CANCELLED/
// COMPLETED are real completions, BREACHED deliberately is not (a clock
// whose wall-clock duration ran out without yet being satisfied is still
// live, still completable by its own later real event).
func isTerminalSLAStage(stage string) bool {
	switch strings.ToUpper(stage) {
	case "ACHIEVED", "CANCELLED", "COMPLETED":
		return true
	default:
		return false
	}
}

// Engine is the SLA breach-alerting engine — see this package's own doc
// comment (client.go) for the full design and what it replaced.
type Engine struct {
	store store
	pub   eventPublisher
	chat  chatSender
	links linkResolver
	// entity is this engine's one live link to entity-service's own durable
	// record — RegisterClocks/reconcileClock read a clock's real, resolved
	// policy duration from it (entity-service's own GET /sla-duration-policy
	// and this engine's static severity-keyed duration table are both gone
	// — see RegisterClocks' own doc comment), ApplyStateEffects reads a
	// clock's real pause status from it, and sendBreachAlert/
	// processDueMemberFallback use it as a last, authoritative check/
	// fallback — see each one's own doc comment.
	entity entityClockStatusClient
	// slaEmailSendingEnabled is the SLA notification killswitch
	// (SLA_EMAIL_SENDING_ENABLED, default true; disabled only by the literal
	// "false", same disable-entirely convention as
	// EMAIL_SENDING_ENABLED/CALL_SENDING_ENABLED in cmd/server/main.go). The
	// name is kept for config compatibility, and now gates every SLA-triggered
	// outbound message for real: the Google Chat breach card sent by
	// sendBreachAlert and the two SLA breach emails sent by sendBreachEmails.
	// Non-SLA alerts are unaffected.
	slaEmailSendingEnabled bool
	// email is this engine's own link to the shared email channel —
	// sendBreachEmails' only caller of SendEmail. nil (the zero value every
	// existing test's own Engine literal leaves it at) means no email client
	// is configured, in which case sendBreachEmails is a no-op, same posture
	// as entity being nil for the Chat-side stale-alert check.
	email emailSender
	// emailDebugMode/emailDebugRecipients mirror dispatch.Dispatcher's own
	// fields of the same purpose (EMAIL_DEBUG_MODE/EMAIL_DEBUG_RECIPIENTS) —
	// a separate copy, not a shared reference, since this engine and that
	// dispatcher are constructed independently in cmd/server/main.go but
	// read from the same two env vars, so a deployment's debug posture is
	// consistent across both without this engine depending on that package.
	emailDebugMode       bool
	emailDebugRecipients []string
	// now is the clock chataudience.Resolve is given, so a test can pin
	// the time of day the Americas/weekend audiences depend on. nil means
	// time.Now; see clock.
	now func() time.Time
	// abtAlerts and abtCards, set by WithABTAlerts, match and post the ABT
	// case alert cards sendBreachAlert also sends. nil means none.
	abtAlerts abtAlertMatcher
	abtCards  abtCardSender
	// abtPosts posts those cards off the tick (see abtSLAJob); started by
	// WithABTAlerts, stopped by StopABTPosts.
	abtPosts *abtalerts.Poster
	// recalculating guards RecalculateFromEntity against a second request
	// arriving while one is still running -- see that method's own doc
	// comment.
	recalculating atomic.Bool
	// teamGroupEmailsMu guards teamGroupEmails -- refreshed periodically by
	// cmd/server/main.go from a background goroutine (the same ticker that
	// refreshes GoogleChatClient's own team-sourced Chat spaces) while
	// sendBreachEmails reads it from request-handling goroutines, same
	// concurrency shape as GoogleChatClient.teamAudienceSpaces.
	teamGroupEmailsMu sync.RWMutex
	teamGroupEmails   map[string]string
	// incidentSLAAlerts is INCIDENT_SLA_ALERTS_ENABLED (WithIncidentSLAAlerts).
	// False, the default: RegisterIncidentClocks registers nothing and a due
	// tier of an incident clock already in Redis sends nothing (claimed and
	// advanced like a case tier under SLA_EMAIL_SENDING_ENABLED=false), so a
	// deployment with the switch off tracks and alerts cases exactly as one
	// without incident SLA alerts at all. It is turned on once the SRE and
	// SME teams' team.chat_webhook_url/group_email rows are in place.
	incidentSLAAlerts bool
	// incidentSLATeams resolves an incident's assignment group to its SRE
	// team keys (notifications.IncidentRoutes.SRETeams, set by
	// WithIncidentSLATeams). nil: an incident's SLA alert reaches only its
	// assignee.
	incidentSLATeams func(assignmentGroup string) []string
	// incidentRoutingPending holds every incident tier back (left due, not
	// claimed) until cmd/server has set up incident routing: the ticker
	// starts before the Alert Settings mapping is applied, and a tier sent
	// in that gap could find no space for a group that only the mapping
	// routes. Cases never wait on it. False unless HoldIncidentTiersUntilRoutingReady.
	incidentRoutingPending atomic.Bool
	// incidentSpacesPending holds them the same way until the team lookups an
	// incident alert needs -- the teams' SLA spaces (team.chat_webhook_url by
	// key) and group emails (team.group_email) -- have both loaded once: a
	// tier sent before that would send no card or no team email, never
	// retried. Released by IncidentTeamLookupsLoaded; also false unless held.
	incidentSpacesPending atomic.Bool
	// creHeadsMu guards creHeads -- set by cmd/server/main.go once at
	// construction and again once the escalation configuration (heads.cre)
	// has loaded, which happens after RunTicker has already started.
	creHeadsMu sync.RWMutex
	creHeads   CREHeadResolver
}

// WithIncidentSLAAlerts turns incident SLA clock registration and alerting on
// or off; see Engine.incidentSLAAlerts. Case clocks are unaffected either way.
func (e *Engine) WithIncidentSLAAlerts(enabled bool) *Engine {
	e.incidentSLAAlerts = enabled
	return e
}

// WithIncidentSLATeams sets how an incident's SLA alert finds its SRE teams;
// see Engine.incidentSLATeams.
func (e *Engine) WithIncidentSLATeams(teams func(assignmentGroup string) []string) *Engine {
	e.incidentSLATeams = teams
	return e
}

// HoldIncidentTiersUntilRoutingReady makes incident tiers wait for both
// IncidentRoutingReady and IncidentTeamLookupsLoaded; see
// Engine.incidentRoutingPending and Engine.incidentSpacesPending.
func (e *Engine) HoldIncidentTiersUntilRoutingReady() *Engine {
	e.incidentRoutingPending.Store(true)
	e.incidentSpacesPending.Store(true)
	return e
}

// IncidentTeamLookupsLoaded releases the hold on the team lookups: cmd/server
// calls it once the teams' SLA spaces and group emails have each loaded
// successfully (an empty result too), or at once when there is no
// entity-service to load them from.
func (e *Engine) IncidentTeamLookupsLoaded() {
	e.incidentSpacesPending.Store(false)
}

// IncidentRoutingReady releases the incident tiers held since
// HoldIncidentTiersUntilRoutingReady. cmd/server calls it once routing setup
// has finished, whether or not it applied a mapping, so a deployment
// without one is not held forever.
func (e *Engine) IncidentRoutingReady() {
	e.incidentRoutingPending.Store(false)
}

// CREHeadResolver names the CRE head, the breach email's stand-in recipient
// for a case whose account has no CRE team (ABT) inbox. Satisfied by
// paging.CREHeads, so the email and the CRE ladder's call reach the same
// person.
type CREHeadResolver interface {
	CREHeadEmails(ctx context.Context) ([]string, error)
}

// SetCREHeads replaces the CRE head lookup. nil turns the fallback off.
func (e *Engine) SetCREHeads(r CREHeadResolver) {
	e.creHeadsMu.Lock()
	e.creHeads = r
	e.creHeadsMu.Unlock()
}

// creHeadLookupTimeout bounds the one entity-service read the fallback makes,
// so a slow lookup cannot hold up the tick that is sending the alert.
const creHeadLookupTimeout = 10 * time.Second

// creHeadEmails resolves the CRE head's addresses, nil when no lookup is set
// or it fails (logged; the alert's other recipients are still sent).
func (e *Engine) creHeadEmails(ctx context.Context, caseID, clockType string, tier int) []string {
	e.creHeadsMu.RLock()
	r := e.creHeads
	e.creHeadsMu.RUnlock()
	if r == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, creHeadLookupTimeout)
	defer cancel()
	emails, err := r.CREHeadEmails(ctx)
	if err != nil {
		// An upstream error's text carries its response body, and so does an
		// OAuth token error's; log only the status code, or the error's type,
		// never the text.
		attrs := []any{"caseId", caseID, "clockType", clockType, "tier", tier}
		var apiErr *apierror.Error
		if errors.As(err, &apiErr) {
			attrs = append(attrs, "statusCode", apiErr.StatusCode)
		} else {
			attrs = append(attrs, "errType", fmt.Sprintf("%T", err))
		}
		slog.ErrorContext(ctx, "slaengine: failed to resolve the cre head for a case with no cre team email", attrs...)
		return nil
	}
	return emails
}

// clock returns e.now(), or time.Now() when no clock is set.
func (e *Engine) clock() time.Time {
	if e.now != nil {
		return e.now()
	}
	return time.Now()
}

// NewEngine constructs an Engine. entity is the same *EntityClient the
// caller already constructs for Reconcile — see entityClockStatusClient's
// own doc comment for what it's used for here. slaEmailSendingEnabled gates
// all SLA-triggered messages (Chat card and email) — see that field's own
// doc comment. email/emailDebugMode/emailDebugRecipients back
// sendBreachEmails — see each field's own doc comment; email may be nil
// (no SLA breach email reaction configured).
func NewEngine(store *Store, pub *eventbus.Producer, chat chatSender, links *recipientlinks.Resolver, entity entityClockStatusClient, slaEmailSendingEnabled bool, email emailSender, emailDebugMode bool, emailDebugRecipients []string) *Engine {
	return &Engine{
		store: store, pub: pub, chat: chat, links: links, entity: entity,
		slaEmailSendingEnabled: slaEmailSendingEnabled,
		email:                  email,
		emailDebugMode:         emailDebugMode,
		emailDebugRecipients:   emailDebugRecipients,
	}
}

// abtAlertMatcher abstracts abtalerts.Store for tests.
type abtAlertMatcher interface {
	Match(a abtalerts.Alert) []string
	// Space names an audience's rules for logs.
	Space(audience string) string
}

// abtCardSender abstracts notifications.GoogleChatClient's SendABTCaseAlert
// for tests.
type abtCardSender interface {
	SendABTCaseAlert(ctx context.Context, audience string, a notifications.ABTCaseAlert) error
}

// WithABTAlerts makes sendBreachAlert also post, through cards, to every ABT
// case alert rule that wants SLA alerts for the case's team and severity. It
// starts the poster that posts them; StopABTPosts stops it.
func (e *Engine) WithABTAlerts(m abtAlertMatcher, cards abtCardSender) *Engine {
	e.abtAlerts = m
	e.abtCards = cards
	if m != nil && cards != nil && e.abtPosts == nil {
		e.abtPosts = abtalerts.NewPoster(abtalerts.PosterLimits{}, abtSLAFullReason)
	}
	return e
}

// slaBreachAmericasTeamKey is entity-service's team.key for the Americas
// overnight-coverage team email (see sendBreachEmails' own doc comment) — a
// fixed value, not a per-deployment config, by explicit request: unlike
// chataudience.Americas (the separate, configurable Chat-audience name this
// engine's Chat card can route to), there's exactly one real team this
// email goes to, so there's nothing for an env var to usefully vary.
const slaBreachAmericasTeamKey = "americas_cre_team"

// noABTTeamLabel fills the breach email's Team row when the CRE head gets it
// because the case's account has no ABT at all, so the reader sees why it
// came to them.
const noABTTeamLabel = "No ABT assigned (sent to the CRE head)"

// SetTeamGroupEmails atomically replaces the team.key -> group_email lookup
// table sendBreachEmails reads for the Americas overnight-coverage email
// (entity.CustomerEntityClient.GetTeamGroupEmails's result, GET
// /teams/group-emails) — same "refreshed periodically, read concurrently"
// shape as notifications.GoogleChatClient.SetTeamAudienceSpaces. A nil or
// empty map clears every entry; the caller passes the full current set each
// call, not a diff.
func (e *Engine) SetTeamGroupEmails(emails map[string]string) {
	e.teamGroupEmailsMu.Lock()
	e.teamGroupEmails = emails
	e.teamGroupEmailsMu.Unlock()
}

// teamGroupEmail looks up key in the current team group-email table, ""/false
// when unset or not (yet) configured.
func (e *Engine) teamGroupEmail(key string) (string, bool) {
	if key == "" {
		return "", false
	}
	e.teamGroupEmailsMu.RLock()
	defer e.teamGroupEmailsMu.RUnlock()
	email, ok := e.teamGroupEmails[key]
	return email, ok && email != ""
}

// avoidWeekend rolls due forward to the next Monday, same time-of-day, if
// it falls on a Saturday or Sunday — approximates MEDIUM/S3's resolution
// duration being published as "1 Business Week" rather than a flat 7×24h.
// Ported from the pre-poll design's own helper.
func avoidWeekend(due time.Time) time.Time {
	switch due.Weekday() {
	case time.Saturday:
		return due.AddDate(0, 0, 2)
	case time.Sunday:
		return due.AddDate(0, 0, 1)
	default:
		return due
	}
}

// resolutionAvoidsWeekend reports whether a clock's registration rolls its due
// date off a weekend (avoidWeekend): MEDIUM/S3 resolution clocks only.
func resolutionAvoidsWeekend(clockType, priority string) bool {
	return clockType == ClockResolution && strings.EqualFold(priority, "MEDIUM")
}

// slaScheduleWSO2BusinessDays mirrors entity-service's own
// repository.slaScheduleWSO2BusinessDays (unexported there, kept as a
// separate literal here, same as sla_policy_resolver.go's own
// slaScheduleWSO2BusinessDaysLabel does in that repo) — the one schedule
// value this engine treats as business-day-aware; every other value
// (including "", "24 x 7", or an unsupported one like "8-5 weekdays") is
// plain flat wall-clock time, matching entity-service's own posture.
const slaScheduleWSO2BusinessDays = "WSO2 Business days"

// dueInstant returns the instant reached by adding duration d to startedAt,
// using business-day-aware math (businessdays.AddBusinessDuration) when
// schedule is 'WSO2 Business days', flat wall-clock Add(d) for every other
// schedule — the same choice entity-service's own SLA engine makes when
// computing a live clock's remaining-time/percentage figures
// (internal/repository/sla_engine_repo.go's businessDayElapsedSnapshot),
// now mirrored on this side of the wire too. Before this, RegisterClocks/
// reconcileClock always used flat Add(duration) regardless of schedule — a
// real bug found in code review: a 240h business-day RESOLUTION clock
// starting on a Friday was woken at Friday+240h calendar time (ten
// calendar days later) instead of the real business-day-adjusted instant
// (which skips two weekends along the way), firing premature breach
// alerts well before the clock was actually due by entity-service's own
// reckoning.
func dueInstant(startedAt time.Time, d time.Duration, schedule string) time.Time {
	if schedule == slaScheduleWSO2BusinessDays {
		return businessdays.AddBusinessDuration(startedAt, d)
	}
	return startedAt.Add(d)
}

// tierFraction returns tier's share of d (50% -> d/2, 75% -> d*3/4, 100% ->
// d) — split out from tierTime so Engine.resumeShift's business-day branch
// can compute the same fraction without going through dueInstant, which
// anchors at a start instant this call site doesn't have (it adds the
// fraction to the clock's already-known duration-plus-pause total instead).
func tierFraction(d time.Duration, tier int) time.Duration {
	switch tier {
	case 50:
		return d / 2
	case 75:
		return d * 3 / 4
	default: // 100
		return d
	}
}

// tierTime returns the instant tier is reached, given a clock that started
// at startedAt and runs for duration d under the given schedule — ported
// from the pre-poll design's own helper, now schedule-aware via dueInstant.
func tierTime(startedAt time.Time, d time.Duration, tier int, schedule string) time.Time {
	return dueInstant(startedAt, tierFraction(d, tier), schedule)
}

// dueAtAndTierDuration computes a clock's overall due instant and the
// duration tierTime should treat each 50/75/100% checkpoint as a fraction
// of — shared by RegisterClocks and reconcileClock so the business-day fix
// lives in exactly one place.
//
// For a flat (non-business-day) schedule this reproduces the pre-existing
// behavior byte for byte: dueAt is startedAt.Add(duration), optionally
// rolled by avoidWeekend when resolutionAvoidWeekend is set (MEDIUM/S3
// resolution's "1 Business Week" approximation), and tierDuration is the
// resulting, possibly-rolled span — so a MEDIUM resolution clock's 50%/75%
// checkpoints shift along with the rolled due date, exactly as the old,
// single-path tierTime(startedAt, actualDuration, tier) call always did.
//
// For a 'WSO2 Business days' schedule, tierDuration is the real, pure
// policy duration instead: dueInstant's own business-day math already skips
// weekends correctly for each fractional checkpoint on its own (a 50%
// checkpoint computed as half the real duration, business-day-adjusted, is
// not the same instant as half of a wall-clock span that itself already had
// two weekends baked into it by Sub) — and avoidWeekend is a guaranteed
// no-op here regardless, since businessdays.AddBusinessDuration never
// returns a weekend instant in the first place (see that function's own
// doc comment).
func dueAtAndTierDuration(startedAt time.Time, duration time.Duration, schedule string, resolutionAvoidWeekend bool) (dueAt time.Time, tierDuration time.Duration) {
	dueAt = dueInstant(startedAt, duration, schedule)
	if resolutionAvoidWeekend {
		dueAt = avoidWeekend(dueAt)
	}
	if schedule == slaScheduleWSO2BusinessDays {
		return dueAt, duration
	}
	return dueAt, dueAt.Sub(startedAt)
}

func wakeMember(caseID, clockType string, tier int) string {
	return caseID + "|" + clockType + "|" + tierLabel(tier)
}

func parseWakeMember(member string) (caseID, clockType string, tier int, ok bool) {
	parts := strings.Split(member, "|")
	if len(parts) != 3 {
		return "", "", 0, false
	}
	tier, err := strconv.Atoi(parts[2])
	if err != nil {
		return "", "", 0, false
	}
	return parts[0], parts[1], tier, true
}

// RegisterClocks computes and schedules every clock dispatch.handleCaseCreated's
// own case.created payload implies — called once, from that handler,
// alongside its existing email/Chat reactions.
//
// Duration comes from entity-service's own real, resolved sla_policy —
// fetched live, per clock type, via GetClockState — not a static,
// severity-keyed table any more (GET /sla-duration-policy and this engine's
// own in-memory durations map are both gone: entity-service's condition-
// driven SLA engine resolves and registers the case's real clocks
// synchronously, as part of the same request that creates the case). A
// clock type entity-service has no applicable policy for (e.g. LOW/S4
// "case" has no workaround/resolution policy at all in the real table
// today) comes back Found=false and is simply not registered here either —
// not an error, same "no fallback duration" posture the old static table
// had for an absent entry. A lookup failure (entity-service unreachable) is
// logged and that one clock type is skipped; the other two are still
// attempted independently.
//
// entity-service PUBLISHES case.created BEFORE it registers the clock, not
// after — a pre-existing ordering in that service's own sn_case_service.go
// (CreateCase) this package doesn't control and can't safely reorder
// (confirmed: unmodified by this engine's own SLA work). So this handler
// can genuinely race ahead of entity-service's own registration and see
// "not found" on its very first GetClockState read — see
// getClockStateWithRetry's own doc comment for the short, bounded retry
// that closes that race, rather than this method giving up on the first try.
//
// KNOWN GAP: there is no backfill. A case that already existed before this
// engine's first deployment never gets a RegisterClocks call — this only
// ever runs from case.created — so it simply never gets SLA tracking. A
// one-off script reading existing cases and calling this per case would
// close that, not built here.
func (e *Engine) RegisterClocks(ctx context.Context, caseID, priority string, createdAt time.Time, caseNumber, wso2CaseID, caseTitle, caseType, engagementType, product, team string) {
	e.registerClocks(ctx, caseID, createdAt, ClockMeta{
		CaseNumber:     caseNumber,
		WSO2CaseID:     wso2CaseID,
		CaseTitle:      caseTitle,
		CaseType:       caseType,
		EngagementType: engagementType,
		Product:        product,
		Team:           team,
		Priority:       priority,
	}, false)
}

// CaseTypeIncident is the ClockMeta.CaseType of an incident's clock. Its
// Team is the incident's assignment group and its Product the incident's
// service; sendBreachAlert routes it to the incident SLA spaces
// (sendIncidentBreachAlert) instead of the case audiences.
const CaseTypeIncident = "INCIDENT"

// RegisterIncidentClocks schedules an incident's SLA clocks the way
// RegisterClocks does a case's: called from dispatch on incident.created and
// again on incident.priority_elevated, since raising an incident's priority
// can start a clock (entity-service's incident policy starts on Critical/
// High). Re-registering the same clock is a no-op (SetClock keeps the
// alerted tier of the same incarnation). A clock entity-service already
// ended (a priority lowered before this ran) is skipped rather than
// scheduled, so a cancelled-after-breach clock never alerts.
func (e *Engine) RegisterIncidentClocks(ctx context.Context, incidentID, priority string, createdAt time.Time, number, title, assignmentGroup, service string) {
	if !e.incidentSLAAlerts {
		slog.DebugContext(ctx, "slaengine: INCIDENT_SLA_ALERTS_ENABLED=false, incident sla clocks not registered", "incidentId", incidentID)
		return
	}
	e.registerClocks(ctx, incidentID, createdAt, ClockMeta{
		CaseNumber: number,
		CaseTitle:  title,
		CaseType:   CaseTypeIncident,
		Product:    service,
		Team:       assignmentGroup,
		Priority:   priority,
	}, true)
}

// registerClocks is RegisterClocks' body: base carries every display field,
// StartedAt/Schedule are filled from entity-service per clock type.
// incident (RegisterIncidentClocks) leaves out a clock entity-service already
// reports ended, and keeps the stored service, title, group and number when
// base has none -- incident.priority_elevated carries no service and may omit
// the others, so re-registering from it must not blank what incident.created
// stored. A case's registration is
// unaffected by either.
func (e *Engine) registerClocks(ctx context.Context, caseID string, createdAt time.Time, base ClockMeta, incident bool) {
	if e.entity == nil {
		slog.WarnContext(ctx, "slaengine: no entity-service client configured, sla clocks not registered", "caseId", caseID)
		return
	}

	for _, clockType := range clockTypesInOrder {
		state, err := getClockStateWithRetry(ctx, e.entity, caseID, clockType, "")
		if err != nil {
			slog.ErrorContext(ctx, "slaengine: failed to read clock state from entity-service, not registering this clock type", "caseId", caseID, "clockType", clockType, "err", err)
			continue
		}
		if !state.Found || state.DurationSeconds <= 0 {
			continue
		}
		if incident && isTerminalSLAStage(state.Stage) {
			slog.InfoContext(ctx, "slaengine: clock already ended in entity-service, not registering it", "caseId", caseID, "clockType", clockType, "stage", state.Stage)
			continue
		}

		startedAt := createdAt
		if state.StartedOn != nil {
			startedAt = *state.StartedOn
		}
		duration := time.Duration(state.DurationSeconds) * time.Second
		resolutionAvoidWeekend := resolutionAvoidsWeekend(clockType, base.Priority)
		dueAt, tierDuration := dueAtAndTierDuration(startedAt, duration, state.Schedule, resolutionAvoidWeekend)

		meta := base
		meta.StartedAt = startedAt
		meta.Schedule = state.Schedule
		meta.SLAID = state.ID
		if incident && (meta.Product == "" || meta.CaseTitle == "" || meta.Team == "" || meta.CaseNumber == "") {
			if stored, found, err := e.store.GetClock(ctx, caseID, clockType); err == nil && found {
				if meta.Product == "" {
					meta.Product = stored.Product
				}
				if meta.CaseTitle == "" {
					meta.CaseTitle = stored.CaseTitle
				}
				if meta.Team == "" {
					meta.Team = stored.Team
				}
				if meta.CaseNumber == "" {
					meta.CaseNumber = stored.CaseNumber
				}
			}
		}
		// The fence goes first, before the clock hash and the wake entries (see
		// Store.SetFence). If it fails before Redis applied the write nothing
		// is replaced and the previous incarnation's hash, fence and wakes stay
		// consistent. If the outcome is unknown (a lost reply) the replacement
		// fence may already be installed, leaving the old hash and wakes under
		// it, with their score updates refused until the next reconciliation or
		// a manual recalculation; nothing here schedules a repair. The
		// other order left a new hash under the old fence, which refuses every
		// score write for it with nothing scheduled to repair that. If the
		// hash write fails after the fence, only the previous incarnation,
		// already replaced in entity-service, has its writes refused.
		if err := e.store.SetFence(ctx, caseID, clockType, startedAt); err != nil {
			slog.ErrorContext(ctx, "slaengine: failed to fence sla clock wake entries, leaving the clock as it was", "caseId", caseID, "clockType", clockType, "err", err)
			continue
		}
		if err := e.store.SetClock(ctx, caseID, clockType, meta); err != nil {
			slog.ErrorContext(ctx, "slaengine: failed to register sla clock", "caseId", caseID, "clockType", clockType, "err", err)
			continue
		}
		for _, tier := range tierSequence {
			at := tierTime(startedAt, tierDuration, tier, state.Schedule)
			if err := e.store.AddWake(ctx, wakeMember(caseID, clockType, tier), at); err != nil {
				slog.ErrorContext(ctx, "slaengine: failed to schedule sla wake entry", "caseId", caseID, "clockType", clockType, "tier", tier, "err", err)
			}
		}
		slog.InfoContext(ctx, "slaengine: registered sla clock", "caseId", caseID, "clockType", clockType, "dueAt", dueAt.Format(time.RFC3339), "schedule", state.Schedule)
	}
}

// ApplyStateEffects applies this case's new status to its workaround/
// resolution clocks — called from dispatch.handleStatusChanged alongside
// its existing email reaction, unconditionally (every case.status_changed,
// not just a genuine transition — entity-service's own publishers already
// gate on a real change, and every effect here is idempotent, so a resent
// status change just harmlessly re-applies the same effect).
//
// "Closed" is still matched directly against entity-service's own human
// display label — that is a genuine lifecycle terminus, not a guess about
// whether a particular status happens to pause a particular policy, so it
// stays a plain string check: resolution and response are genuinely done
// — force-complete both (AdvanceAlertedTier to 100, same as an early
// completion). workaround is only paused, not completed, here — a real
// "workaround provided" signal now exists (case.workaround_provided, see
// events.WorkaroundProvidedPayload's own doc comment), but it's consumed by
// its own handler (dispatch.handleWorkaroundProvided →
// CompleteWorkaroundClock), independently of a status change, not by this
// function. A case closed without ever having workaroundProvided set true
// simply never completes this clock — functionally safe regardless, since
// processDueMember drops a paused clock's due wake entry without alerting,
// same as a completed one would.
//
// For every OTHER status, whether workaround/resolution should be paused or
// resumed is no longer guessed from a hardcoded list of case states
// ("Awaiting Info"/"Solution Proposed" used to always mean pause, anything
// else always meant resume) — that list disagreed with the real,
// per-policy pause_condition/resume_condition the condition-driven SLA
// engine (entity-service's internal/slacondition) now evaluates: not every
// policy pauses on the identical set of states (a workaround policy's own
// pause_condition can differ from its resolution sibling's, and some
// targets have no pause_condition at all). entityPauseStatus asks
// entity-service's own authoritative record instead, per clock type, and
// this just applies whatever it answers.
//
// Closing is the one place besides a qualifying comment that force-completes
// the response clock (reusing CompleteResponseClock itself, so there's only
// one place that knows how). Without this, a case that closes without ever
// getting a qualifying support-engineer reply (CompleteResponseClock never
// called — reported live: a work note doesn't qualify, and neither does a
// comment whose author didn't resolve as a recognized CS-engineer role)
// left the response clock neither paused nor completed — its wake entries
// stayed live in Redis, so a breach alert fired into Chat well after the
// case had already closed.
func (e *Engine) ApplyStateEffects(ctx context.Context, caseID, newStatus string) {
	if err := e.store.SetState(ctx, caseID, ClockResponse, newStatus); err != nil {
		slog.ErrorContext(ctx, "slaengine: failed to update clock state", "caseId", caseID, "clockType", ClockResponse, "err", err)
	}
	if err := e.store.SetState(ctx, caseID, ClockWorkaround, newStatus); err != nil {
		slog.ErrorContext(ctx, "slaengine: failed to update clock state", "caseId", caseID, "clockType", ClockWorkaround, "err", err)
	}
	if err := e.store.SetState(ctx, caseID, ClockResolution, newStatus); err != nil {
		slog.ErrorContext(ctx, "slaengine: failed to update clock state", "caseId", caseID, "clockType", ClockResolution, "err", err)
	}

	if strings.EqualFold(strings.TrimSpace(newStatus), "closed") {
		e.CompleteResponseClock(ctx, caseID)
		if _, err := e.store.AdvanceAlertedTier(ctx, caseID, ClockResolution, 100, time.Time{}); err != nil {
			slog.ErrorContext(ctx, "slaengine: failed to complete resolution clock on case close", "caseId", caseID, "err", err)
		}
		// "" (no identity to check): reacting to a live event right now,
		// not a possibly-stale snapshot -- same posture AdvanceAlertedTier
		// takes above with time.Time{}.
		e.setPaused(ctx, caseID, ClockWorkaround, true, "")
		return
	}

	for _, clockType := range []string{ClockWorkaround, ClockResolution} {
		paused, slaID := e.entityPauseStatus(ctx, caseID, clockType)
		e.setPaused(ctx, caseID, clockType, paused, slaID)
		if !paused {
			e.resumeShift(ctx, caseID, clockType)
		}
	}
}

// entityPauseStatus asks entity-service's own authoritative record whether
// this clock is currently paused — see ApplyStateEffects' own doc comment
// for why this replaced a hardcoded match against case-state labels. e.entity
// nil (every pre-existing test's own bare Engine{}) or a lookup failure both
// default to "not paused" — the same fail-open-toward-sending posture
// sendBreachAlert's own entity-service check already uses: wrongly leaving a
// clock paused forever would silently suppress a real breach alert, which is
// worse than the occasional premature one from wrongly resuming it.
// entityPauseStatus returns the clock's own SLAID alongside its pause
// verdict -- the identity this read was actually about, captured at read
// time, for the caller to carry through to setPaused's own write. See
// setPausedIfMatchScript's own doc comment (redis.go) for why that write
// must be scoped to this exact identity rather than blindly keyed by
// (caseID, clockType): ReviseClocks/refreshAndReconcileClock can replace
// this clock with a fresh incarnation in the window between this read (a
// real network round trip to entity-service) and that write, and an
// identity-blind write would then stamp THIS verdict onto the NEW clock.
func (e *Engine) entityPauseStatus(ctx context.Context, caseID, clockType string) (paused bool, slaID string) {
	if e.entity == nil {
		return false, ""
	}
	// slaID, when already known, narrows the lookup to the exact clock
	// this engine is tracking rather than entity-service's own ambiguous
	// "most recently started" default — same reasoning as
	// verifyTierStillDue/resumeShift. A lookup failure here is swallowed the
	// same way a genuine "not found" already is below: this is a best-effort
	// refinement, not a prerequisite.
	if e.store != nil {
		if meta, found, err := e.store.GetClock(ctx, caseID, clockType); err == nil && found {
			slaID = meta.SLAID
		}
	}
	state, err := getClockStateWithRetry(ctx, e.entity, caseID, clockType, slaID)
	if err != nil {
		slog.WarnContext(ctx, "slaengine: failed to read pause status from entity-service, treating clock as not paused", "caseId", caseID, "clockType", clockType, "err", err)
		return false, slaID
	}
	if !state.Found {
		return false, slaID
	}
	return state.IsPaused, slaID
}

// setPaused is the plain Redis flag write only — see resumeShift for the
// wake-index rescheduling a genuine resume additionally needs. Kept this
// narrow deliberately: Engine.reconcileClock also calls this (to apply a
// durable row's own IsPaused flag), but it computes and bakes a correct,
// pause-aware wake schedule itself from scratch — routing its own call
// through resumeShift too would apply the pause offset a second time.
// setPaused returns whether the write succeeded -- checked only by
// reconcileClock (to decide whether this clock needs a repair pass); every
// other call site already ignored it before this return value existed and
// is unaffected.
//
// slaID is forwarded to Store.SetPaused unchanged -- see that method's own
// doc comment for what it narrows the write to and why. A skipped write
// (identity mismatch: this clock was replaced since slaID was captured) is
// logged at INFO, not ERROR -- it isn't a failure, it's this call correctly
// declining to act on a verdict that's no longer about the clock Redis is
// now tracking; the replacement's own reconcileClock/RegisterClocks call
// already wrote its own correct pause state.
func (e *Engine) setPaused(ctx context.Context, caseID, clockType string, paused bool, slaID string) bool {
	applied, err := e.store.SetPaused(ctx, caseID, clockType, paused, slaID)
	if err != nil {
		slog.ErrorContext(ctx, "slaengine: failed to update clock paused state", "caseId", caseID, "clockType", clockType, "paused", paused, "err", err)
		return false
	}
	if !applied {
		slog.InfoContext(ctx, "slaengine: skipped a pause-state write -- this clock has since been replaced by a different incarnation", "caseId", caseID, "clockType", clockType)
	}
	return applied
}

// resumeShift is the other half of setPaused(..., false): once a clock
// actually resumes, the wake-index entries scheduled back at RegisterClocks/
// the last reconciliation have due times that take no account of the pause
// that just ended, so every tier not yet alerted needs pushing forward by
// however long this pause segment actually lasted — see this package's own
// CLAUDE.md, "SLA breach-alerting engine", for the incident this closes (a
// clock paused across one of its own tiers previously lost that tier's
// alert forever).
//
// The pause segment's own length is read from entity-service, not tracked a
// second time in Redis: entity-service's own CSM-native engine
// (SLAEngineRepository.SetPaused) already accumulates the exact same
// wall-clock pause interval into its "sla" table's pause_duration column,
// synchronously, as part of the very same case-status-changing request that
// published the case.status_changed event this function is reacting to — by
// the time this Kafka consumer sees that event, entity-service's own row
// already reflects the just-completed segment. Diffing that fresh total
// against ClockMeta.ShiftedPauseSeconds (the cumulative amount this
// clock's own wake schedule has already been shifted by, as of the last
// resume or reconciliation) gives exactly the new segment's length, so a
// clock paused and resumed several times only ever gets shifted by each
// new increment, never the whole running total again.
//
// e.entity nil (every existing test's own Engine literal) or a lookup
// failure/empty result both skip the shift entirely and log — fails safe
// (no shift) rather than guessing: an unshifted tier at worst alerts
// slightly early relative to actual working time, which Tick's own
// best-effort posture already tolerates elsewhere, where an incorrect
// shift could push a tier's due time arbitrarily far into the future.
func (e *Engine) resumeShift(ctx context.Context, caseID, clockType string) {
	for attempt := 1; e.resumeShiftOnce(ctx, caseID, clockType) && attempt < resumeShiftBusyAttempts; attempt++ {
		select {
		case <-ctx.Done():
			return
		case <-time.After(resumeShiftBusyDelay):
		}
	}
}

// resumeShiftBusyAttempts and resumeShiftBusyDelay bound how long a resume
// waits out a realignment that holds the clock's claim (errClockBusy) or
// finds the baseline moved under it (errBaselineMoved): the
// claim covers one script call, so a short wait is enough. Every attempt
// re-reads the clock and entity-service, never reusing an earlier delta.
// Vars so a test can shorten the wait.
var (
	resumeShiftBusyAttempts = 4
	resumeShiftBusyDelay    = 250 * time.Millisecond
)

// resumeShiftOnce is one read-and-shift pass of resumeShift. It reports true
// only when the store refused the shift as busy, which is worth another pass.
func (e *Engine) resumeShiftOnce(ctx context.Context, caseID, clockType string) (busy bool) {
	if e.entity == nil {
		return false
	}
	meta, found, err := e.store.GetClock(ctx, caseID, clockType)
	if err != nil {
		slog.ErrorContext(ctx, "slaengine: failed to read clock before computing resume shift", "caseId", caseID, "clockType", clockType, "err", err)
		return false
	}
	if !found {
		return false
	}
	state, err := e.entity.GetClockState(ctx, caseID, clockType, meta.SLAID)
	if err != nil {
		slog.WarnContext(ctx, "slaengine: failed to fetch pause duration from entity-service, wake schedule not shifted for this resume", "caseId", caseID, "clockType", clockType, "err", err)
		return false
	}
	if !state.Found {
		return false
	}
	if meta.Schedule == slaScheduleWSO2BusinessDays {
		return e.resumeShiftBusinessDays(ctx, caseID, clockType, meta, state)
	}
	delta := state.PauseDurationSeconds - meta.ShiftedPauseSeconds
	if delta <= 0 {
		return false
	}
	// The baseline is claimed before the entries move — see
	// Store.ShiftWake's own doc comment for why that order.
	if err := e.store.ShiftWake(ctx, caseID, clockType, delta, meta.ShiftedPauseSeconds, state.PauseDurationSeconds, meta.StartedAt); err != nil {
		if errors.Is(err, errBaselineMoved) {
			slog.InfoContext(ctx, "slaengine: clock baseline moved during this resume, re-reading", "caseId", caseID, "clockType", clockType)
			return true
		}
		slog.ErrorContext(ctx, "slaengine: failed to shift wake entries after resume", "caseId", caseID, "clockType", clockType, "deltaSeconds", delta, "err", err)
		return errors.Is(err, errClockBusy) || errors.Is(err, errBaselineMoved)
	}
	return false
}

// businessPauseFromEntity reads a clock's completed business pause from
// entity-service's single-clock state, for a bulk row that did not carry it.
// ok is false when it cannot be had (no client, a failed call, no such row).
func (e *Engine) businessPauseFromEntity(ctx context.Context, c activeSLAClock) (time.Duration, bool) {
	if e.entity == nil {
		return 0, false
	}
	state, err := e.entity.GetClockState(ctx, c.CaseID, c.ClockType, c.ID)
	if err != nil || !state.Found {
		return 0, false
	}
	return time.Duration(state.BusinessPauseDurationSeconds) * time.Second, true
}

// resumeShiftBusinessDays is resumeShift's 'WSO2 Business days' branch. A
// flat ZINCRBY shift (the 24x7 path above) is wrong for a business-day
// clock: entity-service computes a business-day clock's real due instant as
// AddBusinessDuration(start, duration + businessPause), so incrementing an
// already-computed wake score by a flat wall-clock pause delta can land it
// anywhere from days early to days late depending on how much of the pause
// segment fell on a weekend — a real gap a PR review caught (a confirmed
// example: a 116h business-day resolution clock's 100% wake landed a full
// two days before entity-service's own real due instant after one overnight
// pause). Instead, every tier not yet alerted (meta.AlertedTier) is
// recomputed from scratch — businessdays.AddBusinessDuration(startedAt,
// tierFraction(duration, tier) + businessPause) — the exact formula
// entity-service's own businessDayElapsedSnapshot inverts for breach
// detection, so this engine's wake schedule and entity-service's own
// verdict agree. SetWakeAbsolute only touches a tier whose wake entry still
// exists, so an already-alerted-and-removed tier is never resurrected.
func (e *Engine) resumeShiftBusinessDays(ctx context.Context, caseID, clockType string, meta ClockMeta, state clockState) (busy bool) {
	if state.DurationSeconds <= 0 {
		return false
	}
	duration := time.Duration(state.DurationSeconds) * time.Second
	businessPause := time.Duration(state.BusinessPauseDurationSeconds) * time.Second

	wakes := make(map[int]time.Time, len(tierSequence))
	for _, tier := range tierSequence {
		if tier <= meta.AlertedTier {
			continue
		}
		wakes[tier] = businessdays.AddBusinessDuration(meta.StartedAt, tierFraction(duration, tier)+businessPause)
	}
	if len(wakes) == 0 {
		return false
	}
	// Same baseline-first order as ShiftWake.
	if err := e.store.SetWakeAbsolute(ctx, caseID, clockType, wakes, meta.ShiftedPauseSeconds, state.BusinessPauseDurationSeconds, meta.StartedAt); err != nil {
		if errors.Is(err, errBaselineMoved) {
			slog.InfoContext(ctx, "slaengine: clock baseline moved during this resume, re-reading", "caseId", caseID, "clockType", clockType)
			return true
		}
		slog.ErrorContext(ctx, "slaengine: failed to recompute business-day wake entries after resume", "caseId", caseID, "clockType", clockType, "err", err)
		return errors.Is(err, errClockBusy) || errors.Is(err, errBaselineMoved)
	}
	return false
}

// CompleteResponseClock force-completes the response clock — called from
// dispatch.handleCommentAdded when events.CommentAddedPayload.IsSupportEngineerResponse
// is true (entity-service has already confirmed the comment is a qualifying
// support-engineer reply; this engine does no role/identity resolution of
// its own). Idempotent: AdvanceAlertedTier never moves the cursor backward,
// so a redelivered comment-added event is harmless.
func (e *Engine) CompleteResponseClock(ctx context.Context, caseID string) {
	if _, err := e.store.AdvanceAlertedTier(ctx, caseID, ClockResponse, 100, time.Time{}); err != nil {
		slog.ErrorContext(ctx, "slaengine: failed to complete response clock", "caseId", caseID, "err", err)
	}
}

// PauseWorkaroundClock pauses the workaround clock — called from
// dispatch.handleWorkaroundProvided when entity-service publishes
// events.TypeWorkaroundProvided (a case's workaroundProvided field was set
// to true via PATCH). Renamed from CompleteWorkaroundClock and changed from
// a force-complete (AdvanceAlertedTier to 100) to a pause (SetPaused) --
// a real, reported bug found reviewing entity-service's own matching fix:
// that service's real WORKAROUND-target policies pause the clock on this
// same signal, they don't complete it (it only actually stops on the case
// closing or a fix ETA being shared) -- entity-service's own
// CompleteWorkaroundClock hook used to force-complete it there too, which
// is exactly the bug that PR fixed, but this engine's own, independent copy
// of the same mistake was never updated to match, so after that fix shipped
// this engine would force-complete (AdvanceAlertedTier is a one-way ratchet
// that NOTHING can undo, not even a full Recalculate) a clock
// entity-service itself now correctly keeps running paused -- a later
// workaround recall resuming the real clock would then alert nothing ever
// again for it, silently.
//
// Unlike CompleteResponseClock, this still has no recall counterpart
// (entity-service publishes no such event), but that no longer matters the
// way it used to: entity-service's own row now stays ACTIVE (merely
// paused) rather than disappearing into a completed stage, so
// Reconcile/RecalculateFromEntity's own pause-aware rebuild
// (activeSLAClock.IsPaused) and ApplyStateEffects' own entityPauseStatus
// check (run on every later case.status_changed, regardless of cause) both
// already re-derive the correct current pause state directly from
// entity-service on their own schedule -- a workaround recall resumes for
// real the next time either one runs, with no new event needed. Idempotent,
// same reasoning as CompleteResponseClock, and still returns its store
// error rather than just logging it (unchanged from before this rename):
// a lost pause here still has to wait for one of those two to catch up
// rather than being re-established by this same trigger firing again, so
// retrying the record is still worth it over silently acknowledging it.
func (e *Engine) PauseWorkaroundClock(ctx context.Context, caseID string) error {
	// "" (no identity to check): reacting to a live case.workaround_provided
	// event right now, not a possibly-stale snapshot -- same posture
	// ApplyStateEffects' own CLOSED branch takes.
	if _, err := e.store.SetPaused(ctx, caseID, ClockWorkaround, true, ""); err != nil {
		slog.ErrorContext(ctx, "slaengine: failed to pause workaround clock", "caseId", caseID, "err", err)
		return fmt.Errorf("slaengine: pause workaround clock for %s: %w", caseID, err)
	}
	return nil
}

// Tick scans the Redis wake-index for every member due at or before now and
// processes each — a failed member doesn't stop the others; every error is
// joined and returned so RunTicker can log the whole batch's outcome in one
// line. The scan itself is retried (withRedisRetry) before giving up for
// this tick entirely — a full scan failure has no narrower fallback than
// "try again next tick" (there's no member list to fall back to a case-by-
// case entity-service check for), unlike a single member's own Redis calls
// inside processDueMember, which do have one.
func (e *Engine) Tick(ctx context.Context, now time.Time) error {
	var members []string
	err := withRedisRetry(ctx, func() error {
		var err error
		members, err = e.store.DueMembers(ctx, now)
		return err
	})
	if err != nil {
		return fmt.Errorf("slaengine: scan due members: %w", err)
	}

	var errs []error
	for _, member := range members {
		if err := e.processDueMember(ctx, member); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", member, err))
		}
	}
	return errors.Join(errs...)
}

// processDueMember handles one due wake-index member. A member is removed
// from the index once it's been actually handled — alerted, or already
// covered by AlertedTier — or once it's malformed, since a member whose due
// time has passed stays "due" forever once reached and would otherwise have
// Tick re-examine it on every future poll indefinitely.
//
// A PAUSED clock's own due member is the one case left IN the index rather
// than removed — this replaces an earlier, carried-forward design flaw
// where a tier due while paused was dropped outright, permanently losing
// that tier's alert even once the clock resumed. Leaving it in place is
// cheap (it just keeps showing up as "due" on every tick, a single
// GetClock round trip, until resumed) and is exactly what lets
// Engine.setPaused's own resume-time wake shift correctly push the
// member's score forward past "now" once the pause segment's true length
// is known — removing it here would leave nothing for that shift to act
// on.
//
// AlertedTier is checked BEFORE Paused (a CodeRabbit-caught ordering bug):
// CompleteResponseClock/CompleteWorkaroundClock/ApplyStateEffects' CLOSED
// branch all advance AlertedTier to 100 without removing the clock's own
// still-pending wake members — Reconcile's "don't resurrect an
// already-handled tier" posture relies on this same check cleaning them up
// the next time they come due. A clock force-completed and THEN paused
// (e.g. closed, then reopened and immediately put on hold) would otherwise
// return on the Paused check first, every tick, forever — a harmless but
// needless GetClock round trip on every poll until the hash's 90-day TTL
// expires or the clock resumes, since checking AlertedTier reaches the same
// RemoveWake outcome immediately and doesn't depend on pause state at all.
func (e *Engine) processDueMember(ctx context.Context, member string) error {
	if isBookkeepingMember(member) {
		// A fence or base member is never due (its score is far above any
		// instant) and is not a wake; leave it alone rather than drop it as
		// malformed.
		return nil
	}
	caseID, clockType, tier, ok := parseWakeMember(member)
	if !ok {
		slog.ErrorContext(ctx, "slaengine: malformed wake member, dropping", "member", member)
		return e.store.RemoveWake(ctx, member)
	}

	var meta ClockMeta
	var found bool
	err := withRedisRetry(ctx, func() error {
		var err error
		meta, found, err = e.store.GetClock(ctx, caseID, clockType)
		return err
	})
	if err != nil {
		// Redis is unreachable for this member even after retrying -- see
		// processDueMemberFallback's own doc comment for why this no longer
		// attempts a degraded send.
		return e.processDueMemberFallback(ctx, caseID, clockType, member)
	}
	if !found {
		return e.store.RemoveWake(ctx, member)
	}
	if meta.AlertedTier >= tier {
		return e.store.RemoveWake(ctx, member)
	}
	if meta.Paused {
		return nil
	}
	if meta.CaseType == CaseTypeIncident && (e.incidentRoutingPending.Load() || e.incidentSpacesPending.Load()) {
		// Left due and unclaimed, as a paused clock is: the next tick after
		// routing is ready sends it.
		return nil
	}

	var claimed bool
	err = withRedisRetry(ctx, func() error {
		var err error
		claimed, err = e.store.ClaimTier(ctx, caseID, clockType, tier, meta.StartedAt)
		return err
	})
	if err != nil {
		return fmt.Errorf("claim tier %d for %s/%s: %w", tier, caseID, clockType, err)
	}
	if !claimed {
		return e.store.RemoveWake(ctx, member)
	}

	// Checked here, before alertTier ever publishes sla.tier_reached or this
	// function ever logs "sla tier reached" — not after, inside the old
	// sendBreachAlert — so a stale wake (the clock was paused, cancelled, or
	// completed in entity-service, and this engine's own Redis copy was
	// never told) produces neither a misleading Kafka event nor a misleading
	// "tier reached" log line, on top of no Chat/email send. See
	// verifyTierStillDue's own doc comment for exactly what it checks and
	// why every inconclusive outcome still proceeds (fails open).
	verdict, state := e.verifyTierStillDue(ctx, caseID, clockType, tier, meta)
	switch verdict {
	case tierResolved:
		// The clock is genuinely, terminally done -- mark this tier done the
		// same as a real alert would, so a later tier for the same clock is
		// never re-checked and re-suppressed from scratch.
		return e.finishTier(ctx, caseID, clockType, tier, meta, member, false)
	case tierNotYetDue:
		// This tier has NOT actually happened yet (paused, or the real
		// duration/pause math puts its due instant still in the future) --
		// release the claim and leave the wake entry pending (and, for the
		// duration/pause case, already rescheduled to its real due instant by
		// verifyTierStillDue) so it is alerted on for real once it genuinely
		// comes due, instead of being wrongly finalized now. A CodeRabbit
		// review on the first version of this check caught that treating
		// "not yet due" the same as "resolved" permanently lost the alert:
		// finishTier would have advanced AlertedTier past this tier and
		// removed its wake entry, so the clock's own real crossing later
		// would never be re-examined at all.
		if err := e.store.ReleaseTier(ctx, caseID, clockType, tier, meta.StartedAt); err != nil {
			slog.ErrorContext(ctx, "slaengine: failed to release tier claim for a not-yet-due tier, it will stay claimed until the claim expires", "caseId", caseID, "clockType", clockType, "tier", tier, "err", err)
		}
		return nil
	}

	if err := e.alertTier(ctx, meta, caseID, clockType, tier, state); err != nil {
		if releaseErr := e.store.ReleaseTier(ctx, caseID, clockType, tier, meta.StartedAt); releaseErr != nil {
			slog.ErrorContext(ctx, "slaengine: failed to release tier claim after a failed publish, tier may be stuck until it expires", "caseId", caseID, "clockType", clockType, "tier", tier, "err", releaseErr)
		}
		return fmt.Errorf("alert tier %d for %s/%s: %w", tier, caseID, clockType, err)
	}
	return e.finishTier(ctx, caseID, clockType, tier, meta, member, true)
}

// finishTier is processDueMember's shared tail: mark this tier done
// (AdvanceAlertedTier) and drop its wake entry (RemoveWake) — the same
// bookkeeping regardless of whether this tier was genuinely alerted
// (reached=true) or found stale by verifyTierStillDue (reached=false). A
// clock entity-service confirms is done must still get marked done here,
// the same as a real alert would, so a later tier for the same clock is
// never re-checked and re-suppressed from scratch. Only the "sla tier
// reached" log is conditional on reached — the bookkeeping that follows a
// suppressed, stale tier is otherwise identical to a genuinely alerted one.
func (e *Engine) finishTier(ctx context.Context, caseID, clockType string, tier int, meta ClockMeta, member string, reached bool) error {
	applied, err := e.store.AdvanceAlertedTier(ctx, caseID, clockType, tier, meta.StartedAt)
	if err != nil {
		// Logged, not returned/retried: any alert has already gone out (or
		// was deliberately not, for a confirmed-stale tier), and the tier
		// claim already prevents a future tick from re-processing this
		// exact tier regardless of whether this cursor update lands — see
		// ClaimTier's own doc comment. Leaving the wake member in place here
		// would only cause it to be re-examined (and immediately re-dropped
		// by the claimed=false branch above) forever, so RemoveWake below
		// still runs on this path.
		slog.ErrorContext(ctx, "slaengine: failed to advance alerted-tier cursor after processing this tier", "caseId", caseID, "clockType", clockType, "tier", tier, "err", err)
	} else if !applied {
		// The clock has moved on to a new incarnation since this tick read
		// meta (see advanceAlertedTierScript's own doc comment) — whatever
		// this tick did for the OLD incarnation can't be undone, but this
		// tick's own work for THIS wake member ends here: the wake-index
		// member for (caseID, clockType, tier) may already belong to the
		// new incarnation's own, independently-scheduled entry (AddWake
		// overwrites the same key), so removing it now would delete a
		// still-valid future alert out from under the new clock. Its
		// cursor was never touched either, so nothing here needs
		// correcting on the new incarnation's behalf.
		slog.InfoContext(ctx, "slaengine: tier processed under a clock incarnation that has since been replaced, leaving the new incarnation's own state untouched", "caseId", caseID, "clockType", clockType, "tier", tier)
		return nil
	}
	if err := e.store.RemoveWake(ctx, member); err != nil {
		return fmt.Errorf("remove wake entry after processing tier %d for %s/%s: %w", tier, caseID, clockType, err)
	}
	if reached {
		slog.InfoContext(ctx, "slaengine: sla tier reached", "caseId", caseID, "clockType", clockType, "tier", tier)
	}
	return nil
}

// tierVerdict is verifyTierStillDue's three-way answer to "should this due
// wake member be alerted on": tierDue covers both a genuine crossing and
// every inconclusive outcome (fails open, see that function's own doc
// comment); the other two both suppress the alert but are NOT
// interchangeable, since only one of them means the tier is actually
// finished.
type tierVerdict int

const (
	// tierDue: alert normally, exactly as if this check didn't exist.
	tierDue tierVerdict = iota
	// tierResolved: the clock is genuinely, terminally done (ACHIEVED/
	// CANCELLED/COMPLETED) with no breach ever recorded — this tier was
	// never really reached and never will be. Safe to finishTier(reached:
	// false): advance the cursor and drop the wake entry for good.
	tierResolved
	// tierNotYetDue: the tier has NOT happened yet — the clock is currently
	// paused, or entity-service's own duration/pause math puts this tier's
	// real due instant still in the future. Must NOT be finished: the tier
	// claim is released and the wake entry stays pending (rescheduled to
	// its real due instant where that's known), so the genuine crossing is
	// still alerted on later instead of being silently lost.
	tierNotYetDue
)

// verifyTierStillDue asks entity-service whether this tier crossing is
// still genuinely valid — before any Kafka publish, Chat send, or "sla tier
// reached" log happens, not just before the Chat send the way an earlier
// version of this check (inside sendBreachAlert) did. A real, reproduced
// incident showed this engine's own Redis copy of a clock can silently go
// stale (paused, cancelled, or completed in entity-service with no event
// ever reaching this engine), leaving a wake entry that fires here long
// after the clock had, in truth, already moved on. A non-tierDue verdict —
// nothing published, nothing logged as reached, no Chat/email send — is
// returned only when ALL of the following hold:
//   - the lookup itself succeeded (a network error/timeout is unconfirmed,
//     not evidence of anything — see the fail-open reasoning below);
//   - entity-service actually has a row for this clock at all (Found) —
//     entity-service's own CSM clock registration is itself best-effort and
//     runs on a different trigger than this engine's own Redis
//     registration, so "no row" can just as easily mean "never registered
//     there" as "resolved", and must not be read as the latter;
//   - and then one of four ways the live record disagrees with this wake,
//     checked in this order:
//   - meta.SLAID != "" && isTerminalSLAStage(state.Stage) && !state.HasBreached
//     — resolved cleanly, no breach ever recorded, AND GetClockState was
//     asked about this clock's own exact row (meta.SLAID non-empty), so the
//     answer is guaranteed to be about the SAME clock regardless of
//     incarnation. Verdict: tierResolved. Checked BEFORE the incarnation
//     comparison below, deliberately: a severity revision cancels the old
//     clock and registers a fresh one for the same (case, clockType) pair,
//     and a terminal, unbreached stage for THIS exact row means there is no
//     live clock left to alert about, whichever incarnation — old or new —
//     this wake entry's own StartedOn happens to match. Confirmed as a real
//     production false alert before this ordering existed: a clock
//     cancelled at 59% (severity changed) still sent a 75% breach Chat
//     alert, because the incarnation-mismatch branch below used to run
//     first, unconditionally, and fail open before this check ever got a
//     chance to run. Requiring meta.SLAID is itself a CodeRabbit-caught fix
//     on top of that: without it, this branch could fire off an entirely
//     unrelated SIBLING policy's row (entity-service genuinely lets two
//     policies both have an open clock on one target at once — confirmed
//     live, not theoretical), permanently losing a still-due tier's alert.
//   - !isSameClockIncarnation(state.StartedOn, meta.StartedAt) — the row is
//     a DIFFERENT incarnation of the clock this wake entry is about
//     (isSameClockIncarnation, comparing StartedOn, 5-minute tolerance):
//     entity-service now has an unrelated, currently-active NEW clock for
//     this (case, clockType) pair, which this old wake entry can say
//     nothing reliable about. Verdict: tierDue (fails open — see below).
//     Reached whenever meta.SLAID is empty (the branch above requires it)
//     or the exact-row lookup still disagrees for some other reason.
//   - isTerminalSLAStage(state.Stage) && !state.HasBreached, UNGUARDED —
//     reached only once incarnation match is already confirmed (so
//     meta.SLAID was empty, and the row happened to pass the tolerance
//     above too — the ordinary case when there's genuinely one policy on
//     this target). Verdict: tierResolved, for the identical reason the
//     pre-SLAID version of this whole function was: incarnation match is
//     the only confirmation available when there's no row id. Known,
//     pre-existing, NOT newly introduced limitation: the 5-minute tolerance
//     can't tell two SIBLING policies that started close together apart
//     from one clock's own processing-lag jitter, so a terminal sibling
//     that merely started within that window can still reach this branch
//     for an empty-SLAID clock — closing that needs a known SLAID, which
//     this clock's own next severity revision or a Recalculate backfills.
//   - state.IsPaused && !state.HasBreached — currently paused, no breach
//     ever recorded. PAUSED isn't terminal (pausing is routine, not a
//     resolution), so the check above alone never catches it — but a
//     paused, never-breached clock cannot be legitimately breaching right
//     now regardless of what this wake's own schedule says, since a
//     case.status_changed event pausing it can arrive after the wake was
//     already due (confirmed live: a clock paused at T, a wake due at
//     T+37m still fired, because this engine's own Redis "paused" flag
//     hadn't been set by then). Self-heals, not just suppresses:
//     setPaused(true) is called right here so the Redis copy agrees with
//     entity-service immediately, instead of waiting for another
//     case.status_changed delivery that may never come for a case that
//     doesn't change state again. Verdict: tierNotYetDue — the clock will
//     resume and genuinely reach this tier later; resumeShift (triggered
//     separately, by the eventual resume event) is what recomputes its
//     real due instant, not this check.
//   - !state.HasBreached && tierDueAt(state, tier) is still in the future
//     — entity-service's own duration/pause math, not just its stage,
//     disagrees with the tier this wake claims was reached. This is the
//     generic backstop for every "entity-service changed the clock and
//     this engine was never told" gap, known and yet-to-be-found alike —
//     it only needs the real due instant to disagree, not a specific event
//     type to react to. Deliberately computed from StartedOn/
//     DurationSeconds/Schedule/pause totals rather than compared against
//     entity-service's own live elapsed-percentage figure: a percentage of
//     exactly 0 is genuinely ambiguous (a live, true 0% clock looks
//     identical to a missing/unpopulated field), which a CodeRabbit review
//     flagged as a real risk of suppressing a tier that should have fired
//     because the percentage silently defaulted to 0 — the direct time
//     math has no such ambiguity: tierDueAt simply fails (ok=false,
//     inconclusive, fails open) when StartedOn/DurationSeconds aren't
//     usable. Verdict: tierNotYetDue — its wake entry is rescheduled to the
//     real due instant via AddWake, so the next tick doesn't re-examine it
//     pointlessly until it's actually due.
//
// Every inconclusive outcome — a lookup error, no row found, a mismatched
// incarnation, an unusable duration/schedule — fails open (tierDue,
// logged): silently losing a genuine breach alert over an inconclusive
// double-check is worse than the occasional false positive this whole
// feature exists to reduce. e.entity is nil for every caller that hasn't
// wired one up (every existing test), which also fails open the same way,
// preserving this function's exact prior behavior for them. The returned
// clockState is the zero value whenever no live lookup happened or none was
// conclusive against this exact field — callers (sendBreachEmails, via
// sendBreachAlert) already treat an empty AssigneeEmail/TeamEmail as "not
// resolvable, skip", the same posture they have for a genuinely unassigned
// case or team.
func (e *Engine) verifyTierStillDue(ctx context.Context, caseID, clockType string, tier int, meta ClockMeta) (tierVerdict, clockState) {
	if e.entity == nil {
		return tierDue, clockState{}
	}
	state, err := e.entity.GetClockState(ctx, caseID, clockType, meta.SLAID)
	switch {
	case err != nil:
		slog.WarnContext(ctx, "slaengine: failed to verify clock state before treating this tier as reached, proceeding anyway", "caseId", caseID, "clockType", clockType, "tier", tier, "err", err)
		return tierDue, state
	case !state.Found:
		slog.WarnContext(ctx, "slaengine: entity-service has no record of this clock, proceeding anyway", "caseId", caseID, "clockType", clockType, "tier", tier)
		return tierDue, state
	case meta.SLAID != "" && isTerminalSLAStage(state.Stage) && !state.HasBreached:
		// Checked before the incarnation comparison below, deliberately --
		// but ONLY when meta.SLAID is known, which is what makes this safe:
		// GetClockState was called WITH that id (see the call above), so
		// state is guaranteed to be about the EXACT clock this wake entry
		// tracks, not an ambiguous "whichever row is most recently
		// started" guess. A severity change cancels the old clock and
		// registers a fresh one (ReviseClocks), so the SAME wake entry that
		// is "due" here can be about an incarnation entity-service has
		// already moved past -- a terminal, unbreached stage for THIS exact
		// row is unambiguous regardless of whose incarnation it belongs to,
		// so this must not be skipped by the incarnation-mismatch fail-open
		// branch just below. Confirmed as a real production false alert: a
		// clock cancelled at 59% (severity changed) still sent a 75% breach
		// Chat alert, because the old branch ordering let the incarnation
		// mismatch win and fail open before this check ever ran.
		//
		// A CodeRabbit review on that fix caught the gap this guard closes:
		// without requiring meta.SLAID, this branch would also fire for a
		// clock whose SLAID isn't known yet (never registered with one, or
		// a case this engine hasn't reconciled since this field shipped) --
		// GetClockState then falls back to its own ambiguous default, and
		// entity-service genuinely does let two policies both have an open
		// clock on the same target at once (confirmed live, not
		// theoretical). A terminal SIBLING policy's row could then wrongly
		// finalize a DIFFERENT, still genuinely due policy's tier,
		// permanently losing that alert. Requiring meta.SLAID here means an
		// empty-SLAID clock falls through to the incarnation check next,
		// exactly reproducing this function's behavior from before this
		// whole SLAID mechanism existed -- a real regression risk closed,
		// not just a documented one.
		slog.InfoContext(ctx, "slaengine: clock already resolved in entity-service's own record with no breach, this tier was not genuinely reached", "caseId", caseID, "clockType", clockType, "tier", tier, "stage", state.Stage)
		return tierResolved, state
	case !isSameClockIncarnation(state.StartedOn, meta.StartedAt):
		slog.WarnContext(ctx, "slaengine: entity-service is tracking a different clock incarnation than this wake entry, proceeding anyway", "caseId", caseID, "clockType", clockType, "tier", tier)
		return tierDue, state
	case isTerminalSLAStage(state.Stage) && !state.HasBreached:
		// Reached only when meta.SLAID was empty (the branch above requires
		// it) and the row turned out to be the SAME incarnation anyway --
		// the ordinary case when there's genuinely only one policy backing
		// this target, which is still the common case. Safe for the
		// identical reason the original, pre-SLAID version of this check
		// was safe: incarnation match already confirmed above.
		slog.InfoContext(ctx, "slaengine: clock already resolved in entity-service's own record with no breach, this tier was not genuinely reached", "caseId", caseID, "clockType", clockType, "tier", tier, "stage", state.Stage)
		return tierResolved, state
	case state.IsPaused && !state.HasBreached:
		slog.WarnContext(ctx, "slaengine: entity-service shows this clock currently paused but this engine's own redis copy did not know, correcting it — this tier was not genuinely reached", "caseId", caseID, "clockType", clockType, "tier", tier)
		e.setPaused(ctx, caseID, clockType, true, meta.SLAID)
		return tierNotYetDue, state
	case state.HasBreached:
		return tierDue, state
	}
	dueAt, ok := tierDueAt(state, tier, resolutionAvoidsWeekend(clockType, meta.Priority))
	if !ok || !e.clock().Before(dueAt) {
		return tierDue, state
	}
	slog.WarnContext(ctx, "slaengine: entity-service's own clock duration/pause timing puts this tier's real due instant still in the future, this engine's own wake schedule was stale — this tier was not genuinely reached, rescheduling", "caseId", caseID, "clockType", clockType, "tier", tier, "dueAt", dueAt)
	if meta.SLAID == "" {
		// Without an SLAID the lookup above returned whichever policy's row
		// started most recently, which may be a sibling's. Rebuilding every
		// pending tier from that row could move this clock's later alerts to
		// the sibling's schedule, so leave the wake entries as they are; the
		// tier stays due and is checked again once reconciliation has
		// recorded the clock's own SLAID.
		slog.InfoContext(ctx, "slaengine: not realigning wake entries from an unqualified clock lookup, the tracked clock's SLAID is not known yet", "caseId", caseID, "clockType", clockType, "tier", tier)
		return tierNotYetDue, state
	}
	e.realignWakes(ctx, caseID, clockType, meta, state)
	return tierNotYetDue, state
}

// realignWakes rewrites every still-pending wake entry of one clock to the
// due instant entity-service's own state gives it (tierDueAt) and records
// that state's pause total as the clock's shifted-pause baseline, in one
// baseline-claimed write (SetWakeAbsolute, the call resumeShiftBusinessDays
// makes). verifyTierStillDue calls it once a due wake turns out to be early.
//
// It replaces a plain AddWake of the one early tier. That left the baseline
// where it was while the new score already carried the whole pause total
// entity-service reported, so the next resume -- diffing the then-current
// total against the stale baseline (resumeShift) -- pushed the tier forward
// by a pause segment its score already included. A real production case: a
// 24x7 workaround clock whose 50% wake was realigned this way and resumed
// once more alerted about nine and a half hours late, and its 75% wake
// ended up past the instant the workaround was provided, so it never fired.
// Writing the baseline with the scores keeps resumeShift's diff to the
// segments this write has not seen, and bringing the other pending tiers
// along (SetWakeAbsolute touches only members still in the index, so an
// alerted-and-removed tier is never resurrected) leaves the whole clock
// agreeing with entity-service rather than one tier of it.
//
// The baseline is claimed against meta.ShiftedPauseSeconds, read at the
// start of this tick: a resume that moved it in between shifted every
// pending member itself, this write is then skipped, and the next tick
// re-examines the still-due member against the then-current state. The claim
// also carries meta.StartedAt, so a clock replaced since this tick read it
// (its wake members keep their names) is never overwritten, and it is refused
// while a resume's baseline move still awaits its wake-index shift
// (errClockBusy): that baseline already counts a pause the scores do not.
// Either way the member stays due and the next tick tries again. For a
// 'WSO2 Business days' clock the baseline is the business pause, the unit
// resumeShiftBusinessDays and reconcileClock record and read back.
func (e *Engine) realignWakes(ctx context.Context, caseID, clockType string, meta ClockMeta, state clockState) {
	rollWeekend := resolutionAvoidsWeekend(clockType, meta.Priority)
	wakes := make(map[int]time.Time, len(tierSequence))
	for _, t := range tierSequence {
		if t <= meta.AlertedTier {
			continue
		}
		at, ok := tierDueAt(state, t, rollWeekend)
		if !ok {
			return
		}
		wakes[t] = at
	}
	baseline := state.PauseDurationSeconds
	if state.Schedule == slaScheduleWSO2BusinessDays {
		baseline = state.BusinessPauseDurationSeconds
	}
	if err := e.store.SetWakeAbsolute(ctx, caseID, clockType, wakes, meta.ShiftedPauseSeconds, baseline, meta.StartedAt); err != nil {
		if errors.Is(err, errBaselineMoved) {
			slog.InfoContext(ctx, "slaengine: another write moved this clock's baseline since this tick read it, leaving its wake entries for the next tick to realign", "caseId", caseID, "clockType", clockType)
			return
		}
		if errors.Is(err, errClockBusy) {
			slog.InfoContext(ctx, "slaengine: a resume is mid-shift on this clock, leaving its wake entries for the next tick to realign", "caseId", caseID, "clockType", clockType)
			return
		}
		slog.ErrorContext(ctx, "slaengine: failed to realign a not-yet-due clock's wake entries to their real due instants", "caseId", caseID, "clockType", clockType, "err", err)
	}
}

// tierDueAt computes the real instant entity-service's own clock state says
// this tier is due — StartedOn plus tier's own fraction of the real policy
// duration, plus the clock's completed pause total, using the same
// business-day-aware math (dueInstant/tierFraction) RegisterClocks/
// resumeShiftBusinessDays already use to schedule and reschedule wake
// entries. ok is false (inconclusive) when StartedOn or DurationSeconds
// aren't usable — verifyTierStillDue's caller treats that as fail-open, same
// as a lookup error. By the time this runs, state.IsPaused is already known
// false (verifyTierStillDue's own ordering returns tierNotYetDue on that
// branch first), so only the clock's own completed pause segments
// (PauseDurationSeconds/BusinessPauseDurationSeconds) ever apply here — no
// open pause segment to fold in.
//
// rollWeekend must be what registration used (resolutionAvoidsWeekend): a
// flat MEDIUM resolution clock registers its tiers over a span rolled off a
// weekend (dueAtAndTierDuration), and the due instant computed here has to
// start from the same span or it realigns a wake to a different instant than
// the one it was scheduled for.
func tierDueAt(state clockState, tier int, rollWeekend bool) (time.Time, bool) {
	if state.StartedOn == nil || state.DurationSeconds <= 0 {
		return time.Time{}, false
	}
	duration := time.Duration(state.DurationSeconds) * time.Second
	_, tierDuration := dueAtAndTierDuration(*state.StartedOn, duration, state.Schedule, rollWeekend)
	if state.Schedule == slaScheduleWSO2BusinessDays {
		pause := time.Duration(state.BusinessPauseDurationSeconds) * time.Second
		return businessdays.AddBusinessDuration(*state.StartedOn, tierFraction(tierDuration, tier)+pause), true
	}
	pause := time.Duration(state.PauseDurationSeconds) * time.Second
	return state.StartedOn.Add(tierFraction(tierDuration, tier) + pause), true
}

// processDueMemberFallback handles one due wake-index member when this
// engine's own Redis-held clock metadata is unreachable even after
// withRedisRetry's bounded retries.
//
// This no longer sends a degraded alert of its own. An earlier version asked
// entity-service directly for the clock's live state and sent from that --
// but recording that a degraded send happened (AdvanceAlertedTier,
// RemoveWake) needs exactly the same Redis commands that just failed and
// triggered this fallback in the first place, so a Redis outage spanning
// more than one tick could send the same degraded alert again on every tick
// it stayed down, and a recovered normal Tick could then claim the tier
// fresh and send yet again -- two real, code-review-found duplicate-alert
// shapes from one design. Comparing a live percentage against a single wake
// member's own tier (an earlier fix attempt) only closed one of the two: it
// could still silently drop a tier that was due by schedule but not yet
// reflected in entity-service's own live percentage, and the underlying
// double-send risk from an outage spanning several ticks remained.
//
// Instead: log the degraded state and leave the member in the wake index
// untouched. The next tick re-examines it through the normal,
// Redis-backed processDueMember path (ClaimTier's own idempotency), which
// sends exactly once, as soon as Redis recovers. A Redis outage therefore
// delays a breach alert rather than ever risking a duplicate or a lost
// one -- the safer failure mode for a notification.
func (e *Engine) processDueMemberFallback(ctx context.Context, caseID, clockType, member string) error {
	slog.WarnContext(ctx, "slaengine: redis unavailable for a due wake member, deferring to the next tick once it recovers", "caseId", caseID, "clockType", clockType, "member", member)
	return nil
}

// alertTier publishes events.TypeSLATierReached and sends the Google Chat
// breach card for one newly-crossed tier — only ever called after
// processDueMember has already won that tier's Redis claim AND
// verifyTierStillDue has already confirmed entity-service agrees this tier
// is genuinely due, so this function itself needs no additional idempotency
// or staleness check of its own; state is that check's own already-resolved
// clockState, passed through rather than looked up a second time. The Kafka
// publish failing is a real, retried error (processDueMember releases the
// claim and leaves the wake entry for the next tick); a Chat-send failure
// is logged only and never propagated — see sendBreachAlert's own doc
// comment for why, same explicit product decision the removed poll design
// already made for this exact split.
func (e *Engine) alertTier(ctx context.Context, meta ClockMeta, caseID, clockType string, tier int, state clockState) error {
	envelope := events.Envelope{Type: events.TypeSLATierReached, EntityID: caseID}
	payload, err := json.Marshal(events.SLATierReachedPayload{CaseID: caseID, ClockType: clockType, Tier: tierLabel(tier)})
	if err != nil {
		return fmt.Errorf("encode sla.tier_reached payload: %w", err)
	}
	envelope.Payload = payload
	body, err := json.Marshal(envelope)
	if err != nil {
		return fmt.Errorf("encode sla.tier_reached envelope: %w", err)
	}
	if err := e.pub.Publish(ctx, []byte(caseID), body); err != nil {
		return fmt.Errorf("publish sla.tier_reached: %w", err)
	}

	e.sendBreachAlert(ctx, meta, caseID, clockType, tier, state)
	return nil
}

// sendBreachAlert builds and sends the Google Chat breach card for one tier
// crossing, once per resolved Chat audience — team/standing-audience
// routing (chataudience.Resolve), same as the design this replaces.
// isEvaluationAccount/onboardingStatus now come from state.IsEvaluationAccount/
// state.ProjectOnboardingStatus — the same GetClockState call already made
// for the stale-alert check below, which entity-service now also resolves
// these two on (see that call's own doc comment). They used to be
// hardcoded false/"" here: case.created stopped carrying either fact (see
// events.CaseCreatedPayload's own doc comment — a since-reverted feature
// briefly needed them), and this call site was never updated to source
// them another way until entity-service's GetClockState grew them, the
// same way it already carried TeamLeadName for this identical reason. A
// real, reported gap this closes: an onboarding-stage case's SLA breach
// Chat alert never reached the Onboarding space at all, regardless of the
// project's real onboarding_status, while the frustration-detection alert
// (dispatch.checkFrustration, which gets these facts straight off its own
// event payload) always had. Resolve's own "Incident Monitor" fallback is
// retargeted to chataudience.SLADefault right before sending (see that
// constant's own doc comment) — a different webhook into the same Chat
// space, not a different space; this retargeting never applies to the
// Onboarding/Evaluation audiences — Onboarding is added on top of the
// team/Incident Monitor fallback rather than replacing it, and Evaluation
// is returned exclusively (see chataudience.Resolve's own doc comment for
// both).
//
// A failed send to one audience is logged (naming that Chat space) and NOT
// retried — same explicit product decision, and same reasoning, as the
// removed poll design's own sendBreachAlert: retrying here would mean
// re-claiming the tier (processDueMember's own ClaimTier is the only thing
// stopping a retry), and a single persistently broken Chat space would
// otherwise turn into an unbounded stream of duplicate alerts to every
// OTHER space that worked fine, repeating every tick, forever.
//
// state is verifyTierStillDue's own already-resolved clockState (called by
// processDueMember before alertTier ever gets here) — never looked up a
// second time. Its zero value (e.entity == nil, or a lookup that wasn't
// conclusive) simply means AssigneeEmail/TeamEmail/TeamLeadName are empty,
// which sendBreachEmails already treats as "not resolvable, skip" — the
// same posture it has for a genuinely unassigned case or team.
//
// When e.slaEmailSendingEnabled is false (SLA_EMAIL_SENDING_ENABLED=false)
// this returns immediately, before any Chat send. Only the send is skipped:
// processDueMember has already claimed the tier, published sla.tier_reached
// and logged "sla tier reached" before calling here (verifyTierStillDue
// already confirmed this tier is genuinely due), and still advances the
// alerted-tier cursor and removes the wake entry afterwards. So a gated-off
// tier is deliberately treated as alerted, which means re-enabling the flag
// does not flood Chat with a backlog of stale breach cards for tiers that
// were crossed while it was off.
func (e *Engine) sendBreachAlert(ctx context.Context, meta ClockMeta, caseID, clockType string, tier int, state clockState) {
	if !e.slaEmailSendingEnabled {
		slog.InfoContext(ctx, "slaengine: SLA_EMAIL_SENDING_ENABLED=false, skipping sla breach chat alert", "caseId", caseID, "clockType", clockType, "tier", tier)
		return
	}

	if meta.CaseType == CaseTypeIncident {
		if !e.incidentSLAAlerts {
			// A clock registered while the switch was on: skipped the same
			// way as a gated-off case tier above, so it counts as alerted and
			// turning the switch on later does not replay it.
			slog.InfoContext(ctx, "slaengine: INCIDENT_SLA_ALERTS_ENABLED=false, skipping incident sla alert", "incidentId", caseID, "clockType", clockType, "tier", tier)
			return
		}
		e.sendIncidentBreachAlert(ctx, meta, caseID, clockType, tier, state)
		return
	}

	// Service requests breach their SLA against the account's default CRE
	// team, not whichever team (often a different SRE group) is actually
	// working the SR -- a real, reported false-signal problem. Rather than
	// try to fix the routing, product direction was to drop the alert
	// entirely for this one case type: an SR's SLA state is still fully
	// visible in the portal UI (entity-service's sla/clock-state tables are
	// unaffected by this), it just no longer pages a Chat space or inbox.
	// The tier is still claimed/advanced and sla.tier_reached still
	// publishes (processDueMember does both before this function is ever
	// reached) -- only the Chat card and the two breach emails are skipped.
	if meta.CaseType == "SERVICE_REQUEST" {
		slog.InfoContext(ctx, "slaengine: service request SLA breach, UI-only, skipping chat and email alert", "caseId", caseID, "clockType", clockType, "tier", tier)
		return
	}

	// A migration engagement's only notification channel is frustration
	// detection (dispatch.checkFrustration, routed to both the case's own
	// team and the Migration audience) — by explicit product direction, an
	// SLA breach on one must not also page the case's team Chat space/inbox
	// the normal way. This can only ever fire in practice because
	// entity-service's clock re-evaluation (ReviseCaseClocks/
	// ApplyCaseStateEffects) has no case_type gate the way clock
	// REGISTRATION at creation does — a case can be created as type "case",
	// get a clock registered, and later transfer to a migration engagement
	// without that clock ever being cancelled. The tier is still claimed/
	// advanced and sla.tier_reached still publishes, same as the
	// SERVICE_REQUEST skip above — only the Chat card and the two breach
	// emails are suppressed.
	if meta.CaseType == "ENGAGEMENT" && strings.EqualFold(meta.EngagementType, "migration") {
		slog.InfoContext(ctx, "slaengine: migration engagement SLA breach, frustration-detection-only, skipping chat and email alert", "caseId", caseID, "clockType", clockType, "tier", tier)
		return
	}

	caseNumber := meta.CaseNumber
	if caseNumber == "" {
		caseNumber = caseID
	}
	var openedAt string
	if !meta.StartedAt.IsZero() {
		openedAt = meta.StartedAt.UTC().Format("2006-01-02 15:04:05") + " (UTC)"
	}

	audiences := chataudience.Resolve(meta.Team, state.IsEvaluationAccount, state.ProjectOnboardingStatus, e.clock(), e.chat.HasAudienceSpace)
	caseLink := e.links.CSMLink(caseID)
	for _, audience := range audiences {
		// The Incident Monitor fallback posts through its own dedicated
		// webhook (chataudience.SLADefault), not the shared space's
		// Incident Monitor webhook -- see that constant's own doc comment.
		// Every other audience (a real team's own space, Evaluation,
		// Onboarding, Americas) is sent exactly as Resolve returned it.
		sendAudience := audience
		if sendAudience == chataudience.IncidentMonitor {
			sendAudience = chataudience.SLADefault
		}
		if err := e.chat.SendSLABreachAlert(ctx, sendAudience, clockType, tierLabel(tier), caseNumber, meta.WSO2CaseID, meta.CaseTitle, meta.CaseType, meta.Product, meta.Team, state.TeamLeadName, meta.Priority, meta.State, openedAt, caseLink); err != nil {
			slog.ErrorContext(ctx, "slaengine: failed to send sla breach alert to chat space, not retrying",
				"caseId", caseID, "clockType", clockType, "tier", tier, "chatSpace", sendAudience,
				"err", apierror.StatusSummary(err))
		}
	}

	// isAmericas reuses the same resolved audiences Resolve just computed
	// above rather than re-deriving "is it the overnight coverage window"
	// from e.clock() a second time -- see sendBreachEmails' own doc comment
	// for what this gates.
	isAmericas := slices.Contains(audiences, chataudience.Americas)
	e.sendBreachEmails(ctx, meta, caseID, clockType, tier, caseNumber, openedAt, caseLink, state, isAmericas)

	// ABT case alert cards: logged and not retried like the audiences above,
	// queued after the breach emails and posted off the tick, so a slow ABT
	// space holds up neither them nor a later member's (abtSLAJob).
	if e.abtPosts != nil && !abtalerts.NotACase(meta.CaseType) {
		kind, securityReport := abtSLAKind(meta.CaseType)
		// The lookup's ABT when it answered, else the registered team
		// (abtSLATeam); the shared card above keeps meta.Team.
		abtTeam, noABT := abtSLATeam(meta, state)
		card := notifications.ABTSLAAlert(clockType, tierLabel(tier), securityReport, meta.Priority,
			abtTeam, meta.Product, caseNumber, meta.WSO2CaseID, meta.CaseTitle, caseLink)
		abtAudiences := e.abtAlerts.Match(abtalerts.Alert{
			Team: abtTeam, NoABT: noABT, Kind: kind, Severity: meta.Priority, SLALevel: tier,
		})
		if len(abtAudiences) > 0 {
			e.enqueueABTSLACards(ctx, abtSLAJob{
				caseID: caseID, clockType: clockType, tier: tier, audiences: abtAudiences, card: card,
			})
		}
	}
}

// sendIncidentBreachAlert is sendBreachAlert for an incident's clock, the way
// a case's reaches its CRE team: the incident's current assignment group is
// resolved to its team -- an SME team entity-service names (an escalation to
// SME), else its SRE team(s) (incidentSLATeams -- the SRE ladder's own
// group->team mapping, so a default group is every teamless team) -- and each
// team's own team.chat_webhook_url (its incident SLA space) gets the card and
// its team.group_email the team email, beside the assignee's. A team with no
// space gets no card; there is no shared fallback room, no Americas or
// onboarding copy (CRE coverage), and never a call. A failed send to one
// space is logged and not retried, as for a case.
func (e *Engine) sendIncidentBreachAlert(ctx context.Context, meta ClockMeta, incidentID, clockType string, tier int, state clockState) {
	number := meta.CaseNumber
	if number == "" {
		number = incidentID
	}
	var openedAt string
	if !meta.StartedAt.IsZero() {
		openedAt = meta.StartedAt.UTC().Format("2006-01-02 15:04:05") + " (UTC)"
	}
	link := e.links.IncidentLink(incidentID)

	// The group as it is now, so a reassigned incident alerts its new
	// group's team(s). An empty name keeps the registration-time group on
	// purpose, whichever of the two it means: an entity-service that
	// predates the field, or an incident with no group right now. Either
	// way the last owning SRE team is still alerted, rather than nobody.
	if state.AssignmentGroupName != "" {
		meta.Team = state.AssignmentGroupName
	}

	// The current group's own team: an SME team entity-service names for it
	// (escalated to an SME team), else the SRE team(s) the ladder maps the
	// group to. Whichever team holds the incident now gets the alert.
	var teams []string
	if key := strings.ToLower(strings.TrimSpace(state.AssignmentGroupTeamKey)); key != "" {
		teams = []string{key}
	} else if e.incidentSLATeams != nil {
		teams = e.incidentSLATeams(meta.Team)
	}
	var audiences, teamEmails []string
	for _, team := range teams {
		if audience := notifications.IncidentSLAAudience(team); e.chat.HasAudienceSpace(audience) && !slices.Contains(audiences, audience) {
			audiences = append(audiences, audience)
		}
		if email, ok := e.teamGroupEmail(team); ok {
			teamEmails = append(teamEmails, email)
		}
	}
	if len(audiences) == 0 {
		slog.InfoContext(ctx, "slaengine: incident's SRE team has no incident SLA chat space, no chat alert", "incidentId", incidentID, "clockType", clockType, "tier", tier, "assignmentGroup", meta.Team, "sreTeams", teams)
	}
	alert := notifications.IncidentSLAAlert{
		ClockType:       clockType,
		Tier:            tierLabel(tier),
		Number:          number,
		Title:           meta.CaseTitle,
		AssignmentGroup: meta.Team,
		Priority:        meta.Priority,
		Service:         meta.Product,
		OpenedAt:        openedAt,
		IncidentLink:    link,
	}
	for _, audience := range audiences {
		if err := e.chat.SendIncidentSLAAlert(ctx, audience, alert); err != nil {
			// Status code or error type only, never err's text: a Chat error
			// body can echo the submitted card (title, group) back.
			var apiErr *apierror.Error
			if errors.As(err, &apiErr) {
				slog.ErrorContext(ctx, "slaengine: failed to send incident sla alert to chat space, not retrying", "incidentId", incidentID, "clockType", clockType, "tier", tier, "chatSpace", audience, "statusCode", apiErr.StatusCode)
			} else {
				slog.ErrorContext(ctx, "slaengine: failed to send incident sla alert to chat space, not retrying", "incidentId", incidentID, "clockType", clockType, "tier", tier, "chatSpace", audience, "errType", fmt.Sprintf("%T", err))
			}
		}
	}

	// GetClockState's TeamEmail/TeamLeadName are the account CRE team's; an
	// incident's team email goes to its SRE team(s) instead, with no lead.
	state.TeamEmail, state.TeamLeadName = "", ""
	state.incidentTeamEmails = teamEmails
	e.sendBreachEmails(ctx, meta, incidentID, clockType, tier, number, openedAt, link, state, false)
}

// sendBreachEmails sends the same tier crossing sendBreachAlert just posted
// to Chat as two or three separate emails — one to the case's assigned
// engineer, one to the case's team email group(s), and, when isAmericas is
// true, one more to the fixed slaBreachAmericasTeamKey team (see that
// constant's own doc comment) — on top of (not instead of) the Chat alert. A
// no-op when e.email is nil (no SLA breach email reaction configured for
// this deployment). Any recipient is skipped silently (logged at INFO, not
// WARN/ERROR) when there's no address to send to for it (state.AssigneeEmail
// empty, or slaBreachAmericasTeamKey not yet resolved in teamGroupEmails).
// The team email is the exception: with no CRE team inbox (no ABT, or an ABT
// with no group_email) it goes to the CRE head instead -- see the call site. The "team" email's own "to" list can carry two addresses, not
// one — see its call site's own doc comment just below for why. isAmericas
// is the SAME Resolve-computed decision sendBreachAlert's own Chat card used
// to decide whether this breach posts to the chataudience.Americas Chat
// audience (team.key's "Americas" Chat-audience *name* and
// slaBreachAmericasTeamKey's team.key *value* are two independent
// configuration points, happening to share a real-world team today but not
// tied to each other).
//
// Unlike sendBreachAlert's own per-audience Chat sends, there is no
// separate Redis claim guarding this against a duplicate send: the one
// thing that could cause sendBreachAlert to run twice for the same tier
// crossing is a retried Tick, and that only happens when e.pub.Publish
// failed earlier in processDueMember's own call chain -- strictly BEFORE
// sendBreachAlert is ever reached (see that method's own call site) -- so a
// retry that reaches here at all is, by construction, the first and only
// attempt for this tier's own incarnation. A send failure here is logged
// and not retried, the same explicit "don't retry a Chat/email failure"
// decision and reasoning sendBreachAlert's own doc comment gives for Chat:
// retrying would need re-claiming the tier, and a single persistently
// broken mailbox must not turn into an unbounded resend loop on every
// later tick.
//
// recipientRole ("assignee"/"team") is logged on every outcome so a skip or
// failure is attributable to one recipient or the other, not just this
// case/clockType/tier.
func (e *Engine) sendBreachEmails(ctx context.Context, meta ClockMeta, caseID, clockType string, tier int, caseNumber, openedAt, caseLink string, state clockState, isAmericas bool) {
	if e.email == nil {
		return
	}

	data := notifications.SLABreachEmailData{
		ClockType:    clockType,
		Tier:         tierLabel(tier),
		Severity:     meta.Priority,
		CaseNumber:   caseNumber,
		WSO2CaseID:   meta.WSO2CaseID,
		CaseTitle:    meta.CaseTitle,
		CaseType:     meta.CaseType,
		Product:      meta.Product,
		Team:         meta.Team,
		TeamLeadName: state.TeamLeadName,
		State:        meta.State,
		OpenedAt:     openedAt,
		CaseLink:     caseLink,
		Incident:     meta.CaseType == CaseTypeIncident,
	}
	if data.Incident {
		// "Incident ID" already says what it is; a "Type : INCIDENT" row adds nothing.
		data.CaseType = ""
	}
	subject := notifications.SLABreachEmailSubject(clockType, data.Tier, meta.Priority, caseNumber, meta.WSO2CaseID)

	// unresolvedLabel, when non-empty, names who this recipient WOULD have
	// been (e.g. the team name) even though reals is empty -- production has
	// nowhere to send regardless, but a debug deployment can still show it:
	// sent to the configured debug recipients, with the body's "Sent to"
	// line naming unresolvedLabel directly, so testing whether team routing
	// itself resolved correctly doesn't depend on this environment also
	// having that team's group_email configured. Assignee passes "" here --
	// an unassigned case has no name worth surfacing this way.
	//
	// reals can carry more than one address -- the "team" recipient below
	// sends to BOTH the case's real CRE team and, for an onboarding-stage
	// case, the Customer Onboarding team as well, in one email's "to" list,
	// rather than picking one in place of the other.
	send := func(recipientRole string, reals []string, unresolvedLabel string, render func(intendedFor string) string) {
		if len(reals) == 0 {
			if !e.emailDebugMode || unresolvedLabel == "" {
				slog.InfoContext(ctx, "slaengine: sla breach email recipient not resolved, skipping", "caseId", caseID, "clockType", clockType, "tier", tier, "recipient", recipientRole)
				return
			}
			if len(e.emailDebugRecipients) == 0 {
				slog.WarnContext(ctx, "slaengine: EMAIL_DEBUG_MODE=true but EMAIL_DEBUG_RECIPIENTS is empty; not sending breach email",
					"caseId", caseID, "clockType", clockType, "tier", tier, "recipient", recipientRole)
				return
			}
			body := render(unresolvedLabel + " (no email on file)")
			if err := e.email.SendEmail(ctx, e.emailDebugRecipients, nil, nil, nil, subject, body, nil); err != nil {
				slog.ErrorContext(ctx, "slaengine: failed to send sla breach email", "caseId", caseID, "clockType", clockType, "tier", tier, "recipient", recipientRole, "err", err)
				return
			}
			slog.InfoContext(ctx, "slaengine: sla breach email sent", "caseId", caseID, "clockType", clockType, "tier", tier, "recipient", recipientRole, "unresolvedLabel", unresolvedLabel)
			return
		}
		to := reals
		var intendedFor string
		if e.emailDebugMode {
			if len(e.emailDebugRecipients) == 0 {
				slog.WarnContext(ctx, "slaengine: EMAIL_DEBUG_MODE=true but EMAIL_DEBUG_RECIPIENTS is empty; not sending breach email",
					"caseId", caseID, "clockType", clockType, "tier", tier, "recipient", recipientRole)
				return
			}
			intendedFor = strings.Join(reals, ", ")
			to = e.emailDebugRecipients
		}
		body := render(intendedFor)
		if err := e.email.SendEmail(ctx, to, nil, nil, nil, subject, body, nil); err != nil {
			slog.ErrorContext(ctx, "slaengine: failed to send sla breach email", "caseId", caseID, "clockType", clockType, "tier", tier, "recipient", recipientRole, "err", err)
			return
		}
		slog.InfoContext(ctx, "slaengine: sla breach email sent", "caseId", caseID, "clockType", clockType, "tier", tier, "recipient", recipientRole)
	}

	assigneeEmails := nonEmptyUnique(state.AssigneeEmail)
	send("assignee", assigneeEmails, "", func(intendedFor string) string {
		d := data
		d.IntendedFor = intendedFor
		return notifications.RenderSLABreachAssigneeEmail(state.AssigneeName, d)
	})
	// TeamEmail is always the case's real CRE team, never swapped for the
	// onboarding team (see entity-service's own GetClockState doc comment)
	// -- OnboardingTeamEmail is a genuinely additional address, present
	// only when the project is onboarding, so an onboarding-stage case's
	// breach email reaches both inboxes rather than losing the CRE team's
	// one. TeamLeadName/meta.Team (the greeting and displayed team name)
	// stay the CRE team's own throughout -- the email never claims the
	// onboarding team's lead leads the team actually working the case (a
	// CodeRabbit-caught gap in an earlier version of this fix).
	//
	teamEmails := nonEmptyUnique(state.TeamEmail, state.OnboardingTeamEmail)
	if meta.CaseType == CaseTypeIncident {
		// Its SRE team(s)' group emails (sendIncidentBreachAlert), never the
		// account CRE or onboarding team's.
		teamEmails = nonEmptyUnique(state.incidentTeamEmails...)
	}
	teamRole, teamLabel, teamData := "team", meta.Team, data
	// No CRE team inbox: the account has no ABT, or its ABT has no
	// group_email. Cases only -- an incident blanks TeamEmail on purpose,
	// its team email going to its SRE team(s) above. Without a stand-in only the assignee (if any) heard about
	// the at-risk/breached SLA, so the CRE head gets the team email instead
	// (alongside the onboarding team, when there is one). Only when
	// entity-service actually answered (Found): a failed or empty lookup
	// says nothing about the team, and treating it as "no ABT" would mail
	// the head for every case during an entity-service outage.
	if meta.CaseType != CaseTypeIncident && state.Found && state.TeamEmail == "" {
		teamRole = "cre_head"
		teamEmails = nonEmptyUnique(append(teamEmails, e.creHeadEmails(ctx, caseID, clockType, tier)...)...)
		if meta.Team == "" {
			teamLabel = "CRE head"
			teamData.Team = noABTTeamLabel
		}
	}
	send(teamRole, teamEmails, teamLabel, func(intendedFor string) string {
		d := teamData
		d.IntendedFor = intendedFor
		return notifications.RenderSLABreachTeamEmail(state.TeamLeadName, d)
	})

	// A separate, third email to the fixed Americas team — only during the
	// overnight coverage window (isAmericas). A case whose own team IS the
	// Americas team is deliberately left out of reals (not just skipped)
	// rather than sent an identical second copy; unresolved in
	// teamGroupEmails still goes through send so, under EMAIL_DEBUG_MODE, a
	// missing configuration is as visible as the assignee/team recipients'
	// own unresolved cases are.
	if isAmericas {
		var americasEmails []string
		if americasEmail, ok := e.teamGroupEmail(slaBreachAmericasTeamKey); ok && !slices.Contains(teamEmails, americasEmail) {
			americasEmails = []string{americasEmail}
		}
		send("americas", americasEmails, slaBreachAmericasTeamKey, func(intendedFor string) string {
			d := data
			d.IntendedFor = intendedFor
			return notifications.RenderSLABreachTeamEmail(state.TeamLeadName, d)
		})
	}
}

// nonEmptyUnique returns values with blanks dropped and duplicates removed,
// order preserved -- shared by sendBreachEmails' two recipient lists.
func nonEmptyUnique(values ...string) []string {
	var out []string
	seen := make(map[string]bool, len(values))
	for _, v := range values {
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

// entityActiveClocksClient abstracts EntityClient.GetActiveCSMSLAClocks for
// testability.
type entityActiveClocksClient interface {
	GetActiveCSMSLAClocks(ctx context.Context) ([]activeSLAClock, error)
}

// Reconcile rebuilds this engine's entire Redis-held state from
// entity-service's own durable record (GET /sla-status) — the one
// thing Redis itself has no durability for (see redis.go's own package doc
// comment: every clock's state lives in Redis, nowhere else). This used to
// scope to source=csm, entity-service's own in-process clocks, filtering out
// a separate, continuously-running external sync job's own rows to avoid
// treating them as this engine's own -- that job stopped writing SLA rows at
// cutover, so there is no longer anything to filter: every active "sla" row
// is this engine's own, including one still carrying its original, pre-
// cutover timing, which gets picked up and continued exactly as-is (see
// entity-service's own CLAUDE.md, "CSM-native SLA clock engine"). Entity-
// service already writes the matching "sla" row synchronously, in the
// same request, for every lifecycle event this engine also reacts to -- so
// if this engine's own Redis instance is ever flushed or replaced, this is what lets
// it resume tracking every still-open case's clocks from that record instead
// of silently losing them all with no way to recover, which is the normal,
// silent outcome without this.
//
// Intended to run once, at process startup, before RunTicker starts (see
// cmd/server/main.go) — not a recurring poll, and not gated on "only run if
// Redis looks empty": calling it against a Redis instance that already holds
// everything correctly is a safe, cheap no-op in effect, since every write
// it makes (SetClock/AddWake/AdvanceAlertedTier) is already idempotent (see
// each one's own doc comment in redis.go). As a side effect, this also
// closes RegisterClocks' own documented "no backfill" gap for any case that
// already had an entity-service "sla" row before this engine's Redis ever
// saw it — not its primary purpose, but a natural consequence of rebuilding
// from the same durable source.
//
// A fetch failure is logged and returned (so main.go can decide whether to
// still start RunTicker) rather than treated as fatal — same "nice-to-have
// engine, not core delivery" posture as GetDurationPolicy's own startup
// call. A per-clock write failure is logged and the reconciliation
// continues with the next clock — one bad row must not abandon every other
// case's recovery.
func (e *Engine) Reconcile(ctx context.Context, client entityActiveClocksClient) error {
	clocks, err := client.GetActiveCSMSLAClocks(ctx)
	if err != nil {
		return fmt.Errorf("slaengine: reconcile: fetch active clocks: %w", err)
	}

	now := time.Now()
	for _, c := range clocks {
		e.reconcileClock(ctx, c, now)
	}
	slog.InfoContext(ctx, "slaengine: reconciled sla clocks from entity-service", "count", len(clocks))
	return nil
}

// slaRecalculationRepairTimeout bounds RecalculateFromEntity's own repair
// pass -- a second, independent context from whatever budget the caller
// gave the main pass (see that method's own doc comment on why a shared,
// possibly-already-exhausted context is the exact failure mode the repair
// pass exists to avoid retrying under). Short relative to the main pass's
// own budget: by the time a repair pass runs, the clock list it's working
// from is already just the handful that failed the first time, not the
// full active-clock set.
const slaRecalculationRepairTimeout = 2 * time.Minute

// slaRecalculationProgressLogTargetLines/slaRecalculationProgressLogMinInterval
// decide how often RecalculateFromEntity's main pass logs its own progress --
// scaled to the total clock count rather than a flat interval, so a small
// staging set (a few hundred clocks) and a large production one (checked
// live at over 100,000) both get a reasonable number of log lines: a flat
// "every 50" would be one line per clock for the former and tens of
// thousands of lines for the latter. recalculationProgressLogInterval
// targets roughly slaRecalculationProgressLogTargetLines lines for the
// whole pass, never closer together than slaRecalculationProgressLogMinInterval
// (so a tiny active-clock set doesn't log on every single clock).
const (
	slaRecalculationProgressLogTargetLines = 20
	slaRecalculationProgressLogMinInterval = 50
)

// recalculationProgressLogInterval returns how many clocks apart
// recalculateFromEntityPass's own progress log lines should be, for a pass
// over total clocks total. See slaRecalculationProgressLogTargetLines' own
// doc comment for the reasoning.
func recalculationProgressLogInterval(total int) int {
	interval := total / slaRecalculationProgressLogTargetLines
	if interval < slaRecalculationProgressLogMinInterval {
		return slaRecalculationProgressLogMinInterval
	}
	return interval
}

// RecalculateFromEntity is the CSM portal's "Recalculate SLA" admin action
// (TypeSLARecalculationRequested) -- called from
// Dispatcher.handleSLARecalculationRequested, in its own detached goroutine,
// never on that handler's own consumer goroutine (a full reconciliation
// pages through every currently-active clock and must not hold up ordinary
// event processing).
//
// Deliberately never wipes Redis up front any more (an earlier version did,
// via Store.WipeAll) -- a blanket wipe-then-rebuild has a real correctness
// gap: between the wipe and the moment a given clock's own turn in the
// rebuild loop comes, Redis has NO entry for it at all, so a tier due during
// that window is invisible to Tick and simply never alerts, and a genuine,
// concurrent case update's own live write (ApplyStateEffects pausing it,
// say) can be wiped out from under it. Writing every clock IN PLACE instead
// (recalculateFromEntityPass below) means existing clocks keep ticking and
// alerting correctly for the entire duration of this call -- there is never
// a window where Redis is missing data it already had.
//
// Runs recalculateFromEntityPass TWICE:
//  1. The main pass, against entity-service's active-clock list as it is
//     right now -- the bulk of the work, and visible via its own progress
//     log (recalculationProgressLogInterval).
//  2. A settle pass, immediately after -- re-fetches the SAME list, now
//     possibly changed by real, concurrent case activity that happened
//     anywhere during the (possibly long) main pass, and reconciles every
//     clock again from that current data. This is what actually closes the
//     race the old wipe-then-rebuild design could not: a clock registered,
//     paused, resumed, or completed by a genuine update during the main
//     pass is corrected here from its real, current row, rather than being
//     left as whatever the main pass's own now-stale snapshot wrote. Same
//     bounded cost as the main pass (one more bulk fetch + reconcile) --
//     deliberately NOT a per-clock re-fetch for every clock, which would
//     turn one paginated bulk call into one extra entity-service round trip
//     PER ACTIVE CLOCK, a far larger load for the same benefit. This does
//     not fully close the race (a change landing in the instant between the
//     settle pass's own fetch and write is still possible) -- same accepted
//     residual as refreshAndReconcileClock's own one-round-trip window.
//
// Cleanup candidates come from Store.ListClockKeys taken as a snapshot
// BEFORE the main pass even starts, diffed (in cleanupStaleClocks) against
// the settle pass's own fresh list, and only then deleted (Store.DeleteClock)
// -- this is the one thing writing-in-place cannot do on its own: a clock
// that completed/cancelled or was otherwise cleaned out of entity-service's
// own data (a bulk resync changing which "sla" rows exist at all) has to be
// told apart from one that's simply not in THIS page yet. Two CodeRabbit-
// caught gaps in an earlier version of this, both covered by
// cleanupStaleClocks' own doc comment: the snapshot has to be taken before
// the main pass (not after the settle pass) so a clock registered live
// anywhere during this call is never even a candidate, and every remaining
// candidate is re-verified directly against entity-service immediately
// before its delete, since OFFSET-based pagination can otherwise skip a
// still-genuinely-active row. Each delete is independent and best-effort: a
// single failure is logged and the rest still proceed, and failing to
// list/delete stale entries at all never fails the whole recalculation
// (those entries are mostly harmless on their own -- processDueMember
// already drops a due wake entry for an unregistered clock without
// alerting).
//
// Guarded by recalculating (atomic.Bool) so two requests in flight at once
// -- a double click, or a redelivered Kafka record -- can't race each
// other's own rebuild: the second is logged and skipped, not queued or
// merged.
func (e *Engine) RecalculateFromEntity(ctx context.Context) error {
	client, ok := e.entity.(entityActiveClocksClient)
	if !ok || client == nil {
		return fmt.Errorf("slaengine: recalculate: no entity-service client configured")
	}
	if !e.recalculating.CompareAndSwap(false, true) {
		slog.WarnContext(ctx, "slaengine: recalculation already in progress, skipping this request")
		return nil
	}
	defer e.recalculating.Store(false)

	// Snapshot cleanup candidates BEFORE the main pass runs, not after the
	// settle pass -- a CodeRabbit-caught gap: RegisterClocks runs on
	// case.created independently of this recalculation's own guard, so a
	// clock registered anywhere during either pass (its own case.created
	// landing after this snapshot but before the settle pass's fetch) would
	// otherwise be in Redis but missing from the settle list, and
	// cleanupStaleClocks would delete a clock that was never stale at all.
	// Restricting cleanup candidates to keys that already existed before
	// this call started removes that case entirely: a clock that didn't
	// exist yet when this snapshot was taken is never considered for
	// deletion, no matter what either pass's own fetch does or doesn't see.
	// A listing failure here is logged and skips cleanup for this run only
	// -- the rebuild passes below still run.
	preExisting, err := e.store.ListClockKeys(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "slaengine: recalculate: cleanup: list existing clock keys failed, skipping cleanup for this run", "err", err)
	}

	clocks, err := e.recalculateFromEntityPass(ctx, client, true)
	if err != nil {
		return fmt.Errorf("slaengine: recalculate: main pass: %w", err)
	}

	settled, err := e.recalculateFromEntityPass(ctx, client, false)
	if err != nil {
		return fmt.Errorf("slaengine: recalculate: settle pass: %w", err)
	}

	e.cleanupStaleClocks(ctx, preExisting, settled)

	slog.InfoContext(ctx, "slaengine: recalculation complete", "count", len(clocks))
	return nil
}

// recalculateFromEntityPass fetches entity-service's current active-clock
// list and reconciles every one of them in place, with the same
// fresh-context repair retry RecalculateFromEntity's own doc comment
// describes for whatever fails the first time. Returns the fetched list (so
// the caller knows exactly which clocks this pass considered current) and an
// error only when the fetch itself fails, or when one or more clocks are
// still broken even after the repair pass.
func (e *Engine) recalculateFromEntityPass(ctx context.Context, client entityActiveClocksClient, logProgress bool) ([]activeSLAClock, error) {
	clocks, err := client.GetActiveCSMSLAClocks(ctx)
	if err != nil {
		return nil, fmt.Errorf("fetch active clocks: %w", err)
	}

	now := time.Now()
	progressInterval := recalculationProgressLogInterval(len(clocks))
	var failed []activeSLAClock
	for i, c := range clocks {
		if !e.reconcileClock(ctx, c, now) {
			failed = append(failed, c)
		}
		// Progress log every progressInterval clocks (and on the very last
		// one) -- this runs synchronously in a detached goroutine with
		// nothing else reporting on it while in flight, and a large
		// active-clock set can take a while; a log line only at the very end
		// gives no visibility into whether a long-running recalculation is
		// progressing or stuck. progressInterval scales with the total
		// count (see its own doc comment) so this stays a reasonable number
		// of lines whether there are a few hundred clocks or over 100,000.
		// Only the main pass logs this -- the settle pass re-touches the
		// same clocks and would otherwise double the noise for no new
		// information.
		if logProgress {
			if done := i + 1; done%progressInterval == 0 || done == len(clocks) {
				slog.InfoContext(ctx, "slaengine: recalculate: progress", "recalculated", done, "total", len(clocks))
			}
		}
	}

	// A repair pass, on a FRESH context, for whatever didn't make it the
	// first time -- a CodeRabbit-caught gap: ctx is the one, shared,
	// slaRecalculationTimeout-bounded context for this whole call, so a
	// clock that failed because ctx was already running out when its own
	// turn came (large active-clock set, a slow patch of Redis calls ahead
	// of it in the loop) would otherwise be retried, if at all, against a
	// context that's already dead or seconds from dying -- not a real
	// second chance. Every write here is idempotent, so re-running
	// reconcileClock for exactly the clocks that failed is safe to repeat
	// regardless of why the first attempt failed (a transient Redis error,
	// not just ctx exhaustion).
	if len(failed) > 0 {
		slog.WarnContext(ctx, "slaengine: recalculate: retrying clocks that failed to rebuild, on a fresh context", "count", len(failed))
		repairCtx, cancel := context.WithTimeout(context.Background(), slaRecalculationRepairTimeout)
		defer cancel()
		repairNow := time.Now()
		var stillFailed []activeSLAClock
		for _, c := range failed {
			// refreshAndReconcileClock, not a bare reconcileClock(repairCtx, c,
			// repairNow) -- a second CodeRabbit-caught gap in the repair pass
			// specifically: c is the snapshot fetched once, back at the start
			// of this pass, which by repair time can be stale -- long enough
			// for a live case update to have already paused or resumed this
			// exact clock for real reasons unrelated to this recalculation.
			// Reapplying c's own stale IsPaused/PausedOn as-is would silently
			// clobber that genuine, newer state. Re-fetching this one clock's
			// CURRENT state right before writing narrows that window to this
			// repair pass's own single round trip -- it does not fully close
			// it, but it's a real reduction from "stale by up to this pass's
			// own duration" to "stale by at most one round trip."
			if _, ok := e.refreshAndReconcileClock(repairCtx, c, repairNow); !ok {
				stillFailed = append(stillFailed, c)
			}
		}
		if len(stillFailed) > 0 {
			slog.ErrorContext(ctx, "slaengine: recalculate: some clocks could not be rebuilt even after a repair pass -- breach alerting for them stays broken until the next recalculation or a restart", "count", len(stillFailed))
			return clocks, fmt.Errorf("%d clock(s) could not be rebuilt even after a repair pass", len(stillFailed))
		}
	}

	return clocks, nil
}

// cleanupStaleClocks removes every clock from existing (the snapshot
// RecalculateFromEntity took BEFORE either pass ran -- see that method's
// own doc comment for why cleanup candidates come from a pre-recalculation
// snapshot, not the settle pass's own list) that fresh (the settle pass's
// own, most current list) no longer reports -- see RecalculateFromEntity's
// own doc comment for why this, not a blanket wipe, is how an orphaned entry
// (a bulk resync of entity-service's own data changing which "sla" rows
// exist at all) gets cleaned up.
//
// A second CodeRabbit-caught gap, on top of the snapshot-timing one:
// OFFSET-based pagination (GetActiveCSMSLAClocks) can skip a row if a clock
// closes between two pages during either pass's own fetch, independently of
// anything this engine does -- the skipped clock is still genuinely active,
// but simply absent from fresh through no fault of its own. Before deleting
// any candidate, e.entity.GetClockState double-checks it directly against
// entity-service: only a clock confirmed absent, or found but in a terminal
// stage, is actually deleted; a lookup error or a found-and-still-open row
// is skipped, same fail-safe-toward-not-deleting posture
// refreshAndReconcileClock's own terminal-stage check already uses.
//
// Best-effort throughout: one clock's lookup or delete failing is logged
// and never stops the rest -- none of this ever fails the recalculation
// itself, since every entry left behind here is already harmless on its own
// (processDueMember drops a due wake entry for an unregistered clock
// without alerting).
func (e *Engine) cleanupStaleClocks(ctx context.Context, existing []string, fresh []activeSLAClock) {
	freshIDs := make(map[string]bool, len(fresh))
	for _, c := range fresh {
		freshIDs[c.CaseID+"|"+c.ClockType] = true
	}

	removed := 0
	for _, id := range existing {
		if freshIDs[id] {
			continue
		}
		caseID, clockType, ok := strings.Cut(id, "|")
		if !ok {
			continue
		}
		// slaID, when already known, narrows both the re-verification below
		// and the delete itself to the exact clock Redis is (about to stop)
		// tracking -- without it, entity-service's ambiguous "most recently
		// started" default could confirm an unrelated, still-open sibling
		// clock as terminal, and an identity-blind delete could wipe a
		// genuinely live replacement that registered in the window between
		// the verify and the delete. See DeleteClockIfMatch's own doc
		// comment (redis.go) for why the delete must be skipped entirely,
		// not just the hash, when the identity no longer matches.
		var slaID string
		if meta, found, err := e.store.GetClock(ctx, caseID, clockType); err == nil && found {
			slaID = meta.SLAID
		}
		if e.entity != nil {
			state, err := e.entity.GetClockState(ctx, caseID, clockType, slaID)
			if err != nil {
				slog.ErrorContext(ctx, "slaengine: recalculate: cleanup: verify candidate before delete failed, skipping it", "caseId", caseID, "clockType", clockType, "err", err)
				continue
			}
			if state.Found && !isTerminalSLAStage(state.Stage) {
				continue
			}
		}
		applied, err := e.store.DeleteClockIfMatch(ctx, caseID, clockType, slaID)
		if err != nil {
			slog.ErrorContext(ctx, "slaengine: recalculate: cleanup: delete stale clock failed", "caseId", caseID, "clockType", clockType, "err", err)
			continue
		}
		if !applied {
			slog.InfoContext(ctx, "slaengine: recalculate: cleanup: skipped deleting a stale clock -- it has since been replaced by a different, live incarnation", "caseId", caseID, "clockType", clockType)
			continue
		}
		removed++
	}
	if removed > 0 {
		slog.InfoContext(ctx, "slaengine: recalculate: cleanup: removed stale clocks no longer active in entity-service", "count", removed)
	}
}

// refreshAndReconcileClock re-fetches one (caseID, clockType) clock's
// CURRENT state directly from entity-service and rebuilds it from that
// fresh read, rather than from display's own (possibly stale) IsPaused/
// StartedOn/pause fields -- display still supplies every field
// GetClockState doesn't carry (CaseNumber/CaseTitle/Product/Team/Priority/
// CaseType/State), just not the condition-sensitive ones. Used by
// RecalculateFromEntity's own repair pass (see its own doc comment on the
// staleness this narrows) and by ReviseClocks (a severity change always
// needs this clock's real, current per-policy state, which only
// entity-service has -- there is no "reuse the old snapshot" option at
// all here, unlike the repair pass). e.entity nil, entity-service
// reporting no open clock at all for this (work item, target), or one
// already in a terminal stage (ACHIEVED/CANCELLED/COMPLETED -- GetClockState
// returns a row "regardless of whether it's currently active", so Found
// alone does not mean "still live" the way it does for
// GetActiveCSMSLAClocks) are all treated as "nothing to rebuild", not an
// error: a genuinely-gone or already-finished clock means Redis should
// hold nothing live for it either, which it already does after a wipe
// (RecalculateFromEntity), never did in the first place for a clock type
// this severity's policy doesn't apply to (ReviseClocks), or must not be
// resurrected into looking live again (either caller, for a clock that
// finished on its own in the meantime). Only a genuine lookup failure is
// reported as an error.
// found reports whether entity-service currently has an open clock at all
// for this (work item, target); ok reports whether the rebuild (when found)
// succeeded. A caller that needs to know the difference between "genuinely
// nothing to rebuild" and "rebuilt successfully" uses found; one that
// doesn't (RecalculateFromEntity's own repair pass, where a wipe already
// cleared everything either way) can ignore it.
func (e *Engine) refreshAndReconcileClock(ctx context.Context, display activeSLAClock, now time.Time) (found, ok bool) {
	if e.entity == nil {
		return false, true
	}
	// "" deliberately: this call is discovering entity-service's CURRENT
	// policy resolution for this clock type (which may now be an entirely
	// different "sla" row than whatever display/Redis previously tracked,
	// e.g. after a severity revision), not re-verifying a row this engine
	// already knows it means -- passing display's own (possibly stale)
	// SLAID here would wrongly narrow the lookup to a row that may no
	// longer be the current one at all.
	state, err := e.entity.GetClockState(ctx, display.CaseID, display.ClockType, "")
	if err != nil {
		slog.ErrorContext(ctx, "slaengine: failed to refresh clock state before rebuilding", "caseId", display.CaseID, "clockType", display.ClockType, "err", err)
		return false, false
	}
	// GetClockState returns a row "regardless of whether it's currently
	// active" (see its own doc comment) -- unlike GetActiveCSMSLAClocks,
	// Found alone does not mean "still live". Treated the same as !Found
	// (nothing to rebuild): ReviseClocks' own stale-wake-removal path for
	// that case is exactly right here too -- a clock that already reached
	// ACHIEVED/CANCELLED/COMPLETED must never be written back into Redis as
	// a live one with fresh future wake entries, whether the display
	// snapshot it's being asked to rebuild from thinks it's still paused or
	// not.
	if !state.Found || isTerminalSLAStage(state.Stage) {
		return false, true
	}
	c := display
	c.ID = state.ID
	c.IsPaused = state.IsPaused
	c.StartedOn = state.StartedOn
	c.PausedOn = state.PausedOn
	c.PauseDurationSeconds = state.PauseDurationSeconds
	businessPause := state.BusinessPauseDurationSeconds
	c.BusinessPauseDurationSeconds = &businessPause
	c.DurationSeconds = state.DurationSeconds
	c.Schedule = state.Schedule
	return true, e.reconcileClock(ctx, c, now)
}

// ReviseClocks re-syncs one case's own three clocks with entity-service's
// real, current per-policy state after its priority genuinely changes --
// called from dispatch.handleSeverityChanged. A priority change on
// entity-service's own side cancels whichever clock(s) the case's PREVIOUS
// severity resolved a policy for and registers fresh ones for its new
// severity (a different policy, a different duration, possibly a different
// set of clock types entirely) -- but nothing about that write alone told
// this engine's own Redis-held tracking anything: unlike RegisterClocks
// (case.created) and ApplyStateEffects (case.status_changed), nothing here
// reacted to a severity change at all before this method existed, so
// Redis kept ticking down the OLD severity's clock, under its OLD
// duration, indefinitely -- confirmed, not hypothetical: a stale wake
// entry from before the change can even still fire a breach alert, since
// sendBreachAlert's own incarnation check (isSameClockIncarnation) can't
// tell "genuinely resolved" apart from "entity-service is now tracking a
// completely different clock" and fails open toward sending rather than
// risk losing a real alert.
//
// For a clock type the new severity's policy set still covers,
// refreshAndReconcileClock rebuilds it from entity-service's current state
// -- the same incarnation-aware SetClock Lua script that already protects
// against ApplyStateEffects' own stale-replay risk (see setClockScript's
// own doc comment in redis.go) is what makes writing the NEW clock's own
// StartedOn here safely supersede the OLD incarnation, with no separate
// "delete the old one first" step needed. For a clock type the new
// severity has NO policy for at all, refreshAndReconcileClock's usual
// "not found -- nothing to rebuild" posture is wrong here (unlike its
// other caller, there is no preceding wipe that already cleared the old
// entries): this actively removes that clock's own wake entries instead,
// so the old severity's tier reminders don't go on ticking for a clock
// that no longer exists under any policy at all.
//
// priority/caseNumber/wso2CaseID/caseTitle/product/team are exactly what
// events.SeverityChangedPayload carries (priority = NewSeverity) -- plain
// strings, not the unexported activeSLAClock type itself, since
// dispatch.slaEngineService (a different package) is this method's one real
// caller. State (which neither payload carries, and GetClockState doesn't
// either -- it's a purely display field, not condition-sensitive) is always
// read back per clock type from whatever Redis already holds from before the
// revision, so a rebuilt clock's Chat card still shows it correctly.
//
// newType is events.CaseTypeChangedPayload.NewType (entity-service's raw,
// lowercase case type, e.g. "service_request") when this call is reacting to
// a genuine case-type transfer (dispatch.handleCaseTypeChanged), or "" when
// it's a plain severity change (dispatch.handleSeverityChanged, which never
// changes the case's type at all) -- a CodeRabbit-caught gap: the type
// transfer's own event was decoded but never actually passed through here,
// so ReviseClocks always fell back to preserving the OLD CaseType from
// Redis, same as it must still do for the severity-change caller. A case
// that transferred INTO a service request kept its stale "CASE" metadata
// forever, so sendBreachAlert's own CaseType=="SERVICE_REQUEST" guard never
// caught it and this engine happily paged a team for an SR's SLA breach --
// exactly the alert that guard exists to suppress. Uppercased to match the
// convention every other CaseType value in this engine's Redis already
// uses (RegisterClocks' own caseType parameter is entity-service's
// strings.ToUpper(cv.Type), not the lowercase enum value the transfer API
// itself stores) -- comparing a lowercase "service_request" against the
// guard's uppercase "SERVICE_REQUEST" would silently never match, which is
// just as wrong as never updating the type at all.
//
// newEngagementType is events.CaseTypeChangedPayload.NewEngagementType
// (entity-service's raw, lowercase engagement type, e.g. "migration") --
// NOT uppercased, matching EngagementType's own convention everywhere else
// in this engine (unlike CaseType). Threaded through exactly the same way
// as newType/CaseType just above, for the identical reason (a CodeRabbit-
// caught gap in the first version of the migration-breach-suppression
// fix): without this, a case transferring INTO a migration engagement kept
// its stale pre-transfer EngagementType ("" from when it was plain "case")
// forever, so sendBreachAlert's CaseType=="ENGAGEMENT" &&
// EngagementType=="migration" guard never caught it either.
func (e *Engine) ReviseClocks(ctx context.Context, caseID, priority, caseNumber, wso2CaseID, caseTitle, product, team, newType, newEngagementType string) {
	if e.entity == nil {
		return
	}
	display := activeSLAClock{
		CaseID:     caseID,
		CaseNumber: caseNumber,
		WSO2CaseID: wso2CaseID,
		CaseTitle:  caseTitle,
		Product:    product,
		Team:       team,
		Priority:   priority,
	}
	now := time.Now()
	for _, clockType := range clockTypesInOrder {
		c := display
		c.ClockType = clockType
		c.CaseType = strings.ToUpper(newType)
		c.EngagementType = newEngagementType
		if oldMeta, found, err := e.store.GetClock(ctx, caseID, clockType); err == nil && found {
			if newType == "" {
				c.CaseType = oldMeta.CaseType
				c.EngagementType = oldMeta.EngagementType
			}
			c.State = oldMeta.State
		}

		found, ok := e.refreshAndReconcileClock(ctx, c, now)
		if found {
			continue
		}
		if !ok {
			continue
		}
		for _, tier := range tierSequence {
			if err := e.store.RemoveWake(ctx, wakeMember(caseID, clockType, tier)); err != nil {
				slog.ErrorContext(ctx, "slaengine: revise clocks: failed to remove stale wake entry for a clock type the new severity no longer covers", "caseId", caseID, "clockType", clockType, "tier", tier, "err", err)
			}
		}
	}
}

// reconcileClock rebuilds one (caseID, clockType) clock's Redis state from
// its durable entity-service row — the same due-date arithmetic
// RegisterClocks uses (tierTime/avoidWeekend), just anchored on that row's
// own StartedOn rather than a fresh case.created payload's CreatedAt, since
// a case's three clock types aren't guaranteed to share one under every
// historical code path (a severity revision, for one — see entity-service's
// own CLAUDE.md, "ReviseCaseClocks").
//
// Unlike a fresh RegisterClocks call, this does NOT blindly schedule a wake
// entry for every tier: a tier whose due time has already passed is instead
// pre-marked via AdvanceAlertedTier (which never moves the cursor backward,
// so this can never un-complete a tier Redis already knows about) — without
// this, every already-overdue tier would be immediately picked up by the
// very next Tick and alerted on all at once, flooding Chat with stale
// "breach" alerts for history that's probably already been alerted on
// before whatever wiped Redis. Only a tier still in the future gets a real
// wake entry, so normal ticking resumes seamlessly from here.
//
// Returns false if any Redis write for this clock failed -- used by
// RecalculateFromEntity to find which clocks need a repair pass (see its
// own doc comment on why, after a destructive WipeAll, a clock left
// half-rebuilt is a real "this clock never alerts again" risk, not just a
// logged warning). Reconcile's own startup pass ignores the return value
// entirely, exactly as it always did: every failure here is still logged
// internally regardless of whether the caller checks it, and a skip (no
// duration recorded / no start time) is reported as success -- it's a
// legitimate "nothing to track" outcome, not a failure to repair.
func (e *Engine) reconcileClock(ctx context.Context, c activeSLAClock, now time.Time) bool {
	if c.DurationSeconds <= 0 {
		// entity-service itself has no resolved duration recorded for this
		// row -- same "no fallback duration" posture RegisterClocks has for
		// a clock type with no applicable policy. Not expected in practice
		// (a row GetActiveCSMSLAClocks returned was, by definition, already
		// registered against some real policy), but defended regardless.
		slog.WarnContext(ctx, "slaengine: reconcile: no duration recorded for this clock, skipping", "caseId", c.CaseID, "clockType", c.ClockType, "priority", c.Priority)
		return true
	}
	duration := time.Duration(c.DurationSeconds) * time.Second
	if c.StartedOn == nil {
		slog.WarnContext(ctx, "slaengine: reconcile: no start time, skipping clock", "caseId", c.CaseID, "clockType", c.ClockType)
		return true
	}
	startedAt := *c.StartedOn

	resolutionAvoidWeekend := resolutionAvoidsWeekend(c.ClockType, c.Priority)
	_, tierDuration := dueAtAndTierDuration(startedAt, duration, c.Schedule, resolutionAvoidWeekend)

	// pauseOffset is every bit of time this clock has spent paused, start to
	// now -- both already-completed segments (c.PauseDurationSeconds,
	// entity-service's own accumulated total) and, if the clock is still
	// paused at this exact reconciliation pass, the open segment running
	// since c.PausedOn. Folded into each tier's own due time below so a
	// freshly-rebuilt Redis doesn't schedule a wake entry as if the clock
	// had never paused at all -- the same correction resumeShift applies
	// during ordinary operation, just computed from scratch here instead of
	// as a diff against a prior baseline (there IS no prior baseline right
	// after a Redis wipe).
	//
	// A 'WSO2 Business days' clock must NOT use that flat total: its tier
	// instants are business-day arithmetic (tierTime), which already skips
	// every weekend, so adding wall-clock pause time on top counts the weekends
	// inside the pause twice and pushes each remaining alert days too late (a
	// real case's 75% alert was stored for the Sunday after the clock had been
	// achieved on the Saturday and so never fired). For that schedule the
	// offset is entity-service's business pause (the same value
	// resumeShiftBusinessDays and tierDueAt use), plus the open segment
	// measured in business time. An entity-service that does not send it
	// leaves the clock's pause unknown: it is rebuilt without a pause (alerts
	// may come early, never lost) and says so in the log.
	businessSchedule := c.Schedule == slaScheduleWSO2BusinessDays
	pauseOffset := time.Duration(c.PauseDurationSeconds) * time.Second
	if businessSchedule {
		pauseOffset = 0
		switch {
		case c.BusinessPauseDurationSeconds != nil:
			pauseOffset = time.Duration(*c.BusinessPauseDurationSeconds) * time.Second
		case c.PauseDurationSeconds > 0:
			// A completed pause exists but its business part was not sent (an
			// entity-service that predates the field). Rebuilding with zero would
			// place every tier too early, and reconcileClock pre-completes a tier
			// whose time has passed without sending it, so a real, still-upcoming
			// alert would be lost for good. Ask for the single clock instead; if
			// that cannot be had, leave the clock exactly as it is and report it
			// not rebuilt so the repair pass tries again.
			bp, ok := e.businessPauseFromEntity(ctx, c)
			if !ok {
				slog.WarnContext(ctx, "slaengine: reconcile: business pause of a paused business-day clock is unknown, leaving it unchanged", "caseId", c.CaseID, "clockType", c.ClockType)
				return false
			}
			pauseOffset = bp
		}
	}
	if c.IsPaused && c.PausedOn != nil {
		if businessSchedule {
			pauseOffset += businessdays.Elapsed(*c.PausedOn, now)
		} else if open := now.Sub(*c.PausedOn); open > 0 {
			pauseOffset += open
		}
	}

	meta := ClockMeta{
		CaseNumber:     c.CaseNumber,
		WSO2CaseID:     c.WSO2CaseID,
		CaseTitle:      c.CaseTitle,
		CaseType:       c.CaseType,
		EngagementType: c.EngagementType,
		Product:        c.Product,
		Team:           c.Team,
		Priority:       c.Priority,
		State:          c.State,
		StartedAt:      startedAt,
		Schedule:       c.Schedule,
		SLAID:          c.ID,
	}
	// Fence first, as in registerClocks: a failure leaves the previous
	// incarnation untouched and the repair pass retries this clock.
	if err := e.store.SetFence(ctx, c.CaseID, c.ClockType, startedAt); err != nil {
		slog.ErrorContext(ctx, "slaengine: reconcile: failed to fence sla clock wake entries, leaving the clock as it was", "caseId", c.CaseID, "clockType", c.ClockType, "err", err)
		return false
	}
	if err := e.store.SetClock(ctx, c.CaseID, c.ClockType, meta); err != nil {
		slog.ErrorContext(ctx, "slaengine: reconcile: failed to rebuild clock metadata", "caseId", c.CaseID, "clockType", c.ClockType, "err", err)
		return false
	}

	ok := true
	highestPastTier := 0
	for _, tier := range tierSequence {
		var at time.Time
		if businessSchedule {
			// Business pause is business time, so it joins the duration
			// before the calendar is walked, exactly as resumeShiftBusinessDays
			// and tierDueAt do; adding it to an already-converted instant as
			// wall-clock time would skip no weekend that falls after it.
			at = businessdays.AddBusinessDuration(startedAt, tierFraction(tierDuration, tier)+pauseOffset)
		} else {
			at = tierTime(startedAt, tierDuration, tier, c.Schedule).Add(pauseOffset)
		}
		if at.After(now) {
			if err := e.store.AddWake(ctx, wakeMember(c.CaseID, c.ClockType, tier), at); err != nil {
				slog.ErrorContext(ctx, "slaengine: reconcile: failed to schedule sla wake entry", "caseId", c.CaseID, "clockType", c.ClockType, "tier", tier, "err", err)
				ok = false
			}
			continue
		}
		highestPastTier = tier
	}
	if highestPastTier > 0 {
		// Scoped to the incarnation this call itself just wrote via SetClock
		// above: a concurrent reconciliation pass (another replica, or an
		// overlapping run) for the SAME case racing a different severity
		// could otherwise clobber whichever one writes last, the same class
		// of race AdvanceAlertedTier's own doc comment describes for Tick.
		if _, err := e.store.AdvanceAlertedTier(ctx, c.CaseID, c.ClockType, highestPastTier, startedAt); err != nil {
			slog.ErrorContext(ctx, "slaengine: reconcile: failed to pre-claim already-past tiers", "caseId", c.CaseID, "clockType", c.ClockType, "tier", highestPastTier, "err", err)
			ok = false
		}
	}
	// The shifted-pause baseline must equal exactly what this pass already
	// baked into the tier times above -- the whole of pauseOffset, open
	// segment included, not just c.PauseDurationSeconds (a CodeRabbit-caught
	// double-count: an earlier version recorded the completed total alone,
	// reasoning that the open segment "hasn't completed yet" so it shouldn't
	// be counted as already shifted -- but the open segment IS already baked
	// into the due times via pauseOffset above, so excluding it from the
	// baseline just means resumeShift's own diff double-applies it on the
	// real resume. Concretely: if this pass observes an open segment of
	// length o, every tier's due time is already pushed out by o. On the
	// real resume, entity-service reports completed+L (L = this segment's
	// true, now-finished length, L >= o); diffing against a baseline of only
	// "completed" gives a resume delta of L, which shifts the (already
	// o-shifted) entries by L more -- a total of o+L instead of the correct
	// L, making every tier L-o too late. Diffing against completed+o instead
	// gives a resume delta of L-o -- exactly the portion of the segment this
	// reconciliation pass hadn't yet observed -- for a correct total shift of
	// o + (L-o) = L.
	//
	// For a business-day clock the baseline is the business pause, the same
	// unit resumeShiftBusinessDays records (and reads back to claim the next
	// resume), measured the same way as pauseOffset above.
	baselineSeconds := c.PauseDurationSeconds
	if businessSchedule {
		baselineSeconds = int64(pauseOffset / time.Second)
	} else if c.IsPaused && c.PausedOn != nil {
		if open := now.Sub(*c.PausedOn); open > 0 {
			baselineSeconds += int64(open / time.Second)
		}
	}
	if err := e.store.SetShiftedPauseSeconds(ctx, c.CaseID, c.ClockType, baselineSeconds); err != nil {
		slog.ErrorContext(ctx, "slaengine: reconcile: failed to record the shifted-pause baseline", "caseId", c.CaseID, "clockType", c.ClockType, "err", err)
		ok = false
	}
	// Always applied, not just when true: the durable row is the source of
	// truth for this flag during reconciliation, and Redis may currently
	// hold the opposite value (e.g. paused while Redis was down, then
	// resumed before this reconciliation pass runs) -- only ever setting
	// true here would leave a stale paused=true in Redis forever, which
	// Tick's own "drop if paused" check (processDueMember) would then
	// silently swallow every future tier crossing for, never alerting.
	if !e.setPaused(ctx, c.CaseID, c.ClockType, c.IsPaused, c.ID) {
		ok = false
	}
	return ok
}

// RunTicker calls Tick every interval until ctx is done. Run from its own
// goroutine (see cmd/server/main.go); a failed Tick is logged, not fatal —
// the next tick gets another chance at whatever was due.
func (e *Engine) RunTicker(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := e.Tick(ctx, time.Now()); err != nil {
				slog.ErrorContext(ctx, "slaengine: tick failed", "err", err)
			}
		}
	}
}
