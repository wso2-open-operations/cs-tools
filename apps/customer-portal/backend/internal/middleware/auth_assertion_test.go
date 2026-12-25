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
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/entity"
	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/middleware"
)

func assertionJWT(claims map[string]any) string {
	enc := base64.RawURLEncoding
	header := enc.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))
	body, _ := json.Marshal(claims)
	return header + "." + enc.EncodeToString(body) + "." + enc.EncodeToString([]byte("test-sig"))
}

// TestAuthUsesAssertionForIdentity proves the identity and the token forwarded
// to entity-service both come from x-jwt-assertion, whatever other headers the
// request carries.
func TestAuthUsesAssertionForIdentity(t *testing.T) {
	assertion := assertionJWT(map[string]any{"email": "user@example.com", "userid": "uid-123"})
	other := assertionJWT(map[string]any{"email": "someone.else@example.com", "userid": "uid-other"})

	tests := map[string]string{
		"no x-user-id-token header":        "",
		"different x-user-id-token header": other,
	}
	for name, headerValue := range tests {
		t.Run(name, func(t *testing.T) {
			var gotUser *middleware.UserInfo
			var gotToken string
			next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotUser = middleware.UserInfoFromContext(r.Context())
				gotToken = entity.UserIDTokenFromContext(r.Context())
				w.WriteHeader(http.StatusOK)
			})

			r := httptest.NewRequest(http.MethodGet, "/cases", nil)
			r.Header.Set("x-jwt-assertion", assertion)
			if headerValue != "" {
				r.Header.Set("x-user-id-token", headerValue)
			}
			w := httptest.NewRecorder()
			cfg := middleware.Config{TokenValidatorEnabled: false}
			middleware.Auth(cfg)(next).ServeHTTP(w, r)

			if w.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
			}
			if gotUser == nil || gotUser.Email != "user@example.com" {
				t.Errorf("identity = %+v, want the assertion's user", gotUser)
			}
			if gotToken != assertion {
				t.Errorf("forwarded token = %q, want the x-jwt-assertion value", gotToken)
			}
		})
	}
}
