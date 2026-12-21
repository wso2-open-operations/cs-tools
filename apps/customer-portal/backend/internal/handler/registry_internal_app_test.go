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
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/entity"
	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/middleware"
	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/registry"
)

type fakeRegistryEntity struct {
	entityUserProjectClient
	contacts []entity.ProjectContact
	err      error
}

func (f *fakeRegistryEntity) ListProjectContacts(context.Context, string) ([]entity.ProjectContact, error) {
	return f.contacts, f.err
}

// TestRegistryIsAdminFor: the account-wide admin roles count everywhere except
// an Internal App Support project; the project's own Admin contact counts there,
// and on other project types only for an INTERNAL-type user.
func TestRegistryIsAdminFor(t *testing.T) {
	admin := []entity.ProjectContact{{Email: "me@example.com", Roles: []string{"ADMIN"}}}
	member := []entity.ProjectContact{{Email: "me@example.com", Roles: []string{"USER"}}}
	in, ext := entity.UserTypeInternal, "EXTERNAL"
	cases := []struct {
		name     string
		subType  string
		userType string
		roles    []string
		contacts []entity.ProjectContact
		want     bool
	}{
		{"internal app, global admin only", "internal_app_support", in, []string{"customer_admin"}, member, false},
		{"internal app, project admin", "internal_app_support", in, []string{"customer_user"}, admin, true},
		{"internal app, wso2 admin role", "internal_app_support", in, []string{"wso2_admin"}, member, true},
		{"other type, global admin", "regular_support", ext, []string{"customer_admin"}, member, true},
		{"other type, internal project admin", "regular_support", in, []string{"customer_user"}, admin, true},
		{"other type, internal plain member", "regular_support", in, []string{"customer_user"}, member, false},
		{"other type, external project admin only", "regular_support", ext, []string{"customer_user"}, admin, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := NewRegistryHandler(&fakeRegistryEntity{contacts: tc.contacts}, nil, "wso2_admin")
			me := entity.GetUserMeResponse{Roles: tc.roles, UserType: tc.userType}
			got := h.isAdminFor(context.Background(), me, entity.ProjectDetailsView{ID: "p1", SubscriptionType: tc.subType}, "me@example.com")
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
	if h.isAdminFor(context.Background(), entity.GetUserMeResponse{Roles: []string{"customer_admin"}}, project, "me@example.com") {
		t.Fatal("contact read failure must not grant admin")
	}
	if !h.isAdminFor(context.Background(), entity.GetUserMeResponse{Roles: []string{"wso2_admin"}}, project, "me@example.com") {
		t.Fatal("the configured WSO2 admin role must still count")
	}
}

// TestRegistryIsAdminFor_ReadOnlyOwnerNeedsAdminContact: a read-only account
// owner is a registry admin only through the project's Admin contact, not
// through a global admin role.
func TestRegistryIsAdminFor_ReadOnlyOwnerNeedsAdminContact(t *testing.T) {
	ctx := entity.WithViewAllReadOnly(context.Background())
	me := entity.GetUserMeResponse{Roles: []string{"customer_admin"}, UserType: entity.UserTypeInternal}
	project := entity.ProjectDetailsView{ID: "p1", SubscriptionType: "regular_support"}
	cases := []struct {
		name     string
		contacts []entity.ProjectContact
		want     bool
	}{
		{"plain contact with a global admin role", []entity.ProjectContact{{Email: "me@example.com", Roles: []string{"USER"}}}, false},
		{"project admin contact", []entity.ProjectContact{{Email: "me@example.com", Roles: []string{"ADMIN"}}}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := NewRegistryHandler(&fakeRegistryEntity{contacts: tc.contacts}, nil, "wso2_admin")
			if got := h.isAdminFor(ctx, me, project, "me@example.com"); got != tc.want {
				t.Fatalf("isAdminFor = %v; want %v", got, tc.want)
			}
		})
	}
}

type fakeTokenRegistry struct {
	registryClient
	token registry.Token
	err   error
}

func (f *fakeTokenRegistry) GetTokenByID(context.Context, string) (registry.Token, error) {
	return f.token, f.err
}

// TestAuthorizeTokenAction_ReadOnlyOwnerSeesOnly403 checks that a read-only
// owner cannot tell a missing token from a malformed one: both are 403,
// while any other caller still gets the specific error.
func TestAuthorizeTokenAction_ReadOnlyOwnerSeesOnly403(t *testing.T) {
	cases := []struct {
		name     string
		token    registry.Token
		err      error
		readOnly bool
		want     int
	}{
		{"lookup fails, read-only owner", registry.Token{}, errors.New("not found"), true, http.StatusForbidden},
		{"bad description, read-only owner", registry.Token{Description: "bad"}, nil, true, http.StatusForbidden},
		{"bad description, other caller", registry.Token{Description: "bad"}, nil, false, http.StatusInternalServerError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := NewRegistryHandler(&fakeRegistryEntity{}, &fakeTokenRegistry{token: tc.token, err: tc.err}, "wso2_admin")
			req := httptest.NewRequest(http.MethodDelete, "/registry-tokens/t1", nil)
			if tc.readOnly {
				req = req.WithContext(entity.WithViewAllReadOnly(req.Context()))
			}
			rec := httptest.NewRecorder()
			h.authorizeTokenAction(rec, req, &middleware.UserInfo{UserID: "u1", Email: "me@example.com"}, "t1", "delete")
			if rec.Code != tc.want {
				t.Fatalf("status = %d; want %d", rec.Code, tc.want)
			}
		})
	}
}
