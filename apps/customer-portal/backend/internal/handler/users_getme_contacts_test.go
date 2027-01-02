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
	"encoding/json"
	"errors"
	"net/http/httptest"
	"testing"

	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/entity"
	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/middleware"
)

type internalUserClient struct{ userType string }

func (c internalUserClient) GetMe(context.Context) (entity.GetUserMeResponse, error) {
	// Entity-service reports the owned projects for any internal owner; the
	// portal must pass them on only for the read-only owner view.
	return entity.GetUserMeResponse{ID: "u", UserType: c.userType, Roles: []string{}, OwnedProjects: map[string][]string{"technicalOwner": {"p-1"}}}, nil
}

func (internalUserClient) PatchMe(context.Context, entity.PatchUserMeRequest) (entity.PatchUserMeResponse, error) {
	return entity.PatchUserMeResponse{}, nil
}

func (internalUserClient) RegisterInvitedMemberships(context.Context) error { return nil }

type fixedContacts []string

func (f fixedContacts) ContactProjectIDs(context.Context) ([]string, error) { return f, nil }

func (fixedContacts) IsInternalNonStaff(context.Context) (bool, error) { return false, nil }

func (fixedContacts) OwnsAccounts(context.Context) (bool, error) { return false, nil }

// ownerContacts is a user outside the staff groups, optionally an account owner.
type ownerContacts struct{ owns bool }

func (ownerContacts) ContactProjectIDs(context.Context) ([]string, error) { return nil, nil }
func (ownerContacts) IsInternalNonStaff(context.Context) (bool, error)    { return true, nil }
func (o ownerContacts) OwnsAccounts(context.Context) (bool, error)        { return o.owns, nil }

// TestGetMe_AccountOwnerIsReadOnly pins that an account owner outside the staff
// groups may see every project and may change nothing, and that nobody else is
// affected.
func TestGetMe_AccountOwnerIsReadOnly(t *testing.T) {
	read := func(p contactProjectsProvider) map[string]any {
		h := NewUserHandler(internalUserClient{entity.UserTypeInternal}, noopSCIMUserClient{}, false).WithContactProjects(p)
		req := getMeRequest()
		req = req.WithContext(middleware.WithUserInfo(req.Context(), &middleware.UserInfo{UserID: "u"}))
		rec := httptest.NewRecorder()
		h.GetMe(rec, req)
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode: %v", err)
		}
		return body
	}
	owner := read(ownerContacts{owns: true})
	if owner["isReadOnly"] != true || owner["canViewAllProjects"] != true {
		t.Errorf("owner: isReadOnly=%v canViewAllProjects=%v, want true true", owner["isReadOnly"], owner["canViewAllProjects"])
	}
	if got, _ := owner["ownedProjects"].(map[string]any); len(got) != 1 || got["technicalOwner"] == nil {
		t.Errorf("owner: ownedProjects = %v, want technicalOwner's projects", owner["ownedProjects"])
	}
	other := read(ownerContacts{owns: false})
	if other["isReadOnly"] != false || other["canViewAllProjects"] == true {
		t.Errorf("non-owner: isReadOnly=%v canViewAllProjects=%v, want false and unset", other["isReadOnly"], other["canViewAllProjects"])
	}
	if _, has := other["ownedProjects"]; has {
		t.Error("non-owner must not get ownedProjects")
	}
	staff := read(fixedContacts{})
	if staff["isReadOnly"] != false || staff["canViewAllProjects"] != true {
		t.Errorf("staff: isReadOnly=%v canViewAllProjects=%v, want false true", staff["isReadOnly"], staff["canViewAllProjects"])
	}
	if _, has := staff["ownedProjects"]; has {
		t.Error("staff must not get ownedProjects")
	}
}

// TestGetMe_ContactProjectIDs pins that only an internal user is told which
// projects they are a contact of.
func TestGetMe_ContactProjectIDs(t *testing.T) {
	read := func(userType string) map[string]any {
		h := NewUserHandler(internalUserClient{userType}, noopSCIMUserClient{}, false).
			WithContactProjects(fixedContacts{"p-1"})
		req := getMeRequest()
		req = req.WithContext(middleware.WithUserInfo(req.Context(), &middleware.UserInfo{UserID: "u"}))
		rec := httptest.NewRecorder()
		h.GetMe(rec, req)
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode: %v", err)
		}
		return body
	}

	ids, _ := read(entity.UserTypeInternal)["contactProjectIds"].([]any)
	if len(ids) != 1 || ids[0] != "p-1" {
		t.Errorf("internal user: contactProjectIds = %v, want [p-1]", ids)
	}
	if _, has := read("external")["contactProjectIds"]; has {
		t.Error("a customer must not get the field")
	}
}

type failingContacts struct{}

func (failingContacts) ContactProjectIDs(context.Context) ([]string, error) {
	return nil, errors.New("search failed")
}

func (failingContacts) IsInternalNonStaff(context.Context) (bool, error) { return false, nil }

func (failingContacts) OwnsAccounts(context.Context) (bool, error) { return false, nil }

// TestGetMe_InternalUserWithNoContactProjectsGetsAnEmptyList pins that the field
// is present as [] (not dropped by omitempty), so the webapp can tell an
// internal user with no contact project from a customer.
func TestGetMe_InternalUserWithNoContactProjectsGetsAnEmptyList(t *testing.T) {
	h := NewUserHandler(internalUserClient{entity.UserTypeInternal}, noopSCIMUserClient{}, false).WithContactProjects(fixedContacts{})
	req := getMeRequest()
	req = req.WithContext(middleware.WithUserInfo(req.Context(), &middleware.UserInfo{UserID: "u"}))
	rec := httptest.NewRecorder()
	h.GetMe(rec, req)
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	ids, ok := body["contactProjectIds"].([]any)
	if !ok || len(ids) != 0 {
		t.Errorf("contactProjectIds = %v, want an empty list", body["contactProjectIds"])
	}
}
