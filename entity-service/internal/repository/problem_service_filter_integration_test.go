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
	"sort"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// The service filter on problem search matches a problem's own service, else
// its primary incident's, and a problem created from an incident takes that
// incident's service. Run with ENTITY_TEST_DATABASE_URL; seeded rows are deleted after.
const (
	psfServiceA   = "4a111111-0000-0000-0000-0000000000a1"
	psfServiceB   = "4a111111-0000-0000-0000-0000000000a2"
	psfIncident   = "4a111111-0000-0000-0000-0000000000b1"
	psfOwnA       = "4a111111-0000-0000-0000-0000000000c1"
	psfViaInc     = "4a111111-0000-0000-0000-0000000000c2"
	psfOwnB       = "4a111111-0000-0000-0000-0000000000c3"
	psfNoService  = "4a111111-0000-0000-0000-0000000000c4"
	psfNumberStem = "PRB-PSF-"
)

func TestProblemServiceFilterIntegration(t *testing.T) {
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
			`DELETE FROM work_item WHERE number LIKE '` + psfNumberStem + `%' OR id = '` + psfIncident + `'`,
			`DELETE FROM service WHERE id IN ('` + psfServiceA + `', '` + psfServiceB + `')`,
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
	      VALUES ($1, NOW(), NOW(), 't', 't', 'Service A (test)', 'SVC-PSF-A'), ($2, NOW(), NOW(), 't', 't', 'Service B (test)', 'SVC-PSF-B')`, psfServiceA, psfServiceB)
	exec(`INSERT INTO work_item (id, created_on, updated_on, created_by, updated_by, number, subject, type)
	      VALUES ($1, NOW(), NOW(), 't', 't', 'PRB-PSF-INC', 'incident', 'INCIDENT')`, psfIncident)
	exec(`INSERT INTO incident (id, category, impact, urgency, priority, service_id) VALUES ($1, 'NETWORK', 'LOW', 'LOW', 'LOW', $2)`, psfIncident, psfServiceA)

	type seed struct{ id, num, own, incident string }
	for _, p := range []seed{
		{psfOwnA, "PRB-PSF-1", psfServiceA, ""},
		{psfViaInc, "PRB-PSF-2", "", psfIncident},
		{psfOwnB, "PRB-PSF-3", psfServiceB, ""},
		{psfNoService, "PRB-PSF-4", "", ""},
	} {
		exec(`INSERT INTO work_item (id, created_on, updated_on, created_by, updated_by, number, subject, type)
		      VALUES ($1, NOW(), NOW(), 't', 't', $2, 'service filter test', 'PROBLEM')`, p.id, p.num)
		exec(`INSERT INTO problem (id, state, is_active, opened_on, service_id, incident_id)
		      VALUES ($1, 'NEW', TRUE, NOW(), NULLIF($2, '')::uuid, NULLIF($3, '')::uuid)`, p.id, p.own, p.incident)
	}
	repo := NewProblemRepository(NewScoped(pool))
	search := func(services ...string) ([]domain.SearchProblemView, int) {
		t.Helper()
		req := domain.SearchProblemsRequest{Filters: domain.SearchProblemsFilters{SearchQuery: "PRB-PSF-"}, Pagination: domain.Pagination{Limit: 20}}
		views, total, err := repo.SearchProblems(ctx, req, nil, nil, nil, services)
		if err != nil {
			t.Fatalf("SearchProblems: %v", err)
		}
		return views, total
	}
	numbers := func(views []domain.SearchProblemView) []string {
		var out []string
		for _, v := range views {
			if v.Number != nil && *v.Number != "PRB-PSF-INC" {
				out = append(out, *v.Number)
			}
		}
		sort.Strings(out)
		return out
	}
	equal := func(a, b []string) bool {
		if len(a) != len(b) {
			return false
		}
		for i := range a {
			if a[i] != b[i] {
				return false
			}
		}
		return true
	}

	views, total := search(psfServiceA)
	if got := numbers(views); total != 2 || !equal(got, []string{"PRB-PSF-1", "PRB-PSF-2"}) {
		t.Fatalf("service A: total %d numbers %v, want its own problem and the one through its incident", total, got)
	}
	for _, v := range views {
		if v.Service == nil || v.Service.ID != psfServiceA || v.Service.Name != "Service A (test)" {
			t.Errorf("%s service = %+v, want Service A", *v.Number, v.Service)
		}
	}
	if views, total := search(psfServiceB); total != 1 || !equal(numbers(views), []string{"PRB-PSF-3"}) {
		t.Errorf("service B: total %d numbers %v, want only PRB-PSF-3", total, numbers(views))
	}
	if views, total := search(psfServiceA, psfServiceB); total != 3 {
		t.Errorf("both services: total %d (%v), want 3", total, numbers(views))
	}
	views, total = search()
	if total != 4 {
		t.Errorf("no service filter: total %d, want 4", total)
	}
	for _, v := range views {
		if *v.Number == "PRB-PSF-4" && v.Service != nil {
			t.Errorf("a problem with no service anywhere must show none, got %+v", v.Service)
		}
	}

	// A problem created from an incident takes its service.
	inc := psfIncident
	created, err := repo.CreateProblem(ctx, domain.CreateProblemRequest{Subject: "from an incident", PrimaryIncidentID: &inc},
		"t@example.com", ProblemPriorityFields{Priority: "LOW", Impact: "LOW", Urgency: "LOW"})
	if err != nil {
		t.Fatalf("CreateProblem: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM work_item WHERE id = $1`, created.ID)
	})
	var svc *string
	if err := pool.QueryRow(ctx, `SELECT service_id::text FROM problem WHERE id = $1`, created.ID).Scan(&svc); err != nil {
		t.Fatalf("read created problem: %v", err)
	}
	if svc == nil || *svc != psfServiceA {
		t.Errorf("created problem service_id = %v, want the incident's service", svc)
	}
}
