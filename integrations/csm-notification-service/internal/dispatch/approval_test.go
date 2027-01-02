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

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/eventbus"
)

const approvalTestID = "7b1c2f3e-4d5a-4b6c-8d9e-0f1a2b3c4d5e"

func approvalRequestedRecord(recipients string) eventbus.Record {
	return eventbus.Record{Value: []byte(`{"type":"approval.requested","entityId":"` + approvalTestID + `","payload":{` +
		`"approvalId":"` + approvalTestID + `","entityType":"banner","entityId":"c0ffee00-0000-4000-8000-000000000001",` +
		`"title":"Planned maintenance","summary":"Shown to customers","requestedBy":"req@example.com","requestedByName":"Sam Requester",` +
		`"requestedOn":"2026-12-10T09:30:00Z","recipients":` + recipients + `}}`)}
}

func approvalDecidedRecord(decision, note string) eventbus.Record {
	return eventbus.Record{Value: []byte(`{"type":"approval.decided","entityId":"` + approvalTestID + `","payload":{` +
		`"approvalId":"` + approvalTestID + `","entityType":"announcement","entityId":"c0ffee00-0000-4000-8000-000000000002",` +
		`"title":"Version end of life","decision":"` + decision + `","decidedBy":"appr@example.com","decidedByName":"Alex Approver",` +
		`"decidedOn":"2026-12-10T10:00:00Z","note":"` + note + `","recipients":["req@example.com"]}}`)}
}

func TestDispatcher_ApprovalRequested_EmailsTheApprovers(t *testing.T) {
	email := &mockEmailSender{}
	d := newTestDispatcher(email, &mockGoogleChatSender{}, &mockCallSender{}).WithACPReactivation(nil, []string{"@example.com"})
	if err := d.Handle(context.Background(), approvalRequestedRecord(`["a1@example.com","A1@example.com","outsider@elsewhere.org","not-an-email"]`)); err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if len(email.calls) != 1 {
		t.Fatalf("emails sent = %d, want 1", len(email.calls))
	}
	got := email.calls[0]
	if got.subject != "[CSM] Banner Approval: Planned maintenance" {
		t.Errorf("subject = %q", got.subject)
	}
	if !reflect.DeepEqual(got.to, []string{"a1@example.com"}) {
		t.Errorf("to = %v, want the one internal approver once", got.to)
	}
	for _, want := range []string{"Sam Requester", "Banner", "Planned maintenance", "https://csm.example/approvals/" + approvalTestID} {
		if !strings.Contains(got.htmlBody, want) {
			t.Errorf("body does not contain %q", want)
		}
	}
	if strings.Contains(got.htmlBody, "Expected sent to") || strings.Contains(got.htmlBody, "<!-- [") {
		t.Error("body shows the debug row or a leftover placeholder")
	}
}

func TestDispatcher_ApprovalDecided_EmailsTheRequester(t *testing.T) {
	for decision, subject := range map[string]string{"approved": "[CSM] Announcement Approval: Version end of life", "rejected": "[CSM] Announcement Approval: Version end of life"} {
		email := &mockEmailSender{}
		d := newTestDispatcher(email, &mockGoogleChatSender{}, &mockCallSender{}).WithACPReactivation(nil, []string{"@example.com"})
		if err := d.Handle(context.Background(), approvalDecidedRecord(decision, "Looks good")); err != nil {
			t.Fatalf("%s: %v", decision, err)
		}
		if len(email.calls) != 1 || email.calls[0].subject != subject {
			t.Fatalf("%s: calls = %+v", decision, email.calls)
		}
		body := email.calls[0].htmlBody
		shown := map[string]string{"approved": "Approved", "rejected": "Changes requested"}[decision]
		for _, want := range []string{shown, "Alex Approver", "Announcement", "Looks good", "https://csm.example/approvals/" + approvalTestID} {
			if !strings.Contains(body, want) {
				t.Errorf("%s: body does not contain %q", decision, want)
			}
		}
		if !reflect.DeepEqual(email.calls[0].to, []string{"req@example.com"}) {
			t.Errorf("%s: to = %v", decision, email.calls[0].to)
		}
	}
}

func TestDispatcher_Approval_SendsNothing(t *testing.T) {
	t.Run("no internal approver", func(t *testing.T) {
		email := &mockEmailSender{}
		d := newTestDispatcher(email, &mockGoogleChatSender{}, &mockCallSender{}).WithACPReactivation(nil, []string{"@example.com"})
		if err := d.Handle(context.Background(), approvalRequestedRecord(`["outsider@elsewhere.org"]`)); err != nil || len(email.calls) != 0 {
			t.Errorf("err = %v sent = %d", err, len(email.calls))
		}
	})
	t.Run("sending off", func(t *testing.T) {
		email := &mockEmailSender{}
		d := NewDispatcher(email, &mockGoogleChatSender{}, &mockCallSender{}, &mockLinkResolver{}, false, false, nil, true, "", nil).WithACPReactivation(nil, []string{"@example.com"})
		if err := d.Handle(context.Background(), approvalRequestedRecord(`["a1@example.com"]`)); err != nil || len(email.calls) != 0 {
			t.Errorf("err = %v sent = %d", err, len(email.calls))
		}
	})
	t.Run("debug mode without debug recipients", func(t *testing.T) {
		email := &mockEmailSender{}
		d := NewDispatcher(email, &mockGoogleChatSender{}, &mockCallSender{}, &mockLinkResolver{}, true, true, nil, true, "", nil).WithACPReactivation(nil, []string{"@example.com"})
		if err := d.Handle(context.Background(), approvalRequestedRecord(`["a1@example.com"]`)); err != nil || len(email.calls) != 0 {
			t.Errorf("err = %v sent = %d", err, len(email.calls))
		}
	})
}

func TestDispatcher_Approval_DebugModeRedirects(t *testing.T) {
	email := &mockEmailSender{}
	d := NewDispatcher(email, &mockGoogleChatSender{}, &mockCallSender{}, &mockLinkResolver{}, true, true, []string{"debug@example.com"}, true, "", nil).
		WithACPReactivation(nil, []string{"@example.com"})
	if err := d.Handle(context.Background(), approvalRequestedRecord(`["a1@example.com"]`)); err != nil {
		t.Fatal(err)
	}
	got := email.calls[0]
	if !reflect.DeepEqual(got.to, []string{"debug@example.com"}) {
		t.Errorf("to = %v, want the debug inbox alone", got.to)
	}
	if !strings.Contains(got.htmlBody, "Expected sent to: a1@example.com") {
		t.Error("the debug copy does not say who it was meant for")
	}
}

func TestDispatcher_Approval_SendFailureIsRetried(t *testing.T) {
	email := &mockEmailSender{err: errors.New("email service down")}
	d := newTestDispatcher(email, &mockGoogleChatSender{}, &mockCallSender{}).WithACPReactivation(nil, []string{"@example.com"})
	if err := d.Handle(context.Background(), approvalRequestedRecord(`["a1@example.com"]`)); err == nil {
		t.Fatal("a failed send was not returned, so the record would not be retried")
	}
	// The claim is released on failure, so the redelivery sends.
	email.err = nil
	if err := d.Handle(context.Background(), approvalRequestedRecord(`["a1@example.com"]`)); err != nil {
		t.Fatalf("retry: %v", err)
	}
	if len(email.calls) != 2 {
		t.Errorf("sends = %d, want the failed attempt and the retry", len(email.calls))
	}
}

func TestDispatcher_ApprovalRequested_LinksTheSampleAndThePortals(t *testing.T) {
	t.Run("an announcement links to its sample case in the customer portal", func(t *testing.T) {
		email := &mockEmailSender{}
		d := newTestDispatcher(email, &mockGoogleChatSender{}, &mockCallSender{}).WithACPReactivation(nil, []string{"@example.com"})
		rec := eventbus.Record{Value: []byte(`{"type":"approval.requested","entityId":"` + approvalTestID + `","payload":{` +
			`"approvalId":"` + approvalTestID + `","entityType":"announcement","entityId":"c0ffee00-0000-4000-8000-000000000002",` +
			`"title":"Upgrade window","requestedBy":"req@example.com","requestedOn":"2026-12-01T09:00:00Z",` +
			`"recipients":["a1@example.com"],"sampleCaseId":"5a5a5a5a-0000-4000-8000-000000000003","sampleProjectId":"7e57e57e-0000-4000-8000-000000000009"}}`)}
		if err := d.Handle(context.Background(), rec); err != nil {
			t.Fatal(err)
		}
		body := email.calls[0].htmlBody
		want := "https://customer.example/projects/7e57e57e-0000-4000-8000-000000000009/support/cases/5a5a5a5a-0000-4000-8000-000000000003"
		if !strings.Contains(body, want) || !strings.Contains(body, "Open the sample announcement") {
			t.Errorf("no customer portal sample link in %q", body)
		}
		if strings.Contains(body, "https://csm.example/cases/") {
			t.Errorf("the CSM link is shown too: %q", body)
		}
		if strings.Contains(body, "this banner will appear") {
			t.Errorf("an announcement email carries a banner link: %q", body)
		}
	})
	t.Run("a banner links to each portal it shows on", func(t *testing.T) {
		email := &mockEmailSender{}
		d := newTestDispatcher(email, &mockGoogleChatSender{}, &mockCallSender{}).WithACPReactivation(nil, []string{"@example.com"})
		rec := eventbus.Record{Value: []byte(`{"type":"approval.requested","entityId":"` + approvalTestID + `","payload":{` +
			`"approvalId":"` + approvalTestID + `","entityType":"banner","entityId":"c0ffee00-0000-4000-8000-000000000001",` +
			`"title":"Maintenance","requestedBy":"req@example.com","requestedOn":"2026-12-01T09:00:00Z",` +
			`"recipients":["a1@example.com"],"visibleInCustomerPortal":true}}`)}
		if err := d.Handle(context.Background(), rec); err != nil {
			t.Fatal(err)
		}
		body := email.calls[0].htmlBody
		if !strings.Contains(body, `href="https://customer.example"`) || !strings.Contains(body, "Customer portal</a>") {
			t.Errorf("no customer portal link in %q", body)
		}
		if strings.Contains(body, "CSM portal</a>") || strings.Contains(body, "sample announcement") {
			t.Errorf("unexpected link in %q", body)
		}
	})
}

func TestDispatcher_ApprovalRequested_CopiesTheCreatorAndAcceptsCompanyDomains(t *testing.T) {
	record := func(recipients, createdBy string) eventbus.Record {
		return eventbus.Record{Value: []byte(`{"type":"approval.requested","entityId":"` + approvalTestID + `","payload":{` +
			`"approvalId":"` + approvalTestID + `","entityType":"banner","entityId":"c0ffee00-0000-4000-8000-000000000001",` +
			`"title":"Maintenance","requestedBy":"req@example.com","requestedOn":"2026-12-01T09:00:00Z",` +
			`"recipients":` + recipients + `,"createdBy":"` + createdBy + `"}}`)}
	}
	t.Run("the creator is copied, once", func(t *testing.T) {
		email := &mockEmailSender{}
		d := newTestDispatcher(email, &mockGoogleChatSender{}, &mockCallSender{}).WithACPReactivation(nil, []string{"@example.com"})
		if err := d.Handle(context.Background(), record(`["a1@example.com","extra@choreolabs.com","other@wso2.com"]`, "maker@example.com")); err != nil {
			t.Fatal(err)
		}
		got := email.calls[0]
		if !reflect.DeepEqual(got.to, []string{"a1@example.com", "extra@choreolabs.com", "other@wso2.com"}) {
			t.Errorf("to = %v: company domains are accepted whatever is configured", got.to)
		}
		if !reflect.DeepEqual(got.cc, []string{"maker@example.com"}) {
			t.Errorf("cc = %v", got.cc)
		}
	})
	t.Run("a creator who is already a recipient or external is not copied", func(t *testing.T) {
		for _, createdBy := range []string{"a1@example.com", "someone@elsewhere.org"} {
			email := &mockEmailSender{}
			d := newTestDispatcher(email, &mockGoogleChatSender{}, &mockCallSender{}).WithACPReactivation(nil, []string{"@example.com"})
			if err := d.Handle(context.Background(), record(`["a1@example.com"]`, createdBy)); err != nil {
				t.Fatal(err)
			}
			if len(email.calls[0].cc) != 0 {
				t.Errorf("createdBy %q: cc = %v", createdBy, email.calls[0].cc)
			}
		}
	})
}

func TestDispatcher_ApprovalRequested_ApproversAreToAndTheAddedPeopleAreCc(t *testing.T) {
	record := func(to, cc, extra string) eventbus.Record {
		return eventbus.Record{Value: []byte(`{"type":"approval.requested","entityId":"` + approvalTestID + `","payload":{` +
			`"approvalId":"` + approvalTestID + `","entityType":"banner","entityId":"c0ffee00-0000-4000-8000-000000000001",` +
			`"title":"Maintenance","requestedBy":"req@example.com","requestedOn":"2026-12-01T09:00:00Z",` +
			`"recipients":` + to + `,"ccRecipients":` + cc + extra + `}}`)}
	}
	newD := func(email *mockEmailSender) *Dispatcher {
		return newTestDispatcher(email, &mockGoogleChatSender{}, &mockCallSender{}).WithACPReactivation(nil, []string{"@example.com"})
	}
	t.Run("approvers To, added people Cc, greeted by first name, note shown", func(t *testing.T) {
		email := &mockEmailSender{}
		if err := newD(email).Handle(context.Background(), record(`["a1@example.com","a2@example.com"]`, `["c1@example.com","a1@example.com","out@elsewhere.org"]`,
			`,"recipientNames":{"a1@example.com":"Alex","a2@example.com":"Sam"},"message":"<p>Mind the dates</p>","createdBy":"maker@example.com"`)); err != nil {
			t.Fatal(err)
		}
		got := email.calls[0]
		if !reflect.DeepEqual(got.to, []string{"a1@example.com", "a2@example.com"}) {
			t.Errorf("to = %v", got.to)
		}
		// a1 is To already and out@ is external; the creator is copied last.
		if !reflect.DeepEqual(got.cc, []string{"c1@example.com", "maker@example.com"}) {
			t.Errorf("cc = %v", got.cc)
		}
		for _, want := range []string{"Hi Alex/Sam,", "Mind the dates"} {
			if !strings.Contains(got.htmlBody, want) {
				t.Errorf("body does not contain %q", want)
			}
		}
	})
	t.Run("with no approver the added people are the To list", func(t *testing.T) {
		email := &mockEmailSender{}
		if err := newD(email).Handle(context.Background(), record(`[]`, `["c1@example.com"]`, ``)); err != nil {
			t.Fatal(err)
		}
		got := email.calls[0]
		if !reflect.DeepEqual(got.to, []string{"c1@example.com"}) || len(got.cc) != 0 {
			t.Errorf("to = %v, cc = %v", got.to, got.cc)
		}
	})
}

func TestDispatcher_ApprovalRequested_SampleFallsBackToTheCSMPortal(t *testing.T) {
	email := &mockEmailSender{}
	d := newTestDispatcher(email, &mockGoogleChatSender{}, &mockCallSender{}).WithACPReactivation(nil, []string{"@example.com"})
	rec := eventbus.Record{Value: []byte(`{"type":"approval.requested","entityId":"` + approvalTestID + `","payload":{` +
		`"approvalId":"` + approvalTestID + `","entityType":"announcement","entityId":"c0ffee00-0000-4000-8000-000000000002",` +
		`"title":"Upgrade window","requestedBy":"req@example.com","requestedOn":"2026-12-01T09:00:00Z",` +
		`"recipients":["a1@example.com"],"sampleCaseId":"5a5a5a5a-0000-4000-8000-000000000003"}}`)}
	if err := d.Handle(context.Background(), rec); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(email.calls[0].htmlBody, "https://csm.example/cases/5a5a5a5a-0000-4000-8000-000000000003") {
		t.Error("without the sample's project the link should fall back to the CSM portal")
	}
}

func TestDispatcher_ApprovalRequested_DebugModeStandsInForMissingApprovers(t *testing.T) {
	for name, recipients := range map[string]string{"no approvers": `[]`, "only outsiders": `["outsider@elsewhere.org"]`} {
		t.Run(name, func(t *testing.T) {
			email := &mockEmailSender{}
			d := NewDispatcher(email, &mockGoogleChatSender{}, &mockCallSender{}, &mockLinkResolver{}, true, true, []string{"debug@example.com"}, true, "", nil).
				WithACPReactivation(nil, []string{"@example.com"})
			if err := d.Handle(context.Background(), approvalRequestedRecord(recipients)); err != nil {
				t.Fatal(err)
			}
			if len(email.calls) != 1 || !reflect.DeepEqual(email.calls[0].to, []string{"debug@example.com"}) {
				t.Fatalf("calls = %+v, want one email to the debug inbox", email.calls)
			}
			if !strings.Contains(email.calls[0].htmlBody, "the approvers (none were resolved)") {
				t.Error("the debug copy does not say it stands in for the approvers")
			}
		})
	}
	t.Run("not in debug mode nothing is sent", func(t *testing.T) {
		email := &mockEmailSender{}
		d := newTestDispatcher(email, &mockGoogleChatSender{}, &mockCallSender{}).WithACPReactivation(nil, []string{"@example.com"})
		if err := d.Handle(context.Background(), approvalRequestedRecord(`[]`)); err != nil || len(email.calls) != 0 {
			t.Errorf("err = %v sent = %d", err, len(email.calls))
		}
	})
	t.Run("a decided email is not redirected without a requester", func(t *testing.T) {
		email := &mockEmailSender{}
		d := NewDispatcher(email, &mockGoogleChatSender{}, &mockCallSender{}, &mockLinkResolver{}, true, true, []string{"debug@example.com"}, true, "", nil).
			WithACPReactivation(nil, []string{"@example.com"})
		rec := approvalDecidedRecord("approved", "")
		rec.Value = []byte(strings.Replace(string(rec.Value), `"recipients":["req@example.com"]`, `"recipients":[]`, 1))
		if err := d.Handle(context.Background(), rec); err != nil || len(email.calls) != 0 {
			t.Errorf("err = %v sent = %d", err, len(email.calls))
		}
	})
}

func TestDispatcher_ApprovalRequested_LinksTheSelectedProjects(t *testing.T) {
	email := &mockEmailSender{}
	d := newTestDispatcher(email, &mockGoogleChatSender{}, &mockCallSender{}).WithACPReactivation(nil, []string{"@example.com"})
	rec := eventbus.Record{Value: []byte(`{"type":"approval.requested","entityId":"` + approvalTestID + `","payload":{` +
		`"approvalId":"` + approvalTestID + `","entityType":"announcement","entityId":"c0ffee00-0000-4000-8000-000000000001",` +
		`"title":"Maintenance","requestedBy":"req@example.com","requestedOn":"2026-12-10T09:30:00Z","recipients":["a1@example.com"],` +
		`"audience":"Specific projects (2 selected)","projects":[{"id":"p-1","key":"ACME-1"},{"id":"p-2","key":"BETA-2"}],"projectsMore":4}}`)}
	if err := d.Handle(context.Background(), rec); err != nil {
		t.Fatal(err)
	}
	body := email.calls[0].htmlBody
	for _, want := range []string{">ACME-1</a>", ">BETA-2</a>", "p-1", "p-2", "Specific projects (2 selected)", " and 4 more"} {
		if !strings.Contains(body, want) {
			t.Errorf("body does not contain %q", want)
		}
	}
}

// The ask and the decision must read as one conversation: the email service
// sets no threading headers, so only an identical subject groups them. The
// subject names the type and the title and never the outcome.
func TestApprovalSubject_NamesTheTypeAndTitleNotTheOutcome(t *testing.T) {
	if got, want := approvalSubject("banner", "Planned maintenance"), "[CSM] Banner Approval: Planned maintenance"; got != want {
		t.Errorf("subject = %q, want %q", got, want)
	}
	if got, want := approvalSubject("announcement", "Version end of life"), "[CSM] Announcement Approval: Version end of life"; got != want {
		t.Errorf("subject = %q, want %q", got, want)
	}
}

func TestDispatcher_ApprovalRequested_AnnouncementUpdate(t *testing.T) {
	email := &mockEmailSender{}
	d := newTestDispatcher(email, &mockGoogleChatSender{}, &mockCallSender{}).WithACPReactivation(nil, []string{"@example.com"})
	rec := eventbus.Record{Value: []byte(`{"type":"approval.requested","entityId":"` + approvalTestID + `","payload":{` +
		`"approvalId":"` + approvalTestID + `","entityType":"announcement_update","entityId":"c0ffee00-0000-4000-8000-000000000004",` +
		`"title":"Update: Upgrade window","summary":"The window moved to Sunday <b>night</b>","requestedBy":"req@example.com",` +
		`"requestedOn":"2026-12-01T09:00:00Z","recipients":["a1@example.com"]}}`)}
	if err := d.Handle(context.Background(), rec); err != nil {
		t.Fatal(err)
	}
	got := email.calls[0]
	// Its own subject, so it starts a new thread instead of joining the announcement's.
	if got.subject != "[CSM] Announcement Update Approval: Update: Upgrade window" {
		t.Errorf("subject = %q", got.subject)
	}
	if !strings.Contains(got.htmlBody, "The window moved to Sunday &lt;b&gt;night&lt;/b&gt;") {
		t.Errorf("follow-up text missing or not escaped in %q", got.htmlBody)
	}
}
