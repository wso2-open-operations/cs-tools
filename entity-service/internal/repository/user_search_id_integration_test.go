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

// Tests for the user search's id and searchQueryEmails matching. Runs against a
// real Postgres with all migrations applied. Skipped without CASE_STATS_TEST_DSN.
//
//	CASE_STATS_TEST_DSN=postgres://... go test ./internal/repository/ -run UserSearchID

package repository_test

import (
	"context"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

const (
	usiAliceID = "b3000000-0000-0000-0000-000000000001"
	usiBobID   = "b3000000-0000-0000-0000-000000000002"
)

func searchUsersIDs(t *testing.T, filters domain.SearchUsersFilters) []string {
	t.Helper()
	ctx := repository.WithSystemIdentity(context.Background())
	pool := caseStatsPool(t)
	scoped := repository.NewScoped(pool)

	cleanup := func() {
		_, _ = scoped.Exec(ctx, `DELETE FROM "user" WHERE id IN ($1, $2)`, usiAliceID, usiBobID)
	}
	cleanup()
	t.Cleanup(cleanup)
	for _, u := range [][3]string{{usiAliceID, "usi-alice", "Usi.Alice@example.com"}, {usiBobID, "usi-bob", "usi-bob@example.com"}} {
		if _, err := scoped.Exec(ctx, `INSERT INTO "user" (id, created_on, updated_on, user_name, name, email)
			VALUES ($1, now(), now(), $2, $2, $3)`, u[0], u[1], u[2]); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}

	users, _, err := repository.NewUserRepository(pool).SearchUsers(ctx, domain.SearchUsersRequest{
		Pagination: domain.Pagination{Limit: 50}, Filters: filters,
	})
	if err != nil {
		t.Fatalf("SearchUsers: %v", err)
	}
	ids := make([]string, len(users))
	for i, u := range users {
		ids[i] = u.ID
	}
	return ids
}

func TestUserSearchIDIntegration_UUIDQueryFindsTheUserByID(t *testing.T) {
	got := searchUsersIDs(t, domain.SearchUsersFilters{SearchQuery: "B3000000-0000-0000-0000-000000000001"})
	if len(got) != 1 || got[0] != usiAliceID {
		t.Errorf("got %v, want only %s", got, usiAliceID)
	}
}

func TestUserSearchIDIntegration_NonUUIDQueryStillMatchesNameAndEmail(t *testing.T) {
	got := searchUsersIDs(t, domain.SearchUsersFilters{SearchQuery: "usi-b"})
	if len(got) != 1 || got[0] != usiBobID {
		t.Errorf("got %v, want only %s", got, usiBobID)
	}
}

func TestUserSearchIDIntegration_SearchQueryEmailsMatchExactlyIgnoringCase(t *testing.T) {
	// The query itself matches nobody; the email carries the match, in a
	// different case than the stored one.
	got := searchUsersIDs(t, domain.SearchUsersFilters{
		SearchQuery:       "c4000000-0000-0000-0000-000000000009",
		SearchQueryEmails: []string{"USI.alice@example.com"},
	})
	if len(got) != 1 || got[0] != usiAliceID {
		t.Errorf("got %v, want only %s", got, usiAliceID)
	}
}

func TestUserSearchIDIntegration_SearchQueryEmailsAreIgnoredWithoutAQuery(t *testing.T) {
	// Scoped to the two seeded users, so other rows cannot mask a regression where
	// the emails narrow the list on their own: that would return only Bob.
	got := searchUsersIDs(t, domain.SearchUsersFilters{
		UserIDs:           []string{usiAliceID, usiBobID},
		SearchQueryEmails: []string{"usi-bob@example.com"},
	})
	if len(got) != 2 {
		t.Errorf("got %v, want both seeded users", got)
	}
}
