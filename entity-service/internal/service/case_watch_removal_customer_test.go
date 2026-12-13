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
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

const (
	removalProjectID = "6fa0b42d-1bfa-a694-a002-c9d3604bcb77"
	removalContactID = "11111111-1111-1111-1111-1111111111c1"
	removalStaffID   = "11111111-1111-1111-1111-1111111111a1"
)

// removalService is a case service whose case has one project contact
// (removalContactID, in the given state) and one watcher who is not a contact
// (removalStaffID), called with the given access scope.
func removalService(t *testing.T, contactState string, scope AccessScope, onChange func(remove []string), onSet func(ids []string)) CaseService {
	t.Helper()
	repo := &stubCaseRepo{
		getCaseByID: func(context.Context, string, repository.SearchScope) (domain.CaseView, error) {
			return domain.CaseView{
				ProjectDetails: &domain.EntityRef{ID: removalProjectID},
				WatchList: []domain.WatchListUser{
					{ID: removalContactID, Email: "contact@example.com"},
					{ID: removalStaffID, Email: "staff@example.com"},
					{ID: "11111111-1111-1111-1111-1111111111b1", Email: "stakeholder@example.com", Locked: true},
				},
			}, nil
		},
		changeCaseWatchers: func(_ context.Context, _ string, _, remove []string, _ string) ([]domain.WatchListUser, time.Time, error) {
			onChange(remove)
			return nil, time.Now(), nil
		},
		setCaseWatchList: func(_ context.Context, _ string, ids []string, _ string) ([]domain.WatchListUser, time.Time, error) {
			onSet(ids)
			return nil, time.Now(), nil
		},
	}
	contactRepo := &stubProjectContactRepo{
		getProjectContactByUserID: func(_ context.Context, _, userID, _ string) (repository.ProjectContactRow, error) {
			if userID == removalContactID {
				return repository.ProjectContactRow{RegistrationState: contactState}, nil
			}
			return repository.ProjectContactRow{}, &apierror.NotFoundError{Msg: "contact not found on this project"}
		},
	}
	userRepo := stubUserRepo{getUserByEmail: func(context.Context, string) (domain.User, error) {
		return domain.User{ID: testDeploymentUUID, Email: "jane.doe@example.com"}, nil
	}}
	return NewCaseService(repo, userRepo, nil, stubAccessServiceWithScope{scope: scope}, contactRepo)
}

var (
	customerPortalScope = AccessScope{Unrestricted: true, ViaCustomerPortal: true}
	csmPortalScope      = AccessScope{Unrestricted: true}
)

func removalCtx(t *testing.T) context.Context {
	t.Helper()
	return contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
}

// A customer-portal caller cannot remove a watcher who is not a live contact
// of the project, through either update path; a contact (whatever live state)
// can be removed, and so can anyone from the CSM portal.
func TestCaseService_WatchRemoval_CustomerPortal(t *testing.T) {
	tests := []struct {
		name      string
		scope     AccessScope
		state     string
		removeID  string
		wantError bool
	}{
		{"customer removes a non-contact", customerPortalScope, "REGISTERED", removalStaffID, true},
		{"customer removes a registered contact", customerPortalScope, "REGISTERED", removalContactID, false},
		{"customer removes an invited contact", customerPortalScope, "INVITED", removalContactID, false},
		{"customer removes a deactivated contact", customerPortalScope, "DEACTIVATED", removalContactID, true},
		{"customer names someone not on the list", customerPortalScope, "REGISTERED", "11111111-1111-1111-1111-1111111111ff", false},
		{"customer names a locked stakeholder", customerPortalScope, "REGISTERED", "11111111-1111-1111-1111-1111111111b1", false},
		{"staff on the CSM portal removes a non-contact", csmPortalScope, "REGISTERED", removalStaffID, false},
	}
	for _, tt := range tests {
		t.Run(tt.name+"/delta", func(t *testing.T) {
			changed := false
			svc := removalService(t, tt.state, tt.scope, func([]string) { changed = true }, func([]string) {})
			_, err := svc.UpdateCase(removalCtx(t), domain.UpdateCaseRequest{ID: testDeploymentUUID, RemoveWatchers: []string{tt.removeID}})
			assertRemovalOutcome(t, err, tt.wantError, changed)
		})
		t.Run(tt.name+"/replace", func(t *testing.T) {
			// The full desired list is everyone on the list except the removed one.
			all := []string{removalContactID, removalStaffID}
			var keep []string
			for _, id := range all {
				if id != tt.removeID {
					keep = append(keep, id)
				}
			}
			if keep == nil {
				keep = []string{}
			}
			wrote := false
			svc := removalService(t, tt.state, tt.scope, func([]string) {}, func([]string) { wrote = true })
			_, err := svc.UpdateCase(removalCtx(t), domain.UpdateCaseRequest{ID: testDeploymentUUID, WatchList: &keep})
			assertRemovalOutcome(t, err, tt.wantError, wrote)
		})
	}
}

func assertRemovalOutcome(t *testing.T, err error, wantError, wrote bool) {
	t.Helper()
	var ve *apierror.ValidationError
	if wantError {
		if !asValidationError(err, &ve) {
			t.Fatalf("expected a ValidationError, got %v", err)
		}
		if ve.Msg != "Support engineers cannot be removed from the watch list." {
			t.Errorf("unexpected message: %q", ve.Msg)
		}
		if wrote {
			t.Error("the watch list was written despite the refusal")
		}
		return
	}
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}
