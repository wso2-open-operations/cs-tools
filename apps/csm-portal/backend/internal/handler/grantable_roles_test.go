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

package handler

import "testing"

// TestResolveGrantableRoles_IncludesIncidentCommenterWhenConfigured pins
// that incident_commenter is a candidate for GET /roles/grantable (and
// therefore the existing "Grant role" admin UI) once its real role name
// resolves to a known Asgardeo role id -- the same shape every other
// grantable role already follows.
func TestResolveGrantableRoles_IncludesIncidentCommenterWhenConfigured(t *testing.T) {
	cfg := testAccessConfig()
	cfg.IncidentCommenter = []string{"test-incident-commenter"}
	ids := map[string]string{"test-incident-commenter": "role-id-incident-commenter"}

	roles := ResolveGrantableRoles(cfg, ids)

	var found *GrantableRole
	for i := range roles {
		if roles[i].Key == "incident_commenter" {
			found = &roles[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("ResolveGrantableRoles = %#v, want an incident_commenter entry", roles)
	}
	if found.RoleID != "role-id-incident-commenter" {
		t.Errorf("RoleID = %q, want the configured id", found.RoleID)
	}
}

// TestResolveGrantableRoles_IncidentCommenterAbsentWithoutAConfiguredID
// pins the "no entry means not wired up here" posture ResolveGrantableRoles
// already documents for every other role: a real name with no matching id
// is simply left out, not an error.
func TestResolveGrantableRoles_IncidentCommenterAbsentWithoutAConfiguredID(t *testing.T) {
	cfg := testAccessConfig()
	cfg.IncidentCommenter = []string{"test-incident-commenter"}

	roles := ResolveGrantableRoles(cfg, map[string]string{})

	for _, r := range roles {
		if r.Key == "incident_commenter" {
			t.Fatalf("ResolveGrantableRoles = %#v, want no incident_commenter entry with no configured id", roles)
		}
	}
}
