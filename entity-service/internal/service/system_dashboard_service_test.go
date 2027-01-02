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
	"errors"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/auth"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

const testSystemDashboardClientID = "csm-portal-backend-client-id"

type fakeSystemDashboardRepo struct {
	list   []domain.SystemDashboard
	get    *domain.SystemDashboard
	called bool
}

func (f *fakeSystemDashboardRepo) List(context.Context) ([]domain.SystemDashboard, error) {
	f.called = true
	return f.list, nil
}
func (f *fakeSystemDashboardRepo) Get(context.Context, string) (*domain.SystemDashboard, error) {
	f.called = true
	return f.get, nil
}

// systemDashboardBackendCtx is the CSM portal backend calling on its own: its
// client id and no user token.
func systemDashboardBackendCtx() context.Context {
	return auth.WithIdentity(context.Background(), auth.Identity{Validated: true, ClientID: testSystemDashboardClientID})
}

func newTestSystemDashboardService(repo *fakeSystemDashboardRepo) SystemDashboardService {
	return NewSystemDashboardService(repo, testSystemDashboardClientID)
}

func TestSystemDashboardService_OnlyTheCSMPortalBackendIsAdmitted(t *testing.T) {
	repo := &fakeSystemDashboardRepo{get: &domain.SystemDashboard{ID: "d1"}}
	svc := newTestSystemDashboardService(repo)
	callers := map[string]context.Context{
		"no identity":     context.Background(),
		"another client":  auth.WithIdentity(context.Background(), auth.Identity{Validated: true, ClientID: "other-client"}),
		"a user only":     auth.WithIdentity(context.Background(), auth.Identity{Validated: true, UserEmail: "jane.doe@example.com"}),
		"unvalidated":     auth.WithIdentity(context.Background(), auth.Identity{ClientID: testSystemDashboardClientID}),
		"user with Roles": auth.WithIdentity(context.Background(), auth.Identity{Validated: true, UserEmail: "jane.doe@example.com", Roles: []string{"cs_admin"}}),
	}
	for name, ctx := range callers {
		if _, err := svc.List(ctx); err == nil {
			t.Errorf("%s: List admitted", name)
		}
		if _, err := svc.Get(ctx, "overview.json"); err == nil {
			t.Errorf("%s: Get admitted", name)
		}
	}
	var forbidden *apierror.ForbiddenError
	if _, err := svc.List(callers["another client"]); !errors.As(err, &forbidden) {
		t.Errorf("another client = %v, want a ForbiddenError", err)
	}
	if repo.called {
		t.Error("the repository was reached by a refused caller")
	}

	// An unset configured client id admits nobody, not even an empty client id.
	open := NewSystemDashboardService(repo, "")
	ctx := auth.WithIdentity(context.Background(), auth.Identity{Validated: true})
	if _, err := open.List(ctx); err == nil {
		t.Error("an empty configured client id admitted an anonymous caller")
	}
}

func TestSystemDashboardService_GetValidatesTheKey(t *testing.T) {
	for key, ok := range map[string]bool{
		"overview.json": true, strings.Repeat("k", 255): true,
		"": false, "..": false, "a/b": false, "a b": false, strings.Repeat("k", 256): false,
	} {
		repo := &fakeSystemDashboardRepo{get: &domain.SystemDashboard{ID: "d1"}}
		_, err := newTestSystemDashboardService(repo).Get(systemDashboardBackendCtx(), key)
		var verr *apierror.ValidationError
		if ok && err != nil {
			t.Errorf("%q: %v", key, err)
		}
		if !ok && (!errors.As(err, &verr) || repo.called) {
			t.Errorf("%q: err = %v (repository reached: %v), want a ValidationError", key, err, repo.called)
		}
	}
}

func TestSystemDashboardService_ListNeverNilAndGetNotFound(t *testing.T) {
	svc := newTestSystemDashboardService(&fakeSystemDashboardRepo{})
	list, err := svc.List(systemDashboardBackendCtx())
	if err != nil || list.Dashboards == nil || len(list.Dashboards) != 0 {
		t.Errorf("List = %+v, %v; want an empty, non-nil slice", list, err)
	}
	var nf *apierror.NotFoundError
	if _, err := svc.Get(systemDashboardBackendCtx(), "missing.json"); !errors.As(err, &nf) {
		t.Errorf("Get missing = %v, want a NotFoundError", err)
	}
}
