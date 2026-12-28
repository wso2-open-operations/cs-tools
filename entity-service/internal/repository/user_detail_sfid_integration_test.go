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


// Integration test: GetUserDetail (GET /users/{id}) returns "user".sf_id, and
// nil when the column is NULL or blank. Same DSN and skip-when-unset pattern as
// user_me_phone_integration_test.go:
//
//	CASE_STATS_TEST_DSN=postgres://... go test ./internal/repository/ -run UserDetailSfID

package repository_test

import (
	"context"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

func TestUserDetailSfID(t *testing.T) {
	pool := caseStatsPool(t)
	ctx := context.Background()

	const (
		withSfID = "3b333333-0000-0000-0000-000000000001"
		noSfID   = "3b333333-0000-0000-0000-000000000002"
		blankSf  = "3b333333-0000-0000-0000-000000000003"
	)
	ids := []string{withSfID, noSfID, blankSf}
	cleanup := func() { _, _ = pool.Exec(ctx, `DELETE FROM "user" WHERE id = ANY($1)`, ids) }
	cleanup()
	t.Cleanup(cleanup)

	if _, err := pool.Exec(ctx, `INSERT INTO "user" (id, created_on, updated_on, user_name, first_name, last_name, email, sf_id)
	    VALUES ($1, now(), now(), 'sf-id-test-1', 'Jane', 'Doe', 'jane.doe.sf1@example.com', '003000000000001AAA'),
	           ($2, now(), now(), 'sf-id-test-2', 'John', 'Doe', 'john.doe.sf2@example.com', NULL),
	           ($3, now(), now(), 'sf-id-test-3', 'Jim', 'Doe', 'jim.doe.sf3@example.com', '  ')`,
		withSfID, noSfID, blankSf); err != nil {
		t.Fatalf("seed users: %v", err)
	}

	repo := repository.NewUserRepository(pool)

	d, err := repo.GetUserDetail(ctx, withSfID)
	if err != nil {
		t.Fatalf("GetUserDetail (with sf_id): %v", err)
	}
	if d.SfID == nil || *d.SfID != "003000000000001AAA" {
		t.Errorf("SfID = %v, want 003000000000001AAA", d.SfID)
	}
	for _, id := range []string{noSfID, blankSf} {
		d, err = repo.GetUserDetail(ctx, id)
		if err != nil {
			t.Fatalf("GetUserDetail(%s): %v", id, err)
		}
		if d.SfID != nil {
			t.Errorf("SfID = %q, want nil for a NULL or blank column", *d.SfID)
		}
	}
}
