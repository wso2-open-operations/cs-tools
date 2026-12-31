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
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/apierror"
)

// readServerRouteSources returns the source of cmd/server's route
// registration: main.go and every routes_*.go file next to it.
func readServerRouteSources(t *testing.T) []byte {
	t.Helper()
	files, err := filepath.Glob("../../cmd/server/routes_*.go")
	if err != nil {
		t.Fatalf("list route files: %v", err)
	}
	if len(files) == 0 {
		t.Fatal("found no cmd/server/routes_*.go file; the pattern in this test is stale")
	}
	var src []byte
	for _, name := range append([]string{"../../cmd/server/main.go"}, files...) {
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		src = append(src, b...)
		src = append(src, '\n')
	}
	return src
}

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
func (f *fakeAuditLogClient) CreateAuditChangeRequest(_ context.Context, body []byte) ([]byte, error) {
	f.got, f.body = "create request", string(body)
	return []byte(`{"id":"r1","status":"PENDING"}`), f.err
}
func (f *fakeAuditLogClient) ListAuditChangeRequests(_ context.Context, status string) ([]byte, error) {
	f.got = "list requests " + status
	return []byte(`{"requests":[]}`), f.err
}
func (f *fakeAuditLogClient) DecideAuditChangeRequest(_ context.Context, id, decision string, body []byte) ([]byte, error) {
	f.got, f.body = decision+" "+id, string(body)
	return []byte(`{"id":"` + id + `","status":"APPROVED"}`), f.err
}

const auditRequestID = "0199aaaa-0000-7000-8000-000000000001"

func auditTableRequest(method, table, body string) *http.Request {
	r := httptest.NewRequest(method, "/audit-log/tables/"+table, nil)
	r.SetPathValue("table", table)
	return r
}

func auditDecideRequest(id, body string) *http.Request {
	var r *http.Request
	if body == "" {
		r = httptest.NewRequest(http.MethodPost, "/audit-log/requests/"+id+"/approve", nil)
	} else {
		r = httptest.NewRequest(http.MethodPost, "/audit-log/requests/"+id+"/approve", strings.NewReader(body))
	}
	r.SetPathValue("id", id)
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
	h.CreateRequest(w, withUser(httptest.NewRequest(http.MethodPost, "/audit-log/requests", strings.NewReader(`{"tableName":"account","action":"START"}`))))
	if w.Code != http.StatusCreated || fake.got != "create request" || fake.body != `{"tableName":"account","action":"START"}` || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("create request: status %d, forwarded %q %q", w.Code, fake.got, fake.body)
	}

	w = httptest.NewRecorder()
	h.ListRequests(w, withUser(httptest.NewRequest(http.MethodGet, "/audit-log/requests?status=PENDING", nil)))
	if w.Code != http.StatusOK || fake.got != "list requests PENDING" {
		t.Fatalf("list requests: status %d, forwarded %q", w.Code, fake.got)
	}

	for name, call := range map[string]func(http.ResponseWriter, *http.Request){"approve": h.Approve, "reject": h.Reject, "cancel": h.Cancel} {
		w = httptest.NewRecorder()
		call(w, withUser(auditDecideRequest(auditRequestID, `{"note":"ok"}`)))
		if w.Code != http.StatusOK || fake.got != name+" "+auditRequestID || fake.body != `{"note":"ok"}` {
			t.Fatalf("%s: status %d, forwarded %q %q", name, w.Code, fake.got, fake.body)
		}
	}

	// A decision needs no body (an approval, a cancel).
	w = httptest.NewRecorder()
	h.Approve(w, withUser(auditDecideRequest(auditRequestID, "")))
	if w.Code != http.StatusOK || fake.body != "" {
		t.Fatalf("approve without a body: status %d, forwarded %q", w.Code, fake.body)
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
		"create request, no body": func(w *httptest.ResponseRecorder) {
			h.CreateRequest(w, withUser(httptest.NewRequest(http.MethodPost, "/audit-log/requests", nil)))
		},
		"create request, body is not JSON": func(w *httptest.ResponseRecorder) {
			h.CreateRequest(w, withUser(httptest.NewRequest(http.MethodPost, "/audit-log/requests", strings.NewReader("nope"))))
		},
		"list requests, status is not a word": func(w *httptest.ResponseRecorder) {
			h.ListRequests(w, withUser(httptest.NewRequest(http.MethodGet, "/audit-log/requests?status=a%22b", nil)))
		},
		"approve, id is not a UUID": func(w *httptest.ResponseRecorder) {
			h.Approve(w, withUser(auditDecideRequest("1;drop", `{}`)))
		},
		"reject, no body (a note is required)": func(w *httptest.ResponseRecorder) {
			h.Reject(w, withUser(auditDecideRequest(auditRequestID, "")))
		},
		"search, body is not an object": func(w *httptest.ResponseRecorder) {
			h.Search(w, withUser(httptest.NewRequest(http.MethodPost, "/audit-log/search", strings.NewReader("[]"))))
		},
		"create request, body is null": func(w *httptest.ResponseRecorder) {
			h.CreateRequest(w, withUser(httptest.NewRequest(http.MethodPost, "/audit-log/requests", strings.NewReader("null"))))
		},
		"reject, body is a string": func(w *httptest.ResponseRecorder) {
			h.Reject(w, withUser(auditDecideRequest(auditRequestID, `"x"`)))
		},
		"approve, body is not JSON": func(w *httptest.ResponseRecorder) {
			h.Approve(w, withUser(auditDecideRequest(auditRequestID, "nope")))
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
		"a request the table already has waiting keeps the reason": {&apierror.Error{StatusCode: http.StatusConflict, Body: `{"message":"the table already has a request waiting for approval"}`},
			http.StatusConflict, "the table already has a request waiting for approval"},
		"not the CSM portal's person is a fixed 403": {&apierror.Error{StatusCode: http.StatusForbidden, Body: `{"message":"only a CSM admin can use the audit log"}`},
			http.StatusForbidden, ErrMsgForbidden},
		"a busy table is a retryable 503": {&apierror.Error{StatusCode: http.StatusServiceUnavailable, Body: `{"message":"x"}`},
			http.StatusServiceUnavailable, "Failed to send the request. Try again in a moment."},
		"a failure inside is not echoed": {&apierror.Error{StatusCode: http.StatusInternalServerError, Body: `{"message":"pq: relation csm_audit_log"}`},
			http.StatusInternalServerError, "Failed to send the request. Try again in a moment."},
	}
	for name, tc := range cases {
		h := NewAuditLogAdminHandler(&fakeAuditLogClient{err: tc.err})
		w := httptest.NewRecorder()
		h.CreateRequest(w, withUser(httptest.NewRequest(http.MethodPost, "/audit-log/requests", strings.NewReader(`{}`))))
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
	src := readServerRouteSources(t)
	for _, route := range []string{
		`POST /audit-log/search`,
		`GET /audit-log/tables`,
		`GET /audit-log/tables/{table}/columns`,
		`POST /audit-log/requests`,
		`GET /audit-log/requests`,
		`POST /audit-log/requests/{id}/approve`,
		`POST /audit-log/requests/{id}/reject`,
		`POST /audit-log/requests/{id}/cancel`,
	} {
		if !regexp.MustCompile(`route\("` + regexp.QuoteMeta(route) + `",\s*handler\.PermAdmin,`).Match(src) {
			t.Errorf("%s must be registered with handler.PermAdmin", route)
		}
	}
}

// Approving, rejecting and cancelling are for people, and each says why it was refused: the
// asker approving their own request, or somebody else cancelling it, is a 403 with
// entity-service's own words, not the fixed "forbidden" the other calls get.
func TestAuditLogAdmin_ADecisionRefusalSaysWhy(t *testing.T) {
	h := NewAuditLogAdminHandler(&fakeAuditLogClient{err: &apierror.Error{StatusCode: http.StatusForbidden,
		Body: `{"message":"another admin has to approve your request"}`}})
	w := httptest.NewRecorder()
	h.Approve(w, withUser(auditDecideRequest(auditRequestID, "")))
	if w.Code != http.StatusForbidden {
		t.Fatalf("status %d, want 403", w.Code)
	}
	assertErrorMessage(t, w, "another admin has to approve your request")

	// Any other call keeps the fixed message.
	h = NewAuditLogAdminHandler(&fakeAuditLogClient{err: &apierror.Error{StatusCode: http.StatusForbidden,
		Body: `{"message":"only a CSM admin can use the audit log"}`}})
	w = httptest.NewRecorder()
	h.ListTables(w, withUser(httptest.NewRequest(http.MethodGet, "/audit-log/tables", nil)))
	assertErrorMessage(t, w, ErrMsgForbidden)
}

// Nothing here changes a table directly any more.
func TestAuditLogAdmin_NoDirectRouteToChangeATable(t *testing.T) {
	src := readServerRouteSources(t)
	if regexp.MustCompile(`route\("(PUT|PATCH|POST|DELETE) /audit-log/tables`).Match(src) {
		t.Error("a route changes an audited table directly; it must go through /audit-log/requests")
	}
}

// A body whose length is not declared (chunked) and turns out to hold no bytes is an
// absent body, as an empty one is; a body with bytes must still be JSON.
func TestAuditLogAdmin_AnEmptyBodyOfUnknownLengthIsNoBody(t *testing.T) {
	fake := &fakeAuditLogClient{}
	h := NewAuditLogAdminHandler(fake)

	unknown := func(body string) *http.Request {
		r := httptest.NewRequest(http.MethodPost, "/audit-log/search", io.NopCloser(strings.NewReader(body)))
		r.ContentLength = -1
		return withUser(r)
	}

	w := httptest.NewRecorder()
	h.Search(w, unknown(""))
	if w.Code != http.StatusOK || fake.got != "search" || fake.body != "" {
		t.Fatalf("empty chunked body: status %d, got %q body %q", w.Code, fake.got, fake.body)
	}

	w = httptest.NewRecorder()
	fake.got = ""
	h.Search(w, unknown("nope"))
	if w.Code != http.StatusBadRequest || fake.got != "" {
		t.Fatalf("malformed chunked body: status %d, got %q", w.Code, fake.got)
	}
}
