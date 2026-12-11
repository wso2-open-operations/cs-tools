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
package dispatch

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/eventbus"
)

func TestCustomerStatus(t *testing.T) {
	for in, want := range map[string]string{
		"Work In Progress":  "In Progress",
		"work_in_progress":  "In Progress",
		"Waiting on WSO2":   "In Progress",
		"Waiting On WSO2":   "In Progress",
		"WAITING_ON_WSO2":   "In Progress",
		"Awaiting Info":     "Awaiting Info",
		"Closed":            "Closed",
		"Solution Proposed": "Solution Proposed",
		"":                  "",
	} {
		if got := customerStatus(in); got != want {
			t.Errorf("customerStatus(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCustomerSeesStatusChange(t *testing.T) {
	cases := []struct {
		previous, next string
		want           bool
	}{
		{"Work In Progress", "Waiting on WSO2", false},
		{"Waiting on WSO2", "Work In Progress", false},
		{"Awaiting Info", "Waiting on WSO2", true},
		{"Solution Proposed", "Waiting on WSO2", true},
		{"Waiting on WSO2", "Closed", true},
		{"Open", "Work In Progress", true},
		{"", "Waiting on WSO2", true},
	}
	for _, c := range cases {
		if got := customerSeesStatusChange(c.previous, c.next); got != c.want {
			t.Errorf("customerSeesStatusChange(%q, %q) = %v, want %v", c.previous, c.next, got, c.want)
		}
	}
}

const (
	customerEmail = "customer@example.com"
	staffEmail    = "staff@example.com"
)

// newSplitAudienceDispatcher resolves customerEmail to a customer-portal link
// and everyone else to the CSM link, so one event produces two emails.
func newSplitAudienceDispatcher(mock *mockEmailSender) *Dispatcher {
	links := &mockLinkResolver{linkFor: func(email string) string {
		if email == customerEmail {
			return "https://customer.example/cases/CASE-1"
		}
		return "https://csm.example/cases/CASE-1"
	}}
	return NewDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{}, links, true, false, nil, true, "", nil)
}

func statusChangedRecord(previous, next string) eventbus.Record {
	prev := ""
	if previous != "" {
		prev = fmt.Sprintf(`"previousStatus":%q,`, previous)
	}
	return eventbus.Record{Value: []byte(fmt.Sprintf(`{"type":"case.status_changed","entityId":"CASE-1","payload":{"projectId":"PROJ-1","caseId":"CASE-1","caseTitle":"Login error",`+prev+`"newStatus":%q,"recipients":[%q,%q]}}`, next, customerEmail, staffEmail))}
}

func emailsByRecipient(mock *mockEmailSender) map[string]string {
	out := map[string]string{}
	for _, c := range mock.calls {
		for _, to := range c.to {
			out[to] = c.htmlBody
		}
	}
	return out
}

// A customer who is told the case went from Awaiting Info to Waiting On WSO2
// sees it become In Progress; staff keep the real status.
func TestDispatcher_Handle_StatusChanged_CustomerSeesInProgress(t *testing.T) {
	mock := &mockEmailSender{}
	d := newSplitAudienceDispatcher(mock)

	if err := d.Handle(context.Background(), statusChangedRecord("Awaiting Info", "Waiting on WSO2")); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	got := emailsByRecipient(mock)
	if !strings.Contains(got[customerEmail], "In Progress") || strings.Contains(got[customerEmail], "Waiting on WSO2") {
		t.Errorf("customer email should say In Progress and not Waiting on WSO2")
	}
	if !strings.Contains(got[staffEmail], "Waiting on WSO2") {
		t.Errorf("staff email should keep the real status")
	}
}

// The reported problem: an engineer picks the case up after the customer's
// reply (Waiting On WSO2 to Work In Progress). The customer already sees In
// Progress, so they must not be emailed again; staff still are.
func TestDispatcher_Handle_StatusChanged_NoCustomerEmailWhenNothingChangedForThem(t *testing.T) {
	for _, move := range [][2]string{{"Waiting on WSO2", "Work In Progress"}, {"Work In Progress", "Waiting on WSO2"}} {
		mock := &mockEmailSender{}
		d := newSplitAudienceDispatcher(mock)

		if err := d.Handle(context.Background(), statusChangedRecord(move[0], move[1])); err != nil {
			t.Fatalf("Handle() error = %v", err)
		}
		got := emailsByRecipient(mock)
		if _, sent := got[customerEmail]; sent {
			t.Errorf("%s -> %s: customer was emailed a change they cannot see", move[0], move[1])
		}
		if _, sent := got[staffEmail]; !sent {
			t.Errorf("%s -> %s: staff must still be emailed", move[0], move[1])
		}
	}
}

// Without a previous status there is nothing to compare, so the customer is
// still emailed, with the merged label.
func TestDispatcher_Handle_StatusChanged_NoPreviousStatusStillEmailsCustomer(t *testing.T) {
	mock := &mockEmailSender{}
	d := newSplitAudienceDispatcher(mock)

	if err := d.Handle(context.Background(), statusChangedRecord("", "Waiting on WSO2")); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	got := emailsByRecipient(mock)
	if !strings.Contains(got[customerEmail], "In Progress") {
		t.Errorf("customer should still be emailed, with In Progress")
	}
}

// One email per audience, never two to the same customer.
func TestDispatcher_Handle_StatusChanged_OneEmailPerAudience(t *testing.T) {
	mock := &mockEmailSender{}
	d := newSplitAudienceDispatcher(mock)

	if err := d.Handle(context.Background(), statusChangedRecord("Awaiting Info", "Waiting on WSO2")); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(mock.calls) != 2 {
		t.Fatalf("got %d emails, want 2 (one customer, one staff)", len(mock.calls))
	}
}

// A retry that is not the last (NoMoreRetries false): the staff group's email
// goes on attempt 1 and the customer's fails, so attempt 2 sends only the
// customer's, to the customer only, and, having no error, releases every
// email claim (d.done is empty), not just the one it sent.
func TestDispatcher_Handle_StatusChanged_NonFinalRetrySendsOnlyTheFailedGroupThenReleases(t *testing.T) {
	failCustomer := true
	mock := &mockEmailSender{errFor: func(to []string) error {
		if failCustomer && slices.Contains(to, customerEmail) {
			return errors.New("smtp 451")
		}
		return nil
	}}
	d := newSplitAudienceDispatcher(mock)
	record := statusChangedRecord("Awaiting Info", "Waiting on WSO2")

	if err := d.Handle(context.Background(), record); err == nil {
		t.Fatal("attempt 1: want the customer email's error")
	}
	if n := len(d.done); n != 1 {
		t.Errorf("after attempt 1: %d keys claimed, want 1 (the staff email's)", n)
	}

	mock.mu.Lock()
	failCustomer = false
	mock.mu.Unlock()
	if record.NoMoreRetries {
		t.Fatal("the retry must not be the final one")
	}
	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("attempt 2: %v", err)
	}

	var staff, customer int
	for _, c := range mock.calls {
		switch {
		case slices.Equal(c.to, []string{staffEmail}):
			staff++
		case slices.Equal(c.to, []string{customerEmail}):
			customer++
		default:
			t.Errorf("email to %v, want the staff or the customer group alone", c.to)
		}
	}
	if staff != 1 {
		t.Errorf("staff emails = %d, want 1 (not re-sent on the retry)", staff)
	}
	if customer != 2 {
		t.Errorf("customer emails = %d, want 2 (failed, then retried)", customer)
	}
	if n := len(d.done); n != 0 {
		t.Errorf("after the successful attempt: %d keys still claimed (%v), want 0", n, d.done)
	}
	if n := len(d.records); n != 0 {
		t.Errorf("%d records still tracked, want 0", n)
	}
}
