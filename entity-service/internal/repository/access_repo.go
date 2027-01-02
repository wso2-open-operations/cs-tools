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

package repository

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
)

// AccessUser is one "user" row matching a caller's email, reduced to what an
// access decision needs.
type AccessUser struct {
	// UserType is the raw user_type_enum label ("INTERNAL", "EXTERNAL",
	// "SYSTEM", "NOT_AVAILABLE"), or "" when the column is NULL.
	UserType string
	Active   bool
}

// registeredContactState is the project_contact.state that grants a customer
// access to a project. The access scope and the profile's grantsCaseAccess both
// use it, so what the profile reports is what is enforced.
const registeredContactState = "REGISTERED"

// AccessRepository reads what decides which projects a caller may see.
type AccessRepository interface {
	// UsersByEmail returns every "user" row with this email (case-insensitive).
	// user.email is not unique -- staging has emails shared across rows -- so
	// the caller must decide how to combine them.
	UsersByEmail(ctx context.Context, email string) ([]AccessUser, error)
	// RegisteredProjectIDs returns the projects this email is a REGISTERED
	// contact of. INVITED/RE-INVITED (not yet accepted) and DEACTIVATED
	// contacts are deliberately excluded: they do not grant access.
	RegisteredProjectIDs(ctx context.Context, email string) ([]string, error)
	// RegisteredProjectIDsExcluding is RegisteredProjectIDs without the projects
	// whose overall closure state is one of closureStates (ClosureStateSuspended,
	// ClosureStateRestricted).
	RegisteredProjectIDsExcluding(ctx context.Context, email string, closureStates []string) ([]string, error)
	// OwnedProjectIDs returns the active projects of every account that is not
	// deleted and names an active INTERNAL user with this email in an account
	// owner column (customer success manager, technical owner, secondary
	// technical owner, account manager, renewal account manager), without the
	// projects whose overall closure state is one of closureStates (none to keep
	// them all).
	OwnedProjectIDs(ctx context.Context, email string, closureStates []string) ([]string, error)
}

// accountOwnerMatch is shared with the user repository's by-id form. The owner
// columns are fixed text here, never a setting, so nothing reaches SQL from outside.
const accountOwnerMatch = `u.id IN (a.customer_success_manager_id, a.technical_owner_id,
	a.secondary_technical_owner_id, a.account_manager_id, a.renewal_account_manager_id)`

// OwnedProjectIDs implements AccessRepository.
func (r *accessRepo) OwnedProjectIDs(ctx context.Context, email string, states []string) ([]string, error) {
	if r.db == nil {
		return nil, r.errNoPool()
	}
	query := `SELECT DISTINCT p.id::TEXT FROM "user" u
		 JOIN account a ON ` + accountOwnerMatch + `
		 JOIN project p ON p.account_id = a.id AND p.is_active IS DISTINCT FROM FALSE
		 WHERE LOWER(u.email) = LOWER($1) AND u.user_type::TEXT = 'INTERNAL'
		   AND u.is_active IS DISTINCT FROM FALSE AND a.deleted_on IS NULL`
	args := []any{email}
	if len(states) > 0 {
		query += excludedClosureStatesPredicate("$2")
		args = append(args, states)
	}
	rows, err := r.db.Query(ctx, query+`
		 ORDER BY 1`, args...)
	if err != nil {
		return nil, fmt.Errorf("access: owned projects: %w", err)
	}
	return scanProjectIDs(rows)
}

type accessRepo struct {
	db *pgxpool.Pool
}

// NewAccessRepository constructs an AccessRepository backed by the given connection pool.
// db may be nil: a deployment with no DB_* configured gets no pool, and the
// deployment-licence route is registered without one (see server.NewRouter).
// Scoping a caller then fails closed rather than dereferencing the nil pool.
func NewAccessRepository(db *pgxpool.Pool) AccessRepository {
	return &accessRepo{db: db}
}

// errNoPool is what both reads return when this service runs without a
// database. Only a user-token caller reaches them — an internal client is
// resolved as unrestricted before any query — so this refuses exactly the
// callers whose scope genuinely cannot be determined.
func (r *accessRepo) errNoPool() error {
	return &apierror.ServiceUnavailableError{Msg: "the caller's access scope cannot be resolved: this deployment has no database configured"}
}

// UsersByEmail implements AccessRepository. user.is_active is nullable; a NULL
// counts as active (only an explicit FALSE deactivates), matching how the
// rest of this schema treats an unset flag.
func (r *accessRepo) UsersByEmail(ctx context.Context, email string) ([]AccessUser, error) {
	if r.db == nil {
		return nil, r.errNoPool()
	}
	rows, err := r.db.Query(ctx,
		`SELECT COALESCE(user_type::TEXT, ''), (is_active IS DISTINCT FROM FALSE)
		 FROM "user" WHERE LOWER(email) = LOWER($1)`, email)
	if err != nil {
		return nil, fmt.Errorf("access: users by email: %w", err)
	}
	defer rows.Close()

	var out []AccessUser
	for rows.Next() {
		var u AccessUser
		if err := rows.Scan(&u.UserType, &u.Active); err != nil {
			return nil, fmt.Errorf("access: scan user: %w", err)
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// RegisteredProjectIDs implements AccessRepository.
func (r *accessRepo) RegisteredProjectIDs(ctx context.Context, email string) ([]string, error) {
	return r.registeredProjectIDs(ctx, email, nil)
}

// RegisteredProjectIDsExcluding implements AccessRepository.
func (r *accessRepo) RegisteredProjectIDsExcluding(ctx context.Context, email string, closureStates []string) ([]string, error) {
	return r.registeredProjectIDs(ctx, email, closureStates)
}

// registeredProjectIDs is the one query behind both. With states it adds the
// closure-state exclusion as a bound parameter, never as text.
func (r *accessRepo) registeredProjectIDs(ctx context.Context, email string, states []string) ([]string, error) {
	if r.db == nil {
		return nil, r.errNoPool()
	}
	query := `SELECT DISTINCT pc.project_id::TEXT FROM project_contact pc
		 JOIN project p ON p.id = pc.project_id AND p.is_active IS DISTINCT FROM FALSE
		 LEFT JOIN account a ON a.id = p.account_id
		 WHERE LOWER(pc.email) = LOWER($1) AND pc.state::TEXT = $2 AND a.deleted_on IS NULL
		   AND ` + linkedMemberUserExists("$1")
	args := []any{email, registeredContactState}
	if len(states) > 0 {
		query += excludedClosureStatesPredicate("$3")
		args = append(args, states)
	}
	rows, err := r.db.Query(ctx, query+`
		 ORDER BY 1`, args...)
	if err != nil {
		return nil, fmt.Errorf("access: registered projects: %w", err)
	}
	return scanProjectIDs(rows)
}

// scanProjectIDs reads a one-column result of project ids and closes it.
func scanProjectIDs(rows pgx.Rows) ([]string, error) {
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("access: scan project id: %w", err)
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// AccountAdminRepository answers whether a caller is an account admin.
// The role has no account column; callers pair it with project membership.
type AccountAdminRepository interface {
	// HoldsAccountAdminRole reports whether an active user with this email
	// holds customer_admin or partner_admin.
	HoldsAccountAdminRole(ctx context.Context, email string) (bool, error)
}

// NewAccountAdminRepository constructs an AccountAdminRepository.
func NewAccountAdminRepository(db *pgxpool.Pool) AccountAdminRepository {
	return &accessRepo{db: db}
}

// HoldsAccountAdminRole implements AccountAdminRepository.
func (r *accessRepo) HoldsAccountAdminRole(ctx context.Context, email string) (bool, error) {
	if r.db == nil {
		return false, r.errNoPool()
	}
	var ok bool
	err := r.db.QueryRow(ctx,
		`SELECT EXISTS (
		   SELECT 1 FROM "user" u
		   JOIN user_role ur ON ur.user_id = u.id
		   JOIN role rl ON rl.id = ur.role_id
		   WHERE LOWER(u.email) = LOWER($1)
		     AND u.is_active IS DISTINCT FROM FALSE
		     AND rl.name IN ('customer_admin', 'partner_admin'))`, email).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("access: account admin role: %w", err)
	}
	return ok, nil
}
