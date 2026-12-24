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
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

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
	requests   map[string]domain.AuditChangeRequest
	pendingErr error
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
func (f *fakeAuditAdminRepo) CreateChangeRequest(_ context.Context, actor string, p repository.AuditChangeRequestParams) (domain.AuditChangeRequest, error) {
	if f.pendingErr != nil {
		return domain.AuditChangeRequest{}, f.pendingErr
	}
	if f.requests == nil {
		f.requests = map[string]domain.AuditChangeRequest{}
	}
	id := fmt.Sprintf("0199aaaa-0000-7000-8000-%012d", len(f.requests)+1)
	var reason *string
	if p.Reason != "" {
		reason = &p.Reason
	}
	req := domain.AuditChangeRequest{ID: id, TableName: p.Table, Action: p.Action, KeyColumns: p.Keys, ExcludedColumns: p.Excluded,
		MaskedColumns: p.Masked, Reason: reason, RequestedBy: actor, Status: domain.AuditRequestPending}
	f.requests[id] = req
	return req, nil
}
func (f *fakeAuditAdminRepo) ListChangeRequests(_ context.Context, _, status string, limit int) ([]domain.AuditChangeRequest, error) {
	out := []domain.AuditChangeRequest{}
	for _, r := range f.requests {
		if status == "" || r.Status == status {
			out = append(out, r)
		}
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// DecideChangeRequest behaves as the real one: the rules run on the request as stored, and
// nothing is applied or closed when they refuse or the change fails.
func (f *fakeAuditAdminRepo) DecideChangeRequest(_ context.Context, _, id, status, _ string, decide repository.AuditRequestDecision) (domain.AuditChangeRequest, error) {
	req, ok := f.requests[id]
	if !ok {
		return domain.AuditChangeRequest{}, repository.ErrAuditRequestNotFound
	}
	apply, err := decide(req)
	if err != nil {
		return domain.AuditChangeRequest{}, err
	}
	if apply != nil {
		if f.changeErr != nil {
			return domain.AuditChangeRequest{}, f.changeErr
		}
		if apply.Disable {
			f.disabled = append(f.disabled, apply.Table)
		} else {
			f.registered = append(f.registered, auditRegistered{apply.Table, apply.Keys, apply.Excluded, apply.Masked})
		}
	}
	req.Status = status
	f.requests[id] = req
	return req, nil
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

func auditAdminCallerAs(email string) context.Context {
	return auth.WithIdentity(context.Background(), auth.Identity{Validated: true, UserEmail: email, ClientID: auditAdminTestClientID})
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
		_, err = svc.CreateChangeRequest(ctx, domain.CreateAuditChangeRequest{TableName: "thing", Action: domain.AuditActionEdit})
		wantForbidden(t, err, "request: "+name)
		_, err = svc.ListChangeRequests(ctx, "")
		wantForbidden(t, err, "list requests: "+name)
		for _, decide := range []func(context.Context, string, string) (domain.AuditChangeRequest, error){
			svc.ApproveChangeRequest, svc.RejectChangeRequest, svc.CancelChangeRequest,
		} {
			_, err = decide(ctx, "0199aaaa-0000-7000-8000-000000000001", "x")
			wantForbidden(t, err, "decide: "+name)
		}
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

func newRequest(t *testing.T, svc AuditLogAdminService, req domain.CreateAuditChangeRequest) domain.AuditChangeRequest {
	t.Helper()
	created, err := svc.CreateChangeRequest(auditAdminCaller(), req)
	if err != nil {
		t.Fatalf("request %+v: %v", req, err)
	}
	return created
}

// Asking for a change checks it against the table now, so a mistake is told to the person
// who made it, and nothing changes until somebody else approves.
func TestAuditLogAdminRequestChecksTheChange(t *testing.T) {
	repo := &fakeAuditAdminRepo{tables: auditTables(domain.AuditStatusUnregistered), columns: auditColumns()}
	svc := newAuditAdmin(repo)
	ctx := auditAdminCaller()
	ask := func(req domain.CreateAuditChangeRequest) error {
		_, err := svc.CreateChangeRequest(ctx, req)
		return err
	}

	for name, req := range map[string]domain.CreateAuditChangeRequest{
		"unknown excluded column": {ExcludedColumns: []string{"nope"}},
		"unknown masked column":   {MaskedColumns: []string{"nope"}},
		"masked key column":       {MaskedColumns: []string{"id"}},
		"excluded explicit key":   {KeyColumns: []string{"note"}, ExcludedColumns: []string{"note"}},
		"binary key":              {KeyColumns: []string{"blob"}},
		"left out and masked":     {ExcludedColumns: []string{"note"}, MaskedColumns: []string{"note"}},
		"masked binary column":    {MaskedColumns: []string{"blob"}},
	} {
		req.TableName, req.Action = "thing", domain.AuditActionStart
		wantInvalid(t, ask(req), name)
	}
	wantInvalid(t, ask(domain.CreateAuditChangeRequest{TableName: "thing", Action: "DROP"}), "unknown action")
	wantInvalid(t, ask(domain.CreateAuditChangeRequest{TableName: "thing", Action: domain.AuditActionStop}), "start fits a table never audited, not stop")
	wantInvalid(t, ask(domain.CreateAuditChangeRequest{TableName: "thing", Action: domain.AuditActionEdit}), "edit an unregistered table")
	wantInvalid(t, ask(domain.CreateAuditChangeRequest{TableName: "thing", Action: domain.AuditActionResume}), "resume an unregistered table")
	if len(repo.requests) != 0 {
		t.Fatalf("an invalid request was recorded: %+v", repo.requests)
	}

	got := newRequest(t, svc, domain.CreateAuditChangeRequest{TableName: "thing", Action: "start",
		ExcludedColumns: []string{"note", "note"}, MaskedColumns: []string{"secret"}})
	if got.Status != domain.AuditRequestPending || got.RequestedBy != "admin@example.com" || len(got.ExcludedColumns) != 1 {
		t.Errorf("request = %+v, want pending, by the asker, the repeat dropped", got)
	}
	if len(repo.registered) != 0 || len(repo.disabled) != 0 {
		t.Fatal("asking for a change changed the table")
	}

	// A table that is not in the schema is a 404; one with no primary key needs key columns.
	var notFound *apierror.NotFoundError
	if err := ask(domain.CreateAuditChangeRequest{TableName: "missing", Action: domain.AuditActionStart}); !errors.As(err, &notFound) {
		t.Errorf("unknown table: err = %v, want NotFoundError", err)
	}
	repo.columns = []domain.AuditTableColumn{{ColumnName: "note", DataType: "text"}}
	wantInvalid(t, ask(domain.CreateAuditChangeRequest{TableName: "thing", Action: domain.AuditActionStart}), "no primary key and no keys")
}

func TestAuditLogAdminRequestForAnAuditedOrStoppedTable(t *testing.T) {
	repo := &fakeAuditAdminRepo{tables: auditTables(domain.AuditStatusAudited), columns: auditColumns()}
	svc := newAuditAdmin(repo)
	ctx := auditAdminCaller()

	// Stopping needs a reason, counted in characters.
	for name, reason := range map[string]string{"blank": "  ", "too long": strings.Repeat("r", 501), "too long, two bytes a letter": strings.Repeat("é", 501)} {
		_, err := svc.CreateChangeRequest(ctx, domain.CreateAuditChangeRequest{TableName: "thing", Action: domain.AuditActionStop, Reason: reason})
		wantInvalid(t, err, name)
	}
	newRequest(t, svc, domain.CreateAuditChangeRequest{TableName: "thing", Action: domain.AuditActionStop, Reason: strings.Repeat("é", 500)})

	_, err := svc.CreateChangeRequest(ctx, domain.CreateAuditChangeRequest{TableName: "thing", Action: domain.AuditActionStart})
	wantInvalid(t, err, "start an audited table")
	_, err = svc.CreateChangeRequest(ctx, domain.CreateAuditChangeRequest{TableName: "thing", Action: domain.AuditActionResume})
	wantInvalid(t, err, "resume an audited table")

	repo.tables = auditTables(domain.AuditStatusNotAudited)
	_, err = svc.CreateChangeRequest(ctx, domain.CreateAuditChangeRequest{TableName: "thing", Action: domain.AuditActionStop, Reason: "again"})
	wantInvalid(t, err, "stop a stopped table")
	newRequest(t, svc, domain.CreateAuditChangeRequest{TableName: "thing", Action: domain.AuditActionResume})
}

func TestAuditLogAdminOneOpenRequestPerTable(t *testing.T) {
	repo := &fakeAuditAdminRepo{tables: auditTables(domain.AuditStatusAudited), columns: auditColumns(), pendingErr: repository.ErrAuditRequestPending}
	_, err := newAuditAdmin(repo).CreateChangeRequest(auditAdminCaller(), domain.CreateAuditChangeRequest{TableName: "thing", Action: domain.AuditActionEdit})
	var conflict *apierror.ConflictError
	if !errors.As(err, &conflict) {
		t.Fatalf("err = %v, want a conflict when the table already has a request waiting", err)
	}
}

// The person who asked can never approve, however many roles they hold; another admin can,
// and only then does the table change.
func TestAuditLogAdminApprovalNeedsAnotherAdmin(t *testing.T) {
	repo := &fakeAuditAdminRepo{tables: auditTables(domain.AuditStatusUnregistered), columns: auditColumns()}
	svc := newAuditAdmin(repo)
	asked := newRequest(t, svc, domain.CreateAuditChangeRequest{TableName: "thing", Action: domain.AuditActionStart,
		ExcludedColumns: []string{"note"}, MaskedColumns: []string{"secret"}})

	for _, email := range []string{"admin@example.com", "ADMIN@Example.com"} {
		_, err := svc.ApproveChangeRequest(auditAdminCallerAs(email), asked.ID, "")
		wantForbidden(t, err, "the asker approving as "+email)
	}
	if len(repo.registered) != 0 {
		t.Fatal("the asker's own approval changed the table")
	}

	done, err := svc.ApproveChangeRequest(auditAdminCallerAs("other@example.com"), asked.ID, "ok")
	if err != nil || done.Status != domain.AuditRequestApproved {
		t.Fatalf("approve: %+v, %v", done, err)
	}
	if len(repo.registered) != 1 || repo.registered[0].table != "thing" || repo.registered[0].excluded[0] != "note" || repo.registered[0].masked[0] != "secret" {
		t.Errorf("registered = %+v, want the requested columns", repo.registered)
	}

	// Decided once.
	var conflict *apierror.ConflictError
	if _, err := svc.ApproveChangeRequest(auditAdminCallerAs("third@example.com"), asked.ID, ""); !errors.As(err, &conflict) {
		t.Errorf("approving twice: err = %v, want a conflict", err)
	}
	if len(repo.registered) != 1 {
		t.Error("a second approval changed the table again")
	}
}

func TestAuditLogAdminApprovalMakesTheChangeAsked(t *testing.T) {
	other := auditAdminCallerAs("other@example.com")
	t.Run("stop", func(t *testing.T) {
		repo := &fakeAuditAdminRepo{tables: auditTables(domain.AuditStatusAudited), columns: auditColumns()}
		svc := newAuditAdmin(repo)
		asked := newRequest(t, svc, domain.CreateAuditChangeRequest{TableName: "thing", Action: domain.AuditActionStop, Reason: "retired"})
		if _, err := svc.ApproveChangeRequest(other, asked.ID, ""); err != nil || len(repo.disabled) != 1 {
			t.Fatalf("err = %v, disabled = %v", err, repo.disabled)
		}
	})
	t.Run("resume keeps the settings the table has", func(t *testing.T) {
		repo := &fakeAuditAdminRepo{tables: auditTables(domain.AuditStatusNotAudited), columns: auditColumns()}
		svc := newAuditAdmin(repo)
		asked := newRequest(t, svc, domain.CreateAuditChangeRequest{TableName: "thing", Action: domain.AuditActionResume})
		if _, err := svc.ApproveChangeRequest(other, asked.ID, ""); err != nil {
			t.Fatal(err)
		}
		got := repo.registered[0]
		if got.table != "thing" || got.excluded[0] != "note" || got.masked[0] != "secret" {
			t.Errorf("registered = %+v, want the stored exclusions and masks", got)
		}
	})
	t.Run("a busy table is a retryable 503 and the request stays open", func(t *testing.T) {
		repo := &fakeAuditAdminRepo{tables: auditTables(domain.AuditStatusUnregistered), columns: auditColumns(), changeErr: &lockTimeoutError{}}
		svc := newAuditAdmin(repo)
		asked := newRequest(t, svc, domain.CreateAuditChangeRequest{TableName: "thing", Action: domain.AuditActionStart})
		_, err := svc.ApproveChangeRequest(other, asked.ID, "")
		var unavailable *apierror.ServiceUnavailableError
		if !errors.As(err, &unavailable) {
			t.Fatalf("err = %v, want a retryable 503 when the table's lock is not free", err)
		}
		if repo.requests[asked.ID].Status != domain.AuditRequestPending {
			t.Error("a failed approval closed the request")
		}
	})
}

// The table is checked again at approval: what was valid when asked may not be now.
func TestAuditLogAdminApprovalChecksTheTableAgain(t *testing.T) {
	repo := &fakeAuditAdminRepo{tables: auditTables(domain.AuditStatusUnregistered), columns: auditColumns()}
	svc := newAuditAdmin(repo)
	other := auditAdminCallerAs("other@example.com")
	var conflict *apierror.ConflictError

	asked := newRequest(t, svc, domain.CreateAuditChangeRequest{TableName: "thing", Action: domain.AuditActionStart, ExcludedColumns: []string{"note"}})
	repo.tables = auditTables(domain.AuditStatusAudited) // someone registered it meanwhile
	if _, err := svc.ApproveChangeRequest(other, asked.ID, ""); !errors.As(err, &conflict) {
		t.Errorf("table state changed: err = %v, want a conflict", err)
	}

	repo.tables = auditTables(domain.AuditStatusUnregistered)
	repo.columns = []domain.AuditTableColumn{{ColumnName: "id", DataType: "uuid", IsKey: true}} // note was dropped
	if _, err := svc.ApproveChangeRequest(other, asked.ID, ""); !errors.As(err, &conflict) {
		t.Errorf("column dropped: err = %v, want a conflict", err)
	}
	if len(repo.registered) != 0 || repo.requests[asked.ID].Status != domain.AuditRequestPending {
		t.Error("a request that no longer fits was applied or closed")
	}

	// A table dropped since is a conflict too (the request exists), not a 404.
	repo.tables = nil
	repo.columns = auditColumns()
	if _, err := svc.ApproveChangeRequest(other, asked.ID, ""); !errors.As(err, &conflict) {
		t.Errorf("table dropped: err = %v, want a conflict", err)
	}
	var missing *apierror.NotFoundError
	if _, err := svc.ApproveChangeRequest(other, "0199aaaa-0000-7000-8000-00000000ffff", ""); !errors.As(err, &missing) {
		t.Errorf("unknown request: err = %v, want not found", err)
	}
}

func TestAuditLogAdminDecisionAcceptsAnUppercaseId(t *testing.T) {
	repo := &fakeAuditAdminRepo{tables: auditTables(domain.AuditStatusUnregistered), columns: auditColumns()}
	svc := newAuditAdmin(repo)
	asked := newRequest(t, svc, domain.CreateAuditChangeRequest{TableName: "thing", Action: domain.AuditActionStart})
	done, err := svc.ApproveChangeRequest(auditAdminCallerAs("other@example.com"), strings.ToUpper(asked.ID), "")
	if err != nil || done.Status != domain.AuditRequestApproved {
		t.Fatalf("uppercase id: %+v, %v", done, err)
	}
}

func TestAuditLogAdminRejectAndCancel(t *testing.T) {
	repo := &fakeAuditAdminRepo{tables: auditTables(domain.AuditStatusAudited), columns: auditColumns()}
	svc := newAuditAdmin(repo)
	asker, other := auditAdminCaller(), auditAdminCallerAs("other@example.com")

	asked := newRequest(t, svc, domain.CreateAuditChangeRequest{TableName: "thing", Action: domain.AuditActionStop, Reason: "x"})
	_, err := svc.RejectChangeRequest(other, asked.ID, "  ")
	wantInvalid(t, err, "reject without a note")
	_, err = svc.RejectChangeRequest(asker, asked.ID, "no")
	wantForbidden(t, err, "the asker rejecting their own request")
	_, err = svc.CancelChangeRequest(other, asked.ID, "")
	wantForbidden(t, err, "somebody else cancelling")

	rejected, err := svc.RejectChangeRequest(other, asked.ID, "not now")
	if err != nil || rejected.Status != domain.AuditRequestRejected {
		t.Fatalf("reject: %+v, %v", rejected, err)
	}
	if len(repo.disabled) != 0 {
		t.Error("a rejected request changed the table")
	}

	again := newRequest(t, svc, domain.CreateAuditChangeRequest{TableName: "thing", Action: domain.AuditActionStop, Reason: "x"})
	cancelled, err := svc.CancelChangeRequest(asker, again.ID, "")
	if err != nil || cancelled.Status != domain.AuditRequestCancelled {
		t.Fatalf("cancel: %+v, %v", cancelled, err)
	}

	var notFound *apierror.NotFoundError
	if _, err := svc.ApproveChangeRequest(other, "not-a-uuid", ""); !errors.As(err, &notFound) {
		t.Errorf("a malformed id: err = %v, want NotFoundError", err)
	}
	if _, err := svc.ApproveChangeRequest(other, "0199aaaa-0000-7000-8000-00000000ffff", ""); !errors.As(err, &notFound) {
		t.Errorf("an unknown id: err = %v, want NotFoundError", err)
	}
}

// Resuming applies the settings the table has, so a column dropped since they were stored is a
// conflict at approval, not a failure inside the database.
func TestAuditLogAdminResumeChecksTheStoredSettingsAgain(t *testing.T) {
	repo := &fakeAuditAdminRepo{tables: auditTables(domain.AuditStatusNotAudited), columns: auditColumns()}
	svc := newAuditAdmin(repo)
	asked := newRequest(t, svc, domain.CreateAuditChangeRequest{TableName: "thing", Action: domain.AuditActionResume})

	repo.columns = []domain.AuditTableColumn{{ColumnName: "id", DataType: "uuid", IsKey: true}} // note and secret were dropped
	var conflict *apierror.ConflictError
	if _, err := svc.ApproveChangeRequest(auditAdminCallerAs("other@example.com"), asked.ID, ""); !errors.As(err, &conflict) {
		t.Errorf("stored settings that no longer fit: err = %v, want a conflict", err)
	}
	if len(repo.registered) != 0 || repo.requests[asked.ID].Status != domain.AuditRequestPending {
		t.Error("a resume that no longer fits was applied or closed")
	}

	// And asking for one when the stored settings no longer fit is refused at once.
	_, err := svc.CreateChangeRequest(auditAdminCaller(), domain.CreateAuditChangeRequest{TableName: "thing", Action: domain.AuditActionResume})
	wantInvalid(t, err, "resume with settings that no longer fit")
}

func TestAuditLogAdminListRequestsSaysWhenOlderOnesWereLeftOut(t *testing.T) {
	repo := &fakeAuditAdminRepo{tables: auditTables(domain.AuditStatusAudited), columns: auditColumns(), requests: map[string]domain.AuditChangeRequest{}}
	for i := 0; i < domain.AuditRequestsPageSize+5; i++ {
		id := fmt.Sprintf("0199aaaa-0000-7000-8000-%012d", i+1)
		repo.requests[id] = domain.AuditChangeRequest{ID: id, TableName: "thing", Action: domain.AuditActionEdit, Status: domain.AuditRequestApproved}
	}
	got, err := newAuditAdmin(repo).ListChangeRequests(auditAdminCaller(), "APPROVED")
	if err != nil || len(got.Requests) != domain.AuditRequestsPageSize || !got.Truncated {
		t.Errorf("%d requests, truncated %v, err %v; want a full page and truncated", len(got.Requests), got.Truncated, err)
	}
	repo.requests = map[string]domain.AuditChangeRequest{"0199aaaa-0000-7000-8000-000000000001": {ID: "0199aaaa-0000-7000-8000-000000000001", Status: domain.AuditRequestApproved}}
	got, _ = newAuditAdmin(repo).ListChangeRequests(auditAdminCaller(), "")
	if got.Truncated {
		t.Error("a short list is marked truncated")
	}
}

func TestAuditLogAdminListRequestsFiltersByStatus(t *testing.T) {
	repo := &fakeAuditAdminRepo{tables: auditTables(domain.AuditStatusAudited), columns: auditColumns()}
	svc := newAuditAdmin(repo)
	newRequest(t, svc, domain.CreateAuditChangeRequest{TableName: "thing", Action: domain.AuditActionEdit})
	for status, want := range map[string]int{"": 1, "ALL": 1, "pending": 1, "APPROVED": 0} {
		got, err := svc.ListChangeRequests(auditAdminCaller(), status)
		if err != nil || len(got.Requests) != want {
			t.Errorf("status %q: %d requests, err %v; want %d", status, len(got.Requests), err, want)
		}
	}
	_, err := svc.ListChangeRequests(auditAdminCaller(), "SOON")
	wantInvalid(t, err, "unknown status")
}

type lockTimeoutError struct{}

func (*lockTimeoutError) Error() string    { return "lock timeout" }
func (*lockTimeoutError) SQLState() string { return "55P03" }

func abtWebhookAuditTables(status string, excluded []string) []domain.AuditTable {
	return []domain.AuditTable{{SchemaName: "public", TableName: "abt_alert_rule_webhook", Status: status, ExcludedColumns: excluded}}
}

func abtWebhookAuditColumns() []domain.AuditTableColumn {
	return []domain.AuditTableColumn{
		{ColumnName: "rule_id", DataType: "uuid", IsKey: true},
		{ColumnName: "webhook_url", DataType: "text"},
		{ColumnName: "webhook_set_at", DataType: "timestamp with time zone"},
	}
}

// abt_alert_rule_webhook holds webhook URLs: a request to audit it is refused when
// it is filed unless webhook_url stays excluded, so it never reaches an approver
// who could not approve it. Other tables are not affected.
func TestAuditLogAdminABTWebhookTableKeepsTheURLExcluded(t *testing.T) {
	repo := &fakeAuditAdminRepo{tables: abtWebhookAuditTables(domain.AuditStatusUnregistered, nil), columns: abtWebhookAuditColumns()}
	svc := newAuditAdmin(repo)
	for name, req := range map[string]domain.CreateAuditChangeRequest{
		"nothing excluded":    {},
		"another column only": {ExcludedColumns: []string{"webhook_set_at"}},
		"masked instead":      {MaskedColumns: []string{"webhook_url"}},
		"excluded and a key":  {KeyColumns: []string{"rule_id", "webhook_url"}, ExcludedColumns: []string{"webhook_url"}},
	} {
		req.TableName, req.Action = "abt_alert_rule_webhook", domain.AuditActionStart
		_, err := svc.CreateChangeRequest(auditAdminCaller(), req)
		wantInvalid(t, err, name)
	}
	if len(repo.requests) != 0 {
		t.Fatalf("a request leaving webhook_url in was recorded: %+v", repo.requests)
	}
	newRequest(t, svc, domain.CreateAuditChangeRequest{TableName: "abt_alert_rule_webhook", Action: domain.AuditActionStart,
		ExcludedColumns: []string{"webhook_url"}})

	// Edit is checked the same way; resume reuses the stored columns, which keep it.
	repo.tables = abtWebhookAuditTables(domain.AuditStatusAudited, []string{"webhook_url"})
	repo.requests = nil
	_, err := svc.CreateChangeRequest(auditAdminCaller(), domain.CreateAuditChangeRequest{TableName: "abt_alert_rule_webhook", Action: domain.AuditActionEdit})
	wantInvalid(t, err, "edit dropping the exclusion")
	repo.tables = abtWebhookAuditTables(domain.AuditStatusNotAudited, []string{"webhook_url"})
	newRequest(t, svc, domain.CreateAuditChangeRequest{TableName: "abt_alert_rule_webhook", Action: domain.AuditActionResume})
}

// A request filed before the check, or settings the database guard (0394) refuses,
// come back to the approver as a 409 with a plain message, not a 500; the request
// stays open. The same check-violation from anything else is left as it was.
func TestAuditLogAdminABTWebhookRefusalIsAConflict(t *testing.T) {
	other := auditAdminCallerAs("other@example.com")
	var conflict *apierror.ConflictError

	t.Run("a stored request leaving the URL in", func(t *testing.T) {
		const abtStoredID = "0199aaaa-0000-7000-8000-000000000042"
		repo := &fakeAuditAdminRepo{tables: abtWebhookAuditTables(domain.AuditStatusUnregistered, nil), columns: abtWebhookAuditColumns(),
			requests: map[string]domain.AuditChangeRequest{abtStoredID: {ID: abtStoredID, TableName: "abt_alert_rule_webhook", Action: domain.AuditActionStart,
				RequestedBy: "admin@example.com", Status: domain.AuditRequestPending}}}
		_, err := newAuditAdmin(repo).ApproveChangeRequest(other, abtStoredID, "")
		if !errors.As(err, &conflict) || !strings.Contains(err.Error(), abtWebhookAuditMsg) {
			t.Fatalf("err = %v, want a conflict naming webhook_url", err)
		}
		if len(repo.registered) != 0 || repo.requests[abtStoredID].Status != domain.AuditRequestPending {
			t.Error("the refused request was applied or closed")
		}
	})
	t.Run("the database guard", func(t *testing.T) {
		repo := &fakeAuditAdminRepo{tables: abtWebhookAuditTables(domain.AuditStatusUnregistered, nil), columns: abtWebhookAuditColumns(),
			changeErr: fmt.Errorf("audit log: apply request: %w",
				&pgconn.PgError{Code: "23514", ConstraintName: "abt_alert_rule_webhook_audit_guard", Message: "audit: refused"})}
		svc := newAuditAdmin(repo)
		asked := newRequest(t, svc, domain.CreateAuditChangeRequest{TableName: "abt_alert_rule_webhook", Action: domain.AuditActionStart,
			ExcludedColumns: []string{"webhook_url"}})
		_, err := svc.ApproveChangeRequest(other, asked.ID, "")
		if !errors.As(err, &conflict) || err.Error() != abtWebhookAuditMsg {
			t.Fatalf("err = %v, want a conflict with the plain message", err)
		}
		if repo.requests[asked.ID].Status != domain.AuditRequestPending {
			t.Error("a refused approval closed the request")
		}
	})
	t.Run("another check violation", func(t *testing.T) {
		raw := &pgconn.PgError{Code: "23514", ConstraintName: "some_other_check"}
		repo := &fakeAuditAdminRepo{tables: auditTables(domain.AuditStatusUnregistered), columns: auditColumns(), changeErr: raw}
		svc := newAuditAdmin(repo)
		asked := newRequest(t, svc, domain.CreateAuditChangeRequest{TableName: "thing", Action: domain.AuditActionStart})
		if _, err := svc.ApproveChangeRequest(other, asked.ID, ""); !errors.Is(err, raw) {
			t.Fatalf("err = %v, want the error unchanged", err)
		}
	})
}
