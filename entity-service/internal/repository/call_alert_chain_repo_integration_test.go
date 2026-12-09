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
// KIND, either express or implied. See the License for the
// specific language governing permissions and limitations
// under the License.

package repository

// Real Postgres with migration 0326 applied. Skipped unless
// ENTITY_TEST_DATABASE_URL is set.

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

func newCallAlertChainIntegrationPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("ENTITY_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("ENTITY_TEST_DATABASE_URL is not set; skipping the live-database tests")
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// Two processes reporting chains for one record and ladder at once (a rolling
// restart) must not both stay running: Upsert serialises on the record and
// ladder, so the second one's replacement check sees the first one's row.
func TestCallAlertChainRepository_UpsertWaitsForTheRecordLock(t *testing.T) {
	pool := newCallAlertChainIntegrationPool(t)
	ctx := context.Background()
	const target = "6f1c2a7e-0d3b-4c55-9a51-1e2f3a4b5c6d"
	cleanup := func() {
		if _, err := pool.Exec(ctx, `DELETE FROM call_alert_chain WHERE target_id = $1::uuid`, target); err != nil {
			t.Errorf("clean up: %v", err)
		}
	}
	cleanup()
	t.Cleanup(cleanup)

	holder, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holder.Rollback(ctx) }()
	if _, err := holder.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`,
		callAlertChainLockKey("case", target, "CRE")); err != nil {
		t.Fatal(err)
	}

	start := time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)
	repo := NewCallAlertChainRepository(pool)
	done := make(chan error, 1)
	go func() {
		done <- repo.Upsert(ctx, CallAlertChainRow{
			ChainID: "CRE:case:" + target + ":1796803200000", TargetType: "case", TargetID: target, Ladder: "CRE",
			Status: "running", StartedOn: start, ReportedOn: start,
			Snapshot: domain.CallAlertChainReport{TargetType: "case", TargetID: target, Ladder: "CRE", Status: "running",
				Channel: "log", StartedAt: start, ReportedAt: start, Levels: []domain.CallAlertChainLevel{}},
		})
	}()
	select {
	case err := <-done:
		t.Fatalf("Upsert finished while another transaction held the record's lock (err %v)", err)
	case <-time.After(500 * time.Millisecond):
	}
	if err := holder.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Upsert: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Upsert still waiting after the lock was released")
	}
}
