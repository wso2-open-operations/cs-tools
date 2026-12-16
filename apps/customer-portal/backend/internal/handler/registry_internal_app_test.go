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
	"errors"
	"testing"

	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/entity"
)

type fakeRegistryEntity struct {
	entityUserProjectClient
	contacts []entity.ProjectContact
	err      error
}

func (f *fakeRegistryEntity) ListProjectContacts(context.Context, string) ([]entity.ProjectContact, error) {
	return f.contacts, f.err
}

// TestRegistryIsAdminFor: the project's own Admin is a registry admin on every
// project type; a global customer_admin is one everywhere except an Internal
// App Support project.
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
		{"other type, project admin only", "regular_support", []string{"customer_user"}, admin, true},
		{"other type, plain member", "regular_support", []string{"customer_user"}, member, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := NewRegistryHandler(&fakeRegistryEntity{contacts: tc.contacts}, nil, "wso2_admin")
			got := h.isAdminFor(context.Background(), tc.roles, entity.ProjectDetailsView{ID: "p1", SubscriptionType: tc.subType}, "me@example.com")
			if got != tc.want {
				t.Fatalf("isAdminFor = %v; want %v", got, tc.want)
			}
		})
	}
}

// TestRegistryIsAdminFor_ContactReadFailureIsNotAdmin: an unknown answer never
// grants admin, and never blocks the owner-only path.
func TestRegistryIsAdminFor_ContactReadFailureIsNotAdmin(t *testing.T) {
	h := NewRegistryHandler(&fakeRegistryEntity{err: errors.New("boom")}, nil, "wso2_admin")
	project := entity.ProjectDetailsView{ID: "p1", SubscriptionType: "internal_app_support"}
	if h.isAdminFor(context.Background(), []string{"customer_admin"}, project, "me@example.com") {
		t.Fatal("contact read failure must not grant admin")
	}
	if !h.isAdminFor(context.Background(), []string{"wso2_admin"}, project, "me@example.com") {
		t.Fatal("the configured WSO2 admin role must still count")
	}
}
