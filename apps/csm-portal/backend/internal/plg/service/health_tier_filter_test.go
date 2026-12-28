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
	"testing"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/plg/domain"
)

// The organisation and registration lists filter by health and tier, and accept
// the Suspended and Enterprise tiers.
func TestValidateSearchFiltersHealthAndTier(t *testing.T) {
	for _, c := range []struct {
		name string
		f    domain.OrganizationSearchFilters
		ok   bool
	}{
		{"suspended tier", domain.OrganizationSearchFilters{SubscriptionTiers: []domain.SubscriptionTier{domain.TierSuspended}}, true},
		{"suspended is not a health", domain.OrganizationSearchFilters{HealthStates: []domain.HealthState{"SUSPENDED"}}, false},
		{"enterprise", domain.OrganizationSearchFilters{SubscriptionTiers: []domain.SubscriptionTier{domain.TierEnterprise}}, true},
		{"every health value", domain.OrganizationSearchFilters{HealthStates: domain.HealthStateOrder}, true},
		{"unknown health", domain.OrganizationSearchFilters{HealthStates: []domain.HealthState{"ASLEEP"}}, false},
		{"unknown tier", domain.OrganizationSearchFilters{SubscriptionTiers: []domain.SubscriptionTier{"GOLD"}}, false},
	} {
		if err := validateSearchFilters(&c.f); (err == nil) != c.ok {
			t.Errorf("%s: err = %v, want ok=%v", c.name, err, c.ok)
		}
	}
}
