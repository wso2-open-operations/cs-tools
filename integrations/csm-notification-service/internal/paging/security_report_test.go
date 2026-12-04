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

package paging

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/eventbus"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/notifications"
)

// Security report analysis cases (decided 2026-12-04, Case Alerts Rules.xlsx
// T17): CRE chain only, by the case's ABT, on the S1 timing (its response SLA
// is 1h, the same as S1), following the S1 switch, and shown as "Security
// Report Analysis", never as S1 or CRITICAL.

const securityReportType = "SECURITY_REPORT_ANALYSIS"

// securityReportCreated is a security report on team, as entity-service sends
// it: no severity.
func securityReportCreated(t *testing.T, team string) eventbus.Record {
	return caseCreatedOfType(t, securityReportType, team, "")
}

// A security report pages CRE and never SRE; the other non-support types
// still page nobody.
func TestSecurityReport_PagesCREOnly(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name     string
		rec      func() eventbus.Record
		cre, sre bool
	}{
		{"security report", func() eventbus.Record { return securityReportCreated(t, "Atlas") }, true, false},
		{"security report, lower case type", func() eventbus.Record {
			return caseCreatedOfType(t, " security_report_analysis ", "Atlas", "")
		}, true, false},
		{"engagement", func() eventbus.Record { return caseCreatedOfType(t, "ENGAGEMENT", "Atlas", "") }, false, false},
		{"announcement", func() eventbus.Record { return caseCreatedOfType(t, "ANNOUNCEMENT", "Atlas", "") }, false, false},
	} {
		creStore, sreStore := newMemStore(), newMemStore()
		cre, sre := ladderEngine(LadderCRE, &fakeChat{}, creStore), ladderEngine(LadderSRE, &fakeChat{}, sreStore)
		for _, e := range []*Engine{cre, sre} {
			if err := e.Handle(ctx, tc.rec()); err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
		}
		_, gotCRE, _ := creStore.Get(ctx, testIncidentID)
		_, gotSRE, _ := sreStore.Get(ctx, testIncidentID)
		if gotCRE != tc.cre || gotSRE != tc.sre {
			t.Errorf("%s: CRE=%v SRE=%v; want CRE=%v SRE=%v", tc.name, gotCRE, gotSRE, tc.cre, tc.sre)
		}
	}
}

// The chain is exactly an S1 case's: same rungs, same people, same minutes.
func TestSecurityReport_RunsTheS1Timing(t *testing.T) {
	ctx := context.Background()
	plan := func(rec eventbus.Record) Plan {
		t.Helper()
		store := newMemStore()
		if err := ladderEngine(LadderCRE, &fakeChat{}, store).Handle(ctx, rec); err != nil {
			t.Fatal(err)
		}
		st, found, _ := store.Get(ctx, testIncidentID)
		if !found {
			t.Fatal("no chain")
		}
		return st.Plan
	}
	type call struct {
		Level Level
		After time.Duration
		Who   string
	}
	calls := func(p Plan) []call {
		var out []call
		for _, c := range p.Calls {
			out = append(out, call{c.Level, c.At.Sub(p.Trigger.At), c.Recipient.Email})
		}
		return out
	}
	s1, report := plan(caseCreated(t, "Atlas", "CRITICAL")), plan(securityReportCreated(t, "Atlas"))
	if len(report.Calls) == 0 {
		t.Fatal("the security report's chain has no calls")
	}
	if !reflect.DeepEqual(calls(report), calls(s1)) {
		t.Fatalf("security report calls\n%v\nwant the S1 case's\n%v", calls(report), calls(s1))
	}
	// The first call is 6 minutes in, 10% of the 1h response SLA.
	if got := report.Calls[0].At.Sub(report.Trigger.At); got != 6*time.Minute {
		t.Fatalf("first call at +%v, want +6m", got)
	}
	if report.Trigger.Routing.Rule() != s1.Trigger.Routing.Rule() {
		t.Fatalf("rule %q, want the S1 case's %q", report.Trigger.Routing.Rule(), s1.Trigger.Routing.Rule())
	}
}

// Security reports follow the S1 switch in cre.trigger.priorities.
func TestSecurityReport_FollowsTheS1Switch(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		priorities []string
		paged      bool
	}{
		{[]string{"S0", "S2", "S3"}, false},
		{[]string{"S0", "S1", "S2", "S3"}, true},
		{[]string{"CRITICAL"}, true},
		{nil, true}, // empty list = every severity
	} {
		store := newMemStore()
		cre := ladderEngine(LadderCRE, &fakeChat{}, store)
		cre.cfg.Ladder.Start.Priorities = tc.priorities
		if err := cre.Handle(ctx, securityReportCreated(t, "Atlas")); err != nil {
			t.Fatal(err)
		}
		if _, found, _ := store.Get(ctx, testIncidentID); found != tc.paged {
			t.Errorf("priorities %v: paged=%v, want %v", tc.priorities, found, tc.paged)
		}
	}
}

// Cards, the call script and the stop reply say "Security Report Analysis",
// never the S1 priority the chain runs on.
func TestSecurityReport_ShownAsSecurityReportAnalysis(t *testing.T) {
	ctx := context.Background()
	chat, store := &fakeChat{}, newMemStore()
	cre := ladderEngine(LadderCRE, chat, store)
	if err := cre.Handle(ctx, securityReportCreated(t, "Atlas")); err != nil {
		t.Fatal(err)
	}
	st, _, _ := store.Get(ctx, testIncidentID)
	if !st.Plan.Trigger.isSecurityReport() {
		t.Fatal("the stored trigger does not know it is a security report")
	}
	for _, text := range []string{st.Plan.Trigger.VoiceMessagePlain(), speechText(st.Plan.Trigger.VoiceSpeech())} {
		if !strings.Contains(text, notifications.SecurityReportAnalysisLabel) {
			t.Errorf("call script %q does not say %q", text, notifications.SecurityReportAnalysisLabel)
		}
		if strings.Contains(strings.ToUpper(text), "CRITICAL") {
			t.Errorf("call script %q says CRITICAL", text)
		}
	}

	if err := cre.Tick(ctx, testClock.Add(10*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if len(chat.posted) == 0 {
		t.Fatal("no rung card posted in the first 10 minutes")
	}
	for i, card := range chat.posted {
		if card.Priority != notifications.SecurityReportAnalysisLabel {
			t.Errorf("card %d priority %q, want %q", i, card.Priority, notifications.SecurityReportAnalysisLabel)
		}
	}

	// Stops like a customer case: assigned, then the assignee's public comment.
	if err := cre.Handle(ctx, caseAssigned(t, "eng@wso2.com")); err != nil {
		t.Fatal(err)
	}
	if err := cre.Handle(ctx, caseComment(t, "eng@wso2.com", false, true)); err != nil {
		t.Fatal(err)
	}
	if _, found, _ := store.Get(ctx, testIncidentID); found {
		t.Fatal("assigned + the assignee's public comment did not stop the chain")
	}
	if len(chat.stopped) != 1 {
		t.Fatalf("%d stop replies, want 1", len(chat.stopped))
	}
	if got := chat.stopped[0].Priority; got != notifications.SecurityReportAnalysisLabel {
		t.Errorf("stop reply priority %q, want %q", got, notifications.SecurityReportAnalysisLabel)
	}
}

// The rung emails name the case type where a support case has its S-code.
func TestSecurityReport_RungEmailLabel(t *testing.T) {
	rig := newEmailRig(dayResolver(), testClock)
	rig.handle(t, caseCreatedOfType(t, securityReportType, "Atlas", ""))
	rig.runUntil(t, testClock.Add(time.Hour))
	if len(rig.mail.sent) == 0 {
		t.Fatal("no rung email sent")
	}
	for i, m := range rig.mail.sent {
		if !strings.Contains(m.subject, notifications.SecurityReportAnalysisLabel+" CS0099001") {
			t.Errorf("email %d subject %q does not name the case type", i, m.subject)
		}
		if strings.Contains(m.subject, " S1 ") || strings.Contains(m.body, "S1 alert") {
			t.Errorf("email %d shows S1: %q", i, m.subject)
		}
	}
}

// A security report on no ABT goes to the shift leads (U1/U2) like an S1
// support case on no ABT, whether or not trigger.requireKnownTeam is set: the
// cre-case routing rule states no team, so it takes team-less cases on purpose
// (TeamOptional) and the known-team check does not apply to it.
func TestSecurityReport_NoABTGoesToTheShiftLeads(t *testing.T) {
	ctx := context.Background()
	for _, requireKnownTeam := range []bool{false, true} {
		chain := func(rec eventbus.Record) (Plan, bool) {
			t.Helper()
			store := newMemStore()
			cre := ladderEngine(LadderCRE, &fakeChat{}, store)
			cre.cfg.Ladder.Start.RequireKnownTeam = requireKnownTeam
			if err := cre.Handle(ctx, rec); err != nil {
				t.Fatal(err)
			}
			st, found, _ := store.Get(ctx, testIncidentID)
			return st.Plan, found
		}
		s1, s1Paged := chain(caseCreated(t, "", "CRITICAL"))
		report, reportPaged := chain(securityReportCreated(t, ""))
		if !reportPaged || !s1Paged {
			t.Errorf("requireKnownTeam=%v: security report paged=%v, S1 case paged=%v; want both paged",
				requireKnownTeam, reportPaged, s1Paged)
			continue
		}
		if got := report.Trigger.Routing.Rule(); got != "U1" || got != s1.Trigger.Routing.Rule() {
			t.Errorf("requireKnownTeam=%v: rule %q, want U1, the S1 case's %q", requireKnownTeam, got, s1.Trigger.Routing.Rule())
		}
	}
}

// A severity set on a security report changes nothing about its chain: it is
// paged by its type, not a severity. Raised, lowered or set to one that is not
// paged, the chain keeps its type, its label and its calls, and stops only by
// its own stop rules. (The first severity ever set has an empty oldSeverity,
// which events.Validate refuses, so the change that reaches the engine is a
// later one.)
func TestSecurityReport_SeverityChangeLeavesTheChainAlone(t *testing.T) {
	ctx := context.Background()
	for _, to := range []string{"CATASTROPHIC", "CRITICAL", "HIGH", "LOW"} {
		chat, store := &fakeChat{}, newMemStore()
		cre := ladderEngine(LadderCRE, chat, store)
		cre.cfg.Ladder.Start.Priorities = []string{"S0", "S1", "S2", "S3"} // S4 is not paged
		if err := cre.Handle(ctx, securityReportCreated(t, "Atlas")); err != nil {
			t.Fatal(err)
		}
		before, _, _ := store.Get(ctx, testIncidentID)
		if err := cre.Handle(ctx, severityChangedAt(t, "MEDIUM", to, testClock.Add(time.Minute))); err != nil {
			t.Fatalf("%s: %v", to, err)
		}
		after, found, _ := store.Get(ctx, testIncidentID)
		switch {
		case !found:
			t.Errorf("%s: the chain is gone", to)
		case after.Cancelled != nil:
			t.Errorf("%s: the chain was stopped (%s)", to, after.CancelReason)
		case !after.Plan.Trigger.isSecurityReport() || after.Plan.Trigger.Priority != securityReportPriority:
			t.Errorf("%s: trigger now caseType=%q priority=%q; want the security report's", to,
				after.Plan.Trigger.CaseType, after.Plan.Trigger.Priority)
		case !reflect.DeepEqual(after.Plan.Calls, before.Plan.Calls):
			t.Errorf("%s: the calls were replanned", to)
		}
		if len(chat.stopped) != 0 {
			t.Errorf("%s: %d stop replies, want none", to, len(chat.stopped))
		}
		// Its own stop rules still apply after the change.
		for _, rec := range []eventbus.Record{caseAssigned(t, "eng@wso2.com"), caseComment(t, "eng@wso2.com", false, true)} {
			if err := cre.Handle(ctx, rec); err != nil {
				t.Fatal(err)
			}
		}
		// A chain stopped before any call is removed; a later one is kept, cancelled.
		if st, found, _ := store.Get(ctx, testIncidentID); found && st.Cancelled == nil {
			t.Errorf("%s: assigned + the assignee's comment did not stop the chain", to)
		}
	}
}

// A ladder saved by the previous version, with no case type, still reads
// as a plain support case.
func TestSecurityReport_OldStoredTriggerIsASupportCase(t *testing.T) {
	tr := Trigger{Priority: "CRITICAL", Record: RecordCase}
	if tr.isSecurityReport() || tr.shownPriority() != "CRITICAL" {
		t.Fatalf("isSecurityReport=%v shown=%q", tr.isSecurityReport(), tr.shownPriority())
	}
}

func speechText(s notifications.Speech) string {
	var b strings.Builder
	for _, sentence := range s.Sentences {
		for _, part := range sentence.Parts {
			b.WriteString(part.Text)
			b.WriteString(" ")
		}
	}
	return b.String()
}
