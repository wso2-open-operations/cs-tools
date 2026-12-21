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

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/scim"
)

type getUserAsgardeoIDResponse struct {
	AsgardeoUserID   *string  `json:"asgardeoUserId"`
	CsmPlatformRoles []string `json:"csmPlatformRoles"`
}

func getUserAs(t *testing.T, h *UsersHandler, id string) *httptest.ResponseRecorder {
	t.Helper()
	r := withUser(httptest.NewRequest(http.MethodGet, "/users/"+id, nil))
	r.SetPathValue("id", id)
	w := httptest.NewRecorder()
	h.GetUser(w, r)
	assertStatus(t, w, http.StatusOK)
	return w
}

// TestGetUser_AsgardeoUserID_StaffGetsTheIDFromTheSearchItAlreadyMakes: the
// SCIM search that resolves a staff member's roles already knows their
// Asgardeo UUID, so the profile reports it, and still does when the role read
// that follows fails (support can copy it either way).
func TestGetUser_AsgardeoUserID_StaffGetsTheIDFromTheSearchItAlreadyMakes(t *testing.T) {
	const id = "11111111-1111-1111-1111-111111111111"
	const scimUserID = "scim-user-1"
	entity := &mockEntityUserClient{
		getUserFn: func(_ context.Context, _ string) ([]byte, error) {
			return []byte(`{"id":"` + id + `","email":"staff@wso2.com","userType":"internal"}`), nil
		},
	}

	t.Run("with roles", func(t *testing.T) {
		h := NewUsersHandler(&mockSCIMClient{
			searchUserFn: func(_ context.Context, _ string) (*scim.UserInfo, error) {
				return &scim.UserInfo{ID: scimUserID}, nil
			},
			getUserByIDFn: func(_ context.Context, _ string) (scim.UserAssignments, error) {
				return scim.UserAssignments{Roles: []scim.RoleAssignment{{ID: "test-admin-id", Name: "test-admin"}}}, nil
			},
		}, entity, testDirectory(t), nil).WithAccessGuard(newAccessGuardForCSMRoles())

		got := decodeJSON[getUserAsgardeoIDResponse](t, getUserAs(t, h, id))
		if got.AsgardeoUserID == nil || *got.AsgardeoUserID != scimUserID {
			t.Errorf("asgardeoUserId = %v, want %q", got.AsgardeoUserID, scimUserID)
		}
		if len(got.CsmPlatformRoles) != 1 {
			t.Errorf("csmPlatformRoles = %v, want the role read unchanged", got.CsmPlatformRoles)
		}
	})

	t.Run("role read fails", func(t *testing.T) {
		h := NewUsersHandler(&mockSCIMClient{
			searchUserFn: func(_ context.Context, _ string) (*scim.UserInfo, error) {
				return &scim.UserInfo{ID: scimUserID}, nil
			},
			getUserByIDFn: func(_ context.Context, _ string) (scim.UserAssignments, error) {
				return scim.UserAssignments{}, errors.New("scim down")
			},
		}, entity, testDirectory(t), nil).WithAccessGuard(newAccessGuardForCSMRoles())

		got := decodeJSON[getUserAsgardeoIDResponse](t, getUserAs(t, h, id))
		if got.AsgardeoUserID == nil || *got.AsgardeoUserID != scimUserID {
			t.Errorf("asgardeoUserId = %v, want %q even though the roles failed", got.AsgardeoUserID, scimUserID)
		}
		if got.CsmPlatformRoles != nil {
			t.Errorf("csmPlatformRoles = %v, want it absent", got.CsmPlatformRoles)
		}
	})

	t.Run("no staff account found", func(t *testing.T) {
		h := NewUsersHandler(&mockSCIMClient{
			searchUserFn: func(_ context.Context, _ string) (*scim.UserInfo, error) { return nil, nil },
		}, entity, testDirectory(t), nil).WithAccessGuard(newAccessGuardForCSMRoles())

		got := decodeJSON[getUserAsgardeoIDResponse](t, getUserAs(t, h, id))
		if got.AsgardeoUserID != nil {
			t.Errorf("asgardeoUserId = %q, want it absent", *got.AsgardeoUserID)
		}
	})
}

// TestGetUser_AsgardeoUserID_ExternalContactGetsTheID: an external contact's ID
// comes from the external org lookup, and is absent when they have no account.
func TestGetUser_AsgardeoUserID_ExternalContactGetsTheID(t *testing.T) {
	const id = "11111111-1111-1111-1111-111111111111"
	entity := &mockEntityUserClient{
		getUserFn: func(_ context.Context, _ string) ([]byte, error) {
			return []byte(`{"id":"` + id + `","email":"contact@example.com","userType":"external"}`), nil
		},
	}

	t.Run("account found", func(t *testing.T) {
		h := NewUsersHandler(&mockSCIMClient{
			searchExternalUserFn: func(_ context.Context, _ string) (*scim.ExternalUserInfo, error) {
				return &scim.ExternalUserInfo{ID: "external-user-1", Exists: true}, nil
			},
		}, entity, testDirectory(t), nil)

		got := decodeJSON[getUserAsgardeoIDResponse](t, getUserAs(t, h, id))
		if got.AsgardeoUserID == nil || *got.AsgardeoUserID != "external-user-1" {
			t.Errorf("asgardeoUserId = %v, want external-user-1", got.AsgardeoUserID)
		}
	})

	t.Run("no account", func(t *testing.T) {
		h := NewUsersHandler(&mockSCIMClient{
			searchExternalUserFn: func(_ context.Context, _ string) (*scim.ExternalUserInfo, error) {
				return &scim.ExternalUserInfo{Exists: false}, nil
			},
		}, entity, testDirectory(t), nil)

		got := decodeJSON[getUserAsgardeoIDResponse](t, getUserAs(t, h, id))
		if got.AsgardeoUserID != nil {
			t.Errorf("asgardeoUserId = %q, want it absent when there is no account", *got.AsgardeoUserID)
		}
	})
}
