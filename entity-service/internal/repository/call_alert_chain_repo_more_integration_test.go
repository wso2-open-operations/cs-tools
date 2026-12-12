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

package repository

// More call alert chain repository scenarios on real Postgres with migration
// 0326 applied. Skipped unless ENTITY_TEST_DATABASE_URL is set.

import (
	"context"
	"encoding/json"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// moreChainSetup opens the pool and clears the target's rows before and after.
func moreChainSetup(t *testing.T, target string) (*pgxpool.Pool, CallAlertChainRepository) {
	t.Helper()
	pool := newCallAlertChainIntegrationPool(t)
	ctx := context.Background()
	cleanup := func() {
		if _, err := pool.Exec(ctx, `DELETE FROM call_alert_chain WHERE target_id = $1::uuid`, target); err != nil {
			t.Errorf("clean up: %v", err)
		}
	}
	cleanup()
	t.Cleanup(cleanup)
	return pool, NewCallAlertChainRepository(pool)
}

// moreChainRow is a CRE case chain row started at start, reported at reported.
func moreChainRow(target string, start time.Time, status string, reported time.Time, mutate func(*CallAlertChainRow)) CallAlertChainRow {
	id := "CRE:case:" + target + ":" + strconv.FormatInt(start.UnixMilli(), 10)
	r := CallAlertChainRow{ChainID: id, TargetType: "case", TargetID: target, Ladder: "CRE",
		Status: status, StartedOn: start, ReportedOn: reported,
		Snapshot: domain.CallAlertChainReport{TargetType: "case", TargetID: target, Ladder: "CRE", Status: status,
			Channel: "log", StartedAt: start, ReportedAt: reported, Levels: []domain.CallAlertChainLevel{}}}
	if status != "running" {
		end := reported
		r.EndedOn = &end
	}
	if mutate != nil {
		mutate(&r)
	}
	return r
}

func moreChainUpsert(t *testing.T, repo CallAlertChainRepository, row CallAlertChainRow) {
	t.Helper()
	if err := repo.Upsert(context.Background(), row); err != nil {
		t.Fatalf("Upsert %s %s: %v", row.ChainID, row.Status, err)
	}
}

func moreChainList(t *testing.T, repo CallAlertChainRepository, target string, limit int) []domain.CallAlertChain {
	t.Helper()
	chains, err := repo.List(context.Background(), "case", target, limit)
	if err != nil {
		t.Fatal(err)
	}
	return chains
}

// 18. An older report is ignored; nothing changes an ended chain.
func TestCallAlertChainRepository_OlderReportAndEndedChainAreIgnored(t *testing.T) {
	const target = "9c4f5d0b-3a6e-4f88-8d84-4b5c6d7e8f90"
	start := time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)

	t.Run("a report older than the stored one", func(t *testing.T) {
		_, repo := moreChainSetup(t, target)
		moreChainUpsert(t, repo, moreChainRow(target, start, "running", start.Add(5*time.Minute),
			func(r *CallAlertChainRow) { r.Snapshot.Reference = "newer" }))
		moreChainUpsert(t, repo, moreChainRow(target, start, "running", start.Add(time.Minute),
			func(r *CallAlertChainRow) { r.Snapshot.Reference = "older" }))
		// An older end report does not end it either.
		moreChainUpsert(t, repo, moreChainRow(target, start, "finished", start.Add(2*time.Minute), nil))
		chains := moreChainList(t, repo, target, 10)
		if len(chains) != 1 || chains[0].Status != "running" || chains[0].Reference != "newer" || chains[0].EndedAt != nil {
			t.Fatalf("chains = %+v; want the newer running snapshot kept", chains)
		}
	})

	t.Run("an equal report time is accepted", func(t *testing.T) {
		_, repo := moreChainSetup(t, target)
		at := start.Add(time.Minute)
		moreChainUpsert(t, repo, moreChainRow(target, start, "running", at, func(r *CallAlertChainRow) { r.Snapshot.Reference = "first" }))
		moreChainUpsert(t, repo, moreChainRow(target, start, "running", at, func(r *CallAlertChainRow) { r.Snapshot.Reference = "second" }))
		if chains := moreChainList(t, repo, target, 10); len(chains) != 1 || chains[0].Reference != "second" {
			t.Fatalf("chains = %+v; want the later write of the same time", chains)
		}
	})

	t.Run("nothing changes an ended chain", func(t *testing.T) {
		_, repo := moreChainSetup(t, target)
		moreChainUpsert(t, repo, moreChainRow(target, start, "running", start, nil))
		moreChainUpsert(t, repo, moreChainRow(target, start, "finished", start.Add(time.Minute),
			func(r *CallAlertChainRow) { r.EndReason = "done" }))
		// A later running report, and a later, different end, are both ignored.
		moreChainUpsert(t, repo, moreChainRow(target, start, "running", start.Add(2*time.Minute),
			func(r *CallAlertChainRow) { r.Snapshot.Reference = "late running" }))
		moreChainUpsert(t, repo, moreChainRow(target, start, "stopped", start.Add(3*time.Minute),
			func(r *CallAlertChainRow) { r.EndReason = "other end" }))
		chains := moreChainList(t, repo, target, 10)
		if len(chains) != 1 || chains[0].Status != "finished" || chains[0].EndReason != "done" || chains[0].Reference != "" ||
			chains[0].EndedAt == nil || !chains[0].EndedAt.Equal(start.Add(time.Minute)) {
			t.Fatalf("chains = %+v; want the first end kept", chains)
		}
	})
}

// 19. A newer chain replaces an older running one, whichever is reported first.
func TestCallAlertChainRepository_ReplacedChainEndsAtTheNewStart(t *testing.T) {
	const target = "ad506e1c-4b7f-4099-9e95-5c6d7e8f9a01"
	older := time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)
	newer := older.Add(10 * time.Minute)

	t.Run("the newer chain is reported second", func(t *testing.T) {
		_, repo := moreChainSetup(t, target)
		moreChainUpsert(t, repo, moreChainRow(target, older, "running", older, nil))
		moreChainUpsert(t, repo, moreChainRow(target, newer, "running", newer, nil))
		chains := moreChainList(t, repo, target, 10)
		if len(chains) != 2 || chains[0].Status != "running" || chains[1].Status != "replaced" ||
			chains[1].EndReason != "A new call chain started" || chains[1].EndedAt == nil || !chains[1].EndedAt.Equal(newer) {
			t.Fatalf("chains = %+v; want the older one replaced, ended at the new start, with the reason", chains)
		}
		if chains[0].EndedAt != nil || chains[0].EndReason != "" {
			t.Errorf("the newer chain was touched: %+v", chains[0])
		}
	})

	t.Run("an older chain reported after the newer one", func(t *testing.T) {
		_, repo := moreChainSetup(t, target)
		moreChainUpsert(t, repo, moreChainRow(target, newer, "running", newer, nil))
		moreChainUpsert(t, repo, moreChainRow(target, older, "running", newer.Add(time.Minute), nil))
		chains := moreChainList(t, repo, target, 10)
		if len(chains) != 2 || chains[0].ChainID != "CRE:case:"+target+":"+strconv.FormatInt(newer.UnixMilli(), 10) ||
			chains[0].Status != "running" || chains[0].EndedAt != nil {
			t.Fatalf("chains = %+v; want the newer chain still running", chains)
		}
		if chains[1].Status != "replaced" || chains[1].EndReason != "A new call chain started" ||
			chains[1].EndedAt == nil || !chains[1].EndedAt.Equal(newer) {
			t.Errorf("the older chain = %+v; want replaced, ended at the newer start", chains[1])
		}
	})

	t.Run("an ended older chain is left as it ended", func(t *testing.T) {
		_, repo := moreChainSetup(t, target)
		moreChainUpsert(t, repo, moreChainRow(target, older, "running", older, nil))
		moreChainUpsert(t, repo, moreChainRow(target, older, "stopped", older.Add(time.Minute),
			func(r *CallAlertChainRow) { r.EndReason = "Stopped manually: test" }))
		moreChainUpsert(t, repo, moreChainRow(target, newer, "running", newer, nil))
		chains := moreChainList(t, repo, target, 10)
		if len(chains) != 2 || chains[1].Status != "stopped" || chains[1].EndReason != "Stopped manually: test" {
			t.Fatalf("chains = %+v; want the stopped chain untouched", chains)
		}
	})
}

// 20. With both the seconds-id row and the millisecond-id row stored, one is left.
func TestCallAlertChainRepository_BothIDsStoredLeavesOneRow(t *testing.T) {
	const target = "be617f2d-5c80-41aa-8fa6-6d7e8f9a0b12"
	start := time.Date(2026, 12, 9, 8, 0, 0, 250_000_000, time.UTC)
	prefix := "CRE:case:" + target + ":"
	secID, msID := prefix+"1796803200", prefix+"1796803200250"

	insert := func(t *testing.T, pool *pgxpool.Pool, id, status string) {
		t.Helper()
		row := moreChainRow(target, start, status, start, nil)
		snap, _ := json.Marshal(row.Snapshot)
		if _, err := pool.Exec(context.Background(), `
			INSERT INTO call_alert_chain (chain_id, target_type, target_id, ladder, status, started_on, reported_on, snapshot)
			VALUES ($1, 'case', $2::uuid, 'CRE', $3, $4, $4, $5)`, id, target, status, start, snap); err != nil {
			t.Fatalf("insert %s: %v", id, err)
		}
	}

	t.Run("both running", func(t *testing.T) {
		pool, repo := moreChainSetup(t, target)
		insert(t, pool, secID, "running")
		insert(t, pool, msID, "running")
		moreChainUpsert(t, repo, moreChainRow(target, start, "running", start.Add(time.Minute), nil))
		chains := moreChainList(t, repo, target, 10)
		if len(chains) != 1 || chains[0].ChainID != msID || chains[0].Status != "running" {
			t.Fatalf("chains = %+v; want only the millisecond row, running", chains)
		}
	})

	t.Run("the end is stored on the one row", func(t *testing.T) {
		pool, repo := moreChainSetup(t, target)
		insert(t, pool, secID, "running")
		insert(t, pool, msID, "running")
		moreChainUpsert(t, repo, moreChainRow(target, start, "finished", start.Add(time.Minute), nil))
		chains := moreChainList(t, repo, target, 10)
		if len(chains) != 1 || chains[0].ChainID != msID || chains[0].Status != "finished" {
			t.Fatalf("chains = %+v; want only the millisecond row, finished", chains)
		}
	})

	t.Run("an ended seconds row ends the one row", func(t *testing.T) {
		pool, repo := moreChainSetup(t, target)
		insert(t, pool, secID, "finished")
		insert(t, pool, msID, "running")
		moreChainUpsert(t, repo, moreChainRow(target, start, "running", start.Add(time.Minute), nil))
		chains := moreChainList(t, repo, target, 10)
		if len(chains) != 1 || chains[0].ChainID != msID || chains[0].Status != "finished" {
			t.Fatalf("chains = %+v; want only the millisecond row, carrying the end", chains)
		}
	})
}

// 21. List: the newest limit only, [] for none, nextAt cleared when not running.
func TestCallAlertChainRepository_List(t *testing.T) {
	const target = "cf728a3e-6d91-42bb-90b7-7e8f9a0b1c23"
	const empty = "d0839b4f-7ea2-43cc-81c8-8f9a0b1c2d34"
	base := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)

	t.Run("the newest 10 only", func(t *testing.T) {
		pool, repo := moreChainSetup(t, target)
		// Direct inserts: twelve chains that all ended, so none replaces another.
		for i := 0; i < 12; i++ {
			start := base.Add(time.Duration(i) * time.Hour)
			row := moreChainRow(target, start, "finished", start.Add(time.Minute), nil)
			snap, _ := json.Marshal(row.Snapshot)
			if _, err := pool.Exec(context.Background(), `
				INSERT INTO call_alert_chain (chain_id, target_type, target_id, ladder, status, started_on, ended_on, reported_on, snapshot)
				VALUES ($1, 'case', $2::uuid, 'CRE', 'finished', $3, $4, $4, $5)`,
				row.ChainID, target, start, start.Add(time.Minute), snap); err != nil {
				t.Fatal(err)
			}
		}
		chains := moreChainList(t, repo, target, 10)
		if len(chains) != 10 {
			t.Fatalf("got %d chains, want 10", len(chains))
		}
		newest := "CRE:case:" + target + ":" + strconv.FormatInt(base.Add(11*time.Hour).UnixMilli(), 10)
		third := "CRE:case:" + target + ":" + strconv.FormatInt(base.Add(2*time.Hour).UnixMilli(), 10)
		if chains[0].ChainID != newest || chains[9].ChainID != third {
			t.Errorf("first %s, last %s; want the newest first and the 10th newest last", chains[0].ChainID, chains[9].ChainID)
		}
	})

	t.Run("a record with none is an empty list", func(t *testing.T) {
		_, repo := moreChainSetup(t, empty)
		chains, err := repo.List(context.Background(), "case", empty, 10)
		if err != nil || chains == nil || len(chains) != 0 {
			t.Fatalf("chains = %#v, err %v; want a non-nil empty list", chains, err)
		}
	})

	t.Run("nextAt is cleared on a row that is not running", func(t *testing.T) {
		_, repo := moreChainSetup(t, target)
		next := base.Add(time.Hour)
		withNext := func(r *CallAlertChainRow) { r.Snapshot.NextAt = &next }
		// The same snapshot field is set on both rows; only the running one keeps it.
		moreChainUpsert(t, repo, moreChainRow(target, base, "stopped", base.Add(time.Minute), withNext))
		moreChainUpsert(t, repo, moreChainRow(target, base.Add(2*time.Hour), "running", base.Add(2*time.Hour), withNext))
		chains := moreChainList(t, repo, target, 10)
		if len(chains) != 2 {
			t.Fatalf("chains = %+v", chains)
		}
		if chains[0].Status != "running" || chains[0].NextAt == nil || !chains[0].NextAt.Equal(next) {
			t.Errorf("running row = %+v; want nextAt kept", chains[0])
		}
		if chains[1].Status != "stopped" || chains[1].NextAt != nil {
			t.Errorf("stopped row = %+v; want nextAt cleared", chains[1])
		}
	})
}
