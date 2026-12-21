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

// Integration test: the onboarding package price on the project detail is
// shown to internal callers only. Runs against a real, migrated Postgres,
// skipped without CASE_STATS_TEST_DSN.
//
//	CASE_STATS_TEST_DSN=postgres://... go test ./internal/repository/ -run ProjectOnboardingPriceIntegration

package repository_test

import (
	"context"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

const (
	oppProject = "92000000-0000-0000-0000-0000000000a1"
	oppOpp     = "92000000-0000-0000-0000-0000000000b1"
	oppLink    = "92000000-0000-0000-0000-0000000000c1"
	oppLine    = "92000000-0000-0000-0000-0000000000d1"
	oppNoPrice = "92000000-0000-0000-0000-0000000000a2"
)

func TestProjectOnboardingPriceIntegration(t *testing.T) {
	pool := caseStatsPool(t)
	ctx := repository.WithSystemIdentity(context.Background())

	cleanup := func() {
		_, _ = pool.Exec(ctx, `DELETE FROM sf_opportunity_product WHERE id = $1`, oppLine)
		_, _ = pool.Exec(ctx, `DELETE FROM sf_opportunity_link WHERE id = $1`, oppLink)
		_, _ = pool.Exec(ctx, `DELETE FROM sf_opportunity WHERE id = $1`, oppOpp)
		_, _ = pool.Exec(ctx, `DELETE FROM project WHERE id IN ($1,$2)`, oppProject, oppNoPrice)
	}
	cleanup()
	t.Cleanup(cleanup)

	mustExec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("seed (%.80s): %v", sql, err)
		}
	}
	for id, key := range map[string]string{oppProject: "OPPRICE", oppNoPrice: "OPNOPRICE"} {
		mustExec(`INSERT INTO project (id, created_on, updated_on, created_by, updated_by, key, name, sf_id)
			VALUES ($1, now(), now(), 'opp-test', 'opp-test', $2::text, $2::text, 'sf-'||$2::text)`, id, key)
	}
	mustExec(`INSERT INTO sf_opportunity (id, created_on, updated_on, created_by, updated_by, sf_id, name)
		VALUES ($1, now(), now(), 'opp-test', 'opp-test', 'sf-opp-price', 'Onboarding')`, oppOpp)
	mustExec(`INSERT INTO sf_opportunity_link (id, created_on, updated_on, created_by, updated_by, link_sf_id, opportunity_id, project_id)
		VALUES ($1, now(), now(), 'opp-test', 'opp-test', 'sf-link-price', $2, $3)`, oppLink, oppOpp, oppProject)
	mustExec(`INSERT INTO sf_opportunity_product (id, created_on, updated_on, created_by, updated_by, line_item_sf_id, opportunity_id,
			product_name, total_price, service_start_date, service_end_date)
		VALUES ($1, now(), now(), 'opp-test', 'opp-test', 'sf-line-price', $2,
			'WSO2 Onboarding Services', 12500.50, CURRENT_DATE - 10, CURRENT_DATE + 90)`, oppLine, oppOpp)

	repo := repository.NewProjectRepository(repository.NewScoped(pool))

	cases := []struct {
		name    string
		project string
		scope   repository.SearchScope
		want    *float64
	}{
		{"internal portal caller sees the price", oppProject, repository.SearchScope{Unrestricted: true}, oppPtr(12500.50)},
		{"staff through the customer portal does not", oppProject, repository.SearchScope{Unrestricted: true, ViaCustomerPortal: true}, nil},
		{"a restricted customer does not", oppProject, repository.SearchScope{ProjectIDs: []string{oppProject}}, nil},
		{"a project with no onboarding line has none", oppNoPrice, repository.SearchScope{Unrestricted: true}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v, err := repo.GetProjectByID(ctx, c.project, c.scope)
			if err != nil {
				t.Fatalf("GetProjectByID: %v", err)
			}
			switch {
			case c.want == nil && v.OnboardingPackagePrice != nil:
				t.Errorf("price = %v, want none", *v.OnboardingPackagePrice)
			case c.want != nil && v.OnboardingPackagePrice == nil:
				t.Errorf("price = none, want %v", *c.want)
			case c.want != nil && *v.OnboardingPackagePrice != *c.want:
				t.Errorf("price = %v, want %v", *v.OnboardingPackagePrice, *c.want)
			}
		})
	}
}

func oppPtr(v float64) *float64 { return &v }
