package service

import (
	"context"
	"errors"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// announcementCreateService builds a CaseService whose caller resolves to
// access, and counts repository CreateCase calls.
func announcementCreateService(access AccessService, calls *int) CaseService {
	repo := &stubCaseRepo{
		createCase: func(_ context.Context, req domain.CreateCaseRequest) (domain.Case, error) {
			*calls++
			return domain.Case{ID: "case-1", CreatedBy: "jane.doe@example.com"}, nil
		},
	}
	return NewCaseService(repo, stubUserRepo{}, nil, access, nil)
}

func TestCaseService_CreateCase_AnnouncementRequiresAnInternalCaller(t *testing.T) {
	tests := []struct {
		name      string
		scope     AccessScope
		wantAllow bool
	}{
		{"external caller is refused", AccessScope{ProjectIDs: []string{testDeploymentUUID}, ViewerEmail: "jane.doe@example.com"}, false},
		{"internal caller scoped to its project memberships is refused", AccessScope{ProjectIDs: []string{testDeploymentUUID}, ViewerEmail: "jane.doe@example.com", HasInternalAccess: true}, false},
		{"internal caller is allowed", AccessScope{Unrestricted: true, HasInternalAccess: true}, true},
		{"read-only account owner is resolved as unrestricted", AccessScope{Unrestricted: true, ReadOnly: true, HasInternalAccess: true}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			svc := announcementCreateService(stubAccessServiceWithScope{scope: tt.scope}, &calls)
			req := validAnnouncementCreateCaseRequest()
			req.CreatedBy = "system"
			_, err := svc.CreateCase(context.Background(), req)
			if tt.wantAllow {
				if err != nil {
					t.Fatalf("CreateCase() error = %v, want nil", err)
				}
				if calls != 1 {
					t.Fatalf("repository CreateCase calls = %d, want 1", calls)
				}
				return
			}
			var forbidden *apierror.ForbiddenError
			if !errors.As(err, &forbidden) {
				t.Fatalf("CreateCase() error = %v, want a ForbiddenError", err)
			}
			if calls != 0 {
				t.Fatalf("repository CreateCase calls = %d, want 0", calls)
			}
		})
	}
}

func TestCaseService_CreateCase_AnnouncementUnresolvedCallerIsNotDowngradedToForbidden(t *testing.T) {
	calls := 0
	svc := announcementCreateService(stubAccess{err: &apierror.UnauthorizedError{Msg: "no identity"}}, &calls)
	_, err := svc.CreateCase(context.Background(), validAnnouncementCreateCaseRequest())
	var unauthorized *apierror.UnauthorizedError
	if !errors.As(err, &unauthorized) {
		t.Fatalf("CreateCase() error = %v, want an UnauthorizedError", err)
	}
	if calls != 0 {
		t.Fatalf("repository CreateCase calls = %d, want 0", calls)
	}
}

func TestCaseService_CreateCase_OtherTypesDoNotRequireAnInternalCaller(t *testing.T) {
	external := stubAccessServiceWithScope{scope: AccessScope{ProjectIDs: []string{testDeploymentUUID}, ViewerEmail: "jane.doe@example.com"}}
	serviceRequest := validServiceRequestCreateCaseRequest()
	for name, req := range map[string]domain.CreateCaseRequest{
		"case":            validCreateCaseRequest(),
		"service_request": serviceRequest,
	} {
		t.Run(name, func(t *testing.T) {
			calls := 0
			svc := announcementCreateService(external, &calls)
			req.CreatedBy = "system"
			if _, err := svc.CreateCase(context.Background(), req); err != nil {
				t.Fatalf("CreateCase() error = %v, want nil for an external caller", err)
			}
			if calls != 1 {
				t.Fatalf("repository CreateCase calls = %d, want 1", calls)
			}
		})
	}
}
