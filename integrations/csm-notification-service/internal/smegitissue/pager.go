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

// Package smegitissue calls the SME leads of a product team when a CRE
// engineer opens a P0 Git issue from a case: the rules come from
// flows/sme.flow.yaml, the teams, leads and saved settings from entity-service
// (the Alert Settings SME tab), and the calls stop once the issue is taken on
// GitHub. Separate from internal/paging, whose ladders are driven by cases and
// incidents; what it shares is the Twilio client and entity-service's numbers.
package smegitissue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/flows"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/events"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/notifications"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/paging"
)

// Entity is what this package needs from entity-service.
type Entity interface {
	SMEGitIssueAlerts(ctx context.Context) ([]byte, error)
	DialNumbers(ctx context.Context, emails []string) (map[string]paging.DialNumber, error)
	AppendCaseWorkNote(ctx context.Context, caseID, note string) error
}

// Caller places a voice call.
type Caller interface {
	MakeCall(ctx context.Context, to, message string) (notifications.Call, error)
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
}

// New builds a Pager. github may be nil (no token configured).
func New(rdb *redis.Client, entity Entity, caller Caller, github IssueChecker, flow flows.CaseGitIssues, callSending bool) *Pager {
	return &Pager{rdb: rdb, entity: entity, caller: caller, github: github, flow: flow, sending: callSending, now: time.Now}
}

// TickInterval is how often RunTicker looks for due schedules. It only decides
// how promptly a due step is picked up: the call times come from the flow file.
const TickInterval = 15 * time.Second

const (
	wakeKey      = "smegi:wake"
	statePrefix  = "smegi:state:"
	pagePrefix   = "smegi:page:"
	pageTTL      = 7 * 24 * time.Hour
	stateTTL     = 48 * time.Hour
	tickBatch    = 50
	stepDeadline = 2 * time.Minute
)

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
	ID          string        `json:"id"`
	CaseID      string        `json:"caseId"`
	CaseNumber  string        `json:"caseNumber"`
	Repository  string        `json:"repository"`
	IssueNumber int           `json:"issueNumber"`
	IssueURL    string        `json:"issueUrl"`
	Team        string        `json:"team"`
	Leads       []lead        `json:"leads"`
	Channel     string        `json:"channel"`
	OpenedOn    time.Time     `json:"openedOn"`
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
	sched, channel, ignored := p.flow.Effective(flows.Schedule{
		InitialWait: flows.Duration(time.Duration(saved.Settings.InitialWaitMinutes) * time.Minute),
		Interval:    flows.Duration(time.Duration(saved.Settings.IntervalMinutes) * time.Minute),
		Rounds:      saved.Settings.Rounds,
	}, saved.Settings.Channel)
	if len(ignored) > 0 {
		slog.WarnContext(ctx, "sme git issue: saved settings outside the flow file's limits; the file's are used", append(logAttrs, "ignored", ignored)...)
	}
	opened, err := time.Parse(time.RFC3339, ev.OpenedOn)
	if err != nil {
		return fmt.Errorf("sme git issue: openedOn: %w", err)
	}

	id := ladderID(ev.Repository, ev.IssueNumber)
	first, err := p.rdb.SetNX(ctx, pagePrefix+id, "1", pageTTL).Result()
	if err != nil {
		return fmt.Errorf("sme git issue: claim the issue: %w", err)
	}
	if !first {
		slog.InfoContext(ctx, "sme git issue: already scheduled for this issue; ignoring the repeat", logAttrs...)
		return nil
	}

	l := ladder{ID: id, CaseID: ev.CaseID, CaseNumber: ev.CaseNumber, Repository: ev.Repository,
		IssueNumber: ev.IssueNumber, IssueURL: ev.IssueURL, Channel: channel, OpenedOn: opened,
		CheckEvery: p.flow.Observe.CheckEvery.D()}
	for _, t := range sched.CallTimes() {
		l.Times = append(l.Times, int64(t/time.Second))
	}
	found := false
	for _, t := range saved.Teams {
		if !strings.EqualFold(t.Repository, ev.Repository) {
			continue
		}
		found, l.Team = true, t.Name
		var all []lead
		var prods [][]string
		for _, x := range t.Leads {
			all = append(all, lead{Name: x.Name, Email: strings.ToLower(strings.TrimSpace(x.Email))})
			prods = append(prods, x.Products)
		}
		l.Leads = leadsFor(ev.ProductName, all, prods)
	}
	if !found {
		p.note(ctx, ev.CaseID, fmt.Sprintf("SME call alerts: no SME team owns %s, so nobody is called for P0 Git issue %s (NO_SME_TEAM).", ev.Repository, ev.IssueURL))
		return nil
	}
	if len(l.Leads) == 0 {
		p.note(ctx, ev.CaseID, fmt.Sprintf("SME call alerts: %s has no SME lead for %s, so nobody is called for P0 Git issue %s.", l.Team, productOr(ev.ProductName), ev.IssueURL))
		return nil
	}
	if err := p.save(ctx, l, p.nextWake(l)); err != nil {
		_ = p.rdb.Del(context.WithoutCancel(ctx), pagePrefix+id).Err()
		return fmt.Errorf("sme git issue: store the schedule: %w", err)
	}
	p.note(ctx, ev.CaseID, fmt.Sprintf("SME call alerts scheduled for P0 Git issue %s: %s lead(s) %s, at %s after it was opened (%s). They stop when the issue has an assignee and a comment from someone other than its author, or is closed.",
		ev.IssueURL, l.Team, names(l.Leads), minutesList(l.Times), channel))
	slog.InfoContext(ctx, "sme git issue: calls scheduled", append(logAttrs, "team", l.Team, "leads", len(l.Leads), "rounds", len(l.Times))...)
	return nil
}

func productOr(p string) string {
	if strings.TrimSpace(p) == "" {
		return "this product"
	}
	return p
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

func (p *Pager) save(ctx context.Context, l ladder, wake time.Time) error {
	raw, err := json.Marshal(l)
	if err != nil {
		return err
	}
	if err := p.rdb.Set(ctx, statePrefix+l.ID, raw, stateTTL).Err(); err != nil {
		return err
	}
	return p.rdb.ZAdd(ctx, wakeKey, redis.Z{Score: float64(wake.Unix()), Member: l.ID}).Err()
}

func (p *Pager) note(ctx context.Context, caseID, text string) {
	if err := p.entity.AppendCaseWorkNote(context.WithoutCancel(ctx), caseID, text); err != nil {
		slog.WarnContext(ctx, "sme git issue: could not write the case work note", "caseId", caseID, "err", err)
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

// Tick handles every schedule due now. A schedule is claimed by removing it
// from the wake index (ZREM), so one replica acts on it; a process that dies
// mid-step loses that step (at most once), as mail paging accepts.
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

// claim takes a due schedule for this replica: true only for the one ZREM
// that removed it, so two replicas reading the same due list never both act.
func (p *Pager) claim(ctx context.Context, id string) bool {
	n, err := p.rdb.ZRem(ctx, wakeKey, id).Result()
	return err == nil && n == 1
}

func (p *Pager) step(ctx context.Context, id string) {
	raw, err := p.rdb.Get(ctx, statePrefix+id).Bytes()
	if errors.Is(err, redis.Nil) {
		return
	}
	if err != nil {
		slog.ErrorContext(ctx, "sme git issue: read schedule; trying again next tick", "ladder", id, "err", err)
		_ = p.rdb.ZAdd(ctx, wakeKey, redis.Z{Score: float64(p.now().Unix()), Member: id}).Err()
		return
	}
	var l ladder
	if err := json.Unmarshal(raw, &l); err != nil {
		slog.ErrorContext(ctx, "sme git issue: unreadable schedule; dropped", "ladder", id, "err", err)
		return
	}
	if p.github != nil {
		st, err := p.github.Check(ctx, l.Repository, l.IssueNumber, l.OpenedOn)
		switch {
		case err != nil:
			// A failed check never stops the calls; it is tried again.
			slog.WarnContext(ctx, "sme git issue: GitHub check failed; carrying on", "ladder", id, "err", err)
		case st.Closed:
			p.finish(ctx, l, "the issue was closed")
			return
		case st.Taken:
			p.finish(ctx, l, "the issue was taken on GitHub (assigned, and commented on by "+st.TakenBy+")")
			return
		}
	}
	if !p.now().Before(l.OpenedOn.Add(time.Duration(l.Times[l.Round]) * time.Second)) {
		p.callRound(ctx, &l)
		l.Round++
		if l.Round >= len(l.Times) {
			p.finish(ctx, l, fmt.Sprintf("all %d rounds were called and nobody took the issue", len(l.Times)))
			return
		}
	}
	if err := p.save(ctx, l, p.nextWake(l)); err != nil {
		slog.ErrorContext(ctx, "sme git issue: could not store the schedule; it stops here", "ladder", id, "err", err)
	}
}

func (p *Pager) callRound(ctx context.Context, l *ladder) {
	round := l.Round + 1
	emails := make([]string, 0, len(l.Leads))
	for _, x := range l.Leads {
		emails = append(emails, x.Email)
	}
	numbers, err := p.entity.DialNumbers(ctx, emails)
	if err != nil {
		slog.WarnContext(ctx, "sme git issue: number lookup failed; nobody called this round", "ladder", l.ID, "round", round, "err", err)
		l.Log = append(l.Log, fmt.Sprintf("round %d: numbers could not be read; nobody called", round))
		return
	}
	msg := fmt.Sprintf("%s Support Alert. A P zero GitHub issue was opened for the %s team from case %s. Please assign the issue to yourself and comment on it to stop these calls.",
		notifications.CompanyName(), l.Team, l.CaseNumber)
	called, missing, failed := 0, 0, 0
	for _, x := range l.Leads {
		n, ok := numbers[x.Email]
		switch {
		case !ok || n.Number == "":
			missing++
		case l.Channel == "log" || !p.sending || p.caller == nil:
			// log channel, or sending switched off: nobody is rung.
			called++
		default:
			if _, err := p.caller.MakeCall(ctx, n.Number, msg); err != nil {
				failed++
				slog.WarnContext(ctx, "sme git issue: call failed", "ladder", l.ID, "round", round, "err", err)
			} else {
				called++
			}
		}
	}
	verb := "called"
	if l.Channel == "log" || !p.sending {
		verb = "logged (no call placed)"
	}
	l.Log = append(l.Log, fmt.Sprintf("round %d at %s: %d %s, %d with no number, %d failed",
		round, p.now().UTC().Format("15:04 UTC"), called, verb, missing, failed))
	slog.InfoContext(ctx, "sme git issue: round placed", "ladder", l.ID, "round", round, "called", called, "noNumber", missing, "failed", failed, "channel", l.Channel)
}

func (p *Pager) finish(ctx context.Context, l ladder, why string) {
	_ = p.rdb.Del(ctx, statePrefix+l.ID).Err()
	_ = p.rdb.ZRem(ctx, wakeKey, l.ID).Err()
	summary := "nobody was called yet"
	if len(l.Log) > 0 {
		summary = strings.Join(l.Log, "; ")
	}
	p.note(ctx, l.CaseID, fmt.Sprintf("SME call alerts ended for P0 Git issue %s: %s. %s.", l.IssueURL, why, summary))
	slog.InfoContext(ctx, "sme git issue: calls ended", "ladder", l.ID, "rounds", l.Round, "reason", why)
}
