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
	"net/http/httptest"
	"testing"

	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend-v2/internal/entity"
	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend-v2/internal/middleware"
)

type internalUserClient struct{ userType string }

func (c internalUserClient) GetMe(context.Context) (entity.GetUserMeResponse, error) {
	return entity.GetUserMeResponse{ID: "u", UserType: c.userType, Roles: []string{}}, nil
}

func (internalUserClient) PatchMe(context.Context, entity.PatchUserMeRequest) (entity.PatchUserMeResponse, error) {
	return entity.PatchUserMeResponse{}, nil
}

func (internalUserClient) RegisterInvitedMemberships(context.Context) error { return nil }

type fixedWritable []middleware.WritableProject

func (f fixedWritable) WritableProjects(context.Context) ([]middleware.WritableProject, error) {
	return f, nil
}

// TestGetMe_WritableProjectIDs pins that only a read-only user is told which
// projects they may still write in.
func TestGetMe_WritableProjectIDs(t *testing.T) {
	read := func(userType string, groups []string) map[string]any {
		h := NewUserHandler(internalUserClient{userType}, noopSCIMUserClient{}, false, []string{"writers"}).
			WithWritableProjects(fixedWritable{{ID: "p-1", Key: "KEYA"}})
		req := getMeRequest()
		req = req.WithContext(middleware.WithUserInfo(req.Context(), &middleware.UserInfo{UserID: "u", Groups: groups}))
		rec := httptest.NewRecorder()
		h.GetMe(rec, req)
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode: %v", err)
		}
		return body
	}

	ro := read(entity.UserTypeInternal, []string{"other"})
	ids, _ := ro["writableProjectIds"].([]any)
	if ro["isReadOnly"] != true || len(ids) != 1 || ids[0] != "p-1" {
		t.Errorf("read-only internal user: %v", ro)
	}
	if _, has := read(entity.UserTypeInternal, []string{"writers"})["writableProjectIds"]; has {
		t.Error("an internal user in a write group must not get the field")
	}
	if _, has := read("external", []string{"other"})["writableProjectIds"]; has {
		t.Error("a customer must not get the field")
	}
}

type fixedContacts []string

func (f fixedContacts) ContactProjectIDs(context.Context) ([]string, error) { return f, nil }

// TestGetMe_ContactProjectIDs pins that only an internal user is told which
// projects they are a contact of.
func TestGetMe_ContactProjectIDs(t *testing.T) {
	read := func(userType string) map[string]any {
		h := NewUserHandler(internalUserClient{userType}, noopSCIMUserClient{}, false, nil).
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
