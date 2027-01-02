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
	"errors"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/auth"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

type acpBulkFakeRepo struct {
	rows    []domain.ACPProject
	calls   int
	afterID string
	limit   int
}

func (f *acpBulkFakeRepo) ListOpenProjects(_ context.Context, afterID string, limit int) ([]domain.ACPProject, error) {
	f.calls, f.afterID, f.limit = f.calls+1, afterID, limit
	return f.rows[:min(limit, len(f.rows))], nil
}

type acpBulkFakeAccess struct {
	scope AccessScope
	err   error
}

func (f acpBulkFakeAccess) ResolveScope(context.Context) (AccessScope, error) { return f.scope, f.err }

func TestSearchACPProjectsRefusesNonInternalCallers(t *testing.T) {
	repo := &acpBulkFakeRepo{}
	svc := NewACPProjectService(repo, acpBulkFakeAccess{scope: AccessScope{ViewerEmail: "jane.doe@example.com", HasInternalAccess: true}})
	_, err := svc.SearchACPProjects(context.Background(), domain.SearchACPProjectsRequest{})
	var fe *apierror.ForbiddenError
	if !errors.As(err, &fe) || repo.calls != 0 {
		t.Fatalf("err = %v, repo calls = %d; want a ForbiddenError and no read", err, repo.calls)
	}
}

// A user is refused even with the unrestricted scope a staff user resolves to.
func TestSearchACPProjectsRefusesUsers(t *testing.T) {
	repo := &acpBulkFakeRepo{}
	svc := NewACPProjectService(repo, acpBulkFakeAccess{scope: AccessScope{Unrestricted: true}})
	ctx := auth.WithIdentity(context.Background(), auth.Identity{Validated: true, UserEmail: "jane.doe@example.com"})
	_, err := svc.SearchACPProjects(ctx, domain.SearchACPProjectsRequest{})
	var fe *apierror.ForbiddenError
	if !errors.As(err, &fe) || repo.calls != 0 {
		t.Fatalf("err = %v, repo calls = %d; want a ForbiddenError and no read", err, repo.calls)
	}
}

func TestSearchACPProjectsPaging(t *testing.T) {
	rows := []domain.ACPProject{{ID: "a"}, {ID: "b"}, {ID: "c"}}
	access := acpBulkFakeAccess{scope: AccessScope{Unrestricted: true}}
	for _, tc := range []struct {
		name            string
		limit, wantLen  int
		wantRepoLimit   int
		wantNextAfterID string
	}{
		{"default limit", 0, 3, 51, ""},
		{"negative limit is the default", -1, 3, 51, ""},
		{"maximum limit", 100, 3, 101, ""},
		{"more pages", 2, 2, 3, "b"},
		{"exactly full last page", 3, 3, 4, ""},
	} {
		repo := &acpBulkFakeRepo{rows: rows}
		resp, err := NewACPProjectService(repo, access).SearchACPProjects(context.Background(), domain.SearchACPProjectsRequest{Limit: tc.limit})
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		next := ""
		if resp.NextAfterID != nil {
			next = *resp.NextAfterID
		}
		if len(resp.Projects) != tc.wantLen || repo.limit != tc.wantRepoLimit || next != tc.wantNextAfterID {
			t.Errorf("%s: len %d, repo limit %d, next %q", tc.name, len(resp.Projects), repo.limit, next)
		}
	}
}

func TestSearchACPProjectsValidation(t *testing.T) {
	for name, req := range map[string]domain.SearchACPProjectsRequest{
		"limit over maximum": {Limit: 101},
		"cursor not a uuid":  {AfterID: "nope"},
	} {
		repo := &acpBulkFakeRepo{}
		_, err := NewACPProjectService(repo, acpBulkFakeAccess{scope: AccessScope{Unrestricted: true}}).SearchACPProjects(context.Background(), req)
		var ve *apierror.ValidationError
		if !errors.As(err, &ve) || repo.calls != 0 {
			t.Errorf("%s: err = %v, repo calls = %d", name, err, repo.calls)
		}
	}
}
