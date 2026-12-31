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
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

/** One row of the audit log (`POST /audit-log/search`): one changed field of one
 * record. A delete is logged in one of two shapes: one row whose `fieldName` is
 * `__row__` and whose `oldValue` is the whole old row, or (rows written before that
 * shape was introduced) one row per column with that column's `oldValue`. The screen
 * shows both. A masked column's value is the string `"[hidden]"`. */
export interface BeAuditLogEntry {
  id: string;
  createdOn: string;
  schemaName: string;
  tableName: string;
  recordId: string;
  fieldName: string;
  action: "UPDATE" | "DELETE";
  /** Any JSON value, or null when there was none. */
  oldValue: unknown;
  newValue: unknown;
  createdBy: string;
  /** Rows of one database transaction share it. */
  transactionId: number;
  requestId: string | null;
}

/** Filters of `POST /audit-log/search`; every one is optional and an exact match.
 * `from`/`to` are ISO instants; the period may not be longer than 366 days. */
export interface BeAuditLogFilters {
  tableName?: string;
  recordId?: string;
  fieldName?: string;
  action?: "UPDATE" | "DELETE";
  createdBy?: string;
  from?: string;
  to?: string;
}

/** Request body of `POST /audit-log/search`. `cursor` is the previous page's `nextCursor`. */
export interface BeAuditLogSearchRequest {
  filters: BeAuditLogFilters;
  pagination: { limit: number; cursor?: string };
}

/** Response of `POST /audit-log/search`: one page, newest first. `nextCursor` is
 * empty on the last page; `from`/`to` are the period that was searched. */
export interface BeAuditLogSearchResponse {
  entries: BeAuditLogEntry[];
  nextCursor: string;
  from: string;
  to: string;
}

export type BeAuditTableStatus = "AUDITED" | "NOT_AUDITED" | "UNREGISTERED";

/** One table of the audit schema (`GET /audit-log/tables`). */
export interface BeAuditTable {
  schemaName: string;
  tableName: string;
  status: BeAuditTableStatus;
  keyColumns: string[];
  excludedColumns: string[];
  maskedColumns: string[];
  /** Why auditing was stopped; only for NOT_AUDITED. */
  reason: string | null;
  registeredOn: string | null;
  /** False for an audited table whose trigger is missing or disabled. */
  triggerPresent: boolean;
}

/** Response of `GET /audit-log/tables`. */
export interface BeAuditTablesResponse {
  tables: BeAuditTable[];
}

/** One column of a table (`GET /audit-log/tables/{table}/columns`). */
export interface BeAuditTableColumn {
  columnName: string;
  dataType: string;
  isKey: boolean;
  /** Never logged, whatever is chosen. */
  isBinary: boolean;
}

/** Response of `GET /audit-log/tables/{table}/columns`. */
export interface BeAuditTableColumnsResponse {
  columns: BeAuditTableColumn[];
}

/** What an admin can ask for: START an unregistered table, EDIT or STOP an audited one,
 * RESUME a stopped one. Another admin approves it before anything changes. */
export type BeAuditChangeAction = "START" | "EDIT" | "STOP" | "RESUME";

export type BeAuditRequestStatus = "PENDING" | "APPROVED" | "REJECTED" | "CANCELLED" | "EXPIRED";

/** Body of `POST /audit-log/requests`. Excluded columns are never logged; masked ones
 * are logged as changed with the value hidden (START and EDIT). `keyColumns` defaults
 * to the primary key. STOP needs a `reason`; RESUME takes nothing. */
export interface BeCreateAuditChangeRequestPayload {
  tableName: string;
  action: BeAuditChangeAction;
  keyColumns?: string[];
  excludedColumns?: string[];
  maskedColumns?: string[];
  reason?: string;
}

/** One request to change what is audited, and what became of it. */
export interface BeAuditChangeRequest {
  id: string;
  tableName: string;
  action: BeAuditChangeAction;
  keyColumns: string[];
  excludedColumns: string[];
  maskedColumns: string[];
  reason: string | null;
  requestedBy: string;
  requestedOn: string;
  expiresOn: string;
  status: BeAuditRequestStatus;
  decidedBy: string | null;
  decidedOn: string | null;
  decisionNote: string | null;
}

export interface BeAuditChangeRequestsResponse {
  requests: BeAuditChangeRequest[];
  /** True when older requests were left out (200 are returned at most). */
  truncated?: boolean;
}

/** Body of an approve, reject or cancel. A note is required to reject. */
export interface BeDecideAuditChangeRequestPayload {
  note?: string;
}
