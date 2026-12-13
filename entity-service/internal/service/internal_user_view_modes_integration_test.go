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
// An internal person who is a contact on one project, through the customer
// portal with view modes on: the real access service, the real case service
// and row-level security. "my" is a customer on the contact project only;
// "all" is staff; the CSM portal's staff closure is unchanged. Run as the
// application role (csm_app, row-level security enforced). Skipped unless
// ENTITY_TEST_DATABASE_URL is set.
//
//	ENTITY_TEST_DATABASE_URL=postgres://... go test ./internal/service/ -run InternalUserViewModes

package service

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/auth"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

const (
	ivmAccountID   = "1e1f0000-0000-4000-8000-000000000001"
	ivmContactID   = "1e1f0000-0000-4000-8000-000000000002"
	ivmContactProj = "1e1f0000-0000-4000-8000-000000000003"
	ivmOtherProj   = "1e1f0000-0000-4000-8000-000000000004"
	ivmUserID      = "1e1f0000-0000-4000-8000-000000000005"
	ivmOwnedAcctID = "1e1f0000-0000-4000-8000-000000000006"
	ivmContactCase = "1e1f0000-0000-4000-8000-000000000011"
	ivmOtherCase   = "1e1f0000-0000-4000-8000-000000000012"
	ivmEmail       = "ivm-staff@test.local"

	ivmCustomerPortalClient = "ivm-customer-portal"
	ivmCSMPortalClient      = "ivm-csm-portal"
)

func ivmPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("ENTITY_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("ENTITY_TEST_DATABASE_URL is not set; skipping the live-database tests")
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// seedInternalUserViewModes: one internal person, a registered contact of one
// project only, with a case in that project (Solution Proposed, with a work
// note) and a case in another project they are not a contact of.
func seedInternalUserViewModes(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	ctx := repository.WithSystemIdentity(context.Background())
	scoped := repository.NewScoped(pool)
	cases := `('` + ivmContactCase + `','` + ivmOtherCase + `')`

	cleanup := func() {
		for _, stmt := range []string{
			`DELETE FROM work_item_activity WHERE work_item_id IN ` + cases,
			`DELETE FROM comment WHERE work_item_id IN ` + cases,
			`DELETE FROM "case" WHERE id IN ` + cases,
			`DELETE FROM work_item WHERE id IN ` + cases,
		} {
			_, _ = scoped.Exec(ctx, stmt)
		}
		_, _ = pool.Exec(ctx, `DELETE FROM project_contact WHERE project_id IN ($1, $2)`, ivmContactProj, ivmOtherProj)
		_, _ = pool.Exec(ctx, `DELETE FROM project WHERE id IN ($1, $2)`, ivmContactProj, ivmOtherProj)
		_, _ = pool.Exec(ctx, `DELETE FROM account_contact WHERE id = $1`, ivmContactID)
		_, _ = pool.Exec(ctx, `DELETE FROM account WHERE id IN ($1, $2)`, ivmAccountID, ivmOwnedAcctID)
		_, _ = pool.Exec(ctx, `DELETE FROM user_role WHERE user_id = $1`, ivmUserID)
		_, _ = pool.Exec(ctx, `DELETE FROM "user" WHERE id = $1`, ivmUserID)
	}
	cleanup()
	t.Cleanup(cleanup)

	mustExec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("seed (%.80s): %v", sql, err)
		}
	}
	mustExecScoped := func(sql string, args ...any) {
		t.Helper()
		if _, err := scoped.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("seed scoped (%.80s): %v", sql, err)
		}
	}
	now := time.Now().UTC()

	mustExec(`INSERT INTO account (id, created_on, updated_on, created_by, updated_by, name, number, sf_id)
		VALUES ($1, $2, $2, 'test', 'test', 'View Modes Test Account', 'IVM-ACC-1', 'sf-ivm-acc-1')`, ivmAccountID, now)
	mustExec(`INSERT INTO account_contact (id, created_on, updated_on, created_by, updated_by, user_name, account_id)
		VALUES ($1, $2, $2, 'test', 'test', 'View Modes Test Contact', $3)`, ivmContactID, now, ivmAccountID)
	mustExec(`INSERT INTO project (id, created_on, updated_on, created_by, updated_by, key, sf_id, account_id)
		VALUES ($1, $2, $2, 'test', 'test', 'IVMA', 'sf-ivma', $3), ($4, $2, $2, 'test', 'test', 'IVMB', 'sf-ivmb', $3)`,
		ivmContactProj, now, ivmAccountID, ivmOtherProj)
	mustExec(`INSERT INTO project_contact (id, created_on, updated_on, created_by, updated_by, email, account_contact_id, project_id, state)
		VALUES (gen_random_uuid(), $1, $1, 'test', 'test', $2, $3, $4, 'REGISTERED')`, now, ivmEmail, ivmContactID, ivmContactProj)
	// user_type is derived from the user's roles, so staff need the internal role.
	mustExec(`INSERT INTO "user" (id, created_on, updated_on, user_name, first_name, last_name, email)
		VALUES ($1, $2, $2, 'ivm-staff', 'Jane', 'Doe', $3)`, ivmUserID, now, ivmEmail)
	mustExec(`INSERT INTO role (id, created_on, updated_on, created_by, updated_by, name)
		VALUES (gen_random_uuid(), $1, $1, 'test', 'test', 'internal') ON CONFLICT (name) DO NOTHING`, now)
	mustExec(`INSERT INTO user_role (id, created_on, updated_on, created_by, updated_by, user_id, role_id)
		SELECT gen_random_uuid(), $1, $1, 'test', 'test', $2, id FROM role WHERE name = 'internal'`, now, ivmUserID)

	workItem := func(id, number, projectID string) {
		mustExecScoped(`INSERT INTO work_item (id, created_on, updated_on, created_by, updated_by, number, wso2_id, subject, type, project_id)
			VALUES ($1, $2, $2, 'test', 'test', $3, $4, 'view modes integration test fixture', 'CASE'::work_item_type_enum, $5)`,
			id, now, number, "WSO2-"+number, projectID)
		mustExecScoped(`INSERT INTO "case" (id, state) VALUES ($1, 'SOLUTION_PROPOSED')`, id)
	}
	workItem(ivmContactCase, "IVM-CASE-A", ivmContactProj)
	workItem(ivmOtherCase, "IVM-CASE-B", ivmOtherProj)
	mustExecScoped(`INSERT INTO comment (id, created_on, created_by, type, work_item_id, content)
		VALUES (gen_random_uuid(), $1, 'test', 'WORK_NOTE'::comment_type_enum, $2, 'internal note')`, now, ivmContactCase)
}

func ivmAccessService(pool *pgxpool.Pool) AccessService {
	return NewAccessService(repository.NewAccessRepository(pool), AccessClientConfig{
		CustomerPortalBackendClientID: ivmCustomerPortalClient,
		CSMPortalBackendClientID:      ivmCSMPortalClient,
		CSMPortalUserDomain:           "test.local",
		ViewModesEnabled:              true,
	})
}

// ivmContext is the request context the identity middleware leaves behind:
// the person's token, the verified identity, and the scope resolved from it.
func ivmContext(t *testing.T, access AccessService, clientID, view string) context.Context {
	t.Helper()
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, ivmEmail))
	ctx = auth.WithIdentity(ctx, auth.Identity{Validated: true, ClientID: clientID, UserEmail: ivmEmail, PortalView: view})
	scope, err := access.ResolveScope(ctx)
	if err != nil {
		t.Fatalf("resolve scope (%s, view %q): %v", clientID, view, err)
	}
	return repository.WithCallerIdentity(ctx, scope)
}

func ivmCount(t *testing.T, ctx context.Context, scoped *repository.Scoped, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := scoped.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
		t.Fatalf("count (%.60s): %v", sql, err)
	}
	return n
}

func TestInternalUserViewModes_MyIsACustomerOnContactProjectsAllIsStaff(t *testing.T) {
	pool := ivmPool(t)
	seedInternalUserViewModes(t, pool)
	scoped := repository.NewScoped(pool)
	access := ivmAccessService(pool)

	const visibleCases = `SELECT count(*) FROM work_item WHERE id IN ('` + ivmContactCase + `','` + ivmOtherCase + `')`
	const visibleWorkNotes = `SELECT count(*) FROM comment WHERE type = 'WORK_NOTE'::comment_type_enum AND work_item_id = '` + ivmContactCase + `'`

	for _, tc := range []struct {
		name                     string
		view                     string
		wantCases, wantWorkNotes int
	}{
		{"my sees the contact project only, without work notes", "my", 1, 0},
		{"no view is the same as my", "", 1, 0},
		{"all sees every project and the work notes", "all", 2, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := ivmContext(t, access, ivmCustomerPortalClient, tc.view)
			if got := ivmCount(t, ctx, scoped, visibleCases); got != tc.wantCases {
				t.Errorf("visible cases = %d, want %d", got, tc.wantCases)
			}
			if got := ivmCount(t, ctx, scoped, visibleWorkNotes); got != tc.wantWorkNotes {
				t.Errorf("visible work notes = %d, want %d", got, tc.wantWorkNotes)
			}
		})
	}
}

func TestInternalUserViewModes_ClosingFollowsTheView(t *testing.T) {
	pool := ivmPool(t)
	seedInternalUserViewModes(t, pool)
	scoped := repository.NewScoped(pool)
	access := ivmAccessService(pool)
	svc := NewCaseService(repository.NewCaseRepository(scoped), repository.NewUserRepository(pool), nil, access, repository.NewProjectContactRepository(pool))
	closed := domain.CaseStateClosed

	t.Run("my closes the case they are a contact of as a customer, with no resolution fields", func(t *testing.T) {
		ctx := ivmContext(t, access, ivmCustomerPortalClient, "my")
		if _, err := svc.UpdateCase(ctx, domain.UpdateCaseRequest{ID: ivmContactCase, State: &closed}); err != nil {
			t.Fatalf("UpdateCase: %v", err)
		}
		if got := crRecordState(t, scoped, ivmContactCase); got != "CLOSED" {
			t.Errorf("state = %q, want CLOSED", got)
		}
	})

	t.Run("my cannot touch a case on a project they are not a contact of", func(t *testing.T) {
		ctx := ivmContext(t, access, ivmCustomerPortalClient, "my")
		_, err := svc.UpdateCase(ctx, domain.UpdateCaseRequest{ID: ivmOtherCase, State: &closed})
		var notFound *apierror.NotFoundError
		if !errors.As(err, &notFound) {
			t.Fatalf("err = %v, want a NotFoundError: the case is not visible to a customer of another project", err)
		}
		if got := crRecordState(t, scoped, ivmOtherCase); got != "SOLUTION_PROPOSED" {
			t.Errorf("state = %q, want it unchanged", got)
		}
	})

	t.Run("all keeps today's rule: staff close a project they are not a contact of from the CSM portal", func(t *testing.T) {
		ctx := ivmContext(t, access, ivmCustomerPortalClient, "all")
		_, err := svc.UpdateCase(ctx, domain.UpdateCaseRequest{ID: ivmOtherCase, State: &closed})
		var forbidden *apierror.ForbiddenError
		if !errors.As(err, &forbidden) {
			t.Fatalf("err = %v, want a ForbiddenError", err)
		}
	})

	t.Run("the CSM portal still needs the staff resolution fields", func(t *testing.T) {
		ctx := ivmContext(t, access, ivmCSMPortalClient, "my")
		_, err := svc.UpdateCase(ctx, domain.UpdateCaseRequest{ID: ivmOtherCase, State: &closed})
		var invalid *apierror.ValidationError
		if !errors.As(err, &invalid) {
			t.Fatalf("err = %v, want a ValidationError asking for the resolution fields", err)
		}
	})
}

func TestInternalUserViewModes_OwnedSeesTheOwnedAccountsProjectsAsACustomer(t *testing.T) {
	pool := ivmPool(t)
	seedInternalUserViewModes(t, pool)
	scoped := repository.NewScoped(pool)
	access := ivmAccessService(pool)
	ctx := repository.WithSystemIdentity(context.Background())

	// The person owns a second account, which holds the project they are not a
	// contact of; the account of their contact project is not theirs.
	now := time.Now().UTC()
	if _, err := pool.Exec(ctx, `INSERT INTO account (id, created_on, updated_on, created_by, updated_by, name, number, sf_id, technical_owner_id)
		VALUES ($1, $2, $2, 'test', 'test', 'View Modes Owned Account', 'IVM-ACC-2', 'sf-ivm-acc-2', $3)`, ivmOwnedAcctID, now, ivmUserID); err != nil {
		t.Fatalf("seed owned account: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE project SET account_id = $1 WHERE id = $2`, ivmOwnedAcctID, ivmOtherProj); err != nil {
		t.Fatalf("move project: %v", err)
	}

	const visibleCases = `SELECT count(*) FROM work_item WHERE id = $1`
	const visibleWorkNotes = `SELECT count(*) FROM comment WHERE type = 'WORK_NOTE'::comment_type_enum AND work_item_id = $1`

	owned := ivmContext(t, access, ivmCustomerPortalClient, "owned")
	if got := ivmCount(t, owned, scoped, visibleCases, ivmOtherCase); got != 1 {
		t.Errorf("owned: the owned account's case is visible %d times, want 1", got)
	}
	if got := ivmCount(t, owned, scoped, visibleCases, ivmContactCase); got != 0 {
		t.Errorf("owned: a contact-only project's case is visible %d times, want 0", got)
	}
	if got := ivmCount(t, owned, scoped, visibleWorkNotes, ivmContactCase); got != 0 {
		t.Errorf("owned: work notes visible %d times, want 0", got)
	}

	my := ivmContext(t, access, ivmCustomerPortalClient, "my")
	if got := ivmCount(t, my, scoped, visibleCases, ivmContactCase); got != 1 {
		t.Errorf("my: the contact project's case is visible %d times, want 1", got)
	}
	if got := ivmCount(t, my, scoped, visibleCases, ivmOtherCase); got != 0 {
		t.Errorf("my: an owned-only project's case is visible %d times, want 0", got)
	}
}

// The owned view reads, but every write fails in the database whatever the
// request-level check does: here a write goes straight through the scoped
// repository, as a handler that slipped past the check would.
func TestInternalUserViewModes_OwnedCannotWrite(t *testing.T) {
	pool := ivmPool(t)
	seedInternalUserViewModes(t, pool)
	scoped := repository.NewScoped(pool)
	access := ivmAccessService(pool)
	ctx := repository.WithSystemIdentity(context.Background())
	now := time.Now().UTC()
	if _, err := pool.Exec(ctx, `INSERT INTO account (id, created_on, updated_on, created_by, updated_by, name, number, sf_id, technical_owner_id)
		VALUES ($1, $2, $2, 'test', 'test', 'View Modes Owned Account', 'IVM-ACC-2', 'sf-ivm-acc-2', $3)`, ivmOwnedAcctID, now, ivmUserID); err != nil {
		t.Fatalf("seed owned account: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE project SET account_id = $1 WHERE id = $2`, ivmOwnedAcctID, ivmOtherProj); err != nil {
		t.Fatalf("move project: %v", err)
	}

	owned := ivmContext(t, access, ivmCustomerPortalClient, "owned")
	if got := ivmCount(t, owned, scoped, `SELECT count(*) FROM work_item WHERE id = $1`, ivmOtherCase); got != 1 {
		t.Fatalf("owned: the owned case is visible %d times, want 1", got)
	}
	_, err := scoped.Exec(owned, `UPDATE work_item SET subject = 'changed by an owner' WHERE id = $1`, ivmOtherCase)
	if !repository.IsReadOnlyViolation(err) {
		t.Errorf("owned: write error = %v, want a read-only violation", err)
	}

	// The same person in "my" is a customer on their contact project and may write there.
	my := ivmContext(t, access, ivmCustomerPortalClient, "my")
	if _, err := scoped.Exec(my, `UPDATE work_item SET subject = 'changed as a customer' WHERE id = $1`, ivmContactCase); err != nil {
		t.Errorf("my: write on a contact project failed: %v", err)
	}
}

func TestInternalUserViewModes_NoContactRecordMeansAnEmptyMyView(t *testing.T) {
	pool := ivmPool(t)
	seedInternalUserViewModes(t, pool)
	if _, err := pool.Exec(repository.WithSystemIdentity(context.Background()),
		`DELETE FROM project_contact WHERE email = $1`, ivmEmail); err != nil {
		t.Fatalf("remove the contact: %v", err)
	}
	scoped := repository.NewScoped(pool)
	access := ivmAccessService(pool)

	const visibleCases = `SELECT count(*) FROM work_item WHERE id IN ('` + ivmContactCase + `','` + ivmOtherCase + `')`
	if got := ivmCount(t, ivmContext(t, access, ivmCustomerPortalClient, "my"), scoped, visibleCases); got != 0 {
		t.Errorf("my without a contact record sees %d cases, want 0 (what a customer with no projects sees)", got)
	}
	if got := ivmCount(t, ivmContext(t, access, ivmCustomerPortalClient, "all"), scoped, visibleCases); got != 2 {
		t.Errorf("all keeps the staff scope: sees %d cases, want 2", got)
	}
}
