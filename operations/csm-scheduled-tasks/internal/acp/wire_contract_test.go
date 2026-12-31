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

// The job's half of the wire contract with entity-service; the other half and
// how to regenerate both files are in entity-service's
// internal/handler/acp_job_contract_test.go.
//
// testdata/contract/responses.json is what entity-service's real handlers
// answer. The real entity client and a whole sweep run on it here, and every
// request they send must equal testdata/contract/requests.json, which
// entity-service replays through those handlers. All data is fictional.

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/acp/entity"
	acpnotify "github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/acp/notify"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/acp/salesentity"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/acp/sweep"
)

type wireRequest struct {
	Method string          `json:"method"`
	Path   string          `json:"path"`
	Body   json.RawMessage `json:"body,omitempty"`
}

type wireServer struct {
	mu        sync.Mutex
	responses map[string]json.RawMessage
	requests  []wireRequest
}

// newWireClient is the real entity client against a server that answers from
// responses.json and records what it was sent.
func newWireClient(t *testing.T) (*entity.Client, *wireServer) {
	t.Helper()
	s := &wireServer{}
	b, err := os.ReadFile("testdata/contract/responses.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &s.responses); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/token" {
			_, _ = w.Write([]byte(`{"access_token":"t","token_type":"bearer","expires_in":3600}`))
			return
		}
		body, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		defer s.mu.Unlock()
		rec := wireRequest{Method: r.Method, Path: r.URL.Path}
		if len(body) > 0 {
			rec.Body = body
		}
		s.requests = append(s.requests, rec)
		if r.URL.Path == "/salesforce/events" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		var search struct {
			Pagination struct{ Offset int }
			ProjectID  string `json:"projectId"`
			OppID      string `json:"opportunityId"`
			Cursor     string
		}
		_ = json.Unmarshal(body, &search)
		key := r.Method + " " + r.URL.Path
		switch {
		case r.Method == http.MethodPatch:
			key = "PATCH /projects/00000000-0000-4000-8000-000000000001"
		case r.URL.Path == "/project-opportunity-links/search" && search.ProjectID != "":
			key += " projectId=" + search.ProjectID
		case r.URL.Path == "/project-opportunity-links/search", r.URL.Path == "/invoices/search":
			key += " opportunityId=" + search.OppID
		case r.URL.Path == "/acp/reopen-check":
			key += " cursor=" + search.Cursor
		}
		resp, ok := s.responses[key]
		if !ok || search.Pagination.Offset != 0 {
			t.Errorf("no captured response for %s (offset %d)", key, search.Pagination.Offset)
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(resp)
	}))
	t.Cleanup(srv.Close)
	c, err := entity.NewClient(entity.Config{BaseURL: srv.URL, TokenURL: srv.URL + "/token", ClientID: "id", ClientSecret: "secret", Scopes: []string{"s"}})
	if err != nil {
		t.Fatal(err)
	}
	return c, s
}

type wireMail struct {
	subject string
	to, cc  string
	body    string
}

type wireOutbox struct{ mails []wireMail }

func (o *wireOutbox) SendEmail(_ context.Context, to, cc []string, subject, body string) error {
	o.mails = append(o.mails, wireMail{subject: subject, to: strings.Join(to, ","), cc: strings.Join(cc, ","), body: body})
	return nil
}

// wireSales answers the live path with project dates and an invoice
// that differ from CSM's copy, so repair events are due.
type wireSales struct{ fakeSalesEntity }

func (s *wireSales) GetProject(_ context.Context, id string) (salesentity.Project, error) {
	return salesentity.Project{ID: id, StartDate: strPtr("2026-02-02"), EndDate: strPtr("2027-12-31"), CustomerID: strPtr("001a1")}, nil
}
func (s *wireSales) GetCustomer(context.Context, string) (salesentity.Customer, error) {
	return salesentity.Customer{ID: "001a1", Status: strPtr("Customer"), AccountClassification: strPtr("Enterprise")}, nil
}
func (s *wireSales) LinkedOpportunities(context.Context, string) ([]salesentity.LinkedOpportunity, error) {
	return []salesentity.LinkedOpportunity{{ID: "a0L1", OpportunityID: strPtr("006X")}}, nil
}
func (s *wireSales) Opportunities(context.Context, []string) ([]salesentity.Opportunity, error) {
	return []salesentity.Opportunity{{ID: "006X", StageName: strPtr("50 - Closed Won"), EulaVersion: strPtr("EULA 3.4")}}, nil
}
func (s *wireSales) Invoices(context.Context, string) ([]salesentity.Invoice, error) {
	return []salesentity.Invoice{{ID: strPtr("a0I1"), DueDate: strPtr("2027-09-01"), InvoiceDate: strPtr("2027-08-01")}}, nil
}

// The one test that sends requests: the sweep, the repair and the reopen
// check, on entity-service's own responses.
func TestWireContract(t *testing.T) {
	client, server := newWireClient(t)
	ctx := context.Background()
	now := time.Date(2027, 3, 10, 4, 0, 0, 0, time.UTC)
	outbox, sales := &wireOutbox{}, &fakeSalesEntity{}
	notifier := &acpnotify.EmailNotifier{Sender: outbox, Logger: wireLogger(), AllowNonWSO2Recipients: true}

	result, err := sweep.RunWith(ctx, client, sweep.CSMOnlyDetails(client, client), sweep.NewWriter(client, sales),
		notifier, now, "", nil, sweep.Options{Screening: true})
	if err != nil {
		t.Fatalf("RunWith: %v", err)
	}
	if len(result.Failures) != 0 || len(result.Skipped) != 0 || result.ProjectsOverdueWarned != 1 || result.ProjectsCustomerEmailSkippedOld != 1 {
		t.Fatalf("result = %+v", result)
	}

	// Names, addresses, keys, dates and the invoice all came off the wire.
	const staff = "am@wso2.com,rm@wso2.com,to@wso2.com"
	want := []wireMail{
		{subject: "[ACP] Project Suspension Notice of Old Lapsed of Example a1", to: staff},
		{subject: "[ACP] Overdue Project Warning of Unwarned of Example a1", to: staff},
		{subject: "[ACP] Project Suspension Notice of Lapsed of Example a2", to: staff},
		{subject: "Project Suspension Notice - Lapsed", to: "pat@customer.example", cc: staff},
		{subject: "[ACP] 7 Days Reminder of Project for Reminder of Example a1", to: staff},
		{subject: "Upcoming Project Suspension Notice - Reminder", to: "bea@customer.example", cc: staff},
		{subject: "[ACP] Project Suspension Notice of Invoiced of Example a2", to: staff},
		{subject: "Project Suspension Notice - Invoiced", to: "pat@customer.example", cc: staff},
	}
	got := make([]wireMail, len(outbox.mails))
	for i, m := range outbox.mails {
		got[i] = wireMail{subject: m.subject, to: m.to, cc: m.cc}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("mails =\n%+v\nwant\n%+v", got, want)
	}
	for i, contains := range map[int][]string{
		0: {"Am Person", "OLD", "2026-01-01", "2027-01-10", "salesforce.com/a0POLD"},
		5: {"03/17/2027"},
		6: {"US00000001", "Example Opportunity", "2027-02-01", "salesforce.com/a0I1"},
		7: {"INVOICED", "02/01/2027"},
	} {
		for _, s := range contains {
			if !strings.Contains(outbox.mails[i].body, s) {
				t.Errorf("mail %d (%s) lacks %q", i, outbox.mails[i].subject, s)
			}
		}
	}
	if want := []string{"a0POLD:Suspended", "a0PLAPSED:Suspended", "a0PINVOICED:Suspended"}; !reflect.DeepEqual(sales.writes, want) {
		t.Errorf("Salesforce writes = %v, want %v", sales.writes, want)
	}

	repaired, err := sweep.RunWith(ctx, client, sweep.NewSalesforceDetails(&wireSales{}), &sweep.DryRunProjectUpdater{},
		&acpnotify.LoggingNotifier{Logger: wireLogger()}, now, "00000000-0000-4000-8000-000000000005", nil,
		sweep.Options{Repair: &sweep.Repair{Poster: client, MaxEvents: 10}})
	if err != nil || len(repaired.Failures) != 0 {
		t.Fatalf("repair run: err=%v failures=%v", err, repaired.Failures)
	}
	err = RunReopenCheck(client)(ctx)
	if err == nil || !strings.Contains(err.Error(), "1 project(s) failed: 00000000-0000-4000-8000-000000000006") {
		t.Errorf("reopen check error = %v, want the failed project from the second page", err)
	}

	checkWireRequests(t, server.requests)
}

func checkWireRequests(t *testing.T, got []wireRequest) {
	t.Helper()
	const file = "testdata/contract/requests.json"
	if os.Getenv("ACP_CONTRACT_UPDATE") != "" {
		lines := make([]string, len(got))
		for i, r := range got {
			b, err := json.Marshal(r)
			if err != nil {
				t.Fatal(err)
			}
			lines[i] = " " + string(b)
		}
		if err := os.WriteFile(file, []byte("[\n"+strings.Join(lines, ",\n")+"\n]\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var want []wireRequest
	if err := json.Unmarshal(b, &want); err != nil {
		t.Fatal(err)
	}
	canonical := func(requests []wireRequest) []string {
		out := make([]string, len(requests))
		for i, r := range requests {
			var v any
			_ = json.Unmarshal(r.Body, &v)
			body, _ := json.Marshal(v)
			out[i] = r.Method + " " + r.Path + " " + string(body)
		}
		return out
	}
	g, w := canonical(got), canonical(want)
	for i := range max(len(g), len(w)) {
		if i >= len(g) || i >= len(w) || g[i] != w[i] {
			t.Fatalf("request %d differs (%d sent, %d expected)\nsent: %v\nwant: %v\nif intended, regenerate (see the header) and run entity-service's tests",
				i, len(g), len(w), g[min(i, len(g)):min(i+1, len(g))], w[min(i, len(w)):min(i+1, len(w))])
		}
	}
}

// The reopen check's summary fields are read from entity-service's response.
func TestWireReopenResponseFields(t *testing.T) {
	_, server := newWireClient(t)
	seen := map[string]bool{}
	for key, raw := range server.responses {
		if !strings.HasPrefix(key, "POST /acp/reopen-check") {
			continue
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			t.Fatal(err)
		}
		for name := range fields {
			seen[name] = true
		}
	}
	for _, field := range reflect.VisibleFields(reflect.TypeOf(reopenCheckResponse{})) {
		name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		if !seen[name] {
			t.Errorf("reopenCheckResponse reads %q, which entity-service does not send", name)
		}
	}
	if len(seen) == 0 {
		t.Fatal("no reopen check response captured")
	}
}

func wireLogger() *slog.Logger { return slog.New(slog.DiscardHandler) }
