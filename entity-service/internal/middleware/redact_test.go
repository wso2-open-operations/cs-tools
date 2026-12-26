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
// KIND, either express or implied. See the License for the
// specific language governing permissions and limitations
// under the License.

package middleware

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestRedactPath(t *testing.T) {
	const p = "/projects/3f1e8d6a-3b4c-4d5e-8f90-123456789abc"
	const row = "5b3e8d6a-3b4c-4d5e-8f90-123456789abc"
	tests := []struct {
		method, path, want string
	}{
		{http.MethodPatch, p + "/contacts/jane.doe@example.com", p + "/contacts/{email}"},
		{http.MethodDelete, p + "/contacts/jane.doe@example.com", p + "/contacts/{email}"},
		{http.MethodPost, p + "/contacts/jane.doe@example.com/resend-invitation", p + "/contacts/{email}/resend-invitation"},
		{http.MethodDelete, p + "/contacts/jane/doe@example.com", p + "/contacts/{email}"},
		// Not addresses: left readable.
		{http.MethodGet, p + "/contacts/" + row, p + "/contacts/" + row},
		{http.MethodPost, p + "/contacts/search", p + "/contacts/search"},
		{http.MethodPost, p + "/contacts/validate", p + "/contacts/validate"},
		{http.MethodPost, p + "/contacts", p + "/contacts"},
		{http.MethodPatch, p + "/memberships/" + row, p + "/memberships/" + row},
		{http.MethodDelete, p + "/memberships/" + row, p + "/memberships/" + row},
		{http.MethodPost, p + "/memberships/" + row + "/resend-invitation", p + "/memberships/" + row + "/resend-invitation"},
		{http.MethodGet, "/cases/c-1", "/cases/c-1"},
	}
	for _, tc := range tests {
		if got := RedactPath(tc.method, tc.path); got != tc.want {
			t.Errorf("RedactPath(%s, %q) = %q, want %q", tc.method, tc.path, got, tc.want)
		}
	}
}

// TestLoggerRedactsTheContactAddress: the access log line of an address-keyed
// membership write, including one nothing is registered for (404/405), holds
// no address.
func TestLoggerRedactsTheContactAddress(t *testing.T) {
	var buf bytes.Buffer
	log.SetOutput(&buf)
	defer log.SetOutput(os.Stderr)

	h := Logger(http.NotFoundHandler())
	req := httptest.NewRequest(http.MethodDelete, "/projects/p-1/contacts/jane.doe%40example.com", nil)
	h.ServeHTTP(httptest.NewRecorder(), req)

	out := buf.String()
	if strings.Contains(out, "jane.doe") || strings.Contains(out, "example.com") {
		t.Errorf("an address reached the access log: %s", out)
	}
	if !strings.Contains(out, "/projects/p-1/contacts/{email}") {
		t.Errorf("access log = %s", out)
	}
}
