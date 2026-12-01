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

// The product-internal page: a P0 GitHub issue filed from a customer case
// (case.github_issue_created, published by entity-service for P0 only) calls
// L1, then L2, then L3 of the internal team that owns the repository the
// issue was filed in, on internal.timing. The team is the one whose rota key
// is the repository's name (teamschedule_internal.go); its tiers come from
// the Team Schedule, or from its member list while no rota is marked.
//
// It is modelled on the SME page (sme.go): no engine of its own, it rides the
// SRE engine's ticker and store under its own key, so it never collides with
// the SRE chain an S0 case may be climbing under the case id. Unlike the SME
// page nothing stops it -- there is no "assigned" gesture for an issue -- so
// it rings its three rungs once each and ends, writing its summary onto the
// case as a work note.

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/events"
)

// HandleCaseGithubIssue places the internal page for case.github_issue_created;
// dispatch calls it from the main consumer. An error is returned only for what
// a retry can fix (Redis, the rota unreachable); everything else is logged
// and, where it concerns the case, written onto it. Only the SRE engine pages.
func (e *Engine) HandleCaseGithubIssue(ctx context.Context, p events.CaseGithubIssueCreatedPayload) error {
	if e.cfg.Kind != LadderSRE {
		return nil
	}
	log := slog.With("caseId", p.CaseID, "case", p.CaseNumber, "issueRepo", p.IssueRepo, "issueNumber", p.IssueNumber)
	if !e.cfg.Internal.Enabled {
		log.InfoContext(ctx, "escalation: internal paging is off (internal.enabled); ignoring the filed issue")
		return nil
	}
	if strings.TrimSpace(p.CaseID) == "" || p.IssueNumber <= 0 {
		log.WarnContext(ctx, "escalation: filed issue carries no case id or issue number; no internal page")
		return nil
	}
	finder, ok := e.resolver.(InternalTeamResolver)
	if !ok {
		log.WarnContext(ctx, "escalation: this resolver cannot read an internal rota; no internal page")
		return nil
	}
	team, label, found, err := finder.InternalTeam(ctx, p.IssueRepo)
	if err != nil {
		return fmt.Errorf("escalation: find the internal team for %s: %w", p.IssueRepo, err)
	}
	t := internalTrigger(p, team, label, e.clock())
	t.Routing.CallOnLeave = e.cfg.Internal.OnLeave.Calls()
	if !found {
		log.WarnContext(ctx, "escalation: no internal team owns this repository; no internal page")
		e.writeInternalNote(ctx, t, nil, "NO_INTERNAL_TEAM",
			fmt.Sprintf("no internal team for repository %s", orNone(p.IssueRepo)))
		return nil
	}
	_, err = e.startInternalLadder(ctx, t)
	return err
}

// internalLadderKey is the store key of the case's internal ladder for one
// issue: case, repository (lower-cased, as the team key is) and number. Not
// the case id -- an S0 case's SRE chain is stored under that -- and not the
// number alone, since two repositories can share one; with no '|', which
// ends a wake member's key.
func internalLadderKey(caseID, issueRepo string, issueNumber int) string {
	return caseID + ":ghissue:" + strings.ToLower(strings.TrimSpace(issueRepo)) + "#" + strconv.Itoa(issueNumber)
}

// internalPageTTL is how long a filed issue is remembered as paged, so a
// delivery that arrives after the ladder has run and been deleted does not
// page the team again.
const internalPageTTL = 7 * 24 * time.Hour

// internalPageMarker is the claim key that remembers a filed issue was paged.
func internalPageMarker(key string) string { return "internal:page:" + key }

// internalTrigger is the plan's trigger for a filed issue. The team the voice
// message names is the internal team; the product rides along for the note.
func internalTrigger(p events.CaseGithubIssueCreatedPayload, team, label string, at time.Time) Trigger {
	if label == "" {
		label = team
	}
	return Trigger{
		IncidentID:  p.CaseID,
		Number:      p.CaseNumber,
		WSO2CaseID:  p.WSO2CaseID,
		Title:       p.CaseTitle,
		Team:        label,
		Kind:        TriggerGithubIssue,
		At:          at,
		Priority:    "P0",
		Record:      RecordCase,
		IssueRepo:   p.IssueRepo,
		IssueNumber: p.IssueNumber,
		Routing: RoutingContext{
			Product:      p.Product,
			Ladder:       LadderInternal,
			InternalTeam: team,
			At:           at,
		},
	}
}

// startInternalLadder plans the internal ladder -- one call per rung, L1 to
// L3 of the team, on internal.timing -- and schedules it on the SRE engine's
// ticker. It reports whether anybody will be called; an error means a retry
// may do better.
func (e *Engine) startInternalLadder(ctx context.Context, t Trigger) (bool, error) {
	if len(e.internalNotifiers()) == 0 && e.cfg.CallSendingEnabled {
		slog.ErrorContext(ctx, "escalation: no call client for the internal page; nobody was contacted", "caseId", t.IncidentID)
		e.writeInternalNote(ctx, t, nil, "NO_CHANNEL", string(ChannelCall))
		return false, nil
	}
	plan, err := BuildPlan(ctx, t, e.policies, e.resolver, ChannelCall)
	if err != nil {
		return false, fmt.Errorf("escalation: plan the internal ladder for %s: %w", t.IncidentID, err)
	}
	e.applyInternalSafety(&plan)
	for _, is := range plan.Issues {
		if is.Reason == "RESOLVE_FAILED" {
			// A rung the rota could not be asked for, whatever the other
			// rungs resolved to: storing the plan would silently skip it,
			// so the record is retried instead.
			return false, fmt.Errorf("escalation: resolve the internal team on duty for %s: %s", t.IncidentID, is.Detail)
		}
		slog.WarnContext(ctx, "escalation: internal rung cannot be called",
			"caseId", t.IncidentID, "internalTeam", t.Routing.InternalTeam, "level", is.Level.String(), "reason", is.Reason)
	}
	if len(plan.Calls) == 0 {
		reason, detail := "NO_RECIPIENTS", fmt.Sprintf("nobody to call on internal team %s at %s", t.Routing.InternalTeam, istStamp(t.At))
		for _, is := range plan.Issues {
			if isPhoneProblem(is.Reason) {
				reason, detail = is.Reason, is.Detail
			}
		}
		slog.WarnContext(ctx, "escalation: nobody on the internal team can be paged; no internal page",
			"caseId", t.IncidentID, "internalTeam", t.Routing.InternalTeam, "reason", reason)
		e.writeInternalNote(ctx, t, nil, reason, detail)
		return false, nil
	}

	key := internalLadderKey(t.IncidentID, t.IssueRepo, t.IssueNumber)
	// STATE FIRST, MARKER SECOND. The ladder's state is deleted once it has
	// run, so a delivery arriving after that (a DLQ replay, an uncommitted
	// record after a rebalance) would plan it again: the marker outlives
	// the state and says "paged". Two Redis writes, so a crash between them
	// must leave something a redelivery can finish: with the state written
	// first, a redelivery finds it and resumes (taking the marker then);
	// written the other way round, a marker with no state would read as
	// "already paged" and the issue would never page anyone for seven days.
	st := LadderState{Plan: plan, Placed: make([]bool, len(plan.Calls))}
	created, err := e.store.Create(ctx, key, st)
	if err != nil {
		return false, fmt.Errorf("escalation: store the internal ladder for %s: %w", t.IncidentID, err)
	}
	if !created {
		// Still stored: a retry after a crash, or a redelivery while it
		// runs. Make sure its calls are scheduled rather than planning
		// another; the marker may or may not have been taken, so take it.
		if st, _, err = e.store.Get(ctx, key); err != nil {
			return false, fmt.Errorf("escalation: load the internal ladder for %s: %w", t.IncidentID, err)
		}
		if _, err := e.store.ClaimCall(ctx, internalPageMarker(key), internalPageTTL); err != nil {
			return false, fmt.Errorf("escalation: mark the internal page for %s: %w", t.IncidentID, err)
		}
	} else {
		fresh, err := e.store.ClaimCall(ctx, internalPageMarker(key), internalPageTTL)
		if err != nil {
			// The state stays: a retry finds it and takes the marker then.
			return false, fmt.Errorf("escalation: mark the internal page for %s: %w", t.IncidentID, err)
		}
		if !fresh {
			// Paged before and already run to the end: a late redelivery.
			if err := e.store.Delete(ctx, key); err != nil {
				slog.WarnContext(ctx, "escalation: could not drop the duplicate internal ladder", "caseId", t.IncidentID, "err", err)
			}
			slog.InfoContext(ctx, "escalation: ignored, this issue was already paged", "caseId", t.IncidentID, "issueNumber", t.IssueNumber)
			return true, nil
		}
	}
	if _, err := e.seedPendingWakes(ctx, key, st); err != nil {
		// State and marker stay: a retry resumes the stored ladder.
		return false, fmt.Errorf("escalation: schedule the internal ladder for %s: %w", t.IncidentID, err)
	}
	first := st.Plan.Calls[0].Recipient
	slog.InfoContext(ctx, "escalation: internal team paged",
		"caseId", t.IncidentID, "internalTeam", t.Routing.InternalTeam, "recipientId", first.LogID(),
		"shift", first.ShiftCode, "calls", len(st.Plan.Calls), "created", created)
	if created {
		e.writeInternalNote(ctx, t, &first, "", "")
	}
	return true, nil
}

// internalAnswerStop is what an answered call does to an internal ladder:
// stop its remaining rungs. Nil for every other ladder, which an answered
// call never changes (call_outcome.go). The internal page has no other stop
// signal -- there is no "assigned" gesture for a GitHub issue -- so the
// phone being picked up is taken as the page having reached someone. Needs
// the outcome watcher (ALERTING_CALL_OUTCOME_CHECK); without it every rung
// is rung.
func (e *Engine) internalAnswerStop(t Trigger) func(ctx context.Context) {
	if t.Routing.Ladder != LadderInternal {
		return nil
	}
	key := internalLadderKey(t.IncidentID, t.IssueRepo, t.IssueNumber)
	return func(ctx context.Context) {
		st, found, err := e.store.Get(ctx, key)
		if err != nil {
			slog.WarnContext(ctx, "escalation: answered internal call, but the ladder could not be read; its next rungs still ring",
				"caseId", t.IncidentID, "issueNumber", t.IssueNumber, "err", err)
			return
		}
		if !found || st.Cancelled != nil {
			return
		}
		if err := e.stopLadder(ctx, key, st, cancelAnswered); err != nil {
			slog.WarnContext(ctx, "escalation: answered internal call, but the ladder could not be stopped; its next rungs still ring",
				"caseId", t.IncidentID, "issueNumber", t.IssueNumber, "err", err)
			return
		}
		slog.InfoContext(ctx, "escalation: internal call answered; remaining rungs cancelled",
			"caseId", t.IncidentID, "issueNumber", t.IssueNumber, "placedCalls", st.PlacedCount())
	}
}

// internalNotifiers is the call notifier only: the ladder's own, narrowed to
// calls, so an engine on chat or log still writes the rungs down and never
// posts them to an SRE space.
func (e *Engine) internalNotifiers() []notifier {
	return withChannel(withoutChat(e.notifiers), e.cfg.Channel, ChannelCall)
}

// applyInternalSafety drops a call to a number internal.safety does not allow.
func (e *Engine) applyInternalSafety(plan *Plan) {
	kept := plan.Calls[:0]
	for _, c := range plan.Calls {
		switch {
		case c.Recipient.Phone != "" && !e.cfg.Internal.Dialable(c.Recipient.Phone):
			plan.Issues = append(plan.Issues, PlanIssue{Level: c.Level, At: c.At, Reason: PhoneNotAllowed, Detail: c.Recipient.Email})
		case c.Recipient.Phone == "":
			// BuildPlan has reported NO_NUMBER already.
		default:
			kept = append(kept, c)
		}
	}
	plan.Calls = kept
}

// writeInternalNote writes the page's outcome onto the case as a work note.
func (e *Engine) writeInternalNote(ctx context.Context, t Trigger, who *Recipient, failure, detail string) {
	const stamp = "2006-01-02 15:04:05"
	var b strings.Builder
	b.WriteString("Execution Summary Of the P0 GitHub Issue Page\n\n")
	b.WriteString(fmt.Sprintf("Issue filed: %s, %s #%d\n", t.At.Format(stamp), orNone(t.IssueRepo), t.IssueNumber))
	b.WriteString(fmt.Sprintf("Internal team: %s; product: %s\n\n", orNone(t.Routing.InternalTeam), orNone(t.Routing.Product)))
	switch {
	case who == nil:
		b.WriteString(fmt.Sprintf("[%s][INTERNAL][ERROR][%s][%s]", t.At.Format(stamp), failure, detail))
	case failure != "":
		b.WriteString(fmt.Sprintf("[%s][INTERNAL][ERROR][%s][%s]", t.At.Format(stamp), failure, who.Email))
	default:
		b.WriteString(fmt.Sprintf("[%s][INTERNAL][OK][Page via call][%s][shift %s]", t.At.Format(stamp), who.Email, orNone(who.ShiftCode)))
	}
	if e.notes == nil {
		slog.InfoContext(ctx, "escalation: no notes client configured; internal page summary not written back", "caseId", t.IncidentID)
		return
	}
	if err := e.notes.AppendCaseWorkNote(ctx, t.IncidentID, b.String()); err != nil {
		slog.ErrorContext(ctx, "escalation: could not write the internal page summary; it is lost for this case",
			"caseId", t.IncidentID, "error", err)
	}
}
