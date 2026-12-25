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
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/eventbus"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/notifications"
)

const escalationTestCase = "11111111-1111-1111-1111-111111111111"

func caseEscalatedRecord(previous, current int) eventbus.Record {
	return eventbus.Record{Value: []byte(`{"type":"case.escalated","entityId":"` + escalationTestCase + `","payload":{` +
		`"caseId":"` + escalationTestCase + `","caseNumber":"CS0448958","caseTitle":"Gateway down",` +
		`"severity":"MEDIUM","accountName":"Acme","product":"WSO2 Identity Server 7.1.0","environment":"Production",` +
		`"assignedEngineerEmail":"eng@wso2.com","escalationId":"e1",` +
		`"previousLevel":` + string(rune('0'+previous)) + `,"currentLevel":` + string(rune('0'+current)) + `,` +
		`"reason":"Down <b>all day</b>","actorEmail":"escalator@wso2.com","escalatedOn":"2026-10-08T09:03:17Z",` +
		`"recipients":["lead@wso2.com","tu@wso2.com"]}}`)}
}

// TestDispatcher_Handle_CaseEscalated_SNEmail pins ServiceNow's "Internal
// Escalation notification" email: To = the list, its subject, and both
// tables row for row (discovery script 82), with the time in Asia/Colombo --
// in this service's own email shell.
func TestDispatcher_Handle_CaseEscalated_SNEmail(t *testing.T) {
	mock := &mockEmailSender{}
	d := newTestDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{})

	if err := d.Handle(context.Background(), caseEscalatedRecord(3, 4)); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(mock.calls) != 1 {
		t.Fatalf("sent %d emails, want 1", len(mock.calls))
	}
	got := mock.calls[0]
	if want := []string{"lead@wso2.com", "tu@wso2.com"}; !reflect.DeepEqual(got.to, want) {
		t.Errorf("to = %v, want %v", got.to, want)
	}
	if want := "Case Escalation To EL4"; got.subject != want {
		t.Errorf("subject = %q, want %q", got.subject, want)
	}
	for _, want := range []string{
		"Support Case Escalation", "Hi Team,", "requires your <strong>immediate attention</strong>",
		">Case ID<", ">CS0448958<", ">Escalated By<", ">escalator@wso2.com<", ">Customer Account<", ">Acme<",
		">Escalation Path<", ">EL3 -&gt; EL4<", ">Escalation Time<", ">2026-10-08 14:33:17<",
		">Escalation Reason<", ">Down &lt;b&gt;all day&lt;/b&gt;<",
		">Title<", ">Gateway down<", ">Product<", ">WSO2 Identity Server 7.1.0<", ">Priority<", ">Medium (P3)<",
		">Environment<", ">Production<", ">Assigned Engineer<", ">eng@wso2.com<",
		"Acknowledge the escalation.", ">\n                      View Case\n", "https://csm.example/cases/" + escalationTestCase,
		// The house email shell every other email here uses: header line,
		// footer and the WSO2 logo.
		"escalator@wso2.com <b>escalated</b>", "from <b>EL3</b> to <b>EL4</b>",
		"This message was sent by WSO2's support system.", "choreo-labs-logo-navy-400px.png",
	} {
		if !strings.Contains(got.htmlBody, want) {
			t.Errorf("body missing %q", want)
		}
	}
	if strings.Contains(got.htmlBody, "Expected sent to") {
		t.Error("the debug-mode recipient line must not render outside debug mode")
	}
	if strings.Contains(got.htmlBody, "Acknowledge Escalation") {
		t.Error("the case link must not promise an acknowledgement nothing records")
	}
}

func TestDispatcher_Handle_CaseEscalated_DebugModeRedirects(t *testing.T) {
	mock := &mockEmailSender{}
	d := NewDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{}, &mockLinkResolver{}, true, true, []string{"debug@wso2.com"}, true, "", nil)

	if err := d.Handle(context.Background(), caseEscalatedRecord(0, 1)); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	got := mock.calls[0]
	if want := []string{"debug@wso2.com"}; !reflect.DeepEqual(got.to, want) {
		t.Errorf("to = %v, want %v", got.to, want)
	}
	if !strings.Contains(got.htmlBody, "Expected sent to: lead@wso2.com, tu@wso2.com") {
		t.Error("debug mode must show who the mail was meant for")
	}
}

// TestDispatcher_Handle_CaseEscalated_DeescalationRejected: a de-escalation
// is never published (SN's flow mails only u_current_level != 0); one that
// arrives anyway is malformed and is not mailed.
func TestDispatcher_Handle_CaseEscalated_DeescalationRejected(t *testing.T) {
	mock := &mockEmailSender{}
	d := newTestDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{})
	if err := d.Handle(context.Background(), caseEscalatedRecord(2, 0)); err == nil {
		t.Fatal("a de-escalation payload must fail validation")
	}
	if len(mock.calls) != 0 {
		t.Errorf("sent %d emails for a de-escalation", len(mock.calls))
	}
}

func TestDispatcher_Handle_CaseEscalated_SendFailureRetries(t *testing.T) {
	mock := &mockEmailSender{err: errors.New("smtp down")}
	d := newTestDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{})
	if err := d.Handle(context.Background(), caseEscalatedRecord(0, 1)); err == nil {
		t.Fatal("a failed send must return an error so the consumer retries")
	}
}

func TestDispatcher_Handle_CaseEscalated_DisabledSendsNothing(t *testing.T) {
	mock := &mockEmailSender{}
	d := NewDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{}, &mockLinkResolver{}, false, false, nil, true, "", nil)
	if err := d.Handle(context.Background(), caseEscalatedRecord(0, 1)); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(mock.calls) != 0 {
		t.Errorf("sent %d emails with sending disabled", len(mock.calls))
	}
}

// startedEmail signals started as each send begins, then sends through the
// mock (which holds it open while block is).
type startedEmail struct {
	*mockEmailSender
	started chan struct{}
}

func (s startedEmail) SendEmail(ctx context.Context, to, cc, bcc, replyTo []string, subject, htmlBody string, attachments []notifications.EmailAttachment) error {
	s.started <- struct{}{}
	return s.mockEmailSender.SendEmail(ctx, to, cc, bcc, replyTo, subject, htmlBody, attachments)
}

// A redelivery while the first attempt's email is still being sent sends it
// again, as before ABT cards existed: it never returns nil without the email
// going out, so a commit after it cannot lose the email. The ABT card is still
// posted once, and its claim is released when both attempts end.
func TestDispatcher_Handle_CaseEscalated_RedeliveryDuringSendStillSends(t *testing.T) {
	mock := &mockEmailSender{block: make(chan struct{})}
	email := startedEmail{mock, make(chan struct{}, 2)}
	chat := &mockGoogleChatSender{}
	d := withABT(t, newTestDispatcher(email, chat, &mockCallSender{}))
	record := abtEscalatedRecord(1, 2, "Draco")

	results := make(chan error, 2)
	for range 2 {
		go func() { results <- d.Handle(context.Background(), record) }()
		select {
		case <-email.started:
		case err := <-results:
			close(mock.block)
			t.Fatalf("an attempt returned %v without sending the email while another was sending it", err)
		case <-time.After(5 * time.Second):
			close(mock.block)
			t.Fatal("an attempt never sent the email")
		}
	}
	close(mock.block)
	for range 2 {
		if err := <-results; err != nil {
			t.Errorf("Handle: %v", err)
		}
	}
	d.waitABTPosts()
	if n := len(mock.calls); n != 2 {
		t.Errorf("escalation emails = %d, want 2 (one per attempt)", n)
	}
	if got, want := abtAudiences(chat), []string{abtAmerica}; !sameAudiences(got, want) {
		t.Errorf("ABT posts = %v, want one %v", got, want)
	}
	d.doneMu.Lock()
	left := len(d.done)
	d.doneMu.Unlock()
	d.abtMu.Lock()
	kept := len(d.abtRecordKeys)
	d.abtMu.Unlock()
	if left != 0 || kept != 0 {
		t.Errorf("claimed keys = %d, kept records = %d after both attempts, want 0 and 0", left, kept)
	}
}
