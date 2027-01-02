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

// The case search's state filter, the time card search and the global case
// search each pick their rows in a form chosen for speed. These pin what they
// return (ids, order, total, page boundaries) for an internal viewer, a customer
// and staff using the customer portal, as a role row-level security applies to.
//
//	CASE_STATS_TEST_DSN=postgres://... go test ./internal/repository/ -run SearchPageFirstIntegration

package repository_test

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

const (
	spfAccount = "5f000000-0000-0000-0000-0000000000a1"
	spfContact = "5f000000-0000-0000-0000-0000000000c1"
	spfMine    = "5f000000-0000-0000-0000-0000000000b1" // the customer's project
	spfOther   = "5f000000-0000-0000-0000-0000000000b2"
	spfUser    = "5f000000-0000-0000-0000-0000000000d1"
	spfEmail   = "jane.doe.spf@example.com"
)

func spfItem(n int) string { return fmt.Sprintf("5f000000-0000-0000-0001-%012d", n) }
func spfCard(n int) string { return fmt.Sprintf("5f000000-0000-0000-0002-%012d", n) }

var (
	spfInternal = repository.SearchScope{Unrestricted: true}
	spfStaff    = repository.SearchScope{Unrestricted: true, ViaCustomerPortal: true}
	spfCustomer = repository.SearchScope{ViewerEmail: spfEmail, ProjectIDs: []string{spfMine}}
)

// spfItems: every item has the same updated_on, so the id alone orders them. ext
// is the extension table that holds the item's row, "" for none.
var spfItems = []struct {
	typ, ext, state string
	other, internal bool
}{
	1:  {typ: "CASE", ext: "case", state: "OPEN"},
	2:  {typ: "CASE", ext: "case", state: "CLOSED"},
	3:  {typ: "CASE", ext: "case"}, // NULL state
	4:  {typ: "CASE"},              // no extension row
	5:  {typ: "CASE", ext: "engagement", state: "OPEN"},
	6:  {typ: "CASE", ext: "engagement", state: "CLOSED"},
	7:  {typ: "ENGAGEMENT", ext: "engagement", state: "CLOSED"},
	8:  {typ: "SERVICE_REQUEST", ext: "service_request", state: "OPEN"},
	9:  {typ: "SECURITY_REPORT_ANALYSIS", ext: "security_report_analysis", state: "CLOSED"},
	10: {typ: "ANNOUNCEMENT", ext: "announcement", state: "CLOSE"},
	11: {typ: "CASE", ext: "case", state: "OPEN", other: true},
	12: {typ: "CASE", ext: "case", state: "OPEN", internal: true},
}

func seedSearchPageFirst(t *testing.T) *repository.Scoped {
	t.Helper()
	pool := caseStatsPool(t)
	ctx := repository.WithSystemIdentity(context.Background())
	db := repository.NewScoped(pool)
	exec := func(sql string, args ...any) error { _, err := db.Exec(ctx, sql, args...); return err }
	cleanup := func() {
		_ = exec(`DELETE FROM work_item WHERE project_id IN ($1, $2)`, spfMine, spfOther)
		_ = exec(`DELETE FROM project_contact WHERE project_id = $1`, spfMine)
		_ = exec(`DELETE FROM project WHERE id IN ($1, $2)`, spfMine, spfOther)
		_ = exec(`DELETE FROM account_contact WHERE id = $1`, spfContact)
		_ = exec(`DELETE FROM account WHERE id = $1`, spfAccount)
		_ = exec(`DELETE FROM "user" WHERE id = $1`, spfUser)
		dropLinkedContactUser(exec, spfContact)
	}
	cleanup()
	t.Cleanup(cleanup)
	must := func(sql string, args ...any) {
		t.Helper()
		if err := exec(sql, args...); err != nil {
			t.Fatalf("seed (%.70s): %v", sql, err)
		}
	}

	now := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	must(`INSERT INTO account (id, created_on, updated_on, created_by, updated_by, name, number, sf_id)
	      VALUES ($1, $2, $2, 'test', 'test', 'SPF Account', 'SPF-ACC', 'sf-spf-acc')`, spfAccount, now)
	seedLinkedContact(t, exec, spfContact, spfAccount, spfEmail, now)
	for i, id := range []string{spfMine, spfOther} {
		must(`INSERT INTO project (id, created_on, updated_on, created_by, updated_by, key, name, sf_id, account_id)
		      VALUES ($1, $2, $2, 'test', 'test', $3, $3, $3, $4)`, id, now, fmt.Sprintf("SPF%d", i), spfAccount)
	}
	must(`INSERT INTO project_contact (id, created_on, updated_on, created_by, updated_by, email, account_contact_id, project_id, state)
	      VALUES (gen_random_uuid(), $1, $1, 'test', 'test', $2, $3, $4, 'REGISTERED')`, now, spfEmail, spfContact, spfMine)
	// A customer sees announcements only through a project group.
	must(`INSERT INTO project_contact_group (id, created_on, updated_on, created_by, updated_by, project_group_id, project_contact_id)
	      SELECT gen_random_uuid(), $1, $1, 'test', 'test', pg.id, pc.id FROM project_group pg, project_contact pc
	      WHERE pg."group" = 'Full Access' AND pc.project_id = $2`, now, spfMine)
	must(`INSERT INTO "user" (id, created_on, updated_on, user_name, name, email) VALUES ($1, $2, $2, 'spf-john', 'John Doe', 'john.doe.spf@example.com')`, spfUser, now)

	for n, it := range spfItems {
		if it.typ == "" {
			continue
		}
		project := spfMine
		if it.other {
			project = spfOther
		}
		must(`INSERT INTO work_item (id, created_on, updated_on, created_by, updated_by, number, wso2_id, subject, description, type, project_id, is_internal)
		      VALUES ($1, $2, $2, 'test', 'test', $3, $3, $4, $5, $6::work_item_type_enum, $7, $8)`,
			spfItem(n), now, fmt.Sprintf("SPF-%d", n), fmt.Sprintf("Subject %d", n%3), fmt.Sprintf("spfphrase description %d", n), it.typ, project, it.internal)
		if it.ext != "" {
			must(fmt.Sprintf(`INSERT INTO "%s" (id, state) VALUES ($1, NULLIF($2, '')::%s_state_enum)`, it.ext, it.ext), spfItem(n), it.state)
		}
	}
	return db
}

func spfIDs(ns ...int) []string {
	out := make([]string, len(ns))
	for i, n := range ns {
		out[i] = spfItem(n)
	}
	return out
}

func TestSearchPageFirstIntegration_StateFilter(t *testing.T) {
	repo := repository.NewCaseRepository(seedSearchPageFirst(t))
	open, closed := []domain.CaseState{"open"}, []domain.CaseState{"closed"}

	for _, tc := range []struct {
		name   string
		parsed domain.ParsedCaseFilters
		// want is what the customer sees; an internal viewer also sees hidden.
		want, hidden []int
	}{
		{"case open: not the engagement row's state", domain.ParsedCaseFilters{Types: []string{"case"}, States: open}, []int{1}, []int{11, 12}},
		{"case not closed: rows with no state are kept", domain.ParsedCaseFilters{Types: []string{"case"}, ExcludeStates: closed}, []int{1, 3, 4, 5, 6}, []int{11, 12}},
		{"two types: a case's engagement row counts", domain.ParsedCaseFilters{Types: []string{"case", "engagement"}, States: closed}, []int{2, 6, 7}, nil},
		{"two types, not closed", domain.ParsedCaseFilters{Types: []string{"case", "engagement"}, ExcludeStates: closed}, []int{1, 3, 4, 5}, []int{11, 12}},
		{"no types open", domain.ParsedCaseFilters{States: open}, []int{1, 5, 8}, []int{11, 12}},
		{"closed announcement", domain.ParsedCaseFilters{Types: []string{"announcement"}, States: closed}, []int{10}, nil},
		{"announcement not closed", domain.ParsedCaseFilters{Types: []string{"announcement"}, ExcludeStates: closed}, nil, nil},
		{"unknown state", domain.ParsedCaseFilters{States: []domain.CaseState{"nonsense"}}, nil, nil},
		{"anyOf: a type with no state of its own adds nothing", domain.ParsedCaseFilters{OrGroups: []domain.CaseFilterGroup{
			{Types: []string{"incident", "announcement"}, States: open}, {Types: []string{"engagement"}, States: closed}}}, []int{7}, nil},
	} {
		for _, v := range []struct {
			name  string
			scope repository.SearchScope
			want  []int
		}{
			{"customer", spfCustomer, tc.want},
			{"internal", spfInternal, append(append([]int{}, tc.want...), tc.hidden...)},
		} {
			t.Run(tc.name+"/"+v.name, func(t *testing.T) {
				parsed := tc.parsed
				parsed.ProjectIDs = []string{spfMine, spfOther}
				var got []string
				// Two rows a page, and one page past the end.
				for offset := 0; offset <= len(v.want)+2; offset += 2 {
					rows, total, err := repo.SearchCases(context.Background(), domain.SearchCasesRequest{
						Parsed:     parsed,
						SortBy:     domain.CaseSort{Field: domain.CaseSortFieldUpdatedOn, Order: domain.CaseSortOrderDesc},
						Pagination: domain.Pagination{Limit: 2, Offset: offset},
					}, v.scope)
					if err != nil {
						t.Fatal(err)
					}
					if total != len(v.want) {
						t.Errorf("offset %d: total = %d, want %d", offset, total, len(v.want))
					}
					for _, r := range rows {
						got = append(got, r.ID)
					}
				}
				if want := spfIDs(v.want...); strings.Join(got, ",") != strings.Join(want, ",") {
					t.Errorf("ids = %v, want %v", got, want)
				}
			})
		}
	}
}

func TestSearchPageFirstIntegration_TimeCards(t *testing.T) {
	db := seedSearchPageFirst(t)
	sys := repository.WithSystemIdentity(context.Background())
	// card n: item, work date ("" for none). Cards 2 to 4 tie on the date.
	for n, c := range []struct {
		item int
		date string
	}{1: {1, "2026-03-02"}, 2: {1, "2026-03-05"}, 3: {2, "2026-03-05"}, 4: {8, "2026-03-05"}, 5: {1, "2026-04-01"}, 6: {1, ""}, 7: {11, "2026-03-05"}, 8: {12, "2026-03-06"}} {
		if c.item == 0 {
			continue
		}
		if _, err := db.Exec(sys, `INSERT INTO time_card (id, created_on, updated_on, created_by, updated_by, case_id, user_id, work_date, state)
			VALUES ($1, now(), '2026-03-01Z', 'test', 'test', $2, $3, NULLIF($4, '')::text::date, 'SUBMITTED')`, spfCard(n), spfItem(c.item), spfUser, c.date); err != nil {
			t.Fatalf("seed card %d: %v", n, err)
		}
	}
	repo := repository.NewTimeCardRepository(db)
	user, start, end := spfUser, "2026-03-01", "2026-03-31"
	march := &domain.SearchTimeCardsFilters{UserID: &user, StartDate: &start, EndDate: &end}
	byDate := domain.TimeCardSort{Field: domain.TimeCardSortFieldWorkDate, Order: domain.TimeCardSortOrderAsc}

	for _, tc := range []struct {
		name    string
		scope   repository.SearchScope
		filters *domain.SearchTimeCardsFilters
		sort    domain.TimeCardSort
		want    []int
	}{
		{"internal, oldest first", spfInternal, march, byDate, []int{1, 2, 3, 4, 7, 8}},
		{"internal, newest first", spfInternal, march, domain.TimeCardSort{Field: domain.TimeCardSortFieldWorkDate, Order: domain.TimeCardSortOrderDesc}, []int{8, 2, 3, 4, 7, 1}},
		{"internal, all tied on updatedOn, no date range", spfInternal, &domain.SearchTimeCardsFilters{UserID: &user}, domain.TimeCardSort{}, []int{1, 2, 3, 4, 5, 6, 7, 8}},
		{"customer", spfCustomer, march, byDate, []int{1, 2, 3, 4}},
		// The card of an internal item stays hidden although staff may read the card itself.
		{"staff in the customer portal", spfStaff, march, byDate, []int{1, 2, 3, 4, 7}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := repository.WithCallerIdentity(context.Background(), tc.scope)
			var got []string
			for offset := 0; offset <= len(tc.want)+2; offset += 2 {
				rows, total, err := repo.SearchTimeCards(ctx, domain.SearchTimeCardsRequest{
					Filters: tc.filters, SortBy: tc.sort, Pagination: domain.Pagination{Limit: 2, Offset: offset}}, "")
				if err != nil {
					t.Fatal(err)
				}
				if total != len(tc.want) {
					t.Errorf("offset %d: total = %d, want %d", offset, total, len(tc.want))
				}
				for _, r := range rows {
					if r.User == nil || r.User.Name != "John Doe" || r.Case == nil || r.Case.Number == "" {
						t.Errorf("card %s lacks its display columns: %+v", r.ID, r)
					}
					got = append(got, r.ID)
				}
			}
			want := make([]string, len(tc.want))
			for i, n := range tc.want {
				want[i] = spfCard(n)
			}
			if strings.Join(got, ",") != strings.Join(want, ",") {
				t.Errorf("ids = %v, want %v", got, want)
			}
		})
	}
}

func TestSearchPageFirstIntegration_GlobalSearch(t *testing.T) {
	repo := repository.NewGlobalSearchRepository(seedSearchPageFirst(t))
	mine := []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
	for _, tc := range []struct {
		name   string
		scope  repository.SearchScope
		phrase string
		sort   repository.SearchSortField
		want   []int
	}{
		{"customer, no phrase", spfCustomer, "", repository.SearchSortUpdatedOn, mine},
		{"customer, phrase only in the description", spfCustomer, "spfphrase", repository.SearchSortUpdatedOn, mine},
		// Subject is "Subject n%3", so names tie in threes.
		{"customer, by name", spfCustomer, "", repository.SearchSortName, []int{3, 6, 9, 1, 4, 7, 10, 2, 5, 8}},
		{"internal, phrase", spfInternal, "spfphrase", repository.SearchSortUpdatedOn, append(append([]int{}, mine...), 11, 12)},
		{"no match", spfCustomer, "no such phrase", repository.SearchSortUpdatedOn, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			for offset := 0; offset <= len(tc.want)+4; offset += 4 {
				rows, total, err := repo.SearchCases(context.Background(), tc.scope, tc.phrase, tc.sort, tc.sort != repository.SearchSortName,
					domain.Pagination{Limit: 4, Offset: offset})
				if err != nil {
					t.Fatal(err)
				}
				if total != len(tc.want) {
					t.Errorf("offset %d: total = %d, want %d", offset, total, len(tc.want))
				}
				for _, r := range rows {
					if r.Description == nil || !strings.HasPrefix(*r.Description, "spfphrase description ") {
						t.Errorf("%s: description = %v", r.ID, r.Description)
					}
					got = append(got, r.ID)
				}
			}
			if want := spfIDs(tc.want...); strings.Join(got, ",") != strings.Join(want, ",") {
				t.Errorf("ids = %v, want %v", got, want)
			}
		})
	}
}

// TestSearchPageFirstIntegration_UserEmails: the emails filter matches the exact
// address, not another user's address that differs only in case.
func TestSearchPageFirstIntegration_UserEmails(t *testing.T) {
	pool := caseStatsPool(t)
	ctx := repository.WithSystemIdentity(context.Background())
	ids := []string{"5f000000-0000-0000-0003-000000000001", "5f000000-0000-0000-0003-000000000002", "5f000000-0000-0000-0003-000000000003"}
	cleanup := func() { _, _ = pool.Exec(ctx, `DELETE FROM "user" WHERE id = ANY($1::uuid[])`, ids) }
	cleanup()
	t.Cleanup(cleanup)
	for i, email := range []string{"Jane.Doe.Case@example.com", "jane.doe.case@example.com", "john.doe.case@example.com"} {
		if _, err := pool.Exec(ctx, `INSERT INTO "user" (id, created_on, updated_on, user_name, name, email) VALUES ($1, now(), now(), $2, $2, $3)`,
			ids[i], fmt.Sprintf("spf-email-%d", i), email); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	repo := repository.NewUserRepository(pool)
	for _, tc := range []struct {
		emails []string
		want   map[string]bool
	}{
		{[]string{"Jane.Doe.Case@example.com"}, map[string]bool{ids[0]: true}},
		{[]string{"jane.doe.case@example.com", "john.doe.case@example.com"}, map[string]bool{ids[1]: true, ids[2]: true}},
		{[]string{"JANE.DOE.CASE@example.com"}, map[string]bool{}},
		{[]string{"nobody.case@example.com"}, map[string]bool{}},
	} {
		users, total, err := repo.SearchUsers(ctx, domain.SearchUsersRequest{
			Filters: domain.SearchUsersFilters{Emails: tc.emails}, Pagination: domain.Pagination{Limit: 10}})
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]bool{}
		for _, u := range users {
			got[u.ID] = true
		}
		if total != len(tc.want) || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%v: total %d, ids %v, want %v", tc.emails, total, got, tc.want)
		}
	}
}
