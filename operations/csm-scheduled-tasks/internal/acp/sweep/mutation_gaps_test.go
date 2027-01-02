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

package sweep

// Each test here closes a gap a mutation run found: a change to the code that
// altered what is sent or written and that no test noticed.

import (
	"context"
	"encoding/json"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/acp/notify"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/acp/salesentity"
)

// A project's links and an opportunity's invoices are read to the last page: a
// more overdue invoice there drives the notices. A link with no opportunity is
// passed over, and a row the paging returns twice is listed once.
func TestGaps_DueInvoicesReadEveryPage(t *testing.T) {
	offsetOf := func(body []byte) int {
		var req searchInvoicesRequest
		_ = json.Unmarshal(body, &req)
		return req.Pagination.Offset
	}
	invoice := func(id, due string) map[string]any {
		return map[string]any{"id": id, "name": id, "invoicedDueDate": due, "invoiceDate": "2027-01-01"}
	}
	link := func(opp string) map[string]any {
		if opp == "" {
			return map[string]any{"id": "none", "opportunity": nil}
		}
		return map[string]any{"id": "l-" + opp, "opportunity": map[string]any{"id": opp}}
	}
	reader := &mockEntityReader{
		searchProjectOpportunityLinksFn: func(_ context.Context, body []byte) ([]byte, error) {
			links := []any{link(""), link("o1")}
			if offsetOf(body) == pageSize {
				links = []any{link("o2")}
			}
			return json.Marshal(map[string]any{"links": links, "total": 3, "hasMore": offsetOf(body) == 0})
		},
		getOpportunityFn: func(context.Context, string) ([]byte, error) {
			return []byte(`{"stage":"50 - Closed Won","eulaVersion":"EULA 3.4","eulaVersionDecimal":"3.4"}`), nil
		},
		searchInvoicesFn: func(_ context.Context, body []byte) ([]byte, error) {
			var req searchInvoicesRequest
			_ = json.Unmarshal(body, &req)
			rows := []any{invoice(req.OpportunityID+"-a", "2027-06-01")}
			if req.Pagination.Offset == pageSize {
				rows = []any{invoice(req.OpportunityID+"-a", "2027-06-01"), invoice(req.OpportunityID+"-b", "2027-03-01")}
			}
			return json.Marshal(map[string]any{"invoices": rows, "total": 3, "hasMore": req.Pagination.Offset == 0})
		},
	}
	got, err := resolveDueInvoices(context.Background(), reader, project{ID: "p1"})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, inv := range got {
		ids = append(ids, inv.ID)
	}
	if want := []string{"o1-b", "o2-b", "o1-a", "o2-a"}; !slices.Equal(ids, want) {
		t.Errorf("invoices = %v, want %v", ids, want)
	}
}

// Screening must not drop a project that is on a later page of an
// opportunity's links, nor fail on a link with no project.
func TestGaps_ScreeningReadsEveryLinkPage(t *testing.T) {
	reader := &mockEntityReader{
		searchInvoicesFn: func(context.Context, []byte) ([]byte, error) {
			return []byte(`{"invoices":[{"id":"i1","invoicedDueDate":"2027-03-01","opportunity":{"id":"o1"}}],"total":1}`), nil
		},
		searchProjectOpportunityLinksFn: func(_ context.Context, body []byte) ([]byte, error) {
			var req searchProjectOpportunityLinksRequest
			_ = json.Unmarshal(body, &req)
			if req.Pagination.Offset == 0 {
				return []byte(`{"links":[{"id":"l1","project":null}],"total":2,"hasMore":true}`), nil
			}
			return []byte(`{"links":[{"id":"l2","project":{"id":"p2"}}],"total":2,"hasMore":false}`), nil
		},
	}
	far := lifeDay("2029-01-01")
	res := screen(context.Background(), reader, []project{{ID: "p2", EndDate: &far}}, lifeDay("2027-02-01"), nil)
	if res.candidates["p2"] != reasonInvoice {
		t.Errorf("candidates = %v, want p2 for its invoice", res.candidates)
	}
}

// A failure reading the invoice side must not look like "nothing left to
// chase": that would write the invoice track back to "open".
func TestGaps_InvoiceFailureNeverResetsTheInvoiceTrack(t *testing.T) {
	for name, tc := range map[string]struct {
		state string
		fail  func(string, string) error
	}{
		"its saved section is unreadable": {state: `{"` + lifeInv + `":"nonsense"}`},
		// The first account read of this run is the invoice side's.
		"the account read fails": {state: lifeState(lifeInv, `{"event_type":"30_days_notice"}`), fail: faultOnce("account", "", errFaultDown)},
	} {
		t.Run(name, func(t *testing.T) {
			p := newLifeProject("p1", "Alpha", "2029-01-01")
			p.eula, p.invoiceDate, p.dueOn = "3.4", "2027-05-01", "2027-07-08"
			p.state = json.RawMessage(tc.state)
			csm := &lifeCSM{projects: []*lifeProject{p}, fail: tc.fail}
			result, did, err := csm.run(context.Background(), lifeDay(faultDay), Options{})
			if err != nil || len(result.Failures) != 1 || len(did) != 0 {
				t.Errorf("err=%v failures=%v did=%v, want a failure and nothing written", err, result.Failures, did)
			}
		})
	}
}

type gapsNoPrimary struct{ *lifeCSM }

func (gapsNoPrimary) SearchAccountContacts(context.Context, string, []byte) ([]byte, error) {
	return []byte(`{"contacts":[],"total":0}`), nil
}

// With no business contact anywhere, the internal people get the reminder and
// the urgent nudge, and the window is recorded as delivered.
func TestGaps_NoBusinessContactNudgeIsRecorded(t *testing.T) {
	p := faultDue("p1", "Alpha")
	p.noProjectContacts = true
	csm := &lifeCSM{projects: []*lifeProject{p}}
	reader := gapsNoPrimary{csm}
	ntf := &notify.EmailNotifier{Sender: csm, Logger: slog.New(slog.DiscardHandler), AllowNonWSO2Recipients: true}
	_, err := RunWith(context.Background(), reader, CSMDetails(reader), NewWriter(csm, csm), ntf, lifeDay(faultDay).Add(4*time.Hour), "", nil, Options{})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		lifePatch("p1", lifeState(lifeSub, `{"event_type":"15_days_notice"}`)),
		lifeInternal + "[ACP] 7 Days Reminder of Project for Alpha of Example Corp",
		lifeInternal + "[Urgent] [ACP] No Business Contacts Specified for Project Alpha",
		lifePatch("p1", lifeState(lifeSub, lifeSection("7_days_notice"))),
	}
	if !slices.Equal(csm.log, want) {
		t.Errorf("got  %s\nwant %s", strings.Join(csm.log, "\n     "), strings.Join(want, "\n     "))
	}
}

// The suspension date recorded is the Colombo date (UTC+05:30).
func TestGaps_SuspendedOnIsTheColomboDate(t *testing.T) {
	for at, want := range map[string]string{
		"2027-07-01T18:29:59Z": "2027-07-01",
		"2027-07-01T18:30:00Z": "2027-07-02",
	} {
		now, err := time.Parse(time.RFC3339, at)
		if err != nil {
			t.Fatal(err)
		}
		if got := suspendedOn(now); got != want {
			t.Errorf("suspendedOn(%s) = %s, want %s", at, got, want)
		}
	}
}

// The smallest customer-email limit is still a limit; 0 is none.
func TestGaps_CustomerEmailLimitOfOneDay(t *testing.T) {
	for limit, customerMails := range map[int]int{0: 1, 1: 0, 3: 1} {
		p := faultLapsed("p1", "Alpha")
		p.end = lifeDay(lifeAfter(faultDay, -2))
		csm := &lifeCSM{projects: []*lifeProject{p}}
		_, did, err := csm.run(context.Background(), lifeDay(faultDay), Options{CustomerEmailMaxOverdueDays: &limit})
		if err != nil {
			t.Fatal(err)
		}
		if got := len(faultKind(did, "mail bea@")); got != customerMails {
			t.Errorf("limit %d, 2 days past: %d customer emails, want %d", limit, got, customerMails)
		}
	}
}

// Salesforce dates that arrive with a time are read as the date, and an
// account owner with only a name or only an email is still a person.
func TestGaps_SalesforceValueShapes(t *testing.T) {
	stamp := "2027-03-31T00:00:00.000+0000"
	got, err := salesforceDate(&stamp)
	if err != nil || got == nil || !got.Equal(lifeDay("2027-03-31")) {
		t.Errorf("salesforceDate(%q) = %v, %v", stamp, got, err)
	}
	if d := dateOnly(&stamp); d == nil || *d != "2027-03-31" {
		t.Errorf("dateOnly(%q) = %v", stamp, d)
	}
	if d := dateOf(stamp); d != "2027-03-31" {
		t.Errorf("dateOf(%q) = %q: the repair would see drift where there is none", stamp, d)
	}
	name, email := "Am Person", "am@wso2.com"
	if p := personFromUser(&salesentity.User{Email: &email}); p == nil || p.Email == nil || *p.Email != email {
		t.Errorf("an owner with no name = %v, want the email kept", p)
	}
	if p := personFromUser(&salesentity.User{Name: &name}); p == nil || p.Name != name {
		t.Errorf("an owner with no email = %v, want the name kept", p)
	}
}

type gapsAccounts struct{ n int }

func (a gapsAccounts) SearchAccounts(_ context.Context, body []byte) ([]byte, error) {
	var req struct{ Pagination pagination }
	if err := json.Unmarshal(body, &req); err != nil {
		return nil, err
	}
	rows := []map[string]string{}
	for i := req.Pagination.Offset; i < min(a.n, req.Pagination.Offset+req.Pagination.Limit); i++ {
		rows = append(rows, map[string]string{"id": "acc-" + strconv.Itoa(i)})
	}
	return json.Marshal(map[string]any{"accounts": rows, "total": a.n, "hasMore": req.Pagination.Offset+len(rows) < a.n})
}

// Without Salesforce reads, a Customer account past the first page is still a
// Customer.
func TestGaps_CustomerAccountsReadEveryPage(t *testing.T) {
	d := &csmOnlyDetails{accounts: gapsAccounts{n: 2*pageSize + 1}}
	if err := d.prepare(context.Background()); err != nil {
		t.Fatal(err)
	}
	last := "acc-" + strconv.Itoa(2*pageSize)
	if !d.customers[last] || len(d.customers) != 2*pageSize+1 {
		t.Errorf("%d customers, last present = %v", len(d.customers), d.customers[last])
	}
}
