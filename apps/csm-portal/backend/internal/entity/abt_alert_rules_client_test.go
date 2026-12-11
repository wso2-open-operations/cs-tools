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
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Each ABT case alert space call sends its method, path and body to
// entity-service, with the rule id escaped into the path.
func TestABTAlertRuleCalls(t *testing.T) {
	var gotMethod, gotPath, gotBody string
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"test-token","token_type":"Bearer","expires_in":3600}`))
	})
	mux.HandleFunc("/team-schedule/abt-alerts/", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		gotMethod, gotPath, gotBody = r.Method, r.URL.EscapedPath(), string(b)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	client := NewCustomerEntityClient(CustomerEntityConfig{
		BaseURL: srv.URL, TokenURL: srv.URL + "/token", ClientID: "test-client", ClientSecret: "test-secret",
	})
	ctx := context.Background()
	const id = "aaaaaaaa-0000-0000-0000-000000000001"
	body := []byte(`{"teamKey":"draco"}`)
	cases := []struct {
		name, method, path, body string
		call                     func() ([]byte, error)
	}{
		{"list", http.MethodGet, "/team-schedule/abt-alerts/rules", "",
			func() ([]byte, error) { return client.ListABTAlertRules(ctx) }},
		{"create", http.MethodPost, "/team-schedule/abt-alerts/rules", string(body),
			func() ([]byte, error) { return client.CreateABTAlertRule(ctx, body) }},
		{"update", http.MethodPatch, "/team-schedule/abt-alerts/rules/" + id, string(body),
			func() ([]byte, error) { return client.UpdateABTAlertRule(ctx, id, body) }},
		{"update, id escaped", http.MethodPatch, "/team-schedule/abt-alerts/rules/a%2Fb", string(body),
			func() ([]byte, error) { return client.UpdateABTAlertRule(ctx, "a/b", body) }},
		{"delete", http.MethodDelete, "/team-schedule/abt-alerts/rules/" + id, "",
			func() ([]byte, error) { return client.DeleteABTAlertRule(ctx, id) }},
		{"test card", http.MethodPost, "/team-schedule/abt-alerts/rules/" + id + "/test", "",
			func() ([]byte, error) { return client.TestABTAlertRule(ctx, id) }},
	}
	for _, tc := range cases {
		gotMethod, gotPath, gotBody = "", "", ""
		raw, err := tc.call()
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if gotMethod != tc.method || gotPath != tc.path || gotBody != tc.body {
			t.Errorf("%s: sent %s %s %q, want %s %s %q", tc.name, gotMethod, gotPath, gotBody, tc.method, tc.path, tc.body)
		}
		if string(raw) != `{"ok":true}` {
			t.Errorf("%s: body = %s", tc.name, raw)
		}
	}
}
