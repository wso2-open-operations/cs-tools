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

package repository

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// TestMembershipByRowID_ScopedToTheProjectAndExact reads and writes a
// membership by its project_contact.id: the right row among two rows of one
// address in one project, never a row of another project, and the plan sees
// exactly the targeted row. Skipped unless ENTITY_TEST_DATABASE_URL is set.
func TestMembershipByRowID_ScopedToTheProjectAndExact(t *testing.T) {
	dsn := os.Getenv("ENTITY_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("ENTITY_TEST_DATABASE_URL is not set; skipping the live-database tests")
	}
	ctx := WithSystemIdentity(context.Background())
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)

	const (
		accountA   = "5fc00000-0000-4000-8000-00000000000a"
		accountB   = "5fc00000-0000-4000-8000-00000000000b"
		projectID  = "5fc00000-0000-4000-8000-000000000002"
		projectTwo = "5fc00000-0000-4000-8000-000000000003"
		rowA       = "5fc00000-0000-4000-8000-0000000000a1"
		rowB       = "5fc00000-0000-4000-8000-0000000000b1"
		rowOther   = "5fc00000-0000-4000-8000-0000000000c1"
		unknownRow = "5fc00000-0000-4000-8000-0000000000ff"
		email      = "jane.doe@example.com"
	)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%.70s: %v", sql, err)
		}
	}
	clean := func() {
		_, _ = pool.Exec(ctx, `DELETE FROM project_contact WHERE project_id IN ($1, $2)`, projectID, projectTwo)
		_, _ = pool.Exec(ctx, `DELETE FROM account_contact WHERE account_id IN ($1, $2)`, accountA, accountB)
		_, _ = pool.Exec(ctx, `DELETE FROM project WHERE id IN ($1, $2)`, projectID, projectTwo)
		_, _ = pool.Exec(ctx, `DELETE FROM account WHERE id IN ($1, $2)`, accountA, accountB)
	}
	clean()
	t.Cleanup(clean)

	for _, a := range []struct{ id, num string }{{accountA, "MBR-A"}, {accountB, "MBR-B"}} {
		exec(`INSERT INTO account (id, created_on, updated_on, created_by, updated_by, name, number)
			VALUES ($1, now(), now(), 't', 't', $2, $2)`, a.id, a.num)
	}
	for _, p := range []struct{ id, key string }{{projectID, "MBRPROJ1"}, {projectTwo, "MBRPROJ2"}} {
		exec(`INSERT INTO project (id, created_on, updated_on, created_by, updated_by, key, name, account_id)
			VALUES ($1, now(), now(), 't', 't', $2, $2, $3)`, p.id, p.key, accountA)
	}
	// Two memberships of one address in projectID, under two accounts, and one
	// in the other project.
	for _, r := range []struct{ row, account, project, user string }{
		{rowA, accountA, projectID, "mbr-ua"}, {rowB, accountB, projectID, "mbr-ub"}, {rowOther, accountA, projectTwo, "mbr-uo"},
	} {
		exec(`INSERT INTO account_contact (id, created_on, updated_on, created_by, updated_by, user_name, account_id)
			VALUES (md5('ac-' || $1)::uuid, now(), now(), 't', 't', $1, $2)`, r.user, r.account)
		exec(`INSERT INTO project_contact (id, created_on, updated_on, created_by, updated_by, email, account_contact_id, project_id, state)
			VALUES ($1, now(), now(), 't', 't', $2, md5('ac-' || $3)::uuid, $4, 'INVITED'::project_contact_state_enum)`,
			r.row, email, r.user, r.project)
	}

	repo := NewProjectMembershipRepository(NewScoped(pool))

	for _, id := range []string{rowA, rowB} {
		got, err := repo.GetMembershipByID(ctx, projectID, id)
		if err != nil || got.ProjectContactID != id {
			t.Errorf("GetMembershipByID(%s) = %+v, %v; want that row", id, got, err)
		}
	}
	for name, id := range map[string]string{"a row of another project": rowOther, "an unknown id": unknownRow} {
		var nf *apierror.NotFoundError
		if _, err := repo.GetMembershipByID(ctx, projectID, id); !errors.As(err, &nf) {
			t.Errorf("GetMembershipByID with %s: err = %v, want NotFoundError", name, err)
		}
		planRan := false
		_, err := repo.UpsertWithinRow(ctx, projectID, id, func(context.Context, MembershipWriteContext) (domain.SalesforceMembershipUpsert, domain.UpsertOnboardingStepRequest, error) {
			planRan = true
			return domain.SalesforceMembershipUpsert{}, domain.UpsertOnboardingStepRequest{}, nil
		})
		if !errors.As(err, &nf) || planRan {
			t.Errorf("UpsertWithinRow with %s: err = %v, plan ran = %v; want NotFoundError and no plan", name, err, planRan)
		}
	}

	// The plan is handed exactly the targeted row, and an error from it
	// rolls the transaction back (it is the Salesforce half's failure path).
	stop := errors.New("stop after reading the context")
	var seen *domain.ProjectMembershipRow
	_, err = repo.UpsertWithinRow(ctx, projectID, rowB, func(_ context.Context, wc MembershipWriteContext) (domain.SalesforceMembershipUpsert, domain.UpsertOnboardingStepRequest, error) {
		seen = wc.Existing
		return domain.SalesforceMembershipUpsert{}, domain.UpsertOnboardingStepRequest{}, stop
	})
	if !errors.Is(err, stop) {
		t.Fatalf("err = %v, want the plan's own error", err)
	}
	if seen == nil || seen.ProjectContactID != rowB {
		t.Errorf("plan saw %+v, want row %s", seen, rowB)
	}
}
