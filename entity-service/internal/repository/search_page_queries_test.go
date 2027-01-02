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

package repository

import (
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

func TestTimeCardSearchQueries(t *testing.T) {
	start := "2026-03-01"
	where, args := timeCardWhereClause(&domain.SearchTimeCardsFilters{StartDate: &start})
	count, page := timeCardSearchQueries(where, len(args), domain.TimeCardSort{Field: domain.TimeCardSortFieldWorkDate, Order: domain.TimeCardSortOrderAsc})

	// "user" and project are display-only; work_item decides visibility.
	for _, table := range []string{`"user"`, "project p"} {
		if strings.Contains(count, table) {
			t.Errorf("count joins %s: %s", table, count)
		}
	}
	if !strings.Contains(count, "JOIN work_item wi") {
		t.Errorf("count lacks the work_item join: %s", count)
	}

	inner, outer, ok := strings.Cut(page, "\n\t)\n")
	if !ok || !strings.HasPrefix(inner, "WITH page AS MATERIALIZED (") {
		t.Fatalf("page is not picked in a materialized CTE: %s", page)
	}
	if strings.Contains(inner, `"user"`) || strings.Contains(inner, "work_log_comment") {
		t.Errorf("the page CTE reads display columns: %s", inner)
	}
	if !strings.HasSuffix(inner, "ORDER BY tc.work_date ASC, tc.id LIMIT $2 OFFSET $3") {
		t.Errorf("page CTE order or paging: %s", inner)
	}
	if !strings.HasSuffix(outer, "ORDER BY tc.work_date ASC, tc.id") {
		t.Errorf("outer query does not repeat the order: %s", outer)
	}

	_, page = timeCardSearchQueries("WHERE 1=1", 0, domain.TimeCardSort{})
	if strings.Count(page, "ORDER BY tc.updated_on DESC, tc.id") != 2 {
		t.Errorf("default order: %s", page)
	}
}

func TestCaseSearchQueriesReadTheDescriptionForThePageOnly(t *testing.T) {
	count, page := caseSearchQueries("WHERE wi.type IS NOT NULL", "ORDER BY wi.updated_on DESC NULLS LAST, wi.id", "LIMIT $1 OFFSET $2")
	if count != "SELECT COUNT(*) FROM work_item wi WHERE wi.type IS NOT NULL" {
		t.Errorf("count = %s", count)
	}
	inner, outer, ok := strings.Cut(page, "\n\t)\n")
	if !ok || !strings.HasPrefix(inner, "WITH page AS MATERIALIZED (") {
		t.Fatalf("page is not picked in a materialized CTE: %s", page)
	}
	if strings.Contains(inner, "description") || strings.Contains(inner, "JOIN") {
		t.Errorf("the page CTE reads more than ids: %s", inner)
	}
	if !strings.HasSuffix(inner, "LIMIT $1 OFFSET $2") {
		t.Errorf("page CTE has no paging: %s", inner)
	}
	if !strings.Contains(outer, "wi.description") || !strings.HasSuffix(outer, "ORDER BY wi.updated_on DESC NULLS LAST, wi.id") {
		t.Errorf("outer query: %s", outer)
	}
}
