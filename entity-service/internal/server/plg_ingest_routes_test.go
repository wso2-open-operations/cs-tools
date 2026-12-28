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
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/auth"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/service"
)

// The ingest routes write registrations and set a company's owner user id, so
// only a service credential may call them: a person, internal or not, gets 403
// from the mux itself, before any handler runs.
func TestPlgIngestRoutesRefuseAPerson(t *testing.T) {
	mux := http.NewServeMux()
	// No pool: a refused request never reaches a handler, and an accepted one would fail loudly.
	registerPLGRoutes(mux, nil, fakeAccess{scope: service.AccessScope{Unrestricted: true}})

	for _, route := range []string{"/plg/registrations/ingest", "/plg/ingest-failures"} {
		for _, user := range []string{"engineer@example.com", "customer@example.com"} {
			req := httptest.NewRequest(http.MethodPost, route, strings.NewReader(`{}`))
			req = req.WithContext(auth.WithIdentity(req.Context(), auth.Identity{Validated: true, UserEmail: user}))
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden {
				t.Errorf("POST %s as a person: status %d, want 403", route, rec.Code)
			}
		}
	}
}

// identities returns a registered email, owner user id and organisation name:
// a caller that is not internal gets 403 from the wrapper, and an internal
// person (the portal forwards the user's token) is let through to the handler.
func TestPlgIdentitiesIsInternalOnly(t *testing.T) {
	call := func(access fakeAccess) int {
		mux := http.NewServeMux()
		// No pool: the handler either is refused first, or fails on the empty body.
		registerPLGRoutes(mux, nil, access)
		req := httptest.NewRequest(http.MethodPost, "/plg/organizations/identities", strings.NewReader(`{}`))
		req = req.WithContext(auth.WithIdentity(req.Context(), auth.Identity{Validated: true, UserEmail: "someone@example.com"}))
		rec := httptest.NewRecorder()
		func() {
			defer func() { _ = recover() }() // an admitted request reaches the handler's nil pool
			mux.ServeHTTP(rec, req)
		}()
		return rec.Code
	}
	if got := call(fakeAccess{scope: service.AccessScope{ViewerEmail: "customer@example.com"}}); got != http.StatusForbidden {
		t.Errorf("non-internal caller: status %d, want 403", got)
	}
	if got := call(fakeAccess{scope: service.AccessScope{Unrestricted: true}}); got == http.StatusForbidden {
		t.Errorf("internal person was refused with 403; the reveal flow forwards a user token")
	}
}

// The validation job's two routes and the weekly report's table are service-only: a person gets 403.
func TestPlgValidationRoutesRefuseAPerson(t *testing.T) {
	mux := http.NewServeMux()
	registerPLGRoutes(mux, nil, fakeAccess{scope: service.AccessScope{Unrestricted: true}})
	for _, rt := range []struct{ method, path string }{
		{http.MethodPost, "/plg/registrations/validation-queue"},
		{http.MethodPut, "/plg/pairings/00000000-0000-0000-0000-000000000001/registration-validation"},
		{http.MethodPost, "/plg/analytics/eligible-corporate-registrations"},
	} {
		req := httptest.NewRequest(rt.method, rt.path, strings.NewReader(`{}`))
		req = req.WithContext(auth.WithIdentity(req.Context(), auth.Identity{Validated: true, UserEmail: "engineer@example.com"}))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s %s as a person: status %d, want 403", rt.method, rt.path, rec.Code)
		}
	}
}
