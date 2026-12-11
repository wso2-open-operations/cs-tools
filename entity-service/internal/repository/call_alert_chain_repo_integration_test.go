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

// A chain an older sender reported under its start in Unix seconds, resumed
// after a restart by a sender that names it in milliseconds, stays one row:
// the seconds row is taken over, and ends when the chain ends.
func TestCallAlertChainRepository_ResumedChainKeepsOneRow(t *testing.T) {
	pool := newCallAlertChainIntegrationPool(t)
	ctx := context.Background()
	const target = "7a2d3b8f-1e4c-4d66-8b62-2f3a4b5c6d7e"
	cleanup := func() {
		if _, err := pool.Exec(ctx, `DELETE FROM call_alert_chain WHERE target_id = $1::uuid`, target); err != nil {
			t.Errorf("clean up: %v", err)
		}
	}
	cleanup()
	t.Cleanup(cleanup)

	start := time.Date(2026, 12, 9, 8, 0, 0, 250_000_000, time.UTC)
	row := func(id, status string, reported time.Time) CallAlertChainRow {
		r := CallAlertChainRow{ChainID: id, TargetType: "case", TargetID: target, Ladder: "CRE",
			Status: status, StartedOn: start, ReportedOn: reported,
			Snapshot: domain.CallAlertChainReport{TargetType: "case", TargetID: target, Ladder: "CRE", Status: status,
				Channel: "log", StartedAt: start, ReportedAt: reported, Levels: []domain.CallAlertChainLevel{}}}
		if status != "running" {
			end := reported
			r.EndedOn = &end
		}
		return r
	}
	repo := NewCallAlertChainRepository(pool)
	prefix := "CRE:case:" + target + ":"
	if err := repo.Upsert(ctx, row(prefix+"1796803200", "running", start)); err != nil {
		t.Fatal(err)
	}
	if err := repo.Upsert(ctx, row(prefix+"1796803200250", "running", start.Add(time.Minute))); err != nil {
		t.Fatal(err)
	}
	if err := repo.Upsert(ctx, row(prefix+"1796803200250", "finished", start.Add(2*time.Minute))); err != nil {
		t.Fatal(err)
	}
	chains, err := repo.List(ctx, "case", target, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(chains) != 1 || chains[0].ChainID != prefix+"1796803200250" || chains[0].Status != "finished" {
		t.Fatalf("chains = %+v; want the one chain, finished, under its millisecond id", chains)
	}
}

// A different chain an older sender reported in the same second is not taken
// over: it started earlier, so the new chain replaces it. The older sender's
// seconds id is stored under its own start in milliseconds.
func TestCallAlertChainRepository_OtherChainInTheSameSecondIsReplaced(t *testing.T) {
	pool := newCallAlertChainIntegrationPool(t)
	ctx := context.Background()
	const target = "8b3e4c9a-2f5d-4e77-9c73-3a4b5c6d7e8f"
	cleanup := func() {
		if _, err := pool.Exec(ctx, `DELETE FROM call_alert_chain WHERE target_id = $1::uuid`, target); err != nil {
			t.Errorf("clean up: %v", err)
		}
	}
	cleanup()
	t.Cleanup(cleanup)

	sec := time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)
	row := func(id string, start time.Time) CallAlertChainRow {
		return CallAlertChainRow{ChainID: id, TargetType: "case", TargetID: target, Ladder: "CRE",
			Status: "running", StartedOn: start, ReportedOn: start,
			Snapshot: domain.CallAlertChainReport{TargetType: "case", TargetID: target, Ladder: "CRE", Status: "running",
				Channel: "log", StartedAt: start, ReportedAt: start, Levels: []domain.CallAlertChainLevel{}}}
	}
	repo := NewCallAlertChainRepository(pool)
	prefix := "CRE:case:" + target + ":"
	if err := repo.Upsert(ctx, row(prefix+"1796803200", sec.Add(100*time.Millisecond))); err != nil {
		t.Fatal(err)
	}
	if err := repo.Upsert(ctx, row(prefix+"1796803200900", sec.Add(900*time.Millisecond))); err != nil {
		t.Fatal(err)
	}
	chains, err := repo.List(ctx, "case", target, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(chains) != 2 || chains[0].ChainID != prefix+"1796803200900" || chains[0].Status != "running" ||
		chains[1].ChainID != prefix+"1796803200100" || chains[1].Status != "replaced" {
		t.Fatalf("chains = %+v; want the new chain running and the earlier one replaced", chains)
	}
}
