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

// Security and compliance cases are hidden from a caller whose scope says so
// (SearchScope.HideSecurityCases, migration 100039), through the real
// repository, against a real Postgres with every migration applied and
// row-level security in force: connect as a role that does NOT bypass RLS.
// Skipped without ENTITY_TEST_DATABASE_URL.

package repository_test

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

const (
	scrAccountID  = "c8000000-0000-0000-0000-000000000001"
	scrProjectID  = "c8000000-0000-0000-0000-000000000002"
	scrDeployment = "c8000000-0000-0000-0000-000000000004"
	scrDeployed   = "c8000000-0000-0000-0000-000000000005"
	scrUserID     = "c8000000-0000-0000-0000-000000000006"
)

func seedSecurityCaseFixture(t *testing.T) (*repository.Scoped, repository.CaseRepository) {
	t.Helper()
	dsn := os.Getenv("ENTITY_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("ENTITY_TEST_DATABASE_URL not set")
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)

	sys := repository.WithSystemIdentity(context.Background())
	scoped := repository.NewScoped(pool)
	cleanup := func() {
		_, _ = scoped.Exec(sys, `DELETE FROM work_item WHERE project_id = $1`, scrProjectID)
		_, _ = scoped.Exec(sys, `DELETE FROM deployed_product WHERE id = $1`, scrDeployed)
		_, _ = scoped.Exec(sys, `DELETE FROM deployment WHERE id = $1`, scrDeployment)
		_, _ = scoped.Exec(sys, `DELETE FROM project WHERE id = $1`, scrProjectID)
		_, _ = scoped.Exec(sys, `DELETE FROM "user" WHERE id = $1`, scrUserID)
		_, _ = scoped.Exec(sys, `DELETE FROM account WHERE id = $1`, scrAccountID)
	}
	cleanup()
	t.Cleanup(cleanup)

	now := time.Now().UTC()
	for _, s := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO account (id, created_on, updated_on, created_by, updated_by, name, number) VALUES ($1, $2, $2, 't', 't', 'SCR Account', 'SCR-ACC')`, []any{scrAccountID, now}},
		{`INSERT INTO project (id, created_on, updated_on, created_by, updated_by, key, name, account_id) VALUES ($1, $2, $2, 't', 't', 'SCRPROJ', 'SCR', $3)`, []any{scrProjectID, now, scrAccountID}},
		{`INSERT INTO deployment (id, created_on, updated_on, created_by, updated_by, number, name, is_active, project_id) VALUES ($1, $2, $2, 't', 't', 'SCR-DEP', 'SCR prod', true, $3)`, []any{scrDeployment, now, scrProjectID}},
		{`INSERT INTO deployed_product (id, created_on, updated_on, created_by, updated_by, number, deployment_id) VALUES ($1, $2, $2, 't', 't', 'SCR-DP', $3)`, []any{scrDeployed, now, scrDeployment}},
		{`INSERT INTO "user" (id, created_on, updated_on, user_name, email, user_type) VALUES ($1, $2, $2, 'scr', 'scr@test.local', 'INTERNAL')`, []any{scrUserID, now}},
		// The insert derives user_type from the email; pin it, as the owner rule needs INTERNAL.
		{`UPDATE "user" SET user_type = 'INTERNAL'::user_type_enum WHERE id = $1`, []any{scrUserID}},
	} {
		if _, err := scoped.Exec(sys, s.sql, s.args...); err != nil {
			t.Fatalf("seed (%.60s): %v", s.sql, err)
		}
	}
	return scoped, repository.NewCaseRepository(scoped)
}

func scrCase(issue domain.CaseIssueType) domain.CreateCaseRequest {
	return domain.CreateCaseRequest{
		Type: "case", CreatedBy: scrUserID, ProjectID: scrProjectID,
		DeploymentID: scrDeployment, DeployedProductID: scrDeployed,
		Subject: "scr " + string(issue), Description: "d", Severity: domain.CaseSeverityLow, IssueType: issue,
	}
}

func TestSecurityComplianceCasesAreHiddenWhenAsked(t *testing.T) {
	scoped, repo := seedSecurityCaseFixture(t)
	sys := repository.WithSystemIdentity(context.Background())
	// The two callers differ only in HideSecurityCases: the CSM portal user who
	// may see these cases, and the one who may not.
	allowed := repository.WithCallerIdentity(context.Background(), repository.SearchScope{Unrestricted: true, ViewerEmail: "scr@test.local", HasInternalAccess: true})
	hidden := repository.WithCallerIdentity(context.Background(), repository.SearchScope{Unrestricted: true, ViewerEmail: "scr@test.local", HasInternalAccess: true, HideSecurityCases: true})

	sec, err := repo.CreateCase(sys, scrCase(domain.CaseIssueTypeSecurityOrCompliance))
	if err != nil {
		t.Fatalf("create security case: %v", err)
	}
	plain, err := repo.CreateCase(sys, scrCase(domain.CaseIssueTypeQuestion))
	if err != nil {
		t.Fatalf("create ordinary case: %v", err)
	}
	if _, err := repo.CreateCaseComment(sys, domain.CreateCaseCommentRequest{CaseID: sec.ID, CreatedBy: scrUserID, Type: domain.CommentTypeComment, Content: "secret"}, nil); err != nil {
		t.Fatalf("comment on the security case: %v", err)
	}

	count := func(ctx context.Context, sql string, args ...any) int {
		t.Helper()
		var n int
		if err := scoped.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
			t.Fatalf("count (%.50s): %v", sql, err)
		}
		return n
	}

	t.Run("the trigger flags the work item", func(t *testing.T) {
		if n := count(sys, `SELECT COUNT(*) FROM work_item WHERE id = $1 AND is_security_compliance IS TRUE`, sec.ID); n != 1 {
			t.Errorf("security case flagged = %d, want 1", n)
		}
		if n := count(sys, `SELECT COUNT(*) FROM work_item WHERE id = $1 AND is_security_compliance IS TRUE`, plain.ID); n != 0 {
			t.Errorf("ordinary case flagged = %d, want 0", n)
		}
	})

	t.Run("a caller not asked to hide sees everything", func(t *testing.T) {
		for _, id := range []string{sec.ID, plain.ID} {
			if _, err := repo.GetCaseByID(allowed, id, repository.SearchScope{Unrestricted: true}); err != nil {
				t.Errorf("GetCaseByID(%s) = %v, want it visible", id, err)
			}
		}
		if n := count(allowed, `SELECT COUNT(*) FROM comment WHERE work_item_id = $1`, sec.ID); n != 1 {
			t.Errorf("comments on the security case = %d, want 1", n)
		}
	})

	t.Run("a hidden caller sees the ordinary case only", func(t *testing.T) {
		if _, err := repo.GetCaseByID(hidden, plain.ID, repository.SearchScope{Unrestricted: true, HideSecurityCases: true}); err != nil {
			t.Errorf("GetCaseByID(ordinary) = %v, want it visible", err)
		}
		_, err := repo.GetCaseByID(hidden, sec.ID, repository.SearchScope{Unrestricted: true, HideSecurityCases: true})
		var nf *apierror.NotFoundError
		if !errors.As(err, &nf) {
			t.Errorf("GetCaseByID(security) = %T %v, want NotFoundError", err, err)
		}
		// Every table a case is reached through.
		for name, sql := range map[string]string{
			"case":      `SELECT COUNT(*) FROM "case" WHERE id = $1`,
			"work_item": `SELECT COUNT(*) FROM work_item WHERE id = $1`,
			"comment":   `SELECT COUNT(*) FROM comment WHERE work_item_id = $1`,
			"activity":  `SELECT COUNT(*) FROM work_item_activity WHERE work_item_id = $1`,
		} {
			if n := count(hidden, sql, sec.ID); n != 0 {
				t.Errorf("%s rows of the security case visible = %d, want 0", name, n)
			}
		}
		if n := count(hidden, `SELECT COUNT(*) FROM "case" WHERE id = $1`, plain.ID); n != 1 {
			t.Errorf("ordinary case row visible = %d, want 1", n)
		}
	})

	t.Run("a search leaves the security case out", func(t *testing.T) {
		req := domain.SearchCasesRequest{
			SortBy:     domain.CaseSort{Field: domain.CaseSortFieldCreatedOn, Order: domain.CaseSortOrderDesc},
			Pagination: domain.Pagination{Limit: 50},
		}
		rows, total, err := repo.SearchCases(hidden, req, repository.SearchScope{Unrestricted: true, HideSecurityCases: true})
		if err != nil {
			t.Fatalf("SearchCases: %v", err)
		}
		for _, r := range rows {
			if r.ID == sec.ID {
				t.Errorf("the security case is in the search results")
			}
		}
		_, allTotal, err := repo.SearchCases(allowed, req, repository.SearchScope{Unrestricted: true})
		if err != nil {
			t.Fatalf("SearchCases (allowed): %v", err)
		}
		if total != allTotal-1 {
			t.Errorf("total = %d, want %d (one less than without hiding)", total, allTotal-1)
		}
	})

	t.Run("escalating to the system identity does not widen a hidden caller", func(t *testing.T) {
		if n := count(repository.WithSystemIdentity(hidden), `SELECT COUNT(*) FROM "case" WHERE id = $1`, sec.ID); n != 0 {
			t.Errorf("security case visible after escalation = %d, want 0", n)
		}
	})

	t.Run("an owner of the account still sees its security case", func(t *testing.T) {
		visible := func(ctx context.Context) int {
			return count(ctx, `SELECT COUNT(*) FROM "case" WHERE id = $1`, sec.ID) +
				count(ctx, `SELECT COUNT(*) FROM work_item WHERE id = $1`, sec.ID) +
				count(ctx, `SELECT COUNT(*) FROM comment WHERE work_item_id = $1`, sec.ID)
		}
		other := repository.WithCallerIdentity(context.Background(), repository.SearchScope{Unrestricted: true, ViewerEmail: "someone.else@test.local", HasInternalAccess: true, HideSecurityCases: true})
		for _, col := range []string{"customer_success_manager_id", "technical_owner_id", "secondary_technical_owner_id", "account_manager_id", "renewal_account_manager_id"} {
			if _, err := scoped.Exec(sys, `UPDATE account SET `+col+` = $1 WHERE id = $2`, scrUserID, scrAccountID); err != nil {
				t.Fatalf("make the user the %s: %v", col, err)
			}
			if n := visible(hidden); n != 3 {
				t.Errorf("%s: case, work item and comment visible to the owner = %d, want 3", col, n)
			}
			if n := visible(other); n != 0 {
				t.Errorf("%s: rows visible to someone who is not the owner = %d, want 0", col, n)
			}
			if _, err := scoped.Exec(sys, `UPDATE account SET `+col+` = NULL WHERE id = $1`, scrAccountID); err != nil {
				t.Fatalf("clear %s: %v", col, err)
			}
		}
		if n := visible(hidden); n != 0 {
			t.Errorf("visible once they own nothing = %d, want 0", n)
		}

		// An owner who is deactivated, or whose account is deleted, is not one.
		if _, err := scoped.Exec(sys, `UPDATE account SET technical_owner_id = $1 WHERE id = $2`, scrUserID, scrAccountID); err != nil {
			t.Fatalf("make the user the technical owner: %v", err)
		}
		if _, err := scoped.Exec(sys, `UPDATE "user" SET is_active = FALSE WHERE id = $1`, scrUserID); err != nil {
			t.Fatalf("deactivate: %v", err)
		}
		if n := visible(hidden); n != 0 {
			t.Errorf("visible to a deactivated owner = %d, want 0", n)
		}
		if _, err := scoped.Exec(sys, `UPDATE "user" SET is_active = TRUE WHERE id = $1`, scrUserID); err != nil {
			t.Fatalf("reactivate: %v", err)
		}
		if _, err := scoped.Exec(sys, `UPDATE account SET deleted_on = now() WHERE id = $1`, scrAccountID); err != nil {
			t.Fatalf("delete account: %v", err)
		}
		if n := visible(hidden); n != 0 {
			t.Errorf("visible on a deleted account = %d, want 0", n)
		}
		if _, err := scoped.Exec(sys, `UPDATE account SET deleted_on = NULL, technical_owner_id = NULL WHERE id = $1`, scrAccountID); err != nil {
			t.Fatalf("restore: %v", err)
		}
	})

	t.Run("a hidden caller cannot make a case security or compliance", func(t *testing.T) {
		if _, err := scoped.Exec(hidden, `UPDATE "case" SET issue_type = 'SECURITY_OR_COMPLIANCE' WHERE id = $1`, plain.ID); err == nil {
			t.Errorf("update to security or compliance by a hidden caller succeeded, want a refusal")
		}
		if n := count(sys, `SELECT COUNT(*) FROM work_item WHERE id = $1 AND is_security_compliance IS TRUE`, plain.ID); n != 0 {
			t.Errorf("ordinary case flagged after the refused update = %d, want 0", n)
		}
	})

	t.Run("changing the issue type moves the case in and out of hiding", func(t *testing.T) {
		if _, err := scoped.Exec(sys, `UPDATE "case" SET issue_type = 'QUESTION' WHERE id = $1`, sec.ID); err != nil {
			t.Fatalf("change issue type: %v", err)
		}
		if n := count(hidden, `SELECT COUNT(*) FROM "case" WHERE id = $1`, sec.ID); n != 1 {
			t.Errorf("after leaving security or compliance, visible = %d, want 1", n)
		}
		if _, err := scoped.Exec(sys, `UPDATE "case" SET issue_type = 'SECURITY_OR_COMPLIANCE' WHERE id = $1`, plain.ID); err != nil {
			t.Fatalf("change issue type: %v", err)
		}
		if n := count(hidden, `SELECT COUNT(*) FROM work_item WHERE id = $1`, plain.ID); n != 0 {
			t.Errorf("after becoming security or compliance, visible = %d, want 0", n)
		}
	})
}
