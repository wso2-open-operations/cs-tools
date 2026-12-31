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

package server

import (
	"context"
	"net/http"
	"testing"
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
