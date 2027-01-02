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

// IsProjectContact is true for a REGISTERED, INVITED or RE-INVITED contact of the
// project (whatever the user type), and false for a deactivated one, one with no
// state, a contact of another project and a user who is no contact at all. Skipped
// unless ENTITY_TEST_DATABASE_URL is set.
func TestIsProjectContact(t *testing.T) {
	dsn := os.Getenv("ENTITY_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("ENTITY_TEST_DATABASE_URL is not set; skipping the live-database tests")
	}
	ctx := WithSystemIdentity(context.Background())
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)

	const (
		accountID  = "5fc00000-0000-4000-8000-000000000001"
		projectID  = "5fc00000-0000-4000-8000-000000000002"
		otherProj  = "5fc00000-0000-4000-8000-000000000003"
		userPrefix = "ipc-"
	)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%.70s: %v", sql, err)
		}
	}
	clean := func() {
		_, _ = pool.Exec(ctx, `DELETE FROM project_contact WHERE project_id IN ($1, $2)`, projectID, otherProj)
		_, _ = pool.Exec(ctx, `DELETE FROM account_contact WHERE account_id = $1`, accountID)
		_, _ = pool.Exec(ctx, `DELETE FROM project WHERE id IN ($1, $2)`, projectID, otherProj)
		_, _ = pool.Exec(ctx, `DELETE FROM account WHERE id = $1`, accountID)
		_, _ = pool.Exec(ctx, `DELETE FROM "user" WHERE user_name LIKE 'ipc-%'`)
	}
	clean()
	t.Cleanup(clean)

	exec(`INSERT INTO account (id, created_on, updated_on, created_by, updated_by, name, number, sf_id)
		VALUES ($1, now(), now(), 't', 't', 'IPC account', 'IPC-ACC', 'IPC-SF-ACC')`, accountID)
	for i, id := range []string{projectID, otherProj} {
		exec(`INSERT INTO project (id, created_on, updated_on, created_by, updated_by, key, sf_id, name, account_id)
			VALUES ($1, now(), now(), 't', 't', $2, $3, 'IPC project', $4)`,
			id, []string{"IPCPROJ", "IPCOTHER"}[i], []string{"IPC-SF-P1", "IPC-SF-P2"}[i], accountID)
	}

	// name -> user type, contact state ("" = no contact row), project.
	users := []struct {
		name, userType, state, project string
		want                           bool
	}{
		{"customer", "EXTERNAL", "REGISTERED", projectID, true},
		{"internal-contact", "INTERNAL", "REGISTERED", projectID, true},
		{"invited", "EXTERNAL", "INVITED", projectID, true},
		{"reinvited", "EXTERNAL", "RE-INVITED", projectID, true},
		{"deactivated", "INTERNAL", "DEACTIVATED", projectID, false},
		{"nostate", "EXTERNAL", "NULL", projectID, false},
		{"other-project", "EXTERNAL", "REGISTERED", otherProj, false},
		{"staff", "INTERNAL", "", "", false},
	}
	for _, u := range users {
		userName := userPrefix + u.name
		exec(`INSERT INTO "user" (id, created_on, updated_on, user_name, email, is_active)
			VALUES (md5($1)::uuid, now(), now(), $1, $1 || '@test.local', true)`, userName)
		exec(`UPDATE "user" SET user_type = $2::user_type_enum WHERE user_name = $1`, userName, u.userType)
		if u.state == "" {
			continue
		}
		exec(`INSERT INTO account_contact (id, created_on, updated_on, created_by, updated_by, user_name, account_id, user_id)
			VALUES (md5('ac-' || $1)::uuid, now(), now(), 't', 't', $1, $2, md5($1)::uuid)`, userName, accountID)
		exec(`INSERT INTO project_contact (id, created_on, updated_on, created_by, updated_by, email, account_contact_id, project_id, state)
			VALUES (gen_random_uuid(), now(), now(), 't', 't', $1 || '@test.local', md5('ac-' || $1)::uuid, $2, NULLIF($3, 'NULL')::project_contact_state_enum)`,
			userName, u.project, u.state)
	}

	// Emails are not unique across user rows: two rows share one address and only one is
	// the project's contact. The answer must not depend on which row is picked.
	exec(`INSERT INTO "user" (id, created_on, updated_on, user_name, email, is_active)
		VALUES (md5('ipc-shared-a')::uuid, now(), now(), 'ipc-shared-a', 'ipc-shared@test.local', true),
		       (md5('ipc-shared-b')::uuid, now(), now(), 'ipc-shared-b', 'IPC-Shared@test.local', true)`)
	exec(`INSERT INTO account_contact (id, created_on, updated_on, created_by, updated_by, user_name, account_id, user_id)
		VALUES (md5('ac-ipc-shared-b')::uuid, now(), now(), 't', 't', 'ipc-shared-b', $1, md5('ipc-shared-b')::uuid)`, accountID)
	exec(`INSERT INTO project_contact (id, created_on, updated_on, created_by, updated_by, email, account_contact_id, project_id, state)
		VALUES (gen_random_uuid(), now(), now(), 't', 't', 'ipc-shared@test.local', md5('ac-ipc-shared-b')::uuid, $1, 'REGISTERED'::project_contact_state_enum)`, projectID)

	repo := NewCaseRepository(NewScoped(pool))
	if got, err := repo.IsProjectContact(ctx, projectID, "ipc-shared@test.local"); err != nil || !got {
		t.Errorf("IsProjectContact(shared email) = %v, %v, want true whichever row has the email", got, err)
	}
	for _, u := range users {
		got, err := repo.IsProjectContact(ctx, projectID, userPrefix+u.name+"@test.local")
		if err != nil {
			t.Fatalf("IsProjectContact(%s): %v", u.name, err)
		}
		if got != u.want {
			t.Errorf("IsProjectContact(%s) = %v, want %v", u.name, got, u.want)
		}
	}
}
