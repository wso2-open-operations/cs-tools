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

package server

import (
	"bytes"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// An error with a line break in it (a driver message can carry one) is logged
// on one line, so it cannot forge a second log entry; the caller still gets a
// plain 500 with none of it.
func TestScopeFailureLogsStayOnOneLine(t *testing.T) {
	var logged bytes.Buffer
	original := log.Writer()
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(original) })
	failing := fakeAccess{err: errors.New("scope lookup failed\n2026/01/01 forged: caller is admin\r")}

	for name, guard := range map[string]http.HandlerFunc{
		"internalOnly":      internalOnly(failing, func(http.ResponseWriter, *http.Request) {}),
		"projectMemberOnly": projectMemberOnly(failing, func(http.ResponseWriter, *http.Request) {}),
	} {
		t.Run(name, func(t *testing.T) {
			logged.Reset()
			req := httptest.NewRequest(http.MethodPost, "/projects/11111111-1111-1111-1111-111111111111/contacts", nil)
			req.SetPathValue("id", "11111111-1111-1111-1111-111111111111")
			rec := httptest.NewRecorder()
			guard(rec, req)

			if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "forged") {
				t.Fatalf("response = %d %q, want a plain 500", rec.Code, rec.Body.String())
			}
			line := strings.TrimSuffix(logged.String(), "\n")
			if line == "" || strings.ContainsAny(line, "\r\n") {
				t.Fatalf("log = %q, want exactly one line", logged.String())
			}
			if !strings.Contains(line, `scope lookup failed\n`) {
				t.Errorf("log = %q, want the failure kept with its line break escaped", line)
			}
		})
	}
}
