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
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// The health filter is on both lists: the organisation list matches an
// organisation with any pairing in a state, the registration list the row's own.
func TestHealthFilterInBothLists(t *testing.T) {
	f := &domain.OrganizationSearchFilters{HealthStates: []domain.HealthState{domain.HealthSuspended}}
	for _, c := range []struct {
		name  string
		conds func(*argBuilder) []string
		want  string
	}{
		{"organisations", func(b *argBuilder) []string { return buildConditions(f, b) }, "EXISTS (SELECT 1 FROM plg_org_platform op"},
		{"registrations", func(b *argBuilder) []string { return buildRegistrationConditions(f, b) }, "v.health_state::TEXT = ANY("},
	} {
		b := &argBuilder{}
		conds := strings.Join(c.conds(b), " AND ")
		if !strings.Contains(conds, c.want) || !strings.Contains(conds, "health_state::TEXT = ANY(") {
			t.Errorf("%s: no health condition in %q", c.name, conds)
		}
		if args := b.list(); len(args) != 1 {
			t.Fatalf("%s: args = %v, want the one health list", c.name, args)
		}
	}
	// No health filter adds nothing.
	b := &argBuilder{}
	if conds := buildRegistrationConditions(&domain.OrganizationSearchFilters{}, b); len(conds) != 0 || len(b.list()) != 0 {
		t.Errorf("an empty filter built %v %v", conds, b.list())
	}
}
