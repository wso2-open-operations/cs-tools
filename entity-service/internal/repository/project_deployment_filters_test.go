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
	"slices"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

const (
	productA = "11111111-1111-4111-8111-111111111111"
	productB = "22222222-2222-4222-8222-222222222222"
	versionA = "33333333-3333-4333-8333-333333333333"
)

func whereFor(t *testing.T, req domain.SearchProjectsRequest, scope SearchScope) (string, []any) {
	t.Helper()
	where, args, _, err := buildProjectSearchWhere(req, scope)
	if err != nil {
		t.Fatalf("buildProjectSearchWhere: %v", err)
	}
	return where, args
}

// Product, version and deployment type are ONE correlated EXISTS, so they hold for
// the same deployment, and only active deployments and deployed products count.
func TestProjectSearchWhere_ProductVersionAndDeploymentTypeMatchTheSameDeployment(t *testing.T) {
	where, args := whereFor(t, domain.SearchProjectsRequest{
		ProductIDs:        []string{productA, productB},
		ProductVersionIDs: []string{versionA},
		DeploymentTypes:   []string{"primary_production", "QA"},
	}, SearchScope{Unrestricted: true})

	want := " AND EXISTS (SELECT 1 FROM deployment d JOIN deployed_product dp ON dp.deployment_id = d.id" +
		" WHERE d.project_id = p.id AND COALESCE(d.is_active, TRUE) AND COALESCE(dp.active, TRUE)" +
		" AND dp.product_id = ANY($1::uuid[]) AND dp.version_id = ANY($2::uuid[]) AND d.type::text = ANY($3::text[]))"
	if !strings.Contains(where, want) {
		t.Fatalf("where = %q\nwant it to contain %q", where, want)
	}
	if strings.Count(where, "EXISTS") != 1 {
		t.Fatalf("the three filters must share one EXISTS: %q", where)
	}
	if len(args) != 3 {
		t.Fatalf("args = %v, want 3", args)
	}
	if got, _ := args[0].([]string); !slices.Equal(got, []string{productA, productB}) {
		t.Errorf("product ids arg = %v", args[0])
	}
	if got, _ := args[1].([]string); !slices.Equal(got, []string{versionA}) {
		t.Errorf("version ids arg = %v", args[1])
	}
	if got, _ := args[2].([]string); !slices.Equal(got, []string{"PRIMARY_PRODUCTION", "QA"}) {
		t.Errorf("deployment types must be bound upper-cased to the enum's labels, got %v", args[2])
	}
}

// A request must never put a value into the SQL text.
func TestProjectSearchWhere_ValuesAreBoundNeverWritten(t *testing.T) {
	where, _ := whereFor(t, domain.SearchProjectsRequest{
		ProductIDs: []string{productA}, ProductVersionIDs: []string{versionA}, DeploymentTypes: []string{"qa"},
	}, SearchScope{Unrestricted: true})
	for _, v := range []string{productA, versionA, "QA", "qa"} {
		if strings.Contains(where, v) {
			t.Fatalf("value %q leaked into the SQL text: %q", v, where)
		}
	}
}

// Only a deployment type: the project needs an active deployment of that type,
// with no product, so the deployed_product join is left out.
func TestProjectSearchWhere_DeploymentTypeAloneDoesNotNeedAProduct(t *testing.T) {
	where, args := whereFor(t, domain.SearchProjectsRequest{DeploymentTypes: []string{"uat"}}, SearchScope{Unrestricted: true})
	if strings.Contains(where, "deployed_product") {
		t.Fatalf("a deployment type alone must not join deployed_product: %q", where)
	}
	if !strings.Contains(where, "d.type::text = ANY($1::text[])") || len(args) != 1 {
		t.Fatalf("where = %q args = %v", where, args)
	}
}

// Product or version alone still needs the deployed product (and its deployment).
func TestProjectSearchWhere_ProductAloneAndVersionAlone(t *testing.T) {
	where, _ := whereFor(t, domain.SearchProjectsRequest{ProductIDs: []string{productA}}, SearchScope{Unrestricted: true})
	if !strings.Contains(where, "JOIN deployed_product dp") || strings.Contains(where, "version_id") || strings.Contains(where, "d.type") {
		t.Fatalf("product only: %q", where)
	}
	where, _ = whereFor(t, domain.SearchProjectsRequest{ProductVersionIDs: []string{versionA}}, SearchScope{Unrestricted: true})
	if !strings.Contains(where, "dp.version_id = ANY($1::uuid[])") || strings.Contains(where, "dp.product_id") {
		t.Fatalf("version only: %q", where)
	}
}

// No filter: no EXISTS at all, so a request that does not use it is unchanged.
func TestProjectSearchWhere_NoDeploymentFilterAddsNothing(t *testing.T) {
	where, args := whereFor(t, domain.SearchProjectsRequest{}, SearchScope{Unrestricted: true})
	if strings.Contains(where, "EXISTS") || strings.Contains(where, "deployment") || len(args) != 0 {
		t.Fatalf("where = %q args = %v, want nothing added", where, args)
	}
}

// With a caller scope the scope predicate keeps $1 and the filters follow it, in
// order, so the arguments line up with their placeholders.
func TestProjectSearchWhere_PlaceholdersFollowTheScope(t *testing.T) {
	where, args := whereFor(t, domain.SearchProjectsRequest{
		SearchQuery: "x", ProductIDs: []string{productA}, DeploymentTypes: []string{"qa"},
	}, SearchScope{ProjectIDs: []string{"p1"}})
	// $1 scope ids, $2 search pattern, $3 product ids, $4 deployment types.
	if len(args) != 4 || !strings.Contains(where, "dp.product_id = ANY($3::uuid[])") || !strings.Contains(where, "d.type::text = ANY($4::text[])") {
		t.Fatalf("where = %q args = %v", where, args)
	}
}
