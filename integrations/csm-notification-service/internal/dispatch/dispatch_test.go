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
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/chataudience"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/escalation"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/eventbus"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/events"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/inlineimages"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/notifications"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/recipientlinks"
)

// fakeDurableDedup is a durableDedup test double backed by a plain map —
// mirrors a real Redis SETNX/SET/DEL closely enough for Handle's own
// durable claim logic, with no real Redis needed. setNXErr/setErr/delErr
// simulate a transient Redis failure on the next matching call only, then
// clear themselves — enough to test the fail-open path without permanently
// breaking every later call in the same test. Unlike a real Redis TTL, this
// fake never expires a key on its own — tests that need to simulate a
// durableDedupInProgressTTL expiry do so by calling expire directly.
type fakeDurableDedup struct {
	mu                             sync.Mutex
	claimed                        map[string]bool
	setNXErr                       error
	setErr                         error
	delErr                         error
	setNXCalls, setCalls, delCalls int
}

func newFakeDurableDedup() *fakeDurableDedup {
	return &fakeDurableDedup{claimed: map[string]bool{}}
}

func (f *fakeDurableDedup) SetNX(ctx context.Context, key string, _ any, _ time.Duration) *redis.BoolCmd {
	cmd := redis.NewBoolCmd(ctx)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.setNXCalls++
	if f.setNXErr != nil {
		cmd.SetErr(f.setNXErr)
		f.setNXErr = nil
		return cmd
	}
	if f.claimed[key] {
		cmd.SetVal(false)
		return cmd
	}
	f.claimed[key] = true
	cmd.SetVal(true)
	return cmd
}

func (f *fakeDurableDedup) Set(ctx context.Context, key string, _ any, _ time.Duration) *redis.StatusCmd {
	cmd := redis.NewStatusCmd(ctx)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.setCalls++
	if f.setErr != nil {
		cmd.SetErr(f.setErr)
		f.setErr = nil
		return cmd
	}
	f.claimed[key] = true
	cmd.SetVal("OK")
	return cmd
}

// expire simulates a real Redis TTL firing for key — this fake has no
// background expiry of its own, so a test exercising "the in-progress claim
// already expired" calls this directly instead of sleeping.
func (f *fakeDurableDedup) expire(key string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.claimed, key)
}

func (f *fakeDurableDedup) Del(ctx context.Context, keys ...string) *redis.IntCmd {
	cmd := redis.NewIntCmd(ctx)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.delCalls++
	if f.delErr != nil {
		cmd.SetErr(f.delErr)
		f.delErr = nil
		return cmd
	}
	var n int64
	for _, k := range keys {
		if f.claimed[k] {
			delete(f.claimed, k)
			n++
		}
	}
	cmd.SetVal(n)
	return cmd
}

type sentEmail struct {
	from        string
	to          []string
	cc          []string
	bcc         []string
	replyTo     []string
	subject     string
	htmlBody    string
	attachments []notifications.EmailAttachment
}

type mockEmailSender struct {
	err error
	// errFor, when set, overrides err on a per-call basis — lets a test make
	// one recipient group fail while another succeeds, to exercise
	// sendPerGroup's per-group idempotency tracking.
	errFor func(to []string) error
	// mu guards calls — SendEmail is called concurrently by
	// TestDispatcher_Handle_ConcurrentCallsClaimEachChannelOnce, unlike every
	// other test here, which drives Handle sequentially.
	mu    sync.Mutex
	calls []sentEmail
	// block, when non-nil, holds every send open until it is closed, so a
	// test can have a second Handle call arrive mid-send.
	block chan struct{}
	// onSend, when set, runs as the send completes -- a seam for a test
	// that needs something to happen between the e-mail going out and the
	// step being recorded.
	onSend func()
}

func (m *mockEmailSender) FromAddress() string { return "noreply@wso2.com" }

func (m *mockEmailSender) SendEmail(ctx context.Context, to, cc, bcc, replyTo []string, subject, htmlBody string, attachments []notifications.EmailAttachment) error {
	return m.SendEmailFrom(ctx, "", to, cc, bcc, replyTo, subject, htmlBody, attachments)
}

func (m *mockEmailSender) SendEmailFrom(ctx context.Context, from string, to, cc, bcc, replyTo []string, subject, htmlBody string, attachments []notifications.EmailAttachment) error {
	if m.block != nil {
		<-m.block
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls = append(m.calls, sentEmail{from: from, to: to, cc: cc, bcc: bcc, replyTo: replyTo, subject: subject, htmlBody: htmlBody, attachments: attachments})
	if m.onSend != nil {
		m.onSend()
	}
	if m.errFor != nil {
		return m.errFor(to)
	}
	return m.err
}

type sentCaseCreatedAlert struct {
	audience, severityLabel, severityColor, caseNumber, wso2CaseID, productName, title, team, caseLink string
}

type sentSecurityReportAnalysisAlert struct {
	audience, caseNumber, wso2CaseID, productName, title, team, caseLink string
}

type sentCaseAcknowledgedAlert struct {
	audience, severityLabel, severityColor, caseNumber, wso2CaseID, caseLink, acknowledgerName string
}

type sentSeverityChangedAlert struct {
	audience, oldSeverityLabel, oldSeverityColor, newSeverityLabel, newSeverityColor, caseNumber, wso2CaseID, productName, title, team, caseLink string
}

type sentFrustrationAlert struct {
	audience, caseNumber, wso2CaseID, productName, reason string
	frustrationLevel                                      float64
	caseLink                                              string
}

type mockGoogleChatSender struct {
	err error
	// mu guards calls — see mockEmailSender.mu's doc comment.
	mu                                      sync.Mutex
	caseCreatedCalls                        []sentCaseCreatedAlert
	caseAcknowledgedCalls                   []sentCaseAcknowledgedAlert
	severityChangedCalls                    []sentSeverityChangedAlert
	securityReportAnalysisCalls             []sentSecurityReportAnalysisAlert
	securityReportAnalysisAcknowledgedCalls []sentCaseAcknowledgedAlert
	frustrationCalls                        []sentFrustrationAlert
	srCalls                                 []sentSRAlert
	incidentCreatedCalls                    []sentIncidentCreatedAlert
	incidentAssignedCalls                   []sentIncidentAssignedAlert
	// srBlock, when non-nil, holds every SR send open until it is closed,
	// so a test can have a second Handle call arrive mid-send; srStarted
	// counts SR sends that have begun.
	srBlock   chan struct{}
	srStarted atomic.Int32
	// hasAudienceSpace, when set, backs HasAudienceSpace; nil means every
	// audience is "unconfigured" (false) — same convention as
	// internal/slaengine's own fakeChatSender.
	hasAudienceSpace func(string) bool
}

func (m *mockGoogleChatSender) HasAudienceSpace(audience string) bool {
	if m.hasAudienceSpace != nil {
		return m.hasAudienceSpace(audience)
	}
	return false
}

func (m *mockGoogleChatSender) SendCaseCreatedAlert(ctx context.Context, audience, severityLabel, severityColor, caseNumber, wso2CaseID, productName, title, team, caseLink string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.caseCreatedCalls = append(m.caseCreatedCalls, sentCaseCreatedAlert{audience, severityLabel, severityColor, caseNumber, wso2CaseID, productName, title, team, caseLink})
	return m.err
}

func (m *mockGoogleChatSender) SendSecurityReportAnalysisAlert(ctx context.Context, audience, caseNumber, wso2CaseID, productName, title, team, caseLink string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.securityReportAnalysisCalls = append(m.securityReportAnalysisCalls, sentSecurityReportAnalysisAlert{audience, caseNumber, wso2CaseID, productName, title, team, caseLink})
	return m.err
}

func (m *mockGoogleChatSender) SendCaseAcknowledgedAlert(ctx context.Context, audience, severityLabel, severityColor, caseNumber, wso2CaseID, caseLink, acknowledgerName string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.caseAcknowledgedCalls = append(m.caseAcknowledgedCalls, sentCaseAcknowledgedAlert{audience, severityLabel, severityColor, caseNumber, wso2CaseID, caseLink, acknowledgerName})
	return m.err
}

func (m *mockGoogleChatSender) SendSecurityReportAnalysisAcknowledgedAlert(ctx context.Context, audience, caseNumber, wso2CaseID, caseLink, acknowledgerName string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	// No severity fields on this card — recorded under the same
	// sentCaseAcknowledgedAlert shape with both left blank, so existing
	// assertions distinguishing the two calls can check severityLabel == "".
	m.securityReportAnalysisAcknowledgedCalls = append(m.securityReportAnalysisAcknowledgedCalls, sentCaseAcknowledgedAlert{audience, "", "", caseNumber, wso2CaseID, caseLink, acknowledgerName})
	return m.err
}

func (m *mockGoogleChatSender) SendSeverityChangedAlert(ctx context.Context, audience, oldSeverityLabel, oldSeverityColor, newSeverityLabel, newSeverityColor, caseNumber, wso2CaseID, productName, title, team, caseLink string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.severityChangedCalls = append(m.severityChangedCalls, sentSeverityChangedAlert{audience, oldSeverityLabel, oldSeverityColor, newSeverityLabel, newSeverityColor, caseNumber, wso2CaseID, productName, title, team, caseLink})
	return m.err
}

func (m *mockGoogleChatSender) SendFrustrationAlert(ctx context.Context, audience, caseNumber, wso2CaseID, productName, reason string, frustrationLevel float64, caseLink string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.frustrationCalls = append(m.frustrationCalls, sentFrustrationAlert{audience, caseNumber, wso2CaseID, productName, reason, frustrationLevel, caseLink})
	return m.err
}

// sentSRAlert records one sr.* card send: which method (kind), the audience,
// and the card content (exactly one of the three alerts is set).
type sentSRAlert struct {
	kind     string
	audience string
	created  notifications.SRCreatedAlert
	acked    notifications.SRAcknowledgedAlert
	comment  notifications.SRCustomerCommentAlert
}

func (m *mockGoogleChatSender) recordSR(a sentSRAlert) error {
	m.srStarted.Add(1)
	if m.srBlock != nil {
		<-m.srBlock
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.srCalls = append(m.srCalls, a)
	return m.err
}

func (m *mockGoogleChatSender) SendSRCreatedAlert(ctx context.Context, audience string, a notifications.SRCreatedAlert) error {
	return m.recordSR(sentSRAlert{kind: "created", audience: audience, created: a})
}

func (m *mockGoogleChatSender) SendSRAcknowledgedAlert(ctx context.Context, audience string, a notifications.SRAcknowledgedAlert) error {
	return m.recordSR(sentSRAlert{kind: "acknowledged", audience: audience, acked: a})
}

func (m *mockGoogleChatSender) SendSRCustomerCommentAlert(ctx context.Context, audience string, a notifications.SRCustomerCommentAlert) error {
	return m.recordSR(sentSRAlert{kind: "comment", audience: audience, comment: a})
}

type sentIncidentCreatedAlert struct {
	audience string
	alert    notifications.IncidentCreatedAlert
}

type sentIncidentAssignedAlert struct {
	audience string
	alert    notifications.IncidentAssignedAlert
}

func (m *mockGoogleChatSender) SendIncidentCreatedAlert(ctx context.Context, audience string, a notifications.IncidentCreatedAlert) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.incidentCreatedCalls = append(m.incidentCreatedCalls, sentIncidentCreatedAlert{audience, a})
	return m.err
}

func (m *mockGoogleChatSender) SendIncidentAssignedAlert(ctx context.Context, audience string, a notifications.IncidentAssignedAlert) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.incidentAssignedCalls = append(m.incidentAssignedCalls, sentIncidentAssignedAlert{audience, a})
	return m.err
}

type sentCall struct {
	to, message string
}

type mockCallSender struct {
	err error
	// mu guards calls — see mockEmailSender.mu's doc comment.
	mu    sync.Mutex
	calls []sentCall
}

func (m *mockCallSender) MakeCall(ctx context.Context, to, message string) (notifications.Call, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls = append(m.calls, sentCall{to, message})
	return notifications.Call{}, m.err
}

// mockLinkResolver defaults to resolving every recipient to the same fixed
// link (https://csm.example/cases/<caseID>) so tests that don't care about
// link resolution itself don't need their own resolver setup. linkFor, when
// set, lets a test give different recipients different links (e.g. to
// exercise groupByLink's grouping).
type mockLinkResolver struct {
	linkFor func(email string) string
	err     error

	gotEmails               []string
	gotProjectID, gotCaseID string

	// isCustomer is IsCustomer's canned return, defaulting to false (every
	// existing test's recipients are treated as internal unless a test sets
	// this) — isCustomerErr, if set, is returned instead.
	isCustomer    bool
	isCustomerErr error
}

// IsCustomer returns the mock's canned isCustomer/isCustomerErr — see
// mockLinkResolver's own doc comment. Deliberately simpler than ResolveLinks'
// per-email classification above: no existing test needs more than one fixed
// answer for the single email checkFrustration ever asks about.
func (m *mockLinkResolver) IsCustomer(ctx context.Context, email string) (bool, error) {
	if m.isCustomerErr != nil {
		return false, m.isCustomerErr
	}
	return m.isCustomer, nil
}

// CSMLink mirrors recipientlinks.Resolver.CSMLink's own shape closely enough
// for tests that check the Google Chat alert's portal link — a fixed base
// (no configuration plumbed through this mock) plus the caseID.
func (m *mockLinkResolver) CSMLink(caseID string) string {
	return "https://csm.example/cases/" + caseID
}

// CustomerLink mirrors recipientlinks.Resolver.CustomerLink's shape.
func (m *mockLinkResolver) CustomerLink(projectID, caseID string) string {
	return "https://customer.example/projects/" + projectID + "/support/cases/" + caseID
}

// ChangeRequestLink mirrors the real resolver's audience split: a customer
// notice links into the customer portal, under the project; everyone else
// links into the CSM portal.
func (m *mockLinkResolver) OutageLink(outageID string) string {
	return "https://csm.example/operations/outages/" + outageID
}

func (m *mockLinkResolver) ApprovalLink(approvalID string) string {
	return "https://csm.example/approvals/" + approvalID
}

func (m *mockLinkResolver) PortalHomeLink(audience string) string {
	if audience == "customer" {
		return "https://customer.example"
	}
	return "https://csm.example"
}

func (m *mockLinkResolver) ProjectLink(projectID string) string {
	return "https://csm.example/customers/projects/" + projectID
}

func (m *mockLinkResolver) IncidentLink(incidentID string) string {
	return "https://csm.example/operations/incidents/" + incidentID
}

func (m *mockLinkResolver) ServiceRequestLink(caseID string) string {
	return "https://csm.example/operations/service-requests/" + caseID
}

func (m *mockLinkResolver) ChangeRequestLink(audience, changeRequestID, projectID string) string {
	if audience == "customer" && projectID != "" {
		return "https://customer.example/projects/" + projectID + "/operations/change-requests/" + changeRequestID
	}
	return "https://csm.example/operations/change-requests/" + changeRequestID
}

func (m *mockLinkResolver) ResolveLinks(ctx context.Context, emails []string, projectID, caseID string) ([]recipientlinks.RecipientLink, error) {
	m.gotEmails = emails
	m.gotProjectID = projectID
	m.gotCaseID = caseID
	if m.err != nil {
		return nil, m.err
	}
	links := make([]recipientlinks.RecipientLink, len(emails))
	for i, email := range emails {
		link := "https://csm.example/cases/" + caseID
		if m.linkFor != nil {
			link = m.linkFor(email)
		}
		links[i] = recipientlinks.RecipientLink{Email: email, CaseLink: link}
	}
	return links, nil
}

const testRecipient = "test-recipient@example.com"

func newTestDispatcher(email emailSender, chat googleChatSender, call callSender) *Dispatcher {
	return NewDispatcher(email, chat, call, &mockLinkResolver{}, true, false, nil, true, "", nil)
}

// mockFullContentFetcher is a hand-written fake for fullContentFetcher —
// the truncated-event re-fetch handleCaseCreated/handleCommentAdded make
// when a payload's Description/CaseComment was stripped of an embedded
// base64 image. descriptionErr/commentErr simulate the fetch itself failing
// (e.g. entity-service unreachable), which the real dispatcher must fall
// back from rather than fail or drop the notification over.
type mockFullContentFetcher struct {
	mu             sync.Mutex
	description    string
	descriptionErr error
	comment        string
	commentErr     error
	caseCalls      []string
	commentCalls   []string
}

func (m *mockFullContentFetcher) GetCaseDescription(_ context.Context, caseID string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.caseCalls = append(m.caseCalls, caseID)
	if m.descriptionErr != nil {
		return "", m.descriptionErr
	}
	return m.description, nil
}

func (m *mockFullContentFetcher) GetCommentContent(_ context.Context, commentID string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.commentCalls = append(m.commentCalls, commentID)
	if m.commentErr != nil {
		return "", m.commentErr
	}
	return m.comment, nil
}

func TestDispatcher_Handle_CaseCreated(t *testing.T) {
	mock := &mockEmailSender{}
	chat := &mockGoogleChatSender{}
	d := newTestDispatcher(mock, chat, &mockCallSender{})

	record := eventbus.Record{Value: []byte(`{"type":"case.created","entityId":"CASE-1","payload":{"reporterName":"Reporter","projectName":"Proj","projectId":"PROJ-1","caseId":"CASE-1","caseTitle":"Something broke","caseType":"Incident","priority":"P3","product":"api-manager","createdAt":"2026-01-01","description":"desc","recipients":["test-recipient@example.com"]}}`)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(mock.calls) != 1 {
		t.Fatalf("expected 1 email sent, got %d", len(mock.calls))
	}
	got := mock.calls[0]
	if len(got.to) != 1 || got.to[0] != testRecipient {
		t.Errorf("to = %v, want [%s]", got.to, testRecipient)
	}
	if !strings.Contains(got.subject, "Something broke") {
		t.Errorf("subject = %q, want it to contain the case title", got.subject)
	}
	if !strings.Contains(got.htmlBody, "Something broke") {
		t.Error("htmlBody does not contain the case title")
	}

	if len(chat.caseCreatedCalls) != 1 {
		t.Fatalf("expected 1 Google Chat alert sent, got %d", len(chat.caseCreatedCalls))
	}
	gotChat := chat.caseCreatedCalls[0]
	if gotChat.title != "Something broke" || gotChat.caseLink != "https://csm.example/cases/CASE-1" {
		t.Errorf("unexpected SendCaseCreatedAlert args: %+v", gotChat)
	}
}

// TestDispatcher_Handle_CaseCreated_TruncatedDescription_FetchesFullContentForEmail
// is the regression guard for the fix to a real production bug: a case
// description with an embedded base64 image blew past Event Hub's
// per-message size limit and silently failed the whole case.created
// publish. entity-service now strips the image and sets
// descriptionTruncated — this asserts the dispatcher notices that flag and
// fetches the full, original description (images included) for the email
// instead of sending the stripped placeholder, calling the fetcher exactly
// once regardless of how many recipient-link groups the event resolves to.
func TestDispatcher_Handle_CaseCreated_TruncatedDescription_FetchesFullContentForEmail(t *testing.T) {
	mock := &mockEmailSender{}
	fetcher := &mockFullContentFetcher{description: `<p>Full description</p><img src="data:image/png;base64,realImageData">`}
	d := newTestDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{}).WithFullContentFetcher(fetcher)

	record := eventbus.Record{Value: []byte(`{"type":"case.created","entityId":"CASE-1","payload":{"reporterName":"Reporter","projectName":"Proj","projectId":"PROJ-1","caseId":"CASE-1","caseTitle":"Something broke","caseType":"CASE","priority":"HIGH","product":"api-manager","createdAt":"2026-01-01","description":"[Image not available in this notification]","descriptionTruncated":true,"recipients":["test-recipient@example.com"]}}`)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(fetcher.caseCalls) != 1 || fetcher.caseCalls[0] != "CASE-1" {
		t.Fatalf("expected GetCaseDescription called exactly once with CASE-1, got %v", fetcher.caseCalls)
	}
	if len(mock.calls) != 1 {
		t.Fatalf("expected 1 email sent, got %d", len(mock.calls))
	}
	if strings.Contains(mock.calls[0].htmlBody, "not available") {
		t.Error("expected the email to show the fetched full description, not the stripped placeholder")
	}
	if !strings.Contains(mock.calls[0].htmlBody, "Full description") {
		t.Error("expected the email to contain the fetched full description's text")
	}
}

// TestDispatcher_Handle_CaseCreated_TruncatedDescription_FetchFailureFallsBackToStrippedContent
// verifies that a failed re-fetch degrades the email's content, never its
// delivery: the notification must still send, using the (already safe)
// stripped placeholder, rather than failing or dropping the record.
func TestDispatcher_Handle_CaseCreated_TruncatedDescription_FetchFailureFallsBackToStrippedContent(t *testing.T) {
	mock := &mockEmailSender{}
	fetcher := &mockFullContentFetcher{descriptionErr: errors.New("entity-service unreachable")}
	d := newTestDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{}).WithFullContentFetcher(fetcher)

	record := eventbus.Record{Value: []byte(`{"type":"case.created","entityId":"CASE-1","payload":{"reporterName":"Reporter","projectName":"Proj","projectId":"PROJ-1","caseId":"CASE-1","caseTitle":"Something broke","caseType":"CASE","priority":"HIGH","product":"api-manager","createdAt":"2026-01-01","description":"[Image not available in this notification]","descriptionTruncated":true,"recipients":["test-recipient@example.com"]}}`)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v, want the notification to still send despite the failed re-fetch", err)
	}
	if len(mock.calls) != 1 {
		t.Fatalf("expected 1 email still sent, got %d", len(mock.calls))
	}
	if !strings.Contains(mock.calls[0].htmlBody, "not available") {
		t.Error("expected the email to fall back to the stripped placeholder text")
	}
}

// TestDispatcher_Handle_CaseCreated_NotTruncated_NeverFetches verifies the
// common, unremarkable case (no embedded image, descriptionTruncated unset)
// never pays the extra entity-service round trip.
func TestDispatcher_Handle_CaseCreated_NotTruncated_NeverFetches(t *testing.T) {
	mock := &mockEmailSender{}
	fetcher := &mockFullContentFetcher{description: "should never be used"}
	d := newTestDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{}).WithFullContentFetcher(fetcher)

	record := eventbus.Record{Value: []byte(`{"type":"case.created","entityId":"CASE-1","payload":{"reporterName":"Reporter","projectName":"Proj","projectId":"PROJ-1","caseId":"CASE-1","caseTitle":"Something broke","caseType":"CASE","priority":"HIGH","product":"api-manager","createdAt":"2026-01-01","description":"ordinary description","recipients":["test-recipient@example.com"]}}`)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(fetcher.caseCalls) != 0 {
		t.Errorf("expected no fetch when descriptionTruncated is unset, got %d call(s)", len(fetcher.caseCalls))
	}
	if !strings.Contains(mock.calls[0].htmlBody, "ordinary description") {
		t.Error("expected the email to contain the untouched description")
	}
}

// TestDispatcher_Handle_CaseCreated_NonCaseTypesSkipChatButStillEmail verifies
// handleCaseCreated's CaseType gate: every non-"CASE" type that gets no Chat
// alert at all (engagement, service_request, announcement) sends neither
// SendCaseCreatedAlert nor SendSecurityReportAnalysisAlert — explicit
// product direction, those types notify their audience by email only —
// while the email reaction is unaffected. security_report_analysis is
// deliberately NOT in this list any more — it does get a Chat alert now,
// just a dedicated one; see
// TestDispatcher_Handle_CaseCreated_SecurityReportAnalysisGetsDedicatedChatCard.
func TestDispatcher_Handle_CaseCreated_NonCaseTypesSkipChatButStillEmail(t *testing.T) {
	for _, caseType := range []string{"ENGAGEMENT", "SERVICE_REQUEST", "ANNOUNCEMENT"} {
		t.Run(caseType, func(t *testing.T) {
			email := &mockEmailSender{}
			chat := &mockGoogleChatSender{}
			d := newTestDispatcher(email, chat, &mockCallSender{})

			record := eventbus.Record{Value: []byte(`{"type":"case.created","entityId":"CASE-1","payload":{"reporterName":"Reporter","projectName":"Proj","projectId":"PROJ-1","caseId":"CASE-1","caseTitle":"Something broke","caseType":"` + caseType + `","priority":"","product":"api-manager","createdAt":"2026-01-01","description":"desc","recipients":["test-recipient@example.com"]}}`)}

			if err := d.Handle(context.Background(), record); err != nil {
				t.Fatalf("Handle() error = %v", err)
			}

			if len(chat.caseCreatedCalls) != 0 {
				t.Errorf("expected SendCaseCreatedAlert NOT to be called for a %s case, got %d call(s)", caseType, len(chat.caseCreatedCalls))
			}
			if len(chat.securityReportAnalysisCalls) != 0 {
				t.Errorf("expected SendSecurityReportAnalysisAlert NOT to be called for a %s case, got %d call(s)", caseType, len(chat.securityReportAnalysisCalls))
			}
			if len(email.calls) != 1 {
				t.Errorf("expected the email reaction to still fire for a %s case, got %d call(s)", caseType, len(email.calls))
			}
		})
	}
}

// TestDispatcher_Handle_CaseCreated_SecurityReportAnalysisGetsDedicatedChatCard
// verifies a security_report_analysis case.created now posts a Chat alert —
// previously excluded alongside engagement/service_request/announcement —
// through the dedicated SendSecurityReportAnalysisAlert card (no severity
// line), never the plain SendCaseCreatedAlert one, alongside its usual email
// reaction.
func TestDispatcher_Handle_CaseCreated_SecurityReportAnalysisGetsDedicatedChatCard(t *testing.T) {
	email := &mockEmailSender{}
	chat := &mockGoogleChatSender{}
	d := newTestDispatcher(email, chat, &mockCallSender{})

	record := eventbus.Record{Value: []byte(`{"type":"case.created","entityId":"CASE-1","payload":{"reporterName":"Reporter","projectName":"Proj","projectId":"PROJ-1","caseId":"CASE-1","caseNumber":"CS0001001","wso2CaseId":"WSO2-1000","caseTitle":"Something broke","caseType":"SECURITY_REPORT_ANALYSIS","priority":"","product":"api-manager","team":"Team Nova","createdAt":"2026-01-01","description":"desc","recipients":["test-recipient@example.com"]}}`)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}

	if len(chat.caseCreatedCalls) != 0 {
		t.Errorf("expected SendCaseCreatedAlert NOT to be called for a security_report_analysis case, got %d call(s)", len(chat.caseCreatedCalls))
	}
	if len(chat.securityReportAnalysisCalls) != 1 {
		t.Fatalf("expected 1 SendSecurityReportAnalysisAlert call, got %d", len(chat.securityReportAnalysisCalls))
	}
	got := chat.securityReportAnalysisCalls[0]
	if got.audience != chataudience.IncidentMonitor || got.caseNumber != "CS0001001" || got.wso2CaseID != "WSO2-1000" ||
		got.productName != "api-manager" || got.team != "Team Nova" {
		t.Errorf("unexpected SendSecurityReportAnalysisAlert args: %+v", got)
	}
	if len(email.calls) != 1 {
		t.Errorf("expected the email reaction to still fire, got %d call(s)", len(email.calls))
	}
}

// TestDispatcher_Handle_CaseCreated_LowSeveritySkipsChatButStillEmail verifies
// a LOW/S4-severity "case" sends no Google Chat alert — S4 is WSO2's own
// best-efforts support tier and doesn't warrant one — while the email
// reaction still fires normally, and a non-LOW severity is unaffected.
func TestDispatcher_Handle_CaseCreated_LowSeveritySkipsChatButStillEmail(t *testing.T) {
	testCases := []struct {
		name     string
		priority string
		wantChat bool
	}{
		{"LOW skips chat", "LOW", false},
		{"lowercase low still matches (case-insensitive)", "low", false},
		{"HIGH still sends chat", "HIGH", true},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			email := &mockEmailSender{}
			chat := &mockGoogleChatSender{}
			d := newTestDispatcher(email, chat, &mockCallSender{})

			record := eventbus.Record{Value: []byte(`{"type":"case.created","entityId":"C-1","payload":{"reporterName":"Reporter","projectName":"Proj","projectId":"PROJ-1","caseId":"C-1","caseTitle":"Something broke","caseType":"CASE","priority":"` + tc.priority + `","product":"api-manager","createdAt":"2026-01-01","description":"desc","recipients":["test-recipient@example.com"]}}`)}

			if err := d.Handle(context.Background(), record); err != nil {
				t.Fatalf("Handle() error = %v", err)
			}

			gotChat := len(chat.caseCreatedCalls) > 0
			if gotChat != tc.wantChat {
				t.Errorf("SendCaseCreatedAlert called = %v, want %v", gotChat, tc.wantChat)
			}
			if len(email.calls) != 1 {
				t.Errorf("expected the email reaction to still fire, got %d call(s)", len(email.calls))
			}
		})
	}
}

// TestDispatcher_Handle_CaseCreated_EmailShowsHumanReadableCaseType verifies
// the "Case Type" row in the case-created email shows a reader-friendly
// label (e.g. "Security Report Analysis"), not entity-service's raw
// UPPER_SNAKE_CASE wire value — a real reported issue where a recipient saw
// "SECURITY_REPORT_ANALYSIS" verbatim in their inbox.
func TestDispatcher_Handle_CaseCreated_EmailShowsHumanReadableCaseType(t *testing.T) {
	testCases := []struct {
		wire  string
		label string
	}{
		{"CASE", "Case"},
		{"ENGAGEMENT", "Engagement"},
		{"SERVICE_REQUEST", "Service Request"},
		{"SECURITY_REPORT_ANALYSIS", "Security Report Analysis"},
		{"ANNOUNCEMENT", "Announcement"},
	}
	for _, tc := range testCases {
		t.Run(tc.wire, func(t *testing.T) {
			email := &mockEmailSender{}
			d := newTestDispatcher(email, &mockGoogleChatSender{}, &mockCallSender{})

			// entityId/caseId deliberately avoid the substring "CASE" (unlike
			// this file's other fixtures), so the "no raw wire value" check
			// below can't false-positive against it when tc.wire is "CASE".
			record := eventbus.Record{Value: []byte(`{"type":"case.created","entityId":"C-1","payload":{"reporterName":"Reporter","projectName":"Proj","projectId":"PROJ-1","caseId":"C-1","caseTitle":"Something broke","caseType":"` + tc.wire + `","priority":"","product":"api-manager","createdAt":"2026-01-01","description":"desc","recipients":["test-recipient@example.com"]}}`)}

			if err := d.Handle(context.Background(), record); err != nil {
				t.Fatalf("Handle() error = %v", err)
			}
			if len(email.calls) != 1 {
				t.Fatalf("expected 1 email sent, got %d", len(email.calls))
			}
			body := email.calls[0].htmlBody
			if !strings.Contains(body, tc.label) {
				t.Errorf("rendered email doesn't contain the human-readable label %q", tc.label)
			}
			if strings.Contains(body, tc.wire) {
				t.Errorf("rendered email still contains the raw wire value %q", tc.wire)
			}
		})
	}
}

// TestDispatcher_Handle_CaseCreated_ChatFailureStillSendsEmail verifies the
// two reactions are independent, the same as
// TestDispatcher_Handle_IncidentCreated_ChatFailureStillPlacesCall.
func TestDispatcher_Handle_CaseCreated_ChatFailureStillSendsEmail(t *testing.T) {
	mock := &mockEmailSender{}
	chat := &mockGoogleChatSender{err: errors.New("webhook unreachable")}
	d := newTestDispatcher(mock, chat, &mockCallSender{})

	record := eventbus.Record{Value: []byte(`{"type":"case.created","entityId":"CASE-1","payload":{"reporterName":"Reporter","projectName":"Proj","projectId":"PROJ-1","caseId":"CASE-1","caseTitle":"Something broke","caseType":"Incident","priority":"P3","product":"api-manager","createdAt":"2026-01-01","description":"desc","recipients":["test-recipient@example.com"]}}`)}

	if err := d.Handle(context.Background(), record); err == nil {
		t.Fatal("expected the chat error to propagate")
	}
	if len(mock.calls) != 1 {
		t.Fatal("expected the email to still be sent despite the chat failure")
	}
}

// TestDispatcher_Handle_CaseCreated_RetryDoesNotResendSucceededChatAlert is a
// regression test for a real production incident: a case.created record
// whose email step keeps failing exhausts eventbus.Consumer's 3 main-topic
// attempts and gets dead-lettered — same Value, but a brand new
// topic/partition/offset (see cmd/server/main.go's OnExhausted and
// recordBaseKey's own doc comment) — then goes through the DLQ topic's own
// 3 attempts. The already-succeeded Chat alert must be sent exactly once
// across all 6 attempts, on both topics — not resent once the DLQ takes
// over, which is exactly the bug this reproduces: an earlier version keyed
// idempotency off Kafka coordinates and force-forgot on the main topic's
// own IsFinalAttempt, so the DLQ's first attempt saw an unclaimed key and
// reposted the alert.
func TestDispatcher_Handle_CaseCreated_RetryDoesNotResendSucceededChatAlert(t *testing.T) {
	mock := &mockEmailSender{err: errors.New("email service unreachable")}
	chat := &mockGoogleChatSender{}
	d := newTestDispatcher(mock, chat, &mockCallSender{})

	value := []byte(`{"type":"case.created","entityId":"CASE-1","payload":{"reporterName":"Reporter","projectName":"Proj","projectId":"PROJ-1","caseId":"CASE-1","caseTitle":"Something broke","caseType":"Incident","priority":"P3","product":"api-manager","createdAt":"2026-01-01","description":"desc","recipients":["test-recipient@example.com"]}}`)

	mainRecord := eventbus.Record{Topic: "case-events", Partition: 1, Offset: 42, Value: value}
	for attempt := 1; attempt <= 3; attempt++ {
		// NoMoreRetries stays false throughout: the main topic's own
		// OnExhausted dead-letters on exhaustion, so there is always one
		// more tier of attempts coming for this content, even on the main
		// topic's own last attempt.
		mainRecord.IsFinalAttempt = attempt == 3
		if err := d.Handle(context.Background(), mainRecord); err == nil {
			t.Fatalf("main attempt %d: expected the email error to still propagate", attempt)
		}
	}
	if len(chat.caseCreatedCalls) != 1 {
		t.Fatalf("chat sent %d times across 3 main-topic attempts, want exactly 1", len(chat.caseCreatedCalls))
	}
	if len(d.done) == 0 {
		t.Fatal("done map is empty after the main topic's final attempt — the Chat claim must survive to protect the upcoming DLQ delivery")
	}

	// Same content, dead-lettered: new topic/partition/offset, identical
	// Value — recordBaseKey must resolve to the same key as mainRecord's.
	dlqRecord := eventbus.Record{Topic: "case-events-dlq", Partition: 0, Offset: 99, Value: value}
	for attempt := 1; attempt <= 3; attempt++ {
		dlqRecord.IsFinalAttempt = attempt == 3
		dlqRecord.NoMoreRetries = attempt == 3 // the DLQ topic's Consumer has no OnExhausted of its own.
		if err := d.Handle(context.Background(), dlqRecord); err == nil {
			t.Fatalf("dlq attempt %d: expected the email error to still propagate", attempt)
		}
	}

	if len(chat.caseCreatedCalls) != 1 {
		t.Errorf("chat sent %d times across main+DLQ attempts, want exactly 1 (the DLQ redelivery must not resend an already-succeeded Chat alert)", len(chat.caseCreatedCalls))
	}
	if len(mock.calls) != 6 {
		t.Errorf("email attempted %d times across main+DLQ attempts, want 6 (3 main + 3 DLQ, the genuinely failing channel should keep retrying on both)", len(mock.calls))
	}
	if len(d.done) != 0 {
		t.Errorf("done map should be empty after the DLQ's own final attempt, has %d entries (leaked tracking for a channel that never succeeded anywhere)", len(d.done))
	}
}

// TestDispatcher_Handle_CaseCreated_ForgetsAfterFullSuccess is a regression
// test for the other direction: once both the email and the Chat alert
// succeed, the tracking entry must not leak forever, and a later,
// unrelated record must not be affected by stale tracking.
func TestDispatcher_Handle_CaseCreated_ForgetsAfterFullSuccess(t *testing.T) {
	mock := &mockEmailSender{}
	chat := &mockGoogleChatSender{}
	d := newTestDispatcher(mock, chat, &mockCallSender{})

	record := eventbus.Record{Topic: "case-events", Partition: 1, Offset: 42, Value: []byte(`{"type":"case.created","entityId":"CASE-1","payload":{"reporterName":"Reporter","projectName":"Proj","projectId":"PROJ-1","caseId":"CASE-1","caseTitle":"Something broke","caseType":"Incident","priority":"P3","product":"api-manager","createdAt":"2026-01-01","description":"desc","recipients":["test-recipient@example.com"]}}`)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(d.done) != 0 {
		t.Errorf("done map should be empty after full success, has %d entries", len(d.done))
	}
}

// TestDispatcher_Handle_EmailDebugMode_RedirectsToConfiguredRecipients
// verifies EMAIL_DEBUG_MODE: Handle still succeeds and still resolves
// recipient links against the event's real recipients (a broken link
// resolver should still surface as an error, debug mode or not), but
// SendEmail is called with emailDebugRecipients instead of the real
// resolved recipients.
func TestDispatcher_Handle_EmailDebugMode_RedirectsToConfiguredRecipients(t *testing.T) {
	mock := &mockEmailSender{}
	links := &mockLinkResolver{}
	debugRecipients := []string{"debug-1@example.com", "debug-2@example.com"}
	d := NewDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{}, links, true, true, debugRecipients, true, "", nil)

	record := eventbus.Record{Value: []byte(`{"type":"case.created","entityId":"CASE-1","payload":{"reporterName":"Reporter","projectName":"Proj","projectId":"PROJ-1","caseId":"CASE-1","caseTitle":"Something broke","caseType":"Incident","priority":"P3","createdAt":"2026-01-01","description":"desc","recipients":["test-recipient@example.com"]}}`)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(mock.calls) != 1 {
		t.Fatalf("expected 1 email still sent in debug mode, got %d", len(mock.calls))
	}
	if got := mock.calls[0].to; len(got) != 2 || got[0] != "debug-1@example.com" || got[1] != "debug-2@example.com" {
		t.Errorf("to = %v, want the configured debug recipients %v", got, debugRecipients)
	}
	if len(links.gotEmails) != 1 || links.gotEmails[0] != testRecipient {
		t.Errorf("expected link resolution to still run against the real recipient in debug mode, gotEmails = %v", links.gotEmails)
	}
}

// TestDispatcher_Handle_EmailDebugMode_MultipleGroups_SendsOnePerGroup
// verifies that a case with recipients spanning two portals (customer-role +
// CSM-role) still sends one real, separately-rendered email per group even
// in EMAIL_DEBUG_MODE, each redirected to the configured debug recipients
// independently — mirroring exactly what production would send to the two
// real, different audiences. An earlier attempt at this service merged every
// group's already-fully-rendered HTML document into one email body, which
// produced invalid HTML (multiple concatenated <html> documents) and broke
// the logo image — reverted in favor of this simpler, correct-by-mirroring
// behavior instead.
func TestDispatcher_Handle_EmailDebugMode_MultipleGroups_SendsOnePerGroup(t *testing.T) {
	mock := &mockEmailSender{}
	links := &mockLinkResolver{
		linkFor: func(email string) string {
			if email == "customer@example.com" {
				return "https://customer.example/projects/PROJ-1/support/cases/CASE-1"
			}
			return "https://csm.example/cases/CASE-1"
		},
	}
	debugRecipients := []string{"debug-1@example.com", "debug-2@example.com"}
	d := NewDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{}, links, true, true, debugRecipients, true, "", nil)

	record := eventbus.Record{Value: []byte(`{"type":"case.created","entityId":"CASE-1","payload":{"reporterName":"Reporter","projectName":"Proj","projectId":"PROJ-1","caseId":"CASE-1","caseTitle":"Something broke","caseType":"Incident","priority":"P3","createdAt":"2026-01-01","description":"desc","recipients":["customer@example.com","csm-agent@example.com"]}}`)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(mock.calls) != 2 {
		t.Fatalf("expected 2 separate emails (one per real group) in debug mode, got %d", len(mock.calls))
	}
	for _, call := range mock.calls {
		if len(call.to) != 2 || call.to[0] != "debug-1@example.com" || call.to[1] != "debug-2@example.com" {
			t.Errorf("to = %v, want the configured debug recipients", call.to)
		}
	}
}

// TestDispatcher_Handle_EmailDebugMode_NoRecipientsConfigured_SkipsSend
// verifies that EMAIL_DEBUG_MODE=true with an empty EMAIL_DEBUG_RECIPIENTS
// (misconfigured) skips SendEmail entirely rather than calling it with zero
// recipients.
func TestDispatcher_Handle_EmailDebugMode_NoRecipientsConfigured_SkipsSend(t *testing.T) {
	mock := &mockEmailSender{}
	d := NewDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{}, &mockLinkResolver{}, true, true, nil, true, "", nil)

	record := eventbus.Record{Value: []byte(`{"type":"case.created","entityId":"CASE-1","payload":{"reporterName":"Reporter","projectName":"Proj","projectId":"PROJ-1","caseId":"CASE-1","caseTitle":"Something broke","caseType":"Incident","priority":"P3","createdAt":"2026-01-01","description":"desc","recipients":["test-recipient@example.com"]}}`)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(mock.calls) != 0 {
		t.Fatalf("expected 0 emails sent with no debug recipients configured, got %d", len(mock.calls))
	}
}

func TestDispatcher_Handle_CommentAdded(t *testing.T) {
	mock := &mockEmailSender{}
	d := newTestDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{})

	record := eventbus.Record{Value: []byte(`{"type":"case.comment_added","entityId":"CASE-1","payload":{"name":"Commenter","projectId":"PROJ-1","caseId":"CASE-1","caseTitle":"Something broke","caseComment":"fixed it","commentId":"C-1","recipients":["test-recipient@example.com"]}}`)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(mock.calls) != 1 {
		t.Fatalf("expected 1 email sent, got %d", len(mock.calls))
	}
	if !strings.Contains(mock.calls[0].htmlBody, "fixed it") {
		t.Error("htmlBody does not contain the comment text")
	}
}

// A public reply by a WSO2 engineer (entity-service's IsSupportEngineerResponse)
// carries the "(Choreo Labs Support)" label and the box stripe; anyone else's does not.
func TestDispatcher_Handle_CommentAdded_EngineerLabelOnlyForEngineerReplies(t *testing.T) {
	for label, c := range map[string]struct {
		engineer bool
		want     bool
	}{"engineer reply": {true, true}, "other comment": {false, false}} {
		t.Run(label, func(t *testing.T) {
			mock := &mockEmailSender{}
			d := newTestDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{})
			flag := ""
			if c.engineer {
				flag = `,"isSupportEngineerResponse":true`
			}
			record := eventbus.Record{Value: []byte(`{"type":"case.comment_added","entityId":"CASE-1","payload":{"name":"Commenter","projectId":"PROJ-1","caseId":"CASE-1","caseTitle":"Something broke","caseComment":"fixed it","commentId":"C-1","recipients":["test-recipient@example.com"]` + flag + `}}`)}
			if err := d.Handle(context.Background(), record); err != nil {
				t.Fatalf("Handle() error = %v", err)
			}
			if len(mock.calls) != 1 {
				t.Fatalf("expected 1 email, got %d", len(mock.calls))
			}
			body := mock.calls[0].htmlBody
			if got := strings.Contains(body, "(Choreo Labs Support)"); got != c.want {
				t.Errorf("label present = %v, want %v", got, c.want)
			}
			if got := strings.Contains(body, "border-left:4px solid"); got != c.want {
				t.Errorf("stripe present = %v, want %v", got, c.want)
			}
		})
	}
}

// TestDispatcher_Handle_CommentAdded_BlankAuthorName_ShowsSystem covers a
// comment from an automated integration with no resolvable author: Name is
// blank (or whitespace-only), the event must still validate and send, and the
// email shows "System" as the author, for a normal comment and a work note.
func TestDispatcher_Handle_CommentAdded_BlankAuthorName_ShowsSystem(t *testing.T) {
	cases := map[string]struct {
		name         string
		internalNote bool
		recipient    string
	}{
		"comment, empty name":        {"", false, "test-recipient@example.com"},
		"comment, whitespace name":   {"   ", false, "test-recipient@example.com"},
		"work note, empty name":      {"", true, "agent@wso2.com"},
		"work note, whitespace name": {" \t ", true, "agent@wso2.com"},
	}
	for label, c := range cases {
		t.Run(label, func(t *testing.T) {
			mock := &mockEmailSender{}
			d := newTestDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{})
			payload := fmt.Sprintf(`{"name":%q,"projectId":"PROJ-1","caseId":"CASE-1","caseTitle":"Something broke","caseComment":"automated note","commentId":"C-1","isInternalNote":%t,"recipients":[%q]}`, c.name, c.internalNote, c.recipient)
			record := eventbus.Record{Value: []byte(`{"type":"case.comment_added","entityId":"CASE-1","payload":` + payload + `}`)}

			if err := d.Handle(context.Background(), record); err != nil {
				t.Fatalf("Handle() error = %v", err)
			}
			if len(mock.calls) != 1 {
				t.Fatalf("expected 1 email sent, got %d", len(mock.calls))
			}
			call := mock.calls[0]
			if !strings.Contains(call.htmlBody, "System") && !strings.Contains(call.subject, "System") {
				t.Errorf("neither subject %q nor body shows \"System\" as the author", call.subject)
			}
		})
	}
}

// TestDispatcher_Handle_CommentAdded_TruncatedComment_FetchesFullContentForEmail
// is handleCaseCreated's identical regression guard, for a comment's own
// body: entity-service strips an embedded base64 image out of CaseComment
// and sets caseCommentTruncated, and the dispatcher must fetch the full,
// original comment (images included) for the email.
func TestDispatcher_Handle_CommentAdded_TruncatedComment_FetchesFullContentForEmail(t *testing.T) {
	mock := &mockEmailSender{}
	fetcher := &mockFullContentFetcher{comment: `<p>Here's the real comment</p><img src="data:image/png;base64,realImageData">`}
	d := newTestDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{}).WithFullContentFetcher(fetcher)

	record := eventbus.Record{Value: []byte(`{"type":"case.comment_added","entityId":"CASE-1","payload":{"name":"Commenter","projectId":"PROJ-1","caseId":"CASE-1","caseTitle":"Something broke","caseComment":"[Image not available in this notification]","caseCommentTruncated":true,"commentId":"C-1","recipients":["test-recipient@example.com"]}}`)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(fetcher.commentCalls) != 1 || fetcher.commentCalls[0] != "C-1" {
		t.Fatalf("expected GetCommentContent called exactly once with C-1, got %v", fetcher.commentCalls)
	}
	if len(mock.calls) != 1 {
		t.Fatalf("expected 1 email sent, got %d", len(mock.calls))
	}
	if strings.Contains(mock.calls[0].htmlBody, "not available") {
		t.Error("expected the email to show the fetched full comment, not the stripped placeholder")
	}
	if !strings.Contains(mock.calls[0].htmlBody, "Here&#39;s the real comment") && !strings.Contains(mock.calls[0].htmlBody, "Here's the real comment") {
		t.Errorf("expected the email to contain the fetched full comment's text, got %q", mock.calls[0].htmlBody)
	}
}

// TestDispatcher_Handle_CommentAdded_TruncatedComment_FetchFailureFallsBackToStrippedContent
// verifies the same must-still-send-on-fetch-failure guarantee as
// handleCaseCreated's own fallback test, for a comment.
func TestDispatcher_Handle_CommentAdded_TruncatedComment_FetchFailureFallsBackToStrippedContent(t *testing.T) {
	mock := &mockEmailSender{}
	fetcher := &mockFullContentFetcher{commentErr: errors.New("entity-service unreachable")}
	d := newTestDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{}).WithFullContentFetcher(fetcher)

	record := eventbus.Record{Value: []byte(`{"type":"case.comment_added","entityId":"CASE-1","payload":{"name":"Commenter","projectId":"PROJ-1","caseId":"CASE-1","caseTitle":"Something broke","caseComment":"[Image not available in this notification]","caseCommentTruncated":true,"commentId":"C-1","recipients":["test-recipient@example.com"]}}`)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v, want the notification to still send despite the failed re-fetch", err)
	}
	if len(mock.calls) != 1 {
		t.Fatalf("expected 1 email still sent, got %d", len(mock.calls))
	}
	if !strings.Contains(mock.calls[0].htmlBody, "not available") {
		t.Error("expected the email to fall back to the stripped placeholder text")
	}
}

// mockSLAEngine is a hand-written fake for slaEngineService.
type mockSLAEngine struct {
	mu sync.Mutex
	// onIncidentRegister, when set, runs at the start of RegisterIncidentClocks,
	// so a test can see what already happened when registration began.
	onIncidentRegister    func()
	registerCalls         []struct{ caseID, priority, caseNumber string }
	applyStateCalls       []struct{ caseID, newStatus string }
	completeResponseCalls []string
	pauseWorkaroundCalls  []string
	// pauseWorkaroundErr, when set, is returned by PauseWorkaroundClock
	// after still recording the call — simulates a Redis outage so a test
	// can confirm the error actually propagates out of Handle.
	pauseWorkaroundErr error
	recalculateCalls   int
	recalculateErr     error
	reviseCalls        []struct{ caseID, priority, caseNumber, wso2CaseID, caseTitle, product, team, newType, newEngagementType string }
	incidentCalls      []mockIncidentClockCall
}

type mockIncidentClockCall struct {
	incidentID, priority, number, title, assignmentGroup, service string
	createdAt                                                     time.Time
}

func (m *mockSLAEngine) RegisterIncidentClocks(_ context.Context, incidentID, priority string, createdAt time.Time, number, title, assignmentGroup, service string) {
	if m.onIncidentRegister != nil {
		m.onIncidentRegister()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.incidentCalls = append(m.incidentCalls, mockIncidentClockCall{incidentID, priority, number, title, assignmentGroup, service, createdAt})
}

func (m *mockSLAEngine) RegisterClocks(_ context.Context, caseID, priority string, _ time.Time, caseNumber, _, _, _, _, _, _ string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.registerCalls = append(m.registerCalls, struct{ caseID, priority, caseNumber string }{caseID, priority, caseNumber})
}

func (m *mockSLAEngine) ApplyStateEffects(_ context.Context, caseID, newStatus string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.applyStateCalls = append(m.applyStateCalls, struct{ caseID, newStatus string }{caseID, newStatus})
}

func (m *mockSLAEngine) CompleteResponseClock(_ context.Context, caseID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.completeResponseCalls = append(m.completeResponseCalls, caseID)
}

func (m *mockSLAEngine) PauseWorkaroundClock(_ context.Context, caseID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pauseWorkaroundCalls = append(m.pauseWorkaroundCalls, caseID)
	return m.pauseWorkaroundErr
}

func (m *mockSLAEngine) RecalculateFromEntity(_ context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.recalculateCalls++
	return m.recalculateErr
}

func (m *mockSLAEngine) ReviseClocks(_ context.Context, caseID, priority, caseNumber, wso2CaseID, caseTitle, product, team, newType, newEngagementType string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reviseCalls = append(m.reviseCalls, struct{ caseID, priority, caseNumber, wso2CaseID, caseTitle, product, team, newType, newEngagementType string }{caseID, priority, caseNumber, wso2CaseID, caseTitle, product, team, newType, newEngagementType})
}

// TestDispatcher_Handle_CaseCreated_RegistersSLAClocksWhenConfigured verifies
// handleCaseCreated calls slaEngine.RegisterClocks with the payload's own
// severity/creation time/display fields when an engine is configured — and
// TestDispatcher_Handle_CaseCreated above (no engine configured) already
// confirms this is skipped with no error when it isn't.
func TestDispatcher_Handle_CaseCreated_RegistersSLAClocksWhenConfigured(t *testing.T) {
	sla := &mockSLAEngine{}
	d := newTestDispatcher(&mockEmailSender{}, &mockGoogleChatSender{}, &mockCallSender{}).WithSLAEngine(sla)

	record := eventbus.Record{Value: []byte(`{"type":"case.created","entityId":"CASE-1","payload":{"reporterName":"Reporter","projectName":"Proj","projectId":"PROJ-1","caseId":"CASE-1","caseNumber":"CS0001","caseTitle":"Something broke","caseType":"CASE","priority":"CATASTROPHIC","product":"api-manager","createdAt":"2026-01-05T10:00:00Z","description":"desc","recipients":["test-recipient@example.com"]}}`)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(sla.registerCalls) != 1 {
		t.Fatalf("expected 1 RegisterClocks call, got %d", len(sla.registerCalls))
	}
	got := sla.registerCalls[0]
	if got.caseID != "CASE-1" || got.priority != "CATASTROPHIC" || got.caseNumber != "CS0001" {
		t.Errorf("unexpected RegisterClocks args: %+v", got)
	}
}

// TestDispatcher_Handle_CaseCreated_MalformedCreatedAt_SkipsRegistration
// verifies a non-RFC3339 createdAt (an older/malformed publisher) is logged
// and skipped, rather than guessing a fallback time that would start every
// clock from the wrong instant.
func TestDispatcher_Handle_CaseCreated_MalformedCreatedAt_SkipsRegistration(t *testing.T) {
	sla := &mockSLAEngine{}
	d := newTestDispatcher(&mockEmailSender{}, &mockGoogleChatSender{}, &mockCallSender{}).WithSLAEngine(sla)

	record := eventbus.Record{Value: []byte(`{"type":"case.created","entityId":"CASE-1","payload":{"reporterName":"Reporter","projectName":"Proj","projectId":"PROJ-1","caseId":"CASE-1","caseTitle":"Something broke","caseType":"CASE","priority":"CATASTROPHIC","createdAt":"2026-01-01","description":"desc","recipients":["test-recipient@example.com"]}}`)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(sla.registerCalls) != 0 {
		t.Errorf("expected RegisterClocks to be skipped for a malformed createdAt, got %d calls", len(sla.registerCalls))
	}
}

// TestDispatcher_Handle_CaseCreated_ServiceRequest_SkipsSLARegistration
// guards the product decision that a service request's SLA state stays
// UI-only (entity-service's own sla/clock-state tables already track it): a
// breach alert here would route to the account's default CRE team, which is
// often not the SRE group actually working the SR. Rather than register the
// clock and suppress the alert only at send time, this case type is never
// written into the SLA engine's Redis store at all.
func TestDispatcher_Handle_CaseCreated_ServiceRequest_SkipsSLARegistration(t *testing.T) {
	sla := &mockSLAEngine{}
	d := newTestDispatcher(&mockEmailSender{}, &mockGoogleChatSender{}, &mockCallSender{}).WithSLAEngine(sla)

	record := eventbus.Record{Value: []byte(`{"type":"case.created","entityId":"CASE-1","payload":{"reporterName":"Reporter","projectName":"Proj","projectId":"PROJ-1","caseId":"CASE-1","caseNumber":"CS0001","caseTitle":"Need an upgrade","caseType":"SERVICE_REQUEST","createdAt":"2026-01-05T10:00:00Z","description":"desc","recipients":["test-recipient@example.com"]}}`)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(sla.registerCalls) != 0 {
		t.Errorf("expected RegisterClocks to be skipped for a service request, got %d calls", len(sla.registerCalls))
	}
}

// TestDispatcher_Handle_StatusChanged_AppliesSLAStateEffectsWhenConfigured
// verifies handleStatusChanged calls slaEngine.ApplyStateEffects.
func TestDispatcher_Handle_StatusChanged_AppliesSLAStateEffectsWhenConfigured(t *testing.T) {
	sla := &mockSLAEngine{}
	d := newTestDispatcher(&mockEmailSender{}, &mockGoogleChatSender{}, &mockCallSender{}).WithSLAEngine(sla)

	record := eventbus.Record{Value: []byte(`{"type":"case.status_changed","entityId":"CASE-1","payload":{"projectId":"PROJ-1","caseId":"CASE-1","newStatus":"Awaiting Info","recipients":["test-recipient@example.com"]}}`)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(sla.applyStateCalls) != 1 || sla.applyStateCalls[0].newStatus != "Awaiting Info" {
		t.Errorf("unexpected ApplyStateEffects calls: %+v", sla.applyStateCalls)
	}
}

// TestDispatcher_Handle_CommentAdded_CompletesResponseClockForSupportEngineer
// verifies handleCommentAdded calls slaEngine.CompleteResponseClock only
// when entity-service has already confirmed IsSupportEngineerResponse.
func TestDispatcher_Handle_CommentAdded_CompletesResponseClockForSupportEngineer(t *testing.T) {
	sla := &mockSLAEngine{}
	d := newTestDispatcher(&mockEmailSender{}, &mockGoogleChatSender{}, &mockCallSender{}).WithSLAEngine(sla)

	record := eventbus.Record{Value: []byte(`{"type":"case.comment_added","entityId":"CASE-1","payload":{"name":"Commenter","projectId":"PROJ-1","caseId":"CASE-1","caseTitle":"Something broke","caseComment":"fixed it","commentId":"C-1","isSupportEngineerResponse":true,"recipients":["test-recipient@example.com"]}}`)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(sla.completeResponseCalls) != 1 || sla.completeResponseCalls[0] != "CASE-1" {
		t.Errorf("unexpected CompleteResponseClock calls: %v", sla.completeResponseCalls)
	}
}

// TestDispatcher_Handle_CommentAdded_NotSupportEngineer_DoesNotCompleteResponseClock
// is the negative counterpart.
func TestDispatcher_Handle_CommentAdded_NotSupportEngineer_DoesNotCompleteResponseClock(t *testing.T) {
	sla := &mockSLAEngine{}
	d := newTestDispatcher(&mockEmailSender{}, &mockGoogleChatSender{}, &mockCallSender{}).WithSLAEngine(sla)

	record := eventbus.Record{Value: []byte(`{"type":"case.comment_added","entityId":"CASE-1","payload":{"name":"Commenter","projectId":"PROJ-1","caseId":"CASE-1","caseTitle":"Something broke","caseComment":"any update?","commentId":"C-1","recipients":["test-recipient@example.com"]}}`)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(sla.completeResponseCalls) != 0 {
		t.Errorf("expected no CompleteResponseClock call, got %v", sla.completeResponseCalls)
	}
}

// TestDispatcher_Handle_WorkaroundProvided_CompletesWorkaroundClock verifies
// handleWorkaroundProvided calls slaEngine.PauseWorkaroundClock with the
// payload's own caseId — the fix for the case PATCH workaroundProvided:true
// gap (entity-service's own Postgres-side SLA engine completed its clock,
// but this engine's own Redis-based one never heard about it at all before
// this event existed).
func TestDispatcher_Handle_WorkaroundProvided_CompletesWorkaroundClock(t *testing.T) {
	sla := &mockSLAEngine{}
	d := newTestDispatcher(&mockEmailSender{}, &mockGoogleChatSender{}, &mockCallSender{}).WithSLAEngine(sla)

	record := eventbus.Record{Value: []byte(`{"type":"case.workaround_provided","entityId":"CASE-1","payload":{"caseId":"CASE-1"}}`)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(sla.pauseWorkaroundCalls) != 1 || sla.pauseWorkaroundCalls[0] != "CASE-1" {
		t.Errorf("unexpected PauseWorkaroundClock calls: %v", sla.pauseWorkaroundCalls)
	}
}

// TestDispatcher_Handle_WorkaroundProvided_NoEngineConfigured_NoError verifies
// an unconfigured slaEngine (REDIS_ADDR/REDIS_URL unset) is a silent no-op,
// same posture as every other slaEngine call site in this file.
func TestDispatcher_Handle_WorkaroundProvided_NoEngineConfigured_NoError(t *testing.T) {
	d := newTestDispatcher(&mockEmailSender{}, &mockGoogleChatSender{}, &mockCallSender{})

	record := eventbus.Record{Value: []byte(`{"type":"case.workaround_provided","entityId":"CASE-1","payload":{"caseId":"CASE-1"}}`)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
}

// TestDispatcher_Handle_WorkaroundProvided_StoreFailure_ReturnsErrorForRetry
// is the regression test for a CodeRabbit-caught gap: unlike its three
// sibling triggers (RegisterClocks/ApplyStateEffects/CompleteResponseClock,
// all genuinely best-effort), a lost workaround-provided signal has no
// later event or reconciliation pass to re-derive it from, so a Redis
// failure here must fail the whole Handle call — not be swallowed — so
// eventbus.Consumer retries the record instead of silently acknowledging a
// clock that was never actually completed.
func TestDispatcher_Handle_WorkaroundProvided_StoreFailure_ReturnsErrorForRetry(t *testing.T) {
	sla := &mockSLAEngine{pauseWorkaroundErr: errors.New("redis: connection refused")}
	d := newTestDispatcher(&mockEmailSender{}, &mockGoogleChatSender{}, &mockCallSender{}).WithSLAEngine(sla)

	record := eventbus.Record{Value: []byte(`{"type":"case.workaround_provided","entityId":"CASE-1","payload":{"caseId":"CASE-1"}}`)}

	if err := d.Handle(context.Background(), record); err == nil {
		t.Fatal("expected Handle() to return an error so the record is retried, got nil")
	}
	if len(sla.pauseWorkaroundCalls) != 1 || sla.pauseWorkaroundCalls[0] != "CASE-1" {
		t.Errorf("unexpected PauseWorkaroundClock calls: %v", sla.pauseWorkaroundCalls)
	}
}

// TestDispatcher_Handle_SLARecalculationRequested_RunsInBackground verifies
// handleSLARecalculationRequested returns immediately (never blocking this
// consumer's own Handle call on the recalculation itself) and still calls
// slaEngine.RecalculateFromEntity exactly once, from its own goroutine.
func TestDispatcher_Handle_SLARecalculationRequested_RunsInBackground(t *testing.T) {
	sla := &mockSLAEngine{}
	d := newTestDispatcher(&mockEmailSender{}, &mockGoogleChatSender{}, &mockCallSender{}).WithSLAEngine(sla)

	record := eventbus.Record{Value: []byte(`{"type":"sla.recalculation_requested","entityId":"sla-engine","payload":{"requestedByEmail":"admin@example.com","requestedAt":"2026-01-05T10:00:00Z"}}`)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		sla.mu.Lock()
		calls := sla.recalculateCalls
		sla.mu.Unlock()
		if calls == 1 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("RecalculateFromEntity was not called within the timeout")
}

// TestDispatcher_Handle_SLARecalculationRequested_NoEngineConfigured_NoError
// verifies an unconfigured slaEngine is a silent no-op, same posture as
// every other slaEngine call site in this file.
func TestDispatcher_Handle_SLARecalculationRequested_NoEngineConfigured_NoError(t *testing.T) {
	d := newTestDispatcher(&mockEmailSender{}, &mockGoogleChatSender{}, &mockCallSender{})

	record := eventbus.Record{Value: []byte(`{"type":"sla.recalculation_requested","entityId":"sla-engine","payload":{"requestedByEmail":"admin@example.com","requestedAt":"2026-01-05T10:00:00Z"}}`)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
}

// mockEscalationDetector is a hand-written fake for escalationDetector.
type mockEscalationDetector struct {
	result escalation.Result
	err    error

	mu    sync.Mutex
	calls []struct{ caseID, caseNumber, product, comment string }
}

func (m *mockEscalationDetector) DetectEscalation(ctx context.Context, caseID, caseNumber, product, comment string) (escalation.Result, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls = append(m.calls, struct{ caseID, caseNumber, product, comment string }{caseID, caseNumber, product, comment})
	if m.err != nil {
		return escalation.Result{}, m.err
	}
	return m.result, nil
}

func (m *mockEscalationDetector) callCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.calls)
}

// weekdayDaytime is a Wednesday at 11:00 IST, outside both the Americas
// (21:00-06:00 IST) and weekend coverage windows, so chataudience.Resolve
// adds no audience that depends on when the test happens to run.
var weekdayDaytime = time.Date(2026, time.October, 14, 5, 30, 0, 0, time.UTC)

// TestDispatcher_Handle_CommentAdded_FrustrationDetected_SendsChatAlert
// verifies the full frustration-detection path: a customer-authored comment
// is sent to the detector, and a ShouldAlert result sends a Chat alert routed
// through chataudience.Resolve — here, no team is configured, so it falls
// back to the fixed Incident Monitor audience, matching sendBreachAlert's own
// identical fallback in internal/slaengine.
func TestDispatcher_Handle_CommentAdded_FrustrationDetected_SendsChatAlert(t *testing.T) {
	chat := &mockGoogleChatSender{}
	links := &mockLinkResolver{isCustomer: true}
	detector := &mockEscalationDetector{result: escalation.Result{
		IsFrustrated: true, FrustratedLevel: 0.91, Reason: "Repeated unanswered follow-ups", ShouldAlert: true,
	}}
	d := NewDispatcher(&mockEmailSender{}, chat, &mockCallSender{}, links, true, false, nil, true, "", nil).
		WithFrustrationDetection(detector)
	d.now = func() time.Time { return weekdayDaytime }

	record := eventbus.Record{Value: []byte(`{"type":"case.comment_added","entityId":"CASE-1","payload":{"name":"Commenter","projectId":"PROJ-1","caseId":"CASE-1","caseNumber":"CS0001","caseTitle":"Something broke","caseComment":"this is unacceptable, still no update","commentId":"C-1","recipients":["test-recipient@example.com"],"authorEmail":"customer@acme.com","product":"WSO2 API Manager"}}`)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if detector.callCount() != 1 {
		t.Fatalf("expected 1 detector call, got %d", detector.callCount())
	}
	if len(chat.frustrationCalls) != 1 {
		t.Fatalf("expected 1 frustration Chat alert, got %d", len(chat.frustrationCalls))
	}
	got := chat.frustrationCalls[0]
	if got.audience != chataudience.IncidentMonitor {
		t.Errorf("audience = %q, want %q (no team configured)", got.audience, chataudience.IncidentMonitor)
	}
	if got.reason != "Repeated unanswered follow-ups" || got.frustrationLevel != 0.91 {
		t.Errorf("unexpected SendFrustrationAlert args: %+v", got)
	}
}

// TestDispatcher_Handle_CommentAdded_FrustrationDetected_MigrationEngagementAddsMigrationAudience
// verifies isMigrationEngagementComment's own routing addition: a frustration
// alert on a migration engagement (caseType "ENGAGEMENT", engagementType
// "migration") goes to BOTH whatever chataudience.Resolve itself decides for
// the payload's Team (here, Incident Monitor, since the mock has no
// configured space for "Castor") AND the Migration audience.
func TestDispatcher_Handle_CommentAdded_FrustrationDetected_MigrationEngagementAddsMigrationAudience(t *testing.T) {
	chat := &mockGoogleChatSender{}
	links := &mockLinkResolver{isCustomer: true}
	detector := &mockEscalationDetector{result: escalation.Result{
		IsFrustrated: true, FrustratedLevel: 0.91, Reason: "Repeated unanswered follow-ups", ShouldAlert: true,
	}}
	d := NewDispatcher(&mockEmailSender{}, chat, &mockCallSender{}, links, true, false, nil, true, "", nil).
		WithFrustrationDetection(detector)
	d.now = func() time.Time { return weekdayDaytime }

	record := eventbus.Record{Value: []byte(`{"type":"case.comment_added","entityId":"CASE-1","payload":{"name":"Commenter","projectId":"PROJ-1","caseId":"CASE-1","caseNumber":"CS0001","caseTitle":"Migration stalled","caseComment":"this is unacceptable, still no update","commentId":"C-1","recipients":["test-recipient@example.com"],"authorEmail":"customer@acme.com","product":"WSO2 API Manager","team":"Castor","caseType":"ENGAGEMENT","engagementType":"migration"}}`)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(chat.frustrationCalls) != 2 {
		t.Fatalf("expected 2 frustration Chat alerts (team/Incident Monitor + Migration), got %d", len(chat.frustrationCalls))
	}
	gotAudiences := map[string]bool{chat.frustrationCalls[0].audience: true, chat.frustrationCalls[1].audience: true}
	if !gotAudiences[chataudience.IncidentMonitor] || !gotAudiences[chataudience.Migration] {
		t.Errorf("audiences = %v, want both %q and %q", gotAudiences, chataudience.IncidentMonitor, chataudience.Migration)
	}
}

// TestIsMigrationEngagementComment pins the match rule: case type
// "engagement" (case/whitespace-insensitive) and engagement type "migration"
// (same), every other combination false.
func TestIsMigrationEngagementComment(t *testing.T) {
	testCases := []struct {
		name           string
		caseType       string
		engagementType string
		want           bool
	}{
		{"exact match", "ENGAGEMENT", "migration", true},
		{"case/whitespace insensitive", "  engagement ", " Migration ", true},
		{"wrong case type", "CASE", "migration", false},
		{"wrong engagement type", "ENGAGEMENT", "consultancy", false},
		{"both empty", "", "", false},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			p := events.CommentAddedPayload{CaseType: tc.caseType, EngagementType: tc.engagementType}
			if got := isMigrationEngagementComment(p); got != tc.want {
				t.Errorf("isMigrationEngagementComment(%q, %q) = %v, want %v", tc.caseType, tc.engagementType, got, tc.want)
			}
		})
	}
}

// TestDispatcher_Handle_CommentAdded_FrustrationDetection_SkipConditions
// verifies checkFrustration's own early-return gates: no detector
// configured, an internal note, a non-customer author, and a detector result
// that doesn't cross the threshold all skip sending a Chat alert (and most
// skip calling the detector at all) — without affecting the comment's own
// email reaction either way.
func TestDispatcher_Handle_CommentAdded_FrustrationDetection_SkipConditions(t *testing.T) {
	basePayload := `"name":"Commenter","projectId":"PROJ-1","caseId":"CASE-1","caseNumber":"CS0001","caseTitle":"Something broke","caseComment":"not happy about this","commentId":"C-1","recipients":["test-recipient@example.com"],"authorEmail":"customer@acme.com","product":"WSO2 API Manager"`

	testCases := []struct {
		name           string
		payloadExtra   string
		configure      bool // whether to call WithFrustrationDetection
		isCustomer     bool
		detectorErr    error
		shouldAlert    bool
		wantDetectCall bool
	}{
		{"no detector configured", "", false, true, nil, true, false},
		{"internal note", `,"isInternalNote":true`, true, true, nil, true, false},
		{"author is not a customer", "", true, false, nil, true, false},
		{"detector call fails", "", true, true, errors.New("boom"), true, true},
		{"detector says do not alert", "", true, true, nil, false, true},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			chat := &mockGoogleChatSender{}
			links := &mockLinkResolver{isCustomer: tc.isCustomer}
			detector := &mockEscalationDetector{
				result: escalation.Result{ShouldAlert: tc.shouldAlert},
				err:    tc.detectorErr,
			}
			d := NewDispatcher(&mockEmailSender{}, chat, &mockCallSender{}, links, true, false, nil, true, "", nil)
			if tc.configure {
				d = d.WithFrustrationDetection(detector)
			}

			record := eventbus.Record{Value: []byte(`{"type":"case.comment_added","entityId":"CASE-1","payload":{` + basePayload + tc.payloadExtra + `}}`)}
			if err := d.Handle(context.Background(), record); err != nil {
				t.Fatalf("Handle() error = %v", err)
			}

			if got := detector.callCount() > 0; got != tc.wantDetectCall {
				t.Errorf("detector called = %v, want %v", got, tc.wantDetectCall)
			}
			if len(chat.frustrationCalls) != 0 {
				t.Errorf("expected no frustration Chat alert, got %d", len(chat.frustrationCalls))
			}
		})
	}
}

// TestDispatcher_Handle_CommentAdded_FrustrationDetection_NotRepeatedWhenEmailRetries
// is a regression test for a CodeRabbit-flagged bug: handleCommentAdded's own
// return value is driven by the EMAIL path, not checkFrustration — a record
// retried solely because the email send keeps failing used to redo
// frustration detection (a second OpenAI call) and repost the Chat alert on
// every attempt, exactly the repeated-Chat-alert-on-retry-and-DLQ-hand-off
// incident this file's own history already documents for other channels.
// checkFrustration's own claim now persists across attempts (forgotten only
// on record.NoMoreRetries), so the detector/Chat alert fire exactly once
// across every retry of the same record content, even though the email send
// — and therefore Handle's own return value — keeps failing the whole time.
func TestDispatcher_Handle_CommentAdded_FrustrationDetection_NotRepeatedWhenEmailRetries(t *testing.T) {
	email := &mockEmailSender{err: errors.New("email service unreachable")}
	chat := &mockGoogleChatSender{}
	links := &mockLinkResolver{isCustomer: true}
	detector := &mockEscalationDetector{result: escalation.Result{ShouldAlert: true, Reason: "Repeated unanswered follow-ups", FrustratedLevel: 0.91}}
	d := NewDispatcher(email, chat, &mockCallSender{}, links, true, false, nil, true, "", nil).
		WithFrustrationDetection(detector)
	d.now = func() time.Time { return weekdayDaytime }

	record := eventbus.Record{Topic: "case-events", Partition: 1, Offset: 7, Value: []byte(`{"type":"case.comment_added","entityId":"CASE-1","payload":{"name":"Commenter","projectId":"PROJ-1","caseId":"CASE-1","caseNumber":"CS0001","caseTitle":"Something broke","caseComment":"still no update, unacceptable","commentId":"C-1","recipients":["test-recipient@example.com"],"authorEmail":"customer@acme.com","product":"WSO2 API Manager"}}`)}

	for attempt := 1; attempt <= 3; attempt++ {
		record.NoMoreRetries = attempt == 3
		if err := d.Handle(context.Background(), record); err == nil {
			t.Fatalf("attempt %d: expected the email error to still propagate", attempt)
		}
	}

	if detector.callCount() != 1 {
		t.Errorf("detector called %d times across 3 retries, want 1 (frustration detection must not repeat once it has run)", detector.callCount())
	}
	if len(chat.frustrationCalls) != 1 {
		t.Errorf("frustration Chat alert sent %d times across 3 retries, want 1", len(chat.frustrationCalls))
	}
	if len(d.done) != 0 {
		t.Errorf("done map should be empty after the final (NoMoreRetries) attempt, has %d entries (leaked tracking)", len(d.done))
	}
}

// TestDispatcher_Handle_CommentAdded_InlineImage verifies a comment
// containing an inline (data: URI) image ends up sent as a real inline
// EmailAttachment with a matching Content-ID, referenced from the email
// body as cid:<contentId> — never as the original data: URI, which Gmail
// and most major webmail clients strip from received HTML on render.
func TestDispatcher_Handle_CommentAdded_InlineImage(t *testing.T) {
	mock := &mockEmailSender{}
	d := newTestDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{})

	const dataURI = "data:image/png;base64,aGVsbG8="
	payload := `{"type":"case.comment_added","entityId":"CASE-1","payload":{"name":"Commenter","projectId":"PROJ-1","caseId":"CASE-1","caseTitle":"Something broke","caseComment":"<p>see attached<img src=\"` + dataURI + `\"></p>","commentId":"C-1","recipients":["test-recipient@example.com"]}}`
	record := eventbus.Record{Value: []byte(payload)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(mock.calls) != 1 {
		t.Fatalf("expected 1 email sent, got %d", len(mock.calls))
	}
	call := mock.calls[0]
	if strings.Contains(call.htmlBody, "data:image") {
		t.Error("htmlBody must never contain the original data: URI")
	}
	if len(call.attachments) != 1 {
		t.Fatalf("expected 1 attachment, got %d", len(call.attachments))
	}
	att := call.attachments[0]
	if !att.Inline || att.ContentID == "" {
		t.Errorf("attachment not marked inline with a Content-ID: %+v", att)
	}
	if !strings.Contains(call.htmlBody, "cid:"+att.ContentID) {
		t.Errorf("htmlBody does not reference cid:%s", att.ContentID)
	}
	if att.ContentType != "image/png" || string(att.Attachment) != "hello" {
		t.Errorf("attachment bytes/type not carried through correctly: %+v", att)
	}
}

// TestDispatcher_Handle_CommentAdded_InternalNote_UsesInternalNoteLayout
// verifies that isInternalNote:true routes through RenderInternalNoteEmail
// instead of RenderCommentAddedEmail: the "added work note" wording (not
// "commented on case"), no "Re: <title>" strap, and wso2CaseId (not
// caseNumber) as the case reference — see
// events.CommentAddedPayload.IsInternalNote's own doc comment for why.
func TestDispatcher_Handle_CommentAdded_InternalNote_UsesInternalNoteLayout(t *testing.T) {
	mock := &mockEmailSender{}
	d := newTestDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{})

	record := eventbus.Record{Value: []byte(`{"type":"case.comment_added","entityId":"CASE-1","payload":{"name":"Agent","projectId":"PROJ-1","caseId":"CASE-1","caseNumber":"CS0001001","wso2CaseId":"WSO2-1000","caseTitle":"Something broke","caseComment":"internal only","commentId":"C-1","isInternalNote":true,"recipients":["agent@wso2.com"]}}`)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(mock.calls) != 1 {
		t.Fatalf("expected 1 email sent, got %d", len(mock.calls))
	}
	body := mock.calls[0].htmlBody
	if !strings.Contains(body, "added work note") {
		t.Error("htmlBody does not use the internal-note wording")
	}
	if strings.Contains(body, "Re: Something broke") {
		t.Error("htmlBody carries the regular layout's \"Re: <title>\" strap, which the internal-note layout must not have")
	}
	if !strings.Contains(body, "WSO2-1000") {
		t.Error("htmlBody does not use wso2CaseId as the case reference")
	}
	if strings.Contains(body, "CS0001001") {
		t.Error("htmlBody uses caseNumber as the case reference, want wso2CaseId for an internal note")
	}
	if !strings.Contains(body, "internal only") {
		t.Error("htmlBody does not contain the note's own content")
	}
}

// TestDispatcher_Handle_CommentAdded_InternalNote_NeverEmailsACustomerRecipient
// is the regression test for a real reported leak: a work note's email was
// reaching customer-portal recipients. groupByLink already classifies every
// recipient into its own portal-audience group (role-first, domain
// fallback — recipientlinks.Resolver's own "roles with internal"
// classification), so an internal note now keeps only the CSM-portal
// group before sending, regardless of what entity-service's own Recipients
// list contained.
func TestDispatcher_Handle_CommentAdded_InternalNote_NeverEmailsACustomerRecipient(t *testing.T) {
	mock := &mockEmailSender{}
	links := &mockLinkResolver{linkFor: func(email string) string {
		if email == "customer@acme.com" {
			return "https://customer.example/projects/PROJ-1/support/cases/CASE-1"
		}
		return "https://csm.example/cases/CASE-1"
	}}
	d := NewDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{}, links, true, false, nil, true, "", nil)

	record := eventbus.Record{Value: []byte(`{"type":"case.comment_added","entityId":"CASE-1","payload":{"name":"Agent","projectId":"PROJ-1","caseId":"CASE-1","caseNumber":"CS0001001","wso2CaseId":"WSO2-1000","caseTitle":"Something broke","caseComment":"internal only","commentId":"C-1","isInternalNote":true,"recipients":["agent@wso2.com","customer@acme.com"]}}`)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(mock.calls) != 1 {
		t.Fatalf("expected exactly 1 email sent (the CSM-portal group only), got %d", len(mock.calls))
	}
	to := mock.calls[0].to
	if len(to) != 1 || to[0] != "agent@wso2.com" {
		t.Errorf("to = %v, want only [agent@wso2.com] — the customer-portal recipient must never be emailed an internal note", to)
	}
}

// TestDispatcher_Handle_CommentAdded_InternalNote_SendsNothingWhenAllRecipientsAreCustomers
// is the all-external edge case: sendPerGroup over an empty map is a
// no-op, not an error.
func TestDispatcher_Handle_CommentAdded_InternalNote_SendsNothingWhenAllRecipientsAreCustomers(t *testing.T) {
	mock := &mockEmailSender{}
	links := &mockLinkResolver{linkFor: func(email string) string {
		return "https://customer.example/projects/PROJ-1/support/cases/CASE-1"
	}}
	d := NewDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{}, links, true, false, nil, true, "", nil)

	record := eventbus.Record{Value: []byte(`{"type":"case.comment_added","entityId":"CASE-1","payload":{"name":"Agent","projectId":"PROJ-1","caseId":"CASE-1","caseNumber":"CS0001001","wso2CaseId":"WSO2-1000","caseTitle":"Something broke","caseComment":"internal only","commentId":"C-1","isInternalNote":true,"recipients":["customer@acme.com"]}}`)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(mock.calls) != 0 {
		t.Fatalf("expected 0 emails sent when every recipient is a customer, got %d", len(mock.calls))
	}
}

// TestDispatcher_Handle_CommentAdded_LinksToCommentFragment verifies
// commentLinkFor's suffix actually reaches the rendered email: the "Add
// Comment" CTA must link to <resolved case link>#<commentId>, matching the
// CSM portal frontend's own comment-permalink format.
func TestDispatcher_Handle_CommentAdded_LinksToCommentFragment(t *testing.T) {
	mock := &mockEmailSender{}
	links := &mockLinkResolver{linkFor: func(string) string { return "https://csm.example.com/cases/CASE-1" }}
	d := NewDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{}, links, true, false, nil, true, "", nil)

	record := eventbus.Record{Value: []byte(`{"type":"case.comment_added","entityId":"CASE-1","payload":{"name":"Commenter","projectId":"PROJ-1","caseId":"CASE-1","caseTitle":"Something broke","caseComment":"fixed it","commentId":"C-1","recipients":["test-recipient@example.com"]}}`)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	want := "https://csm.example.com/cases/CASE-1#C-1"
	if !strings.Contains(mock.calls[0].htmlBody, want) {
		t.Errorf("htmlBody does not contain the comment permalink %q", want)
	}
}

func TestDispatcher_Handle_StatusChanged(t *testing.T) {
	mock := &mockEmailSender{}
	d := newTestDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{})

	record := eventbus.Record{Value: []byte(`{"type":"case.status_changed","entityId":"CASE-1","payload":{"projectId":"PROJ-1","caseId":"CASE-1","newStatus":"Work In Progress","recipients":["test-recipient@example.com"]}}`)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if !strings.Contains(mock.calls[0].subject, "Work In Progress") {
		t.Errorf("subject = %q, want it to contain the new status", mock.calls[0].subject)
	}
}

func TestDispatcher_Handle_CaseAssigned(t *testing.T) {
	mock := &mockEmailSender{}
	d := newTestDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{})

	record := eventbus.Record{Value: []byte(`{"type":"case.assigned","entityId":"CASE-1","payload":{"assigneeName":"Assignee","assigneeEmail":"assignee@example.com","projectId":"PROJ-1","caseId":"CASE-1","recipients":["test-recipient@example.com"]}}`)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	body := mock.calls[0].htmlBody
	if !strings.Contains(body, "Assignee") {
		t.Error("htmlBody does not contain the assignee's name")
	}
	if !strings.Contains(body, "(Choreo Labs Support)") {
		t.Error("an assignee is a support team member, so the name is followed by the support label")
	}
	if strings.Contains(body, "assignee@example.com") {
		t.Error("htmlBody shows the assignee's email address, it must show the name only")
	}
}

// A person with no name on record arrives with their email as the name; the email
// must still not be shown.
func TestDispatcher_Handle_CaseAssigned_NameThatIsAnEmailIsNotShown(t *testing.T) {
	mock := &mockEmailSender{}
	d := newTestDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{})

	record := eventbus.Record{Value: []byte(`{"type":"case.assigned","entityId":"CASE-1","payload":{"assigneeName":"assignee@example.com","assigneeEmail":"assignee@example.com","projectId":"PROJ-1","caseId":"CASE-1","recipients":["test-recipient@example.com"]}}`)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	body := mock.calls[0].htmlBody
	if strings.Contains(body, "assignee@example.com") || !strings.Contains(body, "A support engineer") {
		t.Error("an email used as the name must be replaced by \"A support engineer\"")
	}
	if strings.Contains(body, "(Choreo Labs Support)") {
		t.Error("\"A support engineer\" needs no label")
	}
}

// Who closed the case is shown only when the publisher says so.
func TestDispatcher_Handle_StatusChanged_ClosedBy(t *testing.T) {
	for label, c := range map[string]struct {
		extra string
		want  string
	}{
		"a person":              {`,"closedByName":"Jane Doe"`, "to <b>Closed</b> by <b>Jane Doe</b>"},
		"a support team member": {`,"closedByName":"Jane Doe","closedByIsSupport":true`, "by <b>Jane Doe</b> <span"},
		"the system":            {`,"closedByName":"System"`, "to <b>Closed</b> by <b>System</b>"},
		"nobody is known":       {``, ""},
	} {
		t.Run(label, func(t *testing.T) {
			mock := &mockEmailSender{}
			d := newTestDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{})
			record := eventbus.Record{Value: []byte(`{"type":"case.status_changed","entityId":"CASE-1","payload":{"projectId":"PROJ-1","caseId":"CASE-1","newStatus":"Closed","recipients":["test-recipient@example.com"]` + c.extra + `}}`)}
			if err := d.Handle(context.Background(), record); err != nil {
				t.Fatalf("Handle() error = %v", err)
			}
			body := mock.calls[0].htmlBody
			if c.want == "" {
				if strings.Contains(body, "</b> by <b>") {
					t.Error("an email with no known closer must not say who closed the case")
				}
				return
			}
			if !strings.Contains(body, c.want) {
				t.Errorf("htmlBody does not contain %q", c.want)
			}
			// The support label follows the name only for a support team member.
			if got := strings.Contains(body, "(Choreo Labs Support)"); got != strings.Contains(c.extra, `"closedByIsSupport":true`) {
				t.Errorf("support label present = %v for %s", got, label)
			}
		})
	}
}

// The support-reply layout follows whether the author is a contact of the project.
func TestDispatcher_Handle_CommentAdded_SupportReplyFollowsTheAuthorBeingAContact(t *testing.T) {
	for label, c := range map[string]struct {
		extra string
		want  bool
	}{
		"a contact is a customer":                      {`,"authorIsProjectContact":true`, false},
		"someone who is not a contact is support":      {`,"authorIsProjectContact":false`, true},
		"a contact who also holds the engineer role":   {`,"authorIsProjectContact":true,"isSupportEngineerResponse":true`, false},
		"unknown falls back to the engineer role: yes": {`,"isSupportEngineerResponse":true`, true},
		"unknown falls back to the engineer role: no":  {``, false},
	} {
		t.Run(label, func(t *testing.T) {
			mock := &mockEmailSender{}
			d := newTestDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{})
			record := eventbus.Record{Value: []byte(`{"type":"case.comment_added","entityId":"CASE-1","payload":{"name":"Commenter","projectId":"PROJ-1","caseId":"CASE-1","caseTitle":"Something broke","caseComment":"fixed it","commentId":"C-1","recipients":["test-recipient@example.com"]` + c.extra + `}}`)}
			if err := d.Handle(context.Background(), record); err != nil {
				t.Fatalf("Handle() error = %v", err)
			}
			if got := strings.Contains(mock.calls[0].htmlBody, "(Choreo Labs Support)"); got != c.want {
				t.Errorf("support label present = %v, want %v", got, c.want)
			}
		})
	}
}

// TestDispatcher_Handle_CaseAcknowledged verifies the happy path: a
// case.acknowledged event posts exactly one Google Chat alert (no email —
// see events.CaseAcknowledgedPayload's own doc comment) with the severity
// mapped to its display label/color, the case reference, and the
// acknowledger's name.
func TestDispatcher_Handle_CaseAcknowledged(t *testing.T) {
	mock := &mockEmailSender{}
	chat := &mockGoogleChatSender{}
	d := newTestDispatcher(mock, chat, &mockCallSender{})

	record := eventbus.Record{Value: []byte(`{"type":"case.acknowledged","entityId":"CASE-1","payload":{"caseId":"CASE-1","caseNumber":"CS0001001","wso2CaseId":"WSO2-1000","severity":"CRITICAL","product":"api-manager","acknowledgerName":"Jane Doe"}}`)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(mock.calls) != 0 {
		t.Errorf("expected no email sent for case.acknowledged, got %d", len(mock.calls))
	}
	if len(chat.caseAcknowledgedCalls) != 1 {
		t.Fatalf("expected 1 Google Chat alert sent, got %d", len(chat.caseAcknowledgedCalls))
	}
	got := chat.caseAcknowledgedCalls[0]
	if got.audience != chataudience.IncidentMonitor || got.severityLabel != "Critical (P1)" || got.caseNumber != "CS0001001" ||
		got.wso2CaseID != "WSO2-1000" || got.acknowledgerName != "Jane Doe" {
		t.Errorf("unexpected SendCaseAcknowledgedAlert args: %+v", got)
	}
}

// TestDispatcher_Handle_CaseAcknowledged_BlankSeverityRendersUnknownNotEmpty
// is a regression test: severity is optional on CaseAcknowledgedPayload, and
// severityLabelAndColor used to return the empty string verbatim for a blank
// input, rendering an empty <font>...</font> element in the Chat card
// instead of something readable.
func TestDispatcher_Handle_CaseAcknowledged_BlankSeverityRendersUnknownNotEmpty(t *testing.T) {
	chat := &mockGoogleChatSender{}
	d := newTestDispatcher(&mockEmailSender{}, chat, &mockCallSender{})

	record := eventbus.Record{Value: []byte(`{"type":"case.acknowledged","entityId":"CASE-1","payload":{"caseId":"CASE-1","caseNumber":"CS0001001","product":"api-manager","acknowledgerName":"Jane Doe"}}`)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(chat.caseAcknowledgedCalls) != 1 {
		t.Fatalf("expected 1 Google Chat alert sent, got %d", len(chat.caseAcknowledgedCalls))
	}
	if got := chat.caseAcknowledgedCalls[0].severityLabel; got != "Unknown" {
		t.Errorf("severityLabel = %q, want %q for a blank severity", got, "Unknown")
	}
}

// TestDispatcher_Handle_CaseAcknowledged_SecurityReportAnalysisOmitsSeverity
// verifies a security_report_analysis ack event posts the dedicated
// SendSecurityReportAnalysisAcknowledgedAlert card — which has no severity
// line at all — instead of SendCaseAcknowledgedAlert's own "Unknown"
// fallback for a type that never carries a severity.
func TestDispatcher_Handle_CaseAcknowledged_SecurityReportAnalysisOmitsSeverity(t *testing.T) {
	chat := &mockGoogleChatSender{}
	d := newTestDispatcher(&mockEmailSender{}, chat, &mockCallSender{})

	record := eventbus.Record{Value: []byte(`{"type":"case.acknowledged","entityId":"CASE-1","payload":{"caseId":"CASE-1","caseNumber":"CS0001001","wso2CaseId":"WSO2-1000","caseType":"SECURITY_REPORT_ANALYSIS","acknowledgerName":"Jane Doe"}}`)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(chat.caseAcknowledgedCalls) != 0 {
		t.Errorf("expected SendCaseAcknowledgedAlert NOT to be called for a security_report_analysis case, got %d call(s)", len(chat.caseAcknowledgedCalls))
	}
	if len(chat.securityReportAnalysisAcknowledgedCalls) != 1 {
		t.Fatalf("expected 1 SendSecurityReportAnalysisAcknowledgedAlert call, got %d", len(chat.securityReportAnalysisAcknowledgedCalls))
	}
	got := chat.securityReportAnalysisAcknowledgedCalls[0]
	if got.audience != chataudience.IncidentMonitor || got.caseNumber != "CS0001001" || got.wso2CaseID != "WSO2-1000" || got.acknowledgerName != "Jane Doe" {
		t.Errorf("unexpected SendSecurityReportAnalysisAcknowledgedAlert args: %+v", got)
	}
}

// TestDispatcher_Handle_CaseAcknowledged_ForgetsAfterFullSuccess mirrors
// TestDispatcher_Handle_CaseCreated_ForgetsAfterFullSuccess: once
// case.acknowledged's one and only reaction (the Chat alert) succeeds, its
// claim must not leak in d.done forever.
func TestDispatcher_Handle_CaseAcknowledged_ForgetsAfterFullSuccess(t *testing.T) {
	chat := &mockGoogleChatSender{}
	d := newTestDispatcher(&mockEmailSender{}, chat, &mockCallSender{})

	record := eventbus.Record{Topic: "case-events", Partition: 1, Offset: 42, Value: []byte(`{"type":"case.acknowledged","entityId":"CASE-1","payload":{"caseId":"CASE-1","caseNumber":"CS0001001","severity":"HIGH","product":"api-manager","acknowledgerName":"Jane Doe"}}`)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(d.done) != 0 {
		t.Errorf("done map should be empty after full success, has %d entries", len(d.done))
	}
}

// TestDispatcher_Handle_CaseAcknowledged_RetryAfterChatFailureResends
// verifies the actual retry contract for this single-channel handler: a
// Chat send that fails releases its claim (via claim's own failure path,
// not record.NoMoreRetries — see handleCaseAcknowledged's own doc comment
// for why there's no cross-call release race to guard against here), so a
// subsequent retry of the exact same record content genuinely re-attempts
// it, and eventually succeeds once the failure clears.
func TestDispatcher_Handle_CaseAcknowledged_RetryAfterChatFailureResends(t *testing.T) {
	chat := &mockGoogleChatSender{err: errors.New("webhook unreachable")}
	d := newTestDispatcher(&mockEmailSender{}, chat, &mockCallSender{})

	record := eventbus.Record{Value: []byte(`{"type":"case.acknowledged","entityId":"CASE-1","payload":{"caseId":"CASE-1","caseNumber":"CS0001001","severity":"HIGH","product":"api-manager","acknowledgerName":"Jane Doe"}}`)}

	if err := d.Handle(context.Background(), record); err == nil {
		t.Fatal("expected the chat error to propagate on the first attempt")
	}
	chat.err = nil
	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("retry: Handle() error = %v, want nil once the failure clears", err)
	}
	// Both the failed first attempt and the succeeding retry actually
	// invoked SendCaseAcknowledgedAlert — claim's failure path releases the
	// key precisely so the retry genuinely re-attempts it, rather than
	// silently treating the record as already handled.
	if len(chat.caseAcknowledgedCalls) != 2 {
		t.Errorf("expected 2 send attempts (1 failed, 1 succeeded), got %d", len(chat.caseAcknowledgedCalls))
	}
}

// TestDurableDedup_SkipsARedeliveredAlreadySucceededRecord is the
// regression test for the actual, reported incident: a Kafka
// consumer-group rebalance/restart redelivering a record this process
// already handled completely and successfully, resending its Chat card a
// second time. With WithDurableDedup configured, a THIRD call with the
// exact same record content, after the first already succeeded, must not
// reach the handler at all.
func TestDurableDedup_SkipsARedeliveredAlreadySucceededRecord(t *testing.T) {
	chat := &mockGoogleChatSender{}
	d := newTestDispatcher(&mockEmailSender{}, chat, &mockCallSender{}).WithDurableDedup(newFakeDurableDedup())

	record := eventbus.Record{Value: []byte(`{"type":"case.acknowledged","entityId":"CASE-1","payload":{"caseId":"CASE-1","caseNumber":"CS0001001","severity":"HIGH","product":"api-manager","acknowledgerName":"Jane Doe"}}`)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("first Handle() error = %v, want nil", err)
	}
	if len(chat.caseAcknowledgedCalls) != 1 {
		t.Fatalf("expected 1 send after the first delivery, got %d", len(chat.caseAcknowledgedCalls))
	}

	// A later redelivery of the identical record -- same bytes, same
	// recordBaseKey -- simulating a rebalance/restart replaying from a
	// stale committed offset.
	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("redelivered Handle() error = %v, want nil (skipped, not an error)", err)
	}
	if len(chat.caseAcknowledgedCalls) != 1 {
		t.Errorf("chat calls = %d after a redelivery of an already-succeeded record, want still 1 (no duplicate send)", len(chat.caseAcknowledgedCalls))
	}
}

// TestDurableDedup_DoesNotBlockAGenuineRetryAfterFailure confirms durable
// dedup does not regress the ordinary, far more common retry case: a
// record whose handler genuinely failed must still be retried successfully
// once the failure clears, exactly as it already does with no durable
// dedup configured (see the sibling test with the same name minus this
// prefix) -- the claim is released on failure specifically so this keeps
// working.
func TestDurableDedup_DoesNotBlockAGenuineRetryAfterFailure(t *testing.T) {
	chat := &mockGoogleChatSender{err: errors.New("webhook unreachable")}
	d := newTestDispatcher(&mockEmailSender{}, chat, &mockCallSender{}).WithDurableDedup(newFakeDurableDedup())

	record := eventbus.Record{Value: []byte(`{"type":"case.acknowledged","entityId":"CASE-1","payload":{"caseId":"CASE-1","caseNumber":"CS0001001","severity":"HIGH","product":"api-manager","acknowledgerName":"Jane Doe"}}`)}

	if err := d.Handle(context.Background(), record); err == nil {
		t.Fatal("expected the chat error to propagate on the first attempt")
	}
	chat.err = nil
	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("retry: Handle() error = %v, want nil once the failure clears", err)
	}
	if len(chat.caseAcknowledgedCalls) != 2 {
		t.Errorf("expected 2 send attempts (1 failed, 1 succeeded) with durable dedup configured, got %d", len(chat.caseAcknowledgedCalls))
	}
}

// TestDurableDedup_RedisSetNXErrorFailsOpen confirms a durable-dedup check
// that itself fails (Redis unreachable) never blocks processing a record —
// the in-memory done/chatKey guards elsewhere still apply regardless.
func TestDurableDedup_RedisSetNXErrorFailsOpen(t *testing.T) {
	chat := &mockGoogleChatSender{}
	dedup := newFakeDurableDedup()
	dedup.setNXErr = errors.New("redis unavailable")
	d := newTestDispatcher(&mockEmailSender{}, chat, &mockCallSender{}).WithDurableDedup(dedup)

	record := eventbus.Record{Value: []byte(`{"type":"case.acknowledged","entityId":"CASE-1","payload":{"caseId":"CASE-1","caseNumber":"CS0001001","severity":"HIGH","product":"api-manager","acknowledgerName":"Jane Doe"}}`)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v, want nil -- a durable dedup check failure must fail open", err)
	}
	if len(chat.caseAcknowledgedCalls) != 1 {
		t.Errorf("chat calls = %d, want 1 -- the record must still be processed despite the Redis error", len(chat.caseAcknowledgedCalls))
	}
}

// TestDurableDedup_NilRedisDedupIsANoOp confirms a deployment that never
// calls WithDurableDedup (no Redis configured, the same posture every
// pre-existing test in this file already exercises) behaves exactly as
// before this feature existed -- a redelivery of an already-succeeded
// record is NOT caught, since the durable mechanism simply isn't
// available, same as every other optional feature in this package.
func TestDurableDedup_NilRedisDedupIsANoOp(t *testing.T) {
	chat := &mockGoogleChatSender{}
	d := newTestDispatcher(&mockEmailSender{}, chat, &mockCallSender{})

	record := eventbus.Record{Value: []byte(`{"type":"case.acknowledged","entityId":"CASE-1","payload":{"caseId":"CASE-1","caseNumber":"CS0001001","severity":"HIGH","product":"api-manager","acknowledgerName":"Jane Doe"}}`)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("first Handle() error = %v, want nil", err)
	}
	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("second Handle() error = %v, want nil", err)
	}
	if len(chat.caseAcknowledgedCalls) != 2 {
		t.Errorf("chat calls = %d, want 2 -- with no durable dedup configured, a second delivery is processed again, unaffected by this feature", len(chat.caseAcknowledgedCalls))
	}
}

// TestDurableDedup_UsesShortTTLBeforeDispatchAndExtendsOnlyOnSuccess is the
// regression test for a CodeRabbit-caught gap: claiming at the full 3-day
// durableDedupTTL BEFORE dispatchByType ever ran would mean a process
// killed mid-handler left the record claimed -- indistinguishable from
// "succeeded" -- for up to 3 days, even though it was never sent. Confirms
// the actual sequence: SetNX (the short in-progress claim) happens before
// the chat send, and Set (the long-lived "done" extension) happens only
// after it succeeds -- Del is never called on a success path.
func TestDurableDedup_UsesShortTTLBeforeDispatchAndExtendsOnlyOnSuccess(t *testing.T) {
	chat := &mockGoogleChatSender{}
	dedup := newFakeDurableDedup()
	d := newTestDispatcher(&mockEmailSender{}, chat, &mockCallSender{}).WithDurableDedup(dedup)

	record := eventbus.Record{Value: []byte(`{"type":"case.acknowledged","entityId":"CASE-1","payload":{"caseId":"CASE-1","caseNumber":"CS0001001","severity":"HIGH","product":"api-manager","acknowledgerName":"Jane Doe"}}`)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v, want nil", err)
	}
	if dedup.setNXCalls != 1 {
		t.Errorf("SetNX calls = %d, want 1 (the short in-progress claim, taken before dispatch)", dedup.setNXCalls)
	}
	if dedup.setCalls != 1 {
		t.Errorf("Set calls = %d, want 1 (extending the claim to its full TTL after a successful send)", dedup.setCalls)
	}
	if dedup.delCalls != 0 {
		t.Errorf("Del calls = %d, want 0 -- a successful record must never release its claim", dedup.delCalls)
	}
}

// TestDurableDedup_CrashMidHandlerSelfHealsAfterInProgressTTLExpires is the
// regression test for the actual crash scenario CodeRabbit's review
// described: a process killed (OOM, deploy, crash) after claiming a record
// but before dispatchByType ever returns leaves the short in-progress
// marker behind with no release ever running. Simulates that exact
// sequence directly -- pre-claim the key the way durablyClaimRecord would,
// then let the in-progress TTL "expire" (this fake's own expire helper,
// since it has no real TTL countdown) -- and confirms a fresh delivery of
// the same record afterward is processed normally rather than being
// skipped as if it were a stale repeat of an already-done record. Before
// the two-state (short in-progress / long done) fix, this exact scenario
// meant the notification was silently, permanently dropped: the crashed
// attempt's claim lived at the full 3-day TTL, so eventbus.Consumer's
// redelivery would have found the record already "claimed" and committed
// its offset without ever sending anything.
func TestDurableDedup_CrashMidHandlerSelfHealsAfterInProgressTTLExpires(t *testing.T) {
	chat := &mockGoogleChatSender{}
	dedup := newFakeDurableDedup()
	d := newTestDispatcher(&mockEmailSender{}, chat, &mockCallSender{}).WithDurableDedup(dedup)

	record := eventbus.Record{Value: []byte(`{"type":"case.acknowledged","entityId":"CASE-1","payload":{"caseId":"CASE-1","caseNumber":"CS0001001","severity":"HIGH","product":"api-manager","acknowledgerName":"Jane Doe"}}`)}
	baseKey := recordBaseKey(record)

	// Simulate a crashed earlier attempt: it claimed the record (the short
	// in-progress marker a real durablyClaimRecord call would have taken)
	// but never got anywhere near markRecordDone or releaseDurableRecordClaim
	// -- the process just died.
	dedup.SetNX(context.Background(), durableDedupKeyPrefix+baseKey, 1, durableDedupInProgressTTL)
	if len(chat.caseAcknowledgedCalls) != 0 {
		t.Fatal("test setup error: no chat send should have happened yet")
	}

	// A real redelivery arriving while the crashed attempt's short marker is
	// still live must still be skipped -- it might genuinely still be
	// in-flight on another instance.
	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() while in-progress marker is live: error = %v, want nil", err)
	}
	if len(chat.caseAcknowledgedCalls) != 0 {
		t.Fatal("chat sent while the record's in-progress marker was still live -- should have been skipped as possibly still in-flight")
	}

	// Once the short in-progress TTL actually expires, exactly as it would
	// in real Redis minutes after the crash, the next redelivery must be
	// treated as new and genuinely processed -- not lost forever.
	dedup.expire(durableDedupKeyPrefix + baseKey)
	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() after the in-progress marker expired: error = %v, want nil", err)
	}
	if len(chat.caseAcknowledgedCalls) != 1 {
		t.Errorf("chat calls = %d, want 1 -- the crashed attempt's claim must self-heal once its short TTL expires, not drop the notification forever", len(chat.caseAcknowledgedCalls))
	}
}

func TestDispatcher_Handle_SeverityChanged(t *testing.T) {
	mock := &mockEmailSender{}
	chat := &mockGoogleChatSender{}
	d := newTestDispatcher(mock, chat, &mockCallSender{})

	record := eventbus.Record{Value: []byte(`{"type":"case.severity_changed","entityId":"CASE-1","payload":{"projectId":"PROJ-1","caseId":"CASE-1","caseNumber":"CS0001001","wso2CaseId":"WSO2-1000","caseTitle":"Something broke","oldSeverity":"LOW","newSeverity":"HIGH","product":"api-manager","recipients":["test-recipient@example.com"]}}`)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}

	if len(mock.calls) != 1 {
		t.Fatalf("expected 1 email sent, got %d", len(mock.calls))
	}
	gotEmail := mock.calls[0]
	if len(gotEmail.to) != 1 || gotEmail.to[0] != testRecipient {
		t.Errorf("to = %v, want [%s]", gotEmail.to, testRecipient)
	}
	if !strings.Contains(gotEmail.htmlBody, "Low(S4)") || !strings.Contains(gotEmail.htmlBody, "High(S2)") {
		t.Error("htmlBody does not contain both the old and new severity labels")
	}

	if len(chat.severityChangedCalls) != 1 {
		t.Fatalf("expected 1 Google Chat alert sent, got %d", len(chat.severityChangedCalls))
	}
	gotChat := chat.severityChangedCalls[0]
	if gotChat.audience != chataudience.IncidentMonitor || gotChat.oldSeverityLabel != "Low (P4)" || gotChat.newSeverityLabel != "High (P2)" || gotChat.caseLink != "https://csm.example/cases/CASE-1" {
		t.Errorf("unexpected SendSeverityChangedAlert args: %+v", gotChat)
	}
	if gotChat.productName != "api-manager" {
		t.Errorf("SendSeverityChangedAlert productName = %q, want the payload's product %q", gotChat.productName, "api-manager")
	}
}

// TestDispatcher_Handle_SeverityChanged_RevisesSLAClocks confirms
// handleSeverityChanged calls slaEngine.ReviseClocks with the payload's own
// new severity and display fields -- the fix for a real, reported gap:
// before this, nothing here ever reacted to case.severity_changed at all,
// so a case's Redis-held SLA tracking kept ticking down its OLD severity's
// clock, under its OLD duration, indefinitely.
func TestDispatcher_Handle_SeverityChanged_RevisesSLAClocks(t *testing.T) {
	sla := &mockSLAEngine{}
	d := newTestDispatcher(&mockEmailSender{}, &mockGoogleChatSender{}, &mockCallSender{}).WithSLAEngine(sla)

	record := eventbus.Record{Value: []byte(`{"type":"case.severity_changed","entityId":"CASE-1","payload":{"projectId":"PROJ-1","caseId":"CASE-1","caseNumber":"CS0001001","wso2CaseId":"WSO2-1000","caseTitle":"Something broke","oldSeverity":"LOW","newSeverity":"HIGH","product":"api-manager","team":"Phoenix","recipients":["test-recipient@example.com"]}}`)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}

	if len(sla.reviseCalls) != 1 {
		t.Fatalf("expected 1 ReviseClocks call, got %d", len(sla.reviseCalls))
	}
	got := sla.reviseCalls[0]
	if got.caseID != "CASE-1" || got.priority != "HIGH" || got.caseNumber != "CS0001001" || got.wso2CaseID != "WSO2-1000" || got.caseTitle != "Something broke" || got.product != "api-manager" || got.team != "Phoenix" {
		t.Errorf("unexpected ReviseClocks args: %+v", got)
	}
	if got.newType != "" {
		t.Errorf("newType = %q, want empty -- a severity change never changes the case's type", got.newType)
	}
}

// TestDispatcher_Handle_CaseTypeChanged_RevisesSLAClocksWithNewType guards a
// CodeRabbit-caught gap: handleCaseTypeChanged decoded the payload's own
// NewType but never passed it through to ReviseClocks, so a case
// transferring into a service request kept its stale pre-transfer CaseType
// in this engine's own Redis metadata forever -- the breach-alert suppression
// guard added for service requests could then never catch it.
func TestDispatcher_Handle_CaseTypeChanged_RevisesSLAClocksWithNewType(t *testing.T) {
	sla := &mockSLAEngine{}
	d := newTestDispatcher(&mockEmailSender{}, &mockGoogleChatSender{}, &mockCallSender{}).WithSLAEngine(sla)

	record := eventbus.Record{Value: []byte(`{"type":"case.type_changed","entityId":"CASE-1","payload":{"caseId":"CASE-1","caseNumber":"CS0001001","wso2CaseId":"WSO2-1000","caseTitle":"Need an upgrade","product":"api-manager","team":"Phoenix","previousType":"case","newType":"service_request"}}`)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}

	if len(sla.reviseCalls) != 1 {
		t.Fatalf("expected 1 ReviseClocks call, got %d", len(sla.reviseCalls))
	}
	got := sla.reviseCalls[0]
	if got.caseID != "CASE-1" || got.newType != "service_request" {
		t.Errorf("unexpected ReviseClocks args: %+v, want newType %q", got, "service_request")
	}
}

// TestDispatcher_Handle_SeverityChanged_NoEngineConfigured_NoError verifies
// an unconfigured slaEngine is a silent no-op, same posture as every other
// slaEngine call site in this file.
func TestDispatcher_Handle_SeverityChanged_NoEngineConfigured_NoError(t *testing.T) {
	d := newTestDispatcher(&mockEmailSender{}, &mockGoogleChatSender{}, &mockCallSender{})

	record := eventbus.Record{Value: []byte(`{"type":"case.severity_changed","entityId":"CASE-1","payload":{"projectId":"PROJ-1","caseId":"CASE-1","oldSeverity":"LOW","newSeverity":"HIGH","product":"api-manager","recipients":["test-recipient@example.com"]}}`)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
}

// TestDispatcher_Handle_SeverityChanged_ChatByNewSeverity covers the product
// rule: a move TO low severity (S4) posts no Incident Monitor chat, a move to
// any of S0-S3 (including an upgrade out of S4) does. The email reaction is
// independent and always happens.
func TestDispatcher_Handle_SeverityChanged_ChatByNewSeverity(t *testing.T) {
	tests := []struct {
		name         string
		oldSev       string
		newSev       string
		wantChatSent bool
	}{
		{"S2 to S4 skipped", "HIGH", "LOW", false},
		{"S1 to S4 skipped", "CRITICAL", "LOW", false},
		{"S0 to S4 skipped", "CATASTROPHIC", "LOW", false},
		{"S3 to S4 skipped", "MEDIUM", "LOW", false},
		{"lowercase new severity skipped", "HIGH", " low ", false},
		{"S4 to S2 sent", "LOW", "HIGH", true},
		{"S4 to S0 sent", "LOW", "CATASTROPHIC", true},
		{"S3 to S2 sent", "MEDIUM", "HIGH", true},
		{"S2 to S0 sent", "HIGH", "CATASTROPHIC", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mock := &mockEmailSender{}
			chat := &mockGoogleChatSender{}
			d := newTestDispatcher(mock, chat, &mockCallSender{})

			payload := fmt.Sprintf(`{"type":"case.severity_changed","entityId":"CASE-1","payload":{"projectId":"PROJ-1","caseId":"CASE-1","caseNumber":"CS0001001","oldSeverity":%q,"newSeverity":%q,"product":"api-manager","recipients":["test-recipient@example.com"]}}`, tt.oldSev, tt.newSev)
			record := eventbus.Record{Topic: "case-events", Partition: 1, Offset: 7, Value: []byte(payload)}

			if err := d.Handle(context.Background(), record); err != nil {
				t.Fatalf("Handle() error = %v", err)
			}
			wantChats := 0
			if tt.wantChatSent {
				wantChats = 1
			}
			if got := len(chat.severityChangedCalls); got != wantChats {
				t.Errorf("chat alerts = %d, want %d", got, wantChats)
			}
			if len(mock.calls) != 1 {
				t.Errorf("emails sent = %d, want 1 (email is independent of the chat rule)", len(mock.calls))
			}
			if len(d.done) != 0 {
				t.Errorf("done map should be empty after full success, has %d entries", len(d.done))
			}
		})
	}
}

// TestDispatcher_Handle_SeverityChanged_ChatFailureStillSendsEmail verifies
// the two reactions are independent, mirroring
// TestDispatcher_Handle_CaseCreated_ChatFailureStillSendsEmail.
func TestDispatcher_Handle_SeverityChanged_ChatFailureStillSendsEmail(t *testing.T) {
	mock := &mockEmailSender{}
	chat := &mockGoogleChatSender{err: errors.New("webhook unreachable")}
	d := newTestDispatcher(mock, chat, &mockCallSender{})

	record := eventbus.Record{Value: []byte(`{"type":"case.severity_changed","entityId":"CASE-1","payload":{"projectId":"PROJ-1","caseId":"CASE-1","oldSeverity":"LOW","newSeverity":"HIGH","product":"api-manager","recipients":["test-recipient@example.com"]}}`)}

	if err := d.Handle(context.Background(), record); err == nil {
		t.Fatal("expected the chat error to propagate")
	}
	if len(mock.calls) != 1 {
		t.Fatal("expected the email to still be sent despite the chat failure")
	}
}

// TestDispatcher_Handle_SeverityChanged_EmailFailureStillSendsChat is the
// mirror image of ChatFailureStillSendsEmail above — a failing email
// (groupByLink itself, here) must not suppress the independent Chat alert,
// same "both attempted even if one fails" reasoning handleCaseCreated's
// own Chat block uses.
func TestDispatcher_Handle_SeverityChanged_EmailFailureStillSendsChat(t *testing.T) {
	chat := &mockGoogleChatSender{}
	links := &mockLinkResolver{err: errors.New("entity-service unreachable")}
	d := NewDispatcher(&mockEmailSender{}, chat, &mockCallSender{}, links, true, false, nil, true, "", nil)

	record := eventbus.Record{Value: []byte(`{"type":"case.severity_changed","entityId":"CASE-1","payload":{"projectId":"PROJ-1","caseId":"CASE-1","oldSeverity":"LOW","newSeverity":"HIGH","product":"api-manager","recipients":["test-recipient@example.com"]}}`)}

	if err := d.Handle(context.Background(), record); err == nil {
		t.Fatal("expected the link-resolution error to propagate")
	}
	if len(chat.severityChangedCalls) != 1 {
		t.Fatalf("expected the chat alert to still be sent despite the email failure, got %d calls", len(chat.severityChangedCalls))
	}
}

// TestDispatcher_Handle_SeverityChanged_ForgetsAfterFullSuccess mirrors
// TestDispatcher_Handle_CaseCreated_ForgetsAfterFullSuccess.
func TestDispatcher_Handle_SeverityChanged_ForgetsAfterFullSuccess(t *testing.T) {
	mock := &mockEmailSender{}
	chat := &mockGoogleChatSender{}
	d := newTestDispatcher(mock, chat, &mockCallSender{})

	record := eventbus.Record{Topic: "case-events", Partition: 1, Offset: 42, Value: []byte(`{"type":"case.severity_changed","entityId":"CASE-1","payload":{"projectId":"PROJ-1","caseId":"CASE-1","oldSeverity":"LOW","newSeverity":"HIGH","product":"api-manager","recipients":["test-recipient@example.com"]}}`)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(d.done) != 0 {
		t.Errorf("done map should be empty after full success, has %d entries", len(d.done))
	}
}

// TestDispatcher_Handle_TwoRecipientsTwoLinks_SendsTwoEmails is the core
// regression test for the recipientlinks migration: a comment-added event
// with two recipients that resolve to two different portal links must
// result in two separate SendEmail calls, each to only the recipient(s) who
// resolved to that link, each body carrying that link — not one shared
// email with one link for everyone.
func TestDispatcher_Handle_TwoRecipientsTwoLinks_SendsTwoEmails(t *testing.T) {
	mock := &mockEmailSender{}
	links := &mockLinkResolver{linkFor: func(email string) string {
		if email == "customer@acme.com" {
			return "https://customer.example.com/projects/PROJ-1/support/cases/CASE-1"
		}
		return "https://csm.example.com/cases/CASE-1"
	}}
	d := NewDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{}, links, true, false, nil, true, "", nil)

	record := eventbus.Record{Value: []byte(`{"type":"case.comment_added","entityId":"CASE-1","payload":{"name":"Commenter","projectId":"PROJ-1","caseId":"CASE-1","caseTitle":"Something broke","caseComment":"fixed it","commentId":"C-1","recipients":["customer@acme.com","agent@wso2.com"]}}`)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(mock.calls) != 2 {
		t.Fatalf("expected 2 emails sent (one per resolved link), got %d", len(mock.calls))
	}
	byRecipient := make(map[string]sentEmail)
	for _, call := range mock.calls {
		if len(call.to) != 1 {
			t.Fatalf("each group should have exactly 1 recipient here, got %v", call.to)
		}
		byRecipient[call.to[0]] = call
	}
	customerEmail, ok := byRecipient["customer@acme.com"]
	if !ok {
		t.Fatal("no email sent to customer@acme.com")
	}
	if !strings.Contains(customerEmail.htmlBody, "https://customer.example.com/projects/PROJ-1/support/cases/CASE-1") {
		t.Errorf("customer email body = %q, want the customer portal link", customerEmail.htmlBody)
	}
	agentEmail, ok := byRecipient["agent@wso2.com"]
	if !ok {
		t.Fatal("no email sent to agent@wso2.com")
	}
	if !strings.Contains(agentEmail.htmlBody, "https://csm.example.com/cases/CASE-1") {
		t.Errorf("agent email body = %q, want the CSM portal link", agentEmail.htmlBody)
	}
}

// TestDispatcher_Handle_DefaultCSMEmailCC_OnlyOnCSMGroup is the regression
// test for Dispatcher.defaultCSMEmailCC: a comment-added event with
// recipients spanning both the customer-portal and CSM-portal groups must
// CC the configured default only on the CSM-portal group's own SendEmail
// call — the customer-portal group's call must carry no cc at all.
func TestDispatcher_Handle_DefaultCSMEmailCC_OnlyOnCSMGroup(t *testing.T) {
	mock := &mockEmailSender{}
	links := &mockLinkResolver{linkFor: func(email string) string {
		if email == "customer@acme.com" {
			return "https://customer.example.com/projects/PROJ-1/support/cases/CASE-1"
		}
		// Must match (&mockLinkResolver{}).CSMLink("CASE-1") exactly --
		// that's the value sendPerGroup compares caseLink against to
		// decide which group is the CSM one.
		return "https://csm.example/cases/CASE-1"
	}}
	d := NewDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{}, links, true, false, nil, true, "", []string{"cc@wso2.com"})

	record := eventbus.Record{Value: []byte(`{"type":"case.comment_added","entityId":"CASE-1","payload":{"name":"Commenter","projectId":"PROJ-1","caseId":"CASE-1","caseTitle":"Something broke","caseComment":"fixed it","commentId":"C-1","recipients":["customer@acme.com","agent@wso2.com"]}}`)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(mock.calls) != 2 {
		t.Fatalf("expected 2 emails sent, got %d", len(mock.calls))
	}
	byRecipient := make(map[string]sentEmail)
	for _, call := range mock.calls {
		byRecipient[call.to[0]] = call
	}
	csmEmail, ok := byRecipient["agent@wso2.com"]
	if !ok {
		t.Fatal("no email sent to agent@wso2.com")
	}
	if !slices.Equal(csmEmail.cc, []string{"cc@wso2.com"}) {
		t.Errorf("CSM group cc = %v, want [cc@wso2.com]", csmEmail.cc)
	}
	customerEmail, ok := byRecipient["customer@acme.com"]
	if !ok {
		t.Fatal("no email sent to customer@acme.com")
	}
	if customerEmail.cc != nil {
		t.Errorf("customer group cc = %v, want nil -- the default CC must never reach the customer-portal group", customerEmail.cc)
	}
}

// TestDispatcher_Handle_DefaultCSMEmailCC_SuppressedInDebugMode: even for
// the CSM-portal group, EMAIL_DEBUG_MODE must suppress the default CC
// entirely rather than redirect it — a debug run must never leak to the
// real, shared default inbox just because `to` is being redirected to a
// safe test list.
func TestDispatcher_Handle_DefaultCSMEmailCC_SuppressedInDebugMode(t *testing.T) {
	mock := &mockEmailSender{}
	links := &mockLinkResolver{linkFor: func(string) string { return "https://csm.example/cases/CASE-1" }}
	d := NewDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{}, links, true, true, []string{"debug@wso2.com"}, true, "", []string{"cc@wso2.com"})

	record := eventbus.Record{Value: []byte(`{"type":"case.comment_added","entityId":"CASE-1","payload":{"name":"Commenter","projectId":"PROJ-1","caseId":"CASE-1","caseTitle":"Something broke","caseComment":"fixed it","commentId":"C-1","recipients":["agent@wso2.com"]}}`)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(mock.calls) != 1 {
		t.Fatalf("expected 1 email sent, got %d", len(mock.calls))
	}
	if mock.calls[0].cc != nil {
		t.Errorf("cc = %v, want nil -- EMAIL_DEBUG_MODE must suppress the default CC, not redirect it", mock.calls[0].cc)
	}
}

// TestDispatcher_Handle_CommentAdded_RetryDoesNotResendSucceededGroup is a
// regression test: eventbus.Consumer retries the whole Handle call on any
// error. When one recipient group's SendEmail persistently fails while
// another group's already succeeded, the succeeded group must not be
// resent on every retry — only the genuinely failing group should keep
// being attempted. record.NoMoreRetries (not IsFinalAttempt — see
// recordBaseKey/NoMoreRetries' own doc comments) is set true on the last of
// these 3 attempts to simulate this being the last tier with nowhere
// further to retry (e.g. the DLQ topic's own final attempt), so the test
// can also verify no tracking leaks once that's genuinely true.
func TestDispatcher_Handle_CommentAdded_RetryDoesNotResendSucceededGroup(t *testing.T) {
	mock := &mockEmailSender{errFor: func(to []string) error {
		if len(to) == 1 && to[0] == "agent@wso2.com" {
			return errors.New("email service unreachable")
		}
		return nil
	}}
	links := &mockLinkResolver{linkFor: func(email string) string {
		if email == "customer@acme.com" {
			return "https://customer.example.com/projects/PROJ-1/support/cases/CASE-1"
		}
		return "https://csm.example.com/cases/CASE-1"
	}}
	d := NewDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{}, links, true, false, nil, true, "", nil)

	record := eventbus.Record{Topic: "case-events", Partition: 1, Offset: 42, Value: []byte(`{"type":"case.comment_added","entityId":"CASE-1","payload":{"name":"Commenter","projectId":"PROJ-1","caseId":"CASE-1","caseTitle":"Something broke","caseComment":"fixed it","commentId":"C-1","recipients":["customer@acme.com","agent@wso2.com"]}}`)}

	for attempt := 1; attempt <= 3; attempt++ {
		record.NoMoreRetries = attempt == 3
		if err := d.Handle(context.Background(), record); err == nil {
			t.Fatalf("attempt %d: expected the agent group's error to still propagate", attempt)
		}
	}

	customerSends, agentSends := 0, 0
	for _, call := range mock.calls {
		if len(call.to) == 1 && call.to[0] == "customer@acme.com" {
			customerSends++
		}
		if len(call.to) == 1 && call.to[0] == "agent@wso2.com" {
			agentSends++
		}
	}
	if customerSends != 1 {
		t.Errorf("customer group sent %d times across 3 retries, want exactly 1 (already succeeded, should not be resent)", customerSends)
	}
	if agentSends != 3 {
		t.Errorf("agent group attempted %d times across 3 retries, want 3 (the genuinely failing group should keep retrying)", agentSends)
	}
	if len(d.done) != 0 {
		t.Errorf("done map should be empty after the final attempt, has %d entries (leaked tracking for a group that never succeeded)", len(d.done))
	}
}

// TestDispatcher_Handle_TwoRecipientsSameLink_SendsOneEmail proves
// groupByLink batches recipients sharing a resolved link into a single
// SendEmail call, rather than fanning out one call per recipient
// regardless of link.
func TestDispatcher_Handle_TwoRecipientsSameLink_SendsOneEmail(t *testing.T) {
	mock := &mockEmailSender{}
	d := newTestDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{})

	record := eventbus.Record{Value: []byte(`{"type":"case.comment_added","entityId":"CASE-1","payload":{"name":"Commenter","projectId":"PROJ-1","caseId":"CASE-1","caseTitle":"Something broke","caseComment":"fixed it","commentId":"C-1","recipients":["agent1@wso2.com","agent2@wso2.com"]}}`)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(mock.calls) != 1 {
		t.Fatalf("expected 1 email sent (both recipients share a link), got %d", len(mock.calls))
	}
	if len(mock.calls[0].to) != 2 {
		t.Errorf("to = %v, want both recipients batched into the one call", mock.calls[0].to)
	}
}

// TestDispatcher_Handle_ResolveLinksFails_NoEmailSent verifies a
// recipientlinks failure (e.g. entity-service unreachable) fails the whole
// record rather than silently sending to a wrong/default link.
func TestDispatcher_Handle_ResolveLinksFails_NoEmailSent(t *testing.T) {
	mock := &mockEmailSender{}
	links := &mockLinkResolver{err: errors.New("entity-service unreachable")}
	d := NewDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{}, links, true, false, nil, true, "", nil)

	record := eventbus.Record{Value: []byte(`{"type":"case.status_changed","entityId":"CASE-1","payload":{"projectId":"PROJ-1","caseId":"CASE-1","newStatus":"Open","recipients":["test-recipient@example.com"]}}`)}

	if err := d.Handle(context.Background(), record); err == nil {
		t.Fatal("expected the resolver error to propagate")
	}
	if len(mock.calls) != 0 {
		t.Error("SendEmail should not be called when link resolution fails")
	}
}

// TestDispatcher_Handle_EmptyRecipients exercises events.Validate, the only
// validation boundary this service has left (see Handle's doc comment) —
// Dispatcher.groupByLink has its own defensive backstop for the same case,
// but Validate should reject this before groupByLink is ever reached.
func TestDispatcher_Handle_EmptyRecipients(t *testing.T) {
	mock := &mockEmailSender{}
	d := newTestDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{})

	record := eventbus.Record{Value: []byte(`{"type":"case.status_changed","entityId":"CASE-1","payload":{"projectId":"PROJ-1","caseId":"CASE-1","newStatus":"Open","recipients":[]}}`)}

	if err := d.Handle(context.Background(), record); err == nil {
		t.Fatal("expected an error when the payload's recipients list is empty")
	}
	if len(mock.calls) != 0 {
		t.Error("SendEmail should not be called when recipients is empty")
	}
}

func TestDispatcher_Handle_InvalidPayload_MissingRequiredField(t *testing.T) {
	mock := &mockEmailSender{}
	d := newTestDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{})

	record := eventbus.Record{Value: []byte(`{"type":"case.status_changed","entityId":"CASE-1","payload":{"projectId":"PROJ-1","caseId":"CASE-1","recipients":["test-recipient@example.com"]}}`)}

	if err := d.Handle(context.Background(), record); err == nil {
		t.Fatal("expected an error for a payload missing newStatus")
	}
	if len(mock.calls) != 0 {
		t.Error("SendEmail should not be called for an invalid payload")
	}
}

func TestDispatcher_Handle_InvalidPayload_EntityIDMismatch(t *testing.T) {
	mock := &mockEmailSender{}
	d := newTestDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{})

	record := eventbus.Record{Value: []byte(`{"type":"case.status_changed","entityId":"CASE-1","payload":{"projectId":"PROJ-1","caseId":"CASE-2","newStatus":"Open","recipients":["test-recipient@example.com"]}}`)}

	if err := d.Handle(context.Background(), record); err == nil {
		t.Fatal("expected an error when the payload's caseId disagrees with the envelope's entityId")
	}
	if len(mock.calls) != 0 {
		t.Error("SendEmail should not be called for a mismatched entityId/caseId")
	}
}

func TestDispatcher_Handle_UnknownType(t *testing.T) {
	mock := &mockEmailSender{}
	d := newTestDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{})

	record := eventbus.Record{Value: []byte(`{"type":"case.deleted","entityId":"CASE-1","payload":{}}`)}

	if err := d.Handle(context.Background(), record); err == nil {
		t.Fatal("expected an error for an unknown event type")
	}
}

func TestDispatcher_Handle_MalformedEnvelope(t *testing.T) {
	mock := &mockEmailSender{}
	d := newTestDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{})

	record := eventbus.Record{Value: []byte(`not json`)}

	if err := d.Handle(context.Background(), record); err == nil {
		t.Fatal("expected an error for a malformed envelope")
	}
}

func TestDispatcher_Handle_SendFailurePropagates(t *testing.T) {
	mock := &mockEmailSender{err: context.DeadlineExceeded}
	d := newTestDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{})

	record := eventbus.Record{Value: []byte(`{"type":"case.status_changed","entityId":"CASE-1","payload":{"projectId":"PROJ-1","caseId":"CASE-1","newStatus":"Open","recipients":["test-recipient@example.com"]}}`)}

	if err := d.Handle(context.Background(), record); err == nil {
		t.Fatal("expected the underlying SendEmail error to propagate")
	}
}

const validIncidentRecord = `{"type":"incident.created","entityId":"INC-1","payload":{"product":"api-manager","title":"P1 outage","shortDescription":"Everything is down","callTo":"+15551234567"}}`

func TestDispatcher_Handle_IncidentCreated(t *testing.T) {
	call := &mockCallSender{}
	d := NewDispatcher(&mockEmailSender{}, &mockGoogleChatSender{}, call, &mockLinkResolver{}, true, false, nil, true, "", nil)

	record := eventbus.Record{Value: []byte(validIncidentRecord)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(call.calls) != 1 {
		t.Fatalf("expected 1 call placed, got %d", len(call.calls))
	}
	gotCall := call.calls[0]
	if gotCall.to != "+15551234567" {
		t.Errorf("call to = %q, want %q", gotCall.to, "+15551234567")
	}
	if !strings.Contains(gotCall.message, "P1 outage") || !strings.Contains(gotCall.message, "Everything is down") {
		t.Errorf("call message = %q, want it to mention the title and description", gotCall.message)
	}
}

// TestDispatcher_Handle_IncidentCreated_RetryDoesNotResendSucceededCall is a
// regression test: eventbus.Consumer retries the whole Handle call on any
// error. A call that fails releases its claim (via claim's own failure
// path), so a retry genuinely re-attempts it, and once there's truly no
// further retry coming, record.NoMoreRetries (not IsFinalAttempt — see
// NoMoreRetries' own doc comment for why) releases its tracking entry so it
// doesn't stay in d.done forever.
func TestDispatcher_Handle_IncidentCreated_RetryDoesNotResendSucceededCall(t *testing.T) {
	call := &mockCallSender{err: errors.New("twilio unreachable")}
	d := NewDispatcher(&mockEmailSender{}, &mockGoogleChatSender{}, call, &mockLinkResolver{}, true, false, nil, true, "", nil)

	record := eventbus.Record{Topic: "case-events", Partition: 1, Offset: 42, Value: []byte(validIncidentRecord)}

	for attempt := 1; attempt <= 3; attempt++ {
		record.NoMoreRetries = attempt == 3
		if err := d.Handle(context.Background(), record); err == nil {
			t.Fatalf("attempt %d: expected the call error to still propagate", attempt)
		}
	}

	if len(call.calls) != 3 {
		t.Errorf("call attempted %d times across 3 retries, want 3 (the genuinely failing channel should keep retrying)", len(call.calls))
	}
	if len(d.done) != 0 {
		t.Errorf("done map should be empty after the final attempt, has %d entries (leaked tracking for a channel that never succeeded)", len(d.done))
	}
}

// TestDispatcher_Handle_IncidentCreated_ForgetsAfterFullSuccess is a
// regression test for the other direction: once the call succeeds, its
// tracking entry must not leak in d.done forever.
func TestDispatcher_Handle_IncidentCreated_ForgetsAfterFullSuccess(t *testing.T) {
	call := &mockCallSender{}
	d := NewDispatcher(&mockEmailSender{}, &mockGoogleChatSender{}, call, &mockLinkResolver{}, true, false, nil, true, "", nil)

	record := eventbus.Record{Topic: "case-events", Partition: 1, Offset: 42, Value: []byte(validIncidentRecord)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(d.done) != 0 {
		t.Errorf("done map should be empty after full success, has %d entries", len(d.done))
	}
}

// TestDispatcher_Handle_IncidentCreated_UsesDefaultWhenCallToOmitted
// verifies a publisher that can't determine the on-call number itself
// (e.g. entity-service) can omit callTo, and Dispatcher's own configured
// default is used instead.
func TestDispatcher_Handle_IncidentCreated_UsesDefaultWhenCallToOmitted(t *testing.T) {
	call := &mockCallSender{}
	d := NewDispatcher(&mockEmailSender{}, &mockGoogleChatSender{}, call, &mockLinkResolver{}, true, false, nil, true, "+15559998888", nil)

	record := eventbus.Record{Value: []byte(`{"type":"incident.created","entityId":"INC-1","payload":{"title":"P1 outage","shortDescription":"Everything is down"}}`)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(call.calls) != 1 || call.calls[0].to != "+15559998888" {
		t.Fatalf("expected the call to use the default callTo, got %+v", call.calls)
	}
}

// TestDispatcher_Handle_IncidentCreated_SkipsCallWhenNoCallTo verifies that
// when both the payload's callTo and INCIDENT_DEFAULT_CALL_TO are empty (and
// calling is otherwise enabled), the call is skipped instead of being
// attempted with an empty destination, and Handle still succeeds.
func TestDispatcher_Handle_IncidentCreated_SkipsCallWhenNoCallTo(t *testing.T) {
	call := &mockCallSender{}
	d := NewDispatcher(&mockEmailSender{}, &mockGoogleChatSender{}, call, &mockLinkResolver{}, true, false, nil, true, "", nil)

	record := eventbus.Record{Value: []byte(`{"type":"incident.created","entityId":"INC-1","payload":{"product":"api-manager","title":"P1 outage","shortDescription":"Everything is down"}}`)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(call.calls) != 0 {
		t.Errorf("expected no call with no callTo resolved, got %d calls", len(call.calls))
	}
}

// TestDispatcher_Handle_IncidentCreated_CallSendingDisabled verifies the
// CALL_SENDING_ENABLED killswitch: Handle still succeeds, but MakeCall is
// never invoked.
func TestDispatcher_Handle_IncidentCreated_CallSendingDisabled(t *testing.T) {
	call := &mockCallSender{}
	d := NewDispatcher(&mockEmailSender{}, &mockGoogleChatSender{}, call, &mockLinkResolver{}, true, false, nil, false, "", nil)

	record := eventbus.Record{Value: []byte(validIncidentRecord)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(call.calls) != 0 {
		t.Errorf("expected MakeCall to never be invoked while disabled, got %d calls", len(call.calls))
	}
}

// TestDispatcher_Handle_CaseCreated_EmailSendingDisabled verifies the
// EMAIL_SENDING_ENABLED killswitch: Handle still succeeds and the Google
// Chat alert still sends, but SendEmail is never invoked, and the group is
// still tracked as done (a retry doesn't send it once re-enabled either,
// matching CALL_SENDING_ENABLED's own disable-entirely shape) — unlike
// EMAIL_DEBUG_MODE, which still sends, just redirected.
func TestDispatcher_Handle_CaseCreated_EmailSendingDisabled(t *testing.T) {
	mock := &mockEmailSender{}
	chat := &mockGoogleChatSender{}
	d := NewDispatcher(mock, chat, &mockCallSender{}, &mockLinkResolver{}, false, false, nil, true, "", nil)

	record := eventbus.Record{Value: []byte(`{"type":"case.created","entityId":"CASE-1","payload":{"reporterName":"Reporter","projectName":"Proj","projectId":"PROJ-1","caseId":"CASE-1","caseTitle":"Something broke","caseType":"Incident","priority":"P3","createdAt":"2026-01-01","description":"desc","recipients":["test-recipient@example.com"]}}`)}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(mock.calls) != 0 {
		t.Errorf("expected SendEmail to never be invoked while disabled, got %d calls", len(mock.calls))
	}
	if len(chat.caseCreatedCalls) != 1 {
		t.Errorf("expected the chat alert to still be sent, got %d calls", len(chat.caseCreatedCalls))
	}
}

// TestDispatcher_Handle_IgnoresEventTypesOwnedByOtherConsumers verifies that
// records belonging to another consumer group on this shared topic -- the
// slaengine poller's sla.tier_reached, and internal/paging's three
// incident signals -- are a silent no-op here, not an error. Erroring would
// burn this consumer's retries and dead-letter an event that was never broken.
func TestDispatcher_Handle_IgnoresEventTypesOwnedByOtherConsumers(t *testing.T) {
	mock := &mockEmailSender{}
	chat := &mockGoogleChatSender{}
	call := &mockCallSender{}
	d := newTestDispatcher(mock, chat, call)

	records := []string{
		`{"type":"sla.tier_reached","entityId":"CASE-1","payload":{"caseId":"CASE-1","clockType":"response","tier":"50"}}`,
		`{"type":"incident.acknowledged","entityId":"INC-1","payload":{"previousState":"NEW","newState":"IN_PROGRESS"}}`,
		`{"type":"incident.priority_elevated","entityId":"INC-1","payload":{"oldPriority":"MODERATE","newPriority":"HIGH","title":"t"}}`,
		`{"type":"incident.comment_added","entityId":"INC-1","payload":{"commentId":"c-1","isPublic":true}}`,
	}
	for _, r := range records {
		if err := d.Handle(context.Background(), eventbus.Record{Value: []byte(r)}); err != nil {
			t.Errorf("Handle(%s) error = %v, want nil", r, err)
		}
	}
	chatCalls := len(chat.caseCreatedCalls) + len(chat.caseAcknowledgedCalls) + len(chat.severityChangedCalls) + len(chat.securityReportAnalysisCalls)
	if len(mock.calls) != 0 || chatCalls != 0 || len(call.calls) != 0 {
		t.Errorf("expected no notification sent, got email=%d chat=%d call=%d", len(mock.calls), chatCalls, len(call.calls))
	}
}

// TestMaskPhone verifies only the last 4 characters of a phone number
// survive in a log line — the rest must never be recoverable from the
// masked output.
func TestMaskPhone(t *testing.T) {
	tests := []struct {
		phone string
		want  string
	}{
		{"+15551234567", "********4567"},
		{"1234", "****"},
		{"12", "**"},
		{"", ""},
	}
	for _, tt := range tests {
		if got := maskPhone(tt.phone); got != tt.want {
			t.Errorf("maskPhone(%q) = %q, want %q", tt.phone, got, tt.want)
		}
	}
}

// concurrencyProbeCallSender is a callSender that records the highest number
// of MakeCall calls it ever had in flight at once — the invariant
// TestDispatcher_Handle_ConcurrentClaimNeverOverlaps checks — by sleeping
// briefly inside the "critical section" to widen the window a race would
// need to land in. It deliberately does NOT check the total call count: once
// a call completes and Dispatcher.forget releases its claim (the same
// eager-cleanup-on-full-success behavior
// TestDispatcher_Handle_IncidentCreated_ForgetsAfterFullSuccess already pins
// as intentional), a later, independent Handle call legitimately reclaims
// and re-places the call — that is not the race being tested here.
type concurrencyProbeCallSender struct {
	mu        sync.Mutex
	active    int
	maxActive int
	sends     int
}

func (s *concurrencyProbeCallSender) MakeCall(ctx context.Context, to, message string) (notifications.Call, error) {
	s.mu.Lock()
	s.active++
	s.sends++
	if s.active > s.maxActive {
		s.maxActive = s.active
	}
	s.mu.Unlock()

	time.Sleep(5 * time.Millisecond)

	s.mu.Lock()
	s.active--
	s.mu.Unlock()
	return notifications.Call{}, nil
}

// TestDispatcher_Handle_ConcurrentClaimNeverOverlaps is a regression test
// for a real race in the old alreadyDone/markDone pattern: checking "not
// done yet" and marking "done" were two separate lock acquisitions, so two
// Handle calls racing on the same record (e.g. during a Kafka
// consumer-group rebalance transition, which this client's fencing isn't
// guaranteed to make impossible) could both observe an unclaimed channel
// and both attempt the same outbound call before either one recorded it as
// claimed. claim() closes this by checking-and-setting in one lock
// acquisition, so at most one caller is ever inside the send at once —
// concurrencyProbeCallSender's maxActive is what this test actually
// verifies, deliberately not the total send count (see its own doc
// comment for why that's a separate, already-accepted behavior).
func TestDispatcher_Handle_ConcurrentClaimNeverOverlaps(t *testing.T) {
	call := &concurrencyProbeCallSender{}
	d := NewDispatcher(&mockEmailSender{}, &mockGoogleChatSender{}, call, &mockLinkResolver{}, true, false, nil, true, "", nil)

	record := eventbus.Record{Topic: "case-events", Partition: 1, Offset: 42, Value: []byte(validIncidentRecord)}

	const concurrency = 20
	var wg sync.WaitGroup
	wg.Add(concurrency)
	for i := 0; i < concurrency; i++ {
		go func() {
			defer wg.Done()
			_ = d.Handle(context.Background(), record)
		}()
	}
	wg.Wait()

	call.mu.Lock()
	defer call.mu.Unlock()
	if call.maxActive > 1 {
		t.Errorf("maxActive = %d, want at most 1 (two Handle calls were inside MakeCall at the same time — claim() failed to serialize them)", call.maxActive)
	}
	if call.sends < 1 {
		t.Error("expected at least one call to have been placed")
	}
}

// blockingCaseAcknowledgedChatSender's SendCaseAcknowledgedAlert blocks on
// proceed until the test closes it, mirroring blockingEmailSender below for
// handleCaseAcknowledged's single-channel claim race.
type blockingCaseAcknowledgedChatSender struct {
	proceed chan struct{}
	calls   int32
}

func (s *blockingCaseAcknowledgedChatSender) SendCaseCreatedAlert(ctx context.Context, product, severityLabel, severityColor, caseNumber, wso2CaseID, productName, title, team, caseLink string) error {
	return nil
}

func (s *blockingCaseAcknowledgedChatSender) SendSecurityReportAnalysisAlert(ctx context.Context, product, caseNumber, wso2CaseID, productName, title, team, caseLink string) error {
	return nil
}

func (s *blockingCaseAcknowledgedChatSender) SendCaseAcknowledgedAlert(ctx context.Context, product, severityLabel, severityColor, caseNumber, wso2CaseID, caseLink, acknowledgerName string) error {
	atomic.AddInt32(&s.calls, 1)
	<-s.proceed
	return nil
}

func (s *blockingCaseAcknowledgedChatSender) SendSecurityReportAnalysisAcknowledgedAlert(ctx context.Context, product, caseNumber, wso2CaseID, caseLink, acknowledgerName string) error {
	return nil
}

func (s *blockingCaseAcknowledgedChatSender) SendSeverityChangedAlert(ctx context.Context, product, oldSeverityLabel, oldSeverityColor, newSeverityLabel, newSeverityColor, caseNumber, wso2CaseID, productName, title, team, caseLink string) error {
	return nil
}

func (s *blockingCaseAcknowledgedChatSender) SendFrustrationAlert(ctx context.Context, audience, caseNumber, wso2CaseID, productName, reason string, frustrationLevel float64, caseLink string) error {
	return nil
}

func (s *blockingCaseAcknowledgedChatSender) SendSRCreatedAlert(ctx context.Context, audience string, a notifications.SRCreatedAlert) error {
	return nil
}

func (s *blockingCaseAcknowledgedChatSender) SendSRAcknowledgedAlert(ctx context.Context, audience string, a notifications.SRAcknowledgedAlert) error {
	return nil
}

func (s *blockingCaseAcknowledgedChatSender) SendSRCustomerCommentAlert(ctx context.Context, audience string, a notifications.SRCustomerCommentAlert) error {
	return nil
}

func (s *blockingCaseAcknowledgedChatSender) SendIncidentCreatedAlert(ctx context.Context, audience string, a notifications.IncidentCreatedAlert) error {
	return nil
}

func (s *blockingCaseAcknowledgedChatSender) SendIncidentAssignedAlert(ctx context.Context, audience string, a notifications.IncidentAssignedAlert) error {
	return nil
}

func (s *blockingCaseAcknowledgedChatSender) HasAudienceSpace(audience string) bool {
	return false
}

// TestDispatcher_Handle_CaseAcknowledged_LosingConcurrentCallDoesNotReleaseWinnersClaim
// is a regression test for the case.acknowledged analogue of
// TestDispatcher_Handle_LosingConcurrentCallDoesNotReleaseWinnersClaim below:
// handleCaseAcknowledged's release condition used to be
// "record.NoMoreRetries || chatOwned", so a losing concurrent call (one that
// never won the claim, chatOwned false) with NoMoreRetries true would force
// -release the key anyway — right out from under a different, still
// in-flight call genuinely blocked inside SendCaseAcknowledgedAlert. A third
// attempt could then reclaim and send a duplicate acknowledgement alert.
func TestDispatcher_Handle_CaseAcknowledged_LosingConcurrentCallDoesNotReleaseWinnersClaim(t *testing.T) {
	chat := &blockingCaseAcknowledgedChatSender{proceed: make(chan struct{})}
	d := newTestDispatcher(&mockEmailSender{}, chat, &mockCallSender{})

	record := eventbus.Record{Value: []byte(`{"type":"case.acknowledged","entityId":"CASE-1","payload":{"caseId":"CASE-1","caseNumber":"CS0001001","severity":"HIGH","product":"api-manager","acknowledgerName":"Jane Doe"}}`)}
	baseKey := recordBaseKey(record)

	winnerDone := make(chan struct{})
	go func() {
		defer close(winnerDone)
		if err := d.Handle(context.Background(), record); err != nil {
			t.Errorf("winner: Handle() error = %v, want nil", err)
		}
	}()

	for atomic.LoadInt32(&chat.calls) == 0 {
		runtime.Gosched()
	}

	// The loser: a second, concurrent Handle call for the exact same
	// record, with NoMoreRetries set — simulating a DLQ-exhausted delivery
	// racing the still in-flight main-topic winner. It must lose the claim
	// and, per the fix, must not force-release chatKey just because
	// NoMoreRetries is true.
	loserRecord := record
	loserRecord.NoMoreRetries = true
	if err := d.Handle(context.Background(), loserRecord); err != nil {
		t.Fatalf("loser: Handle() error = %v, want nil", err)
	}

	d.doneMu.Lock()
	chatStillClaimed := d.done[baseKey+"/chat"]
	d.doneMu.Unlock()
	if !chatStillClaimed {
		t.Fatal("chatKey was released by the losing call while the winner was still mid-SendCaseAcknowledgedAlert")
	}

	close(chat.proceed)
	<-winnerDone

	if atomic.LoadInt32(&chat.calls) != 1 {
		t.Errorf("chat sent %d times total, want exactly 1", chat.calls)
	}
}

// blockingEmailSender's SendEmail blocks on proceed until the test closes
// it, so a test can deterministically pause a Handle call mid-send instead
// of relying on a fixed sleep to widen a race window.
type blockingEmailSender struct {
	proceed chan struct{}
	calls   int32
}

func (s *blockingEmailSender) FromAddress() string { return "noreply@wso2.com" }

func (s *blockingEmailSender) SendEmailFrom(ctx context.Context, from string, to, cc, bcc, replyTo []string, subject, htmlBody string, attachments []notifications.EmailAttachment) error {
	return s.SendEmail(ctx, to, cc, bcc, replyTo, subject, htmlBody, attachments)
}

func (s *blockingEmailSender) SendEmail(ctx context.Context, to, cc, bcc, replyTo []string, subject, htmlBody string, attachments []notifications.EmailAttachment) error {
	atomic.AddInt32(&s.calls, 1)
	<-s.proceed
	return nil
}

// TestDispatcher_Handle_LosingConcurrentCallDoesNotReleaseWinnersClaim is a
// regression test for a real bug in forgetEmailGroups: it used to release
// every caseLink in the caller's own groups map, not just the ones
// sendPerGroup actually claimed this call. A second, concurrent Handle
// call for the exact same record loses the claim race (claim() correctly
// rejects the already-held key), attempts nothing, and so returns
// sendErr == nil — which used to be read as "the whole call succeeded,
// release every group" and would release the first call's still in-flight
// claim right out from under it. A third attempt (e.g. the next retry)
// could then reclaim and resend an email the first call hadn't even
// finished sending yet — the exact duplicate-email incident this was
// fixed in response to. sendPerGroup now returns which groups THIS call
// actually claimed (owned), and the caller releases only that set on this
// branch, so the losing call here must leave the winner's claim untouched.
func TestDispatcher_Handle_LosingConcurrentCallDoesNotReleaseWinnersClaim(t *testing.T) {
	mock := &blockingEmailSender{proceed: make(chan struct{})}
	d := NewDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{}, &mockLinkResolver{}, true, false, nil, true, "", nil)

	record := eventbus.Record{Value: []byte(`{"type":"case.comment_added","entityId":"CASE-1","payload":{"name":"Commenter","projectId":"PROJ-1","caseId":"CASE-1","caseTitle":"Something broke","caseComment":"fixed it","commentId":"C-1","recipients":["agent@wso2.com"]}}`)}
	key := recordBaseKey(record) + "/email/https://csm.example/cases/CASE-1"

	winnerDone := make(chan struct{})
	go func() {
		defer close(winnerDone)
		if err := d.Handle(context.Background(), record); err != nil {
			t.Errorf("winner: Handle() error = %v, want nil", err)
		}
	}()

	// Wait until the winner has actually claimed the key and is blocked
	// inside SendEmail before running the loser.
	for atomic.LoadInt32(&mock.calls) == 0 {
		runtime.Gosched()
	}

	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("loser: Handle() error = %v, want nil (it should see nothing left to do)", err)
	}

	d.doneMu.Lock()
	stillClaimed := d.done[key]
	d.doneMu.Unlock()
	if !stillClaimed {
		t.Fatal("the losing concurrent call released the key while the winning call was still mid-send")
	}

	close(mock.proceed)
	<-winnerDone

	if calls := atomic.LoadInt32(&mock.calls); calls != 1 {
		t.Errorf("SendEmail called %d times, want exactly 1", calls)
	}
	if len(d.done) != 0 {
		t.Errorf("done map should be empty after the winning call finished successfully, has %d entries", len(d.done))
	}
}

// TestDispatcher_Handle_CaseCreated_ConcurrentBlockedEmailDoesNotDuplicateChat
// is a regression test for CodeRabbit's "heavy lift" finding: a call that
// loses the email claim race attempts nothing for email, so its own errs
// stays empty regardless of whether the record is actually done. The old
// release condition (chatOwned && no local errors) read that as "the whole
// record succeeded" and released chatKey while a different, still
// in-flight call was genuinely mid-SendEmail for the very same record —
// letting that call's own eventual success reclaim and resend the Chat
// alert. Here the winner claims email and blocks in SendEmail; the loser
// (a second, concurrent Handle call for the exact same record) only gets
// to attempt Chat. The loser must not release chatKey while the winner is
// still blocked, and the whole record must end up with exactly one Chat
// send once both calls have finished.
func TestDispatcher_Handle_CaseCreated_ConcurrentBlockedEmailDoesNotDuplicateChat(t *testing.T) {
	email := &blockingEmailSender{proceed: make(chan struct{})}
	chat := &mockGoogleChatSender{}
	d := NewDispatcher(email, chat, &mockCallSender{}, &mockLinkResolver{}, true, false, nil, true, "", nil)

	record := eventbus.Record{Value: []byte(`{"type":"case.created","entityId":"CASE-1","payload":{"reporterName":"Reporter","projectName":"Proj","projectId":"PROJ-1","caseId":"CASE-1","caseTitle":"Something broke","caseType":"Incident","priority":"P3","product":"api-manager","createdAt":"2026-01-01","description":"desc","recipients":["test-recipient@example.com"]}}`)}
	baseKey := recordBaseKey(record)

	winnerDone := make(chan struct{})
	go func() {
		defer close(winnerDone)
		if err := d.Handle(context.Background(), record); err != nil {
			t.Errorf("winner: Handle() error = %v, want nil", err)
		}
	}()

	// Wait until the winner has actually claimed the email group and is
	// blocked inside SendEmail before running the loser.
	for atomic.LoadInt32(&email.calls) == 0 {
		runtime.Gosched()
	}

	// The loser: a second, concurrent Handle call for the exact same
	// record. It loses the email claim (the winner already holds it) and
	// so is the one that gets to attempt the Chat alert.
	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("loser: Handle() error = %v, want nil", err)
	}

	chat.mu.Lock()
	sentSoFar := len(chat.caseCreatedCalls)
	chat.mu.Unlock()
	if sentSoFar != 1 {
		t.Fatalf("chat sent %d times before the winner finished, want exactly 1", sentSoFar)
	}

	// The bug this guards against: the loser releasing chatKey here (having
	// seen a "clean" record with no errors of its own) would let a later
	// attempt reclaim and resend it while the winner is still working.
	d.doneMu.Lock()
	chatStillClaimed := d.done[baseKey+"/chat"]
	d.doneMu.Unlock()
	if !chatStillClaimed {
		t.Fatal("chatKey was released while the winner was still mid-SendEmail")
	}

	close(email.proceed)
	<-winnerDone

	chat.mu.Lock()
	defer chat.mu.Unlock()
	if len(chat.caseCreatedCalls) != 1 {
		t.Errorf("chat sent %d times total, want exactly 1", len(chat.caseCreatedCalls))
	}
}

// TestDispatcher_Handle_SubjectLine_StandardFormat verifies every case.*
// event type's email uses this service's one standard subject format:
// "[Choreo Labs Support] (<wso2 case id>/<case number>) <title>" — a real,
// explicitly-requested requirement, not a preference.
func TestDispatcher_Handle_SubjectLine_StandardFormat(t *testing.T) {
	tests := []struct {
		name   string
		record string
		want   string
	}{
		{
			name:   "case.created",
			record: `{"type":"case.created","entityId":"CASE-1","payload":{"reporterName":"Reporter","projectName":"Proj","projectId":"PROJ-1","caseId":"CASE-1","caseNumber":"CS0001001","wso2CaseId":"WSO2-1000","caseTitle":"Something broke","caseType":"Incident","priority":"P3","createdAt":"2026-01-01","description":"desc","recipients":["test-recipient@example.com"]}}`,
			want:   "[Choreo Labs Support] (WSO2-1000/CS0001001) Something broke",
		},
		{
			name:   "case.comment_added",
			record: `{"type":"case.comment_added","entityId":"CASE-1","payload":{"name":"Commenter","projectId":"PROJ-1","caseId":"CASE-1","caseNumber":"CS0001001","wso2CaseId":"WSO2-1000","caseTitle":"Something broke","caseComment":"fixed it","commentId":"C-1","recipients":["test-recipient@example.com"]}}`,
			want:   "[Choreo Labs Support] (WSO2-1000/CS0001001) Something broke",
		},
		{
			name:   "case.status_changed",
			record: `{"type":"case.status_changed","entityId":"CASE-1","payload":{"projectId":"PROJ-1","caseId":"CASE-1","caseNumber":"CS0001001","wso2CaseId":"WSO2-1000","caseTitle":"Something broke","newStatus":"Open","recipients":["test-recipient@example.com"]}}`,
			want:   "[Choreo Labs Support] (WSO2-1000/CS0001001) Something broke",
		},
		{
			name:   "case.assigned",
			record: `{"type":"case.assigned","entityId":"CASE-1","payload":{"assigneeName":"Assignee","assigneeEmail":"assignee@example.com","projectId":"PROJ-1","caseId":"CASE-1","caseNumber":"CS0001001","wso2CaseId":"WSO2-1000","caseTitle":"Something broke","recipients":["test-recipient@example.com"]}}`,
			want:   "[Choreo Labs Support] (WSO2-1000/CS0001001) Something broke",
		},
		{
			name:   "case.status_changed without wso2CaseId falls back to raw case id",
			record: `{"type":"case.status_changed","entityId":"CASE-1","payload":{"projectId":"PROJ-1","caseId":"CASE-1","caseNumber":"CS0001001","caseTitle":"Something broke","newStatus":"Open","recipients":["test-recipient@example.com"]}}`,
			want:   "[Choreo Labs Support] (CASE-1/CS0001001) Something broke",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mock := &mockEmailSender{}
			d := newTestDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{})
			record := eventbus.Record{Value: []byte(tt.record)}
			if err := d.Handle(context.Background(), record); err != nil {
				t.Fatalf("Handle() error = %v", err)
			}
			if len(mock.calls) != 1 {
				t.Fatalf("expected 1 email sent, got %d", len(mock.calls))
			}
			if mock.calls[0].subject != tt.want {
				t.Errorf("subject = %q, want %q", mock.calls[0].subject, tt.want)
			}
		})
	}
}

// TestDispatcher_Handle_SubjectLine_UsesConfiguredCompanyName: subjectLine
// builds "[<company> Support] ..." from notifications.CompanyName(), not a
// hardcoded "WSO2" — a deployment that configures EMAIL_TEMPLATE_COMPANY_NAME
// must see its own name in the subject, not WSO2's.
func TestDispatcher_Handle_SubjectLine_UsesConfiguredCompanyName(t *testing.T) {
	notifications.SetTemplateCompanyName("Acme")
	t.Cleanup(func() { notifications.SetTemplateCompanyName("Choreo Labs") })

	mock := &mockEmailSender{}
	d := newTestDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{})
	record := eventbus.Record{Value: []byte(`{"type":"case.created","entityId":"CASE-1","payload":{"reporterName":"Reporter","projectName":"Proj","projectId":"PROJ-1","caseId":"CASE-1","caseNumber":"CS0001001","wso2CaseId":"WSO2-1000","caseTitle":"Something broke","caseType":"Incident","priority":"P3","createdAt":"2026-01-01","description":"desc","recipients":["test-recipient@example.com"]}}`)}
	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(mock.calls) != 1 {
		t.Fatalf("expected 1 email sent, got %d", len(mock.calls))
	}
	if want := "[Acme Support] (WSO2-1000/CS0001001) Something broke"; mock.calls[0].subject != want {
		t.Errorf("subject = %q, want %q", mock.calls[0].subject, want)
	}
}

// crRecord builds a change_request.approval_requested record. audience picks
// which portal the link should point at.
func crRecord(audience, projectID string) eventbus.Record {
	return eventbus.Record{Value: []byte(`{"type":"change_request.approval_requested","entityId":"CR-1","payload":{` +
		`"changeRequestId":"CR-1","number":"CHG0031234","state":"REVIEW","audience":"` + audience + `",` +
		`"projectId":"` + projectID + `","groupName":"Devops Review","team":"Choreo",` +
		`"subject":"[WSO2 Support] [CR][Choreo] (CHG0031234) Request for approval - Review",` +
		`"recipients":["` + testRecipient + `"]}}`)}
}

// TestDispatcher_Handle_CRApprovalRequested_UsesTheFlowsSubject: the flow
// reproduces ServiceNow's per-branch wording, so this service must send that
// subject verbatim rather than building one of its own.
func TestDispatcher_Handle_CRApprovalRequested_UsesTheFlowsSubject(t *testing.T) {
	mock := &mockEmailSender{}
	d := newTestDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{})

	if err := d.Handle(context.Background(), crRecord("internal", "")); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(mock.calls) != 1 {
		t.Fatalf("sent %d emails, want 1", len(mock.calls))
	}
	sent := mock.calls[0]
	if want := "[Choreo Labs Support] [CR][Choreo] (CHG0031234) Request for approval - Review"; sent.subject != want {
		t.Errorf("subject = %q, want the flow's own %q", sent.subject, want)
	}
	if len(sent.to) != 1 || sent.to[0] != testRecipient {
		t.Errorf("to = %v, want the payload's resolved recipients verbatim", sent.to)
	}
}

// TestDispatcher_Handle_CRNotices_SubjectUsesConfiguredCompanyName: entity-service
// writes "[WSO2 Support]" (later "[Choreo Labs Support]") at the start of every change request subject, so a
// deployment that configures EMAIL_TEMPLATE_COMPANY_NAME must see its own name
// there, as it does on a case email, with the rest of the subject unchanged.
func TestDispatcher_Handle_CRNotices_SubjectUsesConfiguredCompanyName(t *testing.T) {
	notifications.SetTemplateCompanyName("Acme")
	t.Cleanup(func() { notifications.SetTemplateCompanyName("Choreo Labs") })

	tests := []struct {
		name   string
		record eventbus.Record
		want   string
	}{
		{"approval request", crRecord("internal", ""),
			"[Acme Support] [CR][Choreo] (CHG0031234) Request for approval - Review"},
		{"plan date notice", planDateRecord("accepted", "customer", "PROJ-1"),
			"[Acme Support] [CR] (CHG0031234) Customer has updated the plan start date"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mock := &mockEmailSender{}
			d := newTestDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{})

			if err := d.Handle(context.Background(), tt.record); err != nil {
				t.Fatalf("Handle() error = %v", err)
			}
			if len(mock.calls) != 1 {
				t.Fatalf("sent %d emails, want 1", len(mock.calls))
			}
			if got := mock.calls[0].subject; got != tt.want {
				t.Errorf("subject = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestCRSubject_LeavesASubjectWithoutTheFlowsPrefix: only the flow's own
// leading prefix names the company; anything else is the flow's wording.
func TestCRSubject_LeavesASubjectWithoutTheFlowsPrefix(t *testing.T) {
	notifications.SetTemplateCompanyName("Acme")
	t.Cleanup(func() { notifications.SetTemplateCompanyName("Choreo Labs") })

	for _, subject := range []string{
		"[CR] (CHG0031234) Request for approval - Review",
		"Re: [WSO2 Support] [CR] (CHG0031234) Request for approval - Review",
		"Re: [Choreo Labs Support] [CR] (CHG0031234) Request for approval - Review",
	} {
		if got := crSubject(subject); got != subject {
			t.Errorf("crSubject(%q) = %q, want it unchanged", subject, got)
		}
	}
}

// TestDispatcher_Handle_CRApprovalRequested_LinksByAudience is the regression
// guard for a link that pointed at /cases/<id>: a change request is not a case,
// and the two audiences do not even share a portal.
func TestDispatcher_Handle_CRApprovalRequested_LinksByAudience(t *testing.T) {
	tests := []struct {
		name, audience, projectID, wantLink string
	}{
		{"internal goes to the CSM portal", "internal", "",
			"https://csm.example/operations/change-requests/CR-1"},
		{"customer goes to the customer portal, under the project", "customer", "PROJ-1",
			"https://customer.example/projects/PROJ-1/operations/change-requests/CR-1"},
		{"customer with no project falls back rather than building a broken link", "customer", "",
			"https://csm.example/operations/change-requests/CR-1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mock := &mockEmailSender{}
			d := newTestDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{})

			if err := d.Handle(context.Background(), crRecord(tt.audience, tt.projectID)); err != nil {
				t.Fatalf("Handle() error = %v", err)
			}
			if len(mock.calls) != 1 {
				t.Fatalf("sent %d emails, want 1", len(mock.calls))
			}
			if !strings.Contains(mock.calls[0].htmlBody, tt.wantLink) {
				t.Errorf("body does not link to %q", tt.wantLink)
			}
			if strings.Contains(mock.calls[0].htmlBody, "/cases/CR-1") {
				t.Error("body links to a case URL — a change request is not a case")
			}
		})
	}
}

// TestDispatcher_Handle_CRApprovalRequested_Killswitch: EMAIL_SENDING_ENABLED
// must silence this the same way it silences every other email here.
func TestDispatcher_Handle_CRApprovalRequested_Killswitch(t *testing.T) {
	mock := &mockEmailSender{}
	d := NewDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{}, &mockLinkResolver{},
		false, false, nil, true, "", nil)

	if err := d.Handle(context.Background(), crRecord("internal", "")); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(mock.calls) != 0 {
		t.Fatalf("sent %d emails with sending disabled, want 0", len(mock.calls))
	}
}

// TestDispatcher_Handle_CRApprovalRequested_DebugMode redirects to the test
// mailbox instead of the real approval group.
func TestDispatcher_Handle_CRApprovalRequested_DebugMode(t *testing.T) {
	mock := &mockEmailSender{}
	d := NewDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{}, &mockLinkResolver{},
		true, true, []string{"debug@wso2.com"}, true, "", nil)

	if err := d.Handle(context.Background(), crRecord("internal", "")); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(mock.calls) != 1 {
		t.Fatalf("sent %d emails, want 1", len(mock.calls))
	}
	if got := mock.calls[0].to; len(got) != 1 || got[0] != "debug@wso2.com" {
		t.Errorf("to = %v, want the debug list to replace the real audience", got)
	}
}

// TestDispatcher_Handle_CRPlanDateNotice_DebugMode verifies the debug
// redirect applies here too, for both the internal (visible To) and
// customer (BCC) branches — only the configured debug recipients ever see
// either send, never the real audience, in either branch.
func TestDispatcher_Handle_CRPlanDateNotice_DebugMode(t *testing.T) {
	t.Run("internal audience — To is redirected", func(t *testing.T) {
		mock := &mockEmailSender{}
		d := NewDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{}, &mockLinkResolver{},
			true, true, []string{"debug@wso2.com"}, true, "", nil)

		if err := d.Handle(context.Background(), planDateRecord("customer_proposed", "internal", "")); err != nil {
			t.Fatalf("Handle() error = %v", err)
		}
		if len(mock.calls) != 1 {
			t.Fatalf("sent %d emails, want 1", len(mock.calls))
		}
		sent := mock.calls[0]
		if len(sent.to) != 1 || sent.to[0] != "debug@wso2.com" {
			t.Errorf("to = %v, want only the debug recipient", sent.to)
		}
		if len(sent.bcc) != 0 {
			t.Errorf("bcc = %v, want none — the real recipient must not appear anywhere in this send", sent.bcc)
		}
	})

	t.Run("customer audience — BCC is redirected, not the real recipient", func(t *testing.T) {
		mock := &mockEmailSender{}
		d := NewDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{}, &mockLinkResolver{},
			true, true, []string{"debug@wso2.com"}, true, "", nil)

		if err := d.Handle(context.Background(), planDateRecord("accepted", "customer", "PROJ-1")); err != nil {
			t.Fatalf("Handle() error = %v", err)
		}
		if len(mock.calls) != 1 {
			t.Fatalf("sent %d emails, want 1", len(mock.calls))
		}
		sent := mock.calls[0]
		if len(sent.bcc) != 1 || sent.bcc[0] != "debug@wso2.com" {
			t.Errorf("bcc = %v, want only the debug recipient, not the real customer audience", sent.bcc)
		}
		for _, addr := range append([]string{}, sent.to...) {
			if addr == testRecipient {
				t.Errorf("real recipient %q leaked into To during debug mode", testRecipient)
			}
		}
	})
}

// TestDispatcher_Handle_CRApprovalRequested_CustomerAudienceIsBCC guards a real
// exposure. ServiceNow sent one email per recipient, so no customer contact
// ever saw who else was notified; collapsing that into one message must not
// publish a project's contact list to itself. Project contacts routinely span
// several organisations, so a visible To would disclose addresses across
// companies with no relationship to each other.
func TestDispatcher_Handle_CRApprovalRequested_CustomerAudienceIsBCC(t *testing.T) {
	t.Run("customer recipients are hidden from each other", func(t *testing.T) {
		mock := &mockEmailSender{}
		d := newTestDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{})

		record := eventbus.Record{Value: []byte(`{"type":"change_request.approval_requested","entityId":"CR-1","payload":{` +
			`"changeRequestId":"CR-1","number":"CHG0031234","state":"CUSTOMER_REVIEW","audience":"customer",` +
			`"projectId":"PROJ-1","subject":"[WSO2 Support] [CR] (CHG0031234) Request for approval - Customer Review",` +
			`"recipients":["a@acme.example","b@globex.example","c@initech.example"]}}`)}

		if err := d.Handle(context.Background(), record); err != nil {
			t.Fatalf("Handle() error = %v", err)
		}
		if len(mock.calls) != 1 {
			t.Fatalf("sent %d emails, want 1", len(mock.calls))
		}
		sent := mock.calls[0]

		if len(sent.bcc) != 3 {
			t.Errorf("bcc = %v, want all three contacts", sent.bcc)
		}
		if len(sent.to) != 1 || sent.to[0] != "noreply@wso2.com" {
			t.Errorf("to = %v, want only the sender — the service rejects an empty To, and the sender discloses nobody", sent.to)
		}
		for _, addr := range []string{"a@acme.example", "b@globex.example", "c@initech.example"} {
			for _, visible := range sent.to {
				if visible == addr {
					t.Errorf("%s appears in To, where every other recipient can read it", addr)
				}
			}
		}
	})

	t.Run("internal recipients stay visible to each other", func(t *testing.T) {
		mock := &mockEmailSender{}
		d := newTestDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{})

		if err := d.Handle(context.Background(), crRecord("internal", "")); err != nil {
			t.Fatalf("Handle() error = %v", err)
		}
		sent := mock.calls[0]
		if len(sent.bcc) != 0 {
			t.Errorf("bcc = %v, want none — one WSO2 approval group should see who else was asked", sent.bcc)
		}
		if len(sent.to) != 1 || sent.to[0] != testRecipient {
			t.Errorf("to = %v, want the approval group itself", sent.to)
		}
	})
}

func planDateRecord(kind, audience, projectID string) eventbus.Record {
	return eventbus.Record{Value: []byte(`{"type":"change_request.plan_date_notice","entityId":"CR-1","payload":{` +
		`"changeRequestId":"CR-1","number":"CHG0031234","kind":"` + kind + `","audience":"` + audience + `",` +
		`"projectId":"` + projectID + `","projectName":"Acme Cloud","actorName":"Perera Nimal",` +
		`"shortDescription":"Upgrade the gateway","description":"Full details",` +
		`"subject":"[WSO2 Support] [CR] (CHG0031234) Customer has updated the plan start date",` +
		`"recipients":["` + testRecipient + `"]}}`)}
}

// TestDispatcher_Handle_CRPlanDateNotice covers all three turns: who sees the
// recipient list, and which portal each is linked into.
func TestDispatcher_Handle_CRPlanDateNotice(t *testing.T) {
	tests := []struct {
		name, kind, audience, projectID string
		wantLink                        string
		wantBCC                         bool
	}{
		{"customer proposed — internal audience, visible To", "customer_proposed", "internal", "",
			"https://csm.example/operations/change-requests/CR-1", false},
		{"WSO2 accepted — customer audience, BCC", "accepted", "customer", "PROJ-1",
			"https://customer.example/projects/PROJ-1/operations/change-requests/CR-1", true},
		{"WSO2 rejected — customer audience, BCC", "rejected", "customer", "PROJ-1",
			"https://customer.example/projects/PROJ-1/operations/change-requests/CR-1", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mock := &mockEmailSender{}
			d := newTestDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{})

			if err := d.Handle(context.Background(), planDateRecord(tt.kind, tt.audience, tt.projectID)); err != nil {
				t.Fatalf("Handle() error = %v", err)
			}
			if len(mock.calls) != 1 {
				t.Fatalf("sent %d emails, want 1", len(mock.calls))
			}
			sent := mock.calls[0]

			if !strings.Contains(sent.htmlBody, tt.wantLink) {
				t.Errorf("body does not link to %q", tt.wantLink)
			}
			if tt.wantBCC {
				if len(sent.bcc) != 1 || len(sent.to) != 1 || sent.to[0] != "noreply@wso2.com" {
					t.Errorf("to=%v bcc=%v, want the audience hidden in BCC", sent.to, sent.bcc)
				}
			} else if len(sent.bcc) != 0 {
				t.Errorf("bcc=%v, want an internal group visible to each other", sent.bcc)
			}
		})
	}
}

// TestDispatcher_Handle_CRPlanDateNotice_WordingPerKind pins the three body
// texts, reproduced from ServiceNow including its own awkward grammar.
func TestDispatcher_Handle_CRPlanDateNotice_WordingPerKind(t *testing.T) {
	tests := []struct{ kind, audience, want string }{
		{"customer_proposed", "internal", "Customer has updated the plan start date. Please review the change."},
		{"accepted", "customer", "The proposed plan start date accepted by the Choreo Labs Team."},
		{"rejected", "customer", "Choreo Labs Team request to change the plan start date."},
	}
	for _, tt := range tests {
		t.Run(tt.kind, func(t *testing.T) {
			mock := &mockEmailSender{}
			d := newTestDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{})
			if err := d.Handle(context.Background(), planDateRecord(tt.kind, tt.audience, "PROJ-1")); err != nil {
				t.Fatalf("Handle() error = %v", err)
			}
			body := mock.calls[0].htmlBody
			if !strings.Contains(body, tt.want) {
				t.Errorf("body missing %q", tt.want)
			}
			if !strings.Contains(body, "Perera Nimal") {
				t.Error("body does not name the actor")
			}
			if !strings.Contains(body, "Acme Cloud / CHG0031234") {
				t.Error("body missing the project / number line")
			}
			if strings.Count(body, "<!DOCTYPE") != 1 {
				t.Errorf("rendered %d documents, want 1", strings.Count(body, "<!DOCTYPE"))
			}
		})
	}
}

// incident.assigned belongs to the escalation ladder, which stops an SRE
// ladder on it. The dispatcher's own consumer group gets a copy of the same
// topic and must acknowledge it as a no-op, not dead-letter it as unknown.
func TestDispatcher_Handle_IncidentAssignedIsANoOp(t *testing.T) {
	call := &mockCallSender{}
	d := NewDispatcher(&mockEmailSender{}, &mockGoogleChatSender{}, call, &mockLinkResolver{}, true, false, nil, true, "+15550000000", nil)
	body := `{"type":"incident.assigned","entityId":"inc-1","payload":{"assigneeId":"u-1","assigneeName":"Engineer"}}`
	if err := d.Handle(context.Background(), eventbus.Record{Value: []byte(body)}); err != nil {
		t.Fatalf("Handle() error = %v; want nil", err)
	}
	if len(call.calls) != 0 {
		t.Fatalf("dispatcher placed %d call(s) for incident.assigned", len(call.calls))
	}
}

// mockInlineImageResolver stands in for *inlineimages.Resolver: it swaps one
// known reference for a data: image and records every body it was given.
type mockInlineImageResolver struct {
	ref, dataURI string
	seen         []string
	scopes       []inlineimages.Scope
}

func (m *mockInlineImageResolver) Resolve(_ context.Context, html string, scope inlineimages.Scope) string {
	m.seen = append(m.seen, html)
	m.scopes = append(m.scopes, scope)
	return strings.ReplaceAll(html, m.ref, m.dataURI)
}

// A description or comment whose image is a stored attachment (a reference, not
// a data: URI) must still reach the email as an inline picture, once the
// resolver has put the image in.
func TestDispatcher_Handle_CaseCreated_StoredImageReferenceBecomesAnInlinePicture(t *testing.T) {
	mock := &mockEmailSender{}
	res := &mockInlineImageResolver{ref: `src="/b1000000-0000-4000-8000-00000000000a"`, dataURI: `src="data:image/png;base64,aGVsbG8="`}
	d := newTestDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{}).WithInlineImages(res)

	record := eventbus.Record{Value: []byte(`{"type":"case.created","entityId":"CASE-1","payload":{"reporterName":"Reporter","projectName":"Proj","projectId":"PROJ-1","caseId":"CASE-1","caseTitle":"Something broke","caseType":"CASE","priority":"HIGH","product":"api-manager","createdAt":"2026-01-01","description":"<p>see below</p><img src=\"/b1000000-0000-4000-8000-00000000000a\">","recipients":["test-recipient@example.com"]}}`)}
	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(res.seen) != 1 {
		t.Fatalf("resolver called %d times, want once per event (not per recipient group)", len(res.seen))
	}
	if want := (inlineimages.Scope{WorkItemID: "CASE-1"}); res.scopes[0] != want {
		t.Errorf("scope = %+v, want the case the event is about %+v", res.scopes[0], want)
	}
	if len(mock.calls) != 1 || len(mock.calls[0].attachments) != 1 {
		t.Fatalf("calls = %d, want 1 email with 1 inline attachment", len(mock.calls))
	}
	att := mock.calls[0].attachments[0]
	if !att.Inline || string(att.Attachment) != "hello" || !strings.Contains(mock.calls[0].htmlBody, "cid:"+att.ContentID) {
		t.Errorf("image not embedded as an inline picture: %+v", att)
	}
}

func TestDispatcher_Handle_CommentAdded_StoredImageReferenceBecomesAnInlinePicture(t *testing.T) {
	mock := &mockEmailSender{}
	res := &mockInlineImageResolver{ref: `src="/b1000000-0000-4000-8000-00000000000a"`, dataURI: `src="data:image/png;base64,aGVsbG8="`}
	d := newTestDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{}).WithInlineImages(res)

	record := eventbus.Record{Value: []byte(`{"type":"case.comment_added","entityId":"CASE-1","payload":{"name":"Commenter","projectId":"PROJ-1","caseId":"CASE-1","caseTitle":"Something broke","caseComment":"<p>see attached<img src=\"/b1000000-0000-4000-8000-00000000000a\"></p>","commentId":"C-1","recipients":["test-recipient@example.com"]}}`)}
	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(mock.calls) != 1 || len(mock.calls[0].attachments) != 1 || !mock.calls[0].attachments[0].Inline {
		t.Fatalf("want 1 email with 1 inline attachment, got %+v", mock.calls)
	}
}

// With no resolver configured an image reference is dropped, exactly as before,
// and the email is still sent.
func TestDispatcher_Handle_CaseCreated_StoredImageReferenceWithoutResolverIsDropped(t *testing.T) {
	mock := &mockEmailSender{}
	d := newTestDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{})
	record := eventbus.Record{Value: []byte(`{"type":"case.created","entityId":"CASE-1","payload":{"reporterName":"Reporter","projectName":"Proj","projectId":"PROJ-1","caseId":"CASE-1","caseTitle":"Something broke","caseType":"CASE","priority":"HIGH","product":"api-manager","createdAt":"2026-01-01","description":"<p>see below</p><img src=\"/b1000000-0000-4000-8000-00000000000a\">","recipients":["test-recipient@example.com"]}}`)}
	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(mock.calls) != 1 || len(mock.calls[0].attachments) != 0 || strings.Contains(mock.calls[0].htmlBody, "b1000000") {
		t.Errorf("want 1 email, no attachment, no reference left: %+v", mock.calls)
	}
}

// With sending disabled nothing is rendered, so no image is looked up or read.
func TestDispatcher_Handle_CaseCreated_NoImageLookupWhenNothingIsSent(t *testing.T) {
	mock := &mockEmailSender{}
	res := &mockInlineImageResolver{ref: `src="/b1000000-0000-4000-8000-00000000000a"`, dataURI: `src="data:image/png;base64,aGVsbG8="`}
	d := newTestDispatcher(mock, &mockGoogleChatSender{}, &mockCallSender{}).WithInlineImages(res)
	d.emailSendingEnabled = false
	record := eventbus.Record{Value: []byte(`{"type":"case.created","entityId":"CASE-1","payload":{"reporterName":"Reporter","projectName":"Proj","projectId":"PROJ-1","caseId":"CASE-1","caseTitle":"Something broke","caseType":"CASE","priority":"HIGH","product":"api-manager","createdAt":"2026-01-01","description":"<p>see below</p><img src=\"/b1000000-0000-4000-8000-00000000000a\">","recipients":["test-recipient@example.com"]}}`)}
	if err := d.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(res.seen) != 0 || len(mock.calls) != 0 {
		t.Errorf("resolver called %d times, emails %d; want neither", len(res.seen), len(mock.calls))
	}
}

// TestCRSubject_AcceptsEitherPublisherPrefix: entity-service wrote
// "[WSO2 Support]" and now writes "[Choreo Labs Support]"; both become the
// configured name, so the two services can be deployed in either order.
func TestCRSubject_AcceptsEitherPublisherPrefix(t *testing.T) {
	notifications.SetTemplateCompanyName("Acme")
	t.Cleanup(func() { notifications.SetTemplateCompanyName("Choreo Labs") })

	for _, in := range []string{
		"[WSO2 Support] [CR] (CHG0031234) Request for approval - Review",
		"[Choreo Labs Support] [CR] (CHG0031234) Request for approval - Review",
	} {
		if got, want := crSubject(in), "[Acme Support] [CR] (CHG0031234) Request for approval - Review"; got != want {
			t.Errorf("crSubject(%q) = %q, want %q", in, got, want)
		}
	}
}
