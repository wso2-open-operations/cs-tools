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

	if err := repo.RegisterTable(ctx, "admin@example.com", table, nil, []string{"note"}, []string{"secret"}); err != nil {
		t.Fatal(err)
	}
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
	if err := repo.DisableTable(ctx, "admin@example.com", table, "retired"); err != nil {
		t.Fatal(err)
	}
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
	if err := repo.RegisterTable(ctx, "admin@example.com", table, nil, []string{"note"}, nil); err != nil {
		t.Fatalf("leaving out the INCLUDE column was refused: %v", err)
	}
}
