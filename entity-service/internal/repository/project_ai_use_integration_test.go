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

// Integration test: the account's AI tool setting on the project detail is
// shown to internal callers on an internal portal only. Runs against a real,
// migrated Postgres, skipped without CASE_STATS_TEST_DSN.
//
//	CASE_STATS_TEST_DSN=postgres://... go test ./internal/repository/ -run ProjectAIUseIntegration

package repository_test

import (
	"context"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

const (
	aiUseAccount = "93000000-0000-0000-0000-0000000000a1"
	aiUseProject = "93000000-0000-0000-0000-0000000000b1"
)

func TestProjectAIUseIntegration(t *testing.T) {
	pool := caseStatsPool(t)
	ctx := repository.WithSystemIdentity(context.Background())

	cleanup := func() {
		_, _ = pool.Exec(ctx, `DELETE FROM project WHERE id = $1`, aiUseProject)
		_, _ = pool.Exec(ctx, `DELETE FROM account WHERE id = $1`, aiUseAccount)
	}
	cleanup()
	t.Cleanup(cleanup)

	mustExec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("seed (%.80s): %v", sql, err)
		}
	}
	mustExec(`INSERT INTO account (id, created_on, updated_on, created_by, updated_by, name, number)
		VALUES ($1, now(), now(), 'ai-use-test', 'ai-use-test', 'AI Use Test', 'AIUSE-TEST-1')`, aiUseAccount)
	mustExec(`INSERT INTO project (id, created_on, updated_on, created_by, updated_by, key, name, sf_id, account_id)
		VALUES ($1, now(), now(), 'ai-use-test', 'ai-use-test', 'AIUSEKEY', 'AIUSEKEY', 'sf-aiusekey', $2)`, aiUseProject, aiUseAccount)

	repo := repository.NewProjectRepository(repository.NewScoped(pool))
	read := func(scope repository.SearchScope) *bool {
		t.Helper()
		v, err := repo.GetProjectByID(ctx, aiUseProject, scope)
		if err != nil {
			t.Fatalf("GetProjectByID: %v", err)
		}
		return v.Account.IsAiUseEnabled
	}

	internal := repository.SearchScope{Unrestricted: true}
	if got := read(internal); got == nil || !*got {
		t.Fatalf("internal caller on a new account: got %v, want true (the default)", got)
	}
	mustExec(`UPDATE account SET ai_tool_use_enabled = FALSE WHERE id = $1`, aiUseAccount)
	if got := read(internal); got == nil || *got {
		t.Fatalf("internal caller after turning it off: got %v, want false", got)
	}
	if got := read(repository.SearchScope{Unrestricted: true, ViaCustomerPortal: true}); got != nil {
		t.Errorf("staff through the customer portal got %v, want none", *got)
	}
	if got := read(repository.SearchScope{ProjectIDs: []string{aiUseProject}}); got != nil {
		t.Errorf("a restricted customer got %v, want none", *got)
	}
}
