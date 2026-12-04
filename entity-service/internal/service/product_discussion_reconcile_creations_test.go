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
	"fmt"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// fakeCreationRecovery lists n stale requests ("r001"...) and answers per id.
type fakeCreationRecovery struct {
	ids       []string
	outcome   func(id string) (CreationRecoveryOutcome, error)
	recovered []string
}

func (f *fakeCreationRecovery) ListStaleCreations(_ context.Context, afterID string, limit int) ([]repository.CreationRequest, error) {
	var out []repository.CreationRequest
	for _, id := range f.ids {
		if id > afterID && len(out) < limit {
			out = append(out, repository.CreationRequest{ID: id})
		}
	}
	return out, nil
}

func (f *fakeCreationRecovery) RecoverCreation(_ context.Context, cr repository.CreationRequest) (CreationRecoveryOutcome, error) {
	f.recovered = append(f.recovered, cr.ID)
	return f.outcome(cr.ID)
}

func creationIDs(n int) []string {
	var ids []string
	for i := 1; i <= n; i++ {
		ids = append(ids, fmt.Sprintf("r%03d", i))
	}
	return ids
}

func TestReconcile_CreationsPhaseIsBoundedAndResumes(t *testing.T) {
	clock := &fakeSyncClock{t: time.Now()}
	svc := newTestSync(&fakeSyncEng{clock: clock}, newFakeSyncRepo(), clock)
	rec := &fakeCreationRecovery{ids: creationIDs(25), outcome: func(id string) (CreationRecoveryOutcome, error) {
		if id <= "r010" {
			return CreationRecovered, nil
		}
		return CreationAbandoned, nil
	}}
	svc.creations = rec

	resp, err := svc.Reconcile(context.Background(), domain.ProductDiscussionReconcileRequest{})
	if err != nil || !resp.More || len(rec.recovered) != 20 || resp.CreationsRecovered != 10 || resp.CreationsAbandoned != 10 {
		t.Fatalf("first call: %+v err=%v worked=%d", resp, err, len(rec.recovered))
	}
	var cur reconcileCursor
	if err := decodeSyncCursor(resp.NextCursor, &cur); err != nil || cur.Phase != phaseCreations || cur.LastID != "r020" {
		t.Fatalf("cursor = %+v err=%v", cur, err)
	}
	resp, err = svc.Reconcile(context.Background(), domain.ProductDiscussionReconcileRequest{Cursor: resp.NextCursor})
	if err != nil || resp.More || resp.CreationsAbandoned != 5 || resp.CreationsRecovered != 0 || len(rec.recovered) != 25 {
		t.Fatalf("second call: %+v err=%v worked=%d", resp, err, len(rec.recovered))
	}
}

func TestReconcile_CreationsPhaseRateLimitAndFailures(t *testing.T) {
	clock := &fakeSyncClock{t: time.Now()}
	svc := newTestSync(&fakeSyncEng{clock: clock}, newFakeSyncRepo(), clock)
	limited := true
	rec := &fakeCreationRecovery{ids: creationIDs(4), outcome: func(id string) (CreationRecoveryOutcome, error) {
		switch {
		case id == "r001":
			return CreationSkipped, fmt.Errorf("search failed")
		case id == "r003" && limited:
			return CreationSkipped, rateLimit(75)
		}
		return CreationRecovered, nil
	}}
	svc.creations = rec
	resp, err := svc.Reconcile(context.Background(), domain.ProductDiscussionReconcileRequest{})
	if err != nil || !resp.More || resp.RetryAfterSeconds != 75 || resp.Failed != 1 || resp.CreationsRecovered != 1 {
		t.Fatalf("resp = %+v err=%v", resp, err)
	}
	var cur reconcileCursor
	if err := decodeSyncCursor(resp.NextCursor, &cur); err != nil || cur.Phase != phaseCreations || cur.LastID != "r002" {
		t.Fatalf("cursor = %+v: it must resume at the request that was rate limited", cur)
	}
	limited = false
	resp, err = svc.Reconcile(context.Background(), domain.ProductDiscussionReconcileRequest{Cursor: resp.NextCursor})
	if err != nil || resp.More || resp.CreationsRecovered != 2 {
		t.Fatalf("resumed: %+v err=%v", resp, err)
	}
}

func TestReconcile_NoRecoveryLeavesTheCreationsPhaseOut(t *testing.T) {
	clock := &fakeSyncClock{t: time.Now()}
	resp, err := newTestSync(&fakeSyncEng{clock: clock}, newFakeSyncRepo(), clock).Reconcile(context.Background(), domain.ProductDiscussionReconcileRequest{})
	if err != nil || resp.More || resp.CreationsRecovered != 0 || resp.CreationsAbandoned != 0 {
		t.Fatalf("resp = %+v err=%v", resp, err)
	}
}
