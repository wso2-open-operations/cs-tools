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
	"encoding/base64"
	"errors"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/auth"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

const (
	auditSearchDefaultLimit = 50
	auditSearchMaxLimit     = 200
	// auditDefaultWindow is how far back a search with no start looks.
	auditDefaultWindow = 30 * 24 * time.Hour
	auditMaxFieldLen   = 200
	auditMaxReasonLen  = 500
	auditMaxColumns    = 200
	// auditMaxIdentifierLen is Postgres' own limit on a table or column name.
	auditMaxIdentifierLen = 63
)

var auditCursorUUID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// AuditLogAdminService lets a CSM admin, through the CSM portal, read the audit log
// and choose which tables are audited. Every method is for the CSM portal backend
// only (see requireCSMPortalBackendCaller): whether the person is an admin is decided
// once, by its own admin check on these routes.
type AuditLogAdminService interface {
	// Search returns one page of the log, newest first.
	Search(ctx context.Context, req domain.AuditLogSearchRequest) (domain.AuditLogSearchResponse, error)
	// ListTables returns every table of the audit schema with its audit state.
	ListTables(ctx context.Context) (domain.AuditTablesResponse, error)
	// ListColumns returns one table's columns; a table that does not exist is a 404.
	ListColumns(ctx context.Context, table string) (domain.AuditTableColumnsResponse, error)
	// CreateChangeRequest asks for a change to what is audited: start, edit, stop or
	// turn a stopped table back on. Nothing changes until another admin approves it.
	CreateChangeRequest(ctx context.Context, req domain.CreateAuditChangeRequest) (domain.AuditChangeRequest, error)
	// ListChangeRequests returns the requests newest first; status "" or "ALL" is every state.
	ListChangeRequests(ctx context.Context, status string) (domain.AuditChangeRequestsResponse, error)
	// ApproveChangeRequest makes the change a pending request asks for. Not the person
	// who asked.
	ApproveChangeRequest(ctx context.Context, id, note string) (domain.AuditChangeRequest, error)
	// RejectChangeRequest turns a pending request down, with a note. Not the person who asked.
	RejectChangeRequest(ctx context.Context, id, note string) (domain.AuditChangeRequest, error)
	// CancelChangeRequest withdraws a pending request. Only the person who asked.
	CancelChangeRequest(ctx context.Context, id, note string) (domain.AuditChangeRequest, error)
}

// auditUserChecker is the one question the service asks about the caller's own user row.
type auditUserChecker interface {
	// IsDeactivated is whether a user with this email exists and has been deactivated.
	IsDeactivated(ctx context.Context, userEmail string) (bool, error)
}

type auditLogAdminService struct {
	repo                     repository.AuditLogAdminRepository
	users                    auditUserChecker
	access                   AccessService
	csmPortalBackendClientID string
	now                      func() time.Time
}

// NewAuditLogAdminService constructs the service. csmPortalBackendClientID is
// CSM_PORTAL_BACKEND_CLIENT_ID, the client that carries an admin's call.
func NewAuditLogAdminService(repo repository.AuditLogAdminRepository, users auditUserChecker, access AccessService, csmPortalBackendClientID string) AuditLogAdminService {
	return &auditLogAdminService{repo: repo, users: users, access: access, csmPortalBackendClientID: csmPortalBackendClientID, now: time.Now}
}

// requireCSMPortalBackendCaller admits only the CSM portal backend acting for a signed-in
// internal person. Whether they are an admin is that backend's check, not a second role
// list here. It returns the person's email.
func (s *auditLogAdminService) requireCSMPortalBackendCaller(ctx context.Context) (string, error) {
	if err := RequireInternalCaller(ctx, s.access, "the audit log is only available to internal staff"); err != nil {
		return "", err
	}
	id := auth.IdentityFromContext(ctx)
	if id.UserEmail == "" {
		return "", &apierror.ForbiddenError{Msg: "the audit log needs a user token, not a service credential"}
	}
	if s.csmPortalBackendClientID == "" || id.ClientID != s.csmPortalBackendClientID {
		return "", &apierror.ForbiddenError{Msg: "the audit log can only be used through the CSM Portal"}
	}
	gone, err := s.users.IsDeactivated(ctx, id.UserEmail)
	if err != nil {
		return "", err
	}
	if gone {
		return "", &apierror.ForbiddenError{Msg: "only a CSM admin can use the audit log"}
	}
	return id.UserEmail, nil
}

// Search implements AuditLogAdminService.
func (s *auditLogAdminService) Search(ctx context.Context, req domain.AuditLogSearchRequest) (domain.AuditLogSearchResponse, error) {
	if _, err := s.requireCSMPortalBackendCaller(ctx); err != nil {
		return domain.AuditLogSearchResponse{}, err
	}
	f := req.Filters
	for name, v := range map[string]string{"tableName": f.TableName, "recordId": f.RecordID, "fieldName": f.FieldName, "createdBy": f.CreatedBy} {
		if len(v) > auditMaxFieldLen {
			return domain.AuditLogSearchResponse{}, &apierror.ValidationError{Msg: "filters." + name + " is too long"}
		}
	}
	action := strings.ToUpper(strings.TrimSpace(f.Action))
	if action != "" && action != "UPDATE" && action != "DELETE" {
		return domain.AuditLogSearchResponse{}, apierror.InvalidValue("filters.action", f.Action, "action", []string{"UPDATE", "DELETE"})
	}

	to := s.now().UTC()
	if f.To != nil {
		to = f.To.UTC()
	}
	from := to.Add(-auditDefaultWindow)
	if f.From != nil {
		from = f.From.UTC()
	}
	if !from.Before(to) {
		return domain.AuditLogSearchResponse{}, &apierror.ValidationError{Msg: "filters.from must be before filters.to"}
	}
	if to.Sub(from) > domain.AuditLogMaxWindowDays*24*time.Hour {
		return domain.AuditLogSearchResponse{}, &apierror.ValidationError{Msg: "the period searched may not be longer than 366 days"}
	}

	limit := req.Pagination.Limit
	if limit == 0 {
		limit = auditSearchDefaultLimit
	}
	if limit < 0 || limit > auditSearchMaxLimit {
		return domain.AuditLogSearchResponse{}, &apierror.ValidationError{Msg: "pagination.limit must be between 1 and 200"}
	}
	afterOn, afterID, err := decodeAuditCursor(req.Pagination.Cursor)
	if err != nil {
		return domain.AuditLogSearchResponse{}, err
	}

	// One more than a page, to know whether there is a next one.
	entries, err := s.repo.Search(ctx, repository.AuditLogSearchParams{
		TableName: strings.TrimSpace(f.TableName), RecordID: strings.TrimSpace(f.RecordID), FieldName: strings.TrimSpace(f.FieldName),
		Action: action, CreatedBy: strings.TrimSpace(f.CreatedBy), From: from, To: to,
		AfterCreatedOn: afterOn, AfterID: afterID, Limit: limit + 1,
	})
	if err != nil {
		return domain.AuditLogSearchResponse{}, err
	}
	resp := domain.AuditLogSearchResponse{Entries: entries, From: from, To: to}
	if len(entries) > limit {
		resp.Entries = entries[:limit]
		last := resp.Entries[limit-1]
		resp.NextCursor = encodeAuditCursor(last.CreatedOn, last.ID)
	}
	return resp, nil
}

// The cursor is the last row of the page: its time and id, which order the log. It is
// opaque to callers.
func encodeAuditCursor(createdOn time.Time, id string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(createdOn.UTC().Format(time.RFC3339Nano) + "|" + id))
}

func decodeAuditCursor(cursor string) (*time.Time, string, error) {
	if cursor == "" {
		return nil, "", nil
	}
	bad := &apierror.ValidationError{Msg: "pagination.cursor is not valid"}
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return nil, "", bad
	}
	at, id, ok := strings.Cut(string(raw), "|")
	if !ok || !auditCursorUUID.MatchString(id) {
		return nil, "", bad
	}
	t, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return nil, "", bad
	}
	return &t, id, nil
}

// ListTables implements AuditLogAdminService.
func (s *auditLogAdminService) ListTables(ctx context.Context) (domain.AuditTablesResponse, error) {
	if _, err := s.requireCSMPortalBackendCaller(ctx); err != nil {
		return domain.AuditTablesResponse{}, err
	}
	tables, err := s.repo.ListTables(ctx)
	if err != nil {
		return domain.AuditTablesResponse{}, err
	}
	return domain.AuditTablesResponse{Tables: tables}, nil
}

// findTable returns the table's overview row, or a 404.
func (s *auditLogAdminService) findTable(ctx context.Context, table string) (domain.AuditTable, error) {
	if table == "" || len(table) > auditMaxIdentifierLen {
		return domain.AuditTable{}, &apierror.NotFoundError{Msg: "table not found"}
	}
	tables, err := s.repo.ListTables(ctx)
	if err != nil {
		return domain.AuditTable{}, err
	}
	for _, t := range tables {
		if t.TableName == table {
			return t, nil
		}
	}
	return domain.AuditTable{}, &apierror.NotFoundError{Msg: "table not found"}
}

// ListColumns implements AuditLogAdminService.
func (s *auditLogAdminService) ListColumns(ctx context.Context, table string) (domain.AuditTableColumnsResponse, error) {
	if _, err := s.requireCSMPortalBackendCaller(ctx); err != nil {
		return domain.AuditTableColumnsResponse{}, err
	}
	if _, err := s.findTable(ctx, table); err != nil {
		return domain.AuditTableColumnsResponse{}, err
	}
	columns, err := s.repo.ListColumns(ctx, table)
	if err != nil {
		return domain.AuditTableColumnsResponse{}, err
	}
	return domain.AuditTableColumnsResponse{Columns: columns}, nil
}

const auditRequestExpiryDays = 7

func auditChangeError(err error) error {
	if repository.IsAuditLockTimeout(err) {
		return &apierror.ServiceUnavailableError{Msg: "the table is busy; try again in a moment"}
	}
	if repository.IsABTWebhookAuditGuard(err) {
		return &apierror.ConflictError{Msg: abtWebhookAuditMsg}
	}
	return err
}

// abtWebhookAuditTable holds Google Chat webhook URLs (credentials). The database
// (0394) refuses any audit settings for it that do not leave webhook_url out;
// checkABTWebhookAudit refuses them before a request is filed or approved.
const (
	abtWebhookAuditTable  = "abt_alert_rule_webhook"
	abtWebhookAuditColumn = "webhook_url"
	abtWebhookAuditMsg    = "webhook_url must stay excluded from auditing for abt_alert_rule_webhook"
)

func checkABTWebhookAudit(table string, keys, excluded, masked []string) error {
	if table != abtWebhookAuditTable {
		return nil
	}
	if !slices.Contains(excluded, abtWebhookAuditColumn) || slices.Contains(keys, abtWebhookAuditColumn) ||
		slices.Contains(masked, abtWebhookAuditColumn) {
		return &apierror.ValidationError{Msg: abtWebhookAuditMsg}
	}
	return nil
}

// checkAuditColumns validates the three lists against the table's real columns and
// returns them without repeats. register_audit checks the same things, but its
// messages name database objects and are not for callers.
func checkAuditColumns(columns []domain.AuditTableColumn, req domain.RegisterAuditTableRequest) (keys, excluded, masked []string, err error) {
	byName := make(map[string]domain.AuditTableColumn, len(columns))
	for _, c := range columns {
		byName[c.ColumnName] = c
	}
	clean := func(field string, in []string) ([]string, error) {
		if len(in) > auditMaxColumns {
			return nil, &apierror.ValidationError{Msg: field + " has too many columns"}
		}
		seen := map[string]bool{}
		out := []string{}
		for _, name := range in {
			name = strings.TrimSpace(name)
			if _, ok := byName[name]; !ok {
				return nil, &apierror.ValidationError{Msg: field + ": the table has no column " + quoteForMessage(name)}
			}
			if !seen[name] {
				seen[name] = true
				out = append(out, name)
			}
		}
		return out, nil
	}
	if keys, err = clean("keyColumns", req.KeyColumns); err != nil {
		return nil, nil, nil, err
	}
	if excluded, err = clean("excludedColumns", req.ExcludedColumns); err != nil {
		return nil, nil, nil, err
	}
	if masked, err = clean("maskedColumns", req.MaskedColumns); err != nil {
		return nil, nil, nil, err
	}

	// A binary column is never logged, so there is no value to hide. register_audit also
	// stores it as left out, which would make masking it a column that is both, and a
	// stopped table with such settings could not be turned back on.
	for _, c := range masked {
		if byName[c].IsBinary {
			return nil, nil, nil, &apierror.ValidationError{Msg: "a binary column is never logged, so it cannot be masked: " + quoteForMessage(c)}
		}
	}

	// A column is left out or has its value hidden, not both: the screen cannot make that
	// choice and a request that does is ambiguous about what is recorded.
	leftOut := make(map[string]bool, len(excluded))
	for _, c := range excluded {
		leftOut[c] = true
	}
	for _, c := range masked {
		if leftOut[c] {
			return nil, nil, nil, &apierror.ValidationError{Msg: "a column cannot be both left out and masked: " + quoteForMessage(c)}
		}
	}

	effectiveKeys := keys
	if len(effectiveKeys) == 0 {
		for _, c := range columns {
			if c.IsKey {
				effectiveKeys = append(effectiveKeys, c.ColumnName)
			}
		}
	}
	if len(effectiveKeys) == 0 {
		return nil, nil, nil, &apierror.ValidationError{Msg: "the table has no primary key; choose keyColumns that identify a row"}
	}
	hidden := map[string]bool{}
	for _, c := range append(append([]string{}, excluded...), masked...) {
		hidden[c] = true
	}
	for _, k := range effectiveKeys {
		if byName[k].IsBinary {
			return nil, nil, nil, &apierror.ValidationError{Msg: "a binary column cannot identify a row: " + quoteForMessage(k)}
		}
		if hidden[k] {
			return nil, nil, nil, &apierror.ValidationError{Msg: "a column that identifies a row cannot be excluded or masked: " + quoteForMessage(k)}
		}
	}
	return keys, excluded, masked, nil
}

// quoteForMessage bounds and quotes a caller-supplied name before it goes back in a message.
func quoteForMessage(s string) string {
	if len(s) > 64 {
		s = s[:64] + "..."
	}
	return `"` + strings.ReplaceAll(s, `"`, `'`) + `"`
}

// limitedText trims a note or reason and refuses one that is too long, counting
// characters, not bytes: the screen counts what a person typed.
func limitedText(field, value string) (string, error) {
	value = strings.TrimSpace(value)
	if utf8.RuneCountInString(value) > auditMaxReasonLen {
		return "", &apierror.ValidationError{Msg: field + " is too long"}
	}
	return value, nil
}

// changeRefused is the error for a change that does not fit the table. When the request
// is only now being approved (stale), the table changed since it was made: a 409, not
// the caller's mistake.
func changeRefused(stale bool, err error) error {
	if stale {
		return &apierror.ConflictError{Msg: "the table has changed since the request was made: " + err.Error()}
	}
	return err
}

// planChange checks that the change a request asks for still fits the table as it is now,
// and returns what to apply. START needs an unregistered table, EDIT and STOP an audited
// one, RESUME a stopped one.
func (s *auditLogAdminService) planChange(ctx context.Context, action, table string, req domain.RegisterAuditTableRequest, reason string, stale bool) (*repository.AuditApply, error) {
	current, err := s.findTable(ctx, table)
	if err != nil {
		var missing *apierror.NotFoundError
		if stale && errors.As(err, &missing) {
			// The request exists; it is the table that is gone since it was made.
			return nil, changeRefused(true, err)
		}
		return nil, err
	}
	refuse := func(msg string) error {
		return changeRefused(stale, &apierror.ValidationError{Msg: msg})
	}
	want := map[string]string{
		domain.AuditActionStart:  domain.AuditStatusUnregistered,
		domain.AuditActionEdit:   domain.AuditStatusAudited,
		domain.AuditActionStop:   domain.AuditStatusAudited,
		domain.AuditActionResume: domain.AuditStatusNotAudited,
	}[action]
	if current.Status != want {
		switch current.Status {
		case domain.AuditStatusAudited:
			return nil, refuse("the table is already audited")
		case domain.AuditStatusNotAudited:
			return nil, refuse("auditing of the table is stopped; ask to turn it back on")
		default:
			return nil, refuse("the table is not audited")
		}
	}

	switch action {
	case domain.AuditActionStop:
		return &repository.AuditApply{Table: table, Disable: true, DisableReason: reason}, nil
	case domain.AuditActionResume:
		// Check the stored settings too: a column dropped since would fail inside the database.
		req = domain.RegisterAuditTableRequest{KeyColumns: current.KeyColumns, ExcludedColumns: current.ExcludedColumns, MaskedColumns: current.MaskedColumns}
	}
	columns, err := s.repo.ListColumns(ctx, table)
	if err != nil {
		return nil, err
	}
	keys, excluded, masked, err := checkAuditColumns(columns, req)
	if err != nil {
		return nil, changeRefused(stale, err)
	}
	if err := checkABTWebhookAudit(table, keys, excluded, masked); err != nil {
		return nil, changeRefused(stale, err)
	}
	return &repository.AuditApply{Table: table, Keys: keys, Excluded: excluded, Masked: masked}, nil
}

// CreateChangeRequest implements AuditLogAdminService.
func (s *auditLogAdminService) CreateChangeRequest(ctx context.Context, req domain.CreateAuditChangeRequest) (domain.AuditChangeRequest, error) {
	actor, err := s.requireCSMPortalBackendCaller(ctx)
	if err != nil {
		return domain.AuditChangeRequest{}, err
	}
	action := strings.ToUpper(strings.TrimSpace(req.Action))
	switch action {
	case domain.AuditActionStart, domain.AuditActionEdit, domain.AuditActionStop, domain.AuditActionResume:
	default:
		return domain.AuditChangeRequest{}, apierror.InvalidValue("action", req.Action, "action",
			[]string{domain.AuditActionStart, domain.AuditActionEdit, domain.AuditActionStop, domain.AuditActionResume})
	}
	table := strings.TrimSpace(req.TableName)
	reason, err := limitedText("reason", req.Reason)
	if err != nil {
		return domain.AuditChangeRequest{}, err
	}
	if action == domain.AuditActionStop && reason == "" {
		return domain.AuditChangeRequest{}, &apierror.ValidationError{Msg: "a reason is required to stop auditing a table"}
	}
	plan, err := s.planChange(ctx, action, table, domain.RegisterAuditTableRequest{
		KeyColumns: req.KeyColumns, ExcludedColumns: req.ExcludedColumns, MaskedColumns: req.MaskedColumns,
	}, reason, false)
	if err != nil {
		return domain.AuditChangeRequest{}, err
	}
	created, err := s.repo.CreateChangeRequest(ctx, actor, repository.AuditChangeRequestParams{
		Table: table, Action: action, Reason: reason,
		Keys: plan.Keys, Excluded: plan.Excluded, Masked: plan.Masked, ExpiryDays: auditRequestExpiryDays,
	})
	if errors.Is(err, repository.ErrAuditRequestPending) {
		return domain.AuditChangeRequest{}, &apierror.ConflictError{Msg: "the table already has a request waiting for approval"}
	}
	if err != nil {
		return domain.AuditChangeRequest{}, err
	}
	slog.InfoContext(ctx, "audit log: change requested", "table", table, "action", action, "request", created.ID)
	return created, nil
}

// ListChangeRequests implements AuditLogAdminService.
func (s *auditLogAdminService) ListChangeRequests(ctx context.Context, status string) (domain.AuditChangeRequestsResponse, error) {
	actor, err := s.requireCSMPortalBackendCaller(ctx)
	if err != nil {
		return domain.AuditChangeRequestsResponse{}, err
	}
	status = strings.ToUpper(strings.TrimSpace(status))
	switch status {
	case "ALL":
		status = ""
	case "", domain.AuditRequestPending, domain.AuditRequestApproved, domain.AuditRequestRejected,
		domain.AuditRequestCancelled, domain.AuditRequestExpired:
	default:
		return domain.AuditChangeRequestsResponse{}, apierror.InvalidValue("status", status, "status", []string{
			"ALL", domain.AuditRequestPending, domain.AuditRequestApproved, domain.AuditRequestRejected,
			domain.AuditRequestCancelled, domain.AuditRequestExpired})
	}
	// One more than a page, to know whether older ones were left out.
	requests, err := s.repo.ListChangeRequests(ctx, actor, status, domain.AuditRequestsPageSize+1)
	if err != nil {
		return domain.AuditChangeRequestsResponse{}, err
	}
	if len(requests) > domain.AuditRequestsPageSize {
		return domain.AuditChangeRequestsResponse{Requests: requests[:domain.AuditRequestsPageSize], Truncated: true}, nil
	}
	return domain.AuditChangeRequestsResponse{Requests: requests}, nil
}

// ApproveChangeRequest implements AuditLogAdminService.
func (s *auditLogAdminService) ApproveChangeRequest(ctx context.Context, id, note string) (domain.AuditChangeRequest, error) {
	return s.decide(ctx, id, note, domain.AuditRequestApproved)
}

// RejectChangeRequest implements AuditLogAdminService.
func (s *auditLogAdminService) RejectChangeRequest(ctx context.Context, id, note string) (domain.AuditChangeRequest, error) {
	return s.decide(ctx, id, note, domain.AuditRequestRejected)
}

// CancelChangeRequest implements AuditLogAdminService.
func (s *auditLogAdminService) CancelChangeRequest(ctx context.Context, id, note string) (domain.AuditChangeRequest, error) {
	return s.decide(ctx, id, note, domain.AuditRequestCancelled)
}

// decide closes a request. The rules run under the request's lock, so two admins cannot
// both win, and an approval changes the table in the same transaction.
func (s *auditLogAdminService) decide(ctx context.Context, id, note, outcome string) (domain.AuditChangeRequest, error) {
	actor, err := s.requireCSMPortalBackendCaller(ctx)
	if err != nil {
		return domain.AuditChangeRequest{}, err
	}
	id = strings.ToLower(strings.TrimSpace(id))
	if !auditCursorUUID.MatchString(id) {
		return domain.AuditChangeRequest{}, &apierror.NotFoundError{Msg: "change request not found"}
	}
	if note, err = limitedText("note", note); err != nil {
		return domain.AuditChangeRequest{}, err
	}
	if outcome == domain.AuditRequestRejected && note == "" {
		return domain.AuditChangeRequest{}, &apierror.ValidationError{Msg: "a note is required to reject a request"}
	}

	decided, err := s.repo.DecideChangeRequest(ctx, actor, id, outcome, note, func(req domain.AuditChangeRequest) (*repository.AuditApply, error) {
		if req.Status != domain.AuditRequestPending {
			return nil, &apierror.ConflictError{Msg: "this request is already " + strings.ToLower(req.Status)}
		}
		asker := strings.EqualFold(req.RequestedBy, actor)
		switch outcome {
		case domain.AuditRequestCancelled:
			if !asker {
				return nil, &apierror.ForbiddenError{Msg: "only the person who asked can cancel a request"}
			}
			return nil, nil
		case domain.AuditRequestRejected:
			if asker {
				return nil, &apierror.ForbiddenError{Msg: "cancel your own request instead of rejecting it"}
			}
			return nil, nil
		}
		if asker {
			return nil, &apierror.ForbiddenError{Msg: "another admin has to approve your request"}
		}
		reason := ""
		if req.Reason != nil {
			reason = *req.Reason
		}
		return s.planChange(ctx, req.Action, req.TableName, domain.RegisterAuditTableRequest{
			KeyColumns: req.KeyColumns, ExcludedColumns: req.ExcludedColumns, MaskedColumns: req.MaskedColumns,
		}, reason, true)
	})
	if errors.Is(err, repository.ErrAuditRequestNotFound) {
		return domain.AuditChangeRequest{}, &apierror.NotFoundError{Msg: "change request not found"}
	}
	if err != nil {
		return domain.AuditChangeRequest{}, auditChangeError(err)
	}
	slog.InfoContext(ctx, "audit log: change request decided", "request", id, "table", decided.TableName, "action", decided.Action, "outcome", outcome)
	return decided, nil
}
