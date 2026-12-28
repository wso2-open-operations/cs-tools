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

// Integration test for internal work items (work_item.is_internal, migrations
// 0338 and 100032): an internal service request, and its comments and time
// cards, are hidden from a customer and from staff using the customer portal,
// and visible to staff in the CSM portal, to the system and to a session that
// sets only app.is_internal (csm-sync-service). Creating a case still gets a
// free wso2 id when the next one is an internal service request's, and the
// time card report emailed to customers leaves internal ones out. Reuses
// seedCaseCreateMemberFixture, so it needs the same role that does NOT bypass
// row-level security:
//
//	CASE_CREATE_RLS_TEST_DSN=postgres://... go test ./internal/repository/ -run InternalWorkItem

package repository_test

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

const (
	internalWorkItemStaff = "cre-internal-test@wso2.com"
	// internalWorkItemWorkDate is the time cards' work date and the report's
	// range: one fixed day, so the two never fall either side of midnight.
	internalWorkItemWorkDate = "2026-01-15"
)

var (
	internalWorkItemCustomer    = repository.SearchScope{ViewerEmail: ccmCustomer, ViaCustomerPortal: true}
	internalWorkItemPortalStaff = repository.SearchScope{Unrestricted: true, ViewerEmail: internalWorkItemStaff, ViaCustomerPortal: true}
	internalWorkItemCSMStaff    = repository.SearchScope{Unrestricted: true, ViewerEmail: internalWorkItemStaff}
)

func TestInternalWorkItemRLS(t *testing.T) {
	pool := seedCaseCreateMemberFixture(t)
	scoped := repository.NewScoped(pool)
	repo := repository.NewCaseRepository(scoped)
	sys := repository.WithSystemIdentity(context.Background())
	staff := repository.WithCallerIdentity(context.Background(), internalWorkItemCSMStaff)

	internalReq := ccmRequest("service_request", ccmProjectID)
	internalReq.IsInternal = true
	internalSR, err := repo.CreateCase(staff, internalReq)
	if err != nil {
		t.Fatalf("CreateCase (internal service request) as CSM staff: %v", err)
	}
	publicSR, err := repo.CreateCase(staff, ccmRequest("service_request", ccmProjectID))
	if err != nil {
		t.Fatalf("CreateCase (service request) as CSM staff: %v", err)
	}
	// A case's create does not set is_internal, so it is NULL, like every row
	// that existed before the column: it must read as not internal everywhere.
	unmarkedCase, err := repo.CreateCase(staff, ccmRequest("case", ccmProjectID))
	if err != nil {
		t.Fatalf("CreateCase (case) as CSM staff: %v", err)
	}
	var unmarkedIsNull bool
	if err := scoped.QueryRow(sys, `SELECT is_internal IS NULL FROM work_item WHERE id = $1`, unmarkedCase.ID).Scan(&unmarkedIsNull); err != nil || !unmarkedIsNull {
		t.Fatalf("unmarked case is_internal IS NULL = %v, err %v; want true", unmarkedIsNull, err)
	}
	for _, id := range []string{internalSR.ID, publicSR.ID, unmarkedCase.ID} {
		if _, err := scoped.Exec(sys, `INSERT INTO comment (id, created_on, created_by, type, work_item_id, content)
		                               VALUES (gen_random_uuid(), now(), 't', 'COMMENT', $1, 'c')`, id); err != nil {
			t.Fatalf("seed comment: %v", err)
		}
		if _, err := scoped.Exec(sys, `INSERT INTO time_card (id, created_on, updated_on, created_by, updated_by, case_id, user_id,
		                                                      work_date, is_billable, state, analyzing_minutes)
		                               VALUES (gen_random_uuid(), now(), now(), 't', 't', $1, $2, $3::date, true, 'APPROVED', 30)`,
			id, ccmUserID, internalWorkItemWorkDate); err != nil {
			t.Fatalf("seed time card: %v", err)
		}
	}

	hidden := map[string]repository.SearchScope{
		"customer":                 internalWorkItemCustomer,
		"staff in customer portal": internalWorkItemPortalStaff,
	}
	visible := map[string]repository.SearchScope{
		"staff in CSM portal": internalWorkItemCSMStaff,
		"system":              {Unrestricted: true},
	}
	searchIDs := func(t *testing.T, scope repository.SearchScope) []string {
		t.Helper()
		req := domain.SearchCasesRequest{Pagination: domain.Pagination{Limit: 100},
			SortBy: domain.CaseSort{Field: domain.CaseSortFieldCreatedOn, Order: domain.CaseSortOrderDesc}}
		req.Parsed.ProjectIDs = []string{ccmProjectID}
		cases, _, err := repo.SearchCases(repository.WithCallerIdentity(context.Background(), scope), req, scope)
		if err != nil {
			t.Fatalf("SearchCases: %v", err)
		}
		ids := make([]string, 0, len(cases))
		for _, c := range cases {
			ids = append(ids, c.ID)
		}
		return ids
	}
	count := func(t *testing.T, scope repository.SearchScope, sql, id string) int {
		t.Helper()
		var n int
		if err := scoped.QueryRow(repository.WithCallerIdentity(context.Background(), scope), sql, id).Scan(&n); err != nil {
			t.Fatalf("count: %v", err)
		}
		return n
	}

	for name, scope := range hidden {
		t.Run(name+" does not see the internal service request", func(t *testing.T) {
			_, err := repo.GetCaseByID(context.Background(), internalSR.ID, scope)
			var notFound *apierror.NotFoundError
			if !errors.As(err, &notFound) {
				t.Fatalf("GetCaseByID(internal) err = %v, want NotFoundError", err)
			}
			for _, id := range []string{publicSR.ID, unmarkedCase.ID} {
				if cv, err := repo.GetCaseByID(context.Background(), id, scope); err != nil || cv.IsInternal {
					t.Fatalf("GetCaseByID(%s) = isInternal %v, err %v; want visible, not internal", id, cv.IsInternal, err)
				}
			}
			ids := searchIDs(t, scope)
			if slices.Contains(ids, internalSR.ID) || !slices.Contains(ids, publicSR.ID) || !slices.Contains(ids, unmarkedCase.ID) {
				t.Fatalf("SearchCases ids = %v, want %s and %s and not %s", ids, publicSR.ID, unmarkedCase.ID, internalSR.ID)
			}
			tag, err := scoped.Exec(repository.WithCallerIdentity(context.Background(), scope),
				`UPDATE work_item SET subject = 'changed' WHERE id = $1`, internalSR.ID)
			if err != nil || tag.RowsAffected() != 0 {
				t.Fatalf("UPDATE internal work item: rows %d, err %v; want 0 rows", tag.RowsAffected(), err)
			}
		})
	}

	t.Run("customer sees none of its comments and time cards", func(t *testing.T) {
		for table, sql := range map[string]string{
			"comment":   `SELECT COUNT(*) FROM comment WHERE work_item_id = $1`,
			"time_card": `SELECT COUNT(*) FROM time_card WHERE case_id = $1`,
		} {
			if n := count(t, internalWorkItemCustomer, sql, internalSR.ID); n != 0 {
				t.Errorf("%s rows of the internal service request = %d, want 0", table, n)
			}
			if n := count(t, internalWorkItemCustomer, sql, publicSR.ID); n != 1 {
				t.Errorf("%s rows of the public service request = %d, want 1", table, n)
			}
		}
	})

	for name, scope := range visible {
		t.Run(name+" sees the internal service request", func(t *testing.T) {
			cv, err := repo.GetCaseByID(context.Background(), internalSR.ID, scope)
			if err != nil || !cv.IsInternal {
				t.Fatalf("GetCaseByID(internal) = isInternal %v, err %v; want found and internal", cv.IsInternal, err)
			}
			if ids := searchIDs(t, scope); !slices.Contains(ids, internalSR.ID) {
				t.Fatalf("SearchCases ids = %v, want %s included", ids, internalSR.ID)
			}
		})
	}

	t.Run("a session that sets only app.is_internal (csm-sync-service) sees it", func(t *testing.T) {
		tx, err := pool.Begin(context.Background())
		if err != nil {
			t.Fatalf("begin: %v", err)
		}
		defer func() { _ = tx.Rollback(context.Background()) }()
		if _, err := tx.Exec(context.Background(), `SELECT set_config('app.is_internal', 'true', true)`); err != nil {
			t.Fatalf("set app.is_internal: %v", err)
		}
		var n int
		if err := tx.QueryRow(context.Background(), `SELECT COUNT(*) FROM work_item WHERE id = $1`, internalSR.ID).Scan(&n); err != nil || n != 1 {
			t.Fatalf("internal work items seen = %d, err %v; want 1", n, err)
		}
	})

	// The project's counter is set so the next id is the internal service
	// request's: next_wso2_id must see that it is taken and move past it.
	for name, scope := range hidden {
		t.Run(name+" creates a case after an internal one's wso2 id", func(t *testing.T) {
			internalN, err := strconv.Atoi(internalSR.InternalID[strings.LastIndex(internalSR.InternalID, "-")+1:])
			if err != nil {
				t.Fatalf("internal service request wso2 id %q: %v", internalSR.InternalID, err)
			}
			if _, err := scoped.Exec(sys, `UPDATE project SET wso2_id_counter = $2 WHERE id = $1`, ccmProjectID, internalN-1); err != nil {
				t.Fatalf("rewind counter: %v", err)
			}
			c, err := repo.CreateCase(repository.WithCallerIdentity(context.Background(), scope), ccmRequest("case", ccmProjectID))
			if err != nil {
				t.Fatalf("CreateCase: %v", err)
			}
			if c.InternalID == internalSR.InternalID {
				t.Fatalf("new case got the internal service request's wso2 id %q", c.InternalID)
			}
		})
	}

	t.Run("time card report leaves internal service requests out", func(t *testing.T) {
		report, err := repository.NewProjectStatsRepository(scoped).TimeCardReport(sys, ccmProjectID, internalWorkItemWorkDate, internalWorkItemWorkDate)
		if err != nil {
			t.Fatalf("TimeCardReport: %v", err)
		}
		var caseIDs []string
		for _, c := range report.Cases {
			caseIDs = append(caseIDs, c.CaseID)
		}
		if slices.Contains(caseIDs, internalSR.ID) || !slices.Contains(caseIDs, publicSR.ID) || !slices.Contains(caseIDs, unmarkedCase.ID) {
			t.Fatalf("report cases = %v, want %s and %s and not %s", caseIDs, publicSR.ID, unmarkedCase.ID, internalSR.ID)
		}
	})
}
