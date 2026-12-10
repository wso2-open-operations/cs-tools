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

// Package smegitissue calls an SME team when a CRE engineer opens a P0 Git
// issue from a case: L1, L2 and L3 of the team's SME roster, one level a
// round, with the team's leads as the fallback. The rules come from
// flows/sme.flow.yaml, the teams, leads and saved settings from entity-service
// (Rota Access and the Alert Settings SME tab), the roster from the Team
// Schedule, and the calls stop once the issue is taken on GitHub. Separate from internal/paging, whose ladders are driven by cases and
// incidents; what it shares is the Twilio client and entity-service's numbers.
package smegitissue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/flows"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/events"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/notifications"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/paging"
)

// Entity is what this package needs from entity-service.
type Entity interface {
	SMEGitIssueAlerts(ctx context.Context) ([]byte, error)
	// SMETierHolders is who holds L1, L2 and L3 on the team's SME roster at
	// that instant.
	SMETierHolders(ctx context.Context, at time.Time, teamKey string) (map[string][]paging.TierHolder, error)
	DialNumbers(ctx context.Context, emails []string) (map[string]paging.DialNumber, error)
	AppendCaseWorkNote(ctx context.Context, caseID, note string) error
}

// Caller places a voice call.
type Caller interface {
	MakeCall(ctx context.Context, to, message string) (notifications.Call, error)
}

// ChatSender posts the SME calls' Chat cards (channel "both") to a team's
// space, the team's name being the audience.
type ChatSender interface {
	SendSMEGitIssueRoundAlert(ctx context.Context, audience string, a notifications.SMEGitIssueRoundAlert) error
	SendSMEGitIssueEndedAlert(ctx context.Context, audience string, a notifications.SMEGitIssueEndedAlert) error
}

// CaseStateReader reads a case's state ("closed", "solution_proposed", ...)
// for the caseResolved stop rule.
type CaseStateReader interface {
	CaseState(ctx context.Context, caseID string) (string, error)
}

// Pager schedules and places the calls.
type Pager struct {
	rdb     *redis.Client
	entity  Entity
	caller  Caller
	github  IssueChecker // nil: no stop check, every round is called
	flow    flows.CaseGitIssues
	sending bool // CALL_SENDING_ENABLED
	now     func() time.Time
	// chat posts the "both" channel's cards; nil posts none. caseLink builds
	// a case's portal link for them.
	chat     ChatSender
	caseLink func(caseID string) string
	// stopLink builds the round card's "Stop calls" link from the schedule id.
	stopLink func(id string) string
	// cases reads the case for the caseResolved stop rule; nil reads none.
	cases CaseStateReader
}

// New builds a Pager. github may be nil (no token configured).
func New(rdb *redis.Client, entity Entity, caller Caller, github IssueChecker, flow flows.CaseGitIssues, callSending bool) *Pager {
	return &Pager{rdb: rdb, entity: entity, caller: caller, github: github, flow: flow, sending: callSending, now: time.Now}
}

// WithChat makes the "both" channel post a Chat card per round, and one when
// the calls end, to the team's own space. caseLink may be nil (no case link).
func (p *Pager) WithChat(chat ChatSender, caseLink func(caseID string) string) *Pager {
	p.chat, p.caseLink = chat, caseLink
	return p
}

// WithStopLink puts a "Stop calls" link on each round card: stopLink gets
// the schedule's id (owner/repo#n) and returns the portal's stop page, or "".
func (p *Pager) WithStopLink(stopLink func(id string) string) *Pager {
	p.stopLink = stopLink
	return p
}

// WithCaseState turns on the caseResolved stop rule (when the flow file lists
// it): a schedule whose case is closed, or has a solution proposed, ends.
func (p *Pager) WithCaseState(cases CaseStateReader) *Pager {
	p.cases = cases
	return p
}

// TickInterval is how often RunTicker looks for due schedules. It only decides
// how promptly a due step is picked up: the call times come from the flow file.
const TickInterval = 15 * time.Second

// Every key carries the hash tag {smegi}, so all of them hash to one cluster
// slot. The production Redis is sharded behind one endpoint and refuses a
// script whose keys span slots (CROSSSLOT); the schedule, adopt and finish
// scripts each touch several of these keys, the shared wake set included.
// The SME P0 issues are a handful at a time, so one slot holds them easily.
const (
	wakeKey     = "{smegi}:wake"
	statePrefix = "{smegi}:state:"
	pagePrefix  = "{smegi}:page:"
	// casePrefix holds the case a schedule adopted after it started: an issue
	// seen on GitHub is called before (or without) its case's own event, and
	// when that event comes the notes go on the case from then on.
	casePrefix = "{smegi}:case:"
	// nonePrefix marks that the "nobody is called" note was written for an
	// issue and case, so it is written once. It is not the schedule's marker:
	// a later event for the same issue that does find someone to call (one
	// carrying a product, say) still schedules the calls.
	nonePrefix = "{smegi}:none:"
	// stopPrefix marks a schedule stopped by hand (paging.stop_requested);
	// the value is the reason, and step ends the calls with it.
	stopPrefix   = "{smegi}:stop:"
	pageTTL      = 7 * 24 * time.Hour
	stateTTL     = 48 * time.Hour
	tickBatch    = 50
	stepDeadline = 2 * time.Minute
	// claimLease is how long a claimed schedule's wake entry is held off for
	// the replica that claimed it: past the step's deadline, so a step still
	// running is never taken twice, and short, so a schedule whose replica
	// died or could not store it is picked up again minutes later.
	claimLease = stepDeadline + time.Minute
)

// scheduleScript claims a new issue and stores its schedule in one step:
// the seven-day duplicate marker is written only with the schedule, so a
// crash can never leave the marker without the calls. The wake entry is
// written first: it is the one write that can fail (a key of another type),
// and a failure then leaves nothing behind. 1 scheduled, 0 a repeat.
var scheduleScript = redis.NewScript(`
if redis.call('EXISTS', KEYS[1]) == 1 then return 0 end
redis.call('ZADD', KEYS[3], ARGV[3], ARGV[4])
redis.call('SET', KEYS[2], ARGV[1], 'PX', ARGV[2])
redis.call('SET', KEYS[1], '1', 'PX', ARGV[5])
return 1`)

// adoptScript writes an adopted case's link only while the schedule exists,
// in one step: a schedule that ends in between can't leave a link (and a
// promised summary) behind. 1 adopted, 0 already adopted, -1 no schedule.
var adoptScript = redis.NewScript(`
if redis.call('EXISTS', KEYS[1]) == 0 then return -1 end
if redis.call('SET', KEYS[2], ARGV[1], 'NX', 'PX', ARGV[2]) then return 1 end
return 0`)

// finishScript ends a schedule: it reads the adopted case's link and the
// stop mark, and removes the schedule, the link, the mark and the wake entry
// in one step, returning {link, mark} (each false when none). A case adopting
// in between is then either in the returned link, so its summary is written,
// or refused because the schedule is gone; a stop made while the last round
// rang is returned, not deleted unread.
var finishScript = redis.NewScript(`
local link = redis.call('GET', KEYS[2])
local mark = redis.call('GET', KEYS[4])
redis.call('DEL', KEYS[1], KEYS[2], KEYS[4])
redis.call('ZREM', KEYS[3], ARGV[1])
return {link, mark}`)

// stopScript marks a running schedule stopped, in one step: an issue with no
// schedule is left unmarked, so a stop never holds back a later one, and a
// schedule made after the stop's cutoff is left running (a stop asked before
// it existed, delivered late: the stop and the issue events travel on
// different topics). Times are 19-digit Unix nanosecond strings, compared as
// strings: Lua numbers are doubles and would round them. A schedule with no
// scheduledOn (stored by an earlier build) was running when the stop was
// asked, so it is marked. 1 marked, 0 nothing running, 2 newer than the stop.
var stopScript = redis.NewScript(`
local raw = redis.call('GET', KEYS[1])
if not raw then return 0 end
local ok, st = pcall(cjson.decode, raw)
if ok and type(st) == 'table' and type(st.scheduledOn) == 'string'
  and #st.scheduledOn == #ARGV[3] and st.scheduledOn > ARGV[3] then
  return 2
end
redis.call('SET', KEYS[2], ARGV[1], 'PX', ARGV[2])
return 1`)

// manualStopPrefix starts the reason of calls stopped by hand; the log
// carries only it, since the rest is free text.
const manualStopPrefix = "stopped manually"

// Stop ends an issue's running calls by hand (paging.stop_requested), if they
// were scheduled at or before at, the stop's cutoff. The schedule is marked
// and its next step ends it with why, through finish (the case note and the
// ended card), before any further round is rung: within observe.checkEvery
// when the stop check is on, else at the next round's time. A round being
// rung at that moment finishes. id is owner/repo#n.
func (p *Pager) Stop(ctx context.Context, id, why string, at time.Time) error {
	id = strings.ToLower(strings.TrimSpace(id))
	n, err := stopScript.Run(ctx, p.rdb, []string{statePrefix + id, stopPrefix + id},
		manualStopPrefix+": "+why, stateTTL.Milliseconds(), nanoString(at)).Int()
	if err != nil {
		return fmt.Errorf("sme git issue: mark %s stopped: %w", id, err)
	}
	switch n {
	case 0:
		slog.InfoContext(ctx, "sme git issue: manual stop; no calls running for this issue", "ladder", id)
	case 2:
		slog.InfoContext(ctx, "sme git issue: manual stop is older than the running calls; left running", "ladder", id)
	default:
		slog.InfoContext(ctx, "sme git issue: calls marked stopped by hand; ended at the next step", "ladder", id)
	}
	return nil
}

// nanoString is t in Unix nanoseconds, 19 digits, so two compare as strings.
func nanoString(t time.Time) string {
	return fmt.Sprintf("%019d", t.UnixNano())
}

// loggedWhy is an end reason as the log carries it.
func loggedWhy(why string) string {
	if strings.HasPrefix(why, manualStopPrefix) {
		return manualStopPrefix
	}
	return why
}

// claimScript leases a due schedule to this replica: its wake entry moves to
// now + the lease, only while it is still due, so one replica acts on it and
// the entry is never removed before the next round is stored.
var claimScript = redis.NewScript(`
local s = redis.call('ZSCORE', KEYS[1], ARGV[1])
if s and tonumber(s) <= tonumber(ARGV[2]) then
  redis.call('ZADD', KEYS[1], ARGV[3], ARGV[1])
  return 1
end
return 0`)

// issuePriority is the event's priority, upper case; empty (an older
// publisher, or a schedule stored before P1-P3 could call) is P0.
func issuePriority(p string) string {
	if p = strings.ToUpper(strings.TrimSpace(p)); p == "" {
		return "P0"
	}
	return p
}

// priorityOn reports whether an issue of this priority calls: P0 always,
// P1-P3 only when switched on in the saved settings.
func priorityOn(on []string, p string) bool {
	p = issuePriority(p)
	if p == "P0" {
		return true
	}
	for _, x := range on {
		if strings.EqualFold(strings.TrimSpace(x), p) {
			return true
		}
	}
	return false
}

func ladderID(repository string, number int) string {
	return fmt.Sprintf("%s#%d", strings.ToLower(repository), number)
}

// lead is one person a round calls.
type lead struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

// ladder is one issue's schedule, kept in Redis.
type ladder struct {
	ID          string `json:"id"`
	CaseID      string `json:"caseId"`
	CaseNumber  string `json:"caseNumber"`
	Repository  string `json:"repository"`
	IssueNumber int    `json:"issueNumber"`
	IssueURL    string `json:"issueUrl"`
	// Priority is the issue's priority when scheduled, for the notes. Empty
	// on a schedule stored before P1-P3 could call: it was a P0.
	Priority string `json:"priority,omitempty"`
	Team     string `json:"team"`
	// TeamKey is the team's key, whose SME roster each round reads: round
	// n calls whoever holds Ln. Empty on a schedule stored before the
	// roster, which calls its Leads every round as it did then.
	TeamKey string `json:"teamKey,omitempty"`
	// Leads are the team's leads for the issue's product: the fallback when
	// nobody is rostered, or nobody holds L3.
	Leads    []lead    `json:"leads"`
	Channel  string    `json:"channel"`
	OpenedOn time.Time `json:"openedOn"`
	// ScheduledOn is when this schedule was made, Unix nanoseconds as a
	// 19-digit string (nanoString), which a manual stop's cutoff is compared
	// with in Lua. Empty on a schedule stored by an earlier build.
	ScheduledOn string        `json:"scheduledOn,omitempty"`
	Times       []int64       `json:"times"` // seconds after OpenedOn
	Round       int           `json:"round"` // the next round to call
	Log         []string      `json:"log"`
	CheckEvery  time.Duration `json:"checkEvery"`
}

// The saved Alert Settings, as entity-service returns them.
type savedAlerts struct {
	Teams []struct {
		Key        string   `json:"key"`
		Name       string   `json:"name"`
		Repository string   `json:"repository"`
		Products   []string `json:"products"`
		Leads      []struct {
			Name     string   `json:"name"`
			Email    string   `json:"email"`
			Products []string `json:"products"`
		} `json:"leads"`
	} `json:"teams"`
	Settings struct {
		Enabled            bool   `json:"enabled"`
		Channel            string `json:"channel"`
		InitialWaitMinutes int    `json:"initialWaitMinutes"`
		IntervalMinutes    int    `json:"intervalMinutes"`
		Rounds             int    `json:"rounds"`
		// Priorities are those switched on: P0 always calls, P1-P3 only when
		// listed here. Absent (an older entity-service) means P0 only.
		Priorities []string `json:"priorities"`
	} `json:"settings"`
}

// leadsFor: the leads named for the product, else the all-products leads.
func leadsFor(product string, leads []lead, products [][]string) []lead {
	p := strings.ToLower(strings.TrimSpace(product))
	var own, all []lead
	for i, l := range leads {
		if len(products[i]) == 0 {
			all = append(all, l)
			continue
		}
		for _, x := range products[i] {
			if p != "" && strings.ToLower(x) == p {
				own = append(own, l)
				break
			}
		}
	}
	if len(own) > 0 {
		return own
	}
	return all
}

// teamLeads is the event's team (the one owning its repository) and that
// team's leads for the event's product (leadsFor); found is false when no
// team owns the repository.
func teamLeads(saved savedAlerts, ev events.CaseGitHubIssueOpenedPayload) (name, key string, leads []lead, found bool) {
	for _, t := range saved.Teams {
		if !strings.EqualFold(t.Repository, ev.Repository) {
			continue
		}
		var all []lead
		var prods [][]string
		for _, x := range t.Leads {
			all = append(all, lead{Name: x.Name, Email: strings.ToLower(strings.TrimSpace(x.Email))})
			prods = append(prods, x.Products)
		}
		name, key, leads, found = t.Name, strings.ToLower(strings.TrimSpace(t.Key)), leadsFor(ev.ProductName, all, prods), true
	}
	return name, key, leads, found
}

// HandleOpened starts the calls for a P0 issue. An error is retried (the
// record redelivered); a reason not to call is logged and acknowledged.
func (p *Pager) HandleOpened(ctx context.Context, ev events.CaseGitHubIssueOpenedPayload) error {
	logAttrs := []any{"caseId", ev.CaseID, "repository", ev.Repository, "issue", ev.IssueNumber}
	if !p.flow.Matches(ev.Priority) {
		slog.InfoContext(ctx, "sme git issue: not a priority that calls; recorded only", append(logAttrs, "priority", ev.Priority)...)
		return nil
	}
	raw, err := p.entity.SMEGitIssueAlerts(ctx)
	if err != nil {
		return fmt.Errorf("sme git issue: read the SME alert settings: %w", err)
	}
	var saved savedAlerts
	if err := json.Unmarshal(raw, &saved); err != nil {
		return fmt.Errorf("sme git issue: decode the SME alert settings: %w", err)
	}
	if !saved.Settings.Enabled {
		slog.InfoContext(ctx, "sme git issue: calls for case Git issues are switched off", logAttrs...)
		return nil
	}
	// Nothing is stored for a priority that is off, so the same issue raised
	// to a priority that is on is scheduled then. The switch only decides
	// whether calls start: a schedule already running for the issue (its
	// priority switched off since) still adopts the case, so the case gets
	// its notes, and its product's leads as with the priority on.
	if !priorityOn(saved.Settings.Priorities, ev.Priority) {
		_, _, leads, _ := teamLeads(saved, ev)
		if adopted, err := p.adoptIntoRunning(ctx, ev, leads); adopted || err != nil {
			return err
		}
		slog.InfoContext(ctx, "sme git issue: calls for this priority are switched off; recorded only", append(logAttrs, "priority", issuePriority(ev.Priority))...)
		return nil
	}
	sched, channel, ignored := p.flow.Effective(flows.Schedule{
		InitialWait: flows.Duration(time.Duration(saved.Settings.InitialWaitMinutes) * time.Minute),
		Interval:    flows.Duration(time.Duration(saved.Settings.IntervalMinutes) * time.Minute),
	}, saved.Settings.Channel)
	if len(ignored) > 0 {
		slog.WarnContext(ctx, "sme git issue: saved settings outside the flow file's limits; the file's are used", append(logAttrs, "ignored", ignored)...)
	}
	opened, err := time.Parse(time.RFC3339, ev.OpenedOn)
	if err != nil {
		return fmt.Errorf("sme git issue: openedOn: %w", err)
	}

	id := ladderID(ev.Repository, ev.IssueNumber)
	l := ladder{ID: id, CaseID: ev.CaseID, CaseNumber: ev.CaseNumber, Repository: ev.Repository,
		IssueNumber: ev.IssueNumber, IssueURL: ev.IssueURL, Priority: issuePriority(ev.Priority), Channel: channel, OpenedOn: opened,
		ScheduledOn: nanoString(p.now()), CheckEvery: p.flow.Observe.CheckEvery.D()}
	for _, t := range sched.CallTimes() {
		l.Times = append(l.Times, int64(t/time.Second))
	}
	var found bool
	l.Team, l.TeamKey, l.Leads, found = teamLeads(saved, ev)
	if !found {
		// Calls already scheduled for this issue (from its GitHub event) go
		// on: the case is adopted, not told nobody is called. A team with no
		// lead is still scheduled: its roster may have someone on.
		if adopted, err := p.adoptIntoRunning(ctx, ev, nil); adopted || err != nil {
			return err
		}
		// Nobody to call: the note is written once per issue and case.
		first, err := p.rdb.SetNX(ctx, nonePrefix+id+"|"+ev.CaseID, "1", pageTTL).Result()
		if err != nil {
			return fmt.Errorf("sme git issue: claim the issue: %w", err)
		}
		if !first {
			slog.InfoContext(ctx, "sme git issue: already handled this issue; ignoring the repeat", logAttrs...)
			return nil
		}
		slog.InfoContext(ctx, "sme git issue: no SME team owns the repository; nobody called", logAttrs...)
		p.note(ctx, ev.CaseID, fmt.Sprintf("SME call alerts: no SME team owns %s, so nobody is called for %s Git issue %s (NO_SME_TEAM).", ev.Repository, issuePriority(ev.Priority), ev.IssueURL))
		return nil
	}
	state, err := json.Marshal(l)
	if err != nil {
		return fmt.Errorf("sme git issue: encode the schedule: %w", err)
	}
	scheduled, err := scheduleScript.Run(ctx, p.rdb, []string{pagePrefix + id, statePrefix + id, wakeKey},
		state, stateTTL.Milliseconds(), p.nextWake(l).Unix(), id, pageTTL.Milliseconds()).Int()
	if err != nil {
		// Nothing was claimed: the marker is written last, with the schedule.
		return fmt.Errorf("sme git issue: store the schedule: %w", err)
	}
	if scheduled == 0 {
		slog.InfoContext(ctx, "sme git issue: already scheduled for this issue; ignoring the repeat", logAttrs...)
		if ev.CaseID != "" {
			return p.adoptCase(ctx, id, ev, l.Leads)
		}
		return nil
	}
	p.note(ctx, ev.CaseID, fmt.Sprintf("SME call alerts scheduled for %s Git issue %s: %s, after it was opened (%s). %s",
		l.Priority, ev.IssueURL, whoAndWhen(l), channel, p.stopRule()))
	slog.InfoContext(ctx, "sme git issue: calls scheduled", append(logAttrs, "team", l.Team, "leads", len(l.Leads), "rounds", len(l.Times))...)
	return nil
}

// adoptIntoRunning adopts the event's case into the schedule already stored
// for its issue, with leads as the case's product leads (adoptCase); adopted
// is false when the event has no case or the issue has no schedule.
func (p *Pager) adoptIntoRunning(ctx context.Context, ev events.CaseGitHubIssueOpenedPayload, leads []lead) (bool, error) {
	if ev.CaseID == "" {
		return false, nil
	}
	id := ladderID(ev.Repository, ev.IssueNumber)
	n, err := p.rdb.Exists(ctx, statePrefix+id).Result()
	if err != nil {
		return false, fmt.Errorf("sme git issue: look for a schedule: %w", err)
	}
	if n == 0 {
		return false, nil
	}
	return true, p.adoptCase(ctx, id, ev, leads)
}

// spokenPriority is the priority as the call says it: "P two" for P2.
func spokenPriority(p string) string {
	p = issuePriority(p)
	words := map[string]string{"P0": "P zero", "P1": "P one", "P2": "P two", "P3": "P three"}
	if w, ok := words[p]; ok {
		return w
	}
	return p
}

// stopRuleText is what ends the calls, as the case notes say it.
const stopRuleText = "They stop when the issue is assigned and In Progress on its project board, or is closed."

// caseStopText is added to stopRuleText while the caseResolved rule is on.
const caseStopText = " They also stop when the case is closed or a solution is proposed on it."

// stopRule is the stop rule as the notes state it.
func (p *Pager) stopRule() string {
	if p.casesStop() {
		return stopRuleText + caseStopText
	}
	return stopRuleText
}

// casesStop reports whether the caseResolved stop rule is on: the flow file
// lists it and a case reader is wired.
func (p *Pager) casesStop() bool {
	return p.cases != nil && p.flow.StopsWhen("caseResolved")
}

// caseResolvedReason is why a case in this state ends the calls; empty when
// it does not. entity-service sends the state in snake case ("closed",
// "solution_proposed"); a label ("Solution Proposed") is read the same way.
func caseResolvedReason(state string) string {
	switch strings.ReplaceAll(strings.ToLower(strings.TrimSpace(state)), " ", "_") {
	case "closed":
		return "the case was closed"
	case "solution_proposed":
		return "a solution was proposed on the case"
	}
	return ""
}

// whoAndWhen says who each round calls and when: for a roster schedule, the
// level holders and the leads as the fallback; for an older one, its leads.
func whoAndWhen(l ladder) string {
	if l.TeamKey == "" {
		return fmt.Sprintf("%s lead(s) %s, at %s", l.Team, names(l.Leads), minutesList(l.Times))
	}
	levels := make([]string, 0, len(l.Times))
	for i, t := range l.Times {
		levels = append(levels, fmt.Sprintf("L%d at %d min", i+1, t/60))
	}
	when := strings.Join(levels, ", ")
	if i := strings.LastIndex(when, ", "); i >= 0 {
		when = when[:i] + " and " + when[i+2:]
	}
	fallback := "lead(s) " + names(l.Leads) + " when nobody is rostered or nobody holds L3"
	if len(l.Leads) == 0 {
		fallback = "no SME lead to fall back on when nobody is rostered or nobody holds L3"
	}
	return fmt.Sprintf("the %s SME roster, whoever holds the level then, %s; %s", l.Team, when, fallback)
}

func names(ls []lead) string {
	out := make([]string, 0, len(ls))
	for _, l := range ls {
		if l.Name != "" {
			out = append(out, l.Name)
		} else {
			out = append(out, "a lead")
		}
	}
	return strings.Join(out, ", ")
}

func minutesList(times []int64) string {
	out := make([]string, 0, len(times))
	for _, t := range times {
		out = append(out, fmt.Sprintf("%d", t/60))
	}
	return strings.Join(out, ", ") + " min"
}

// nextWake is the next round's time, or sooner for the stop check.
func (p *Pager) nextWake(l ladder) time.Time {
	at := l.OpenedOn.Add(time.Duration(l.Times[l.Round]) * time.Second)
	if p.github != nil && l.CheckEvery > 0 {
		if c := p.now().Add(l.CheckEvery); c.Before(at) {
			return c
		}
	}
	return at
}

// save stores the schedule and then its next wake; until the wake is stored
// the claim's lease keeps the schedule reachable.
func (p *Pager) save(ctx context.Context, l ladder, wake time.Time) error {
	if err := p.saveState(ctx, l); err != nil {
		return err
	}
	return p.rdb.ZAdd(ctx, wakeKey, redis.Z{Score: float64(wake.Unix()), Member: l.ID}).Err()
}

func (p *Pager) saveState(ctx context.Context, l ladder) error {
	raw, err := json.Marshal(l)
	if err != nil {
		return err
	}
	return p.rdb.Set(ctx, statePrefix+l.ID, raw, stateTTL).Err()
}

// adoptCase gives a schedule started with no case (the issue was seen on
// GitHub first) the case of a later event for the same issue: the first case
// to come is kept, and it gets the "scheduled" note now and the summary at
// the end. A schedule that already has a case, or has ended, is left alone.
func (p *Pager) adoptCase(ctx context.Context, id string, ev events.CaseGitHubIssueOpenedPayload, leads []lead) error {
	raw, err := p.rdb.Get(ctx, statePrefix+id).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("sme git issue: read the schedule to adopt its case: %w", err)
	}
	var l ladder
	if err := json.Unmarshal(raw, &l); err != nil || l.CaseID != "" {
		return nil
	}
	// The case names the product, so its leads are the ones to call: the
	// GitHub event had none and called the all-products leads. A product
	// with no lead of its own keeps the schedule's leads.
	link := caseLink{CaseID: ev.CaseID, CaseNumber: ev.CaseNumber}
	if strings.TrimSpace(ev.ProductName) != "" && len(leads) > 0 {
		link.Leads = leads
		l.Leads = leads
	}
	raw, err = json.Marshal(link)
	if err != nil {
		return err
	}
	adopted, err := adoptScript.Run(ctx, p.rdb, []string{statePrefix + id, casePrefix + id}, raw, stateTTL.Milliseconds()).Int()
	if err != nil {
		return fmt.Errorf("sme git issue: adopt the case: %w", err)
	}
	if adopted != 1 {
		// Already adopted, or the schedule ended meanwhile: nothing to promise.
		return nil
	}
	p.note(ctx, ev.CaseID, fmt.Sprintf("SME call alerts were already scheduled for %s Git issue %s, seen on GitHub: %s, after it was seen (%s). The summary will be written here when they end.",
		issuePriority(l.Priority), l.IssueURL, whoAndWhen(l), l.Channel))
	slog.InfoContext(ctx, "sme git issue: schedule adopted the case", "ladder", id, "caseId", ev.CaseID)
	return nil
}

// caseLink is the case a schedule adopted (casePrefix), and the leads its
// product picks when that differs from the GitHub event's choice.
type caseLink struct {
	CaseID     string `json:"caseId"`
	CaseNumber string `json:"caseNumber"`
	Leads      []lead `json:"leads,omitempty"`
}

// withAdoptedCase fills in the case a schedule adopted after it started, and
// the leads its product picked. No link is not an error; a link that cannot
// be read is: carrying on would call the schedule's own leads instead of the
// case's, so the step waits for the claim's lease to lapse and tries again.
func (p *Pager) withAdoptedCase(ctx context.Context, l *ladder) error {
	if l.CaseID != "" {
		return nil
	}
	raw, err := p.rdb.Get(ctx, casePrefix+l.ID).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("sme git issue: read the adopted case: %w", err)
	}
	var c caseLink
	if json.Unmarshal(raw, &c) == nil {
		l.CaseID, l.CaseNumber = c.CaseID, c.CaseNumber
		if len(c.Leads) > 0 {
			l.Leads = c.Leads
		}
	}
	return nil
}

// note writes a work note on the case; an issue with no case is recorded in
// the log lines only.
func (p *Pager) note(ctx context.Context, caseID, text string) {
	if caseID == "" {
		return
	}
	if err := p.entity.AppendCaseWorkNote(context.WithoutCancel(ctx), caseID, text); err != nil {
		slog.WarnContext(ctx, "sme git issue: could not write the case work note", append([]any{"caseId", caseID}, errAttrs(err)...)...)
	}
}

// RunTicker processes due schedules every interval until ctx ends.
func (p *Pager) RunTicker(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := p.Tick(ctx); err != nil {
				slog.ErrorContext(ctx, "sme git issue: tick failed", "err", err)
			}
		}
	}
}

// Tick handles every schedule due now. A schedule is claimed by leasing its
// wake entry (claimScript), so one replica acts on it. The entry stays in the
// index until the next wake is stored, so a store that fails, or a replica
// that dies mid-step, leaves the schedule to be picked up when the lease
// ends; a round is marked called before it is placed, so a recovery never
// rings the same round twice and never loses the rounds after it.
func (p *Pager) Tick(ctx context.Context) error {
	due, err := p.rdb.ZRangeByScore(ctx, wakeKey, &redis.ZRangeBy{
		Min: "-inf", Max: fmt.Sprintf("%d", p.now().Unix()), Count: tickBatch,
	}).Result()
	if err != nil {
		return fmt.Errorf("sme git issue: read due schedules: %w", err)
	}
	for _, id := range due {
		if !p.claim(ctx, id) {
			continue
		}
		sctx, cancel := context.WithTimeout(ctx, stepDeadline)
		p.step(sctx, id)
		cancel()
	}
	return nil
}

// claim takes a due schedule for this replica: true only for the one lease
// that found it still due, so two replicas reading the same due list never
// both act.
func (p *Pager) claim(ctx context.Context, id string) bool {
	now := p.now()
	n, err := claimScript.Run(ctx, p.rdb, []string{wakeKey}, id, now.Unix(), now.Add(claimLease).Unix()).Int()
	if err != nil {
		slog.ErrorContext(ctx, "sme git issue: claim a due schedule failed", append([]any{"ladder", id}, errAttrs(err)...)...)
		return false
	}
	return n == 1
}

func (p *Pager) step(ctx context.Context, id string) {
	raw, err := p.rdb.Get(ctx, statePrefix+id).Bytes()
	if errors.Is(err, redis.Nil) {
		// Ended, or expired: nothing left to wake for.
		_ = p.rdb.ZRem(ctx, wakeKey, id).Err()
		return
	}
	if err != nil {
		slog.ErrorContext(ctx, "sme git issue: read schedule; tried again when the claim lapses", append([]any{"ladder", id}, errAttrs(err)...)...)
		return
	}
	var l ladder
	if err := json.Unmarshal(raw, &l); err != nil || len(l.Times) == 0 {
		slog.ErrorContext(ctx, "sme git issue: unreadable schedule; dropped", "ladder", id)
		_ = p.rdb.Del(ctx, statePrefix+id).Err()
		_ = p.rdb.ZRem(ctx, wakeKey, id).Err()
		return
	}
	if err := p.withAdoptedCase(ctx, &l); err != nil {
		slog.ErrorContext(ctx, "sme git issue: could not read the adopted case; tried again when the claim lapses", append([]any{"ladder", id}, errAttrs(err)...)...)
		return
	}
	switch why, err := p.rdb.Get(ctx, stopPrefix+id).Result(); {
	case err == nil:
		p.finish(ctx, l, why)
		return
	case !errors.Is(err, redis.Nil):
		// An accepted stop must not be skipped by one failed read: the
		// claim lapses and the step is tried again.
		slog.ErrorContext(ctx, "sme git issue: could not read the stop mark; tried again when the claim lapses", append([]any{"ladder", id}, errAttrs(err)...)...)
		return
	}
	if l.Round >= len(l.Times) {
		// The last round was placed but its end was not stored.
		p.finish(ctx, l, fmt.Sprintf("all %d rounds completed and nobody took the issue", len(l.Times)))
		return
	}
	if p.github != nil {
		st, err := p.github.Check(ctx, l.Repository, l.IssueNumber, l.OpenedOn)
		switch {
		case err != nil:
			// A failed check never stops the calls; it is tried again.
			slog.WarnContext(ctx, "sme git issue: stop check failed; carrying on", append([]any{"ladder", id}, errAttrs(err)...)...)
		case st.Closed:
			p.finish(ctx, l, "the issue was closed")
			return
		case st.Taken:
			p.finish(ctx, l, "the issue was taken on GitHub (assigned to "+st.TakenBy+" and In Progress)")
			return
		}
		// A case may have been adopted while GitHub was being checked: its
		// leads are the ones this round calls.
		if err := p.withAdoptedCase(ctx, &l); err != nil {
			slog.ErrorContext(ctx, "sme git issue: could not read the adopted case; tried again when the claim lapses", append([]any{"ladder", id}, errAttrs(err)...)...)
			return
		}
	}
	if p.casesStop() && l.CaseID != "" {
		state, err := p.cases.CaseState(ctx, l.CaseID)
		if err != nil {
			// A failed read never stops the calls; it is tried again.
			slog.WarnContext(ctx, "sme git issue: case check failed; carrying on", append([]any{"ladder", id, "caseId", l.CaseID}, errAttrs(err)...)...)
		} else if why := caseResolvedReason(state); why != "" {
			p.finish(ctx, l, why)
			return
		}
	}
	if !p.now().Before(l.OpenedOn.Add(time.Duration(l.Times[l.Round]) * time.Second)) {
		// The checks above take time: a stop that landed meanwhile ends the
		// calls before this round rings.
		switch why, err := p.rdb.Get(ctx, stopPrefix+id).Result(); {
		case err == nil:
			p.finish(ctx, l, why)
			return
		case !errors.Is(err, redis.Nil):
			slog.ErrorContext(ctx, "sme git issue: could not read the stop mark; tried again when the claim lapses", append([]any{"ladder", id}, errAttrs(err)...)...)
			return
		}
		round := l.Round + 1
		// Marked placed before anyone is rung: if the result below cannot
		// be stored, the schedule resumes at the next round, not this one.
		placed := l
		placed.Round = round
		placed.Log = append(append([]string(nil), l.Log...), fmt.Sprintf("round %d at %s: placed, result not recorded", round, p.now().UTC().Format("15:04 UTC")))
		if err := p.saveState(ctx, placed); err != nil {
			slog.ErrorContext(ctx, "sme git issue: could not mark the round placed; tried again when the claim lapses", append([]any{"ladder", id, "round", round}, errAttrs(err)...)...)
			return
		}
		l.Log = append(l.Log, p.callRound(ctx, l))
		l.Round = round
		if l.Round >= len(l.Times) {
			p.finish(ctx, l, fmt.Sprintf("all %d rounds completed and nobody took the issue", len(l.Times)))
			return
		}
	}
	if err := p.save(ctx, l, p.nextWake(l)); err != nil {
		slog.ErrorContext(ctx, "sme git issue: could not store the schedule; tried again when the claim lapses", append([]any{"ladder", id}, errAttrs(err)...)...)
	}
}

// callRound rings the round after l.Round, posts its Chat card (channel
// "both"), and returns its log line.
func (p *Pager) callRound(ctx context.Context, l ladder) string {
	round := l.Round + 1
	label, who, skip, planned := p.roundTargets(ctx, l)
	line, skip, reached := p.ringRound(ctx, l, round, label, who, skip, planned)
	p.postRound(ctx, l, round, label, reached, skip)
	return line
}

// postsChat reports whether the schedule posts Chat cards: channel "both",
// with a sender wired and a team to post to.
func (p *Pager) postsChat(l ladder) bool {
	return l.Channel == "both" && p.chat != nil && strings.TrimSpace(l.Team) != ""
}

func (p *Pager) linkOf(caseID string) string {
	if caseID == "" || p.caseLink == nil {
		return ""
	}
	return p.caseLink(caseID)
}

// postRound posts the round's card to the team's space, naming the people
// reached (rung, or logged when nobody is rung). A card that cannot be posted
// is logged and changes nothing: the calls are the alert.
func (p *Pager) postRound(ctx context.Context, l ladder, round int, label string, reached []lead, skip string) {
	if !p.postsChat(l) {
		return
	}
	a := notifications.SMEGitIssueRoundAlert{Repository: l.Repository, IssueNumber: l.IssueNumber, IssueURL: l.IssueURL,
		Priority: issuePriority(l.Priority), Team: l.Team, CaseNumber: l.CaseNumber, CaseLink: p.linkOf(l.CaseID),
		Round: round, Rounds: len(l.Times), Level: label, Skipped: skip}
	if p.stopLink != nil {
		a.StopLink = p.stopLink(l.ID)
	}
	if skip == "" {
		for _, x := range reached {
			name := strings.TrimSpace(x.Name)
			if name == "" {
				name = "someone with no name"
			}
			a.Called = append(a.Called, name)
		}
	}
	if err := p.chat.SendSMEGitIssueRoundAlert(ctx, l.Team, a); err != nil {
		slog.WarnContext(ctx, "sme git issue: Chat card not posted", append([]any{"ladder", l.ID, "round", round}, errAttrs(err)...)...)
	}
}

// ringRound calls the round's people and returns its log line, why it called
// nobody when that turned out only now (the numbers could not be read, nobody
// has one, every call failed), and the people reached: rung, or logged when
// nobody is rung.
func (p *Pager) ringRound(ctx context.Context, l ladder, round int, label string, who []lead, skip string, planned bool) (string, string, []lead) {
	head := fmt.Sprintf("round %d (%s) at %s", round, label, p.now().UTC().Format("15:04 UTC"))
	if l.TeamKey == "" {
		head = fmt.Sprintf("round %d at %s", round, p.now().UTC().Format("15:04 UTC"))
	}
	// Logged, not only kept in the schedule: the schedule is deleted when the
	// calls end, so for an issue with no case this line is the only record
	// that a P0 round called nobody, and why.
	nobody := func(reason string) {
		attrs := []any{"ladder", l.ID, "case", l.CaseID, "repository", l.Repository, "issue", l.IssueNumber,
			"round", round, "rounds", len(l.Times), "lastRound", round >= len(l.Times), "reason", reason}
		if planned {
			slog.InfoContext(ctx, "sme git issue: round skipped", attrs...)
		} else {
			slog.WarnContext(ctx, "sme git issue: nobody called this round", attrs...)
		}
	}
	if skip != "" {
		nobody(skip)
		return head + ": " + skip, skip, nil
	}
	emails := make([]string, 0, len(who))
	for _, x := range who {
		emails = append(emails, x.Email)
	}
	numbers, err := p.entity.DialNumbers(ctx, emails)
	if err != nil {
		slog.WarnContext(ctx, "sme git issue: number lookup failed; nobody called this round", append([]any{"ladder", l.ID, "round", round}, errAttrs(err)...)...)
		return fmt.Sprintf("round %d: numbers could not be read; nobody called", round), "the phone numbers could not be read; nobody called", nil
	}
	from := "from case " + l.CaseNumber
	if l.CaseNumber == "" {
		from = fmt.Sprintf("on GitHub, issue number %d", l.IssueNumber)
	}
	msg := fmt.Sprintf("%s Support Alert. A %s GitHub issue was opened for the %s team %s. Please assign the issue to yourself and set it to In Progress to stop these calls.",
		notifications.CompanyName(), spokenPriority(l.Priority), l.Team, from)
	var reached []lead
	missing, failed := 0, 0
	for _, x := range who {
		n, ok := numbers[x.Email]
		switch {
		case !ok || n.Number == "":
			missing++
		case l.Channel == "log" || !p.sending || p.caller == nil:
			// log channel, or sending switched off: nobody is rung.
			reached = append(reached, x)
		default:
			if _, err := p.caller.MakeCall(ctx, n.Number, msg); err != nil {
				failed++
				slog.WarnContext(ctx, "sme git issue: call failed", append([]any{"ladder", l.ID, "round", round}, errAttrs(err)...)...)
			} else {
				reached = append(reached, x)
			}
		}
	}
	called := len(reached)
	verb := "called"
	if l.Channel == "log" || !p.sending {
		verb = "logged (no call placed)"
	}
	slog.InfoContext(ctx, "sme git issue: round placed", "ladder", l.ID, "round", round, "called", called, "noNumber", missing, "failed", failed, "channel", l.Channel)
	line := fmt.Sprintf("%s: %d %s, %d with no number, %d failed", head, called, verb, missing, failed)
	if called > 0 || len(who) == 0 {
		return line, "", reached
	}
	var why string
	switch {
	case failed == 0:
		why = "no phone number for anyone at this level; nobody called"
	case missing == 0:
		why = "every call failed; nobody called"
	default:
		why = fmt.Sprintf("%d with no phone number and %d calls failed; nobody called", missing, failed)
	}
	planned = false // people were meant to be called
	nobody(why)
	return line, why, nil
}

// roundTargets is who the round after l.Round calls, and how the log names
// them. Round n is level Ln of the team's SME roster, read now: everyone
// holding it is called. The leads are called instead when nobody holds any
// level, when nobody holds the last level (L3), or when the roster can't be
// read (a failed read must not silence a P0 level); an empty L1 or L2 while
// someone else is rostered is skipped. skip, when set, is why nobody is
// called; planned marks that skip of an empty L1 or L2, the one case where
// calling nobody is intended rather than a gap. A schedule from before the
// roster (no TeamKey) calls its leads.
func (p *Pager) roundTargets(ctx context.Context, l ladder) (label string, who []lead, skip string, planned bool) {
	round := l.Round + 1
	level := fmt.Sprintf("L%d", round)
	leads := func(why string, nobodyRostered bool) (string, []lead, string, bool) {
		kept := p.stillLeads(ctx, l)
		switch {
		case len(kept) > 0:
			return why, kept, "", false
		case len(l.Leads) == 0 && nobodyRostered:
			return level, nil, "nobody is rostered and the team has no SME lead; nobody called", false
		case len(l.Leads) == 0:
			return why, nil, "the team has no SME lead; nobody called", false
		default:
			return why, nil, "none of the leads is a lead any more; nobody called", false
		}
	}
	if l.TeamKey == "" {
		return leads("leads", false)
	}
	holders, err := p.entity.SMETierHolders(ctx, p.now(), l.TeamKey)
	if err != nil {
		slog.WarnContext(ctx, "sme git issue: could not read the SME roster; calling the leads", append([]any{"ladder", l.ID, "round", round}, errAttrs(err)...)...)
		return leads(level+", the roster could not be read: the leads", false)
	}
	if on := holders[level]; len(on) > 0 {
		out := make([]lead, 0, len(on))
		for _, h := range on {
			out = append(out, lead{Name: h.Name, Email: strings.ToLower(strings.TrimSpace(h.Email))})
		}
		return level, out, "", false
	}
	rostered := false
	for _, on := range holders {
		rostered = rostered || len(on) > 0
	}
	switch {
	case !rostered:
		return leads(level+", nobody is rostered: the leads", true)
	case round >= len(l.Times):
		return leads(level+", nobody holds "+level+": the leads", false)
	default:
		return level, nil, "nobody holds " + level + "; skipped", true
	}
}

// stillLeads keeps the schedule's leads who are leads of the team now: one
// who left, became external, or was removed as a lead is not called again.
// The saved list is the entity service's, which lists only active internal
// leads. If it can't be read, the schedule's own leads are kept: a missed
// read must not silence a P0 round.
func (p *Pager) stillLeads(ctx context.Context, l ladder) []lead {
	raw, err := p.entity.SMEGitIssueAlerts(ctx)
	if err != nil {
		slog.WarnContext(ctx, "sme git issue: could not re-read the leads; calling the scheduled ones", append([]any{"ladder", l.ID}, errAttrs(err)...)...)
		return l.Leads
	}
	var saved savedAlerts
	if err := json.Unmarshal(raw, &saved); err != nil {
		return l.Leads
	}
	current := map[string]bool{}
	for _, t := range saved.Teams {
		if !strings.EqualFold(t.Repository, l.Repository) {
			continue
		}
		for _, x := range t.Leads {
			current[strings.ToLower(strings.TrimSpace(x.Email))] = true
		}
	}
	kept := make([]lead, 0, len(l.Leads))
	for _, x := range l.Leads {
		if current[x.Email] {
			kept = append(kept, x)
		}
	}
	if dropped := len(l.Leads) - len(kept); dropped > 0 {
		slog.InfoContext(ctx, "sme git issue: leads no longer on the team are not called", "ladder", l.ID, "dropped", dropped)
	}
	return kept
}

// errAttrs describes a failure for a log line without its text: an upstream
// error's text can carry a lead's email (the number lookup's query), a
// rejected phone number (Twilio's answer) or a response body, so only its
// status, or its kind, is logged.
func errAttrs(err error) []any {
	var ae *apierror.Error
	switch {
	case errors.As(err, &ae):
		return []any{"status", ae.StatusCode}
	case errors.Is(err, context.DeadlineExceeded):
		return []any{"errKind", "timeout"}
	case errors.Is(err, context.Canceled):
		return []any{"errKind", "canceled"}
	case errors.Is(err, errIssueNotRecorded):
		return []any{"errKind", "issue_not_recorded"}
	case errors.Is(err, errStatusNotJSON):
		return []any{"errKind", "status_not_json"}
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		// Its text is the request URL, query included.
		return []any{"errKind", "transport", "timeout", ue.Timeout()}
	}
	inner := err
	for u := errors.Unwrap(inner); u != nil; u = errors.Unwrap(inner) {
		inner = u
	}
	return []any{"errKind", fmt.Sprintf("%T", inner)}
}

func (p *Pager) finish(ctx context.Context, l ladder, why string) {
	// The schedule, its case link and its wake entry go together, and the
	// link is read in the same step: a case that adopts the schedule up to
	// that moment gets the summary, and one after it is refused (no schedule).
	// If the step fails nothing has gone: the wake entry is still leased, so
	// the step comes back and ends the calls then.
	res, err := finishScript.Run(ctx, p.rdb, []string{statePrefix + l.ID, casePrefix + l.ID, wakeKey, stopPrefix + l.ID}, l.ID).Slice()
	if err != nil {
		slog.ErrorContext(ctx, "sme git issue: could not end the calls; tried again when the claim lapses", append([]any{"ladder", l.ID}, errAttrs(err)...)...)
		return
	}
	raw := ""
	if len(res) > 0 {
		raw, _ = res[0].(string)
	}
	// A stop made while the last round rang ends the calls with its reason.
	if len(res) > 1 {
		if mark, ok := res[1].(string); ok && mark != "" {
			why = mark
		}
	}
	if l.CaseID == "" && raw != "" {
		var c caseLink
		if json.Unmarshal([]byte(raw), &c) == nil {
			l.CaseID, l.CaseNumber = c.CaseID, c.CaseNumber
		}
	}
	summary := "nobody was called yet"
	if len(l.Log) > 0 {
		summary = strings.Join(l.Log, "; ")
	}
	p.note(ctx, l.CaseID, fmt.Sprintf("SME call alerts ended for %s Git issue %s: %s. %s.", issuePriority(l.Priority), l.IssueURL, why, summary))
	if p.postsChat(l) {
		if err := p.chat.SendSMEGitIssueEndedAlert(context.WithoutCancel(ctx), l.Team, notifications.SMEGitIssueEndedAlert{
			Repository: l.Repository, IssueNumber: l.IssueNumber, IssueURL: l.IssueURL, Priority: issuePriority(l.Priority),
			Team: l.Team, CaseNumber: l.CaseNumber, CaseLink: p.linkOf(l.CaseID), Reason: why}); err != nil {
			slog.WarnContext(ctx, "sme git issue: Chat card not posted", append([]any{"ladder", l.ID, "ended", true}, errAttrs(err)...)...)
		}
	}
	slog.InfoContext(ctx, "sme git issue: calls ended", "ladder", l.ID, "rounds", l.Round, "reason", loggedWhy(why))
}
