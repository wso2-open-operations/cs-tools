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

import (
	"context"
	"fmt"
	"os"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// TestSalesforceReadUnpaidFiltersIntegration compares the unpaid filters with
// filtering the unfiltered listings in code, page by page. Rows share one
// created_on, so only the id keeps paging stable. Skipped unless
// ENTITY_TEST_DATABASE_URL is set; apply every migration to that database first.
//
//	ENTITY_TEST_DATABASE_URL="postgres:///entity_test" go test -v -run UnpaidFiltersIntegration ./internal/repository/
func TestSalesforceReadUnpaidFiltersIntegration(t *testing.T) {
	dsn := os.Getenv("ENTITY_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("ENTITY_TEST_DATABASE_URL is not set; skipping the live-database test")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)

	const tag = "sf-unpaid-filter-test"
	const stamp = "2026-01-01T00:00:00Z"
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("exec: %v", err)
		}
	}
	cleanup := func() {
		for _, table := range []string{"sf_opportunity_link", "sf_invoice", "sf_opportunity", "project"} {
			exec("DELETE FROM "+table+" WHERE created_by = $1", tag)
		}
	}
	cleanup()
	t.Cleanup(cleanup)

	id := func(kind, n int) string { return fmt.Sprintf("00000000-0000-4000-8%03d-%012d", kind, n) }
	project := id(1, 1)
	exec(`INSERT INTO project (id, created_on, updated_on, created_by, updated_by, key, name)
		VALUES ($1, $3, $3, $2, $2, 'SFUNPAIDTEST', 'Unpaid Filter Test')`, project, tag, stamp)

	// Opportunity n has: 0 no invoices, 1 only paid, 2 only unpaid, 3 paid and
	// unpaid, then repeating.
	const opportunities = 24
	invoices := 0
	for n := range opportunities {
		exec(`INSERT INTO sf_opportunity (id, created_on, updated_on, created_by, updated_by)
			VALUES ($1, $3, $3, $2, $2)`, id(2, n), tag, stamp)
		paid := [][]any{nil, {"2026-02-01", "2026-03-01"}, {nil, nil}, {"2026-02-01", nil}}[n%4]
		for _, p := range paid {
			exec(`INSERT INTO sf_invoice (id, created_on, updated_on, created_by, updated_by, opportunity_id, invoiced_paid_date)
				VALUES ($1, $3, $3, $2, $2, $4, $5)`, id(3, invoices), tag, stamp, id(2, n), p)
			invoices++
		}
		// Two links per opportunity, one with no project.
		exec(`INSERT INTO sf_opportunity_link (id, created_on, updated_on, created_by, updated_by, opportunity_id, project_id)
			VALUES ($1, $3, $3, $2, $2, $4, $5)`, id(4, n), tag, stamp, id(2, n), project)
		exec(`INSERT INTO sf_opportunity_link (id, created_on, updated_on, created_by, updated_by, opportunity_id)
			VALUES ($1, $3, $3, $2, $2, $4)`, id(5, n), tag, stamp, id(2, n))
	}
	// An unpaid invoice with no opportunity, and a link with no opportunity.
	exec(`INSERT INTO sf_invoice (id, created_on, updated_on, created_by, updated_by) VALUES ($1, $3, $3, $2, $2)`,
		id(3, invoices), tag, stamp)
	exec(`INSERT INTO sf_opportunity_link (id, created_on, updated_on, created_by, updated_by, project_id)
		VALUES ($1, $3, $3, $2, $2, $4)`, id(6, 0), tag, stamp, project)

	repo := NewSalesforceReadRepository(pool)

	// readAll pages to the end and checks each page agrees on the total.
	const pageSize = 5
	invoicePages := func(opportunityID string, unpaidOnly bool) []domain.Invoice {
		t.Helper()
		var all []domain.Invoice
		for offset := 0; ; offset += pageSize {
			page, total, err := repo.SearchInvoices(ctx, opportunityID, unpaidOnly, domain.Pagination{Limit: pageSize, Offset: offset})
			if err != nil {
				t.Fatalf("search invoices: %v", err)
			}
			all = append(all, page...)
			if len(page) == 0 || offset+len(page) >= total {
				if len(all) != total {
					t.Fatalf("invoices: read %d rows of total %d", len(all), total)
				}
				return all
			}
		}
	}
	linkPages := func(projectID, opportunityID string, unpaidOnly bool) []domain.ProjectOpportunityLink {
		t.Helper()
		var all []domain.ProjectOpportunityLink
		for offset := 0; ; offset += pageSize {
			page, total, err := repo.SearchProjectOpportunityLinks(ctx, projectID, opportunityID, unpaidOnly, domain.Pagination{Limit: pageSize, Offset: offset})
			if err != nil {
				t.Fatalf("search links: %v", err)
			}
			all = append(all, page...)
			if len(page) == 0 || offset+len(page) >= total {
				if len(all) != total {
					t.Fatalf("links: read %d rows of total %d", len(all), total)
				}
				return all
			}
		}
	}

	unpaidOpps := map[string]bool{}
	var wantInvoices []string
	for _, inv := range invoicePages("", false) {
		if inv.InvoicedPaidDate != nil && *inv.InvoicedPaidDate != "" {
			continue
		}
		wantInvoices = append(wantInvoices, inv.ID)
		if inv.Opportunity != nil {
			unpaidOpps[inv.Opportunity.ID] = true
		}
	}
	var gotInvoices []string
	for _, inv := range invoicePages("", true) {
		gotInvoices = append(gotInvoices, inv.ID)
	}
	if !slices.Equal(gotInvoices, wantInvoices) {
		t.Errorf("unpaid invoices = %v, want %v", gotInvoices, wantInvoices)
	}

	linkIDs := func(links []domain.ProjectOpportunityLink, onlyUnpaid bool) []string {
		var out []string
		for _, l := range links {
			if onlyUnpaid && (l.Opportunity == nil || !unpaidOpps[l.Opportunity.ID]) {
				continue
			}
			out = append(out, l.ID)
		}
		return out
	}
	// Each combination with the other filters.
	for _, f := range []struct{ name, projectID, opportunityID string }{
		{"no other filter", "", ""},
		{"project", project, ""},
		{"opportunity with unpaid", "", id(2, 3)},
		{"opportunity all paid", "", id(2, 1)},
		{"project and opportunity", project, id(2, 2)},
		{"opportunity without invoices", project, id(2, 0)},
	} {
		got := linkIDs(linkPages(f.projectID, f.opportunityID, true), false)
		want := linkIDs(linkPages(f.projectID, f.opportunityID, false), true)
		if !slices.Equal(got, want) {
			t.Errorf("%s: links = %v, want %v", f.name, got, want)
		}
	}
	// Invoices of one opportunity, filtered.
	for n, want := range []int{0, 0, 2, 1} {
		if got := len(invoicePages(id(2, n), true)); got != want {
			t.Errorf("opportunity %d: %d unpaid invoices, want %d", n, got, want)
		}
	}
	// The seeded share must be there, so an empty comparison cannot pass.
	if len(wantInvoices) < 19 || len(linkIDs(linkPages(project, "", true), false)) < opportunities/2 {
		t.Errorf("seeded unpaid rows missing: %d invoices", len(wantInvoices))
	}
}
