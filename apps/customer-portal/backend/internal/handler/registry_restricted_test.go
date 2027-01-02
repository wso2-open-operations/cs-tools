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
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/entity"
	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/middleware"
	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/registry"
)

// fakeProjectStateEntity answers the three reads authorizeTokenAction makes, with a
// project in the given closure state.
type fakeProjectStateEntity struct {
	entityUserProjectClient
	state string
}

func (f *fakeProjectStateEntity) GetMe(context.Context) (entity.GetUserMeResponse, error) {
	return entity.GetUserMeResponse{Roles: []string{"customer_user"}, UserType: "EXTERNAL"}, nil
}

func (f *fakeProjectStateEntity) GetProject(_ context.Context, id string) (entity.ProjectDetailsView, error) {
	p := entity.ProjectDetailsView{ID: id}
	if f.state != "" {
		state := f.state
		p.ClosureState = &state
	}
	return p, nil
}

type staffStub struct{ staff bool }

func (s staffStub) IsStaff(context.Context) (bool, error) { return s.staff, nil }

// A token is changed through the registry service, which entity-service's
// restricted-write filter does not cover, so a restricted project is refused here.
func TestAuthorizeTokenAction_RestrictedProject(t *testing.T) {
	// A token the caller created for themselves, on project p1.
	token := registry.Token{Description: "acc1##p1##User##me@example.com##me@example.com"}
	user := &middleware.UserInfo{UserID: "u1", Email: "me@example.com"}

	for name, tc := range map[string]struct {
		state     string
		staff     middleware.StaffChecker
		wantOK    bool
		wantCode  int
		wantInMsg string
	}{
		"restricted, a customer":      {"Restricted", nil, false, http.StatusForbidden, "restricted"},
		"restricted, a failed check":  {"Restricted", nil, false, http.StatusForbidden, "restricted"},
		"restricted, staff":           {"Restricted", staffStub{true}, true, http.StatusOK, ""},
		"restricted, a customer stub": {"Restricted", staffStub{false}, false, http.StatusForbidden, "restricted"},
		"open project":                {"", nil, true, http.StatusOK, ""},
		"suspended is not this check": {"Suspended", nil, true, http.StatusOK, ""},
	} {
		t.Run(name, func(t *testing.T) {
			h := NewRegistryHandler(&fakeProjectStateEntity{state: tc.state}, &fakeTokenRegistry{token: token}, "wso2_admin").WithStaffChecker(tc.staff)
			req := httptest.NewRequest(http.MethodDelete, "/registry-tokens/t1", nil)
			rec := httptest.NewRecorder()
			ok := h.authorizeTokenAction(rec, req, user, "t1", "delete")
			if ok != tc.wantOK || rec.Code != tc.wantCode || !strings.Contains(rec.Body.String(), tc.wantInMsg) {
				t.Fatalf("ok = %v status = %d body = %s; want ok = %v status = %d containing %q", ok, rec.Code, rec.Body.String(), tc.wantOK, tc.wantCode, tc.wantInMsg)
			}
		})
	}
}
