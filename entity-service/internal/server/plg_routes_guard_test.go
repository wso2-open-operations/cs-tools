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
	"regexp"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/auth"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/service"
)

var pathParam = regexp.MustCompile(`\{[^}]+\}`)

// plgRoute is a registered pattern with the guard it was registered under.
type plgRoute struct {
	pattern string
	guard   routeGuard
}

// plgRoutes lists every route registerPLGRoutes registers, from the
// registration itself.
func plgRoutes(access fakeAccess) []plgRoute {
	var routes []plgRoute
	registerPLGRoutesWith(func(pattern string, guard routeGuard, _ http.HandlerFunc) {
		routes = append(routes, plgRoute{pattern, guard})
	}, nil, access)
	return routes
}

// reaches reports whether a request to the route gets past its guard to a
// handler (a stub, so no database is needed) and the status when it does not.
func (r plgRoute) reaches(t *testing.T) (reached bool, code int) {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc(r.pattern, r.guard(func(w http.ResponseWriter, _ *http.Request) {
		reached = true
		w.WriteHeader(http.StatusNoContent)
	}))
	method, path, _ := strings.Cut(r.pattern, " ")
	path = pathParam.ReplaceAllString(path, "00000000-0000-0000-0000-000000000001")
	req := httptest.NewRequest(method, path, strings.NewReader(`{}`))
	req = req.WithContext(auth.WithIdentity(req.Context(), auth.Identity{Validated: true, UserEmail: "someone@example.com"}))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return reached, rec.Code
}

// Every PLG route needs an internal caller: a caller that is not internal gets
// 401/403 on each one, and an internal caller is not refused by the guard
// (the service-only routes still refuse a person, which their own test pins).
func TestEveryPlgRouteRequiresAnInternalCaller(t *testing.T) {
	serviceOnlyRoutes := map[string]bool{
		"POST /plg/registrations/ingest":                            true,
		"POST /plg/ingest-failures":                                 true,
		"POST /plg/registrations/validation-queue":                  true,
		"PUT /plg/pairings/{orgPlatformId}/registration-validation": true,
		"POST /plg/analytics/eligible-corporate-registrations":      true,
	}
	customer := fakeAccess{scope: service.AccessScope{ViewerEmail: "customer@example.com"}}
	internal := fakeAccess{scope: service.AccessScope{Unrestricted: true}}

	routes := plgRoutes(customer)
	if len(routes) < 25 {
		t.Fatalf("only %d PLG routes registered; the enumeration is broken", len(routes))
	}
	for _, rt := range routes {
		if reached, code := rt.reaches(t); reached || (code != http.StatusUnauthorized && code != http.StatusForbidden) {
			t.Errorf("%s as a non-internal caller: status %d (reached handler %v), want 401/403", rt.pattern, code, reached)
		}
	}
	for _, rt := range plgRoutes(internal) {
		reached, code := rt.reaches(t)
		if serviceOnlyRoutes[rt.pattern] {
			continue
		}
		if !reached {
			t.Errorf("%s refused an internal caller with %d", rt.pattern, code)
		}
	}
}
