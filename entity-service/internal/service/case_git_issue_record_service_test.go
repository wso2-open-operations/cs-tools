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

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/events"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

const gitIssueCaseID = "3f1c2b3a-2222-4c2d-9e8f-000000000002"

type fakeGitIssueRepo struct {
	exists   bool
	recorded *domain.RecordCaseGitIssueRequest
	actor    string
}

func (f *fakeGitIssueRepo) GitIssueCaseFacts(_ context.Context, id string) (repository.GitIssueCaseFacts, error) {
	if id != gitIssueCaseID {
		return repository.GitIssueCaseFacts{}, &apierror.NotFoundError{Msg: "case not found"}
	}
	return repository.GitIssueCaseFacts{Number: "CS0001", Subject: "Gateway down", Severity: "CRITICAL"}, nil
}

func (f *fakeGitIssueRepo) Record(_ context.Context, actor, caseID string, req domain.RecordCaseGitIssueRequest) (domain.CaseGitIssueRecord, error) {
	f.recorded, f.actor = &req, actor
	return domain.CaseGitIssueRecord{
		CaseID: caseID, Repository: req.Repository, IssueNumber: req.IssueNumber, IssueURL: req.IssueURL,
		Priority: req.Priority, OpenedBy: actor, OpenedOn: "2026-12-01T10:00:00Z", Created: !f.exists,
	}, nil
}

type capturePublisher struct {
	types    []events.Type
	payloads []json.RawMessage
}

func (c *capturePublisher) Publish(_ context.Context, t events.Type, _ string, p json.RawMessage) error {
	c.types = append(c.types, t)
	c.payloads = append(c.payloads, p)
	return nil
}

func (c *capturePublisher) Close() {}

func gitIssueReq() domain.RecordCaseGitIssueRequest {
	return domain.RecordCaseGitIssueRequest{
		Repository: "example-org/integration-repo", IssueNumber: 42,
		IssueURL: "https://github.com/example-org/integration-repo/issues/42", Priority: "Priority/Immediate(P0)",
	}
}

func TestRecordCaseGitIssue_PublishesANewIssueOnce(t *testing.T) {
	repo, pub := &fakeGitIssueRepo{}, &capturePublisher{}
	svc := NewCaseGitIssueRecordService(repo, alwaysUnrestrictedAccess{}, pub)
	g, err := svc.Record(pagingCaller("engineer@example.com"), gitIssueCaseID, gitIssueReq())
	if err != nil || !g.Created {
		t.Fatalf("Record = %+v, %v", g, err)
	}
	if repo.recorded.Priority != "P0" || repo.actor != "engineer@example.com" {
		t.Fatalf("stored priority %q by %q", repo.recorded.Priority, repo.actor)
	}
	if len(pub.types) != 1 || pub.types[0] != events.TypeCaseGitHubIssueOpened {
		t.Fatalf("published %v", pub.types)
	}
	var p events.CaseGitHubIssueOpenedPayload
	if err := json.Unmarshal(pub.payloads[0], &p); err != nil || p.CaseNumber != "CS0001" || p.Priority != "P0" || p.IssueNumber != 42 {
		t.Fatalf("payload %+v, %v", p, err)
	}

	// Recorded already: answered, nothing published.
	repo.exists = true
	if _, err := svc.Record(pagingCaller("engineer@example.com"), gitIssueCaseID, gitIssueReq()); err != nil {
		t.Fatalf("second Record: %v", err)
	}
	if len(pub.types) != 1 {
		t.Fatalf("published again for a recorded issue: %v", pub.types)
	}
}

func TestRecordCaseGitIssue_Refusals(t *testing.T) {
	svc := NewCaseGitIssueRecordService(&fakeGitIssueRepo{}, alwaysUnrestrictedAccess{}, nil)
	var forbidden *apierror.ForbiddenError
	if _, err := svc.Record(context.Background(), gitIssueCaseID, gitIssueReq()); !errors.As(err, &forbidden) {
		t.Fatalf("no user token: err = %v, want ForbiddenError", err)
	}
	var notFound *apierror.NotFoundError
	if _, err := svc.Record(pagingCaller("engineer@example.com"), "3f1c2b3a-2222-4c2d-9e8f-000000000009", gitIssueReq()); !errors.As(err, &notFound) {
		t.Fatalf("unknown case: err = %v, want NotFoundError", err)
	}
	for name, mutate := range map[string]func(*domain.RecordCaseGitIssueRequest){
		"repository not owner/repo": func(r *domain.RecordCaseGitIssueRequest) { r.Repository = "integration-repo" },
		"number zero":               func(r *domain.RecordCaseGitIssueRequest) { r.IssueNumber = 0 },
		"link not GitHub":           func(r *domain.RecordCaseGitIssueRequest) { r.IssueURL = "https://example.com/issues/42" },
		"link not https":            func(r *domain.RecordCaseGitIssueRequest) { r.IssueURL = "http://github.com/a/b/issues/1" },
		"priority unknown":          func(r *domain.RecordCaseGitIssueRequest) { r.Priority = "urgent" },
		"priority out of range":     func(r *domain.RecordCaseGitIssueRequest) { r.Priority = "P7" },
	} {
		t.Run(name, func(t *testing.T) {
			req := gitIssueReq()
			mutate(&req)
			var invalid *apierror.ValidationError
			if _, err := svc.Record(pagingCaller("engineer@example.com"), gitIssueCaseID, req); !errors.As(err, &invalid) {
				t.Fatalf("err = %v, want ValidationError", err)
			}
		})
	}
}

type downGitIssuePublisher struct{ calls int }

func (f *downGitIssuePublisher) Publish(context.Context, events.Type, string, json.RawMessage) error {
	f.calls++
	return errors.New("event hub down")
}

func (f *downGitIssuePublisher) Close() {}

// Scenario: only internal staff may record an issue; a customer token is refused
// before anything is read or written.
func TestRecordCaseGitIssue_CustomerCallerRefused(t *testing.T) {
	repo := &fakeGitIssueRepo{}
	svc := NewCaseGitIssueRecordService(repo, restrictedAccess{}, &capturePublisher{})
	var forbidden *apierror.ForbiddenError
	if _, err := svc.Record(pagingCaller("customer@example.com"), gitIssueCaseID, gitIssueReq()); !errors.As(err, &forbidden) {
		t.Fatalf("err = %v, want ForbiddenError", err)
	}
	if repo.recorded != nil {
		t.Fatal("recorded for a caller who may not")
	}
}

// Scenario: every priority label the button can send maps to P0-P3; an empty
// one is recorded with no priority (and so never calls).
func TestRecordCaseGitIssue_PriorityLabels(t *testing.T) {
	for label, want := range map[string]string{
		"P0": "P0", "p1": "P1", " P2 ": "P2", "Priority/Immediate(P0)": "P0",
		"Priority/High (P1)": "P1", "Priority/Low(P3)": "P3", "": "",
		// The four labels the CSM portal backend sends, exactly.
		"Priority/High(P1)": "P1", "Priority/Medium(P2)": "P2",
	} {
		t.Run(label, func(t *testing.T) {
			repo := &fakeGitIssueRepo{}
			svc := NewCaseGitIssueRecordService(repo, alwaysUnrestrictedAccess{}, nil)
			req := gitIssueReq()
			req.Priority = label
			if _, err := svc.Record(pagingCaller("engineer@example.com"), gitIssueCaseID, req); err != nil {
				t.Fatal(err)
			}
			if repo.recorded.Priority != want {
				t.Fatalf("priority %q stored as %q, want %q", label, repo.recorded.Priority, want)
			}
		})
	}
}

// Scenario: the remaining input checks (case id, field lengths).
func TestRecordCaseGitIssue_MoreRefusals(t *testing.T) {
	svc := NewCaseGitIssueRecordService(&fakeGitIssueRepo{}, alwaysUnrestrictedAccess{}, nil)
	var invalid *apierror.ValidationError
	if _, err := svc.Record(pagingCaller("engineer@example.com"), "not-a-uuid", gitIssueReq()); !errors.As(err, &invalid) {
		t.Fatalf("bad case id: err = %v, want ValidationError", err)
	}
	long := gitIssueReq()
	long.IssueType = strings.Repeat("x", 65)
	if _, err := svc.Record(pagingCaller("engineer@example.com"), gitIssueCaseID, long); !errors.As(err, &invalid) {
		t.Fatalf("issueType 65: err = %v, want ValidationError", err)
	}
	long = gitIssueReq()
	long.ProductName = strings.Repeat("x", 256)
	if _, err := svc.Record(pagingCaller("engineer@example.com"), gitIssueCaseID, long); !errors.As(err, &invalid) {
		t.Fatalf("productName 256: err = %v, want ValidationError", err)
	}
}

// Scenario: the event carries everything the notification service needs,
// trimmed: case number, WSO2 id, subject, severity, product, who and when.
func TestRecordCaseGitIssue_EventCarriesTheCaseFacts(t *testing.T) {
	pub := &capturePublisher{}
	svc := NewCaseGitIssueRecordService(&fakeGitIssueRepo{}, alwaysUnrestrictedAccess{}, pub)
	req := gitIssueReq()
	req.Repository, req.ProductName, req.IssueType = "  example-org/integration-repo ", " Product B ", " Bug "
	if _, err := svc.Record(pagingCaller("engineer@example.com"), gitIssueCaseID, req); err != nil {
		t.Fatal(err)
	}
	var p events.CaseGitHubIssueOpenedPayload
	if err := json.Unmarshal(pub.payloads[0], &p); err != nil {
		t.Fatal(err)
	}
	if p.CaseID != gitIssueCaseID || p.CaseTitle != "Gateway down" || p.Severity != "CRITICAL" ||
		p.Repository != "example-org/integration-repo" || p.OpenedBy != "engineer@example.com" || p.OpenedOn == "" {
		t.Fatalf("payload = %+v", p)
	}
}

// Scenario: Event Hub down, or no operations topic: the issue is still
// recorded and the engineer gets a success; nothing is retried here.
func TestRecordCaseGitIssue_PublishIsBestEffort(t *testing.T) {
	pub := &downGitIssuePublisher{}
	svc := NewCaseGitIssueRecordService(&fakeGitIssueRepo{}, alwaysUnrestrictedAccess{}, pub)
	if g, err := svc.Record(pagingCaller("engineer@example.com"), gitIssueCaseID, gitIssueReq()); err != nil || !g.Created || pub.calls != 1 {
		t.Fatalf("failed publish: %+v, %v, calls %d", g, err, pub.calls)
	}
	svc = NewCaseGitIssueRecordService(&fakeGitIssueRepo{}, alwaysUnrestrictedAccess{}, nil)
	if g, err := svc.Record(pagingCaller("engineer@example.com"), gitIssueCaseID, gitIssueReq()); err != nil || !g.Created {
		t.Fatalf("no publisher: %+v, %v", g, err)
	}
}
