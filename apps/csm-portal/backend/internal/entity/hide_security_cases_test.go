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

package entity

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

// A request made with a context marked by WithHideSecurityComplianceCases carries
// x-hide-security-cases, whichever of the client's methods built it (a plain call,
// a streamed one), and an unmarked context never does.
func TestEntityClientSendsHideSecurityCasesHeader(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	seen := map[string]string{}
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"t","token_type":"Bearer","expires_in":3600}`))
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen[r.URL.Path] = r.Header.Get("x-hide-security-cases")
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	client := NewCustomerEntityClient(CustomerEntityConfig{BaseURL: srv.URL, TokenURL: srv.URL + "/token", ClientID: "c", ClientSecret: "s"})

	marked := WithHideSecurityComplianceCases(context.Background())
	plain := context.Background()

	for _, tt := range []struct {
		name string
		ctx  context.Context
		want string
	}{
		{"marked", marked, "true"},
		{"not marked", plain, ""},
	} {
		if err := client.Health(tt.ctx); err != nil {
			t.Fatalf("%s: Health: %v", tt.name, err)
		}
		mu.Lock()
		got := seen["/health"]
		mu.Unlock()
		if got != tt.want {
			t.Errorf("%s: plain call header = %q, want %q", tt.name, got, tt.want)
		}

		asset, err := client.GetProductWorkItemGitHubAsset(tt.ctx, "wi-1", "https://example.com/a.png")
		if err != nil {
			t.Fatalf("%s: streamed call: %v", tt.name, err)
		}
		_ = asset.Body.Close()
		mu.Lock()
		got = seen["/product-work-items/wi-1/github-assets"]
		mu.Unlock()
		if got != tt.want {
			t.Errorf("%s: streamed call header = %q, want %q", tt.name, got, tt.want)
		}
	}
}
