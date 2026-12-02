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
