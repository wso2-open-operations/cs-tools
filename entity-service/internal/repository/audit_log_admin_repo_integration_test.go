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
package repository_test

// The audit log administration functions (migration 0318) and the repository over them,
// against a real Postgres with the audit migrations applied. Skipped without
// ENTITY_TEST_DATABASE_URL. The audit log is append-only and keeps its rows, so use a
// throwaway database.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// auditUniqueTable names a table for this run only: the log is append-only, so rows
// from an earlier run of the same test would otherwise be counted again.
func auditUniqueTable(prefix string) string {
	return fmt.Sprintf("%s_%d", prefix, time.Now().UnixNano())
}

func newAuditAdminRepo(t *testing.T) (repository.AuditLogAdminRepository, string) {
	t.Helper()
	pool := newAuditMigrationTestPool(t)
	return repository.NewAuditLogAdminRepository(repository.NewScoped(pool)), auditSchema(t, pool)
}

func findAuditTable(t *testing.T, tables []domain.AuditTable, name string) domain.AuditTable {
	t.Helper()
	for _, tbl := range tables {
		if tbl.TableName == name {
			return tbl
		}
	}
	t.Fatalf("table %q is not in the overview", name)
	return domain.AuditTable{}
}

// approveChange asks for a change and has it approved by another person, as the service does:
// the request and the change commit together.
func approveChange(t *testing.T, repo repository.AuditLogAdminRepository, asker, approver, table, action string, apply *repository.AuditApply) domain.AuditChangeRequest {
	t.Helper()
	ctx := context.Background()
	req, err := repo.CreateChangeRequest(ctx, asker, repository.AuditChangeRequestParams{
		Table: table, Action: action, Reason: apply.DisableReason,
		Keys: apply.Keys, Excluded: apply.Excluded, Masked: apply.Masked, ExpiryDays: 7,
	})
	if err != nil {
		t.Fatalf("request %s %s: %v", action, table, err)
	}
	decided, err := repo.DecideChangeRequest(ctx, approver, req.ID, domain.AuditRequestApproved, "", func(domain.AuditChangeRequest) (*repository.AuditApply, error) {
		return apply, nil
	})
	if err != nil {
		t.Fatalf("approve %s %s: %v", action, table, err)
	}
	return decided
}

func TestAuditAdmin_RegisterLogsChangesAndNamesThePersonAndDisableStops(t *testing.T) {
	pool := newAuditMigrationTestPool(t)
	repo, schema := newAuditAdminRepo(t)
	ctx := context.Background()
	table := auditUniqueTable("zz_audit_admin_register")
	auditTestTable(t, pool, table)
	auditExec(t, pool, "CREATE TABLE "+table+" (id int PRIMARY KEY, note text, secret text, blob bytea)")

	tables, err := repo.ListTables(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := findAuditTable(t, tables, table); got.Status != domain.AuditStatusUnregistered || got.SchemaName != schema {
		t.Fatalf("new table = %+v, want UNREGISTERED in %s", got, schema)
	}

	columns, err := repo.ListColumns(ctx, table)
	if err != nil || len(columns) != 4 || !columns[0].IsKey || !columns[3].IsBinary {
		t.Fatalf("columns = %+v, err %v; want 4 columns, id the key, blob binary", columns, err)
	}
	if none, err := repo.ListColumns(ctx, "zz_no_such_table"); err != nil || len(none) != 0 {
		t.Errorf("unknown table columns = %v, err %v; want none", none, err)
	}

	approveChange(t, repo, "asker@example.com", "admin@example.com", table, domain.AuditActionStart,
		&repository.AuditApply{Table: table, Excluded: []string{"note"}, Masked: []string{"secret"}})
	tables, _ = repo.ListTables(ctx)
	got := findAuditTable(t, tables, table)
	if got.Status != domain.AuditStatusAudited || !got.TriggerPresent || got.ExcludedColumns[0] != "note" || got.MaskedColumns[0] != "secret" || got.KeyColumns[0] != "id" {
		t.Fatalf("registered table = %+v", got)
	}

	auditExec(t, pool, "INSERT INTO "+table+" VALUES (1, 'a', 's', '\\x00')")
	auditExec(t, pool, "UPDATE "+table+" SET note = 'b', secret = 's2' WHERE id = 1")
	entries, err := repo.Search(ctx, repository.AuditLogSearchParams{TableName: table, From: time.Now().Add(-time.Hour), To: time.Now().Add(time.Minute), Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	// note is excluded, secret is masked: one row, value hidden.
	if len(entries) != 1 || entries[0].FieldName != "secret" || string(entries[0].OldValue) != `"[hidden]"` || string(entries[0].NewValue) != `"[hidden]"` {
		t.Fatalf("entries = %+v, want only the masked field, value hidden", entries)
	}

	// Changing the registry is itself logged, under the person and not the database role.
	byAdmin := `SELECT count(*) FROM csm_audit_log WHERE table_name = 'audit_config' AND field_name = 'reason'
	    AND created_by = 'admin@example.com' AND new_value = to_jsonb('retired'::text)`
	adminRowsBefore := auditCount(t, pool, byAdmin)
	approveChange(t, repo, "asker@example.com", "admin@example.com", table, domain.AuditActionStop,
		&repository.AuditApply{Table: table, Disable: true, DisableReason: "retired"})
	if after := auditCount(t, pool, byAdmin); after != adminRowsBefore+1 {
		t.Errorf("stopping auditing logged %d registry rows under the admin, want 1", after-adminRowsBefore)
	}
	tables, _ = repo.ListTables(ctx)
	got = findAuditTable(t, tables, table)
	if got.Status != domain.AuditStatusNotAudited || got.TriggerPresent || got.Reason == nil || *got.Reason != "retired" {
		t.Fatalf("disabled table = %+v", got)
	}
	before := auditCount(t, pool, "SELECT count(*) FROM csm_audit_log WHERE table_name = $1", table)
	auditExec(t, pool, "UPDATE "+table+" SET secret = 's3' WHERE id = 1")
	if after := auditCount(t, pool, "SELECT count(*) FROM csm_audit_log WHERE table_name = $1", table); after != before {
		t.Errorf("an update after disabling added %d log rows", after-before)
	}
}

func TestAuditAdmin_SearchFiltersAndPagesWithoutRepeatsOrGaps(t *testing.T) {
	pool := newAuditMigrationTestPool(t)
	repo, schema := newAuditAdminRepo(t)
	ctx := context.Background()
	table := auditUniqueTable("zz_audit_admin_search")
	auditTestTable(t, pool, table)
	auditExec(t, pool, "CREATE TABLE "+table+" (id int PRIMARY KEY, a text, b text)")
	auditExec(t, pool, "SELECT register_audit('"+schema+"', '"+table+"')")
	auditExec(t, pool, "INSERT INTO "+table+" SELECT g, 'x', 'x' FROM generate_series(1, 6) g")
	for i := 1; i <= 6; i++ { // one statement each, so each has its own time
		auditExec(t, pool, "UPDATE "+table+" SET a = 'y', b = 'y' WHERE id = $1", i)
	}
	auditExec(t, pool, "DELETE FROM "+table+" WHERE id = 6")

	window := repository.AuditLogSearchParams{TableName: table, From: time.Now().Add(-time.Hour), To: time.Now().Add(time.Minute)}

	// 12 field rows from the updates plus one whole-row delete, paged by 5.
	seen := map[string]bool{}
	params := window
	params.Limit = 5
	for page := 0; page < 10; page++ {
		got, err := repo.Search(ctx, params)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range got {
			if seen[e.ID] {
				t.Fatalf("row %s appeared on two pages", e.ID)
			}
			seen[e.ID] = true
		}
		if len(got) < params.Limit {
			break
		}
		last := got[len(got)-1]
		params.AfterCreatedOn, params.AfterID = &last.CreatedOn, last.ID
	}
	if len(seen) != 13 {
		t.Fatalf("paging saw %d rows, want 13 (12 updated fields and the delete)", len(seen))
	}

	for name, tc := range map[string]struct {
		mod  func(*repository.AuditLogSearchParams)
		want int
	}{
		"field":      {func(p *repository.AuditLogSearchParams) { p.FieldName = "a" }, 6},
		"record":     {func(p *repository.AuditLogSearchParams) { p.RecordID = "3" }, 2},
		"delete":     {func(p *repository.AuditLogSearchParams) { p.Action = "DELETE" }, 1},
		"update":     {func(p *repository.AuditLogSearchParams) { p.Action = "UPDATE" }, 12},
		"nobody":     {func(p *repository.AuditLogSearchParams) { p.CreatedBy = "nobody@example.com" }, 0},
		"other time": {func(p *repository.AuditLogSearchParams) { p.To = time.Now().Add(-30 * time.Minute) }, 0},
	} {
		p := window
		p.Limit = 50
		tc.mod(&p)
		got, err := repo.Search(ctx, p)
		if err != nil || len(got) != tc.want {
			t.Errorf("%s: %d rows, err %v; want %d", name, len(got), err, tc.want)
		}
	}

	// The database refuses a window the service would also refuse.
	p := window
	p.From = time.Now().AddDate(-2, 0, 0)
	p.Limit = 5
	if _, err := repo.Search(ctx, p); err == nil || !strings.Contains(err.Error(), "366 days") {
		t.Errorf("a two-year window: err = %v, want a refusal", err)
	}
}

// A column that only rides along in the primary key's INCLUDE list is not a key: the
// screen must offer it for leaving out or hiding, as register_audit accepts.
func TestAuditAdmin_AnIncludeColumnOfThePrimaryKeyIsNotAKey(t *testing.T) {
	pool := newAuditMigrationTestPool(t)
	repo, _ := newAuditAdminRepo(t)
	ctx := context.Background()
	table := auditUniqueTable("zz_audit_admin_include")
	auditTestTable(t, pool, table)
	auditExec(t, pool, "CREATE TABLE "+table+" (id int, note text, PRIMARY KEY (id) INCLUDE (note))")

	columns, err := repo.ListColumns(ctx, table)
	if err != nil {
		t.Fatal(err)
	}
	isKey := map[string]bool{}
	for _, c := range columns {
		isKey[c.ColumnName] = c.IsKey
	}
	if !isKey["id"] || isKey["note"] {
		t.Fatalf("key flags = %v, want id a key and note (INCLUDE only) not", isKey)
	}
	approveChange(t, repo, "asker@example.com", "admin@example.com", table, domain.AuditActionStart,
		&repository.AuditApply{Table: table, Excluded: []string{"note"}})
}

func newRequestParams(table, action string) repository.AuditChangeRequestParams {
	return repository.AuditChangeRequestParams{Table: table, Action: action, ExpiryDays: 7}
}

// A table has one open request; an approved request makes its change and is logged under
// both people; a request whose change fails, or that the rules refuse, stays open.
func TestAuditAdmin_ChangeRequestsAreOnePerTableAndAtomicWithTheirChange(t *testing.T) {
	pool := newAuditMigrationTestPool(t)
	repo, _ := newAuditAdminRepo(t)
	ctx := context.Background()
	table := auditUniqueTable("zz_audit_admin_request")
	auditTestTable(t, pool, table)
	auditExec(t, pool, "CREATE TABLE "+table+" (id int PRIMARY KEY, note text)")

	first, err := repo.CreateChangeRequest(ctx, "asker@example.com", newRequestParams(table, domain.AuditActionStart))
	if err != nil || first.Status != domain.AuditRequestPending || first.RequestedBy != "asker@example.com" || !first.ExpiresOn.After(time.Now().Add(6*24*time.Hour)) {
		t.Fatalf("first request = %+v, err %v", first, err)
	}
	if _, err := repo.CreateChangeRequest(ctx, "other@example.com", newRequestParams(table, domain.AuditActionStart)); !errors.Is(err, repository.ErrAuditRequestPending) {
		t.Fatalf("a second open request: err = %v, want ErrAuditRequestPending", err)
	}

	// The rules refuse: nothing is applied and the request stays open.
	refused := errors.New("not you")
	if _, err := repo.DecideChangeRequest(ctx, "asker@example.com", first.ID, domain.AuditRequestApproved, "",
		func(domain.AuditChangeRequest) (*repository.AuditApply, error) { return nil, refused }); !errors.Is(err, refused) {
		t.Fatalf("err = %v, want the refusal", err)
	}
	// The change fails (the table has no such column): the request is not closed either.
	if _, err := repo.DecideChangeRequest(ctx, "other@example.com", first.ID, domain.AuditRequestApproved, "",
		func(domain.AuditChangeRequest) (*repository.AuditApply, error) {
			return &repository.AuditApply{Table: table, Excluded: []string{"no_such_column"}}, nil
		}); err == nil {
		t.Fatal("approving a change that cannot be made succeeded")
	}
	pending, err := repo.ListChangeRequests(ctx, "other@example.com", domain.AuditRequestPending, 200)
	if err != nil {
		t.Fatal(err)
	}
	var open bool
	for _, r := range pending {
		open = open || r.ID == first.ID
	}
	if !open {
		t.Fatal("a refused or failed approval closed the request")
	}
	if got := findAuditTable(t, mustTables(t, repo), table); got.Status != domain.AuditStatusUnregistered {
		t.Fatalf("table = %+v, want it untouched", got)
	}

	// Approved: the table is audited, the request is closed, and the change to it is logged under the approver.
	decided, err := repo.DecideChangeRequest(ctx, "other@example.com", first.ID, domain.AuditRequestApproved, "go ahead",
		func(domain.AuditChangeRequest) (*repository.AuditApply, error) {
			return &repository.AuditApply{Table: table, Excluded: []string{"note"}}, nil
		})
	if err != nil || decided.Status != domain.AuditRequestApproved || decided.DecidedBy == nil || *decided.DecidedBy != "other@example.com" {
		t.Fatalf("approved = %+v, err %v", decided, err)
	}
	if got := findAuditTable(t, mustTables(t, repo), table); got.Status != domain.AuditStatusAudited {
		t.Fatalf("table = %+v, want audited", got)
	}
	loggedByApprover := auditCount(t, pool, `SELECT count(*) FROM csm_audit_log WHERE table_name = 'csm_audit_change_request'
	    AND record_id = $1 AND field_name = 'status' AND created_by = 'other@example.com' AND new_value = to_jsonb('APPROVED'::text)`, first.ID)
	if loggedByApprover != 1 {
		t.Errorf("the approval was logged %d times under the approver, want 1", loggedByApprover)
	}

	// Decided once: a second decision finds nothing open.
	if _, err := repo.DecideChangeRequest(ctx, "third@example.com", first.ID, domain.AuditRequestRejected, "late",
		func(r domain.AuditChangeRequest) (*repository.AuditApply, error) {
			if r.Status != domain.AuditRequestPending {
				return nil, errors.New("already " + r.Status)
			}
			return nil, nil
		}); err == nil || err.Error() != "already APPROVED" {
		t.Errorf("deciding again: err = %v, want it to see the request as approved", err)
	}
	if _, err := repo.DecideChangeRequest(ctx, "other@example.com", "0199aaaa-0000-7000-8000-00000000ffff", domain.AuditRequestRejected, "x",
		func(domain.AuditChangeRequest) (*repository.AuditApply, error) { return nil, nil }); !errors.Is(err, repository.ErrAuditRequestNotFound) {
		t.Errorf("unknown id: err = %v, want ErrAuditRequestNotFound", err)
	}

	// With it decided, the table can be asked about again.
	if _, err := repo.CreateChangeRequest(ctx, "asker@example.com", newRequestParams(table, domain.AuditActionEdit)); err != nil {
		t.Errorf("a new request after the old one was decided: %v", err)
	}
}

func mustTables(t *testing.T, repo repository.AuditLogAdminRepository) []domain.AuditTable {
	t.Helper()
	tables, err := repo.ListTables(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return tables
}

// A request nobody decided in time stops being open, so the table can be asked for again.
func TestAuditAdmin_AnUndecidedRequestExpires(t *testing.T) {
	pool := newAuditMigrationTestPool(t)
	repo, _ := newAuditAdminRepo(t)
	ctx := context.Background()
	table := auditUniqueTable("zz_audit_admin_expiry")
	auditTestTable(t, pool, table)
	auditExec(t, pool, "CREATE TABLE "+table+" (id int PRIMARY KEY)")

	old, err := repo.CreateChangeRequest(ctx, "asker@example.com", newRequestParams(table, domain.AuditActionStart))
	if err != nil {
		t.Fatal(err)
	}
	auditExec(t, pool, "UPDATE csm_audit_change_request SET expires_on = now() - interval '1 minute' WHERE id = '"+old.ID+"'")

	if _, err := repo.CreateChangeRequest(ctx, "asker@example.com", newRequestParams(table, domain.AuditActionStart)); err != nil {
		t.Fatalf("asking again after the first expired: %v", err)
	}
	all, err := repo.ListChangeRequests(ctx, "asker@example.com", domain.AuditRequestExpired, 200)
	if err != nil {
		t.Fatal(err)
	}
	var expired bool
	for _, r := range all {
		expired = expired || r.ID == old.ID
	}
	if !expired {
		t.Error("the old request is not listed as expired")
	}
	if _, err := repo.DecideChangeRequest(ctx, "other@example.com", old.ID, domain.AuditRequestApproved, "",
		func(r domain.AuditChangeRequest) (*repository.AuditApply, error) {
			if r.Status != domain.AuditRequestExpired {
				t.Errorf("an expired request reads as %s", r.Status)
			}
			return nil, errors.New("expired")
		}); err == nil {
		t.Error("an expired request was approved")
	}
}

// The deadline is read again once the request is locked: waiting for the lock can outlast it, and
// now() is the start of the transaction. A request that ran out meanwhile reads as expired, so it
// is never applied.
func TestAuditAdmin_ARequestThatExpiresWhileWaitingIsNotApplied(t *testing.T) {
	pool := newAuditMigrationTestPool(t)
	repo, _ := newAuditAdminRepo(t)
	ctx := context.Background()
	table := auditUniqueTable("zz_audit_admin_late")
	auditTestTable(t, pool, table)
	auditExec(t, pool, "CREATE TABLE "+table+" (id int PRIMARY KEY)")

	req, err := repo.CreateChangeRequest(ctx, "asker@example.com", newRequestParams(table, domain.AuditActionStart))
	if err != nil {
		t.Fatal(err)
	}
	auditExec(t, pool, "UPDATE csm_audit_change_request SET expires_on = now() + interval '1 second' WHERE id = '"+req.ID+"'")

	// A transaction that began before the deadline and takes the request after it.
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "SELECT now(), pg_sleep(1.5)"); err != nil {
		t.Fatal(err)
	}
	var status string
	if err := tx.QueryRow(ctx, "SELECT status FROM audit_request_take($1::uuid)", req.ID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != domain.AuditRequestExpired {
		t.Errorf("a request taken after its deadline reads %s, want EXPIRED", status)
	}
}
