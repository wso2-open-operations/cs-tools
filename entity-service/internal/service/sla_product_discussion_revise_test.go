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
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/slacalendar"
)

// pdReviseTx is a locked transaction whose facts, open clocks and cancellations the test controls.
type pdReviseTx struct {
	pdFakeTx
	open      []repository.SLAPolicyRef
	cancelled *[]string
}

func (t pdReviseTx) ActiveClockPolicies(_ context.Context, target string) ([]repository.SLAPolicyRef, error) {
	if target != "RESOLUTION" {
		return nil, nil
	}
	return t.open, nil
}
func (t pdReviseTx) CancelClockByPolicyAt(_ context.Context, _, policyID string, _ time.Time) (bool, error) {
	*t.cancelled = append(*t.cancelled, policyID)
	return true, nil
}

// pdRevisePDRepo reads P1 outside the lock (the stale read of the older follow-up) while the
// transaction sees P2 (the committed newer priority).
type pdRevisePDRepo struct {
	outside, inside repository.ProductDiscussionSLAFacts
	open            []repository.SLAPolicyRef
	cancelled       *[]string
}

func (r pdRevisePDRepo) GetProductDiscussionSLAFacts(context.Context, string) (repository.ProductDiscussionSLAFacts, error) {
	return r.outside, nil
}
func (r pdRevisePDRepo) WithProductDiscussionLock(ctx context.Context, _ string, fn func(context.Context, repository.ProductDiscussionSLATx) error) error {
	return fn(ctx, pdReviseTx{pdFakeTx: pdFakeTx{facts: r.inside}, open: r.open, cancelled: r.cancelled})
}

// TestReviseWorkItemClocks_InLockDecisionWins: a follow-up that raced a priority change
// (unlabeled P1, then labeled P2) must decide from the facts read under the lock. Outside the
// lock the facts still say P1; inside they say P2, so the open P2 clock is kept and only the
// open P1 clock is cancelled.
func TestReviseWorkItemClocks_InLockDecisionWins(t *testing.T) {
	mk := func(id, start string) repository.SLAPolicyRef {
		return repository.SLAPolicyRef{
			ID: id, Name: id, Target: "RESOLUTION", Source: "CSM", AppliesTo: "PRODUCT_DISCUSSION",
			WhenToCancel: "NEVER", WhenToResume: "PAUSE_CONDITIONS_ARE_NOT_MET",
			StartCondition: start, StopCondition: pdSeedStop, PauseCondition: pdSeedPause,
		}
	}
	p1, p2 := mk("p1", pdSeedStartP1), mk("p2", pdSeedStartP2)
	board, prio1, prio2 := "IN_PROGRESS", "P1", "P2"
	created := pdAt(6, 10, 0)
	var cancelled []string
	pd := pdRevisePDRepo{
		outside:   repository.ProductDiscussionSLAFacts{Priority: &prio1, GitHubState: "OPEN", BoardStatus: &board, CreatedOn: created},
		inside:    repository.ProductDiscussionSLAFacts{Priority: &prio2, GitHubState: "OPEN", BoardStatus: &board, CreatedOn: created},
		open:      []repository.SLAPolicyRef{p1, p2},
		cancelled: &cancelled,
	}
	rec := &eventTimeRecorder{}
	svc := &slaEngineService{repo: &pdFakeEngineRepo{eventTimeRecorder: rec, family: []repository.SLAPolicyRef{p1, p2}}, pd: pd, now: func() time.Time { return pdAt(20, 0, 0) }}
	svc.resolver = newSLAPolicyResolver(svc.repo)

	if err := svc.ReviseWorkItemClocks(context.Background(), "w", pdAt(6, 14, 0)); err != nil {
		t.Fatal(err)
	}
	if len(cancelled) != 1 || cancelled[0] != "p1" {
		t.Errorf("cancelled = %v, want only the stale P1 clock (the P2 clock must survive)", cancelled)
	}
}

// pdRecalcTx records the policies registered under the lock.
type pdRecalcTx struct {
	pdReviseTx
	registered *[]string
}

func (t pdRecalcTx) RegisterClock(_ context.Context, p repository.SLAPolicyRef, _ time.Time) (bool, error) {
	*t.registered = append(*t.registered, p.ID)
	return true, nil
}

type pdRecalcPDRepo struct {
	pdRevisePDRepo
	registered *[]string
}

func (r pdRecalcPDRepo) WithProductDiscussionLock(ctx context.Context, _ string, fn func(context.Context, repository.ProductDiscussionSLATx) error) error {
	return fn(ctx, pdRecalcTx{pdReviseTx: pdReviseTx{pdFakeTx: pdFakeTx{facts: r.inside}, cancelled: r.cancelled}, registered: r.registered})
}

// TestRecalculateWorkItemClocks_InLockDecisionWins: a recalculation racing a priority change
// decides which policies apply from the facts read under the lock, so it never registers a
// clock of the old priority (outside the lock P1, inside P2).
func TestRecalculateWorkItemClocks_InLockDecisionWins(t *testing.T) {
	mk := func(id, start string) repository.SLAPolicyRef {
		return repository.SLAPolicyRef{
			ID: id, Name: id, Target: "RESOLUTION", Source: "CSM", AppliesTo: "PRODUCT_DISCUSSION",
			WhenToCancel: "NEVER", WhenToResume: "PAUSE_CONDITIONS_ARE_NOT_MET",
			StartCondition: start, StopCondition: pdSeedStop, PauseCondition: pdSeedPause,
		}
	}
	p1, p2 := mk("p1", pdSeedStartP1), mk("p2", pdSeedStartP2)
	board, prio1, prio2 := "IN_PROGRESS", "P1", "P2"
	created := pdAt(6, 10, 0)
	var cancelled, registered []string
	pd := pdRecalcPDRepo{
		pdRevisePDRepo: pdRevisePDRepo{
			outside:   repository.ProductDiscussionSLAFacts{Priority: &prio1, GitHubState: "OPEN", BoardStatus: &board, CreatedOn: created},
			inside:    repository.ProductDiscussionSLAFacts{Priority: &prio2, GitHubState: "OPEN", BoardStatus: &board, CreatedOn: created},
			cancelled: &cancelled,
		},
		registered: &registered,
	}
	rec := &eventTimeRecorder{}
	svc := &slaEngineService{repo: &pdFakeEngineRepo{eventTimeRecorder: rec, family: []repository.SLAPolicyRef{p1, p2}}, pd: pd, now: func() time.Time { return pdAt(20, 0, 0) }}
	svc.resolver = newSLAPolicyResolver(svc.repo)

	if err := svc.RecalculateWorkItemClocks(context.Background(), "w"); err != nil {
		t.Fatal(err)
	}
	// The apply step and the rebuild's missing-row step each register; neither may pick P1.
	if len(registered) == 0 {
		t.Fatal("nothing registered, want the P2 clock")
	}
	for _, id := range registered {
		if id != "p2" {
			t.Errorf("registered = %v, want only the P2 clock (the priority read under the lock)", registered)
			break
		}
	}
	if len(cancelled) != 0 {
		t.Errorf("cancelled = %v, a recalculation cancels nothing", cancelled)
	}
}

// pdApplyEngineRepo records registrations made on the pool, outside the per-issue lock.
type pdApplyEngineRepo struct {
	*pdFakeEngineRepo
	poolRegistered *[]string
}

func (r *pdApplyEngineRepo) RegisterWorkItemClock(_ context.Context, _ string, p repository.SLAPolicyRef, _ time.Time) (bool, error) {
	*r.poolRegistered = append(*r.poolRegistered, p.ID)
	return true, nil
}

// TestApplyWorkItemStatusEffects_RegistersUnderTheLock: a status event racing a priority change
// decides which policies apply from the facts read under the lock and registers there, never on
// the pool, so it cannot register a clock of the old priority (outside the lock P1, inside P2).
func TestApplyWorkItemStatusEffects_RegistersUnderTheLock(t *testing.T) {
	mk := func(id, start string) repository.SLAPolicyRef {
		return repository.SLAPolicyRef{
			ID: id, Name: id, Target: "RESOLUTION", Source: "CSM", AppliesTo: "PRODUCT_DISCUSSION",
			WhenToCancel: "NEVER", WhenToResume: "PAUSE_CONDITIONS_ARE_NOT_MET",
			StartCondition: start, StopCondition: pdSeedStop, PauseCondition: pdSeedPause,
		}
	}
	p1, p2 := mk("p1", pdSeedStartP1), mk("p2", pdSeedStartP2)
	board, prio1, prio2 := "IN_PROGRESS", "P1", "P2"
	created := pdAt(6, 10, 0)
	var cancelled, registered, poolRegistered []string
	pd := pdRecalcPDRepo{
		pdRevisePDRepo: pdRevisePDRepo{
			outside:   repository.ProductDiscussionSLAFacts{Priority: &prio1, GitHubState: "OPEN", BoardStatus: &board, CreatedOn: created},
			inside:    repository.ProductDiscussionSLAFacts{Priority: &prio2, GitHubState: "OPEN", BoardStatus: &board, CreatedOn: created},
			cancelled: &cancelled,
		},
		registered: &registered,
	}
	rec := &eventTimeRecorder{}
	repo := &pdApplyEngineRepo{pdFakeEngineRepo: &pdFakeEngineRepo{eventTimeRecorder: rec, family: []repository.SLAPolicyRef{p1, p2}}, poolRegistered: &poolRegistered}
	svc := &slaEngineService{repo: repo, pd: pd, now: func() time.Time { return pdAt(20, 0, 0) }}
	svc.resolver = newSLAPolicyResolver(svc.repo)

	if err := svc.ApplyWorkItemStatusEffects(context.Background(), "w", pdAt(6, 14, 0), true); err != nil {
		t.Fatal(err)
	}
	if len(poolRegistered) != 0 {
		t.Errorf("registered on the pool = %v, want nothing (registration happens under the lock)", poolRegistered)
	}
	if len(registered) != 1 || registered[0] != "p2" {
		t.Errorf("registered under the lock = %v, want only the P2 clock", registered)
	}
	if len(cancelled) != 0 {
		t.Errorf("cancelled = %v, a status event cancels nothing", cancelled)
	}
}

// pdCountingTx counts timeline reads and has one open clock per policy.
type pdCountingTx struct {
	pdFakeTx
	timelineReads *int
}

func (t pdCountingTx) Timeline(context.Context) ([]repository.ProductDiscussionStatusEvent, error) {
	*t.timelineReads++
	return nil, nil
}
func (t pdCountingTx) LatestClockRow(_ context.Context, policyID string) (repository.ProductDiscussionClockRow, bool, error) {
	return repository.ProductDiscussionClockRow{ID: "row-" + policyID, Stage: "IN_PROGRESS"}, true, nil
}

// TestRebuildRelevantClocks_OneTimelineReadAndOneInstant: the clocks of one issue are restated
// from one timeline read at one instant, however many policies it has.
func TestRebuildRelevantClocks_OneTimelineReadAndOneInstant(t *testing.T) {
	reads, clockCalls := 0, 0
	svc := &slaEngineService{now: func() time.Time { clockCalls++; return pdAt(20, 0, 0).Add(time.Duration(clockCalls) * time.Second) }}
	prio := "P1"
	subj := productDiscussionSubjectFrom("w", repository.ProductDiscussionSLAFacts{Priority: &prio, GitHubState: "OPEN", CreatedOn: pdAt(6, 10, 0)})
	pols := []repository.SLAPolicyRef{{ID: "resp", Target: "RESPONSE"}, {ID: "res", Target: "RESOLUTION"}}
	if errs := svc.rebuildRelevantClocks(context.Background(), pdCountingTx{timelineReads: &reads}, subj, pols, false); len(errs) != 0 {
		t.Fatal(errs)
	}
	if reads != 1 {
		t.Errorf("timeline reads = %d, want 1", reads)
	}
	if clockCalls != 1 {
		t.Errorf("clock reads = %d, want 1 (one instant for every policy)", clockCalls)
	}
}

// A zero-duration (mis-seeded) policy is never stored as breached.
func TestRebuildProductDiscussionClock_ZeroDurationNeverBreached(t *testing.T) {
	p := pdPolicy(slacalendar.CS24x7, 0)
	st := rebuildProductDiscussionClock(p, pdAt(6, 10, 0), pdAt(20, 0, 0), productDiscussionSegments(productDiscussionFacts{priority: "P1"}, nil, nil))
	if st.HasBreached {
		t.Errorf("a zero-duration policy is breached: %+v", st)
	}
}
