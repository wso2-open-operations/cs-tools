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

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// The product-lead dashboard end to end against PostgreSQL: seeded discussions, clocks and
// the daily snapshot through the real repositories and service. Assertions filter to the
// test's own product (or its own work items), so rows other tests leave do not count.
// Skipped without ENTITY_TEST_DATABASE_URL.

const (
	pldL1   = "77000000-0000-4000-8000-0000000000d1"
	pldL2   = "77000000-0000-4000-8000-0000000000d2"
	pldL3   = "77000000-0000-4000-8000-0000000000d3"
	pldProd = "PLD Product"
)

func TestProductLeadDashboardIntegration(t *testing.T) {
	pool := pwiPool(t)
	ctx := repository.WithSystemIdentity(context.Background())
	issues := []string{pldL1, pldL2, pldL3}
	cleanup := func() {
		bg := context.Background()
		_, _ = pool.Exec(bg, `DELETE FROM work_item WHERE id = ANY($1::text[]::uuid[])`, issues)
		_, _ = pool.Exec(bg, `DELETE FROM product_repo_mapping WHERE product_name = $1`, pldProd)
	}
	cleanup()
	t.Cleanup(cleanup)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("exec (%.70s): %v", sql, err)
		}
	}
	ist := time.FixedZone("IST", 5*3600+30*60)
	now := time.Date(2026, 11, 18, 12, 0, 0, 0, ist)
	exec(`INSERT INTO product_repo_mapping (created_by, updated_by, product_name, owner, repository, github_label, board_project_number)
	      VALUES ('test', 'test', $1, 'pld-org', 'pld-repo', 'pld', 21)`, pldProd)
	issue := func(id, num, priority string, openedOn time.Time, ghState string, gh int) {
		t.Helper()
		exec(`INSERT INTO work_item (id, created_on, updated_on, created_by, updated_by, number, subject, type)
		      VALUES ($1::uuid, $2, $2, 'test', 'test', $3, $3, 'PRODUCT_DISCUSSION')`, id, openedOn, num)
		exec(`INSERT INTO product_discussion (id, priority, opened_by_email) VALUES ($1::uuid, $2, 'opener@example.test')`, id, priority)
		exec(`INSERT INTO github_issue_link (work_item_id, owner, repository, issue_number, github_created_on, github_updated_on, github_state,
		        board_status, board_status_raw, board_project_number, last_synced_on)
		      VALUES ($1::uuid, 'pld-org', 'pld-repo', $2, $3, $4, $5, 'IN_PROGRESS', 'In Progress', 21, $6)`,
			id, gh, openedOn, now.Add(-30*time.Minute), ghState, now.Add(-time.Hour))
	}
	clock := func(id, policy, stage string, start time.Time, end *time.Time, breached bool) {
		t.Helper()
		exec(`INSERT INTO sla (created_on, updated_on, created_by, updated_by, work_item_id, sla_policy_id, schedule, is_active, stage, has_breached,
		        start_on, duration, end_on, business_pause_duration, business_elapsed_percentage)
		      SELECT $1, $1, 'test', 'test', $2::uuid, sp.id, sp.schedule, $4::text NOT IN ('ACHIEVED', 'COMPLETED'), $4::sla_stage_enum, $7,
		             $5, sp.duration, $6, '0'::interval, 7
		        FROM sla_policy sp WHERE sp.name = $3 AND sp.applies_to = 'PRODUCT_DISCUSSION'`, start, id, policy, stage, start, end, breached)
	}
	// L1: P1, open; resolution clock running 60h into 24 (violated, as it was a day earlier); acknowledgement achieved.
	issue(pldL1, "PLD-PD-1", "P1", now.Add(-48*time.Hour), "OPEN", 9301)
	clock(pldL1, "Product Discussion P1 Resolution", "IN_PROGRESS", now.Add(-60*time.Hour), nil, false)
	e := now.Add(-40 * time.Hour)
	clock(pldL1, "Product Discussion P1 Acknowledgement", "ACHIEVED", now.Add(-47*time.Hour), &e, false)
	// L2: P0, open; acknowledgement running 0.5h into 1 (on track); no resolution clock.
	issue(pldL2, "PLD-PD-2", "P0", now.Add(-time.Hour), "OPEN", 9302)
	clock(pldL2, "Product Discussion P0 Response", "IN_PROGRESS", now.Add(-30*time.Minute), nil, false)
	// L3: P3, closed on GitHub: not listed, not snapshotted.
	issue(pldL3, "PLD-PD-3", "P3", now.Add(-72*time.Hour), "CLOSED", 9303)

	svc := NewProductLeadDashboardService(repository.NewProductDiscussionDashboardRepository(repository.NewScoped(pool)),
		repository.NewProductLeadDashboardRepository(repository.NewScoped(pool)), func() time.Time { return now }, 0)
	mine := []string{pldProd}

	// The phase 4 loader still fills every field it had, with the two appended columns after them.
	dashRepo := repository.NewProductDiscussionDashboardRepository(repository.NewScoped(pool))
	rows, err := dashRepo.ListRows(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var l1 *domain.ProductDiscussionDashboardRow
	for i := range rows {
		if rows[i].ID == pldL1 {
			l1 = &rows[i]
		}
	}
	if l1 == nil {
		t.Fatal("ListRows does not return the seeded discussion")
	}
	if l1.Number != "PLD-PD-1" || l1.Title != "PLD-PD-1" || l1.Owner != "pld-org" || l1.Repository != "pld-repo" || l1.IssueNumber != 9301 ||
		l1.GitHubState != "OPEN" || l1.BoardStatus == nil || *l1.BoardStatus != "IN_PROGRESS" || l1.BoardProjectNumber == nil || *l1.BoardProjectNumber != 21 ||
		l1.Priority == nil || *l1.Priority != "P1" || l1.OpenedByEmail == nil || *l1.OpenedByEmail != "opener@example.test" ||
		!l1.OpenedOn.Equal(now.Add(-48*time.Hour)) || l1.LastSyncedOn == nil || !l1.LastSyncedOn.Equal(now.Add(-time.Hour)) ||
		l1.BoardWaitsOn != "" || l1.Labels == nil || l1.Cases == nil || len(l1.Cases) != 0 || l1.Case != nil {
		t.Errorf("phase 4 fields = %+v", *l1)
	}
	if l1.Clock == nil || l1.Clock.PolicyName != "Product Discussion P1 Resolution" || l1.Clock.Stage != "IN_PROGRESS" || l1.Clock.BudgetSeconds != 24*3600 {
		t.Errorf("resolution clock = %+v", l1.Clock)
	}
	if l1.ResponseClock == nil || l1.ResponseClock.PolicyName != "Product Discussion P1 Acknowledgement" || l1.ResponseClock.Stage != "ACHIEVED" {
		t.Errorf("response clock = %+v", l1.ResponseClock)
	}
	if l1.GitHubUpdatedOn == nil || !l1.GitHubUpdatedOn.Equal(now.Add(-30*time.Minute)) || l1.BoardStatusRaw == nil || *l1.BoardStatusRaw != "In Progress" {
		t.Errorf("appended columns = %v / %v", l1.GitHubUpdatedOn, l1.BoardStatusRaw)
	}

	ov, err := svc.Overview(ctx, ProductLeadDashboardRequest{Products: mine})
	if err != nil {
		t.Fatal(err)
	}
	if ov.Open != 2 || ov.Hero.Violated.Resolution.N != 1 || ov.Hero.Violated.Acknowledgement.N != 0 || ov.Hero.ProductSide.N != 2 {
		t.Errorf("open %d hero %+v", ov.Open, ov.Hero)
	}
	var p0, p1 = -1, -1
	for i, o := range ov.Options.Priorities {
		switch o.Priority {
		case "P0":
			p0 = i
			if o.Acknowledgement == nil || o.Acknowledgement.BudgetSeconds != 3600 || o.Resolution != nil {
				t.Errorf("option P0 = %+v", o)
			}
		case "P1":
			p1 = i
			if o.Resolution == nil || o.Resolution.BudgetSeconds != 24*3600 || o.Acknowledgement == nil {
				t.Errorf("option P1 = %+v", o)
			}
		}
	}
	if p0 < 0 || p1 < 0 || p0 > p1 {
		t.Fatalf("options.priorities = %+v, want P0 before P1", ov.Options.Priorities)
	}
	if ov.ByPriority[p0].Sla.Acknowledgement.OnTrack != 1 || ov.ByPriority[p0].Sla.Resolution.None != 1 ||
		ov.ByPriority[p1].Sla.Resolution.Violated != 1 || ov.ByPriority[p1].Sla.Acknowledgement.Finished != 1 {
		t.Errorf("byPriority P0 %+v P1 %+v", ov.ByPriority[p0], ov.ByPriority[p1])
	}
	statusFound := false
	for _, s := range ov.Options.Statuses {
		if s.Status == "WAITING_ON_CS" && s.WaitsOn == "CS" {
			statusFound = true
		}
	}
	if !statusFound {
		t.Errorf("options.statuses = %+v", ov.Options.Statuses)
	}

	items, err := svc.Items(ctx, ProductLeadItemsRequest{Products: mine, Bucket: "violated", Clock: "resolution"})
	if err != nil {
		t.Fatal(err)
	}
	if items.Total != 1 || len(items.Items) != 1 || items.Items[0].Number != "PLD-PD-1" {
		t.Fatalf("violated resolution items = %+v", items)
	}
	it := items.Items[0]
	if it.Status != "IN_PROGRESS" || it.BoardStatusRaw == nil || *it.BoardStatusRaw != "In Progress" || it.IssueNumber != 9301 ||
		it.ProductName == nil || *it.ProductName != pldProd || it.UpdatedOn == nil || !it.UpdatedOn.Equal(now.Add(-30*time.Minute)) ||
		it.Acknowledgement.Bucket != "finished" || it.Resolution.Sla.State != "BREACHED" {
		t.Errorf("item = %+v", it)
	}
	all, _ := svc.Items(ctx, ProductLeadItemsRequest{Products: mine})
	if all.Total != 2 {
		t.Errorf("items total = %d, want 2 (the closed one is not listed)", all.Total)
	}

	// The snapshot: the day before, then today. Reading it back gives the sparkline.
	yesterday := now.AddDate(0, 0, -1)
	ysvc := NewProductLeadDashboardService(repository.NewProductDiscussionDashboardRepository(repository.NewScoped(pool)),
		repository.NewProductLeadDashboardRepository(repository.NewScoped(pool)), func() time.Time { return yesterday }, 0)
	res, err := ysvc.WriteSnapshot(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if res.SnapshotDate != "2026-11-17" || res.Written < 2 {
		t.Fatalf("snapshot result = %+v", res)
	}
	snapRows := func(date string) int {
		var n int
		if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM product_discussion_sla_snapshot WHERE snapshot_date = $1::date AND work_item_id = ANY($2::text[]::uuid[])`,
			date, issues).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := snapRows("2026-11-17"); n != 2 {
		t.Errorf("snapshot rows of the test discussions = %d, want 2 (the closed one is not snapshotted)", n)
	}
	var priority, ackBucket, resBucket string
	var side bool
	if err := pool.QueryRow(context.Background(), `SELECT priority, acknowledgement_bucket, resolution_bucket, on_product_side FROM product_discussion_sla_snapshot
		WHERE snapshot_date = '2026-11-17' AND work_item_id = $1::uuid`, pldL1).Scan(&priority, &ackBucket, &resBucket, &side); err != nil {
		t.Fatal(err)
	}
	if priority != "P1" || ackBucket != "finished" || resBucket != "violated" || !side {
		t.Errorf("snapshot row of L1 = %s %s %s %v", priority, ackBucket, resBucket, side)
	}
	ov, err = svc.Overview(ctx, ProductLeadDashboardRequest{Products: mine})
	if err != nil {
		t.Fatal(err)
	}
	if v := ov.Hero.Violated.Resolution; v.N != 1 || v.Spark[14] != 1 || v.Spark[13] != 0 || v.Delta != 0 {
		t.Errorf("violated resolution after a snapshot = %+v", v)
	}
	ts, err := svc.Timeseries(ctx, ProductLeadTimeseriesRequest{Clock: "resolution", Days: "7", Products: mine})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range ts.Series {
		if s.Key == "P1" && (s.Points[5] != 1 || s.Points[6] != 1 || s.Points[4] != 0) {
			t.Errorf("series P1 = %v", s.Points)
		}
	}

	// Writing the same day again changes nothing: L2 closes between the runs, so its row goes.
	if _, err := ysvc.WriteSnapshot(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if n := snapRows("2026-11-17"); n != 2 {
		t.Errorf("after a second run of the same day: %d rows, want 2", n)
	}
	exec(`UPDATE github_issue_link SET github_state = 'CLOSED' WHERE work_item_id = $1::uuid`, pldL2)
	if _, err := ysvc.WriteSnapshot(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if n := snapRows("2026-11-17"); n != 1 {
		t.Errorf("after L2 closed and a third run: %d rows, want 1", n)
	}

	// Rows past retention (400 days before today, 2026-11-18: 2025-10-14) are deleted by the write.
	exec(`INSERT INTO product_discussion_sla_snapshot (snapshot_date, work_item_id, acknowledgement_bucket, resolution_bucket, on_product_side)
	      VALUES ('2025-10-13', $1::uuid, 'none', 'none', true), ('2025-10-14', $1::uuid, 'none', 'none', true), ('2020-01-01', $1::uuid, 'none', 'none', true)`, pldL1)
	res, err = svc.WriteSnapshot(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if res.SnapshotDate != "2026-11-18" || res.Deleted < 2 {
		t.Errorf("result = %+v, want the 18th and at least 2 deleted", res)
	}
	if snapRows("2025-10-13") != 0 || snapRows("2020-01-01") != 0 || snapRows("2025-10-14") != 1 {
		t.Errorf("retention: 13 Oct %d, 14 Oct %d, 2020 %d rows, want 0, 1, 0", snapRows("2025-10-13"), snapRows("2025-10-14"), snapRows("2020-01-01"))
	}
}

// emptyDashRepo is a loader that finds no discussion at all.
type emptyDashRepo struct {
	repository.ProductDiscussionDashboardRepository
}

func (emptyDashRepo) ListRows(context.Context) ([]domain.ProductDiscussionDashboardRow, error) {
	return nil, nil
}

// A day on which no discussion is open: the snapshot write succeeds and that day's rows go.
func TestProductLeadSnapshotOnADayWithNoOpenDiscussions(t *testing.T) {
	pool := pwiPool(t)
	ctx := repository.WithSystemIdentity(context.Background())
	const id = "77000000-0000-4000-8000-0000000000d4"
	cleanup := func() { _, _ = pool.Exec(context.Background(), `DELETE FROM work_item WHERE id = $1::uuid`, id) }
	cleanup()
	t.Cleanup(cleanup)
	if _, err := pool.Exec(ctx, `INSERT INTO work_item (id, created_on, updated_on, created_by, updated_by, number, subject, type)
		VALUES ($1::uuid, now(), now(), 'test', 'test', 'PLD-PD-4', 'x', 'PRODUCT_DISCUSSION')`, id); err != nil {
		t.Fatal(err)
	}
	// Two days after the other tests' days, so nothing else shares the date.
	now := time.Date(2031, 6, 15, 12, 0, 0, 0, time.FixedZone("IST", 5*3600+30*60))
	for _, d := range []string{"2031-06-15", "2031-06-14"} {
		if _, err := pool.Exec(ctx, `INSERT INTO product_discussion_sla_snapshot (snapshot_date, work_item_id, acknowledgement_bucket, resolution_bucket, on_product_side)
			VALUES ($1::date, $2::uuid, 'none', 'none', true)`, d, id); err != nil {
			t.Fatal(err)
		}
	}
	svc := NewProductLeadDashboardService(emptyDashRepo{}, repository.NewProductLeadDashboardRepository(repository.NewScoped(pool)), func() time.Time { return now }, 0)
	res, err := svc.WriteSnapshot(ctx, "2031-06-14")
	if err != nil {
		t.Fatal(err)
	}
	if res.SnapshotDate != "2031-06-14" || res.Written != 0 {
		t.Errorf("result = %+v", res)
	}
	count := func(date string) int {
		var n int
		if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM product_discussion_sla_snapshot WHERE snapshot_date = $1::date AND work_item_id = $2::uuid`, date, id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if count("2031-06-14") != 0 || count("2031-06-15") != 1 {
		t.Errorf("rows on 14 June %d (want 0), on 15 June %d (want 1: only the labelled day is replaced)", count("2031-06-14"), count("2031-06-15"))
	}
}
