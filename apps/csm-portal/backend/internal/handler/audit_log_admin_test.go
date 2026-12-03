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
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/apierror"
)

type fakeAuditLogClient struct {
	got  string
	body string
	err  error
}

func (f *fakeAuditLogClient) SearchAuditLog(_ context.Context, body []byte) ([]byte, error) {
	f.got, f.body = "search", string(body)
	return []byte(`{"entries":[],"nextCursor":""}`), f.err
}
func (f *fakeAuditLogClient) ListAuditTables(context.Context) ([]byte, error) {
	f.got = "tables"
	return []byte(`{"tables":[]}`), f.err
}
func (f *fakeAuditLogClient) ListAuditTableColumns(_ context.Context, table string) ([]byte, error) {
	f.got = "columns " + table
	return []byte(`{"columns":[]}`), f.err
}
func (f *fakeAuditLogClient) PutAuditTable(_ context.Context, table string, body []byte) ([]byte, error) {
	f.got, f.body = "put "+table, string(body)
	return nil, f.err
}
func (f *fakeAuditLogClient) PatchAuditTable(_ context.Context, table string, body []byte) ([]byte, error) {
	f.got, f.body = "patch "+table, string(body)
	return nil, f.err
}

func auditTableRequest(method, table, body string) *http.Request {
	var r *http.Request
	if body == "" {
		r = httptest.NewRequest(method, "/audit-log/tables/"+table, nil)
	} else {
		r = httptest.NewRequest(method, "/audit-log/tables/"+table, strings.NewReader(body))
	}
	r.SetPathValue("table", table)
	return r
}

func TestAuditLogAdmin_ForwardsEachCallAndNeverCachesTheAnswer(t *testing.T) {
	fake := &fakeAuditLogClient{}
	h := NewAuditLogAdminHandler(fake)

	w := httptest.NewRecorder()
	h.Search(w, withUser(httptest.NewRequest(http.MethodPost, "/audit-log/search", strings.NewReader(`{"filters":{"tableName":"account"}}`))))
	if w.Code != http.StatusOK || fake.got != "search" || fake.body != `{"filters":{"tableName":"account"}}` {
		t.Fatalf("search: status %d, forwarded %q %q", w.Code, fake.got, fake.body)
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("search: Cache-Control = %q, want no-store: the rows hold old and new values", w.Header().Get("Cache-Control"))
	}

	// The default search has no body and must run, not be refused as invalid JSON.
	w = httptest.NewRecorder()
	h.Search(w, withUser(httptest.NewRequest(http.MethodPost, "/audit-log/search", nil)))
	if w.Code != http.StatusOK || fake.got != "search" || fake.body != "" {
		t.Fatalf("search without a body: status %d, forwarded %q %q", w.Code, fake.got, fake.body)
	}

	w = httptest.NewRecorder()
	h.ListTables(w, withUser(httptest.NewRequest(http.MethodGet, "/audit-log/tables", nil)))
	if w.Code != http.StatusOK || fake.got != "tables" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("tables: status %d, forwarded %q", w.Code, fake.got)
	}

	w = httptest.NewRecorder()
	h.ListColumns(w, withUser(auditTableRequest(http.MethodGet, "account", "")))
	if w.Code != http.StatusOK || fake.got != "columns account" {
		t.Fatalf("columns: status %d, forwarded %q", w.Code, fake.got)
	}

	w = httptest.NewRecorder()
	h.PutTable(w, withUser(auditTableRequest(http.MethodPut, "account", `{"maskedColumns":["phone"]}`)))
	if w.Code != http.StatusNoContent || fake.got != "put account" || fake.body != `{"maskedColumns":["phone"]}` {
		t.Fatalf("put: status %d, forwarded %q %q", w.Code, fake.got, fake.body)
	}

	// Registering with the defaults needs no body.
	w = httptest.NewRecorder()
	h.PutTable(w, withUser(auditTableRequest(http.MethodPut, "account", "")))
	if w.Code != http.StatusNoContent || fake.got != "put account" || fake.body != "" {
		t.Fatalf("put without a body: status %d, forwarded %q %q", w.Code, fake.got, fake.body)
	}

	w = httptest.NewRecorder()
	h.PatchTable(w, withUser(auditTableRequest(http.MethodPatch, "account", `{"enabled":false,"reason":"retired"}`)))
	if w.Code != http.StatusNoContent || fake.got != "patch account" {
		t.Fatalf("patch: status %d, forwarded %q", w.Code, fake.got)
	}
}

func TestAuditLogAdmin_RefusesABadRequestWithoutCallingOut(t *testing.T) {
	fake := &fakeAuditLogClient{}
	h := NewAuditLogAdminHandler(fake)

	for name, call := range map[string]func(*httptest.ResponseRecorder){
		"search, body is not JSON": func(w *httptest.ResponseRecorder) {
			h.Search(w, withUser(httptest.NewRequest(http.MethodPost, "/audit-log/search", strings.NewReader("nope"))))
		},
		"columns, table name has a quote": func(w *httptest.ResponseRecorder) {
			h.ListColumns(w, withUser(auditTableRequest(http.MethodGet, `a"b`, "")))
		},
		"put, table name starts with a digit": func(w *httptest.ResponseRecorder) {
			h.PutTable(w, withUser(auditTableRequest(http.MethodPut, "1account", `{}`)))
		},
		"put, body is not JSON": func(w *httptest.ResponseRecorder) {
			h.PutTable(w, withUser(auditTableRequest(http.MethodPut, "account", "nope")))
		},
		"patch, no body": func(w *httptest.ResponseRecorder) {
			h.PatchTable(w, withUser(auditTableRequest(http.MethodPatch, "account", "")))
		},
	} {
		w := httptest.NewRecorder()
		call(w)
		if w.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", name, w.Code)
		}
	}
	if fake.got != "" {
		t.Fatalf("a bad request was forwarded: %q", fake.got)
	}

	// No signed-in person is a 401 on every call.
	w := httptest.NewRecorder()
	h.ListTables(w, httptest.NewRequest(http.MethodGet, "/audit-log/tables", nil))
	if w.Code != http.StatusUnauthorized || fake.got != "" {
		t.Fatalf("no user: status %d, forwarded %q", w.Code, fake.got)
	}
}

// entity-service's own words are passed on only where the caller can act on them: a
// refused change or search. A refusal of the person, or a failure inside, gets a fixed
// message.
func TestAuditLogAdmin_MapsUpstreamErrors(t *testing.T) {
	cases := map[string]struct {
		err         error
		wantStatus  int
		wantMessage string
	}{
		"a refused change keeps the reason": {&apierror.Error{StatusCode: http.StatusBadRequest, Body: `{"message":"maskedColumns: the table has no column \"phoen\""}`},
			http.StatusBadRequest, `maskedColumns: the table has no column "phoen"`},
		"not the CSM portal's person is a fixed 403": {&apierror.Error{StatusCode: http.StatusForbidden, Body: `{"message":"only a CSM admin can use the audit log"}`},
			http.StatusForbidden, ErrMsgForbidden},
		"a busy table is a retryable 503": {&apierror.Error{StatusCode: http.StatusServiceUnavailable, Body: `{"message":"x"}`},
			http.StatusServiceUnavailable, "Failed to save the audit settings. If the table is busy, try again in a moment."},
		"a failure inside is not echoed": {&apierror.Error{StatusCode: http.StatusInternalServerError, Body: `{"message":"pq: relation csm_audit_log"}`},
			http.StatusInternalServerError, "Failed to save the audit settings. If the table is busy, try again in a moment."},
	}
	for name, tc := range cases {
		h := NewAuditLogAdminHandler(&fakeAuditLogClient{err: tc.err})
		w := httptest.NewRecorder()
		h.PutTable(w, withUser(auditTableRequest(http.MethodPut, "account", `{}`)))
		if w.Code != tc.wantStatus {
			t.Errorf("%s: status %d, want %d", name, w.Code, tc.wantStatus)
			continue
		}
		assertErrorMessage(t, w, tc.wantMessage)
		if strings.Contains(w.Body.String(), "csm_audit_log") {
			t.Errorf("%s: an internal name leaked: %s", name, w.Body.String())
		}
	}
}

// Every audit log route is admin-only: the log holds old and new values of everything
// that is audited, and choosing what is audited changes the record itself.
func TestAuditLogAdmin_EveryRouteIsPermAdmin(t *testing.T) {
	src, err := os.ReadFile("../../cmd/server/main.go")
	if err != nil {
		t.Fatalf("read main.go: %v", err)
	}
	for _, route := range []string{
		`POST /audit-log/search`,
		`GET /audit-log/tables`,
		`GET /audit-log/tables/{table}/columns`,
		`PUT /audit-log/tables/{table}`,
		`PATCH /audit-log/tables/{table}`,
	} {
		if !regexp.MustCompile(`route\("` + regexp.QuoteMeta(route) + `",\s*handler\.PermAdmin,`).Match(src) {
			t.Errorf("%s must be registered with handler.PermAdmin", route)
		}
	}
}
