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

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// stubDeploymentRepo lets each test override only the repository methods it
// exercises; any other method panics if called, which doubles as an
// assertion (e.g. "Postgres must stay untouched on failure").
type stubDeploymentRepo struct {
	searchDeployments              func(context.Context, domain.SearchDeploymentsRequest) ([]domain.DeploymentView, int, error)
	createDeployment               func(context.Context, domain.CreateDeploymentRequest, string) (domain.CreatedDeployment, error)
	createDeploymentFromServiceNow func(context.Context, domain.CreateDeploymentRequest, string, string, string, time.Time) (domain.CreatedDeployment, error)
	updateDeploymentFields         func(context.Context, domain.UpdateDeploymentRequest, string) (domain.UpdatedDeployment, error)
}

func (r *stubDeploymentRepo) SearchDeployments(ctx context.Context, req domain.SearchDeploymentsRequest) ([]domain.DeploymentView, int, error) {
	if r.searchDeployments == nil {
		panic("stubDeploymentRepo: SearchDeployments not set")
	}
	return r.searchDeployments(ctx, req)
}

func (r *stubDeploymentRepo) CreateDeployment(ctx context.Context, req domain.CreateDeploymentRequest, createdBy string) (domain.CreatedDeployment, error) {
	if r.createDeployment == nil {
		panic("stubDeploymentRepo: CreateDeployment not set")
	}
	return r.createDeployment(ctx, req, createdBy)
}

func (r *stubDeploymentRepo) CreateDeploymentFromServiceNow(ctx context.Context, req domain.CreateDeploymentRequest, id, number, createdBy string, createdOn time.Time) (domain.CreatedDeployment, error) {
	if r.createDeploymentFromServiceNow == nil {
		panic("stubDeploymentRepo: CreateDeploymentFromServiceNow not set")
	}
	return r.createDeploymentFromServiceNow(ctx, req, id, number, createdBy, createdOn)
}

func (r *stubDeploymentRepo) UpdateDeploymentFields(ctx context.Context, req domain.UpdateDeploymentRequest, updatedBy string) (domain.UpdatedDeployment, error) {
	if r.updateDeploymentFields == nil {
		panic("stubDeploymentRepo: UpdateDeploymentFields not set")
	}
	return r.updateDeploymentFields(ctx, req, updatedBy)
}

func validCreateDeploymentRequest() domain.CreateDeploymentRequest {
	devType := domain.DeploymentType("DEVELOPMENT")
	return domain.CreateDeploymentRequest{
		ProjectID:   testDeploymentUUID,
		Name:        "Test Deployment",
		Type:        &devType,
		Description: "created by a test",
	}
}

// SearchDeployments passes the ids filter straight through to the
// repository, and rejects a non-UUID value the same way it already does
// for projectIds -- added so a caller holding only a deployment id (no
// project context) can resolve it, e.g. backend-v2's attachment
// authorization check for a deployment-referenced attachment.
func TestDeploymentService_SearchDeployments_IDsFilter(t *testing.T) {
	var gotReq domain.SearchDeploymentsRequest
	svc := NewDeploymentService(&stubDeploymentRepo{
		searchDeployments: func(_ context.Context, req domain.SearchDeploymentsRequest) ([]domain.DeploymentView, int, error) {
			gotReq = req
			return []domain.DeploymentView{{ID: testDeploymentUUID}}, 1, nil
		},
	})

	resp, err := svc.SearchDeployments(context.Background(), domain.SearchDeploymentsRequest{IDs: []string{testDeploymentUUID}})
	if err != nil {
		t.Fatalf("SearchDeployments: unexpected error: %v", err)
	}
	if len(gotReq.IDs) != 1 || gotReq.IDs[0] != testDeploymentUUID {
		t.Errorf("repository did not receive the ids filter: got %v", gotReq.IDs)
	}
	if resp.Total != 1 || len(resp.Deployments) != 1 {
		t.Errorf("unexpected response: %+v", resp)
	}

	if _, err := svc.SearchDeployments(context.Background(), domain.SearchDeploymentsRequest{IDs: []string{"not-a-uuid"}}); err == nil {
		t.Error("expected a validation error for a non-UUID id")
	}
}

// SearchDeployments passes IncludeInactive straight through to the
// repository unchanged -- it is additive (see SearchDeploymentsRequest's own
// doc comment), so the service layer must not strip, default, or otherwise
// interpret it; the repository's own SQL is what decides whether the
// is_active = TRUE filter applies.
func TestDeploymentService_SearchDeployments_IncludeInactivePassesThrough(t *testing.T) {
	var gotReq domain.SearchDeploymentsRequest
	svc := NewDeploymentService(&stubDeploymentRepo{
		searchDeployments: func(_ context.Context, req domain.SearchDeploymentsRequest) ([]domain.DeploymentView, int, error) {
			gotReq = req
			return nil, 0, nil
		},
	})

	if _, err := svc.SearchDeployments(context.Background(), domain.SearchDeploymentsRequest{IncludeInactive: true}); err != nil {
		t.Fatalf("SearchDeployments: unexpected error: %v", err)
	}
	if !gotReq.IncludeInactive {
		t.Error("repository did not receive IncludeInactive: true")
	}

	if _, err := svc.SearchDeployments(context.Background(), domain.SearchDeploymentsRequest{}); err != nil {
		t.Fatalf("SearchDeployments: unexpected error: %v", err)
	}
	if gotReq.IncludeInactive {
		t.Error("IncludeInactive should default to false when omitted")
	}
}

// SearchDeployments passes the numbers filter through trimmed, and refuses a
// blank or over-long number -- the customer portal backend resolves an offline
// usage report's deployment number this way, as the uploading user.
func TestDeploymentService_SearchDeployments_NumbersFilter(t *testing.T) {
	var gotReq domain.SearchDeploymentsRequest
	svc := NewDeploymentService(&stubDeploymentRepo{
		searchDeployments: func(_ context.Context, req domain.SearchDeploymentsRequest) ([]domain.DeploymentView, int, error) {
			gotReq = req
			return nil, 0, nil
		},
	})

	if _, err := svc.SearchDeployments(context.Background(), domain.SearchDeploymentsRequest{Numbers: []string{" DEP000002442 "}}); err != nil {
		t.Fatalf("SearchDeployments: unexpected error: %v", err)
	}
	if len(gotReq.Numbers) != 1 || gotReq.Numbers[0] != "DEP000002442" {
		t.Errorf("repository got numbers %q", gotReq.Numbers)
	}
	for _, bad := range [][]string{{" "}, {strings.Repeat("9", 51)}} {
		if _, err := svc.SearchDeployments(context.Background(), domain.SearchDeploymentsRequest{Numbers: bad}); err == nil {
			t.Errorf("numbers %q: want a validation error", bad)
		}
	}
}

// UpdateDeployment on the plain Postgres data source
// delegates to repo.UpdateDeploymentFields with the caller's email.
func TestDeploymentService_UpdateDeployment_PlainPostgres(t *testing.T) {
	name := "Renamed"
	var gotReq domain.UpdateDeploymentRequest
	var gotBy string
	svc := NewDeploymentService(&stubDeploymentRepo{
		updateDeploymentFields: func(_ context.Context, r domain.UpdateDeploymentRequest, updatedBy string) (domain.UpdatedDeployment, error) {
			gotReq, gotBy = r, updatedBy
			return domain.UpdatedDeployment{ID: r.ID, UpdatedBy: updatedBy}, nil
		},
	})

	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	resp, err := svc.UpdateDeployment(ctx, domain.UpdateDeploymentRequest{ID: testDeploymentUUID, Name: &name})
	if err != nil {
		t.Fatalf("UpdateDeployment on plain Postgres: unexpected error: %v", err)
	}
	if gotReq.ID != testDeploymentUUID || gotReq.Name == nil || *gotReq.Name != name {
		t.Errorf("repo got %+v", gotReq)
	}
	if gotBy != "jane.doe@example.com" || resp.Deployment.UpdatedBy != gotBy {
		t.Errorf("updatedBy = %q / %q", gotBy, resp.Deployment.UpdatedBy)
	}

	// Validation still applies and the repo (which panics if unset) is not reached.
	bare := NewDeploymentService(&stubDeploymentRepo{})
	if _, err := bare.UpdateDeployment(ctx, domain.UpdateDeploymentRequest{ID: testDeploymentUUID}); err == nil {
		t.Error("expected a validation error for an empty update")
	}
}

// CreateDeployment on the plain Postgres data source delegates directly to
// repo.CreateDeployment with the resolved caller email.
func TestDeploymentService_CreateDeployment_PlainPostgres(t *testing.T) {
	var calledRepo bool
	var gotCreatedBy string
	var gotReq domain.CreateDeploymentRequest

	repo := &stubDeploymentRepo{
		createDeployment: func(_ context.Context, req domain.CreateDeploymentRequest, createdBy string) (domain.CreatedDeployment, error) {
			calledRepo = true
			gotCreatedBy = createdBy
			gotReq = req
			return domain.CreatedDeployment{
				ID:        "44444444-4444-4444-4444-444444444444",
				CreatedOn: time.Date(2026, 10, 15, 10, 0, 0, 0, time.UTC),
				CreatedBy: createdBy,
			}, nil
		},
	}
	svc := NewDeploymentService(repo)

	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "alice@example.com"))
	req := validCreateDeploymentRequest()

	resp, err := svc.CreateDeployment(ctx, req)
	if err != nil {
		t.Fatalf("CreateDeployment on plain Postgres: unexpected error: %v", err)
	}

	if !calledRepo {
		t.Fatal("expected repo.CreateDeployment to be called")
	}
	if gotCreatedBy != "alice@example.com" {
		t.Errorf("expected createdBy alice@example.com, got %q", gotCreatedBy)
	}
	if gotReq.ProjectID != req.ProjectID {
		t.Errorf("expected ProjectID %q, got %q", req.ProjectID, gotReq.ProjectID)
	}
	if resp.Deployment.ID != "44444444-4444-4444-4444-444444444444" {
		t.Errorf("unexpected deployment ID: %q", resp.Deployment.ID)
	}
	if resp.Message != "Deployment created successfully." {
		t.Errorf("unexpected message: %q", resp.Message)
	}
}

func TestDeploymentService_CreateDeployment_PlainPostgres_Validation(t *testing.T) {
	svc := NewDeploymentService(&stubDeploymentRepo{})
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "alice@example.com"))

	// Missing token
	if _, err := svc.CreateDeployment(context.Background(), validCreateDeploymentRequest()); err == nil {
		t.Error("expected error when x-user-id-token is missing")
	}

	// Invalid projectId
	req := validCreateDeploymentRequest()
	req.ProjectID = "invalid-uuid"
	if _, err := svc.CreateDeployment(ctx, req); err == nil {
		t.Error("expected error for invalid projectId")
	}

	// Empty name
	req = validCreateDeploymentRequest()
	req.Name = ""
	if _, err := svc.CreateDeployment(ctx, req); err == nil {
		t.Error("expected error for empty name")
	}

	// Nil type
	req = validCreateDeploymentRequest()
	req.Type = nil
	if _, err := svc.CreateDeployment(ctx, req); err == nil {
		t.Error("expected error for nil type")
	}

	// Invalid type
	invalidType := domain.DeploymentType("INVALID")
	req = validCreateDeploymentRequest()
	req.Type = &invalidType
	if _, err := svc.CreateDeployment(ctx, req); err == nil {
		t.Error("expected error for invalid type")
	}

	// Empty description
	req = validCreateDeploymentRequest()
	req.Description = ""
	if _, err := svc.CreateDeployment(ctx, req); err == nil {
		t.Error("expected error for empty description")
	}
}

func TestDeploymentService_SearchDeployments_ProjectSfIDs(t *testing.T) {
	var gotReq domain.SearchDeploymentsRequest
	svc := NewDeploymentService(&stubDeploymentRepo{
		searchDeployments: func(_ context.Context, req domain.SearchDeploymentsRequest) ([]domain.DeploymentView, int, error) {
			gotReq = req
			return nil, 0, nil
		},
	})

	if _, err := svc.SearchDeployments(context.Background(), domain.SearchDeploymentsRequest{ProjectSfIDs: []string{"SF001", "SF002"}}); err != nil {
		t.Fatalf("SearchDeployments: unexpected error: %v", err)
	}
	if len(gotReq.ProjectSfIDs) != 2 || gotReq.ProjectSfIDs[0] != "SF001" {
		t.Errorf("repository did not receive projectSfIds: got %v", gotReq.ProjectSfIDs)
	}

	for name, ids := range map[string][]string{"empty": {""}, "blank": {"  "}, "padded": {" SF001"}} {
		if _, err := svc.SearchDeployments(context.Background(), domain.SearchDeploymentsRequest{ProjectSfIDs: ids}); err == nil {
			t.Errorf("%s: expected a validation error", name)
		}
	}
	tooMany := make([]string, maxProjectSfIDs+1)
	for i := range tooMany {
		tooMany[i] = "SF"
	}
	if _, err := svc.SearchDeployments(context.Background(), domain.SearchDeploymentsRequest{ProjectSfIDs: tooMany}); err == nil {
		t.Error("expected a validation error for too many projectSfIds")
	}
}

// active is forwarded as sent (nil when omitted, so the repository's default of
// active-only applies), and contradicts includeInactive: true.
func TestDeploymentService_SearchDeployments_ActiveFilter(t *testing.T) {
	var gotReq domain.SearchDeploymentsRequest
	svc := NewDeploymentService(&stubDeploymentRepo{
		searchDeployments: func(_ context.Context, req domain.SearchDeploymentsRequest) ([]domain.DeploymentView, int, error) {
			gotReq = req
			return nil, 0, nil
		},
	})
	no, yes := false, true

	if _, err := svc.SearchDeployments(context.Background(), domain.SearchDeploymentsRequest{}); err != nil || gotReq.Active != nil {
		t.Errorf("omitted active: err=%v active=%v, want nil", err, gotReq.Active)
	}
	if _, err := svc.SearchDeployments(context.Background(), domain.SearchDeploymentsRequest{Active: &no}); err != nil || gotReq.Active == nil || *gotReq.Active {
		t.Errorf("active=false did not reach the repository: err=%v active=%v", err, gotReq.Active)
	}
	for name, active := range map[string]*bool{"true": &yes, "false": &no} {
		if _, err := svc.SearchDeployments(context.Background(), domain.SearchDeploymentsRequest{Active: active, IncludeInactive: true}); err == nil {
			t.Errorf("active=%s with includeInactive=true: expected a validation error", name)
		}
	}
}
