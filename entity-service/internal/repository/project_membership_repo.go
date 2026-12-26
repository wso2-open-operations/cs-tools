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
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// ProjectMembershipRepository writes a Salesforce Project_Contact__c
// (membership) into the Postgres model: "user", user_role, account_contact,
// project_contact and project_contact_group, in one transaction. It is the
// single write path for customer memberships — the Salesforce ingest, the
// portal's replayed envelopes and any reconcile all end up here.
//
// Rows are resolved by natural keys first (sf_id when already stamped, then
// project key / account sf_id / contact email / (project, account_contact)),
// and every Salesforce id is stamped on the way, so replaying the same
// membership is idempotent even though the tables carry no unique constraints
// on those keys. The DATABASE onboarding step is recorded inside the same
// transaction so it can never disagree with the rows.
type ProjectMembershipRepository interface {
	// Upsert writes one membership. NotFoundError when the project or account
	// is unknown, ConflictError when the contact email matches more than one
	// user, ServiceUnavailableError when a role or project_group row the
	// mapping relies on is missing (the ServiceNow sync seeds them).
	Upsert(ctx context.Context, in domain.SalesforceMembershipUpsert, step domain.UpsertOnboardingStepRequest) (domain.SalesforceMembershipUpsertResult, error)
	// UpsertWithin is Upsert with the transaction held open across a
	// caller-supplied step — the portal writes' Salesforce half. See
	// MembershipWritePlan for the ordering and why it is safe.
	UpsertWithin(ctx context.Context, projectID, email string, plan MembershipWritePlan) (domain.SalesforceMembershipUpsertResult, error)
	// UpsertWithinRow is UpsertWithin for a caller that names the membership
	// row itself (project_contact.id) instead of an address. The plan is
	// handed exactly that row as Existing -- never another row of the same
	// person -- and the row must belong to projectID: a NotFoundError for an
	// unknown id or one that belongs to another project, so a caller cannot
	// reach across projects. It takes the same write lock as the address
	// form, so the two never run at once on one person.
	UpsertWithinRow(ctx context.Context, projectID, projectContactID string, plan MembershipWritePlan) (domain.SalesforceMembershipUpsertResult, error)
	// GetMembershipByEmail returns the membership of projectID held by
	// email, outside any transaction. A NotFoundError when there is none.
	GetMembershipByEmail(ctx context.Context, projectID, email string) (domain.ProjectMembershipRow, error)
	// GetMembershipByID returns the membership row projectContactID of
	// projectID, outside any transaction. A NotFoundError when there is no
	// such row in that project (an id of another project counts as none).
	GetMembershipByID(ctx context.Context, projectID, projectContactID string) (domain.ProjectMembershipRow, error)
	// ResolveWriteContext reads what UpsertWithin would hand its plan -- the
	// project, its account and any membership already there -- outside any
	// transaction and without the write lock, and writes nothing. It is for
	// the invitation dry run, which must decide on the same inputs as the
	// invite but never hold the lock across its Salesforce reads.
	// NotFoundError for an unknown project or one with no Salesforce account.
	ResolveWriteContext(ctx context.Context, projectID, email string) (MembershipWriteContext, error)
	// DeactivateBySfID sets project_contact.state = DEACTIVATED for the
	// membership with that Salesforce id and marks its DATABASE onboarding
	// step as applied by a DELETED event, so the ingest's duplicate guard does
	// not treat a later RESTORED/replayed event carrying the same Salesforce
	// LastModifiedDate as already ingested. An unknown id is a no-op (the
	// membership was never ingested), so a DELETED event is idempotent.
	//
	// In the same transaction it re-derives the affected user's
	// account-level admin role (syncDerivedAdminRole), so a user whose last
	// ADMIN membership was deleted loses customer_admin / partner_admin now
	// rather than at their next membership event. basis supplies what the
	// database cannot (the contact's account classification and isCsAdmin);
	// nil, or a basis that reports !ok, skips the re-derivation.
	//
	// affected names the user behind the membership (or, when no user row
	// matches, the membership's own email), so the caller can drop that
	// user's cached profile after the commit.
	DeactivateBySfID(ctx context.Context, membershipSfID string, basis AdminRoleBasisFunc) (found bool, affected []domain.AffectedUser, err error)
}

// AdminRoleBasis is what re-deriving a contact's account-level admin role
// needs beyond the database: the admin role the contact's account
// classification maps to, the managed pair it is chosen from, and the
// contact's own Salesforce isCsAdmin flag (an admin grant on its own).
type AdminRoleBasis struct {
	AdminRole string
	Managed   []string
	IsCsAdmin bool
}

// AdminRoleBasisFunc resolves the AdminRoleBasis of one contact by its
// Salesforce Contact Id. ok is false when it cannot be resolved -- the
// contact is gone from Salesforce too, or the read failed -- and the caller
// then leaves the admin roles as they are: revoking on a guessed isCsAdmin
// would strip a real admin. The next contact or membership event re-derives
// them either way.
type AdminRoleBasisFunc func(ctx context.Context, contactSfID string) (basis AdminRoleBasis, ok bool)

// ErrMembershipCommitFailed marks the one failure mode this write ordering
// cannot roll back: Salesforce was written and the database commit then
// failed, leaving a Salesforce record with no row behind it.
//
// The next write for the same person adopts that record instead of creating a
// second one (every Salesforce write here searches first), so the residue
// heals itself — but the caller is told, so it can record the orphan for a
// retry rather than lose it. errors.Is against this sentinel is how the
// service tells "nothing happened anywhere" apart from "Salesforce moved and
// the database did not".
var ErrMembershipCommitFailed = errors.New("membership write committed to Salesforce but not to the database")

// MembershipWriteContext is what the Salesforce half of a portal membership
// write is given: the project and account it lands on, and the membership
// that is already there, if any. Both are read inside the write's own
// transaction, behind a transaction-scoped advisory lock on the (project,
// address) pair, so the plan never decides against a state another writer
// has since changed.
type MembershipWriteContext struct {
	Target domain.MembershipWriteTarget
	// Existing is nil when this project has no membership for the address —
	// i.e. this is a first invitation rather than a change.
	Existing *domain.ProjectMembershipRow
}

// MembershipWritePlan performs the Salesforce half of a portal membership
// write and returns the database half.
//
// It runs INSIDE the transaction that will write the rows, and before the
// commit. That ordering is the whole design:
//
//   - Salesforce has no transaction. Once its write returns, it is final.
//   - PostgreSQL does, and rolling it back costs nothing.
//
// So the participant that can be undone goes last. A Salesforce failure
// returns an error from the plan, the transaction rolls back, and neither
// system moved. The only residue is a commit that fails after Salesforce
// succeeded (ErrMembershipCommitFailed), which the search-first rule on every
// Salesforce write makes self-healing.
//
// The Salesforce half runs before the row write rather than after it because
// the rows need the Salesforce ids: project_contact.sf_id, account_contact.
// sf_id and "user".sf_id are stamped from the records this step creates or
// finds. What matters for correctness is unchanged — the database commit is
// still the last thing that happens.
type MembershipWritePlan func(ctx context.Context, wc MembershipWriteContext) (domain.SalesforceMembershipUpsert, domain.UpsertOnboardingStepRequest, error)

// projectMembershipRepo's writes (Upsert, UpsertWithin, DeactivateBySfID) run
// as the system, whoever triggered them: the Salesforce webhook and retry
// worker carry no identity, and a customer's own membership registration
// reaches Upsert on that customer's identity, which must not change the
// result. Their only read of an RLS-protected table is projectReferencedOrder/
// accountReferencedOrder's EXISTS over work_item, which ranks duplicate sf_id
// rows and so must see every work_item. Authorization of a portal write stays
// in the service layer (requireInternalCaller), as it was before RLS.
// GetMembershipByEmail and ResolveWriteContext read no protected table and
// use the caller's own identity.
type projectMembershipRepo struct {
	db *Scoped
}

// NewProjectMembershipRepository constructs a ProjectMembershipRepository backed by the scoped pool.
func NewProjectMembershipRepository(db *Scoped) ProjectMembershipRepository {
	return &projectMembershipRepo{db: db}
}

func (r *projectMembershipRepo) DeactivateBySfID(ctx context.Context, membershipSfID string, basis AdminRoleBasisFunc) (bool, []domain.AffectedUser, error) {
	ctx = WithSystemIdentity(ctx)
	affected, err := InTxReturning(ctx, r.db, func(tx pgx.Tx) ([]domain.AffectedUser, error) {
		return deactivateBySfIDTx(ctx, tx, membershipSfID, basis)
	})
	if err != nil {
		return false, nil, err
	}
	return affected != nil, affected, nil
}

// deactivateBySfIDTx is DeactivateBySfID's body, run inside tx. A nil result
// means no membership carried the id; a found one always returns a non-nil
// (possibly empty) slice.
func deactivateBySfIDTx(ctx context.Context, tx pgx.Tx, membershipSfID string, basis AdminRoleBasisFunc) ([]domain.AffectedUser, error) {
	tag, err := tx.Exec(ctx, `
		UPDATE project_contact
		SET state = $2::project_contact_state_enum, updated_on = NOW(), updated_by = $3
		WHERE sf_id = $1`,
		membershipSfID, domain.MembershipStateDeactivated, domain.SalesforceSyncActor)
	if err != nil {
		return nil, fmt.Errorf("deactivate project contact by sf_id: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return nil, nil
	}
	affected, err := membershipAffectedUsers(ctx, tx, membershipSfID)
	if err != nil {
		return nil, err
	}

	// Salesforce has no LastModifiedDate to offer for a deleted record, so
	// the step keeps its recorded version and only its event_type changes;
	// the guard in the ingest ignores DELETED-typed steps.
	if _, err := tx.Exec(ctx, `
		UPDATE onboarding_step
		SET event_type = $2, updated_on = NOW(), updated_by = $3
		WHERE membership_sf_id = $1 AND step = 'DATABASE'::onboarding_step_enum`,
		membershipSfID, string(domain.SalesforceEventDeleted), domain.SalesforceSyncActor); err != nil {
		return nil, fmt.Errorf("mark DATABASE step deleted: %w", err)
	}

	if basis != nil {
		if err := rederiveAdminAfterDeactivate(ctx, tx, membershipSfID, basis); err != nil {
			return nil, err
		}
	}
	return affected, nil
}

// membershipAffectedUsers names the users behind the memberships with this
// Salesforce id, resolved the way rederiveAdminAfterDeactivate resolves its
// user (project_contact -> account_contact -> "user" by user_id). A
// membership with no matching user row is named by its own email instead.
// Always non-nil.
func membershipAffectedUsers(ctx context.Context, tx querier, membershipSfID string) ([]domain.AffectedUser, error) {
	rows, err := tx.Query(ctx, `
		SELECT COALESCE(u.id::text, ''), COALESCE(NULLIF(u.email, ''), pc.email, '')
		FROM project_contact pc
		LEFT JOIN account_contact ac ON ac.id = pc.account_contact_id
		LEFT JOIN "user" u ON u.id = ac.user_id
		WHERE pc.sf_id = $1`, membershipSfID)
	if err != nil {
		return nil, fmt.Errorf("deactivate project contact: resolve affected users: %w", err)
	}
	defer rows.Close()
	affected := []domain.AffectedUser{}
	for rows.Next() {
		var u domain.AffectedUser
		if err := rows.Scan(&u.ID, &u.Email); err != nil {
			return nil, fmt.Errorf("deactivate project contact: resolve affected users: %w", err)
		}
		affected = append(affected, u)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("deactivate project contact: resolve affected users: %w", err)
	}
	return affected, nil
}

// rederiveAdminAfterDeactivate re-runs syncDerivedAdminRole for the user
// behind a membership DeactivateBySfID has just set to DEACTIVATED. The
// deactivated row no longer counts (the derivation skips DEACTIVATED), so a
// user whose only ADMIN membership this was loses the admin role here.
func rederiveAdminAfterDeactivate(ctx context.Context, tx querier, membershipSfID string, basis AdminRoleBasisFunc) error {
	var userID, contactSfID string
	err := tx.QueryRow(ctx, `
		SELECT u.id, COALESCE(NULLIF(TRIM(ac.sf_id), ''), NULLIF(TRIM(u.sf_id), ''), '')
		FROM project_contact pc
		JOIN account_contact ac ON ac.id = pc.account_contact_id
		JOIN "user" u ON u.id = ac.user_id
		WHERE pc.sf_id = $1
		ORDER BY pc.created_on
		LIMIT 1`, membershipSfID).Scan(&userID, &contactSfID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("deactivate project contact: resolve user: %w", err)
	}
	if contactSfID == "" {
		return nil
	}
	b, ok := basis(ctx, contactSfID)
	if !ok {
		return nil
	}
	if _, err := syncDerivedAdminRole(ctx, tx, userID, b.AdminRole, b.Managed, b.IsCsAdmin, domain.SalesforceSyncActor); err != nil {
		return err
	}
	return nil
}

func (r *projectMembershipRepo) Upsert(ctx context.Context, in domain.SalesforceMembershipUpsert, step domain.UpsertOnboardingStepRequest) (domain.SalesforceMembershipUpsertResult, error) {
	ctx = WithSystemIdentity(ctx)
	return InTxReturning(ctx, r.db, func(tx pgx.Tx) (domain.SalesforceMembershipUpsertResult, error) {
		return upsertTx(ctx, tx, in, step)
	})
}

// upsertTx is Upsert's body, run inside tx.
func upsertTx(ctx context.Context, tx pgx.Tx, in domain.SalesforceMembershipUpsert, step domain.UpsertOnboardingStepRequest) (domain.SalesforceMembershipUpsertResult, error) {
	res, err := upsertMembershipTx(ctx, tx, in)
	if err != nil {
		return domain.SalesforceMembershipUpsertResult{}, err
	}

	step.ProjectID = &res.ProjectID
	step.ProjectContactID = &res.ProjectContactID
	if _, err := upsertOnboardingStep(ctx, tx, step); err != nil {
		return domain.SalesforceMembershipUpsertResult{}, err
	}
	return res, nil
}

// UpsertWithin implements ProjectMembershipRepository.
func (r *projectMembershipRepo) UpsertWithin(ctx context.Context, projectID, email string, plan MembershipWritePlan) (domain.SalesforceMembershipUpsertResult, error) {
	return r.upsertWithin(ctx, projectID, "", email, plan)
}

// UpsertWithinRow implements ProjectMembershipRepository.
func (r *projectMembershipRepo) UpsertWithinRow(ctx context.Context, projectID, projectContactID string, plan MembershipWritePlan) (domain.SalesforceMembershipUpsertResult, error) {
	return r.upsertWithin(ctx, projectID, projectContactID, "", plan)
}

// upsertWithin is the body of UpsertWithin and UpsertWithinRow. Exactly one of
// projectContactID and email names the membership.
func (r *projectMembershipRepo) upsertWithin(ctx context.Context, projectID, projectContactID, email string, plan MembershipWritePlan) (domain.SalesforceMembershipUpsertResult, error) {
	var res domain.SalesforceMembershipUpsertResult
	// planned records that the write ran to the end -- the plan, and with it the
	// Salesforce half, completed -- so any error InTx still returns can only be
	// the commit. That is the one failure ErrMembershipCommitFailed reports, and
	// InTx alone would fold it into an ordinary error.
	planned := false
	// The identity is stamped on the transaction only; plan keeps the caller's ctx.
	err := r.db.InTx(WithSystemIdentity(ctx), func(tx pgx.Tx) error {
		var err error
		res, err = upsertWithinTx(ctx, tx, projectID, projectContactID, email, plan)
		planned = err == nil
		return err
	})
	switch {
	case err == nil:
		return res, nil
	case planned:
		return res, fmt.Errorf("%w: %v", ErrMembershipCommitFailed, err)
	default:
		return domain.SalesforceMembershipUpsertResult{}, err
	}
}

// upsertWithinTx is UpsertWithin's body, run inside tx. A non-empty
// projectContactID selects the membership by row id (and ignores email);
// otherwise it is selected by email.
func upsertWithinTx(ctx context.Context, tx pgx.Tx, projectID, projectContactID, email string, plan MembershipWritePlan) (domain.SalesforceMembershipUpsertResult, error) {
	if projectContactID != "" {
		// The write lock is keyed by (project, address), so a write by row id
		// serialises with a write by address for the same person. The address
		// is read first, only to learn the key, and the row is read again
		// below once the lock is held.
		var rowEmail string
		err := tx.QueryRow(ctx, `SELECT LOWER(email) FROM project_contact WHERE id = $1::uuid AND project_id = $2::uuid`,
			projectContactID, projectID).Scan(&rowEmail)
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.SalesforceMembershipUpsertResult{}, &apierror.NotFoundError{Msg: msgContactNotOnProject}
		}
		if err != nil {
			return domain.SalesforceMembershipUpsertResult{}, fmt.Errorf("membership write: resolve membership row: %w", err)
		}
		email = rowEmail
	}
	if err := lockMembershipWriteKey(ctx, tx, projectID, email); err != nil {
		return domain.SalesforceMembershipUpsertResult{}, err
	}

	// Hold the row locks of this (project, address) before the membership
	// state is read, so a concurrent deactivation (DeactivateBySfID) waits for
	// this write instead of committing between the read below and the update
	// the plan's result is written back to, which would restore access.
	if err := lockMembershipRows(ctx, tx, projectID, email); err != nil {
		return domain.SalesforceMembershipUpsertResult{}, err
	}
	if projectContactID != "" {
		if err := lockTargetMembershipRow(ctx, tx, projectID, projectContactID, email); err != nil {
			return domain.SalesforceMembershipUpsertResult{}, err
		}
	}

	target, err := resolveWriteTarget(ctx, tx, projectID)
	if err != nil {
		return domain.SalesforceMembershipUpsertResult{}, err
	}
	var existing *domain.ProjectMembershipRow
	if projectContactID != "" {
		existing, err = membershipByID(ctx, tx, projectID, projectContactID)
		if err == nil && existing == nil {
			err = &apierror.NotFoundError{Msg: msgContactNotOnProject}
		}
	} else {
		existing, err = membershipByEmail(ctx, tx, projectID, email)
	}
	if err != nil {
		return domain.SalesforceMembershipUpsertResult{}, err
	}

	// The Salesforce half. An error here leaves both systems untouched: the
	// rollback discards whatever this transaction has read, and nothing has
	// been written to either side yet.
	in, step, err := plan(ctx, MembershipWriteContext{Target: target, Existing: existing})
	if err != nil {
		return domain.SalesforceMembershipUpsertResult{}, err
	}
	in.ProjectID = target.ProjectID
	in.TargetProjectContactID = projectContactID

	res, err := upsertMembershipTx(ctx, tx, in)
	if err != nil {
		return domain.SalesforceMembershipUpsertResult{}, err
	}
	if err := checkTouchedRow(projectContactID, res.ProjectContactID); err != nil {
		return domain.SalesforceMembershipUpsertResult{}, err
	}
	// The onboarding ledger is keyed by the Salesforce membership id
	// (UNIQUE (membership_sf_id, step)); a deferred write has none yet, so
	// its DATABASE step is recorded by the consumer that stamps the id, not
	// here -- recording it under "" would make every deferred invitation
	// share one ledger row.
	if strings.TrimSpace(step.MembershipSfID) != "" {
		step.ProjectID = &res.ProjectID
		step.ProjectContactID = &res.ProjectContactID
		if _, err := upsertOnboardingStep(ctx, tx, step); err != nil {
			return domain.SalesforceMembershipUpsertResult{}, err
		}
	}
	if in.DeferredSalesforceWrite != nil {
		id, err := insertSalesforceWriteRequestTx(ctx, tx, *in.DeferredSalesforceWrite, res.ProjectID, res.ProjectContactID, in.Email)
		if err != nil {
			return domain.SalesforceMembershipUpsertResult{}, err
		}
		res.SalesforceWriteRequestID = id
	}
	if in.CompletesSalesforceWriteRequestID != "" {
		if err := completeSalesforceWriteRequestTx(ctx, tx, in.CompletesSalesforceWriteRequestID); err != nil {
			return domain.SalesforceMembershipUpsertResult{}, err
		}
	}
	if in.CancelsSalesforceWriteRequestID != "" {
		if err := cancelSalesforceWriteRequestTx(ctx, tx, in.CancelsSalesforceWriteRequestID); err != nil {
			return domain.SalesforceMembershipUpsertResult{}, err
		}
	}
	return res, nil
}

// lockMembershipRows takes the row locks of the project's memberships held
// under email, in a fixed order, until the transaction ends. A write that finds
// no row (an invitation) locks nothing, and nothing can deactivate a row that
// does not exist yet.
//
// The contact key is the one the write resolves for a row (queryMembershipRow):
// the account_contact's sf_id, else the linked user's.
//
// Lock order: the ingest upsert takes the Salesforce Contact lock first and then
// updates membership rows, so this write takes the Contact lock of each row's
// contact (sorted, so two writes agree) before the rows themselves; the
// advisory locks are re-entrant, so upsertMembershipTx taking the same one again
// is harmless. DeactivateBySfID takes no advisory lock and only waits for rows.
func lockMembershipRows(ctx context.Context, tx pgx.Tx, projectID, email string) error {
	email = strings.ToLower(strings.TrimSpace(email))
	cs, err := tx.Query(ctx, `
		SELECT DISTINCT COALESCE(NULLIF(TRIM(ac.sf_id), ''), NULLIF(TRIM(u.sf_id), '')) AS contact_sf_id
		FROM project_contact pc
		JOIN account_contact ac ON ac.id = pc.account_contact_id
		LEFT JOIN "user" u ON u.id = ac.user_id
		WHERE pc.project_id = $1::uuid AND LOWER(pc.email) = LOWER($2)
		  AND COALESCE(NULLIF(TRIM(ac.sf_id), ''), NULLIF(TRIM(u.sf_id), '')) IS NOT NULL
		ORDER BY contact_sf_id`, projectID, email)
	if err != nil {
		return fmt.Errorf("membership write: find contacts to lock: %w", err)
	}
	var contactSfIDs []string
	for cs.Next() {
		var id string
		if err := cs.Scan(&id); err != nil {
			cs.Close()
			return fmt.Errorf("membership write: scan contacts to lock: %w", err)
		}
		contactSfIDs = append(contactSfIDs, id)
	}
	cs.Close()
	if err := cs.Err(); err != nil {
		return fmt.Errorf("membership write: find contacts to lock: %w", err)
	}
	for _, id := range contactSfIDs {
		if err := lockSalesforceContact(ctx, tx, id); err != nil {
			return err
		}
	}

	rows, err := tx.Query(ctx, `
		SELECT id FROM project_contact
		WHERE project_id = $1::uuid AND LOWER(email) = LOWER($2)
		ORDER BY id
		FOR UPDATE`, projectID, email)
	if err != nil {
		return fmt.Errorf("membership write: lock membership rows: %w", err)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("membership write: lock membership rows: %w", err)
	}
	return nil
}

// msgContactChanged is the 409 for a write by row id whose row changed address
// between its resolution and its locking.
const msgContactChanged = "the contact was changed by another request; try again"

// lockTargetMembershipRow locks the row a write by id names (a row lock, no
// further advisory lock) and checks it still holds the address the locks above
// were taken for. A concurrent ingest can move the row to another address
// between the resolution and the locking; the locks then missed it, and the
// write is refused before its plan runs rather than reading and writing the row
// unlocked.
func lockTargetMembershipRow(ctx context.Context, tx pgx.Tx, projectID, projectContactID, email string) error {
	var current string
	err := tx.QueryRow(ctx, `SELECT LOWER(email) FROM project_contact WHERE id = $1::uuid AND project_id = $2::uuid FOR UPDATE`,
		projectContactID, projectID).Scan(&current)
	if errors.Is(err, pgx.ErrNoRows) {
		return &apierror.NotFoundError{Msg: msgContactNotOnProject}
	}
	if err != nil {
		return fmt.Errorf("membership write: lock membership row: %w", err)
	}
	if current != strings.ToLower(strings.TrimSpace(email)) {
		return &apierror.ConflictError{Msg: msgContactChanged}
	}
	return nil
}

// errWrittenRowMismatch marks a write by row id whose upsert landed on a
// different row than the one named.
var errWrittenRowMismatch = errors.New("membership write touched a different row than the one requested")

// checkTouchedRow is the last guard of a write keyed by row id: the upsert
// resolves its row from the Salesforce ids and the user in `in`, not from the
// id the caller named, so after it runs the row it actually touched must be
// the requested one. Otherwise the transaction is rolled back (the caller
// returns the error) rather than committed against another row of the same
// address. requested is empty for a write keyed by address, which has no such
// expectation.
func checkTouchedRow(requested, touched string) error {
	if requested == "" || strings.EqualFold(strings.TrimSpace(requested), strings.TrimSpace(touched)) {
		return nil
	}
	return fmt.Errorf("%w: requested %s, touched %q", errWrittenRowMismatch, requested, touched)
}

// lockMembershipWriteKey takes a transaction-scoped advisory lock on the
// (project, address) pair the write is about, before anything is read.
//
// READ COMMITTED gives the plain SELECTs below no protection against a writer
// that has not committed yet, and the read is what decides between "invite"
// and "change": a double-submitted invitation, or two admins inviting the
// same person at once, would otherwise both see no membership, both search
// Salesforce, and both create -- the search-first rule cannot help, because
// both searches run before either create, and the Salesforce create endpoints
// are not idempotent. The second request waits here instead, and then reads
// the membership the first one made.
//
// The lock is released by COMMIT or ROLLBACK, so it lives exactly as long as
// the write does, including the Salesforce calls inside it -- which is the
// point: the window that has to be closed is precisely the one they open.
// Requests for a different address, or for the same address on a different
// project, never touch it.
func lockMembershipWriteKey(ctx context.Context, tx pgx.Tx, projectID, email string) error {
	key := projectID + "|" + strings.ToLower(strings.TrimSpace(email))
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1::text, 0::bigint))`, key); err != nil {
		return fmt.Errorf("membership write: lock write key: %w", err)
	}
	return nil
}

// GetMembershipByEmail implements ProjectMembershipRepository.
func (r *projectMembershipRepo) GetMembershipByEmail(ctx context.Context, projectID, email string) (domain.ProjectMembershipRow, error) {
	row, err := membershipByEmail(ctx, r.db, projectID, email)
	if err != nil {
		return domain.ProjectMembershipRow{}, err
	}
	if row == nil {
		return domain.ProjectMembershipRow{}, &apierror.NotFoundError{Msg: msgContactNotOnProject}
	}
	return *row, nil
}

// GetMembershipByID implements ProjectMembershipRepository.
func (r *projectMembershipRepo) GetMembershipByID(ctx context.Context, projectID, projectContactID string) (domain.ProjectMembershipRow, error) {
	row, err := membershipByID(ctx, r.db, projectID, projectContactID)
	if err != nil {
		return domain.ProjectMembershipRow{}, err
	}
	if row == nil {
		return domain.ProjectMembershipRow{}, &apierror.NotFoundError{Msg: msgContactNotOnProject}
	}
	return *row, nil
}

// ResolveWriteContext implements ProjectMembershipRepository.
func (r *projectMembershipRepo) ResolveWriteContext(ctx context.Context, projectID, email string) (MembershipWriteContext, error) {
	target, err := resolveWriteTarget(ctx, r.db, projectID)
	if err != nil {
		return MembershipWriteContext{}, err
	}
	existing, err := membershipByEmail(ctx, r.db, projectID, email)
	if err != nil {
		return MembershipWriteContext{}, err
	}
	return MembershipWriteContext{Target: target, Existing: existing}, nil
}

// resolveWriteTarget reads the project a portal write names and the account
// behind it.
//
// A missing Salesforce id -- project.sf_id is nullable, and so is the
// project's account or that account's sf_id -- is NOT an error here: it comes
// back as an empty field, and the service's requireSalesforceLinks refuses the
// write with a caller-safe message and logs which id was missing. Scanning a
// NULL sf_id straight into a string used to fail the whole read with a raw
// driver error, which surfaced as a bare 500.
func resolveWriteTarget(ctx context.Context, q querier, projectID string) (domain.MembershipWriteTarget, error) {
	var t domain.MembershipWriteTarget
	var name, projectSfID, accountID, accountSfID *string
	var accountIsInternal bool
	err := q.QueryRow(ctx, `
		SELECT p.id, p.key, p.name, p.sf_id, a.id, a.sf_id, COALESCE(a.is_internal, FALSE)
		FROM project p
		LEFT JOIN account a ON a.id = p.account_id
		WHERE p.id = $1`, projectID).Scan(&t.ProjectID, &t.ProjectKey, &name, &projectSfID, &accountID, &accountSfID, &accountIsInternal)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.MembershipWriteTarget{}, &apierror.NotFoundError{Msg: "project not found"}
	}
	if err != nil {
		return domain.MembershipWriteTarget{}, fmt.Errorf("membership write: resolve project: %w", err)
	}
	if name != nil {
		t.ProjectName = *name
	}
	if projectSfID != nil {
		t.ProjectSfID = strings.TrimSpace(*projectSfID)
	}
	if accountID != nil {
		t.AccountID = *accountID
	}
	t.AccountIsInternal = accountIsInternal
	if accountSfID != nil {
		t.AccountSfID = strings.TrimSpace(*accountSfID)
	}
	return t, nil
}

// membershipByEmail reads one membership of projectID by the address it was
// invited under. nil (with no error) when there is none — absence is an
// ordinary answer on the write path: it is what makes a call an invitation
// rather than a change.
func membershipByEmail(ctx context.Context, q querier, projectID, email string) (*domain.ProjectMembershipRow, error) {
	return queryMembershipRow(ctx, q,
		`WHERE pc.project_id = $3 AND LOWER(pc.email) = LOWER($4)
		ORDER BY pc.created_on`,
		projectID, strings.ToLower(strings.TrimSpace(email)))
}

// msgContactNotOnProject is the 404 for a membership that is not on the
// project, whichever way it was named.
const msgContactNotOnProject = "contact not found on this project"

// membershipByID reads one membership by its row id, scoped to projectID: a
// row of another project is "none", exactly like an unknown id. nil (with no
// error) when there is none. The caller has validated both ids as UUIDs.
func membershipByID(ctx context.Context, q querier, projectID, projectContactID string) (*domain.ProjectMembershipRow, error) {
	return queryMembershipRow(ctx, q,
		`WHERE pc.id = $3::uuid AND pc.project_id = $4::uuid`,
		projectContactID, projectID)
}

// latestLiveMembershipOfUser reads the live membership (not DEACTIVATED, with a
// Salesforce id of its own) that was changed most recently among those of the
// of that Salesforce contact (and no other contact of the user). nil with no
// error when there is none.
func latestLiveMembershipOfUser(ctx context.Context, q querier, userID, contactSfID string) (*domain.ProjectMembershipRow, error) {
	return queryMembershipRow(ctx, q,
		`WHERE ac.user_id = $3::uuid AND ac.sf_id = $4
		  AND NULLIF(TRIM(pc.sf_id), '') IS NOT NULL
		  AND (pc.state IS NULL OR pc.state <> 'DEACTIVATED'::project_contact_state_enum)
		ORDER BY pc.updated_on DESC, pc.created_on DESC, pc.id`,
		userID, contactSfID)
}

// queryMembershipRow reads one membership with the shape ProjectMembershipRow
// has. whereOrder is the WHERE and ORDER BY of the query: $1 and $2 are the two
// membership types, so the query's own arguments (args) start at $3.
func queryMembershipRow(ctx context.Context, q querier, whereOrder string, args ...any) (*domain.ProjectMembershipRow, error) {
	var row domain.ProjectMembershipRow
	var membershipSfID, contactSfID, userSfID, userID, state, firstName, lastName, projectName *string
	var isIntegrationUser *bool
	all := append([]any{domain.MembershipTypePartnerContact, domain.MembershipTypeOwnContact}, args...)
	err := q.QueryRow(ctx, `
		SELECT pc.id, pc.sf_id, ac.sf_id, u.sf_id, u.id, pc.email, pc.state::text,
			COALESCE((
				SELECT array_agg(pg."group")
				FROM project_contact_group pcg
				JOIN project_group pg ON pg.id = pcg.project_group_id
				WHERE pcg.project_contact_id = pc.id
			), ARRAY[]::text[]),
			u.first_name, u.last_name, u.is_system_user,
			p.key, p.name,
			CASE WHEN p.account_id IS NOT NULL AND ac.account_id <> p.account_id
				THEN $1 ELSE $2 END
		FROM project_contact pc
		JOIN project p ON p.id = pc.project_id
		JOIN account_contact ac ON ac.id = pc.account_contact_id
		LEFT JOIN "user" u ON u.id = ac.user_id
		`+whereOrder+`
		LIMIT 1`, all...).
		Scan(&row.ProjectContactID, &membershipSfID, &contactSfID, &userSfID, &userID, &row.Email, &state, &row.ProjectGroups,
			&firstName, &lastName, &isIntegrationUser, &row.ProjectKey, &projectName, &row.Type)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("membership write: resolve membership by email: %w", err)
	}
	if membershipSfID != nil {
		row.MembershipSfID = *membershipSfID
	}
	// The Salesforce Contact Id is stamped on account_contact and on "user";
	// either is the same id, so whichever is present answers.
	if contactSfID != nil && strings.TrimSpace(*contactSfID) != "" {
		row.ContactSfID = *contactSfID
	} else if userSfID != nil {
		row.ContactSfID = *userSfID
	}
	if userID != nil {
		row.UserID = *userID
	}
	if state != nil {
		row.State = *state
	}
	if firstName != nil {
		row.FirstName = *firstName
	}
	if lastName != nil {
		row.LastName = *lastName
	}
	if isIntegrationUser != nil {
		row.IsIntegrationUser = *isIntegrationUser
	}
	if projectName != nil {
		row.ProjectName = *projectName
	}
	return &row, nil
}

// upsertMembershipTx runs the resolution/write steps inside tx.
func upsertMembershipTx(ctx context.Context, tx pgx.Tx, in domain.SalesforceMembershipUpsert) (domain.SalesforceMembershipUpsertResult, error) {
	var res domain.SalesforceMembershipUpsertResult
	// The Contact writer's lock, so this and a concurrent Contact event for
	// the same new contact cannot both miss the "user" lookup and both insert.
	// UpsertWithin already holds its (project, email) key here; nothing takes
	// the two in the other order, so the nesting cannot deadlock.
	if err := lockSalesforceContact(ctx, tx, in.ContactSfID); err != nil {
		return res, err
	}
	actor := in.Actor
	if actor == "" {
		actor = domain.SalesforceSyncActor
	}

	// 1. project — by id when the caller already holds it (the portal writes
	// address a project by its CSM UUID), else by key, then by sf_id.
	var projectAccountID *string
	var err error
	if in.ProjectID != "" {
		err = tx.QueryRow(ctx, `SELECT id, account_id FROM project WHERE id = $1`, in.ProjectID).Scan(&res.ProjectID, &projectAccountID)
		if errors.Is(err, pgx.ErrNoRows) {
			return res, &apierror.NotFoundError{Msg: "project not found"}
		}
	} else {
		var copies int64
		err = tx.QueryRow(ctx, `
		SELECT p.id, p.account_id, count(*) FILTER (WHERE p.sf_id = $2) OVER () FROM project p
		WHERE (p.key = $1 AND $1 <> '') OR (p.sf_id = $2 AND $2 <> '')
		ORDER BY CASE WHEN p.key = $1 THEN 0 ELSE 1 END, `+projectReferencedOrder+`
		LIMIT 1`, in.ProjectKey, in.ProjectSfID).Scan(&res.ProjectID, &projectAccountID, &copies)
		warnDuplicateSfID(ctx, "project", in.ProjectSfID, res.ProjectID, copies)
		if errors.Is(err, pgx.ErrNoRows) {
			return res, &apierror.NotFoundError{Msg: fmt.Sprintf("project not found for key %q / sfId %q", in.ProjectKey, in.ProjectSfID)}
		}
	}
	if err != nil {
		return res, fmt.Errorf("upsert membership: resolve project: %w", err)
	}

	// 2. account — the contact's own account by sf_id; an own contact falls
	// back to the project's account.
	if in.ContactAccountSfID != "" {
		accountID, err := resolveIDBySfID(ctx, tx, resolveAccountBySfIDQuery, "account", in.ContactAccountSfID)
		if err != nil {
			return res, fmt.Errorf("upsert membership: resolve account: %w", err)
		}
		if accountID != nil {
			res.AccountID = *accountID
		}
	}
	if res.AccountID == "" {
		if !strings.EqualFold(in.Type, domain.MembershipTypePartnerContact) && projectAccountID != nil {
			res.AccountID = *projectAccountID
		} else {
			return res, &apierror.NotFoundError{Msg: fmt.Sprintf("account not found for sfId %q", in.ContactAccountSfID)}
		}
	}

	// 3. user — by sf_id, then the account_contact link, then email (must be
	// unique), then user_name, else insert.
	user, err := upsertMembershipUser(ctx, tx, in, actor)
	if err != nil {
		// A contact the source system has removed must stop having access even
		// when its user cannot be resolved (two users share the address, or the
		// new address is taken): refusing the whole write would leave the
		// membership REGISTERED.
		var conflict *apierror.ConflictError
		if errors.As(err, &conflict) && strings.EqualFold(in.State, domain.MembershipStateDeactivated) {
			if dres, ok, derr := deactivateMembershipWithoutUser(ctx, tx, in, res, actor); derr != nil {
				return res, derr
			} else if ok {
				return dres, nil
			}
		}
		return res, err
	}
	res.UserID, res.CreatedUser = user.ID, user.Created
	res.EmailChanged, res.PreviousEmail = user.EmailChanged, user.PreviousEmail
	userName := user.UserName

	// 4. global roles (external + customer/partner, the pair managed when
	// the account classification is known). The admin role is NOT decided
	// here — see step 8.
	if err := syncGlobalRoles(ctx, tx, res.UserID, in.GlobalRoles, in.ManagedGlobalRoles, actor); err != nil {
		return res, err
	}

	// 5. account_contact — by sf_id, then (account, user), else insert.
	// A deferred row being completed (AdoptProjectContactID) binds to the
	// account_contact that row already has, moving it to the resolved
	// account when Salesforce placed the contact elsewhere.
	res.AccountContactID, res.CreatedAccountContact, err = upsertAccountContact(ctx, tx, in.ContactSfID, res.AccountID, res.UserID, userName, in.IsPrimaryContact, actor, in.AdoptProjectContactID)
	if err != nil {
		return res, err
	}
	// The deferred row's own account_contact, when the user already had one
	// on the resolved account (so the lookup above found that instead of
	// adopting): it would otherwise stay behind, active, with no sf_id,
	// as a second account_contact for the same user. Deactivate it; the
	// project_contact is re-pointed at the resolved one below.
	if adopt := strings.TrimSpace(in.AdoptProjectContactID); adopt != "" {
		if _, err := tx.Exec(ctx, `
			UPDATE account_contact ac SET is_active = FALSE, updated_on = NOW(), updated_by = $3
			FROM project_contact pc
			WHERE pc.id = $1 AND ac.id = pc.account_contact_id AND ac.id <> $2 AND ac.sf_id IS NULL`,
			adopt, res.AccountContactID, actor); err != nil {
			return res, fmt.Errorf("upsert membership: retire deferred account_contact: %w", err)
		}
	}

	// 6. project_contact — by sf_id, then (project, account_contact), else
	// insert; a deferred row being completed is updated in place.
	res.ProjectContactID, res.CreatedProjectContact, res.PreviousState, err = upsertProjectContact(ctx, tx, in, res.ProjectID, res.AccountContactID, actor)
	if err != nil {
		return res, err
	}

	// 7. project groups — this is where ADMIN is now recorded, per project.
	if err := syncProjectGroups(ctx, tx, res.ProjectContactID, in.ProjectGroups, in.KeepStaleProjectGroups, actor); err != nil {
		return res, err
	}

	// 8. the derived account-level admin role, computed AFTER step 7 so the
	// membership just written counts. See syncDerivedAdminRole.
	res.IsAccountAdmin, err = syncDerivedAdminRole(ctx, tx, res.UserID, in.AdminRoleName, in.ManagedAdminRoles, in.IsCsAdmin, actor)
	if err != nil {
		return res, err
	}
	// See SalesforceContactUpsertResult.InviteMembership: read in this transaction.
	if res.EmailChanged && !in.IsCsIntegrationUser {
		res.InviteMembership, err = latestLiveMembershipOfUser(ctx, tx, res.UserID, in.ContactSfID)
		if err != nil {
			return res, err
		}
	}
	return res, nil
}

// deactivateMembershipWithoutUser applies a DEACTIVATED membership when the
// contact's user could not be resolved (a ConflictError from
// upsertMembershipUser). Only the membership that carries in.MembershipSfID is
// touched: the state flips, nothing else is written, and the user, roles and
// account_contact are left for a later event that can resolve them. ok is
// false when no membership carries the id, and the caller then returns the
// original error. A write keyed by row id (in.TargetProjectContactID) touches
// only that row.
func deactivateMembershipWithoutUser(ctx context.Context, tx querier, in domain.SalesforceMembershipUpsert, res domain.SalesforceMembershipUpsertResult, actor string) (domain.SalesforceMembershipUpsertResult, bool, error) {
	membershipSfID := strings.TrimSpace(in.MembershipSfID)
	if membershipSfID == "" {
		return res, false, nil
	}
	rows, err := tx.Query(ctx, `
		SELECT pc.id::text, pc.project_id::text, COALESCE(pc.account_contact_id::text, ''), COALESCE(pc.state::text, ''),
		       COALESCE(ac.user_id::text, '')
		FROM project_contact pc
		LEFT JOIN account_contact ac ON ac.id = pc.account_contact_id
		WHERE pc.sf_id = $1 AND ($2 = '' OR pc.id::text = $2)
		ORDER BY pc.created_on, pc.id
		FOR UPDATE OF pc`, membershipSfID, strings.TrimSpace(in.TargetProjectContactID))
	if err != nil {
		return res, false, fmt.Errorf("upsert membership: find membership to deactivate: %w", err)
	}
	type held struct{ id, projectID, accountContactID, state, userID string }
	var memberships []held
	for rows.Next() {
		var h held
		if err := rows.Scan(&h.id, &h.projectID, &h.accountContactID, &h.state, &h.userID); err != nil {
			rows.Close()
			return res, false, fmt.Errorf("upsert membership: scan membership to deactivate: %w", err)
		}
		memberships = append(memberships, h)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return res, false, fmt.Errorf("upsert membership: iterate memberships to deactivate: %w", err)
	}
	if len(memberships) == 0 {
		return res, false, nil
	}
	for _, h := range memberships {
		if strings.EqualFold(h.state, domain.MembershipStateDeactivated) {
			continue
		}
		if _, err := tx.Exec(ctx, `
			UPDATE project_contact
			SET state = 'DEACTIVATED'::project_contact_state_enum, updated_on = NOW(), updated_by = $2
			WHERE id = $1`, h.id, actor); err != nil {
			return res, false, fmt.Errorf("upsert membership: deactivate membership: %w", err)
		}
	}
	first := memberships[0]
	res.ProjectContactID, res.ProjectID, res.AccountContactID, res.UserID = first.id, first.projectID, first.accountContactID, first.userID
	res.PreviousState = first.state
	// The deactivated membership no longer counts toward the account admin role:
	// re-derive it for the linked user, when there is one.
	if first.userID != "" {
		isAdmin, err := syncDerivedAdminRole(ctx, tx, first.userID, in.AdminRoleName, in.ManagedAdminRoles, in.IsCsAdmin, actor)
		if err != nil {
			return res, false, err
		}
		res.IsAccountAdmin = isAdmin
	}
	slog.WarnContext(ctx, "salesforce: membership deactivated without resolving its user",
		"membershipSfId", membershipSfID, "contactSfId", strings.TrimSpace(in.ContactSfID), "projectContactId", first.id)
	return res, true, nil
}

// membershipUser is what upsertMembershipUser resolved or created.
type membershipUser struct {
	ID       string
	UserName string
	Created  bool
	// EmailChanged is true when an existing user's address was replaced by a
	// different one; PreviousEmail is the address it held. Both stay zero for a
	// created user and for a write that left the address as it was.
	EmailChanged  bool
	PreviousEmail string
}

// userCandidate is one "user" row a resolution step found.
type userCandidate struct {
	id, userName, email, sfID string
}

// userNameAdoptable reports whether a user found only by its user_name may be
// taken over by the contact being written. It may when it already is that
// contact's (the same Salesforce id) or already holds the incoming address.
// Anything else is a different person who happens to hold the text.
func (c userCandidate) userNameAdoptable(contactSfID, email string) bool {
	return (contactSfID != "" && c.sfID == contactSfID) || strings.ToLower(strings.TrimSpace(c.email)) == email
}

// upsertMembershipUser resolves the "user" row for a contact, or inserts one.
//
// Resolution order, first hit wins:
//  1. "user".sf_id (the contact's Salesforce id);
//  2. the user linked through account_contact.sf_id (account_contact.user_id),
//     which finds a user whose own sf_id was never stamped or was replaced;
//  3. lower(email), which must be unique;
//  4. user_name, the contact's address as a login name, but only for a row that
//     is already that contact's or already holds the address. Any other row is
//     refused with a ConflictError: it is somebody else, and a new user cannot
//     take the same user_name.
//
// user_name is kept equal to lower(email). When an existing user's email is
// replaced, its user_name and the user_name of its account_contact rows move to
// the new address in the same transaction (the user_id link keeps joins correct
// either way). A replacement is refused (ConflictError naming both user ids)
// when any other user row, active or not, already holds the new address as its
// email or its user_name, so the unique user_name constraint is never what fails.
//
// A new user takes lower(email) as its user_name; only if that text is somehow
// taken does it get "user:" plus its own id (logged at WARN, ids only).
func upsertMembershipUser(ctx context.Context, tx querier, in domain.SalesforceMembershipUpsert, actor string) (membershipUser, error) {
	var out membershipUser
	email := strings.ToLower(strings.TrimSpace(in.ContactEmail))
	if email == "" {
		return out, &apierror.ValidationError{Msg: "contact email is required to resolve the user"}
	}

	// A blank id (a deferred write that has no Salesforce record yet) is not
	// a key: matching on it would hand every such write the same row.
	contactSfID := strings.TrimSpace(in.ContactSfID)
	var found *userCandidate
	var replacedContact bool

	// 1. By user sf_id: one copy per sf_id, active first, then oldest.
	if contactSfID != "" {
		var c userCandidate
		var copies int64
		err := tx.QueryRow(ctx, `
		SELECT id, user_name, COALESCE(email, ''), COALESCE(sf_id, ''), count(*) OVER () FROM "user" WHERE sf_id = $1
		ORDER BY is_active IS TRUE DESC, created_on, id LIMIT 1`, contactSfID).Scan(&c.id, &c.userName, &c.email, &c.sfID, &copies)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return out, fmt.Errorf("upsert membership: resolve user by sf_id: %w", err)
		}
		if err == nil {
			found = &c
			warnDuplicateSfID(ctx, "user", contactSfID, c.id, copies)
		}
	}

	// 2. By the contact's account_contact rows: the user they are linked to. A
	// Salesforce id can sit on several rows, so more than one distinct user here
	// is ambiguous and refused (ids only) rather than guessed. A single user is
	// taken only when it carries no Salesforce id or this contact's own.
	if found == nil && contactSfID != "" {
		lrows, qerr := tx.Query(ctx, `
		SELECT DISTINCT u.id::text, u.user_name, COALESCE(u.email, ''), COALESCE(u.sf_id, '')
		FROM account_contact ac
		JOIN "user" u ON u.id = ac.user_id
		WHERE ac.sf_id = $1
		ORDER BY 1 LIMIT 3`, contactSfID)
		if qerr != nil {
			return out, fmt.Errorf("upsert membership: resolve user by account_contact: %w", qerr)
		}
		var linked []userCandidate
		for lrows.Next() {
			var c userCandidate
			if serr := lrows.Scan(&c.id, &c.userName, &c.email, &c.sfID); serr != nil {
				lrows.Close()
				return out, fmt.Errorf("upsert membership: scan linked user: %w", serr)
			}
			linked = append(linked, c)
		}
		lrows.Close()
		if err := lrows.Err(); err != nil {
			return out, fmt.Errorf("upsert membership: iterate linked users: %w", err)
		}
		if len(linked) > 1 {
			ids := make([]string, 0, len(linked))
			for _, c := range linked {
				ids = append(ids, c.id)
			}
			return out, &apierror.ConflictError{Msg: fmt.Sprintf("contact %s is linked to more than one user (%s); needs manual review", contactSfID, strings.Join(ids, ", "))}
		}
		if len(linked) == 1 && (linked[0].sfID == "" || linked[0].sfID == contactSfID) {
			found = &linked[0]
		}
	}

	// 3. By email, which must pick exactly one user.
	if found == nil {
		rows, qerr := tx.Query(ctx, `SELECT id, user_name, COALESCE(email, ''), COALESCE(sf_id, '') FROM "user" WHERE LOWER(email) = $1 LIMIT 2`, email)
		if qerr != nil {
			return out, fmt.Errorf("upsert membership: resolve user by email: %w", qerr)
		}
		var matches []userCandidate
		for rows.Next() {
			var c userCandidate
			if serr := rows.Scan(&c.id, &c.userName, &c.email, &c.sfID); serr != nil {
				rows.Close()
				return out, fmt.Errorf("upsert membership: scan user: %w", serr)
			}
			matches = append(matches, c)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return out, fmt.Errorf("upsert membership: iterate users: %w", err)
		}
		switch len(matches) {
		case 0:
		case 1:
			found = &matches[0]
			// The person's earlier Salesforce contact was replaced by a new one.
			replacedContact = contactSfID != "" && found.sfID != "" && found.sfID != contactSfID
		default:
			return out, &apierror.ConflictError{Msg: "more than one user matches the contact email; cannot resolve the membership"}
		}
	}

	// 4. By user_name, for a legacy row whose address was changed while its
	// user_name stayed behind. Only a contact with a Salesforce id of its own
	// reaches this, and only the contact's own row may be taken over.
	if found == nil && contactSfID != "" {
		var c userCandidate
		err := tx.QueryRow(ctx, `
		SELECT id, user_name, COALESCE(email, ''), COALESCE(sf_id, '') FROM "user" WHERE LOWER(user_name) = $1
		ORDER BY (user_name = $1) DESC, is_active IS TRUE DESC, created_on, id LIMIT 1`, email).Scan(&c.id, &c.userName, &c.email, &c.sfID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return out, fmt.Errorf("upsert membership: resolve user by user_name: %w", err)
		}
		if err == nil {
			if !c.userNameAdoptable(contactSfID, email) {
				return out, &apierror.ConflictError{Msg: fmt.Sprintf("user %s holds the contact's address as its user_name but belongs to someone else; contact %s needs manual review", c.id, contactSfID)}
			}
			found = &c
		}
	}

	if found == nil {
		err := tx.QueryRow(ctx, `
			WITH new_user AS (SELECT gen_random_uuid() AS id)
			INSERT INTO "user" (id, created_on, updated_on, created_by, updated_by,
				user_name, name, first_name, last_name, email, is_active, is_system_user, sf_id)
			SELECT new_user.id, NOW(), NOW(), $1, $1,
				CASE WHEN EXISTS (SELECT 1 FROM "user" held WHERE LOWER(held.user_name) = $2::text)
				     THEN 'user:' || new_user.id::text ELSE $2::text END,
				$3, $4, $5, $2::text, TRUE, $6, $7
			FROM new_user
			RETURNING id, user_name`,
			actor, email, nullIfBlank(in.ContactName), nullIfBlank(in.ContactFirstName), nullIfBlank(in.ContactLastName),
			in.IsCsIntegrationUser, nullIfBlank(contactSfID)).Scan(&out.ID, &out.UserName)
		if err != nil {
			return membershipUser{}, fmt.Errorf("upsert membership: insert user: %w", err)
		}
		out.Created = true
		if strings.HasPrefix(out.UserName, "user:") {
			slog.WarnContext(ctx, "salesforce: new user could not take its address as user_name, using an id-based name",
				"userId", out.ID, "contactSfId", contactSfID)
		}
		return out, nil
	}

	out.ID, out.UserName = found.id, found.userName
	renamed := false
	if previous := strings.ToLower(strings.TrimSpace(found.email)); previous != email {
		// Rewriting a user's address is only for the contact's own customer user:
		// never a non-EXTERNAL user, and never one that belongs to another contact.
		var userType string
		if err := tx.QueryRow(ctx, `SELECT COALESCE(user_type::text, '') FROM "user" WHERE id = $1`, found.id).Scan(&userType); err != nil {
			return membershipUser{}, fmt.Errorf("upsert membership: read user type: %w", err)
		}
		if userType != "EXTERNAL" || (found.sfID != "" && found.sfID != contactSfID) {
			return membershipUser{}, &apierror.ConflictError{Msg: fmt.Sprintf("user %s is not this contact's customer user and its address is not rewritten; contact %s needs manual review", found.id, contactSfID)}
		}
		// A user shared by several Salesforce contacts (two accounts) is not
		// renamed from one of them: it would move the other contact's rows with it.
		var err error
		var sharedAC, sharedSf string
		err = tx.QueryRow(ctx, `
			SELECT ac.id::text, COALESCE(ac.sf_id, '') FROM account_contact ac
			WHERE ac.user_id = $1 AND ac.is_active IS DISTINCT FROM FALSE
			  AND ac.sf_id IS DISTINCT FROM NULLIF($2::text, '')
			ORDER BY ac.id LIMIT 1`, found.id, contactSfID).Scan(&sharedAC, &sharedSf)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return membershipUser{}, fmt.Errorf("upsert membership: check shared user: %w", err)
		}
		if err == nil {
			return membershipUser{}, &apierror.ConflictError{Msg: fmt.Sprintf("user %s is also linked to contact %s (account contact %s), so its address is not changed from contact %s; needs manual review", found.id, sharedSf, sharedAC, contactSfID)}
		}
		// Another row at the new address, whoever it is and whatever its state,
		// makes the address ambiguous: refuse rather than create a second user
		// who shares it. The message carries ids only.
		var other string
		err = tx.QueryRow(ctx, `SELECT id::text FROM "user" WHERE (LOWER(email) = $1 OR LOWER(user_name) = $1) AND id <> $2 ORDER BY id LIMIT 1`, email, found.id).Scan(&other)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return membershipUser{}, fmt.Errorf("upsert membership: check new address: %w", err)
		}
		if err == nil {
			return membershipUser{}, &apierror.ConflictError{Msg: fmt.Sprintf("user %s cannot take the contact's new email: user %s already holds it", found.id, other)}
		}
		out.EmailChanged = previous != ""
		out.PreviousEmail = previous
		renamed = true
		out.UserName = email
	}

	// Existing row: refresh profile fields and stamp the Salesforce id; when the
	// address changed, user_name follows it. A blank id (deferred write) keeps
	// whatever id the row already has.
	if _, err := tx.Exec(ctx, `
		UPDATE "user"
		SET name = COALESCE($2, name), first_name = COALESCE($3, first_name), last_name = COALESCE($4, last_name),
		    email = $5, user_name = CASE WHEN $10::boolean THEN $5 ELSE user_name END, is_system_user = $6, sf_id = CASE WHEN $7::text IS NOT NULL AND NOT EXISTS (
		        SELECT 1 FROM account_contact o WHERE o.user_id = $1 AND o.is_active IS DISTINCT FROM FALSE
		          AND o.sf_id IS NOT NULL AND o.sf_id <> $7::text) THEN $7::text ELSE sf_id END,
		    updated_on = NOW(), updated_by = $8,
		    is_active = CASE WHEN $9 THEN TRUE ELSE is_active END
		WHERE id = $1`,
		found.id, nullIfBlank(in.ContactName), nullIfBlank(in.ContactFirstName), nullIfBlank(in.ContactLastName),
		email, in.IsCsIntegrationUser, nullIfBlank(contactSfID), actor,
		// Only a replacement contact reactivates (either writer); the same contact never does.
		replacedContact && in.State != domain.MembershipStateDeactivated, renamed); err != nil {
		return membershipUser{}, fmt.Errorf("upsert membership: update user: %w", err)
	}
	if renamed {
		if _, err := tx.Exec(ctx, `UPDATE account_contact SET user_name = $2, updated_on = NOW(), updated_by = $3 WHERE user_id = $1`, found.id, email, actor); err != nil {
			return membershipUser{}, fmt.Errorf("upsert membership: move account_contact user_name: %w", err)
		}
	}
	return out, nil
}

// syncGlobalRoles grants every role in wanted that the user does not already
// hold, and revokes every role in managed that wanted does not list.
//
// managed is the {customer, partner} pair when the contact's account
// classification is known (both writers, the Contact writer and the
// membership upsert, compute it from the same basis), so a reclassified
// account flips the role instead of leaving the user with both. It is empty
// when the classification is unknown, and then nothing is revoked. The admin
// pair is never managed here: syncDerivedAdminRole decides it from the
// user's whole set of memberships.
func syncGlobalRoles(ctx context.Context, tx querier, userID string, wanted, managed []string, actor string) error {
	if len(wanted) > 0 {
		roleIDs := map[string]string{}
		rows, err := tx.Query(ctx, `SELECT id, name FROM role WHERE name = ANY($1::text[])`, wanted)
		if err != nil {
			return fmt.Errorf("upsert membership: resolve roles: %w", err)
		}
		for rows.Next() {
			var id, name string
			if err := rows.Scan(&id, &name); err != nil {
				rows.Close()
				return fmt.Errorf("upsert membership: scan role: %w", err)
			}
			roleIDs[name] = id
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return fmt.Errorf("upsert membership: iterate roles: %w", err)
		}
		for _, name := range wanted {
			if _, ok := roleIDs[name]; !ok {
				return &apierror.ServiceUnavailableError{Msg: fmt.Sprintf("role %q is not seeded in the role table", name)}
			}
		}

		held := map[string]bool{}
		hrows, err := tx.Query(ctx, `SELECT r.name FROM user_role ur JOIN role r ON r.id = ur.role_id WHERE ur.user_id = $1`, userID)
		if err != nil {
			return fmt.Errorf("upsert membership: query user roles: %w", err)
		}
		for hrows.Next() {
			var name string
			if err := hrows.Scan(&name); err != nil {
				hrows.Close()
				return fmt.Errorf("upsert membership: scan user role: %w", err)
			}
			held[name] = true
		}
		hrows.Close()
		if err := hrows.Err(); err != nil {
			return fmt.Errorf("upsert membership: iterate user roles: %w", err)
		}

		for _, name := range wanted {
			if held[name] {
				continue
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO user_role (id, created_on, updated_on, created_by, updated_by, user_id, role_id)
				VALUES (gen_random_uuid(), NOW(), NOW(), $1, $1, $2, $3)`, actor, userID, roleIDs[name]); err != nil {
				return fmt.Errorf("upsert membership: grant role %s: %w", name, err)
			}
		}
	}

	var revoke []string
	for _, m := range managed {
		if !slices.Contains(wanted, m) {
			revoke = append(revoke, m)
		}
	}
	if len(revoke) > 0 {
		if _, err := tx.Exec(ctx, `
			DELETE FROM user_role ur USING role r
			WHERE ur.role_id = r.id AND ur.user_id = $1 AND r.name = ANY($2::text[])`, userID, revoke); err != nil {
			return fmt.Errorf("upsert membership: revoke roles: %w", err)
		}
	}
	return nil
}

// syncDerivedAdminRole decides the user's account-level admin role from ALL
// of their memberships and grants or revokes the managed roles accordingly.
//
// Admin is stored per project (the ADMIN project_role, reached through the
// Admin project_group — migration 0128). The account-level role is derived
// from it: the user is an admin when ANY of their live (non-DEACTIVATED)
// memberships carries the ADMIN project role, or when the contact's own
// Salesforce isCsAdmin flag is set.
//
// WHICH admin role that is — customer_admin or partner_admin — is adminRole,
// chosen by the caller from the contact's account classification (Partner
// gives partner_admin, anything else customer_admin), the same basis the
// {customer, partner} pair follows. The role describes the kind of
// organisation the person belongs to, so it is one role, not one per kind of
// membership: every managed role other than adminRole is revoked, and
// adminRole itself is revoked when the user is not an admin. (It used to be
// split by `ac.account_id <> p.account_id` per membership, which disagreed
// with the classification for a partner's employee on the partner's own
// project and for a related contact on another account's project.)
//
// This also replaces an older revoke rule that read `managed - wanted` from
// the single membership being processed, which meant processing one
// non-admin membership stripped the user's admin on every project they had.
// The query here cannot do that: it is computed over the user's memberships,
// run after the membership in hand has already been written, so the answer
// accounts for the change being made and for every project not involved in
// it. Do not narrow it to the membership in hand.
//
// adminRole empty (an integration user) means no admin role applies: nothing
// is granted and any managed one still held is revoked. The bool returned is
// whether the user ends up holding adminRole.
func syncDerivedAdminRole(ctx context.Context, tx querier, userID, adminRole string, managed []string, isCsAdmin bool, actor string) (bool, error) {
	var adminMembership bool
	if adminRole != "" {
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1
				FROM "user" u
				JOIN account_contact ac ON ac.user_id = u.id
				JOIN project_contact pc ON pc.account_contact_id = ac.id
				JOIN project_contact_group pcg ON pcg.project_contact_id = pc.id
				JOIN project_group_role pgr ON pgr.project_group_id = pcg.project_group_id
				JOIN project_role pr ON pr.id = pgr.project_role_id
				JOIN project proj ON proj.id = pc.project_id
				LEFT JOIN account acct ON acct.id = proj.account_id
				WHERE u.id = $1
				  AND pr.role = 'ADMIN'::project_role_enum
				  -- Admin on an internal project is that project's Admin group only;
				  -- counting it here would make the person an admin of every project.
				  AND NOT (COALESCE(acct.is_internal, FALSE)
				           AND NULLIF(BTRIM(proj.sf_id), '') IS NULL
				           AND NULLIF(BTRIM(acct.sf_id), '') IS NULL)
				  AND (pc.state IS NULL OR pc.state <> 'DEACTIVATED'::project_contact_state_enum))`,
			userID).Scan(&adminMembership); err != nil {
			return false, fmt.Errorf("upsert membership: derive account admin role: %w", err)
		}
	}
	isAdmin := adminRole != "" && (adminMembership || isCsAdmin)

	var revoke []string
	for _, m := range managed {
		if isAdmin && m == adminRole {
			if _, err := tx.Exec(ctx, `
				INSERT INTO user_role (id, created_on, updated_on, created_by, updated_by, user_id, role_id)
				SELECT gen_random_uuid(), NOW(), NOW(), $1, $1, $2, r.id
				FROM role r
				WHERE r.name = $3
				  AND NOT EXISTS (SELECT 1 FROM user_role ur WHERE ur.user_id = $2 AND ur.role_id = r.id)`,
				actor, userID, m); err != nil {
				return false, fmt.Errorf("upsert membership: grant role %s: %w", m, err)
			}
			continue
		}
		revoke = append(revoke, m)
	}
	if len(revoke) > 0 {
		if _, err := tx.Exec(ctx, `
			DELETE FROM user_role ur USING role r
			WHERE ur.role_id = r.id AND ur.user_id = $1 AND r.name = ANY($2::text[])`, userID, revoke); err != nil {
			return false, fmt.Errorf("upsert membership: revoke roles: %w", err)
		}
	}
	return isAdmin, nil
}

// upsertAccountContact resolves the contact's account_contact row on
// accountID (by sf_id, then by user), inserting it when absent, and
// marks it active. Whenever it writes user_id it writes the user's own
// user_name beside it, so the text column never disagrees with the link. isPrimary is Salesforce's primary_contact__c: written on
// insert and on update when known, FALSE on insert and untouched on update
// when nil.
func upsertAccountContact(ctx context.Context, tx querier, contactSfID, accountID, userID, userName string, isPrimary *bool, actor, adoptProjectContactID string) (id string, created bool, err error) {
	var copies int64
	contactSfID = strings.TrimSpace(contactSfID)
	// A blank id (deferred write) is not a key -- see upsertMembershipUser.
	if contactSfID != "" {
		err = tx.QueryRow(ctx, `
		SELECT ac.id, count(*) OVER () FROM account_contact ac WHERE ac.sf_id = $1 AND ac.account_id = $2
		ORDER BY EXISTS (SELECT 1 FROM project_contact pc WHERE pc.account_contact_id = ac.id) DESC, ac.created_on, ac.id
		LIMIT 1`, contactSfID, accountID).Scan(&id, &copies)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return "", false, fmt.Errorf("upsert membership: resolve account_contact by sf_id: %w", err)
		}
		warnDuplicateSfID(ctx, "account_contact", contactSfID, id, copies)
	}
	if id == "" {
		err = tx.QueryRow(ctx, `
			SELECT id FROM account_contact WHERE account_id = $1 AND user_id = $2
			ORDER BY created_on LIMIT 1`, accountID, userID).Scan(&id)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return "", false, fmt.Errorf("upsert membership: resolve account_contact: %w", err)
		}
	}
	// A deferred row being completed: its account_contact was created under
	// the project's account with no sf_id. If Salesforce put the contact on
	// a different account (so the lookups above missed), adopt that row and
	// move it to the resolved account rather than inserting a second one.
	if id == "" && strings.TrimSpace(adoptProjectContactID) != "" {
		err = tx.QueryRow(ctx, `
			SELECT ac.id FROM project_contact pc
			JOIN account_contact ac ON ac.id = pc.account_contact_id
			WHERE pc.id = $1 AND ac.sf_id IS NULL AND ac.user_id = $2`, adoptProjectContactID, userID).Scan(&id)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return "", false, fmt.Errorf("upsert membership: resolve deferred account_contact: %w", err)
		}
		if id != "" {
			if _, err = tx.Exec(ctx, `
				UPDATE account_contact
				SET account_id = $2, is_active = TRUE, sf_id = COALESCE($3, sf_id), is_primary_contact = COALESCE($5::boolean, is_primary_contact),
				    user_id = $6, user_name = $7, updated_on = NOW(), updated_by = $4
				WHERE id = $1`,
				id, accountID, nullIfBlank(contactSfID), actor, isPrimary, userID, userName); err != nil {
				return "", false, fmt.Errorf("upsert membership: move deferred account_contact: %w", err)
			}
			return id, false, nil
		}
	}
	if id == "" {
		err = tx.QueryRow(ctx, `
			INSERT INTO account_contact (id, created_on, updated_on, created_by, updated_by,
				is_active, user_name, is_primary_contact, account_id, sf_id, user_id)
			VALUES (gen_random_uuid(), NOW(), NOW(), $1, $1, TRUE, $2, COALESCE($5::boolean, FALSE), $3, $4, $6)
			RETURNING id`, actor, userName, accountID, nullIfBlank(contactSfID), isPrimary, userID).Scan(&id)
		if err != nil {
			return "", false, fmt.Errorf("upsert membership: insert account_contact: %w", err)
		}
		return id, true, nil
	}
	if _, err = tx.Exec(ctx, `
		UPDATE account_contact
		SET is_active = TRUE, sf_id = COALESCE($2, sf_id), is_primary_contact = COALESCE($4::boolean, is_primary_contact),
		    user_id = $5, user_name = $6, updated_on = NOW(), updated_by = $3
		WHERE id = $1`,
		id, nullIfBlank(contactSfID), actor, isPrimary, userID, userName); err != nil {
		return "", false, fmt.Errorf("upsert membership: update account_contact: %w", err)
	}
	return id, false, nil
}

// upsertProjectContact writes the membership row and reports the state it
// held beforehand. previousState is empty when the row was created here; the
// ingest's echo suppression reads it to tell "Salesforce moved this state"
// apart from "this is our own portal write coming back".
func upsertProjectContact(ctx context.Context, tx pgx.Tx, in domain.SalesforceMembershipUpsert, projectID, accountContactID, actor string) (id string, created bool, previousState string, err error) {
	var prior *string
	var copies int64
	membershipSfID := strings.TrimSpace(in.MembershipSfID)
	if target := strings.TrimSpace(in.TargetProjectContactID); target != "" {
		// A write keyed by row id names its row; never match another one.
		err = tx.QueryRow(ctx, `
			SELECT id, state::text FROM project_contact WHERE id = $1::uuid AND project_id = $2::uuid`,
			target, projectID).Scan(&id, &prior)
		if errors.Is(err, pgx.ErrNoRows) {
			return "", false, "", &apierror.NotFoundError{Msg: msgContactNotOnProject}
		}
		if err != nil {
			return "", false, "", fmt.Errorf("upsert membership: resolve project_contact by id: %w", err)
		}
	} else if membershipSfID != "" {
		// A blank id (deferred write) is not a key -- see upsertMembershipUser.
		err = tx.QueryRow(ctx, `
		SELECT pc.id, pc.state::text, count(*) OVER () FROM project_contact pc WHERE pc.sf_id = $1
		ORDER BY EXISTS (SELECT 1 FROM project_contact_group g WHERE g.project_contact_id = pc.id) DESC, pc.created_on, pc.id
		LIMIT 1`, membershipSfID).Scan(&id, &prior, &copies)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return "", false, "", fmt.Errorf("upsert membership: resolve project_contact by sf_id: %w", err)
		}
		warnDuplicateSfID(ctx, "project_contact", membershipSfID, id, copies)
	}
	if id == "" {
		err = tx.QueryRow(ctx, `
			SELECT id, state::text FROM project_contact WHERE project_id = $1 AND account_contact_id = $2
			ORDER BY created_on LIMIT 1`, projectID, accountContactID).Scan(&id, &prior)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return "", false, "", fmt.Errorf("upsert membership: resolve project_contact: %w", err)
		}
	}
	// A deferred row being completed is stamped in place, whatever account
	// its account_contact ended up under (see upsertAccountContact).
	if id == "" && strings.TrimSpace(in.AdoptProjectContactID) != "" {
		err = tx.QueryRow(ctx, `
			SELECT id, state::text FROM project_contact WHERE id = $1 AND project_id = $2 AND sf_id IS NULL`,
			in.AdoptProjectContactID, projectID).Scan(&id, &prior)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return "", false, "", fmt.Errorf("upsert membership: resolve deferred project_contact: %w", err)
		}
	}
	if prior != nil {
		previousState = *prior
	}
	email := strings.ToLower(strings.TrimSpace(in.Email))
	if id == "" {
		err = tx.QueryRow(ctx, `
			INSERT INTO project_contact (id, created_on, updated_on, created_by, updated_by,
				email, state, account_contact_id, project_id, sf_id)
			VALUES (gen_random_uuid(), NOW(), NOW(), $1, $1, $2, $3::project_contact_state_enum, $4, $5, $6)
			RETURNING id`, actor, email, in.State, accountContactID, projectID, nullIfBlank(membershipSfID)).Scan(&id)
		if err != nil {
			return "", false, "", fmt.Errorf("upsert membership: insert project_contact: %w", err)
		}
		return id, true, "", nil
	}
	if _, err = tx.Exec(ctx, `
		UPDATE project_contact
		SET email = $2, state = $3::project_contact_state_enum, account_contact_id = $4, sf_id = COALESCE($5, sf_id),
		    updated_on = NOW(), updated_by = $6
		WHERE id = $1`,
		id, email, in.State, accountContactID, nullIfBlank(membershipSfID), actor); err != nil {
		return "", false, "", fmt.Errorf("upsert membership: update project_contact: %w", err)
	}
	return id, false, previousState, nil
}

func syncProjectGroups(ctx context.Context, tx pgx.Tx, projectContactID string, groups []string, keepStale bool, actor string) error {
	groupIDs := map[string]string{}
	if len(groups) > 0 {
		rows, err := tx.Query(ctx, `SELECT id, "group" FROM project_group WHERE "group" = ANY($1::text[])`, groups)
		if err != nil {
			return fmt.Errorf("upsert membership: resolve project groups: %w", err)
		}
		for rows.Next() {
			var id, name string
			if err := rows.Scan(&id, &name); err != nil {
				rows.Close()
				return fmt.Errorf("upsert membership: scan project group: %w", err)
			}
			groupIDs[name] = id
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return fmt.Errorf("upsert membership: iterate project groups: %w", err)
		}
		for _, g := range groups {
			if _, ok := groupIDs[g]; !ok {
				return &apierror.ServiceUnavailableError{Msg: fmt.Sprintf("project group %q is not present in project_group", g)}
			}
		}
	}

	wanted := make([]string, 0, len(groupIDs))
	for _, id := range groupIDs {
		wanted = append(wanted, id)
	}
	// Remove memberships outside the target set (an empty set removes all),
	// unless the caller only adds (the admin resync never deletes).
	if !keepStale {
		if _, err := tx.Exec(ctx, `
		DELETE FROM project_contact_group
		WHERE project_contact_id = $1 AND NOT (project_group_id::text = ANY($2::text[]))`,
			projectContactID, wanted); err != nil {
			return fmt.Errorf("upsert membership: remove project groups: %w", err)
		}
	}
	// Add the missing ones.
	for _, gid := range wanted {
		if _, err := tx.Exec(ctx, `
			INSERT INTO project_contact_group (id, created_on, updated_on, created_by, updated_by, project_group_id, project_contact_id)
			SELECT gen_random_uuid(), NOW(), NOW(), $1, $1, $2, $3
			WHERE NOT EXISTS (
				SELECT 1 FROM project_contact_group WHERE project_group_id = $2 AND project_contact_id = $3)`,
			actor, gid, projectContactID); err != nil {
			return fmt.Errorf("upsert membership: add project group: %w", err)
		}
	}
	return nil
}

func nullIfBlank(s string) *string {
	t := strings.TrimSpace(s)
	if t == "" {
		return nil
	}
	return &t
}
