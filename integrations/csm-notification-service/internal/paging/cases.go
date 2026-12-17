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
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/events"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/notifications"
)

// Case Paging from customer cases. The rules are the agreed ones
// (task-call-alert-flow/Case Paging Rules.xlsx, 2026-10-07):
//
//   - A case S0 pages CRE and SRE; S1-S4 page CRE only (which severities is
//     cre.trigger.priorities -- S4 is off unless listed). Routing decides
//     which ladders, as it does for incidents (DefaultRouting).
//   - A case.created for a case this ladder already saw acknowledged starts
//     no chain: entity-service sends one again when a case becomes a
//     security report analysis, and a redelivery repeats the original.
//   - A severity change stops the running chain and starts a new one for the
//     new severity, from the first tier, even on a case already acknowledged.
//     A severity a ladder does not page (S4 when it is off; anything below S0
//     for SRE) just stops that ladder's chain.
//   - On the CRE ladder a LOWERED severity (S1 -> S3) starts no chain: a
//     running one carries on until it is acknowledged, a stopped one stays
//     stopped. A severity either side of which is unrecognised counts as
//     raised, so a malformed event still pages.
//   - CRE stops when an engineer is assigned AND that engineer posts a public
//     comment. SRE on an S0 case stops when any engineer is assigned, or --
//     on a case already assigned when it became S0 -- when the assignee posts
//     a public comment. Only gestures after the chain started count; a
//     customer's comment and a work note never stop paging.
//   - A chain a severity change started stops, on either ladder, on any
//     engineer's public comment: the case was already being worked, and the
//     assignee is known here only from a case.assigned this service saw, so
//     an assignment made earlier left the assignee's own comment unmatched
//     and the calls running (seen on prod, 2026-11-03). A comment written
//     before the change (createdOn earlier than changedAt, past
//     commentClockSkew) does not count: a redelivered old comment must not
//     stop the new chain. When entity-service could not check the author's
//     role, a @wso2.com author counts as an engineer.
//   - A severity change already handled, or older than the last one handled
//     (by changedAt), is a replay and is ignored even after its chain
//     stopped, so it cannot start the chain again.
//   - A closed case stops both.
//
// The case events that start a chain carry no assignee, so the current one is
// remembered from case.assigned (Store.SetCaseAssignee).

// Case gesture reasons, reported on the work note.
const (
	cancelCaseAcknowledged cancelReason = "Acknowledged (assigned and public comment)"
	cancelAssigneeComment  cancelReason = "Public comment by the assignee"
	cancelEngineerComment  cancelReason = "Public comment by an engineer after a severity change"
	cancelCaseClosed       cancelReason = "Case closed"
)

// The case types that are paged, as entity-service sends them
// (strings.ToUpper of the case's type).
const (
	caseTypeSupport        = "CASE"
	caseTypeSecurityReport = "SECURITY_REPORT_ANALYSIS"
)

// securityReportPriority is the severity a security report analysis case is
// paged at. It carries none; its response SLA is 1h, S1's, so it runs S1's
// CRE chain and follows S1 in cre.trigger.priorities (Case Alerts
// Rules.xlsx, T17, decided 2026-12-04). SRE pages only S0, so never SRE.
const securityReportPriority = "CRITICAL"

// pagedCaseType says whether a case of this type is paged and, for a type
// other than a support case, the Trigger.CaseType its chain carries. Case and
// surrounding space are ignored.
func pagedCaseType(raw string) (caseType string, paged bool) {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case caseTypeSupport:
		return "", true
	case caseTypeSecurityReport:
		return caseTypeSecurityReport, true
	}
	return "", false
}

// commentClockSkew is how far before a severity change a comment may have
// been written and still stop the chain the change started: createdOn and
// changedAt come from different entity-service requests.
const commentClockSkew = time.Minute

// internalEmailSuffix marks a WSO2 author, counted as an engineer when
// entity-service could not check the role (SupportEngineerUnknown).
const internalEmailSuffix = "@wso2.com"

// caseGesture is one thing an engineer did on a case.
type caseGesture int

const (
	// gestureAssigned is an engineer assigned to the case.
	gestureAssigned caseGesture = iota
	// gestureAssigneeComment is a public comment by the current assignee.
	gestureAssigneeComment
	// gestureEngineerComment is a support engineer's public comment while
	// they are not (yet) the assignee: remembered, so it counts if they are
	// assigned next.
	gestureEngineerComment
)

// handleCase reacts to one customer case event. Validate has already run.
func (e *Engine) handleCase(ctx context.Context, env events.Envelope, record []byte) error {
	caseID := env.EntityID
	switch env.Type {
	case events.TypeCaseCreated:
		var p events.CaseCreatedPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return fmt.Errorf("escalation: decode case.created payload: %w", err)
		}
		// A support case is paged by its severity, a security report on the S1
		// timing (see pagedCaseType); a service request, engagement or
		// announcement is never paged.
		if _, paged := pagedCaseType(p.CaseType); !paged {
			slog.DebugContext(ctx, "escalation: case type is not paged; skipping",
				"incidentId", caseID, "caseType", strings.TrimSpace(p.CaseType))
			return nil
		}
		// A chain already stored for the case is repaired, not judged: saving
		// it and seeding its wakes are two writes, and a redelivered
		// case.created is what re-seeds the wakes a failure left out
		// (resumeRunning; Tick only sees wakes that exist). The two checks
		// below decide only whether a new chain may start, so they must not
		// return before that repair.
		if _, found, err := e.store.Get(ctx, caseID); err != nil {
			return fmt.Errorf("escalation: load ladder for case %s: %w", caseID, err)
		} else if found {
			return e.resumeRunning(ctx, caseID)
		}
		// entity-service sends case.created again when a case is converted
		// into a security report analysis (for that type's Chat card), and a
		// redelivery sends the original again. A case this ladder already saw
		// answered is not paged again for either: the new chain would run from
		// the case's creation time and ring every level already due.
		if e.caseAcknowledged(ctx, caseID) {
			slog.InfoContext(ctx, "escalation: case already acknowledged; case.created starts no chain",
				"incidentId", caseID, "ladder", ladderName(e.cfg.Kind), "caseType", strings.TrimSpace(p.CaseType))
			return nil
		}
		// The record above is written only when an acknowledgement stops a
		// running chain, so a case answered while no chain ran (its calls
		// stopped by hand, or its ladder already run out) has none. Its
		// response SLA says it was answered: a met response starts no chain.
		if e.caseResponseMet(ctx, caseID) {
			slog.InfoContext(ctx, "escalation: case response SLA already met; case.created starts no chain",
				"incidentId", caseID, "ladder", ladderName(e.cfg.Kind), "caseType", strings.TrimSpace(p.CaseType))
			return nil
		}
		t := triggerFromCaseCreated(caseID, p)
		t.CardThread = notifications.CaseS0ThreadKey(caseID, record)
		return e.start(ctx, t, false)

	case events.TypeSeverityChanged:
		var p events.SeverityChangedPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return fmt.Errorf("escalation: decode case.severity_changed payload: %w", err)
		}
		t := triggerFromSeverityChanged(caseID, p, e.now())
		t.CardThread = notifications.CaseS0ThreadKey(caseID, record)
		// The live and dead-letter consumers can each hold a severity change
		// for this case; the check, the new chain and the record below must
		// not interleave, or an older change could replace a newer chain.
		// The rest runs under the lock's context: it is cancelled if the
		// lock is lost, so nothing below writes after another handler took it.
		ctx, unlock, err := e.lockCaseSeverity(ctx, caseID)
		if err != nil {
			return err
		}
		defer unlock()
		if e.severityChangeHandled(ctx, caseID, t.ChangedAt) {
			slog.InfoContext(ctx, "escalation: severity change already handled; ignoring the replay",
				"incidentId", caseID, "ladder", ladderName(e.cfg.Kind), "priority", t.Priority,
				"changedAt", t.ChangedAt.Format(time.RFC3339Nano))
			return nil
		}
		// A security report is paged by its type, not a severity (see
		// securityReportPriority), and the payload carries no case type, so
		// the stored chain says what the case is. A severity set on one
		// neither replaces its chain nor stops it: it stops only by its own
		// stop rules (assigned + the assignee's public comment, or closed).
		if st, found, gerr := e.store.Get(ctx, caseID); gerr != nil {
			return fmt.Errorf("escalation: load ladder for case %s: %w", caseID, gerr)
		} else if found && st.Plan.Trigger.isSecurityReport() {
			slog.InfoContext(ctx, "escalation: severity change on a security report; its chain carries on",
				"incidentId", caseID, "ladder", ladderName(e.cfg.Kind),
				"from", p.OldSeverity, "to", p.NewSeverity)
			e.rememberSeverityChange(ctx, caseID, t.ChangedAt)
			return nil
		}
		switch {
		case e.cfg.Kind == LadderCRE && severityLowered(p.OldSeverity, p.NewSeverity) && e.pagesSeverity(ctx, t):
			// A lowered case is no more urgent than it was: nobody is
			// paged again for it, and a chain still waiting for its
			// acknowledgement carries on as it was.
			slog.InfoContext(ctx, "escalation: severity lowered; no new chain, a running one carries on",
				"incidentId", caseID, "ladder", ladderName(e.cfg.Kind),
				"from", p.OldSeverity, "to", p.NewSeverity)
		case e.admit(ctx, &t):
			// A new chain for the new severity, replacing whatever runs.
			err = e.schedule(ctx, t, true)
		case e.pagesSeverity(ctx, t):
			// Refused for a reason that is not the severity -- a team or
			// shift setting in trigger -- which decides whether a chain may
			// START, not whether a running one should stop. Silencing a case
			// raised outside an allowed shift would be the worst outcome.
			slog.InfoContext(ctx, "escalation: severity change refused by a team or shift setting; the running chain carries on",
				"incidentId", caseID, "ladder", ladderName(e.cfg.Kind), "priority", t.Priority)
		default:
			// This ladder does not page the new severity: S4 while it is off, or
			// the SRE ladder below S0. Whatever it was running stops.
			err = e.stopRunning(ctx, caseID, cancelReason("Severity changed to "+strings.ToUpper(strings.TrimSpace(p.NewSeverity))))
		}
		if err == nil {
			e.rememberSeverityChange(ctx, caseID, t.ChangedAt)
		}
		return err

	case events.TypeCaseAssigned:
		var p events.CaseAssignedPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return fmt.Errorf("escalation: decode case.assigned payload: %w", err)
		}
		assignee := normaliseEmail(p.AssigneeEmail)
		if err := e.store.SetCaseAssignee(ctx, caseID, assignee); err != nil {
			return fmt.Errorf("escalation: record assignee for case %s: %w", caseID, err)
		}
		return e.caseGesture(ctx, caseID, gestureAssigned, assignee, time.Time{})

	case events.TypeCommentAdded:
		var p events.CommentAddedPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return fmt.Errorf("escalation: decode case.comment_added payload: %w", err)
		}
		if p.IsInternalNote {
			// A work note is not a reply to anybody, and the engine's own
			// execution summary arrives here as one.
			return nil
		}
		author := normaliseEmail(p.AuthorEmail)
		if author == "" {
			return nil
		}
		assignee, err := e.store.CaseAssignee(ctx, caseID)
		if err != nil {
			return fmt.Errorf("escalation: read assignee for case %s: %w", caseID, err)
		}
		at := parseEventTime(p.CreatedOn)
		if assignee != "" && strings.EqualFold(author, assignee) {
			return e.caseGesture(ctx, caseID, gestureAssigneeComment, author, at)
		}
		if p.IsSupportEngineerResponse || (p.SupportEngineerUnknown && strings.HasSuffix(author, internalEmailSuffix)) {
			return e.caseGesture(ctx, caseID, gestureEngineerComment, author, at)
		}
		// A customer, or anybody else who is not on the case: never stops it.
		return nil

	case events.TypeStatusChanged:
		var p events.StatusChangedPayload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return fmt.Errorf("escalation: decode case.status_changed payload: %w", err)
		}
		if !isClosedCaseStatus(p.NewStatus) {
			return nil
		}
		return e.stopRunning(ctx, caseID, cancelCaseClosed)
	}
	return nil
}

// caseGesture records one gesture on a running case chain and stops it when
// the ladder's rule is met. at is when a comment was written (zero when not
// known, and for an assignment).
func (e *Engine) caseGesture(ctx context.Context, caseID string, g caseGesture, who string, at time.Time) error {
	st, found, err := e.store.Get(ctx, caseID)
	if err != nil {
		return fmt.Errorf("escalation: load ladder for case %s: %w", caseID, err)
	}
	if !found || !st.Plan.Trigger.isCase() {
		return nil
	}
	if st.Cancelled != nil {
		// A stop that did not finish (the summary or the delete failed):
		// finish it with the reason it was stopped for.
		return e.stopLadder(ctx, caseID, st, cancelReason(st.CancelReason))
	}
	if st.Plan.Trigger.Kind == TriggerSeverityChanged &&
		(g == gestureAssigneeComment || g == gestureEngineerComment) {
		if changed := st.Plan.Trigger.ChangedAt; !at.IsZero() && !changed.IsZero() && at.Before(changed.Add(-commentClockSkew)) {
			slog.InfoContext(ctx, "escalation: a comment from before the severity change; the chain keeps climbing",
				"incidentId", caseID, "ladder", ladderName(e.cfg.Kind),
				"commentAt", at.Format(time.RFC3339Nano), "changedAt", changed.Format(time.RFC3339Nano))
			return nil
		}
		return e.stopAcknowledged(ctx, caseID, st, cancelEngineerComment)
	}

	switch g {
	case gestureAssigned:
		st.SawAssigned = true
		if containsFold(st.CommentAuthors, who) {
			st.SawAssigneeComment = true
		}
		if e.cfg.Kind == LadderSRE {
			// Any engineer assigned after the case became S0.
			return e.stopAcknowledged(ctx, caseID, st, cancelAssigned)
		}
	case gestureAssigneeComment:
		st.SawAssigneeComment = true
	case gestureEngineerComment:
		if !containsFold(st.CommentAuthors, who) {
			st.CommentAuthors = append(st.CommentAuthors, who)
		}
		if err := e.store.Save(ctx, caseID, st); err != nil {
			return fmt.Errorf("escalation: record comment on case %s: %w", caseID, err)
		}
		return nil
	}

	if e.cfg.Kind == LadderSRE {
		if st.SawAssigneeComment {
			// The case was already assigned when it became S0; the assignee
			// answering stops SRE as well as CRE.
			return e.stopAcknowledged(ctx, caseID, st, cancelAssigneeComment)
		}
	} else {
		both := st.SawAssigned && st.SawAssigneeComment
		either := st.SawAssigned || st.SawAssigneeComment
		if both || (!e.cfg.Ladder.RequireBothGestures() && either) {
			return e.stopAcknowledged(ctx, caseID, st, cancelCaseAcknowledged)
		}
	}

	if err := e.store.Save(ctx, caseID, st); err != nil {
		return fmt.Errorf("escalation: record acknowledgement for case %s: %w", caseID, err)
	}
	missing := "an engineer assigned"
	if st.SawAssigned {
		missing = "a public comment by the assignee"
	}
	slog.InfoContext(ctx, "escalation: half acknowledged; the chain keeps climbing",
		"incidentId", caseID, "ladder", ladderName(e.cfg.Kind), "stillNeeds", missing,
		"reachedLevel", st.ReachedLevel())
	return nil
}

// stopAcknowledged records the case as acknowledged on this ladder, then stops
// its chain. The record comes first: if it cannot be written the event fails
// and is retried with the chain still running, so a stopped chain always has
// its record.
func (e *Engine) stopAcknowledged(ctx context.Context, caseID string, st LadderState, reason cancelReason) error {
	if err := e.store.SetCaseAcknowledged(ctx, caseID, e.now()); err != nil {
		return fmt.Errorf("escalation: record acknowledgement of case %s: %w", caseID, err)
	}
	return e.stopLadder(ctx, caseID, st, reason)
}

// caseAcknowledged reports whether this ladder already saw the case
// acknowledged. A record that cannot be read counts as not acknowledged
// (logged): a second chain costs calls, a silenced case costs the customer.
func (e *Engine) caseAcknowledged(ctx context.Context, caseID string) bool {
	at, err := e.store.CaseAcknowledgedAt(ctx, caseID)
	if err != nil {
		slog.WarnContext(ctx, "escalation: could not read whether the case was acknowledged; paging it",
			"incidentId", caseID, "ladder", ladderName(e.cfg.Kind), "errKind", fmt.Sprintf("%T", err))
		return false
	}
	return !at.IsZero()
}

// pagesSeverity reports whether this ladder pages t's severity at all: routing
// takes it (for the SRE ladder, only S0), it has a clock, and it is in
// trigger.priorities. Unlike admit it ignores the team and shift settings.
func (e *Engine) pagesSeverity(ctx context.Context, t Trigger) bool {
	if !e.claims(ctx, &t) {
		return false
	}
	if _, ok := PolicyFor(e.policies, t); !ok {
		return false
	}
	return matchesPriority(e.cfg.Ladder.Start.Priorities, t.Priority)
}

// stopRunning stops whatever chain this ladder runs for the case, if any.
func (e *Engine) stopRunning(ctx context.Context, caseID string, reason cancelReason) error {
	st, found, err := e.store.Get(ctx, caseID)
	if err != nil {
		return fmt.Errorf("escalation: load ladder for case %s: %w", caseID, err)
	}
	if !found {
		return nil
	}
	if st.Cancelled != nil {
		reason = cancelReason(st.CancelReason)
	}
	return e.stopLadder(ctx, caseID, st, reason)
}

// seedCaseAssignment marks a new case chain assigned when the case already
// has an assignee: a case raised while somebody is on it stops on that
// engineer's comment, without waiting for an assignment that already
// happened. Incident ladders are left alone.
func (e *Engine) seedCaseAssignment(ctx context.Context, st *LadderState) error {
	if !st.Plan.Trigger.isCase() {
		return nil
	}
	assignee, err := e.store.CaseAssignee(ctx, st.Plan.Trigger.IncidentID)
	if err != nil {
		return fmt.Errorf("escalation: read assignee for case %s: %w", st.Plan.Trigger.IncidentID, err)
	}
	st.SawAssigned = assignee != ""
	return nil
}

// triggerFromCaseCreated builds a new chain's trigger from a support case.
func triggerFromCaseCreated(caseID string, p events.CaseCreatedPayload) Trigger {
	at := reportedAt(p.CreatedAt)
	priority := p.Priority
	caseType, _ := pagedCaseType(p.CaseType)
	if caseType == caseTypeSecurityReport {
		priority = securityReportPriority
	}
	return Trigger{
		IncidentID: caseID,
		Number:     p.CaseNumber,
		WSO2CaseID: p.WSO2CaseID,
		CaseType:   caseType,
		Priority:   priority,
		Title:      p.CaseTitle,
		Account:    p.ProjectName,
		Team:       p.Team,
		Kind:       TriggerNewIncident,
		At:         at,
		Record:     RecordCase,
		Routing: RoutingContext{
			Product:         p.Product,
			AssignedCRETeam: p.Team,
			SRETeam:         p.SRETeamName,
			Shift:           ShiftAt(at),
			At:              at,
		},
	}
}

// triggerFromSeverityChanged builds the new chain's trigger for a case's new
// severity. The event carries no timestamp, so the chain runs from now.
func triggerFromSeverityChanged(caseID string, p events.SeverityChangedPayload, now time.Time) Trigger {
	return Trigger{
		IncidentID: caseID,
		Number:     p.CaseNumber,
		WSO2CaseID: p.WSO2CaseID,
		Priority:   p.NewSeverity,
		Title:      p.CaseTitle,
		Team:       p.Team,
		Kind:       TriggerSeverityChanged,
		At:         now,
		ChangedAt:  parseEventTime(p.ChangedAt),
		Record:     RecordCase,
		Routing: RoutingContext{
			Product:         p.Product,
			AssignedCRETeam: p.Team,
			SRETeam:         p.SRETeamName,
			Shift:           ShiftAt(now),
			At:              now,
		},
	}
}

// severityLowered reports whether a case's severity went down, S0 being the
// highest. Either side unrecognised (or empty) is not a lowering, so the
// change is handled as a raise and still pages.
func severityLowered(from, to string) bool {
	f, okFrom := severityRank(from)
	t, okTo := severityRank(to)
	return okFrom && okTo && t > f
}

// severityRank is a severity's place from S0/P0 (0) down to S4/P4 (4), in
// any spelling NormalisePriority knows.
func severityRank(severity string) (int, bool) {
	p := NormalisePriority(severity)
	if len(p) != 2 || p[0] != 'P' || p[1] < '0' || p[1] > '4' {
		return 0, false
	}
	return int(p[1] - '0'), true
}

// isClosedCaseStatus reports whether a case.status_changed label means the
// case is finished. entity-service's labels end at "Closed"; ServiceNow may
// pass its own through, so a resolved or cancelled label counts too.
func isClosedCaseStatus(status string) bool {
	s := strings.ToLower(strings.TrimSpace(status))
	return s == "closed" || strings.Contains(s, "resolved") || strings.Contains(s, "cancel")
}

func normaliseEmail(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// parseEventTime reads an RFC 3339 instant an event carries; zero when it is
// absent or unreadable, which turns the check that uses it off.
func parseEventTime(raw string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(raw))
	if err != nil {
		return time.Time{}
	}
	return t
}

// severityChangeHandled reports whether this ladder already handled a severity
// change at or after changedAt: a replay, or an older change arriving late.
// Without changedAt, or when the record cannot be read, nothing is skipped.
func (e *Engine) severityChangeHandled(ctx context.Context, caseID string, changedAt time.Time) bool {
	if changedAt.IsZero() {
		return false
	}
	last, err := e.store.SeverityChangedAt(ctx, caseID)
	if err != nil {
		slog.WarnContext(ctx, "escalation: could not read the last severity change; handling this one",
			"incidentId", caseID, "ladder", ladderName(e.cfg.Kind), "err", err)
		return false
	}
	return !last.IsZero() && !changedAt.After(last)
}

// severityLockTTL bounds one case's severity lock between renewals: a holder
// that died delays the next change by at most this.
const severityLockTTL = 30 * time.Second

// severityLockRenew is how often a holder extends its lock. Handling can
// outlast the TTL -- building a plan makes sequential entity-service calls of
// up to 25s each -- so the lock is a lease renewed while the work runs.
var severityLockRenew = severityLockTTL / 3

// severityLockPoll is how often a waiting severity change retries the lock.
const severityLockPoll = 100 * time.Millisecond

// severityLockWait is how long a severity change waits for another handler of
// the same case before returning an error, so the consumer retries it.
var severityLockWait = 10 * time.Second

// lockCaseSeverity takes the case's severity lock for this ladder, waiting up
// to severityLockWait, and returns the context to do the work under and the
// function that releases the lock. The lock is renewed every
// severityLockRenew while held; if a renewal finds it lost (or cannot reach
// Redis), the returned context is cancelled, so the work's writes fail and
// the consumer retries instead of overwriting the chain of whoever holds the
// lock now. A Redis error taking the lock leaves the change unlocked, logged,
// as it was handled before the lock.
func (e *Engine) lockCaseSeverity(ctx context.Context, caseID string) (context.Context, func(), error) {
	buf := make([]byte, 8)
	_, _ = rand.Read(buf)
	token := hex.EncodeToString(buf)
	deadline := time.Now().Add(severityLockWait)
	for {
		ok, err := e.store.LockCaseSeverity(ctx, caseID, token, severityLockTTL)
		if err != nil {
			slog.WarnContext(ctx, "escalation: could not take the case's severity lock; handling without it",
				"incidentId", caseID, "ladder", ladderName(e.cfg.Kind), "err", err)
			return ctx, func() {}, nil
		}
		if ok {
			held, cancel := context.WithCancel(ctx)
			stop := make(chan struct{})
			renewed := make(chan struct{})
			go func() {
				defer close(renewed)
				e.renewCaseSeverity(held, cancel, stop, caseID, token)
			}()
			return held, func() {
				close(stop)
				<-renewed
				cancel()
				if err := e.store.UnlockCaseSeverity(context.WithoutCancel(ctx), caseID, token); err != nil {
					slog.WarnContext(ctx, "escalation: could not release the case's severity lock; it expires on its own",
						"incidentId", caseID, "ladder", ladderName(e.cfg.Kind), "err", err)
				}
			}, nil
		}
		if !time.Now().Before(deadline) {
			return nil, nil, fmt.Errorf("escalation: another severity change for case %s is still being handled", caseID)
		}
		select {
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		case <-time.After(severityLockPoll):
		}
	}
}

// renewCaseSeverity extends the case's severity lock every severityLockRenew
// until stop is closed, and cancels the holder's work once the lock is lost.
func (e *Engine) renewCaseSeverity(held context.Context, cancel context.CancelFunc, stop <-chan struct{}, caseID, token string) {
	tick := time.NewTicker(severityLockRenew)
	defer tick.Stop()
	for {
		select {
		case <-stop:
			return
		case <-held.Done():
			return
		case <-tick.C:
			ok, err := e.store.RenewCaseSeverity(held, caseID, token, severityLockTTL)
			if err == nil && ok {
				continue
			}
			slog.WarnContext(held, "escalation: lost the case's severity lock; abandoning this change so it is retried",
				"incidentId", caseID, "ladder", ladderName(e.cfg.Kind), "err", err)
			cancel()
			return
		}
	}
}

// rememberSeverityChange records the severity change this ladder just handled,
// so a replay is recognised after its chain has stopped and its state is gone.
// Best effort: a failed write only loses that protection.
func (e *Engine) rememberSeverityChange(ctx context.Context, caseID string, changedAt time.Time) {
	if changedAt.IsZero() {
		return
	}
	if err := e.store.SetSeverityChangedAt(ctx, caseID, changedAt); err != nil {
		slog.WarnContext(ctx, "escalation: could not record the severity change",
			"incidentId", caseID, "ladder", ladderName(e.cfg.Kind), "err", err)
	}
}

func containsFold(list []string, s string) bool {
	for _, v := range list {
		if strings.EqualFold(v, s) {
			return true
		}
	}
	return false
}
