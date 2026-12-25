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
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

var (
	srsInternalScope = AccessScope{Unrestricted: true, HasInternalAccess: true}
	srsExternalScope = AccessScope{ProjectIDs: []string{testProjectUUID}, ViewerEmail: "jane.doe@example.com"}
	srsPortalScope   = AccessScope{Unrestricted: true, HasInternalAccess: true, ViaCustomerPortal: true}
)

func srUnitCreateRequest(sev domain.CaseSeverity) domain.CreateCaseRequest {
	return domain.CreateCaseRequest{
		Type: "service_request", CreatedBy: "00000000-0000-0000-0000-000000000001", ProjectID: testProjectUUID,
		DeploymentID: testDeploymentUUID, DeployedProductID: testDeployedProdID,
		Subject: "s", Description: "d", Severity: sev,
		CatalogID: testDeploymentUUID, CatalogItemID: testDeploymentUUID,
		Variables: []domain.Variable{{ID: testDeploymentUUID, Value: "v"}},
	}
}

// severityReachingRepo creates a service request through caseService with a
// stub repository and returns the severity the repository was asked to store.
func severityReachingRepo(t *testing.T, scope AccessScope, defaultLabel string, in domain.CaseSeverity) (domain.CaseSeverity, error) {
	t.Helper()
	var got domain.CaseSeverity
	repo := &stubCaseRepo{createCase: func(_ context.Context, req domain.CreateCaseRequest) (domain.Case, error) {
		got = req.Severity
		return domain.Case{ID: "id"}, nil
	}}
	svc := WithServiceRequestDefaultSeverity(NewCaseService(repo, stubUserRepo{}, nil, stubAccessServiceWithScope{scope}, nil), defaultLabel)
	_, err := svc.CreateCase(context.Background(), srUnitCreateRequest(in))
	return got, err
}

func TestCaseService_CreateServiceRequest_Severity(t *testing.T) {
	tests := []struct {
		name  string
		scope AccessScope
		label string
		in    domain.CaseSeverity
		want  domain.CaseSeverity
	}{
		{"internal explicit", srsInternalScope, "", domain.CaseSeverityHigh, domain.CaseSeverityHigh},
		{"internal none, no config: S4", srsInternalScope, "", "", domain.CaseSeverityLow},
		{"internal none, configured S1", srsInternalScope, "S1", "", domain.CaseSeverityCritical},
		{"internal explicit beats the config", srsInternalScope, "S1", domain.CaseSeverityMedium, domain.CaseSeverityMedium},
		{"external explicit is dropped for the default", srsExternalScope, "S2", domain.CaseSeverityCritical, domain.CaseSeverityHigh},
		{"external catastrophic is dropped, not refused", srsExternalScope, "", domain.CaseSeverityCatastrophic, domain.CaseSeverityLow},
		{"staff through the customer portal is external for this", srsPortalScope, "", domain.CaseSeverityCritical, domain.CaseSeverityLow},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := severityReachingRepo(t, tt.scope, tt.label, tt.in)
			if err != nil {
				t.Fatalf("CreateCase: %v", err)
			}
			if got != tt.want {
				t.Errorf("severity stored = %q, want %q", got, tt.want)
			}
		})
	}
	t.Run("internal S0 is refused before the repository is reached", func(t *testing.T) {
		_, err := severityReachingRepo(t, srsInternalScope, "", domain.CaseSeverityCatastrophic)
		var ve *apierror.ValidationError
		if !errors.As(err, &ve) {
			t.Fatalf("err = %v, want a ValidationError", err)
		}
	})
	t.Run("a case keeps its own required severity rules", func(t *testing.T) {
		req := srUnitCreateRequest(domain.CaseSeverityCatastrophic)
		req.Type, req.IssueType = "case", domain.CaseIssueTypeError
		var got domain.CaseSeverity
		repo := &stubCaseRepo{createCase: func(_ context.Context, r domain.CreateCaseRequest) (domain.Case, error) {
			got = r.Severity
			return domain.Case{ID: "id"}, nil
		}}
		svc := NewCaseService(repo, stubUserRepo{}, nil, stubAccessServiceWithScope{srsInternalScope}, nil)
		if _, err := svc.CreateCase(context.Background(), req); err != nil || got != domain.CaseSeverityCatastrophic {
			t.Fatalf("case create: severity = %q, err = %v; a case may be catastrophic", got, err)
		}
	})
}

func TestWithServiceRequestDefaultSeverity_UnknownLabelFallsBackToS4(t *testing.T) {
	got, err := severityReachingRepo(t, srsInternalScope, "S9", "")
	if err != nil || got != domain.CaseSeverityLow {
		t.Fatalf("severity = %q, err = %v, want low", got, err)
	}
}
