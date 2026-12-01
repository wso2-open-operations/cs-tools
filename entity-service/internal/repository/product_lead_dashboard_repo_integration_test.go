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

// Migrations 0313 and 100031 (product_discussion_sla_snapshot) and the repository that
// reads and writes it. Run against a real Postgres with those migrations applied; skipped
// without ENTITY_TEST_DATABASE_URL.

package repository_test

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

func TestProductDiscussionSlaSnapshotRowLevelSecurity(t *testing.T) {
	ctx, tx := pdTx(t)
	if pdScalar[int](t, ctx, tx, `SELECT count(*) FROM pg_roles WHERE rolname = 'csm_app'`) == 0 {
		t.Skip("role csm_app does not exist")
	}
	if pdScalar[bool](t, ctx, tx, `SELECT rolsuper OR rolbypassrls FROM pg_roles WHERE rolname = 'csm_app'`) {
		t.Skip("csm_app bypasses row-level security")
	}
	if pdScalar[int](t, ctx, tx, `SELECT count(*) FROM pg_class WHERE relname = 'product_discussion_sla_snapshot' AND relrowsecurity AND relforcerowsecurity`) != 1 {
		t.Fatal("product_discussion_sla_snapshot has no forced row-level security")
	}
	pd := pdNewWorkItem(t, ctx, tx, "PRODUCT_DISCUSSION", "snapshot rls", nil)
	pdExec(t, ctx, tx, `INSERT INTO product_discussion_sla_snapshot (snapshot_date, work_item_id, acknowledgement_bucket, resolution_bucket, on_product_side)
		VALUES ('2026-11-01', $1, 'none', 'none', true)`, pd)
	pdExec(t, ctx, tx, `DO $$ BEGIN EXECUTE format('GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA %I TO csm_app', current_schema()); END $$`)
	count := func() int {
		return pdScalar[int](t, ctx, tx, `SELECT count(*) FROM product_discussion_sla_snapshot WHERE work_item_id = $1`, pd)
	}

	// A customer session sees nothing and cannot write.
	pdAsApp(t, ctx, tx, false, "customer@example.test", "{}")
	if n := count(); n != 0 {
		t.Errorf("customer reads %d snapshot rows, want 0", n)
	}
	e := pdExpectError(ctx, tx, `INSERT INTO product_discussion_sla_snapshot (snapshot_date, work_item_id, acknowledgement_bucket, resolution_bucket, on_product_side)
		VALUES ('2026-11-02', $1, 'none', 'none', true)`, pd)
	if e == nil || e.Code != "42501" || !strings.Contains(e.Message, "row-level security") {
		t.Errorf("a customer session inserted a snapshot row, or was refused with %+v, want 42501 row-level security", e)
	}
	if n := pdScalar[int](t, ctx, tx, `WITH d AS (DELETE FROM product_discussion_sla_snapshot WHERE work_item_id = $1 RETURNING 1) SELECT count(*) FROM d`, pd); n != 0 {
		t.Errorf("a customer session deleted %d snapshot rows", n)
	}
	pdBackToSuper(t, ctx, tx)

	// An internal session reads and writes.
	pdAsApp(t, ctx, tx, true, "", "")
	if n := count(); n != 1 {
		t.Errorf("internal session reads %d snapshot rows, want 1", n)
	}
	pdExec(t, ctx, tx, `INSERT INTO product_discussion_sla_snapshot (snapshot_date, work_item_id, acknowledgement_bucket, resolution_bucket, on_product_side)
		VALUES ('2026-11-02', $1, 'none', 'none', true)`, pd)
	if n := pdScalar[int](t, ctx, tx, `WITH u AS (UPDATE product_discussion_sla_snapshot SET waits_on = 'CS' WHERE work_item_id = $1 RETURNING 1) SELECT count(*) FROM u`, pd); n != 2 {
		t.Errorf("internal session updated %d snapshot rows, want 2", n)
	}
	pdBackToSuper(t, ctx, tx)
}

func leadSnapshotPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("ENTITY_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("ENTITY_TEST_DATABASE_URL not set")
	}
	pool, err := pgxpool.New(context.Background(), url)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func TestProductLeadDashboardRepositorySnapshots(t *testing.T) {
	pool := leadSnapshotPool(t)
	ctx := context.Background()
	ids := []string{"77000000-0000-4000-8000-0000000000c1", "77000000-0000-4000-8000-0000000000c2", "77000000-0000-4000-8000-0000000000c3"}
	cleanup := func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM work_item WHERE id = ANY($1::text[]::uuid[])`, ids)
	}
	cleanup()
	t.Cleanup(cleanup)
	for i, id := range ids {
		if _, err := pool.Exec(ctx, `INSERT INTO work_item (id, created_on, updated_on, created_by, updated_by, number, subject, type)
			VALUES ($1::uuid, now(), now(), 'test', 'test', $2, 'snapshot repo', 'PRODUCT_DISCUSSION')`, id, "PLR-SNAP-"+string(rune('A'+i))); err != nil {
			t.Fatal(err)
		}
	}
	repo := repository.NewProductLeadDashboardRepository(repository.NewScoped(pool))
	str := func(s string) *string { return &s }
	row := func(i int, prio *string, ack string) domain.ProductLeadSnapshotRow {
		return domain.ProductLeadSnapshotRow{WorkItemID: ids[i], Priority: prio, Status: str("OPEN"), WaitsOn: "PRODUCT_TEAM",
			AcknowledgementBucket: ack, ResolutionBucket: "none", OnProductSide: true}
	}
	mine := func(from, to string) map[string]domain.ProductLeadSnapshotRow {
		t.Helper()
		got, err := repo.ListSnapshots(ctx, from, to)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]domain.ProductLeadSnapshotRow{}
		for _, r := range got {
			for _, id := range ids {
				if r.WorkItemID == id {
					out[r.SnapshotDate+"/"+id[len(id)-2:]] = r
				}
			}
		}
		return out
	}

	// First run of a day: two rows, one without a priority.
	if err := repo.ReplaceSnapshot(ctx, "2031-03-10", []domain.ProductLeadSnapshotRow{row(0, str("P1"), "violated"), row(1, nil, "none")}); err != nil {
		t.Fatal(err)
	}
	got := mine("2031-03-10", "2031-03-10")
	if len(got) != 2 || got["2031-03-10/c1"].Priority == nil || *got["2031-03-10/c1"].Priority != "P1" || got["2031-03-10/c2"].Priority != nil ||
		got["2031-03-10/c1"].AcknowledgementBucket != "violated" || !got["2031-03-10/c1"].OnProductSide {
		t.Fatalf("after the first run: %+v", got)
	}

	// Another day, which the next runs must not touch.
	if err := repo.ReplaceSnapshot(ctx, "2031-03-09", []domain.ProductLeadSnapshotRow{row(0, str("P1"), "atRisk")}); err != nil {
		t.Fatal(err)
	}

	// Second run of the same day replaces the first: c1 changes, c2 is gone, c3 is new; no duplicates.
	if err := repo.ReplaceSnapshot(ctx, "2031-03-10", []domain.ProductLeadSnapshotRow{row(0, str("P2"), "onTrack"), row(2, nil, "paused")}); err != nil {
		t.Fatal(err)
	}
	got = mine("2031-03-09", "2031-03-10")
	if len(got) != 3 {
		t.Fatalf("after the second run: %d rows, want 3: %+v", len(got), got)
	}
	if r := got["2031-03-10/c1"]; r.Priority == nil || *r.Priority != "P2" || r.AcknowledgementBucket != "onTrack" {
		t.Errorf("c1 was not replaced: %+v", r)
	}
	if _, ok := got["2031-03-10/c2"]; ok {
		t.Error("c2 is still in the snapshot of the day after it was left out")
	}
	if got["2031-03-09/c1"].AcknowledgementBucket != "atRisk" {
		t.Errorf("the other day was changed: %+v", got["2031-03-09/c1"])
	}

	// An empty snapshot clears the day.
	if err := repo.ReplaceSnapshot(ctx, "2031-03-09", nil); err != nil {
		t.Fatal(err)
	}
	if got = mine("2031-03-09", "2031-03-09"); len(got) != 0 {
		t.Errorf("an empty snapshot left %+v", got)
	}

	// Retention: rows before the cut-off go, the cut-off day stays.
	for _, d := range []string{"2031-02-01", "2031-02-02", "2031-02-03"} {
		if err := repo.ReplaceSnapshot(ctx, d, []domain.ProductLeadSnapshotRow{row(0, nil, "none")}); err != nil {
			t.Fatal(err)
		}
	}
	deleted, err := repo.DeleteSnapshotsBefore(ctx, "2031-02-03")
	if err != nil {
		t.Fatal(err)
	}
	if deleted < 2 {
		t.Errorf("deleted %d rows, want at least the 2 older than the cut-off", deleted)
	}
	got = mine("2031-02-01", "2031-02-03")
	if len(got) != 1 || got["2031-02-03/c1"].WorkItemID == "" {
		t.Errorf("after the prune: %+v, want only the cut-off day", got)
	}
	if again, err := repo.DeleteSnapshotsBefore(ctx, "2031-02-03"); err != nil || again != 0 {
		t.Errorf("a second prune deleted %d rows, %v, want 0", again, err)
	}

	// Deleting a work item deletes its snapshot rows (ON DELETE CASCADE).
	cleanup()
	if got = mine("2031-03-10", "2031-03-10"); len(got) != 0 {
		t.Errorf("snapshot rows outlived their work item: %+v", got)
	}
}

func TestProductLeadDashboardRepositoryPoliciesAndStatuses(t *testing.T) {
	pool := leadSnapshotPool(t)
	ctx := context.Background()
	repo := repository.NewProductLeadDashboardRepository(repository.NewScoped(pool))
	policies, err := repo.ListPolicies(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var sawResolution bool
	for _, p := range policies {
		if p.Name == "Product Discussion P1 Resolution" {
			sawResolution = true
			if p.Target != "RESOLUTION" || p.DurationSeconds != 24*3600 || p.Schedule == "" || !strings.Contains(p.StartCondition, "priority=P1") {
				t.Errorf("policy = %+v", p)
			}
		}
		if p.Target != "RESPONSE" && p.Target != "RESOLUTION" {
			t.Errorf("policy %q has target %q", p.Name, p.Target)
		}
	}
	if !sawResolution {
		t.Skip("the product discussion SLA policies of migration 0312 are not in this database")
	}
	statuses, err := repo.ListStatuses(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var woc bool
	for _, s := range statuses {
		if s.NormalizedStatus == "WAITING_ON_CS" && s.WaitsOn == "CS" && s.RawStatus != "" {
			woc = true
		}
	}
	if !woc {
		t.Errorf("statuses = %+v, want the WOC column", statuses)
	}
}
