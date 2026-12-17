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
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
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
	var sfID *string
	var isInternal bool
	var createdBy string
	if err := pool.QueryRow(ctx, `SELECT sf_id, is_internal, created_by FROM account WHERE id = $1`, first.ID).Scan(&sfID, &isInternal, &createdBy); err != nil {
		t.Fatalf("read back: %v", err)
	}
	if sfID != nil || !isInternal || createdBy != creator || !first.IsInternal {
		t.Errorf("sf_id %v is_internal %v created_by %q, want NULL, true and the creator", sfID, isInternal, createdBy)
	}
}

func TestCreateAccountIntegration_RefusesADuplicateName(t *testing.T) {
	pool := caseStatsPool(t)
	const creator = "create-account-dup-test@example.com"
	cleanup := func() { _, _ = pool.Exec(context.Background(), `DELETE FROM account WHERE created_by = $1`, creator) }
	cleanup()
	t.Cleanup(cleanup)
	repo := repository.NewAccountRepository(repository.NewScoped(pool))
	ctx := repository.WithSystemIdentity(context.Background())

	if _, err := repo.CreateAccount(ctx, "Digital Team", creator); err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	// Same name in another case and with spaces around it: still the same name.
	_, err := repo.CreateAccount(ctx, "  digital TEAM ", creator)
	var conflict *apierror.ConflictError
	if !errors.As(err, &conflict) {
		t.Fatalf("a repeated name returned %v, want a ConflictError", err)
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM account WHERE created_by = $1`, creator).Scan(&count); err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 1 {
		t.Errorf("%d accounts stored, want 1", count)
	}
	if _, err := repo.CreateAccount(ctx, "Digital Team 2", creator); err != nil {
		t.Errorf("a different name was refused: %v", err)
	}
}

func TestSearchAccountsIntegration_InternalOnly(t *testing.T) {
	pool := caseStatsPool(t)
	const creator = "search-internal-test@example.com"
	const marker = "InternalOnlyFilterTest"
	cleanup := func() { _, _ = pool.Exec(context.Background(), `DELETE FROM account WHERE created_by = $1`, creator) }
	cleanup()
	t.Cleanup(cleanup)
	repo := repository.NewAccountRepository(repository.NewScoped(pool))
	ctx := repository.WithSystemIdentity(context.Background())

	if _, err := repo.CreateAccount(ctx, marker+" internal", creator); err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO account (id, created_on, updated_on, created_by, updated_by, name, number, sf_id)
		VALUES (gen_random_uuid(), now(), now(), $1, $1, $2, 'ACCT-SRCH-TEST', 'SF-SRCH-TEST')`, creator, marker+" salesforce"); err != nil {
		t.Fatalf("seed account: %v", err)
	}

	search := func(internalOnly bool) []string {
		req := domain.SearchAccountsRequest{
			Pagination: domain.Pagination{Limit: 50},
			Filters:    domain.SearchAccountsFilters{SearchQuery: marker, InternalOnly: internalOnly},
		}
		rows, _, err := repo.SearchAccounts(ctx, req)
		if err != nil {
			t.Fatalf("SearchAccounts: %v", err)
		}
		names := make([]string, 0, len(rows))
		for _, r := range rows {
			names = append(names, r.Name)
		}
		return names
	}
	if got := search(false); len(got) != 2 {
		t.Errorf("without the filter got %v, want both accounts", got)
	}
	if got := search(true); !slices.Equal(got, []string{marker + " internal"}) {
		t.Errorf("with internalOnly got %v, want only the internal account", got)
	}
}

func TestCreateProjectIntegration_OnlyUnderAnAccountWithoutSalesforce(t *testing.T) {
	pool := caseStatsPool(t)
	ctx := repository.WithSystemIdentity(context.Background())
	const creator = "create-project-test@example.com"
	const typeID = "a7000000-0000-0000-0000-0000000000a1"
	const realAccountID = "a7000000-0000-0000-0000-0000000000a2"
	cleanup := func() {
		_, _ = repository.NewScoped(pool).Exec(ctx, `DELETE FROM deployment WHERE created_by = $1`, creator)
		_, _ = pool.Exec(ctx, `DELETE FROM project WHERE created_by = $1`, creator)
		_, _ = pool.Exec(ctx, `DELETE FROM account WHERE created_by = $1`, creator)
		_, _ = pool.Exec(ctx, `DELETE FROM project_type WHERE id = $1`, typeID)
	}
	cleanup()
	t.Cleanup(cleanup)
	if _, err := pool.Exec(ctx, `INSERT INTO project_type (id, created_on, updated_on, created_by, updated_by, name)
		SELECT $1::uuid, now(), now(), $2::varchar, $2::varchar, $3::varchar
		WHERE NOT EXISTS (SELECT 1 FROM project_type WHERE name = $3::varchar)`,
		typeID, creator, domain.InternalProjectTypeName); err != nil {
		t.Fatalf("seed project type: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO account (id, created_on, updated_on, created_by, updated_by, name, number, sf_id)
		VALUES ($1, now(), now(), $2, $2, 'Real', 'ACCT-REAL-TEST', 'SF-REAL-TEST')`, realAccountID, creator); err != nil {
		t.Fatalf("seed account: %v", err)
	}
	repo := repository.NewAccountRepository(repository.NewScoped(pool))
	account, err := repo.CreateAccount(ctx, "Internal", creator)
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}

	project, err := repo.CreateProject(ctx, account.ID, "Platform", "TST-PLAT", creator)
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	var sfID *string
	var typeName, accountID string
	if err := pool.QueryRow(ctx, `SELECT p.sf_id, p.account_id::text, pt.name FROM project p JOIN project_type pt ON pt.id = p.project_type_id WHERE p.id = $1`,
		project.ID).Scan(&sfID, &accountID, &typeName); err != nil {
		t.Fatalf("read back: %v", err)
	}
	if sfID != nil || accountID != account.ID || typeName != domain.InternalProjectTypeName {
		t.Errorf("sf_id %v account %q type %q, want no sf_id, the account and the Internal App Support type", sfID, accountID, typeName)
	}

	var depName, depType string
	if err := repository.NewScoped(pool).QueryRow(ctx, `SELECT name, type::text FROM deployment WHERE project_id = $1`, project.ID).Scan(&depName, &depType); err != nil {
		t.Fatalf("read the deployment: %v", err)
	}
	if depName != domain.InternalProjectDeploymentName || depType != "PRIMARY_PRODUCTION" {
		t.Errorf("deployment %q of type %q, want a PRIMARY_PRODUCTION %q", depName, depType, domain.InternalProjectDeploymentName)
	}

	// The existing GETs return the new rows with no change: nothing filters on a Salesforce id.
	gotAccount, err := repo.GetAccountByID(ctx, account.ID)
	if err != nil || gotAccount.Name != "Internal" {
		t.Errorf("GetAccountByID = %+v, %v, want the created account", gotAccount, err)
	}
	gotProject, err := repository.NewProjectRepository(repository.NewScoped(pool)).GetProjectByID(ctx, project.ID, repository.SearchScope{Unrestricted: true})
	if err != nil || gotProject.Key != "TST-PLAT" || gotProject.Account.ID != account.ID {
		t.Errorf("GetProjectByID = key %q account %q, err %v, want the created project under its account", gotProject.Key, gotProject.Account.ID, err)
	}

	var conflict *apierror.ConflictError
	if _, err := repo.CreateProject(ctx, account.ID, "Again", "TST-PLAT", creator); !errors.As(err, &conflict) {
		t.Errorf("duplicate key: err = %v, want ConflictError", err)
	}
	var notFound *apierror.NotFoundError
	if _, err := repo.CreateProject(ctx, realAccountID, "Sneaky", "TST-REAL", creator); !errors.As(err, &notFound) {
		t.Errorf("account with a Salesforce record: err = %v, want NotFoundError", err)
	}
	var deployments int
	if err := repository.NewScoped(pool).QueryRow(ctx, `SELECT count(*) FROM deployment WHERE created_by = $1`, creator).Scan(&deployments); err != nil || deployments != 1 {
		t.Errorf("deployments = %d (err %v), want only the one of the created project", deployments, err)
	}
}

func TestInviteInternalMemberIntegration(t *testing.T) {
	pool := caseStatsPool(t)
	ctx := repository.WithSystemIdentity(context.Background())
	const creator = "internal-member-test@example.com"
	const typeID = "a7000000-0000-0000-0000-0000000000b1"
	const newEmail = "internal-member-new@example.com"
	const externalEmail = "internal-member-customer@example.com"
	cleanup := func() {
		_, _ = repository.NewScoped(pool).Exec(ctx, `DELETE FROM deployment WHERE created_by = $1`, creator)
		_, _ = pool.Exec(ctx, `DELETE FROM project WHERE created_by = $1`, creator)
		_, _ = pool.Exec(ctx, `DELETE FROM account WHERE created_by = $1`, creator)
		_, _ = pool.Exec(ctx, `DELETE FROM user_role WHERE user_id IN (SELECT id FROM "user" WHERE created_by = $1)`, creator)
		_, _ = pool.Exec(ctx, `DELETE FROM "user" WHERE created_by = $1`, creator)
		_, _ = pool.Exec(ctx, `DELETE FROM project_type WHERE id = $1`, typeID)
	}
	cleanup()
	t.Cleanup(cleanup)
	if _, err := pool.Exec(ctx, `INSERT INTO project_type (id, created_on, updated_on, created_by, updated_by, name)
		SELECT $1::uuid, now(), now(), $2::varchar, $2::varchar, $3::varchar
		WHERE NOT EXISTS (SELECT 1 FROM project_type WHERE name = $3::varchar)`,
		typeID, creator, domain.InternalProjectTypeName); err != nil {
		t.Fatalf("seed project type: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO role (id, created_on, updated_on, name)
		SELECT gen_random_uuid(), now(), now(), n FROM unnest(ARRAY['internal', 'customer_admin', 'partner_admin']) n
		WHERE NOT EXISTS (SELECT 1 FROM role WHERE name = n)`); err != nil {
		t.Fatalf("seed roles: %v", err)
	}
	// user_type is derived from roles, so the existing user gets the role that makes it so.
	for email, roleName := range map[string]string{externalEmail: "external"} {
		if _, err := pool.Exec(ctx, `INSERT INTO role (id, created_on, updated_on, name)
			SELECT gen_random_uuid(), now(), now(), $1::varchar WHERE NOT EXISTS (SELECT 1 FROM role WHERE name = $1::varchar)`, roleName); err != nil {
			t.Fatalf("seed role: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			WITH u AS (
				INSERT INTO "user" (id, created_on, updated_on, created_by, updated_by, user_name, email, is_active, first_name)
				VALUES (gen_random_uuid(), now(), now(), $1, $1, $2, $2, TRUE, 'Real') RETURNING id)
			INSERT INTO user_role (id, created_on, updated_on, user_id, role_id)
			SELECT gen_random_uuid(), now(), now(), u.id, r.id FROM u, role r WHERE r.name = $3`, creator, email, roleName); err != nil {
			t.Fatalf("seed user: %v", err)
		}
	}
	accounts := repository.NewAccountRepository(repository.NewScoped(pool))
	account, err := accounts.CreateAccount(ctx, "Internal", creator)
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	project, err := accounts.CreateProject(ctx, account.ID, "Platform", "TST-MEM", creator)
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	members := repository.NewInternalMembershipRepository(repository.NewScoped(pool))

	if internal, err := members.IsInternalProject(ctx, project.ID); err != nil || !internal {
		t.Fatalf("IsInternalProject = %v, %v, want true", internal, err)
	}

	domains, err := members.AllowedInvitationDomains(ctx)
	if err != nil || !slices.Contains(domains, "wso2.com") {
		t.Fatalf("AllowedInvitationDomains = %v, %v, want it to list wso2.com", domains, err)
	}

	invite := func(email string) (domain.InternalMember, error) {
		return members.InviteInternalMember(ctx, domain.InternalInvite{
			ProjectID: project.ID, Email: email, FirstName: "Typed", Groups: []string{"General Access"}, Actor: creator,
		})
	}

	// An address with no user yet: a user is made and marked internal.
	added, err := invite(newEmail)
	if err != nil {
		t.Fatalf("InviteInternalMember: %v", err)
	}
	var state, userType string
	var contactSfID *string
	var userActive bool
	if err := pool.QueryRow(ctx, `SELECT pc.state::text, ac.sf_id, u.user_type::text, u.is_active
		FROM project_contact pc JOIN account_contact ac ON ac.id = pc.account_contact_id JOIN "user" u ON u.id = $2
		WHERE pc.id = $1`, added.ProjectContactID, added.UserID).Scan(&state, &contactSfID, &userType, &userActive); err != nil {
		t.Fatalf("read back: %v", err)
	}
	if state != domain.MembershipStateRegistered || contactSfID != nil || userType != "INTERNAL" || !userActive {
		t.Errorf("state %q contact sf_id %v user_type %q active %v, want REGISTERED, no Salesforce id, INTERNAL, active", state, contactSfID, userType, userActive)
	}

	// A new user is stored with the typed name, so that is what the member reports.
	if added.FirstName != "Typed" {
		t.Errorf("new user's reported first name = %q, want the typed one", added.FirstName)
	}

	// An existing external user is invited too, and becomes internal.
	external, err := invite(externalEmail)
	if err != nil {
		t.Fatalf("invite an existing external user: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT user_type::text FROM "user" WHERE id = $1`, external.UserID).Scan(&userType); err != nil || userType != "INTERNAL" {
		t.Errorf("existing user's user_type = %q, %v, want INTERNAL", userType, err)
	}

	// Their own name is kept, not replaced by the typed one.
	var firstName string
	if err := pool.QueryRow(ctx, `SELECT first_name FROM "user" WHERE id = $1`, external.UserID).Scan(&firstName); err != nil || firstName != "Real" {
		t.Errorf("existing user's first_name = %q, %v, want it left as Real", firstName, err)
	}

	// The member reports the stored name, not the typed one, so the invitation email greets them by it.
	if external.FirstName != "Real" {
		t.Errorf("existing user's reported first name = %q, want the stored one (Real)", external.FirstName)
	}

	// An integration user cannot be invited.
	const systemEmail = "internal-member-system@example.com"
	if _, err := pool.Exec(ctx, `INSERT INTO "user" (id, created_on, updated_on, created_by, updated_by, user_name, email, is_active, is_system_user)
		VALUES (gen_random_uuid(), now(), now(), $1, $1, $2, $2, TRUE, TRUE)`, creator, systemEmail); err != nil {
		t.Fatalf("seed system user: %v", err)
	}
	var invalid *apierror.ValidationError
	if _, err := invite(systemEmail); !errors.As(err, &invalid) {
		t.Errorf("invite an integration user: err = %v, want ValidationError", err)
	}

	// Two users can share an email; the one whose user_name is the address is who is invited.
	const sharedEmail = "internal-member-shared@example.com"
	var loginID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO "user" (id, created_on, updated_on, created_by, updated_by, user_name, email, is_active)
		VALUES (gen_random_uuid(), now(), now(), $1, $1, $2, $2, TRUE),
		       (gen_random_uuid(), now(), now(), $1, $1, 'internal-member-shared-other', $2, TRUE)
		RETURNING id::text`, creator, sharedEmail).Scan(&loginID); err != nil {
		t.Fatalf("seed users sharing an email: %v", err)
	}
	if shared, err := invite(sharedEmail); err != nil || shared.UserID != loginID {
		t.Errorf("invite an address two users share: user %q, err %v, want the one named by it (%s)", shared.UserID, err, loginID)
	}

	// With no user named by the address, the one user holding it as an email is invited
	// and left as it is, whatever name was typed.
	const emailOnly = "internal-member-emailonly@example.com"
	var emailOnlyID, emailOnlyFirst string
	if err := pool.QueryRow(ctx, `
		INSERT INTO "user" (id, created_on, updated_on, created_by, updated_by, user_name, email, is_active, first_name)
		VALUES (gen_random_uuid(), now(), now(), $1, $1, 'internal-member-emailonly-login', $2, TRUE, 'Stored')
		RETURNING id::text, first_name`, creator, emailOnly).Scan(&emailOnlyID, &emailOnlyFirst); err != nil {
		t.Fatalf("seed email-only user: %v", err)
	}
	if got, err := invite(emailOnly); err != nil || got.UserID != emailOnlyID {
		t.Errorf("invite by stored email: user %q, err %v, want %s", got.UserID, err, emailOnlyID)
	}
	if err := pool.QueryRow(ctx, `SELECT first_name FROM "user" WHERE id = $1`, emailOnlyID).Scan(&emailOnlyFirst); err != nil || emailOnlyFirst != "Stored" {
		t.Errorf("email-matched user's first_name = %q, %v, want it left as Stored", emailOnlyFirst, err)
	}

	// An integration user found only by email is refused and not changed.
	const systemByEmail = "internal-member-sysemail@example.com"
	if _, err := pool.Exec(ctx, `INSERT INTO "user" (id, created_on, updated_on, created_by, updated_by, user_name, email, is_active, is_system_user)
		VALUES (gen_random_uuid(), now(), now(), $1, $1, 'internal-member-sysemail-login', $2, TRUE, TRUE)`, creator, systemByEmail); err != nil {
		t.Fatalf("seed system user: %v", err)
	}
	if _, err := invite(systemByEmail); !errors.As(err, &invalid) {
		t.Errorf("invite an integration user by email: err = %v, want ValidationError", err)
	}
	var stillSystem bool
	if err := pool.QueryRow(ctx, `SELECT is_system_user FROM "user" WHERE email = $1`, systemByEmail).Scan(&stillSystem); err != nil || !stillSystem {
		t.Errorf("integration user's flag = %v, %v, want it unchanged", stillSystem, err)
	}

	var conflict *apierror.ConflictError
	if _, err := invite(newEmail); !errors.As(err, &conflict) {
		t.Errorf("second invite: err = %v, want ConflictError", err)
	}

	// After a deactivation the same person is added again. A user switched off on
	// purpose is refused until they are reactivated, and adding never reactivates.
	if _, err := pool.Exec(ctx, `UPDATE project_contact SET state = 'DEACTIVATED' WHERE id = $1`, added.ProjectContactID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE "user" SET is_active = FALSE WHERE id = $1`, added.UserID); err != nil {
		t.Fatal(err)
	}
	if _, err := invite(newEmail); !errors.As(err, &invalid) {
		t.Errorf("re-add of a deactivated user: err = %v, want ValidationError", err)
	}
	if err := pool.QueryRow(ctx, `SELECT is_active FROM "user" WHERE id = $1`, added.UserID).Scan(&userActive); err != nil || userActive {
		t.Errorf("user active = %v, %v, want still false", userActive, err)
	}
	if _, err := pool.Exec(ctx, `UPDATE "user" SET is_active = TRUE WHERE id = $1`, added.UserID); err != nil {
		t.Fatal(err)
	}
	again, err := invite(newEmail)
	if err != nil || again.State != domain.MembershipStateRegistered || again.ProjectContactID != added.ProjectContactID {
		t.Errorf("re-add = %+v, %v, want the same contact REGISTERED", again, err)
	}

	// Groups can be replaced; Admin is the project's ADMIN role and never an account-level role.
	roleHeld := func(role string) bool {
		var held bool
		if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM user_role ur JOIN role r ON r.id = ur.role_id WHERE ur.user_id = $1 AND r.name = $2)`,
			added.UserID, role).Scan(&held); err != nil {
			t.Fatal(err)
		}
		return held
	}
	if _, err := members.SetInternalMemberGroups(ctx, project.ID, newEmail, []string{"General Access", "Admin"}, creator); err != nil {
		t.Fatalf("SetInternalMemberGroups: %v", err)
	}
	if admin, err := members.IsProjectAdmin(ctx, project.ID, strings.ToUpper(newEmail)); err != nil || !admin {
		t.Errorf("an Admin member: IsProjectAdmin = %v, %v, want true", admin, err)
	}
	if roleHeld("customer_admin") || roleHeld("partner_admin") {
		t.Error("an Admin member of an internal project must not hold an account-level admin role")
	}
	if _, err := members.SetInternalMemberGroups(ctx, project.ID, newEmail, []string{"General Access"}, creator); err != nil {
		t.Fatalf("dropping Admin: %v", err)
	}
	if admin, err := members.IsProjectAdmin(ctx, project.ID, newEmail); err != nil || admin {
		t.Errorf("after dropping Admin: IsProjectAdmin = %v, %v, want false", admin, err)
	}
	if roleHeld("customer_admin") || roleHeld("partner_admin") {
		t.Error("account-level admin roles must stay unchanged")
	}
	var notFound *apierror.NotFoundError
	if _, err := members.SetInternalMemberGroups(ctx, project.ID, "nobody@example.com", nil, creator); !errors.As(err, &notFound) {
		t.Errorf("unknown contact: err = %v, want NotFoundError", err)
	}
	if _, err := members.DeactivateInternalMember(ctx, project.ID, newEmail, creator); err != nil {
		t.Fatalf("DeactivateInternalMember: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT state::text FROM project_contact WHERE id = $1`, added.ProjectContactID).Scan(&state); err != nil || state != domain.MembershipStateDeactivated {
		t.Errorf("state = %q, %v, want DEACTIVATED", state, err)
	}
	// Brought back, then left as a contact still INVITED (as one added before
	// people were registered on being added), which the registration below accepts.
	if _, err := invite(newEmail); err != nil {
		t.Fatalf("re-add after deactivation: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE project_contact SET state = 'INVITED' WHERE id = $1`, added.ProjectContactID); err != nil {
		t.Fatal(err)
	}

	// Signing in registers the outstanding invitations, and only those.
	registration := repository.NewMembershipRegistrationRepository(pool)
	registered, err := registration.RegisterInternalMemberships(ctx, strings.ToUpper(newEmail))
	if err != nil || len(registered) != 1 || registered[0].ProjectContactID != added.ProjectContactID || registered[0].ProjectKey != "TST-MEM" {
		t.Fatalf("RegisterInternalMemberships = %+v, %v, want the re-invited contact", registered, err)
	}
	if err := pool.QueryRow(ctx, `SELECT state::text FROM project_contact WHERE id = $1`, added.ProjectContactID).Scan(&state); err != nil || state != domain.MembershipStateRegistered {
		t.Errorf("state = %q, %v, want REGISTERED", state, err)
	}
	if again, err := registration.RegisterInternalMemberships(ctx, newEmail); err != nil || len(again) != 0 {
		t.Errorf("second registration = %+v, %v, want nothing", again, err)
	}
}
