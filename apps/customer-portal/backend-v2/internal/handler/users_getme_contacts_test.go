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

type fixedViews []string

func (f fixedViews) PortalViews(context.Context) ([]string, error) { return f, nil }

// TestGetMe_PortalViews pins that the tabs are reported only when the resolver
// has some, and that such a user is not read-only: in My they are a customer.
func TestGetMe_PortalViews(t *testing.T) {
	read := func(views fixedViews, groups []string) map[string]any {
		h := NewUserHandler(internalUserClient{entity.UserTypeInternal}, noopSCIMUserClient{}, false, []string{"writers"}).
			WithPortalViews(views)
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

	staff := read(fixedViews{"my", "all"}, []string{"writers"})
	if v, _ := staff["portalViews"].([]any); len(v) != 2 || staff["isReadOnly"] != false {
		t.Errorf("staff: %v", staff)
	}
	other := read(fixedViews{"my"}, []string{"other"})
	if v, _ := other["portalViews"].([]any); len(v) != 1 || other["isReadOnly"] != false {
		t.Errorf("other internal user: %v", other)
	}
	off := read(nil, []string{"other"})
	if _, has := off["portalViews"]; has || off["isReadOnly"] != true {
		t.Errorf("view modes off must change nothing: %v", off)
	}
}

type failingContacts struct{}

func (failingContacts) ContactProjectIDs(context.Context) ([]string, error) {
	return nil, errors.New("search failed")
}

// TestGetMe_MyViewNeedsAContactProject pins that "My projects" is offered only
// to someone who is a contact on a project, unless it is their only view.
func TestGetMe_MyViewNeedsAContactProject(t *testing.T) {
	read := func(views []string, contacts contactProjectsProvider) []any {
		h := NewUserHandler(internalUserClient{entity.UserTypeInternal}, noopSCIMUserClient{}, false, nil).
			WithPortalViews(fixedViews(views)).WithContactProjects(contacts)
		req := getMeRequest()
		req = req.WithContext(middleware.WithUserInfo(req.Context(), &middleware.UserInfo{UserID: "u"}))
		rec := httptest.NewRecorder()
		h.GetMe(rec, req)
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode: %v", err)
		}
		got, _ := body["portalViews"].([]any)
		return got
	}

	if got := read([]string{"my", "all"}, fixedContacts{}); len(got) != 1 || got[0] != "all" {
		t.Errorf("no contact project: views = %v, want [all]", got)
	}
	if got := read([]string{"my", "all"}, fixedContacts{"p-1"}); len(got) != 2 {
		t.Errorf("a contact: views = %v, want both", got)
	}
	if got := read([]string{"my"}, fixedContacts{}); len(got) != 1 || got[0] != "my" {
		t.Errorf("my is the only view: views = %v, want [my]", got)
	}
	if got := read([]string{"my", "owned"}, failingContacts{}); len(got) != 2 {
		t.Errorf("failed lookup: views = %v, want both", got)
	}
}
