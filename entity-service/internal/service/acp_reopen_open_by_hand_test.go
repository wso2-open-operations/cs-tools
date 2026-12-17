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
// KIND, either express or implied. See the License for the
// specific language governing permissions and limitations
// under the License.

package service

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/events"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/salesentity"
)

// A project set back to Open by hand through the CSM portal's "Edit closure
// state" dialog: the overall closure state is OPEN, but the track ACP
// suspended is still SUSPENDED underneath, because the dialog changes only
// the overall state. Once the customer renews or pays, the reopen finishes
// what the person started: the track goes back to Open, Salesforce too, and
// the "Back to Open state" notice is queued.

// acpInvoiceSetOpenByHandProject is a project ACP suspended on the invoice
// track that a person then set back to Open with the overall closure state
// only.
func acpInvoiceSetOpenByHandProject() *domain.ACPReopenProject {
	p := acpSuspendedProject()
	p.EndDateClosureState = acpStr("OPEN")
	p.InvoiceDueDateClosureState = acpStr("SUSPENDED")
	p.ClosureState = acpStr("OPEN") // set by hand: the invoice track still says SUSPENDED
	p.SuspensionProcessState = json.RawMessage(`{"based_on_subscription_end_date":{"event_type":"open"},` +
		`"based_on_due_invoices":{"event_type":"suspend","suspended_on":"2026-10-20"}}`)
	return p
}

// acpInvoiceSF is Salesforce with one Closed Won opportunity on the project
// and one invoice on it, overdue since 2026-09-01; paidOn sets its paid date
// ("" leaves it unpaid).
func acpInvoiceSF(paidOn string) *acpFakeSF {
	sf := acpRenewedSF()
	sf.project.StartDate = acpStr("2026-01-01") // an invoice due before the start would not count
	sf.linksByProj = []salesentity.LinkedOpportunity{{ID: "L1", OpportunityID: acpStr("006A")}}
	sf.opportunities = map[string]salesentity.Opportunity{"006A": {ID: "006A", StageName: acpStr("50 - Closed Won"),
		EulaVersion: salesentity.OptionalString{Present: true, Value: acpStr("EULA 3.4")}}}
	invoice := salesentity.Invoice{ID: acpStr("INV1"), InvoiceDate: acpStr("2026-08-01"), DueDate: acpStr("2026-09-01")}
	if paidOn != "" {
		invoice.PaidDate = acpStr(paidOn)
	}
	sf.invoices = map[string][]salesentity.Invoice{"006A": {invoice}}
	return sf
}

// The case this was built for: invoice track suspended by ACP, overall state
// set to Open by hand, then the invoice is paid. The invoice track is
// reopened, Salesforce is set to Open and the notice says "invoice paid".
func TestACPReopen_InvoicePaidReopensAProjectSetOpenByHand(t *testing.T) {
	repo := &acpFakeRepo{projects: map[string]*domain.ACPReopenProject{acpTestSfID: acpInvoiceSetOpenByHandProject()}}
	sf := acpInvoiceSF("2026-10-28")
	if err := newACPTestService(repo, sf, &acpFakePublisher{}, nil).HandleEvent(context.Background(), acpProjectEvent(domain.SalesforceEventUpdated)); err != nil {
		t.Fatalf("HandleEvent: %v", err)
	}
	stored := repo.projects[acpTestSfID]
	if acpLabel(stored.InvoiceDueDateClosureState) != "OPEN" || acpLabel(stored.ClosureState) != "OPEN" {
		t.Errorf("project = invoice %s overall %s, want OPEN/OPEN", acpLabel(stored.InvoiceDueDateClosureState), acpLabel(stored.ClosureState))
	}
	if ev, _ := acpSectionEventType(stored.SuspensionProcessState, acpInvoiceSection); ev != acpOpenEventType {
		t.Errorf("invoice section event_type = %q, want %q", ev, acpOpenEventType)
	}
	if !reflect.DeepEqual(sf.statusCalls, []string{acpTestSfID + "=Open"}) {
		t.Errorf("Salesforce status writes = %v, want the project set to Open", sf.statusCalls)
	}
	if len(repo.notices) != 1 || !reflect.DeepEqual(repo.notices[0].Reasons, []string{events.ProjectReactivatedReasonInvoicePaid}) {
		t.Errorf("queued notices = %+v, want one with reason invoice_paid", repo.notices)
	}
}

// The same for the end-date track: set to Open by hand, then renewed.
func TestACPReopen_RenewalReopensAProjectSetOpenByHand(t *testing.T) {
	p := acpSuspendedProject() // end-date track CLOSED by ACP
	p.ClosureState = acpStr("OPEN")
	repo := &acpFakeRepo{projects: map[string]*domain.ACPReopenProject{acpTestSfID: p}}
	sf := acpRenewedSF()
	if err := newACPTestService(repo, sf, &acpFakePublisher{}, nil).HandleEvent(context.Background(), acpProjectEvent(domain.SalesforceEventUpdated)); err != nil {
		t.Fatalf("HandleEvent: %v", err)
	}
	stored := repo.projects[acpTestSfID]
	if acpLabel(stored.EndDateClosureState) != "OPEN" || acpLabel(stored.ClosureState) != "OPEN" {
		t.Errorf("project = end %s overall %s, want OPEN/OPEN", acpLabel(stored.EndDateClosureState), acpLabel(stored.ClosureState))
	}
	if !reflect.DeepEqual(sf.statusCalls, []string{acpTestSfID + "=Open"}) || len(repo.notices) != 1 {
		t.Errorf("status=%v notices=%d, want Salesforce Open and one notice", sf.statusCalls, len(repo.notices))
	}
}

// Set to Open by hand but not paid yet: the rules say the invoice track stays
// suspended, so nothing is written and the person's Open is kept.
func TestACPReopen_SetOpenByHandButUnpaidStaysAsItIs(t *testing.T) {
	repo := &acpFakeRepo{projects: map[string]*domain.ACPReopenProject{acpTestSfID: acpInvoiceSetOpenByHandProject()}}
	sf := acpInvoiceSF("") // still unpaid, past its suspend date
	if err := newACPTestService(repo, sf, &acpFakePublisher{}, nil).HandleEvent(context.Background(), acpProjectEvent(domain.SalesforceEventUpdated)); err != nil {
		t.Fatal(err)
	}
	stored := repo.projects[acpTestSfID]
	if repo.reopens != 0 || len(sf.statusCalls) != 0 || len(repo.notices) != 0 {
		t.Errorf("reopens=%d status=%v notices=%d, want nothing written", repo.reopens, sf.statusCalls, len(repo.notices))
	}
	if acpLabel(stored.ClosureState) != "OPEN" || acpLabel(stored.InvoiceDueDateClosureState) != "SUSPENDED" {
		t.Errorf("project = overall %s invoice %s, want the person's OPEN over SUSPENDED kept",
			acpLabel(stored.ClosureState), acpLabel(stored.InvoiceDueDateClosureState))
	}
}

// Both tracks suspended, set to Open by hand, and only the end date renewed:
// reopening that one track would make the transaction store Suspended over
// the person's Open, so the project is left as it is until both are clear.
func TestACPReopen_SetOpenByHandWaitsForEveryTrack(t *testing.T) {
	p := acpInvoiceSetOpenByHandProject()
	p.EndDateClosureState = acpStr("CLOSED")
	p.SuspensionProcessState = json.RawMessage(`{"based_on_subscription_end_date":{"event_type":"suspend"},` +
		`"based_on_due_invoices":{"event_type":"suspend"}}`)
	repo := &acpFakeRepo{projects: map[string]*domain.ACPReopenProject{acpTestSfID: p}}
	sf := acpInvoiceSF("") // renewed (end date 2027), invoice still unpaid
	if err := newACPTestService(repo, sf, &acpFakePublisher{}, nil).HandleEvent(context.Background(), acpProjectEvent(domain.SalesforceEventUpdated)); err != nil {
		t.Fatal(err)
	}
	stored := repo.projects[acpTestSfID]
	if repo.reopens != 0 || len(sf.statusCalls) != 0 || len(repo.notices) != 0 {
		t.Errorf("reopens=%d status=%v notices=%d, want nothing written", repo.reopens, sf.statusCalls, len(repo.notices))
	}
	if acpLabel(stored.ClosureState) != "OPEN" || acpLabel(stored.EndDateClosureState) != "CLOSED" {
		t.Errorf("project = overall %s end %s, want OPEN / CLOSED kept", acpLabel(stored.ClosureState), acpLabel(stored.EndDateClosureState))
	}
}

// Read as set to Open by hand, then set to Restricted by a person while the
// check was reading Salesforce: the re-check under the row lock stops it.
func TestACPReopen_SetOpenByHandThenHeldUnderTheLockIsNotReopened(t *testing.T) {
	repo := &acpFakeRepo{projects: map[string]*domain.ACPReopenProject{acpTestSfID: acpInvoiceSetOpenByHandProject()}}
	held := acpInvoiceSetOpenByHandProject()
	held.ClosureState = acpStr("RESTRICTED")
	repo.underLock = held
	sf := acpInvoiceSF("2026-10-28")
	if err := newACPTestService(repo, sf, &acpFakePublisher{}, nil).HandleEvent(context.Background(), acpProjectEvent(domain.SalesforceEventUpdated)); err != nil {
		t.Fatal(err)
	}
	if len(sf.statusCalls) != 0 || len(repo.notices) != 0 ||
		acpLabel(repo.projects[acpTestSfID].InvoiceDueDateClosureState) != "SUSPENDED" {
		t.Errorf("status=%v notices=%d invoice=%s, want nothing written", sf.statusCalls, len(repo.notices),
			acpLabel(repo.projects[acpTestSfID].InvoiceDueDateClosureState))
	}
}

// Read as set to Open by hand, then set to Suspended by a person while the
// check was reading Salesforce. Under the lock the project now looks like
// ACP's own suspension (Suspended over a suspended track), so only the
// changed overall closure state shows the edit: nothing is written.
func TestACPReopen_ClosureStateChangedUnderTheLockIsNotReopened(t *testing.T) {
	repo := &acpFakeRepo{projects: map[string]*domain.ACPReopenProject{acpTestSfID: acpInvoiceSetOpenByHandProject()}}
	suspended := acpInvoiceSetOpenByHandProject()
	suspended.ClosureState = acpStr("SUSPENDED")
	repo.underLock = suspended
	sf := acpInvoiceSF("2026-10-28")
	if err := newACPTestService(repo, sf, &acpFakePublisher{}, nil).HandleEvent(context.Background(), acpProjectEvent(domain.SalesforceEventUpdated)); err != nil {
		t.Fatal(err)
	}
	if len(sf.statusCalls) != 0 || len(repo.notices) != 0 ||
		acpLabel(repo.projects[acpTestSfID].InvoiceDueDateClosureState) != "SUSPENDED" {
		t.Errorf("status=%v notices=%d invoice=%s, want nothing written", sf.statusCalls, len(repo.notices),
			acpLabel(repo.projects[acpTestSfID].InvoiceDueDateClosureState))
	}
}

// The daily check reopens a paid project set to Open by hand and counts it
// as reopened, not as skipped.
func TestACPReopenCheck_ReopensAProjectSetOpenByHand(t *testing.T) {
	repo := &acpFakeRepo{projects: map[string]*domain.ACPReopenProject{acpTestSfID: acpInvoiceSetOpenByHandProject()}}
	sf := acpInvoiceSF("2026-10-28")
	resp, err := newACPChecker(repo, sf, nil).CheckSuspendedProjects(context.Background(), domain.ACPReopenCheckRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Reopened != 1 || resp.SkippedSetByHand != 0 || len(sf.statusCalls) != 1 {
		t.Errorf("response = %+v status=%v, want one reopened and Salesforce set to Open", resp, sf.statusCalls)
	}
}

func TestACPSetByHandBlocks(t *testing.T) {
	invoiceOnly := acpTracks{invoice: true}
	tests := []struct {
		name                  string
		overall, end, invoice string
		reopen                acpTracks
		want                  bool
	}{
		{"not set by hand", "SUSPENDED", "OPEN", "SUSPENDED", invoiceOnly, false},
		{"set to Open, reopen leaves it Open", "OPEN", "OPEN", "SUSPENDED", invoiceOnly, false},
		{"set to Open, another track still suspended", "OPEN", "CLOSED", "SUSPENDED", invoiceOnly, true},
		{"set to Restricted", "RESTRICTED", "OPEN", "SUSPENDED", invoiceOnly, true},
		{"set to Suspended over an Open project", "SUSPENDED", "OPEN", "OPEN", acpTracks{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := domain.ACPReopenProject{ClosureState: acpStr(tt.overall), EndDateClosureState: acpStr(tt.end),
				InvoiceDueDateClosureState: acpStr(tt.invoice)}
			if got := acpSetByHandBlocks(p, tt.reopen); got != tt.want {
				t.Errorf("acpSetByHandBlocks = %v, want %v", got, tt.want)
			}
		})
	}
}
