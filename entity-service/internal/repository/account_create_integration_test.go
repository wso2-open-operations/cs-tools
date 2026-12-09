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

// Runs against a real Postgres with every migration applied; skipped without
// CASE_STATS_TEST_DSN.

package repository_test

import (
	"context"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

func TestCreateAccountIntegration_GeneratesNumberAndSfID(t *testing.T) {
	pool := caseStatsPool(t)
	const creator = "create-account-test@example.com"
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM account WHERE created_by = $1`, creator) })
	repo := repository.NewAccountRepository(repository.NewScoped(pool))
	ctx := repository.WithSystemIdentity(context.Background())

	first, err := repo.CreateAccount(ctx, "Internal One", creator)
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	second, err := repo.CreateAccount(ctx, "Internal Two", creator)
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}

	if first.Name != "Internal One" || !strings.HasPrefix(first.Number, "ACCT") {
		t.Errorf("name %q number %q, want the typed name and an ACCT number", first.Name, first.Number)
	}
	if first.Number == second.Number || first.ID == second.ID {
		t.Errorf("two accounts share a number or id: %q / %q", first.Number, second.Number)
	}
	var sfID, createdBy string
	if err := pool.QueryRow(ctx, `SELECT sf_id, created_by FROM account WHERE id = $1`, first.ID).Scan(&sfID, &createdBy); err != nil {
		t.Fatalf("read back: %v", err)
	}
	if !strings.HasPrefix(sfID, domain.InternalSfIDPrefix) || createdBy != creator {
		t.Errorf("sf_id %q created_by %q, want the %s prefix and the creator", sfID, createdBy, domain.InternalSfIDPrefix)
	}
}
