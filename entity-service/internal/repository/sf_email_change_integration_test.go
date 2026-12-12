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
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// Live-database tests for a contact's email change: identity resolution, the
// new-address collision guard, the fail-closed visibility rule, registration
// bound to the linked user, and a deactivation that must not fail open.
// Skipped unless ENTITY_TEST_DATABASE_URL is set; migrations 0339-0342 must be
// applied. All values are fictional.

const (
	sceAccount  = "5ce00000-0000-4000-8000-000000000001"
	sceProject  = "5ce00000-0000-4000-8000-000000000002"
	sceAcctSf   = "001SCEACCOUNT0001"
	sceContact1 = "003SCECONTACT0001"
	sceContact2 = "003SCECONTACT0002"
	sceMember1  = "a0eSCEMEMBER00001"
)

type sceEnv struct {
	t    *testing.T
	pool *pgxpool.Pool
}

func newSceEnv(t *testing.T) *sceEnv {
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
	e := &sceEnv{t: t, pool: pool}
	e.clean()
	t.Cleanup(e.clean)
	e.exec(`INSERT INTO account (id, created_on, updated_on, created_by, updated_by, name, number, sf_id)
	        VALUES ($1, now(), now(), 'sce', 'sce', 'SCE Account', 'SCE-ACC', $2)`, sceAccount, sceAcctSf)
	e.exec(`INSERT INTO project (id, created_on, updated_on, created_by, updated_by, key, name, account_id)
	        VALUES ($1, now(), now(), 'sce', 'sce', 'SCEPROJ', 'SCE Project', $2)`, sceProject, sceAccount)
	return e
}

func (e *sceEnv) exec(sql string, args ...any) {
	e.t.Helper()
	if _, err := e.pool.Exec(context.Background(), sql, args...); err != nil {
		e.t.Fatalf("exec %.60s: %v", sql, err)
	}
}

func (e *sceEnv) clean() {
	ctx := context.Background()
	_, _ = e.pool.Exec(ctx, `DELETE FROM project_contact WHERE created_by = 'sce' OR updated_by IN ('sce', 'salesforce-sync') AND project_id = $1`, sceProject)
	_, _ = e.pool.Exec(ctx, `DELETE FROM project WHERE id = $1`, sceProject)
	_, _ = e.pool.Exec(ctx, `DELETE FROM account WHERE id = $1`, sceAccount)
	_, _ = e.pool.Exec(ctx, `DELETE FROM "user" WHERE created_by = 'sce' OR user_name LIKE 'sce-%' OR email LIKE '%@sce.example.com' OR sf_id LIKE '003SCE%'`)
}

// user inserts an active EXTERNAL user and returns its id.
func (e *sceEnv) user(userName, email, sfID string) string {
	e.t.Helper()
	var id string
	var sf any
	if sfID != "" {
		sf = sfID
	}
	if err := e.pool.QueryRow(context.Background(), `
		INSERT INTO "user" (id, created_on, updated_on, created_by, updated_by, user_name, email, is_active, sf_id)
		VALUES (gen_random_uuid(), now(), now(), 'sce', 'sce', $1, $2, true, $3) RETURNING id::text`, userName, email, sf).Scan(&id); err != nil {
		e.t.Fatalf("user: %v", err)
	}
	e.exec(`UPDATE "user" SET user_type = 'EXTERNAL'::user_type_enum WHERE id = $1`, id)
	return id
}

// membership links a new account_contact to userID and a project_contact to it.
func (e *sceEnv) membership(userID, userName, acSf, pcSf, pcEmail, state string) (acID, pcID string) {
	e.t.Helper()
	var ac, pc any
	if acSf != "" {
		ac = acSf
	}
	if pcSf != "" {
		pc = pcSf
	}
	if err := e.pool.QueryRow(context.Background(), `
		INSERT INTO account_contact (id, created_on, updated_on, created_by, updated_by, user_name, user_id, account_id, sf_id)
		VALUES (gen_random_uuid(), now(), now(), 'sce', 'sce', $1, $2, $3, $4) RETURNING id::text`, userName, userID, sceAccount, ac).Scan(&acID); err != nil {
		e.t.Fatalf("account_contact: %v", err)
	}
	if err := e.pool.QueryRow(context.Background(), `
		INSERT INTO project_contact (id, created_on, updated_on, created_by, updated_by, email, account_contact_id, project_id, state, sf_id)
		VALUES (gen_random_uuid(), now(), now(), 'sce', 'sce', $1, $2, $3, $4::project_contact_state_enum, $5) RETURNING id::text`,
		pcEmail, acID, sceProject, state, pc).Scan(&pcID); err != nil {
		e.t.Fatalf("project_contact: %v", err)
	}
	return acID, pcID
}

func (e *sceEnv) contactUpsert(in domain.SalesforceContactUpsert) (domain.SalesforceContactUpsertResult, error) {
	e.t.Helper()
	var res domain.SalesforceContactUpsertResult
	err := sceTx(e.pool, func(tx pgx.Tx) error {
		var err error
		res, err = upsertContactTx(context.Background(), tx, in)
		return err
	})
	return res, err
}

func sceContactIn(sfID, email string) domain.SalesforceContactUpsert {
	return domain.SalesforceContactUpsert{ContactSfID: sfID, Email: email, Name: "Jane Doe", AccountID: sceAccount, AccountSfID: sceAcctSf}
}

func (e *sceEnv) str(sql string, args ...any) string {
	e.t.Helper()
	var s *string
	if err := e.pool.QueryRow(context.Background(), sql, args...).Scan(&s); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		e.t.Fatalf("query %.60s: %v", sql, err)
	}
	if s == nil {
		return ""
	}
	return *s
}

func (e *sceEnv) count(sql string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		e.t.Fatalf("count: %v", err)
	}
	return n
}

// The incident: an address edit used to rewrite "user".email but leave the
// account_contact link and user_name behind; a later contact for the new
// address then collided with the old user_name and created a duplicate.
func TestContactEmailChangeKeepsOneUserAndTheLink(t *testing.T) {
	e := newSceEnv(t)
	uid := e.user("sce-jane@sce.example.com", "jane.doe@sce.example.com", sceContact1)
	acID, _ := e.membership(uid, "sce-jane@sce.example.com", sceContact1, sceMember1, "jane.doe@sce.example.com", "REGISTERED")

	res, err := e.contactUpsert(sceContactIn(sceContact1, "jane.roe@sce.example.com"))
	if err != nil {
		t.Fatalf("upsert: %v", err)
	}
	if res.UserID != uid || !res.EmailChanged || res.PreviousEmail != "jane.doe@sce.example.com" || res.CreatedUser {
		t.Fatalf("result = %+v", res)
	}
	if got := e.str(`SELECT email FROM "user" WHERE id = $1`, uid); got != "jane.roe@sce.example.com" {
		t.Errorf("email = %q", got)
	}
	if got := e.str(`SELECT user_name FROM "user" WHERE id = $1`, uid); got != "jane.roe@sce.example.com" {
		t.Errorf("user_name must follow the address, got %q", got)
	}
	if got := e.str(`SELECT user_name FROM account_contact WHERE id = $1`, acID); got != "jane.roe@sce.example.com" {
		t.Errorf("account_contact.user_name must move with it, got %q", got)
	}
	if res.AccountContactID != acID || e.str(`SELECT user_id::text FROM account_contact WHERE id = $1`, acID) != uid {
		t.Errorf("the account_contact must stay linked to the same user")
	}
	if n := e.count(`SELECT count(*) FROM "user" WHERE created_by = 'sce' OR sf_id = $1`, sceContact1); n != 1 {
		t.Errorf("users = %d, want 1", n)
	}
	// The old address no longer resolves, the new one does, at once.
	ar := &accessRepo{db: e.pool}
	if us, _ := ar.UsersByEmail(context.Background(), "jane.doe@sce.example.com"); len(us) != 0 {
		t.Errorf("old address still resolves: %d", len(us))
	}
	if us, _ := ar.UsersByEmail(context.Background(), "jane.roe@sce.example.com"); len(us) != 1 {
		t.Errorf("new address does not resolve: %d", len(us))
	}
}

// A legacy user with no sf_id is found through the contact's account_contact,
// not duplicated; a replaced contact (new sf_id, same address) reuses the user.
func TestContactResolvesLegacyUserAndReplacedContact(t *testing.T) {
	e := newSceEnv(t)
	uid := e.user("sce-legacy@sce.example.com", "legacy@sce.example.com", "")
	e.membership(uid, "sce-legacy@sce.example.com", sceContact1, "", "legacy@sce.example.com", "REGISTERED")

	res, err := e.contactUpsert(sceContactIn(sceContact1, "legacy.new@sce.example.com"))
	if err != nil || res.UserID != uid || res.CreatedUser || !res.EmailChanged {
		t.Fatalf("legacy via account_contact: res = %+v err = %v", res, err)
	}
	res, err = e.contactUpsert(sceContactIn(sceContact2, "legacy.new@sce.example.com"))
	if err != nil || res.UserID != uid || res.CreatedUser || res.EmailChanged {
		t.Fatalf("replaced contact: res = %+v err = %v", res, err)
	}
}

// A row found only by user_name that is someone else's is refused (ids only),
// not taken over and not duplicated; the row is left untouched.
func TestUserNameHeldBySomeoneElseIsRefused(t *testing.T) {
	e := newSceEnv(t)
	for _, sf := range []string{"", "003SCEOTHER0001"} {
		other := e.user("held"+sf+"@sce.example.com", "other"+sf+"@sce.example.com", sf)
		_, err := e.contactUpsert(sceContactIn(sceContact1, "held"+sf+"@sce.example.com"))
		var ce *apierror.ConflictError
		if !errors.As(err, &ce) {
			t.Fatalf("sf %q: err = %v, want ConflictError", sf, err)
		}
		if !strings.Contains(ce.Msg, other) || strings.Contains(ce.Msg, "@") {
			t.Errorf("message must name the user id and no address: %q", ce.Msg)
		}
		if got := e.str(`SELECT email FROM "user" WHERE id = $1`, other); got != "other"+sf+"@sce.example.com" {
			t.Errorf("the other user's email was rewritten: %q", got)
		}
	}
}

// An address that is another user's user_name (not its email) is refused too,
// so the unique user_name constraint is never what fails.
func TestEmailChangeOntoAnotherUsersUserNameIsRefused(t *testing.T) {
	e := newSceEnv(t)
	uid := e.user("sce-k@sce.example.com", "k@sce.example.com", sceContact1)
	e.membership(uid, "sce-k@sce.example.com", sceContact1, "", "k@sce.example.com", "REGISTERED")
	holder := e.user("taken@sce.example.com", "someone.else@sce.example.com", "003SCEHOLDER001")
	_, err := e.contactUpsert(sceContactIn(sceContact1, "Taken@sce.example.com"))
	var ce *apierror.ConflictError
	if !errors.As(err, &ce) || !strings.Contains(ce.Msg, holder) || strings.Contains(ce.Msg, "@") {
		t.Fatalf("err = %v, want ConflictError naming ids only", err)
	}
}

// An address held by any other user, active or not, is refused with ids only.
func TestEmailChangeOntoAnotherUsersAddressIsRefused(t *testing.T) {
	e := newSceEnv(t)
	uid := e.user("sce-a@sce.example.com", "a@sce.example.com", sceContact1)
	e.membership(uid, "sce-a@sce.example.com", sceContact1, "", "a@sce.example.com", "REGISTERED")
	holder := e.user("sce-b@sce.example.com", "b@sce.example.com", "")
	e.exec(`UPDATE "user" SET is_active = false WHERE id = $1`, holder)

	_, err := e.contactUpsert(sceContactIn(sceContact1, "B@sce.example.com"))
	var ce *apierror.ConflictError
	if !errors.As(err, &ce) {
		t.Fatalf("err = %v, want ConflictError", err)
	}
	if !strings.Contains(ce.Msg, uid) || !strings.Contains(ce.Msg, holder) || strings.Contains(ce.Msg, "@") {
		t.Errorf("message must name both ids and no address: %q", ce.Msg)
	}
	if got := e.str(`SELECT email FROM "user" WHERE id = $1`, uid); got != "a@sce.example.com" {
		t.Errorf("email changed despite the refusal: %q", got)
	}
}

// Visibility: the membership's address alone grants nothing.
func TestVisibilityRequiresTheLinkedUserToHoldTheAddress(t *testing.T) {
	e := newSceEnv(t)
	ar := &accessRepo{db: e.pool}
	ctx := context.Background()

	// Linked to a user with another address: no grant.
	linked := e.user("sce-c@sce.example.com", "c.new@sce.example.com", "")
	e.membership(linked, "sce-c@sce.example.com", "", "", "c.old@sce.example.com", "REGISTERED")
	// Someone else (two users share an address) holds the membership's address.
	e.user("sce-d1@sce.example.com", "c.old@sce.example.com", "")
	e.user("sce-d2@sce.example.com", "c.old@sce.example.com", "")
	if ids, err := ar.RegisteredProjectIDs(ctx, "c.old@sce.example.com"); err != nil || len(ids) != 0 {
		t.Fatalf("ids = %v err = %v, want none", ids, err)
	}

	// No linked user at all: fails closed.
	e.exec(`INSERT INTO account_contact (id, created_on, updated_on, created_by, updated_by, user_name, account_id)
	        VALUES ('5ce00000-0000-4000-8000-0000000000a1', now(), now(), 'sce', 'sce', 'no-such-user', $1)`, sceAccount)
	e.exec(`INSERT INTO project_contact (id, created_on, updated_on, created_by, updated_by, email, account_contact_id, project_id, state)
	        VALUES (gen_random_uuid(), now(), now(), 'sce', 'sce', 'e@sce.example.com', '5ce00000-0000-4000-8000-0000000000a1', $1, 'REGISTERED')`, sceProject)
	e.user("sce-e@sce.example.com", "e@sce.example.com", "")
	if ids, _ := ar.RegisteredProjectIDs(ctx, "e@sce.example.com"); len(ids) != 0 {
		t.Errorf("an unlinked membership granted %v", ids)
	}

	// Matching link: granted, and the RLS id list agrees.
	good := e.user("sce-f@sce.example.com", "f@sce.example.com", "")
	e.membership(good, "sce-f@sce.example.com", "", "", "f@sce.example.com", "REGISTERED")
	if ids, _ := ar.RegisteredProjectIDs(ctx, "f@sce.example.com"); len(ids) != 1 || ids[0] != sceProject {
		t.Errorf("ids = %v, want the project", ids)
	}
	var list string
	tx, _ := e.pool.Begin(ctx)
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, setViewerProjectIDsSQL, "f@sce.example.com"); err != nil {
		t.Fatal(err)
	}
	_ = tx.QueryRow(ctx, `SELECT current_setting('app.viewer_project_ids', true)`).Scan(&list)
	if !strings.Contains(list, sceProject) {
		t.Errorf("viewer_project_ids = %q", list)
	}
	if _, err := tx.Exec(ctx, setViewerProjectIDsSQL, "c.old@sce.example.com"); err != nil {
		t.Fatal(err)
	}
	_ = tx.QueryRow(ctx, `SELECT current_setting('app.viewer_project_ids', true)`).Scan(&list)
	if strings.Contains(list, sceProject) {
		t.Errorf("stale address granted via RLS list: %q", list)
	}
}

// Registration is bound to the linked user.
func TestRegistrationIsBoundToTheLinkedUser(t *testing.T) {
	e := newSceEnv(t)
	rr := &registrationRepo{db: e.pool}
	ctx := context.Background()
	linked := e.user("sce-g@sce.example.com", "g.new@sce.example.com", "")
	e.membership(linked, "sce-g@sce.example.com", "003SCEG00000001", "a0eSCEG00000001", "g.old@sce.example.com", "INVITED")
	e.user("sce-h@sce.example.com", "g.old@sce.example.com", "")
	got, err := rr.InvitedMembershipsByEmail(ctx, "g.old@sce.example.com")
	if err != nil || len(got) != 0 {
		t.Fatalf("a different person at the old address got %v (err %v)", got, err)
	}
	ok := e.user("sce-i@sce.example.com", "i@sce.example.com", "")
	e.membership(ok, "sce-i@sce.example.com", "003SCEI00000001", "a0eSCEI00000001", "i@sce.example.com", "INVITED")
	if got, err := rr.InvitedMembershipsByEmail(ctx, "i@sce.example.com"); err != nil || len(got) != 1 {
		t.Fatalf("the linked person got %v (err %v)", got, err)
	}
}

// A DEACTIVATED membership still applies when its user cannot be resolved.
func TestDeactivationAppliesWhenUserResolutionIsAmbiguous(t *testing.T) {
	e := newSceEnv(t)
	u1 := e.user("sce-j1@sce.example.com", "j@sce.example.com", "")
	e.user("sce-j2@sce.example.com", "j@sce.example.com", "")
	_, pcID := e.membership(u1, "sce-j1@sce.example.com", "", sceMember1, "j@sce.example.com", "REGISTERED")

	in := domain.SalesforceMembershipUpsert{
		MembershipSfID: sceMember1, ContactSfID: sceContact1, State: domain.MembershipStateDeactivated,
		Email: "j@sce.example.com", ContactEmail: "j@sce.example.com", ProjectKey: "SCEPROJ", ContactAccountSfID: sceAcctSf,
	}
	err := sceTx(e.pool, func(tx pgx.Tx) error {
		_, err := upsertMembershipTx(context.Background(), tx, in)
		return err
	})
	if err != nil {
		t.Fatalf("deactivation must not fail: %v", err)
	}
	if got := e.str(`SELECT state::text FROM project_contact WHERE id = $1`, pcID); got != "DEACTIVATED" {
		t.Errorf("state = %q", got)
	}
	// The same ambiguity on a live state is still refused.
	in.State = domain.MembershipStateRegistered
	err = sceTx(e.pool, func(tx pgx.Tx) error {
		_, err := upsertMembershipTx(context.Background(), tx, in)
		return err
	})
	var ce *apierror.ConflictError
	if !errors.As(err, &ce) {
		t.Errorf("err = %v, want ConflictError", err)
	}
}

// sceTx runs fn in one transaction, committing when it returns nil.
func sceTx(pool *pgxpool.Pool, fn func(tx pgx.Tx) error) error {
	ctx := context.Background()
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Step 2 never guesses between users: one contact id linked to two distinct
// users is refused with ids only and nothing is rewritten.
func TestAccountContactLinkedToTwoUsersIsRefused(t *testing.T) {
	e := newSceEnv(t)
	u1 := e.user("sce-m1@sce.example.com", "m1@sce.example.com", "")
	u2 := e.user("sce-m2@sce.example.com", "m2@sce.example.com", "")
	e.membership(u1, "sce-m1@sce.example.com", sceContact1, "", "m1@sce.example.com", "REGISTERED")
	e.membership(u2, "sce-m2@sce.example.com", sceContact1, "", "m2@sce.example.com", "REGISTERED")
	_, err := e.contactUpsert(sceContactIn(sceContact1, "m3@sce.example.com"))
	var ce *apierror.ConflictError
	if !errors.As(err, &ce) || !strings.Contains(ce.Msg, u1) || !strings.Contains(ce.Msg, u2) || strings.Contains(ce.Msg, "@") {
		t.Fatalf("err = %v, want ConflictError naming both user ids", err)
	}
	for _, id := range []string{u1, u2} {
		if got := e.str(`SELECT email FROM "user" WHERE id = $1`, id); !strings.HasPrefix(got, "m") || strings.HasPrefix(got, "m3") {
			t.Errorf("a user's email was rewritten: %q", got)
		}
	}
}

// A user linked through the contact but owned by a different contact is not
// taken (step 2), so its address is not rewritten.
func TestLinkedUserOfAnotherContactIsNotTaken(t *testing.T) {
	e := newSceEnv(t)
	owner := e.user("sce-n@sce.example.com", "n@sce.example.com", sceContact2)
	e.membership(owner, "sce-n@sce.example.com", sceContact1, "", "n@sce.example.com", "REGISTERED")
	res, err := e.contactUpsert(sceContactIn(sceContact1, "n.new@sce.example.com"))
	if err != nil {
		t.Fatalf("upsert: %v", err)
	}
	if res.UserID == owner {
		t.Fatalf("took a user that belongs to another contact")
	}
	if got := e.str(`SELECT email FROM "user" WHERE id = $1`, owner); got != "n@sce.example.com" {
		t.Errorf("the other contact's user was rewritten: %q", got)
	}
}

// A non-customer user's address is never rewritten by the ingest.
func TestNonExternalUserAddressIsNeverRewritten(t *testing.T) {
	e := newSceEnv(t)
	uid := e.user("sce-p@sce.example.com", "p@sce.example.com", sceContact1)
	e.exec(`UPDATE "user" SET user_type = 'INTERNAL'::user_type_enum WHERE id = $1`, uid)
	e.membership(uid, "sce-p@sce.example.com", sceContact1, "", "p@sce.example.com", "REGISTERED")
	_, err := e.contactUpsert(sceContactIn(sceContact1, "p.new@sce.example.com"))
	var ce *apierror.ConflictError
	if !errors.As(err, &ce) || !strings.Contains(ce.Msg, uid) || strings.Contains(ce.Msg, "@") {
		t.Fatalf("err = %v, want ConflictError naming the user id", err)
	}
	if got := e.str(`SELECT email FROM "user" WHERE id = $1`, uid); got != "p@sce.example.com" {
		t.Errorf("email rewritten: %q", got)
	}
}

// One user behind two Salesforce contacts (two accounts): an address change on
// one contact must not rename the user and cascade the other contact's rows.
func TestEmailChangeOnASharedUserIsRefused(t *testing.T) {
	e := newSceEnv(t)
	uid := e.user("sce-q@sce.example.com", "q@sce.example.com", sceContact1)
	e.membership(uid, "sce-q@sce.example.com", sceContact1, "", "q@sce.example.com", "REGISTERED")
	e.exec(`INSERT INTO account (id, created_on, updated_on, created_by, updated_by, name, number, sf_id)
	        VALUES ('5ce00000-0000-4000-8000-000000000003', now(), now(), 'sce', 'sce', 'SCE Account 2', 'SCE-ACC2', '001SCEACCOUNT0002')`)
	t.Cleanup(func() {
		_, _ = e.pool.Exec(context.Background(), `DELETE FROM account WHERE id = '5ce00000-0000-4000-8000-000000000003'`)
	})
	e.exec(`INSERT INTO account_contact (id, created_on, updated_on, created_by, updated_by, user_name, user_id, account_id, sf_id)
	        VALUES (gen_random_uuid(), now(), now(), 'sce', 'sce', 'sce-q@sce.example.com', $1, '5ce00000-0000-4000-8000-000000000003', $2)`, uid, sceContact2)

	_, err := e.contactUpsert(sceContactIn(sceContact1, "q.new@sce.example.com"))
	var ce *apierror.ConflictError
	if !errors.As(err, &ce) || !strings.Contains(ce.Msg, uid) || !strings.Contains(ce.Msg, sceContact2) || strings.Contains(ce.Msg, "@") {
		t.Fatalf("err = %v, want ConflictError naming the user and contact ids", err)
	}
	if got := e.str(`SELECT email FROM "user" WHERE id = $1`, uid); got != "q@sce.example.com" {
		t.Errorf("email rewritten: %q", got)
	}
	if n := e.count(`SELECT count(*) FROM account_contact WHERE user_id = $1 AND user_name = 'sce-q@sce.example.com'`, uid); n != 2 {
		t.Errorf("account_contact user_names were cascaded: %d unchanged, want 2", n)
	}
}

// The user's own sf_id is not overwritten while another live contact links to it.
func TestUserSfIDKeptWhileAnotherContactLinks(t *testing.T) {
	e := newSceEnv(t)
	uid := e.user("sce-r@sce.example.com", "r@sce.example.com", sceContact1)
	e.membership(uid, "sce-r@sce.example.com", sceContact1, "", "r@sce.example.com", "REGISTERED")
	if _, err := e.contactUpsert(sceContactIn(sceContact2, "r@sce.example.com")); err != nil {
		t.Fatal(err)
	}
	if got := e.str(`SELECT sf_id FROM "user" WHERE id = $1`, uid); got != sceContact1 {
		t.Errorf("user sf_id = %q, want it kept while the first contact still links", got)
	}
}

// The completeness check counts a contact's live memberships at another address.
func TestCountLiveMembershipsNotAtEmail(t *testing.T) {
	e := newSceEnv(t)
	uid := e.user("sce-s@sce.example.com", "s@sce.example.com", sceContact1)
	e.membership(uid, "sce-s@sce.example.com", sceContact1, "", "S.Old@sce.example.com", "REGISTERED")
	e.membership(uid, "sce-s@sce.example.com", sceContact1, "", "s@sce.example.com", "REGISTERED")
	e.membership(uid, "sce-s@sce.example.com", sceContact1, "", "gone@sce.example.com", "DEACTIVATED")
	repo := &salesforceContactRepo{db: e.pool}
	n, err := repo.CountLiveMembershipsNotAtEmail(context.Background(), sceContact1, "S@sce.example.com")
	if err != nil || n != 1 {
		t.Errorf("n = %d err = %v, want 1 (only the live one at another address)", n, err)
	}
}

// A deactivation applied without a resolvable user still re-derives the admin
// role: a user who was admin only through the deactivated membership loses it.
func TestDeactivationWithoutUserRevokesAdminOnlyHeldThroughIt(t *testing.T) {
	e := newSceEnv(t)
	ctx := context.Background()
	var roleID string
	e.exec(`INSERT INTO role (id, created_on, updated_on, created_by, updated_by, name)
	        SELECT gen_random_uuid(), now(), now(), 'sce', 'sce', 'customer_admin' WHERE NOT EXISTS (SELECT 1 FROM role WHERE name = 'customer_admin')`)
	roleID = e.str(`SELECT id::text FROM role WHERE name = 'customer_admin'`)
	t.Cleanup(func() { _, _ = e.pool.Exec(ctx, `DELETE FROM user_role WHERE created_by = 'sce'`) })

	u1 := e.user("sce-t1@sce.example.com", "t@sce.example.com", "")
	e.user("sce-t2@sce.example.com", "t@sce.example.com", "")
	e.exec(`INSERT INTO user_role (id, created_on, updated_on, created_by, updated_by, user_id, role_id)
	        VALUES (gen_random_uuid(), now(), now(), 'sce', 'sce', $1, $2)`, u1, roleID)
	_, pcP := e.membership(u1, "sce-t1@sce.example.com", "", sceMember1, "t@sce.example.com", "REGISTERED")
	e.exec(`INSERT INTO project_contact_group (id, created_on, updated_on, created_by, updated_by, project_contact_id, project_group_id)
	        SELECT gen_random_uuid(), now(), now(), 'sce', 'sce', $1, id FROM project_group WHERE "group" = 'Admin'`, pcP)
	e.membership(u1, "sce-t1@sce.example.com", "", "", "t@sce.example.com", "REGISTERED") // Q: registered, not admin

	in := domain.SalesforceMembershipUpsert{
		MembershipSfID: sceMember1, ContactSfID: sceContact1, State: domain.MembershipStateDeactivated,
		Email: "t@sce.example.com", ContactEmail: "t@sce.example.com", ProjectKey: "SCEPROJ", ContactAccountSfID: sceAcctSf,
		AdminRoleName: "customer_admin", ManagedAdminRoles: []string{"customer_admin", "partner_admin"},
	}
	err := sceTx(e.pool, func(tx pgx.Tx) error {
		res, err := upsertMembershipTx(ctx, tx, in)
		if err == nil && res.IsAccountAdmin {
			t.Error("IsAccountAdmin must be false after the only admin membership is deactivated")
		}
		return err
	})
	if err != nil {
		t.Fatalf("deactivation: %v", err)
	}
	if n := e.count(`SELECT count(*) FROM user_role WHERE user_id = $1 AND role_id = $2`, u1, roleID); n != 0 {
		t.Errorf("customer_admin still held: %d", n)
	}
}

// failingLookup makes the invitation-membership read fail.
type failingLookup struct{ pgx.Tx }

func (f failingLookup) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	if strings.Contains(sql, "NULLIF(TRIM(pc.sf_id), '') IS NOT NULL") {
		return lookupErrRow{errors.New("simulated read failure")}
	}
	return f.Tx.QueryRow(ctx, sql, args...)
}

type lookupErrRow struct{ err error }

func (r lookupErrRow) Scan(...any) error { return r.err }

// The membership the change is announced through is read in the transaction
// that applies it: a failed read rolls the change back and leaves it pending, so
// the retry still sees an address change and carries the membership.
func TestFailedInviteLookupRollsTheAddressChangeBack(t *testing.T) {
	e := newSceEnv(t)
	uid := e.user("sce-u@sce.example.com", "u@sce.example.com", sceContact1)
	e.membership(uid, "sce-u@sce.example.com", sceContact1, sceMember1, "u@sce.example.com", "REGISTERED")
	ctx := context.Background()

	err := sceTx(e.pool, func(tx pgx.Tx) error {
		_, err := upsertContactTx(ctx, failingLookup{tx}, sceContactIn(sceContact1, "u.new@sce.example.com"))
		return err
	})
	if err == nil {
		t.Fatal("want the failed lookup to fail the write")
	}
	if got := e.str(`SELECT email FROM "user" WHERE id = $1`, uid); got != "u@sce.example.com" {
		t.Fatalf("email = %q, the change must have rolled back", got)
	}

	res, err := e.contactUpsert(sceContactIn(sceContact1, "u.new@sce.example.com"))
	if err != nil || !res.EmailChanged {
		t.Fatalf("retry: res = %+v err = %v, want the change applied", res, err)
	}
	if res.InviteMembership == nil || res.InviteMembership.MembershipSfID != sceMember1 {
		t.Errorf("invite membership = %+v, want the changed contact's own", res.InviteMembership)
	}
}
