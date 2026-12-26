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
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/dto"
	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/entity"
)

// The /memberships routes address a contact by its membership row id so no
// address reaches a URL. They must behave exactly like the deprecated {email}
// routes they replace.

const (
	testMembershipID      = "aaaaaaaa-0000-0000-0000-000000000001"
	testOtherMembershipID = "bbbbbbbb-0000-0000-0000-000000000002"
	testOtherProjectUUID  = "99999999-2222-3333-4444-555555555555"
)

func membershipPath() string {
	return "/projects/" + testProjectUUID + "/memberships/" + testMembershipID
}

func TestMembershipRoutes_MatchEmailRoutes(t *testing.T) {
	tests := []struct {
		name       string
		method     string
		path       string
		body       string
		wantCalls  []string
		byID       bool
		wantStatus int
	}{
		{"remove, email (deprecated)", http.MethodDelete, escapedInviteePath(), "", []string{"deactivate"}, false, http.StatusOK},
		{"remove, id", http.MethodDelete, membershipPath(), "", []string{"deactivate-id"}, true, http.StatusOK},
		{"update, email (deprecated)", http.MethodPatch, escapedInviteePath(), `{"isLead":true}`, []string{"update"}, false, http.StatusOK},
		{"update, id", http.MethodPatch, membershipPath(), `{"isLead":true}`, []string{"update-id"}, true, http.StatusOK},
		{"resend, email (deprecated)", http.MethodPost, escapedInviteePath() + "/resend-invitation", "", []string{"resend"}, false, http.StatusOK},
		{"resend, id", http.MethodPost, membershipPath() + "/resend-invitation", "", []string{"resend-id"}, true, http.StatusOK},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mux, f := newContactMux(true, true)
			f.memberships.result.Roles = []string{"Lead"}

			rec := serveContact(mux, tc.method, tc.path, tc.body)

			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d; body %s", rec.Code, tc.wantStatus, rec.Body)
			}
			if !reflect.DeepEqual(f.memberships.calls, tc.wantCalls) {
				t.Fatalf("entity calls = %v, want %v", f.memberships.calls, tc.wantCalls)
			}
			if f.memberships.projectID != testProjectUUID {
				t.Errorf("project = %q, want %q", f.memberships.projectID, testProjectUUID)
			}
			if tc.byID {
				if f.memberships.membershipID != testMembershipID || f.memberships.email != "" {
					t.Errorf("target = id %q / email %q, want id %q and no email", f.memberships.membershipID, f.memberships.email, testMembershipID)
				}
			} else if f.memberships.email != testInvitee || f.memberships.membershipID != "" {
				t.Errorf("target = email %q / id %q, want email %q and no id", f.memberships.email, f.memberships.membershipID, testInvitee)
			}
		})
	}
}

func TestUpdateProjectMembership_RolesComeFromBody(t *testing.T) {
	mux, f := newContactMux(true, true)
	f.memberships.result = entity.ProjectMembership{ProjectContactID: testMembershipID, Roles: []string{"Lead"}}

	rec := serveContact(mux, http.MethodPatch, membershipPath(), `{"isLead":true}`)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body %s", rec.Code, rec.Body)
	}
	if !reflect.DeepEqual(f.memberships.update.Roles, []string{"Lead"}) {
		t.Errorf("roles = %q, want [Lead]", f.memberships.update.Roles)
	}
}

func TestMembershipRoutes_BadUUID(t *testing.T) {
	routes := []struct{ name, method, suffix, body string }{
		{"remove", http.MethodDelete, "", ""},
		{"update", http.MethodPatch, "", `{"isLead":true}`},
		{"resend", http.MethodPost, "/resend-invitation", ""},
	}
	paths := map[string]string{
		"bad membership id": "/projects/" + testProjectUUID + "/memberships/not-a-uuid",
		"an email as id":    "/projects/" + testProjectUUID + "/memberships/jane.doe@example.com",
		"bad project id":    "/projects/not-a-uuid/memberships/" + testMembershipID,
	}
	for _, rt := range routes {
		for name, p := range paths {
			t.Run(rt.name+"/"+name, func(t *testing.T) {
				mux, f := newContactMux(true, true)

				rec := serveContact(mux, rt.method, p+rt.suffix, rt.body)

				if rec.Code != http.StatusBadRequest {
					t.Fatalf("status = %d, want 400; body %s", rec.Code, rec.Body)
				}
				if len(f.memberships.calls) != 0 {
					t.Errorf("entity calls = %v, want none", f.memberships.calls)
				}
			})
		}
	}
}

// TestMembershipRoutes_NotFoundMapsThrough: entity-service answers 404 for an
// id it does not know and for one that belongs to another project, and that
// reaches the caller as a 404.
func TestMembershipRoutes_NotFoundMapsThrough(t *testing.T) {
	routes := []struct{ name, method, suffix, body string }{
		{"remove", http.MethodDelete, "", ""},
		{"update", http.MethodPatch, "", `{"isLead":true}`},
		{"resend", http.MethodPost, "/resend-invitation", ""},
	}
	for _, rt := range routes {
		for _, tc := range []struct{ name, path string }{
			{"unknown id", "/projects/" + testProjectUUID + "/memberships/" + testOtherMembershipID},
			{"id of another project", "/projects/" + testOtherProjectUUID + "/memberships/" + testMembershipID},
		} {
			t.Run(rt.name+"/"+tc.name, func(t *testing.T) {
				mux, f := newContactMux(true, true)
				f.memberships.membershipProject = map[string]string{testMembershipID: testProjectUUID}
				// The caller must be an admin of the project named in the path.
				rec := serveContact(mux, rt.method, tc.path+rt.suffix, rt.body)

				if rec.Code != http.StatusNotFound {
					t.Fatalf("status = %d, want 404; body %s", rec.Code, rec.Body)
				}
			})
		}
	}
}

func TestMembershipRoutes_NotAnAdmin(t *testing.T) {
	for _, rt := range []struct{ name, method, suffix, body string }{
		{"remove", http.MethodDelete, "", ""},
		{"update", http.MethodPatch, "", `{"isLead":true}`},
		{"resend", http.MethodPost, "/resend-invitation", ""},
	} {
		t.Run(rt.name, func(t *testing.T) {
			mux, f := newContactMux(true, true)
			f.memberships.roles = []string{"external", "customer"}

			rec := serveContact(mux, rt.method, membershipPath()+rt.suffix, rt.body)

			if rec.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403; body %s", rec.Code, rec.Body)
			}
			if len(f.memberships.calls) != 0 {
				t.Errorf("entity writes = %v, want none", f.memberships.calls)
			}
		})
	}
}

// TestMembershipRoutes_NotAMemberOfTheProject: the caller's admin role is
// worth nothing on a project they hold no active membership on, so a row id
// cannot be used to reach into someone else's project.
func TestMembershipRoutes_NotAMemberOfTheProject(t *testing.T) {
	mux, f := newContactMux(true, true)
	f.memberships.contacts = []entity.ProjectContact{{Email: testCaller, RegistrationState: "DEACTIVATED", Roles: []string{"ADMIN"}}}

	rec := serveContact(mux, http.MethodDelete, membershipPath(), "")

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403; body %s", rec.Code, rec.Body)
	}
	if len(f.memberships.calls) != 0 {
		t.Errorf("entity writes = %v, want none", f.memberships.calls)
	}
}

func TestMembershipRoutes_Unauthenticated(t *testing.T) {
	for _, rt := range []struct{ name, method, suffix string }{
		{"remove", http.MethodDelete, ""},
		{"update", http.MethodPatch, ""},
		{"resend", http.MethodPost, "/resend-invitation"},
	} {
		t.Run(rt.name, func(t *testing.T) {
			mux, f := newContactMux(true, true)
			req := httptest.NewRequest(rt.method, membershipPath()+rt.suffix, strings.NewReader(`{}`))
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401", rec.Code)
			}
			if len(f.memberships.calls) != 0 {
				t.Errorf("entity calls = %v, want none", f.memberships.calls)
			}
		})
	}
}

// TestMembershipRoutes_FlagOff: the id routes exist only on the
// database-backed path; with it off they answer 404 and touch nothing.
func TestMembershipRoutes_FlagOff(t *testing.T) {
	for _, rt := range []struct{ name, method, suffix, body string }{
		{"remove", http.MethodDelete, "", ""},
		{"update", http.MethodPatch, "", `{"isLead":true}`},
		{"resend", http.MethodPost, "/resend-invitation", ""},
	} {
		t.Run(rt.name, func(t *testing.T) {
			mux, f := newContactMux(false, true)

			rec := serveContact(mux, rt.method, membershipPath()+rt.suffix, rt.body)

			if rec.Code != http.StatusNotFound {
				t.Fatalf("status = %d, want 404; body %s", rec.Code, rec.Body)
			}
			if len(f.memberships.calls) != 0 || len(f.legacy.calls) != 0 {
				t.Errorf("entity calls = %v, legacy calls = %v; want none", f.memberships.calls, f.legacy.calls)
			}
		})
	}
}

func TestUpdateProjectMembership_BadBody(t *testing.T) {
	mux, f := newContactMux(true, true)

	rec := serveContact(mux, http.MethodPatch, membershipPath(), `nope`)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if len(f.memberships.calls) != 0 {
		t.Errorf("entity calls = %v, want none", f.memberships.calls)
	}
}

// TestGetProjectContacts_CarriesMembershipID: the list adds membershipId and
// leaves id alone (user id when linked, the address otherwise).
func TestGetProjectContacts_CarriesMembershipID(t *testing.T) {
	mux, f := newContactMux(true, true)
	userID := "00000000-0000-0000-0000-000000000001"
	f.memberships.contacts = []entity.ProjectContact{
		{ProjectContactID: testMembershipID, ID: &userID, Email: testCaller, RegistrationState: "REGISTERED", Roles: []string{"ADMIN"}},
		{ProjectContactID: testOtherMembershipID, Email: "jane.doe@example.com", RegistrationState: "INVITED", Roles: []string{"PORTAL_USER"}},
	}

	rec := serveContact(mux, http.MethodGet, contactsPath(), "")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body %s", rec.Code, rec.Body)
	}
	var got []dto.Contact
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		var wrapped struct {
			Contacts []dto.Contact `json:"contacts"`
		}
		if err2 := json.Unmarshal(rec.Body.Bytes(), &wrapped); err2 != nil {
			t.Fatalf("decode: %v; body %s", err, rec.Body)
		}
		got = wrapped.Contacts
	}
	if len(got) != 2 {
		t.Fatalf("contacts = %d, want 2; body %s", len(got), rec.Body)
	}
	if got[0].ID != userID || got[0].MembershipID != testMembershipID {
		t.Errorf("linked row: id %q membershipId %q, want %q / %q", got[0].ID, got[0].MembershipID, userID, testMembershipID)
	}
	if got[1].ID != "jane.doe@example.com" || got[1].MembershipID != testOtherMembershipID {
		t.Errorf("unlinked row: id %q membershipId %q, want the email / %q", got[1].ID, got[1].MembershipID, testOtherMembershipID)
	}
}
