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
	"io"
	"net/http"
	"slices"
	"testing"
	"time"
)

// bulkProject is one project of a bulk page.
func bulkProject(id string, end time.Time, state string) string {
	return `{"id":"` + id + `","name":"Example Project","key":"EXAMPLE","sfId":"a0dP","subscriptionType":"subscription",` +
		`"startDate":"2025-01-01T00:00:00Z","endDate":"` + end.Format(time.RFC3339) + `","closureState":"Open",` +
		`"endDateClosureState":"Open","invoiceDueDateClosureState":"Open","complianceViolationClosureState":null,"complianceViolationDate":null,` +
		`"suspensionProcessState":` + state + `,"suspensionProcessOverridden":false,` +
		`"account":{"id":"acc1","name":"Example Corp","isPartner":false,"hasPrimaryPartner":false,"lifeCycle":"Customer",` +
		`"accountManager":{"id":"u1","name":"Jane Doe","email":"jane.doe@wso2.com"},"renewalAccountManager":null,"technicalOwner":null},` +
		`"opportunities":[]}`
}

// Bulk reads are used only when configured, with reads off, on a whole run;
// what is sent and written is the same as without them, and a project with
// nothing to do is not read.
func TestRun_BulkReads(t *testing.T) {
	// p1 is past its end date; idle is far from any notice.
	due := bulkProject("p1", time.Now().AddDate(0, 0, -1), `{"based_on_subscription_end_date":{"event_type":"7_days_notice"}}`)
	idle := bulkProject("idle", time.Now().AddDate(3, 0, 0), `null`)
	page := `{"projects":[` + idle + `,` + due + `],"nextAfterId":null}`
	answer := func(status int, body string) func(*int) http.HandlerFunc {
		return func(calls *int) http.HandlerFunc {
			return func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.ReadAll(r.Body)
				*calls++
				w.WriteHeader(status)
				_, _ = w.Write([]byte(body))
			}
		}
	}

	run := func(t *testing.T, bulk func(*int) http.HandlerFunc, edit func(*Config)) (calls int, patches []string, mails [][]string, sfWrites []string) {
		t.Helper()
		csm, got := csmEntityServiceWith(t, true, bulk(&calls))
		sales, mail := &fakeSalesEntity{}, &fakeEmail{}
		cfg := realRunConfig()
		cfg.NoSalesEntityReads = true
		edit(&cfg)
		if err := Run(Clients{CSM: csm, SalesEntity: sales, Email: mail}, cfg)(context.Background()); err != nil {
			t.Fatalf("Run: %v", err)
		}
		for _, m := range mail.sent {
			mails = append(mails, m.to)
		}
		return calls, *got, mails, sales.writes
	}

	_, wantPatches, wantMails, wantSF := run(t, answer(200, page), func(*Config) {})
	if len(wantPatches) == 0 || len(wantMails) == 0 || len(wantSF) != 1 {
		t.Fatalf("the run without bulk reads did nothing: %v %v %v", wantPatches, wantMails, wantSF)
	}

	for _, tc := range []struct {
		name      string
		bulk      func(*int) http.HandlerFunc
		edit      func(*Config)
		wantCalls int
	}{
		{"off", answer(200, page), func(*Config) {}, 0},
		{"on", answer(200, page), func(c *Config) { c.BulkReads = true }, 1},
		{"entity-service without the route", answer(404, `{"message":"not found"}`), func(c *Config) { c.BulkReads = true }, 1},
		{"entity-service answering something else", answer(200, `{}`), func(c *Config) { c.BulkReads = true }, 1},
		{"single project", answer(200, page), func(c *Config) { c.BulkReads, c.TestProjectID = true, "p1" }, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The fake fails the test on a read of "idle", which it lacks.
			calls, patches, mails, sf := run(t, tc.bulk, tc.edit)
			if calls != tc.wantCalls {
				t.Errorf("bulk calls = %d, want %d", calls, tc.wantCalls)
			}
			if !slices.Equal(patches, wantPatches) || !slices.EqualFunc(mails, wantMails, slices.Equal) || !slices.Equal(sf, wantSF) {
				t.Errorf("patches %v\nwant %v\nmails %v want %v\nsf %v want %v", patches, wantPatches, mails, wantMails, sf, wantSF)
			}
		})
	}

	t.Run("dry run", func(t *testing.T) {
		calls, patches, _, sf := run(t, answer(200, page), func(c *Config) { c.BulkReads, c.DryRun = true, true })
		if calls != 1 || len(patches) != 0 || len(sf) != 0 {
			t.Errorf("calls %d patches %v sf %v", calls, patches, sf)
		}
	})

	t.Run("reads on", func(t *testing.T) {
		calls := 0
		csm, _ := csmEntityServiceWith(t, true, answer(200, page)(&calls))
		cfg := realRunConfig()
		cfg.Screening, cfg.Repair, cfg.BulkReads = false, false, true
		_ = Run(Clients{CSM: csm, SalesEntity: &fakeSalesEntity{}, Email: &fakeEmail{}}, cfg)(context.Background())
		if calls != 0 {
			t.Errorf("bulk calls = %d with sales-entity-service reads on", calls)
		}
	})
}
