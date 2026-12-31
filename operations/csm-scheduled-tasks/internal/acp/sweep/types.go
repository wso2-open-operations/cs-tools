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
	"context"
	"encoding/json"
	"time"

	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/acp/notify"
)

// project is the subset of csm-integration-service's Project shape this
// component reads. closureState, endDate, and account are undocumented in
// csm-integration-service's openapi.yaml but confirmed present in the real
// response via direct Postman testing against staging — this holds for both
// GetProject and SearchProjects's response items: entity-service added a
// nested account {id, name} reference to both (SearchProjects's item shape
// gained it via ProjectView.Account, confirmed against entity-service's own
// domain type and re-verified live via Postman). Account is nil only when a
// project genuinely has no linked account. Always go through accountID(),
// never read Account directly, so callers don't need to duplicate the nil
// check.
type project struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// ProjectKey is the short project identifier (e.g. "APPSUB") used in
	// notice bodies, alongside Name. Tagged "key", not "projectKey" —
	// csm-integration-service's own openapi.yaml documents this field as
	// "projectKey", but the live response actually names it "key"
	// (confirmed directly via Postman against the dedicated test project;
	// "projectKey" silently produced an always-empty ProjectKey until this
	// was caught). Trust the wire over the spec if they disagree again.
	ProjectKey string             `json:"key"`
	Account    *projectAccountRef `json:"account"`
	// SfID is the project's Salesforce record ID (e.g. "a0d000000000001AAA"),
	// confirmed present on a real GetProject response. Used to render the
	// internal notice's "Project Name" field as a hyperlink to
	// https://wso2.my.salesforce.com/{SfID} — Salesforce's generic
	// record-redirect URL, which resolves to the record regardless of
	// object type — confirmed against a real reference email
	// (local-docs/actual_0_days_invoice_email.html), where every internal
	// notice's Project Name value links exactly that way. Nullable: a
	// project genuinely without a synced Salesforce record has no value
	// here, and the notice then falls back to plain (unlinked) text.
	SfID *string `json:"sfId"`
	// SubscriptionType is the project's type, a lowercase snake_case value
	// (entity-service's SubscriptionType enum); see DefaultExcludedProjectTypes.
	// Nil when the response has none.
	SubscriptionType *string `json:"subscriptionType"`
	// SuspensionProcessOverridden is the CSM project record's "suspension
	// process overridden" flag: true means the project is never evaluated.
	// entity-service returns it on every project read (default false); nil
	// means the response had none (an entity-service that predates it), which
	// is skipped, not evaluated: see skipIneligible.
	SuspensionProcessOverridden *bool `json:"suspensionProcessOverridden"`
	// accountStatus and accountStatusRead are set by the Salesforce details
	// source only (CSM's project read has no account status): the account's
	// status as Salesforce gave it, and that it was read at all. The status
	// filter applies only when it was read.
	accountStatus     *string
	accountStatusRead bool
	// StartDate is nil only when genuinely absent on the wire — mirrors
	// EndDate's existing nullable-pointer convention.
	StartDate *time.Time `json:"startDate"`
	EndDate   *time.Time `json:"endDate"`
	// ClosureState is the derived roll-up over EndDateClosureState,
	// InvoiceDueDateClosureState, and ComplianceViolationClosureState — not
	// settable directly, and not what suspend()'s idempotency guard checks
	// (see EndDateClosureState's doc comment).
	ClosureState *string `json:"closureState"`
	// EndDateClosureState is the specific per-dimension state this
	// component's suspend() writes ("Closed", legacy's end-date suspension
	// value) and later reads back to decide whether suspend already happened.
	// Projects suspended by earlier builds hold "Suspended" instead, so
	// suspend()'s guard treats any non-"Open" value as already handled, not
	// one exact value.
	EndDateClosureState *string `json:"endDateClosureState"`
	// InvoiceDueDateClosureState is the invoice cascade's own per-dimension
	// state, mirroring EndDateClosureState exactly but for the invoice
	// closure reason — suspendInvoice() writes/reads this, never
	// EndDateClosureState.
	InvoiceDueDateClosureState *string         `json:"invoiceDueDateClosureState"`
	SuspensionProcessState     json.RawMessage `json:"suspensionProcessState"`
}

// projectAccountRef is the nested account reference on both GetProject's and
// SearchProjects's response shapes. id and name are used (name for the
// notice subject line); the upstream shape carries more (activationDate,
// tier, region, ...) that this component doesn't need — except IsPartner
// (Phase 2), confirmed present here via direct Postman testing. Nullable:
// absent on any account this field predates, per the same "the legacy system can
// omit any of these" convention Opportunity/Invoice document explicitly.
// hasPrimaryPartner is deliberately NOT here — confirmed via Postman that
// it's only present on GetAccount's full response, not this shortened
// summary, so resolving it needs a separate GetAccount call (see
// resolveHasPrimaryPartner).
type projectAccountRef struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	IsPartner *bool  `json:"isPartner"`
}

// accountID returns the project's account ID, or "" if the project
// genuinely has no linked account.
func (p project) accountID() string {
	if p.Account == nil {
		return ""
	}
	return p.Account.ID
}

// searchProjectsResponse mirrors csm-integration-service's ProjectSearchResponse.
type searchProjectsResponse struct {
	Projects []project `json:"projects"`
	Total    int       `json:"total"`
	Limit    int       `json:"limit"`
	Offset   int       `json:"offset"`
	HasMore  bool      `json:"hasMore"`
}

type projectContactDTO struct {
	Name  string   `json:"name"`
	Email string   `json:"email"`
	Roles []string `json:"roles"`
}

type projectContactSearchResponse struct {
	Contacts []projectContactDTO `json:"contacts"`
	Total    int                 `json:"total"`
}

type accountContactDTO struct {
	Name      string `json:"name"`
	Email     string `json:"email"`
	IsPrimary bool   `json:"isPrimary"`
}

type accountContactSearchResponse struct {
	Contacts []accountContactDTO `json:"contacts"`
	Total    int                 `json:"total"`
}

// searchContactsRequest is the body for both contacts searches
// (/projects/{id}/contacts/search and /accounts/{id}/contacts/search).
type searchContactsRequest struct {
	Pagination pagination `json:"pagination"`
}

// personRefDTO mirrors entity-service's PersonRef shape as it appears
// embedded on an Account (technicalOwner/accountManager/
// renewalAccountManager). Email is nullable — confirmed present but
// genuinely absent for some real accounts.
type personRefDTO struct {
	ID    string  `json:"id"`
	Name  string  `json:"name"`
	Email *string `json:"email"`
}

// accountDTO is the subset of GetAccount's response this component reads.
// TechnicalOwner and RenewalAccountManager are confirmed present on the real
// response (verified directly against the live API) alongside
// AccountManager; all three now feed the notice-content redesign's
// Recipients (see sweep.go's resolveAccountContacts). HasPrimaryPartner
// (Phase 2) is confirmed present here via direct Postman testing — nullable,
// per the same absent-field convention as IsPartner above.
type accountDTO struct {
	AccountManager        *personRefDTO `json:"accountManager"`
	TechnicalOwner        *personRefDTO `json:"technicalOwner"`
	RenewalAccountManager *personRefDTO `json:"renewalAccountManager"`
	HasPrimaryPartner     *bool         `json:"hasPrimaryPartner"`
}

// entityRefDTO mirrors csm-integration-service's EntityRef shape — a
// minimal {id, name} reference to another entity, used on Opportunity
// (account), Invoice (opportunity), and ProjectOpportunityLink (project,
// opportunity).
type entityRefDTO struct {
	ID   string  `json:"id"`
	Name *string `json:"name"`
}

// opportunityDTO mirrors csm-integration-service's Opportunity schema.
// Sourced from the legacy system's Salesforce-sync data; every field but ID is
// nullable — confirmed via real search results that EulaVersion (the text
// field) is null even on normal, active opportunities where
// EulaVersionDecimal is populated fine. EulaVersion is still what the
// legacy eligibility check (non-null, not "Customer contract") reads —
// EulaVersionDecimal is what DecideInvoice's actual math needs.
type opportunityDTO struct {
	ID                 string        `json:"id"`
	Name               *string       `json:"name"`
	Account            *entityRefDTO `json:"account"`
	EulaVersion        *string       `json:"eulaVersion"`
	EulaVersionDecimal *string       `json:"eulaVersionDecimal"`
	Stage              *string       `json:"stage"`
}

type searchOpportunitiesResponse struct {
	Opportunities []opportunityDTO `json:"opportunities"`
	Total         int              `json:"total"`
	Limit         int              `json:"limit"`
	Offset        int              `json:"offset"`
	HasMore       bool             `json:"hasMore"`
}

// invoiceDTO mirrors csm-integration-service's Invoice schema. Every field
// but ID is nullable. InvoicedDueDate/InvoiceDate are date-only strings
// ("2026-09-01"), not full timestamps like project.StartDate/EndDate —
// parse with parseInvoiceDate, not time.Parse(time.RFC3339, ...).
type invoiceDTO struct {
	ID               string        `json:"id"`
	Name             *string       `json:"name"`
	InvoicedAmount   *string       `json:"invoicedAmount"`
	InvoiceDate      *string       `json:"invoiceDate"`
	InvoicedPaidDate *string       `json:"invoicedPaidDate"`
	InvoicedDueDate  *string       `json:"invoicedDueDate"`
	Opportunity      *entityRefDTO `json:"opportunity"`
	Classification   *string       `json:"classification"`
	SfID             *string       `json:"sfId"`
}

type searchInvoicesResponse struct {
	Invoices []invoiceDTO `json:"invoices"`
	Total    int          `json:"total"`
	Limit    int          `json:"limit"`
	Offset   int          `json:"offset"`
	HasMore  bool         `json:"hasMore"`
}

// projectOpportunityLinkDTO mirrors csm-integration-service's
// ProjectOpportunityLink schema — one row per project/opportunity pair, a
// project can link to more than one opportunity.
type projectOpportunityLinkDTO struct {
	ID          string        `json:"id"`
	Project     *entityRefDTO `json:"project"`
	Opportunity *entityRefDTO `json:"opportunity"`
}

type searchProjectOpportunityLinksResponse struct {
	Links   []projectOpportunityLinkDTO `json:"links"`
	Total   int                         `json:"total"`
	Limit   int                         `json:"limit"`
	Offset  int                         `json:"offset"`
	HasMore bool                        `json:"hasMore"`
}

// entityReader is the minimal read surface processProject needs. Satisfied
// directly by *entity.Client — reads are never dry-run-gated.
type entityReader interface {
	SearchAccountContacts(ctx context.Context, accountID string, body []byte) ([]byte, error)
	SearchProjectContacts(ctx context.Context, projectID string, body []byte) ([]byte, error)
	GetAccount(ctx context.Context, id string) ([]byte, error)
	// SearchProjectOpportunityLinks/SearchInvoices/GetOpportunity back
	// resolveDueInvoice (Phase 2's invoice-based closure).
	SearchProjectOpportunityLinks(ctx context.Context, body []byte) ([]byte, error)
	SearchInvoices(ctx context.Context, body []byte) ([]byte, error)
	GetOpportunity(ctx context.Context, id string) ([]byte, error)
}

// sweepReader is everything Run needs: entityReader plus SearchProjects and
// GetProject, the two extra read methods the outer loop uses that
// processProject doesn't. GetProject backs the ACP_TEST_PROJECT_ID scoped-run
// path — fetching one project directly instead of paginating the broad
// search. Satisfied directly by *entity.Client.
type sweepReader interface {
	entityReader
	SearchProjects(ctx context.Context, body []byte) ([]byte, error)
	GetProject(ctx context.Context, id string) ([]byte, error)
}

// pagination mirrors entity-service's Pagination shape.
type pagination struct {
	Limit  int `json:"limit"`
	Offset int `json:"offset"`
}

// searchProjectsRequest mirrors the fields of entity-service's
// SearchProjectsRequest this component uses. closureStatus/sortBy/sortOrder
// are top-level fields (confirmed directly against
// entity-service/internal/domain/entity.go's SearchProjectsRequest), not
// nested under a filters key. searchQuery is omitted entirely rather than
// sent as "" — an explicit empty searchQuery causes a 400 (confirmed quirk).
type searchProjectsRequest struct {
	Pagination    pagination `json:"pagination"`
	ClosureStatus string     `json:"closureStatus"`
	SortBy        string     `json:"sortBy"`
	SortOrder     string     `json:"sortOrder"`
}

// searchProjectOpportunityLinksRequest mirrors the fields of
// csm-integration-service's SearchProjectOpportunityLinksRequest this
// component uses — used by fetchAllProjectOpportunityLinks to page through
// every link for a project rather than reading only the first page.
type searchProjectOpportunityLinksRequest struct {
	Pagination pagination `json:"pagination"`
	ProjectID  string     `json:"projectId"`
	// OpportunityID restricts to the links of one opportunity (screening).
	OpportunityID string `json:"opportunityId,omitempty"`
	// HasUnpaidInvoice restricts to links whose opportunity has an unpaid
	// invoice (lean reads). Never sent when false: an entity-service without
	// the filter refuses the field.
	HasUnpaidInvoice bool `json:"hasUnpaidInvoice,omitempty"`
}

// searchInvoicesRequest mirrors the fields of csm-integration-service's
// SearchInvoicesRequest this component uses — used by
// fetchAllInvoicesForOpportunity to page through every invoice for an
// opportunity rather than reading only the first page.
type searchInvoicesRequest struct {
	Pagination    pagination `json:"pagination"`
	OpportunityID string     `json:"opportunityId"`
	// Unpaid restricts to invoices with no paid date (lean reads). Never sent
	// when false, as HasUnpaidInvoice.
	Unpaid bool `json:"unpaid,omitempty"`
}

// Result summarizes one full Run: how many projects were evaluated, how
// many were skipped via ACP_EXCLUDED_PROJECT_IDS, and any per-project failures
// encountered along the way. A non-empty Failures list is a "soft"
// outcome — Run's own error return is reserved for a fatal page-fetch
// failure that prevented the sweep from completing at all.
type Result struct {
	ProjectsEvaluated int
	ProjectsExcluded  int
	// ProjectsActed counts projects with at least one notice sent or
	// recorded, or a suspension attempted (what ACP_DAILY_LIMIT caps).
	ProjectsActed int
	// ProjectsFiltered counts projects read but not decided because the
	// selection filter excludes them (see DefaultExcludedProjectTypes). They
	// are included in ProjectsEvaluated, which counts every project read.
	ProjectsFiltered int
	// ProjectsFilteredOverridden counts projects whose suspension process is
	// overridden, ProjectsFilteredOverrideUnknown those whose read carried no
	// such flag (skipped, fail closed). Both are decided from the project
	// read, and are included in ProjectsEvaluated.
	ProjectsFilteredOverridden, ProjectsFilteredOverrideUnknown int
	// ProjectsFilteredStatus counts projects whose account status is not
	// "Customer", ProjectsFilteredNoStatus those whose account has no status
	// (skipped too: the legacy selection required Customer), and
	// ProjectsFilteredPartner those whose account is itself a partner. All
	// are decided after the details are read, and are included in
	// ProjectsEvaluated.
	ProjectsFilteredStatus, ProjectsFilteredNoStatus, ProjectsFilteredPartner int
	// ProjectsScreenedOut counts listed projects skipped by screening before
	// any re-read or Salesforce call; ScreenCandidates counts the others by
	// reason (zero values when screening did not run).
	ProjectsScreenedOut int
	ScreenCandidates    map[string]int
	// NotEvaluatedByLimit counts listed projects left unevaluated because
	// the limit was reached.
	NotEvaluatedByLimit int
	// ProjectsOverdueWarned counts the internal overdue warnings sent for
	// projects found past their end date with no 7-day notice recorded (see
	// gateOverdueSuspension). Such a project is not suspended in that run.
	ProjectsOverdueWarned int
	// ProjectsOverdueWarningUndelivered counts overdue warnings that reached
	// nobody (no usable internal recipient, or a notifier that only logs):
	// nothing is recorded for them, so they are tried again next run and the
	// project is not suspended meanwhile.
	ProjectsOverdueWarningUndelivered int
	// ProjectsCustomerEmailSkippedOld counts suspensions made without the
	// customer notice because the end date was too far back (see
	// applyCustomerEmailAgeLimit).
	ProjectsCustomerEmailSkippedOld int
	Failures                        []ProjectFailure
	// Skipped are projects whose own record is unusable (dataError): logged
	// and left for someone to fix, without failing the run.
	Skipped []ProjectFailure
}

// ProjectFailure records a single project's processProject failure, or why
// it was skipped.
type ProjectFailure struct {
	ProjectID string
	Err       error
}

// projectUpdater is the minimal write surface processProject needs:
// UpdateProject writes the CSM project by its CSM id, CheckRecordWritable
// writes its suspensionProcessState back unchanged before a notice is sent
// (see probeRecordWrite), and SuspendInSalesforce sets the Salesforce
// project's State__c to Suspended by its Salesforce id.
// Satisfied by *Writer for real writes; DryRunProjectUpdater (writes
// nothing) is injected instead when ACP_DRY_RUN is set — processProject itself
// never branches on a dry-run flag.
type projectUpdater interface {
	UpdateProject(ctx context.Context, id string, body []byte) ([]byte, error)
	CheckRecordWritable(ctx context.Context, id string, state []byte) error
	SuspendInSalesforce(ctx context.Context, sfID string) error
}

// notifier is the minimal send surface processProject needs. Satisfied by
// *notify.LoggingNotifier and *notify.EmailNotifier. Send reports, per
// call, whether that specific notice was actually delivered — not a
// blanket "this notifier type sends for real" signal. recordNoticeSent
// uses this per-call result to avoid claiming a notification succeeded
// when this particular one didn't (e.g. a customer notice silently
// filtered out by EmailNotifier's WSO2-only staging safeguard).
type notifier interface {
	Send(ctx context.Context, n notify.Notice) (delivered bool, err error)
}
