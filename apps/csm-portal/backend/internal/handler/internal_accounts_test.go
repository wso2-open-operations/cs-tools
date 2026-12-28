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
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/scim"
)

type mockInternalAccountClient struct {
	gotID, gotBody string
	err            error
	external       bool
}

func (m *mockInternalAccountClient) record(id string, body []byte) ([]byte, error) {
	m.gotID, m.gotBody = id, string(body)
	return []byte(`{"id":"new"}`), m.err
}

func (m *mockInternalAccountClient) CreateAccount(_ context.Context, body []byte) ([]byte, error) {
	return m.record("", body)
}

func (m *mockInternalAccountClient) CreateAccountProject(_ context.Context, id string, body []byte) ([]byte, error) {
	return m.record(id, body)
}

func (m *mockInternalAccountClient) InviteProjectContact(_ context.Context, id string, body []byte) ([]byte, error) {
	return m.record(id, body)
}

func (m *mockInternalAccountClient) ProjectIsInternal(_ context.Context, _ string) (bool, error) {
	return !m.external, nil
}

func (m *mockInternalAccountClient) RemoveProjectContact(_ context.Context, id, email string) error {
	m.gotID, m.gotBody = id, email
	return m.err
}

func (m *mockInternalAccountClient) UpdateProjectContactRoles(_ context.Context, id, email string, roles []string) error {
	m.gotID, m.gotBody = id, email+"|"+strings.Join(roles, ",")
	return m.err
}

func TestUpdateProjectContactRoles(t *testing.T) {
	const id = "11111111-1111-1111-1111-111111111111"
	do := func(m *mockInternalAccountClient, body string) *httptest.ResponseRecorder {
		r := withUser(httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(body)))
		r.SetPathValue("id", id)
		w := httptest.NewRecorder()
		NewInternalAccountHandler(m).UpdateProjectContactRoles(w, r)
		return w
	}
	m := &mockInternalAccountClient{}
	assertStatus(t, do(m, `{"email":"a@wso2.com","roles":["Portal user","Admin"]}`), http.StatusNoContent)
	if m.gotID != id || m.gotBody != "a@wso2.com|Portal user,Admin" {
		t.Fatalf("got %q %q", m.gotID, m.gotBody)
	}
	assertStatus(t, do(&mockInternalAccountClient{}, `{"email":"not-an-email","roles":["Admin"]}`), http.StatusBadRequest)
	none := &mockInternalAccountClient{}
	assertStatus(t, do(none, `{"email":"a@wso2.com","roles":[]}`), http.StatusBadRequest)
	if none.gotBody != "" {
		t.Errorf("an empty role list reached the entity service: %q", none.gotBody)
	}
	ext := &mockInternalAccountClient{external: true}
	assertStatus(t, do(ext, `{"email":"a@wso2.com","roles":["Admin"]}`), http.StatusBadRequest)
	if ext.gotBody != "" {
		t.Errorf("a customer project reached the entity update: %q", ext.gotBody)
	}
	up := &mockInternalAccountClient{err: &apierror.Error{StatusCode: http.StatusNotFound, Body: `{"message":"contact not found on this project"}`}}
	assertStatus(t, do(up, `{"email":"a@wso2.com","roles":["Admin"]}`), http.StatusNotFound)
	w := httptest.NewRecorder()
	NewInternalAccountHandler(&mockInternalAccountClient{}).UpdateProjectContactRoles(w, httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(`{}`)))
	assertStatus(t, w, http.StatusUnauthorized)
}

func TestRemoveProjectContact(t *testing.T) {
	const id = "11111111-1111-1111-1111-111111111111"
	do := func(m *mockInternalAccountClient, email string) *httptest.ResponseRecorder {
		r := withUser(httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(`{"email":"`+email+`"}`)))
		r.SetPathValue("id", id)
		w := httptest.NewRecorder()
		NewInternalAccountHandler(m).RemoveProjectContact(w, r)
		return w
	}
	m := &mockInternalAccountClient{}
	assertStatus(t, do(m, "a@wso2.com"), http.StatusNoContent)
	if m.gotID != id || m.gotBody != "a@wso2.com" {
		t.Fatalf("got %q %q", m.gotID, m.gotBody)
	}
	assertStatus(t, do(&mockInternalAccountClient{}, "not-an-email"), http.StatusBadRequest)
	ext := &mockInternalAccountClient{external: true}
	assertStatus(t, do(ext, "a@wso2.com"), http.StatusBadRequest)
	if ext.gotBody != "" {
		t.Errorf("a customer project reached the entity delete: %q", ext.gotBody)
	}
	up := &mockInternalAccountClient{err: &apierror.Error{StatusCode: http.StatusBadRequest, Body: `{"message":"this project is linked to Salesforce"}`}}
	w := do(up, "a@wso2.com")
	assertStatus(t, w, http.StatusBadRequest)
	if !strings.Contains(w.Body.String(), "linked to Salesforce") {
		t.Errorf("body %q lacks the upstream reason", w.Body.String())
	}
	w = httptest.NewRecorder()
	NewInternalAccountHandler(&mockInternalAccountClient{}).RemoveProjectContact(w, httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(`{}`)))
	assertStatus(t, w, http.StatusUnauthorized)
}

func TestInternalAccountHandler(t *testing.T) {
	const id = "11111111-1111-1111-1111-111111111111"

	t.Run("creates an account and passes the body through", func(t *testing.T) {
		m := &mockInternalAccountClient{}
		w := httptest.NewRecorder()
		r := withUser(httptest.NewRequest(http.MethodPost, "/accounts", strings.NewReader(`{"name":"Acme"}`)))
		NewInternalAccountHandler(m).CreateAccount(w, r)
		assertStatus(t, w, http.StatusCreated)
		if m.gotBody != `{"name":"Acme"}` {
			t.Fatalf("body = %q", m.gotBody)
		}
	})

	t.Run("passes the path id for a project and an invitation", func(t *testing.T) {
		h := NewInternalAccountHandler(&mockInternalAccountClient{})
		for name, call := range map[string]http.HandlerFunc{
			"project":    h.CreateAccountProject,
			"invitation": h.InviteProjectContact,
		} {
			m := &mockInternalAccountClient{}
			h.entity = m
			r := withUser(httptest.NewRequest(http.MethodPost, "/x/"+id, strings.NewReader(`{}`)))
			r.SetPathValue("id", id)
			w := httptest.NewRecorder()
			call(w, r)
			assertStatus(t, w, http.StatusCreated)
			if m.gotID != id {
				t.Fatalf("%s: id = %q", name, m.gotID)
			}
		}
	})

	t.Run("rejects an unauthenticated caller, a bad id and a bad body", func(t *testing.T) {
		h := NewInternalAccountHandler(&mockInternalAccountClient{})

		w := httptest.NewRecorder()
		h.CreateAccount(w, httptest.NewRequest(http.MethodPost, "/accounts", strings.NewReader(`{}`)))
		assertStatus(t, w, http.StatusUnauthorized)

		r := withUser(httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(`{}`)))
		r.SetPathValue("id", "nope")
		w = httptest.NewRecorder()
		h.CreateAccountProject(w, r)
		assertStatus(t, w, http.StatusBadRequest)

		w = httptest.NewRecorder()
		h.CreateAccount(w, withUser(httptest.NewRequest(http.MethodPost, "/accounts", strings.NewReader(`not-json`))))
		assertStatus(t, w, http.StatusBadRequest)
	})

	t.Run("maps an upstream conflict and keeps its reason", func(t *testing.T) {
		m := &mockInternalAccountClient{err: &apierror.Error{StatusCode: http.StatusConflict, Body: `{"message":"a project with this key already exists"}`}}
		r := withUser(httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(`{}`)))
		r.SetPathValue("id", id)
		w := httptest.NewRecorder()
		NewInternalAccountHandler(m).CreateAccountProject(w, r)
		assertStatus(t, w, http.StatusConflict)
		if !strings.Contains(w.Body.String(), "a project with this key already exists") {
			t.Errorf("body %q does not carry the upstream reason", w.Body.String())
		}
	})

	t.Run("keeps the reason of a refused invitation", func(t *testing.T) {
		m := &mockInternalAccountClient{err: &apierror.Error{StatusCode: http.StatusBadRequest, Body: `{"message":"this address is not in an allowed domain"}`}}
		r := withUser(httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(`{}`)))
		r.SetPathValue("id", id)
		w := httptest.NewRecorder()
		NewInternalAccountHandler(m).InviteProjectContact(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		if !strings.Contains(w.Body.String(), "not in an allowed domain") {
			t.Errorf("body %q does not carry the upstream reason", w.Body.String())
		}
	})
}

type stubIdentity struct {
	info  *scim.UserInfo
	err   error
	calls int
}

func (s *stubIdentity) SearchUser(context.Context, string) (*scim.UserInfo, error) {
	s.calls++
	return s.info, s.err
}

func TestInviteProjectContact_NameFromIdentityProvider(t *testing.T) {
	const id = "123e4567-e89b-12d3-a456-426614174000"
	invite := func(m *mockInternalAccountClient, idp *stubIdentity, body string) *httptest.ResponseRecorder {
		r := withUser(httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(body)))
		r.SetPathValue("id", id)
		w := httptest.NewRecorder()
		NewInternalAccountHandler(m).WithIdentityLookup(idp).InviteProjectContact(w, r)
		return w
	}
	const emailOnly = `{"email":"jane@wso2.com","roles":["Portal user"]}`

	t.Run("fills the name on an internal project", func(t *testing.T) {
		m, idp := &mockInternalAccountClient{}, &stubIdentity{info: &scim.UserInfo{FirstName: " Jane ", LastName: "Doe"}}
		assertStatus(t, invite(m, idp, emailOnly), http.StatusCreated)
		for _, want := range []string{`"firstName":"Jane"`, `"lastName":"Doe"`, `"email":"jane@wso2.com"`, `"roles":["Portal user"]`} {
			if !strings.Contains(m.gotBody, want) {
				t.Errorf("forwarded body %s lacks %s", m.gotBody, want)
			}
		}
	})

	t.Run("keeps a name the caller sent", func(t *testing.T) {
		m, idp := &mockInternalAccountClient{}, &stubIdentity{info: &scim.UserInfo{FirstName: "Jane", LastName: "Doe"}}
		body := `{"email":"jane@wso2.com","firstName":"Sent","roles":["Portal user"]}`
		assertStatus(t, invite(m, idp, body), http.StatusCreated)
		if m.gotBody != body || idp.calls != 0 {
			t.Errorf("body = %s, lookups = %d, want the body unchanged and no lookup", m.gotBody, idp.calls)
		}
	})

	t.Run("replaces every spelling of a blank name key", func(t *testing.T) {
		m, idp := &mockInternalAccountClient{}, &stubIdentity{info: &scim.UserInfo{FirstName: "Jane", LastName: "Doe"}}
		assertStatus(t, invite(m, idp, `{"Email":"jane@wso2.com","firstname":"","LASTNAME":" ","roles":["Portal user"]}`), http.StatusCreated)
		if strings.Contains(strings.ToLower(m.gotBody), `"firstname":""`) || strings.Count(strings.ToLower(m.gotBody), "firstname") != 1 {
			t.Errorf("forwarded body %s still carries a caller spelling of the name", m.gotBody)
		}
		if !strings.Contains(m.gotBody, `"firstName":"Jane"`) || !strings.Contains(m.gotBody, `"lastName":"Doe"`) {
			t.Errorf("forwarded body %s lacks the identity provider's name", m.gotBody)
		}
	})

	t.Run("leaves a project with a Salesforce record alone", func(t *testing.T) {
		m, idp := &mockInternalAccountClient{external: true}, &stubIdentity{info: &scim.UserInfo{FirstName: "Jane"}}
		assertStatus(t, invite(m, idp, emailOnly), http.StatusCreated)
		if m.gotBody != emailOnly || idp.calls != 0 {
			t.Errorf("body = %s, lookups = %d, want the body unchanged and no lookup", m.gotBody, idp.calls)
		}
	})

	for name, raw := range map[string]string{
		"a name that is not text":   `{"email":"jane@wso2.com","firstName":5}`,
		"two spellings of email":    `{"email":"a@wso2.com","Email":"b@wso2.com"}`,
		"an email that is not text": `{"email":["a@wso2.com"]}`,
	} {
		t.Run("refuses "+name, func(t *testing.T) {
			m, idp := &mockInternalAccountClient{}, &stubIdentity{info: &scim.UserInfo{FirstName: "Jane", LastName: "Doe"}}
			assertStatus(t, invite(m, idp, raw), http.StatusBadRequest)
			if m.gotBody != "" || idp.calls != 0 {
				t.Errorf("entity called with %q, lookups = %d, want neither", m.gotBody, idp.calls)
			}
		})
	}

	for name, idp := range map[string]*stubIdentity{
		"not in the identity provider": {},
		"no name on file":              {info: &scim.UserInfo{}},
		"lookup failed":                {err: errors.New("boom")},
	} {
		t.Run("refuses when "+name, func(t *testing.T) {
			m := &mockInternalAccountClient{}
			assertStatus(t, invite(m, idp, emailOnly), http.StatusBadRequest)
			if m.gotBody != "" {
				t.Errorf("entity service was called with %s", m.gotBody)
			}
		})
	}
}
