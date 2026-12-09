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
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/config"
)

// TestSreAlertRoutesAreInternalOnly pins the access guard on the routes that read the alert table: the alert list and
// page, and an incident's deployment panel. It sends each route an anonymous request through the real router: the
// guard answers 401 before the handler runs (the pool points at nothing, so a handler that ran would fail with a
// database error, never a 401), and a route that is missing answers 404. Alerts are internal only; row-level
// security (migration 100029) is the second layer, pinned by
// TestSreAlertRepositoryIntegration_DeploymentAlertsHiddenWithoutInternalIdentity.
func TestSreAlertRoutesAreInternalOnly(t *testing.T) {
	pool, err := pgxpool.New(context.Background(), "postgres://entity:entity@127.0.0.1:1/entity?sslmode=disable")
	if err != nil {
		t.Fatalf("build pool: %v", err)
	}
	t.Cleanup(pool.Close)
	cfg := &config.Config{DataSource: config.DataSourcePostgres}
	withTestAuth(t, cfg)
	router, _ := NewRouter(pool, cfg)
	const id = "22222222-0000-4000-8000-0000000000c1"
	for _, rt := range []struct{ method, path string }{
		{http.MethodPost, "/sre-alerts/search"},
		{http.MethodGet, "/sre-alerts/facets"},
		{http.MethodGet, "/sre-alerts/" + id},
		{http.MethodGet, "/incidents/" + id + "/deployment-alerts"},
	} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(rt.method, rt.path, strings.NewReader(`{}`)))
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s without an internal identity = %d (%s), want 401 from internalOnly", rt.method, rt.path, rec.Code, strings.TrimSpace(rec.Body.String()))
		}
	}
}
