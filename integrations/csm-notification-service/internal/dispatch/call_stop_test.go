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
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/eventbus"
)

type fakeGitIssueStopper struct {
	ids, whys []string
	ats       []time.Time
	err       error
}

func (f *fakeGitIssueStopper) Stop(_ context.Context, id, why string, at time.Time) error {
	f.ids, f.whys, f.ats = append(f.ids, id), append(f.whys, why), append(f.ats, at)
	return f.err
}

type fakeMailRuleStopper struct {
	rules []string
	ats   []time.Time
	err   error
}

func (f *fakeMailRuleStopper) StopRule(_ context.Context, rule string, at time.Time) (int, error) {
	f.rules, f.ats = append(f.rules, rule), append(f.ats, at)
	return 1, f.err
}

func stopRecord(targetType, targetID, by, reason string) eventbus.Record {
	v := fmt.Sprintf(`{"type":"paging.stop_requested","entityId":%q,"payload":{"targetType":%q,"targetId":%q,`+
		`"reason":%q,"requestedBy":%q,"requestedAt":"2026-12-08T10:00:00Z"}}`, targetID, targetType, targetID, reason, by)
	return eventbus.Record{Topic: "case-events", Value: []byte(v)}
}

// Scenario: a Git issue stop reaches the SME pager with the reason only, never who.
func TestCallStop_GitIssueGoesToThePager(t *testing.T) {
	git := &fakeGitIssueStopper{}
	d := newTestDispatcher(nil, nil, nil).WithGitIssueStops(git)
	if err := d.Handle(context.Background(), stopRecord("git_issue", "example-org/repo#42", "Jane Lead", "wrong issue")); err != nil {
		t.Fatal(err)
	}
	if len(git.ids) != 1 || git.ids[0] != "example-org/repo#42" || git.whys[0] != "wrong issue" {
		t.Fatalf("stopper got ids=%v whys=%v", git.ids, git.whys)
	}
}

// Scenario: an alert-email stop reaches the mail engine with the rule and
// the stop's cutoff (a whole-second time covers its second), so only ladders
// started by then end.
func TestCallStop_MailAlertGoesToTheMailEngine(t *testing.T) {
	mail := &fakeMailRuleStopper{}
	d := newTestDispatcher(nil, nil, nil).WithMailRuleStops(mail)
	if err := d.Handle(context.Background(), stopRecord("mail_alert", "Disk full", "Jane Lead", "known noise")); err != nil {
		t.Fatal(err)
	}
	want := time.Date(2026, 12, 8, 10, 0, 0, 999_999_999, time.UTC)
	if len(mail.rules) != 1 || mail.rules[0] != "Disk full" || !mail.ats[0].Equal(want) {
		t.Fatalf("mail engine got rules=%v ats=%v", mail.rules, mail.ats)
	}
}

// Scenario: case and incident stops are the paging engines' own; the
// dispatcher acknowledges them and touches neither stopper.
func TestCallStop_CaseAndIncidentAreLeftToTheEngines(t *testing.T) {
	git, mail := &fakeGitIssueStopper{}, &fakeMailRuleStopper{}
	d := newTestDispatcher(nil, nil, nil).WithGitIssueStops(git).WithMailRuleStops(mail)
	for _, typ := range []string{"case", "incident"} {
		if err := d.Handle(context.Background(), stopRecord(typ, "3f1c0d2e-1111-4a5b-9c8d-000000000001", "Jane", "mistake")); err != nil {
			t.Fatalf("%s: %v", typ, err)
		}
	}
	if len(git.ids)+len(mail.rules) != 0 {
		t.Fatal("a case or incident stop reached a dispatcher stopper")
	}
}

// Scenario: a flow that is off here acknowledges its stop rather than retrying it.
func TestCallStop_FlowOffIsAcknowledged(t *testing.T) {
	d := newTestDispatcher(nil, nil, nil)
	for _, r := range []eventbus.Record{stopRecord("git_issue", "o/r#1", "Jane", "mistake"), stopRecord("mail_alert", "Rule", "Jane", "mistake")} {
		if err := d.Handle(context.Background(), r); err != nil {
			t.Fatal(err)
		}
	}
}

// Scenario: a stopper failure is returned, so the stop is retried.
func TestCallStop_FailureIsRetried(t *testing.T) {
	d := newTestDispatcher(nil, nil, nil).WithGitIssueStops(&fakeGitIssueStopper{err: errors.New("redis down")})
	if err := d.Handle(context.Background(), stopRecord("git_issue", "o/r#1", "Jane", "mistake")); err == nil {
		t.Fatal("want the error, so the record is retried")
	}
}

// Scenario: the why never carries an email, and a long reason is cut.
func TestCallStop_WhyIsBoundedAndNeverAnEmail(t *testing.T) {
	git := &fakeGitIssueStopper{}
	d := newTestDispatcher(nil, nil, nil).WithGitIssueStops(git)
	if err := d.Handle(context.Background(), stopRecord("git_issue", "o/r#1", "lead@example.com", strings.Repeat("x", 400))); err != nil {
		t.Fatal(err)
	}
	why := git.whys[0]
	if strings.Contains(why, "@") || strings.Contains(why, "someone") || !strings.HasPrefix(why, "xxx") || len([]rune(why)) > 303 {
		t.Fatalf("why = %q", why)
	}
}

// Both the Git issue and the mail stop get the stop's cutoff: a whole-second
// stop time covers its second, one with a fraction is passed as sent.
func TestCallStop_StoppersGetTheCutoff(t *testing.T) {
	git, mail := &fakeGitIssueStopper{}, &fakeMailRuleStopper{}
	d := newTestDispatcher(nil, nil, nil).WithGitIssueStops(git).WithMailRuleStops(mail)
	if err := d.Handle(context.Background(), stopRecord("git_issue", "example-org/repo#1", "Ana", "wrong repo")); err != nil {
		t.Fatal(err)
	}
	if err := d.Handle(context.Background(), stopRecord("mail_alert", "Prod DB down", "Ana", "noise")); err != nil {
		t.Fatal(err)
	}
	want := time.Date(2026, 12, 8, 10, 0, 0, 999_999_999, time.UTC)
	if len(git.ats) != 1 || !git.ats[0].Equal(want) || len(mail.ats) != 1 || !mail.ats[0].Equal(want) {
		t.Fatalf("cutoffs: git %v, mail %v; want %v", git.ats, mail.ats, want)
	}
}
