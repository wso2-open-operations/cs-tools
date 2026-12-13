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
// KIND, either express or implied. See the License for the
// specific language governing permissions and limitations
// under the License.

package service

import (
	"context"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// Closing a case needs resolutionCode, cause and closeNotes from an internal
// caller, and none of them from an external one.

func TestCaseService_UpdateCase_CloseResolutionFields(t *testing.T) {
	code := domain.CaseResolutionCodeAbruptlyClosedDueToNonResponsiveness
	cause := domain.CaseCauseUnknown
	closed := domain.CaseStateClosed
	solutionProposed := domain.CaseStateSolutionProposed
	fixed, blank := "fixed", "   "

	// WSO2 staff acting through the customer portal.
	staffContact := stubAccess{scope: AccessScope{Unrestricted: true, HasInternalAccess: true, ViaCustomerPortal: true, ContactProjectIDs: []string{"proj-1"}}}
	staffOtherProject := stubAccess{scope: AccessScope{Unrestricted: true, HasInternalAccess: true, ViaCustomerPortal: true, ContactProjectIDs: []string{"proj-2"}}}
	staffNotContact := stubAccess{scope: AccessScope{Unrestricted: true, HasInternalAccess: true, ViaCustomerPortal: true}}
	staffContactElsewhere := stubAccess{scope: AccessScope{Unrestricted: true, HasInternalAccess: true, ContactProjectIDs: []string{"proj-1"}}}

	tests := []struct {
		name    string
		access  AccessService
		typ     string
		from    domain.CaseState
		req     domain.UpdateCaseRequest
		wantErr string // substring; empty means success
	}{
		{"internal closes with all three", autoclosureMachineAccess, "case", domain.CaseStateWorkInProgress,
			domain.UpdateCaseRequest{ID: testDeploymentUUID, State: &closed, ResolutionCode: &code, Cause: &cause, CloseNotes: &fixed}, ""},
		{"internal solution_proposed with all three", autoclosureMachineAccess, "case", domain.CaseStateWorkInProgress,
			domain.UpdateCaseRequest{ID: testDeploymentUUID, State: &solutionProposed, ResolutionCode: &code, Cause: &cause, CloseNotes: &fixed}, ""},
		{"internal closes with none", autoclosureMachineAccess, "case", domain.CaseStateWorkInProgress,
			domain.UpdateCaseRequest{ID: testDeploymentUUID, State: &closed}, "are required when state is closed or solution_proposed"},
		{"internal closes without cause", autoclosureMachineAccess, "case", domain.CaseStateWorkInProgress,
			domain.UpdateCaseRequest{ID: testDeploymentUUID, State: &closed, ResolutionCode: &code, CloseNotes: &fixed}, "are required when state is closed or solution_proposed"},
		{"internal closes with blank notes", autoclosureMachineAccess, "case", domain.CaseStateWorkInProgress,
			domain.UpdateCaseRequest{ID: testDeploymentUUID, State: &closed, ResolutionCode: &code, Cause: &cause, CloseNotes: &blank}, "are required when state is closed or solution_proposed"},
		{"internal closes a service request with none", autoclosureMachineAccess, "service_request", domain.CaseStateWorkInProgress,
			domain.UpdateCaseRequest{ID: testDeploymentUUID, State: &closed}, ""},
		{"internal re-PATCH of an already closed case with none", autoclosureMachineAccess, "case", domain.CaseStateClosed,
			domain.UpdateCaseRequest{ID: testDeploymentUUID, State: &closed}, ""},
		{"staff who is a contact of the project closes with none via the customer portal", staffContact, "case", domain.CaseStateWorkInProgress,
			domain.UpdateCaseRequest{ID: testDeploymentUUID, State: &closed}, ""},
		{"staff contact sending a resolution code is refused like a customer", staffContact, "case", domain.CaseStateWorkInProgress,
			domain.UpdateCaseRequest{ID: testDeploymentUUID, State: &closed, ResolutionCode: &code}, "are not allowed for external callers"},
		{"staff via the customer portal who is no contact can still propose a solution with the fields", staffNotContact, "case", domain.CaseStateWorkInProgress,
			domain.UpdateCaseRequest{ID: testDeploymentUUID, State: &solutionProposed, ResolutionCode: &code, Cause: &cause, CloseNotes: &fixed}, ""},
		{"contact status counts only through the customer portal", staffContactElsewhere, "case", domain.CaseStateWorkInProgress,
			domain.UpdateCaseRequest{ID: testDeploymentUUID, State: &closed}, "are required when state is closed or solution_proposed"},
		{"staff who is no contact is refused a close via the customer portal", staffNotContact, "case", domain.CaseStateWorkInProgress,
			domain.UpdateCaseRequest{ID: testDeploymentUUID, State: &closed, ResolutionCode: &code, Cause: &cause, CloseNotes: &fixed}, "close cases from the CSM portal"},
		{"staff who is a contact of another project is refused a close via the customer portal", staffOtherProject, "case", domain.CaseStateWorkInProgress,
			domain.UpdateCaseRequest{ID: testDeploymentUUID, State: &closed, ResolutionCode: &code, Cause: &cause, CloseNotes: &fixed}, "close cases from the CSM portal"},
		{"non-contact staff closing from awaiting_info gets 403, not the transition 400", staffNotContact, "case", domain.CaseStateAwaitingInfo,
			domain.UpdateCaseRequest{ID: testDeploymentUUID, State: &closed, ResolutionCode: &code, Cause: &cause, CloseNotes: &fixed}, "close cases from the CSM portal"},
		{"non-contact staff re-closing a closed case is refused too", staffNotContact, "case", domain.CaseStateClosed,
			domain.UpdateCaseRequest{ID: testDeploymentUUID, State: &closed, ResolutionCode: &code, Cause: &cause, CloseNotes: &fixed}, "close cases from the CSM portal"},
		{"staff contact proposing a solution is a customer there, who cannot", staffContact, "case", domain.CaseStateWorkInProgress,
			domain.UpdateCaseRequest{ID: testDeploymentUUID, State: &solutionProposed}, `state cannot move from "work_in_progress" to "solution_proposed"`},
		{"non-contact staff proposing a solution keeps the staff rules", staffNotContact, "case", domain.CaseStateWorkInProgress,
			domain.UpdateCaseRequest{ID: testDeploymentUUID, State: &solutionProposed}, "are required when state is closed or solution_proposed"},
		{"external closes with none", customerReplyExternalAccess, "case", domain.CaseStateSolutionProposed,
			domain.UpdateCaseRequest{ID: testDeploymentUUID, State: &closed}, ""},
		{"external closes with a resolution code", customerReplyExternalAccess, "case", domain.CaseStateSolutionProposed,
			domain.UpdateCaseRequest{ID: testDeploymentUUID, State: &closed, ResolutionCode: &code}, "are not allowed for external callers"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newCustomerReplyFixture(tc.typ, tc.from)
			svc := NewCaseService(f.repo, f.userRepo, nil, tc.access, nil)
			_, err := svc.UpdateCase(context.Background(), tc.req)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("UpdateCase: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("UpdateCase error = %v, want one containing %q", err, tc.wantErr)
			}
			if moves := f.movesTo(); len(moves) != 0 {
				t.Fatalf("a refused close wrote a state move: %v", moves)
			}
		})
	}
}

// A same-state re-PATCH skips the resolution fields, so the service tells the repository which
// state it checked, and the repository refuses the write if the locked row has moved on.
func TestCaseService_UpdateCase_SameStateCarriesExpectedState(t *testing.T) {
	closed := domain.CaseStateClosed
	tests := []struct {
		name string
		from domain.CaseState
		want *domain.CaseState
	}{
		{"unchanged state is pinned", domain.CaseStateClosed, &closed},
		{"a real change needs no pin", domain.CaseStateWorkInProgress, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newCustomerReplyFixture("case", tc.from)
			var got *domain.CaseState
			base := f.repo.updateCase
			f.repo.updateCase = func(ctx context.Context, req domain.UpdateCaseRequest) (domain.Case, *domain.CaseSeverity, error) {
				got = req.ExpectedState
				return base(ctx, req)
			}
			svc := NewCaseService(f.repo, f.userRepo, nil, autoclosureMachineAccess, nil)
			code, cause, notes := domain.CaseResolutionCodeAbruptlyClosedDueToNonResponsiveness, domain.CaseCauseUnknown, "done"
			req := domain.UpdateCaseRequest{ID: testDeploymentUUID, State: &closed}
			if tc.from != domain.CaseStateClosed {
				req.ResolutionCode, req.Cause, req.CloseNotes = &code, &cause, &notes
			}
			if _, err := svc.UpdateCase(context.Background(), req); err != nil {
				t.Fatalf("UpdateCase: %v", err)
			}
			if (got == nil) != (tc.want == nil) || (got != nil && *got != *tc.want) {
				t.Fatalf("ExpectedState = %v, want %v", got, tc.want)
			}
		})
	}
}
