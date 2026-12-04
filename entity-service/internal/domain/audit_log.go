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
package domain

import (
	"encoding/json"
	"time"
)

// AuditTriggerProblem is one mismatch between audit_config and the audit
// triggers that exist on the tables.
type AuditTriggerProblem struct {
	Schema  string `json:"schema"`
	Table   string `json:"table"`
	Problem string `json:"problem"`
}

// AuditLogMaintenanceResponse is what one run of the audit log upkeep found.
// A run that finds nothing wrong has no health problems, no repaired triggers,
// no unresolved triggers and no step errors.
type AuditLogMaintenanceResponse struct {
	// PartitionsCreated is how many monthly partitions this run created.
	PartitionsCreated int `json:"partitionsCreated"`
	// PartitionsDeleted are the monthly partitions this run dropped because they
	// ended at least the retention period ago.
	PartitionsDeleted []string `json:"partitionsDeleted"`
	// DefaultRowsDeleted is how many rows older than the retention period this
	// run deleted from the catch-all partition.
	DefaultRowsDeleted int64 `json:"defaultRowsDeleted"`
	// HealthProblems are rows in the catch-all partition, or too few future months.
	HealthProblems []string `json:"healthProblems"`
	// RepairedTriggers were missing or disabled and have been put back. The
	// history had a gap while they were off.
	RepairedTriggers []AuditTriggerProblem `json:"repairedTriggers"`
	// UnresolvedTriggers are still wrong after the repair and need a person.
	UnresolvedTriggers []AuditTriggerProblem `json:"unresolvedTriggers"`
	// StepErrors names each step that could not run at all, in words that carry
	// no database detail. The full error is in the service log.
	StepErrors []string `json:"stepErrors"`
}

// Audit log administration: what the CSM portal's admin screen reads and changes.

// AuditLogEntry is one row of the audit log: one changed field of one record, or,
// for a delete, the whole old row under the field name "__row__".
type AuditLogEntry struct {
	ID            string          `json:"id"`
	CreatedOn     time.Time       `json:"createdOn"`
	SchemaName    string          `json:"schemaName"`
	TableName     string          `json:"tableName"`
	RecordID      string          `json:"recordId"`
	FieldName     string          `json:"fieldName"`
	Action        string          `json:"action"`
	OldValue      json.RawMessage `json:"oldValue"`
	NewValue      json.RawMessage `json:"newValue"`
	CreatedBy     string          `json:"createdBy"`
	TransactionID int64           `json:"transactionId"`
	RequestID     *string         `json:"requestId"`
}

// AuditLogFilters narrows a search. Every field is optional and matches exactly.
// A window longer than AuditLogMaxWindowDays is refused; with no From the window
// is the 30 days before To, and with no To it ends now.
type AuditLogFilters struct {
	TableName string     `json:"tableName,omitempty"`
	RecordID  string     `json:"recordId,omitempty"`
	FieldName string     `json:"fieldName,omitempty"`
	Action    string     `json:"action,omitempty"`
	CreatedBy string     `json:"createdBy,omitempty"`
	From      *time.Time `json:"from,omitempty"`
	To        *time.Time `json:"to,omitempty"`
}

// AuditLogPagination pages by cursor: the Cursor of the previous page's response,
// empty for the first page.
type AuditLogPagination struct {
	Limit  int    `json:"limit"`
	Cursor string `json:"cursor,omitempty"`
}

// AuditLogSearchRequest is the body of POST /audit-log/search.
type AuditLogSearchRequest struct {
	Filters    AuditLogFilters    `json:"filters"`
	Pagination AuditLogPagination `json:"pagination"`
}

// AuditLogSearchResponse is one page, newest first. NextCursor is empty on the
// last page. From and To are the window that was searched.
type AuditLogSearchResponse struct {
	Entries    []AuditLogEntry `json:"entries"`
	NextCursor string          `json:"nextCursor"`
	From       time.Time       `json:"from"`
	To         time.Time       `json:"to"`
}

// Audit states of a table.
const (
	AuditStatusAudited      = "AUDITED"
	AuditStatusNotAudited   = "NOT_AUDITED"
	AuditStatusUnregistered = "UNREGISTERED"
)

// AuditTable is one table of the schema and whether its changes are logged.
type AuditTable struct {
	SchemaName      string     `json:"schemaName"`
	TableName       string     `json:"tableName"`
	Status          string     `json:"status"`
	KeyColumns      []string   `json:"keyColumns"`
	ExcludedColumns []string   `json:"excludedColumns"`
	MaskedColumns   []string   `json:"maskedColumns"`
	Reason          *string    `json:"reason"`
	RegisteredOn    *time.Time `json:"registeredOn"`
	// TriggerPresent is false for an AUDITED table whose trigger is missing or
	// disabled; the weekly upkeep puts it back.
	TriggerPresent bool `json:"triggerPresent"`
}

// AuditTablesResponse is the body of GET /audit-log/tables.
type AuditTablesResponse struct {
	Tables []AuditTable `json:"tables"`
}

// AuditTableColumn is one column of a table, for choosing what to leave out or hide.
type AuditTableColumn struct {
	ColumnName string `json:"columnName"`
	DataType   string `json:"dataType"`
	IsKey      bool   `json:"isKey"`
	// IsBinary columns are never logged, whatever is chosen.
	IsBinary bool `json:"isBinary"`
}

// AuditTableColumnsResponse is the body of GET /audit-log/tables/{table}/columns.
type AuditTableColumnsResponse struct {
	Columns []AuditTableColumn `json:"columns"`
}

// RegisterAuditTableRequest is the body of PUT /audit-log/tables/{table}: start
// auditing the table, or change what is logged. KeyColumns is optional (default:
// the primary key). Excluded columns are never logged; masked columns are logged as
// changed with their value hidden.
type RegisterAuditTableRequest struct {
	KeyColumns      []string `json:"keyColumns"`
	ExcludedColumns []string `json:"excludedColumns"`
	MaskedColumns   []string `json:"maskedColumns"`
}

// What an admin can ask for. The table's current state decides which one fits:
// START an unregistered table, EDIT or STOP an audited one, RESUME a stopped one.
const (
	AuditActionStart  = "START"
	AuditActionEdit   = "EDIT"
	AuditActionStop   = "STOP"
	AuditActionResume = "RESUME"
)

// States of a change request.
const (
	AuditRequestPending   = "PENDING"
	AuditRequestApproved  = "APPROVED"
	AuditRequestRejected  = "REJECTED"
	AuditRequestCancelled = "CANCELLED"
	AuditRequestExpired   = "EXPIRED"
)

// CreateAuditChangeRequest is the body of POST /audit-log/requests. For START and
// EDIT the three column lists say what is logged (KeyColumns is optional; default:
// the primary key); STOP needs a Reason; RESUME takes nothing, the table comes back
// with the settings it had when it is approved.
type CreateAuditChangeRequest struct {
	TableName       string   `json:"tableName"`
	Action          string   `json:"action"`
	KeyColumns      []string `json:"keyColumns"`
	ExcludedColumns []string `json:"excludedColumns"`
	MaskedColumns   []string `json:"maskedColumns"`
	Reason          string   `json:"reason"`
}

// DecideAuditChangeRequest is the optional body of an approve, reject or cancel.
type DecideAuditChangeRequest struct {
	Note string `json:"note"`
}

// AuditChangeRequest is one request to change what is audited, and what became of it.
type AuditChangeRequest struct {
	ID              string     `json:"id"`
	TableName       string     `json:"tableName"`
	Action          string     `json:"action"`
	KeyColumns      []string   `json:"keyColumns"`
	ExcludedColumns []string   `json:"excludedColumns"`
	MaskedColumns   []string   `json:"maskedColumns"`
	Reason          *string    `json:"reason"`
	RequestedBy     string     `json:"requestedBy"`
	RequestedOn     time.Time  `json:"requestedOn"`
	ExpiresOn       time.Time  `json:"expiresOn"`
	Status          string     `json:"status"`
	DecidedBy       *string    `json:"decidedBy"`
	DecidedOn       *time.Time `json:"decidedOn"`
	DecisionNote    *string    `json:"decisionNote"`
}

// AuditChangeRequestsResponse is the body of GET /audit-log/requests, newest first, at
// most AuditRequestsPageSize of them. Truncated says there were more, older ones: choose
// a status to narrow the list.
type AuditChangeRequestsResponse struct {
	Requests  []AuditChangeRequest `json:"requests"`
	Truncated bool                 `json:"truncated"`
}

// AuditRequestsPageSize is how many requests one list returns.
const AuditRequestsPageSize = 200

// AuditLogMaxWindowDays is the longest period one search may cover.
const AuditLogMaxWindowDays = 366
