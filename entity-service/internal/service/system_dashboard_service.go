// Copyright (c) 2027 WSO2 LLC. (https://www.wso2.com).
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
	"regexp"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/auth"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// systemDashboardKeyPattern is a key that is safe in a URL path segment: it
// starts with a letter or digit and goes on with letters, digits, '.', '_' or
// '-'. The length is checked separately.
var systemDashboardKeyPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

type systemDashboardService struct {
	repo                     repository.SystemDashboardRepository
	csmPortalBackendClientID string
}

// NewSystemDashboardService constructs a SystemDashboardService. Every method
// requires the caller to be the CSM portal backend itself (see
// requireCSMPortalBackendCaller).
func NewSystemDashboardService(repo repository.SystemDashboardRepository, csmPortalBackendClientID string) SystemDashboardService {
	return &systemDashboardService{repo: repo, csmPortalBackendClientID: csmPortalBackendClientID}
}

// requireCSMPortalBackendCaller admits only a request made with the CSM portal
// backend's own client credential. Unlike portalBannerService's gate, no
// signed-in person is required: the backend reads these for all its users and
// sends no user token, and AccessService.ResolveScope refuses that client
// without one. The identity must have been validated, and an unset client id
// admits nobody.
func (s *systemDashboardService) requireCSMPortalBackendCaller(ctx context.Context) error {
	id := auth.IdentityFromContext(ctx)
	if !id.Validated {
		return &apierror.ServiceUnavailableError{Msg: "system dashboards cannot be served: no verified identity on this request"}
	}
	if s.csmPortalBackendClientID == "" || id.ClientID != s.csmPortalBackendClientID {
		return &apierror.ForbiddenError{Msg: "system dashboards are only available to the CSM portal backend"}
	}
	return nil
}

// List is every system dashboard; never nil.
func (s *systemDashboardService) List(ctx context.Context) (domain.SystemDashboardList, error) {
	if err := s.requireCSMPortalBackendCaller(ctx); err != nil {
		return domain.SystemDashboardList{}, err
	}
	dashboards, err := s.repo.List(ctx)
	if err != nil {
		return domain.SystemDashboardList{}, err
	}
	if dashboards == nil {
		dashboards = []domain.SystemDashboard{}
	}
	return domain.SystemDashboardList{Dashboards: dashboards}, nil
}

// Get is the system dashboard with this key; a NotFoundError when there is none.
func (s *systemDashboardService) Get(ctx context.Context, key string) (domain.SystemDashboard, error) {
	if err := s.requireCSMPortalBackendCaller(ctx); err != nil {
		return domain.SystemDashboard{}, err
	}
	if len(key) > domain.MaxSystemDashboardKeyLength || !systemDashboardKeyPattern.MatchString(key) {
		return domain.SystemDashboard{}, &apierror.ValidationError{
			Msg: fmt.Sprintf("system dashboard key must be 1 to %d letters, digits, '.', '_' or '-', starting with a letter or digit", domain.MaxSystemDashboardKeyLength),
		}
	}
	d, err := s.repo.Get(ctx, key)
	if err != nil {
		return domain.SystemDashboard{}, err
	}
	if d == nil {
		return domain.SystemDashboard{}, &apierror.NotFoundError{Msg: "system dashboard not found"}
	}
	return *d, nil
}
