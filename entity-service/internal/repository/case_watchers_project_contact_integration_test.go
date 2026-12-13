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
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// fetchCaseWatchers marks a watcher who is a REGISTERED, INVITED or RE-INVITED
// contact of the case's project, whatever the user type: the case emails send such a person the
// customer-portal link. Skipped unless ENTITY_TEST_DATABASE_URL is set.
func TestFetchCaseWatchers_MarksProjectContacts(t *testing.T) {
	dsn := os.Getenv("ENTITY_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("ENTITY_TEST_DATABASE_URL is not set; skipping the live-database tests")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)

	const (
		accountID = "5fb00000-0000-4000-8000-000000000001"
		projectID = "5fb00000-0000-4000-8000-000000000002"
		caseID    = "5fb00000-0000-4000-8000-000000000003"
	)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%.70s: %v", sql, err)
		}
	}
	clean := func() {
		_, _ = pool.Exec(ctx, `DELETE FROM work_item_watcher WHERE work_item_id = $1`, caseID)
		_, _ = pool.Exec(ctx, `DELETE FROM work_item WHERE id = $1`, caseID)
		_, _ = pool.Exec(ctx, `DELETE FROM project_contact WHERE project_id = $1`, projectID)
		_, _ = pool.Exec(ctx, `DELETE FROM account_contact WHERE account_id = $1`, accountID)
		_, _ = pool.Exec(ctx, `DELETE FROM project WHERE id = $1`, projectID)
		_, _ = pool.Exec(ctx, `DELETE FROM account WHERE id = $1`, accountID)
		_, _ = pool.Exec(ctx, `DELETE FROM "user" WHERE user_name LIKE 'pcw-%'`)
	}
	clean()
	t.Cleanup(clean)

	exec(`INSERT INTO account (id, created_on, updated_on, created_by, updated_by, name, number, sf_id)
		VALUES ($1, now(), now(), 't', 't', 'PCW account', 'PCW-ACC', 'PCW-SF-ACC')`, accountID)
	exec(`INSERT INTO project (id, created_on, updated_on, created_by, updated_by, key, sf_id, name, account_id)
		VALUES ($1, now(), now(), 't', 't', 'PCWPROJ', 'PCW-SF-PROJ', 'PCW project', $2)`, projectID, accountID)
	exec(`INSERT INTO work_item (id, created_on, updated_on, created_by, updated_by, number, wso2_id, subject, type, project_id)
		VALUES ($1, now(), now(), 't', 't', 'PCW-1', 'PCW-WSO2-1', 'subject', 'CASE', $2)`, caseID, projectID)

	// name -> user type, contact state ("" = not a contact).
	for _, u := range []struct{ name, userType, contactState string }{
		{"customer", "EXTERNAL", "REGISTERED"},
		{"internal-contact", "INTERNAL", "REGISTERED"},
		{"invited-internal", "INTERNAL", "INVITED"},
		{"invited-external", "EXTERNAL", "INVITED"},
		{"reinvited-external", "EXTERNAL", "RE-INVITED"},
		{"deactivated-internal", "INTERNAL", "DEACTIVATED"},
		{"nostate-external", "EXTERNAL", "NULL"},
		{"nostate-internal", "INTERNAL", "NULL"},
		{"staff", "INTERNAL", ""},
	} {
		userName := "pcw-" + u.name
		exec(`INSERT INTO "user" (id, created_on, updated_on, user_name, email, is_active)
			VALUES (md5($1)::uuid, now(), now(), $1, $1 || '@test.local', true)`, userName)
		// An AFTER INSERT trigger recomputes user_type from roles, so set it afterwards.
		exec(`UPDATE "user" SET user_type = $2::user_type_enum WHERE user_name = $1`, userName, u.userType)
		exec(`INSERT INTO work_item_watcher (id, work_item_id, user_id) VALUES (gen_random_uuid(), $1, md5($2)::uuid)`, caseID, userName)
		if u.contactState == "" {
			continue
		}
		exec(`INSERT INTO account_contact (id, created_on, updated_on, created_by, updated_by, user_name, account_id)
			VALUES (md5('ac-' || $1)::uuid, now(), now(), 't', 't', $1, $2)`, userName, accountID)
		exec(`INSERT INTO project_contact (id, created_on, updated_on, created_by, updated_by, email, account_contact_id, project_id, state)
			VALUES (gen_random_uuid(), now(), now(), 't', 't', $1 || '@test.local', md5('ac-' || $1)::uuid, $2, NULLIF($3, 'NULL')::project_contact_state_enum)`,
			userName, projectID, u.contactState)
	}

	watchers, err := fetchCaseWatchers(ctx, pool, caseID)
	if err != nil {
		t.Fatalf("fetchCaseWatchers: %v", err)
	}
	got := map[string]bool{}
	for _, w := range watchers {
		got[w.UserName] = w.IsProjectContact
	}
	// A live contact of any user type and state is marked, an invited external
	// one included (never the CSM link); a deactivated one, one with no state and a
	// non-contact are not (an external one with no state is left out of the list).
	want := map[string]bool{
		"pcw-customer":             true,
		"pcw-internal-contact":     true,
		"pcw-invited-internal":     true,
		"pcw-invited-external":     true,
		"pcw-reinvited-external":   true,
		"pcw-deactivated-internal": false,
		"pcw-nostate-internal":     false,
		"pcw-staff":                false,
	}
	for name, marked := range want {
		g, ok := got[name]
		if !ok {
			t.Errorf("watcher %s is missing from %v", name, got)
			continue
		}
		if g != marked {
			t.Errorf("IsProjectContact(%s) = %v, want %v", name, g, marked)
		}
	}
}
