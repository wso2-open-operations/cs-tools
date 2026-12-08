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

package service

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// outageLiveFixture is the service offerings the outage live tests work on.
// A freshly migrated database has none (the rows come from a synced
// environment), so the tests create their own and remove them afterwards.
type outageLiveFixture struct {
	// Unmonitored are offerings with no cloud monitor: an outage on one does
	// not publish to the status page.
	Unmonitored []string
	// Monitored are offerings with a cloud monitor on an active cloud: an
	// outage that affects one is public and needs the caller's consent.
	Monitored []string
	// Service is a service (not an offering), as a synced affected CI can be.
	Service string
}

// seedOutageLiveFixture creates two unmonitored offerings, two monitored
// offerings (each with a monitor and the active cloud registry row it needs)
// and one service, under ids made from a fixed marker. The rows are removed on
// cleanup. Create it after the test has registered its pool's Close with
// t.Cleanup, so this cleanup (last in, first out) runs while the pool is open,
// and before the test creates any outage: the outages are deleted first.
func seedOutageLiveFixture(t *testing.T, pool *pgxpool.Pool) outageLiveFixture {
	t.Helper()
	ctx := context.Background()
	const marker = "outage-live-fixture"

	cleanup := func() {
		for _, sql := range []string{
			`DELETE FROM outage_affected_ci WHERE ci_id IN (SELECT id FROM service_offering WHERE created_by = $1)`,
			`DELETE FROM cloud_monitor WHERE created_by = $1`,
			`DELETE FROM cloud_registry_offering_weight WHERE cloud_slug IN (SELECT slug FROM cloud_registry WHERE slug LIKE 'outage-live-fixture-%')`,
			`DELETE FROM cloud_registry WHERE slug LIKE 'outage-live-fixture-%'`,
			`DELETE FROM service_offering WHERE created_by = $1`,
			`DELETE FROM service WHERE created_by = $1`,
		} {
			args := []any{}
			if strings.Contains(sql, "$1") {
				args = append(args, marker)
			}
			_, _ = pool.Exec(ctx, sql, args...)
		}
	}
	cleanup()
	t.Cleanup(cleanup)

	mustExec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("seed outage fixture (%.60s): %v", sql, err)
		}
	}
	offering := func(id, name string) string {
		mustExec(`INSERT INTO service_offering (id, created_on, updated_on, created_by, updated_by, name, number)
			VALUES ($1::uuid, NOW(), NOW(), $3, $3, $2, $2)`, id, name, marker)
		return id
	}

	var f outageLiveFixture
	f.Unmonitored = []string{
		offering("0a000000-0000-4000-8000-000000000001", "Outage Live Plain One"),
		offering("0a000000-0000-4000-8000-000000000002", "Outage Live Plain Two"),
	}
	for i, id := range []string{"0a000000-0000-4000-8000-000000000011", "0a000000-0000-4000-8000-000000000012"} {
		key := fmt.Sprintf("outage-live-fixture-%d", i+1)
		offering(id, fmt.Sprintf("Outage Live Monitored %d", i+1))
		mustExec(`INSERT INTO cloud_registry (slug, display_name, offering_key, incident_prefix, is_active)
			VALUES ($1, $2, $1, $3, TRUE)`, key, "Outage Live Cloud "+key[len(key)-1:], "outage live fixture")
		mustExec(`INSERT INTO cloud_monitor (id, created_on, updated_on, created_by, updated_by, name, service_offering_id, cloud_offering, status, is_active)
			VALUES (gen_random_uuid(), NOW(), NOW(), $4, $4, $2, $1::uuid, $3, 'OPERATIONAL'::cloud_monitor_status_enum, TRUE)`,
			id, "Outage Live Monitor "+key[len(key)-1:], key, marker)
		f.Monitored = append(f.Monitored, id)
	}
	f.Service = "0a000000-0000-4000-8000-000000000021"
	mustExec(`INSERT INTO service (id, created_on, updated_on, created_by, updated_by, name, number)
		VALUES ($1::uuid, NOW(), NOW(), $2, $2, 'Outage Live Service', 'OUTAGE-LIVE-SVC')`, f.Service, marker)
	return f
}
