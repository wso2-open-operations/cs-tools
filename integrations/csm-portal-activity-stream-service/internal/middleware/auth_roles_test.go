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
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-portal-activity-stream-service/internal/middleware"
)

func TestAuth_RolesClaim(t *testing.T) {
	tests := []struct {
		name  string
		claim any
		want  []string
	}{
		{"absent", nil, nil},
		{"string", "example-case-reader", []string{"example-case-reader"}},
		{"empty string", "", nil},
		{"array", []string{"a", "b"}, []string{"a", "b"}},
		{"number", 7, nil},
		{"mixed array", []any{"a", 7}, nil},
		{"object", map[string]any{"value": "a"}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			claims := map[string]any{"email": "jane.doe@example.com", "userid": "uid-123"}
			if tt.claim != nil {
				claims["roles"] = tt.claim
			}
			var got *middleware.UserInfo
			h := middleware.Auth(testConfig())(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				got = middleware.UserInfoFromContext(r.Context())
			}))
			req := httptest.NewRequest(http.MethodGet, "/cases", nil)
			req.Header.Set("x-jwt-assertion", makeTestJWT(claims))
			// A role in the client-sent identity token must have no effect.
			req.Header.Set("x-user-id-token", makeTestJWT(map[string]any{"roles": "from-id-token"}))
			h.ServeHTTP(httptest.NewRecorder(), req)

			if got == nil {
				t.Fatal("request was rejected")
			}
			if !slices.Equal(got.Roles, tt.want) {
				t.Errorf("Roles = %q, want %q", got.Roles, tt.want)
			}
		})
	}
}
