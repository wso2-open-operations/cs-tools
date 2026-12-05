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
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/auth"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// stubChangeRequestRepo is a minimal repository.ChangeRequestRepository
// whose unconfigured methods panic if called -- same convention as
// stubIncidentRepo (incident_service_test.go).
type stubChangeRequestRepo struct {
	createChangeRequest               func(ctx context.Context, req domain.CreateChangeRequestRequest, createdBy string) (domain.CreateChangeRequestResponse, error)
	createChangeRequestFromServiceNow func(ctx context.Context, req domain.CreateChangeRequestRequest, id, number, createdBy string) (domain.CreateChangeRequestResponse, error)
	patchChangeRequest                func(ctx context.Context, id string, req domain.PatchChangeRequestRequest, email string) (domain.ChangeRequest, error)
	getChangeRequestByID              func(ctx context.Context, id string) (domain.ChangeRequest, error)
	getChangeRequestApprovals         func(ctx context.Context, id string) (domain.ChangeRequestApprovals, error)
	decideChangeRequestApproval       func(ctx context.Context, id, approverUserID, decision, actorEmail string) (string, error)
	validateChangeRequestLinks        func(ctx context.Context, sel domain.ChangeRequestLinkSelection) (domain.ChangeRequestLinkSet, error)
	getChangeRequestLinkOptions       func(ctx context.Context, req domain.ChangeRequestLinkOptionsRequest) (domain.ChangeRequestLinkOptionsResponse, error)
}

// ValidateChangeRequestLinks defaults to accepting everything: most tests do
// not exercise the customer-scope fields.
func (s *stubChangeRequestRepo) ValidateChangeRequestLinks(ctx context.Context, sel domain.ChangeRequestLinkSelection) (domain.ChangeRequestLinkSet, error) {
	if s.validateChangeRequestLinks != nil {
		return s.validateChangeRequestLinks(ctx, sel)
	}
	return domain.ChangeRequestLinkSet{}, nil
}

func (s *stubChangeRequestRepo) GetChangeRequestLinkOptions(ctx context.Context, req domain.ChangeRequestLinkOptionsRequest) (domain.ChangeRequestLinkOptionsResponse, error) {
	if s.getChangeRequestLinkOptions != nil {
		return s.getChangeRequestLinkOptions(ctx, req)
	}
	panic("not implemented")
}

func (s *stubChangeRequestRepo) GetChangeRequestApprovals(ctx context.Context, id string) (domain.ChangeRequestApprovals, error) {
	if s.getChangeRequestApprovals != nil {
		return s.getChangeRequestApprovals(ctx, id)
	}
	panic("not implemented")
}

func (s *stubChangeRequestRepo) DecideChangeRequestApproval(ctx context.Context, id, approverUserID, decision, actorEmail string) (string, error) {
	if s.decideChangeRequestApproval != nil {
		return s.decideChangeRequestApproval(ctx, id, approverUserID, decision, actorEmail)
	}
	panic("not implemented")
}

func (s *stubChangeRequestRepo) SearchChangeRequests(context.Context, domain.SearchChangeRequestsRequest, *time.Time, *time.Time, *string, []string) ([]domain.SearchChangeRequestView, int, error) {
	panic("not implemented")
}
func (s *stubChangeRequestRepo) AggregateChangeRequests(context.Context, domain.AggregateChangeRequestsRequest, string, int, *time.Time, *time.Time, *string) (domain.AggregateResponse, error) {
	panic("not implemented")
}
func (s *stubChangeRequestRepo) GetChangeRequestByID(ctx context.Context, id string) (domain.ChangeRequest, error) {
	if s.getChangeRequestByID != nil {
		return s.getChangeRequestByID(ctx, id)
	}
	panic("not implemented")
}
func (s *stubChangeRequestRepo) PatchChangeRequest(ctx context.Context, id string, req domain.PatchChangeRequestRequest, email string) (domain.ChangeRequest, error) {
	if s.patchChangeRequest != nil {
		return s.patchChangeRequest(ctx, id, req, email)
	}
	panic("not implemented")
}
func (s *stubChangeRequestRepo) CreateChangeRequestFromServiceNow(ctx context.Context, req domain.CreateChangeRequestRequest, id, number, createdBy string) (domain.CreateChangeRequestResponse, error) {
	if s.createChangeRequestFromServiceNow != nil {
		return s.createChangeRequestFromServiceNow(ctx, req, id, number, createdBy)
	}
	panic("CreateChangeRequestFromServiceNow called unexpectedly: Postgres must stay untouched when ServiceNow never accepts the change request")
}

func (s *stubChangeRequestRepo) CreateChangeRequest(ctx context.Context, req domain.CreateChangeRequestRequest, createdBy string) (domain.CreateChangeRequestResponse, error) {
	if s.createChangeRequest != nil {
		return s.createChangeRequest(ctx, req, createdBy)
	}
	panic("CreateChangeRequest called unexpectedly")
}

func validCreateChangeRequestRequest() domain.CreateChangeRequestRequest {
	normal := domain.ChangeRequestTypeNormal
	return domain.CreateChangeRequestRequest{Subject: "subject", Type: &normal}
}

// TestChangeRequestService_CreateChangeRequest_RequiresType: a change request
// must be created as standard, normal or emergency -- the type decides its
// whole approval flow. A missing or other type is refused before Postgres is
// touched.
func TestChangeRequestService_CreateChangeRequest_RequiresType(t *testing.T) {
	azure := domain.ChangeRequestTypeAzure
	empty := domain.ChangeRequestType("")
	cases := map[string]*domain.ChangeRequestType{"missing": nil, "empty": &empty, "azure": &azure}
	for name, typ := range cases {
		t.Run("postgres/"+name, func(t *testing.T) {
			svc := NewChangeRequestService(&stubChangeRequestRepo{}, stubUserRepo{})
			_, err := svc.CreateChangeRequest(contextWithUserIDToken(fakeJWTWithEmail(t, "a@example.com")), domain.CreateChangeRequestRequest{Subject: "subject", Type: typ})
			var ve *apierror.ValidationError
			if !asValidationError(err, &ve) {
				t.Fatalf("expected *apierror.ValidationError, got %T: %v", err, err)
			}
		})
	}
	for _, ok := range domain.ChangeRequestCreatableTypes {
		ok := ok
		t.Run("accepts/"+string(ok), func(t *testing.T) {
			repo := &stubChangeRequestRepo{createChangeRequest: func(_ context.Context, req domain.CreateChangeRequestRequest, _ string) (domain.CreateChangeRequestResponse, error) {
				return domain.CreateChangeRequestResponse{Message: "ok"}, nil
			}}
			svc := NewChangeRequestService(repo, stubUserRepo{})
			if _, err := svc.CreateChangeRequest(contextWithUserIDToken(fakeJWTWithEmail(t, "a@example.com")), domain.CreateChangeRequestRequest{Subject: "subject", Type: &ok}); err != nil {
				t.Fatalf("type %s: %v", ok, err)
			}
		})
	}
}

// TestChangeRequestService_GetChangeRequestApprovals_ValidatesID covers the
// service-layer UUID guard that runs before the repo is ever touched --
// same convention as GetChangeRequest's own id validation.
func TestChangeRequestService_GetChangeRequestApprovals_ValidatesID(t *testing.T) {
	repo := &stubChangeRequestRepo{}
	svc := NewChangeRequestService(repo, stubUserRepo{})

	_, err := svc.GetChangeRequestApprovals(context.Background(), "not-a-uuid")
	var ve *apierror.ValidationError
	if !asValidationError(err, &ve) {
		t.Fatalf("expected *apierror.ValidationError for an invalid id, got %T: %v", err, err)
	}
}

// TestChangeRequestService_GetChangeRequestApprovals_ReadsFromTheRepository
// checks the read goes through s.repo with the validated id.
func TestChangeRequestService_GetChangeRequestApprovals_ReadsFromTheRepository(t *testing.T) {
	want := domain.ChangeRequestApprovals{Approvals: []domain.ChangeRequestApproval{{Stage: "Assess"}}}
	repo := &stubChangeRequestRepo{
		getChangeRequestApprovals: func(_ context.Context, id string) (domain.ChangeRequestApprovals, error) {
			if id != testUUID {
				t.Errorf("repo got id %q, want %q", id, testUUID)
			}
			return want, nil
		},
	}
	svc := NewChangeRequestService(repo, stubUserRepo{})

	got, err := svc.GetChangeRequestApprovals(context.Background(), testUUID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got.Approvals) != 1 || got.Approvals[0].Stage != "Assess" {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

// TestChangeRequestService_DecideChangeRequestApproval_RejectsInvalidDecision
// covers validation against the shared changeRequestApprovalDecisions map
// (sn_change_request_service.go) -- rejected before the id is even
// validated against the repo/currentUser, same "cheapest check first"
// ordering PatchChangeRequest already uses.
func TestChangeRequestService_DecideChangeRequestApproval_RejectsInvalidDecision(t *testing.T) {
	repo := &stubChangeRequestRepo{}
	svc := NewChangeRequestService(repo, stubUserRepo{})

	_, err := svc.DecideChangeRequestApproval(context.Background(), testUUID, "maybe")
	var ve *apierror.ValidationError
	if !asValidationError(err, &ve) {
		t.Fatalf("expected *apierror.ValidationError for decision=%q, got %T: %v", "maybe", err, err)
	}
}

// TestChangeRequestService_DecideChangeRequestApproval_RequiresUserIDToken
// covers currentUser's own UnauthorizedError path: with no x-user-id-token
// in context, the repo must never be reached.
func TestChangeRequestService_DecideChangeRequestApproval_RequiresUserIDToken(t *testing.T) {
	repo := &stubChangeRequestRepo{}
	svc := NewChangeRequestService(repo, stubUserRepo{})

	_, err := svc.DecideChangeRequestApproval(context.Background(), testUUID, "approved")
	var ue *apierror.UnauthorizedError
	if !errors.As(err, &ue) {
		t.Fatalf("expected *apierror.UnauthorizedError with no x-user-id-token, got %T: %v", err, err)
	}
}

// TestChangeRequestService_DecideChangeRequestApproval_RecordsTheDecision
// covers the success path: the repo write happens and the response comes back.
func TestChangeRequestService_DecideChangeRequestApproval_RecordsTheDecision(t *testing.T) {
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	repo := &stubChangeRequestRepo{
		decideChangeRequestApproval: func(_ context.Context, id, approverUserID, decision, actorEmail string) (string, error) {
			if approverUserID != testUUID {
				t.Errorf("repo got approverUserID %q, want %q", approverUserID, testUUID)
			}
			if actorEmail != "jane.doe@example.com" {
				t.Errorf("repo got actorEmail %q, want %q", actorEmail, "jane.doe@example.com")
			}
			if decision != "approved" {
				t.Errorf("repo got decision %q, want %q", decision, "approved")
			}
			return "approval-record-id", nil
		},
	}
	svc := NewChangeRequestService(repo, stubUserRepo{
		getUserByEmail: func(context.Context, string) (domain.User, error) {
			return domain.User{ID: testUUID, Email: "jane.doe@example.com"}, nil
		},
	})

	resp, err := svc.DecideChangeRequestApproval(ctx, testUUID, "approved")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.ID != "approval-record-id" || resp.State != "approved" {
		t.Errorf("got %+v, want ID=approval-record-id State=approved", resp)
	}
}

// TestChangeRequestService_DecideChangeRequestApproval_NonMemberRefusalPropagates:
// a caller outside the customer group of a change waiting on its customer
// stage gets the repository's readable ForbiddenError unchanged.
func TestChangeRequestService_DecideChangeRequestApproval_NonMemberRefusalPropagates(t *testing.T) {
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "outsider@example.com"))
	const msg = `only members of the customer group "Artemis Customers" can approve or reject the customer's approval of this change request`
	repo := &stubChangeRequestRepo{
		decideChangeRequestApproval: func(context.Context, string, string, string, string) (string, error) {
			return "", &apierror.ForbiddenError{Msg: msg}
		},
	}
	svc := NewChangeRequestService(repo, stubUserRepo{
		getUserByEmail: func(context.Context, string) (domain.User, error) {
			return domain.User{ID: testUUID, Email: "outsider@example.com"}, nil
		},
	})

	_, err := svc.DecideChangeRequestApproval(ctx, testUUID, "approved")
	var fe *apierror.ForbiddenError
	if !errors.As(err, &fe) || fe.Msg != msg {
		t.Fatalf("err = %v, want the repository's ForbiddenError %q", err, msg)
	}
}

// TestChangeRequestService_DecideChangeRequestApproval_ExternalUserRefusalPropagates:
// a customer holding a row on an internal stage (approver pools are
// INTERNAL-only) gets the repository's readable ForbiddenError unchanged -- the
// service adds no mapping of its own, so the 403 and its reason reach the
// caller.
func TestChangeRequestService_DecideChangeRequestApproval_ExternalUserRefusalPropagates(t *testing.T) {
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "dave.mendis@example.com"))
	const msg = "only active internal (WSO2) users can approve or reject the Peer Approval stage of a change request; external/customer users cannot"
	repo := &stubChangeRequestRepo{
		decideChangeRequestApproval: func(_ context.Context, _, approverUserID, _, actorEmail string) (string, error) {
			if approverUserID != testUUID || actorEmail != "dave.mendis@example.com" {
				t.Errorf("repo got approver %q / actor %q, want the caller", approverUserID, actorEmail)
			}
			return "", &apierror.ForbiddenError{Msg: msg}
		},
	}
	svc := NewChangeRequestService(repo, stubUserRepo{
		getUserByEmail: func(context.Context, string) (domain.User, error) {
			return domain.User{ID: testUUID, Email: "dave.mendis@example.com"}, nil
		},
	})

	for _, decision := range []string{"approved", "rejected"} {
		_, err := svc.DecideChangeRequestApproval(ctx, testUUID, decision)
		var fe *apierror.ForbiddenError
		if !errors.As(err, &fe) || fe.Msg != msg {
			t.Fatalf("%s: err = %v, want the repository's ForbiddenError %q", decision, err, msg)
		}
	}
}

// TestChangeRequestService_DecideChangeRequestApproval_RepoNotFoundPropagates
// covers the "no pending approval for this caller" case: the repo's
// NotFoundError (no approval_stage_approver row matched work_item_id +
// approver_user_id + state='REQUESTED') must propagate as-is.
func TestChangeRequestService_DecideChangeRequestApproval_RepoNotFoundPropagates(t *testing.T) {
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))

	repo := &stubChangeRequestRepo{
		decideChangeRequestApproval: func(context.Context, string, string, string, string) (string, error) {
			return "", &apierror.NotFoundError{Msg: "no pending approval found for this change request and caller"}
		},
	}
	svc := NewChangeRequestService(repo, stubUserRepo{
		getUserByEmail: func(context.Context, string) (domain.User, error) {
			return domain.User{ID: testUUID, Email: "jane.doe@example.com"}, nil
		},
	})

	_, err := svc.DecideChangeRequestApproval(ctx, testUUID, "approved")
	var nfe *apierror.NotFoundError
	if !errors.As(err, &nfe) {
		t.Fatalf("expected *apierror.NotFoundError, got %T: %v", err, err)
	}
}

// TestChangeRequestService_PatchChangeRequest_AcceptsFieldParityFieldsAlone
// proves a request carrying only one of the field-parity fields (previously
// rejected with "at least one field must be provided") reaches the
// repository, and that durationInput, the one field with no Postgres backing,
// is rejected rather than silently dropped.
func TestChangeRequestService_PatchChangeRequest_AcceptsFieldParityFieldsAlone(t *testing.T) {
	text := "2 hours"
	ptr := &text
	var got domain.PatchChangeRequestRequest
	repo := &stubChangeRequestRepo{
		patchChangeRequest: func(_ context.Context, id string, req domain.PatchChangeRequestRequest, _ string) (domain.ChangeRequest, error) {
			got = req
			return domain.ChangeRequest{SearchChangeRequestView: domain.SearchChangeRequestView{ID: id}}, nil
		},
	}
	svc := NewChangeRequestService(repo, stubUserRepo{})
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))

	if _, err := svc.PatchChangeRequest(ctx, testUUID, domain.PatchChangeRequestRequest{RollbackDurationText: &ptr}); err != nil {
		t.Fatalf("rollbackDurationText alone: unexpected error: %v", err)
	}
	if got.RollbackDurationText == nil {
		t.Fatal("repository never saw RollbackDurationText")
	}

	// durationInput is the one field with no Postgres backing left.
	d := 60
	dd := &d
	_, err := svc.PatchChangeRequest(ctx, testUUID, domain.PatchChangeRequestRequest{DurationInput: &dd})
	var ve *apierror.ValidationError
	if !asValidationError(err, &ve) {
		t.Fatalf("durationInput: expected ValidationError, got %T: %v", err, err)
	}
}

// TestChangeRequestService_PatchChangeRequest_CustomerGateFlagsAlone: the
// creation form's two checkboxes (customerApprovalRequired /
// customerReviewRequired) are a patch on their own -- not rejected as "at least
// one field must be provided" -- and reach the repository unchanged.
func TestChangeRequestService_PatchChangeRequest_CustomerGateFlagsAlone(t *testing.T) {
	yes, no := true, false
	for name, req := range map[string]domain.PatchChangeRequestRequest{
		"customerApprovalRequired": {CustomerApprovalRequired: &yes},
		"customerReviewRequired":   {CustomerReviewRequired: &no},
		"both":                     {CustomerApprovalRequired: &no, CustomerReviewRequired: &yes},
	} {
		t.Run(name, func(t *testing.T) {
			var got domain.PatchChangeRequestRequest
			repo := &stubChangeRequestRepo{
				patchChangeRequest: func(_ context.Context, id string, r domain.PatchChangeRequestRequest, _ string) (domain.ChangeRequest, error) {
					got = r
					return domain.ChangeRequest{SearchChangeRequestView: domain.SearchChangeRequestView{ID: id}}, nil
				},
			}
			svc := NewChangeRequestService(repo, stubUserRepo{})
			ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
			if _, err := svc.PatchChangeRequest(ctx, testUUID, req); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.CustomerApprovalRequired != req.CustomerApprovalRequired || got.CustomerReviewRequired != req.CustomerReviewRequired {
				t.Fatalf("repository saw %+v/%+v, want the request's own flags", got.CustomerApprovalRequired, got.CustomerReviewRequired)
			}
		})
	}
}

// TestChangeRequestService_CreateChangeRequest_EmergencyWithACustomerBoxIsRefusedBeforeAnyWrite:
// an Emergency change takes no customer step, so a create that ticks either box is a 400 --
// before the repository is called. The same create with the boxes off, and a Normal
// change with them on, go through.
func TestChangeRequestService_CreateChangeRequest_EmergencyWithACustomerBoxIsRefusedBeforeAnyWrite(t *testing.T) {
	yes, no := true, false
	emergency := domain.ChangeRequestTypeEmergency
	build := func(approval, review *bool) domain.CreateChangeRequestRequest {
		req := validCreateChangeRequestRequest()
		req.Type = &emergency
		req.CustomerApprovalRequired, req.CustomerReviewRequired = approval, review
		return req
	}
	ok := func() domain.CreateChangeRequestResponse {
		resp := domain.CreateChangeRequestResponse{Message: "ok"}
		resp.ChangeRequest.ID = testUUID
		return resp
	}
	const reason = "Emergency changes proceed without customer consent, so customer approval and customer review cannot be required"
	for name, boxes := range map[string][2]*bool{"approval": {&yes, nil}, "review": {nil, &yes}, "both": {&yes, &yes}} {
		boxes := boxes
		t.Run("plain/"+name, func(t *testing.T) {
			repo := &stubChangeRequestRepo{
				createChangeRequest: func(context.Context, domain.CreateChangeRequestRequest, string) (domain.CreateChangeRequestResponse, error) {
					t.Fatal("the repository must not be called for an Emergency change with a customer box")
					return domain.CreateChangeRequestResponse{}, nil
				},
			}
			svc := NewChangeRequestService(repo, stubUserRepo{})
			ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
			_, err := svc.CreateChangeRequest(ctx, build(boxes[0], boxes[1]))
			var ve *apierror.ValidationError
			if !asValidationError(err, &ve) || !strings.HasPrefix(ve.Msg, reason) {
				t.Fatalf("err = %v (%T), want a ValidationError that gives the reason", err, err)
			}
		})
	}
	t.Run("an Emergency change with the boxes off, and a Normal one with them on, are created", func(t *testing.T) {
		repo := &stubChangeRequestRepo{
			createChangeRequest: func(context.Context, domain.CreateChangeRequestRequest, string) (domain.CreateChangeRequestResponse, error) {
				return ok(), nil
			},
		}
		svc := NewChangeRequestService(repo, stubUserRepo{})
		ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
		if _, err := svc.CreateChangeRequest(ctx, build(&no, &no)); err != nil {
			t.Fatalf("an Emergency change with both boxes off: %v", err)
		}
		if _, err := svc.CreateChangeRequest(ctx, build(nil, nil)); err != nil {
			t.Fatalf("an Emergency change with no box: %v", err)
		}
		normal := validCreateChangeRequestRequest()
		normal.CustomerApprovalRequired, normal.CustomerReviewRequired = &yes, &yes
		if _, err := svc.CreateChangeRequest(ctx, normal); err != nil {
			t.Fatalf("a Normal change with both boxes: %v", err)
		}
	})
}

// TestChangeRequestService_CreateChangeRequest_PassesCustomerGateFlags: the
// create hands the checkboxes to the repository untouched.
func TestChangeRequestService_CreateChangeRequest_PassesCustomerGateFlags(t *testing.T) {
	yes, no := true, false
	want := validCreateChangeRequestRequest()
	want.CustomerApprovalRequired, want.CustomerReviewRequired = &yes, &no
	ok := func() domain.CreateChangeRequestResponse {
		resp := domain.CreateChangeRequestResponse{Message: "ok"}
		resp.ChangeRequest.ID = testUUID
		return resp
	}

	t.Run("plain", func(t *testing.T) {
		var got domain.CreateChangeRequestRequest
		repo := &stubChangeRequestRepo{
			createChangeRequest: func(_ context.Context, r domain.CreateChangeRequestRequest, _ string) (domain.CreateChangeRequestResponse, error) {
				got = r
				return ok(), nil
			},
		}
		svc := NewChangeRequestService(repo, stubUserRepo{})
		ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
		if _, err := svc.CreateChangeRequest(ctx, want); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got.CustomerApprovalRequired == nil || !*got.CustomerApprovalRequired || got.CustomerReviewRequired == nil || *got.CustomerReviewRequired {
			t.Fatalf("repository saw %v/%v, want true/false", got.CustomerApprovalRequired, got.CustomerReviewRequired)
		}
	})

}

// TestChangeRequestService_GetChangeRequestApprovals_StampsViewerEmail is the
// regression guard for "Approve/Reject disabled for the approver themselves":
// an internal user resolved from the user token alone comes back from
// AccessService.ResolveScope Unrestricted with an EMPTY ViewerEmail, and the
// repository's markCanDecide leaves every canDecide false without one. The
// service must therefore hand the repo an identity naming the caller (taken
// from the same x-user-id-token DecideChangeRequestApproval uses). The scope
// here is produced by the REAL AccessService, exactly as
// callerIdentityMiddleware stamps it on the HTTP path.
func TestChangeRequestService_GetChangeRequestApprovals_StampsViewerEmail(t *testing.T) {
	const email = "jane.doe@example.com"

	var seen repository.SearchScope
	var seenOK bool
	repo := &stubChangeRequestRepo{
		getChangeRequestApprovals: func(ctx context.Context, _ string) (domain.ChangeRequestApprovals, error) {
			seen, seenOK = repository.CallerIdentityFromContext(ctx)
			return domain.ChangeRequestApprovals{}, nil
		},
	}
	svc := NewChangeRequestService(repo, stubUserRepo{})

	// The HTTP path: auth.Middleware validates the token, the identity
	// middleware resolves + stamps the scope, the handler calls the service.
	httpCtx := func(t *testing.T, access AccessService) context.Context {
		t.Helper()
		ctx := auth.WithIdentity(contextWithUserIDToken(fakeJWTWithEmail(t, email)), auth.Identity{Validated: true, UserEmail: email})
		scope, err := access.ResolveScope(ctx)
		if err != nil {
			t.Fatalf("ResolveScope: %v", err)
		}
		return repository.WithCallerIdentity(ctx, scope)
	}

	t.Run("internal user resolved from the user token (no CSM-portal client config)", func(t *testing.T) {
		access := NewAccessService(&fakeAccessRepo{users: []repository.AccessUser{userOf("INTERNAL", true)}}, AccessClientConfig{})
		ctx := httpCtx(t, access)
		if pre, _ := repository.CallerIdentityFromContext(ctx); pre.ViewerEmail != "" {
			t.Fatalf("precondition: ResolveScope now sets ViewerEmail (%q); this regression test needs revisiting", pre.ViewerEmail)
		}
		seen, seenOK = repository.SearchScope{}, false
		if _, err := svc.GetChangeRequestApprovals(ctx, testUUID); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !seenOK || seen.ViewerEmail != email || !seen.Unrestricted {
			t.Errorf("repo saw identity %+v (present=%v), want Unrestricted with ViewerEmail %q", seen, seenOK, email)
		}
	})

	t.Run("an identity that already names the viewer is left alone", func(t *testing.T) {
		ctx := repository.WithCallerIdentity(contextWithUserIDToken(fakeJWTWithEmail(t, "someone.else@example.com")),
			repository.SearchScope{Unrestricted: true, ViewerEmail: email})
		seen, seenOK = repository.SearchScope{}, false
		if _, err := svc.GetChangeRequestApprovals(ctx, testUUID); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if seen.ViewerEmail != email {
			t.Errorf("ViewerEmail = %q, want it kept as %q", seen.ViewerEmail, email)
		}
	})

	t.Run("no caller identity on ctx stays absent (fails closed, nothing invented)", func(t *testing.T) {
		seen, seenOK = repository.SearchScope{}, true
		if _, err := svc.GetChangeRequestApprovals(contextWithUserIDToken(fakeJWTWithEmail(t, email)), testUUID); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if seenOK {
			t.Errorf("repo saw an identity %+v, want none", seen)
		}
	})
}

const (
	scopeTestProjectID    = "11111111-2222-3333-4444-555555555555"
	scopeTestDeploymentID = "66666666-7777-8888-9999-aaaaaaaaaaaa"
)

// The customer-scope fields are shape-checked (UUIDs, bounded) before anything
// is written or sent anywhere, on create and PATCH.
func TestChangeRequestService_ScopeFields_ShapeValidation(t *testing.T) {
	many := make([]string, maxChangeRequestScopeIDs+1)
	for i := range many {
		many[i] = scopeTestDeploymentID
	}
	bad := "not-a-uuid"
	creates := map[string]func(*domain.CreateChangeRequestRequest){
		"projectId":            func(r *domain.CreateChangeRequestRequest) { r.ProjectID = &bad },
		"deploymentIds":        func(r *domain.CreateChangeRequestRequest) { r.DeploymentIDs = []string{bad} },
		"deploymentProductIds": func(r *domain.CreateChangeRequestRequest) { r.DeploymentProductIDs = []string{bad} },
		"too many":             func(r *domain.CreateChangeRequestRequest) { r.DeploymentIDs = many },
	}
	for name, mod := range creates {
		mod := mod
		t.Run("create/"+name, func(t *testing.T) {
			req := validCreateChangeRequestRequest()
			mod(&req)
			svc := NewChangeRequestService(&stubChangeRequestRepo{}, stubUserRepo{})
			_, err := svc.CreateChangeRequest(contextWithUserIDToken(fakeJWTWithEmail(t, "a@example.com")), req)
			var ve *apierror.ValidationError
			if !asValidationError(err, &ve) {
				t.Fatalf("expected *apierror.ValidationError, got %T: %v", err, err)
			}
		})
	}

	patches := map[string]domain.PatchChangeRequestRequest{
		"projectId":            {ProjectID: &bad},
		"deploymentIds":        {DeploymentIDs: &[]string{bad}},
		"deploymentProductIds": {DeploymentProductIDs: &[]string{bad}},
		"too many":             {DeploymentIDs: &many},
		"blank comment":        {Comment: func() *string { s := "  "; return &s }()},
		"blank work note":      {WorkNote: func() *string { s := ""; return &s }()},
	}
	for name, req := range patches {
		req := req
		t.Run("patch/"+name, func(t *testing.T) {
			svc := NewChangeRequestService(&stubChangeRequestRepo{}, stubUserRepo{}) // repo panics if reached
			_, err := svc.PatchChangeRequest(contextWithUserIDToken(fakeJWTWithEmail(t, "a@example.com")), testUUID, req)
			var ve *apierror.ValidationError
			if !asValidationError(err, &ve) {
				t.Fatalf("expected *apierror.ValidationError, got %T: %v", err, err)
			}
		})
	}
}

// PATCH accepts the scope fields and the journal entries (alone), hands them to
// the repository untouched, and rejects only durationInput.
func TestChangeRequestService_PatchChangeRequest_ScopeFieldsReachTheRepository(t *testing.T) {
	var got domain.PatchChangeRequestRequest
	repo := &stubChangeRequestRepo{patchChangeRequest: func(_ context.Context, id string, req domain.PatchChangeRequestRequest, _ string) (domain.ChangeRequest, error) {
		got = req
		return domain.ChangeRequest{SearchChangeRequestView: domain.SearchChangeRequestView{ID: id}}, nil
	}}
	svc := NewChangeRequestService(repo, stubUserRepo{})
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	comment, note := "hello", "internal"
	for name, req := range map[string]domain.PatchChangeRequestRequest{
		"deploymentIds":        {DeploymentIDs: &[]string{scopeTestDeploymentID}},
		"empty deploymentIds":  {DeploymentIDs: &[]string{}},
		"deploymentProductIds": {DeploymentProductIDs: &[]string{scopeTestDeploymentID}},
		"comment":              {Comment: &comment},
		"workNote":             {WorkNote: &note},
		"projectId":            {ProjectID: func() *string { s := scopeTestProjectID; return &s }()},
	} {
		got = domain.PatchChangeRequestRequest{}
		if _, err := svc.PatchChangeRequest(ctx, testUUID, req); err != nil {
			t.Fatalf("%s alone: %v", name, err)
		}
		if got.DeploymentIDs != req.DeploymentIDs || got.DeploymentProductIDs != req.DeploymentProductIDs ||
			got.Comment != req.Comment || got.WorkNote != req.WorkNote || got.ProjectID != req.ProjectID {
			t.Fatalf("%s: the repository saw a different request", name)
		}
	}
}

// The form's lookup validates its input and is Postgres-only.
func TestChangeRequestService_GetChangeRequestLinkOptions(t *testing.T) {
	var got domain.ChangeRequestLinkOptionsRequest
	repo := &stubChangeRequestRepo{getChangeRequestLinkOptions: func(_ context.Context, r domain.ChangeRequestLinkOptionsRequest) (domain.ChangeRequestLinkOptionsResponse, error) {
		got = r
		return domain.ChangeRequestLinkOptionsResponse{
			Deployments:      []domain.ChangeRequestDeploymentOption{{ID: "d"}},
			CustomerContacts: []domain.ChangeRequestCustomerContact{{ID: "c", Name: "Jane Doe", Email: "jane@example.com"}},
		}, nil
	}}
	svc := NewChangeRequestService(repo, stubUserRepo{})
	resp, err := svc.GetChangeRequestLinkOptions(context.Background(), domain.ChangeRequestLinkOptionsRequest{ProjectID: scopeTestProjectID, DeploymentIDs: []string{scopeTestDeploymentID}})
	if err == nil && (len(resp.CustomerContacts) != 1 || resp.CustomerContacts[0].ID != "c") {
		t.Fatalf("customerContacts not passed through: %+v", resp.CustomerContacts)
	}
	if err != nil || len(resp.Deployments) != 1 || got.ProjectID != scopeTestProjectID || len(got.DeploymentIDs) != 1 {
		t.Fatalf("valid request: resp=%+v err=%v got=%+v", resp, err, got)
	}
	for name, req := range map[string]domain.ChangeRequestLinkOptionsRequest{
		"missing projectId":   {},
		"bad projectId":       {ProjectID: "nope"},
		"bad deploymentIds":   {ProjectID: scopeTestProjectID, DeploymentIDs: []string{"nope"}},
		"too many deployment": {ProjectID: scopeTestProjectID, DeploymentIDs: make([]string, maxChangeRequestScopeIDs+1)},
	} {
		_, err := svc.GetChangeRequestLinkOptions(context.Background(), req)
		var ve *apierror.ValidationError
		if !asValidationError(err, &ve) {
			t.Fatalf("%s: expected *apierror.ValidationError, got %T: %v", name, err, err)
		}
	}
}

// customerGroupId / environmentIds on PATCH are refused with a clear 400 before
// the repository is reached whatever else the request carries.
func TestChangeRequestService_PatchChangeRequest_RefusesRemovedFields(t *testing.T) {
	svc := NewChangeRequestService(&stubChangeRequestRepo{}, stubUserRepo{}) // repo panics if reached
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "a@example.com"))
	title := "t"
	group := scopeTestProjectID
	var none *string
	groupPtr := &group
	for name, tc := range map[string]struct {
		req  domain.PatchChangeRequestRequest
		want string
	}{
		"customerGroupId":      {domain.PatchChangeRequestRequest{Title: &title, CustomerGroupID: &groupPtr}, "customerGroupId is no longer accepted: the customer group is derived from the customer project's registered contacts"},
		"customerGroupId null": {domain.PatchChangeRequestRequest{CustomerGroupID: &none}, "customerGroupId is no longer accepted: the customer group is derived from the customer project's registered contacts"},
		"environmentIds":       {domain.PatchChangeRequestRequest{Title: &title, EnvironmentIDs: &[]string{scopeTestDeploymentID}}, "environmentIds is no longer supported: deployments carry the environment"},
	} {
		_, err := svc.PatchChangeRequest(ctx, testUUID, tc.req)
		var ve *apierror.ValidationError
		if !asValidationError(err, &ve) || ve.Msg != tc.want {
			t.Fatalf("%s: err = %v, want ValidationError %q", name, err, tc.want)
		}
	}
}

// TestChangeRequestService_GetChangeRequest_PassesTheViewerAnswerThrough: the
// detail's customerCanAnswer is the repository's, per viewer -- the service adds,
// drops and recomputes nothing, and keeps absent, false and true apart.
func TestChangeRequestService_GetChangeRequest_PassesTheViewerAnswerThrough(t *testing.T) {
	yes, no := true, false
	for name, want := range map[string]*bool{"absent": nil, "false": &no, "true": &yes} {
		repo := &stubChangeRequestRepo{
			getChangeRequestByID: func(_ context.Context, id string) (domain.ChangeRequest, error) {
				if id != testUUID {
					t.Errorf("repo got id %q, want %q", id, testUUID)
				}
				return domain.ChangeRequest{CustomerCanAnswer: want}, nil
			},
		}
		got, err := NewChangeRequestService(repo, stubUserRepo{}).GetChangeRequest(context.Background(), testUUID)
		if err != nil {
			t.Fatalf("%s: unexpected error: %v", name, err)
		}
		if (got.CustomerCanAnswer == nil) != (want == nil) || (want != nil && *got.CustomerCanAnswer != *want) {
			t.Errorf("%s: customerCanAnswer = %v, want %v", name, got.CustomerCanAnswer, want)
		}
	}

	_, err := NewChangeRequestService(&stubChangeRequestRepo{}, stubUserRepo{}).GetChangeRequest(context.Background(), "not-a-uuid")
	var ve *apierror.ValidationError
	if !asValidationError(err, &ve) {
		t.Fatalf("expected *apierror.ValidationError for an invalid id, got %T: %v", err, err)
	}
}
