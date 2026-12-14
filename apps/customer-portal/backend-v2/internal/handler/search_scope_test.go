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
	"testing"

	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend-v2/internal/entity"
)

func TestScopedByFilter(t *testing.T) {
	cases := []struct {
		scope      string
		wantOK     bool
		wantScoped bool
	}{
		{"", true, false},
		{"all", true, false},
		{"mine", true, true},
		{"everything", false, false},
	}
	for _, tc := range cases {
		t.Run("scope="+tc.scope, func(t *testing.T) {
			rec := httptest.NewRecorder()
			ctx, ok := scopedByFilter(rec, context.Background(), tc.scope)
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tc.wantOK)
			}
			if got := entity.ScopedToMemberships(ctx); got != tc.wantScoped {
				t.Fatalf("scoped = %v, want %v", got, tc.wantScoped)
			}
			if !tc.wantOK && rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400", rec.Code)
			}
		})
	}
}
