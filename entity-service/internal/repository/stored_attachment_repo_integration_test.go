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

// StoredAttachmentRepository against a real Postgres with every migration
// applied (0144/0145 columns, 0150 comment_attachment.work_item_id, 100026 row-
// level security) and row-level security in force: connect as a role that does
// NOT bypass RLS. Skipped without STORED_ATTACHMENT_TEST_DSN.
//
//	STORED_ATTACHMENT_TEST_DSN=postgres://... go test ./internal/repository/ -run StoredAttachment

package repository_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

const (
	saAccount     = "5a000000-0000-0000-0000-000000000001"
	saProject1    = "5a000000-0000-0000-0000-000000000011" // the customer is a member
	saProject2    = "5a000000-0000-0000-0000-000000000012" // the customer is not
	saWIOpen      = "5a000000-0000-0000-0000-000000000021"
	saWIClosed    = "5a000000-0000-0000-0000-000000000022"
	saWIOther     = "5a000000-0000-0000-0000-000000000023" // in project 2
	saWINoProj    = "5a000000-0000-0000-0000-000000000024"
	saDeployment  = "5a000000-0000-0000-0000-000000000031"
	saDeployment2 = "5a000000-0000-0000-0000-000000000032" // in project 2
	saUser        = "5a000000-0000-0000-0000-000000000041"
	saContact     = "5a000000-0000-0000-0000-000000000042"
	saCustomer    = "sa-customer@example.com"
	saStranger    = "sa-stranger@example.com"
)

func storedAttachmentFixture(t *testing.T) (*pgxpool.Pool, repository.StoredAttachmentRepository) {
	t.Helper()
	dsn := os.Getenv("STORED_ATTACHMENT_TEST_DSN")
	if dsn == "" {
		t.Skip("STORED_ATTACHMENT_TEST_DSN not set")
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)

	sys := repository.WithSystemIdentity(context.Background())
	scoped := repository.NewScoped(pool)
	cleanup := func() {
		for _, tbl := range []string{"work_item_attachment", "comment_attachment", "deployment_attachment"} {
			_, _ = scoped.Exec(sys, `DELETE FROM `+tbl+` WHERE created_by IN ($1, $2, 'sa-seed')`, saCustomer, saStranger)
		}
		_, _ = scoped.Exec(sys, `DELETE FROM work_item WHERE id IN ($1, $2, $3, $4)`, saWIOpen, saWIClosed, saWIOther, saWINoProj)
		_, _ = scoped.Exec(sys, `DELETE FROM deployment WHERE id IN ($1, $2)`, saDeployment, saDeployment2)
		_, _ = scoped.Exec(sys, `DELETE FROM project_contact WHERE email = $1`, saCustomer)
		_, _ = scoped.Exec(sys, `DELETE FROM project WHERE id IN ($1, $2)`, saProject1, saProject2)
		_, _ = scoped.Exec(sys, `DELETE FROM account_contact WHERE id = $1`, saContact)
		_, _ = scoped.Exec(sys, `DELETE FROM "user" WHERE id = $1`, saUser)
		_, _ = scoped.Exec(sys, `DELETE FROM account WHERE id = $1`, saAccount)
	}
	cleanup()
	t.Cleanup(cleanup)

	now := time.Now().UTC()
	for _, s := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO account (id, created_on, updated_on, created_by, updated_by, name, number) VALUES ($1, $2, $2, 't', 't', 'SA Account', 'SA-ACC')`, []any{saAccount, now}},
		{`INSERT INTO project (id, created_on, updated_on, created_by, updated_by, key, name, number, account_id) VALUES ($1, $2, $2, 't', 't', 'SAPROJ1', 'SA 1', 'SA-PRJ-1', $3), ($4, $2, $2, 't', 't', 'SAPROJ2', 'SA 2', 'SA-PRJ-2', $3)`, []any{saProject1, now, saAccount, saProject2}},
		{`INSERT INTO deployment (id, created_on, updated_on, created_by, updated_by, number, name, is_active, project_id) VALUES ($1, $2, $2, 't', 't', 'SA-DEP-1', 'SA prod', true, $3), ($4, $2, $2, 't', 't', 'SA-DEP-2', 'SA other', true, $5)`, []any{saDeployment, now, saProject1, saDeployment2, saProject2}},
		{`INSERT INTO "user" (id, created_on, updated_on, user_name, email, user_type) VALUES ($1, $2, $2, 'sa', $3, 'EXTERNAL')`, []any{saUser, now, saCustomer}},
		// the AFTER INSERT trigger recomputes user_type from roles; a membership grants only an EXTERNAL user
		{`UPDATE "user" SET user_type = 'EXTERNAL'::user_type_enum WHERE id = $1`, []any{saUser}},
		{`INSERT INTO account_contact (id, created_on, updated_on, created_by, updated_by, user_name, account_id, user_id) VALUES ($1, $2, $2, 't', 't', 'SA Customer', $3, $4)`, []any{saContact, now, saAccount, saUser}},
		{`INSERT INTO project_contact (id, created_on, updated_on, created_by, updated_by, email, account_contact_id, project_id, state) VALUES (gen_random_uuid(), $1, $1, 't', 't', $2, $3, $4, 'REGISTERED')`, []any{now, saCustomer, saContact, saProject1}},
		{`INSERT INTO work_item (id, created_on, updated_on, created_by, updated_by, number, wso2_id, subject, type, project_id) VALUES
			($1, $5, $5, 't', 't', 'SA-CS-1', 'WSO2-SA1', 'open', 'CASE', $6),
			($2, $5, $5, 't', 't', 'SA-CS-2', 'WSO2-SA2', 'closed', 'CASE', $6),
			($3, $5, $5, 't', 't', 'SA-CS-3', 'WSO2-SA3', 'other project', 'CASE', $7),
			($4, $5, $5, 't', 't', 'SA-CS-4', 'WSO2-SA4', 'no project', 'CASE', NULL)`, []any{saWIOpen, saWIClosed, saWIOther, saWINoProj, now, saProject1, saProject2}},
		{`INSERT INTO "case" (id, state) VALUES ($1, 'OPEN'::case_state_enum), ($2, 'CLOSED'::case_state_enum), ($3, 'OPEN'::case_state_enum), ($4, 'OPEN'::case_state_enum)`, []any{saWIOpen, saWIClosed, saWIOther, saWINoProj}},
	} {
		if _, err := scoped.Exec(sys, s.sql, s.args...); err != nil {
			t.Fatalf("seed (%.60s): %v", s.sql, err)
		}
	}
	return pool, repository.NewStoredAttachmentRepository(scoped)
}

func saCustomerCtx() context.Context {
	return repository.WithCallerIdentity(context.Background(), repository.SearchScope{ViewerEmail: saCustomer})
}

func saStrangerCtx() context.Context {
	return repository.WithCallerIdentity(context.Background(), repository.SearchScope{ViewerEmail: saStranger})
}

func saSystemCtx() context.Context { return repository.WithSystemIdentity(context.Background()) }

func TestStoredAttachment_GetParent(t *testing.T) {
	_, repo := storedAttachmentFixture(t)
	kind := domain.StoredAttachmentWorkItem

	open, err := repo.GetParent(saCustomerCtx(), kind, saWIOpen)
	if err != nil {
		t.Fatalf("GetParent(open): %v", err)
	}
	if open.Number != "SA-CS-1" || open.ProjectNumber != "SA-PRJ-1" || open.Closed {
		t.Errorf("open parent = %+v", open)
	}
	closed, err := repo.GetParent(saCustomerCtx(), domain.StoredAttachmentComment, saWIClosed)
	if err != nil {
		t.Fatalf("GetParent(closed): %v", err)
	}
	if !closed.Closed {
		t.Errorf("a CLOSED case reads as open: %+v", closed)
	}

	// A member sees only their project's parents; everything else is "not found".
	for name, id := range map[string]string{"other project": saWIOther, "no project": saWINoProj} {
		_, err := repo.GetParent(saCustomerCtx(), kind, id)
		var nf *apierror.NotFoundError
		if !errors.As(err, &nf) {
			t.Errorf("%s: err = %v, want NotFoundError", name, err)
		}
	}
	if _, err := repo.GetParent(saStrangerCtx(), kind, saWIOpen); err == nil {
		t.Error("a caller with no membership could read the parent")
	}
	// Internal callers see them all, including the one with no project.
	p, err := repo.GetParent(saSystemCtx(), kind, saWINoProj)
	if err != nil || p.ProjectNumber != "" {
		t.Errorf("internal GetParent(no project) = %+v, %v", p, err)
	}

	dep, err := repo.GetParent(saCustomerCtx(), domain.StoredAttachmentDeployment, saDeployment)
	if err != nil || dep.Number != "SA-DEP-1" || dep.ProjectNumber != "SA-PRJ-1" || dep.Closed {
		t.Errorf("deployment parent = %+v, %v", dep, err)
	}
}

func TestStoredAttachment_InsertPendingFollowsMembership(t *testing.T) {
	_, repo := storedAttachmentFixture(t)
	in := func(parent string) domain.StoredAttachmentInsert {
		return domain.StoredAttachmentInsert{ParentID: parent, Name: "a.png", ContentType: "image/png", SizeBytes: 12, CreatedBy: saCustomer}
	}
	for _, tc := range []struct {
		kind   domain.StoredAttachmentKind
		ok     string
		denied string
		prefix string
	}{
		{domain.StoredAttachmentWorkItem, saWIOpen, saWIOther, "WIA"},
		{domain.StoredAttachmentComment, saWIOpen, saWIOther, "CA"},
		{domain.StoredAttachmentDeployment, saDeployment, saDeployment2, "DA"},
	} {
		t.Run(string(tc.kind), func(t *testing.T) {
			row, err := repo.InsertPending(saCustomerCtx(), tc.kind, in(tc.ok))
			if err != nil {
				t.Fatalf("a member's insert was refused: %v", err)
			}
			if row.ID == "" || !strings.HasPrefix(row.Number, tc.prefix) || row.Status != "PENDING" || row.StorageKey != nil || row.ParentID != tc.ok {
				t.Errorf("row = %+v", row)
			}
			_, err = repo.InsertPending(saCustomerCtx(), tc.kind, in(tc.denied))
			var nf *apierror.NotFoundError
			if !errors.As(err, &nf) {
				t.Errorf("insert under another project's parent: err = %v, want NotFoundError", err)
			}
			// A caller with no membership at all is refused too.
			stranger := in(tc.ok)
			stranger.CreatedBy = saStranger
			if _, err := repo.InsertPending(saStrangerCtx(), tc.kind, stranger); err == nil {
				t.Error("a non-member could add an attachment")
			}
		})
	}
}

func TestStoredAttachment_ReadsFollowTheParent(t *testing.T) {
	_, repo := storedAttachmentFixture(t)
	kind := domain.StoredAttachmentWorkItem
	// An internal caller adds one under each of two projects.
	seed := func(parent string) string {
		row, err := repo.InsertPending(saSystemCtx(), kind, domain.StoredAttachmentInsert{ParentID: parent, Name: "x.txt", ContentType: "text/plain", SizeBytes: 1, CreatedBy: "sa-seed"})
		if err != nil {
			t.Fatalf("seed: %v", err)
		}
		return row.ID
	}
	mine, theirs := seed(saWIOpen), seed(saWIOther)

	got, err := repo.GetByIDs(saCustomerCtx(), kind, []string{mine, theirs})
	if err != nil {
		t.Fatalf("GetByIDs: %v", err)
	}
	if len(got) != 1 || got[0].ID != mine {
		t.Errorf("a member read %d rows, want only their own project's", len(got))
	}
	if got, _ := repo.GetByIDs(saStrangerCtx(), kind, []string{mine, theirs}); len(got) != 0 {
		t.Errorf("a non-member read %d rows", len(got))
	}
	if got, _ := repo.GetByIDs(saSystemCtx(), kind, []string{mine, theirs}); len(got) != 2 {
		t.Errorf("an internal caller read %d rows, want 2", len(got))
	}
}

func TestStoredAttachment_UnlinkedInlineImageIsPrivateToItsUploader(t *testing.T) {
	_, repo := storedAttachmentFixture(t)
	kind := domain.StoredAttachmentComment
	row, err := repo.InsertPending(saCustomerCtx(), kind, domain.StoredAttachmentInsert{ParentID: saWIOpen, Name: "i.png", ContentType: "image/png", SizeBytes: 5, CreatedBy: saCustomer})
	if err != nil {
		t.Fatalf("insert: %v", err)
	}
	if got, _ := repo.GetByIDs(saCustomerCtx(), kind, []string{row.ID}); len(got) != 1 {
		t.Error("the uploader cannot read their own unlinked image")
	}
	if got, _ := repo.GetByIDs(saStrangerCtx(), kind, []string{row.ID}); len(got) != 0 {
		t.Error("another caller can read an image that is not linked to a comment")
	}
}

func TestStoredAttachment_CompletionIsInternalOnlyAndOneShot(t *testing.T) {
	_, repo := storedAttachmentFixture(t)
	kind := domain.StoredAttachmentWorkItem
	row, err := repo.InsertPending(saCustomerCtx(), kind, domain.StoredAttachmentInsert{ParentID: saWIOpen, Name: "r.pdf", ContentType: "application/pdf", SizeBytes: 7, CreatedBy: saCustomer})
	if err != nil {
		t.Fatalf("insert: %v", err)
	}

	// UPDATE is internal-only: as the customer it changes nothing.
	ok, err := repo.MarkComplete(saCustomerCtx(), kind, row.ID, "csm/x/r.pdf", 7)
	if err != nil || ok {
		t.Fatalf("customer MarkComplete = %v, %v; want false (no row visible to UPDATE)", ok, err)
	}
	if got, _ := repo.GetByIDs(saCustomerCtx(), kind, []string{row.ID}); got[0].Status != "PENDING" || got[0].StorageKey != nil {
		t.Errorf("a customer changed the row: %+v", got[0])
	}

	ok, err = repo.MarkComplete(saSystemCtx(), kind, row.ID, "csm/x/r.pdf", 7)
	if err != nil || !ok {
		t.Fatalf("system MarkComplete = %v, %v; want true", ok, err)
	}
	got, _ := repo.GetByIDs(saCustomerCtx(), kind, []string{row.ID})
	if got[0].Status != "COMPLETE" || got[0].StorageKey == nil || *got[0].StorageKey != "csm/x/r.pdf" {
		t.Errorf("row after completion = %+v", got[0])
	}
	// A second completion finds nothing PENDING.
	if ok, _ := repo.MarkComplete(saSystemCtx(), kind, row.ID, "csm/other", 7); ok {
		t.Error("a COMPLETE row was completed again")
	}
}

func TestStoredAttachment_FailedRowCannotBeCompleted(t *testing.T) {
	_, repo := storedAttachmentFixture(t)
	kind := domain.StoredAttachmentDeployment
	row, err := repo.InsertPending(saCustomerCtx(), kind, domain.StoredAttachmentInsert{ParentID: saDeployment, Name: "c.zip", ContentType: "application/zip", SizeBytes: 3, CreatedBy: saCustomer})
	if err != nil {
		t.Fatalf("insert: %v", err)
	}
	if err := repo.MarkFailed(saSystemCtx(), kind, row.ID, strings.Repeat("x", 900)); err != nil {
		t.Fatalf("MarkFailed: %v", err)
	}
	got, _ := repo.GetByIDs(saCustomerCtx(), kind, []string{row.ID})
	if got[0].Status != "FAILED" {
		t.Errorf("status = %s, want FAILED", got[0].Status)
	}
	if ok, _ := repo.MarkComplete(saSystemCtx(), kind, row.ID, "csm/k", 3); ok {
		t.Error("a FAILED upload was completed")
	}
}

// MarkDeleted soft-deletes a COMPLETE attachment (once), records who and when,
// and the lists then skip it, along with a failed upload and an upload still in
// flight, while a migrated row that is merely waiting for its file stays listed.
func TestStoredAttachment_MarkDeletedAndTheLists(t *testing.T) {
	pool, repo := storedAttachmentFixture(t)
	ctx := saSystemCtx()
	scoped := repository.NewScoped(pool)
	cases := repository.NewCaseRepository(scoped)

	const (
		failedID   = "5a000000-0000-0000-0000-0000000000f1"
		inFlightID = "5a000000-0000-0000-0000-0000000000f2"
		legacyID   = "5a000000-0000-0000-0000-0000000000f3"
	)
	insert := func(id, status, state string) {
		t.Helper()
		if _, err := scoped.Exec(ctx, `
			INSERT INTO work_item_attachment (id, created_on, updated_on, created_by, updated_by, name, work_item_id, size_bytes, status, state)
			VALUES ($1, now(), now(), 'sa-seed', 'sa-seed', 'seed.bin', $2, 5, $3::attachment_status_enum, NULLIF($4, '')::work_item_attachment_state_enum)`,
			id, saWIOpen, status, state); err != nil {
			t.Fatalf("seed %s: %v", id, err)
		}
	}
	insert(failedID, "FAILED", "")
	insert(inFlightID, "PENDING", "")        // an upload the portal started: no legacy state
	insert(legacyID, "PENDING", "AVAILABLE") // a migrated row waiting for its file

	row, err := repo.InsertPending(saCustomerCtx(), domain.StoredAttachmentWorkItem, domain.StoredAttachmentInsert{
		ParentID: saWIOpen, Name: "a.pdf", ContentType: "application/pdf", SizeBytes: 10, CreatedBy: saCustomer,
	})
	if err != nil {
		t.Fatalf("InsertPending: %v", err)
	}

	listed := func() map[string]bool {
		t.Helper()
		got, _, err := cases.SearchCaseAttachments(ctx, saWIOpen, domain.Pagination{Limit: 50})
		if err != nil {
			t.Fatalf("SearchCaseAttachments: %v", err)
		}
		out := map[string]bool{}
		for _, a := range got {
			out[a.ID] = true
		}
		return out
	}

	// Only a COMPLETE attachment can be deleted.
	if ok, err := repo.MarkDeleted(ctx, domain.StoredAttachmentWorkItem, row.ID, saCustomer); err != nil || ok {
		t.Fatalf("MarkDeleted on a PENDING row = %v, %v; want false, nil", ok, err)
	}
	if l := listed(); l[row.ID] || l[failedID] || l[inFlightID] || !l[legacyID] {
		t.Errorf("before completion: listed = %v, want only the migrated row", l)
	}

	if ok, err := repo.MarkComplete(ctx, domain.StoredAttachmentWorkItem, row.ID, "csm/x/wia_a.pdf", 10); err != nil || !ok {
		t.Fatalf("MarkComplete = %v, %v", ok, err)
	}
	if l := listed(); !l[row.ID] || !l[legacyID] || l[failedID] || l[inFlightID] {
		t.Errorf("after completion: listed = %v", l)
	}

	if ok, err := repo.MarkDeleted(ctx, domain.StoredAttachmentWorkItem, row.ID, saCustomer); err != nil || !ok {
		t.Fatalf("MarkDeleted = %v, %v; want true", ok, err)
	}
	if ok, err := repo.MarkDeleted(ctx, domain.StoredAttachmentWorkItem, row.ID, saCustomer); err != nil || ok {
		t.Errorf("a second MarkDeleted = %v, %v; want false (already deleted)", ok, err)
	}

	var status, by string
	var on *time.Time
	if err := scoped.QueryRow(ctx, `SELECT status::text, COALESCE(deleted_by, ''), deleted_on FROM work_item_attachment WHERE id = $1`, row.ID).Scan(&status, &by, &on); err != nil {
		t.Fatal(err)
	}
	if status != "DELETED" || by != saCustomer || on == nil {
		t.Errorf("row = %s / %q / %v, want DELETED by the caller with a time", status, by, on)
	}
	if l := listed(); l[row.ID] || !l[legacyID] {
		t.Errorf("after delete: listed = %v, want the deleted row gone and the migrated row kept", l)
	}

	// The caller cannot reach it any other way either: UPDATE is internal-only.
	if ok, err := repo.MarkDeleted(saCustomerCtx(), domain.StoredAttachmentWorkItem, legacyID, saCustomer); err == nil && ok {
		t.Error("an external caller marked an attachment deleted directly")
	}
}

// The deleted-only list: with WithDeletedAttachmentsOnly the case and the work
// item (incident) searches return ONLY the deleted rows, most recently deleted
// first, with who deleted them and when, and their total and paging count only
// those; without it the deleted rows never appear and the total ignores them.
func TestStoredAttachment_DeletedOnlyLists(t *testing.T) {
	pool, _ := storedAttachmentFixture(t)
	ctx := saSystemCtx()
	scoped := repository.NewScoped(pool)
	cases := repository.NewCaseRepository(scoped)

	const incidentID = "5a000000-0000-0000-0000-0000000000a1"
	if _, err := scoped.Exec(ctx, `
		INSERT INTO work_item (id, created_on, updated_on, created_by, updated_by, number, wso2_id, subject, type, project_id)
		VALUES ($1, now(), now(), 't', 't', 'SA-INC-1', 'WSO2-SAINC1', 'incident', 'INCIDENT', $2)`, incidentID, saProject1); err != nil {
		t.Fatalf("seed incident: %v", err)
	}
	t.Cleanup(func() {
		_, _ = scoped.Exec(ctx, `DELETE FROM work_item_attachment WHERE work_item_id = $1`, incidentID)
		_, _ = scoped.Exec(ctx, `DELETE FROM work_item WHERE id = $1`, incidentID)
	})

	base := time.Now().UTC().Add(-48 * time.Hour)
	seed := func(workItemID, id, status string, deletedOn *time.Time, deletedBy string) {
		t.Helper()
		if _, err := scoped.Exec(ctx, `
			INSERT INTO work_item_attachment (id, created_on, updated_on, created_by, updated_by, name, content_type, work_item_id, size_bytes, status, deleted_on, deleted_by)
			VALUES ($1, $2, $2, 'sa-seed', 'sa-seed', 'seed.txt', 'text/plain', $3, 5, $4::attachment_status_enum, $5, NULLIF($6, ''))`,
			id, base, workItemID, status, deletedOn, deletedBy); err != nil {
			t.Fatalf("seed %s: %v", id, err)
		}
	}
	at := func(h int) *time.Time { v := base.Add(time.Duration(h) * time.Hour); return &v }

	for _, wi := range []string{saWIOpen, incidentID} {
		p := wi[len(wi)-2:] // keeps each work item's ids distinct
		seed(wi, "5a0000d0-0000-0000-0000-0000000000"+p, "COMPLETE", nil, "")
		seed(wi, "5a0000d1-0000-0000-0000-0000000000"+p, "COMPLETE", nil, "")
		seed(wi, "5a0000d2-0000-0000-0000-0000000000"+p, "DELETED", at(1), "sa-del-1@example.com") // oldest deletion
		seed(wi, "5a0000d3-0000-0000-0000-0000000000"+p, "DELETED", at(5), "sa-del-3@example.com") // newest deletion
		seed(wi, "5a0000d4-0000-0000-0000-0000000000"+p, "DELETED", at(3), "sa-del-2@example.com")
	}

	search := func(name string, ctx context.Context, p domain.Pagination) ([]domain.Attachment, int) {
		t.Helper()
		var (
			got   []domain.Attachment
			total int
			err   error
		)
		if name == "case" {
			got, total, err = cases.SearchCaseAttachments(ctx, saWIOpen, p)
		} else {
			got, total, err = cases.SearchWorkItemAttachments(ctx, incidentID, domain.ReferenceTypeIncident, p)
		}
		if err != nil {
			t.Fatalf("%s search: %v", name, err)
		}
		return got, total
	}

	for _, name := range []string{"case", "incident"} {
		t.Run(name, func(t *testing.T) {
			// Without the flag: the two available rows only, no deleted one, total 2.
			got, total := search(name, ctx, domain.Pagination{Limit: 50})
			if total != 2 || len(got) != 2 {
				t.Fatalf("available list: total %d, %d rows; want 2 and 2", total, len(got))
			}
			for _, a := range got {
				if a.Status == domain.AttachmentStatusDeleted || a.DeletedOn != nil {
					t.Errorf("a deleted attachment %s leaked into the available list", a.ID)
				}
			}

			// With the flag: only the three deleted rows, newest deletion first.
			delCtx := repository.WithDeletedAttachmentsOnly(ctx)
			got, total = search(name, delCtx, domain.Pagination{Limit: 50})
			if total != 3 || len(got) != 3 {
				t.Fatalf("deleted list: total %d, %d rows; want 3 and 3", total, len(got))
			}
			var by []string
			for i, a := range got {
				if a.Status != domain.AttachmentStatusDeleted || a.DeletedOn == nil || a.DeletedBy == nil {
					t.Fatalf("row %d is not a fully described deleted attachment: %+v", i, a)
				}
				by = append(by, a.DeletedBy.Email)
				if i > 0 && got[i-1].DeletedOn.Before(*a.DeletedOn) {
					t.Errorf("deleted rows are not newest-first: %v before %v", got[i-1].DeletedOn, a.DeletedOn)
				}
			}
			if want := []string{"sa-del-3@example.com", "sa-del-2@example.com", "sa-del-1@example.com"}; strings.Join(by, ",") != strings.Join(want, ",") {
				t.Errorf("deleted by, in order = %v, want %v", by, want)
			}

			// Paging walks the deleted rows alone: the total stays 3 and the pages are in order.
			first, total := search(name, delCtx, domain.Pagination{Limit: 2, Offset: 0})
			second, _ := search(name, delCtx, domain.Pagination{Limit: 2, Offset: 2})
			if total != 3 || len(first) != 2 || len(second) != 1 {
				t.Fatalf("paged deleted list: total %d, pages of %d and %d; want 3, 2 and 1", total, len(first), len(second))
			}
			if first[0].DeletedBy.Email != "sa-del-3@example.com" || second[0].DeletedBy.Email != "sa-del-1@example.com" {
				t.Errorf("paging order wrong: first page starts %s, second is %s", first[0].DeletedBy.Email, second[0].DeletedBy.Email)
			}
		})
	}
}

// A draft description image: uploaded to a project before the record exists,
// private to its uploader, then linked to the work item, after which every member
// of the project sees it and the 24h cleanup never lists it.
func TestStoredAttachment_DraftDescriptionImageLifecycle(t *testing.T) {
	_, repo := storedAttachmentFixture(t)
	kind := domain.StoredAttachmentComment

	// The project is found only for a member.
	if p, err := repo.GetProject(saCustomerCtx(), saProject1); err != nil || p.ProjectNumber != "SA-PRJ-1" {
		t.Fatalf("GetProject(member) = %+v, %v", p, err)
	}
	var nf *apierror.NotFoundError
	if _, err := repo.GetProject(saCustomerCtx(), saProject2); !errors.As(err, &nf) {
		t.Errorf("GetProject(not a member) err = %v, want NotFoundError", err)
	}
	if _, err := repo.GetProject(saSystemCtx(), saProject2); err != nil {
		t.Errorf("GetProject(internal) = %v, want it found", err)
	}

	// A member can start a draft; one for a project they are not in is refused.
	in := domain.StoredAttachmentInsert{ParentID: saProject1, Name: "a.png", ContentType: "image/png", SizeBytes: 10, CreatedBy: saCustomer, Draft: true}
	row, err := repo.InsertPending(saCustomerCtx(), kind, in)
	if err != nil {
		t.Fatalf("InsertPending(draft): %v", err)
	}
	if !row.Draft || row.ParentID != saProject1 {
		t.Errorf("row = %+v, want a draft whose parent is the project", row)
	}
	in2 := in
	in2.ParentID = saProject2
	if _, err := repo.InsertPending(saCustomerCtx(), kind, in2); !errors.As(err, &nf) {
		t.Errorf("InsertPending(draft in a foreign project) err = %v, want NotFoundError", err)
	}
	// An external caller may not record a draft as somebody else's.
	in3 := in
	in3.CreatedBy = saStranger
	if _, err := repo.InsertPending(saCustomerCtx(), kind, in3); err == nil {
		t.Error("a draft recorded under another email must be refused")
	}

	// Private to its uploader.
	if rows, _ := repo.GetByIDs(saStrangerCtx(), kind, []string{row.ID}); len(rows) != 0 {
		t.Error("a draft must not be visible to someone else")
	}
	if rows, _ := repo.GetByIDs(saCustomerCtx(), kind, []string{row.ID}); len(rows) != 1 {
		t.Error("a draft must be visible to its uploader")
	}

	// Not COMPLETE yet: not a usable draft.
	if d, _ := repo.ListDescriptionDrafts(saSystemCtx(), saProject1, saCustomer, []string{row.ID}); len(d) != 0 {
		t.Error("a PENDING draft must not be listed")
	}
	if ok, err := repo.MarkComplete(saSystemCtx(), kind, row.ID, "csm/projects/sa_prj_1/workitems/drafts/inline_attachments/x.png", 10); err != nil || !ok {
		t.Fatalf("MarkComplete = %v, %v", ok, err)
	}
	if d, _ := repo.ListDescriptionDrafts(saSystemCtx(), saProject1, saCustomer, []string{row.ID}); len(d) != 1 {
		t.Fatalf("a COMPLETE draft must be listed, got %d", len(d))
	}
	if d, _ := repo.ListDescriptionDrafts(saSystemCtx(), saProject2, saCustomer, []string{row.ID}); len(d) != 0 {
		t.Error("another project's drafts must not match")
	}
	if d, _ := repo.ListDescriptionDrafts(saSystemCtx(), saProject1, saStranger, []string{row.ID}); len(d) != 0 {
		t.Error("another uploader's drafts must not match")
	}

	// An unlinked draft is abandoned after 24h.
	future := time.Now().Add(time.Hour)
	listed := func() bool {
		rows, err := repo.ListUnlinkedImages(saSystemCtx(), future, 100)
		if err != nil {
			t.Fatalf("ListUnlinkedImages: %v", err)
		}
		for _, r := range rows {
			if r.ID == row.ID {
				return true
			}
		}
		return false
	}
	if !listed() {
		t.Error("an unlinked draft must be in the cleanup queue")
	}

	// A guarded link: wrong project or wrong author links nothing.
	if got, _ := repo.LinkDescriptionImages(saSystemCtx(), saWIOpen, saProject2, saCustomer, []string{row.ID}); len(got) != 0 {
		t.Error("linking with another project must change nothing")
	}
	if got, _ := repo.LinkDescriptionImages(saSystemCtx(), saWIOpen, saProject1, saStranger, []string{row.ID}); len(got) != 0 {
		t.Error("linking with another author must change nothing")
	}
	got, err := repo.LinkDescriptionImages(saSystemCtx(), saWIOpen, saProject1, saCustomer, []string{row.ID})
	if err != nil || len(got) != 1 {
		t.Fatalf("LinkDescriptionImages = %v, %v", got, err)
	}
	if again, _ := repo.LinkDescriptionImages(saSystemCtx(), saWIOpen, saProject1, saCustomer, []string{row.ID}); len(again) != 1 {
		t.Error("repeating the link must report the image as linked")
	}
	if other, _ := repo.LinkDescriptionImages(saSystemCtx(), saWIClosed, saProject1, saCustomer, []string{row.ID}); len(other) != 0 {
		t.Error("a linked image must not move to another work item")
	}

	// Linked: never cleaned up, and visible to the project's members only.
	if listed() {
		t.Error("a linked description image must never be in the cleanup queue")
	}
	if rows, _ := repo.GetByIDs(saStrangerCtx(), kind, []string{row.ID}); len(rows) != 0 {
		t.Error("a linked description image must stay hidden from non-members")
	}
	if rows, _ := repo.GetByIDs(saCustomerCtx(), kind, []string{row.ID}); len(rows) != 1 || rows[0].Draft || rows[0].ParentID != saWIOpen {
		t.Errorf("a member must see the linked image on its work item, got %+v", rows)
	}
}

// A linked description image is visible to the members of its work item's
// project, except for a change request: who may see one follows the customer
// visibility rule, which row-level security cannot restate, so its description
// images stay internal.
func TestStoredAttachment_LinkedDescriptionImageOfAChangeRequestIsInternalOnly(t *testing.T) {
	pool, repo := storedAttachmentFixture(t)
	scoped := repository.NewScoped(pool)
	sys := saSystemCtx()
	const crID = "5a000000-0000-0000-0000-000000000025"
	t.Cleanup(func() {
		_, _ = scoped.Exec(sys, `DELETE FROM comment_attachment WHERE created_by = $1`, saCustomer)
		_, _ = scoped.Exec(sys, `DELETE FROM work_item WHERE id = $1`, crID)
	})
	now := time.Now().UTC()
	if _, err := scoped.Exec(sys, `INSERT INTO work_item (id, created_on, updated_on, created_by, updated_by, number, wso2_id, subject, type, project_id)
		VALUES ($1, $2, $2, 't', 't', 'SA-CR-1', 'WSO2-SACR1', 'a change', 'CHANGE_REQUEST', $3)`, crID, now, saProject1); err != nil {
		t.Fatalf("seed change request: %v", err)
	}
	link := func(workItemID string) string {
		var id string
		if err := scoped.QueryRow(sys, `INSERT INTO comment_attachment (id, created_on, updated_on, created_by, updated_by, name, content_type, size_bytes, status, storage_key, work_item_id, description_image)
			VALUES (gen_random_uuid(), now(), now(), $1, $1, 'a.png', 'image/png', 10, 'COMPLETE', 'k', $2, true) RETURNING id::TEXT`, saCustomer, workItemID).Scan(&id); err != nil {
			t.Fatalf("seed linked image: %v", err)
		}
		return id
	}
	onCase := link(saWIOpen)
	onChange := link(crID)

	// The stranger is not a member of the project: sees neither.
	// The member sees the case's image but not the change request's.
	kind := domain.StoredAttachmentComment
	if rows, _ := repo.GetByIDs(saCustomerCtx(), kind, []string{onCase}); len(rows) != 1 {
		t.Errorf("a member must see the description image of a case, got %d rows", len(rows))
	}
	if rows, _ := repo.GetByIDs(saCustomerCtx(), kind, []string{onChange}); len(rows) != 0 {
		t.Errorf("a member must not see the description image of a change request, got %d rows", len(rows))
	}
	if rows, _ := repo.GetByIDs(saSystemCtx(), kind, []string{onChange}); len(rows) != 1 {
		t.Errorf("internal callers must see it, got %d rows", len(rows))
	}
}

// A security report's file is uploaded before its case exists (migration 0280,
// policy 100028): a draft under the project, private to its uploader, never listed
// on a case, linked to the case when it is created.
func TestStoredAttachment_DraftReportLifecycle(t *testing.T) {
	pool, repo := storedAttachmentFixture(t)
	kind := domain.StoredAttachmentWorkItem
	var nf *apierror.NotFoundError

	// A member can start a draft; one for a project they are not in is refused,
	// and so is one recorded as somebody else's.
	in := domain.StoredAttachmentInsert{ParentID: saProject1, Name: "report.pdf", ContentType: "application/pdf", SizeBytes: 10, CreatedBy: saCustomer, Draft: true}
	row, err := repo.InsertPending(saCustomerCtx(), kind, in)
	if err != nil {
		t.Fatalf("InsertPending(draft): %v", err)
	}
	if !row.Draft || row.ParentID != saProject1 || !strings.HasPrefix(row.Number, "WIA") {
		t.Errorf("row = %+v, want a draft whose parent is the project", row)
	}
	foreign := in
	foreign.ParentID = saProject2
	if _, err := repo.InsertPending(saCustomerCtx(), kind, foreign); !errors.As(err, &nf) {
		t.Errorf("InsertPending(draft in a foreign project) err = %v, want NotFoundError", err)
	}
	other := in
	other.CreatedBy = saStranger
	if _, err := repo.InsertPending(saCustomerCtx(), kind, other); err == nil {
		t.Error("a draft recorded under another email must be refused")
	}

	// Private to its uploader.
	if rows, _ := repo.GetByIDs(saStrangerCtx(), kind, []string{row.ID}); len(rows) != 0 {
		t.Error("a draft must not be visible to someone else")
	}
	if rows, err := repo.GetByIDs(saCustomerCtx(), kind, []string{row.ID}); err != nil || len(rows) != 1 || !rows[0].Draft {
		t.Fatalf("the uploader's own draft = %+v, %v", rows, err)
	}

	// Not stored yet: it is not a usable draft.
	ids := []string{row.ID}
	if got, err := repo.ListReportDrafts(saSystemCtx(), saProject1, saCustomer, ids, time.Time{}); err != nil || len(got) != 0 {
		t.Fatalf("a PENDING draft listed as usable: %+v, %v", got, err)
	}
	if ok, err := repo.MarkComplete(saSystemCtx(), kind, row.ID, "csm/projects/sa-prj-1/workitems/drafts/attachments/wia_report.pdf", 10); err != nil || !ok {
		t.Fatalf("MarkComplete = %v, %v", ok, err)
	}
	got, err := repo.ListReportDrafts(saSystemCtx(), saProject1, saCustomer, ids, time.Time{})
	if err != nil || len(got) != 1 {
		t.Fatalf("a stored draft of the uploader: %+v, %v", got, err)
	}
	// A draft uploaded before the cutoff is not usable (it is on its way to the cleanup).
	if got, _ := repo.ListReportDrafts(saSystemCtx(), saProject1, saCustomer, ids, time.Now().Add(time.Hour)); len(got) != 0 {
		t.Error("a draft older than the cutoff is still listed as usable")
	}
	// The cleanup queue lists an unlinked, stored draft once it is old enough, and
	// not before.
	inQueue := func(olderThan time.Time) bool {
		rows, err := repo.ListUnlinkedReportDrafts(saSystemCtx(), olderThan, 100)
		if err != nil {
			t.Fatalf("ListUnlinkedReportDrafts: %v", err)
		}
		for _, r := range rows {
			if r.ID == row.ID {
				return true
			}
		}
		return false
	}
	if inQueue(time.Now().Add(-time.Hour)) {
		t.Error("a fresh draft must not be in the cleanup queue yet")
	}
	if !inQueue(time.Now().Add(time.Hour)) {
		t.Error("an old unlinked draft must be in the cleanup queue")
	}
	// Not for another project, another uploader.
	if got, _ := repo.ListReportDrafts(saSystemCtx(), saProject2, saCustomer, ids, time.Time{}); len(got) != 0 {
		t.Error("a draft listed for a project it was not uploaded to")
	}
	if got, _ := repo.ListReportDrafts(saSystemCtx(), saProject1, saStranger, ids, time.Time{}); len(got) != 0 {
		t.Error("a draft listed for someone who did not upload it")
	}

	// Linking: only the uploader's draft of the same project is taken.
	if linked, err := repo.LinkReportDrafts(saSystemCtx(), saWIOpen, saProject1, saStranger, ids); err != nil || len(linked) != 0 {
		t.Fatalf("someone else linked the draft: %v, %v", linked, err)
	}
	if linked, err := repo.LinkReportDrafts(saSystemCtx(), saWIOpen, saProject2, saCustomer, ids); err != nil || len(linked) != 0 {
		t.Fatalf("a draft linked through the wrong project: %v, %v", linked, err)
	}
	// Before it is linked it is on no case's list.
	listed := func() int {
		var n int
		// As the system: the pool's own role has no app.* settings, so RLS shows it nothing.
		if err := repository.NewScoped(pool).QueryRow(saSystemCtx(),
			`SELECT COUNT(*) FROM work_item_attachment wa JOIN work_item wi ON wi.id = wa.work_item_id WHERE wa.work_item_id = $1 AND wa.id = $2`,
			saWIOpen, row.ID).Scan(&n); err != nil {
			t.Fatalf("count: %v", err)
		}
		return n
	}
	if listed() != 0 {
		t.Fatal("a draft showed up on a case before it was linked")
	}
	linked, err := repo.LinkReportDrafts(saSystemCtx(), saWIOpen, saProject1, saCustomer, ids)
	if err != nil || len(linked) != 1 {
		t.Fatalf("LinkReportDrafts = %v, %v; want the draft linked", linked, err)
	}
	if listed() != 1 {
		t.Error("a linked draft must be on the case")
	}
	// Repeating the call returns it again; another case cannot take it.
	if again, err := repo.LinkReportDrafts(saSystemCtx(), saWIOpen, saProject1, saCustomer, ids); err != nil || len(again) != 1 {
		t.Errorf("repeating the link = %v, %v; want it returned again", again, err)
	}
	if taken, err := repo.LinkReportDrafts(saSystemCtx(), saWIClosed, saProject1, saCustomer, ids); err != nil || len(taken) != 0 {
		t.Errorf("a linked file was taken by another case: %v, %v", taken, err)
	}
	if inQueue(time.Now().Add(time.Hour)) {
		t.Error("a linked file must never be in the cleanup queue")
	}
	// Once linked it is no longer a draft, and no longer usable as one.
	if got, _ := repo.ListReportDrafts(saSystemCtx(), saProject1, saCustomer, ids, time.Time{}); len(got) != 0 {
		t.Error("a linked file is still listed as a usable draft")
	}
	if rows, _ := repo.GetByIDs(saCustomerCtx(), kind, ids); len(rows) != 1 || rows[0].Draft || rows[0].ParentID != saWIOpen {
		t.Errorf("after linking: %+v, want the case as parent and not a draft", rows)
	}
}
