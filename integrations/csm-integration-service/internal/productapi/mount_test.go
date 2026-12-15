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

package productapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// TestMountServesUnderBasePath verifies the CSM Product API answers under
// BasePath only, leaves the root routes of the shared mux alone, and gives
// each request the budget.
func TestMountServesUnderBasePath(t *testing.T) {
	var deadlineSet bool
	m := &mockEntityProductAPIClient{
		versionsFn: func(ctx context.Context, feed string) ([]byte, error) {
			_, deadlineSet = ctx.Deadline()
			return []byte(`{"productVersions":[]}`), nil
		},
		releaseLinesFn: func(ctx context.Context, includeRetired bool) ([]byte, error) {
			return []byte(`{"releaseLines":[]}`), nil
		},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /products/search", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	})
	Mount(mux, NewProductAPIHandler(m), time.Minute)

	for _, tc := range []struct {
		method, path string
		want         int
	}{
		{http.MethodGet, "/product-api/products/support-matrix", http.StatusOK},
		{http.MethodGet, "/product-api/products", http.StatusOK},
		{http.MethodPost, "/product-api/products", http.StatusMethodNotAllowed}, // read-only
		{http.MethodPost, "/products/search", http.StatusTeapot},                // root route untouched
		{http.MethodGet, "/products/support-matrix", http.StatusNotFound},       // not served at the root
		{http.MethodGet, "/product-api/unknown", http.StatusNotFound},
	} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
		if w.Code != tc.want {
			t.Errorf("%s %s = %d, want %d", tc.method, tc.path, w.Code, tc.want)
		}
	}
	if !deadlineSet {
		t.Error("CSM Product API request ran without a deadline")
	}
}
