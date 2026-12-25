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

package service

// The smart incident flow: RIA's smart incident creator (its AlertBuffer, WindowManager, WindowFlusher and
// IncidentCreator), ported. It runs beside the default flow and changes nothing in it: it reads the alert table on
// its own, puts each alert of a service and environment in a fixed window (ALERT_SMART_GROUP_WINDOW), and when a
// window closes has csm-ai-integration-service group its alerts by root cause. In shadow it records what it would
// create; on, it creates one smart incident per group of two or more alert types. An alert type is a fingerprint
// (model.Fingerprint), the identity the default flow already uses.

import (
	"context"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/alertsource/model"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/auth"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/smartincident"
)

// SmartIncidentCreatorAnalyser is smartincident.Client.
type SmartIncidentCreatorAnalyser interface {
	Analyse(ctx context.Context, req smartincident.Request) (smartincident.Result, error)
}

// SmartIncidentCreatorConfig tunes the flow.
type SmartIncidentCreatorConfig struct {
	Mode domain.SmartIncidentMode
	// Window is ALERT_SMART_GROUP_WINDOW.
	Window time.Duration
	// PollInterval is how often the worker assigns alerts and closes a due window.
	PollInterval time.Duration
	// ByCall lets a smart incident place calls like any other incident (ALERT_SMART_INCIDENT_BY_CALL); off, its
	// incident.created says suppressPaging.
	ByCall bool
	// CallerID and DefaultServiceID are the alert processor's.
	CallerID         string
	DefaultServiceID string
	// MaxAttempts is how many times a window's analysis is tried before it falls back.
	MaxAttempts   int
	PortalBaseURL string
	// RelativeAlertLinks is the alert processor's.
	RelativeAlertLinks bool
}

const (
	smartIncidentActor = "smart-incident"
	// smartIncidentGrace waits for alerts the gateway received just before a window closed but that were stored
	// after it.
	smartIncidentGrace = 30 * time.Second
	// smartIncidentLease is how long a claimed window is held: the analysis and the creates fit well inside it.
	smartIncidentLease = 5 * time.Minute
	// smartIncidentAssignBatch bounds one assignment pass.
	smartIncidentAssignBatch = 500
	// smartIncidentMaxTypes is the AI service's limit; a larger window falls back.
	smartIncidentMaxTypes        = 50
	smartIncidentDefaultInterval = 15 * time.Second
	smartIncidentFlushPerTick    = 10
	// smartIncidentEnvironmentRunes is the incident's environment column's length.
	smartIncidentEnvironmentRunes = 40
	// smartIncidentMaxLookback is how much further back than usual assignment reads, to catch up after the worker
	// stopped (a deploy, an outage): alerts received in a longer stop are never windowed.
	smartIncidentMaxLookback = time.Hour
	// smartIncidentMaxRetryDelay caps the wait before a window is tried again (a minute, doubling per attempt).
	smartIncidentMaxRetryDelay = 30 * time.Minute
	// smartIncidentTextRunes caps a summary, reasoning or root cause the model wrote.
	smartIncidentTextRunes = 4000
	// smartIncidentInterruptTimeout bounds giving a window back during a shutdown.
	smartIncidentInterruptTimeout = 5 * time.Second
	// smartIncidentRetention: a window closed this long ago loses its alert assignments, and is deleted unless it
	// raised an incident (then it is kept as that incident's record).
	smartIncidentRetention    = 30 * 24 * time.Hour
	smartIncidentPurgeEvery   = time.Hour
	smartIncidentPurgeBatch   = 1000
	smartIncidentPurgeBatches = 20
)

// errSmartInterrupted is work on a window cut short by a shutdown: the window is given back, and nothing is decided.
var errSmartInterrupted = errors.New("smart incident: interrupted")

// SmartIncidentCreator assigns alerts to windows and closes due windows.
type SmartIncidentCreator struct {
	repo      repository.SmartIncidentCreatorRepository
	ai        SmartIncidentCreatorAnalyser
	incidents AlertIncidents
	cfg       SmartIncidentCreatorConfig
	now       func() time.Time
	// lastPurge is when the flush loop last purged old windows (that loop only).
	lastPurge time.Time
}

// NewSmartIncidentCreator returns the worker.
func NewSmartIncidentCreator(repo repository.SmartIncidentCreatorRepository, ai SmartIncidentCreatorAnalyser, incidents AlertIncidents, cfg SmartIncidentCreatorConfig) *SmartIncidentCreator {
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = smartIncidentDefaultInterval
	}
	if cfg.MaxAttempts <= 0 {
		cfg.MaxAttempts = 3
	}
	return &SmartIncidentCreator{repo: repo, ai: ai, incidents: incidents, cfg: cfg, now: time.Now}
}

// Run assigns and flushes every PollInterval until ctx is cancelled, each in its own loop: a slow analysis never
// delays assignment, whose look back is short.
func (w *SmartIncidentCreator) Run(ctx context.Context) {
	var wg sync.WaitGroup
	wg.Go(func() { w.every(ctx, w.assignTick) })
	wg.Go(func() { w.every(ctx, w.flushTick) })
	wg.Wait()
}

// every runs tick at once, then every PollInterval, until ctx is cancelled.
func (w *SmartIncidentCreator) every(ctx context.Context, tick func(context.Context)) {
	ticker := time.NewTicker(w.cfg.PollInterval)
	defer ticker.Stop()
	for {
		tick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (w *SmartIncidentCreator) assignTick(ctx context.Context) {
	if err := w.AssignOnce(ctx); err != nil && ctx.Err() == nil {
		slog.ErrorContext(ctx, "smart incident: assigning alerts to windows failed", "err", err)
	}
}

// flushTick closes at most smartIncidentFlushPerTick due windows, then purges old ones when it is time.
func (w *SmartIncidentCreator) flushTick(ctx context.Context) {
	for range smartIncidentFlushPerTick {
		processed, err := w.FlushOnce(ctx)
		if err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "smart incident: closing a window failed", "err", err)
		}
		if !processed || err != nil {
			break
		}
	}
	w.purgeIfDue(ctx)
}

// purgeIfDue deletes old windows' assignments, and old windows that raised no incident, at most once per
// smartIncidentPurgeEvery. Every replica may run it; a second run finds nothing.
func (w *SmartIncidentCreator) purgeIfDue(ctx context.Context) {
	now := w.now()
	if !w.lastPurge.IsZero() && now.Sub(w.lastPurge) < smartIncidentPurgeEvery {
		return
	}
	w.lastPurge = now
	before := now.Add(-smartIncidentRetention)
	var total int64
	for range smartIncidentPurgeBatches {
		n, err := w.repo.PurgeClosedWindows(ctx, before, smartIncidentPurgeBatch)
		total += n
		if err != nil {
			if ctx.Err() == nil {
				slog.ErrorContext(ctx, "smart incident: purging old windows failed", "err", err)
			}
			return
		}
		if n < smartIncidentPurgeBatch {
			break
		}
	}
	if total > 0 {
		slog.InfoContext(ctx, "smart incident: purged old windows", "rows", total, "closedBefore", before)
	}
}

// smartGroupKey is the deployment key: service and environment, trimmed and lower case. Empty when either is blank.
func smartGroupKey(service, environment string) string {
	s, e := strings.ToLower(strings.TrimSpace(service)), strings.ToLower(strings.TrimSpace(environment))
	if s == "" || e == "" {
		return ""
	}
	return s + "|" + e
}

// isDefaultService says whether service is the Default service's: a source's fill-in for an alert with no service,
// or the service INCIDENT_DEFAULT_SERVICE_ID names (looked up once per pass in seen). A failed lookup fails the pass,
// which the next poll runs again, rather than grouping an alert it could not place.
func (w *SmartIncidentCreator) isDefaultService(ctx context.Context, service string, seen map[string]bool) (bool, error) {
	if model.IsCatchAllService(service) {
		return true, nil
	}
	if w.cfg.DefaultServiceID == "" {
		return false, nil
	}
	name := strings.TrimSpace(service)
	k := strings.ToLower(name)
	if v, ok := seen[k]; ok {
		return v, nil
	}
	id, found, err := w.repo.ServiceIDByName(ctx, name)
	if err != nil {
		return false, err
	}
	seen[k] = found && strings.EqualFold(id, w.cfg.DefaultServiceID)
	return seen[k], nil
}

func smartFingerprint(a domain.SmartAlert) string {
	return model.Fingerprint(model.Alert{Source: a.Source, Service: a.Service, MetricName: a.MetricName,
		Environment: a.Environment, UniqueIdentifier: a.AlertIdentifier})
}

func smartIsResolving(severity string) bool {
	level, _ := alertSeverity(severity)
	return alertIsResolving(level)
}

// AssignOnce gives the alerts received in the last two windows that have none a window, under a lock one replica
// holds at a time, in the order the gateway received them. After a stop it reads from two windows before the last
// assignment instead, at most smartIncidentMaxLookback further back, so a deploy skips no alert:
//   - a firing alert joins the window of its service and environment that covers its time, else opens one there;
//   - a resolving alert joins only such a window that already holds its alert type (it matters only for the
//     auto-resolve rule); otherwise it is left alone;
//   - an alert with no service or environment is never grouped (its default incident covers it), nor is one of the
//     Default service: a service the source filled in because the alert named none (model.IsCatchAllService), or
//     the service INCIDENT_DEFAULT_SERVICE_ID names. Unrelated systems share those, so they are no deployment. The
//     query leaves them out before its batch limit (they are never assigned, so they would otherwise fill every
//     batch); isDefaultService checks them again.
func (w *SmartIncidentCreator) AssignOnce(ctx context.Context) error {
	since := w.now().Add(-2*w.cfg.Window - smartIncidentGrace)
	floor := since.Add(-smartIncidentMaxLookback)
	_, err := w.repo.WithAssignLock(ctx, func(tx repository.SmartAssignTx) error {
		last, err := tx.LastAssignedOn(ctx)
		if err != nil {
			return err
		}
		if !last.IsZero() {
			if s := last.Add(-2*w.cfg.Window - smartIncidentGrace); s.Before(since) {
				since = s
			}
			if since.Before(floor) {
				since = floor
			}
		}
		alerts, err := tx.UnassignedAlerts(ctx, since, smartIncidentAssignBatch,
			repository.SmartAlertExclusions{CatchAllServices: model.CatchAllServices(), DefaultServiceID: w.cfg.DefaultServiceID})
		if err != nil || len(alerts) == 0 {
			return err
		}
		windows, err := tx.RecentWindows(ctx, since.Add(-w.cfg.Window))
		if err != nil {
			return err
		}
		sort.SliceStable(alerts, func(i, j int) bool { return alerts[i].ReceivedOn.Before(alerts[j].ReceivedOn) })
		defaultService := map[string]bool{} // this pass's answers, by lower-case service
		for _, a := range alerts {
			key := smartGroupKey(a.Service, a.Environment)
			if key == "" {
				continue
			}
			if isDefault, err := w.isDefaultService(ctx, a.Service, defaultService); err != nil {
				return err
			} else if isDefault {
				continue
			}
			fp := smartFingerprint(a)
			resolving := smartIsResolving(a.Severity)
			var target *domain.SmartWindow
			var latest *domain.SmartWindow
			for i := range windows {
				win := &windows[i]
				if win.GroupKey != key {
					continue
				}
				if !win.Closed && !a.ReceivedOn.Before(win.OpenedOn) && a.ReceivedOn.Before(win.ClosesOn) {
					target = win
				}
				if latest == nil || win.OpenedOn.After(latest.OpenedOn) {
					latest = win
				}
			}
			if target != nil && resolving && !target.Fingerprints[fp] {
				continue
			}
			if target == nil {
				if resolving {
					continue
				}
				nw := domain.NewSmartWindow{GroupKey: key, Service: strings.TrimSpace(a.Service), Environment: strings.TrimSpace(a.Environment),
					OpenedOn: a.ReceivedOn, ClosesOn: a.ReceivedOn.Add(w.cfg.Window), Mode: w.cfg.Mode}
				if latest != nil && !latest.ClosesOn.Before(a.ReceivedOn.Add(-w.cfg.Window)) {
					nw.PreviousWindowID = latest.ID
				}
				id, err := tx.CreateWindow(ctx, nw)
				if err != nil {
					return err
				}
				windows = append(windows, domain.SmartWindow{ID: id, GroupKey: key, Service: nw.Service, Environment: nw.Environment,
					OpenedOn: nw.OpenedOn, ClosesOn: nw.ClosesOn, PreviousWindowID: nw.PreviousWindowID, Fingerprints: map[string]bool{}})
				target = &windows[len(windows)-1]
			}
			if err := tx.Assign(ctx, a.ID, target.ID, fp); err != nil {
				return err
			}
			if target.Fingerprints == nil {
				target.Fingerprints = map[string]bool{}
			}
			target.Fingerprints[fp] = true
		}
		return nil
	})
	return err
}

// smartAlertType is one fingerprint of a window: its alerts in received order, its state (its last alert's) and
// how often it fired.
type smartAlertType struct {
	fingerprint string
	first       domain.SmartAlert // its first firing alert, else its first alert
	alerts      []domain.SmartAlert
	firing      bool
	fireCount   int
	firstSeen   time.Time
	lastSeen    time.Time
	worstLevel  int
}

// smartAlertTypes groups a window's alerts by fingerprint, in the order each type was first received. A type's last
// alert decides whether it is still firing (RIA's "last alert received wins").
func smartAlertTypes(alerts []domain.SmartAlert) []*smartAlertType {
	sorted := append([]domain.SmartAlert(nil), alerts...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].ReceivedOn.Before(sorted[j].ReceivedOn) })
	byFP := map[string]*smartAlertType{}
	var order []*smartAlertType
	for _, a := range sorted {
		fp := smartFingerprint(a)
		t := byFP[fp]
		if t == nil {
			t = &smartAlertType{fingerprint: fp, first: a, firstSeen: a.ReceivedOn, worstLevel: 99}
			byFP[fp] = t
			order = append(order, t)
		}
		t.alerts = append(t.alerts, a)
		t.lastSeen = a.ReceivedOn
		level, _ := alertSeverity(a.Severity)
		resolving := alertIsResolving(level)
		t.firing = !resolving
		if !resolving {
			if t.fireCount == 0 {
				t.first = a
			}
			t.fireCount++
			if level < t.worstLevel {
				t.worstLevel = level
			}
		}
	}
	return order
}

// FlushOnce claims one window that closed at least smartIncidentGrace ago and closes it. It reports whether a
// window was claimed.
func (w *SmartIncidentCreator) FlushOnce(ctx context.Context) (bool, error) {
	now := w.now()
	win, ok, err := w.repo.ClaimDueWindow(ctx, now.Add(-smartIncidentGrace), smartIncidentLease)
	if err != nil || !ok {
		return false, err
	}
	if err := w.closeWindow(ctx, win); !errors.Is(err, repository.ErrSmartWindowClaimLost) {
		return true, err
	}
	slog.WarnContext(ctx, "smart incident: work on a window outlived its claim and another worker took it over, it stops here",
		"windowId", win.ID, "attempt", win.Attempts)
	return true, nil
}

// closeWindow decides a window's groups once and, on, raises them. The groups are stored before the first incident
// is created, so a retry raises the same groups under the same tags instead of asking the model again.
func (w *SmartIncidentCreator) closeWindow(ctx context.Context, win domain.SmartWindow) error {
	alerts, err := w.repo.WindowAlerts(ctx, win.ID)
	if err != nil {
		return err
	}
	types := smartAlertTypes(alerts)
	if win.Plan != nil {
		return w.raise(ctx, win, *win.Plan, types)
	}
	var firing []*smartAlertType
	for _, t := range types {
		if t.firing {
			firing = append(firing, t)
		}
	}
	result := domain.SmartWindowResult{WindowID: win.ID, Mode: w.cfg.Mode, AnalysisStatus: domain.SmartAnalysisSkipped}
	switch len(firing) {
	case 0:
		result.Outcome = domain.SmartOutcomeAutoResolved
		return w.complete(ctx, win, result, len(types))
	case 1:
		result.Outcome = domain.SmartOutcomeSingleAlert
		return w.complete(ctx, win, result, len(types))
	}

	groups, status, retry, err := w.analyse(ctx, win, types, firing)
	if errors.Is(err, errSmartInterrupted) {
		return w.interrupt(ctx, win, err)
	}
	if retry {
		slog.WarnContext(ctx, "smart incident: analysis failed, the window will be tried again", "windowId", win.ID,
			"attempt", win.Attempts, "err", err)
		return w.repo.ReleaseWindow(ctx, win, w.now().Add(smartRetryDelay(win.Attempts)), err.Error())
	}
	plan := smartWindowPlan(win, types, groups, status)
	if w.cfg.Mode != domain.SmartIncidentModeOn || len(plan.Incidents) == 0 {
		result.AnalysisStatus = plan.AnalysisStatus
		result.Incidents = plan.Incidents
		result.Outcome = domain.SmartOutcomeNoGroup
		if len(plan.Incidents) > 0 {
			result.Outcome = domain.SmartOutcomeCreated
		}
		return w.complete(ctx, win, result, len(types))
	}
	if err := w.repo.SaveWindowPlan(ctx, win, plan); err != nil {
		return err
	}
	w.refreshIncidents(ctx, win, types)
	return w.raise(ctx, win, plan, types)
}

// refreshIncidents reads again which incident each of the window's alerts is linked to: the processor can link one
// while the analysis runs, and the notes must name it. Best effort: a failed read keeps the incidents read before.
func (w *SmartIncidentCreator) refreshIncidents(ctx context.Context, win domain.SmartWindow, types []*smartAlertType) {
	alerts, err := w.repo.WindowAlerts(ctx, win.ID)
	if err != nil {
		slog.WarnContext(ctx, "smart incident: reading the alerts' incidents again failed, those read before the analysis are used",
			"windowId", win.ID, "err", err)
		return
	}
	byID := make(map[string]domain.SmartAlert, len(alerts))
	for _, a := range alerts {
		byID[a.ID] = a
	}
	for _, t := range types {
		for i := range t.alerts {
			if a, ok := byID[t.alerts[i].ID]; ok && a.IncidentID != "" {
				t.alerts[i].IncidentID, t.alerts[i].IncidentNumber = a.IncidentID, a.IncidentNumber
			}
		}
	}
}

// raise creates the plan's incidents, each found first by its tag, and closes the window. A failed create is tried
// again later (a minute, doubling per attempt) until the window's last attempt, which records the window FAILED.
func (w *SmartIncidentCreator) raise(ctx context.Context, win domain.SmartWindow, plan domain.SmartWindowPlan, types []*smartAlertType) error {
	byFingerprint := make(map[string]*smartAlertType, len(types))
	for _, t := range types {
		byFingerprint[t.fingerprint] = t
	}
	plan = withCurrentIncidents(plan, types)
	result := domain.SmartWindowResult{WindowID: win.ID, Mode: w.cfg.Mode, AnalysisStatus: plan.AnalysisStatus,
		Outcome: domain.SmartOutcomeCreated}
	for i, rec := range plan.Incidents {
		var groupTypes []*smartAlertType
		for _, m := range rec.Members {
			if t := byFingerprint[m.Fingerprint]; t != nil && !slices.Contains(groupTypes, t) {
				groupTypes = append(groupTypes, t)
			}
		}
		groupTypes = membersOnly(groupTypes, rec.Members)
		if len(groupTypes) == 0 {
			// Its alerts are gone: nothing to raise, the group is still recorded.
			result.Incidents = append(result.Incidents, rec)
			continue
		}
		id, number, created, err := w.createIncident(ctx, win, rec, groupTypes)
		if err != nil {
			if ctx.Err() != nil {
				return w.interrupt(ctx, win, fmt.Errorf("%w: %w", errSmartInterrupted, err))
			}
			if win.Attempts < w.cfg.MaxAttempts {
				slog.WarnContext(ctx, "smart incident: creating a smart incident failed, the window will be tried again",
					"windowId", win.ID, "group", rec.GroupIndex, "attempt", win.Attempts, "err", err)
				return w.repo.ReleaseWindow(ctx, win, w.now().Add(smartRetryDelay(win.Attempts)), err.Error())
			}
			slog.ErrorContext(ctx, "smart incident: creating a smart incident failed on the window's last attempt, the window is recorded FAILED",
				"windowId", win.ID, "group", rec.GroupIndex, "attempt", win.Attempts, "err", err)
			result.Outcome = domain.SmartOutcomeFailed
			result.LastError = err.Error()
			result.Incidents = append(result.Incidents, plan.Incidents[i:]...)
			return w.complete(ctx, win, result, len(types))
		}
		rec.IncidentID = id
		// Recorded now, not only when the window closes: a later group's failed create puts that off to a retry, and
		// the member notes promise that resolving this incident resolves theirs, which the record makes true.
		resolves, recordErr := w.repo.RecordSmartIncidents(ctx, domain.SmartWindowResult{WindowID: win.ID, ClaimedUntil: win.ClaimedUntil,
			Mode: w.cfg.Mode, AnalysisStatus: plan.AnalysisStatus, Incidents: []domain.SmartIncidentRecord{rec}})
		switch {
		case recordErr == nil && !resolves:
			slog.InfoContext(ctx, "smart incident: resolving a smart incident will not resolve its alerts' incidents (it ended before they were recorded, or its group keeps an earlier one), they get no note",
				"windowId", win.ID, "group", rec.GroupIndex, "incidentId", id)
		case recordErr != nil:
			slog.WarnContext(ctx, "smart incident: recording a smart incident before its notes failed, its alerts' incidents get no note",
				"windowId", win.ID, "group", rec.GroupIndex, "incidentId", id, "err", recordErr)
		}
		if created {
			w.addNotes(ctx, win, rec, id, number, groupTypes, resolves)
		}
		if errors.Is(recordErr, repository.ErrSmartWindowClaimLost) {
			return recordErr
		}
		result.Incidents = append(result.Incidents, rec)
	}
	return w.complete(ctx, win, result, len(types))
}

// membersOnly returns the types with only their alerts among members: one that joined the window after the plan was stored
// is in none of its groups, so nothing about a group names it.
func membersOnly(types []*smartAlertType, members []domain.SmartMember) []*smartAlertType {
	in := make(map[string]bool, len(members))
	for _, m := range members {
		in[m.AlertID] = true
	}
	var out []*smartAlertType
	for _, t := range types {
		only := *t
		only.alerts = nil
		for _, a := range t.alerts {
			if in[a.ID] {
				only.alerts = append(only.alerts, a)
			}
		}
		if len(only.alerts) > 0 {
			out = append(out, &only)
		}
	}
	return out
}

// withCurrentIncidents returns the plan with each member's incident as its alert has it now; the grouping stays as
// decided. The record's member incidents are what resolving the smart incident resolves, so they must be the ones the
// notes name, whenever the plan was stored.
func withCurrentIncidents(plan domain.SmartWindowPlan, types []*smartAlertType) domain.SmartWindowPlan {
	linked := map[string]string{}
	for _, t := range types {
		for _, a := range t.alerts {
			linked[a.ID] = a.IncidentID
		}
	}
	plan.Incidents = slices.Clone(plan.Incidents)
	for i := range plan.Incidents {
		members := slices.Clone(plan.Incidents[i].Members)
		for j := range members {
			if id := linked[members[j].AlertID]; id != "" {
				members[j].IncidentID = id
			}
		}
		plan.Incidents[i].Members = members
	}
	return plan
}

// addNotes writes, once, by the run that raised the smart incident: the analysis as a second internal note on it, and
// on each of its alerts' own incidents an internal note naming it, so both Activities tabs show the link. A note that
// fails is logged and skipped: the incident exists, and a retry would find it by its tag and write nothing. The alerts'
// incidents get none unless resolving the smart incident will resolve them (resolves): its group is recorded with it, and
// it had not already ended by then.
func (w *SmartIncidentCreator) addNotes(ctx context.Context, win domain.SmartWindow, rec domain.SmartIncidentRecord, id, number string, types []*smartAlertType, resolves bool) {
	noteCtx := auth.WithIdentity(ctx, auth.Identity{ClientID: smartIncidentActor})
	add := func(incidentID, note, kind string) {
		if _, err := w.incidents.UpdateIncident(noteCtx, domain.UpdateIncidentRequest{ID: incidentID, WorkNotes: &note}); err != nil {
			slog.WarnContext(ctx, "smart incident: adding a note failed, it is skipped", "windowId", win.ID,
				"group", rec.GroupIndex, "incidentId", incidentID, "note", kind, "err", err)
		}
	}
	if note := smartAnalysisNote(rec, types); note != "" {
		add(id, note, "analysis")
	}
	if !resolves {
		return
	}
	if number == "" {
		number = "this smart incident"
	}
	note := smartMemberNote(rec, number)
	seen := map[string]bool{id: true}
	for _, t := range types {
		for _, a := range t.alerts {
			if a.IncidentID == "" || seen[a.IncidentID] {
				continue
			}
			seen[a.IncidentID] = true
			add(a.IncidentID, note, "member")
		}
	}
}

// smartAnalysisNote is the group's analysis as an internal note: summary, reasoning and the ranked root causes with
// their confidence and evidence alerts, marked AI-generated. Empty when the group has none (a leftover group). The
// model's text is escaped; its line breaks become <br>.
func smartAnalysisNote(rec domain.SmartIncidentRecord, types []*smartAlertType) string {
	if rec.Summary == "" && rec.Reasoning == "" && len(rec.RootCauses) == 0 {
		return ""
	}
	numbers := map[string]string{}
	for _, t := range types {
		for _, a := range t.alerts {
			numbers[a.ID] = a.Number
		}
	}
	text := func(s string) string { return strings.ReplaceAll(html.EscapeString(s), "\n", "<br>") }
	var b strings.Builder
	if rec.AIGenerated {
		b.WriteString("Smart incident analysis (AI-generated, verify before acting).")
	} else {
		b.WriteString("Smart incident analysis.")
	}
	if rec.Summary != "" {
		b.WriteString("<br><br>Summary:<br>" + text(rec.Summary))
	}
	if rec.Reasoning != "" {
		b.WriteString("<br><br>Reasoning:<br>" + text(rec.Reasoning))
	}
	if len(rec.RootCauses) > 0 {
		b.WriteString("<br><br>Root causes, most likely first:")
		for _, rc := range rec.RootCauses {
			fmt.Fprintf(&b, "<br>%d. %s (confidence %d%%)", rc.Rank, text(rc.Description), rc.ConfidenceScore)
			var evidence []string
			for _, id := range rc.EvidenceAlertIDs {
				if n := numbers[id]; n != "" {
					evidence = append(evidence, html.EscapeString(n))
				}
			}
			if len(evidence) > 0 {
				b.WriteString("<br>Evidence: " + strings.Join(evidence, ", "))
			}
		}
	}
	return b.String()
}

// smartMemberNote is the internal note on an alert's own incident naming the smart incident its alert was grouped
// into, and that resolving that one resolves this one.
func smartMemberNote(rec domain.SmartIncidentRecord, number string) string {
	how := "grouped without an AI analysis"
	if rec.AIGenerated {
		how = "grouped by root cause by an AI analysis (AI-generated, verify before acting)"
	}
	n := html.EscapeString(number)
	return fmt.Sprintf("This incident's alerts were %s into smart incident %s: %s.<br>Resolving %s resolves this incident.",
		how, n, html.EscapeString(rec.Title), n)
}

// interrupt gives a window back after a shutdown cut its work short, with a context of its own (ctx is cancelled).
func (w *SmartIncidentCreator) interrupt(ctx context.Context, win domain.SmartWindow, cause error) error {
	bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), smartIncidentInterruptTimeout)
	defer cancel()
	if err := w.repo.InterruptWindow(bg, win); errors.Is(err, repository.ErrSmartWindowClaimLost) {
		return cause // another worker has it: there is nothing to give back
	} else if err != nil {
		return errors.Join(cause, err)
	}
	slog.InfoContext(bg, "smart incident: work on a window was interrupted, it will be claimed again", "windowId", win.ID)
	return cause
}

// smartRetryDelay is the wait before a window's next attempt: a minute after the first, doubling, at most
// smartIncidentMaxRetryDelay.
func smartRetryDelay(attempts int) time.Duration {
	d := time.Minute
	for i := 1; i < attempts && d < smartIncidentMaxRetryDelay; i++ {
		d *= 2
	}
	return min(d, smartIncidentMaxRetryDelay)
}

// smartWindowPlan turns the analysis into the groups to raise. The AI service is a trust boundary: only the window's
// own alert types are used, each in one group at most; a group needs two or more firing types (one firing type is
// covered by its default incident, whatever resolving types sit with it); the title is made one plain line no longer
// than an incident subject; the model's other text loses control characters and is capped; a root cause needs a
// description, its rank is its place and its confidence is 0 to 100, and its evidence keeps only the window's alerts.
func smartWindowPlan(win domain.SmartWindow, types []*smartAlertType, groups []smartincident.Group, status string) domain.SmartWindowPlan {
	byID := map[string]*smartAlertType{}
	inWindow := map[string]bool{}
	for _, t := range types {
		byID[t.first.ID] = t
		for _, a := range t.alerts {
			inWindow[a.ID] = true
		}
	}
	placed := map[*smartAlertType]bool{}
	plan := domain.SmartWindowPlan{AnalysisStatus: status}
	for _, g := range groups {
		var groupTypes []*smartAlertType
		firing := 0
		for _, id := range g.AlertIDs {
			t := byID[id]
			if t == nil || placed[t] || slices.Contains(groupTypes, t) {
				continue
			}
			groupTypes = append(groupTypes, t)
			if t.firing {
				firing++
			}
		}
		if firing < 2 {
			continue
		}
		var members []domain.SmartMember
		for _, t := range groupTypes {
			placed[t] = true
			for _, a := range t.alerts {
				members = append(members, domain.SmartMember{AlertID: a.ID, Fingerprint: t.fingerprint, IncidentID: a.IncidentID})
			}
		}
		rec := domain.SmartIncidentRecord{GroupIndex: len(plan.Incidents), Title: cleanSmartTitle(g.Title),
			Summary: cleanSmartText(g.Summary), Reasoning: cleanSmartText(g.Reasoning),
			AIGenerated: status == domain.SmartAnalysisOK && !g.Leftover, Leftover: g.Leftover, Members: members,
			RootCauses: smartRootCauses(g.RootCauses, inWindow)}
		switch {
		case g.Leftover:
			rec.Title = cleanSmartTitle(fmt.Sprintf("%s %s: %d alerts not grouped by the analysis", win.Service, win.Environment, len(groupTypes)))
		case rec.Title == "":
			rec.Title = cleanSmartTitle(fmt.Sprintf("%s %s: %d alerts", win.Service, win.Environment, len(groupTypes)))
		}
		plan.Incidents = append(plan.Incidents, rec)
	}
	return plan
}

func smartRootCauses(in []smartincident.RootCause, inWindow map[string]bool) []domain.SmartRootCause {
	causes := slices.Clone(in)
	sort.SliceStable(causes, func(i, j int) bool { return causes[i].Rank < causes[j].Rank })
	var out []domain.SmartRootCause
	for _, rc := range causes {
		description := cleanSmartText(rc.Description)
		if description == "" {
			continue
		}
		var evidence []string
		for _, id := range rc.Evidence {
			if inWindow[id] && !slices.Contains(evidence, id) {
				evidence = append(evidence, id)
			}
		}
		out = append(out, domain.SmartRootCause{Rank: len(out) + 1, Description: description,
			ConfidenceScore: min(max(rc.ConfidenceScore, 0), 100), EvidenceAlertIDs: evidence})
	}
	return out
}

// cleanSmartTitle makes model text one plain line no longer than an incident subject: control and invisible
// formatting characters and line breaks become spaces, runs of spaces one.
func cleanSmartTitle(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.IsSpace(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(s, ""))
	return strings.TrimSpace(truncateRunes(strings.Join(strings.Fields(s), " "), maxWorkItemSubjectChars))
}

// cleanSmartText drops control characters but line breaks and tabs (a NUL would make PostgreSQL refuse the window's
// record), and caps the text.
func cleanSmartText(s string) string {
	s = strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, ""))
	return strings.TrimSpace(truncateRunes(strings.TrimSpace(s), smartIncidentTextRunes))
}

func (w *SmartIncidentCreator) complete(ctx context.Context, win domain.SmartWindow, result domain.SmartWindowResult, types int) error {
	result.ClaimedUntil = win.ClaimedUntil
	if err := w.repo.CompleteWindow(ctx, result); err != nil {
		return err
	}
	slog.InfoContext(ctx, "smart incident: window closed", "windowId", win.ID, "mode", w.cfg.Mode, "outcome", result.Outcome,
		"analysis", result.AnalysisStatus, "alertTypes", types, "smartIncidents", len(result.Incidents))
	return nil
}

// analyse asks the AI service to group the window. A failure a retry can fix is retried (retry true) until the
// window's last attempt; then, or at once for a permanent failure or a window too large to send, the analysis is
// unavailable: no groups, analysis FALLBACK, so the window closes NO_GROUP and raises nothing. Every alert already has
// the incident the processor raised for it, so that default flow covers the window; a guessed grouping would only add
// an incident whose resolve cascades to unrelated ones. A failure because ctx was cancelled (a shutdown) is
// errSmartInterrupted: neither retried nor closed.
func (w *SmartIncidentCreator) analyse(ctx context.Context, win domain.SmartWindow, types, firing []*smartAlertType) ([]smartincident.Group, string, bool, error) {
	if len(types) > smartIncidentMaxTypes {
		slog.WarnContext(ctx, "smart incident: too many alert types for one analysis, left to the default incident flow",
			"windowId", win.ID, "alertTypes", len(types), "firingTypes", len(firing))
		return nil, domain.SmartAnalysisFallback, false, nil
	}
	req := smartincident.Request{Service: win.Service, Environment: win.Environment, WindowStart: win.OpenedOn, WindowEnd: win.ClosesOn}
	for _, t := range types {
		state := "resolving"
		if t.firing {
			state = "firing"
		}
		req.Alerts = append(req.Alerts, smartincident.Alert{
			ID: t.first.ID, Number: t.first.Number, Source: t.first.Source, MetricName: t.first.MetricName,
			Severity: t.first.Severity, Category: t.first.Category, State: state,
			FirstReceivedOn: t.firstSeen, LastReceivedOn: t.lastSeen, FireCount: max(t.fireCount, 1),
		})
	}
	res, err := w.ai.Analyse(ctx, req)
	if err == nil {
		return res.Groups, domain.SmartAnalysisOK, false, nil
	}
	if ctx.Err() != nil {
		return nil, "", false, fmt.Errorf("%w: %w", errSmartInterrupted, err)
	}
	var apiErr *smartincident.Error
	permanent := errors.As(err, &apiErr) && apiErr.Permanent
	if !permanent && win.Attempts < w.cfg.MaxAttempts {
		return nil, "", true, err
	}
	slog.WarnContext(ctx, "smart incident: analysis unavailable, left to the default incident flow", "windowId", win.ID,
		"attempt", win.Attempts, "permanent", permanent, "firingTypes", len(firing), "err", err)
	return nil, domain.SmartAnalysisFallback, false, nil
}

// createIncident raises the smart incident, or finds the one an earlier attempt raised by its correlation tag (created
// false, number empty). Its severity is its worst firing alert's, decided here, never by the model; its creation note
// names its alerts and their incidents but carries none of the model's text: the analysis is the second note
// (addNotes), and the portal also shows it from the smart incident's own record.
func (w *SmartIncidentCreator) createIncident(ctx context.Context, win domain.SmartWindow, rec domain.SmartIncidentRecord, types []*smartAlertType) (id, number string, created bool, err error) {
	tag := fmt.Sprintf("[smart:%s:%d]", win.ID, rec.GroupIndex)
	if id, found, err := w.repo.IncidentByCorrelationID(ctx, tag); err != nil {
		return "", "", false, err
	} else if found {
		return id, "", false, nil
	}
	serviceID := w.cfg.DefaultServiceID
	if id, found, err := w.repo.ServiceIDByName(ctx, win.Service); err != nil {
		return "", "", false, err
	} else if found {
		serviceID = id
	}
	worst := 99
	category := domain.IncidentCategory("SERVICE_INTERRUPTION")
	for _, t := range types {
		if t.worstLevel < worst {
			worst = t.worstLevel
		}
		if c := alertIncidentCategory(t.first.Category); c == "SECURITY" {
			category = c
		}
	}
	if worst == 99 {
		worst = 1
	}
	impact, urgency := alertImpactUrgency(worst)
	note, err := w.creationNote(ctx, win, rec, types)
	if err != nil {
		return "", "", false, err
	}
	env := win.Environment
	if r := []rune(env); len(r) > smartIncidentEnvironmentRunes {
		env = string(r[:smartIncidentEnvironmentRunes])
	}
	req := domain.CreateIncidentRequest{
		CallerID:       w.cfg.CallerID,
		Category:       category,
		ServiceID:      serviceID,
		Impact:         impact,
		Urgency:        urgency,
		Subject:        rec.Title,
		WorkNotes:      &note,
		ContactType:    alertContactType(types[0].first.Source),
		CorrelationID:  &tag,
		Environment:    &env,
		SuppressPaging: !w.cfg.ByCall,
	}
	createCtx := auth.WithIdentity(ctx, auth.Identity{ClientID: smartIncidentActor})
	resp, err := w.incidents.CreateIncident(createCtx, req)
	if err != nil {
		return "", "", false, fmt.Errorf("create smart incident: %w", err)
	}
	if resp.Incident.ID == "" {
		return "", "", false, errors.New("create smart incident: no incident id in the response")
	}
	slog.InfoContext(ctx, "smart incident: created", "windowId", win.ID, "group", rec.GroupIndex,
		"incidentId", resp.Incident.ID, "incidentNumber", resp.Incident.Number, "alertTypes", len(types), "byCall", w.cfg.ByCall)
	return resp.Incident.ID, resp.Incident.Number, true, nil
}

func (w *SmartIncidentCreator) creationNote(ctx context.Context, win domain.SmartWindow, rec domain.SmartIncidentRecord, types []*smartAlertType) (string, error) {
	links := alertLinks{baseURL: w.cfg.PortalBaseURL, relative: w.cfg.RelativeAlertLinks}
	var b strings.Builder
	if rec.AIGenerated {
		b.WriteString("Smart incident: these alerts were grouped by root cause by an AI analysis (AI-generated, verify before acting). See the incident's smart analysis.")
	} else {
		b.WriteString("Smart incident: these alerts of one service and environment were grouped without an AI analysis.")
	}
	fmt.Fprintf(&b, "<br>Service: %s<br>Environment: %s<br>Window: %s to %s UTC", html.EscapeString(win.Service),
		html.EscapeString(win.Environment), win.OpenedOn.UTC().Format("2006-01-02 15:04:05"), win.ClosesOn.UTC().Format("15:04:05"))
	seen := map[string]bool{}
	var incidentNumbers []string
	b.WriteString("<br>Alerts:")
	for _, t := range types {
		for _, a := range t.alerts {
			fmt.Fprintf(&b, "<br>- %s (%s) %s", html.EscapeString(a.Number), alertLink(links, a.ID), html.EscapeString(alertOrNA(a.MetricName)))
			if a.IncidentNumber != "" && !seen[a.IncidentNumber] {
				seen[a.IncidentNumber] = true
				incidentNumbers = append(incidentNumbers, a.IncidentNumber)
			}
		}
	}
	if len(incidentNumbers) > 0 {
		fmt.Fprintf(&b, "<br>Linked incidents: %s", html.EscapeString(strings.Join(incidentNumbers, ", ")))
	}
	if win.PreviousWindowID != "" {
		previous, err := w.repo.SmartIncidentNumbersOfWindow(ctx, win.PreviousWindowID)
		if err != nil {
			return "", err
		}
		if len(previous) > 0 {
			fmt.Fprintf(&b, "<br>Continues the smart incident(s) of the previous window: %s", html.EscapeString(strings.Join(previous, ", ")))
		}
	}
	return b.String(), nil
}
