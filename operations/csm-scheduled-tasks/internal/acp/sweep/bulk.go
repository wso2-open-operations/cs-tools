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

// Bulk reads (ACP_BULK_READS). The open projects are listed with POST
// /acp/projects/search, which carries each project's account, opportunities and
// unpaid invoices. That copy is used for one thing only: to find the projects
// a run has nothing to do for. It decides nothing that is sent or written.
//
// For each project the normal evaluation (skipIneligible, forProject,
// skipByAccount, processProject) runs against an in-memory reader over the bulk
// copy, with a writer and a notifier that only record that they were called.
// The closure rules are not repeated here. A project is skipped only when that
// trial run does nothing at all; on any send, write, error, or read the bulk
// copy cannot answer, the project takes the normal path, which reads it again
// live. So every send and write comes from live reads.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"time"

	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/acp/notify"
)

// BulkReader reads one page of POST /acp/projects/search. Satisfied by
// *entity.Client.
type BulkReader interface {
	SearchACPProjects(ctx context.Context, body []byte) ([]byte, error)
}

const (
	// bulkPageSize is the endpoint's maximum page size.
	bulkPageSize = 100
	// maxBulkPages is a backstop against a cursor that never ends.
	maxBulkPages = 1000
)

// bulkData is one run's complete bulk listing.
type bulkData struct {
	// projects is in the order the per-item listing returns: end date
	// ascending, none last, then id. ACP_DAILY_LIMIT depends on it.
	projects []project
	byID     map[string]*bulkProject
	pages    int
}

type bulkProject struct {
	listed project
	// account is the account object, nil when the project has none.
	account       json.RawMessage
	accountID     string
	opportunities []bulkOpportunity
}

type bulkOpportunity struct {
	id       string
	raw      json.RawMessage
	invoices []json.RawMessage
}

// The keys each object of the response must carry (their values may be null).
// A missing one would read as "no value", which could make a project that is
// due look like one with nothing to do.
var (
	bulkPageKeys    = []string{"projects", "nextAfterId"}
	bulkProjectKeys = []string{"id", "name", "key", "sfId", "subscriptionType", "startDate", "endDate",
		"closureState", "endDateClosureState", "invoiceDueDateClosureState", "suspensionProcessState",
		"suspensionProcessOverridden", "account", "opportunities"}
	bulkAccountKeys = []string{"id", "name", "isPartner", "hasPrimaryPartner", "accountManager",
		"renewalAccountManager", "technicalOwner"}
	bulkOpportunityKeys = []string{"id", "name", "stage", "eulaVersion", "eulaVersionDecimal", "invoices"}
	bulkInvoiceKeys     = []string{"id", "name", "invoiceDate", "invoicedPaidDate", "invoicedDueDate",
		"classification", "sfId"}
)

// requireKeys decodes the JSON object raw and checks it has every key.
func requireKeys(raw json.RawMessage, keys []string) (map[string]json.RawMessage, error) {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil {
		return nil, err
	}
	for _, key := range keys {
		if _, ok := object[key]; !ok {
			return nil, fmt.Errorf("field %q is missing", key)
		}
	}
	return object, nil
}

// requireArray decodes a JSON array, which must not be null.
func requireArray(raw json.RawMessage) ([]json.RawMessage, error) {
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, err
	}
	if items == nil {
		return nil, errors.New("null instead of a list")
	}
	return items, nil
}

// loadBulk reads every page. Any doubt about the listing (a failed page, a
// malformed or incomplete object, a cursor that does not advance, a repeated
// project, too many pages, no project at all) is an error, and the caller then
// runs without it.
func loadBulk(ctx context.Context, reader BulkReader) (*bulkData, error) {
	data := &bulkData{byID: map[string]*bulkProject{}}
	after := ""
	for {
		if data.pages >= maxBulkPages {
			return nil, fmt.Errorf("more than %d pages", maxBulkPages)
		}
		body, err := json.Marshal(map[string]any{"limit": bulkPageSize, "afterId": after})
		if err != nil {
			return nil, fmt.Errorf("build request: %w", err)
		}
		raw, err := reader.SearchACPProjects(ctx, body)
		if err != nil {
			return nil, fmt.Errorf("page %d: %w", data.pages+1, err)
		}
		next, err := data.addPage(raw)
		if err != nil {
			return nil, fmt.Errorf("page %d: %w", data.pages+1, err)
		}
		data.pages++
		if next == "" {
			break
		}
		after = next
	}
	// An empty listing costs one request to check against the normal listing.
	if len(data.projects) == 0 {
		return nil, errors.New("no open project listed")
	}
	sort.SliceStable(data.projects, func(i, j int) bool { return listedBefore(data.projects[i], data.projects[j]) })
	return data, nil
}

// listedBefore is entity-service's order for sortBy endDate ascending.
func listedBefore(a, b project) bool {
	switch {
	case a.EndDate == nil || b.EndDate == nil:
		if (a.EndDate == nil) != (b.EndDate == nil) {
			return b.EndDate == nil
		}
	case !a.EndDate.Equal(*b.EndDate):
		return a.EndDate.Before(*b.EndDate)
	}
	return a.ID < b.ID
}

// addPage adds one page and returns the cursor of the next, "" on the last.
func (d *bulkData) addPage(raw []byte) (string, error) {
	page, err := requireKeys(raw, bulkPageKeys)
	if err != nil {
		return "", err
	}
	items, err := requireArray(page["projects"])
	if err != nil {
		return "", fmt.Errorf("projects: %w", err)
	}
	last := ""
	for _, item := range items {
		p, err := parseBulkProject(item)
		if err != nil {
			return "", fmt.Errorf("project %q: %w", p.listed.ID, err)
		}
		last = p.listed.ID
		if d.byID[last] != nil {
			return "", fmt.Errorf("project %q is listed twice", last)
		}
		d.byID[last] = &p
		d.projects = append(d.projects, p.listed)
	}
	var next *string
	if err := json.Unmarshal(page["nextAfterId"], &next); err != nil {
		return "", fmt.Errorf("nextAfterId: %w", err)
	}
	if next == nil {
		return "", nil
	}
	// The cursor is the last id of its page. With no repeated id, that also
	// means it advances.
	if *next == "" || *next != last {
		return "", fmt.Errorf("nextAfterId %q is not the last id of its page", *next)
	}
	return *next, nil
}

func parseBulkProject(raw json.RawMessage) (bulkProject, error) {
	var p bulkProject
	object, err := requireKeys(raw, bulkProjectKeys)
	if err != nil {
		return p, err
	}
	if err := json.Unmarshal(raw, &p.listed); err != nil {
		return p, err
	}
	switch {
	case p.listed.ID == "":
		return p, errors.New("empty id")
	case p.listed.SuspensionProcessOverridden == nil:
		return p, errors.New("suspensionProcessOverridden is null")
	case p.listed.ClosureState == nil || *p.listed.ClosureState != "Open":
		return p, errors.New("closureState is not Open")
	}
	if string(object["account"]) != "null" {
		if _, err := requireKeys(object["account"], bulkAccountKeys); err != nil {
			return p, fmt.Errorf("account: %w", err)
		}
		var people accountDTO
		if err := json.Unmarshal(object["account"], &people); err != nil {
			return p, fmt.Errorf("account: %w", err)
		}
		if p.listed.accountID() == "" {
			return p, errors.New("account: empty id")
		}
		p.account, p.accountID = object["account"], p.listed.accountID()
	}
	opportunities, err := requireArray(object["opportunities"])
	if err != nil {
		return p, fmt.Errorf("opportunities: %w", err)
	}
	for _, item := range opportunities {
		o, err := parseBulkOpportunity(item)
		if err != nil {
			return p, fmt.Errorf("opportunity: %w", err)
		}
		p.opportunities = append(p.opportunities, o)
	}
	return p, nil
}

func parseBulkOpportunity(raw json.RawMessage) (bulkOpportunity, error) {
	o := bulkOpportunity{raw: raw}
	object, err := requireKeys(raw, bulkOpportunityKeys)
	if err != nil {
		return o, err
	}
	var dto opportunityDTO
	if err := json.Unmarshal(raw, &dto); err != nil {
		return o, err
	}
	if o.id = dto.ID; o.id == "" {
		return o, errors.New("empty id")
	}
	if o.invoices, err = requireArray(object["invoices"]); err != nil {
		return o, fmt.Errorf("invoices: %w", err)
	}
	for _, item := range o.invoices {
		if _, err := requireKeys(item, bulkInvoiceKeys); err != nil {
			return o, fmt.Errorf("invoice: %w", err)
		}
		var invoice invoiceDTO
		if err := json.Unmarshal(item, &invoice); err != nil {
			return o, fmt.Errorf("invoice: %w", err)
		}
		if invoice.ID == "" {
			return o, errors.New("invoice: empty id")
		}
	}
	return o, nil
}

// errNotInBulk is a read the bulk copy cannot answer.
var errNotInBulk = errors.New("not in the bulk copy")

// bulkEntityReader is the entityReader over one project of the bulk copy.
type bulkEntityReader struct {
	p *bulkProject
	// missed is set by a read the bulk copy cannot answer.
	missed bool
}

func (r *bulkEntityReader) miss() ([]byte, error) {
	r.missed = true
	return nil, errNotInBulk
}

func (r *bulkEntityReader) GetAccount(_ context.Context, id string) ([]byte, error) {
	if r.p.account == nil || id != r.p.accountID {
		return r.miss()
	}
	return r.p.account, nil
}

func (r *bulkEntityReader) SearchProjectContacts(context.Context, string, []byte) ([]byte, error) {
	return r.miss()
}

func (r *bulkEntityReader) SearchAccountContacts(context.Context, string, []byte) ([]byte, error) {
	return r.miss()
}

func (r *bulkEntityReader) SearchProjectOpportunityLinks(_ context.Context, body []byte) ([]byte, error) {
	var req searchProjectOpportunityLinksRequest
	if err := json.Unmarshal(body, &req); err != nil || req.ProjectID != r.p.listed.ID || req.OpportunityID != "" {
		return r.miss()
	}
	resp := searchProjectOpportunityLinksResponse{Total: len(r.p.opportunities)}
	for _, o := range r.p.opportunities {
		resp.Links = append(resp.Links, projectOpportunityLinkDTO{Opportunity: &entityRefDTO{ID: o.id}})
	}
	return json.Marshal(resp)
}

func (r *bulkEntityReader) GetOpportunity(_ context.Context, id string) ([]byte, error) {
	for _, o := range r.p.opportunities {
		if o.id == id {
			return o.raw, nil
		}
	}
	return r.miss()
}

func (r *bulkEntityReader) SearchInvoices(_ context.Context, body []byte) ([]byte, error) {
	var req searchInvoicesRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return r.miss()
	}
	for _, o := range r.p.opportunities {
		if o.id == req.OpportunityID {
			return json.Marshal(map[string]any{"invoices": o.invoices, "total": len(o.invoices), "hasMore": false})
		}
	}
	return r.miss()
}

// errTrialEffect stops a trial run at its first send or write.
var errTrialEffect = errors.New("this project needs a live evaluation")

// trialEffects is the projectUpdater and notifier of a trial run. It holds no
// client, so it cannot send or write anything; it only records that it was
// asked to.
type trialEffects struct{ touched bool }

func (t *trialEffects) UpdateProject(context.Context, string, []byte) ([]byte, error) {
	t.touched = true
	return nil, errTrialEffect
}

func (t *trialEffects) CheckRecordWritable(context.Context, string, []byte) error {
	t.touched = true
	return errTrialEffect
}

func (t *trialEffects) SuspendInSalesforce(context.Context, string) error {
	t.touched = true
	return errTrialEffect
}

func (t *trialEffects) Send(context.Context, notify.Notice) (bool, error) {
	t.touched = true
	return false, errTrialEffect
}

type trialKey struct{}

// isTrial reports whether ctx belongs to a trial run, whose failures are not
// logged: the live path that follows logs what is real.
func isTrial(ctx context.Context) bool { return ctx.Value(trialKey{}) != nil }

// nothingToDo runs the evaluation of project id over the bulk copy and reports
// whether it does nothing at all. Only then is what the selection filter
// counted added to result, the one thing a skipped project leaves behind.
func (d *bulkData) nothingToDo(ctx context.Context, source *csmOnlyDetails, id string, now time.Time, excludedTypes map[string]bool, od *overdueRun, result *Result) bool {
	p := d.byID[id]
	if p == nil {
		return false
	}
	ctx = context.WithValue(ctx, trialKey{}, true)
	var trial Result
	if skipIneligible(p.listed, excludedTypes, &trial) {
		addFiltered(result, trial)
		return true
	}
	reader := &bulkEntityReader{p: p}
	full, r, err := (&csmOnlyDetails{reader: reader, customers: source.customers}).forProject(ctx, p.listed)
	if err != nil {
		return false
	}
	if skipByAccount(full, &trial) {
		addFiltered(result, trial)
		return true
	}
	effects := &trialEffects{}
	trialOverdue := &overdueRun{GraceDays: od.GraceDays, CustomerEmailMaxOverdueDays: od.CustomerEmailMaxOverdueDays}
	acted, err := processProject(ctx, r, effects, effects, now, full, trialOverdue)
	return err == nil && !acted && !effects.touched && !reader.missed
}

// addFiltered adds the selection filter's counters of from to to.
func addFiltered(to *Result, from Result) {
	to.ProjectsFiltered += from.ProjectsFiltered
	to.ProjectsFilteredOverridden += from.ProjectsFilteredOverridden
	to.ProjectsFilteredOverrideUnknown += from.ProjectsFilteredOverrideUnknown
	to.ProjectsFilteredStatus += from.ProjectsFilteredStatus
	to.ProjectsFilteredNoStatus += from.ProjectsFilteredNoStatus
	to.ProjectsFilteredPartner += from.ProjectsFilteredPartner
}

// bulkListing is loadBulk, with any failure logged once and turned into nil:
// the run then lists and reads as it does without bulk reads.
func bulkListing(ctx context.Context, reader BulkReader) *bulkData {
	data, err := loadBulk(ctx, reader)
	if err != nil {
		slog.WarnContext(ctx, "acp: bulk read failed: this run lists and reads one project at a time", "err", err)
		return nil
	}
	return data
}
