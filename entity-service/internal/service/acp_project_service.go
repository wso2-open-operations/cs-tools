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
	"fmt"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/auth"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

const (
	acpDefaultPageSize = 50
	acpMaxPageSize     = 100
)

// ACPProjectService serves the account closure process's bulk read.
type ACPProjectService interface {
	// SearchACPProjects returns one page of open projects. A service
	// credential only; a user, internal or not, is refused.
	SearchACPProjects(ctx context.Context, req domain.SearchACPProjectsRequest) (domain.SearchACPProjectsResponse, error)
}

type acpProjectService struct {
	repo   repository.ACPProjectRepository
	access AccessService
}

// NewACPProjectService constructs an ACPProjectService.
func NewACPProjectService(repo repository.ACPProjectRepository, access AccessService) ACPProjectService {
	return &acpProjectService{repo: repo, access: access}
}

// SearchACPProjects implements ACPProjectService.
func (s *acpProjectService) SearchACPProjects(ctx context.Context, req domain.SearchACPProjectsRequest) (domain.SearchACPProjectsResponse, error) {
	var none domain.SearchACPProjectsResponse
	if err := RequireInternalCaller(ctx, s.access, "this resource is only available to internal callers"); err != nil {
		return none, err
	}
	if auth.IdentityFromContext(ctx).UserEmail != "" {
		return none, &apierror.ForbiddenError{Msg: "this resource is only available to a service credential, not a user"}
	}
	limit := req.Limit
	if limit <= 0 {
		limit = acpDefaultPageSize
	}
	if limit > acpMaxPageSize {
		return none, &apierror.ValidationError{Msg: fmt.Sprintf("limit cannot exceed %d", acpMaxPageSize)}
	}
	if req.AfterID != "" {
		if err := validateUUIDs("afterId", []string{req.AfterID}); err != nil {
			return none, err
		}
	}
	// One row past the page tells whether another page follows, without a count.
	projects, err := s.repo.ListOpenProjects(ctx, req.AfterID, limit+1)
	if err != nil {
		return none, err
	}
	resp := domain.SearchACPProjectsResponse{Projects: projects}
	if len(projects) > limit {
		resp.Projects = projects[:limit]
		next := resp.Projects[limit-1].ID
		resp.NextAfterID = &next
	}
	if resp.Projects == nil {
		resp.Projects = []domain.ACPProject{}
	}
	return resp, nil
}
