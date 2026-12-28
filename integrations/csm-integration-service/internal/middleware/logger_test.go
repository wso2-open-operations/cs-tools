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

package middleware_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/operations/csm-integration-service/internal/middleware"
)

func TestLogger_CallsNextAndPreservesResponse(t *testing.T) {
	t.Parallel()

	var nextCalled bool
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nextCalled = true
		w.WriteHeader(http.StatusTeapot)
		_, _ = w.Write([]byte("hello"))
	})

	r := httptest.NewRequest(http.MethodGet, "/some/path", nil)
	w := httptest.NewRecorder()
	middleware.Logger(next).ServeHTTP(w, r)

	if !nextCalled {
		t.Fatal("Logger did not call the wrapped handler")
	}
	if w.Code != http.StatusTeapot {
		t.Errorf("status = %d, want %d", w.Code, http.StatusTeapot)
	}
	if body := w.Body.String(); body != "hello" {
		t.Errorf("body = %q, want %q", body, "hello")
	}
}

func TestLogger_DefaultsStatusToOKWhenUnset(t *testing.T) {
	t.Parallel()

	// A handler that never calls WriteHeader explicitly (net/http defaults this to 200).
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})

	r := httptest.NewRequest(http.MethodGet, "/", nil)
	w := httptest.NewRecorder()
	middleware.Logger(next).ServeHTTP(w, r)

	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want %d", w.Code, http.StatusOK)
	}
}

// fakeAssertion builds an unsigned, decode-only JWT-shaped string with the
// given raw JSON claims payload.
func fakeAssertion(payload string) string {
	enc := base64.RawURLEncoding.EncodeToString
	return enc([]byte(`{"alg":"none"}`)) + "." + enc([]byte(payload)) + "."
}

// captureLog runs Logger over a handler that writes 418 and "hello", with the
// given x-jwt-assertion header value (skipped when empty), and returns the
// "request completed" record as a map plus the recorder and raw log output.
func captureLog(t *testing.T, header string) (map[string]any, *httptest.ResponseRecorder, string) {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTeapot)
		_, _ = w.Write([]byte("hello"))
	})
	r := httptest.NewRequest(http.MethodGet, "/some/path", nil)
	if header != "" {
		r.Header.Set(middleware.JWTAssertionHeader, header)
	}
	w := httptest.NewRecorder()
	middleware.Logger(next).ServeHTTP(w, r)

	var rec map[string]any
	if err := json.Unmarshal(buf.Bytes(), &rec); err != nil {
		t.Fatalf("decode log record %q: %v", buf.String(), err)
	}
	return rec, w, buf.String()
}

// Not parallel: captureLog swaps the process-wide default slog logger.
func TestLogger_CallerClientID(t *testing.T) {
	const clientID = "test-client-id-0001"
	tests := []struct {
		name   string
		header string
		want   string
	}{
		{"client_id claim", fakeAssertion(`{"client_id":"` + clientID + `"}`), clientID},
		{"client_id wins over azp", fakeAssertion(`{"client_id":"` + clientID + `","azp":"other-client"}`), clientID},
		{"azp fallback", fakeAssertion(`{"azp":"` + clientID + `"}`), clientID},
		{"missing header", "", "unknown"},
		{"malformed token", "not-a-jwt", "unknown"},
		{"undecodable payload", "a.!!!not-base64!!!.c", "unknown"},
		{"no client claims", fakeAssertion(`{"sub":"someone"}`), "unknown"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec, w, _ := captureLog(t, tt.header)
			if rec["msg"] != "request completed" {
				t.Errorf("msg = %v, want %q", rec["msg"], "request completed")
			}
			if rec["caller_client_id"] != tt.want {
				t.Errorf("caller_client_id = %v, want %q", rec["caller_client_id"], tt.want)
			}
			if w.Code != http.StatusTeapot {
				t.Errorf("status = %d, want %d", w.Code, http.StatusTeapot)
			}
			if body := w.Body.String(); body != "hello" {
				t.Errorf("body = %q, want %q", body, "hello")
			}
		})
	}
}

func TestLogger_NeverLogsTokenOrOtherClaims(t *testing.T) {
	header := fakeAssertion(`{"client_id":"test-client-id-0001","sub":"fictional-subject-value","scope":"fictional-scope-value"}`)
	_, _, out := captureLog(t, header)
	for _, leaked := range []string{header, "fictional-subject-value", "fictional-scope-value"} {
		if strings.Contains(out, leaked) {
			t.Errorf("log output leaks %q: %s", leaked, out)
		}
	}
}
