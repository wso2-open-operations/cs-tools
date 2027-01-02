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
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// setViewerProjectIDsSQL caches the external caller's registered project ids
// in app.viewer_project_ids (read by is_project_member, migration 0152).
// The email is NULLIF'd so an empty ViewerEmail matches no contact and the
// array falls back to '{}' (fail closed), the same guard is_project_member
// applies when it reads app.viewer_email. Shared by setCallerIdentity and
// queueIdentity so the two paths cannot drift.
//
// A membership counts only when it names the caller (linkedMemberUserExists):
// its address matches AND its account_contact is linked to an active user with
// that same address.
var setViewerProjectIDsSQL = viewerProjectIDsSQL("")

// Overall closure states (project.wso2_closure_state) a caller's scope can leave out.
const (
	ClosureStateSuspended  = "SUSPENDED"
	ClosureStateRestricted = "RESTRICTED"
)

// excludedClosureStatesPredicate is the one predicate that says a project is out
// of a customer's reach because of its closure state; $N is a text[] of states. A
// project with no state is never excluded.
func excludedClosureStatesPredicate(param string) string {
	return ` AND (p.wso2_closure_state IS NULL OR p.wso2_closure_state::TEXT <> ALL(` + param + `::text[]))`
}

// setViewerProjectIDsExcludingSQL is setViewerProjectIDsSQL for a request whose
// scope leaves some closure states out (SearchScope.ExcludedClosureStates): the
// same membership rule plus the project's overall closure state not being in $2,
// so row level security hides those projects' rows exactly as the project list in
// the scope does.
var setViewerProjectIDsExcludingSQL = viewerProjectIDsSQL(excludedClosureStatesPredicate("$2"))

func viewerProjectIDsSQL(extra string) string {
	return `SELECT set_config('app.viewer_project_ids', COALESCE((
	SELECT array_agg(pc.project_id)::text FROM project_contact pc
	JOIN project p ON p.id = pc.project_id AND p.is_active IS DISTINCT FROM FALSE
	LEFT JOIN account a ON a.id = p.account_id
	WHERE LOWER(pc.email) = LOWER(NULLIF($1, '')) AND pc.state = 'REGISTERED' AND a.deleted_on IS NULL
	  AND ` + linkedMemberUserExists(`NULLIF($1, '')`) + extra + `
), '{}'), true)`
}

// viewerProjectIDsStatement returns the statement that sets
// app.viewer_project_ids for scope. Shared by setCallerIdentity and
// queueIdentity so the two paths cannot drift.
func viewerProjectIDsStatement(scope SearchScope) (string, []any) {
	switch {
	case scope.Unrestricted && scope.ReadOnly:
		// Sees every project but may change nothing: the same read-only
		// transaction as below, with no project list to restrict by.
		return "SELECT set_config('app.viewer_project_ids', '{}', true), set_config('transaction_read_only', 'on', true)", nil
	case scope.Unrestricted:
		return "SELECT set_config('app.viewer_project_ids', '{}', true)", nil
	case scope.ReadOnly:
		// The owned projects were already resolved into ProjectIDs, from the
		// database, so no second query is needed. The same statement makes the
		// transaction read only: every write then fails (SQLSTATE 25006) whatever
		// the policies say, with no extra round trip and no policy to maintain.
		return "SELECT set_config('app.viewer_project_ids', $1, true), set_config('transaction_read_only', 'on', true)",
			[]any{"{" + strings.Join(scope.ProjectIDs, ",") + "}"}
	case len(scope.ExcludedClosureStates) > 0:
		return setViewerProjectIDsExcludingSQL, []any{scope.ViewerEmail, scope.ExcludedClosureStates}
	default:
		return setViewerProjectIDsSQL, []any{scope.ViewerEmail}
	}
}

// setCallerIdentity sets the two session-local GUCs a caller-scoped
// row-level-security policy reads to decide what's visible: app.is_internal
// ('true' bypasses the policy unconditionally -- the same all-access meaning
// Unrestricted already carries everywhere else) and app.viewer_email (the
// resolved caller's own email; ignored by any policy once is_internal is
// true, so it is never required to be non-empty here).
//
// Nothing here is specific to any one table. `announcement`'s policy
// (migration 000085) is the first consumer, but any later RLS policy on any
// other table can read these same two GUCs without new plumbing -- that is
// the point of naming and scoping this generically instead of coupling it to
// "announcement".
//
// tx must be the SAME transaction the caller runs its RLS-protected query
// in, and this must be called before that query. Postgres's
// set_config(..., true) ("LOCAL" scoping) only takes effect for the
// remainder of the CURRENT transaction and reverts automatically at
// COMMIT/ROLLBACK -- called as a bare statement outside a transaction, or in
// a different transaction than the query that depends on it, it silently
// has no effect on that query (confirmed empirically while building the
// first RLS policy that uses this). Calling it as its own statement ahead of
// the query -- never inlined into the query's own WHERE clause -- is also
// required: the query planner is free to evaluate an RLS qual before a
// non-leakproof function call like set_config(), and was observed doing
// exactly that under an index scan in testing, silently using whatever value
// the GUC held before this call ran.
func setCallerIdentity(ctx context.Context, tx pgx.Tx, scope SearchScope) error {
	if _, err := tx.Exec(ctx, "SELECT set_config('app.is_internal', $1, true), set_config('app.is_internal_staff', $2, true), set_config('app.via_customer_portal', $3, true), set_config('app.hide_security_cases', $4, true)", fmt.Sprintf("%t", scope.Unrestricted), isInternalStaffArg(scope), fmt.Sprintf("%t", scope.ViaCustomerPortal), fmt.Sprintf("%t", scope.HideSecurityCases)); err != nil {
		return fmt.Errorf("set caller identity: is_internal: %w", err)
	}
	if _, err := tx.Exec(ctx, "SELECT set_config('app.viewer_email', $1, true), set_config('app.audit_actor', $2, true)", scope.ViewerEmail, scope.auditActor()); err != nil {
		return fmt.Errorf("set caller identity: viewer_email: %w", err)
	}
	// app.viewer_project_ids: same reasoning as queueIdentity's identical
	// third statement (scoped.go) -- is_project_member (migration 0152)
	// reads this cached array instead of running its own per-row query.
	sql, args := viewerProjectIDsStatement(scope)
	if _, err := tx.Exec(ctx, sql, args...); err != nil {
		return fmt.Errorf("set caller identity: viewer_project_ids: %w", err)
	}
	return nil
}

// runWithCallerIdentity opens one transaction on pool, sets the caller
// identity via setCallerIdentity, runs fn inside that same transaction, and
// commits. Use this instead of a bare pool.Query/QueryRow for any query that
// reads a table guarded by a caller-scoped row-level-security policy --
// today just `announcement`, but this helper carries no table-specific
// assumption, so a future RLS policy on another table reuses it as-is
// instead of every call site hand-rolling its own Begin/set/Commit sequence.
//
// fn must not call tx.Commit/tx.Rollback itself -- this function owns the
// transaction's lifecycle so the identity-setting and commit steps can never
// drift apart across call sites.
func runWithCallerIdentity(ctx context.Context, pool *pgxpool.Pool, scope SearchScope, fn func(tx pgx.Tx) error) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("run with caller identity: begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := setCallerIdentity(ctx, tx, scope); err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("run with caller identity: commit tx: %w", err)
	}
	return nil
}
