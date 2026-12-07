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
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

// The price must come from the same product line the onboarding window follows,
// ignore unpriced lines, and be parameterised on the project.
func TestOnboardingPackagePriceSQL_Guards(t *testing.T) {
	for _, want := range []string{
		"op.product_name = 'WSO2 Onboarding Services'",
		"k.project_id = $1::uuid",
		"op.total_price IS NOT NULL",
		// end date orders ended lines only, so live lines tie-break on op.id like the derivation
		"CASE WHEN op.service_end_date >= CURRENT_DATE THEN NULL ELSE op.service_end_date END DESC NULLS LAST",
		"LIMIT 1",
	} {
		if !strings.Contains(onboardingPackagePriceQuery, want) {
			t.Errorf("price SQL lacks %q", want)
		}
	}
}

func TestReadOnboardingPackagePrice_NoRowIsNil(t *testing.T) {
	q := &priceRowQuerier{err: pgx.ErrNoRows}
	price, err := readOnboardingPackagePrice(context.Background(), q, "p1")
	if err != nil {
		t.Fatalf("no row must not be an error, got %v", err)
	}
	if price != nil {
		t.Fatalf("no row must read as nil, got %v", *price)
	}
}

// priceRowQuerier answers every QueryRow with one fixed error, so the helper's
// handling of "no priced onboarding line" runs without a database.
type priceRowQuerier struct {
	recordingQuerier
	err error
}

func (q *priceRowQuerier) QueryRow(context.Context, string, ...any) pgx.Row {
	return priceErrRow{q.err}
}

type priceErrRow struct{ err error }

func (r priceErrRow) Scan(...any) error { return r.err }

// TestReadOnboardingPackagePrice_Postgres runs the real query against a Postgres
// named by ENTITY_SERVICE_TEST_PG_DSN, in temporary tables inside a rolled-back
// transaction. Skipped when the variable is unset.
func TestReadOnboardingPackagePrice_Postgres(t *testing.T) {
	dsn := os.Getenv("ENTITY_SERVICE_TEST_PG_DSN")
	if dsn == "" {
		t.Skip("ENTITY_SERVICE_TEST_PG_DSN not set")
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	for _, stmt := range []string{
		`CREATE TEMP TABLE sf_opportunity_link (opportunity_id uuid, project_id uuid)`,
		`CREATE TEMP TABLE sf_opportunity_product (id uuid DEFAULT gen_random_uuid(), opportunity_id uuid,
			product_name text, total_price numeric, service_start_date date, service_end_date date)`,
	} {
		if _, err := tx.Exec(ctx, stmt); err != nil {
			t.Fatalf("setup: %v", err)
		}
	}

	type line struct {
		product    string
		price      *float64
		start, end string // offsets from today
	}
	f := func(v float64) *float64 { return &v }
	projects := map[string][]line{
		// only one line
		"10000000-0000-0000-0000-000000000001": {{onboardingProductName, f(5000), "-30 days", "+60 days"}},
		// two live lines: the earliest start wins, as in the derivation
		"10000000-0000-0000-0000-000000000002": {
			{onboardingProductName, f(7000), "-10 days", "+90 days"},
			{onboardingProductName, f(9000), "-60 days", "+30 days"},
		},
		// a live line beats an ended one even though the ended one started earlier
		"10000000-0000-0000-0000-000000000003": {
			{onboardingProductName, f(1000), "-400 days", "-100 days"},
			{onboardingProductName, f(2000), "-5 days", "+200 days"},
		},
		// only ended lines: the one that ended last
		"10000000-0000-0000-0000-000000000004": {
			{onboardingProductName, f(3000), "-400 days", "-300 days"},
			{onboardingProductName, f(4000), "-200 days", "-100 days"},
		},
		// an unpriced live line is ignored in favour of a priced one
		"10000000-0000-0000-0000-000000000005": {
			{onboardingProductName, nil, "-10 days", "+90 days"},
			{onboardingProductName, f(6000), "-400 days", "-100 days"},
		},
		// another product is not the onboarding package
		"10000000-0000-0000-0000-000000000006": {{"Something Else", f(8000), "-30 days", "+60 days"}},
		// an unpriced line only
		"10000000-0000-0000-0000-000000000007": {{onboardingProductName, nil, "-30 days", "+60 days"}},
		// no line at all
		"10000000-0000-0000-0000-000000000008": nil,
	}
	want := map[string]*float64{
		"10000000-0000-0000-0000-000000000001": f(5000),
		"10000000-0000-0000-0000-000000000002": f(9000),
		"10000000-0000-0000-0000-000000000003": f(2000),
		"10000000-0000-0000-0000-000000000004": f(4000),
		"10000000-0000-0000-0000-000000000005": f(6000),
		"10000000-0000-0000-0000-000000000006": nil,
		"10000000-0000-0000-0000-000000000007": nil,
		"10000000-0000-0000-0000-000000000008": nil,
	}
	opp := 0
	for project, lines := range projects {
		for _, l := range lines {
			opp++
			oppID := fmt.Sprintf("20000000-0000-0000-0000-%012d", opp)
			if _, err := tx.Exec(ctx, `INSERT INTO sf_opportunity_link VALUES ($1, $2)`, oppID, project); err != nil {
				t.Fatal(err)
			}
			if _, err := tx.Exec(ctx, `INSERT INTO sf_opportunity_product (opportunity_id, product_name, total_price, service_start_date, service_end_date)
				VALUES ($1, $2, $3, CURRENT_DATE + $4::interval, CURRENT_DATE + $5::interval)`,
				oppID, l.product, l.price, l.start, l.end); err != nil {
				t.Fatal(err)
			}
		}
	}

	for project, w := range want {
		got, err := readOnboardingPackagePrice(ctx, tx, project)
		if err != nil {
			t.Fatalf("project %s: %v", project, err)
		}
		switch {
		case w == nil && got != nil:
			t.Errorf("project %s = %v, want nil", project, *got)
		case w != nil && got == nil:
			t.Errorf("project %s = nil, want %v", project, *w)
		case w != nil && *got != *w:
			t.Errorf("project %s = %v, want %v", project, *got, *w)
		}
	}
}
