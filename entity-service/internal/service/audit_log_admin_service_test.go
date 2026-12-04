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
package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/auth"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

const auditAdminTestClientID = "csm-portal-backend-client"

type fakeAuditAdminRepo struct {
	entries    []domain.AuditLogEntry
	tables     []domain.AuditTable
	columns    []domain.AuditTableColumn
	gone       bool
	searched   []repository.AuditLogSearchParams
	registered []auditRegistered
	disabled   []string
	changeErr  error
}

type auditRegistered struct {
	table                  string
	keys, excluded, masked []string
}

func (f *fakeAuditAdminRepo) Search(_ context.Context, p repository.AuditLogSearchParams) ([]domain.AuditLogEntry, error) {
	f.searched = append(f.searched, p)
	return f.entries, nil
}
func (f *fakeAuditAdminRepo) ListTables(context.Context) ([]domain.AuditTable, error) {
	return f.tables, nil
}
func (f *fakeAuditAdminRepo) ListColumns(context.Context, string) ([]domain.AuditTableColumn, error) {
	return f.columns, nil
}
func (f *fakeAuditAdminRepo) RegisterTable(_ context.Context, _, table string, keys, excluded, masked []string) error {
	f.registered = append(f.registered, auditRegistered{table, keys, excluded, masked})
	return f.changeErr
}
func (f *fakeAuditAdminRepo) DisableTable(_ context.Context, _, table, _ string) error {
	f.disabled = append(f.disabled, table)
	return f.changeErr
}
func (f *fakeAuditAdminRepo) IsDeactivated(context.Context, string) (bool, error) {
	return f.gone, nil
}

func newAuditAdmin(repo *fakeAuditAdminRepo) AuditLogAdminService {
	return NewAuditLogAdminService(repo, repo, alwaysUnrestrictedAccess{}, auditAdminTestClientID)
}

func auditAdminCaller() context.Context {
	return auth.WithIdentity(context.Background(), auth.Identity{Validated: true, UserEmail: "admin@example.com", ClientID: auditAdminTestClientID})
}

func auditColumns() []domain.AuditTableColumn {
	return []domain.AuditTableColumn{
		{ColumnName: "id", DataType: "uuid", IsKey: true},
		{ColumnName: "note", DataType: "text"},
		{ColumnName: "secret", DataType: "text"},
		{ColumnName: "blob", DataType: "bytea", IsBinary: true},
	}
}

func auditTables(status string) []domain.AuditTable {
	return []domain.AuditTable{{SchemaName: "public", TableName: "thing", Status: status,
		KeyColumns: []string{"id"}, ExcludedColumns: []string{"note"}, MaskedColumns: []string{"secret"}}}
}

// Every call is for csm-portal-backend acting for a signed-in person. Another client,
// a service credential, or a deactivated person is refused before the database is
// touched, whatever roles the token carries.
func TestAuditLogAdminIsForTheCSMPortalBackendOnly(t *testing.T) {
	repo := &fakeAuditAdminRepo{tables: auditTables(domain.AuditStatusAudited), columns: auditColumns()}
	svc := newAuditAdmin(repo)
	enabled := false
	for name, ctx := range map[string]context.Context{
		"another client": auth.WithIdentity(context.Background(), auth.Identity{
			Validated: true, UserEmail: "admin@example.com", ClientID: "some-other-client", Roles: []string{"cs_admin"}}),
		"no client id":      callerWithRoles("admin@example.com", "cs_admin"),
		"no signed-in user": auth.WithIdentity(context.Background(), auth.Identity{Validated: true, ClientID: auditAdminTestClientID}),
	} {
		_, err := svc.Search(ctx, domain.AuditLogSearchRequest{})
		wantForbidden(t, err, "search: "+name)
		_, err = svc.ListTables(ctx)
		wantForbidden(t, err, "tables: "+name)
		_, err = svc.ListColumns(ctx, "thing")
		wantForbidden(t, err, "columns: "+name)
		wantForbidden(t, svc.RegisterTable(ctx, "thing", domain.RegisterAuditTableRequest{}), "register: "+name)
		wantForbidden(t, svc.UpdateTable(ctx, "thing", domain.UpdateAuditTableRequest{Enabled: &enabled, Reason: "x"}), "update: "+name)
	}

	repo.gone = true
	_, err := svc.Search(auditAdminCaller(), domain.AuditLogSearchRequest{})
	wantForbidden(t, err, "deactivated person")

	if len(repo.searched) != 0 || len(repo.registered) != 0 || len(repo.disabled) != 0 {
		t.Fatalf("a refused caller reached the repository: %+v", repo)
	}
}

func TestAuditLogAdminSearchValidatesTheRequest(t *testing.T) {
	svc := newAuditAdmin(&fakeAuditAdminRepo{})
	ctx := auditAdminCaller()
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	longAgo := now.AddDate(-2, 0, 0)
	for name, req := range map[string]domain.AuditLogSearchRequest{
		"unknown action":      {Filters: domain.AuditLogFilters{Action: "INSERT"}},
		"window over a year":  {Filters: domain.AuditLogFilters{From: &longAgo, To: &now}},
		"start after end":     {Filters: domain.AuditLogFilters{From: &now, To: &longAgo}},
		"limit too big":       {Pagination: domain.AuditLogPagination{Limit: 201}},
		"negative limit":      {Pagination: domain.AuditLogPagination{Limit: -1}},
		"cursor not base64":   {Pagination: domain.AuditLogPagination{Cursor: "!!"}},
		"cursor without a id": {Pagination: domain.AuditLogPagination{Cursor: "MjAyNi0xMi0wM1QxMDowMDowMFp8bm90LWEtdXVpZA"}},
		"filter too long":     {Filters: domain.AuditLogFilters{CreatedBy: strings.Repeat("a", 201)}},
	} {
		_, err := svc.Search(ctx, req)
		wantInvalid(t, err, name)
	}
}

// A page asks the database for one row more than it shows: the extra row says there is a
// next page, and the last row shown is where that page starts.
func TestAuditLogAdminSearchPagesByCursor(t *testing.T) {
	at := time.Date(2026, 12, 2, 8, 30, 0, 123456000, time.UTC)
	entry := func(id string, minus int) domain.AuditLogEntry {
		return domain.AuditLogEntry{ID: id, CreatedOn: at.Add(-time.Duration(minus) * time.Minute), TableName: "thing"}
	}
	repo := &fakeAuditAdminRepo{entries: []domain.AuditLogEntry{
		entry("0199aaaa-0000-7000-8000-000000000003", 0),
		entry("0199aaaa-0000-7000-8000-000000000002", 1),
		entry("0199aaaa-0000-7000-8000-000000000001", 2),
	}}
	svc := newAuditAdmin(repo)

	resp, err := svc.Search(auditAdminCaller(), domain.AuditLogSearchRequest{
		Filters:    domain.AuditLogFilters{TableName: " thing ", Action: "update"},
		Pagination: domain.AuditLogPagination{Limit: 2},
	})
	if err != nil {
		t.Fatal(err)
	}
	got := repo.searched[0]
	if got.Limit != 3 || got.TableName != "thing" || got.Action != "UPDATE" {
		t.Errorf("repository call = %+v, want limit 3 (page + 1), trimmed table, upper-case action", got)
	}
	if len(resp.Entries) != 2 || resp.NextCursor == "" {
		t.Fatalf("page = %d entries, cursor %q; want 2 entries and a cursor", len(resp.Entries), resp.NextCursor)
	}
	if !resp.To.After(resp.From) || resp.To.Sub(resp.From) != 30*24*time.Hour {
		t.Errorf("window = %v to %v, want the default 30 days", resp.From, resp.To)
	}

	// The cursor names the last row shown, and the next call starts after it.
	_, err = svc.Search(auditAdminCaller(), domain.AuditLogSearchRequest{Pagination: domain.AuditLogPagination{Limit: 2, Cursor: resp.NextCursor}})
	if err != nil {
		t.Fatal(err)
	}
	next := repo.searched[1]
	if next.AfterID != "0199aaaa-0000-7000-8000-000000000002" || next.AfterCreatedOn == nil || !next.AfterCreatedOn.Equal(at.Add(-time.Minute)) {
		t.Errorf("next page starts after %v / %q, want the last row of the first page", next.AfterCreatedOn, next.AfterID)
	}

	// The last page has no cursor.
	repo.entries = repo.entries[:2]
	last, err := svc.Search(auditAdminCaller(), domain.AuditLogSearchRequest{Pagination: domain.AuditLogPagination{Limit: 2}})
	if err != nil || last.NextCursor != "" || len(last.Entries) != 2 {
		t.Errorf("last page = %d entries, cursor %q, err %v; want 2, none", len(last.Entries), last.NextCursor, err)
	}
}

func TestAuditLogAdminRegisterChecksTheColumns(t *testing.T) {
	repo := &fakeAuditAdminRepo{tables: auditTables(domain.AuditStatusUnregistered), columns: auditColumns()}
	svc := newAuditAdmin(repo)
	ctx := auditAdminCaller()

	for name, req := range map[string]domain.RegisterAuditTableRequest{
		"unknown excluded column": {ExcludedColumns: []string{"nope"}},
		"unknown masked column":   {MaskedColumns: []string{"nope"}},
		"masked key column":       {MaskedColumns: []string{"id"}},
		"excluded explicit key":   {KeyColumns: []string{"note"}, ExcludedColumns: []string{"note"}},
		"binary key":              {KeyColumns: []string{"blob"}},
		"left out and masked":     {ExcludedColumns: []string{"note"}, MaskedColumns: []string{"note"}},
	} {
		wantInvalid(t, svc.RegisterTable(ctx, "thing", req), name)
	}
	if len(repo.registered) != 0 {
		t.Fatalf("an invalid request reached the repository: %+v", repo.registered)
	}

	err := svc.RegisterTable(ctx, "thing", domain.RegisterAuditTableRequest{ExcludedColumns: []string{"note", "note"}, MaskedColumns: []string{"secret"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(repo.registered) != 1 || len(repo.registered[0].excluded) != 1 || repo.registered[0].keys != nil && len(repo.registered[0].keys) != 0 {
		t.Errorf("registered = %+v, want one call with the repeat dropped and the primary key as the default", repo.registered)
	}

	// A table that is not in the schema is a 404, not a database error.
	var notFound *apierror.NotFoundError
	if err := svc.RegisterTable(ctx, "missing", domain.RegisterAuditTableRequest{}); !errors.As(err, &notFound) {
		t.Errorf("unknown table: err = %v, want NotFoundError", err)
	}

	// A table with no primary key needs explicit key columns.
	repo.columns = []domain.AuditTableColumn{{ColumnName: "note", DataType: "text"}}
	wantInvalid(t, svc.RegisterTable(ctx, "thing", domain.RegisterAuditTableRequest{}), "no primary key and no keys")
}

func TestAuditLogAdminRegisterReportsABusyTable(t *testing.T) {
	repo := &fakeAuditAdminRepo{tables: auditTables(domain.AuditStatusUnregistered), columns: auditColumns(),
		changeErr: &lockTimeoutError{}}
	err := newAuditAdmin(repo).RegisterTable(auditAdminCaller(), "thing", domain.RegisterAuditTableRequest{})
	var unavailable *apierror.ServiceUnavailableError
	if !errors.As(err, &unavailable) {
		t.Fatalf("err = %v, want a retryable 503 when the table's lock is not free", err)
	}
}

type lockTimeoutError struct{}

func (*lockTimeoutError) Error() string    { return "lock timeout" }
func (*lockTimeoutError) SQLState() string { return "55P03" }

func TestAuditLogAdminUpdateTable(t *testing.T) {
	on, off := true, false
	ctx := auditAdminCaller()

	t.Run("stopping needs a reason", func(t *testing.T) {
		repo := &fakeAuditAdminRepo{tables: auditTables(domain.AuditStatusAudited)}
		svc := newAuditAdmin(repo)
		wantInvalid(t, svc.UpdateTable(ctx, "thing", domain.UpdateAuditTableRequest{Enabled: &off, Reason: "  "}), "blank reason")
		wantInvalid(t, svc.UpdateTable(ctx, "thing", domain.UpdateAuditTableRequest{Enabled: &off, Reason: strings.Repeat("r", 501)}), "long reason")
		wantInvalid(t, svc.UpdateTable(ctx, "thing", domain.UpdateAuditTableRequest{Enabled: &off, Reason: strings.Repeat("é", 501)}), "long reason, two bytes a letter")
		wantInvalid(t, svc.UpdateTable(ctx, "thing", domain.UpdateAuditTableRequest{}), "no enabled")
		if len(repo.disabled) != 0 {
			t.Fatal("an invalid request stopped auditing")
		}
		if err := svc.UpdateTable(ctx, "thing", domain.UpdateAuditTableRequest{Enabled: &off, Reason: "retired"}); err != nil || len(repo.disabled) != 1 {
			t.Fatalf("stop: err = %v, disabled = %v", err, repo.disabled)
		}
		// 500 letters of two bytes each is 500 characters: within the limit the screen shows.
		if err := svc.UpdateTable(ctx, "thing", domain.UpdateAuditTableRequest{Enabled: &off, Reason: strings.Repeat("é", 500)}); err != nil || len(repo.disabled) != 2 {
			t.Fatalf("a reason of 500 two-byte letters: err = %v, disabled = %v", err, repo.disabled)
		}
	})

	t.Run("repeating a change is not an error", func(t *testing.T) {
		repo := &fakeAuditAdminRepo{tables: auditTables(domain.AuditStatusNotAudited)}
		svc := newAuditAdmin(repo)
		if err := svc.UpdateTable(ctx, "thing", domain.UpdateAuditTableRequest{Enabled: &off, Reason: "again"}); err != nil || len(repo.disabled) != 0 {
			t.Errorf("stop an already stopped table: err = %v, disabled = %v", err, repo.disabled)
		}
		repo.tables = auditTables(domain.AuditStatusAudited)
		if err := svc.UpdateTable(ctx, "thing", domain.UpdateAuditTableRequest{Enabled: &on}); err != nil || len(repo.registered) != 0 {
			t.Errorf("start an audited table: err = %v, registered = %v", err, repo.registered)
		}
	})

	t.Run("starting again keeps the settings it had", func(t *testing.T) {
		repo := &fakeAuditAdminRepo{tables: auditTables(domain.AuditStatusNotAudited)}
		if err := newAuditAdmin(repo).UpdateTable(ctx, "thing", domain.UpdateAuditTableRequest{Enabled: &on}); err != nil {
			t.Fatal(err)
		}
		got := repo.registered[0]
		if got.table != "thing" || got.excluded[0] != "note" || got.masked[0] != "secret" {
			t.Errorf("registered = %+v, want the stored exclusions and masks", got)
		}
	})

	t.Run("a table that was never audited is chosen with PUT first", func(t *testing.T) {
		repo := &fakeAuditAdminRepo{tables: auditTables(domain.AuditStatusUnregistered)}
		svc := newAuditAdmin(repo)
		wantInvalid(t, svc.UpdateTable(ctx, "thing", domain.UpdateAuditTableRequest{Enabled: &on}), "start unregistered")
		wantInvalid(t, svc.UpdateTable(ctx, "thing", domain.UpdateAuditTableRequest{Enabled: &off, Reason: "x"}), "stop unregistered")
	})
}
