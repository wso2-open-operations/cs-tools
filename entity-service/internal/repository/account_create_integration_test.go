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
	var sfID, createdBy string
	if err := pool.QueryRow(ctx, `SELECT sf_id, created_by FROM account WHERE id = $1`, first.ID).Scan(&sfID, &createdBy); err != nil {
		t.Fatalf("read back: %v", err)
	}
	if !strings.HasPrefix(sfID, domain.InternalSfIDPrefix) || createdBy != creator {
		t.Errorf("sf_id %q created_by %q, want the %s prefix and the creator", sfID, createdBy, domain.InternalSfIDPrefix)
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
	var sfID, typeName string
	var accountID string
	if err := pool.QueryRow(ctx, `SELECT p.sf_id, p.account_id::text, pt.name FROM project p JOIN project_type pt ON pt.id = p.project_type_id WHERE p.id = $1`,
		project.ID).Scan(&sfID, &accountID, &typeName); err != nil {
		t.Fatalf("read back: %v", err)
	}
	if !strings.HasPrefix(sfID, domain.InternalSfIDPrefix) || accountID != account.ID || typeName != domain.InternalProjectTypeName {
		t.Errorf("sf_id %q account %q type %q, want the internal prefix, the account and the Internal App Support type", sfID, accountID, typeName)
	}

	var depName, depType string
	if err := repository.NewScoped(pool).QueryRow(ctx, `SELECT name, type::text FROM deployment WHERE project_id = $1`, project.ID).Scan(&depName, &depType); err != nil {
		t.Fatalf("read the deployment: %v", err)
	}
	if depName != domain.InternalProjectDeploymentName || depType != "PRIMARY_PRODUCTION" {
		t.Errorf("deployment %q of type %q, want a PRIMARY_PRODUCTION %q", depName, depType, domain.InternalProjectDeploymentName)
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

func TestAddInternalMemberIntegration_OnlyInternalUsers(t *testing.T) {
	pool := caseStatsPool(t)
	ctx := repository.WithSystemIdentity(context.Background())
	const creator = "internal-member-test@example.com"
	const typeID = "a7000000-0000-0000-0000-0000000000b1"
	const internalEmail = "internal-member-staff@example.com"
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
	// user_type is derived from roles, so each user gets the role that makes it so.
	for email, roleName := range map[string]string{internalEmail: "internal", externalEmail: "external"} {
		if _, err := pool.Exec(ctx, `INSERT INTO role (id, created_on, updated_on, name)
			SELECT gen_random_uuid(), now(), now(), $1::varchar WHERE NOT EXISTS (SELECT 1 FROM role WHERE name = $1::varchar)`, roleName); err != nil {
			t.Fatalf("seed role: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			WITH u AS (
				INSERT INTO "user" (id, created_on, updated_on, created_by, updated_by, user_name, email, is_active)
				VALUES (gen_random_uuid(), now(), now(), $1, $1, $2, $2, TRUE) RETURNING id)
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

	added, err := members.AddInternalMember(ctx, project.ID, internalEmail, []string{"General Access"}, creator)
	if err != nil {
		t.Fatalf("AddInternalMember: %v", err)
	}
	var state string
	var contactSfID *string
	if err := pool.QueryRow(ctx, `SELECT pc.state::text, ac.sf_id FROM project_contact pc JOIN account_contact ac ON ac.id = pc.account_contact_id WHERE pc.id = $1`,
		added.ProjectContactID).Scan(&state, &contactSfID); err != nil {
		t.Fatalf("read back: %v", err)
	}
	if state != domain.MembershipStateRegistered || contactSfID != nil {
		t.Errorf("state %q contact sf_id %v, want REGISTERED and no Salesforce id", state, contactSfID)
	}

	var validation *apierror.ValidationError
	if _, err := members.AddInternalMember(ctx, project.ID, externalEmail, []string{"General Access"}, creator); !errors.As(err, &validation) {
		t.Errorf("external user: err = %v, want ValidationError", err)
	}
	if _, err := members.AddInternalMember(ctx, project.ID, "nobody@example.com", []string{"General Access"}, creator); !errors.As(err, &validation) {
		t.Errorf("unknown address: err = %v, want ValidationError", err)
	}
	var conflict *apierror.ConflictError
	if _, err := members.AddInternalMember(ctx, project.ID, internalEmail, []string{"General Access"}, creator); !errors.As(err, &conflict) {
		t.Errorf("second add: err = %v, want ConflictError", err)
	}
}
