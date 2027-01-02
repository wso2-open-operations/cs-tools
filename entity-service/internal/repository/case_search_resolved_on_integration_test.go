// Copyright (c) 2027 WSO2 LLC. (https://www.wso2.com).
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

// A resolvedOn lower bound renders as an id lookup when it is recent and as a
// filter on the joined "case" row otherwise. Both must select the same cases as
// the plain join form, on a real database. Skipped without
// ENTITY_TEST_DATABASE_URL.

package repository_test

import (
	"context"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

const resolvedBoundProjectID = "93000000-0000-0000-0000-000000000001"

func resolvedBoundItemID(n int) string {
	return fmt.Sprintf("93000000-0000-0000-0000-%012d", 100+n)
}

func TestCaseSearchResolvedOnBoundIntegration_MatchesJoinForm(t *testing.T) {
	dsn := os.Getenv("ENTITY_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("ENTITY_TEST_DATABASE_URL not set")
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	// Registered before the row cleanup, so it runs after it.
	t.Cleanup(pool.Close)

	scope := repository.SearchScope{Unrestricted: true, ViewerEmail: "resolved-bound-test@example.com"}
	ctx := repository.WithSystemIdentity(context.Background())
	scoped := repository.NewScoped(pool)
	mustExec := func(sql string, args ...any) {
		t.Helper()
		if _, err := scoped.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("seed (%.60s): %v", sql, err)
		}
	}

	now := time.Now().UTC().Truncate(time.Second)
	ago := func(days int) *time.Time { at := now.AddDate(0, 0, -days); return &at }
	// One row per entry. "CASE_NO_ROW" is a case work item without a "case" row,
	// and the engagement's own resolved_on must never match.
	items := []struct {
		kind     string
		resolved *time.Time
	}{
		{"CASE", ago(0)}, {"CASE", ago(2)}, {"CASE", ago(45)}, {"CASE", ago(360)},
		{"CASE", ago(400)}, {"CASE", ago(2000)}, {"CASE", nil},
		{"CASE_NO_ROW", nil}, {"ENGAGEMENT", ago(0)},
	}

	cleanup := func() {
		for i := range items {
			_, _ = scoped.Exec(ctx, `DELETE FROM work_item WHERE id = $1`, resolvedBoundItemID(i))
		}
		_, _ = scoped.Exec(ctx, `DELETE FROM project WHERE id = $1`, resolvedBoundProjectID)
	}
	cleanup()
	t.Cleanup(cleanup)

	mustExec(`INSERT INTO project (id, created_on, updated_on, created_by, updated_by, key, sf_id, end_date)
	          VALUES ($1, now(), now(), 'test', 'test', 'RSVBOUND', 'sf-resolved-bound', (now() + INTERVAL '30 days')::date)`,
		resolvedBoundProjectID)
	for i, item := range items {
		workItemType := item.kind
		if workItemType == "CASE_NO_ROW" {
			workItemType = "CASE"
		}
		number := fmt.Sprintf("RSVB-%d", i)
		mustExec(`INSERT INTO work_item (id, created_on, updated_on, created_by, updated_by, number, wso2_id, subject, type, project_id)
		          VALUES ($1, now(), now(), 'test', 'test', $2, $2, 'resolved bound fixture', $3, $4)`,
			resolvedBoundItemID(i), number, workItemType, resolvedBoundProjectID)
		switch item.kind {
		case "CASE":
			mustExec(`INSERT INTO "case" (id, state, resolved_on) VALUES ($1, 'CLOSED', $2)`, resolvedBoundItemID(i), item.resolved)
		case "ENGAGEMENT":
			mustExec(`INSERT INTO engagement (id, resolved_on) VALUES ($1, $2)`, resolvedBoundItemID(i), item.resolved)
		}
	}

	// joinForm is the predicate as a plain filter on the LEFT-joined "case".
	joinForm := func(start, end *time.Time) []string {
		t.Helper()
		rows, err := scoped.Query(ctx, `SELECT wi.id::text FROM work_item wi LEFT JOIN "case" c ON c.id = wi.id
			WHERE wi.project_id = $1
			  AND ($2::timestamptz IS NULL OR c.resolved_on >= $2)
			  AND ($3::timestamptz IS NULL OR c.resolved_on <= $3)`, resolvedBoundProjectID, start, end)
		if err != nil {
			t.Fatalf("join form: %v", err)
		}
		defer rows.Close()
		ids := []string{}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				t.Fatalf("scan: %v", err)
			}
			ids = append(ids, id)
		}
		if err := rows.Err(); err != nil {
			t.Fatalf("join form rows: %v", err)
		}
		slices.Sort(ids)
		return ids
	}

	cases := repository.NewCaseRepository(scoped)
	for _, tc := range []struct {
		name       string
		start, end *time.Time
		want       int
	}{
		{"today", ago(0), nil, 1},
		{"last 30 days", ago(30), nil, 2},
		{"last 365 days", ago(365), nil, 4},
		{"last 500 days", ago(500), nil, 5},
		{"last ten years", ago(3650), nil, 6},
		{"recent lower and upper bound", ago(60), ago(1), 2},
		{"old lower and upper bound", ago(3650), ago(100), 3},
		{"upper bound only", nil, ago(1), 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := domain.SearchCasesRequest{
				Parsed: domain.ParsedCaseFilters{
					ProjectIDs: []string{resolvedBoundProjectID}, ResolvedStartDate: tc.start, ResolvedEndDate: tc.end,
				},
				SortBy:     domain.CaseSort{Field: domain.CaseSortFieldCreatedOn, Order: domain.CaseSortOrderDesc},
				Pagination: domain.Pagination{Limit: 20},
			}
			want := joinForm(tc.start, tc.end)
			if len(want) != tc.want {
				t.Fatalf("join form matched %d, fixture expects %d", len(want), tc.want)
			}

			views, total, err := cases.SearchCases(ctx, req, scope)
			if err != nil {
				t.Fatalf("SearchCases: %v", err)
			}
			got := []string{}
			for _, v := range views {
				got = append(got, v.ID)
			}
			slices.Sort(got)
			if total != len(want) || !slices.Equal(got, want) {
				t.Errorf("SearchCases total = %d ids = %v, want %v", total, got, want)
			}

			buckets, err := cases.AggregateCases(ctx, req, "state", scope)
			if err != nil {
				t.Fatalf("AggregateCases: %v", err)
			}
			sum := 0
			for _, b := range buckets {
				sum += b.Count
			}
			if sum != len(want) {
				t.Errorf("AggregateCases sum = %d, want %d", sum, len(want))
			}

			// Every fixture row was created just now, so all matches open today.
			today := time.Now().UTC().Format("2006-01-02")
			yesterday := time.Now().UTC().AddDate(0, 0, -1).Format("2006-01-02")
			days, err := cases.CaseVolumeTrend(ctx, req, []string{yesterday, today}, scope)
			if err != nil {
				t.Fatalf("CaseVolumeTrend: %v", err)
			}
			if opened := days[today].Opened + days[yesterday].Opened; opened != len(want) {
				t.Errorf("CaseVolumeTrend opened = %d, want %d", opened, len(want))
			}
		})
	}
}
