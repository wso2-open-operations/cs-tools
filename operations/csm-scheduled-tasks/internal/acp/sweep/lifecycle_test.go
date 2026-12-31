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

// Whole lifecycles, one run per day. A stateful CSM applies every PATCH, so
// each day is decided from what earlier days wrote, through the real Writer
// and EmailNotifier. Every day is asserted, the quiet ones too: the exact
// emails, PATCH bodies and Salesforce writes, in order. All data is fictional.

import (
	"context"
	"encoding/json"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/acp/notify"
)

type lifeProject struct {
	id, name           string
	end                time.Time
	endState, invState string
	state              json.RawMessage
	partner            bool
	primaryPartner     bool
	eula               string // non-empty: the project has one invoice
	invoiceDate, dueOn string
	paidOn             string
	noProjectContacts  bool
	nobody             bool // no account people and no contacts at all
}

func (p *lifeProject) closure() string {
	if p.endState != "Open" || p.invState != "Open" {
		return "Suspended"
	}
	return "Open"
}

func (p *lifeProject) fields() map[string]any {
	return map[string]any{
		"id": p.id, "name": p.name, "key": strings.ToUpper(p.name), "sfId": "a0" + p.id,
		"subscriptionType": "subscription", "suspensionProcessOverridden": false,
		"startDate": "2026-01-01T00:00:00Z", "endDate": p.end.Format(time.RFC3339),
		"closureState": p.closure(), "endDateClosureState": p.endState, "invoiceDueDateClosureState": p.invState,
		"suspensionProcessState": p.state,
		"account":                map[string]any{"id": "acc-" + p.id, "name": "Example Corp", "isPartner": p.partner},
	}
}

// lifeCSM is CSM, Salesforce and the mail service in one, logging what is
// done to them. fail, when set, is asked before every call.
type lifeCSM struct {
	projects []*lifeProject
	log      []string
	bodies   []string // email bodies, in send order
	// fail returns the error for the call "op" (and its target), or nil.
	fail func(op, target string) error
}

func (c *lifeCSM) check(ctx context.Context, op, target string) error {
	// The context the call was given: a cancelled run must reach every call.
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.fail == nil {
		return nil
	}
	return c.fail(op, target)
}

func (c *lifeCSM) get(id string) *lifeProject {
	for _, p := range c.projects {
		if p.id == id {
			return p
		}
	}
	return nil
}

func lifeJSON(v any) ([]byte, error) { return json.Marshal(v) }

func (c *lifeCSM) SearchProjects(ctx context.Context, body []byte) ([]byte, error) {
	if err := c.check(ctx, "list", ""); err != nil {
		return nil, err
	}
	var req searchProjectsRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return nil, err
	}
	var open []*lifeProject
	for _, p := range c.projects {
		if p.closure() == req.ClosureStatus {
			open = append(open, p)
		}
	}
	slices.SortStableFunc(open, func(a, b *lifeProject) int { return a.end.Compare(b.end) })
	page := []map[string]any{}
	for _, p := range open[min(req.Pagination.Offset, len(open)):min(req.Pagination.Offset+req.Pagination.Limit, len(open))] {
		page = append(page, p.fields())
	}
	return lifeJSON(map[string]any{"projects": page, "total": len(open), "hasMore": req.Pagination.Offset+len(page) < len(open)})
}

func (c *lifeCSM) GetProject(ctx context.Context, id string) ([]byte, error) {
	if err := c.check(ctx, "project", id); err != nil {
		return nil, err
	}
	return lifeJSON(c.get(id).fields())
}

func (c *lifeCSM) GetAccount(ctx context.Context, id string) ([]byte, error) {
	if err := c.check(ctx, "account", id); err != nil {
		return nil, err
	}
	person := func(name, email string) map[string]any { return map[string]any{"name": name, "email": email} }
	p := c.get(strings.TrimPrefix(id, "acc-"))
	if p.nobody {
		return []byte(`{}`), nil
	}
	return lifeJSON(map[string]any{
		"accountManager":        person("Am Person", "am@wso2.com"),
		"renewalAccountManager": person("Rm Person", "rm@wso2.com"),
		"technicalOwner":        person("To Person", "to@wso2.com"),
		"hasPrimaryPartner":     p.primaryPartner,
	})
}

func (c *lifeCSM) SearchProjectContacts(ctx context.Context, id string, _ []byte) ([]byte, error) {
	if err := c.check(ctx, "projectContacts", id); err != nil {
		return nil, err
	}
	rows := []map[string]any{}
	if p := c.get(id); !p.noProjectContacts && !p.nobody {
		rows = append(rows, map[string]any{"name": "Bea", "email": "bea@customer.example", "roles": []string{"BUSINESS_CONTACT"}})
	}
	return lifeJSON(map[string]any{"contacts": rows, "total": len(rows)})
}

func (c *lifeCSM) SearchAccountContacts(ctx context.Context, id string, _ []byte) ([]byte, error) {
	if err := c.check(ctx, "accountContacts", id); err != nil {
		return nil, err
	}
	rows := []any{}
	if !c.get(strings.TrimPrefix(id, "acc-")).nobody {
		rows = append(rows, map[string]any{"name": "Pat", "email": "pat@customer.example", "isPrimary": true})
	}
	return lifeJSON(map[string]any{"contacts": rows, "total": len(rows)})
}

func (c *lifeCSM) SearchProjectOpportunityLinks(ctx context.Context, body []byte) ([]byte, error) {
	var req searchProjectOpportunityLinksRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return nil, err
	}
	if err := c.check(ctx, "links", req.ProjectID); err != nil {
		return nil, err
	}
	links := []any{}
	for _, p := range c.projects {
		if p.eula != "" && (p.id == req.ProjectID || "opp-"+p.id == req.OpportunityID) {
			links = append(links, map[string]any{"id": "l" + p.id, "project": map[string]any{"id": p.id}, "opportunity": map[string]any{"id": "opp-" + p.id}})
		}
	}
	return lifeJSON(map[string]any{"links": links, "total": len(links)})
}

func (c *lifeCSM) GetOpportunity(ctx context.Context, id string) ([]byte, error) {
	if err := c.check(ctx, "opportunity", id); err != nil {
		return nil, err
	}
	p := c.get(strings.TrimPrefix(id, "opp-"))
	return lifeJSON(map[string]any{"id": id, "name": "Example Opportunity", "stage": closedWonStage, "eulaVersion": "EULA " + p.eula, "eulaVersionDecimal": p.eula})
}

func (c *lifeCSM) SearchInvoices(ctx context.Context, body []byte) ([]byte, error) {
	var req searchInvoicesRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return nil, err
	}
	if err := c.check(ctx, "invoices", req.OpportunityID); err != nil {
		return nil, err
	}
	p := c.get(strings.TrimPrefix(req.OpportunityID, "opp-"))
	inv := map[string]any{"id": "inv-" + p.id, "name": "US00000001", "invoiceDate": p.invoiceDate, "invoicedDueDate": p.dueOn, "classification": "CL"}
	if p.paidOn != "" {
		inv["invoicedPaidDate"] = p.paidOn
	}
	return lifeJSON(map[string]any{"invoices": []any{inv}, "total": 1})
}

func (c *lifeCSM) UpdateProject(ctx context.Context, id string, body []byte) ([]byte, error) {
	var canonical any
	if err := json.Unmarshal(body, &canonical); err != nil {
		return nil, err
	}
	text, _ := json.Marshal(canonical)
	if err := c.check(ctx, "patch", string(text)); err != nil {
		return nil, err
	}
	var patch struct {
		EndDate *string         `json:"endDateClosureState"`
		Invoice *string         `json:"invoiceDueDateClosureState"`
		State   json.RawMessage `json:"suspensionProcessState"`
	}
	if err := json.Unmarshal(body, &patch); err != nil {
		return nil, err
	}
	p := c.get(id)
	if patch.EndDate != nil {
		p.endState = *patch.EndDate
	}
	if patch.Invoice != nil {
		p.invState = *patch.Invoice
	}
	if patch.State != nil {
		p.state = patch.State
	}
	c.log = append(c.log, "patch "+id+" "+string(text))
	return []byte(`{}`), nil
}

func (c *lifeCSM) UpdateProjectStatus(ctx context.Context, sfID, status string) error {
	if err := c.check(ctx, "salesforce", sfID); err != nil {
		return err
	}
	c.log = append(c.log, "salesforce "+sfID+" "+status)
	return nil
}

func (c *lifeCSM) SendEmail(ctx context.Context, to, cc []string, subject, body string) error {
	if err := c.check(ctx, "mail", subject); err != nil {
		return err
	}
	line := "mail " + strings.Join(to, ",")
	if len(cc) > 0 {
		line += " cc " + strings.Join(cc, ",")
	}
	c.log = append(c.log, line+" | "+subject)
	c.bodies = append(c.bodies, body)
	return nil
}

// run is one run of the job at 04:00 UTC on day, returning what it did.
func (c *lifeCSM) run(ctx context.Context, day time.Time, opts Options) (Result, []string, error) {
	c.log = nil
	ntf := &notify.EmailNotifier{Sender: c, Logger: slog.New(slog.DiscardHandler), AllowNonWSO2Recipients: true}
	result, err := RunWith(ctx, c, CSMDetails(c), NewWriter(c, c), ntf, day.Add(4*time.Hour), "", nil, opts)
	return result, c.log, err
}

// walk runs every day from first to last and returns what each day did; a
// quiet day has no entry. change, when set, is applied before a day's run.
func (c *lifeCSM) walk(t *testing.T, first, last time.Time, change func(day time.Time)) map[string][]string {
	t.Helper()
	got := map[string][]string{}
	for day := first; !day.After(last); day = day.AddDate(0, 0, 1) {
		if change != nil {
			change(day)
		}
		result, did, err := c.run(context.Background(), day, Options{})
		if err != nil || len(result.Failures) != 0 || len(result.Skipped) != 0 {
			t.Fatalf("%s: err=%v failures=%v skipped=%v", day.Format(time.DateOnly), err, result.Failures, result.Skipped)
		}
		if len(did) > 0 {
			got[day.Format(time.DateOnly)] = did
		}
	}
	return got
}

func lifeDay(s string) time.Time {
	d, err := time.Parse(time.DateOnly, s)
	if err != nil {
		panic(err)
	}
	return d
}

func lifeAfter(s string, days int) string {
	return lifeDay(s).AddDate(0, 0, days).Format(time.DateOnly)
}

func newLifeProject(id, name, end string) *lifeProject {
	return &lifeProject{id: id, name: name, end: lifeDay(end), endState: "Open", invState: "Open"}
}

const (
	lifeStaff    = "am@wso2.com,rm@wso2.com,to@wso2.com"
	lifeInternal = "mail " + lifeStaff + " | "
	lifeCustomer = "mail bea@customer.example cc " + lifeStaff + " | "

	lifeSub = "based_on_subscription_end_date"
	lifeInv = "based_on_due_invoices"
)

func lifeSection(event string) string {
	return `{"actionSendEmailNotification":"SUCCESSFUL","event_type":"` + event + `"}`
}

func lifeState(track, section string) string { return `{"` + track + `":` + section + `}` }

func lifePatch(id, state string) string {
	return "patch " + id + ` {"suspensionProcessState":` + state + `}`
}

// lifeSubscriptionTerm is what a direct customer's project "p1" named Alpha
// does over one subscription term ending on end, starting from the saved
// state before (null for a project never written).
func lifeSubscriptionTerm(end, before string) map[string][]string {
	const who = "Alpha of Example Corp"
	want := map[string][]string{}
	state := before
	for _, days := range []int{90, 60, 30, 15, 7} {
		next := lifeState(lifeSub, lifeSection(itoaDays(days)))
		did := []string{lifePatch("p1", state), lifeInternal + "[ACP] " + strings.TrimSuffix(itoaDays(days), "_days_notice") + " Days Reminder of Project for " + who}
		if days <= 15 {
			did = append(did, lifeCustomer+"Upcoming Project Suspension Notice - Alpha")
		}
		want[lifeAfter(end, -days)] = append(did, lifePatch("p1", next))
		state = next
	}
	want[lifeAfter(end, 1)] = []string{
		lifePatch("p1", state),
		lifeInternal + "[ACP] Project Suspension Notice of " + who,
		lifeCustomer + "Project Suspension Notice - Alpha",
		lifePatch("p1", lifeState(lifeSub, lifeSection("suspend_notice"))),
		"salesforce a0p1 Suspended",
		`patch p1 {"endDateClosureState":"Closed","suspensionProcessState":` + lifeState(lifeSub,
			`{"actionSendEmailNotification":"SUCCESSFUL","event_type":"suspend","suspended_on":"`+lifeAfter(end, 1)+`"}`) + `}`,
	}
	return want
}

func itoaDays(days int) string {
	return map[int]string{90: "90", 60: "60", 30: "30", 15: "15", 7: "7"}[days] + "_days_notice"
}

func lifeCompare(t *testing.T, got, want map[string][]string) {
	t.Helper()
	days := map[string]bool{}
	for d := range got {
		days[d] = true
	}
	for d := range want {
		days[d] = true
	}
	for d := range days {
		if !reflect.DeepEqual(got[d], want[d]) {
			t.Errorf("%s:\n got  %s\n want %s", d, strings.Join(got[d], "\n      "), strings.Join(want[d], "\n      "))
		}
	}
}

func TestLifecycle_SubscriptionTermToSuspension(t *testing.T) {
	const end = "2027-06-30"
	csm := &lifeCSM{projects: []*lifeProject{newLifeProject("p1", "Alpha", end)}}
	lifeCompare(t, csm.walk(t, lifeDay(end).AddDate(0, 0, -100), lifeDay(end).AddDate(0, 0, 40), nil), lifeSubscriptionTerm(end, "null"))

	// The dates the customer was told: the warnings and the suspension notice.
	all := strings.Join(csm.bodies, "\n")
	for _, want := range []string{"will be suspended on 06/30/2027", "was suspended 06/30/2027"} {
		if !strings.Contains(all, want) {
			t.Errorf("no email says %q", want)
		}
	}
}

// A renewal moves the end date out: the track goes back to "open" once, and
// the next term's reminders all come again.
func TestLifecycle_RenewalStartsTheNextTerm(t *testing.T) {
	const end, renewedEnd, renewedOn = "2027-06-30", "2028-06-30", "2027-06-05"
	p := newLifeProject("p1", "Alpha", end)
	csm := &lifeCSM{projects: []*lifeProject{p}}
	got := csm.walk(t, lifeDay(end).AddDate(0, 0, -95), lifeDay(renewedEnd).AddDate(0, 0, 3), func(day time.Time) {
		if day.Format(time.DateOnly) == renewedOn {
			p.end = lifeDay(renewedEnd)
		}
	})

	open := lifeState(lifeSub, `{"event_type":"open"}`)
	want := lifeSubscriptionTerm(renewedEnd, open)
	first := lifeSubscriptionTerm(end, "null")
	for _, days := range []int{90, 60, 30} {
		want[lifeAfter(end, -days)] = first[lifeAfter(end, -days)]
	}
	want[renewedOn] = []string{lifePatch("p1", open)}
	lifeCompare(t, got, want)
}

// A person who reopens a suspended project without renewing it is left alone;
// renewing it later resets the track and the reminders start over.
func TestLifecycle_ReopenedByHandThenRenewed(t *testing.T) {
	const end, reopenedOn, renewedOn, renewedEnd = "2027-06-30", "2027-07-10", "2027-07-20", "2027-12-31"
	p := newLifeProject("p1", "Alpha", end)
	csm := &lifeCSM{projects: []*lifeProject{p}}
	got := csm.walk(t, lifeDay(end).AddDate(0, 0, -95), lifeDay(renewedEnd).AddDate(0, 0, 3), func(day time.Time) {
		switch day.Format(time.DateOnly) {
		case reopenedOn:
			p.endState = "Open"
		case renewedOn:
			p.end = lifeDay(renewedEnd)
		}
	})

	open := lifeState(lifeSub, `{"event_type":"open"}`)
	want := lifeSubscriptionTerm(renewedEnd, open)
	for day, did := range lifeSubscriptionTerm(end, "null") {
		want[day] = did
	}
	want[renewedOn] = []string{lifePatch("p1", open)}
	lifeCompare(t, got, want)
}

// The job does not run at weekends. A window that falls on one is sent on the
// next weekday, none is lost or doubled, and suspension waits for that day.
func TestLifecycle_WeekdaysOnly(t *testing.T) {
	const end = "2027-07-02" // a Friday, so day -1 is a Saturday
	csm := &lifeCSM{projects: []*lifeProject{newLifeProject("p1", "Alpha", end)}}
	got := map[string][]string{}
	for day := lifeDay(end).AddDate(0, 0, -95); !day.After(lifeDay(end).AddDate(0, 0, 10)); day = day.AddDate(0, 0, 1) {
		if day.Weekday() == time.Saturday || day.Weekday() == time.Sunday {
			continue
		}
		_, did, err := csm.run(context.Background(), day, Options{})
		if err != nil {
			t.Fatal(err)
		}
		if len(did) > 0 {
			got[day.Format(time.DateOnly)] = did
		}
	}

	want := map[string][]string{}
	for day, did := range lifeSubscriptionTerm(end, "null") {
		d := lifeDay(day)
		for d.Weekday() == time.Saturday || d.Weekday() == time.Sunday {
			d = d.AddDate(0, 0, 1)
		}
		want[d.Format(time.DateOnly)] = did
	}
	// The suspension's recorded date is the Monday it was made on.
	monday := want["2027-07-05"]
	if len(monday) == 0 {
		t.Fatal("test setup: the suspension should fall on Monday 2027-07-05")
	}
	monday[len(monday)-1] = strings.Replace(monday[len(monday)-1], "2027-07-03", "2027-07-05", 1)
	lifeCompare(t, got, want)
}

// lifeMails keeps the emails of each day, and the Salesforce writes.
func lifeMails(days map[string][]string) map[string][]string {
	out := map[string][]string{}
	for day, did := range days {
		for _, line := range did {
			if !strings.HasPrefix(line, "patch ") {
				out[day] = append(out[day], line)
			}
		}
	}
	return out
}

// The same invoice (issued 1 March, due 31 March) for the accounts the rules
// tell apart. The end date is years away throughout.
func TestLifecycle_InvoiceByAccountKind(t *testing.T) {
	const who = "Alpha of Example Corp"
	reminder := func(days string, customer bool) []string {
		did := []string{lifeInternal + "[ACP] " + days + " Days Reminder of Project for " + who}
		if customer {
			did = append(did, lifeCustomer+"Payment Reminder of Project - Alpha.")
		}
		return did
	}
	suspension := []string{
		lifeInternal + "[ACP] Project Suspension Notice of " + who,
		lifeCustomer + "Project Suspension Notice - Alpha",
		"salesforce a0p1 Suspended",
	}
	onDueDate := map[string][]string{
		"2027-03-01": reminder("30", false), "2027-03-16": reminder("15", true),
		"2027-03-24": reminder("7", true), "2027-04-01": suspension,
	}
	afterGrace := map[string][]string{ // 60 days from the invoice date: 30 April
		"2027-03-01": reminder("60", false), "2027-03-31": reminder("30", false),
		"2027-04-15": reminder("15", true), "2027-04-23": reminder("7", true), "2027-05-01": suspension,
	}
	for name, tc := range map[string]struct {
		eula           string
		primaryPartner bool
		partner        bool
		want           map[string][]string
	}{
		"direct, EULA 3.4":                 {eula: "3.4", want: onDueDate},
		"direct, EULA 3.3":                 {eula: "3.3", want: afterGrace},
		"direct, EULA 3.2":                 {eula: "3.2", want: afterGrace},
		"with a primary partner, EULA 3.4": {eula: "3.4", primaryPartner: true, want: afterGrace},
		"itself a partner":                 {eula: "3.4", partner: true, want: map[string][]string{}},
		"a partner with a primary partner": {eula: "3.4", partner: true, primaryPartner: true, want: map[string][]string{}},
	} {
		t.Run(name, func(t *testing.T) {
			p := newLifeProject("p1", "Alpha", "2029-01-01")
			p.eula, p.invoiceDate, p.dueOn = tc.eula, "2027-03-01", "2027-03-31"
			p.partner, p.primaryPartner = tc.partner, tc.primaryPartner
			csm := &lifeCSM{projects: []*lifeProject{p}}
			got := csm.walk(t, lifeDay("2027-03-01"), lifeDay("2027-05-10"), nil)
			lifeCompare(t, lifeMails(got), tc.want)
			if len(tc.want) == 0 {
				if len(got) != 0 {
					t.Errorf("a partner account was written to: %v", got)
				}
				return
			}
			if p.invState != "Suspended" || p.endState != "Open" {
				t.Errorf("end/invoice states = %s/%s, want only the invoice track suspended", p.endState, p.invState)
			}
		})
	}
}

// Payment part way through: the track is reset once and nothing more is sent.
func TestLifecycle_InvoicePaid(t *testing.T) {
	p := newLifeProject("p1", "Alpha", "2029-01-01")
	p.eula, p.invoiceDate, p.dueOn = "3.4", "2027-03-01", "2027-03-31"
	csm := &lifeCSM{projects: []*lifeProject{p}}
	got := csm.walk(t, lifeDay("2027-03-01"), lifeDay("2027-05-10"), func(day time.Time) {
		if day.Format(time.DateOnly) == "2027-03-20" {
			p.paidOn = "2027-03-20"
		}
	})
	if days := slicesOfKeys(got); !slices.Equal(days, []string{"2027-03-01", "2027-03-16", "2027-03-20"}) {
		t.Fatalf("days with activity = %v", days)
	}
	want := []string{lifePatch("p1", lifeState(lifeInv, `{"event_type":"open"}`))}
	if !slices.Equal(got["2027-03-20"], want) {
		t.Errorf("on payment: %v, want %v", got["2027-03-20"], want)
	}
}

func slicesOfKeys(m map[string][]string) []string {
	var keys []string
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// Both tracks due at once. The more overdue one goes first (the end date on a
// tie), its suspension silences the other's notice, and both are suspended,
// each keeping the other's record.
func TestLifecycle_BothTracksOnOneDay(t *testing.T) {
	const day = "2027-07-01"
	saved := `{"based_on_compliance":{"event_type":"open"},"` + lifeInv + `":{"event_type":"7_days_notice"},"` + lifeSub + `":{"event_type":"7_days_notice"}}`
	run := func(t *testing.T, dueOn string) []string {
		p := newLifeProject("p1", "Alpha", "2027-06-30")
		p.eula, p.invoiceDate, p.dueOn = "3.4", "2027-05-01", dueOn
		p.state = json.RawMessage(saved)
		csm := &lifeCSM{projects: []*lifeProject{p}}
		got := csm.walk(t, lifeDay(day), lifeDay("2027-07-20"), nil)
		if len(got) != 1 {
			t.Fatalf("activity on %v, want only the first day", slicesOfKeys(got))
		}
		return got[day]
	}
	blob := func(inv, sub string) string {
		return `{"based_on_compliance":{"event_type":"open"},"` + lifeInv + `":` + inv + `,"` + lifeSub + `":` + sub + `}`
	}
	was := `{"event_type":"7_days_notice"}`
	noticed, silenced := lifeSection("suspend_notice"), `{"actionSendEmailNotification":"IGNORED","event_type":"suspend_notice"}`
	done := func(action string) string {
		return `{"actionSendEmailNotification":"` + action + `","event_type":"suspend","suspended_on":"` + day + `"}`
	}
	closed := func(field, value, state string) string {
		return `patch p1 {"` + field + `":"` + value + `","suspensionProcessState":` + state + `}`
	}
	mails := []string{lifeInternal + "[ACP] Project Suspension Notice of Alpha of Example Corp", lifeCustomer + "Project Suspension Notice - Alpha"}

	t.Run("tie: end date first", func(t *testing.T) {
		want := append([]string{lifePatch("p1", saved)}, mails...)
		want = append(want,
			lifePatch("p1", blob(was, noticed)), "salesforce a0p1 Suspended",
			closed("endDateClosureState", "Closed", blob(was, done("SUCCESSFUL"))),
			lifePatch("p1", blob(silenced, done("SUCCESSFUL"))), "salesforce a0p1 Suspended",
			closed("invoiceDueDateClosureState", "Suspended", blob(done("IGNORED"), done("SUCCESSFUL"))))
		if got := run(t, "2027-06-30"); !slices.Equal(got, want) {
			t.Errorf("got  %s\nwant %s", strings.Join(got, "\n     "), strings.Join(want, "\n     "))
		}
	})
	t.Run("invoice more overdue: invoice first", func(t *testing.T) {
		want := append([]string{lifePatch("p1", saved)}, mails...)
		want = append(want,
			lifePatch("p1", blob(noticed, was)), "salesforce a0p1 Suspended",
			closed("invoiceDueDateClosureState", "Suspended", blob(done("SUCCESSFUL"), was)),
			lifePatch("p1", blob(done("SUCCESSFUL"), silenced)), "salesforce a0p1 Suspended",
			closed("endDateClosureState", "Closed", blob(done("SUCCESSFUL"), done("IGNORED"))))
		if got := run(t, "2027-06-10"); !slices.Equal(got, want) {
			t.Errorf("got  %s\nwant %s", strings.Join(got, "\n     "), strings.Join(want, "\n     "))
		}
	})
}

// A project first seen past its end date gets an internal warning, a week's
// grace in silence, then suspension. The customer is emailed at suspension only
// if the end date is then at most 30 days back.
func TestLifecycle_FirstSeenOverdue(t *testing.T) {
	const first = "2027-07-01"
	for name, tc := range map[string]struct {
		overdueAtFirst int
		customer       bool
	}{
		"3 days past":                   {3, true},
		"30 days past at suspension":    {23, true},
		"31 days past at suspension":    {24, false},
		"a year past at first sighting": {365, false},
	} {
		t.Run(name, func(t *testing.T) {
			csm := &lifeCSM{projects: []*lifeProject{newLifeProject("p1", "Alpha", lifeAfter(first, -tc.overdueAtFirst))}}
			got := lifeMails(csm.walk(t, lifeDay(first), lifeDay(first).AddDate(0, 0, 20), nil))
			suspension := []string{lifeInternal + "[ACP] Project Suspension Notice of Alpha of Example Corp"}
			if tc.customer {
				suspension = append(suspension, lifeCustomer+"Project Suspension Notice - Alpha")
			}
			lifeCompare(t, got, map[string][]string{
				first:               {lifeInternal + "[ACP] Overdue Project Warning of Alpha of Example Corp"},
				lifeAfter(first, 7): append(suspension, "salesforce a0p1 Suspended"),
			})
		})
	}
}
