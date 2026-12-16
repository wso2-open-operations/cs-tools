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

package service

// The P0 Git issue trigger on the GitHub webhook: one test per scenario.
// Fakes (fakeGitIssueRepo, gitIssueFakeOutbox, capturePublisher,
// downGitIssuePublisher) are case_git_issue_record_service_test.go's.

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/events"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// innerSync is the GitHub issue sync behind the trigger: it records what it
// was handed.
type innerSync struct{ deliveries []string }

func (s *innerSync) SetServiceRequestSeverityFromIssue(context.Context, string, string, int, domain.CaseSeverity) (domain.SetIssueSeverityResponse, error) {
	return domain.SetIssueSeverityResponse{}, nil
}

func (s *innerSync) HandleWebhook(_ context.Context, d Delivery) (Outcome, error) {
	s.deliveries = append(s.deliveries, d.ID)
	return Outcome{Action: "inner", Skipped: "repository not mapped"}, nil
}

func (s *innerSync) CreateServiceRequestFromIssue(context.Context, domain.CreateServiceRequestFromIssueRequest) (domain.CreateServiceRequestFromIssueResponse, error) {
	return domain.CreateServiceRequestFromIssueResponse{}, nil
}

var triggerNow = time.Date(2026, 12, 2, 6, 0, 0, 0, time.UTC)

// issueDelivery is an issues delivery for example-org/integration-repo#42.
func issueDelivery(action string, labels []string, added string) Delivery {
	var p IssuePayload
	p.Action = action
	p.Issue.Number, p.Issue.State = 42, "open"
	p.Issue.HTMLURL = "https://github.com/example-org/integration-repo/issues/42"
	p.Issue.User.Login = "reporter"
	for _, l := range labels {
		p.Issue.Labels = append(p.Issue.Labels, struct {
			Name string `json:"name"`
		}{Name: l})
	}
	if added != "" {
		p.Label = &struct {
			Name string `json:"name"`
		}{Name: added}
	}
	p.Repository.Name, p.Repository.Owner.Login = "integration-repo", "example-org"
	return Delivery{ID: "d-" + action, Event: "issues", Payload: p}
}

type triggerRig struct {
	repo   *fakeGitIssueRepo
	outbox *gitIssueFakeOutbox
	pub    *capturePublisher
	inner  *innerSync
	svc    GithubSyncService
}

func newTriggerRig() *triggerRig {
	outbox := newGitIssueFakeOutbox()
	r := &triggerRig{
		repo:   &fakeGitIssueRepo{outbox: outbox, smeRepos: map[string]bool{"example-org/integration-repo": true}},
		outbox: outbox, pub: &capturePublisher{}, inner: &innerSync{},
	}
	r.svc = WithSMEGitIssueTrigger(r.inner, r.repo, r.pub, outbox)
	r.svc.(*smeGitIssueTrigger).now = func() time.Time { return triggerNow }
	return r
}

func (r *triggerRig) handle(t *testing.T, d Delivery) Outcome {
	t.Helper()
	out, err := r.svc.HandleWebhook(context.Background(), d)
	if err != nil {
		t.Fatalf("HandleWebhook: %v", err)
	}
	return out
}

func (r *triggerRig) published(t *testing.T) []events.CaseGitHubIssueOpenedPayload {
	t.Helper()
	var out []events.CaseGitHubIssueOpenedPayload
	for i, raw := range r.pub.payloads {
		if r.pub.types[i] != events.TypeCaseGitHubIssueOpened {
			t.Fatalf("published %s", r.pub.types[i])
		}
		var p events.CaseGitHubIssueOpenedPayload
		if err := json.Unmarshal(raw, &p); err != nil {
			t.Fatal(err)
		}
		out = append(out, p)
	}
	return out
}

// Scenario: an issue opened directly on GitHub with the P0 label, in an SME
// team's repository, starts the calls with no case: the event names the
// repository, issue and its GitHub author, timed from now. The issue sync
// still gets the delivery, and its outcome is the answer.
func TestSMEGitIssueTrigger_DirectP0IssueStartsCalls(t *testing.T) {
	r := newTriggerRig()
	out := r.handle(t, issueDelivery("opened", []string{"Type/Incident", "Priority/Immediate(P0)"}, ""))
	got := r.published(t)
	if len(got) != 1 {
		t.Fatalf("published %d events, want 1", len(got))
	}
	p := got[0]
	if p.CaseID != "" || p.CaseNumber != "" || p.Repository != "example-org/integration-repo" || p.IssueNumber != 42 ||
		p.IssueURL != "https://github.com/example-org/integration-repo/issues/42" || p.Priority != "P0" ||
		p.OpenedBy != "github:reporter" || p.OpenedOn != "2026-12-02T06:00:00Z" {
		t.Fatalf("payload %+v", p)
	}
	if !r.outbox.done[1] {
		t.Fatal("the queued event was not marked published")
	}
	if len(r.inner.deliveries) != 1 || out.Action != "inner" {
		t.Fatalf("issue sync got %v, outcome %+v", r.inner.deliveries, out)
	}
}

// Scenario: the P0 label added to an open issue later starts the calls.
func TestSMEGitIssueTrigger_P0LabelAddedLater(t *testing.T) {
	r := newTriggerRig()
	r.handle(t, issueDelivery("labeled", []string{"Type/Incident", "Priority/Immediate(P0)"}, "Priority/Immediate(P0)"))
	if len(r.published(t)) != 1 {
		t.Fatalf("published %d, want 1", len(r.pub.types))
	}
}

// Scenario: an issue opened or labelled with any priority (P0 to P3) is
// queued with that priority: csm-notification-service calls only the
// priorities switched on in Settings (P0 always), so a P2 seen while P2 is
// off leaves nothing behind that stops a later P0. Opened with several
// priority labels, the highest one counts; a label added carries its own.
func TestSMEGitIssueTrigger_AnyPriorityLabelCarriesItsPriority(t *testing.T) {
	for name, tc := range map[string]struct {
		d    Delivery
		want string
	}{
		"opened P2":                 {issueDelivery("opened", []string{"Type/Incident", "Priority/Medium(P2)"}, ""), "P2"},
		"opened P1 and P3":          {issueDelivery("opened", []string{"Priority/Low(P3)", "Priority/High(P1)"}, ""), "P1"},
		"opened P2 and P0":          {issueDelivery("opened", []string{"Priority/Medium(P2)", "Priority/Immediate(P0)"}, ""), "P0"},
		"P3 added later":            {issueDelivery("labeled", []string{"Priority/Low(P3)"}, "Priority/Low(P3)"), "P3"},
		"P0 added to a P3 issue":    {issueDelivery("labeled", []string{"Priority/Low(P3)", "Priority/Immediate(P0)"}, "Priority/Immediate(P0)"), "P0"},
		"bare P1 label, lower case": {issueDelivery("opened", []string{"p1"}, ""), "P1"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newTriggerRig()
			r.handle(t, tc.d)
			got := r.published(t)
			if len(got) != 1 || got[0].Priority != tc.want {
				t.Fatalf("published %+v, want one event with priority %s", got, tc.want)
			}
		})
	}
}

// Scenario: nothing starts for: another label added to an issue that already
// has a priority, an issue opened without a priority label, a closed issue,
// a comment, or a repository no SME team owns. The issue sync gets every one.
func TestSMEGitIssueTrigger_NothingStarts(t *testing.T) {
	closed := issueDelivery("labeled", []string{"Priority/Immediate(P0)"}, "Priority/Immediate(P0)")
	closed.Payload.Issue.State = "closed"
	comment := issueDelivery("created", []string{"Priority/Immediate(P0)"}, "")
	comment.Event = "issue_comment"
	other := issueDelivery("opened", []string{"Priority/Immediate(P0)"}, "")
	other.Payload.Repository.Name = "unowned-repo"
	for name, d := range map[string]Delivery{
		"another label on a P0 issue": issueDelivery("labeled", []string{"Priority/Immediate(P0)", "Product/mi"}, "Product/mi"),
		"another label on a P2 issue": issueDelivery("labeled", []string{"Priority/Medium(P2)", "Product/mi"}, "Product/mi"),
		"opened without a priority":   issueDelivery("opened", []string{"Type/Incident"}, ""),
		"opened P4 (not a priority)":  issueDelivery("opened", []string{"Priority/P4"}, ""),
		"closed issue":                closed,
		"comment":                     comment,
		"repository no team owns":     other,
		"edited P0 issue":             issueDelivery("edited", []string{"Priority/Immediate(P0)"}, ""),
	} {
		t.Run(name, func(t *testing.T) {
			r := newTriggerRig()
			r.handle(t, d)
			if len(r.pub.types) != 0 || r.outbox.next != 0 {
				t.Fatalf("published %d, queued %d", len(r.pub.types), r.outbox.next)
			}
			if len(r.inner.deliveries) != 1 {
				t.Fatal("the issue sync did not get the delivery")
			}
		})
	}
}

// Scenario: a P0 issue filed from a case (the CSM portal recorded it) carries
// the case, so the calls' work notes go on it.
func TestSMEGitIssueTrigger_IssueFiledFromACaseCarriesTheCase(t *testing.T) {
	r := newTriggerRig()
	r.repo.linked = map[string]repository.LinkedGitIssue{"example-org/integration-repo#42": {
		Record: &domain.CaseGitIssueRecord{CaseID: gitIssueCaseID, Repository: "example-org/integration-repo", IssueNumber: 42,
			ProductName: "Product B", IssueType: "Type/Incident", OpenedBy: "engineer@example.com"},
		Facts: repository.GitIssueCaseFacts{Number: "CS0001", Subject: "Gateway down", Severity: "CRITICAL"},
	}}
	r.handle(t, issueDelivery("opened", []string{"Priority/Immediate(P0)"}, ""))
	p := r.published(t)[0]
	if p.CaseID != gitIssueCaseID || p.CaseNumber != "CS0001" || p.ProductName != "Product B" ||
		p.OpenedBy != "engineer@example.com" || p.Severity != "CRITICAL" {
		t.Fatalf("payload %+v", p)
	}
}

// Scenario: Event Hub down: the event stays queued for the drainer, the
// issue sync still runs and the delivery succeeds (publishing is retried).
// The event cannot be queued: the issue sync still runs, then the delivery
// fails, so it shows as failed on GitHub and can be redelivered.
func TestSMEGitIssueTrigger_FailuresNeverBlockTheSync(t *testing.T) {
	r := newTriggerRig()
	r.svc = WithSMEGitIssueTrigger(r.inner, r.repo, &downGitIssuePublisher{}, r.outbox)
	r.handle(t, issueDelivery("opened", []string{"Priority/Immediate(P0)"}, ""))
	if r.outbox.done[1] || r.outbox.failures[1] != 1 {
		t.Fatalf("done %v, failures %d; want queued with one failure", r.outbox.done[1], r.outbox.failures[1])
	}
	r.repo.queueErr = errors.New("database down")
	if _, err := r.svc.HandleWebhook(context.Background(), issueDelivery("labeled", []string{"Priority/Immediate(P0)"}, "Priority/Immediate(P0)")); err == nil {
		t.Fatal("a P0 issue whose calls were not queued answered success")
	}
	if len(r.inner.deliveries) != 2 {
		t.Fatalf("issue sync got %v; want it run despite the queue failure", r.inner.deliveries)
	}
	// A delivery that starts no calls is unaffected by the queue being down.
	if _, err := r.svc.HandleWebhook(context.Background(), issueDelivery("opened", []string{"Type/Incident"}, "")); err != nil {
		t.Fatalf("non-P0 delivery: %v", err)
	}
}

// Scenario: without the operations topic there is no trigger at all.
func TestSMEGitIssueTrigger_NoPublisherNoTrigger(t *testing.T) {
	inner := &innerSync{}
	if got := WithSMEGitIssueTrigger(inner, &fakeGitIssueRepo{}, nil, newGitIssueFakeOutbox()); got != GithubSyncService(inner) {
		t.Fatal("wrapped the sync with no publisher")
	}
}
