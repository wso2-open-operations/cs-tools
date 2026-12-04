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
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// The product discussion clock read with two clocks per issue (a RESOLUTION and a RESPONSE
// sla row): Clock is the RESOLUTION row, ResponseClock the RESPONSE row, the slaPercentage
// sort and the dashboard read only consider RESOLUTION. The test inserts its own policies.
// Skipped without ENTITY_TEST_DATABASE_URL.

const (
	rcBoth = "77000000-0000-4000-8000-0000000000e1" // RESOLUTION 10% + RESPONSE 90%
	rcResp = "77000000-0000-4000-8000-0000000000e2" // RESPONSE only (a P0)
	rcRes  = "77000000-0000-4000-8000-0000000000e3" // RESOLUTION 50% only

	rcResolutionPolicy = "ZZ RC Resolution"
	rcResponsePolicy   = "ZZ RC Response"
)

func TestProductDiscussionResponseClockIntegration(t *testing.T) {
	pool := pwiPool(t)
	pwiSeed(t, pool)
	ctx := repository.WithSystemIdentity(context.Background())
	cleanup := func() {
		bg := context.Background()
		_, _ = pool.Exec(bg, `DELETE FROM work_item WHERE id IN ($1,$2,$3)`, rcBoth, rcResp, rcRes)
		_, _ = pool.Exec(bg, `DELETE FROM sla_policy WHERE name IN ($1,$2)`, rcResolutionPolicy, rcResponsePolicy)
	}
	cleanup()
	t.Cleanup(cleanup)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("exec (%.70s): %v", sql, err)
		}
	}
	now := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
	for _, p := range [][2]string{{rcResolutionPolicy, "RESOLUTION"}, {rcResponsePolicy, "RESPONSE"}} {
		exec(`INSERT INTO sla_policy (created_on, updated_on, created_by, updated_by, name, is_active, target, duration, schedule, source, applies_to)
		      VALUES (NOW(), NOW(), 'test', 'test', $1, true, $2::sla_policy_target_enum, interval '24 hours', 'CS 24x7', 'CSM', 'PRODUCT_DISCUSSION')`, p[0], p[1])
	}
	issue := func(id, num string, gh int) {
		t.Helper()
		exec(`INSERT INTO work_item (id, created_on, updated_on, created_by, updated_by, number, subject, type)
		      VALUES ($1::uuid, $2, $2, 'test', 'test', $3, $3, 'PRODUCT_DISCUSSION')`, id, now.Add(-24*time.Hour), num)
		exec(`INSERT INTO product_discussion (id, priority) VALUES ($1::uuid, 'P0')`, id)
		exec(`INSERT INTO github_issue_link (work_item_id, owner, repository, issue_number, github_created_on, board_status)
		      VALUES ($1::uuid, 'rc-org', 'rc-repo', $2, $3, 'IN_PROGRESS')`, id, gh, now.Add(-24*time.Hour))
		exec(`INSERT INTO work_item_link (from_id, to_id, kind, source, created_by, updated_by)
		      VALUES ($1::uuid, $2::uuid, 'AFFECTS', 'MANUAL', 'test', 'test')`, id, pwiCaseID)
	}
	clock := func(id, policy string, pct float64) {
		t.Helper()
		exec(`INSERT INTO sla (created_on, updated_on, created_by, updated_by, work_item_id, sla_policy_id, schedule, is_active, stage, has_breached,
		        start_on, duration, business_pause_duration, business_elapsed_percentage)
		      SELECT $4, $4, 'test', 'test', $1::uuid, sp.id, sp.schedule, true, 'IN_PROGRESS'::sla_stage_enum, false, $4, sp.duration, interval '0', $3
		        FROM sla_policy sp WHERE sp.name = $2`, id, policy, pct, now.Add(-2*time.Hour))
	}
	issue(rcBoth, "RC-PD-1", 9201)
	issue(rcResp, "RC-PD-2", 9202)
	issue(rcRes, "RC-PD-3", 9203)
	clock(rcBoth, rcResolutionPolicy, 10)
	clock(rcBoth, rcResponsePolicy, 90)
	clock(rcResp, rcResponsePolicy, 80)
	clock(rcRes, rcResolutionPolicy, 50)

	repo := repository.NewProductDiscussionRepository(repository.NewScoped(pool))
	byNumber := func(items []domain.ProductDiscussionSummary) map[string]domain.ProductDiscussionSummary {
		m := map[string]domain.ProductDiscussionSummary{}
		for _, it := range items {
			m[it.Number] = it
		}
		return m
	}
	check := func(where string, m map[string]domain.ProductDiscussionSummary) {
		t.Helper()
		b := m["RC-PD-1"]
		if b.Clock == nil || b.Clock.PolicyName != rcResolutionPolicy || b.ResponseClock == nil || b.ResponseClock.PolicyName != rcResponsePolicy {
			t.Errorf("%s: both = %+v / %+v", where, b.Clock, b.ResponseClock)
		}
		r := m["RC-PD-2"]
		if r.Clock != nil || r.ResponseClock == nil || r.ResponseClock.PolicyName != rcResponsePolicy {
			t.Errorf("%s: response only = %+v / %+v", where, r.Clock, r.ResponseClock)
		}
		o := m["RC-PD-3"]
		if o.Clock == nil || o.Clock.PolicyName != rcResolutionPolicy || o.ResponseClock != nil {
			t.Errorf("%s: resolution only = %+v / %+v", where, o.Clock, o.ResponseClock)
		}
	}

	list, err := repo.ListForCase(ctx, pwiCaseID)
	if err != nil {
		t.Fatal(err)
	}
	check("ListForCase", byNumber(list))
	sum, err := repo.GetSummary(ctx, rcBoth)
	if err != nil || sum.Clock == nil || sum.Clock.PolicyName != rcResolutionPolicy || sum.ResponseClock == nil || sum.ResponseClock.PolicyName != rcResponsePolicy {
		t.Errorf("GetSummary = %+v %v", sum, err)
	}

	// The slaPercentage sort orders by the RESOLUTION row only: the RESPONSE row of RC-PD-1
	// (90) must not lift it above RC-PD-3 (resolution 50); RC-PD-2 has no resolution row, last.
	items, _, err := repo.Search(ctx, domain.SearchProductDiscussionsFilters{Owner: "rc-org", Sort: domain.ProductDiscussionSortSLAPercentage}, domain.Pagination{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, it := range items {
		order = append(order, strings.TrimPrefix(it.Number, "RC-PD-"))
	}
	if got := strings.Join(order, ","); got != "3,1,2" {
		t.Errorf("slaPercentage order = %s, want 3,1,2", got)
	}
	check("Search", byNumber(items))

	// The dashboard read ignores RESPONSE rows.
	rows, err := repository.NewProductDiscussionDashboardRepository(repository.NewScoped(pool)).ListRows(ctx)
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, row := range rows {
		switch row.ID {
		case rcBoth:
			seen++
			if row.Clock == nil || row.Clock.PolicyName != rcResolutionPolicy {
				t.Errorf("dashboard both = %+v", row.Clock)
			}
		case rcResp:
			seen++
			if row.Clock != nil {
				t.Errorf("dashboard response-only has clock %+v", row.Clock)
			}
		}
	}
	if seen != 2 {
		t.Errorf("dashboard rows seen = %d, want 2", seen)
	}
}
