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

// A generated, mutable, in-memory entity-service: the per-item reads and the
// bulk read answer from the same records, in the shapes of the real endpoints
// (testdata/bulk_page.json is one real page; TestBulkWorldHasTheRealShapes
// holds this fake to it). Writes change the records, so later runs see them.

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/acp/apierror"
)

var worldBase = time.Date(2027, 3, 1, 4, 0, 0, 0, time.UTC)

type wPerson struct {
	ID    string  `json:"id"`
	Name  string  `json:"name"`
	Email *string `json:"email"`
}

type wContact struct {
	name, email string
	roles       []string
	primary     bool
}

type wAccount struct {
	id, name                   string
	lifeCycle                  *string
	partner, hasPrimaryPartner bool
	manager, renewal, owner    *wPerson
	contacts                   []wContact
}

type wInvoice struct {
	id                                                string
	name, invoiceDate, paidDate, dueDate, class, sfID *string
}

type wOpportunity struct {
	id                         string
	name, eula, decimal, stage *string
	invoices                   []wInvoice // newest first
}

type wProject struct {
	id, name, key       string
	sfID                *string
	kind                string
	start, end          *time.Time
	overridden          bool
	endState, invState  string
	closure             string
	state               json.RawMessage
	account             *wAccount
	links               []*wOpportunity // newest first; nil is a link to nothing
	contacts            []wContact
	refuseWrites        int // HTTP status of a PATCH, 0 to accept
	refuseStatus        bool
	refuseContactsReads bool
}

type world struct {
	projects []*wProject
	accounts []*wAccount
	// trace is every send and write, in order; calls every read by route.
	trace []string
	calls map[string]int
	read  map[string]bool // project ids read live with GetProject
}

func ref[T any](v T) *T { return &v }

func pick[T any](r *rand.Rand, values ...T) T { return values[r.IntN(len(values))] }

func chance(r *rand.Rand, percent int) bool { return r.IntN(100) < percent }

// dayOffsets are days from worldBase, dense at every notice window and the
// days around it.
var dayOffsets = []int{-400, -120, -61, -60, -59, -45, -31, -30, -29, -20, -15, -9, -8, -7, -6, -3, -2, -1, 0, 1, 2,
	6, 7, 8, 13, 14, 15, 16, 22, 29, 30, 31, 45, 59, 60, 61, 75, 89, 90, 91, 92, 120, 200, 400}

func worldDay(r *rand.Rand) time.Time {
	offset := pick(r, dayOffsets...)
	if chance(r, 25) {
		offset = r.IntN(300) - 100
	}
	return time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, offset)
}

func dateString(t time.Time) *string { return ref(t.Format("2006-01-02")) }

func worldPerson(r *rand.Rand, id string) *wPerson {
	switch {
	case chance(r, 12):
		return nil
	case chance(r, 8):
		return &wPerson{ID: id, Name: "Person " + id}
	case chance(r, 20):
		return &wPerson{ID: id, Name: "Person " + id, Email: ref(id + "@example.com")}
	}
	return &wPerson{ID: id, Name: "Person " + id, Email: ref(id + "@wso2.com")}
}

func worldContacts(r *rand.Rand, owner string) []wContact {
	n := pick(r, 0, 1, 1, 2, 3)
	if chance(r, 2) {
		n = 57 // more than one page
	}
	var out []wContact
	for i := range n {
		c := wContact{name: fmt.Sprintf("Contact %s %d", owner, i), email: fmt.Sprintf("contact-%s-%d@%s", owner, i, pick(r, "wso2.com", "example.com")), primary: chance(r, 30)}
		if chance(r, 55) {
			c.roles = []string{"BUSINESS_CONTACT"}
		} else {
			c.roles = []string{"PORTAL_USER"}
		}
		if chance(r, 8) {
			c.email = ""
		}
		out = append(out, c)
	}
	return out
}

func worldState(r *rand.Rand) json.RawMessage {
	event := func() string {
		return pick(r, "open", "90_days_notice", "60_days_notice", "30_days_notice", "15_days_notice", "7_days_notice", "suspend_notice", "suspend", "something_else", "")
	}
	section := func() string {
		s := `{"event_type":"` + event() + `"`
		if chance(r, 20) {
			s += `,"overdue_warned_on":"` + pick(r, worldDay(r).Format("2006-01-02"), "2027-02-22", "2027-02-23", "2027-03-01", "not-a-date") + `"`
		}
		if chance(r, 10) {
			s += `,"actionSuspendProject":` + pick(r, `"SUCCESSFUL"`, `"FAILED"`, `null`)
		}
		return s + `,"actionSendEmailNotification":"SUCCESSFUL"}`
	}
	switch {
	case chance(r, 40):
		return json.RawMessage("null")
	case chance(r, 5): // malformed
		return json.RawMessage(pick(r, `[1,2]`, `"text"`, `{"based_on_subscription_end_date":"x"}`, `{"based_on_due_invoices":[]}`,
			`{"based_on_subscription_end_date":{"event_type":7}}`, `7`, `{}`))
	}
	var parts []string
	if chance(r, 70) {
		parts = append(parts, `"based_on_subscription_end_date":`+section())
	}
	if chance(r, 50) {
		parts = append(parts, `"based_on_due_invoices":`+section())
	}
	if chance(r, 15) {
		parts = append(parts, `"based_on_compliance":{"event_type":"open","note":"<&>"}`)
	}
	return json.RawMessage("{" + strings.Join(parts, ",") + "}")
}

// newWorld generates a dataset from seed. The same seed gives the same one.
func newWorld(seed uint64) *world {
	r := rand.New(rand.NewPCG(seed, 0x5ca1ab1e))
	w := &world{calls: map[string]int{}, read: map[string]bool{}}
	for i := range 1 + r.IntN(5) {
		id := fmt.Sprintf("acc-%02d", i)
		a := &wAccount{id: id, name: "Example Account " + id, partner: chance(r, 8), hasPrimaryPartner: chance(r, 20),
			manager: worldPerson(r, id+"-am"), renewal: worldPerson(r, id+"-ram"), owner: worldPerson(r, id+"-to"),
			contacts: worldContacts(r, id)}
		switch {
		case chance(r, 82):
			a.lifeCycle = ref("Customer")
		case chance(r, 60):
			a.lifeCycle = ref("Prospect")
		}
		w.accounts = append(w.accounts, a)
	}
	var opportunities []*wOpportunity
	for i := range r.IntN(10) {
		id := fmt.Sprintf("opp-%02d", i)
		o := &wOpportunity{id: id, stage: ref("50 - Closed Won"), eula: ref("EULA 3.4"), decimal: ref("3.4")}
		if chance(r, 85) {
			o.name = ref("Renewal " + id)
		}
		if chance(r, 10) {
			o.stage = pick(r, nil, ref("10 - Open"))
		}
		if chance(r, 30) {
			o.eula, o.decimal = ref("EULA 3.3"), ref("3.3")
		}
		if chance(r, 8) {
			o.eula = pick(r, nil, ref("Customer contract"))
		}
		if chance(r, 6) {
			o.decimal = nil
		}
		for j := range pick(r, 0, 1, 1, 2, 3) {
			due := worldDay(r)
			inv := wInvoice{id: fmt.Sprintf("inv-%s-%d", id, j), name: ref(fmt.Sprintf("US%06d", r.IntN(1000000))),
				dueDate: dateString(due), invoiceDate: dateString(due.AddDate(0, 0, -pick(r, 0, 10, 30, 59, 60, 61, 90))), sfID: ref("a0I" + id)}
			if chance(r, 30) {
				inv.paidDate = dateString(due)
			}
			if chance(r, 8) {
				inv.class = ref(pick(r, "PP", "CO", "TAM", "CL"))
			}
			if chance(r, 4) {
				inv.name = pick(r, nil, ref("Auto Created PS"))
			}
			if chance(r, 4) {
				inv.invoiceDate = pick(r, nil, ref("2027-13-45"))
			}
			if chance(r, 3) {
				inv.dueDate = pick(r, nil, ref("soon"))
			}
			o.invoices = append(o.invoices, inv)
		}
		// The column is numeric, so the value always reads. An unreadable one
		// is made only where the bulk read shows the opportunity too.
		if chance(r, 3) && slices.ContainsFunc(o.invoices, func(i wInvoice) bool { return i.paidDate == nil }) {
			o.decimal = ref("unreadable")
		}
		opportunities = append(opportunities, o)
	}
	for i := range 1 + r.IntN(14) {
		id := fmt.Sprintf("prj-%03d", (i*37)%101) // ids out of creation order
		p := &wProject{id: id, name: "Example Project " + id, key: "EX" + id[4:], sfID: ref("a0d" + id),
			kind:       pick(r, "subscription", "subscription", "managed_cloud_subscription", "", "evaluation_subscription", "internal"),
			overridden: chance(r, 5), endState: "Open", invState: "Open", closure: "Open", state: worldState(r),
			contacts: worldContacts(r, id)}
		if chance(r, 5) {
			p.sfID = nil
		}
		if chance(r, 92) {
			end := worldDay(r)
			if chance(r, 6) {
				end = end.Add(time.Duration(r.IntN(24)) * time.Hour)
			}
			p.end = &end
		}
		if chance(r, 90) {
			start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, r.IntN(500))
			p.start = &start
		}
		if chance(r, 8) {
			p.endState = pick(r, "Pending Notified", "Notified", "Closed", "Suspended")
		}
		if chance(r, 8) {
			p.invState = pick(r, "Pending Suspended", "Suspended", "Notified")
		}
		if chance(r, 4) {
			p.closure = "Suspended"
		}
		if chance(r, 94) {
			p.account = pick(r, w.accounts...)
		}
		for range pick(r, 0, 0, 1, 1, 2, 3, 4) {
			switch {
			case len(opportunities) == 0 || chance(r, 5):
				p.links = append(p.links, nil)
			default:
				p.links = append(p.links, pick(r, opportunities...)) // repeats are duplicate links
			}
		}
		if chance(r, 4) {
			p.refuseWrites = pick(r, http.StatusBadRequest, http.StatusNotFound, http.StatusConflict)
		}
		if chance(r, 1) {
			p.refuseWrites = http.StatusInternalServerError
		}
		p.refuseStatus = chance(r, 4)
		p.refuseContactsReads = chance(r, 3)
		w.projects = append(w.projects, p)
	}
	return w
}

func (w *world) project(id string) *wProject {
	for _, p := range w.projects {
		if p.id == id {
			return p
		}
	}
	return nil
}

func (w *world) account(id string) *wAccount {
	for _, a := range w.accounts {
		if a.id == id {
			return a
		}
	}
	return nil
}

func (w *world) opportunity(id string) *wOpportunity {
	for _, p := range w.projects {
		for _, o := range p.links {
			if o != nil && o.id == id {
				return o
			}
		}
	}
	return nil
}

func (w *world) called(route string) { w.calls[route]++ }

func toJSON(v any) []byte {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return raw
}

func notFound() error { return &apierror.Error{StatusCode: http.StatusNotFound, Body: "not found"} }

// --- the shapes of the real endpoints ---

func (p *wProject) fields() map[string]any {
	var sfID any
	if p.sfID != nil {
		sfID = *p.sfID
	}
	return map[string]any{
		"id": p.id, "name": p.name, "key": p.key, "sfId": sfID, "subscriptionType": p.kind,
		"startDate": p.start, "endDate": p.end, "closureState": p.closure,
		"endDateClosureState": p.endState, "invoiceDueDateClosureState": p.invState,
		"complianceViolationClosureState": nil, "complianceViolationDate": nil,
		"suspensionProcessState": p.state, "suspensionProcessOverridden": p.overridden,
	}
}

func accountRef(a *wAccount) map[string]any {
	return map[string]any{"id": a.id, "name": a.name, "isPartner": a.partner}
}

func (a *wAccount) detail() map[string]any {
	return map[string]any{"id": a.id, "name": a.name, "isPartner": a.partner, "hasPrimaryPartner": a.hasPrimaryPartner,
		"lifeCycle": a.lifeCycle, "accountManager": a.manager, "renewalAccountManager": a.renewal, "technicalOwner": a.owner}
}

func (o *wOpportunity) fields() map[string]any {
	return map[string]any{"id": o.id, "name": o.name, "account": map[string]any{"id": "acc-of-" + o.id, "name": "Example Account"}, "eulaVersion": o.eula,
		"eulaVersionDecimal": o.decimal, "stage": o.stage, "sfId": "006" + o.id}
}

func (i wInvoice) fields(o *wOpportunity) map[string]any {
	return map[string]any{"id": i.id, "name": i.name, "invoicedAmount": "10.00", "invoiceDate": i.invoiceDate,
		"invoicedPaidDate": i.paidDate, "invoicedDueDate": i.dueDate, "invoiceOriginalDueDate": nil,
		"opportunity": map[string]any{"id": o.id, "name": o.name}, "classification": i.class, "sfId": i.sfID}
}

// listedOpen is the open projects in entity-service's endDate order.
func (w *world) listedOpen() []*wProject {
	var open []*wProject
	for _, p := range w.projects {
		if p.closure == "Open" {
			open = append(open, p)
		}
	}
	sort.SliceStable(open, func(i, j int) bool {
		a, b := open[i], open[j]
		switch {
		case a.end == nil && b.end == nil:
			return a.id < b.id
		case a.end == nil || b.end == nil:
			return b.end == nil
		case !a.end.Equal(*b.end):
			return a.end.Before(*b.end)
		}
		return a.id < b.id
	})
	return open
}

func window[T any](items []T, body []byte) (out []T, total int, more bool) {
	var req struct {
		Pagination pagination `json:"pagination"`
	}
	_ = json.Unmarshal(body, &req)
	limit := req.Pagination.Limit
	if limit == 0 {
		limit = 20
	}
	lo := min(req.Pagination.Offset, len(items))
	hi := min(lo+limit, len(items))
	return items[lo:hi], len(items), hi < len(items)
}

func (w *world) SearchProjects(_ context.Context, body []byte) ([]byte, error) {
	w.called("POST /projects/search")
	page, total, more := window(w.listedOpen(), body)
	out := []any{}
	for _, p := range page {
		f := p.fields()
		f["account"] = nil
		if p.account != nil {
			f["account"] = accountRef(p.account)
		}
		out = append(out, f)
	}
	return toJSON(map[string]any{"projects": out, "total": total, "hasMore": more}), nil
}

func (w *world) GetProject(_ context.Context, id string) ([]byte, error) {
	w.called("GET /projects/{id}")
	w.read[id] = true
	p := w.project(id)
	if p == nil {
		return nil, notFound()
	}
	f := p.fields()
	// GET /projects/{id} writes a missing sfId as "" and a missing account as
	// an object with an empty id.
	if p.sfID == nil {
		f["sfId"] = ""
	}
	f["account"] = map[string]any{"id": "", "name": "", "isPartner": nil}
	if p.account != nil {
		f["account"] = accountRef(p.account)
	}
	return toJSON(f), nil
}

// SearchACPProjects answers as entity-service does: open projects by id, each
// opportunity once at its newest link and only with unpaid invoices.
func (w *world) SearchACPProjects(_ context.Context, body []byte) ([]byte, error) {
	w.called("POST /acp/projects/search")
	var req struct {
		Limit   int    `json:"limit"`
		AfterID string `json:"afterId"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		return nil, err
	}
	open := w.listedOpen()
	slices.SortFunc(open, func(a, b *wProject) int { return strings.Compare(a.id, b.id) })
	open = slices.DeleteFunc(open, func(p *wProject) bool { return p.id <= req.AfterID })
	var next any
	if len(open) > req.Limit {
		open = open[:req.Limit]
		next = open[req.Limit-1].id
	}
	out := []any{}
	for _, p := range open {
		f := p.fields()
		f["account"] = nil
		if p.account != nil {
			f["account"] = p.account.detail()
		}
		opportunities, seen := []any{}, map[string]bool{}
		for _, o := range p.links {
			if o == nil || seen[o.id] {
				continue
			}
			seen[o.id] = true
			unpaid := []any{}
			for _, i := range o.invoices {
				if i.paidDate == nil {
					unpaid = append(unpaid, i.fields(o))
				}
			}
			if len(unpaid) == 0 {
				continue
			}
			of := o.fields()
			of["invoices"] = unpaid
			opportunities = append(opportunities, of)
		}
		f["opportunities"] = opportunities
		out = append(out, f)
	}
	return toJSON(map[string]any{"projects": out, "nextAfterId": next}), nil
}

func (w *world) SearchAccounts(_ context.Context, body []byte) ([]byte, error) {
	w.called("POST /accounts/search")
	var customers []any
	for _, a := range w.accounts {
		if a.lifeCycle != nil && *a.lifeCycle == "Customer" {
			customers = append(customers, map[string]any{"id": a.id})
		}
	}
	page, total, more := window(customers, body)
	return toJSON(map[string]any{"accounts": page, "total": total, "hasMore": more}), nil
}

func (w *world) GetAccount(_ context.Context, id string) ([]byte, error) {
	w.called("GET /accounts/{id}")
	a := w.account(id)
	if a == nil {
		return nil, notFound()
	}
	return toJSON(a.detail()), nil
}

func contactRows(contacts []wContact) []any {
	out := []any{}
	for _, c := range contacts {
		out = append(out, map[string]any{"name": c.name, "email": c.email, "roles": c.roles, "isPrimary": c.primary})
	}
	return out
}

func (w *world) SearchProjectContacts(_ context.Context, id string, body []byte) ([]byte, error) {
	w.called("POST /projects/{id}/contacts/search")
	p := w.project(id)
	if p.refuseContactsReads {
		return nil, &apierror.Error{StatusCode: http.StatusInternalServerError, Body: "contacts unavailable"}
	}
	page, total, _ := window(contactRows(p.contacts), body)
	return toJSON(map[string]any{"contacts": page, "total": total}), nil
}

func (w *world) SearchAccountContacts(_ context.Context, id string, body []byte) ([]byte, error) {
	w.called("POST /accounts/{id}/contacts/search")
	page, total, _ := window(contactRows(w.account(id).contacts), body)
	return toJSON(map[string]any{"contacts": page, "total": total}), nil
}

func (w *world) SearchProjectOpportunityLinks(_ context.Context, body []byte) ([]byte, error) {
	w.called("POST /project-opportunity-links/search")
	var req searchProjectOpportunityLinksRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return nil, err
	}
	links := []any{}
	for i, o := range w.project(req.ProjectID).links {
		link := map[string]any{"id": fmt.Sprintf("link-%d", i), "project": map[string]any{"id": req.ProjectID}, "opportunity": nil}
		if o != nil {
			link["opportunity"] = map[string]any{"id": o.id, "name": o.name}
		}
		links = append(links, link)
	}
	page, total, more := window(links, body)
	return toJSON(map[string]any{"links": page, "total": total, "hasMore": more}), nil
}

func (w *world) GetOpportunity(_ context.Context, id string) ([]byte, error) {
	w.called("GET /opportunities/{id}")
	o := w.opportunity(id)
	if o == nil {
		return nil, notFound()
	}
	return toJSON(o.fields()), nil
}

func (w *world) SearchInvoices(_ context.Context, body []byte) ([]byte, error) {
	w.called("POST /invoices/search")
	var req searchInvoicesRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return nil, err
	}
	o := w.opportunity(req.OpportunityID)
	if o == nil {
		return nil, notFound() // the fake only answers for one opportunity
	}
	rows := []any{}
	for _, i := range o.invoices {
		rows = append(rows, i.fields(o))
	}
	page, total, more := window(rows, body)
	return toJSON(map[string]any{"invoices": page, "total": total, "hasMore": more}), nil
}

// --- writes ---

func (w *world) UpdateProject(_ context.Context, id string, body []byte) ([]byte, error) {
	w.called("PATCH /projects/{id}")
	p := w.project(id)
	if p.refuseWrites != 0 {
		w.trace = append(w.trace, fmt.Sprintf("PATCH %s refused %d", id, p.refuseWrites))
		return nil, &apierror.Error{StatusCode: p.refuseWrites, Body: "refused"}
	}
	w.trace = append(w.trace, "PATCH "+id+" "+string(body))
	var req struct {
		State    json.RawMessage `json:"suspensionProcessState"`
		EndState *string         `json:"endDateClosureState"`
		InvState *string         `json:"invoiceDueDateClosureState"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		return nil, err
	}
	if req.State != nil {
		p.state = req.State
	}
	if req.EndState != nil {
		p.endState, p.closure = *req.EndState, "Suspended"
	}
	if req.InvState != nil {
		p.invState, p.closure = *req.InvState, "Suspended"
	}
	return []byte(`{}`), nil
}

func (w *world) UpdateProjectStatus(_ context.Context, sfID, status string) error {
	w.called("PATCH salesforce project")
	for _, p := range w.projects {
		if p.sfID != nil && *p.sfID == sfID && p.refuseStatus {
			w.trace = append(w.trace, "SALESFORCE "+sfID+" refused")
			return fmt.Errorf("salesforce unavailable")
		}
	}
	w.trace = append(w.trace, "SALESFORCE "+sfID+" "+status)
	return nil
}

func (w *world) SendEmail(_ context.Context, to, cc []string, subject, body string) error {
	w.trace = append(w.trace, fmt.Sprintf("EMAIL to=%v cc=%v subject=%q body=%s", to, cc, subject, body))
	// Some sends fail, always the same ones.
	if strings.Contains(subject, "7 Days") && strings.HasSuffix(subject, "3") {
		return fmt.Errorf("mail service unavailable")
	}
	return nil
}

// dump is every record, for comparing what two sequences of runs left.
func (w *world) dump() string {
	var b strings.Builder
	for _, p := range w.projects {
		b.Write(toJSON(p.fields()))
		b.WriteByte('\n')
	}
	return b.String()
}
