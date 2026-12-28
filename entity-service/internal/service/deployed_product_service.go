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

// Package service is declared in interfaces.go.
package service

import (
	"context"
	"strings"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/middleware"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

type deployedProductService struct {
	repo   repository.DeployedProductRepository
	access AccessService
}

// NewDeployedProductService constructs a DeployedProductService backed by the given repository.
func NewDeployedProductService(repo repository.DeployedProductRepository, access AccessService) DeployedProductService {
	return &deployedProductService{repo: repo, access: access}
}

// authorizeDeployedProductRead limits a scoped caller to their own projects:
// the deployed product and the deployment are each resolved to their owning
// project and checked with authorizeProject. An unrestricted caller is not
// checked; an id that resolves to no project is refused.
func (s *deployedProductService) authorizeDeployedProductRead(ctx context.Context, id, deploymentID string) error {
	if s.access == nil {
		return &apierror.UnauthorizedError{Msg: "x-user-id-token header is required"}
	}
	scope, err := s.access.ResolveScope(ctx)
	if err != nil {
		return err
	}
	if scope.Unrestricted {
		return nil
	}
	owners, err := s.repo.ProjectIDsForDeployedProductReads(ctx, id, deploymentID)
	if err != nil {
		return err
	}
	for _, owner := range owners {
		if owner == "" {
			return &apierror.NotFoundError{Msg: "project not found"}
		}
		if _, err := authorizeProject(ctx, s.access, owner); err != nil {
			return err
		}
	}
	return nil
}

// SearchDeployedProducts implements DeployedProductService.
func (s *deployedProductService) SearchDeployedProducts(ctx context.Context, req domain.SearchDeployedProductsRequest) (domain.SearchDeployedProductsResponse, error) {
	if err := normalizePagination(&req.Pagination); err != nil {
		return domain.SearchDeployedProductsResponse{}, err
	}
	if err := validateUUIDs("deploymentIds", req.DeploymentIDs); err != nil {
		return domain.SearchDeployedProductsResponse{}, err
	}
	if err := validateProjectSfIDs(req.ProjectSfIDs); err != nil {
		return domain.SearchDeployedProductsResponse{}, err
	}

	views, total, err := s.repo.SearchDeployedProducts(ctx, req)
	if err != nil {
		return domain.SearchDeployedProductsResponse{}, err
	}

	return domain.SearchDeployedProductsResponse{
		DeployedProducts: views,
		Total:            total,
		Limit:            req.Pagination.Limit,
		Offset:           req.Pagination.Offset,
		HasMore:          req.Pagination.Offset+len(views) < total,
	}, nil
}

// SearchProjectsByProductVersion implements DeployedProductService.
// deployed_product.project_id (migration 0019) is a direct FK to project,
// so the repository resolves the join in one query. The
// mandatoryExcludeClosureStates/mandatoryExcludeSubscriptionTypes policy is
// applied here, so the "can't be turned off" EOL-audience exclusion
// guarantee holds.
func (s *deployedProductService) SearchProjectsByProductVersion(ctx context.Context, req domain.SearchProjectsByProductVersionRequest) (domain.SearchProjectsByProductVersionResponse, error) {
	if err := normalizePagination(&req.Pagination); err != nil {
		return domain.SearchProjectsByProductVersionResponse{}, err
	}
	if err := validateUUIDs("productId", []string{req.ProductID}); err != nil {
		return domain.SearchProjectsByProductVersionResponse{}, err
	}
	if err := validateUUIDs("productVersionId", []string{req.ProductVersionID}); err != nil {
		return domain.SearchProjectsByProductVersionResponse{}, err
	}

	projects, total, err := s.repo.SearchProjectsByProductVersion(ctx, req, mandatoryExcludeClosureStates, mandatoryExcludeSubscriptionTypes)
	if err != nil {
		return domain.SearchProjectsByProductVersionResponse{}, err
	}

	return domain.SearchProjectsByProductVersionResponse{
		Projects: projects,
		Total:    total,
		Limit:    req.Pagination.Limit,
		Offset:   req.Pagination.Offset,
		HasMore:  req.Pagination.Offset+len(projects) < total,
	}, nil
}

// CreateDeployedProduct implements DeployedProductService. The row is numbered
// from the IBITM series (DeployedProductRepository.CreateDeployedProduct). The
// checks are the four ids, the category, plus that the deployment belongs to
// the project and the version to the product.
func (s *deployedProductService) CreateDeployedProduct(ctx context.Context, req domain.CreateDeployedProductRequest) (domain.CreateDeployedProductResponse, error) {
	for _, f := range []struct{ name, id string }{
		{"projectId", req.ProjectID}, {"deploymentId", req.DeploymentID},
		{"productId", req.ProductID}, {"versionId", req.VersionID},
	} {
		// versionId is empty for an INTERNAL_APP product and optional for a
		// SERVICE product in a cloud project; the repository decides whether
		// it was required.
		if f.name == "versionId" && f.id == "" {
			continue
		}
		if err := validateUUIDs(f.name, []string{f.id}); err != nil {
			return domain.CreateDeployedProductResponse{}, err
		}
	}
	if err := validateDeployedProductCategory(req.Category); err != nil {
		return domain.CreateDeployedProductResponse{}, err
	}

	actor, err := s.resolveActorEmail(ctx)
	if err != nil {
		return domain.CreateDeployedProductResponse{}, err
	}

	created, err := s.repo.CreateDeployedProduct(ctx, req, actor)
	if err != nil {
		return domain.CreateDeployedProductResponse{}, err
	}
	return domain.CreateDeployedProductResponse{
		Message:         "Deployed product created successfully.",
		DeployedProduct: created,
	}, nil
}

// UpdateDeployedProduct implements DeployedProductService.
func (s *deployedProductService) UpdateDeployedProduct(ctx context.Context, req domain.UpdateDeployedProductRequest) (domain.UpdateDeployedProductResponse, error) {
	if err := validateUpdateDeployedProductRequest(req); err != nil {
		return domain.UpdateDeployedProductResponse{}, err
	}

	actor, err := s.resolveActorEmail(ctx)
	if err != nil {
		return domain.UpdateDeployedProductResponse{}, err
	}

	updated, err := s.repo.UpdateDeployedProductFields(ctx, req, actor)
	if err != nil {
		return domain.UpdateDeployedProductResponse{}, err
	}

	return domain.UpdateDeployedProductResponse{
		Message:         "Deployed product updated successfully.",
		DeployedProduct: updated,
	}, nil
}

// validateUpdateDeployedProductRequest holds the validation rules for
// UpdateDeployedProduct (UUID shape, exactly one of the detail fields
// (cores/tps/description/updates) or active, active can only be set to false,
// and each Updates entry's own shape).
func validateUpdateDeployedProductRequest(req domain.UpdateDeployedProductRequest) error {
	if err := validateUUIDs("id", []string{req.ID}); err != nil {
		return err
	}
	if req.DeploymentID != nil {
		if err := validateUUIDs("deploymentId", []string{*req.DeploymentID}); err != nil {
			return err
		}
	}
	if err := validateDeployedProductCategory(req.Category); err != nil {
		return err
	}

	hasDetailFields := req.Cores != nil || req.TPS != nil || len(req.Description) > 0 || req.Updates != nil || req.Category != nil
	if !hasDetailFields && req.Active == nil {
		return &apierror.ValidationError{Msg: "at least one of cores, tps, description, or category must be provided, or active must be set to false"}
	}
	if req.Active != nil && *req.Active {
		return &apierror.ValidationError{Msg: "active can only be set to false"}
	}
	if req.Active != nil && hasDetailFields {
		return &apierror.ValidationError{Msg: "cores, tps, description, and category must not be provided when deactivating"}
	}
	if err := validateProductUpdates(req.Updates); err != nil {
		return err
	}
	return nil
}

// validDeployedProductCategory is the lower-case vocabulary
// SearchDeployedProductsRequest.ProductCategories already accepts, matching
// deployed_product_category_enum (PDP/MS/PS/CL/PC) case-folded. Shared by
// create and update so a caller can never write a category value no filter
// in this codebase would ever match.
var validDeployedProductCategory = map[string]bool{
	"pdp": true,
	"ms":  true,
	"ps":  true,
	"cl":  true,
	"pc":  true,
}

// validateDeployedProductCategory rejects an unrecognized category before it
// ever reaches the database (which would otherwise reject it as a raw,
// caller-unfriendly enum-cast error).
func validateDeployedProductCategory(category *string) error {
	if category == nil {
		return nil
	}
	if !validDeployedProductCategory[strings.ToLower(*category)] {
		return &apierror.ValidationError{Msg: "category must be one of pdp, ms, ps, cl, pc"}
	}
	return nil
}

// resolveActorEmail resolves the caller's email from x-user-id-token, for
// stamping deployed_product.updated_by -- a plain VARCHAR audit string (an
// email, by this codebase's own convention), so unlike caseService.resolveActor
// this needs no UserRepository lookup to a full domain.User. Mirrors
// deploymentService.resolveActorEmail exactly.
func (s *deployedProductService) resolveActorEmail(ctx context.Context) (string, error) {
	token := middleware.UserIDTokenFromContext(ctx)
	if token == "" {
		return "", &apierror.UnauthorizedError{Msg: "x-user-id-token header is required"}
	}
	email, err := emailFromJWT(token)
	if err != nil {
		return "", &apierror.ValidationError{Msg: "x-user-id-token: " + err.Error()}
	}
	return email, nil
}

// SearchDeployedProductMetrics implements DeployedProductService, backed by
// hourly_usage_summary (migration 0054) -- see DeployedProductRepository's own doc
// comment on resolveDeployedProductNodes for how a deployed product's
// instances are resolved.
//
// Served from Postgres directly, by the same explicit product decision as
// instanceService's own identical fix (see routes.go's instanceService wiring).
func (s *deployedProductService) SearchDeployedProductMetrics(ctx context.Context, id string, req domain.DeployedProductMetricsRequest) (domain.DeployedProductMetricsResponse, error) {
	if err := validateUUIDs("id", []string{id}); err != nil {
		return domain.DeployedProductMetricsResponse{}, err
	}
	if err := validateUUIDs("deploymentId", []string{req.DeploymentID}); err != nil {
		return domain.DeployedProductMetricsResponse{}, err
	}
	if err := validateDateRange(req.StartDate, req.EndDate); err != nil {
		return domain.DeployedProductMetricsResponse{}, err
	}

	if err := s.authorizeDeployedProductRead(ctx, id, req.DeploymentID); err != nil {
		return domain.DeployedProductMetricsResponse{}, err
	}

	return s.repo.SearchDeployedProductMetrics(ctx, id, req.DeploymentID, req.StartDate, req.EndDate)
}

// SearchDeployedProductUsageCounts implements DeployedProductService, same
// resolution and validation as SearchDeployedProductMetrics -- and the same
// always-Postgres reasoning (see that method's own doc comment).
func (s *deployedProductService) SearchDeployedProductUsageCounts(ctx context.Context, id string, req domain.DeployedProductUsageCountsRequest) (domain.DeployedProductUsageCountsResponse, error) {
	if err := validateUUIDs("id", []string{id}); err != nil {
		return domain.DeployedProductUsageCountsResponse{}, err
	}
	if err := validateUUIDs("deploymentId", []string{req.DeploymentID}); err != nil {
		return domain.DeployedProductUsageCountsResponse{}, err
	}
	if err := validateDateRange(req.StartDate, req.EndDate); err != nil {
		return domain.DeployedProductUsageCountsResponse{}, err
	}

	if err := s.authorizeDeployedProductRead(ctx, id, req.DeploymentID); err != nil {
		return domain.DeployedProductUsageCountsResponse{}, err
	}

	return s.repo.SearchDeployedProductUsageCounts(ctx, id, req.DeploymentID, req.StartDate, req.EndDate)
}
