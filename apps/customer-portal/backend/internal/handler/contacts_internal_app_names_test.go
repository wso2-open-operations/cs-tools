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
	"testing"

	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/entity"
	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/scim"
)

type fakeIdentity struct {
	info  *scim.UserInfo
	err   error
	calls int
}

func (f *fakeIdentity) SearchUserWithName(context.Context, string) (*scim.UserInfo, error) {
	f.calls++
	return f.info, f.err
}

// newInternalAppMux is newContactMux for a project of the given subscription
// type, with the caller as its Admin and an identity provider that knows the
// invitee as Jane Doe.
func newInternalAppMux(subscriptionType string) (*http.ServeMux, contactFakes, *fakeIdentity) {
	f := contactFakes{
		resolver: &fakeProjectResolver{subscriptionType: subscriptionType},
		legacy:   &fakeLegacyContacts{},
		memberships: &fakeMemberships{
			contacts:   []entity.ProjectContact{{Email: testCaller, RegistrationState: "REGISTERED", Roles: []string{"ADMIN"}}},
			validation: entity.ProjectMembershipValidation{Valid: true},
		},
	}
	idp := &fakeIdentity{info: &scim.UserInfo{FirstName: "Jane", LastName: "Doe"}}
	h := NewContactHandler(f.resolver, f.legacy, f.memberships, true).WithIdentityLookup(idp)
	mux := http.NewServeMux()
	mux.HandleFunc("POST /projects/{id}/contacts", h.CreateProjectContact)
	mux.HandleFunc("POST /projects/{id}/contacts/validate", h.ValidateProjectContact)
	return mux, f, idp
}

const typedNameBody = `{"contactEmail":"jane@wso2.com","contactFirstName":"Typed","contactLastName":"Name","isPortalUser":true}`

func TestInternalAppSupport_ValidateReturnsIdentityName(t *testing.T) {
	mux, _, _ := newInternalAppMux("internal_app_support")
	rec := serveContact(mux, http.MethodPost, validatePath(), `{"contactEmail":"jane@wso2.com"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body %s", rec.Code, rec.Body)
	}
	got := decodeValidation(t, rec.Body.Bytes())
	if !got.IsContactValid || got.ContactDetails == nil || got.ContactDetails.FirstName == nil ||
		*got.ContactDetails.FirstName != "Jane" || got.ContactDetails.LastName != "Doe" {
		t.Fatalf("response = %+v, want valid with name Jane Doe", got)
	}
}

func TestInternalAppSupport_ValidateRefusesWithoutIdentityName(t *testing.T) {
	cases := map[string]*fakeIdentity{
		"not in the identity provider": {},
		"no name on file":              {info: &scim.UserInfo{}},
		"only a first name on file":    {info: &scim.UserInfo{FirstName: "Jane"}},
		"lookup failed":                {err: errors.New("boom")},
	}
	for name, idp := range cases {
		t.Run(name, func(t *testing.T) {
			mux, f, _ := newInternalAppMux("internal_app_support")
			h := NewContactHandler(f.resolver, f.legacy, f.memberships, true).WithIdentityLookup(idp)
			mux = http.NewServeMux()
			mux.HandleFunc("POST /projects/{id}/contacts/validate", h.ValidateProjectContact)
			if rec := serveContact(mux, http.MethodPost, validatePath(), `{"contactEmail":"jane@wso2.com"}`); rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400; body %s", rec.Code, rec.Body)
			}
		})
	}
}

func TestInternalAppSupport_CreateUsesIdentityNameNotTypedName(t *testing.T) {
	mux, f, _ := newInternalAppMux("internal_app_support")
	rec := serveContact(mux, http.MethodPost, contactsPath(), typedNameBody)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body %s", rec.Code, rec.Body)
	}
	if got := f.memberships.create; got.FirstName != "Jane" || got.LastName != "Doe" {
		t.Errorf("created with name %q %q, want Jane Doe", got.FirstName, got.LastName)
	}
}

func TestInternalAppSupport_CreateRefusedWithoutIdentityName(t *testing.T) {
	mux, f, idp := newInternalAppMux("internal_app_support")
	idp.info = nil
	if rec := serveContact(mux, http.MethodPost, contactsPath(), typedNameBody); rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body %s", rec.Code, rec.Body)
	}
	if len(f.memberships.calls) != 0 {
		t.Errorf("writes = %v, want none", f.memberships.calls)
	}
}

// TestInternalAppSupport_OtherProjectTypesUnchanged: any other project type keeps
// the typed name and never asks the identity provider.
func TestInternalAppSupport_OtherProjectTypesUnchanged(t *testing.T) {
	mux, f, idp := newInternalAppMux("subscription")
	f.memberships.roles = []string{"external", "customer", "customer_admin"}

	rec := serveContact(mux, http.MethodPost, contactsPath(), typedNameBody)
	if rec.Code != http.StatusOK {
		t.Fatalf("create: status = %d, want 200; body %s", rec.Code, rec.Body)
	}
	if got := f.memberships.create; got.FirstName != "Typed" || got.LastName != "Name" {
		t.Errorf("created with name %q %q, want the typed Typed Name", got.FirstName, got.LastName)
	}

	rec = serveContact(mux, http.MethodPost, validatePath(), `{"contactEmail":"jane@wso2.com"}`)
	if got := decodeValidation(t, rec.Body.Bytes()); rec.Code != http.StatusOK || got.ContactDetails != nil {
		t.Errorf("validate: status = %d, details = %+v, want 200 and none", rec.Code, got.ContactDetails)
	}
	if idp.calls != 0 {
		t.Errorf("identity provider called %d times, want 0", idp.calls)
	}
}

// TestInternalAppSupport_ProjectReadFailureKeepsTheExistingFlow: when the project
// type cannot be read, the add goes ahead as it does for any other project type.
func TestInternalAppSupport_ProjectReadFailureKeepsTheExistingFlow(t *testing.T) {
	mux, f, idp := newInternalAppMux("subscription")
	f.resolver.err = errors.New("boom") // the caller is a project Admin only, so nothing else reads the project

	if rec := serveContact(mux, http.MethodPost, contactsPath(), typedNameBody); rec.Code != http.StatusOK {
		t.Fatalf("create: status = %d, want 200; body %s", rec.Code, rec.Body)
	}
	if got := f.memberships.create; got.FirstName != "Typed" || got.LastName != "Name" {
		t.Errorf("created with name %q %q, want the typed Typed Name", got.FirstName, got.LastName)
	}
	if rec := serveContact(mux, http.MethodPost, validatePath(), `{"contactEmail":"jane@wso2.com"}`); rec.Code != http.StatusOK {
		t.Fatalf("validate: status = %d, want 200; body %s", rec.Code, rec.Body)
	}
	if idp.calls != 0 {
		t.Errorf("identity provider called %d times, want 0", idp.calls)
	}
}
