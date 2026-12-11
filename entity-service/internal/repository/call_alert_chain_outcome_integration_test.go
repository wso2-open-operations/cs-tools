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

// Call outcomes reported late, and the seconds-id repair, on real Postgres
// with migration 0326 applied. Skipped unless ENTITY_TEST_DATABASE_URL is set.

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// A call that went out while the chain was being stopped: the end froze it
// as cancelled, and its outcome arrives as a correction stamped no later than
// the end. Whichever arrives first, the chain ends with the call shown called.
func TestCallAlertChainRepository_LateCallOutcome(t *testing.T) {
	const target = "4d1e2f3a-5b6c-4d7e-8f90-a1b2c3d4e5f6"
	start := time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)
	stopAt := start.Add(7 * time.Minute)
	running := func(reported time.Time, outcomes ...string) CallAlertChainRow {
		return moreChainRow(target, start, "running", reported, func(r *CallAlertChainRow) {
			r.Snapshot.Levels = outcomeReport(outcomes...).Levels
		})
	}
	ended := moreChainRow(target, start, "stopped", stopAt, func(r *CallAlertChainRow) {
		r.EndReason = "Stopped manually: wrong route"
		r.Snapshot.Levels = outcomeReport("cancelled", "cancelled").Levels
	})
	correction := running(stopAt.Add(-time.Second), "called", "scheduled")

	check := func(t *testing.T, repo CallAlertChainRepository) {
		t.Helper()
		chains := moreChainList(t, repo, target, 10)
		if len(chains) != 1 || chains[0].Status != "stopped" || chains[0].EndReason != "Stopped manually: wrong route" {
			t.Fatalf("chains = %+v; want the stop kept", chains)
		}
		if got := outcomesOf(chains[0].CallAlertChainReport); !equalStrings(got, []string{"called", "cancelled"}) {
			t.Fatalf("outcomes = %v; want the call that went out shown called, the other cancelled", got)
		}
	}

	t.Run("the correction after the end", func(t *testing.T) {
		_, repo := moreChainSetup(t, target)
		moreChainUpsert(t, repo, running(start.Add(6*time.Minute), "scheduled", "scheduled"))
		moreChainUpsert(t, repo, ended)
		moreChainUpsert(t, repo, correction)
		check(t, repo)
	})

	t.Run("the end after the correction", func(t *testing.T) {
		_, repo := moreChainSetup(t, target)
		moreChainUpsert(t, repo, running(start.Add(6*time.Minute), "scheduled", "scheduled"))
		moreChainUpsert(t, repo, correction)
		moreChainUpsert(t, repo, ended)
		check(t, repo)
	})

	t.Run("a later running report never undoes an outcome", func(t *testing.T) {
		_, repo := moreChainSetup(t, target)
		moreChainUpsert(t, repo, running(start.Add(6*time.Minute), "called", "scheduled"))
		moreChainUpsert(t, repo, running(start.Add(8*time.Minute), "scheduled", "scheduled"))
		chains := moreChainList(t, repo, target, 10)
		if got := outcomesOf(chains[0].CallAlertChainReport); !equalStrings(got, []string{"called", "scheduled"}) {
			t.Fatalf("outcomes = %v; want called kept", got)
		}
	})
}

// Both ids already stored: the seconds row's newer snapshot is kept on the
// millisecond row before the seconds row goes, so an older incoming report
// does not overwrite it.
func TestCallAlertChainRepository_BothIDsKeepTheNewerSnapshot(t *testing.T) {
	const target = "5e2f3a4b-6c7d-4e8f-9a01-b2c3d4e5f6a7"
	start := time.Date(2026, 12, 9, 8, 0, 0, 250_000_000, time.UTC)
	prefix := "CRE:case:" + target + ":"
	secID, msID := prefix+"1796803200", prefix+"1796803200250"

	insert := func(t *testing.T, pool *pgxpool.Pool, id, status string, reported time.Time, ref string) {
		t.Helper()
		row := moreChainRow(target, start, status, reported, func(r *CallAlertChainRow) { r.Snapshot.Reference = ref })
		snap, _ := json.Marshal(row.Snapshot)
		if _, err := pool.Exec(context.Background(), `
			INSERT INTO call_alert_chain (chain_id, target_type, target_id, ladder, status, started_on, reported_on, snapshot)
			VALUES ($1, 'case', $2::uuid, 'CRE', $3, $4, $5, $6)`, id, target, status, start, reported, snap); err != nil {
			t.Fatalf("insert %s: %v", id, err)
		}
	}

	t.Run("the seconds row is newer", func(t *testing.T) {
		pool, repo := moreChainSetup(t, target)
		insert(t, pool, secID, "running", start.Add(5*time.Minute), "t+5")
		insert(t, pool, msID, "running", start.Add(time.Minute), "t+1")
		moreChainUpsert(t, repo, moreChainRow(target, start, "running", start.Add(2*time.Minute),
			func(r *CallAlertChainRow) { r.Snapshot.Reference = "t+2" }))
		chains := moreChainList(t, repo, target, 10)
		if len(chains) != 1 || chains[0].ChainID != msID || chains[0].Reference != "t+5" {
			t.Fatalf("chains = %+v; want one millisecond row keeping the t+5 snapshot", chains)
		}
	})

	t.Run("an ended millisecond row stays ended", func(t *testing.T) {
		pool, repo := moreChainSetup(t, target)
		insert(t, pool, secID, "running", start.Add(5*time.Minute), "t+5")
		insert(t, pool, msID, "finished", start.Add(time.Minute), "ended")
		moreChainUpsert(t, repo, moreChainRow(target, start, "running", start.Add(6*time.Minute), nil))
		chains := moreChainList(t, repo, target, 10)
		if len(chains) != 1 || chains[0].ChainID != msID || chains[0].Status != "finished" || chains[0].Reference != "ended" {
			t.Fatalf("chains = %+v; want the ended millisecond row kept as it was", chains)
		}
	})
}

// An older sender names a chain by its start in Unix seconds, a newer one in
// milliseconds. Whichever arrives first, the chain keeps one row, under the
// millisecond id, and an end reported under either id is kept.
func TestCallAlertChainRepository_BothIDFormsResolveToOneRow(t *testing.T) {
	const target = "6f3a4b5c-7d8e-4f9a-8b12-c3d4e5f6a7b8"
	start := time.Date(2026, 12, 9, 8, 0, 0, 250_000_000, time.UTC)
	prefix := "CRE:case:" + target + ":"
	secID, msID := prefix+"1796803200", prefix+"1796803200250"
	row := func(id, status string, reported time.Time, ref string) CallAlertChainRow {
		return moreChainRow(target, start, status, reported, func(r *CallAlertChainRow) {
			r.ChainID = id
			r.Snapshot.Reference = ref
		})
	}
	one := func(t *testing.T, repo CallAlertChainRepository, status, ref string) {
		t.Helper()
		chains := moreChainList(t, repo, target, 10)
		if len(chains) != 1 || chains[0].ChainID != msID || chains[0].Status != status || chains[0].Reference != ref {
			t.Fatalf("chains = %+v; want one %s row %q under the millisecond id", chains, status, ref)
		}
	}

	t.Run("milliseconds first, then seconds", func(t *testing.T) {
		_, repo := moreChainSetup(t, target)
		moreChainUpsert(t, repo, row(msID, "running", start.Add(time.Minute), "t+1"))
		moreChainUpsert(t, repo, row(secID, "running", start.Add(2*time.Minute), "t+2"))
		one(t, repo, "running", "t+2")
	})

	t.Run("an end under the seconds id, then a milliseconds report", func(t *testing.T) {
		_, repo := moreChainSetup(t, target)
		moreChainUpsert(t, repo, row(secID, "stopped", start.Add(time.Minute), "stop"))
		moreChainUpsert(t, repo, row(msID, "running", start.Add(2*time.Minute), "t+2"))
		one(t, repo, "stopped", "stop")
	})

	t.Run("an end under the milliseconds id, then a seconds report", func(t *testing.T) {
		_, repo := moreChainSetup(t, target)
		moreChainUpsert(t, repo, row(msID, "finished", start.Add(time.Minute), "done"))
		moreChainUpsert(t, repo, row(secID, "running", start.Add(2*time.Minute), "t+2"))
		one(t, repo, "finished", "done")
	})

	// Both already stored (before this fix): an ended seconds row ends the
	// running millisecond row instead of being dropped.
	t.Run("a stored ended seconds row ends the running millisecond row", func(t *testing.T) {
		pool, repo := moreChainSetup(t, target)
		for _, r := range []CallAlertChainRow{row(secID, "stopped", start.Add(time.Minute), "stop"),
			row(msID, "running", start.Add(30*time.Second), "t+0.5")} {
			snap, _ := json.Marshal(r.Snapshot)
			if _, err := pool.Exec(context.Background(), `
				INSERT INTO call_alert_chain (chain_id, target_type, target_id, ladder, status, end_reason, started_on, ended_on, reported_on, snapshot)
				VALUES ($1, 'case', $2::uuid, 'CRE', $3, NULLIF($4, ''), $5, $6, $7, $8)`,
				r.ChainID, target, r.Status, r.EndReason, start, r.EndedOn, r.ReportedOn, snap); err != nil {
				t.Fatalf("insert %s: %v", r.ChainID, err)
			}
		}
		moreChainUpsert(t, repo, row(msID, "running", start.Add(2*time.Minute), "t+2"))
		one(t, repo, "stopped", "stop")
	})
}
