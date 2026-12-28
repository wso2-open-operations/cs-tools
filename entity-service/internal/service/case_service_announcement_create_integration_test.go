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

// Announcement case creation on a real database: a customer caller (scope
// stamped with repository.WithCallerIdentity) is refused at the service layer
// before anything is written. Skipped unless ENTITY_TEST_DATABASE_URL is set.
//
//	ENTITY_TEST_DATABASE_URL=postgres://... go test ./internal/service/ -run AnnouncementCreateIntegration

package service

import (
	"context"
	"errors"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

func TestAnnouncementCreateIntegration_CustomerCallerIsRefused(t *testing.T) {
	pool := newCustomerReplyIntegrationPool(t)
	svc := NewCaseService(repository.NewCaseRepository(repository.NewScoped(pool)), repository.NewUserRepository(pool), nil, ctxIdentityAccess{}, repository.NewProjectContactRepository(pool))

	ctx := repository.WithCallerIdentity(context.Background(), repository.SearchScope{ViewerEmail: "jane.doe@example.com", ProjectIDs: []string{testDeploymentUUID}})
	req := validAnnouncementCreateCaseRequest()
	req.CreatedBy = "jane.doe@example.com"
	_, err := svc.CreateCase(ctx, req)
	var forbidden *apierror.ForbiddenError
	if !errors.As(err, &forbidden) {
		t.Fatalf("CreateCase() error = %v, want a ForbiddenError", err)
	}
}
