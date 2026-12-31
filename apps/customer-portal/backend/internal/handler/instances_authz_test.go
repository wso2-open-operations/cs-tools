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

package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/entity"
	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/middleware"
)

// fakeInstanceEntityClient records which access checks (the project gate,
// the deployment resolve and the deployed-product resolve) and which instance
// read were called, so a test can prove the membership check runs before the
// read, and blocks it, on every scope.
//
// visibleDeploymentIDs / visibleDeployedProductIDs model the row-scoped result
// entity-service returns for this caller: a resolve finds an id only when it is
// listed here, which is how the caller's project membership is expressed.
type fakeInstanceEntityClient struct {
	getProjectErr   error
	getProjectCalls int
	searchCalls     int

	visibleDeploymentIDs        []string
	visibleDeployedProductIDs   []string
	searchDeploymentsCalls      int
	searchDeployedProductsCalls int
	// resolveErr, when set, is returned by both resolve lookups, modelling a
	// broken upstream rather than a permission decision.
	resolveErr error
}

func (f *fakeInstanceEntityClient) GetProject(context.Context, string) (entity.ProjectDetailsView, error) {
	f.getProjectCalls++
	return entity.ProjectDetailsView{}, f.getProjectErr
}

func (f *fakeInstanceEntityClient) SearchDeployments(_ context.Context, req entity.SearchDeploymentsRequest) (entity.SearchDeploymentsResponse, error) {
	f.searchDeploymentsCalls++
	if f.resolveErr != nil {
		return entity.SearchDeploymentsResponse{}, f.resolveErr
	}
	// Honour the IDs filter the handler sends, returning only the visible ids
	// that match it: the row-scoped equivalent of entity-service's own search.
	var views []entity.DeploymentView
	for _, id := range f.visibleDeploymentIDs {
		if len(req.IDs) == 0 || containsFold(req.IDs, id) {
			views = append(views, entity.DeploymentView{ID: id})
		}
	}
	return entity.SearchDeploymentsResponse{Deployments: views}, nil
}

func (f *fakeInstanceEntityClient) SearchDeployedProducts(_ context.Context, _ entity.SearchDeployedProductsRequest) (entity.SearchDeployedProductsResponse, error) {
	f.searchDeployedProductsCalls++
	if f.resolveErr != nil {
		return entity.SearchDeployedProductsResponse{}, f.resolveErr
	}
	// A single page of the caller's own deployed products (HasMore stays false).
	views := make([]entity.DeployedProductView, 0, len(f.visibleDeployedProductIDs))
	for _, id := range f.visibleDeployedProductIDs {
		views = append(views, entity.DeployedProductView{ID: id})
	}
	return entity.SearchDeployedProductsResponse{DeployedProducts: views}, nil
}

func (f *fakeInstanceEntityClient) SearchInstances(context.Context, entity.SearchInstancesRequest) (entity.SearchInstancesResponse, error) {
	f.searchCalls++
	return entity.SearchInstancesResponse{}, nil
}

func (f *fakeInstanceEntityClient) SearchInstanceMetrics(context.Context, entity.InstanceMetricsRequest) (entity.InstanceMetricsResponse, error) {
	f.searchCalls++
	return entity.InstanceMetricsResponse{}, nil
}

func (f *fakeInstanceEntityClient) SearchInstanceUsage(context.Context, entity.InstanceUsageRequest) (entity.InstanceUsageResponse, error) {
	f.searchCalls++
	return entity.InstanceUsageResponse{}, nil
}

func (f *fakeInstanceEntityClient) SearchInstanceMetricsStats(context.Context, entity.InstanceMetricsStatsRequest) (entity.InstanceMetricsStatsResponse, error) {
	f.searchCalls++
	return entity.InstanceMetricsStatsResponse{}, nil
}

func (f *fakeInstanceEntityClient) SearchInstanceUsageStats(context.Context, entity.InstanceUsageStatsRequest) (entity.InstanceUsageStatsResponse, error) {
	f.searchCalls++
	return entity.InstanceUsageStatsResponse{}, nil
}

func containsFold(ids []string, target string) bool {
	for _, id := range ids {
		if strings.EqualFold(id, target) {
			return true
		}
	}
	return false
}

func authedInstanceRequest(target string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(`{"startDate":"2026-09-01","endDate":"2026-10-28"}`))
	req.Header.Set("Content-Type", "application/json")
	return req.WithContext(middleware.WithUserInfo(req.Context(), &middleware.UserInfo{
		UserID: "user-1",
		Email:  "customer@example.com",
	}))
}

const (
	projectAUUID      = "11111111-1111-1111-1111-111111111111"
	deploymentUUID    = "22222222-2222-2222-2222-222222222222"
	deployedProdID    = "33333333-3333-3333-3333-333333333333"
	otherDeploymentID = "44444444-4444-4444-4444-444444444444"
	otherDeployedProd = "55555555-5555-5555-5555-555555555555"
	forbiddenReason   = "secret-project-name-xyz"
)

// deploymentInstanceRoutes is every deployment-scoped instance route, so each
// metric type is proven to run the membership check, not just one.
func deploymentInstanceRoutes() []struct {
	name   string
	invoke func(h *InstanceHandler, w http.ResponseWriter, r *http.Request)
} {
	return []struct {
		name   string
		invoke func(h *InstanceHandler, w http.ResponseWriter, r *http.Request)
	}{
		{"instances", func(h *InstanceHandler, w http.ResponseWriter, r *http.Request) { h.SearchDeploymentInstances(w, r) }},
		{"metrics", func(h *InstanceHandler, w http.ResponseWriter, r *http.Request) {
			h.SearchDeploymentInstanceMetrics(w, r)
		}},
		{"usages", func(h *InstanceHandler, w http.ResponseWriter, r *http.Request) {
			h.SearchDeploymentInstanceUsage(w, r)
		}},
		{"metrics-stats", func(h *InstanceHandler, w http.ResponseWriter, r *http.Request) {
			h.SearchDeploymentInstanceMetricsStats(w, r)
		}},
		{"usages-stats", func(h *InstanceHandler, w http.ResponseWriter, r *http.Request) {
			h.SearchDeploymentInstanceUsageStats(w, r)
		}},
	}
}

// deployedProductInstanceRoutes is every deployed-product-scoped instance route.
func deployedProductInstanceRoutes() []struct {
	name   string
	invoke func(h *InstanceHandler, w http.ResponseWriter, r *http.Request)
} {
	return []struct {
		name   string
		invoke func(h *InstanceHandler, w http.ResponseWriter, r *http.Request)
	}{
		{"instances", func(h *InstanceHandler, w http.ResponseWriter, r *http.Request) {
			h.SearchDeployedProductInstances(w, r)
		}},
		{"metrics", func(h *InstanceHandler, w http.ResponseWriter, r *http.Request) {
			h.SearchDeployedProductInstanceMetrics(w, r)
		}},
		{"usages", func(h *InstanceHandler, w http.ResponseWriter, r *http.Request) {
			h.SearchDeployedProductInstanceUsage(w, r)
		}},
		{"metrics-stats", func(h *InstanceHandler, w http.ResponseWriter, r *http.Request) {
			h.SearchDeployedProductInstanceMetricsStats(w, r)
		}},
		{"usages-stats", func(h *InstanceHandler, w http.ResponseWriter, r *http.Request) {
			h.SearchDeployedProductInstanceUsageStats(w, r)
		}},
	}
}

// Every project-scoped instance route calls GetProject as an access check
// before the read, and does not run the read when entity-service refuses it.
func TestProjectInstanceRoutes_RefuseWhenProjectAccessDenied(t *testing.T) {
	cases := []struct {
		name   string
		invoke func(h *InstanceHandler, w http.ResponseWriter, r *http.Request)
	}{
		{"instances", func(h *InstanceHandler, w http.ResponseWriter, r *http.Request) { h.SearchProjectInstances(w, r) }},
		{"metrics", func(h *InstanceHandler, w http.ResponseWriter, r *http.Request) { h.SearchProjectInstanceMetrics(w, r) }},
		{"usages", func(h *InstanceHandler, w http.ResponseWriter, r *http.Request) { h.SearchProjectInstanceUsage(w, r) }},
		{"metrics-stats", func(h *InstanceHandler, w http.ResponseWriter, r *http.Request) {
			h.SearchProjectInstanceMetricsStats(w, r)
		}},
		{"usages-stats", func(h *InstanceHandler, w http.ResponseWriter, r *http.Request) {
			h.SearchProjectInstanceUsageStats(w, r)
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			entityClient := &fakeInstanceEntityClient{
				getProjectErr: apierror.NewUpstreamError(http.StatusForbidden, []byte(`{"message":"`+forbiddenReason+`"}`)),
			}
			h := NewInstanceHandler(entityClient)
			req := authedInstanceRequest("/projects/" + projectAUUID + "/instances/search")
			req.SetPathValue("id", projectAUUID)
			rec := httptest.NewRecorder()

			c.invoke(h, rec, req)

			if rec.Code != http.StatusForbidden {
				t.Errorf("status = %d, want %d", rec.Code, http.StatusForbidden)
			}
			if entityClient.getProjectCalls != 1 {
				t.Errorf("GetProject calls = %d, want 1", entityClient.getProjectCalls)
			}
			if entityClient.searchCalls != 0 {
				t.Errorf("instance read ran despite denied access: searchCalls = %d, want 0", entityClient.searchCalls)
			}
		})
	}
}

// When the caller may access the project, the gate passes and the read runs.
func TestProjectInstanceRoute_AllowsWhenProjectAccessGranted(t *testing.T) {
	entityClient := &fakeInstanceEntityClient{} // GetProject returns no error
	h := NewInstanceHandler(entityClient)
	req := authedInstanceRequest("/projects/" + projectAUUID + "/instances/usages/search")
	req.SetPathValue("id", projectAUUID)
	rec := httptest.NewRecorder()

	h.SearchProjectInstanceUsage(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if entityClient.getProjectCalls != 1 {
		t.Errorf("GetProject calls = %d, want 1", entityClient.getProjectCalls)
	}
	if entityClient.searchCalls != 1 {
		t.Errorf("searchCalls = %d, want 1", entityClient.searchCalls)
	}
}

// The deployment-scoped routes have no project in the path, so they resolve the
// deployment under the caller's own identity before the read: a deployment the
// caller is a member of is read normally, while another tenant's deployment id
// (one a caller who is only a member of their own project passes) is refused
// with a 404 and the read never runs. The project gate (GetProject) is never
// used.
func TestDeploymentInstanceRoutes_EnforceMembership(t *testing.T) {
	for _, rt := range deploymentInstanceRoutes() {
		t.Run(rt.name, func(t *testing.T) {
			t.Run("member reading their own deployment succeeds", func(t *testing.T) {
				entityClient := &fakeInstanceEntityClient{visibleDeploymentIDs: []string{deploymentUUID}}
				h := NewInstanceHandler(entityClient)
				req := authedInstanceRequest("/deployments/" + deploymentUUID + "/instances/usages/search")
				req.SetPathValue("id", deploymentUUID)
				rec := httptest.NewRecorder()

				rt.invoke(h, rec, req)

				if rec.Code != http.StatusOK {
					t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
				}
				if entityClient.searchDeploymentsCalls != 1 {
					t.Errorf("deployment resolve calls = %d, want 1", entityClient.searchDeploymentsCalls)
				}
				if entityClient.searchCalls != 1 {
					t.Errorf("searchCalls = %d, want 1 (read must run for a member)", entityClient.searchCalls)
				}
				if entityClient.getProjectCalls != 0 {
					t.Errorf("GetProject called on a deployment route: calls = %d, want 0", entityClient.getProjectCalls)
				}
			})

			t.Run("another tenant's deployment id is refused", func(t *testing.T) {
				// The caller is a member of their own project (only their own
				// deployment is visible) but passes a deployment id that is not
				// theirs.
				entityClient := &fakeInstanceEntityClient{visibleDeploymentIDs: []string{deploymentUUID}}
				h := NewInstanceHandler(entityClient)
				req := authedInstanceRequest("/deployments/" + otherDeploymentID + "/instances/usages/search")
				req.SetPathValue("id", otherDeploymentID)
				rec := httptest.NewRecorder()

				rt.invoke(h, rec, req)

				if rec.Code != http.StatusNotFound {
					t.Fatalf("status = %d, want 404", rec.Code)
				}
				if entityClient.searchDeploymentsCalls != 1 {
					t.Errorf("deployment resolve calls = %d, want 1", entityClient.searchDeploymentsCalls)
				}
				if entityClient.searchCalls != 0 {
					t.Errorf("instance read ran for another tenant's deployment: searchCalls = %d, want 0", entityClient.searchCalls)
				}
				if entityClient.getProjectCalls != 0 {
					t.Errorf("GetProject called on a deployment route: calls = %d, want 0", entityClient.getProjectCalls)
				}
			})
		})
	}
}

// The deployed-product-scoped routes resolve the deployed product under the
// caller the same way: the caller's own deployed product is read; another
// tenant's deployed-product id is refused with a 404 and no read.
func TestDeployedProductInstanceRoutes_EnforceMembership(t *testing.T) {
	for _, rt := range deployedProductInstanceRoutes() {
		t.Run(rt.name, func(t *testing.T) {
			t.Run("member reading their own deployed product succeeds", func(t *testing.T) {
				entityClient := &fakeInstanceEntityClient{visibleDeployedProductIDs: []string{deployedProdID}}
				h := NewInstanceHandler(entityClient)
				req := authedInstanceRequest("/deployments/products/" + deployedProdID + "/instances/usages/search")
				req.SetPathValue("id", deployedProdID)
				rec := httptest.NewRecorder()

				rt.invoke(h, rec, req)

				if rec.Code != http.StatusOK {
					t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
				}
				if entityClient.searchDeployedProductsCalls != 1 {
					t.Errorf("deployed-product resolve calls = %d, want 1", entityClient.searchDeployedProductsCalls)
				}
				if entityClient.searchCalls != 1 {
					t.Errorf("searchCalls = %d, want 1 (read must run for a member)", entityClient.searchCalls)
				}
				if entityClient.getProjectCalls != 0 {
					t.Errorf("GetProject called on a deployed-product route: calls = %d, want 0", entityClient.getProjectCalls)
				}
			})

			t.Run("another tenant's deployed-product id is refused", func(t *testing.T) {
				entityClient := &fakeInstanceEntityClient{visibleDeployedProductIDs: []string{deployedProdID}}
				h := NewInstanceHandler(entityClient)
				req := authedInstanceRequest("/deployments/products/" + otherDeployedProd + "/instances/usages/search")
				req.SetPathValue("id", otherDeployedProd)
				rec := httptest.NewRecorder()

				rt.invoke(h, rec, req)

				if rec.Code != http.StatusNotFound {
					t.Fatalf("status = %d, want 404", rec.Code)
				}
				if entityClient.searchDeployedProductsCalls != 1 {
					t.Errorf("deployed-product resolve calls = %d, want 1", entityClient.searchDeployedProductsCalls)
				}
				if entityClient.searchCalls != 0 {
					t.Errorf("instance read ran for another tenant's deployed product: searchCalls = %d, want 0", entityClient.searchCalls)
				}
				if entityClient.getProjectCalls != 0 {
					t.Errorf("GetProject called on a deployed-product route: calls = %d, want 0", entityClient.getProjectCalls)
				}
			})
		})
	}
}

// A failed resolve lookup must not read as "not found", because that would turn
// an upstream outage into a permission decision and could mask a real deployment
// from a legitimate member.
func TestNonProjectInstanceRoutes_ResolveFailureIsNotA404(t *testing.T) {
	t.Run("deployment", func(t *testing.T) {
		entityClient := &fakeInstanceEntityClient{resolveErr: apierror.NewUpstreamError(http.StatusBadGateway, []byte(`{"message":"upstream down"}`))}
		h := NewInstanceHandler(entityClient)
		req := authedInstanceRequest("/deployments/" + deploymentUUID + "/instances/usages/search")
		req.SetPathValue("id", deploymentUUID)
		rec := httptest.NewRecorder()

		h.SearchDeploymentInstanceUsage(rec, req)

		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status = %d, want 503 (an upstream failure must not read as 404)", rec.Code)
		}
		if entityClient.searchCalls != 0 {
			t.Errorf("read ran despite the resolve failing: searchCalls = %d, want 0", entityClient.searchCalls)
		}
	})

	t.Run("deployed-product", func(t *testing.T) {
		entityClient := &fakeInstanceEntityClient{resolveErr: apierror.NewUpstreamError(http.StatusBadGateway, []byte(`{"message":"upstream down"}`))}
		h := NewInstanceHandler(entityClient)
		req := authedInstanceRequest("/deployments/products/" + deployedProdID + "/instances/usages/search")
		req.SetPathValue("id", deployedProdID)
		rec := httptest.NewRecorder()

		h.SearchDeployedProductInstanceUsage(rec, req)

		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status = %d, want 503 (an upstream failure must not read as 404)", rec.Code)
		}
		if entityClient.searchCalls != 0 {
			t.Errorf("read ran despite the resolve failing: searchCalls = %d, want 0", entityClient.searchCalls)
		}
	})
}

// A denied project access is reported without leaking the upstream reason text
// (403 uses the fixed forbidden message, as mapUpstreamError does elsewhere).
func TestProjectInstanceRoute_DeniedResponseHidesUpstreamReason(t *testing.T) {
	entityClient := &fakeInstanceEntityClient{
		getProjectErr: apierror.NewUpstreamError(http.StatusForbidden, []byte(`{"message":"`+forbiddenReason+`"}`)),
	}
	h := NewInstanceHandler(entityClient)
	req := authedInstanceRequest("/projects/" + projectAUUID + "/instances/search")
	req.SetPathValue("id", projectAUUID)
	rec := httptest.NewRecorder()

	h.SearchProjectInstances(rec, req)

	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if body["message"] != ErrMsgForbidden {
		t.Errorf("message = %v, want the fixed forbidden message", body["message"])
	}
	if strings.Contains(rec.Body.String(), forbiddenReason) {
		t.Errorf("response leaked upstream reason text: %s", rec.Body.String())
	}
}
