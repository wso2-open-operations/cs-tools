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
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/acp/closure"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/acp/notify"
)

// invoiceLinkedReader builds a mockEntityReader wired to resolve a single
// due invoice: one linked opportunity (eligible, EULA 3.4 — no grace
// period, so dueDate is the anchor as-is), one eligible invoice on it,
// firing the terminal window as of `now`. The invoice fell due the day
// before `now`: a project is suspended the day after its due date, the
// due date itself still being the 7-day reminder.
func invoiceLinkedReader(t *testing.T, now time.Time) *mockEntityReader {
	t.Helper()
	dueDate := now.AddDate(0, 0, -1).Format("2006-01-02")
	return &mockEntityReader{
		searchProjectOpportunityLinksFn: func(ctx context.Context, body []byte) ([]byte, error) {
			return oppLinksResponse("p1", "opp1"), nil
		},
		getOpportunityFn: func(ctx context.Context, id string) ([]byte, error) {
			return []byte(`{"id":"opp1","name":"Opp One","stage":"50 - Closed Won","eulaVersion":"EULA 3.4","eulaVersionDecimal":"3.4"}`), nil
		},
		searchInvoicesFn: func(ctx context.Context, body []byte) ([]byte, error) {
			return []byte(`{"invoices":[{
				"id":"inv1","invoiceDate":"2026-01-01","invoicedDueDate":"` + dueDate + `",
				"opportunity":{"id":"opp1","name":"Opp One"}
			}]}`), nil
		},
		getAccountFn: func(ctx context.Context, id string) ([]byte, error) {
			return []byte(`{"hasPrimaryPartner":false}`), nil
		},
	}
}

func TestProcessProject_InvoiceCascade_FiresNotifyAndSuspendOnDueDate(t *testing.T) {
	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	reader := invoiceLinkedReader(t, now)
	updater := &mockProjectUpdater{}
	ntf := &mockNotifier{sendFn: func(ctx context.Context, n notify.Notice) (bool, error) { return true, nil }}

	proj := project{
		ID:      "p1",
		Name:    "Test Project",
		Account: &projectAccountRef{ID: "a1"},
		// No EndDate: this test isolates the invoice cascade from the
		// subscription one entirely.
	}

	_, err := processProject(context.Background(), reader, updater, ntf, now, proj, nil)
	if err != nil {
		t.Fatalf("processProject() error = %v, want nil", err)
	}

	if len(ntf.sent) == 0 {
		t.Fatal("ntf.sent is empty, want at least the internal invoice notice")
	}
	found := false
	for _, n := range ntf.sent {
		if n.Subject == "[ACP] Project Suspension Notice of Test Project" {
			found = true
		}
	}
	if !found {
		t.Errorf("no invoice-cascade internal notice found among sent notices: %+v", ntf.sent)
	}

	// Both the notify-record write and the suspend write should have
	// happened, touching invoiceDueDateClosureState / based_on_due_invoices
	// — never endDateClosureState / based_on_subscription_end_date, since
	// this project has no EndDate at all.
	var sawInvoiceSuspend, sawInvoiceRecord bool
	for _, c := range updater.calls {
		var body map[string]json.RawMessage
		if err := json.Unmarshal(c.body, &body); err != nil {
			t.Fatalf("parse update body: %v", err)
		}
		if _, ok := body["invoiceDueDateClosureState"]; ok {
			sawInvoiceSuspend = true
		}
		if raw, ok := body["suspensionProcessState"]; ok {
			var state struct {
				BasedOnDueInvoices struct {
					EventType string `json:"event_type"`
				} `json:"based_on_due_invoices"`
			}
			json.Unmarshal(raw, &state)
			if state.BasedOnDueInvoices.EventType == "suspend" {
				sawInvoiceRecord = true
			}
		}
	}
	if !sawInvoiceSuspend {
		t.Errorf("no update call wrote invoiceDueDateClosureState; calls: %+v", updater.calls)
	}
	if !sawInvoiceRecord {
		t.Errorf("no update call recorded based_on_due_invoices.event_type = suspend; calls: %+v", updater.calls)
	}
}

// TestProcessProject_InvoiceCascade_IsPartnerWithoutPrimaryPartnerDisablesCascade
// covers legacy's actual precedence (ACPMainProcess.js's
// calculateEventTypeFromDate): hasPrimaryPartner is checked first,
// unconditionally; isPartner only disables the cascade when
// hasPrimaryPartner is false. So isPartner=true alone must NOT skip
// fetching invoice/account data up front — legacy fetches due invoices
// unconditionally too — it only means the cascade doesn't fire once both
// facts are known.
func TestProcessProject_InvoiceCascade_IsPartnerWithoutPrimaryPartnerDisablesCascade(t *testing.T) {
	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	reader := invoiceLinkedReader(t, now) // getAccountFn defaults to hasPrimaryPartner:false
	updater := &mockProjectUpdater{}
	ntf := &mockNotifier{}

	isPartner := true
	proj := project{
		ID:      "p1",
		Name:    "Test Project",
		Account: &projectAccountRef{ID: "a1", IsPartner: &isPartner},
	}

	_, err := processProject(context.Background(), reader, updater, ntf, now, proj, nil)
	if err != nil {
		t.Fatalf("processProject() error = %v, want nil", err)
	}
	if len(ntf.sent) != 0 {
		t.Errorf("ntf.sent = %d, want 0 — isPartner=true with hasPrimaryPartner=false must not fire", len(ntf.sent))
	}
	if len(updater.calls) != 0 {
		t.Errorf("updater.calls = %d, want 0", len(updater.calls))
	}
}

// TestProcessProject_InvoiceCascade_HasPrimaryPartnerOverridesIsPartner is
// the regression test for a real bug: a prior version of buildInvoiceCascade
// gated on isPartner alone, before hasPrimaryPartner was ever fetched — so a
// project whose account had BOTH isPartner=true and hasPrimaryPartner=true
// (a real, legal combination per legacy) had its invoice cascade disabled
// entirely, when legacy's calculateEventTypeFromDate would still fire it via
// the grace-period (parterLed) path. hasPrimaryPartner must be checked
// first, unconditionally, before isPartner is ever consulted.
func TestProcessProject_InvoiceCascade_HasPrimaryPartnerOverridesIsPartner(t *testing.T) {
	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	reader := invoiceLinkedReader(t, now)
	reader.getAccountFn = func(ctx context.Context, id string) ([]byte, error) {
		return []byte(`{"hasPrimaryPartner":true}`), nil
	}
	updater := &mockProjectUpdater{}
	ntf := &mockNotifier{sendFn: func(ctx context.Context, n notify.Notice) (bool, error) { return true, nil }}

	isPartner := true
	proj := project{
		ID:      "p1",
		Name:    "Test Project",
		Account: &projectAccountRef{ID: "a1", IsPartner: &isPartner},
	}

	_, err := processProject(context.Background(), reader, updater, ntf, now, proj, nil)
	if err != nil {
		t.Fatalf("processProject() error = %v, want nil", err)
	}
	if len(ntf.sent) == 0 {
		t.Fatal("ntf.sent is empty, want the invoice cascade to fire — hasPrimaryPartner=true must override isPartner=true")
	}
}

func TestProcessProject_InvoiceCascade_NoDueInvoiceIsNoOp(t *testing.T) {
	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	reader := &mockEntityReader{} // default: no links, no due invoice
	updater := &mockProjectUpdater{}
	ntf := &mockNotifier{}

	proj := project{ID: "p1", Name: "Test Project", Account: &projectAccountRef{ID: "a1"}}

	_, err := processProject(context.Background(), reader, updater, ntf, now, proj, nil)
	if err != nil {
		t.Fatalf("processProject() error = %v, want nil", err)
	}
	if len(ntf.sent) != 0 {
		t.Errorf("ntf.sent = %d, want 0", len(ntf.sent))
	}
	if len(updater.calls) != 0 {
		t.Errorf("updater.calls = %d, want 0", len(updater.calls))
	}
}

func TestProcessProject_InvoiceCascade_SkipsNotifyWhenAlreadyClosedForAnyReason(t *testing.T) {
	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	reader := invoiceLinkedReader(t, now)
	updater := &mockProjectUpdater{}
	ntf := &mockNotifier{}

	closureState := "Suspended" // already closed, e.g. by the subscription cascade
	proj := project{
		ID:           "p1",
		Name:         "Test Project",
		Account:      &projectAccountRef{ID: "a1"},
		ClosureState: &closureState,
	}

	_, err := processProject(context.Background(), reader, updater, ntf, now, proj, nil)
	if err != nil {
		t.Fatalf("processProject() error = %v, want nil", err)
	}
	if len(ntf.sent) != 0 {
		t.Errorf("ntf.sent = %d, want 0 — already closed for another reason, must not notify", len(ntf.sent))
	}

	// The window still advances (recorded IGNORED), same contract as the
	// subscription cascade's equivalent test.
	var sawIgnored bool
	for _, c := range updater.calls {
		var body struct {
			SuspensionProcessState struct {
				BasedOnDueInvoices struct {
					ActionSendEmailNotification string `json:"actionSendEmailNotification"`
				} `json:"based_on_due_invoices"`
			} `json:"suspensionProcessState"`
		}
		json.Unmarshal(c.body, &body)
		if body.SuspensionProcessState.BasedOnDueInvoices.ActionSendEmailNotification == "IGNORED" {
			sawIgnored = true
		}
	}
	if !sawIgnored {
		t.Errorf("no update call recorded actionSendEmailNotification = IGNORED; calls: %+v", updater.calls)
	}
}

func TestProcessProject_InvoiceCascade_HasPrimaryPartnerForcesGracePeriod(t *testing.T) {
	// invoiceDate + 10 days due (short credit period), EULA 3.4 (no grace
	// on its own) — but the account HAS a primary partner, so the 60-day
	// grace period should still apply, keeping the account active well
	// past the raw due date.
	invoiceDate := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	dueDate := invoiceDate.AddDate(0, 0, 10)
	now := dueDate.AddDate(0, 0, 5) // 5 days past the raw due date

	reader := &mockEntityReader{
		searchProjectOpportunityLinksFn: func(ctx context.Context, body []byte) ([]byte, error) {
			return oppLinksResponse("p1", "opp1"), nil
		},
		getOpportunityFn: func(ctx context.Context, id string) ([]byte, error) {
			return []byte(`{"id":"opp1","name":"Opp One","stage":"50 - Closed Won","eulaVersion":"EULA 3.4","eulaVersionDecimal":"3.4"}`), nil
		},
		searchInvoicesFn: func(ctx context.Context, body []byte) ([]byte, error) {
			return []byte(`{"invoices":[{
				"id":"inv1","invoiceDate":"2026-01-01","invoicedDueDate":"` + dueDate.Format("2006-01-02") + `",
				"opportunity":{"id":"opp1","name":"Opp One"}
			}]}`), nil
		},
		getAccountFn: func(ctx context.Context, id string) ([]byte, error) {
			return []byte(`{"hasPrimaryPartner":true}`), nil
		},
	}
	updater := &mockProjectUpdater{}
	ntf := &mockNotifier{}

	proj := project{ID: "p1", Name: "Test Project", Account: &projectAccountRef{ID: "a1"}}

	_, err := processProject(context.Background(), reader, updater, ntf, now, proj, nil)
	if err != nil {
		t.Fatalf("processProject() error = %v, want nil", err)
	}

	for _, c := range updater.calls {
		var body map[string]json.RawMessage
		json.Unmarshal(c.body, &body)
		if _, ok := body["invoiceDueDateClosureState"]; ok {
			t.Error("invoiceDueDateClosureState should not be written yet — day 60 from the invoice date hasn't arrived, hasPrimaryPartner should still protect this project despite the raw due date having passed")
		}
	}
}

// TestProcessProject_InvoiceCascade_PassesInvoiceSfIDToInternalNoticeOnly
// covers the plumbing for the internal notice's "Open in Salesforce" link:
// the invoice's sfId from the API must reach the internal invoice notice,
// and no other notice (customer-facing or no-business-contact nudge) sent
// for the same window.
func TestProcessProject_InvoiceCascade_PassesInvoiceSfIDToInternalNoticeOnly(t *testing.T) {
	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	reader := invoiceLinkedReader(t, now)
	dueDate := now.AddDate(0, 0, -1).Format("2006-01-02")
	reader.searchInvoicesFn = func(ctx context.Context, body []byte) ([]byte, error) {
		return []byte(`{"invoices":[{
			"id":"inv1","invoiceDate":"2026-01-01","invoicedDueDate":"` + dueDate + `",
			"opportunity":{"id":"opp1","name":"Opp One"},"sfId":"a0I000000000001AAA"
		}]}`), nil
	}
	ntf := &mockNotifier{sendFn: func(ctx context.Context, n notify.Notice) (bool, error) { return true, nil }}
	proj := project{ID: "p1", Name: "Test Project", Account: &projectAccountRef{ID: "a1"}}

	if _, err := processProject(context.Background(), reader, &mockProjectUpdater{}, ntf, now, proj, nil); err != nil {
		t.Fatalf("processProject() error = %v, want nil", err)
	}

	sawInternal := false
	for _, n := range ntf.sent {
		if n.Subject == "[ACP] Project Suspension Notice of Test Project" {
			sawInternal = true
			if strings.Join(n.InvoiceSfIDs, ",") != "a0I000000000001AAA" {
				t.Errorf("internal notice InvoiceSfIDs = %v, want [a0I000000000001AAA]", n.InvoiceSfIDs)
			}
			continue
		}
		if len(n.InvoiceSfIDs) != 0 {
			t.Errorf("notice %q has InvoiceSfIDs = %v, want none (internal notice only)", n.Subject, n.InvoiceSfIDs)
		}
	}
	if !sawInternal {
		t.Fatalf("no internal invoice notice sent; got %+v", ntf.sent)
	}
}

// TestProcessProject_InvoiceNoticeShowsInvoiceNumber covers the internal
// invoice notice's "Invoice Id:" field. Legacy shows the invoice number
// (a legacy column name, the API's "name", e.g. US00000001); the Salesforce ID is
// only used for the "Open in Salesforce" link, and the API's "id" is an
// internal record ID no reader recognises. Falls back to that internal ID
// only when an invoice has no name, so the field is never blank.
func TestProcessProject_InvoiceNoticeShowsInvoiceNumber(t *testing.T) {
	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	dueDate := now.AddDate(0, 0, -1).Format("2006-01-02")
	tests := []struct {
		name        string
		invoiceJSON string
		want        string
	}{
		{
			name:        "shows the invoice name",
			invoiceJSON: `{"id":"00000000-0000-4000-8000-000000000003","name":"US00000001","invoiceDate":"2026-01-01","invoicedDueDate":"` + dueDate + `","opportunity":{"id":"opp1","name":"Opp One"}}`,
			want:        "Invoice Id: US00000001",
		},
		{
			name:        "falls back to the record ID without a name",
			invoiceJSON: `{"id":"00000000-0000-4000-8000-000000000003","invoiceDate":"2026-01-01","invoicedDueDate":"` + dueDate + `","opportunity":{"id":"opp1","name":"Opp One"}}`,
			want:        "Invoice Id: 00000000-0000-4000-8000-000000000003",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reader := invoiceLinkedReader(t, now)
			reader.searchInvoicesFn = func(ctx context.Context, body []byte) ([]byte, error) {
				return []byte(`{"invoices":[` + tt.invoiceJSON + `]}`), nil
			}
			ntf := &mockNotifier{sendFn: func(ctx context.Context, n notify.Notice) (bool, error) { return true, nil }}
			proj := project{ID: "p1", Name: "Test Project", Account: &projectAccountRef{ID: "a1"}}

			if _, err := processProject(context.Background(), reader, &mockProjectUpdater{}, ntf, now, proj, nil); err != nil {
				t.Fatalf("processProject() error = %v, want nil", err)
			}
			for _, n := range ntf.sent {
				if n.Subject == "[ACP] Project Suspension Notice of Test Project" {
					if !strings.Contains(n.Body, tt.want) {
						t.Errorf("internal invoice notice body missing %q\nbody: %s", tt.want, n.Body)
					}
					return
				}
			}
			t.Fatalf("no internal invoice notice sent; got %+v", ntf.sent)
		})
	}
}

// TestProcessProject_InternalInvoiceNoticeListsEveryDueInvoice covers legacy's
// internal invoice email, which lists every due invoice for the project (each
// in its own box with its own Salesforce link), while timing is still
// decided by the earliest-due one and the customer-facing notice lists none.
func TestProcessProject_InternalInvoiceNoticeListsEveryDueInvoice(t *testing.T) {
	now := time.Date(2026, 3, 2, 0, 0, 0, 0, time.UTC) // the day after the earlier invoice's due date
	reader := twoInvoiceReader()
	reader.getAccountFn = func(ctx context.Context, id string) ([]byte, error) {
		return []byte(`{"hasPrimaryPartner":false}`), nil
	}
	ntf := &mockNotifier{sendFn: func(ctx context.Context, n notify.Notice) (bool, error) { return true, nil }}
	proj := project{ID: "p1", Name: "Test Project", Account: &projectAccountRef{ID: "a1"}}

	if _, err := processProject(context.Background(), reader, &mockProjectUpdater{}, ntf, now, proj, nil); err != nil {
		t.Fatalf("processProject() error = %v, want nil", err)
	}

	var internal *notify.Notice
	for i := range ntf.sent {
		if ntf.sent[i].Subject == "[ACP] Project Suspension Notice of Test Project" {
			internal = &ntf.sent[i]
		} else if strings.Contains(ntf.sent[i].Body, "Invoice Id:") {
			t.Errorf("notice %q lists invoices; only the internal notice should", ntf.sent[i].Subject)
		}
	}
	if internal == nil {
		t.Fatalf("no internal invoice suspension notice sent; got %+v", ntf.sent)
	}
	earlier := strings.Index(internal.Body, "Invoice Id: US-EARLIER")
	later := strings.Index(internal.Body, "Invoice Id: US-LATER")
	if earlier < 0 || later < 0 || earlier > later {
		t.Errorf("internal body should list both invoices, earliest due first\nbody: %s", internal.Body)
	}
	if strings.Join(internal.InvoiceSfIDs, ",") != "a0I-earlier,a0I-later" {
		t.Errorf("InvoiceSfIDs = %v, want [a0I-earlier a0I-later] (one per listed invoice, same order)", internal.InvoiceSfIDs)
	}
}

// On the invoice's due date itself the project is not suspended: it gets the
// 7-day reminder, and the suspension comes the day after.
func TestProcessProject_InvoiceDueToday_RemindsAndDoesNotSuspend(t *testing.T) {
	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	reader := invoiceLinkedReader(t, now)
	reader.searchInvoicesFn = func(ctx context.Context, body []byte) ([]byte, error) {
		return []byte(`{"invoices":[{
			"id":"inv1","invoiceDate":"2026-01-01","invoicedDueDate":"` + now.Format("2006-01-02") + `",
			"opportunity":{"id":"opp1","name":"Opp One"}
		}]}`), nil
	}
	updater := &mockProjectUpdater{}
	ntf := &mockNotifier{sendFn: func(ctx context.Context, n notify.Notice) (bool, error) { return true, nil }}
	proj := project{ID: "p1", SfID: strPtr("a0dSF1"), Name: "Test Project", Account: &projectAccountRef{ID: "a1"}}

	if _, err := processProject(context.Background(), reader, updater, ntf, now, proj, nil); err != nil {
		t.Fatalf("processProject() error = %v, want nil", err)
	}
	if len(ntf.sent) == 0 {
		t.Fatal("no notice sent, want the 7-day reminder")
	}
	for _, n := range ntf.sent {
		if n.Window != closure.NoticeWindow7 {
			t.Errorf("notice %q has window %v, want the 7-day window", n.Subject, n.Window)
		}
	}
	if wroteField(updater.calls, "invoiceDueDateClosureState") || len(updater.sfSuspendCalls) != 0 {
		t.Errorf("the project was suspended on its due date: writes %+v, Salesforce suspends %v", updater.calls, updater.sfSuspendCalls)
	}
}
