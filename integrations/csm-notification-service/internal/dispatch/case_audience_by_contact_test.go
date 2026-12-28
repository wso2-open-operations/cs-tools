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
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/eventbus"
)

const (
	// contactEmail is a WSO2 staff member who is also a registered contact of
	// the project: treated as a customer, so no role lookup is needed or made.
	contactEmail = "contact@wso2.com"
	plainStaff   = "engineer@wso2.com"
)

// newContactAudienceDispatcher has a link resolver whose role lookup always
// fails, so an event that names its customer recipients must not use it.
func newContactAudienceDispatcher(mock *mockEmailSender, links *mockLinkResolver) *Dispatcher {
	return NewDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{}, links, true, false, nil, true, "", nil)
}

func contactEvent(eventType, payloadExtra string) eventbus.Record {
	return eventbus.Record{Value: []byte(fmt.Sprintf(`{"type":%q,"entityId":"CASE-1","payload":{"projectId":"PROJ-1","caseId":"CASE-1","caseTitle":"Login error",%s}}`, eventType, payloadExtra))}
}

func TestDispatcher_Handle_CaseAudience_ContactsGetTheCustomerLinkWithoutARoleLookup(t *testing.T) {
	mock := &mockEmailSender{}
	d := newContactAudienceDispatcher(mock, &mockLinkResolver{err: errors.New("role lookup must not be used")})

	record := contactEvent("case.status_changed", fmt.Sprintf(`"previousStatus":"Awaiting Info","newStatus":"Waiting on WSO2","recipients":[%q,%q],"customerRecipients":[%q]`, contactEmail, plainStaff, contactEmail))
	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}

	got := emailsByRecipient(mock)
	if !strings.Contains(got[contactEmail], "customer.example/projects/PROJ-1/support/cases/CASE-1") {
		t.Errorf("a contact must get the customer-portal link, whatever their address")
	}
	if !strings.Contains(got[plainStaff], "csm.example/cases/CASE-1") {
		t.Errorf("everyone else must get the CSM-portal link")
	}
	if len(mock.calls) != 2 {
		t.Errorf("got %d emails, want 2 (one per audience)", len(mock.calls))
	}
}

// A contact is a customer for the status rule too: a move between Work In
// Progress and Waiting On WSO2 is not news to them.
func TestDispatcher_Handle_CaseAudience_ContactIsNotToldAboutAMoveACustomerCannotSee(t *testing.T) {
	mock := &mockEmailSender{}
	d := newContactAudienceDispatcher(mock, &mockLinkResolver{})

	record := contactEvent("case.status_changed", fmt.Sprintf(`"previousStatus":"Work In Progress","newStatus":"Waiting on WSO2","recipients":[%q,%q],"customerRecipients":[%q]`, contactEmail, plainStaff, contactEmail))
	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	got := emailsByRecipient(mock)
	if _, sent := got[contactEmail]; sent {
		t.Errorf("a contact was emailed a change a customer cannot see")
	}
	if _, sent := got[plainStaff]; !sent {
		t.Errorf("staff must still be emailed")
	}
}

// ...and for internal notes: a contact never receives one.
func TestDispatcher_Handle_CaseAudience_ContactNeverGetsAnInternalNote(t *testing.T) {
	mock := &mockEmailSender{}
	d := newContactAudienceDispatcher(mock, &mockLinkResolver{})

	record := contactEvent("case.comment_added", fmt.Sprintf(`"name":"Commenter","caseComment":"internal only","commentId":"C-1","isInternalNote":true,"recipients":[%q,%q],"customerRecipients":[%q]`, contactEmail, plainStaff, contactEmail))
	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	got := emailsByRecipient(mock)
	if _, sent := got[contactEmail]; sent {
		t.Errorf("a contact was sent an internal note")
	}
	if _, sent := got[plainStaff]; !sent {
		t.Errorf("staff must still get the internal note")
	}
}

// An empty list means nobody is a contact: everyone gets the CSM link.
func TestDispatcher_Handle_CaseAudience_EmptyCustomerListMeansEveryoneIsStaff(t *testing.T) {
	mock := &mockEmailSender{}
	d := newContactAudienceDispatcher(mock, &mockLinkResolver{err: errors.New("role lookup must not be used")})

	record := contactEvent("case.status_changed", fmt.Sprintf(`"newStatus":"Closed","recipients":[%q,%q],"customerRecipients":[]`, contactEmail, plainStaff))
	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(mock.calls) != 1 {
		t.Fatalf("got %d emails, want 1 (everyone shares the CSM link)", len(mock.calls))
	}
	if !strings.Contains(mock.calls[0].htmlBody, "csm.example/cases/CASE-1") {
		t.Errorf("want the CSM-portal link")
	}
}

// An older publisher sends no customerRecipients: recipients are classified by
// role as before.
func TestDispatcher_Handle_CaseAudience_WithoutTheFieldFallsBackToTheRoleLookup(t *testing.T) {
	mock := &mockEmailSender{}
	links := &mockLinkResolver{linkFor: func(email string) string { return "https://csm.example/cases/CASE-1" }}
	d := newContactAudienceDispatcher(mock, links)

	record := contactEvent("case.status_changed", fmt.Sprintf(`"newStatus":"Closed","recipients":[%q]`, plainStaff))
	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(links.gotEmails) == 0 {
		t.Errorf("the role lookup must still run when the event does not say who the customers are")
	}
}

// The send log names who was emailed by user id, never by address: the ids
// come from the event, with no lookup.
func TestDispatcher_Handle_CaseAudience_LogsRecipientUserIDsNotAddresses(t *testing.T) {
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelInfo})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	mock := &mockEmailSender{}
	d := newContactAudienceDispatcher(mock, &mockLinkResolver{err: errors.New("role lookup must not be used")})

	record := contactEvent("case.status_changed", fmt.Sprintf(`"newStatus":"Closed","recipients":[%q,%q],"customerRecipients":[%q],"recipientUserIds":{%q:"user-contact",%q:"user-staff"}`,
		contactEmail, plainStaff, contactEmail, contactEmail, plainStaff))
	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}

	out := logs.String()
	for _, id := range []string{"user-contact", "user-staff"} {
		if !strings.Contains(out, id) {
			t.Errorf("send log should name %s, got:\n%s", id, out)
		}
	}
	// Each group's line says who it went to: the contact is a customer, the
	// other recipient an internal user.
	for id, audience := range map[string]string{"user-contact": "email sent to customers", "user-staff": "email sent to internal users"} {
		var line string
		for _, l := range strings.Split(out, "\n") {
			if strings.Contains(l, id) {
				line = l
			}
		}
		if !strings.Contains(line, audience) {
			t.Errorf("the line naming %s should say %s, got:\n%s", id, audience, line)
		}
	}
	for _, email := range []string{contactEmail, plainStaff} {
		if strings.Contains(out, email) {
			t.Errorf("send log must not contain the address %s, got:\n%s", email, out)
		}
	}
}

// A work note never goes to an address outside the operator's domain, even
// when the publisher's customerRecipients leaves it on the CSM link.
func TestDispatcher_Handle_CaseAudience_InternalNoteNeverGoesToAnExternalAddress(t *testing.T) {
	mock := &mockEmailSender{}
	d := newContactAudienceDispatcher(mock, &mockLinkResolver{})

	record := contactEvent("case.comment_added", fmt.Sprintf(`"name":"Commenter","caseComment":"internal only","commentId":"C-1","isInternalNote":true,"recipients":[%q,%q],"customerRecipients":[]`, "external@example.net", plainStaff))
	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	got := emailsByRecipient(mock)
	if _, sent := got["external@example.net"]; sent {
		t.Errorf("an internal note was sent to an external address")
	}
	if _, sent := got[plainStaff]; !sent {
		t.Errorf("the operator-domain recipient must still get the note")
	}
}

// With nobody on the operator domain the note is a no-op, not an error.
func TestDispatcher_Handle_CaseAudience_InternalNoteWithNoOperatorRecipientSendsNothing(t *testing.T) {
	mock := &mockEmailSender{}
	d := newContactAudienceDispatcher(mock, &mockLinkResolver{})

	record := contactEvent("case.comment_added", `"name":"Commenter","caseComment":"internal only","commentId":"C-1","isInternalNote":true,"recipients":["external@example.net"],"customerRecipients":[]`)
	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v, want nil", err)
	}
	if len(mock.calls) != 0 {
		t.Errorf("got %d emails, want none", len(mock.calls))
	}
}
