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


package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend-v2/internal/entity"
)

func TestScopeMine(t *testing.T) {
	cases := []struct {
		name   string
		url    string
		user   bool
		scoped bool
	}{
		{"scope=mine narrows", "/projects/search?scope=mine", true, true},
		{"no param leaves the request alone", "/projects/search", true, false},
		{"other value leaves the request alone", "/projects/search?scope=all", true, false},
		{"no user leaves the request alone", "/projects/search?scope=mine", false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got bool
			h := ScopeMine(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				got = entity.ScopedToMemberships(r.Context())
			}))
			req := httptest.NewRequest(http.MethodPost, tc.url, nil)
			if tc.user {
				req = req.WithContext(WithUserInfo(req.Context(), &UserInfo{UserID: "u"}))
			}
			h.ServeHTTP(httptest.NewRecorder(), req)
			if got != tc.scoped {
				t.Fatalf("scoped = %v, want %v", got, tc.scoped)
			}
		})
	}
}
