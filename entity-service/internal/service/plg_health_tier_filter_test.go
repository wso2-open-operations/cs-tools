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

// TestValidateOrganizationFiltersChecksHealthAndTier: the health filter and the
// tier and health values every PLG search shares.
func TestValidateOrganizationFiltersChecksHealthAndTier(t *testing.T) {
	for _, c := range []struct {
		name    string
		filters domain.OrganizationSearchFilters
		want    string // "" for accepted
	}{
		{"suspended health", domain.OrganizationSearchFilters{HealthStates: []domain.HealthState{domain.HealthSuspended}}, ""},
		{"every health value", domain.OrganizationSearchFilters{HealthStates: domain.HealthStateOrder}, ""},
		{"enterprise tier", domain.OrganizationSearchFilters{SubscriptionTiers: []domain.SubscriptionTier{domain.TierEnterprise}}, ""},
		{"an unknown health", domain.OrganizationSearchFilters{HealthStates: []domain.HealthState{"ASLEEP"}}, "healthState"},
		{"an unknown tier", domain.OrganizationSearchFilters{SubscriptionTiers: []domain.SubscriptionTier{"GOLD"}}, "subscriptionTier"},
	} {
		err := validateOrganizationFilters(&c.filters)
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: err = %v, want accepted", c.name, err)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: err = %v, want one mentioning %q", c.name, err, c.want)
		}
	}
}

// Suspended is a status, not a risk: it offers the playbooks a healthy pairing does.
func TestSuspendedIsNotAtRisk(t *testing.T) {
	if domain.HealthSuspended == domain.HealthAtRisk {
		t.Fatal("suspended must not be at risk")
	}
	for _, k := range domain.ApplicablePlaybookTypes(domain.HealthSuspended) {
		if k == domain.PlaybookRecovery {
			t.Errorf("a suspended pairing is offered the recovery playbook")
		}
	}
}
