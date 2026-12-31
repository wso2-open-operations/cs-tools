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

// InstanceHandler exposes entity-service's 5 instance endpoints
// (search/metrics/usages/metrics-stats/usages-stats) as 15 portal routes —
// each metric type fanned out into a project-scoped, deployment-scoped, and
// deployed-product-scoped variant that forces exactly one ID filter from its
// URL path. Each public method is a thin wrapper around a shared unexported
// implementation differing only in which entity filter field the path param
// feeds.
package handler

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"

	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/dto"
	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/entity"
	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/middleware"
)

// entityInstanceClient abstracts the entity-service instance operations used
// by InstanceHandler.
type entityInstanceClient interface {
	// GetProject is the project-access gate for the project-scoped routes —
	// see requireProjectAccess. Its result is discarded; only the error
	// (entity-service returns one for a project the caller cannot see) matters.
	GetProject(ctx context.Context, id string) (entity.ProjectDetailsView, error)
	// SearchDeployments resolves a deployment by its own id for the
	// deployment-scoped routes' membership check (see requireDeploymentAccess).
	// The search runs as the caller, so a deployment outside the caller's
	// projects simply does not come back.
	SearchDeployments(ctx context.Context, req entity.SearchDeploymentsRequest) (entity.SearchDeploymentsResponse, error)
	// SearchDeployedProducts lists the caller's own deployed products for the
	// deployed-product-scoped routes' membership check (see
	// requireDeployedProductAccess). Entity-service exposes no deployed-product
	// lookup by its own id, so visibility is established by paging the caller's
	// own set and matching the id.
	SearchDeployedProducts(ctx context.Context, req entity.SearchDeployedProductsRequest) (entity.SearchDeployedProductsResponse, error)
	SearchInstances(ctx context.Context, req entity.SearchInstancesRequest) (entity.SearchInstancesResponse, error)
	SearchInstanceMetrics(ctx context.Context, req entity.InstanceMetricsRequest) (entity.InstanceMetricsResponse, error)
	SearchInstanceUsage(ctx context.Context, req entity.InstanceUsageRequest) (entity.InstanceUsageResponse, error)
	SearchInstanceMetricsStats(ctx context.Context, req entity.InstanceMetricsStatsRequest) (entity.InstanceMetricsStatsResponse, error)
	SearchInstanceUsageStats(ctx context.Context, req entity.InstanceUsageStatsRequest) (entity.InstanceUsageStatsResponse, error)
}

// InstanceHandler handles HTTP requests for the instances/metrics/usages fan-out.
type InstanceHandler struct {
	entity entityInstanceClient
}

// NewInstanceHandler creates an InstanceHandler backed by the given entity client.
func NewInstanceHandler(entityClient entityInstanceClient) *InstanceHandler {
	return &InstanceHandler{entity: entityClient}
}

// instanceIDFilters is exactly one non-empty ID slice — the other two are
// always nil, since project/deployment/deployedProduct scoping is mutually
// exclusive by construction (each portal route only ever sets one).
//
// Exactly one of the access* fields is set to the same id, naming the resource
// whose visibility requireScopeAccess verifies before the read runs. The read
// never reaches entity-service until the caller is shown to be a member of the
// owning project. This is a portal-side re-check that does not depend on
// entity-service applying its own scoping.
type instanceIDFilters struct {
	projectIDs         []string
	deploymentIDs      []string
	deployedProductIDs []string

	accessProjectID         string
	accessDeploymentID      string
	accessDeployedProductID string
}

func projectScope(id string) instanceIDFilters {
	return instanceIDFilters{projectIDs: []string{id}, accessProjectID: id}
}
func deploymentScope(id string) instanceIDFilters {
	return instanceIDFilters{deploymentIDs: []string{id}, accessDeploymentID: id}
}
func deployedProductScope(id string) instanceIDFilters {
	return instanceIDFilters{deployedProductIDs: []string{id}, accessDeployedProductID: id}
}

// requireScopeAccess runs the membership check that matches the route's scope
// before the instance read: the project gate for project-scoped routes, and a
// deployment- or deployed-product-visibility check for the other two. The
// returned bool reports whether the caller may proceed; on false the response
// has already been written.
func (h *InstanceHandler) requireScopeAccess(w http.ResponseWriter, r *http.Request, userID string, scope instanceIDFilters) bool {
	switch {
	case scope.accessProjectID != "":
		return h.requireProjectAccess(w, r, userID, scope.accessProjectID)
	case scope.accessDeploymentID != "":
		return h.requireDeploymentAccess(w, r, userID, scope.accessDeploymentID)
	case scope.accessDeployedProductID != "":
		return h.requireDeployedProductAccess(w, r, userID, scope.accessDeployedProductID)
	}
	return true
}

// requireProjectAccess verifies the caller may see scopeProjectID before a
// project-scoped instance read runs, mirroring the license route's gate: a
// GetProject that entity-service refuses for a project the caller cannot access
// is mapped straight to the client, and the handler must not proceed. The
// returned bool reports whether the caller may proceed; on false the response
// has already been written.
func (h *InstanceHandler) requireProjectAccess(w http.ResponseWriter, r *http.Request, userID, scopeProjectID string) bool {
	if scopeProjectID == "" {
		return true
	}
	if _, err := h.entity.GetProject(r.Context(), scopeProjectID); err != nil {
		slog.ErrorContext(r.Context(), "entity GetProject access check failed",
			"userID", userID, "projectID", scopeProjectID, "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to verify project access.")
		return false
	}
	return true
}

// requireDeploymentAccess verifies the caller may see the deployment before a
// deployment-scoped instance read runs. There is no project in the path, so the
// deployment is resolved by its own id with a caller-scoped search (the same
// lookup checkUsageReportVisible and deploymentBelongsToProject rely on):
// entity-service returns the deployment only to a member of its owning project,
// so an empty result means "not yours or not found". That pairing stays
// indistinguishable on purpose: the answer is a 404, never a 403, so the route
// cannot be used to tell another tenant's deployment id apart from a nonexistent
// one.
func (h *InstanceHandler) requireDeploymentAccess(w http.ResponseWriter, r *http.Request, userID, deploymentID string) bool {
	resp, err := h.entity.SearchDeployments(r.Context(), entity.SearchDeploymentsRequest{
		IDs:             []string{deploymentID},
		IncludeInactive: true,
		Pagination:      entity.Pagination{Limit: 1},
	})
	if err != nil {
		slog.ErrorContext(r.Context(), "entity SearchDeployments access check failed",
			"userID", userID, "deploymentID", deploymentID, "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to verify deployment access.")
		return false
	}
	for _, d := range resp.Deployments {
		if strings.EqualFold(d.ID, deploymentID) {
			return true
		}
	}
	writeError(w, http.StatusNotFound, "Deployment not found.")
	return false
}

// requireDeployedProductAccess verifies the caller may see the deployed product
// before a deployed-product-scoped instance read runs. As with
// requireDeploymentAccess the refusal is a 404, keeping "not yours" and "does
// not exist" indistinguishable.
func (h *InstanceHandler) requireDeployedProductAccess(w http.ResponseWriter, r *http.Request, userID, deployedProductID string) bool {
	visible, err := h.deployedProductVisibleToCaller(r.Context(), deployedProductID)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity SearchDeployedProducts access check failed",
			"userID", userID, "deployedProductID", deployedProductID, "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to verify deployed product access.")
		return false
	}
	if !visible {
		writeError(w, http.StatusNotFound, "Deployed product not found.")
		return false
	}
	return true
}

// deployedProductVisibleToCaller reports whether deployedProductID is one of the
// deployed products the calling user can see.
//
// Entity-service exposes no deployed-product get-by-id or by-own-id filter, so
// the only portal-side way to establish the pairing is to page the caller's own
// deployed products and look for the id. The search runs as the caller
// (row-scoped upstream), so the id is present only when the caller is a member
// of its owning project. This mirrors deploymentBelongsToProject's bounded,
// stop-on-empty walk and reuses its page-size and page-cap bounds.
//
// The walk uses the default (active) filter, matching how the portal lists
// deployed products for navigation (dto.BuildEntitySearchDeployedProductsRequest
// sets no Active filter either); a soft-deleted deployed product is not a
// reachable instance view.
func (h *InstanceHandler) deployedProductVisibleToCaller(ctx context.Context, deployedProductID string) (bool, error) {
	for page := 0; page < deploymentScopeCheckMaxPages; page++ {
		offset := page * deploymentScopeCheckPageLimit
		resp, err := h.entity.SearchDeployedProducts(ctx, entity.SearchDeployedProductsRequest{
			Pagination: entity.Pagination{Limit: deploymentScopeCheckPageLimit, Offset: offset},
		})
		if err != nil {
			return false, err
		}
		for _, dp := range resp.DeployedProducts {
			if strings.EqualFold(dp.ID, deployedProductID) {
				return true, nil
			}
		}
		// Stop on an empty page as well as on HasMore, so a response that never
		// clears HasMore cannot spin this loop to its page cap.
		if len(resp.DeployedProducts) == 0 || !resp.HasMore {
			return false, nil
		}
	}
	return false, nil
}

// --- POST .../instances/search ---

func (h *InstanceHandler) searchInstances(w http.ResponseWriter, r *http.Request, scope instanceIDFilters, pathID, failureNoun string) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}
	if !uuidRe.MatchString(pathID) {
		writeError(w, http.StatusBadRequest, ErrMsgInvalidUUID)
		return
	}
	if !h.requireScopeAccess(w, r, user.UserID, scope) {
		return
	}

	body, ok := readJSONBody(w, r)
	if !ok {
		return
	}
	var req dto.InstanceSearchRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}

	var startDate, endDate *string
	if req.Filters != nil {
		startDate, endDate = req.Filters.StartDate, req.Filters.EndDate
	}
	entityReq := entity.SearchInstancesRequest{
		Filters: &entity.InstanceSearchFilters{
			StartDate:          startDate,
			EndDate:            endDate,
			ProjectIDs:         scope.projectIDs,
			DeploymentIDs:      scope.deploymentIDs,
			DeployedProductIDs: scope.deployedProductIDs,
		},
		Pagination: req.Pagination,
	}

	result, err := h.entity.SearchInstances(r.Context(), entityReq)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity SearchInstances failed", "userID", user.UserID, "pathID", pathID, "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to search instances for the "+failureNoun+".")
		return
	}

	writeJSONValue(w, http.StatusOK, dto.MapInstanceSearchResponse(result))
}

// SearchProjectInstances handles POST /projects/{id}/instances/search.
func (h *InstanceHandler) SearchProjectInstances(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	h.searchInstances(w, r, projectScope(id), id, "project")
}

// SearchDeploymentInstances handles POST /deployments/{id}/instances/search.
func (h *InstanceHandler) SearchDeploymentInstances(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	h.searchInstances(w, r, deploymentScope(id), id, "deployment")
}

// SearchDeployedProductInstances handles
// POST /deployments/products/{id}/instances/search.
func (h *InstanceHandler) SearchDeployedProductInstances(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	h.searchInstances(w, r, deployedProductScope(id), id, "deployed product")
}

// --- POST .../instances/metrics/search ---

func (h *InstanceHandler) searchInstanceMetrics(w http.ResponseWriter, r *http.Request, scope instanceIDFilters, pathID, failureNoun string) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}
	if !uuidRe.MatchString(pathID) {
		writeError(w, http.StatusBadRequest, ErrMsgInvalidUUID)
		return
	}
	if !h.requireScopeAccess(w, r, user.UserID, scope) {
		return
	}

	body, ok := readJSONBody(w, r)
	if !ok {
		return
	}
	var req dto.InstanceDateRangeRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}

	entityReq := entity.InstanceMetricsRequest{Filters: entity.InstanceDateRangeFilters{
		StartDate:          req.StartDate,
		EndDate:            req.EndDate,
		ProjectIDs:         scope.projectIDs,
		DeploymentIDs:      scope.deploymentIDs,
		DeployedProductIDs: scope.deployedProductIDs,
	}}

	result, err := h.entity.SearchInstanceMetrics(r.Context(), entityReq)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity SearchInstanceMetrics failed", "userID", user.UserID, "pathID", pathID, "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to search instance metrics for the "+failureNoun+".")
		return
	}

	writeJSONValue(w, http.StatusOK, dto.MapInstanceMetricsResponse(result))
}

// SearchProjectInstanceMetrics handles POST /projects/{id}/instances/metrics/search.
func (h *InstanceHandler) SearchProjectInstanceMetrics(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	h.searchInstanceMetrics(w, r, projectScope(id), id, "project")
}

// SearchDeploymentInstanceMetrics handles POST /deployments/{id}/instances/metrics/search.
func (h *InstanceHandler) SearchDeploymentInstanceMetrics(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	h.searchInstanceMetrics(w, r, deploymentScope(id), id, "deployment")
}

// SearchDeployedProductInstanceMetrics handles
// POST /deployments/products/{id}/instances/metrics/search.
func (h *InstanceHandler) SearchDeployedProductInstanceMetrics(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	h.searchInstanceMetrics(w, r, deployedProductScope(id), id, "deployed product")
}

// --- POST .../instances/usages/search ---

func (h *InstanceHandler) searchInstanceUsage(w http.ResponseWriter, r *http.Request, scope instanceIDFilters, pathID, failureNoun string) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}
	if !uuidRe.MatchString(pathID) {
		writeError(w, http.StatusBadRequest, ErrMsgInvalidUUID)
		return
	}
	if !h.requireScopeAccess(w, r, user.UserID, scope) {
		return
	}

	body, ok := readJSONBody(w, r)
	if !ok {
		return
	}
	var req dto.InstanceDateRangeRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}

	entityReq := entity.InstanceUsageRequest{Filters: entity.InstanceDateRangeFilters{
		StartDate:          req.StartDate,
		EndDate:            req.EndDate,
		ProjectIDs:         scope.projectIDs,
		DeploymentIDs:      scope.deploymentIDs,
		DeployedProductIDs: scope.deployedProductIDs,
	}}

	result, err := h.entity.SearchInstanceUsage(r.Context(), entityReq)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity SearchInstanceUsage failed", "userID", user.UserID, "pathID", pathID, "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to search instance usage for the "+failureNoun+".")
		return
	}

	writeJSONValue(w, http.StatusOK, dto.MapInstanceUsageResponse(result))
}

// SearchProjectInstanceUsage handles POST /projects/{id}/instances/usages/search.
func (h *InstanceHandler) SearchProjectInstanceUsage(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	h.searchInstanceUsage(w, r, projectScope(id), id, "project")
}

// SearchDeploymentInstanceUsage handles POST /deployments/{id}/instances/usages/search.
func (h *InstanceHandler) SearchDeploymentInstanceUsage(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	h.searchInstanceUsage(w, r, deploymentScope(id), id, "deployment")
}

// SearchDeployedProductInstanceUsage handles
// POST /deployments/products/{id}/instances/usages/search.
func (h *InstanceHandler) SearchDeployedProductInstanceUsage(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	h.searchInstanceUsage(w, r, deployedProductScope(id), id, "deployed product")
}

// --- POST .../instances/stats/metrics/search ---
//
// NOTE: DataSource is deliberately NOT forwarded to entity-service here —
// this endpoint never reads payload.filters.dataSource even though the
// portal payload type carries it, unlike the stats/usages/search family
// below, which does forward it. Not a bug to "fix"; preserved intentionally.

func (h *InstanceHandler) searchInstanceMetricsStats(w http.ResponseWriter, r *http.Request, scope instanceIDFilters, pathID, failureNoun string) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}
	if !uuidRe.MatchString(pathID) {
		writeError(w, http.StatusBadRequest, ErrMsgInvalidUUID)
		return
	}
	if !h.requireScopeAccess(w, r, user.UserID, scope) {
		return
	}

	body, ok := readJSONBody(w, r)
	if !ok {
		return
	}
	var req dto.InstanceStatsRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}

	entityReq := entity.InstanceMetricsStatsRequest{Filters: entity.InstanceStatsFilters{
		StartDate:          req.StartDate,
		EndDate:            req.EndDate,
		ProjectIDs:         scope.projectIDs,
		DeploymentIDs:      scope.deploymentIDs,
		DeployedProductIDs: scope.deployedProductIDs,
	}}

	result, err := h.entity.SearchInstanceMetricsStats(r.Context(), entityReq)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity SearchInstanceMetricsStats failed", "userID", user.UserID, "pathID", pathID, "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to search instance metric statistics for the "+failureNoun+".")
		return
	}

	writeJSONValue(w, http.StatusOK, dto.MapInstanceMetricsStatsResponse(result))
}

// SearchProjectInstanceMetricsStats handles POST /projects/{id}/instances/stats/metrics/search.
func (h *InstanceHandler) SearchProjectInstanceMetricsStats(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	h.searchInstanceMetricsStats(w, r, projectScope(id), id, "project")
}

// SearchDeploymentInstanceMetricsStats handles POST /deployments/{id}/instances/stats/metrics/search.
func (h *InstanceHandler) SearchDeploymentInstanceMetricsStats(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	h.searchInstanceMetricsStats(w, r, deploymentScope(id), id, "deployment")
}

// SearchDeployedProductInstanceMetricsStats handles
// POST /deployments/products/{id}/instances/stats/metrics/search.
func (h *InstanceHandler) SearchDeployedProductInstanceMetricsStats(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	h.searchInstanceMetricsStats(w, r, deployedProductScope(id), id, "deployed product")
}

// --- POST .../instances/stats/usages/search ---

func (h *InstanceHandler) searchInstanceUsageStats(w http.ResponseWriter, r *http.Request, scope instanceIDFilters, pathID, failureNoun string) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}
	if !uuidRe.MatchString(pathID) {
		writeError(w, http.StatusBadRequest, ErrMsgInvalidUUID)
		return
	}
	if !h.requireScopeAccess(w, r, user.UserID, scope) {
		return
	}

	body, ok := readJSONBody(w, r)
	if !ok {
		return
	}
	var req dto.InstanceStatsRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}

	entityReq := entity.InstanceUsageStatsRequest{Filters: entity.InstanceStatsFilters{
		StartDate:          req.StartDate,
		EndDate:            req.EndDate,
		ProjectIDs:         scope.projectIDs,
		DeploymentIDs:      scope.deploymentIDs,
		DeployedProductIDs: scope.deployedProductIDs,
		DataSource:         req.DataSource,
	}}

	result, err := h.entity.SearchInstanceUsageStats(r.Context(), entityReq)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity SearchInstanceUsageStats failed", "userID", user.UserID, "pathID", pathID, "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to search instance usage statistics for the "+failureNoun+".")
		return
	}

	writeJSONValue(w, http.StatusOK, dto.MapInstanceUsageStatsResponse(result))
}

// SearchProjectInstanceUsageStats handles POST /projects/{id}/instances/stats/usages/search.
func (h *InstanceHandler) SearchProjectInstanceUsageStats(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	h.searchInstanceUsageStats(w, r, projectScope(id), id, "project")
}

// SearchDeploymentInstanceUsageStats handles POST /deployments/{id}/instances/stats/usages/search.
func (h *InstanceHandler) SearchDeploymentInstanceUsageStats(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	h.searchInstanceUsageStats(w, r, deploymentScope(id), id, "deployment")
}

// SearchDeployedProductInstanceUsageStats handles
// POST /deployments/products/{id}/instances/stats/usages/search.
func (h *InstanceHandler) SearchDeployedProductInstanceUsageStats(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	h.searchInstanceUsageStats(w, r, deployedProductScope(id), id, "deployed product")
}
