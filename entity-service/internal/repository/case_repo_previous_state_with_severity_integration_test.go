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

package repository_test

import (
	"context"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// A request that sets a state and a severity (or the work state Ongoing) together still reports the state the row
// had under its lock, so the service can tell a concurrent request already closed the
// case (and not name this one as the closer). Skipped without CASE_STATS_TEST_DSN.
func TestUpdateCase_StateWithSeverityReportsThePreviousState(t *testing.T) {
	pool := caseStatsPool(t)
	seedClosedByFixture(t, pool)
	repo := repository.NewCaseRepository(repository.NewScoped(pool))
	ctx := repository.WithSystemIdentity(context.Background())

	closed, high := domain.CaseStateClosed, domain.CaseSeverityHigh
	closerID := cbCloserUserID

	_, _, prev, err := repo.UpdateCase(ctx, domain.UpdateCaseRequest{ID: cbCaseID, State: &closed, Severity: &high}, &closerID)
	if err != nil {
		t.Fatalf("first UpdateCase: %v", err)
	}
	if prev == nil || *prev != domain.CaseStateOpen {
		t.Fatalf("previous state = %v, want open", prev)
	}

	otherID := cbOtherUserID
	_, _, prev, err = repo.UpdateCase(ctx, domain.UpdateCaseRequest{ID: cbCaseID, State: &closed, Severity: &high}, &otherID)
	if err != nil {
		t.Fatalf("second UpdateCase: %v", err)
	}
	if prev == nil || *prev != domain.CaseStateClosed {
		t.Errorf("previous state = %v, want closed for a case that is already closed", prev)
	}
}

func TestUpdateCase_StateWithOngoingWorkStateReportsThePreviousState(t *testing.T) {
	pool := caseStatsPool(t)
	seedClosedByFixture(t, pool)
	repo := repository.NewCaseRepository(repository.NewScoped(pool))
	ctx := repository.WithSystemIdentity(context.Background())

	closed, ongoing := domain.CaseStateClosed, domain.CaseWorkStateOngoing
	closerID := cbCloserUserID

	for i, want := range []domain.CaseState{domain.CaseStateOpen, domain.CaseStateClosed} {
		_, _, prev, err := repo.UpdateCase(ctx, domain.UpdateCaseRequest{ID: cbCaseID, State: &closed, WorkState: &ongoing}, &closerID)
		if err != nil {
			t.Fatalf("UpdateCase #%d: %v", i+1, err)
		}
		if prev == nil || *prev != want {
			t.Errorf("UpdateCase #%d: previous state = %v, want %s", i+1, prev, want)
		}
	}
}
