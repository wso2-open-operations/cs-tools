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
// KIND, either express or implied. See the License for the
// specific language governing permissions and limitations
// under the License.

package repository

import (
	"context"
	"slices"
	"testing"
)

// Live-database test for the projects an account owner may read. Skipped unless
// ENTITY_TEST_DATABASE_URL is set. It reuses the sce fixture (one account with
// one project); all values are fictional.

const (
	ownedOtherAccount = "5ce00000-0000-4000-8000-0000000000b1"
	ownedOtherProject = "5ce00000-0000-4000-8000-0000000000b2"
	ownedSecondOnAcct = "5ce00000-0000-4000-8000-0000000000b3"
)

func TestOwnedProjectIDsFollowTheAccountsTheUserOwns(t *testing.T) {
	e := newSceEnv(t)
	ar := &accessRepo{db: e.pool}
	ctx := context.Background()
	t.Cleanup(func() {
		_, _ = e.pool.Exec(ctx, `DELETE FROM project WHERE id IN ($1, $2)`, ownedOtherProject, ownedSecondOnAcct)
		_, _ = e.pool.Exec(ctx, `DELETE FROM account WHERE id = $1`, ownedOtherAccount)
	})

	owner := e.user("sce-owner@sce.example.com", "owner@sce.example.com", "")
	e.exec(`UPDATE "user" SET user_type = 'INTERNAL'::user_type_enum WHERE id = $1`, owner)
	e.exec(`INSERT INTO account (id, created_on, updated_on, created_by, updated_by, name, number, sf_id)
	        VALUES ($1, now(), now(), 'sce', 'sce', 'SCE Other', 'SCE-OTH', '001SCEOTHER00001')`, ownedOtherAccount)
	e.exec(`INSERT INTO project (id, created_on, updated_on, created_by, updated_by, key, name, account_id)
	        VALUES ($1, now(), now(), 'sce', 'sce', 'SCEOTH', 'SCE Other Project', $2)`, ownedOtherProject, ownedOtherAccount)
	e.exec(`INSERT INTO project (id, created_on, updated_on, created_by, updated_by, key, name, account_id)
	        VALUES ($1, now(), now(), 'sce', 'sce', 'SCEOWN2', 'SCE Second Project', $2)`, ownedSecondOnAcct, sceAccount)

	own := func(column string) {
		e.exec(`UPDATE account SET customer_success_manager_id = NULL, technical_owner_id = NULL,
		        secondary_technical_owner_id = NULL, account_manager_id = NULL, renewal_account_manager_id = NULL
		        WHERE id = $1`, sceAccount)
		e.exec(`UPDATE account SET `+column+` = $2 WHERE id = $1`, sceAccount, owner)
	}
	get := func(states []string) []string {
		ids, err := ar.OwnedProjectIDs(ctx, "Owner@sce.example.com", states)
		if err != nil {
			t.Fatalf("OwnedProjectIDs: %v", err)
		}
		return ids
	}
	both := []string{sceProject, ownedSecondOnAcct}

	for _, column := range []string{"customer_success_manager_id", "technical_owner_id", "secondary_technical_owner_id", "account_manager_id", "renewal_account_manager_id"} {
		own(column)
		if got := get(nil); !slices.Equal(got, both) {
			t.Errorf("%s: owned = %v, want both projects of the owned account and not the other account's", column, got)
		}
	}

	own("technical_owner_id")
	e.exec(`UPDATE project SET is_active = false WHERE id = $1`, ownedSecondOnAcct)
	if got := get(nil); !slices.Equal(got, []string{sceProject}) {
		t.Errorf("inactive project: owned = %v, want only the active one", got)
	}
	e.exec(`UPDATE project SET is_active = NULL WHERE id = $1`, ownedSecondOnAcct)

	e.exec(`UPDATE project SET wso2_closure_state = 'SUSPENDED' WHERE id = $1`, ownedSecondOnAcct)
	if got := get([]string{ClosureStateSuspended}); !slices.Equal(got, []string{sceProject}) {
		t.Errorf("suspended excluded: owned = %v, want the other project only", got)
	}
	if got := get(nil); !slices.Equal(got, both) {
		t.Errorf("nothing excluded: owned = %v, want both", got)
	}

	// The same projects, keyed by the column the user is named in; a second column
	// on another account adds its own project under its own key.
	ur := &userRepo{db: e.pool}
	e.exec(`UPDATE account SET account_manager_id = $2 WHERE id = $1`, ownedOtherAccount, owner)
	byRole, err := ur.OwnedProjectsByRole(ctx, owner)
	if err != nil {
		t.Fatalf("OwnedProjectsByRole: %v", err)
	}
	if !slices.Equal(byRole["technicalOwner"], both) || !slices.Equal(byRole["accountManager"], []string{ownedOtherProject}) || len(byRole) != 2 {
		t.Errorf("OwnedProjectsByRole = %v, want technicalOwner: both projects, accountManager: the other account's", byRole)
	}
	e.exec(`UPDATE account SET account_manager_id = NULL WHERE id = $1`, ownedOtherAccount)

	e.exec(`UPDATE account SET deleted_on = now() WHERE id = $1`, sceAccount)
	if got := get(nil); len(got) != 0 {
		t.Errorf("deleted account: owned = %v, want none", got)
	}
	if byRole, err := ur.OwnedProjectsByRole(ctx, owner); err != nil || len(byRole) != 0 {
		t.Errorf("deleted account: OwnedProjectsByRole = %v, %v, want none", byRole, err)
	}
	e.exec(`UPDATE account SET deleted_on = NULL WHERE id = $1`, sceAccount)

	e.exec(`UPDATE "user" SET user_type = 'EXTERNAL'::user_type_enum WHERE id = $1`, owner)
	if got := get(nil); len(got) != 0 {
		t.Errorf("external user: owned = %v, want none", got)
	}
}
