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

// This is an integration test: it exercises the real SQL in

// Integration test for OverrideApprovedTimeCardBillable against a live
// PostgreSQL instance (the transactional read-back it performs cannot be
// exercised by a fake). Reuses seedTimeCardWithNullDurations and caseStatsPool
// from time_card_repo_test.go. Skipped without CASE_STATS_TEST_DSN:
//
//	CASE_STATS_TEST_DSN=postgres://... go test ./internal/repository/ -run TimeCardBillableOverrideIntegration

package repository_test

import (
	"context"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

func TestTimeCardBillableOverrideIntegration_AppliesOnlyToApprovedCards(t *testing.T) {
	pool := caseStatsPool(t)
	seedTimeCardWithNullDurations(t, pool)

	scoped := repository.NewScoped(pool)
	repo := repository.NewTimeCardRepository(scoped)
	ctx := repository.WithSystemIdentity(context.Background())

	// The seeded card is SUBMITTED and billable: the override must not touch it.
	_, _, applied, err := repo.OverrideApprovedTimeCardBillable(ctx, timeCardTestNullCardID, false, timeCardTestUserID)
	if err != nil {
		t.Fatalf("override on submitted card: unexpected error %v", err)
	}
	if applied {
		t.Fatalf("override on submitted card: applied = true, want false")
	}

	if _, err := scoped.Exec(ctx, `UPDATE time_card SET state = 'APPROVED' WHERE id = $1`, timeCardTestNullCardID); err != nil {
		t.Fatalf("approve seeded card: %v", err)
	}

	view, previous, applied, err := repo.OverrideApprovedTimeCardBillable(ctx, timeCardTestNullCardID, false, timeCardTestUserID)
	if err != nil {
		t.Fatalf("override on approved card: unexpected error %v", err)
	}
	if !applied || !previous {
		t.Fatalf("override on approved card: applied=%v previous=%v, want true/true", applied, previous)
	}
	if view.ID != timeCardTestNullCardID || view.HasBillable {
		t.Fatalf("override on approved card: view id=%q hasBillable=%v, want the card with hasBillable=false", view.ID, view.HasBillable)
	}

	var stored bool
	if err := scoped.QueryRow(ctx, `SELECT is_billable FROM time_card WHERE id = $1`, timeCardTestNullCardID).Scan(&stored); err != nil {
		t.Fatalf("read back is_billable: %v", err)
	}
	if stored {
		t.Fatalf("stored is_billable = true after override to false")
	}
}
