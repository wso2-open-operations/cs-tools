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

package dispatch

import (
	"context"
	"errors"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/eventbus"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/notifications"
)

const reactivatedTestProjectID = "e3e87599-1bc7-6650-182c-0dc5604bcb68"

func reactivatedRecord(reasons, recipients string) eventbus.Record {
	return eventbus.Record{Value: []byte(`{"type":"project.reactivated","entityId":"` + reactivatedTestProjectID + `","payload":{` +
		`"projectId":"` + reactivatedTestProjectID + `","projectSfId":"a0dE200000CZ9ZNIA1",` +
		`"projectName":"ACP Test Project","projectKey":"APPSUB",` +
		`"accountOwnerName":"Alex Owner","accountOwnerEmail":"owner@example.com",` +
		`"startDate":"2026-10-28","endDate":"2027-10-27",` +
		`"reasons":` + reasons + `,"recipients":` + recipients + `,"reactivatedOn":"2026-10-29T09:30:00Z"}}`)}
}

var reactivatedCC = []string{"lifecycle@example.com", "billing@example.com"}

func TestDispatcher_ProjectReactivated_SendsTheBackToOpenEmail(t *testing.T) {
	email := &mockEmailSender{}
	d := newTestDispatcher(email, &mockGoogleChatSender{}, &mockCallSender{}).WithACPReactivation(reactivatedCC, []string{"@example.com"})
	rec := reactivatedRecord(`["renewal"]`, `["owner@example.com","tech.owner@example.com"]`)
	if err := d.Handle(context.Background(), rec); err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if len(email.calls) != 1 {
		t.Fatalf("emails sent = %d, want 1", len(email.calls))
	}
	got := email.calls[0]
	if got.subject != "Back to Open state : ACP Test Project" {
		t.Errorf("subject = %q", got.subject)
	}
	if !reflect.DeepEqual(got.to, []string{"owner@example.com", "tech.owner@example.com"}) || !reflect.DeepEqual(got.cc, reactivatedCC) {
		t.Errorf("to = %v cc = %v", got.to, got.cc)
	}
	if got.bcc != nil {
		t.Errorf("bcc = %v, want none", got.bcc)
	}
	for _, want := range []string{
		"Dear Alex,",
		reactivatedRenewalLine,
		"ACP Test Project", "APPSUB", "Alex Owner", "2026-10-28", "2027-10-27",
		"https://csm.example/customers/projects/" + reactivatedTestProjectID,
		"Best Regards,<br>Choreo Labs Team",
		"This automated message was sent by Choreo Labs's support system.",
	} {
		if !strings.Contains(got.htmlBody, want) {
			t.Errorf("body does not contain %q", want)
		}
	}
	if strings.Contains(got.htmlBody, "Expected sent to") {
		t.Error("a real send shows the debug \"Expected sent to\" row")
	}
}

func TestDispatcher_ProjectReactivated_ReasonLines(t *testing.T) {
	cases := map[string]string{
		`["renewal"]`:                reactivatedRenewalLine,
		`["invoice_paid"]`:           reactivatedInvoiceLine,
		`["renewal","invoice_paid"]`: reactivatedBothLine,
		`[]`:                         reactivatedOtherLine,
	}
	for reasons, line := range cases {
		email := &mockEmailSender{}
		d := newTestDispatcher(email, &mockGoogleChatSender{}, &mockCallSender{}).WithACPReactivation(nil, []string{"@example.com"})
		if err := d.Handle(context.Background(), reactivatedRecord(reasons, `["owner@example.com"]`)); err != nil {
			t.Fatalf("%s: %v", reasons, err)
		}
		if len(email.calls) != 1 || !strings.Contains(email.calls[0].htmlBody, line) {
			t.Errorf("%s: the email does not say %q", reasons, line)
		}
	}
}

func TestDispatcher_ProjectReactivated_CCNeverRepeatsARecipient(t *testing.T) {
	email := &mockEmailSender{}
	d := newTestDispatcher(email, &mockGoogleChatSender{}, &mockCallSender{}).
		WithACPReactivation([]string{"OWNER@example.com", "billing@example.com", "billing@example.com"}, []string{"@example.com"})
	if err := d.Handle(context.Background(), reactivatedRecord(`["renewal"]`, `["owner@example.com"]`)); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(email.calls[0].cc, []string{"billing@example.com"}) {
		t.Errorf("cc = %v", email.calls[0].cc)
	}
}

func TestDispatcher_ProjectReactivated_DebugModeRedirects(t *testing.T) {
	email := &mockEmailSender{}
	d := NewDispatcher(email, &mockGoogleChatSender{}, &mockCallSender{}, &mockLinkResolver{}, true, true, []string{"debug@example.com"}, true, "", nil).
		WithACPReactivation(reactivatedCC, []string{"@example.com"})
	if err := d.Handle(context.Background(), reactivatedRecord(`["renewal"]`, `["owner@example.com"]`)); err != nil {
		t.Fatal(err)
	}
	got := email.calls[0]
	if !reflect.DeepEqual(got.to, []string{"debug@example.com"}) || got.cc != nil {
		t.Errorf("to = %v cc = %v, want the debug inbox alone", got.to, got.cc)
	}
	if !strings.Contains(got.htmlBody, "Expected sent to: owner@example.com, lifecycle@example.com, billing@example.com") {
		t.Error("the debug copy does not say who it was meant for")
	}
}

func TestDispatcher_ProjectReactivated_SendsNothing(t *testing.T) {
	t.Run("sending off", func(t *testing.T) {
		email := &mockEmailSender{}
		d := NewDispatcher(email, &mockGoogleChatSender{}, &mockCallSender{}, &mockLinkResolver{}, false, false, nil, true, "", nil)
		if err := d.Handle(context.Background(), reactivatedRecord(`["renewal"]`, `["owner@example.com"]`)); err != nil || len(email.calls) != 0 {
			t.Errorf("err = %v sent = %d", err, len(email.calls))
		}
	})
	t.Run("no recipients", func(t *testing.T) {
		email := &mockEmailSender{}
		d := newTestDispatcher(email, &mockGoogleChatSender{}, &mockCallSender{}).WithACPReactivation(nil, []string{"@example.com"})
		if err := d.Handle(context.Background(), reactivatedRecord(`["renewal"]`, `[]`)); err != nil || len(email.calls) != 0 {
			t.Errorf("err = %v sent = %d", err, len(email.calls))
		}
	})
	t.Run("debug mode without debug recipients", func(t *testing.T) {
		email := &mockEmailSender{}
		d := NewDispatcher(email, &mockGoogleChatSender{}, &mockCallSender{}, &mockLinkResolver{}, true, true, nil, true, "", nil)
		if err := d.Handle(context.Background(), reactivatedRecord(`["renewal"]`, `["owner@example.com"]`)); err != nil || len(email.calls) != 0 {
			t.Errorf("err = %v sent = %d", err, len(email.calls))
		}
	})
}

func TestDispatcher_ProjectReactivated_SendFailureIsRetried(t *testing.T) {
	email := &mockEmailSender{err: errors.New("email service down")}
	d := newTestDispatcher(email, &mockGoogleChatSender{}, &mockCallSender{}).WithACPReactivation(nil, []string{"@example.com"})
	rec := reactivatedRecord(`["renewal"]`, `["owner@example.com"]`)
	if err := d.Handle(context.Background(), rec); err == nil {
		t.Fatal("a failed send was not returned, so the record would not be retried")
	}
	// The retry sends it once the email service is back.
	email.err = nil
	if err := d.Handle(context.Background(), rec); err != nil {
		t.Fatal(err)
	}
	if len(email.calls) != 2 {
		t.Errorf("send attempts = %d, want 2", len(email.calls))
	}
}

func TestGreetingFirstName(t *testing.T) {
	for in, want := range map[string]string{"Alex Owner": "Alex", "  Sam  ": "Sam", "": "Team", "  ": "Team"} {
		if got := greetingFirstName(in); got != want {
			t.Errorf("%q = %q, want %q", in, got, want)
		}
	}
}

// fakeReactivationLedger is the durable "sent" record over memory.
type fakeReactivationLedger struct {
	state    map[string]string // key -> "sending" | "sent"
	err      error
	released []string
	// onHeld, when set, runs each time Reserve finds the notice reserved:
	// a test uses it to let the reservation expire or be marked sent while
	// the handler waits.
	onHeld func(state map[string]string, key string)
}

func (l *fakeReactivationLedger) Reserve(_ context.Context, key string) (string, bool, error) {
	if l.err != nil {
		return "", false, l.err
	}
	switch l.state[key] {
	case reactivationSent:
		return "", true, nil
	case reactivationSending:
		if l.onHeld != nil {
			l.onHeld(l.state, key)
		}
		return "", false, nil
	}
	l.state[key] = reactivationSending
	return "token", false, nil
}

func (l *fakeReactivationLedger) MarkSent(_ context.Context, key string) error {
	l.state[key] = reactivationSent
	return nil
}

func (l *fakeReactivationLedger) Release(_ context.Context, key, _ string) error {
	l.released = append(l.released, key)
	if l.state[key] == reactivationSending {
		delete(l.state, key)
	}
	return nil
}

// A redelivery of a notice already sent (a restart or rebalance before the
// offset was committed) is not sent again; one being sent by another attempt
// is retried; a failed send gives the reservation back so the retry sends.
func TestDispatcher_ProjectReactivated_LedgerStopsDuplicates(t *testing.T) {
	email := &mockEmailSender{}
	ledger := &fakeReactivationLedger{state: map[string]string{}}
	d := newTestDispatcher(email, &mockGoogleChatSender{}, &mockCallSender{}).
		WithACPReactivation(nil, []string{"@example.com"}).WithACPReactivationLedger(ledger)
	rec := reactivatedRecord(`["renewal"]`, `["owner@example.com"]`)
	key := reactivatedTestProjectID + "/2026-10-29T09:30:00Z"

	if err := d.Handle(context.Background(), rec); err != nil {
		t.Fatal(err)
	}
	if len(email.calls) != 1 || ledger.state[key] != reactivationSent {
		t.Fatalf("sent=%d ledger=%q", len(email.calls), ledger.state[key])
	}
	// Redelivered after a restart: the in-process claim is gone, the ledger
	// still knows.
	d2 := newTestDispatcher(email, &mockGoogleChatSender{}, &mockCallSender{}).
		WithACPReactivation(nil, []string{"@example.com"}).WithACPReactivationLedger(ledger)
	if err := d2.Handle(context.Background(), rec); err != nil {
		t.Fatal(err)
	}
	if len(email.calls) != 1 {
		t.Errorf("a redelivery sent the email again: sent=%d", len(email.calls))
	}

	// Still being sent by another attempt once the wait is over: retried,
	// not sent.
	ledger.state[key] = reactivationSending
	d2.acpReactivationWaitFor, d2.acpReactivationPoll = 0, 0
	if err := d2.Handle(context.Background(), rec); err == nil || len(email.calls) != 1 {
		t.Errorf("err=%v sent=%d, want an error to retry and no send", err, len(email.calls))
	}

	// A failed send releases the reservation; the retry sends.
	delete(ledger.state, key)
	email.err = errors.New("email service down")
	if err := d2.Handle(context.Background(), rec); err == nil {
		t.Fatal("a failed send was not returned")
	}
	if len(ledger.released) != 1 || ledger.state[key] != "" {
		t.Errorf("released=%v state=%q, want the reservation given back", ledger.released, ledger.state[key])
	}
	email.err = nil
	if err := d2.Handle(context.Background(), rec); err != nil || ledger.state[key] != reactivationSent {
		t.Errorf("retry: err=%v state=%q", err, ledger.state[key])
	}

	// A ledger that cannot be reached fails open: the email is sent (at worst
	// one duplicate after a Redis outage), never dropped once the retries
	// run out.
	before := len(email.calls)
	failing := &fakeReactivationLedger{state: map[string]string{}, err: errors.New("redis down")}
	d3 := newTestDispatcher(email, &mockGoogleChatSender{}, &mockCallSender{}).
		WithACPReactivation(nil, []string{"@example.com"}).WithACPReactivationLedger(failing)
	if err := d3.Handle(context.Background(), rec); err != nil || len(email.calls) != before+1 {
		t.Errorf("err=%v sent=%d, want the email sent despite the ledger", err, len(email.calls)-before)
	}
}

// A delivery that finds the notice reserved waits for the reservation rather
// than failing at once: after a crash between Reserve and MarkSent, the
// consumer's and the dead-letter topic's retries would all be spent before
// the reservation expired, and the email never sent.
func TestDispatcher_ProjectReactivated_WaitsForAHeldReservation(t *testing.T) {
	rec := reactivatedRecord(`["renewal"]`, `["owner@example.com"]`)
	key := reactivatedTestProjectID + "/2026-10-29T09:30:00Z"
	newDispatcher := func(email *mockEmailSender, ledger *fakeReactivationLedger) *Dispatcher {
		d := newTestDispatcher(email, &mockGoogleChatSender{}, &mockCallSender{}).
			WithACPReactivation(nil, []string{"@example.com"}).WithACPReactivationLedger(ledger)
		d.acpReactivationWaitFor, d.acpReactivationPoll = time.Minute, time.Millisecond
		return d
	}
	// heldFor lets the reservation be seen n times, then sets it to then.
	heldFor := func(n int, then string) func(map[string]string, string) {
		return func(state map[string]string, key string) {
			if n--; n <= 0 {
				if then == "" {
					delete(state, key)
				} else {
					state[key] = then
				}
			}
		}
	}

	t.Run("reservation of a crashed attempt expires: sent once", func(t *testing.T) {
		email := &mockEmailSender{}
		ledger := &fakeReactivationLedger{state: map[string]string{key: reactivationSending}, onHeld: heldFor(3, "")}
		if err := newDispatcher(email, ledger).Handle(context.Background(), rec); err != nil {
			t.Fatal(err)
		}
		if len(email.calls) != 1 || ledger.state[key] != reactivationSent {
			t.Errorf("sent=%d state=%q, want one send recorded as sent", len(email.calls), ledger.state[key])
		}
	})

	t.Run("the other attempt finishes: not sent again", func(t *testing.T) {
		email := &mockEmailSender{}
		ledger := &fakeReactivationLedger{state: map[string]string{key: reactivationSending}, onHeld: heldFor(2, reactivationSent)}
		if err := newDispatcher(email, ledger).Handle(context.Background(), rec); err != nil {
			t.Fatal(err)
		}
		if len(email.calls) != 0 {
			t.Errorf("sent=%d, want none", len(email.calls))
		}
	})

	t.Run("shutdown while waiting: retried, not sent", func(t *testing.T) {
		email := &mockEmailSender{}
		ctx, cancel := context.WithCancel(context.Background())
		ledger := &fakeReactivationLedger{state: map[string]string{key: reactivationSending},
			onHeld: func(map[string]string, string) { cancel() }}
		if err := newDispatcher(email, ledger).Handle(ctx, rec); !errors.Is(err, context.Canceled) {
			t.Errorf("err=%v, want context.Canceled", err)
		}
		if len(email.calls) != 0 || ledger.state[key] != reactivationSending {
			t.Errorf("sent=%d state=%q, want no send and the reservation untouched", len(email.calls), ledger.state[key])
		}
	})
}

// The send is cut off well inside its reservation, so a delivery waiting on
// that reservation never sees it expire while this attempt is still sending.
func TestDispatcher_ProjectReactivated_SendIsBoundedInsideTheReservation(t *testing.T) {
	if reactivationSendTimeout+reactivationWaitInterval >= reactivationSendingTTL {
		t.Fatalf("send timeout %v (+ poll %v) must end before the reservation's %v expiry",
			reactivationSendTimeout, reactivationWaitInterval, reactivationSendingTTL)
	}
	email := &deadlineEmailSender{mockEmailSender: &mockEmailSender{}}
	d := newTestDispatcher(email, &mockGoogleChatSender{}, &mockCallSender{}).
		WithACPReactivation(nil, []string{"@example.com"}).
		WithACPReactivationLedger(&fakeReactivationLedger{state: map[string]string{}})
	if err := d.Handle(context.Background(), reactivatedRecord(`["renewal"]`, `["owner@example.com"]`)); err != nil {
		t.Fatal(err)
	}
	latest := time.Now().Add(reactivationSendTimeout)
	if len(email.calls) != 1 {
		t.Fatalf("sent=%d", len(email.calls))
	}
	if !email.hasDeadline || email.deadline.After(latest) {
		t.Errorf("send deadline=%v set=%v, want within %v", email.deadline, email.hasDeadline, reactivationSendTimeout)
	}
}

// deadlineEmailSender records the deadline of the context each send got.
type deadlineEmailSender struct {
	*mockEmailSender
	deadline    time.Time
	hasDeadline bool
}

func (s *deadlineEmailSender) SendEmail(ctx context.Context, to, cc, bcc, replyTo []string, subject, htmlBody string, attachments []notifications.EmailAttachment) error {
	s.deadline, s.hasDeadline = ctx.Deadline()
	return s.mockEmailSender.SendEmail(ctx, to, cc, bcc, replyTo, subject, htmlBody, attachments)
}

// A concurrent delivery of the same record returns nil without sending: an
// error would be retried after the winner released the claim, and send again.
func TestDispatcher_ProjectReactivated_ConcurrentDeliverySendsOnce(t *testing.T) {
	email := &mockEmailSender{block: make(chan struct{})}
	d := newTestDispatcher(email, &mockGoogleChatSender{}, &mockCallSender{}).WithACPReactivation(nil, []string{"@example.com"})
	rec := reactivatedRecord(`["renewal"]`, `["owner@example.com"]`)
	done := make(chan error, 1)
	go func() { done <- d.Handle(context.Background(), rec) }()
	// Wait until the first call holds the claim.
	for !d.claimedForTest(recordBaseKey(rec) + "/project-reactivated") {
		runtime.Gosched()
	}
	if err := d.Handle(context.Background(), rec); err != nil {
		t.Errorf("the losing delivery returned %v, which would be retried", err)
	}
	close(email.block)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if len(email.calls) != 1 {
		t.Errorf("sent=%d, want 1", len(email.calls))
	}
}

// Recipients that are not addresses, or not internal, are dropped and the
// rest still get the email; with none left the CC lists get it in To.
func TestDispatcher_ProjectReactivated_RecipientsAreFilteredNotRejected(t *testing.T) {
	email := &mockEmailSender{}
	d := newTestDispatcher(email, &mockGoogleChatSender{}, &mockCallSender{}).WithACPReactivation(reactivatedCC, []string{"@example.com"})
	rec := reactivatedRecord(`["renewal"]`, `["owner@example.com","Tech Owner","tech@customer.example","OWNER@example.com"]`)
	if err := d.Handle(context.Background(), rec); err != nil {
		t.Fatal(err)
	}
	if len(email.calls) != 1 || !reflect.DeepEqual(email.calls[0].to, []string{"owner@example.com"}) {
		t.Fatalf("to = %v, want only the internal, well-formed address once", email.calls)
	}

	email = &mockEmailSender{}
	d = newTestDispatcher(email, &mockGoogleChatSender{}, &mockCallSender{}).WithACPReactivation(reactivatedCC, []string{"@example.com"})
	if err := d.Handle(context.Background(), reactivatedRecord(`["renewal"]`, `["tech@customer.example"]`)); err != nil {
		t.Fatal(err)
	}
	if len(email.calls) != 1 || !reflect.DeepEqual(email.calls[0].to, reactivatedCC) || email.calls[0].cc != nil {
		t.Errorf("with no internal recipient the CC lists must be in To: %+v", email.calls)
	}
}

// The crash this event's ledger exists for, driven through Handle with both
// duplicate checks on one Redis: an attempt took Handle's record-level claim
// and the ledger reservation, then the pod died before sending. The
// redelivery seconds later must not be skipped by the record-level claim
// (ownsItsDedup): it waits out the dead attempt's reservation and sends. A
// later redelivery is stopped by the ledger.
func TestDispatcher_ProjectReactivated_CrashThenRedeliverSendsOnce(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	rec := reactivatedRecord(`["renewal"]`, `["owner@example.com"]`)
	key := reactivatedTestProjectID + "/2026-10-29T09:30:00Z"

	// What the crashed attempt left behind.
	mr.Set(durableDedupKeyPrefix+recordBaseKey(rec), "1")
	mr.SetTTL(durableDedupKeyPrefix+recordBaseKey(rec), durableDedupInProgressTTL)
	mr.Set(reactivationKeyPrefix+key, reactivationSending+"crashed-attempt")
	mr.SetTTL(reactivationKeyPrefix+key, reactivationSendingTTL)

	email := &mockEmailSender{}
	d := newTestDispatcher(email, &mockGoogleChatSender{}, &mockCallSender{}).
		WithACPReactivation(nil, []string{"@example.com"}).
		WithACPReactivationLedger(NewRedisReactivationLedger(rdb)).
		WithDurableDedup(rdb)
	d.acpReactivationWaitFor, d.acpReactivationPoll = 5*time.Second, 10*time.Millisecond
	// The dead attempt's reservation expires while the redelivery waits.
	go func() {
		time.Sleep(50 * time.Millisecond)
		mr.FastForward(reactivationSendingTTL + time.Second)
	}()

	if err := d.Handle(context.Background(), rec); err != nil {
		t.Fatalf("redelivery: %v", err)
	}
	if len(email.calls) != 1 {
		t.Fatalf("emails sent = %d, want 1: the redelivery after the crash must send", len(email.calls))
	}
	if v, _ := mr.Get(reactivationKeyPrefix + key); v != reactivationSent {
		t.Errorf("ledger = %q, want sent", v)
	}
	if err := d.Handle(context.Background(), rec); err != nil || len(email.calls) != 1 {
		t.Errorf("second redelivery: err=%v sent=%d, want skipped by the ledger", err, len(email.calls))
	}
}

// Debug mode sends to the debug recipients and leaves the ledger alone, so a
// test send is never recorded as the real notice.
func TestDispatcher_ProjectReactivated_DebugModeLeavesTheLedgerAlone(t *testing.T) {
	email := &mockEmailSender{}
	ledger := &fakeReactivationLedger{state: map[string]string{}}
	d := NewDispatcher(email, &mockGoogleChatSender{}, &mockCallSender{}, &mockLinkResolver{}, true, true,
		[]string{"tester@example.com"}, true, "", nil).
		WithACPReactivation(nil, []string{"@example.com"}).WithACPReactivationLedger(ledger)
	if err := d.Handle(context.Background(), reactivatedRecord(`["renewal"]`, `["owner@example.com"]`)); err != nil {
		t.Fatal(err)
	}
	if len(email.calls) != 1 || len(ledger.state) != 0 {
		t.Errorf("sent=%d ledger=%v, want one test send and nothing recorded", len(email.calls), ledger.state)
	}
}

// Every internal domain starts with "@", however it is configured, so
// "wso2.com" cannot admit a lookalike such as "user@notwso2.com"; with none
// configured only @wso2.com is internal.
func TestInternalDomainSuffixes(t *testing.T) {
	tests := []struct {
		in   []string
		want []string
	}{
		{nil, []string{"@wso2.com"}},
		{[]string{" ", ""}, []string{"@wso2.com"}},
		{[]string{"@wso2.com"}, []string{"@wso2.com"}},
		{[]string{"wso2.com", " Example.ORG "}, []string{"@wso2.com", "@example.org"}},
	}
	for _, tt := range tests {
		if got := internalDomainSuffixes(tt.in); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("internalDomainSuffixes(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
	d := newTestDispatcher(&mockEmailSender{}, &mockGoogleChatSender{}, &mockCallSender{}).WithACPReactivation(nil, []string{"example.com"})
	got := d.reactivationRecipients(context.Background(), []string{"owner@example.com", "user@notexample.com"}, nil)
	if len(got) != 1 || got[0] != "owner@example.com" {
		t.Errorf("recipients = %v, want only owner@example.com", got)
	}
}

// With two internal domains configured an address in either is kept, and
// any other domain or lookalike is dropped.
func TestReactivationRecipients_SeveralInternalDomains(t *testing.T) {
	d := newTestDispatcher(&mockEmailSender{}, &mockGoogleChatSender{}, &mockCallSender{}).
		WithACPReactivation(nil, []string{"@example.com", "example.org"})
	got := d.reactivationRecipients(context.Background(),
		[]string{"owner@example.com", "renewals@Example.ORG", "tech@customer.example", "user@notexample.org"}, nil)
	if want := []string{"owner@example.com", "renewals@Example.ORG"}; !reflect.DeepEqual(got, want) {
		t.Errorf("recipients = %v, want %v", got, want)
	}
}
