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

package handler_test

// The entity-service half of the wire contract with the account closure job
// (operations/csm-scheduled-tasks/internal/acp). The two are separate Go
// modules, so they meet in the job's testdata/contract directory:
//
//   - responses.json is written here, by the real handlers and services over
//     fake repositories. The job's tests decode it and run a whole sweep on it.
//   - requests.json is written by the job's tests: every request that sweep
//     sent. It is replayed here through the same handlers.
//
// After changing a response shape, regenerate responses.json and then
// requests.json:
//
//	ACP_CONTRACT_UPDATE=1 go test ./internal/handler -run ACPJobContract
//	(in operations/csm-scheduled-tasks) ACP_CONTRACT_UPDATE=1 go test ./internal/acp -run Wire
//
// What this does not cover: the SQL that fills the repository types.

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/handler"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/service"
)

const acpContractDir = "../../../operations/csm-scheduled-tasks/internal/acp/testdata/contract/"

func acpUUID(n string) string { return "00000000-0000-4000-8000-0000000000" + n }

type acpAccess struct{ service.AccessService }

func (acpAccess) ResolveScope(context.Context) (service.AccessScope, error) {
	return service.AccessScope{Unrestricted: true}, nil
}

// acpFixture is one fictional project as the repositories would return it.
type acpFixture struct {
	id, name, key, account, end, state string
	contacts                           []repository.ProjectContactRow
}

var acpFixtures = []acpFixture{
	{id: acpUUID("01"), name: "Old Lapsed", key: "OLD", account: "a1", end: "2027-01-10",
		state: `{"based_on_subscription_end_date":{"event_type":"7_days_notice","actionSendEmailNotification":"SUCCESSFUL"}}`},
	{id: acpUUID("02"), name: "Unwarned", key: "UNWARNED", account: "a1", end: "2027-01-20"},
	{id: acpUUID("03"), name: "Lapsed", key: "LAPSED", account: "a2", end: "2027-03-08",
		state: `{"based_on_subscription_end_date":{"event_type":"7_days_notice"},"based_on_compliance":{"event_type":"open"}}`},
	{id: acpUUID("04"), name: "Reminder", key: "REMIND", account: "a1", end: "2027-03-17",
		contacts: []repository.ProjectContactRow{{
			ProjectContactID: "pc1", Email: "bea@customer.example", RegistrationState: "REGISTERED",
			ResolvedUserID: acpStr(acpUUID("71")), ResolvedName: acpStr("Bea Business"), ResolvedEmail: acpStr("bea@customer.example"),
			Roles: []string{"BUSINESS_CONTACT"},
		}}},
	{id: acpUUID("05"), name: "Invoiced", key: "INVOICED", account: "a2", end: "2027-12-31"},
	{id: acpUUID("06"), name: "Renewed", key: "RENEWED", account: "a1", end: "2028-01-01",
		state: `{"based_on_subscription_end_date":{"event_type":"30_days_notice"}}`},
}

func acpStr(s string) *string { return &s }

func acpDate(s string) *time.Time {
	t, err := time.Parse(time.DateOnly, s)
	if err != nil {
		panic(err)
	}
	return &t
}

func acpAccountID(short string) string {
	return acpUUID(map[string]string{"a1": "a1", "a2": "a2"}[short])
}

func acpFixtureByID(id string) acpFixture {
	for _, f := range acpFixtures {
		if f.id == id {
			return f
		}
	}
	panic("unknown project " + id)
}

func (f acpFixture) closure() domain.ProjectClosureFields {
	c := domain.ProjectClosureFields{ClosureState: acpStr("Open"), EndDateClosureState: acpStr("Open"), InvoiceDueDateClosureState: acpStr("Open")}
	if f.state != "" {
		c.SuspensionProcessState = json.RawMessage(f.state)
	}
	return c
}

type acpProjects struct{ repository.ProjectRepository }

func (acpProjects) SearchProjects(_ context.Context, req domain.SearchProjectsRequest, _ repository.SearchScope) ([]domain.Project, int, error) {
	var out []domain.Project
	for _, f := range acpFixtures {
		isPartner := false
		out = append(out, domain.Project{
			ID: f.id, Name: f.name, Key: f.key, SfID: "a0P" + f.key, SubscriptionType: domain.SubscriptionTypeSubscription,
			ProjectClosureFields: f.closure(), StartDate: acpDate("2026-01-01"), EndDate: acpDate(f.end),
			Account: &domain.ProjectSearchAccountRef{ID: acpAccountID(f.account), Name: "Example " + f.account, IsPartner: &isPartner},
		})
	}
	return out, len(out), nil
}

func (acpProjects) GetProjectByID(_ context.Context, id string, _ repository.SearchScope) (domain.ProjectDetailsView, error) {
	f := acpFixtureByID(id)
	isPartner := false
	return domain.ProjectDetailsView{
		ID: f.id, Name: f.name, Key: f.key, SfID: "a0P" + f.key, SubscriptionType: domain.SubscriptionTypeSubscription,
		StartDate: acpDate("2026-01-01"), EndDate: acpDate(f.end), ProjectClosureFields: f.closure(),
		Account: domain.ProjectAccountRef{ID: acpAccountID(f.account), Name: "Example " + f.account, IsPartner: &isPartner},
	}, nil
}

// UpdateProject accepts what the handler and service let through; the values
// themselves are checked in repository (TestACPJobContractPatchValues).
func (acpProjects) UpdateProject(_ context.Context, id string, _ domain.ProjectUpdateRequest, by string) (domain.ProjectUpdateResult, error) {
	return domain.ProjectUpdateResult{ID: id, UpdatedBy: by}, nil
}

type acpAccounts struct{ repository.AccountRepository }

func acpAccountRow(id string) repository.AccountRow {
	n := id[len(id)-2:]
	return repository.AccountRow{
		ID: id, Name: "Example " + n, Number: "ACC" + n, SfID: acpStr("001" + n), LifeCycle: acpStr("Customer"),
		AccountManagerID: acpStr(acpUUID("81")), AccountManagerName: acpStr("Am Person"), AccountManagerEmail: acpStr("am@wso2.com"),
		RenewalAccountManagerID: acpStr(acpUUID("82")), RenewalAccountManagerName: acpStr("Rm Person"), RenewalAccountManagerEmail: acpStr("rm@wso2.com"),
		TechnicalOwnerID: acpStr(acpUUID("83")), TechnicalOwnerName: acpStr("To Person"), TechnicalOwnerEmail: acpStr("to@wso2.com"),
	}
}

func (acpAccounts) SearchAccounts(context.Context, domain.SearchAccountsRequest) ([]repository.AccountRow, int, error) {
	return []repository.AccountRow{acpAccountRow(acpUUID("a1")), acpAccountRow(acpUUID("a2"))}, 2, nil
}

func (acpAccounts) GetAccountByID(_ context.Context, id string) (repository.AccountRow, error) {
	return acpAccountRow(id), nil
}

type acpProjectContacts struct {
	repository.ProjectContactRepository
}

func (acpProjectContacts) SearchProjectContacts(_ context.Context, id string, _ domain.SearchProjectContactsRequest, _ string) ([]repository.ProjectContactRow, int, error) {
	rows := acpFixtureByID(id).contacts
	return rows, len(rows), nil
}

type acpAccountContacts struct {
	repository.AccountContactRepository
}

func (acpAccountContacts) SearchAccountContacts(context.Context, string, domain.SearchAccountContactsRequest, string) ([]repository.AccountContactRow, int, error) {
	primary := true
	return []repository.AccountContactRow{{UserName: "pat@customer.example", IsPrimary: &primary, ResolvedName: acpStr("Pat Primary")}}, 1, nil
}

// acpSalesforce holds one opportunity, linked to the Invoiced project, with
// one unpaid invoice.
type acpSalesforce struct {
	repository.SalesforceReadRepository
}

var acpOpportunity = acpUUID("51")

func (acpSalesforce) SearchProjectOpportunityLinks(_ context.Context, projectID, opportunityID string, _ domain.Pagination) ([]domain.ProjectOpportunityLink, int, error) {
	if projectID != acpUUID("05") && opportunityID != acpOpportunity {
		return []domain.ProjectOpportunityLink{}, 0, nil
	}
	return []domain.ProjectOpportunityLink{{
		ID: acpUUID("61"), SfID: acpStr("a0L1"),
		Project:     &domain.EntityRef{ID: acpUUID("05"), Name: "Invoiced"},
		Opportunity: &domain.EntityRef{ID: acpOpportunity, Name: "Example Opportunity"},
	}}, 1, nil
}

func (acpSalesforce) GetOpportunity(_ context.Context, id string) (domain.Opportunity, error) {
	return domain.Opportunity{ID: id, Name: acpStr("Example Opportunity"), EulaVersion: acpStr("EULA 3.4"),
		EulaVersionDecimal: acpStr("3.4"), Stage: acpStr("50 - Closed Won"), SfID: acpStr("006X")}, nil
}

func (acpSalesforce) SearchInvoices(context.Context, string, domain.Pagination) ([]domain.Invoice, int, error) {
	return []domain.Invoice{{
		ID: acpUUID("91"), Name: acpStr("US00000001"), InvoiceDate: acpStr("2027-01-02"), InvoicedDueDate: acpStr("2027-02-01"),
		Opportunity:    &domain.EntityRef{ID: acpOpportunity, Name: "Example Opportunity"},
		Classification: acpStr("CL"), SfID: acpStr("a0I1"),
	}}, 1, nil
}

type acpReopen struct{}

func (acpReopen) CheckSuspendedProjects(_ context.Context, req domain.ACPReopenCheckRequest) (domain.ACPReopenCheckResponse, error) {
	if req.Cursor == "" {
		return domain.ACPReopenCheckResponse{Checked: 5, Reopened: 1, Finished: 1, SkippedSetByHand: 1, More: true, NextCursor: acpUUID("05"), FailedProjectIDs: []string{}}, nil
	}
	return domain.ACPReopenCheckResponse{Checked: 1, Failed: 1, FailedProjectIDs: []string{acpUUID("06")}}, nil
}

type acpEvents struct {
	got []domain.SalesforceEventRequest
}

func (e *acpEvents) HandleEvent(_ context.Context, req domain.SalesforceEventRequest) error {
	e.got = append(e.got, req)
	return nil
}

// acpRouteSources returns the source of routes.go and of every per-family
// registration file beside it (routes_*.go), where the patterns are written.
func acpRouteSources(t *testing.T) string {
	t.Helper()
	files, err := filepath.Glob("../server/routes*.go")
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		out.Write(src)
		out.WriteByte('\n')
	}
	return out.String()
}

// acpMux serves every operation the job uses, on the patterns internal/server
// registers them under.
func acpMux(t *testing.T, events *acpEvents) *http.ServeMux {
	t.Helper()
	access := acpAccess{}
	projects := handler.NewProjectHandler(service.NewProjectService(acpProjects{}, access))
	update := handler.NewProjectUpdateHandler(service.NewProjectUpdateService(acpProjects{}, nil, access))
	accounts := handler.NewAccountHandler(service.NewAccountService(acpAccounts{}, access))
	sf := acpSalesforce{}
	routes := map[string]http.HandlerFunc{
		"POST /projects/search":                  projects.SearchProjects,
		"GET /projects/{id}":                     projects.GetProject,
		"PATCH /projects/{id}":                   update.UpdateProject,
		"POST /accounts/search":                  accounts.SearchAccounts,
		"GET /accounts/{id}":                     accounts.GetAccount,
		"POST /projects/{id}/contacts/search":    handler.NewProjectContactHandler(service.NewProjectContactService(acpProjectContacts{}, access)).SearchProjectContacts,
		"POST /accounts/{id}/contacts/search":    handler.NewAccountContactHandler(service.NewAccountContactService(acpAccountContacts{}, access)).SearchAccountContacts,
		"POST /project-opportunity-links/search": handler.NewProjectOpportunityLinkHandler(service.NewProjectOpportunityLinkService(sf, access)).SearchProjectOpportunityLinks,
		"GET /opportunities/{id}":                handler.NewOpportunityHandler(service.NewOpportunityService(sf, access)).GetOpportunity,
		"POST /invoices/search":                  handler.NewInvoiceHandler(service.NewInvoiceService(sf, access)).SearchInvoices,
		"POST /salesforce/events":                handler.NewSalesforceEventHandler(events).HandleEvent,
		"POST /acp/reopen-check":                 handler.NewACPReopenCheckHandler(acpReopen{}).Check,
	}
	registered := acpRouteSources(t)
	mux := http.NewServeMux()
	for pattern, h := range routes {
		if !strings.Contains(registered, `mux.HandleFunc("`+pattern+`"`) {
			t.Errorf("internal/server no longer registers %q, which the closure job calls", pattern)
		}
		mux.HandleFunc(pattern, h)
	}
	return mux
}

func acpServe(mux *http.ServeMux, method, path string, body []byte) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(method, path, bytes.NewReader(body)))
	return rec
}

// TestACPJobContractResponses pins what the job is given. Each entry's key is
// the request it answers: "METHOD path" and, for a filtered search, the filter.
func TestACPJobContractResponses(t *testing.T) {
	mux := acpMux(t, &acpEvents{})
	page := `"pagination":{"limit":50,"offset":0}`
	requests := map[string]string{
		"POST /projects/search":                                                  `{` + page + `,"closureStatus":"Open","sortBy":"endDate","sortOrder":"asc"}`,
		"POST /accounts/search":                                                  `{` + page + `,"filters":{"lifeCycle":"Customer"}}`,
		"GET /accounts/" + acpUUID("a1"):                                         "",
		"GET /accounts/" + acpUUID("a2"):                                         "",
		"POST /accounts/" + acpUUID("a2") + "/contacts/search":                   `{` + page + `}`,
		"GET /opportunities/" + acpOpportunity:                                   "",
		"POST /invoices/search opportunityId=":                                   `{` + page + `}`,
		"POST /invoices/search opportunityId=" + acpOpportunity:                  `{` + page + `,"opportunityId":"` + acpOpportunity + `"}`,
		"POST /project-opportunity-links/search opportunityId=" + acpOpportunity: `{` + page + `,"opportunityId":"` + acpOpportunity + `"}`,
		"PATCH /projects/" + acpUUID("01"):                                       `{"suspensionProcessState":{}}`,
		"POST /acp/reopen-check cursor=":                                         `{"limit":5}`,
		"POST /acp/reopen-check cursor=" + acpUUID("05"):                         `{"cursor":"` + acpUUID("05") + `","limit":5}`,
	}
	for _, f := range acpFixtures {
		requests["GET /projects/"+f.id] = ""
		requests["POST /projects/"+f.id+"/contacts/search"] = `{` + page + `}`
		requests["POST /project-opportunity-links/search projectId="+f.id] = `{` + page + `,"projectId":"` + f.id + `"}`
	}

	got := map[string]any{}
	for key, body := range requests {
		method, path, _ := strings.Cut(key, " ")
		path, _, _ = strings.Cut(path, " ")
		rec := acpServe(mux, method, path, []byte(body))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status %d: %s", key, rec.Code, rec.Body)
		}
		var v any
		if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		got[key] = v
	}

	file := acpContractDir + "responses.json"
	if os.Getenv("ACP_CONTRACT_UPDATE") != "" {
		b, err := json.MarshalIndent(got, "", " ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, append(b, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var want map[string]any
	if err := json.Unmarshal(b, &want); err != nil {
		t.Fatal(err)
	}
	for key := range requests {
		if !reflect.DeepEqual(got[key], want[key]) {
			now, _ := json.Marshal(got[key])
			t.Errorf("%s: response differs from the one the closure job is tested against (see this file's header)\nnow: %s", key, now)
		}
	}
	if len(want) != len(got) {
		t.Errorf("responses.json has %d entries, want %d", len(want), len(got))
	}
}

// TestACPJobContractRequests replays every request the job sent through the
// strict decoder, the page limits and the services.
func TestACPJobContractRequests(t *testing.T) {
	b, err := os.ReadFile(acpContractDir + "requests.json")
	if err != nil {
		t.Fatal(err)
	}
	var requests []struct {
		Method, Path string
		Body         json.RawMessage
	}
	if err := json.Unmarshal(b, &requests); err != nil {
		t.Fatal(err)
	}
	events := &acpEvents{}
	mux := acpMux(t, events)
	used := map[string]bool{}
	for i, r := range requests {
		req := httptest.NewRequest(r.Method, r.Path, nil)
		_, pattern := mux.Handler(req)
		if pattern == "" {
			t.Errorf("request %d: %s %s matches no route", i, r.Method, r.Path)
			continue
		}
		used[pattern] = true
		rec := acpServe(mux, r.Method, r.Path, r.Body)
		if rec.Code != http.StatusOK && rec.Code != http.StatusNoContent {
			t.Errorf("request %d: %s %s %s: status %d: %s", i, r.Method, r.Path, r.Body, rec.Code, rec.Body)
		}
	}
	if len(used) != 12 {
		t.Errorf("requests.json exercises %d routes, want all 12: %v", len(used), used)
	}
	for _, e := range events.got {
		if e.EventType != "UPDATED" || e.ReferenceID == "" ||
			(e.Entity != domain.SalesforceEntityProject && e.Entity != domain.SalesforceEntityAccount && e.Entity != domain.SalesforceEntityInvoice) {
			t.Errorf("repair event %+v is not one the ingest handles", e)
		}
	}
}

// The control for the replay: what it relies on to notice drift is refused.
func TestACPJobContractReplayIsStrict(t *testing.T) {
	mux := acpMux(t, &acpEvents{})
	for name, tc := range map[string]struct{ method, path, body string }{
		"unknown field":  {"PATCH", "/projects/" + acpUUID("01"), `{"suspensionState":{}}`},
		"limit over max": {"POST", "/projects/search", `{"pagination":{"limit":51,"offset":0}}`},
		"invoice limit":  {"POST", "/invoices/search", `{"pagination":{"limit":51,"offset":0}}`},
		"empty PATCH":    {"PATCH", "/projects/" + acpUUID("01"), `{}`},
	} {
		if rec := acpServe(mux, tc.method, tc.path, []byte(tc.body)); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", name, rec.Code)
		}
	}
}
