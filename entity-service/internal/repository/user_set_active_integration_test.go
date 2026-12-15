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

// Tests for UserRepository.SetUserActive and what it does to the user search's
// active filter and to access resolution. Runs against a real Postgres with all
// migrations applied. Skipped without CASE_STATS_TEST_DSN.
//
//	CASE_STATS_TEST_DSN=postgres://... go test ./internal/repository/ -run SetUserActive

package repository_test

import (
	"context"
	"errors"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

const usaUserID = "b4000000-0000-0000-0000-000000000001"

func seedSetActiveUser(t *testing.T) (context.Context, repository.UserRepository) {
	t.Helper()
	ctx := repository.WithSystemIdentity(context.Background())
	pool := caseStatsPool(t)
	scoped := repository.NewScoped(pool)
	cleanup := func() { _, _ = scoped.Exec(ctx, `DELETE FROM "user" WHERE id = $1`, usaUserID) }
	cleanup()
	t.Cleanup(cleanup)
	if _, err := scoped.Exec(ctx, `INSERT INTO "user" (id, created_on, updated_on, user_name, name, email)
		VALUES ($1, now(), now(), 'usa-user', 'Usa User', 'usa-user@example.com')`, usaUserID); err != nil {
		t.Fatalf("seed: %v", err)
	}
	return ctx, repository.NewUserRepository(pool)
}

func activeSearch(t *testing.T, ctx context.Context, repo repository.UserRepository, active bool) bool {
	t.Helper()
	users, _, err := repo.SearchUsers(ctx, domain.SearchUsersRequest{
		Pagination: domain.Pagination{Limit: 10},
		Filters:    domain.SearchUsersFilters{UserIDs: []string{usaUserID}, Active: &active},
	})
	if err != nil {
		t.Fatalf("SearchUsers: %v", err)
	}
	return len(users) == 1
}

func TestSetUserActiveIntegration_TogglesTheFlagBothWays(t *testing.T) {
	ctx, repo := seedSetActiveUser(t)

	if _, err := repo.SetUserActive(ctx, usaUserID, false, "admin@example.com"); err != nil {
		t.Fatalf("deactivate: %v", err)
	}
	if !activeSearch(t, ctx, repo, false) || activeSearch(t, ctx, repo, true) {
		t.Error("after deactivating, the user must match active=false and not active=true")
	}
	detail, err := repo.GetUserDetail(ctx, usaUserID)
	if err != nil || detail.Active {
		t.Fatalf("detail.Active = %v, err %v; want false", detail.Active, err)
	}

	if _, err := repo.SetUserActive(ctx, usaUserID, true, "admin@example.com"); err != nil {
		t.Fatalf("activate: %v", err)
	}
	if !activeSearch(t, ctx, repo, true) || activeSearch(t, ctx, repo, false) {
		t.Error("after activating, the user must match active=true and not active=false")
	}
}

func TestSetUserActiveIntegration_RepeatingTheSameValueIsNotAnError(t *testing.T) {
	ctx, repo := seedSetActiveUser(t)
	for i := 0; i < 2; i++ {
		if _, err := repo.SetUserActive(ctx, usaUserID, false, "admin@example.com"); err != nil {
			t.Fatalf("call %d: %v", i+1, err)
		}
	}
}

func TestSetUserActiveIntegration_UnknownUserIsNotFound(t *testing.T) {
	ctx, repo := seedSetActiveUser(t)
	_, err := repo.SetUserActive(ctx, "b4000000-0000-0000-0000-0000000000ff", false, "admin@example.com")
	var notFound *apierror.NotFoundError
	if !errors.As(err, &notFound) {
		t.Fatalf("err = %v, want NotFoundError", err)
	}
}
