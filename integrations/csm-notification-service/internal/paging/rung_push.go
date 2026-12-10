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
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/notifications"
)

// The SRE rung push: a super app push notification per rung of an SRE
// incident's ladder, sent when the rung opens -- L1 at once, L2 at +5 min, L3
// at +10 min (agreed 2026-12-09) -- to the people that rung is for. A tap
// opens the incident in the CSM micro app, where "Assign to me" assigns it,
// and the assignment stops the ladder, pushes included.
//
// WHO. Everyone holding the rung's tier on the incident's rota, not just the
// one the call reaches: in the 12:00-15:00 IST overlap both zones' L1 get it
// (agreed 2026-12-09). Plus whoever the rung's call resolved to, which is how
// the leads an unstaffed rota's L3 rung calls get one too. Someone with no
// phone number still gets it: it needs only their email.
//
// WHY ITS OWN SCHEDULE, NOT A NOTIFIER, for the same reasons as the rung email
// (rung_email.go): a notifier delivers one attempt to one person, and a call
// plan drops anyone without a number. So the pushes are planned beside the
// calls from the same resolved rungs, keep their own wake entries on the same
// clock, and share the calls' stop.
//
// Only SRE incidents, not the customer cases the SRE ladder also climbs: the
// micro app opens incidents. It follows PUSH_SENDING_ENABLED, not
// CALL_SENDING_ENABLED, so silencing the phones leaves the pushes on.

// PlannedPush is one rung's push.
type PlannedPush struct {
	Level Level
	// At is when the rung opens: the first call of the same rung.
	At time.Time
	To []Recipient
}

// pushSender is notifications.PushClient's send, for testability.
type pushSender interface {
	SendPushEvent(ctx context.Context, ev notifications.PushEvent) error
}

// RungPushSending is the switch the rung push obeys.
type RungPushSending struct {
	// Enabled is PUSH_SENDING_ENABLED: false logs each push instead.
	Enabled bool
}

// TierHoldersResolver names everyone holding an SRE rung's tier, where
// Resolve names the one the rung calls. TeamScheduleResolver is one.
type TierHoldersResolver interface {
	TierHolders(ctx context.Context, level Level, rc RoutingContext) ([]Recipient, error)
}

// WithRungPush gives the engine its push sender. Without it there are no rung
// pushes.
func (e *Engine) WithRungPush(sender *notifications.PushClient, sending RungPushSending) *Engine {
	// Not assigned when nil, so the interface field stays a true nil.
	if sender != nil {
		e.pushes = sender
	}
	e.pushSending = sending
	return e
}

// pushWakeTag marks a wake member as a rung push ("<incidentId>|push|<n>"),
// as emailWakeTag does a rung email.
const pushWakeTag = "|push"

func pushWakeMember(incidentID string, index int) string {
	return wakeMember(incidentID+pushWakeTag, index)
}

// pushGiveUpAfter bounds the retries of a push the push service keeps failing
// transiently, so the ladder can still settle. A push this late is no longer
// news; the next rung's is.
const pushGiveUpAfter = 5 * time.Minute

// rungPushesOn reports whether this engine pushes the rungs of t.
func (e *Engine) rungPushesOn(t Trigger) bool {
	return e.cfg.Kind == LadderSRE && e.pushes != nil && !t.isCase()
}

// pushRungs are the rungs that get a push, in order.
var pushRungs = []Level{Level0, Level1, Level2, Level3}

// planPushes adds the rung pushes to a plan just built from got, what each
// rung resolved to. Called before applySafety, as planEmails is; safety's
// maxLevel is honoured here.
func (e *Engine) planPushes(ctx context.Context, plan *Plan, got map[Level][]Recipient) {
	t := plan.Trigger
	opens := rungOpenTimes(*plan)
	maxLevel := Level4
	if m := e.cfg.Ladder.Safety.MaxLevel; m != nil {
		maxLevel = Level(*m)
	}
	holders, _ := baseResolver(e.resolver).(TierHoldersResolver)
	for _, level := range pushRungs {
		at, ok := opens[level]
		if !ok || level > maxLevel {
			continue
		}
		var to []Recipient
		if holders != nil {
			// Whoever holds the tier when the rung opens, as BuildPlan asks
			// for the rung's call: at a handover that is the incoming holder.
			rc := t.Routing
			rc.At = at
			all, err := holders.TierHolders(ctx, level, rc)
			if err != nil {
				slog.WarnContext(ctx, "escalation: could not read the rung's tier holders; pushing the rung's call people",
					"incidentId", t.IncidentID, "level", level.String(), "err", err)
			}
			to = all
		}
		to = uniqueRecipients(append(to, got[level]...))
		if len(to) == 0 {
			continue
		}
		plan.Pushes = append(plan.Pushes, PlannedPush{Level: level, At: at, To: to})
	}
}

// pushDone reports whether rung push i has been sent or given up on.
func (s LadderState) pushDone(i int) bool {
	return i < len(s.PushSent) && s.PushSent[i]
}

// markPushDone records that rung push i was sent or given up on.
func (s *LadderState) markPushDone(i int) {
	if len(s.PushSent) < len(s.Plan.Pushes) {
		grown := make([]bool, len(s.Plan.Pushes))
		copy(grown, s.PushSent)
		s.PushSent = grown
	}
	s.PushSent[i] = true
}

// processDuePush sends one due rung push, in processDueEmail's order: claim,
// send, record, then drop the wake entry, so a crash after sending sends again
// rather than never.
func (e *Engine) processDuePush(ctx context.Context, incidentID string, index int, member string) error {
	st, found, err := e.store.Get(ctx, incidentID)
	if err != nil {
		return fmt.Errorf("escalation: load ladder for %s: %w", incidentID, err)
	}
	if !found || index >= len(st.Plan.Pushes) || st.Cancelled != nil || st.pushDone(index) {
		return e.store.RemoveWakes(ctx, member)
	}
	claim := fmt.Sprintf("%s@%d", member, st.Plan.Trigger.At.UnixNano())
	claimed, err := e.store.ClaimCall(ctx, claim, callClaimTTL)
	if err != nil {
		return fmt.Errorf("escalation: claim due push for %s: %w", incidentID, err)
	}
	if !claimed {
		return nil
	}

	push := st.Plan.Pushes[index]
	if err := e.sendRungPush(ctx, st.Plan.Trigger, push); err != nil {
		giveUp := isPermanent(err) || e.now().After(push.At.Add(pushGiveUpAfter))
		if !giveUp {
			if rerr := e.store.ReleaseCall(ctx, claim); rerr != nil {
				slog.WarnContext(ctx, "escalation: could not release a failed push's claim; it retries when the claim expires",
					"incidentId", incidentID, "err", rerr)
			}
			return fmt.Errorf("escalation: send %s push for %s: %w", push.Level, incidentID, err)
		}
		slog.ErrorContext(ctx, "escalation: rung push could not be sent; not retrying",
			"incidentId", incidentID, "level", push.Level.String(), "err", err)
	}

	// Re-read before writing: an assignment may have landed while the push
	// was in flight.
	fresh, stillRunning, err := e.store.Get(ctx, incidentID)
	if err != nil {
		return fmt.Errorf("escalation: reload ladder for %s: %w", incidentID, err)
	}
	if !stillRunning {
		return e.store.RemoveWakes(ctx, member)
	}
	if !sameChain(fresh.Plan.Trigger, st.Plan.Trigger) {
		// A replacement chain's push at this index has the same wake member
		// and is still to be sent: touch neither.
		return nil
	}
	if fresh.Cancelled != nil || index >= len(fresh.Plan.Pushes) {
		return e.store.RemoveWakes(ctx, member)
	}
	fresh.markPushDone(index)
	if err := e.store.Save(ctx, incidentID, fresh); err != nil {
		return fmt.Errorf("escalation: record sent push for %s: %w", incidentID, err)
	}
	if err := e.store.RemoveWakes(ctx, member); err != nil {
		return fmt.Errorf("escalation: clear sent push for %s: %w", incidentID, err)
	}
	if fresh.AllSettled() {
		// The push was the last thing left; end the ladder as processDue
		// would after its last call.
		e.writeNote(ctx, fresh.Plan, fresh.Placed, fresh.Failed, nil, "")
		e.postUnanswered(ctx, fresh)
		slog.WarnContext(ctx, "escalation: ladder exhausted without acknowledgement",
			"incidentId", incidentID, "priority", fresh.Plan.Trigger.Priority,
			"rule", fresh.Plan.Trigger.Routing.Rule(), "reachedLevel", fresh.ReachedLevel(),
			"placedCalls", fresh.PlacedCount())
		return e.store.Delete(ctx, incidentID)
	}
	return nil
}

// rungPushEvent is what a rung's push says. The first rung is news; a later
// one says the incident is still waiting and which tier it has reached.
func rungPushEvent(t Trigger, push PlannedPush) notifications.PushEvent {
	severity := strings.TrimSpace(t.Priority)
	if name, ok := severityNames[NormalisePriority(t.Priority)]; ok {
		severity = strings.ToUpper(name)
	}
	title := "New incident"
	if push.Level > Level0 {
		title = "Incident still unassigned"
	}
	if severity != "" {
		title += " · " + severity
	}
	body := strings.TrimSpace(t.Title)
	if n := strings.TrimSpace(t.Number); n != "" {
		body = joinDot(n, body)
	}
	if push.Level > Level0 {
		body = joinDot(body, "Escalated to "+push.Level.RoleIn(LadderSRE))
	}
	to := make([]string, 0, len(push.To))
	for _, r := range push.To {
		to = append(to, r.Email)
	}
	return notifications.PushEvent{
		Source:  notifications.PushSourceCSM,
		Target:  notifications.PushTarget{Users: to},
		Context: notifications.PushContext{Title: title, Body: body, IncidentID: t.IncidentID},
	}
}

// joinDot is "a · b", or whichever is not empty.
func joinDot(a, b string) string {
	switch {
	case a == "":
		return b
	case b == "":
		return a
	}
	return a + " · " + b
}

// sendRungPush sends one rung's push.
func (e *Engine) sendRungPush(ctx context.Context, t Trigger, push PlannedPush) error {
	ev := rungPushEvent(t, push)
	if !e.pushSending.Enabled {
		slog.InfoContext(ctx, "escalation: push sending disabled (PUSH_SENDING_ENABLED=false); rung push not sent",
			"incidentId", t.IncidentID, "level", push.Level.String(), "to", len(ev.Target.Users))
		return nil
	}
	// Counts only: this service never logs an address.
	slog.InfoContext(ctx, "escalation: sending rung push",
		"incidentId", t.IncidentID, "level", push.Level.String(), "to", len(ev.Target.Users))
	if err := e.pushes.SendPushEvent(ctx, ev); err != nil {
		return err
	}
	slog.InfoContext(ctx, "escalation: rung push sent",
		"incidentId", t.IncidentID, "level", push.Level.String(), "to", len(ev.Target.Users))
	return nil
}
