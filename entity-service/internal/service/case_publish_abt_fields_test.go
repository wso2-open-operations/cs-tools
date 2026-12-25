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
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/events"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// abtCase is a Draco case at HIGH severity with a project and a watcher.
// withABTFields turns the ABT case alert fields on for t (they are off by
// default, as cmd/api/main.go leaves them unless configured).
func withABTFields(t *testing.T) {
	t.Helper()
	events.SetABTFields(true)
	t.Cleanup(func() { events.SetABTFields(false) })
}

func abtCase() domain.CaseView {
	sev := domain.CaseSeverityHigh
	caseType := "case"
	state := domain.CaseStateAwaitingInfo
	return domain.CaseView{
		ID: "5e000000-0000-0000-0000-0000000d0044", Number: "CS0001", InternalID: "EXAMPLE-1",
		Subject: "Gateway down", Severity: &sev, Type: &caseType, State: &state,
		ProjectDetails:         &domain.EntityRef{ID: "p1", Name: "Example Project"},
		DeployedProductDetails: &domain.DeployedProductRef{Product: &domain.EntityRef{ID: "pr1", Name: "API Gateway"}},
		AccountDetails:         &domain.AccountRef{CreTeam: &domain.EntityRef{ID: "t1", Name: "Draco"}},
		WatchList:              []domain.WatchListUser{{ID: "u1", Email: "watcher@example.com"}},
	}
}

// The status event carries the CRE team, severity, type, product and project
// that ABT case alert spaces match on and show.
func TestPublishStatusChangedEvent_CarriesABTAlertFields(t *testing.T) {
	withABTFields(t)
	pub := &mockEventPublisher{}
	cv := abtCase()

	publishStatusChangedEvent(context.Background(), pub, nil, nil, cv.ID, "Waiting on WSO2", cv)

	if len(pub.calls) != 1 || pub.calls[0].eventType != events.TypeStatusChanged {
		t.Fatalf("published %v, want one case.status_changed", publishedTypes(pub.calls))
	}
	var p events.StatusChangedPayload
	if err := json.Unmarshal(pub.calls[0].payload, &p); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if p.Team != "Draco" || p.Severity != "HIGH" || p.CaseType != "CASE" || p.ProjectName != "Example Project" {
		t.Errorf("team/severity/caseType/projectName = %q/%q/%q/%q, want Draco/HIGH/CASE/Example Project",
			p.Team, p.Severity, p.CaseType, p.ProjectName)
	}
	if p.Product != "API Gateway" {
		t.Errorf("product = %q, want API Gateway, so the WoW card matches the new-case card", p.Product)
	}
	if p.NewStatus != "Waiting on WSO2" || p.PreviousStatus != "Awaiting Info" {
		t.Errorf("status = %q from %q, want Waiting on WSO2 from Awaiting Info", p.NewStatus, p.PreviousStatus)
	}
}

// A case with no CRE team, severity or product (a security report) omits
// those fields.
func TestPublishStatusChangedEvent_OmitsUnknownABTAlertFields(t *testing.T) {
	withABTFields(t)
	pub := &mockEventPublisher{}
	cv := abtCase()
	cv.AccountDetails, cv.Severity, cv.DeployedProductDetails = nil, nil, nil
	sec := "security_report_analysis"
	cv.Type = &sec

	publishStatusChangedEvent(context.Background(), pub, nil, nil, cv.ID, "Waiting on WSO2", cv)

	var raw map[string]any
	if err := json.Unmarshal(pub.calls[0].payload, &raw); err != nil {
		t.Fatalf("decode: %v", err)
	}
	for _, field := range []string{"team", "severity", "product"} {
		if _, ok := raw[field]; ok {
			t.Errorf("payload has %q = %v, want it left out", field, raw[field])
		}
	}
	if raw["caseType"] != "SECURITY_REPORT_ANALYSIS" {
		t.Errorf("caseType = %v, want SECURITY_REPORT_ANALYSIS", raw["caseType"])
	}
}

// A service request's severity is internal, so its status event leaves it out,
// as every other case.* event does.
func TestPublishStatusChangedEvent_OmitsServiceRequestSeverity(t *testing.T) {
	withABTFields(t)
	pub := &mockEventPublisher{}
	cv := abtCase()
	sr := "service_request"
	cv.Type = &sr

	publishStatusChangedEvent(context.Background(), pub, nil, nil, cv.ID, "Waiting on WSO2", cv)

	var raw map[string]any
	if err := json.Unmarshal(pub.calls[0].payload, &raw); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if v, ok := raw["severity"]; ok {
		t.Errorf("severity = %v, want it left out for a service request", v)
	}
	if raw["caseType"] != "SERVICE_REQUEST" {
		t.Errorf("caseType = %v, want SERVICE_REQUEST", raw["caseType"])
	}
}

// The severity event carries the project name ABT case alert cards show.
func TestPublishSeverityChangedEvent_CarriesProjectName(t *testing.T) {
	withABTFields(t)
	pub := &mockEventPublisher{}
	cv := abtCase()

	publishSeverityChangedEvent(context.Background(), pub, nil, nil, nil, cv.ID, "high", "critical", cv)

	if len(pub.calls) != 1 || pub.calls[0].eventType != events.TypeSeverityChanged {
		t.Fatalf("published %v, want one case.severity_changed", publishedTypes(pub.calls))
	}
	var p events.SeverityChangedPayload
	if err := json.Unmarshal(pub.calls[0].payload, &p); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if p.ProjectName != "Example Project" || p.CaseType != "CASE" {
		t.Errorf("projectName, caseType = %q, %q, want Example Project, CASE", p.ProjectName, p.CaseType)
	}
}

// case.escalated names the record's type, so ABT case alert spaces can leave
// an engagement's escalation out.
func TestCreateEscalation_PublishesCaseType(t *testing.T) {
	withABTFields(t)
	pub := &mockEventPublisher{}
	caseRepo := &stubCaseRepo{
		getCaseByID: func(context.Context, string, repository.SearchScope) (domain.CaseView, error) {
			cv := abtCase()
			cv.ID = escalationTestCaseID
			engagement := "engagement"
			cv.Type = &engagement
			return cv, nil
		},
	}
	userRepo := &fakeUserRepoForEscalationService{
		knownEmail: "engineer@example.com",
		user:       domain.User{ID: "user-engineer", Email: "engineer@example.com"},
	}
	svc := WithEscalationNotices(
		NewEscalationService(escalationWithRecipients(), userRepo, caseRepo, alwaysUnrestrictedAccess{}), pub)
	reason := "production down"
	if _, err := svc.CreateEscalation(contextWithUserIDToken(fakeJWTWithEmail(t, "engineer@example.com")),
		domain.CreateEscalationRequest{CaseID: escalationTestCaseID, Reason: &reason}); err != nil {
		t.Fatalf("CreateEscalation: %v", err)
	}
	if len(pub.calls) != 1 {
		t.Fatalf("published %d events, want 1", len(pub.calls))
	}
	var p events.CaseEscalatedPayload
	if err := json.Unmarshal(pub.calls[0].payload, &p); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if p.CaseType != "ENGAGEMENT" {
		t.Errorf("caseType = %q, want ENGAGEMENT", p.CaseType)
	}
}
