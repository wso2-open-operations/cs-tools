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

package repository_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// wso2CloudMAUTestPool gives a fresh schema with migrations 0323 and 0391 applied twice (they must be re-runnable).
// Uses the WSO2 Cloud request tests' DSN.
func wso2CloudMAUTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("WSO2_CLOUD_REQUEST_TEST_DSN")
	if dsn == "" {
		t.Skip("WSO2_CLOUD_REQUEST_TEST_DSN not set")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(admin.Close)
	schema := fmt.Sprintf("wcmau_test_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatalf("create schema: %v", err)
	}
	t.Cleanup(func() { _, _ = admin.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") })

	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse dsn: %v", err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("connect to schema: %v", err)
	}
	t.Cleanup(pool.Close)

	var migration []byte
	for _, name := range []string{"0323_wso2_cloud_org_mau.sql", "0391_wso2_cloud_mau_month_complete.sql"} {
		b, err := os.ReadFile("../../migrations/" + name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		migration = append(append(migration, b...), '\n')
	}
	for i := 0; i < 2; i++ {
		if _, err := pool.Exec(ctx, string(migration)); err != nil {
			t.Fatalf("apply 0323 and 0391 (pass %d): %v", i+1, err)
		}
	}
	return pool
}

func TestWSO2CloudMAURepository(t *testing.T) {
	pool := wso2CloudMAUTestPool(t)
	repo := repository.NewWSO2CloudMAURepository(pool)
	ctx := context.Background()
	oct := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	nov := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	dec := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	at := func(m time.Time, day int) time.Time { return m.AddDate(0, 0, day-1).Add(2 * time.Hour) }

	record := func(ctx context.Context, month, computedAt time.Time, items []domain.WSO2CloudOrgMAUCount) int {
		t.Helper()
		n, err := repo.Record(ctx, month, computedAt, items, true)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}

	// October: acme active. November: only another org, so acme's November reads 0. December: acme again.
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	record(ctx, oct, at(oct, 31), []domain.WSO2CloudOrgMAUCount{{OrgID: "acme", ActiveUsers: 7}})
	record(ctx, nov, at(nov, 30), []domain.WSO2CloudOrgMAUCount{{OrgID: "globex", ActiveUsers: 3}})
	record(ctx, dec, at(dec, 5), []domain.WSO2CloudOrgMAUCount{{OrgID: "acme", ActiveUsers: 4}})

	// A later run of December grows the count; an older run finishing late never lowers it.
	record(ctx, dec, at(dec, 8), []domain.WSO2CloudOrgMAUCount{{OrgID: "acme", ActiveUsers: 9}})
	record(ctx, dec, at(dec, 6), []domain.WSO2CloudOrgMAUCount{{OrgID: "acme", ActiveUsers: 5}})

	// A batch older than the month's latest computation writes nothing, even for an org the newer one left out:
	// November was computed on the 30th with only globex, so acme's November must stay 0 when a batch from the 20th
	// lists acme. A batch of the same computation (same computedAt) still writes.
	if n := record(ctx, nov, at(nov, 20), []domain.WSO2CloudOrgMAUCount{{OrgID: "acme", ActiveUsers: 5}}); n != 0 {
		t.Fatalf("stale batch wrote %d counts, want 0", n)
	}
	if n := record(ctx, nov, at(nov, 30), []domain.WSO2CloudOrgMAUCount{{OrgID: "initech", ActiveUsers: 2}}); n != 1 {
		t.Fatalf("second batch of the same computation wrote %d counts, want 1", n)
	}

	got, err := repo.OrgMonths(ctx, "acme", 12)
	must(err)
	want := []struct {
		month string
		users int
	}{{"2026-12", 9}, {"2026-11", 0}, {"2026-10", 7}}
	if len(got) != len(want) {
		t.Fatalf("months = %+v", got)
	}
	for i, w := range want {
		if got[i].Month != w.month || got[i].ActiveUsers != w.users {
			t.Fatalf("month %d = %+v, want %s %d", i, got[i], w.month, w.users)
		}
	}
	if !got[0].ComputedAt.Equal(at(dec, 8)) {
		t.Fatalf("December computedAt = %v, want the latest run", got[0].ComputedAt)
	}
	if !got[1].ComputedAt.Equal(at(nov, 30)) {
		t.Fatalf("November computedAt = %v, want the month's run", got[1].ComputedAt)
	}

	// months limits to the latest computed months.
	got, err = repo.OrgMonths(ctx, "acme", 2)
	must(err)
	if len(got) != 2 || got[1].Month != "2026-11" {
		t.Fatalf("2 months = %+v", got)
	}

	// An org never seen gets the computed months as zeros.
	got, err = repo.OrgMonths(ctx, "initech", 12)
	must(err)
	if len(got) != 3 || got[0].ActiveUsers != 0 {
		t.Fatalf("unknown org = %+v", got)
	}

	// A month is read only once its computation's final batch arrives. September's first batch alone leaves it
	// unknown (not 0) for every org; the final batch completes it.
	sep := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	if _, err := repo.Record(ctx, sep, at(sep, 30), []domain.WSO2CloudOrgMAUCount{{OrgID: "globex", ActiveUsers: 1}}, false); err != nil {
		t.Fatal(err)
	}
	got, err = repo.OrgMonths(ctx, "acme", 12)
	must(err)
	if len(got) != 3 {
		t.Fatalf("a month with no final batch was read: %+v", got)
	}
	if _, err := repo.Record(ctx, sep, at(sep, 30), []domain.WSO2CloudOrgMAUCount{{OrgID: "acme", ActiveUsers: 2}}, true); err != nil {
		t.Fatal(err)
	}
	got, err = repo.OrgMonths(ctx, "acme", 12)
	must(err)
	if len(got) != 4 || got[3].Month != "2026-09" || got[3].ActiveUsers != 2 {
		t.Fatalf("after the final batch = %+v", got)
	}
	// A later computation part way through keeps a complete month read, with the counts it has written so far.
	if _, err := repo.Record(ctx, dec, at(dec, 9), []domain.WSO2CloudOrgMAUCount{{OrgID: "acme", ActiveUsers: 10}}, false); err != nil {
		t.Fatal(err)
	}
	got, err = repo.OrgMonths(ctx, "acme", 1)
	must(err)
	if len(got) != 1 || got[0].Month != "2026-12" || got[0].ActiveUsers != 10 {
		t.Fatalf("December while a later run is part way = %+v", got)
	}

	// A newer computation that leaves an org out zeroes it once its final batch arrives: November was computed with
	// globex at 3; a later computation lists only initech, so globex's November reads 0 after it, not 3. Its first
	// (not final) batch keeps the old count, since the computation is not whole yet.
	novAgain := at(nov, 30).Add(48 * time.Hour)
	if _, err := repo.Record(ctx, nov, novAgain, []domain.WSO2CloudOrgMAUCount{{OrgID: "initech", ActiveUsers: 2}}, false); err != nil {
		t.Fatal(err)
	}
	got, err = repo.OrgMonths(ctx, "globex", 12)
	must(err)
	if got[1].Month != "2026-11" || got[1].ActiveUsers != 3 {
		t.Fatalf("globex's November part way through a newer computation = %+v", got[1])
	}
	if _, err := repo.Record(ctx, nov, novAgain, nil, true); err != nil {
		t.Fatal(err)
	}
	got, err = repo.OrgMonths(ctx, "globex", 12)
	must(err)
	if got[1].Month != "2026-11" || got[1].ActiveUsers != 0 || !got[1].ComputedAt.Equal(novAgain) {
		t.Fatalf("globex's November after a newer computation left it out = %+v", got[1])
	}
	got, err = repo.OrgMonths(ctx, "initech", 12)
	must(err)
	if got[1].Month != "2026-11" || got[1].ActiveUsers != 2 {
		t.Fatalf("initech's November, written by the newer computation's first batch = %+v", got[1])
	}
	// Only that month: October's counts are older than the November computation and stay.
	got, err = repo.OrgMonths(ctx, "acme", 12)
	must(err)
	if got[2].Month != "2026-10" || got[2].ActiveUsers != 7 {
		t.Fatalf("acme's October after a November computation = %+v", got[2])
	}

	// The checks refuse what the service would never send.
	if _, err := pool.Exec(ctx, `INSERT INTO wso2_cloud_org_mau VALUES ('ACME', '2026-09-01', 1, now())`); err == nil {
		t.Fatal("an upper-case org id was stored")
	}
	if _, err := pool.Exec(ctx, `INSERT INTO wso2_cloud_org_mau VALUES ('acme', '2026-09-02', 1, now())`); err == nil {
		t.Fatal("a month not on its first day was stored")
	}
	if _, err := pool.Exec(ctx, `INSERT INTO wso2_cloud_org_mau VALUES ('acme', '2026-09-01', -1, now())`); err == nil {
		t.Fatal("a negative count was stored")
	}
}
