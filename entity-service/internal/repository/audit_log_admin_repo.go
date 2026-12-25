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
package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// registerLockTimeout is how long turning auditing on or off waits for the table's
// lock. CREATE TRIGGER and DROP TRIGGER lock the table against writes, so waiting
// longer would queue every writer behind one long-running statement.
const registerLockTimeout = "2s"

// AuditLogAdminRepository reads the audit log and changes what is audited, for the
// CSM portal's admin screen. It calls audit_log_search, audit_table_overview and
// audit_table_columns (migration 0318), the audit_change_request_* functions (0320) and
// register_audit / unregister_audit (0295), all SECURITY DEFINER, so the application
// role needs EXECUTE on them and nothing on the audit tables themselves. Nothing here
// changes what is audited except an approved request.
type AuditLogAdminRepository interface {
	// Search returns up to limit entries newest first, after the cursor when one is
	// given, inside [from, to).
	Search(ctx context.Context, p AuditLogSearchParams) ([]domain.AuditLogEntry, error)
	// ListTables returns every table of the audit schema with its audit state.
	ListTables(ctx context.Context) ([]domain.AuditTable, error)
	// ListColumns returns the table's columns, none when the table does not exist.
	ListColumns(ctx context.Context, table string) ([]domain.AuditTableColumn, error)
	// CreateChangeRequest records a request to change what is audited, asked by actor.
	// ErrAuditRequestPending when the table already has one open.
	CreateChangeRequest(ctx context.Context, actor string, p AuditChangeRequestParams) (domain.AuditChangeRequest, error)
	// ListChangeRequests returns up to limit requests newest first; an empty status is every state.
	ListChangeRequests(ctx context.Context, actor, status string, limit int) ([]domain.AuditChangeRequest, error)
	// DecideChangeRequest closes one request as status (APPROVED, REJECTED or
	// CANCELLED), in one transaction with the row locked. decide sees the request as it
	// is under the lock and returns what to apply (nil for a rejection or cancellation),
	// or an error that leaves everything as it was. The change itself and the new state
	// of the request commit together.
	DecideChangeRequest(ctx context.Context, actor, id, status, note string, decide AuditRequestDecision) (domain.AuditChangeRequest, error)
}

// AuditChangeRequestParams is a new request, already checked by the service.
type AuditChangeRequestParams struct {
	Table, Action, Reason  string
	Keys, Excluded, Masked []string
	ExpiryDays             int
}

// AuditApply is a change to make when a request is approved: start or change auditing
// of Table with the three lists (nil Keys is the primary key), or stop it with a reason.
type AuditApply struct {
	Table                  string
	Keys, Excluded, Masked []string
	Disable                bool
	DisableReason          string
}

// AuditRequestDecision is called under the request's lock. See DecideChangeRequest.
type AuditRequestDecision func(request domain.AuditChangeRequest) (*AuditApply, error)

// ErrAuditRequestPending: the table already has an open request.
var ErrAuditRequestPending = errors.New("audit log: the table already has an open change request")

// ErrAuditRequestNotFound: there is no such request.
var ErrAuditRequestNotFound = errors.New("audit log: change request not found")

// AuditLogSearchParams is what Search passes to the database. Empty strings and nil
// times mean "no filter".
type AuditLogSearchParams struct {
	TableName, RecordID, FieldName, Action, CreatedBy string
	From, To                                          time.Time
	AfterCreatedOn                                    *time.Time
	AfterID                                           string
	Limit                                             int
}

type auditLogAdminRepository struct {
	db *Scoped
}

// NewAuditLogAdminRepository constructs the repository over the scoped pool.
func NewAuditLogAdminRepository(db *Scoped) AuditLogAdminRepository {
	return &auditLogAdminRepository{db: db}
}

// auditFilter turns an empty filter into SQL NULL.
func auditFilter(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// Search implements AuditLogAdminRepository.
func (r *auditLogAdminRepository) Search(ctx context.Context, p AuditLogSearchParams) ([]domain.AuditLogEntry, error) {
	var afterID any
	if p.AfterID != "" {
		afterID = p.AfterID
	}
	rows, err := r.db.Query(WithSystemIdentity(ctx), `
		SELECT id::text, created_on, schema_name, table_name, record_id, field_name, action,
		       old_value, new_value, created_by, transaction_id, request_id
		  FROM audit_log_search($1, $2, $3, $4, $5, $6, $7, $8, $9::uuid, $10)`,
		auditFilter(p.TableName), auditFilter(p.RecordID), auditFilter(p.FieldName), auditFilter(p.Action), auditFilter(p.CreatedBy),
		p.From, p.To, p.AfterCreatedOn, afterID, p.Limit)
	if err != nil {
		return nil, fmt.Errorf("audit log: search: %w", err)
	}
	defer rows.Close()

	entries := []domain.AuditLogEntry{}
	for rows.Next() {
		var e domain.AuditLogEntry
		var oldValue, newValue []byte
		if err := rows.Scan(&e.ID, &e.CreatedOn, &e.SchemaName, &e.TableName, &e.RecordID, &e.FieldName, &e.Action,
			&oldValue, &newValue, &e.CreatedBy, &e.TransactionID, &e.RequestID); err != nil {
			return nil, fmt.Errorf("audit log: scan entry: %w", err)
		}
		// A SQL NULL stays a JSON null on the wire.
		e.OldValue, e.NewValue = jsonOrNull(oldValue), jsonOrNull(newValue)
		entries = append(entries, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("audit log: read entries: %w", err)
	}
	return entries, nil
}

func jsonOrNull(b []byte) []byte {
	if b == nil {
		return []byte("null")
	}
	return b
}

// ListTables implements AuditLogAdminRepository.
func (r *auditLogAdminRepository) ListTables(ctx context.Context) ([]domain.AuditTable, error) {
	rows, err := r.db.Query(WithSystemIdentity(ctx), `
		SELECT schema_name, table_name, status, key_columns, excluded_columns, masked_columns,
		       reason, registered_on, trigger_present
		  FROM audit_table_overview()`)
	if err != nil {
		return nil, fmt.Errorf("audit log: list tables: %w", err)
	}
	defer rows.Close()

	tables := []domain.AuditTable{}
	for rows.Next() {
		var t domain.AuditTable
		if err := rows.Scan(&t.SchemaName, &t.TableName, &t.Status, &t.KeyColumns, &t.ExcludedColumns, &t.MaskedColumns,
			&t.Reason, &t.RegisteredOn, &t.TriggerPresent); err != nil {
			return nil, fmt.Errorf("audit log: scan table: %w", err)
		}
		tables = append(tables, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("audit log: read tables: %w", err)
	}
	return tables, nil
}

// ListColumns implements AuditLogAdminRepository.
func (r *auditLogAdminRepository) ListColumns(ctx context.Context, table string) ([]domain.AuditTableColumn, error) {
	rows, err := r.db.Query(WithSystemIdentity(ctx), `
		SELECT column_name, data_type, is_key, is_binary FROM audit_table_columns($1)`, table)
	if err != nil {
		return nil, fmt.Errorf("audit log: list columns: %w", err)
	}
	defer rows.Close()

	columns := []domain.AuditTableColumn{}
	for rows.Next() {
		var c domain.AuditTableColumn
		if err := rows.Scan(&c.ColumnName, &c.DataType, &c.IsKey, &c.IsBinary); err != nil {
			return nil, fmt.Errorf("audit log: scan column: %w", err)
		}
		columns = append(columns, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("audit log: read columns: %w", err)
	}
	return columns, nil
}

// actorContext runs the statements as the person who asked, so audit_config's own
// audit rows (and the trigger it creates) name them rather than the database role.
func actorContext(ctx context.Context, actor string) context.Context {
	return WithCallerIdentity(ctx, SearchScope{Unrestricted: true, AuditActor: actor})
}

const auditRequestColumns = `id::text, table_name, action, key_columns, excluded_columns, masked_columns, reason,
	requested_by, requested_on, expires_on, status, decided_by, decided_on, decision_note`

type rowScanner interface{ Scan(dest ...any) error }

func scanAuditRequest(row rowScanner) (domain.AuditChangeRequest, error) {
	var r domain.AuditChangeRequest
	err := row.Scan(&r.ID, &r.TableName, &r.Action, &r.KeyColumns, &r.ExcludedColumns, &r.MaskedColumns, &r.Reason,
		&r.RequestedBy, &r.RequestedOn, &r.ExpiresOn, &r.Status, &r.DecidedBy, &r.DecidedOn, &r.DecisionNote)
	return r, err
}

// CreateChangeRequest implements AuditLogAdminRepository.
func (r *auditLogAdminRepository) CreateChangeRequest(ctx context.Context, actor string, p AuditChangeRequestParams) (domain.AuditChangeRequest, error) {
	var created domain.AuditChangeRequest
	err := r.db.InTx(actorContext(ctx, actor), func(tx pgx.Tx) error {
		var id string
		if err := tx.QueryRow(ctx, `SELECT audit_change_request_submit($1, $2, $3::text[], $4::text[], $5::text[], $6, $7, $8)::text`,
			p.Table, p.Action, auditNonNil(p.Keys), auditNonNil(p.Excluded), auditNonNil(p.Masked), auditFilter(p.Reason), actor, p.ExpiryDays).Scan(&id); err != nil {
			return err
		}
		row, err := scanAuditRequest(tx.QueryRow(ctx, `SELECT `+auditRequestColumns+` FROM audit_change_request_lock($1::uuid)`, id))
		if err != nil {
			return err
		}
		created = row
		return nil
	})
	if err != nil {
		var pgErr interface{ SQLState() string }
		if errors.As(err, &pgErr) && pgErr.SQLState() == "23505" {
			return domain.AuditChangeRequest{}, ErrAuditRequestPending
		}
		return domain.AuditChangeRequest{}, fmt.Errorf("audit log: create request: %w", err)
	}
	return created, nil
}

// ListChangeRequests implements AuditLogAdminRepository.
func (r *auditLogAdminRepository) ListChangeRequests(ctx context.Context, actor, status string, limit int) ([]domain.AuditChangeRequest, error) {
	rows, err := r.db.Query(actorContext(ctx, actor), `SELECT `+auditRequestColumns+` FROM audit_change_request_list($1, $2)`, auditFilter(status), limit)
	if err != nil {
		return nil, fmt.Errorf("audit log: list requests: %w", err)
	}
	defer rows.Close()
	requests := []domain.AuditChangeRequest{}
	for rows.Next() {
		req, err := scanAuditRequest(rows)
		if err != nil {
			return nil, fmt.Errorf("audit log: scan request: %w", err)
		}
		requests = append(requests, req)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("audit log: read requests: %w", err)
	}
	return requests, nil
}

// DecideChangeRequest implements AuditLogAdminRepository.
func (r *auditLogAdminRepository) DecideChangeRequest(ctx context.Context, actor, id, status, note string, decide AuditRequestDecision) (domain.AuditChangeRequest, error) {
	var decided domain.AuditChangeRequest
	err := r.db.InTx(actorContext(ctx, actor), func(tx pgx.Tx) error {
		row, err := scanAuditRequest(tx.QueryRow(ctx, `SELECT `+auditRequestColumns+` FROM audit_change_request_lock($1::uuid)`, id))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrAuditRequestNotFound
		}
		if err != nil {
			return fmt.Errorf("audit log: read request: %w", err)
		}
		apply, err := decide(row)
		if err != nil {
			return err
		}
		if apply != nil {
			if err := setRegisterLockTimeout(ctx, tx); err != nil {
				return err
			}
			if apply.Disable {
				_, err = tx.Exec(ctx, `SELECT unregister_audit(current_schema(), $1, $2)`, apply.Table, apply.DisableReason)
			} else {
				// A nil key list is the table's primary key; the arrays are never NULL.
				_, err = tx.Exec(ctx, `SELECT register_audit(current_schema(), $1, $2::text[], $3::text[], $4::text[])`,
					apply.Table, auditKeysOrNil(apply.Keys), auditNonNil(apply.Excluded), auditNonNil(apply.Masked))
			}
			if err != nil {
				return fmt.Errorf("audit log: apply request to %s: %w", apply.Table, err)
			}
		}
		var closed bool
		if err := tx.QueryRow(ctx, `SELECT audit_change_request_decide($1::uuid, $2, $3, $4)`, id, status, actor, auditFilter(note)).Scan(&closed); err != nil {
			return fmt.Errorf("audit log: close request: %w", err)
		}
		if !closed {
			return ErrAuditRequestNotFound
		}
		row.Status, row.DecidedBy = status, &actor
		now := time.Now().UTC()
		row.DecidedOn = &now
		if note != "" {
			row.DecisionNote = &note
		}
		decided = row
		return nil
	})
	return decided, err
}

func setRegisterLockTimeout(ctx context.Context, tx pgx.Tx) error {
	if _, err := tx.Exec(ctx, `SELECT set_config('lock_timeout', $1, true)`, registerLockTimeout); err != nil {
		return fmt.Errorf("audit log: set lock timeout: %w", err)
	}
	return nil
}

func auditKeysOrNil(s []string) []string {
	if len(s) == 0 {
		return nil
	}
	return s
}

func auditNonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// IsAuditLockTimeout reports whether err is Postgres refusing because the table's
// lock was not free within registerLockTimeout.
func IsAuditLockTimeout(err error) bool {
	var pgErr interface{ SQLState() string }
	return errors.As(err, &pgErr) && pgErr.SQLState() == "55P03"
}

// IsABTWebhookAuditGuard reports whether err is the audit_config guard (0394)
// refusing abt_alert_rule_webhook settings that would let webhook_url reach the
// audit log.
func IsABTWebhookAuditGuard(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23514" && pgErr.ConstraintName == "abt_alert_rule_webhook_audit_guard"
}
