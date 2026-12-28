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

package repository

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// The incident list carries each incident's service, null for one without.
// Run with ENTITY_TEST_DATABASE_URL; seeded rows are deleted after.
const (
	issService       = "4b222222-0000-0000-0000-0000000000a1"
	issWithService   = "4b222222-0000-0000-0000-0000000000b1"
	issWithoutSvc    = "4b222222-0000-0000-0000-0000000000b2"
	issNumberPattern = "INC-ISS-%"
)

func TestSearchIncidentsReturnsService(t *testing.T) {
	dsn := os.Getenv("ENTITY_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("ENTITY_TEST_DATABASE_URL not set")
	}
	ctx := WithSystemIdentity(context.Background())
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	cleanup := func() {
		for _, q := range []string{
			`DELETE FROM work_item WHERE number LIKE '` + issNumberPattern + `'`,
			`DELETE FROM service WHERE id = '` + issService + `'`,
		} {
			if _, err := pool.Exec(context.Background(), q); err != nil {
				t.Errorf("CLEANUP FAILED (%s): %v", q, err)
			}
		}
	}
	cleanup()
	t.Cleanup(func() { cleanup(); pool.Close() })
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	exec(`INSERT INTO service (id, created_on, updated_on, created_by, updated_by, name, number)
	      VALUES ($1, NOW(), NOW(), 't', 't', 'Incident list service (test)', 'SVC-ISS-A')`, issService)
	for _, row := range []struct{ id, number, service string }{
		{issWithService, "INC-ISS-1", issService},
		{issWithoutSvc, "INC-ISS-2", ""},
	} {
		exec(`INSERT INTO work_item (id, created_on, updated_on, created_by, updated_by, number, subject, type)
		      VALUES ($1, NOW(), NOW(), 't', 't', $2, 'service column test', 'INCIDENT')`, row.id, row.number)
		exec(`INSERT INTO incident (id, category, impact, urgency, priority, service_id)
		      VALUES ($1, 'NETWORK', 'LOW', 'LOW', 'LOW', NULLIF($2, '')::uuid)`, row.id, row.service)
	}

	repo := NewIncidentRepository(NewScoped(pool))
	req := domain.SearchIncidentsRequest{
		Filters:    domain.SearchIncidentsFilters{SearchQuery: "INC-ISS-"},
		Pagination: domain.Pagination{Limit: 20},
	}
	views, total, err := repo.SearchIncidents(ctx, req, nil, nil, nil, nil, nil, nil, nil, nil)
	if err != nil {
		t.Fatalf("SearchIncidents: %v", err)
	}
	if total != 2 || len(views) != 2 {
		t.Fatalf("got %d rows, total %d, want both seeded incidents", len(views), total)
	}
	for _, v := range views {
		switch *v.Number {
		case "INC-ISS-1":
			if v.Service == nil || v.Service.ID != issService || v.Service.Name != "Incident list service (test)" {
				t.Errorf("INC-ISS-1 service = %+v, want the seeded service with its name", v.Service)
			}
		case "INC-ISS-2":
			if v.Service != nil {
				t.Errorf("INC-ISS-2 has no service, got %+v", v.Service)
			}
		}
	}

	// The count query shares the joins: filtering by the service still counts one.
	_, total, err = repo.SearchIncidents(ctx, req, nil, nil, []string{issService}, nil, nil, nil, nil, nil)
	if err != nil || total != 1 {
		t.Errorf("filtered by the service: total %d err %v, want 1", total, err)
	}
}
