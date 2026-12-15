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

import (
	"context"
	"testing"

	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend-v2/internal/entity"
)

type fakeRegistryEntity struct {
	entityUserProjectClient
	contacts []entity.ProjectContact
}

func (f *fakeRegistryEntity) ListProjectContacts(context.Context, string) ([]entity.ProjectContact, error) {
	return f.contacts, nil
}

// TestRegistryIsAdminFor: on an Internal App Support project a global
// customer_admin is not a registry admin; the project's own Admin is. Other
// project types keep the role-based answer.
func TestRegistryIsAdminFor(t *testing.T) {
	admin := []entity.ProjectContact{{Email: "me@example.com", Roles: []string{"ADMIN"}}}
	member := []entity.ProjectContact{{Email: "me@example.com", Roles: []string{"USER"}}}
	cases := []struct {
		name     string
		subType  string
		roles    []string
		contacts []entity.ProjectContact
		want     bool
	}{
		{"internal, global admin only", "internal_app_support", []string{"customer_admin"}, member, false},
		{"internal, project admin", "internal_app_support", []string{"customer_user"}, admin, true},
		{"internal, wso2 admin role", "internal_app_support", []string{"wso2_admin"}, member, true},
		{"other type, global admin", "regular_support", []string{"customer_admin"}, member, true},
		{"other type, project admin only", "regular_support", []string{"customer_user"}, admin, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := NewRegistryHandler(&fakeRegistryEntity{contacts: tc.contacts}, nil, "wso2_admin")
			got, err := h.isAdminFor(context.Background(), tc.roles, entity.ProjectDetailsView{ID: "p1", SubscriptionType: tc.subType}, "me@example.com")
			if err != nil || got != tc.want {
				t.Fatalf("isAdminFor = %v, %v; want %v", got, err, tc.want)
			}
		})
	}
}
