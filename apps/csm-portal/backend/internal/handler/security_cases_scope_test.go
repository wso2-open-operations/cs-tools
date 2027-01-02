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
	"testing"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/entity"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/middleware"
)

// HideSecurityComplianceCases marks the request of everyone who is not a
// cs_engineer, admin, cs_lead or security_team, and nobody else. The mark is read
// back from the header the real entity client sends.
func TestHideSecurityComplianceCases(t *testing.T) {
	cfg := AccessConfig{
		Viewer: []string{"viewer"}, CsEngineer: []string{"engineer"}, Admin: []string{"admin"},
		CsLead: []string{"lead"}, SecurityTeam: []string{"security"}, CommentUpdater: []string{"updater"},
	}
	g := NewAccessGuard(cfg)

	var gotHeader string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"t","token_type":"Bearer","expires_in":3600}`))
			return
		}
		gotHeader = r.Header.Get("x-hide-security-cases")
	}))
	defer upstream.Close()
	client := entity.NewCustomerEntityClient(entity.CustomerEntityConfig{BaseURL: upstream.URL, TokenURL: upstream.URL + "/token", ClientID: "c", ClientSecret: "s"})

	tests := []struct {
		name     string
		roles    []string
		signedIn bool
		hidden   bool
	}{
		{"cs_engineer sees them", []string{"engineer"}, true, false},
		{"admin sees them", []string{"admin"}, true, false},
		{"cs_lead sees them", []string{"lead"}, true, false},
		{"security_team sees them", []string{"security"}, true, false},
		{"a viewer does not", []string{"viewer"}, true, true},
		{"comment_updater alone does not", []string{"updater"}, true, true},
		{"a viewer who is also security_team does", []string{"viewer", "security"}, true, false},
		{"no portal role does not", []string{"other"}, true, true},
		{"no roles at all does not", nil, true, true},
		{"no signed-in user is left alone (health checks)", nil, false, false},
	}
	for _, tt := range tests {
		gotHeader = ""
		// The handler behind the middleware makes one entity call, as every route does.
		h := g.HideSecurityComplianceCases(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			if err := client.Health(r.Context()); err != nil {
				t.Errorf("%s: %v", tt.name, err)
			}
		}))
		req := httptest.NewRequest(http.MethodGet, "/x", nil)
		if tt.signedIn {
			req = req.WithContext(middleware.WithUserInfo(req.Context(), &middleware.UserInfo{Email: "u@example.com", UserID: "u", Roles: tt.roles}))
		}
		h.ServeHTTP(httptest.NewRecorder(), req)

		if got := gotHeader == "true"; got != tt.hidden {
			t.Errorf("%s: hidden = %v, want %v", tt.name, got, tt.hidden)
		}
	}
}
