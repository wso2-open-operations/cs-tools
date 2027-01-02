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
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/middleware"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

type deploymentService struct {
	repo repository.DeploymentRepository
}

// NewDeploymentService constructs a DeploymentService backed by the given repository.
func NewDeploymentService(repo repository.DeploymentRepository) DeploymentService {
	return &deploymentService{repo: repo}
}

// CreateDeployment implements DeploymentService. Deployment numbers are generated
// natively via next_portal_deployment_number().
func (s *deploymentService) CreateDeployment(ctx context.Context, req domain.CreateDeploymentRequest) (domain.CreateDeploymentResponse, error) {
	if err := validateCreateDeploymentRequest(&req); err != nil {
		return domain.CreateDeploymentResponse{}, err
	}

	actor, err := s.resolveActorEmail(ctx)
	if err != nil {
		return domain.CreateDeploymentResponse{}, err
	}

	created, err := s.repo.CreateDeployment(ctx, req, actor)
	if err != nil {
		return domain.CreateDeploymentResponse{}, err
	}

	return domain.CreateDeploymentResponse{
		Message:    "Deployment created successfully.",
		Deployment: created,
	}, nil
}

// UpdateDeployment implements DeploymentService.
func (s *deploymentService) UpdateDeployment(ctx context.Context, req domain.UpdateDeploymentRequest) (domain.UpdateDeploymentResponse, error) {
	if err := validateUpdateDeploymentRequest(req); err != nil {
		return domain.UpdateDeploymentResponse{}, err
	}

	actor, err := s.resolveActorEmail(ctx)
	if err != nil {
		return domain.UpdateDeploymentResponse{}, err
	}

	updated, err := s.repo.UpdateDeploymentFields(ctx, req, actor)
	if err != nil {
		return domain.UpdateDeploymentResponse{}, err
	}

	return domain.UpdateDeploymentResponse{
		Message:    "Deployment updated successfully.",
		Deployment: updated,
	}, nil
}

// maxDeploymentTextLength is the size of deployment.name and
// deployment.description, both VARCHAR(255) (migration 0018).
const maxDeploymentTextLength = 255

// validateDeploymentTextLength counts as Postgres does for VARCHAR(n): in
// characters, not bytes, and ignoring excess trailing spaces, which Postgres
// cuts off without an error.
func validateDeploymentTextLength(field, value string) error {
	if utf8.RuneCountInString(strings.TrimRight(value, " ")) > maxDeploymentTextLength {
		return &apierror.ValidationError{Msg: fmt.Sprintf("%s must be at most %d characters", field, maxDeploymentTextLength)}
	}
	return nil
}

// validateCreateDeploymentRequest holds the validation rules for
// CreateDeployment (UUID shape for projectId,
// non-empty name and description, and known valid deployment type).
func validateCreateDeploymentRequest(req *domain.CreateDeploymentRequest) error {
	if err := validateUUIDs("projectId", []string{req.ProjectID}); err != nil {
		return err
	}
	if req.Name == "" {
		return &apierror.ValidationError{Msg: "name is required"}
	}
	if req.Type == nil {
		return &apierror.ValidationError{Msg: "type is required"}
	}
	normalized := domain.DeploymentType(strings.ToLower(string(*req.Type)))
	if _, ok := validDeploymentTypes[normalized]; !ok {
		return &apierror.ValidationError{Msg: fmt.Sprintf("invalid type %q", *req.Type)}
	}
	req.Type = &normalized
	if req.Description == "" {
		return &apierror.ValidationError{Msg: "description is required"}
	}
	if err := validateDeploymentTextLength("name", req.Name); err != nil {
		return err
	}
	return validateDeploymentTextLength("description", req.Description)
}

// validateUpdateDeploymentRequest holds the validation rules for
// UpdateDeployment (UUID shape, exactly one of the detail fields or active, a
// known type, active can only be set to false).
func validateUpdateDeploymentRequest(req domain.UpdateDeploymentRequest) error {
	if err := validateUUIDs("id", []string{req.ID}); err != nil {
		return err
	}

	hasDetailFields := req.Name != nil || req.Type != nil || req.Description != nil
	if !hasDetailFields && req.Active == nil {
		return &apierror.ValidationError{Msg: "at least one of name, type, description, or active must be provided"}
	}
	if hasDetailFields && req.Active != nil {
		return &apierror.ValidationError{Msg: "active must not be provided when updating deployment details"}
	}
	if req.Type != nil {
		if _, ok := validDeploymentTypes[*req.Type]; !ok {
			return &apierror.ValidationError{Msg: fmt.Sprintf("invalid type %q", *req.Type)}
		}
	}
	if req.Name != nil {
		if err := validateDeploymentTextLength("name", *req.Name); err != nil {
			return err
		}
	}
	if req.Description != nil && *req.Description != nil {
		if err := validateDeploymentTextLength("description", **req.Description); err != nil {
			return err
		}
	}
	if req.Active != nil && *req.Active {
		return &apierror.ValidationError{Msg: "active can only be set to false"}
	}
	return nil
}

// resolveActorEmail resolves the caller's email from x-user-id-token, for
// stamping deployment.updated_by -- a plain VARCHAR audit string (an email,
// by this codebase's own convention; see DeploymentRepository's own doc
// comment), so unlike caseService.resolveActor this needs no UserRepository
// lookup to a full domain.User.
func (s *deploymentService) resolveActorEmail(ctx context.Context) (string, error) {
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

// SearchDeployments implements DeploymentService.
func (s *deploymentService) SearchDeployments(ctx context.Context, req domain.SearchDeploymentsRequest) (domain.SearchDeploymentsResponse, error) {
	if err := normalizePagination(&req.Pagination); err != nil {
		return domain.SearchDeploymentsResponse{}, err
	}
	if err := validateSearchQuery(req.SearchQuery); err != nil {
		return domain.SearchDeploymentsResponse{}, err
	}
	if err := validateUUIDs("projectIds", req.ProjectIDs); err != nil {
		return domain.SearchDeploymentsResponse{}, err
	}
	if err := validateUUIDs("ids", req.IDs); err != nil {
		return domain.SearchDeploymentsResponse{}, err
	}
	if len(req.Numbers) > 50 {
		return domain.SearchDeploymentsResponse{}, &apierror.ValidationError{Msg: "numbers may hold at most 50 entries"}
	}
	for i, n := range req.Numbers {
		req.Numbers[i] = strings.TrimSpace(n)
		if req.Numbers[i] == "" || len(req.Numbers[i]) > 50 {
			return domain.SearchDeploymentsResponse{}, &apierror.ValidationError{Msg: "numbers must be deployment numbers of 1 to 50 characters"}
		}
	}
	if err := validateProjectSfIDs(req.ProjectSfIDs); err != nil {
		return domain.SearchDeploymentsResponse{}, err
	}
	if err := validateDeploymentActiveFilter(req.Active, req.IncludeInactive); err != nil {
		return domain.SearchDeploymentsResponse{}, err
	}

	views, total, err := s.repo.SearchDeployments(ctx, req)
	if err != nil {
		return domain.SearchDeploymentsResponse{}, err
	}

	return domain.SearchDeploymentsResponse{
		Deployments: views,
		Total:       total,
		Limit:       req.Pagination.Limit,
		Offset:      req.Pagination.Offset,
		HasMore:     req.Pagination.Offset+len(views) < total,
	}, nil
}
