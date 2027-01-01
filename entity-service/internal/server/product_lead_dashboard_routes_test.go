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
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/auth"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/config"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/handler"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/service"
)

var productLeadReadRoutes = []string{
	"/product-work-items/lead-dashboard",
	"/product-work-items/lead-dashboard/timeseries",
	"/product-work-items/lead-dashboard/items",
}

const productLeadSnapshotRoute = "/product-work-items/sla-snapshots"

// The three reads are registered once, inside the git internals block, wrapped in
// internalOnly; the snapshot write once, in the same block, wrapped in serviceOnly.
func TestProductLeadDashboardRoutesAreGatedAndWrapped(t *testing.T) {
	// The block is the body of registerProductWorkItemRoutes; the "exactly once"
	// counts below look at every route file.
	family, err := os.ReadFile("routes_product_work_items.go")
	if err != nil {
		t.Fatalf("read routes_product_work_items.go: %v", err)
	}
	src := string(routeSources(t))
	gate := strings.Index(string(family), "if cfg.GitInternalsServed(db != nil)")
	if gate < 0 {
		t.Fatal("the git internals block was not found in routes_product_work_items.go")
	}
	block := string(family)[gate:]
	routes := []struct{ route, wrapper string }{{"POST " + productLeadSnapshotRoute, "serviceOnly("}}
	for _, p := range productLeadReadRoutes {
		routes = append(routes, struct{ route, wrapper string }{"GET " + p, "internalOnly("})
	}
	for _, r := range routes {
		re := regexp.MustCompile(`mux\.HandleFunc\("` + regexp.QuoteMeta(r.route) + `",\s*` + regexp.QuoteMeta(r.wrapper))
		if !re.MatchString(block) {
			t.Errorf("%s must be registered inside the git internals block and wrapped in %s", r.route, r.wrapper)
		}
		if strings.Count(src, `"`+r.route+`"`) != 1 {
			t.Errorf("%s must be registered exactly once", r.route)
		}
	}
}

// A customer is refused before the service is reached (the handler has no service: reaching
// it would panic); so is an internal user on the service-only write.
func TestProductLeadDashboardRoutesRefuseTheWrongCaller(t *testing.T) {
	h := handler.NewProductLeadDashboardHandler(nil)
	customer := fakeAccess{scope: service.AccessScope{ViewerEmail: "customer@example.com"}}
	for path, fn := range map[string]http.HandlerFunc{
		"/product-work-items/lead-dashboard":            h.GetOverview,
		"/product-work-items/lead-dashboard/timeseries": h.GetTimeseries,
		"/product-work-items/lead-dashboard/items":      h.GetItems,
	} {
		rec := httptest.NewRecorder()
		internalOnly(customer, fn)(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusForbidden {
			t.Errorf("customer GET %s = %d, want 403", path, rec.Code)
		}
	}
	for name, access := range map[string]fakeAccess{
		"customer":      customer,
		"internal user": {scope: service.AccessScope{Unrestricted: true}},
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, productLeadSnapshotRoute, nil)
		req = req.WithContext(auth.WithIdentity(req.Context(), auth.Identity{Validated: true, UserEmail: "someone@example.com"}))
		serviceOnly(access, h.WriteSnapshot)(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s POST %s = %d, want 403", name, productLeadSnapshotRoute, rec.Code)
		}
	}
}

// The real router builds with the git internals block on (ServeMux panics at registration on
// an ambiguous pattern), serves the four routes (an anonymous caller gets 401, not 404), and
// leaves them unregistered with the flag off.
func TestProductLeadDashboardRoutesInTheRealRouter(t *testing.T) {
	pool, err := pgxpool.New(context.Background(), "postgres://entity:entity@127.0.0.1:1/entity?sslmode=disable")
	if err != nil {
		t.Fatalf("build pool: %v", err)
	}
	t.Cleanup(pool.Close)
	build := func(gitInternals bool) http.Handler {
		cfg := &config.Config{
			SalesEntityBaseURL:      "https://example.invalid",
			SalesEntityTokenURL:     "https://example.invalid/oauth2/token",
			SalesEntityClientID:     "test-client",
			SalesEntityClientSecret: "test-secret",
			GitInternalsEnabled:     gitInternals,
		}
		if gitInternals {
			cfg.EngineeringEntityBaseURL = "https://engineering.example.invalid"
		}
		withTestAuth(t, cfg)
		router, _ := NewRouter(pool, cfg)
		return router
	}
	calls := []struct{ method, path string }{{http.MethodPost, productLeadSnapshotRoute}}
	for _, p := range productLeadReadRoutes {
		calls = append(calls, struct{ method, path string }{http.MethodGet, p})
	}
	on, off := build(true), build(false)
	for _, c := range calls {
		rec := httptest.NewRecorder()
		on.ServeHTTP(rec, httptest.NewRequest(c.method, c.path, nil))
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s with git internals on, anonymous = %d, want 401", c.method, c.path, rec.Code)
		}
		rec = httptest.NewRecorder()
		off.ServeHTTP(rec, httptest.NewRequest(c.method, c.path, nil))
		if rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s %s with git internals off = %d, want it unregistered (404)", c.method, c.path, rec.Code)
		}
	}
}

// The new literals sit next to the id-addressed pattern and the phase 4 ones without a conflict.
func TestProductLeadDashboardPatternsDoNotConflict(t *testing.T) {
	mux := http.NewServeMux()
	noop := func(http.ResponseWriter, *http.Request) {}
	for _, p := range []string{
		"GET /product-work-items/{id}", "POST /product-work-items/search", "POST /product-work-items/{id}/close",
		"POST /product-work-items/reconcile", "GET /product-work-items/dashboard",
		"GET /product-work-items/lead-dashboard", "GET /product-work-items/lead-dashboard/timeseries",
		"GET /product-work-items/lead-dashboard/items", "POST /product-work-items/sla-snapshots",
	} {
		mux.HandleFunc(p, noop)
	}
}
