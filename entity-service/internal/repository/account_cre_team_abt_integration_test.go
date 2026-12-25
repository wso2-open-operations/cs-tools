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

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// AccountCRETeam routes a case to its account's CRE team only when that team
// is a CRE ABT: a CRE team of another type, like no CRE team, is no ABT (the
// "No ABT assigned" spaces), and the case view's team is classified by name.
// Runs against ENTITY_TEST_DATABASE_URL; every row is this run's own.
func TestAccountCRETeamIntegration_ClassifiesTheTeam(t *testing.T) {
	dsn := os.Getenv("ENTITY_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("ENTITY_TEST_DATABASE_URL is not set; skipping the live-database tests")
	}
	ctx := repository.WithSystemIdentity(context.Background())
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	db := repository.NewScoped(pool)
	run := fmt.Sprintf("%d", time.Now().UnixNano())
	by := "acrt-fixture-" + run + "@test.local"
	exec := func(what, sql string, args ...any) {
		t.Helper()
		if _, err := db.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	// A CRE team is a group and a team row with the same id and name.
	seedTeam := func(tag, typ string) (id, name string) {
		t.Helper()
		name = "ACRT " + tag + " " + run
		if err := db.QueryRow(ctx, `INSERT INTO "group" (id, created_on, updated_on, created_by, updated_by, name)
			VALUES (gen_random_uuid(), now(), now(), $1, $1, $2) RETURNING id::text`, by, name).Scan(&id); err != nil {
			t.Fatalf("seed group %s: %v", tag, err)
		}
		t.Cleanup(func() { _, _ = db.Exec(ctx, `DELETE FROM "group" WHERE id = $1::uuid`, id) })
		exec("seed team "+tag, `INSERT INTO team (id, created_on, updated_on, created_by, updated_by, name, key, type)
			VALUES ($1::uuid, now(), now(), $2, $2, $3, $4, $5)`, id, by, name, "acrt-"+tag+"-"+run, typ)
		t.Cleanup(func() { _, _ = db.Exec(ctx, `DELETE FROM team WHERE id = $1::uuid`, id) })
		return id, name
	}
	seedProject := func(tag string, creTeam any) string {
		t.Helper()
		var account, project string
		if err := db.QueryRow(ctx, `INSERT INTO account (id, created_on, updated_on, created_by, updated_by, name, number, sf_id,
				support_tier, cre_team_id)
			VALUES (gen_random_uuid(), now(), now(), $1, $1, $2, $3, $4, 'ENTERPRISE', $5) RETURNING id::text`,
			by, "ACRT "+tag+" "+run, "ACRT-"+tag+"-"+run, "sf-acrt-"+tag+"-"+run, creTeam).Scan(&account); err != nil {
			t.Fatalf("seed account %s: %v", tag, err)
		}
		t.Cleanup(func() { _, _ = db.Exec(ctx, `DELETE FROM account WHERE id = $1::uuid`, account) })
		if err := db.QueryRow(ctx, `INSERT INTO project (id, created_on, updated_on, created_by, updated_by, key, name, sf_id, account_id)
			VALUES (gen_random_uuid(), now(), now(), $1, $1, $2, $2, $3, $4::uuid) RETURNING id::text`,
			by, "ACRT-"+tag+"-"+run, "sf-acrt-p-"+tag+"-"+run, account).Scan(&project); err != nil {
			t.Fatalf("seed project %s: %v", tag, err)
		}
		t.Cleanup(func() { _, _ = db.Exec(ctx, `DELETE FROM project WHERE id = $1::uuid`, project) })
		return project
	}
	abtID, abtName := seedTeam("abt", "cre-abt")
	otherID, otherName := seedTeam("other", "cre")
	withABT := seedProject("abt", abtID)
	withOther := seedProject("other", otherID)
	withNone := seedProject("none", nil)
	repo := repository.NewCaseRepository(db)

	for _, tc := range []struct {
		name, project, viewTeam string
		wantName                string
		wantKnown               bool
	}{
		{"account's CRE team is an ABT", withABT, "", abtName, true},
		{"account's CRE team is not an ABT", withOther, "", "", true},
		{"account has no CRE team", withNone, "", "", true},
		{"no such project", "00000000-0000-0000-0000-000000000000", "", "", false},
		{"view names an ABT", withNone, abtName, abtName, true},
		{"view names a team that is not an ABT", withABT, otherName, "", true},
		{"view names an unknown team", withABT, "ACRT nobody " + run, "", false},
	} {
		name, known, err := repo.AccountCRETeam(ctx, tc.project, tc.viewTeam)
		if err != nil || name != tc.wantName || known != tc.wantKnown {
			t.Errorf("%s: (%q, %v, %v), want (%q, %v)", tc.name, name, known, err, tc.wantName, tc.wantKnown)
		}
	}
}
