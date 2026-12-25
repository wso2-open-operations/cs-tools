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
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// Migration 100029: an announcement is visible only through a registered
// membership whose linked user is an active person holding the viewer's address.
// Skipped without ANNOUNCEMENT_VISIBILITY_TEST_DSN (a non-superuser role, so the
// policy applies).
func TestAnnouncementVisibilityRequiresALinkedRegisteredMember(t *testing.T) {
	pool := announcementVisibilityPool(t)
	seedAnnouncementVisibilityFixtures(t, pool)
	ctx := context.Background()
	repo := repository.NewCaseRepository(repository.NewScoped(pool))
	now := time.Now().UTC()

	var groupID string
	if err := pool.QueryRow(ctx, `SELECT id FROM project_group WHERE "group" = 'General Access'`).Scan(&groupID); err != nil {
		t.Fatalf("reference data missing: %v", err)
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("seed %.50s: %v", sql, err)
		}
	}
	// member inserts a membership on the fixture project, in General Access.
	// acUser is the user its account_contact links to ("" = no link).
	member := func(n, pcEmail, acUser, state string, group ...string) {
		t.Helper()
		var userID any
		if acUser != "" {
			id := "a1a00000-0000-4000-8000-00000000000" + n
			exec(`INSERT INTO "user" (id, created_on, updated_on, user_name, email, is_active)
			      VALUES ($1, $2, $2, $3, $3, $4)`, id, now, acUser, state != "INACTIVE-USER")
			exec(`UPDATE "user" SET user_type = 'EXTERNAL'::user_type_enum WHERE id = $1`, id)
			userID = id
		}
		acID := "a1c00000-0000-4000-8000-00000000000" + n
		exec(`INSERT INTO account_contact (id, created_on, updated_on, created_by, updated_by, user_name, user_id, account_id)
		      VALUES ($1, $2, $2, 'test', 'test', $3, $4, $5)`, acID, now, "avl-ac-"+n, userID, avAccountID)
		pcState := state
		if state == "INACTIVE-USER" {
			pcState = "REGISTERED"
		}
		memberGroup := groupID
		if len(group) > 0 {
			memberGroup = group[0]
		}
		pcID := "a1d00000-0000-4000-8000-00000000000" + n
		exec(`INSERT INTO project_contact (id, created_on, updated_on, created_by, updated_by, email, account_contact_id, project_id, state)
		      VALUES ($1, $2, $2, 'test', 'test', $3, $4, $5, $6::project_contact_state_enum)`, pcID, now, pcEmail, acID, avProjectID, pcState)
		exec(`INSERT INTO project_contact_group (id, created_on, updated_on, created_by, updated_by, project_contact_id, project_group_id)
		      VALUES (gen_random_uuid(), $1, $1, 'test', 'test', $2, $3)`, now, pcID, memberGroup)
	}
	t.Cleanup(func() {
		for _, n := range []string{"1", "2", "3", "4", "5", "6"} {
			_, _ = pool.Exec(ctx, `DELETE FROM project_contact WHERE id = $1`, "a1d00000-0000-4000-8000-00000000000"+n)
			_, _ = pool.Exec(ctx, `DELETE FROM account_contact WHERE id = $1`, "a1c00000-0000-4000-8000-00000000000"+n)
			_, _ = pool.Exec(ctx, `DELETE FROM "user" WHERE id = $1`, "a1a00000-0000-4000-8000-00000000000"+n)
		}
	})

	var secGroupID string
	if err := pool.QueryRow(ctx, `SELECT id FROM project_group WHERE "group" = 'Security Only'`).Scan(&secGroupID); err != nil {
		t.Fatalf("reference data missing: %v", err)
	}
	member("1", "avl-ok@test.local", "avl-ok@test.local", "REGISTERED")             // legitimate
	member("2", "avl-reused@test.local", "avl-reused-old@test.local", "REGISTERED") // linked user has another address
	member("3", "avl-unlinked@test.local", "", "REGISTERED")                        // no linked user
	member("4", "avl-deactivated@test.local", "avl-deactivated@test.local", "DEACTIVATED")
	member("5", "avl-inactive@test.local", "avl-inactive@test.local", "INACTIVE-USER")
	// A stale, unlinked row of the same person as member 1 carrying the Security
	// Only group must not widen what member 1 sees.
	member("6", "avl-ok@test.local", "", "REGISTERED", secGroupID)
	// A user holding the reused address, with no membership of its own.
	exec(`INSERT INTO "user" (id, created_on, updated_on, user_name, email, is_active)
	      VALUES ('a1a00000-0000-4000-8000-0000000000ff', $1, $1, 'avl-new-holder@test.local', 'avl-reused@test.local', true)`, now)
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM "user" WHERE id = 'a1a00000-0000-4000-8000-0000000000ff'`) })

	scope := func(email string) repository.SearchScope {
		return repository.SearchScope{ProjectIDs: []string{avProjectID}, ViewerEmail: email}
	}
	if !announcementVisible(t, repo, avGeneralID, scope("avl-ok@test.local")) {
		t.Error("a registered, linked member must see the announcement")
	}
	for name, email := range map[string]string{
		"reused address, linked user holds another":  "avl-reused@test.local",
		"unlinked membership":                        "avl-unlinked@test.local",
		"deactivated membership":                     "avl-deactivated@test.local",
		"registered but the linked user is inactive": "avl-inactive@test.local",
	} {
		if announcementVisible(t, repo, avGeneralID, scope(email)) {
			t.Errorf("%s: must see nothing", name)
		}
	}
	if announcementVisible(t, repo, avSecurityID, scope("avl-ok@test.local")) {
		t.Error("a stale unlinked row's Security Only group must not grant the security announcement")
	}
	if !announcementVisible(t, repo, avSecurityID, repository.SearchScope{Unrestricted: true}) {
		t.Error("staff must still see security announcements")
	}
	if !announcementVisible(t, repo, avGeneralID, repository.SearchScope{Unrestricted: true}) {
		t.Error("staff must still see the announcement")
	}
}
