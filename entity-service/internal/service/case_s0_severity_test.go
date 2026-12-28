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

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// s0ProjectRepo answers GetProjectByID with a fixed project type and records
// which project was asked about.
type s0ProjectRepo struct {
	fakeReferenceDataRepo
	found    bool
	accepted []string
	asked    []string
}

func (r *s0ProjectRepo) GetProjectByID(_ context.Context, id string) (bool, *repository.ProjectTypeRow, error) {
	r.asked = append(r.asked, id)
	if !r.found {
		return false, nil, nil
	}
	return true, &repository.ProjectTypeRow{AcceptedSeverityValues: r.accepted}, nil
}

var (
	managedCloudSeverities = []string{"S1", "S2", "S3", "S4", "S0"}
	subscriptionSeverities = []string{"S1", "S2", "S3", "S4"}
	errReachedRepository   = errors.New("reached the repository")
)

const s0ProjectID = "7a7a7a7a-0000-4000-8000-000000000001"

func wantS0Refused(t *testing.T, err error) {
	t.Helper()
	var ve *apierror.ValidationError
	if !errors.As(err, &ve) || !strings.Contains(ve.Msg, "not accepted for this project's type") {
		t.Fatalf("err = %v, want the S0 ValidationError", err)
	}
}

func s0CaseView(sev domain.CaseSeverity, projectID string) domain.CaseView {
	cv := domain.CaseView{ID: transferCaseID, Type: transferStr("case"), Severity: &sev}
	if projectID != "" {
		cv.ProjectDetails = &domain.EntityRef{ID: projectID}
	}
	return cv
}

func TestCaseService_CreateCase_S0(t *testing.T) {
	tests := []struct {
		name     string
		found    bool
		accepted []string
		refused  bool
	}{
		{name: "managed cloud project accepts S0", found: true, accepted: managedCloudSeverities},
		{name: "subscription project refuses S0", found: true, accepted: subscriptionSeverities, refused: true},
		{name: "project not found refuses S0", refused: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ref := &s0ProjectRepo{found: tt.found, accepted: tt.accepted}
			repo := &stubCaseRepo{createCase: func(context.Context, domain.CreateCaseRequest) (domain.Case, error) {
				return domain.Case{}, errReachedRepository
			}}
			svc := WithProductCategoryEnforcement(NewCaseService(repo, stubUserRepo{}, nil, alwaysUnrestrictedAccess{}, nil), ref, &stubDeployedProductRepo{
				getDeployedProductCategory: func(context.Context, string) (*string, error) { return nil, nil },
			})
			req := validCreateCaseRequest()
			req.CreatedBy = "system"
			req.Severity = domain.CaseSeverityCatastrophic
			_, err := svc.CreateCase(context.Background(), req)
			if tt.refused {
				wantS0Refused(t, err)
				return
			}
			if !errors.Is(err, errReachedRepository) {
				t.Fatalf("err = %v, want the create to reach the repository", err)
			}
		})
	}
}

// A create below S0 never looks the project type up for this rule.
func TestCaseService_CreateCase_NonS0SkipsS0Check(t *testing.T) {
	ref := &s0ProjectRepo{found: true, accepted: subscriptionSeverities}
	repo := &stubCaseRepo{createCase: func(context.Context, domain.CreateCaseRequest) (domain.Case, error) {
		return domain.Case{}, errReachedRepository
	}}
	svc := WithProductCategoryEnforcement(NewCaseService(repo, stubUserRepo{}, nil, alwaysUnrestrictedAccess{}, nil), ref, &stubDeployedProductRepo{
		getDeployedProductCategory: func(context.Context, string) (*string, error) { return nil, nil },
	})
	req := validCreateCaseRequest()
	req.CreatedBy = "system"
	if _, err := svc.CreateCase(context.Background(), req); !errors.Is(err, errReachedRepository) {
		t.Fatalf("err = %v, want the create to reach the repository", err)
	}
}

func TestCaseService_UpdateCase_S0Severity(t *testing.T) {
	tests := []struct {
		name      string
		current   domain.CaseSeverity
		projectID string
		accepted  []string
		refused   bool
		wantAsked bool
	}{
		{name: "raise to S0 on a subscription project", current: domain.CaseSeverityHigh, projectID: s0ProjectID, accepted: subscriptionSeverities, refused: true, wantAsked: true},
		{name: "raise to S0 on a managed cloud project", current: domain.CaseSeverityHigh, projectID: s0ProjectID, accepted: managedCloudSeverities, wantAsked: true},
		{name: "raise to S0 on a case with no project", current: domain.CaseSeverityHigh, refused: true},
		{name: "already S0 on a subscription project is still checked", current: domain.CaseSeverityCatastrophic, projectID: s0ProjectID, accepted: subscriptionSeverities, refused: true, wantAsked: true},
		{name: "already S0 on a managed cloud project is sent again", current: domain.CaseSeverityCatastrophic, projectID: s0ProjectID, accepted: managedCloudSeverities, wantAsked: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ref := &s0ProjectRepo{found: true, accepted: tt.accepted}
			repo := &stubCaseRepo{
				getCaseByID: func(context.Context, string, repository.SearchScope) (domain.CaseView, error) {
					return s0CaseView(tt.current, tt.projectID), nil
				},
				updateCase: func(context.Context, domain.UpdateCaseRequest) (domain.Case, *domain.CaseSeverity, error) {
					return domain.Case{}, nil, errReachedRepository
				},
			}
			svc := WithProductCategoryEnforcement(NewCaseService(repo, stubUserRepo{}, nil, alwaysUnrestrictedAccess{}, nil), ref, &stubDeployedProductRepo{})
			_, err := svc.UpdateCase(context.Background(), domain.UpdateCaseRequest{ID: transferCaseID, Severity: transferSev(domain.CaseSeverityCatastrophic)})
			if tt.refused {
				wantS0Refused(t, err)
			} else if !errors.Is(err, errReachedRepository) {
				t.Fatalf("err = %v, want the update to reach the repository", err)
			}
			if asked := len(ref.asked) > 0; asked != tt.wantAsked {
				t.Errorf("project type looked up = %v, want %v", asked, tt.wantAsked)
			}
		})
	}
}

func TestCaseService_TransferToCase_S0(t *testing.T) {
	tests := []struct {
		name     string
		accepted []string
		refused  bool
	}{
		{name: "subscription project refuses S0", accepted: subscriptionSeverities, refused: true},
		{name: "managed cloud project accepts S0", accepted: managedCloudSeverities},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newTransferStubRepo(repository.CaseTypeTransferResult{PreviousType: "service_request"})
			repo.err = errReachedRepository
			repo.stubCaseRepo.getCaseByID = func(context.Context, string, repository.SearchScope) (domain.CaseView, error) {
				cv := s0CaseView(domain.CaseSeverityHigh, s0ProjectID)
				cv.Type = transferStr("service_request")
				return cv, nil
			}
			ref := &s0ProjectRepo{found: true, accepted: tt.accepted}
			svc := WithCaseTypeTransfer(WithProductCategoryEnforcement(NewCaseService(repo, transferUsers(), nil, alwaysUnrestrictedAccess{}, nil), ref, &stubDeployedProductRepo{}), repo)
			_, err := svc.UpdateCase(context.Background(), caseTransfer(domain.CaseSeverityCatastrophic))
			if tt.refused {
				wantS0Refused(t, err)
				if len(repo.plans) != 0 {
					t.Errorf("transfer ran %d times, want 0", len(repo.plans))
				}
				return
			}
			if !errors.Is(err, errReachedRepository) {
				t.Fatalf("err = %v, want the transfer to reach the repository", err)
			}
		})
	}
}

// A transfer below S0 never reads the case or its project for this rule.
func TestCaseService_TransferToCase_NonS0SkipsS0Check(t *testing.T) {
	repo := newTransferStubRepo(repository.CaseTypeTransferResult{PreviousType: "service_request"})
	repo.err = errReachedRepository
	ref := &s0ProjectRepo{found: true, accepted: subscriptionSeverities}
	svc := WithCaseTypeTransfer(WithProductCategoryEnforcement(NewCaseService(repo, transferUsers(), nil, alwaysUnrestrictedAccess{}, nil), ref, &stubDeployedProductRepo{}), repo)
	if _, err := svc.UpdateCase(context.Background(), caseTransfer(domain.CaseSeverityHigh)); !errors.Is(err, errReachedRepository) {
		t.Fatalf("err = %v, want the transfer to reach the repository", err)
	}
	if len(ref.asked) != 0 {
		t.Errorf("project type looked up %d times, want 0", len(ref.asked))
	}
}
