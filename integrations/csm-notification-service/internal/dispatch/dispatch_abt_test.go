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
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/abtalerts"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/chataudience"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/eventbus"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/notifications"
)

// The test spaces' audiences: a fingerprint of each webhook (abtalerts.AudienceFor).
var (
	abtDraco   = abtalerts.AudienceFor("https://chat.googleapis.com/v1/spaces/draco")
	abtAmerica = abtalerts.AudienceFor("https://chat.googleapis.com/v1/spaces/america")
)

// abtTestRules is a Draco rule (new cases and WoW at every severity, new
// security reports) and an America rule over every ABT that takes every alert,
// its case alerts at S0-S2 only.
func abtTestRules() *abtalerts.Store {
	var st abtalerts.Store
	st.Replace(abtalerts.NewSet(abtTestRulesList()))
	return &st
}

func abtTestRulesList() []abtalerts.Rule {
	s02 := []string{"S0", "S1", "S2"}
	return []abtalerts.Rule{
		{ID: "r-draco", Teams: []string{"Draco"}, WebhookURL: "https://chat.googleapis.com/v1/spaces/draco",
			Options: []abtalerts.Option{{Kind: "case_new"}, {Kind: "case_wow"}, {Kind: "security_report_new"}}},
		{ID: "r-america", Teams: []string{"Atlas", "Castor", "Draco", "Phoenix", "Rigel", "Sirius", "Vega"},
			WebhookURL: "https://chat.googleapis.com/v1/spaces/america", Options: []abtalerts.Option{
				{Kind: "case_new", Severities: s02}, {Kind: "case_wow", Severities: s02},
				{Kind: "case_severity_changed", Severities: s02}, {Kind: "case_sla", Severities: s02, SLALevels: []int{100}},
				{Kind: "security_report_new"}, {Kind: "security_report_wow"},
				{Kind: "security_report_sla", SLALevels: []int{100}}, {Kind: "escalation"},
			}},
	}
}

// withABT is WithABTAlerts(abtTestRules()) for a test, stopping its posting
// workers at the end.
func withABT(t *testing.T, d *Dispatcher) *Dispatcher {
	t.Helper()
	d.WithABTAlerts(abtTestRules())
	t.Cleanup(func() { d.StopABTPosts(context.Background()) })
	return d
}

// waitABTPosts waits for the ABT cards queued so far.
func (d *Dispatcher) waitABTPosts() {
	if d.abtPosts != nil {
		d.abtPosts.Wait()
	}
}

// handleAndWait is Handle followed by waitABTPosts: the ABT cards are posted
// after Handle returns.
func (d *Dispatcher) handleAndWait(ctx context.Context, record eventbus.Record) error {
	err := d.Handle(ctx, record)
	d.waitABTPosts()
	return err
}

func abtCaseCreatedRecord(caseType, priority, team string) eventbus.Record {
	value := fmt.Sprintf(`{"type":"case.created","entityId":"CASE-1","payload":{"reporterName":"Reporter",`+
		`"projectName":"Proj","projectId":"PROJ-1","caseId":"CASE-1","caseNumber":"CS0001",`+
		`"wso2CaseId":"WSO2-1","caseTitle":"Gateway down","caseType":%q,"priority":%q,`+
		`"product":"API Manager","team":%q,"createdAt":"2026-01-01T00:00:00Z","description":"desc",`+
		`"recipients":["test-recipient@example.com"]}}`, caseType, priority, team)
	return eventbus.Record{Topic: "case-events", Partition: 1, Offset: 1, Value: []byte(value)}
}

func abtStatusChangedRecord(newStatus, previousStatus, team, severity, caseType string) eventbus.Record {
	value := fmt.Sprintf(`{"type":"case.status_changed","entityId":"CASE-1","payload":{"projectId":"PROJ-1",`+
		`"caseId":"CASE-1","caseNumber":"CS0001","wso2CaseId":"WSO2-1","caseTitle":"Gateway down",`+
		`"newStatus":%q,"previousStatus":%q,"recipients":["test-recipient@example.com"],"team":%q,`+
		`"severity":%q,"caseType":%q,"product":"API Manager","projectName":"Proj"}}`,
		newStatus, previousStatus, team, severity, caseType)
	return eventbus.Record{Topic: "case-events", Partition: 1, Offset: 2, Value: []byte(value)}
}

// abtSeverityChangedRecord is a case's severity change with the ABT fields on
// (caseType "CASE"; withCaseType's later key overrides it).
func abtSeverityChangedRecord(oldSeverity, newSeverity, team string) eventbus.Record {
	value := fmt.Sprintf(`{"type":"case.severity_changed","entityId":"CASE-1","payload":{"projectId":"PROJ-1",`+
		`"caseId":"CASE-1","caseNumber":"CS0001","wso2CaseId":"WSO2-1","caseTitle":"Gateway down",`+
		`"oldSeverity":%q,"newSeverity":%q,"product":"API Manager","caseType":"CASE","team":%q,`+
		`"recipients":["test-recipient@example.com"],"projectName":"Proj"}}`, oldSeverity, newSeverity, team)
	return eventbus.Record{Topic: "case-events", Partition: 1, Offset: 3, Value: []byte(value)}
}

// sameAudiences compares audience lists in any order.
func sameAudiences(got, want []string) bool {
	w := slices.Clone(want)
	slices.Sort(w)
	return slices.Equal(got, w)
}

func abtAudiences(chat *mockGoogleChatSender) []string {
	chat.mu.Lock()
	defer chat.mu.Unlock()
	var got []string
	for _, c := range chat.abtCalls {
		got = append(got, c.audience)
	}
	slices.Sort(got)
	return got
}

func TestDispatcher_Handle_CaseCreated_ABTAlerts(t *testing.T) {
	tests := []struct {
		name          string
		caseType      string
		priority      string
		team          string
		wantABT       []string
		wantHeading   string
		wantIMPosts   int // Incident Monitor case.created cards
		wantSecReport int // Incident Monitor security report cards
	}{
		{"S1 case reaches Draco and America, and Incident Monitor as before",
			"CASE", "CRITICAL", "Draco", []string{abtAmerica, abtDraco}, "New Case", 1, 0},
		{"S4 case reaches the ABT rules though Incident Monitor still skips it",
			"CASE", "LOW", "Draco", []string{abtDraco}, "New Case", 0, 0},
		{"S3 case of another ABT is outside America's S0-S2 filter", "CASE", "MEDIUM", "Vega", nil, "", 1, 0},
		{"security report ignores severity and uses its own heading",
			"SECURITY_REPORT_ANALYSIS", "", "Draco", []string{abtAmerica, abtDraco}, "New Security Report", 0, 1},
		{"service request never matches", "SERVICE_REQUEST", "", "Draco", nil, "", 0, 0},
		{"engagement never matches", "ENGAGEMENT", "", "Draco", nil, "", 0, 0},
		{"case with no team matches nothing", "CASE", "CRITICAL", "", nil, "", 1, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			chat := &mockGoogleChatSender{}
			d := withABT(t, newTestDispatcher(&mockEmailSender{}, chat, &mockCallSender{}))
			if err := d.handleAndWait(context.Background(), abtCaseCreatedRecord(tt.caseType, tt.priority, tt.team)); err != nil {
				t.Fatalf("Handle: %v", err)
			}
			if got := abtAudiences(chat); !sameAudiences(got, tt.wantABT) {
				t.Errorf("ABT audiences = %v, want %v", got, tt.wantABT)
			}
			for _, c := range chat.abtCalls {
				if c.alert.Heading != tt.wantHeading || c.alert.HeadingColor != abtOpenColor ||
					c.alert.Team != tt.team || c.alert.CaseNumber != "CS0001" || c.alert.CaseLink == "" {
					t.Errorf("card = %+v, want heading %q in blue, team %q, case CS0001 and a link", c.alert, tt.wantHeading, tt.team)
				}
			}
			if n := len(chat.caseCreatedCalls); n != tt.wantIMPosts {
				t.Errorf("Incident Monitor case cards = %d, want %d (unchanged behaviour)", n, tt.wantIMPosts)
			}
			for _, c := range chat.caseCreatedCalls {
				if c.audience != chataudience.IncidentMonitor {
					t.Errorf("case card went to %q, want Incident Monitor", c.audience)
				}
			}
			if n := len(chat.securityReportAnalysisCalls); n != tt.wantSecReport {
				t.Errorf("Incident Monitor security report cards = %d, want %d", n, tt.wantSecReport)
			}
		})
	}
}

func TestDispatcher_Handle_CaseCreated_NoABTMatcherPostsNoABTCard(t *testing.T) {
	chat := &mockGoogleChatSender{}
	d := newTestDispatcher(&mockEmailSender{}, chat, &mockCallSender{})
	if err := d.handleAndWait(context.Background(), abtCaseCreatedRecord("CASE", "CRITICAL", "Draco")); err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if n := len(chat.abtCalls); n != 0 {
		t.Errorf("ABT cards = %d without WithABTAlerts, want 0", n)
	}
	if n := len(chat.caseCreatedCalls); n != 1 {
		t.Errorf("Incident Monitor cards = %d, want 1", n)
	}
}

func TestDispatcher_Handle_StatusChanged_ABTAlerts(t *testing.T) {
	tests := []struct {
		name        string
		newStatus   string
		previous    string
		team        string
		severity    string
		caseType    string
		wantABT     []string
		wantHeading string
		wantDetail  string
	}{
		{"Waiting on WSO2 from Awaiting Info",
			"Waiting on WSO2", "Awaiting Info", "Draco", "HIGH", "CASE", []string{abtAmerica, abtDraco}, "WoW",
			"was Awaiting Info"},
		{"Waiting on WSO2 as an enum value",
			"WAITING_ON_WSO2", "Work In Progress", "Draco", "HIGH", "CASE", []string{abtAmerica, abtDraco}, "WoW",
			"was Work In Progress"},
		{"Reopened from Solution Proposed",
			"Reopened", "Solution Proposed", "Draco", "LOW", "CASE", []string{abtDraco}, "Reopened",
			"was Solution Proposed"},
		{"Reopened label with a stored previous of Waiting on WSO2 (ServiceNow)",
			" reopened ", "Waiting on WSO2", "Draco", "HIGH", "CASE", []string{abtAmerica, abtDraco}, "Reopened",
			"was Waiting on WSO2"},
		{"WoW honours America's severity filter", "Waiting on WSO2", "Awaiting Info", "Vega", "MEDIUM", "CASE", nil, "", ""},
		{"a security report entering WoW is its own option",
			"Waiting on WSO2", "Awaiting Info", "Draco", "", "SECURITY_REPORT_ANALYSIS", []string{abtAmerica},
			"Security Report WoW", "was Awaiting Info"},
		{"no previous status, no detail",
			"Waiting on WSO2", "", "Draco", "HIGH", "CASE", []string{abtAmerica, abtDraco}, "WoW", ""},
		{"other statuses post nothing", "Work In Progress", "Open", "Draco", "HIGH", "CASE", nil, "", ""},
		{"service request posts nothing", "Waiting on WSO2", "Awaiting Info", "Draco", "", "SERVICE_REQUEST", nil, "", ""},
		{"older publisher without team posts nothing", "Waiting on WSO2", "Awaiting Info", "", "", "", nil, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			email := &mockEmailSender{}
			chat := &mockGoogleChatSender{}
			d := withABT(t, newTestDispatcher(email, chat, &mockCallSender{}))
			if err := d.handleAndWait(context.Background(),
				abtStatusChangedRecord(tt.newStatus, tt.previous, tt.team, tt.severity, tt.caseType)); err != nil {
				t.Fatalf("Handle: %v", err)
			}
			if got := abtAudiences(chat); !sameAudiences(got, tt.wantABT) {
				t.Errorf("ABT audiences = %v, want %v", got, tt.wantABT)
			}
			for _, c := range chat.abtCalls {
				wantColor := abtWoWColor
				if strings.HasSuffix(tt.wantHeading, "Reopened") {
					wantColor = abtOpenColor
				}
				if c.alert.HeadingColor != wantColor {
					t.Errorf("%s colour = %q, want %q as in CSM Portal", tt.wantHeading, c.alert.HeadingColor, wantColor)
				}
				if c.alert.Heading != tt.wantHeading || c.alert.Detail != tt.wantDetail ||
					c.alert.ProductName != "API Manager" || c.alert.ProjectName != "Proj" {
					t.Errorf("card = %+v, want heading %q, detail %q, product API Manager, project Proj (as on the new-case card)",
						c.alert, tt.wantHeading, tt.wantDetail)
				}
			}
			if len(email.calls) == 0 {
				t.Error("the status email was not sent")
			}
		})
	}
}

func TestDispatcher_Handle_SeverityChanged_ABTAlerts(t *testing.T) {
	// Only America takes severity changes, at S0-S2, matched on the old or
	// the new severity.
	tests := []struct {
		name        string
		old, new    string
		team        string
		want        []string
		wantHeading string
	}{
		{"raised into S0-S2", "MEDIUM", "CRITICAL", "Draco", []string{abtAmerica}, "Severity Raised"},
		{"lowered out of S0-S2 posts on the old severity",
			"CRITICAL", "LOW", "Draco", []string{abtAmerica}, "Severity Lowered"},
		{"lowered from S2", "HIGH", "MEDIUM", "Vega", []string{abtAmerica}, "Severity Lowered"},
		{"neither severity in S0-S2", "MEDIUM", "LOW", "Vega", nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			chat := &mockGoogleChatSender{}
			d := withABT(t, newTestDispatcher(&mockEmailSender{}, chat, &mockCallSender{}))
			if err := d.handleAndWait(context.Background(), abtSeverityChangedRecord(tt.old, tt.new, tt.team)); err != nil {
				t.Fatalf("Handle: %v", err)
			}
			if got := abtAudiences(chat); !sameAudiences(got, tt.want) {
				t.Fatalf("ABT audiences = %v, want %v", got, tt.want)
			}
			if tt.want == nil {
				return
			}
			a := chat.abtCalls[0].alert
			if a.Heading != tt.wantHeading || a.OldSeverityLabel == "" || a.SeverityLabel == "" || a.ProjectName != "Proj" {
				t.Errorf("card = %+v, want heading %q with old and new severity", a, tt.wantHeading)
			}
		})
	}
}

// Incident Monitor and the ABT cards skip the same record types: a type added
// to one list and not the other would make them disagree on what a case is.
func TestNonCaseTypes_IncidentMonitorAndABTAgree(t *testing.T) {
	im := slices.Sorted(maps.Keys(nonCaseCaseTypes))
	abt := abtalerts.NonCaseTypes()
	slices.Sort(abt)
	if !slices.Equal(im, abt) {
		t.Errorf("Incident Monitor skips %v, ABT cards skip %v; change both lists together", im, abt)
	}
}

// withCaseType sets the case type on a test record's payload.
func withCaseType(r eventbus.Record, caseType string) eventbus.Record {
	r.Value = []byte(strings.Replace(string(r.Value), `"team":`, fmt.Sprintf(`"caseType":%q,"team":`, caseType), 1))
	return r
}

// Severity changes and escalations skip engagements, service requests and
// announcements, as the new-case, WoW and SLA cards do; a security report's
// escalation names it. The emails are unaffected.
func TestDispatcher_Handle_SeverityAndEscalation_ABTSkipNonCases(t *testing.T) {
	tests := []struct {
		name        string
		record      eventbus.Record
		wantABT     []string
		wantHeading string
	}{
		{"engagement severity change",
			withCaseType(abtSeverityChangedRecord("MEDIUM", "CRITICAL", "Draco"), "ENGAGEMENT"), nil, ""},
		{"case severity change",
			withCaseType(abtSeverityChangedRecord("MEDIUM", "CRITICAL", "Draco"), "CASE"), []string{abtAmerica},
			"Severity Raised"},
		{"security report severity change",
			withCaseType(abtSeverityChangedRecord("MEDIUM", "CRITICAL", "Draco"), "SECURITY_REPORT_ANALYSIS"), nil, ""},
		{"service request escalation", withCaseType(abtEscalatedRecord(1, 2, "Draco"), "SERVICE_REQUEST"), nil, ""},
		{"engagement escalation", withCaseType(abtEscalatedRecord(1, 2, "Draco"), "ENGAGEMENT"), nil, ""},
		{"security report escalation",
			withCaseType(abtEscalatedRecord(1, 2, "Draco"), "SECURITY_REPORT_ANALYSIS"), []string{abtAmerica},
			"Security Report Escalated"},
		{"older publisher without a type", abtEscalatedRecord(1, 2, "Draco"), []string{abtAmerica}, "Escalated"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			email := &mockEmailSender{}
			chat := &mockGoogleChatSender{}
			d := withABT(t, newTestDispatcher(email, chat, &mockCallSender{}))
			if err := d.handleAndWait(context.Background(), tt.record); err != nil {
				t.Fatalf("Handle: %v", err)
			}
			if got := abtAudiences(chat); !sameAudiences(got, tt.wantABT) {
				t.Errorf("ABT audiences = %v, want %v", got, tt.wantABT)
			}
			for _, c := range chat.abtCalls {
				if c.alert.Heading != tt.wantHeading {
					t.Errorf("heading = %q, want %q", c.alert.Heading, tt.wantHeading)
				}
			}
			if len(email.calls) == 0 {
				t.Error("the email was not sent")
			}
		})
	}
}

// With CASE_EVENTS_ABT_FIELDS_ENABLED=false entity-service still sends a
// severity change's team and severities but not its caseType, so an
// engagement's change could pass for a case's: it posts no ABT card. The email
// and the Incident Monitor card are unchanged.
func TestDispatcher_Handle_SeverityChanged_NoABTCardWithoutCaseType(t *testing.T) {
	record := abtSeverityChangedRecord("MEDIUM", "CRITICAL", "Draco")
	record.Value = []byte(strings.Replace(string(record.Value), `"caseType":"CASE",`, "", 1))
	if strings.Contains(string(record.Value), "caseType") {
		t.Fatal("test record still carries a caseType")
	}
	email := &mockEmailSender{}
	chat := &mockGoogleChatSender{}
	d := withABT(t, newTestDispatcher(email, chat, &mockCallSender{}))
	if err := d.handleAndWait(context.Background(), record); err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if got := abtAudiences(chat); len(got) != 0 {
		t.Errorf("ABT audiences = %v, want none without the ABT fields", got)
	}
	if len(email.calls) != 1 {
		t.Errorf("severity emails = %d, want 1", len(email.calls))
	}
	if len(chat.severityChangedCalls) != 1 {
		t.Errorf("Incident Monitor severity cards = %d, want 1", len(chat.severityChangedCalls))
	}
}

func TestAbtSeverityHeading(t *testing.T) {
	// Only a raise is coloured, in orange like an escalation.
	tests := []struct{ old, new, want, wantColor string }{
		{"LOW", "CATASTROPHIC", "Severity Raised", abtRaisedColor},
		{"CATASTROPHIC", "LOW", "Severity Lowered", ""},
		{"HIGH", "HIGH", "Severity Changed", ""},
		{"UNKNOWN", "HIGH", "Severity Changed", ""},
	}
	for _, tt := range tests {
		if got, color := abtSeverityHeading(tt.old, tt.new); got != tt.want || color != tt.wantColor {
			t.Errorf("abtSeverityHeading(%q, %q) = %q, %q, want %q, %q", tt.old, tt.new, got, color, tt.want, tt.wantColor)
		}
	}
}

// TestDispatcher_Handle_CaseCreated_ABTAlertNotResentWhenEmailRetries: the
// email keeps failing through the main topic and the DLQ; each rule's space
// still gets exactly one card, and nothing is left claimed at the end.
func TestDispatcher_Handle_CaseCreated_ABTAlertNotResentWhenEmailRetries(t *testing.T) {
	email := &mockEmailSender{err: errors.New("email service unreachable")}
	chat := &mockGoogleChatSender{}
	d := withABT(t, newTestDispatcher(email, chat, &mockCallSender{}))

	record := abtCaseCreatedRecord("CASE", "CRITICAL", "Draco")
	for attempt := 1; attempt <= 3; attempt++ {
		record.IsFinalAttempt = attempt == 3
		if err := d.handleAndWait(context.Background(), record); err == nil {
			t.Fatalf("main attempt %d: want the email error", attempt)
		}
	}
	dlq := eventbus.Record{Topic: "case-events-dlq", Value: record.Value}
	for attempt := 1; attempt <= 3; attempt++ {
		dlq.IsFinalAttempt = attempt == 3
		dlq.NoMoreRetries = attempt == 3
		if err := d.handleAndWait(context.Background(), dlq); err == nil {
			t.Fatalf("dlq attempt %d: want the email error", attempt)
		}
	}
	if got, want := abtAudiences(chat), []string{abtAmerica, abtDraco}; !sameAudiences(got, want) {
		t.Errorf("ABT posts across 6 attempts = %v, want one per space %v", got, want)
	}
	if n := len(chat.caseCreatedCalls); n != 1 {
		t.Errorf("Incident Monitor cards = %d, want 1", n)
	}
	if n := len(d.done); n != 0 {
		t.Errorf("%d keys still claimed after the final attempt, want 0", n)
	}
}

// A space that times out, is rate limited or fails on Chat's side does not
// fail the record either: the card is logged and dropped, so an ABT space
// never holds up the partition through the record's retries.
func TestDispatcher_Handle_TemporaryABTFailureDoesNotFailTheRecord(t *testing.T) {
	for _, err := range []error{&apierror.Error{StatusCode: 503, Body: `{"card":"Customer Title"}`},
		&apierror.Error{StatusCode: 429}, context.DeadlineExceeded, notifications.ErrNoABTSpace} {
		email := &mockEmailSender{}
		chat := &mockGoogleChatSender{abtErr: map[string]error{abtAmerica: err}}
		d := withABT(t, newTestDispatcher(email, chat, &mockCallSender{}))
		if got := d.handleAndWait(context.Background(),
			abtStatusChangedRecord("Waiting on WSO2", "Awaiting Info", "Draco", "HIGH", "CASE")); got != nil {
			t.Errorf("%v: Handle = %v, want nil", err, got)
		}
		if got, want := abtAudiences(chat), []string{abtAmerica, abtDraco}; !sameAudiences(got, want) {
			t.Errorf("%v: ABT posts = %v, want %v", err, got, want)
		}
		if n := len(email.calls); n != 1 {
			t.Errorf("%v: status emails = %d, want 1", err, n)
		}
		if n := len(d.done); n != 0 {
			t.Errorf("%v: %d keys still claimed, want 0", err, n)
		}
	}
}

// A space that rejects the card for good (deleted, webhook revoked) does not
// fail the record: the status email goes once, the other space gets its card,
// and nothing is retried.
func TestDispatcher_Handle_StatusChanged_RejectingABTSpaceDoesNotFailTheRecord(t *testing.T) {
	for _, status := range []int{403, 404} {
		email := &mockEmailSender{}
		chat := &mockGoogleChatSender{abtErr: map[string]error{abtAmerica: &apierror.Error{StatusCode: status}}}
		d := withABT(t, newTestDispatcher(email, chat, &mockCallSender{}))
		if err := d.handleAndWait(context.Background(),
			abtStatusChangedRecord("Waiting on WSO2", "Awaiting Info", "Draco", "HIGH", "CASE")); err != nil {
			t.Errorf("%d: Handle = %v, want nil", status, err)
		}
		if got, want := abtAudiences(chat), []string{abtAmerica, abtDraco}; !sameAudiences(got, want) {
			t.Errorf("%d: ABT posts = %v, want %v", status, got, want)
		}
		if n := len(email.calls); n != 1 {
			t.Errorf("%d: status emails = %d, want 1", status, n)
		}
	}
}

// barrierABTChat holds each ABT card until every expected card has started,
// so it finishes only when the posts are in flight together.
type barrierABTChat struct {
	*mockGoogleChatSender
	started chan struct{}
	release chan struct{}
}

func (b barrierABTChat) SendABTCaseAlert(ctx context.Context, audience string, a notifications.ABTCaseAlert) error {
	b.started <- struct{}{}
	select {
	case <-b.release:
	case <-ctx.Done():
		return ctx.Err()
	}
	return b.mockGoogleChatSender.SendABTCaseAlert(ctx, audience, a)
}

// An event's spaces are posted together: both posts start before either
// ends. Posted one after another, the first would wait for the second to start
// and the test would fail. No timing bound, so a slow machine cannot fail it.
func TestDispatcher_Handle_ABTSpacesPostedAtOnce(t *testing.T) {
	chat := &mockGoogleChatSender{}
	b := barrierABTChat{chat, make(chan struct{}, 2), make(chan struct{})}
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(b.release) }) }
	t.Cleanup(release) // so a failed run does not leave Handle blocked
	d := withABT(t, newTestDispatcher(&mockEmailSender{}, b, &mockCallSender{}))
	done := make(chan error, 1)
	go func() {
		done <- d.handleAndWait(context.Background(),
			abtStatusChangedRecord("Waiting on WSO2", "Awaiting Info", "Draco", "HIGH", "CASE"))
	}()
	for range 2 {
		select {
		case <-b.started:
		case <-time.After(5 * time.Second):
			t.Fatal("the two spaces' posts were not in flight together")
		}
	}
	release()
	if err := <-done; err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if got, want := abtAudiences(chat), []string{abtAmerica, abtDraco}; !sameAudiences(got, want) {
		t.Errorf("ABT posts = %v, want %v", got, want)
	}
}

// TestDispatcher_Handle_StatusChanged_FailedABTSpaceRetriedWithTheEmail: a
// space that failed for a while is released, so when the record is retried
// for its email the space is tried again, while the space that got the card
// is not posted to twice and the email that went is not resent.
func TestDispatcher_Handle_StatusChanged_FailedABTSpaceRetriedWithTheEmail(t *testing.T) {
	email := &mockEmailSender{err: errors.New("email service unreachable")}
	chat := &mockGoogleChatSender{abtErr: map[string]error{abtAmerica: errors.New("chat 500")}}
	d := withABT(t, newTestDispatcher(email, chat, &mockCallSender{}))

	record := abtStatusChangedRecord("Waiting on WSO2", "Awaiting Info", "Draco", "HIGH", "CASE")
	err := d.handleAndWait(context.Background(), record)
	if err == nil || strings.Contains(err.Error(), "chat 500") {
		t.Fatalf("first attempt = %v, want the email's error only", err)
	}
	chat.mu.Lock()
	delete(chat.abtErr, abtAmerica)
	chat.mu.Unlock()
	email.mu.Lock()
	email.err = nil
	email.mu.Unlock()
	record.NoMoreRetries = true
	if err := d.handleAndWait(context.Background(), record); err != nil {
		t.Fatalf("retry: %v", err)
	}

	if got, want := abtAudiences(chat), []string{abtAmerica, abtAmerica, abtDraco}; !sameAudiences(got, want) {
		t.Errorf("ABT posts = %v, want America twice (failed, then retried) and Draco once %v", got, want)
	}
	if n := len(email.calls); n != 2 {
		t.Errorf("status email attempts = %d, want 2 (failed, then retried)", n)
	}
	if n := len(d.done); n != 0 {
		t.Errorf("%d keys still claimed, want 0", n)
	}
}

func abtEscalatedRecord(previous, current int, team string) eventbus.Record {
	value := fmt.Sprintf(`{"type":"case.escalated","entityId":"CASE-1","payload":{"caseId":"CASE-1",`+
		`"caseNumber":"CS0001","caseTitle":"Gateway down","severity":"LOW",`+
		`"product":"WSO2 API Manager 4.3.0","escalationId":"ESC-1","previousLevel":%d,`+
		`"currentLevel":%d,"actorEmail":"lead@example.com","escalatedOn":"2026-11-23T09:00:00Z",`+
		`"recipients":["test-recipient@example.com"],"team":%q,"projectName":"Proj",`+
		`"wso2CaseId":"WSO2-1","productName":"API Manager"}}`, previous, current, team)
	return eventbus.Record{Topic: "case-events", Partition: 1, Offset: 4, Value: []byte(value)}
}

// An escalation posts to every rule that takes escalations, at any severity,
// alongside the escalation email.
func TestDispatcher_Handle_CaseEscalated_ABTAlerts(t *testing.T) {
	tests := []struct {
		name              string
		previous, current int
		team              string
		want              []string
		wantDetail        string
	}{
		{"EL2 to EL3 of an S4 case", 2, 3, "Draco", []string{abtAmerica}, "EL2 → EL3"},
		{"first escalation", 0, 1, "Vega", []string{abtAmerica}, "EL0 → EL1"},
		{"older publisher without team", 1, 2, "", nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			email := &mockEmailSender{}
			chat := &mockGoogleChatSender{}
			d := withABT(t, newTestDispatcher(email, chat, &mockCallSender{}))
			if err := d.handleAndWait(context.Background(), abtEscalatedRecord(tt.previous, tt.current, tt.team)); err != nil {
				t.Fatalf("Handle: %v", err)
			}
			if got := abtAudiences(chat); !sameAudiences(got, tt.want) {
				t.Fatalf("ABT audiences = %v, want %v", got, tt.want)
			}
			for _, c := range chat.abtCalls {
				a := c.alert
				if a.Heading != "Escalated" || a.HeadingColor != abtRaisedColor || a.Detail != tt.wantDetail ||
					a.Team != tt.team || a.ProjectName != "Proj" || a.SeverityLabel == "" ||
					a.WSO2CaseID != "WSO2-1" || a.ProductName != "API Manager" {
					t.Errorf("card = %+v, want Escalated · %q with team, severity, product name "+
						"(not the deployed product), project and WSO2 case ID", a, tt.wantDetail)
				}
			}
			if len(email.calls) != 1 {
				t.Errorf("escalation emails = %d, want 1", len(email.calls))
			}
		})
	}
}

// TestDispatcher_Handle_CaseEscalated_FailedABTSpaceIsDropped: a failed card
// is logged and dropped; the escalation email goes once and nothing is retried.
func TestDispatcher_Handle_CaseEscalated_FailedABTSpaceIsDropped(t *testing.T) {
	email := &mockEmailSender{}
	chat := &mockGoogleChatSender{abtErr: map[string]error{abtAmerica: errors.New("chat 500")}}
	d := withABT(t, newTestDispatcher(email, chat, &mockCallSender{}))

	if err := d.handleAndWait(context.Background(), abtEscalatedRecord(1, 2, "Draco")); err != nil {
		t.Fatalf("Handle = %v, want nil", err)
	}
	if got, want := abtAudiences(chat), []string{abtAmerica}; !sameAudiences(got, want) {
		t.Errorf("ABT posts = %v, want one try %v", got, want)
	}
	if n := len(email.calls); n != 1 {
		t.Errorf("escalation emails = %d, want 1", n)
	}
	if n := len(d.done); n != 0 {
		t.Errorf("%d keys still claimed, want 0", n)
	}
}

// A failed escalation email is retried without reposting a card that went out.
func TestDispatcher_Handle_CaseEscalated_EmailRetryDoesNotRepostCard(t *testing.T) {
	email := &mockEmailSender{err: errors.New("email service unreachable")}
	chat := &mockGoogleChatSender{}
	d := withABT(t, newTestDispatcher(email, chat, &mockCallSender{}))

	record := abtEscalatedRecord(1, 2, "Draco")
	if err := d.handleAndWait(context.Background(), record); err == nil {
		t.Fatal("first attempt: want the email error")
	}
	email.mu.Lock()
	email.err = nil
	email.mu.Unlock()
	record.NoMoreRetries = true
	if err := d.handleAndWait(context.Background(), record); err != nil {
		t.Fatalf("retry: %v", err)
	}
	if got, want := abtAudiences(chat), []string{abtAmerica}; !sameAudiences(got, want) {
		t.Errorf("ABT posts = %v, want one %v", got, want)
	}
	if n := len(email.calls); n != 2 {
		t.Errorf("email attempts = %d, want 2 (failed, then retried)", n)
	}
}

// Every ABT card shows the same lines: a case of the same team, severity,
// product and project gets them on each card, with the same case reference
// and the catalog product's name, not the deployed product's.
func TestDispatcher_Handle_ABTCardsShowTheSameFields(t *testing.T) {
	records := map[string]eventbus.Record{
		"new case":         abtCaseCreatedRecord("CASE", "HIGH", "Draco"),
		"WoW":              abtStatusChangedRecord("Waiting on WSO2", "Awaiting Info", "Draco", "HIGH", "CASE"),
		"severity changed": abtSeverityChangedRecord("MEDIUM", "HIGH", "Draco"),
		"escalated":        abtEscalatedRecord(1, 2, "Draco"),
	}
	for name, record := range records {
		t.Run(name, func(t *testing.T) {
			chat := &mockGoogleChatSender{}
			d := withABT(t, newTestDispatcher(&mockEmailSender{}, chat, &mockCallSender{}))
			if err := d.handleAndWait(context.Background(), record); err != nil {
				t.Fatalf("Handle: %v", err)
			}
			if len(chat.abtCalls) == 0 {
				t.Fatal("no ABT card sent")
			}
			for _, c := range chat.abtCalls {
				a := c.alert
				if a.Team != "Draco" || a.SeverityLabel == "" || a.ProductName != "API Manager" ||
					a.ProjectName != "Proj" || a.CaseNumber != "CS0001" || a.WSO2CaseID != "WSO2-1" ||
					a.CaseTitle != "Gateway down" || a.CaseLink == "" {
					t.Errorf("%s card = %+v, want team, severity, product, project, case number, "+
						"WSO2 case ID, title and link", name, a)
				}
			}
		})
	}
}

// blockingABTChat holds every ABT card until release is closed or the post's
// context ends, standing for a slow or hung ABT space; started gets each
// audience as its post begins.
type blockingABTChat struct {
	*mockGoogleChatSender
	started chan string
	release chan struct{}
}

func newBlockingABTChat() blockingABTChat {
	return blockingABTChat{&mockGoogleChatSender{}, make(chan string, 16), make(chan struct{})}
}

func (b blockingABTChat) SendABTCaseAlert(ctx context.Context, audience string, a notifications.ABTCaseAlert) error {
	b.started <- audience
	select {
	case <-b.release:
	case <-ctx.Done():
		return ctx.Err()
	}
	return b.mockGoogleChatSender.SendABTCaseAlert(ctx, audience, a)
}

// handleWithin runs Handle (without waiting for the ABT posts) and fails the
// test if it takes longer than a hung ABT space would allow.
func handleWithin(t *testing.T, d *Dispatcher, record eventbus.Record) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- d.Handle(context.Background(), record) }()
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("Handle waited on a slow ABT space")
		return nil
	}
}

func claimed(d *Dispatcher, key string) bool {
	d.doneMu.Lock()
	defer d.doneMu.Unlock()
	return d.done[key]
}

// A hung ABT space holds neither its record nor the next one on the
// partition: both records return, the next one's email goes out, and the
// cards follow once the space answers.
func TestDispatcher_Handle_SlowABTSpaceDoesNotHoldTheRecord(t *testing.T) {
	email := &mockEmailSender{}
	chat := newBlockingABTChat()
	d := withABT(t, newTestDispatcher(email, chat, &mockCallSender{}))
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(chat.release) }) }
	t.Cleanup(release)

	if err := handleWithin(t, d, abtStatusChangedRecord("Waiting on WSO2", "Awaiting Info", "Draco", "HIGH", "CASE")); err != nil {
		t.Fatalf("first record: %v", err)
	}
	<-chat.started // the first record's card is in flight
	if err := handleWithin(t, d, abtSeverityChangedRecord("MEDIUM", "CRITICAL", "Draco")); err != nil {
		t.Fatalf("next record: %v", err)
	}
	email.mu.Lock()
	emails := len(email.calls)
	email.mu.Unlock()
	if emails != 2 {
		t.Errorf("emails = %d while the ABT space hangs, want both records' (2)", emails)
	}
	release()
	d.waitABTPosts()
	if got, want := abtAudiences(chat.mockGoogleChatSender), []string{abtAmerica, abtAmerica, abtDraco}; !sameAudiences(got, want) {
		t.Errorf("ABT posts = %v, want %v once the space answers", got, want)
	}
	if n := len(d.done); n != 0 {
		t.Errorf("%d keys still claimed, want 0", n)
	}
}

// A record redelivered while its card is still being posted (the email
// failed, or a rebalance handed it out again) does not post it again: the
// claim is held until the post ends, even after the first attempt returned,
// and only then let go.
func TestDispatcher_Handle_RedeliveryDuringABTPostDoesNotRepost(t *testing.T) {
	email := &mockEmailSender{err: errors.New("email service unreachable")}
	chat := newBlockingABTChat()
	d := withABT(t, newTestDispatcher(email, chat, &mockCallSender{}))
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(chat.release) }) }
	t.Cleanup(release)

	record := abtStatusChangedRecord("Waiting on WSO2", "Awaiting Info", "Draco", "HIGH", "CASE")
	if err := handleWithin(t, d, record); err == nil {
		t.Fatal("first attempt: want the email error")
	}
	for range 2 {
		<-chat.started
	}
	email.mu.Lock()
	email.err = nil
	email.mu.Unlock()
	record.NoMoreRetries = true // the record is finished with its keys
	if err := handleWithin(t, d, record); err != nil {
		t.Fatalf("redelivery: %v", err)
	}
	if !claimed(d, recordBaseKey(record)+"/"+abtDraco) {
		t.Error("the in-flight card's claim was let go before its post ended")
	}
	release()
	d.waitABTPosts()
	if got, want := abtAudiences(chat.mockGoogleChatSender), []string{abtAmerica, abtDraco}; !sameAudiences(got, want) {
		t.Errorf("ABT posts = %v, want one per space %v", got, want)
	}
	if n := len(d.done); n != 0 {
		t.Errorf("%d keys still claimed after the posts ended, want 0", n)
	}
}

// A temporary failure that ends after the record returned still releases
// its claim, so the record's next retry posts to that space again.
func TestDispatcher_Handle_LateTemporaryABTFailureIsReleased(t *testing.T) {
	email := &mockEmailSender{err: errors.New("email service unreachable")}
	chat := newBlockingABTChat()
	chat.abtErr = map[string]error{abtAmerica: &apierror.Error{StatusCode: 503}}
	d := withABT(t, newTestDispatcher(email, chat, &mockCallSender{}))
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(chat.release) }) }
	t.Cleanup(release)

	record := abtStatusChangedRecord("Waiting on WSO2", "Awaiting Info", "Draco", "HIGH", "CASE")
	if err := handleWithin(t, d, record); err == nil {
		t.Fatal("first attempt: want the email error")
	}
	release() // America answers 503 after the record returned
	d.waitABTPosts()
	americaKey := recordBaseKey(record) + "/" + abtAmerica
	if claimed(d, americaKey) {
		t.Fatal("America's claim kept after a 503")
	}
	if !claimed(d, recordBaseKey(record)+"/"+abtDraco) {
		t.Error("Draco's claim let go while the record is still being retried")
	}

	chat.mu.Lock()
	delete(chat.abtErr, abtAmerica)
	chat.mu.Unlock()
	email.mu.Lock()
	email.err = nil
	email.mu.Unlock()
	if err := d.handleAndWait(context.Background(), record); err != nil {
		t.Fatalf("retry: %v", err)
	}
	if got, want := abtAudiences(chat.mockGoogleChatSender), []string{abtAmerica, abtAmerica, abtDraco}; !sameAudiences(got, want) {
		t.Errorf("ABT posts = %v, want America retried and Draco once %v", got, want)
	}
	if n := len(d.done); n != 0 {
		t.Errorf("%d keys still claimed, want 0", n)
	}
}

// captureLogs sends slog's default logger to a buffer for the test.
func captureLogs(t *testing.T) *syncBuffer {
	t.Helper()
	buf := &syncBuffer{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return buf
}

type syncBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// A full queue drops an event's cards at once, with one warning per space,
// and releases their claims; Handle never waits for room. One space posts at
// a time and two cards may wait: the first event's other space and the
// second event's card fill it, so the third event's cards are both dropped.
func TestDispatcher_Handle_FullABTQueueDropsTheCards(t *testing.T) {
	logs := captureLogs(t)
	chat := newBlockingABTChat()
	d := withABT(t, newTestDispatcher(&mockEmailSender{}, chat, &mockCallSender{}))
	d.abtPosts.Stop(context.Background())
	d.abtPosts = abtalerts.NewPoster(abtalerts.PosterLimits{Spaces: 1, Waiting: 2}, abtCaseFullReason)
	t.Cleanup(func() { d.abtPosts.Stop(context.Background()) })
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(chat.release) }) }
	t.Cleanup(release)

	running := abtStatusChangedRecord("Waiting on WSO2", "Awaiting Info", "Draco", "HIGH", "CASE")
	waiting := abtSeverityChangedRecord("MEDIUM", "CRITICAL", "Draco")
	dropped := abtCaseCreatedRecord("CASE", "CRITICAL", "Draco")
	if err := handleWithin(t, d, running); err != nil {
		t.Fatal(err)
	}
	<-chat.started
	for _, r := range []eventbus.Record{waiting, dropped} {
		if err := handleWithin(t, d, r); err != nil {
			t.Fatal(err)
		}
	}
	for _, audience := range []string{abtAmerica, abtDraco} {
		if claimed(d, recordBaseKey(dropped)+"/"+audience) {
			t.Errorf("dropped card's claim for %s kept", audience)
		}
		want := fmt.Sprintf(`msg="dispatch: abt card dropped, not sent" caseId=CASE-1 kind=case_new chatSpace=%s`, audience)
		if n := strings.Count(logs.String(), want); n != 1 {
			t.Errorf("drop warnings for %s = %d, want 1 (log: %s)", audience, n, logs.String())
		}
	}
	if !strings.Contains(logs.String(), `reason="too many abt cards waiting"`) {
		t.Error("drop warning has no reason")
	}
	release()
	d.waitABTPosts()
	if got, want := abtAudiences(chat.mockGoogleChatSender), []string{abtAmerica, abtAmerica, abtDraco}; !sameAudiences(got, want) {
		t.Errorf("ABT posts = %v, want the running and waiting events' %v", got, want)
	}
}

// Stopping gives a hung post its grace period, then cancels it (released as
// a temporary failure), and an event after the stop posts nothing.
func TestDispatcher_StopABTPosts_BoundsTheWait(t *testing.T) {
	chat := newBlockingABTChat()
	defer close(chat.release)
	d := withABT(t, newTestDispatcher(&mockEmailSender{}, chat, &mockCallSender{}))
	record := abtSeverityChangedRecord("MEDIUM", "CRITICAL", "Draco")
	if err := handleWithin(t, d, record); err != nil {
		t.Fatal(err)
	}
	<-chat.started

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	d.StopABTPosts(ctx)
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("StopABTPosts took %v, want about its 50ms grace", took)
	}
	if claimed(d, recordBaseKey(record)+"/"+abtAmerica) {
		t.Error("the cancelled post's claim was kept")
	}

	after := abtStatusChangedRecord("Waiting on WSO2", "Awaiting Info", "Draco", "HIGH", "CASE")
	if err := handleWithin(t, d, after); err != nil {
		t.Fatalf("Handle after the stop: %v", err)
	}
	if n := len(chat.abtCalls); n != 0 {
		t.Errorf("ABT cards = %d, want none delivered", n)
	}
	if n := len(d.done); n != 0 {
		t.Errorf("%d keys still claimed, want 0", n)
	}
}

// With ABT alerts off nothing is started, and stopping is a no-op.
func TestDispatcher_StopABTPosts_OffIsNoOp(t *testing.T) {
	d := newTestDispatcher(&mockEmailSender{}, &mockGoogleChatSender{}, &mockCallSender{})
	if d.abtPosts != nil {
		t.Fatal("a poster was started with ABT alerts off")
	}
	d.StopABTPosts(context.Background())
}

var abtNoABT = abtalerts.AudienceFor("https://chat.googleapis.com/v1/spaces/noabt")

// withABTTeam adds entity-service's abtTeam and noAbt fields to a case event
// (before its "team" key).
func withABTTeam(r eventbus.Record, abtTeam string, noABT bool) eventbus.Record {
	fields := fmt.Sprintf(`"abtTeam":%q,`, abtTeam)
	if noABT {
		fields += `"noAbt":true,`
	}
	r.Value = []byte(strings.Replace(string(r.Value), `"team":`, fields+`"team":`, 1))
	return r
}

// A case entity-service confirmed has no ABT (noAbt) reaches a "No ABT
// assigned" space on every ABT path, and only that space; a case with a team
// never does. An empty team without noAbt is unknown and reaches none, as is
// a status change or escalation from a publisher without the ABT fields (no
// team, no case type); engagements still get no card. abtTeam, when sent,
// is the team matched, so a case whose case view left the team out still
// reaches its ABT's space; an older payload's team still matches.
func TestDispatcher_Handle_NoABTSpace(t *testing.T) {
	noABT := func(r eventbus.Record) eventbus.Record { return withABTTeam(r, "", true) }
	draco := func(r eventbus.Record) eventbus.Record { return withABTTeam(r, "Draco", false) }
	tests := []struct {
		name   string
		record eventbus.Record
		want   []string
	}{
		{"new case with no ABT", noABT(abtCaseCreatedRecord("CASE", "LOW", "")), []string{abtNoABT}},
		{"new case, empty team, no noAbt: unknown", abtCaseCreatedRecord("CASE", "CRITICAL", ""), nil},
		{"new case, abtTeam Draco, empty team", draco(abtCaseCreatedRecord("CASE", "CRITICAL", "")),
			[]string{abtAmerica, abtDraco}},
		{"new case with a team (older payload)", abtCaseCreatedRecord("CASE", "CRITICAL", "Draco"), []string{abtAmerica, abtDraco}},
		{"new case with a team and noAbt", withABTTeam(abtCaseCreatedRecord("CASE", "CRITICAL", "Draco"), "", true),
			[]string{abtAmerica, abtDraco}},
		{"new engagement with no ABT", noABT(abtCaseCreatedRecord("ENGAGEMENT", "", "")), nil},
		{"WoW with no ABT", noABT(abtStatusChangedRecord("Waiting On WSO2", "Awaiting Info", "", "LOW", "CASE")),
			[]string{abtNoABT}},
		{"WoW, empty team, no noAbt: unknown",
			abtStatusChangedRecord("Waiting On WSO2", "Awaiting Info", "", "LOW", "CASE"), nil},
		{"WoW, abtTeam Draco, empty team",
			draco(abtStatusChangedRecord("Waiting On WSO2", "Awaiting Info", "", "HIGH", "CASE")), []string{abtAmerica, abtDraco}},
		{"WoW without the ABT fields", abtStatusChangedRecord("Waiting On WSO2", "Awaiting Info", "", "", ""), nil},
		{"severity change with no ABT", noABT(abtSeverityChangedRecord("LOW", "HIGH", "")), []string{abtNoABT}},
		{"severity change, empty team, no noAbt: unknown", abtSeverityChangedRecord("LOW", "HIGH", ""), nil},
		{"severity change, abtTeam Draco, empty team", draco(abtSeverityChangedRecord("LOW", "HIGH", "")), []string{abtAmerica}},
		{"escalation with no ABT", noABT(withCaseType(abtEscalatedRecord(1, 2, ""), "CASE")), []string{abtNoABT}},
		{"escalation, empty team, no noAbt: unknown", withCaseType(abtEscalatedRecord(1, 2, ""), "CASE"), nil},
		{"escalation, abtTeam Draco, empty team", draco(withCaseType(abtEscalatedRecord(1, 2, ""), "CASE")), []string{abtAmerica}},
		{"escalation without the ABT fields", abtEscalatedRecord(1, 2, ""), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var rules abtalerts.Store
			rules.Replace(abtalerts.NewSet(append(abtTestRulesList(), abtalerts.Rule{
				ID: "r-noabt", NoABT: true, WebhookURL: "https://chat.googleapis.com/v1/spaces/noabt",
				Options: []abtalerts.Option{{Kind: "case_new"}, {Kind: "case_wow"},
					{Kind: "case_severity_changed"}, {Kind: "escalation"}},
			})))
			chat := &mockGoogleChatSender{}
			d := newTestDispatcher(&mockEmailSender{}, chat, &mockCallSender{}).WithABTAlerts(&rules)
			t.Cleanup(func() { d.StopABTPosts(context.Background()) })
			if err := d.handleAndWait(context.Background(), tt.record); err != nil {
				t.Fatalf("Handle: %v", err)
			}
			if got := abtAudiences(chat); !sameAudiences(got, tt.want) {
				t.Errorf("ABT audiences = %v, want %v", got, tt.want)
			}
			// The card names the matched team: "Draco" for a Draco match,
			// empty (shown as "No ABT assigned") only for a no-ABT match.
			chat.mu.Lock()
			defer chat.mu.Unlock()
			for _, c := range chat.abtCalls {
				wantTeam := "Draco"
				if c.audience == abtNoABT {
					wantTeam = ""
				}
				if c.alert.Team != wantTeam {
					t.Errorf("card team for %s = %q, want %q", c.audience, c.alert.Team, wantTeam)
				}
			}
		})
	}
}
