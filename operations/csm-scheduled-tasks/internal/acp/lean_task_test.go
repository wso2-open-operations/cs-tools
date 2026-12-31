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

package acp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/acp/entity"
)

// leanEntityService holds one project with nothing to do and records every
// call, with the body of the searches.
func leanEntityService(t *testing.T) (*entity.Client, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var calls []string
	project := `{"id":"p1","name":"Example Project","key":"EXAMPLE","subscriptionType":"subscription","suspensionProcessOverridden":false,` +
		`"endDate":"` + time.Now().AddDate(2, 0, 0).Format(time.RFC3339) + `","account":{"id":"acc1","name":"Example Corp","isPartner":false}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"t","token_type":"bearer","expires_in":3600}`))
			return
		}
		mu.Lock()
		calls = append(calls, r.URL.Path)
		mu.Unlock()
		switch r.URL.Path {
		case "/projects/search":
			_, _ = w.Write([]byte(`{"projects":[` + project + `],"total":1,"hasMore":false}`))
		case "/projects/p1":
			_, _ = w.Write([]byte(project))
		case "/accounts/search":
			_, _ = w.Write([]byte(`{"accounts":[{"id":"acc1"}],"total":1,"hasMore":false}`))
		case "/invoices/search":
			_, _ = w.Write([]byte(`{"invoices":null,"total":0,"hasMore":false}`))
		case "/project-opportunity-links/search":
			_, _ = w.Write([]byte(`{"links":null,"total":0,"hasMore":false}`))
		default:
			t.Errorf("unexpected entity-service call %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	c, err := entity.NewClient(entity.Config{BaseURL: srv.URL, TokenURL: srv.URL + "/token", ClientID: "id", ClientSecret: "secret", Scopes: []string{"s"}})
	if err != nil {
		t.Fatal(err)
	}
	return c, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(calls)
	}
}

// Config.LeanReads reaches the sweep only with sales-entity-service reads off.
func TestRun_LeanReadsWiring(t *testing.T) {
	for _, tc := range []struct {
		name                string
		lean, noSalesReads  bool
		wantReread, wantUse bool
	}{
		{name: "off, reads off", noSalesReads: true, wantReread: true},
		{name: "on, reads off", lean: true, noSalesReads: true, wantUse: true},
		{name: "on, reads on", lean: true, wantReread: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			csm, calls := leanEntityService(t)
			cfg := Config{DryRun: true, RunOnWeekends: true, LeanReads: tc.lean, NoSalesEntityReads: tc.noSalesReads}
			// With reads on, the project (no Salesforce id) is skipped after
			// its re-read, so the Salesforce fake is never called.
			if err := Run(Clients{CSM: csm, SalesEntity: &fakeSalesEntity{}, Email: &fakeEmail{}}, cfg)(context.Background()); err != nil {
				t.Fatalf("Run: %v", err)
			}
			got := calls()
			if slices.Contains(got, "/projects/p1") != tc.wantReread {
				t.Errorf("re-read = %v, want %v (calls %s)", !tc.wantReread, tc.wantReread, strings.Join(got, " "))
			}
			if slices.Contains(got, "/invoices/search") != tc.wantUse {
				t.Errorf("unpaid listing = %v, want %v (calls %s)", !tc.wantUse, tc.wantUse, strings.Join(got, " "))
			}
		})
	}
}
