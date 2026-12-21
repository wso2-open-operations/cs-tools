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
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// stubProblemRepo is a minimal repository.ProblemRepository whose
// unconfigured methods panic if called -- same convention as
// stubIncidentRepo (incident_service_test.go).
type stubProblemRepo struct {
	createProblem               func(ctx context.Context, req domain.CreateProblemRequest, createdBy string) (domain.ProblemDetail, error)
	createProblemFromServiceNow func(ctx context.Context, req domain.CreateProblemRequest, id, number, createdBy string, state *string) (domain.ProblemDetail, error)
	getProblem                  func(ctx context.Context, id string) (domain.ProblemDetail, error)
	// lastCreatePriority is what CreateProblemFromServiceNow was given.
	lastCreatePriority     string
	updateProblemFields    func(ctx context.Context, req domain.UpdateProblemRequest, actorEmail string) (time.Time, error)
	applyProblemTransition func(ctx context.Context, req domain.UpdateProblemRequest, t repository.ProblemTransition, enforceFrom bool, actorEmail string) (time.Time, error)
	linkWorkaroundProblem  func(ctx context.Context, problemID, incidentID string, groupID *string, actorEmail string) (*string, error)
}

func (s *stubProblemRepo) LinkWorkaroundProblem(ctx context.Context, problemID, incidentID string, groupID *string, actorEmail string) (*string, error) {
	if s.linkWorkaroundProblem != nil {
		return s.linkWorkaroundProblem(ctx, problemID, incidentID, groupID, actorEmail)
	}
	panic("LinkWorkaroundProblem called unexpectedly")
}

func (s *stubProblemRepo) ApplyProblemTransition(ctx context.Context, req domain.UpdateProblemRequest, t repository.ProblemTransition, enforceFrom bool, actorEmail string) (time.Time, error) {
	if s.applyProblemTransition != nil {
		return s.applyProblemTransition(ctx, req, t, enforceFrom, actorEmail)
	}
	panic("ApplyProblemTransition called unexpectedly")
}

func (s *stubProblemRepo) SearchProblems(context.Context, domain.SearchProblemsRequest, []string, []string, []string, []string) ([]domain.SearchProblemView, int, error) {
	panic("not implemented")
}
func (s *stubProblemRepo) AggregateProblems(context.Context, domain.SearchProblemsRequest, []string, []string, []string, []string, string, int) (domain.AggregateResponse, error) {
	panic("not implemented")
}
func (s *stubProblemRepo) GetProblem(ctx context.Context, id string) (domain.ProblemDetail, error) {
	if s.getProblem != nil {
		return s.getProblem(ctx, id)
	}
	panic("not implemented")
}
func (s *stubProblemRepo) CreateProblemFromServiceNow(ctx context.Context, req domain.CreateProblemRequest, id, number, createdBy string, state *string, priority string) (domain.ProblemDetail, error) {
	s.lastCreatePriority = priority
	if s.createProblemFromServiceNow != nil {
		return s.createProblemFromServiceNow(ctx, req, id, number, createdBy, state)
	}
	panic("CreateProblemFromServiceNow called unexpectedly: Postgres must stay untouched when ServiceNow never accepts the problem")
}
func (s *stubProblemRepo) CreateProblem(ctx context.Context, req domain.CreateProblemRequest, createdBy string, _ repository.ProblemPriorityFields) (domain.ProblemDetail, error) {
	if s.createProblem != nil {
		return s.createProblem(ctx, req, createdBy)
	}
	panic("CreateProblem called unexpectedly")
}
func (s *stubProblemRepo) UpdateProblemFields(ctx context.Context, req domain.UpdateProblemRequest, actorEmail string) (time.Time, error) {
	if s.updateProblemFields != nil {
		return s.updateProblemFields(ctx, req, actorEmail)
	}
	panic("not implemented")
}

func validCreateProblemRequest() domain.CreateProblemRequest {
	return domain.CreateProblemRequest{Subject: "subject"}
}

// TestProblemService_CreateProblem_MissingUserIDTokenRejected guards the
// createdBy-resolution precondition: without a caller identity there is
// nothing valid to write to work_item.created_by, so this must fail before
// the repository is called.
func TestProblemService_CreateProblem_MissingUserIDTokenRejected(t *testing.T) {
	ctx := contextWithUserIDToken("")

	repoCalled := false
	repo := &stubProblemRepo{
		createProblem: func(context.Context, domain.CreateProblemRequest, string) (domain.ProblemDetail, error) {
			repoCalled = true
			return domain.ProblemDetail{}, nil
		},
	}
	svc := NewProblemService(repo)

	_, err := svc.CreateProblem(ctx, validCreateProblemRequest())
	if _, ok := err.(*apierror.UnauthorizedError); !ok {
		t.Fatalf("expected *apierror.UnauthorizedError, got %T: %v", err, err)
	}
	if repoCalled {
		t.Error("the repository must not be called when the caller's identity cannot be resolved")
	}
}

// TestProblemService_UpdateProblem_AtLeastOneFieldRequired guards the
// "nothing to do" rejection: a request setting none of the 5 supported
// fields (and neither of the 2 rejected ones) must fail validation rather
// than silently no-op a write.
func TestProblemService_UpdateProblem_AtLeastOneFieldRequired(t *testing.T) {
	svc := NewProblemService(&stubProblemRepo{})

	_, err := svc.UpdateProblem(context.Background(), domain.UpdateProblemRequest{ID: testDeploymentUUID})
	var ve *apierror.ValidationError
	if !asValidationError(err, &ve) {
		t.Fatalf("expected *apierror.ValidationError, got %T: %v", err, err)
	}
}

// TestProblemService_UpdateProblem_WritesOnlyNonNilFields covers the
// dynamic-SET partial-update contract: only the fields actually set on the
// request must reach ProblemRepository.UpdateProblemFields.
func TestProblemService_UpdateProblem_WritesOnlyNonNilFields(t *testing.T) {
	var gotUpdateReq domain.UpdateProblemRequest
	var gotActorEmail string
	updatedOn := time.Date(2026, 9, 26, 12, 0, 0, 0, time.UTC)
	repo := &stubProblemRepo{
		updateProblemFields: func(_ context.Context, req domain.UpdateProblemRequest, actorEmail string) (time.Time, error) {
			gotUpdateReq = req
			gotActorEmail = actorEmail
			return updatedOn, nil
		},
		getProblem: func(_ context.Context, id string) (domain.ProblemDetail, error) {
			return domain.ProblemDetail{ID: &id}, nil
		},
	}

	svc := NewProblemService(repo)

	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	fixNotes := "applied patch"
	resp, err := svc.UpdateProblem(ctx, domain.UpdateProblemRequest{ID: testDeploymentUUID, FixNotes: &fixNotes})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Problem.ID == nil || *resp.Problem.ID != testDeploymentUUID {
		t.Errorf("response problem ID = %v, want %q", resp.Problem.ID, testDeploymentUUID)
	}
	if resp.Problem.UpdatedBy == nil || *resp.Problem.UpdatedBy != "jane.doe@example.com" {
		t.Errorf("response UpdatedBy = %v, want %q", resp.Problem.UpdatedBy, "jane.doe@example.com")
	}

	if gotUpdateReq.ID != testDeploymentUUID || gotUpdateReq.FixNotes == nil || *gotUpdateReq.FixNotes != fixNotes {
		t.Errorf("UpdateProblemFields got %+v, want ID=%q FixNotes=%q", gotUpdateReq, testDeploymentUUID, fixNotes)
	}
	if gotUpdateReq.CauseNotes != nil || gotUpdateReq.Workaround != nil || gotUpdateReq.TargetResolutionDate != nil || gotUpdateReq.AssignedToID != nil {
		t.Errorf("UpdateProblemFields got extra fields set: %+v, want only FixNotes", gotUpdateReq)
	}
	if gotActorEmail != "jane.doe@example.com" {
		t.Errorf("UpdateProblemFields actorEmail = %q, want %q", gotActorEmail, "jane.doe@example.com")
	}
}

// TestProblemService_UpdateProblem_InvalidTargetResolutionDateRejected
// guards the RFC3339 validation on TargetResolutionDate: a malformed value
// must be rejected before any repository write is attempted.
func TestProblemService_UpdateProblem_InvalidTargetResolutionDateRejected(t *testing.T) {
	svc := NewProblemService(&stubProblemRepo{})

	bad := "not-a-date"
	_, err := svc.UpdateProblem(contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com")), domain.UpdateProblemRequest{ID: testDeploymentUUID, TargetResolutionDate: &bad})
	var ve *apierror.ValidationError
	if !asValidationError(err, &ve) {
		t.Fatalf("expected *apierror.ValidationError, got %T: %v", err, err)
	}
}

// TestProblemService_CreateProblem_RejectsValuesPostgresCannotStore proves
// values the Postgres insert cannot store are rejected before the repository
// is called.
func TestProblemService_CreateProblem_RejectsValuesPostgresCannotStore(t *testing.T) {
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	bad := "bogus"
	cases := map[string]func(*domain.CreateProblemRequest){
		"subject over 512 characters": func(r *domain.CreateProblemRequest) { r.Subject = strings.Repeat("a", 513) },
		"unknown category":            func(r *domain.CreateProblemRequest) { r.Category = &bad },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			repo := &stubProblemRepo{
				createProblem: func(context.Context, domain.CreateProblemRequest, string) (domain.ProblemDetail, error) {
					t.Fatal("the repository must not be called")
					return domain.ProblemDetail{}, nil
				},
			}
			svc := NewProblemService(repo)
			req := validCreateProblemRequest()
			mutate(&req)
			_, err := svc.CreateProblem(ctx, req)
			var ve *apierror.ValidationError
			if !asValidationError(err, &ve) {
				t.Fatalf("expected ValidationError, got %T: %v", err, err)
			}
		})
	}
}
