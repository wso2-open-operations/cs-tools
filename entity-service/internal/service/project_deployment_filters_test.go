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
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

func TestValidateProjectDeploymentFilters(t *testing.T) {
	const id = "11111111-1111-4111-8111-111111111111"
	tooMany := make([]string, maxProjectDeploymentFilterValues+1)
	for i := range tooMany {
		tooMany[i] = id
	}
	for name, tc := range map[string]struct {
		req     domain.SearchProjectsRequest
		wantErr string // "" = valid
	}{
		"nothing set":                  {domain.SearchProjectsRequest{}, ""},
		"all three, valid":             {domain.SearchProjectsRequest{ProductIDs: []string{id}, ProductVersionIDs: []string{id}, DeploymentTypes: []string{"primary_production", "qa"}}, ""},
		"types are case-insensitive":   {domain.SearchProjectsRequest{DeploymentTypes: []string{"QA", " Uat ", "PRIMARY_PRODUCTION"}}, ""},
		"every known type":             {domain.SearchProjectsRequest{DeploymentTypes: []string{"primary_production", "staging", "qa", "stress", "uat", "development"}}, ""},
		"a product id that is no uuid": {domain.SearchProjectsRequest{ProductIDs: []string{"not-a-uuid"}}, "productIds"},
		"a version id that is no uuid": {domain.SearchProjectsRequest{ProductVersionIDs: []string{id, "5.2.0"}}, "productVersionIds"},
		"an unknown type":              {domain.SearchProjectsRequest{DeploymentTypes: []string{"production"}}, "deploymentTypes"},
		"an empty type":                {domain.SearchProjectsRequest{DeploymentTypes: []string{""}}, "deploymentTypes"},
		"too many products":            {domain.SearchProjectsRequest{ProductIDs: tooMany}, "productIds"},
		"too many types":               {domain.SearchProjectsRequest{DeploymentTypes: make([]string, maxProjectDeploymentFilterValues+1)}, "deploymentTypes"},
	} {
		err := validateProjectDeploymentFilters(tc.req)
		switch {
		case tc.wantErr == "" && err != nil:
			t.Errorf("%s: unexpected error %v", name, err)
		case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)):
			t.Errorf("%s: error = %v, want one naming %q", name, err, tc.wantErr)
		}
	}
}

// The checks run as part of the project search validation, so a bad value is a
// 400 before anything reaches the database.
func TestValidateProjectSearchFilters_RejectsABadDeploymentFilter(t *testing.T) {
	req := domain.SearchProjectsRequest{SortOrder: "desc", DeploymentTypes: []string{"nonsense"}}
	if err := validateProjectSearchFilters(req); err == nil || !strings.Contains(err.Error(), "deploymentTypes") {
		t.Fatalf("error = %v, want a deploymentTypes validation error", err)
	}
}
