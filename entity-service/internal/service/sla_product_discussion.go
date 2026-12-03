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

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/slacalendar"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/slacondition"
)

// The SLA engine for product discussions (work items of type PRODUCT_DISCUSSION). The
// generic core in sla_subject.go does the policy decisions; this file supplies
// the subject (facts), and the four engine methods. Nothing here publishes an
// event: product-discussion SLA rows must never reach csm-notification-service.

// Condition fields of a product discussion's facts, the names an sla_policy
// condition (migration 0312_product_discussions.sql) refers to.
const (
	pdFieldPriority    = "priority"
	pdFieldState       = "state"
	pdFieldWaitsOn     = "waits_on"
	pdFieldGitHubState = "github_state"
	pdFieldCategory    = "category"
	// pdFieldAcknowledged is "TRUE" once the issue has a GitHub comment by someone other
	// than the portal's own accounts (migration 0312_product_discussions.sql), absent before.
	pdFieldAcknowledged = "acknowledged"
)

// Product discussion statuses and waits_on values used when facts are derived (the
// vocabulary of work_item_status_event, migration 0312_product_discussions.sql).
const (
	pdStateOpen      = "OPEN"
	pdStateClosed    = "CLOSED"
	pdStateReopened  = "REOPENED"
	pdStateResolved  = "RESOLVED"
	pdStateWOC       = "WAITING_ON_CS"
	pdWaitsCS        = "CS"
	pdWaitsNobody    = "NOBODY"
	pdWaitsProduct   = "PRODUCT_TEAM"
	pdFamily         = "PRODUCT_DISCUSSION"
	pdStageCancelled = "CANCELLED"
	pdStageAchieved  = "ACHIEVED"
	pdStagePaused    = "PAUSED"
	pdStageRunning   = "IN_PROGRESS"
)

var errProductDiscussionSLAUnsupported = errors.New("sla engine: repository does not support product discussion clocks")

// WorkItemSLAEngine is the product-discussion half of the SLA engine. Every method
// is best-effort like the rest of the engine: failures are logged and never
// reach the caller as a panic, and the first failure is also returned so
// callers and tests can see it. None publishes an event.
type WorkItemSLAEngine interface {
	// RegisterWorkItemClocks registers a clock for every policy that applies to
	// the issue, back-dated to its creation, then rebuilds it from the issue's
	// status history.
	RegisterWorkItemClocks(ctx context.Context, workItemID string) error
	// ApplyWorkItemStatusEffects applies a stored status event. newest says
	// whether it is the newest stored event: then it is applied inline at the
	// event's own time (pause, resume or complete; a reopen registers a new
	// clock). An older event is never replayed inline: the clocks are rebuilt
	// from history instead.
	ApplyWorkItemStatusEffects(ctx context.Context, workItemID string, at time.Time, newest bool) error
	// ReviseWorkItemClocks handles a priority change: clocks whose policy no
	// longer applies are cancelled at `at`, the applicable policy gets a clock
	// back-dated to the issue's creation, and the clocks are rebuilt.
	ReviseWorkItemClocks(ctx context.Context, workItemID string, at time.Time) error
	// RecalculateWorkItemClocks rebuilds the newest clock of every policy of the
	// issue from the full status timeline, deterministically.
	RecalculateWorkItemClocks(ctx context.Context, workItemID string) error
}

var _ WorkItemSLAEngine = (*slaEngineService)(nil)

// productDiscussionFacts is what a product-discussion policy condition is evaluated on.
type productDiscussionFacts struct {
	priority    string // "" when the issue has none (the field is then absent)
	category    string
	state       string // effective normalised status, see productDiscussionState
	waitsOn     string
	githubState string
	// acknowledged is "TRUE" when the issue has been acknowledged at the evaluated time
	// (a first GitHub comment by a non-bot login exists by then), "" otherwise.
	acknowledged string
}

func (f productDiscussionFacts) Field(name string) (string, bool) {
	var v string
	switch name {
	case pdFieldPriority:
		v = f.priority
	case pdFieldState:
		v = f.state
	case pdFieldWaitsOn:
		v = f.waitsOn
	case pdFieldGitHubState:
		v = f.githubState
	case pdFieldCategory:
		v = f.category
	case pdFieldAcknowledged:
		v = f.acknowledged
	default:
		return "", false
	}
	return v, v != ""
}

func (f productDiscussionFacts) Present(name string) bool {
	v, ok := f.Field(name)
	return ok && v != ""
}

func (f productDiscussionFacts) Date(string) (time.Time, bool) { return time.Time{}, false }

// productDiscussionState is the issue's effective status: CLOSED when GitHub says
// closed; else REOPENED when the board still says RESOLVED/CLOSED but a GitHub
// reopen event is newer than the latest board event (the card was not moved
// back, P-45: a reopen restarts the clock); else the board status; else OPEN
// (not on a board). boardAt/reopenAt are the times of the latest board event and
// of the latest GitHub reopen event (nil: none).
func productDiscussionState(githubState string, boardStatus string, boardAt, reopenAt *time.Time) string {
	switch {
	case githubState == pdStateClosed:
		return pdStateClosed
	case (boardStatus == pdStateResolved || boardStatus == pdStateClosed) && reopenAt != nil && (boardAt == nil || reopenAt.After(*boardAt)):
		return pdStateReopened
	case boardStatus != "":
		return boardStatus
	default:
		return pdStateOpen
	}
}

// productDiscussionWaitsOn is who the issue waits on in state: "CS" in
// WAITING_ON_CS always, NOBODY once resolved or closed, else what the status
// map gave the board move that put it there (boardWaitsOn), else the product team.
func productDiscussionWaitsOn(state, boardWaitsOn string) string {
	switch {
	case state == pdStateWOC:
		return pdWaitsCS
	case state == pdStateClosed || state == pdStateResolved:
		return pdWaitsNobody
	case boardWaitsOn != "":
		return boardWaitsOn
	default:
		return pdWaitsProduct
	}
}

func nonNilString(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// productDiscussionFactsFrom builds the current facts from the stored rows.
func productDiscussionFactsFrom(f repository.ProductDiscussionSLAFacts) productDiscussionFacts {
	board := nonNilString(f.BoardStatus)
	state := productDiscussionState(f.GitHubState, board, f.LatestBoardEventOn, f.LatestReopenEventOn)
	waits := ""
	if state == board {
		waits = f.BoardWaitsOn
	}
	ack := ""
	if f.AcknowledgedOn != nil {
		ack = pdAcknowledged
	}
	return productDiscussionFacts{
		priority: nonNilString(f.Priority), category: nonNilString(f.Category),
		state: state, waitsOn: productDiscussionWaitsOn(state, waits), githubState: githubStateOrOpen(f.GitHubState),
		acknowledged: ack,
	}
}

// pdAcknowledged is the value of the acknowledged fact once it holds.
const pdAcknowledged = "TRUE"

func githubStateOrOpen(s string) string {
	if s == "" {
		return pdStateOpen
	}
	return s
}

// identityFacts is the same issue with its status neutralised: it answers "does
// this policy belong to this issue at all", whatever state the issue is in and
// whether it has been acknowledged (an acknowledged issue's RESPONSE policy stays
// relevant, so its clock is rebuilt and reads ACHIEVED at the comment's time).
func (f productDiscussionFacts) identityFacts() productDiscussionFacts {
	f.state, f.waitsOn, f.githubState, f.acknowledged = pdStateOpen, pdWaitsProduct, pdStateOpen, ""
	return f
}

var productDiscussionSLALogs = &slaSubjectLogs{
	idKey:                "workItemId",
	noPolicy:             "sla engine: not registering product discussion clocks, no applicable policy matched",
	registerFailed:       "sla engine: register product discussion clock failed",
	alreadyRegistered:    "sla engine: product discussion clock already registered, skipped",
	reviseSkipped:        "sla engine: revise product discussion clocks skipped, a policy lookup failed",
	reviseRetry:          "sla engine: revise product discussion clocks failed, retrying once",
	reviseFailed:         "sla engine: revise product discussion clocks for priority change failed",
	reviseCancelled:      "sla engine: cancelled product discussion clocks for priority change",
	activeLookupFailed:   "sla engine: apply product discussion status effects: active clock policies lookup failed",
	reevalRegisterFailed: "sla engine: apply product discussion status effects: register newly-applicable clock failed",
	effectsPrefix:        "sla engine: apply product discussion status effects",
}

// productDiscussionSLASubject is a product discussion with its facts loaded.
type productDiscussionSLASubject struct {
	id        string
	facts     productDiscussionFacts
	createdOn time.Time
	// closedOn/updatedOn are the link's github_closed_on/github_updated_on: the
	// best known instants for a state the status timeline does not record.
	closedOn, updatedOn *time.Time
	// acknowledgedOn is when the issue was first acknowledged (nil: not yet).
	acknowledgedOn *time.Time
}

func productDiscussionSubjectFrom(id string, f repository.ProductDiscussionSLAFacts) productDiscussionSLASubject {
	return productDiscussionSLASubject{id: id, facts: productDiscussionFactsFrom(f), createdOn: f.CreatedOn, closedOn: f.GitHubClosedOn, updatedOn: f.GitHubUpdatedOn, acknowledgedOn: f.AcknowledgedOn}
}

func (p productDiscussionSLASubject) Kind() string              { return "product_discussion" }
func (p productDiscussionSLASubject) ID() string                { return p.id }
func (p productDiscussionSLASubject) Facts() slacondition.Facts { return p.facts }
func (p productDiscussionSLASubject) CreatedOn() time.Time      { return p.createdOn }

// TerminalNow is false: there is no CLOSED safety net, the policy's own stop
// condition completes the clock in a terminal state.
func (p productDiscussionSLASubject) TerminalNow() bool { return false }

// IsPolicy is unused: a product discussion resolves by Family, never by markers.
func (p productDiscussionSLASubject) IsPolicy(...string) bool { return true }
func (p productDiscussionSLASubject) Family() string          { return pdFamily }
func (p productDiscussionSLASubject) logs() *slaSubjectLogs   { return productDiscussionSLALogs }

// ConditionText: policies of this family have source CSM, their text is the
// neutral grammar as written.
func (p productDiscussionSLASubject) ConditionText(_ repository.SLAPolicyRef, raw string) string {
	return raw
}

// productDiscussionTimedSLASubject is the subject of an inline status event: the
// core applies it at the event's own time.
type productDiscussionTimedSLASubject struct {
	productDiscussionSLASubject
	at time.Time
}

func (p productDiscussionTimedSLASubject) EventTime() time.Time { return p.at }

var (
	_ slaSubject           = productDiscussionSLASubject{}
	_ slaSubject           = productDiscussionTimedSLASubject{}
	_ slaEventTimedSubject = productDiscussionTimedSLASubject{}
)

// loadProductDiscussionSubject reads the issue's current facts.
func (s *slaEngineService) loadProductDiscussionSubject(ctx context.Context, workItemID string) (productDiscussionSLASubject, error) {
	if s.pd == nil {
		return productDiscussionSLASubject{}, errProductDiscussionSLAUnsupported
	}
	f, err := s.pd.GetProductDiscussionSLAFacts(ctx, workItemID)
	if err != nil {
		slog.ErrorContext(ctx, "sla engine: load product discussion facts failed", "workItemId", workItemID, "err", err)
		return productDiscussionSLASubject{}, err
	}
	return productDiscussionSubjectFrom(workItemID, f), nil
}

// RegisterWorkItemClocks implements WorkItemSLAEngine.
func (s *slaEngineService) RegisterWorkItemClocks(ctx context.Context, workItemID string) error {
	return s.RecalculateWorkItemClocks(ctx, workItemID)
}

// RecalculateWorkItemClocks implements WorkItemSLAEngine. It registers a clock
// for every policy that applies now and has no open clock, then rebuilds the
// newest non-cancelled clock of every policy that belongs to the issue (by its
// identity, whatever its state, so an ACHIEVED clock of a resolved issue is
// rebuilt too). A relevant policy with no sla row at all gets one even when the
// issue is already resolved or closed (an imported issue), which then ends
// ACHIEVED where the terminal run began.
func (s *slaEngineService) RecalculateWorkItemClocks(ctx context.Context, workItemID string) error {
	return s.syncClocksLocked(ctx, workItemID, true)
}

// syncClocksLocked loads the candidate policies (every pool read happens here, before
// the transaction), then decides, registers and rebuilds under the per-issue lock.
// createMissing adds the "relevant policy with no row at all" registration
// (Recalculate only).
func (s *slaEngineService) syncClocksLocked(ctx context.Context, workItemID string, createMissing bool) error {
	if s.pd == nil {
		return errProductDiscussionSLAUnsupported
	}
	// No facts are read here: runLocked reads them under the lock (tx.Facts answers
	// ErrProductDiscussionNotFound for a work item that is not a product discussion, as the
	// pool read did). Only the candidate policies are read here; which of them apply is decided under
	// the lock on the facts read there, so a recalculation racing a priority change
	// cannot register a clock of the old priority.
	candidates, err := s.loadProductDiscussionCandidates(ctx)
	if err != nil {
		return errors.Join(errors.New("sla engine: product discussion policy lookup failed"), err)
	}
	return s.runLocked(ctx, workItemID, nil, nil, true, createMissing, nil, &pdRevise{candidates: candidates, matchOnly: true})
}

// loadProductDiscussionCandidates reads (from the pool) the candidate product
// discussion policies of every target, for a decision made later under the lock.
func (s *slaEngineService) loadProductDiscussionCandidates(ctx context.Context) (map[string][]repository.SLAPolicyRef, error) {
	out := make(map[string][]repository.SLAPolicyRef, len(slaTargetOrder))
	for _, clockType := range slaTargetOrder {
		target := slaClockTypeTarget[clockType]
		cands, err := s.resolver.loadCandidates(ctx, target, pdFamily)
		if err != nil {
			return nil, err
		}
		out[target] = cands
	}
	return out, nil
}

// runLocked is the transactional half: under the per-issue lock it reads the
// facts, registers the applicable policies (when register) and rebuilds the
// newest clock of every relevant one. The policy lists are resolved by the
// caller: the callback uses only tx, never the pool. A non-nil retireKeep first
// marks CANCELLED the finished clocks of every other product-discussion
// policy, unless the discussion is resolved or closed (which keeps its results);
// the state is the one read inside the transaction.
//
// A non-nil revise (only ReviseWorkItemClocks passes one) makes the whole decision
// inside the lock instead: applicable, relevant and the keep set are recomputed here
// from the facts read under the lock (the candidate policies were loaded before the
// transaction), the open clocks of every other policy are cancelled, and the same
// decision then drives the retire, register and rebuild steps. Two follow-ups racing
// on a priority change therefore cannot act on a stale priority.
func (s *slaEngineService) runLocked(ctx context.Context, workItemID string, applicable, relevant []repository.SLAPolicyRef, register, createMissing bool, retireKeep map[string]bool, revise *pdRevise) error {
	cancelled := 0
	err := s.pd.WithProductDiscussionLock(ctx, workItemID, func(ctx context.Context, tx repository.ProductDiscussionSLATx) error {
		cancelled = 0
		subj, err := s.loadProductDiscussionSubjectTx(ctx, workItemID, tx)
		if err != nil {
			return err
		}
		var errs []error
		if revise != nil && revise.matchOnly {
			if applicable, relevant, err = s.matchInLock(ctx, subj, revise.candidates); err != nil {
				return err
			}
		} else if revise != nil {
			var n int
			applicable, relevant, retireKeep, n, err = s.reviseDecision(ctx, workItemID, tx, subj, revise)
			if err != nil {
				return err
			}
			cancelled = n
		}
		if retireKeep != nil && subj.facts.state != pdStateResolved && subj.facts.state != pdStateClosed {
			keepIDs := make([]string, 0, len(retireKeep))
			for id := range retireKeep {
				keepIDs = append(keepIDs, id)
			}
			if _, err := tx.RetireFinishedClocksExcept(ctx, keepIDs); err != nil {
				return err
			}
		}
		if register {
			for _, p := range applicable {
				if _, err := s.registerClock(ctx, tx.RegisterClock, subj, p); err != nil {
					errs = append(errs, err)
				}
			}
		}
		errs = append(errs, s.rebuildRelevantClocks(ctx, tx, subj, relevant, createMissing)...)
		return errors.Join(errs...)
	})
	if err != nil {
		slog.ErrorContext(ctx, "sla engine: product discussion clock sync failed", "workItemId", workItemID, "err", err)
		return err
	}
	if cancelled > 0 {
		slog.InfoContext(ctx, productDiscussionSLALogs.reviseCancelled, productDiscussionSLALogs.idKey, workItemID, "count", cancelled)
	}
	return nil
}

// pdRevise carries what ReviseWorkItemClocks loads before the transaction: the
// candidate policies per target (read from the pool) and the event time of the
// cancellations.
type pdRevise struct {
	candidates map[string][]repository.SLAPolicyRef
	at         time.Time
	// matchOnly (RecalculateWorkItemClocks) decides only applicable and relevant
	// from the candidates under the lock: nothing is cancelled or retired.
	matchOnly bool
}

// matchInLock evaluates the pre-loaded candidates against the facts read under the
// lock (subj). It uses no pool.
func (s *slaEngineService) matchInLock(ctx context.Context, subj productDiscussionSLASubject, candidates map[string][]repository.SLAPolicyRef) (applicable, relevant []repository.SLAPolicyRef, err error) {
	resolve := func(ctx context.Context, target string, sj slaSubject) ([]repository.SLAPolicyRef, error) {
		return s.resolver.matchCandidates(ctx, target, sj, candidates[target]), nil
	}
	applicable, _ = s.resolveApplicablePoliciesWith(ctx, subj, resolve)
	relevant, err = s.relevantPoliciesWith(ctx, subj, resolve)
	return applicable, relevant, err
}

// reviseDecision evaluates the pre-loaded candidates against the facts read under the
// lock (subj), cancels the open clocks of every policy that no longer belongs to the
// issue, and returns the lists the register, retire and rebuild steps use. It uses
// only tx.
func (s *slaEngineService) reviseDecision(ctx context.Context, workItemID string, tx repository.ProductDiscussionSLATx, subj productDiscussionSLASubject, rv *pdRevise) (applicable, relevant []repository.SLAPolicyRef, keep map[string]bool, cancelled int, err error) {
	lg := productDiscussionSLALogs
	if applicable, relevant, err = s.matchInLock(ctx, subj, rv.candidates); err != nil {
		return nil, nil, nil, 0, err
	}
	// keep = applicable (start condition on the current facts) plus relevant by identity
	// (start condition with state and acknowledged neutralised). An open RESPONSE clock
	// whose acknowledgement was just stored no longer satisfies its start condition
	// (acknowledgedISEMPTY), so "applicable" alone would cancel it and lose a met
	// acknowledgement; the rebuild completes it instead. A clock of another
	// priority (identity no longer matches) and of a retired policy (not a candidate
	// at all) are still cancelled.
	keep = make(map[string]bool, len(applicable)+len(relevant))
	for _, p := range applicable {
		keep[p.ID] = true
	}
	for _, p := range relevant {
		keep[p.ID] = true
	}
	for _, clockType := range slaTargetOrder {
		target := slaClockTypeTarget[clockType]
		open, err := tx.ActiveClockPolicies(ctx, target)
		if err != nil {
			slog.ErrorContext(ctx, lg.activeLookupFailed, lg.idKey, workItemID, "clockType", target, "err", err)
			return nil, nil, nil, 0, err
		}
		for _, p := range open {
			if p.AppliesTo != pdFamily || keep[p.ID] {
				continue
			}
			done, err := tx.CancelClockByPolicyAt(ctx, target, p.ID, rv.at)
			if err != nil {
				slog.ErrorContext(ctx, lg.reviseFailed, lg.idKey, workItemID, "policy", p.Name, "err", err)
				return nil, nil, nil, 0, err
			}
			if done {
				cancelled++
			}
		}
	}
	return applicable, relevant, keep, cancelled, nil
}

// loadProductDiscussionSubjectTx is loadProductDiscussionSubject inside a locked transaction.
func (s *slaEngineService) loadProductDiscussionSubjectTx(ctx context.Context, workItemID string, tx repository.ProductDiscussionSLATx) (productDiscussionSLASubject, error) {
	f, err := tx.Facts(ctx)
	if err != nil {
		return productDiscussionSLASubject{}, err
	}
	return productDiscussionSubjectFrom(workItemID, f), nil
}

// registerClock registers policy back-dated to the issue's creation through reg
// unless it already has an open clock (RegisterWorkItemClock's own guard). It
// reports whether a row was inserted.
func (s *slaEngineService) registerClock(ctx context.Context, reg func(context.Context, repository.SLAPolicyRef, time.Time) (bool, error), subj productDiscussionSLASubject, p repository.SLAPolicyRef) (bool, error) {
	registered, err := reg(ctx, p, subj.createdOn)
	if err != nil {
		slog.ErrorContext(ctx, productDiscussionSLALogs.registerFailed, "workItemId", subj.id, "clockType", p.Target, "policy", p.Name, "err", err)
		return false, err
	}
	if !registered {
		slog.DebugContext(ctx, productDiscussionSLALogs.alreadyRegistered, "workItemId", subj.id, "clockType", p.Target, "policy", p.Name)
	}
	return registered, nil
}

// relevantPoliciesWith lists the policies that belong to the issue whatever its
// status (start condition evaluated on its identity facts), with the per-target
// resolution supplied by the caller (see resolveApplicablePoliciesWith).
func (s *slaEngineService) relevantPoliciesWith(ctx context.Context, subj productDiscussionSLASubject, resolve func(context.Context, string, slaSubject) ([]repository.SLAPolicyRef, error)) ([]repository.SLAPolicyRef, error) {
	identity := subj
	identity.facts = subj.facts.identityFacts()
	var out []repository.SLAPolicyRef
	for _, clockType := range slaTargetOrder {
		matches, err := resolve(ctx, slaClockTypeTarget[clockType], identity)
		if err != nil {
			return nil, err
		}
		out = append(out, matches...)
	}
	return out, nil
}

// rebuildRelevantClocks rebuilds the newest non-cancelled clock of every
// given relevant policy from the full timeline (tx only, no pool reads).
func (s *slaEngineService) rebuildRelevantClocks(ctx context.Context, tx repository.ProductDiscussionSLATx, subj productDiscussionSLASubject, policies []repository.SLAPolicyRef, createMissing bool) []error {
	var errs []error
	// A resolved or closed discussion that already has a clock of any product-discussion
	// policy (retired ones included) keeps its results: creating the missing clocks of
	// the current policies would add rows the read side shows in place of the old
	// result. An imported resolved issue with no clock at all still gets them.
	if createMissing && (subj.facts.state == pdStateResolved || subj.facts.state == pdStateClosed) {
		has, err := tx.HasAnyProductDiscussionClock(ctx)
		if err != nil {
			errs = append(errs, err)
			createMissing = false
		} else if has {
			createMissing = false
		}
	}
	// One timeline read (on first need: an issue with no clock to rebuild reads none) and
	// one instant for every policy of the issue, so its RESPONSE and RESOLUTION clocks are
	// restated at the same moment. Registering a clock does not change the timeline.
	tl := &pdTimeline{tx: tx}
	now := s.clock()
	for _, p := range policies {
		if createMissing {
			if row, ok, err := tx.LatestClockRow(ctx, p.ID); err != nil {
				errs = append(errs, err)
				continue
			} else if !ok || row.Stage == pdStageCancelled {
				if _, err := s.registerClock(ctx, tx.RegisterClock, subj, p); err != nil {
					errs = append(errs, err)
					continue
				}
			}
		}
		if err := s.rebuildLatestClock(ctx, tx, tl, now, subj, p); err != nil {
			errs = append(errs, err)
		}
	}
	return errs
}

// pdTimeline reads the issue's status timeline once per transaction, on first use.
type pdTimeline struct {
	tx     repository.ProductDiscussionSLATx
	events []repository.ProductDiscussionStatusEvent
	loaded bool
}

func (t *pdTimeline) get(ctx context.Context) ([]repository.ProductDiscussionStatusEvent, error) {
	if !t.loaded {
		events, err := t.tx.Timeline(ctx)
		if err != nil {
			return nil, err
		}
		t.events, t.loaded = events, true
	}
	return t.events, nil
}

// rebuildLatestClock restates policy's newest sla row (unless none or
// CANCELLED) from the issue's status timeline, as of now.
func (s *slaEngineService) rebuildLatestClock(ctx context.Context, tx repository.ProductDiscussionSLATx, tl *pdTimeline, now time.Time, subj productDiscussionSLASubject, p repository.SLAPolicyRef) error {
	row, ok, err := tx.LatestClockRow(ctx, p.ID)
	if err != nil {
		slog.ErrorContext(ctx, "sla engine: rebuild product discussion clock: latest row lookup failed", "workItemId", subj.id, "policy", p.Name, "err", err)
		return err
	}
	if !ok || row.Stage == pdStageCancelled {
		return nil
	}
	events, err := tl.get(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "sla engine: rebuild product discussion clock: timeline failed", "workItemId", subj.id, "policy", p.Name, "err", err)
		return err
	}
	segs := pdWithCurrentState(productDiscussionSegments(subj.facts, events, subj.acknowledgedOn), subj.facts, events, subj.createdOn, now, subj.closedOn, subj.updatedOn, subj.acknowledgedOn)
	st := rebuildProductDiscussionClock(p, subj.createdOn, now, segs)
	if err := tx.RewriteClock(ctx, row.ID, st); err != nil {
		slog.ErrorContext(ctx, "sla engine: rebuild product discussion clock: write failed", "workItemId", subj.id, "policy", p.Name, "err", err)
		return err
	}
	return nil
}

// ApplyWorkItemStatusEffects implements WorkItemSLAEngine.
func (s *slaEngineService) ApplyWorkItemStatusEffects(ctx context.Context, workItemID string, at time.Time, newest bool) error {
	if !newest {
		return s.RecalculateWorkItemClocks(ctx, workItemID)
	}
	base, err := s.loadProductDiscussionSubject(ctx, workItemID)
	if err != nil {
		return err
	}
	subj := productDiscussionTimedSLASubject{productDiscussionSLASubject: base, at: at.UTC()}
	errs := []error{s.applyEffectsToOpenClocks(ctx, subj)}

	// A policy that now applies and has no open clock is a reopen (or the first
	// event of an issue never registered): register it back-dated and rebuild it
	// so the history before now counts. Which policies apply is decided under the
	// per-issue lock on the facts read there (as RecalculateWorkItemClocks does), so a
	// priority change committed after the read of base cannot register a clock of the
	// old priority.
	//
	// The inline updates above are the event-time writes. A rebuild running at the
	// same time may have read the timeline before this event committed and then
	// overwritten them, so always end with a locked rebuild: it reads committed
	// state and produces the same figures. It also repairs a registration whose
	// own rebuild failed.
	errs = append(errs, s.syncClocksLocked(ctx, workItemID, false))
	return errors.Join(errs...)
}

// ReviseWorkItemClocks implements WorkItemSLAEngine. The candidate policies are
// loaded here (pool reads); everything that depends on the issue's facts is decided
// inside the per-issue lock by runLocked/reviseDecision, from the facts read there.
//
// createMissing: a priority change on an already acknowledged discussion registers no
// RESPONSE clock through "applicable" (acknowledgedISEMPTY is false), so the new
// priority's clock is created through the relevant-by-identity path and rebuilt to
// ACHIEVED at the acknowledgement. The closed-discussion guard still protects
// resolved/closed issues.
func (s *slaEngineService) ReviseWorkItemClocks(ctx context.Context, workItemID string, at time.Time) error {
	if s.pd == nil {
		return errProductDiscussionSLAUnsupported
	}
	cands, err := s.loadProductDiscussionCandidates(ctx)
	if err != nil {
		// An incomplete list would cancel clocks with no replacement committed.
		slog.ErrorContext(ctx, productDiscussionSLALogs.reviseSkipped, productDiscussionSLALogs.idKey, workItemID)
		return errors.New("sla engine: product discussion policy lookup failed")
	}
	rv := &pdRevise{candidates: cands, at: at.UTC()}
	return s.runLocked(ctx, workItemID, nil, nil, true, true, nil, rv)
}

// pdSegment is a stretch of the issue's life with one set of facts, from `from`
// to the next segment's `from` (open-ended for the last).
type pdSegment struct {
	from  time.Time // the zero time for the first segment: from the beginning
	facts productDiscussionFacts
}

// productDiscussionSegments replays the timeline: the latest board status (events
// with a raw status) and open/closed (GitHub close and reopen events, which
// have none) are tracked separately; the effective state is productDiscussionState
// of the two. Priority and category are the issue's current ones throughout.
//
// acknowledgedOn (nil: not acknowledged) is replayed as a pseudo-event in timeline
// order: segments before it have acknowledged "" and every segment from it on has
// "TRUE". An event at the very instant of the acknowledgement is applied first (the
// acknowledgement goes after events of the same instant); one occurring later comes
// after it.
func productDiscussionSegments(current productDiscussionFacts, events []repository.ProductDiscussionStatusEvent, acknowledgedOn *time.Time) []pdSegment {
	closed := false
	board, boardWaits := "", ""
	acked := false
	var boardAt, reopenAt *time.Time
	mk := func() productDiscussionFacts {
		gh := pdStateOpen
		if closed {
			gh = pdStateClosed
		}
		state := productDiscussionState(gh, board, boardAt, reopenAt)
		waits := ""
		if state == board {
			waits = boardWaits
		}
		ack := ""
		if acked {
			ack = pdAcknowledged
		}
		return productDiscussionFacts{
			priority: current.priority, category: current.category,
			state: state, waitsOn: productDiscussionWaitsOn(state, waits), githubState: gh,
			acknowledged: ack,
		}
	}
	segs := []pdSegment{{facts: mk()}}
	acknowledge := func() {
		acked = true
		segs = append(segs, pdSegment{from: acknowledgedOn.UTC(), facts: mk()})
	}
	for _, ev := range events {
		if acknowledgedOn != nil && !acked && ev.OccurredAt.After(*acknowledgedOn) {
			acknowledge()
		}
		switch {
		case ev.IsBoardMove:
			at := ev.OccurredAt.UTC()
			board, boardWaits, boardAt = ev.ToStatus, ev.WaitsOn, &at
		case ev.ToStatus == pdStateClosed:
			closed = true
		case ev.ToStatus == pdStateReopened:
			at := ev.OccurredAt.UTC()
			closed, reopenAt = false, &at
		default:
			continue
		}
		segs = append(segs, pdSegment{from: ev.OccurredAt.UTC(), facts: mk()})
	}
	if acknowledgedOn != nil && !acked {
		acknowledge()
	}
	return segs
}

// pdWithCurrentState appends a synthetic final segment when the issue's current
// state (from the link) differs from where the timeline ends: Phase 1's backfill
// and reconcile write board history but no CLOSED/REOPENED events, so a closed
// issue whose last board event is In Progress would otherwise run forever. The
// segment starts at the best known instant: github_closed_on for CLOSED, else the
// later of the last event (the acknowledgement counts as an event) and creation, or
// github_updated_on when later than that and not in the future. It is never earlier
// than the last event, the acknowledgement or creation. The acknowledged fact takes
// part in the "differs" check like the state does.
func pdWithCurrentState(segs []pdSegment, cur productDiscussionFacts, events []repository.ProductDiscussionStatusEvent, createdOn, now time.Time, closedOn, updatedOn, acknowledgedOn *time.Time) []pdSegment {
	last := segs[len(segs)-1].facts
	if last.state == cur.state && last.githubState == cur.githubState && last.acknowledged == cur.acknowledged {
		return segs
	}
	from := createdOn.UTC()
	if n := len(events); n > 0 && events[n-1].OccurredAt.After(from) {
		from = events[n-1].OccurredAt.UTC()
	}
	if cur.state == pdStateClosed {
		if closedOn != nil && closedOn.UTC().After(from) {
			from = closedOn.UTC()
		}
	} else if updatedOn != nil && updatedOn.UTC().After(from) && !updatedOn.UTC().After(now) {
		from = updatedOn.UTC()
	}
	// The start above ignores the acknowledgement: it is the best known instant of the
	// state change. When the acknowledgement came later, the synthetic segment goes before
	// the acknowledgement segment (which is then the last one, since every event is at or
	// before `from`), still unacknowledged, and the acknowledgement segment carries the
	// current state. Otherwise the synthetic segment is acknowledged already.
	if acknowledgedOn != nil && cur.acknowledged != "" && acknowledgedOn.UTC().After(from) && len(segs) > 1 &&
		segs[len(segs)-1].facts.acknowledged != "" && segs[len(segs)-1].from.Equal(acknowledgedOn.UTC()) {
		pre := cur
		pre.acknowledged = ""
		out := append([]pdSegment{}, segs[:len(segs)-1]...)
		return append(out, pdSegment{from: from, facts: pre}, pdSegment{from: acknowledgedOn.UTC(), facts: cur})
	}
	return append(segs, pdSegment{from: from, facts: cur})
}

type pdSegClass int

const (
	pdAccrues pdSegClass = iota
	pdPausedSeg
	pdTerminalSeg
)

func pdLaterOf(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func pdEarlierOf(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

// rebuildProductDiscussionClock restates a clock from the issue's segments. The
// clock starts at createdOn. A segment does not accrue when the policy's pause
// or stop condition is true for its facts (so waiting on CS, resolved and
// closed time never accrue). Currently terminal: ACHIEVED, ended where the
// trailing run of terminal segments starts. Currently paused: PAUSED, paused_on
// where the trailing pause run starts. Else IN_PROGRESS. pause_duration is the
// wall-clock non-accruing time before that point, business_pause_duration the
// same intervals on the policy's calendar, and the snapshot columns are the
// clock's figures as of end_on, paused_on or now.
func rebuildProductDiscussionClock(policy repository.SLAPolicyRef, createdOn, now time.Time, segs []pdSegment) repository.ProductDiscussionClockState {
	cal, _ := slacalendar.For(policy.Schedule)
	var stop, pause slacondition.Condition
	if policy.StopCondition != "" {
		stop = slacondition.Parse(policy.StopCondition)
	}
	if policy.PauseCondition != "" {
		pause = slacondition.Parse(policy.PauseCondition)
	}
	class := func(i int) pdSegClass {
		f := segs[i].facts
		switch {
		case stop != nil && stop.Evaluate(f):
			return pdTerminalSeg
		case pause != nil && pause.Evaluate(f):
			return pdPausedSeg
		default:
			return pdAccrues
		}
	}

	start := createdOn.UTC()
	n := len(segs)
	st := repository.ProductDiscussionClockState{StartOn: start}
	var snapAt, windowEnd time.Time
	switch class(n - 1) {
	case pdTerminalSeg:
		i := n - 1
		for i > 0 && class(i-1) == pdTerminalSeg {
			i--
		}
		end := pdLaterOf(segs[i].from, start)
		st.Stage, st.EndOn = pdStageAchieved, &end
		snapAt, windowEnd = end, end
	case pdPausedSeg:
		i := n - 1
		for i > 0 && class(i-1) == pdPausedSeg {
			i--
		}
		pausedOn := pdLaterOf(segs[i].from, start)
		st.Stage, st.PausedOn = pdStagePaused, &pausedOn
		snapAt, windowEnd = pausedOn, pausedOn
	default:
		st.Stage = pdStageRunning
		snapAt, windowEnd = now.UTC(), now.UTC()
	}

	for i := range segs {
		if class(i) == pdAccrues {
			continue
		}
		lo := pdLaterOf(segs[i].from, start)
		hi := windowEnd
		if i < n-1 {
			hi = pdEarlierOf(segs[i+1].from, windowEnd)
		}
		if hi.After(lo) {
			st.PauseDuration += hi.Sub(lo)
			st.BusinessPauseDuration += cal.Elapsed(lo, hi)
		}
	}

	elapsed := cal.Elapsed(start, snapAt) - st.BusinessPauseDuration
	if elapsed < 0 {
		elapsed = 0
	}
	st.BusinessDuration = elapsed
	st.RemainingDuration = policy.Duration - elapsed
	if st.RemainingDuration < 0 {
		st.RemainingDuration = 0
	}
	if policy.Duration > 0 {
		st.ElapsedPercentage = elapsed.Seconds() / policy.Duration.Seconds() * 100
	}
	// A zero-duration (mis-seeded) policy is never breached, as computeProductDiscussionSLA
	// treats a zero budget.
	st.HasBreached = policy.Duration > 0 && elapsed >= policy.Duration
	return st
}
