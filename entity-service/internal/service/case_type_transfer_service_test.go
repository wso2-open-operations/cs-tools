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
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

const transferCaseID = "5b1b1c1e-0000-4000-8000-000000000001"

func transferStr(s string) *string { return &s }

func transferSev(s domain.CaseSeverity) *domain.CaseSeverity { return &s }

func transferIssue(i domain.CaseIssueType) *domain.CaseIssueType { return &i }

func transferState(s domain.CaseState) *domain.CaseState { return &s }

// transferStubRepo is a CaseRepository (through the embedded stub, whose
// unconfigured methods panic) that also implements the transfer repository,
// recording what the service asked it to do and running the remote step the way
// the real one does: after its own work, before it "commits".
type transferStubRepo struct {
	*stubCaseRepo
	plans    []repository.CaseTypeTransfer
	result   repository.CaseTypeTransferResult
	err      error // the repository's own failure, returned after the remote step succeeded
	remoteOK bool  // set once the remote step has returned without an error
	activity []string
}

func (r *transferStubRepo) TransferCaseType(ctx context.Context, plan repository.CaseTypeTransfer, remote repository.CaseTypeTransferRemote) (repository.CaseTypeTransferResult, error) {
	r.plans = append(r.plans, plan)
	var remoteResult *repository.CaseTypeTransferRemoteResult
	if remote != nil {
		var err error
		remoteResult, err = remote(ctx, repository.CaseTypeTransferBefore{PreviousType: r.result.PreviousType, PreviousSeverity: r.result.PreviousSeverity})
		if err != nil {
			// Same contract as the real repository: the remote step failing rolls
			// everything back and is what the caller sees.
			return repository.CaseTypeTransferResult{}, err
		}
		r.remoteOK = true
	}
	if r.err != nil {
		return repository.CaseTypeTransferResult{}, r.err
	}
	out := r.result
	if out.Type == "" {
		out.Type = plan.TargetType
	}
	if remoteResult != nil && remoteResult.State != nil {
		out.State = remoteResult.State
	}
	return out, nil
}

func newTransferStubRepo(result repository.CaseTypeTransferResult) *transferStubRepo {
	r := &transferStubRepo{stubCaseRepo: &stubCaseRepo{}, result: result}
	r.stubCaseRepo.recordCaseFieldChangeActivity = func(_ context.Context, caseID, field, oldValue, newValue, actorEmail string) error {
		r.activity = append(r.activity, strings.Join([]string{caseID, field, oldValue, newValue, actorEmail}, "|"))
		return nil
	}
	return r
}

func transferUsers() stubUserRepo {
	return stubUserRepo{getUserByEmail: func(_ context.Context, email string) (domain.User, error) {
		return domain.User{ID: "u-1", Email: email}, nil
	}}
}

func engagementTransfer() domain.UpdateCaseRequest {
	et, pt := domain.EngagementTypeMigration, domain.EngagementPaymentTypeFOC
	return domain.UpdateCaseRequest{ID: transferCaseID, Type: transferStr("engagement"), EngagementType: &et, EngagementPaymentType: &pt}
}

func caseTransfer(sev domain.CaseSeverity) domain.UpdateCaseRequest {
	return domain.UpdateCaseRequest{ID: transferCaseID, Type: transferStr("case"), Severity: transferSev(sev), IssueType: transferIssue(domain.CaseIssueTypeError)}
}

func TestValidateCaseTypeTransfer(t *testing.T) {
	et, pt := domain.EngagementTypeMigration, domain.EngagementPaymentTypeFOC
	badET := domain.EngagementType("bogus")
	vars := []domain.Variable{{ID: "0c1c1c1e-0000-4000-8000-000000000009", Value: "x"}}
	catalog, item := "0c1c1c1e-0000-4000-8000-000000000007", "0c1c1c1e-0000-4000-8000-000000000008"

	tests := []struct {
		name       string
		req        domain.UpdateCaseRequest
		wantTarget string
		wantErr    string // substring; "" = valid
	}{
		{name: "engagement, migration + FOC", req: engagementTransfer(), wantTarget: "engagement"},
		{name: "security report analysis takes no companion", req: domain.UpdateCaseRequest{Type: transferStr("security_report_analysis")}, wantTarget: "security_report_analysis"},
		{
			name:       "service request with a catalog item and an answer",
			req:        domain.UpdateCaseRequest{Type: transferStr("service_request"), CatalogID: &catalog, CatalogItemID: &item, Variables: vars},
			wantTarget: "service_request",
		},
		// Incident (S0-S3) and Query (S4) are both a "case"; the severity picks which.
		{name: "case at S4 (a Query)", req: caseTransfer(domain.CaseSeverityLow), wantTarget: "case"},
		{name: "case at S3 (an Incident)", req: caseTransfer(domain.CaseSeverityMedium), wantTarget: "case"},
		{name: "case at S0 (an Incident)", req: caseTransfer(domain.CaseSeverityCatastrophic), wantTarget: "case"},
		{name: "the default_case alias is a case", req: func() domain.UpdateCaseRequest {
			r := caseTransfer(domain.CaseSeverityHigh)
			r.Type = transferStr("default_case")
			return r
		}(), wantTarget: "case"},

		{name: "no type", req: domain.UpdateCaseRequest{}, wantErr: "type is required"},
		{name: "unknown type", req: domain.UpdateCaseRequest{Type: transferStr("incident")}, wantErr: "invalid value"},
		{name: "announcement is system-managed", req: domain.UpdateCaseRequest{Type: transferStr("announcement")}, wantErr: "system-managed"},
		{
			name: "type cannot ride with a state change",
			req: func() domain.UpdateCaseRequest {
				r := engagementTransfer()
				s := domain.CaseStateClosed
				r.State = &s
				return r
			}(),
			wantErr: "cannot be combined",
		},
		{name: "engagement needs an engagement type", req: domain.UpdateCaseRequest{Type: transferStr("engagement"), EngagementPaymentType: &pt}, wantErr: "engagementType is required"},
		{name: "engagement needs a payment type", req: domain.UpdateCaseRequest{Type: transferStr("engagement"), EngagementType: &et}, wantErr: "engagementPaymentType is required"},
		{name: "engagement type must be known", req: domain.UpdateCaseRequest{Type: transferStr("engagement"), EngagementType: &badET, EngagementPaymentType: &pt}, wantErr: "engagementType contains invalid value"},
		{
			name: "engagement takes no severity",
			req: func() domain.UpdateCaseRequest {
				r := engagementTransfer()
				r.Severity = transferSev(domain.CaseSeverityLow)
				return r
			}(),
			wantErr: "severity may only accompany",
		},
		{
			name: "engagement takes no issue type",
			req: func() domain.UpdateCaseRequest {
				r := engagementTransfer()
				r.IssueType = transferIssue(domain.CaseIssueTypeError)
				return r
			}(),
			wantErr: "issueType is only accepted",
		},
		{name: "case needs a severity", req: domain.UpdateCaseRequest{Type: transferStr("case"), IssueType: transferIssue(domain.CaseIssueTypeError)}, wantErr: "severity is required"},
		{name: "case needs an issue type", req: domain.UpdateCaseRequest{Type: transferStr("case"), Severity: transferSev(domain.CaseSeverityLow)}, wantErr: "issueType is required"},
		{
			name: "case takes no engagement fields",
			req: func() domain.UpdateCaseRequest {
				r := caseTransfer(domain.CaseSeverityLow)
				r.EngagementType = &et
				return r
			}(),
			wantErr: "only accepted when type is \"engagement\"",
		},
		{name: "case severity must be known", req: caseTransfer("urgent"), wantErr: "severity contains invalid value"},
		{
			name:    "service request needs a catalog",
			req:     domain.UpdateCaseRequest{Type: transferStr("service_request"), Variables: vars},
			wantErr: "catalogId and catalogItemId are required",
		},
		{
			name:    "service request needs an answer",
			req:     domain.UpdateCaseRequest{Type: transferStr("service_request"), CatalogID: &catalog, CatalogItemID: &item},
			wantErr: "variables must contain at least one entry",
		},
		{
			name:    "service request catalog ids must be uuids",
			req:     domain.UpdateCaseRequest{Type: transferStr("service_request"), CatalogID: transferStr("nope"), CatalogItemID: &item, Variables: vars},
			wantErr: "catalogId",
		},
		{
			name:    "security report analysis takes no severity",
			req:     domain.UpdateCaseRequest{Type: transferStr("security_report_analysis"), Severity: transferSev(domain.CaseSeverityLow)},
			wantErr: "severity may only accompany",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := validateCaseTypeTransfer(tc.req)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if got != tc.wantTarget {
					t.Errorf("target = %q, want %q", got, tc.wantTarget)
				}
				return
			}
			var ve *apierror.ValidationError
			if !errors.As(err, &ve) {
				t.Fatalf("want a ValidationError containing %q, got %v", tc.wantErr, err)
			}
			if !strings.Contains(ve.Msg, tc.wantErr) {
				t.Errorf("message %q does not contain %q", ve.Msg, tc.wantErr)
			}
		})
	}
}

// Without the wiring a type change is refused exactly as it was before the
// transfer existed.
func TestCaseService_UpdateCase_TypeIsRefusedUntilTheTransferIsWired(t *testing.T) {
	svc := NewCaseService(&stubCaseRepo{}, stubUserRepo{}, nil, alwaysUnrestrictedAccess{}, nil)
	_, err := svc.UpdateCase(context.Background(), engagementTransfer())
	var ve *apierror.ValidationError
	if !errors.As(err, &ve) || !strings.Contains(ve.Msg, "only supported for the ServiceNow data source") {
		t.Fatalf("want the original refusal, got %v", err)
	}
}

// A customer must not be able to re-type a case through whatever PATCH the
// customer portal's backend forwards.
func TestCaseService_UpdateCase_TypeTransferIsInternalOnly(t *testing.T) {
	repo := newTransferStubRepo(repository.CaseTypeTransferResult{PreviousType: "case"})
	svc := WithCaseTypeTransfer(NewCaseService(repo, transferUsers(), nil, restrictedAccess{}, nil), repo)

	_, err := svc.UpdateCase(context.Background(), engagementTransfer())
	var fe *apierror.ForbiddenError
	if !errors.As(err, &fe) {
		t.Fatalf("want a ForbiddenError, got %v", err)
	}
	if len(repo.plans) != 0 {
		t.Errorf("the repository was called for a caller who is not internal")
	}
}

// The transfer is recorded in the activity feed
// and the response carries what the portal reads next.
func TestCaseService_UpdateCase_Transfers(t *testing.T) {
	updatedOn := time.Date(2026, 10, 8, 12, 0, 0, 0, time.UTC)
	repo := newTransferStubRepo(repository.CaseTypeTransferResult{
		PreviousType: "case", UpdatedOn: updatedOn, State: transferState(domain.CaseStateWorkInProgress),
	})
	svc := WithCaseTypeTransfer(NewCaseService(repo, transferUsers(), nil, alwaysUnrestrictedAccess{}, nil), repo)

	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	resp, err := svc.UpdateCase(ctx, engagementTransfer())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(repo.plans) != 1 {
		t.Fatalf("want 1 transfer, got %d", len(repo.plans))
	}
	plan := repo.plans[0]
	if plan.CaseID != transferCaseID || plan.TargetType != "engagement" || plan.ActorEmail != "jane.doe@example.com" {
		t.Errorf("unexpected plan: %+v", plan)
	}
	if plan.EngagementType == nil || *plan.EngagementType != domain.EngagementTypeMigration ||
		plan.EngagementPaymentType == nil || *plan.EngagementPaymentType != domain.EngagementPaymentTypeFOC {
		t.Errorf("engagement type/payment type not handed on: %+v", plan)
	}
	if resp.Case.Type != "engagement" || resp.Case.State == nil || *resp.Case.State != domain.CaseStateWorkInProgress || !resp.Case.UpdatedOn.Equal(updatedOn) {
		t.Errorf("unexpected response: %+v", resp.Case)
	}
	if len(repo.activity) != 1 || repo.activity[0] != transferCaseID+"|type|Case|Engagement|jane.doe@example.com" {
		t.Errorf("unexpected activity entries: %v", repo.activity)
	}
}

// The service never calls the repository for a request it would reject anyway.
func TestCaseService_UpdateCase_InvalidTransferNeverReachesPostgres(t *testing.T) {
	repo := newTransferStubRepo(repository.CaseTypeTransferResult{PreviousType: "case"})
	svc := WithCaseTypeTransfer(NewCaseService(repo, transferUsers(), nil, alwaysUnrestrictedAccess{}, nil), repo)

	// A case without an issue type (a Query or an Incident alike).
	_, err := svc.UpdateCase(context.Background(), domain.UpdateCaseRequest{ID: transferCaseID, Type: transferStr("case"), Severity: transferSev(domain.CaseSeverityLow)})
	var ve *apierror.ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("want a ValidationError, got %v", err)
	}
	if len(repo.plans) != 0 {
		t.Errorf("an invalid request reached the repository: repo=%d", len(repo.plans))
	}
}

// S4 is a Query, S0-S3 an Incident, and both are a "case". Moving INTO "case"
// registers the clocks of the new severity (a Query only has the response
// clock; the policy resolver decides which), moving OUT of "case" cancels them,
// and a transfer between two other types has no clocks to touch.
func TestCaseService_UpdateCase_SLAClocksFollowTheCasesSeverity(t *testing.T) {
	tests := []struct {
		name         string
		previousType string
		req          domain.UpdateCaseRequest
		resultSev    *domain.CaseSeverity
		wantCalls    int
		wantSeverity *domain.CaseSeverity // nil = cancel only
	}{
		{name: "into a Query (S4)", previousType: "engagement", req: caseTransfer(domain.CaseSeverityLow), resultSev: transferSev(domain.CaseSeverityLow), wantCalls: 1, wantSeverity: transferSev(domain.CaseSeverityLow)},
		{name: "into an Incident (S1)", previousType: "service_request", req: caseTransfer(domain.CaseSeverityCritical), resultSev: transferSev(domain.CaseSeverityCritical), wantCalls: 1, wantSeverity: transferSev(domain.CaseSeverityCritical)},
		{name: "out of a case (Query or Incident alike)", previousType: "case", req: engagementTransfer(), wantCalls: 1, wantSeverity: nil},
		{name: "between two other types", previousType: "engagement", req: domain.UpdateCaseRequest{ID: transferCaseID, Type: transferStr("security_report_analysis")}, wantCalls: 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			repo := newTransferStubRepo(repository.CaseTypeTransferResult{PreviousType: tc.previousType, Severity: tc.resultSev, ProjectID: "proj-1"})
			sla := &fakeSLAEngineService{}
			svc := WithSLAEngine(NewCaseService(repo, transferUsers(), nil, alwaysUnrestrictedAccess{}, nil), sla)
			svc = WithCaseTypeTransfer(svc, repo)

			if _, err := svc.UpdateCase(context.Background(), tc.req); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(sla.reviseCalls) != tc.wantCalls {
				t.Fatalf("ReviseCaseClocks calls = %d, want %d (%+v)", len(sla.reviseCalls), tc.wantCalls, sla.reviseCalls)
			}
			if tc.wantCalls == 0 {
				return
			}
			got := sla.reviseCalls[0]
			if got.caseID != transferCaseID || got.projectID != "proj-1" {
				t.Errorf("unexpected call: %+v", got)
			}
			switch {
			case tc.wantSeverity == nil && got.severity != nil:
				t.Errorf("clocks should be cancelled (nil severity), got %v", *got.severity)
			case tc.wantSeverity != nil && (got.severity == nil || *got.severity != *tc.wantSeverity):
				t.Errorf("severity = %v, want %v", got.severity, *tc.wantSeverity)
			}
		})
	}
}
