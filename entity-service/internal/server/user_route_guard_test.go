// Copyright (c) 2027 WSO2 LLC. (https://www.wso2.com).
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

package server

import (
	"context"
	"net/http"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/config"
)

const guardCreatedUserEmail = "route.guard.created@example.com"

// Reading a user by id, reading users by ids and creating a user are internal.
// POST /users/search is not listed: the customer portal resolves watch-list
// emails with it.
func userGuardedRoutes(userID string) []guardedRoute {
	return []guardedRoute{
		{method: http.MethodGet, path: "/users/" + userID},
		{method: http.MethodPost, path: "/users/by-ids", body: `{"ids":["` + userID + `"]}`},
		{method: http.MethodPost, path: "/users", body: `{"firstName":"New","lastName":"User","email":"` + guardCreatedUserEmail + `"}`},
	}
}

func TestUserReadAndCreateRoutesAreInternalOnly(t *testing.T) {
	assertRoutesGuarded(t, userGuardedRoutes("00000000-0000-0000-0000-000000000000"))
}

func TestUserReadAndCreateRoutesRefuseACustomer(t *testing.T) {
	h, pool := newGuardHarnessWithDatabase(t)
	customerID := seedGuardCustomer(t, pool)
	t.Cleanup(func() {
		if _, err := pool.Exec(context.Background(), `DELETE FROM "user" WHERE email = $1`, guardCreatedUserEmail); err != nil {
			t.Errorf("remove the created user fixture: %v", err)
		}
	})
	assertRoutesRefuseCustomer(t, h, userGuardedRoutes(customerID))
}

// The customer portal still reaches the user search and the caller's own
// profile; neither is behind the internal guard.
func TestUserRoutesTheCustomerPortalUsesStayOpenToACustomer(t *testing.T) {
	h, pool := newGuardHarnessWithDatabase(t)
	seedGuardCustomer(t, pool)
	for _, rt := range []guardedRoute{
		{method: http.MethodPost, path: "/users/search", body: `{"pagination":{"limit":1,"offset":0},"filters":{"emails":["` + guardCustomerEmail + `"]}}`},
		{method: http.MethodGet, path: "/users/me"},
	} {
		if rec := h.do(t, callerCustomer, rt.method, rt.path, rt.body); rec.Code != http.StatusOK {
			t.Errorf("%s as %s: %d %s, want 200", rt, callerCustomer.name, rec.Code, excerpt(rec))
		}
	}
}

// First-login provisioning: an internal portal user who has no user row yet
// is admitted on the email domain alone, so creating that row still works.
func TestInternalPortalUserWithoutAUserRowCanStillBeProvisioned(t *testing.T) {
	h, pool := newGuardHarnessWithDatabase(t)
	remove := func() {
		if _, err := pool.Exec(context.Background(), `DELETE FROM "user" WHERE email = $1`, callerStaff.email); err != nil {
			t.Errorf("remove the provisioned user fixture: %v", err)
		}
	}
	remove()
	t.Cleanup(remove)
	body := `{"firstName":"John","lastName":"Roe","email":"` + callerStaff.email + `","systemProvisioned":true}`
	if rec := h.do(t, callerStaff, http.MethodPost, "/users", body); rec.Code != http.StatusCreated {
		t.Errorf("POST /users as %s: %d %s, want 201", callerStaff.name, rec.Code, excerpt(rec))
	}
}

// withoutPortalSettings is a deployment that sets neither
// CSM_PORTAL_BACKEND_CLIENT_ID nor CSM_PORTAL_USER_DOMAIN: every portal user
// resolves from their own user record.
func withoutPortalSettings(cfg *config.Config) {
	cfg.CSMPortalBackendClientID, cfg.CSMPortalUserDomain = "", ""
}

// Without the two settings nothing but the user record says who is internal,
// so first-login provisioning needs them: a user with no record is refused,
// and one whose record exists is admitted.
func TestWithoutThePortalSettingsAnInternalUserNeedsAUserRow(t *testing.T) {
	_, pool := newGuardHarnessWithDatabase(t)
	h := newGuardHarnessOn(t, pool, withoutPortalSettings)
	ctx := context.Background()
	remove := func() {
		if _, err := pool.Exec(ctx, `DELETE FROM "user" WHERE email IN ($1, $2)`, callerStaff.email, guardCreatedUserEmail); err != nil {
			t.Errorf("remove the user fixtures: %v", err)
		}
	}
	remove()
	t.Cleanup(remove)

	body := `{"firstName":"John","lastName":"Roe","email":"` + callerStaff.email + `","systemProvisioned":true}`
	if rec := h.do(t, callerStaff, http.MethodPost, "/users", body); !refusedByGuard(rec) {
		t.Errorf("POST /users with no user row: %d %s, want the guard's refusal", rec.Code, excerpt(rec))
	}
	var rows int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM "user" WHERE email = $1`, callerStaff.email).Scan(&rows); err != nil || rows != 0 {
		t.Errorf("user rows after the refusal = %d (err %v), want 0", rows, err)
	}

	if _, err := pool.Exec(ctx, `INSERT INTO "user" (created_on, updated_on, user_name, name, email, is_active)
		VALUES (NOW(), NOW(), $1, 'John Roe', $1, TRUE)`, callerStaff.email); err != nil {
		t.Fatalf("seed the staff fixture: %v", err)
	}
	// Set after the insert, whose trigger derives the type from the roles.
	if _, err := pool.Exec(ctx, `UPDATE "user" SET user_type = 'INTERNAL'::user_type_enum WHERE email = $1`, callerStaff.email); err != nil {
		t.Fatalf("mark the staff fixture internal: %v", err)
	}
	create := `{"firstName":"New","lastName":"User","email":"` + guardCreatedUserEmail + `"}`
	if rec := h.do(t, callerStaff, http.MethodPost, "/users", create); rec.Code != http.StatusCreated {
		t.Errorf("POST /users with an internal user row: %d %s, want 201", rec.Code, excerpt(rec))
	}
}

// The harness tells a guard that could not read the caller's record from a
// handler error: both answer 500 with the same body.
func TestGuardHarnessReportsAGuardThatCouldNotDecide(t *testing.T) {
	decided := newGuardHarness(t)
	if rec, undecided := decided.send(t, callerStaff, http.MethodGet, "/users/00000000-0000-0000-0000-000000000000", ""); undecided {
		t.Errorf("handler error reported as the guard's: %d %s", rec.Code, excerpt(rec))
	}
	pool, err := pgxpool.New(context.Background(), "postgres://unused:unused@127.0.0.1:1/unused?sslmode=disable")
	if err != nil {
		t.Fatalf("construct pool: %v", err)
	}
	t.Cleanup(pool.Close)
	h := newGuardHarnessOn(t, pool, withoutPortalSettings)
	if rec, undecided := h.send(t, callerStaff, http.MethodGet, "/users/00000000-0000-0000-0000-000000000000", ""); !undecided {
		t.Errorf("guard failure not reported: %d %s", rec.Code, excerpt(rec))
	}
}
