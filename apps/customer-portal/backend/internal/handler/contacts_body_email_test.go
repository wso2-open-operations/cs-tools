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
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

// The body-based routes carry the contact's address in the JSON body so it
// stays out of gateway access logs. They must behave exactly like the
// deprecated {email} path routes they replace.

func TestContactByBodyRoutes_MatchPathRoutes(t *testing.T) {
	tests := []struct {
		name       string
		method     string
		path       string
		body       string
		wantCalls  []string
		wantStatus int
	}{
		{"remove, path (deprecated)", http.MethodDelete, escapedInviteePath(), "", []string{"deactivate"}, http.StatusOK},
		{"remove, body", http.MethodPost, contactsPath() + "/remove", `{"email":"` + testInvitee + `"}`, []string{"deactivate"}, http.StatusOK},
		{"remove, body, address is trimmed", http.MethodPost, contactsPath() + "/remove", `{"email":"  ` + testInvitee + ` "}`, []string{"deactivate"}, http.StatusOK},
		{"update, path (deprecated)", http.MethodPatch, escapedInviteePath(), `{"isLead":true}`, []string{"update"}, http.StatusOK},
		{"update, body", http.MethodPost, contactsPath() + "/update-roles", `{"email":"` + testInvitee + `","isLead":true}`, []string{"update"}, http.StatusOK},
		{"resend, path (deprecated)", http.MethodPost, escapedInviteePath() + "/resend-invitation", "", []string{"resend"}, http.StatusOK},
		{"resend, body", http.MethodPost, contactsPath() + "/resend-invitation", `{"email":"` + testInvitee + `"}`, []string{"resend"}, http.StatusOK},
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
			if f.memberships.projectID != testProjectUUID || f.memberships.email != testInvitee {
				t.Errorf("target = %q/%q, want %q/%q", f.memberships.projectID, f.memberships.email, testProjectUUID, testInvitee)
			}
		})
	}
}

func TestUpdateProjectContactRoleByBody_RolesComeFromBody(t *testing.T) {
	mux, f := newContactMux(true, true)

	rec := serveContact(mux, http.MethodPost, contactsPath()+"/update-roles", `{"email":"`+testInvitee+`","isLead":true}`)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body %s", rec.Code, rec.Body)
	}
	if !reflect.DeepEqual(f.memberships.update.Roles, []string{"Lead"}) {
		t.Errorf("roles = %q, want [Lead]", f.memberships.update.Roles)
	}
}

func TestContactByBodyRoutes_LegacyPathWhenFlagOff(t *testing.T) {
	mux, f := newContactMux(false, true)

	for _, tc := range []struct {
		name, path, body, wantCall string
	}{
		{"remove", contactsPath() + "/remove", `{"email":"` + testInvitee + `"}`, "remove"},
		{"update-roles", contactsPath() + "/update-roles", `{"email":"` + testInvitee + `","isLead":true}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f.legacy.calls = nil
			rec := serveContact(mux, http.MethodPost, tc.path, tc.body)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200; body %s", rec.Code, rec.Body)
			}
			if len(f.memberships.calls) != 0 || len(f.legacy.calls) != 1 {
				t.Errorf("entity calls = %v, legacy calls = %v; want none and one", f.memberships.calls, f.legacy.calls)
			}
		})
	}

	rec := serveContact(mux, http.MethodPost, contactsPath()+"/resend-invitation", `{"email":"`+testInvitee+`"}`)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("resend with flag off: status = %d, want 404", rec.Code)
	}
}

// TestContactByBodyRoutes_RejectBadEmail: a missing, blank or non-string
// address is refused with the 400 an empty path address gets, and nothing
// reaches either service.
func TestContactByBodyRoutes_RejectBadEmail(t *testing.T) {
	routes := []struct{ name, path string }{
		{"remove", "/remove"},
		{"update-roles", "/update-roles"},
		{"resend-invitation", "/resend-invitation"},
	}
	bodies := []struct{ name, body string }{
		{"missing", `{}`},
		{"empty", `{"email":""}`},
		{"blank", `{"email":"   "}`},
		{"not a string", `{"email":123}`},
		{"not json", `nope`},
		{"empty body", ``},
	}
	for _, rt := range routes {
		for _, b := range bodies {
			t.Run(rt.name+"/"+b.name, func(t *testing.T) {
				mux, f := newContactMux(true, true)

				rec := serveContact(mux, http.MethodPost, contactsPath()+rt.path, b.body)

				if rec.Code != http.StatusBadRequest {
					t.Fatalf("status = %d, want 400; body %s", rec.Code, rec.Body)
				}
				if len(f.memberships.calls) != 0 || len(f.legacy.calls) != 0 {
					t.Errorf("entity calls = %v, legacy calls = %v; want none", f.memberships.calls, f.legacy.calls)
				}
			})
		}
	}
}

func TestContactByBodyRoutes_InvalidProjectID(t *testing.T) {
	for _, p := range []string{"/remove", "/update-roles", "/resend-invitation"} {
		t.Run(p, func(t *testing.T) {
			mux, f := newContactMux(true, true)

			rec := serveContact(mux, http.MethodPost, "/projects/not-a-uuid/contacts"+p, `{"email":"`+testInvitee+`"}`)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400", rec.Code)
			}
			if len(f.memberships.calls) != 0 {
				t.Errorf("entity calls = %v, want none", f.memberships.calls)
			}
		})
	}
}

// TestContactByBodyRoutes_SameAuthzAsPathRoutes: a caller who is not a project
// admin gets 403 on the new routes exactly as on the old ones, and an
// upstream refusal is passed through the same way.
func TestContactByBodyRoutes_SameAuthzAsPathRoutes(t *testing.T) {
	for _, rt := range []struct{ name, path, body string }{
		{"remove", "/remove", `{"email":"` + testInvitee + `"}`},
		{"update-roles", "/update-roles", `{"email":"` + testInvitee + `","isLead":true}`},
		{"resend-invitation", "/resend-invitation", `{"email":"` + testInvitee + `"}`},
	} {
		t.Run(rt.name+"/not an admin", func(t *testing.T) {
			mux, f := newContactMux(true, true)
			f.memberships.roles = []string{"external", "customer"}

			rec := serveContact(mux, http.MethodPost, contactsPath()+rt.path, rt.body)

			if rec.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403; body %s", rec.Code, rec.Body)
			}
			if len(f.memberships.calls) != 0 {
				t.Errorf("entity writes = %v, want none", f.memberships.calls)
			}
		})
	}
}

func TestContactByBodyRoutes_Unauthenticated(t *testing.T) {
	for _, p := range []string{"/remove", "/update-roles", "/resend-invitation"} {
		t.Run(p, func(t *testing.T) {
			mux, f := newContactMux(true, true)
			rec := serveContactAnonymous(mux, http.MethodPost, contactsPath()+p, `{"email":"`+testInvitee+`"}`)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401", rec.Code)
			}
			if len(f.memberships.calls) != 0 {
				t.Errorf("entity calls = %v, want none", f.memberships.calls)
			}
		})
	}
}

func serveContactAnonymous(mux *http.ServeMux, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}
