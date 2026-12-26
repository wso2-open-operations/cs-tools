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
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/service"
)

// Every announcement-request route is registered behind internalOnly.
func TestAnnouncementRequestRoutesAreInternalOnly(t *testing.T) {
	src, err := os.ReadFile("routes.go")
	if err != nil {
		t.Fatalf("read routes.go: %v", err)
	}
	checked := 0
	for _, line := range strings.Split(string(src), "\n") {
		if !strings.Contains(line, `/announcement-requests`) || !strings.Contains(line, "mux.HandleFunc(") {
			continue
		}
		checked++
		if !strings.Contains(line, "internalOnly(accessSvc, announcementRequestHandler.") {
			t.Errorf("route is not wrapped in internalOnly: %s", strings.TrimSpace(line))
		}
	}
	if checked != 14 {
		t.Fatalf("checked %d announcement-request routes, want 14", checked)
	}
}

// Create draft is reachable by an unrestricted internal caller only: an
// external caller and a project-scoped internal caller are refused.
func TestAnnouncementRequestCreateDraftGate(t *testing.T) {
	cases := []struct {
		name   string
		scope  service.AccessScope
		want   int
		called bool
	}{
		{"unrestricted internal passes", service.AccessScope{Unrestricted: true}, http.StatusOK, true},
		{"external caller is refused", service.AccessScope{ViewerEmail: "jane.doe@example.com"}, http.StatusForbidden, false},
		{"project-scoped internal is refused", service.AccessScope{HasInternalAccess: true, ViewerEmail: "jane.doe@example.com"}, http.StatusForbidden, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			h := internalOnly(fakeAccess{scope: tc.scope}, func(w http.ResponseWriter, _ *http.Request) { called = true })
			rec := httptest.NewRecorder()
			h(rec, httptest.NewRequest(http.MethodPost, "/announcement-requests", strings.NewReader(`{}`)))
			if called != tc.called {
				t.Fatalf("handler called = %v, want %v", called, tc.called)
			}
			if !tc.called && rec.Code != tc.want {
				t.Fatalf("status = %d, want %d", rec.Code, tc.want)
			}
		})
	}
}
