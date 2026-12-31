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

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"math/rand/v2"
	"sort"
	"strings"
	"time"

	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/acp/apierror"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/acp/notify"
)

// A fake entity-service over one in-memory dataset, answering both the
// requests of a run without lean reads and the two filtered listings.

type fkAccount struct {
	id                          string
	customer                    bool
	isPartner, hasPartner       bool
	managerEmail, ownerEmail    string
	businessContact, hasContact bool
}

type fkProject struct {
	id, account        string // account "" is none
	subType            string
	overridden         bool
	start, end         *time.Time
	endState, invState *string
	state              string // raw suspensionProcessState, "" is null
}

type fkOpp struct {
	id          string
	stage, eula *string
	eulaDecimal *string
}

type fkInvoice struct {
	id, opp                                 string // opp "" is none
	name, classification, due, issued, paid *string
}

type fkLink struct{ id, project, opp string }

type fkData struct {
	projects []*fkProject
	accounts map[string]*fkAccount
	opps     map[string]*fkOpp
	invoices []*fkInvoice
	links    []*fkLink
}

func (d *fkData) clone() *fkData {
	out := *d
	out.projects = nil
	for _, p := range d.projects {
		cp := *p
		out.projects = append(out.projects, &cp)
	}
	return &out
}

type fkServer struct {
	data *fkData
	// events are the notices and writes, in order.
	events []string
	// requests is every read, in order; snapshot marks the filtered listings.
	requests []string
	// fault, when set, may replace the answer to a filtered listing.
	fault func(listKey string, offset int, page map[string]any) (map[string]any, error)
	// refuse400 are project ids whose writes are refused, down503 ids whose
	// writes fail as if the service were down.
	refuse400, down503, sfFails, sendFails map[string]bool
}

func hashOf(s string) uint32 {
	h := fnv.New32a()
	_, _ = h.Write([]byte(s))
	return h.Sum32()
}

func (f *fkServer) log(kind string) { f.requests = append(f.requests, kind) }

func (f *fkServer) project(id string) *fkProject {
	for _, p := range f.data.projects {
		if p.id == id {
			return p
		}
	}
	return nil
}

func open(s *string) bool { return s == nil || *s == "Open" }

func (p *fkProject) closure() string {
	if open(p.endState) && open(p.invState) {
		return "Open"
	}
	return "Suspended"
}

func (f *fkServer) projectJSON(p *fkProject, listing bool) map[string]any {
	var account any
	if a := f.data.accounts[p.account]; a != nil {
		account = map[string]any{"id": a.id, "name": "Account " + a.id, "isPartner": a.isPartner}
	} else if !listing {
		account = map[string]any{"id": "", "name": "", "isPartner": nil}
	}
	var state any
	if p.state != "" {
		state = json.RawMessage(p.state)
	}
	return map[string]any{
		"id": p.id, "name": "Project " + p.id, "key": "K" + p.id, "sfId": "sf-" + p.id,
		"subscriptionType": p.subType, "startDate": p.start, "endDate": p.end, "account": account,
		"closureState": p.closure(), "endDateClosureState": p.endState, "invoiceDueDateClosureState": p.invState,
		"suspensionProcessState": state, "suspensionProcessOverridden": p.overridden,
	}
}

// strict decodes like entity-service: an unknown field is a 400.
func strict(body []byte, into any) error {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(into); err != nil {
		return &apierror.Error{StatusCode: 400, Body: err.Error()}
	}
	return nil
}

func pageOf[T any](rows []T, p pagination) (out []T, hasMore bool) {
	if p.Limit <= 0 || p.Limit > 50 {
		panic("bad limit")
	}
	if p.Offset >= len(rows) {
		return []T{}, false
	}
	end := min(p.Offset+p.Limit, len(rows))
	return rows[p.Offset:end], end < len(rows)
}

func (f *fkServer) answer(listKey string, rows []any, p pagination, filtered bool) ([]byte, error) {
	out, more := pageOf(rows, p)
	page := map[string]any{listKey: out, "total": len(rows), "limit": p.Limit, "offset": p.Offset, "hasMore": more}
	if filtered && f.fault != nil {
		var err error
		if page, err = f.fault(listKey, p.Offset, page); err != nil {
			return nil, err
		}
		if raw, ok := page["__raw"].(string); ok {
			return []byte(raw), nil
		}
	}
	return json.Marshal(page)
}

func (f *fkServer) SearchProjects(_ context.Context, body []byte) ([]byte, error) {
	var req searchProjectsRequest
	if err := strict(body, &req); err != nil {
		return nil, err
	}
	f.log("projects.search")
	var open []*fkProject
	for _, p := range f.data.projects {
		if p.closure() == "Open" {
			open = append(open, p)
		}
	}
	sort.SliceStable(open, func(i, j int) bool {
		a, b := open[i].end, open[j].end
		return a != nil && (b == nil || a.Before(*b))
	})
	rows := []any{}
	for _, p := range open {
		rows = append(rows, f.projectJSON(p, true))
	}
	return f.answer("projects", rows, req.Pagination, false)
}

func (f *fkServer) GetProject(_ context.Context, id string) ([]byte, error) {
	f.log("projects.get")
	p := f.project(id)
	if p == nil {
		return nil, &apierror.Error{StatusCode: 404}
	}
	return json.Marshal(f.projectJSON(p, false))
}

func (f *fkServer) SearchAccounts(_ context.Context, body []byte) ([]byte, error) {
	var req struct {
		Pagination pagination        `json:"pagination"`
		Filters    map[string]string `json:"filters"`
	}
	if err := strict(body, &req); err != nil {
		return nil, err
	}
	f.log("accounts.search")
	var ids []string
	for id, a := range f.data.accounts {
		if a.customer {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	rows := []any{}
	for _, id := range ids {
		rows = append(rows, map[string]any{"id": id})
	}
	return f.answer("accounts", rows, req.Pagination, false)
}

func (f *fkServer) GetAccount(_ context.Context, id string) ([]byte, error) {
	f.log("accounts.get")
	a := f.data.accounts[id]
	if a == nil {
		return nil, &apierror.Error{StatusCode: 404}
	}
	person := func(email string) any {
		if email == "" {
			return nil
		}
		return map[string]any{"id": "u", "name": "Person " + email, "email": email}
	}
	return json.Marshal(map[string]any{"accountManager": person(a.managerEmail), "technicalOwner": person(a.ownerEmail),
		"renewalAccountManager": nil, "hasPrimaryPartner": a.hasPartner})
}

func (f *fkServer) SearchProjectContacts(_ context.Context, id string, body []byte) ([]byte, error) {
	f.log("projectContacts.search")
	var req searchContactsRequest
	if err := strict(body, &req); err != nil {
		return nil, err
	}
	rows := []any{}
	if p := f.project(id); p != nil {
		if a := f.data.accounts[p.account]; a != nil && a.businessContact {
			rows = append(rows, map[string]any{"name": "Jane Doe", "email": "jane.doe@example.com", "roles": []string{"BUSINESS_CONTACT"}})
		}
	}
	return f.answer("contacts", rows, req.Pagination, false)
}

func (f *fkServer) SearchAccountContacts(_ context.Context, id string, body []byte) ([]byte, error) {
	f.log("accountContacts.search")
	var req searchContactsRequest
	if err := strict(body, &req); err != nil {
		return nil, err
	}
	rows := []any{}
	if a := f.data.accounts[id]; a != nil && a.hasContact {
		rows = append(rows, map[string]any{"name": "John Doe", "email": "john.doe@example.com", "isPrimary": true})
	}
	return f.answer("contacts", rows, req.Pagination, false)
}

func (f *fkServer) GetOpportunity(_ context.Context, id string) ([]byte, error) {
	f.log("opportunities.get")
	o := f.data.opps[id]
	if o == nil {
		return nil, &apierror.Error{StatusCode: 404}
	}
	return json.Marshal(map[string]any{"id": o.id, "name": "Opp " + o.id, "stage": o.stage, "eulaVersion": o.eula, "eulaVersionDecimal": o.eulaDecimal})
}

func ref(id string) any {
	if id == "" {
		return nil
	}
	return map[string]any{"id": id, "name": id}
}

func (f *fkServer) SearchInvoices(_ context.Context, body []byte) ([]byte, error) {
	var req searchInvoicesRequest
	if err := strict(body, &req); err != nil {
		return nil, err
	}
	if req.Unpaid {
		f.log("snapshot.invoices")
	} else {
		f.log("invoices.search")
	}
	rows := []any{}
	for _, i := range f.data.invoices {
		if (req.OpportunityID != "" && i.opp != req.OpportunityID) || (req.Unpaid && i.paid != nil) {
			continue
		}
		rows = append(rows, map[string]any{"id": i.id, "name": i.name, "invoiceDate": i.issued, "invoicedPaidDate": i.paid,
			"invoicedDueDate": i.due, "classification": i.classification, "opportunity": ref(i.opp), "sfId": "sf" + i.id})
	}
	return f.answer("invoices", rows, req.Pagination, req.Unpaid)
}

func (f *fkServer) SearchProjectOpportunityLinks(_ context.Context, body []byte) ([]byte, error) {
	var req searchProjectOpportunityLinksRequest
	if err := strict(body, &req); err != nil {
		return nil, err
	}
	if req.HasUnpaidInvoice {
		f.log("snapshot.links")
	} else {
		f.log("links.search")
	}
	unpaid := map[string]bool{}
	for _, i := range f.data.invoices {
		if i.paid == nil && i.opp != "" {
			unpaid[i.opp] = true
		}
	}
	rows := []any{}
	for _, l := range f.data.links {
		if (req.ProjectID != "" && l.project != req.ProjectID) || (req.OpportunityID != "" && l.opp != req.OpportunityID) ||
			(req.HasUnpaidInvoice && !unpaid[l.opp]) {
			continue
		}
		rows = append(rows, map[string]any{"id": l.id, "project": ref(l.project), "opportunity": ref(l.opp)})
	}
	return f.answer("links", rows, req.Pagination, req.HasUnpaidInvoice)
}

// UpdateProject applies a write to the dataset, so a later run sees it.
func (f *fkServer) UpdateProject(_ context.Context, id string, body []byte) ([]byte, error) {
	f.events = append(f.events, "write "+id+" "+string(body))
	if f.refuse400[id] {
		return nil, &apierror.Error{StatusCode: 400}
	}
	if f.down503[id] {
		return nil, &apierror.Error{StatusCode: 503}
	}
	var patch struct {
		SuspensionProcessState     json.RawMessage `json:"suspensionProcessState"`
		EndDateClosureState        *string         `json:"endDateClosureState"`
		InvoiceDueDateClosureState *string         `json:"invoiceDueDateClosureState"`
	}
	if err := strict(body, &patch); err != nil {
		return nil, err
	}
	p := f.project(id)
	if len(patch.SuspensionProcessState) > 0 {
		p.state = string(patch.SuspensionProcessState)
	}
	if patch.EndDateClosureState != nil {
		p.endState = patch.EndDateClosureState
	}
	if patch.InvoiceDueDateClosureState != nil {
		p.invState = patch.InvoiceDueDateClosureState
	}
	return []byte(`{}`), nil
}

func (f *fkServer) UpdateProjectStatus(_ context.Context, sfID, status string) error {
	f.events = append(f.events, "salesforce "+sfID+" "+status)
	if f.sfFails[strings.TrimPrefix(sfID, "sf-")] {
		return &apierror.Error{StatusCode: 500}
	}
	return nil
}

// Send records the notice. Whether it is delivered depends only on the notice.
func (f *fkServer) Send(_ context.Context, n notify.Notice) (bool, error) {
	raw, err := json.Marshal(n)
	if err != nil {
		return false, err
	}
	f.events = append(f.events, "notice "+string(raw))
	if f.sendFails[n.ProjectID] {
		return false, fmt.Errorf("send failed")
	}
	return hashOf(n.ProjectID+n.Subject)%7 != 0, nil
}

// --- generator ---

var fkNow = time.Date(2026, 6, 17, 4, 0, 0, 0, time.UTC) // a Wednesday

var fkOffsets = []int{-400, -91, -61, -60, -59, -32, -31, -30, -29, -8, -7, -2, -1, 0, 1, 2, 6, 7, 8, 14, 15, 16,
	29, 30, 31, 59, 60, 61, 89, 90, 91, 92, 120, 400}

func day(offset int) *time.Time {
	t := time.Date(2026, 6, 17, 0, 0, 0, 0, time.UTC).AddDate(0, 0, offset)
	return &t
}

func dayString(offset int) *string { s := day(offset).Format("2006-01-02"); return &s }

func fkStr(s string) *string { return &s }

func pick[T any](r *rand.Rand, v ...T) T { return v[r.IntN(len(v))] }

func chance(r *rand.Rand, percent int) bool { return r.IntN(100) < percent }

func genSection(r *rand.Rand) string {
	switch r.IntN(14) {
	case 0:
		return `{"event_type":"open"}`
	case 1:
		return `{"event_type":"90_days_notice","actionSendEmailNotification":"SUCCESSFUL"}`
	case 2:
		return `{"event_type":"60_days_notice"}`
	case 3:
		return `{"event_type":"30_days_notice"}`
	case 4:
		return `{"event_type":"15_days_notice"}`
	case 5:
		return `{"event_type":"7_days_notice"}`
	case 6:
		return `{"event_type":"7_days_notice","overdue_warned_on":"` + *dayString(pick(r, -40, -8, -7, -6, 0)) + `"}`
	case 7:
		return `{"event_type":"suspend_notice"}`
	case 8:
		return `{"event_type":"suspend","suspended_on":"2026-05-01"}`
	case 9:
		return `{"event_type":"suspend","actionSuspendProject":"FAILED"}`
	case 10:
		return `{"event_type":"something_else"}`
	case 11:
		return pick(r, `"not an object"`, `{"event_type":5}`, `null`, `{}`)
	default:
		return `{"event_type":"7_days_notice","overdue_warned_on":"` + pick(r, "not a date", "") + `"}`
	}
}

func genState(r *rand.Rand) string {
	if chance(r, 55) {
		return ""
	}
	if chance(r, 3) {
		return pick(r, `"garbage"`, `[1]`, `{}`)
	}
	var parts []string
	if chance(r, 60) {
		parts = append(parts, `"based_on_subscription_end_date":`+genSection(r))
	}
	if chance(r, 30) {
		parts = append(parts, `"based_on_due_invoices":`+genSection(r))
	}
	if chance(r, 10) {
		parts = append(parts, `"based_on_compliance":{"event_type":"suspend"}`)
	}
	return "{" + strings.Join(parts, ",") + "}"
}

func genDimension(r *rand.Rand) *string {
	if chance(r, 85) {
		return pick(r, nil, fkStr("Open"))
	}
	return fkStr(pick(r, "Closed", "Suspended", "Pending Suspended", "Notified"))
}

// genData builds one random dataset. Ids are dummies.
func genData(r *rand.Rand, maxProjects int) *fkData {
	d := &fkData{accounts: map[string]*fkAccount{}, opps: map[string]*fkOpp{}}
	nAccounts := 1 + r.IntN(12)
	for i := range nAccounts {
		id := fmt.Sprintf("acc-%03d", i)
		d.accounts[id] = &fkAccount{id: id, customer: chance(r, 90), isPartner: chance(r, 10), hasPartner: chance(r, 25),
			managerEmail: pick(r, "", "am@example.com", "am@example.com"), ownerEmail: pick(r, "", "to@example.com"),
			businessContact: chance(r, 65), hasContact: chance(r, 60)}
	}
	nOpps := 1 + r.IntN(3*maxProjects/2+1)
	unpaidShare := pick(r, 0, 5, 20, 50, 90)
	for i := range nOpps {
		id := fmt.Sprintf("opp-%04d", i)
		d.opps[id] = &fkOpp{id: id,
			stage:       pick(r, fkStr(closedWonStage), fkStr(closedWonStage), fkStr(closedWonStage), fkStr(closedWonStage), fkStr("40 - Proposal"), nil),
			eula:        pick(r, fkStr("3.2"), fkStr("3.4"), fkStr("3.4"), fkStr("Customer contract"), nil),
			eulaDecimal: pick(r, fkStr("3.2"), fkStr("3.3"), fkStr("3.4"), nil)}
		n := r.IntN(4)
		if chance(r, 1) {
			n = 55 // more than one page for one opportunity
		}
		for range n {
			due := pick(r, fkOffsets...)
			inv := &fkInvoice{id: fmt.Sprintf("inv-%05d", len(d.invoices)), opp: id,
				name:           pick(r, fkStr("US0001"), fkStr("US0002"), fkStr("Auto Created PS"), nil),
				classification: pick(r, fkStr("CL"), fkStr("LS"), fkStr("CL"), fkStr("PP"), fkStr("CO"), fkStr("TAM"), nil),
				due:            pick(r, dayString(due), dayString(due), dayString(due), dayString(due), nil),
				issued:         pick(r, dayString(due-10), dayString(due-59), dayString(due-60), dayString(due-61), dayString(due-90), nil),
			}
			if !chance(r, unpaidShare) {
				inv.paid = dayString(-3)
			}
			if chance(r, 3) {
				inv.opp = "" // an invoice with no opportunity
			}
			d.invoices = append(d.invoices, inv)
		}
	}
	nProjects := 1 + r.IntN(maxProjects)
	// farShare of the projects have nothing near on their end date.
	farShare := pick(r, 0, 40, 70, 95)
	for i := range nProjects {
		p := &fkProject{id: fmt.Sprintf("prj-%04d", i), subType: pick(r, "subscription", "subscription", "subscription", "managed_cloud_subscription", "internal", ""),
			overridden: chance(r, 5), start: day(pick(r, -800, -800, -200, -20)),
			endState: genDimension(r), invState: genDimension(r), state: genState(r)}
		if chance(r, 93) {
			p.account = fmt.Sprintf("acc-%03d", r.IntN(nAccounts))
		}
		switch {
		case chance(r, 3):
		case chance(r, farShare):
			p.end = day(pick(r, 91, 92, 120, 400))
		default:
			p.end = day(pick(r, fkOffsets...))
		}
		if chance(r, 2) {
			p.start = nil
		}
		d.projects = append(d.projects, p)
		for range r.IntN(5) {
			d.links = append(d.links, &fkLink{id: fmt.Sprintf("lnk-%05d", len(d.links)), project: p.id, opp: fmt.Sprintf("opp-%04d", r.IntN(nOpps))})
		}
	}
	for range r.IntN(6) { // links with no project, and with no opportunity
		d.links = append(d.links, &fkLink{id: fmt.Sprintf("lnk-%05d", len(d.links)), opp: fmt.Sprintf("opp-%04d", r.IntN(nOpps))})
		d.links = append(d.links, &fkLink{id: fmt.Sprintf("lnk-%05d", len(d.links)), project: d.projects[r.IntN(len(d.projects))].id})
	}
	return d
}

// --- running ---

type fkRun struct {
	server *fkServer
	result Result
	err    error
}

// outcome is everything a run did that anyone could see.
func (r fkRun) outcome() string {
	res := r.result
	var failed []string
	for _, f := range res.Failures {
		failed = append(failed, "failed "+f.ProjectID+": "+f.Err.Error())
	}
	for _, f := range res.Skipped {
		failed = append(failed, "skipped "+f.ProjectID+": "+f.Err.Error())
	}
	res.Failures, res.Skipped = nil, nil
	return fmt.Sprintf("%s\n%+v\n%s\nerr=%v", strings.Join(r.server.events, "\n"), res, strings.Join(failed, "\n"), r.err)
}

type fkOptions struct {
	projectID string
	excluded  map[string]bool
	limit     int
	now       time.Time
	dryRun    bool
}

func runFake(server *fkServer, lean bool, o fkOptions) fkRun {
	if o.now.IsZero() {
		o.now = fkNow
	}
	var updater projectUpdater = NewWriter(server, server)
	if o.dryRun {
		updater = &DryRunProjectUpdater{}
	}
	res, err := RunWith(context.Background(), server, CSMOnlyDetails(server, server), updater, server, o.now,
		o.projectID, o.excluded, Options{Limit: o.limit, LeanReads: lean})
	return fkRun{server: server, result: res, err: err}
}
