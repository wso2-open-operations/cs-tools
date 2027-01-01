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

import type { BeCaseNumberRef, BeEntityRef } from "./cases";
import type { BePagination } from "./shared";

// ---------------------------------------------------------------------------
// Tasks — a lightweight, case-scoped to-do item (distinct from call requests
// and change requests: no multi-stage lifecycle). Only 2 real live `state`
// values are seen in this org's data (`OPEN`/`CLOSED`); `OTHER` is a genuine
// fallback for undocumented raw values and must be handled, not treated as
// unreachable. `dueDate` is sparsely populated (~13% of records) — render its
// absence as a normal, expected case rather than a broken layout.
// ---------------------------------------------------------------------------

export type BeTaskState = "OPEN" | "CLOSED" | "OTHER";

/** A task list item returned by `POST /cases/{caseId}/tasks/search`. */
export interface BeTaskSummary {
  id: string;
  subject: string;
  state: BeTaskState | null;
  dueDate: string | null;
  assignedTo: BeEntityRef | null;
  updatedOn: string;
}

/** `POST /cases/{caseId}/tasks/search` request payload. */
export interface BeCaseTasksSearchPayload {
  pagination?: BePagination;
}

/** `POST /cases/{caseId}/tasks/search` response. */
export interface BeListCaseTasksResponse {
  tasks: BeTaskSummary[];
  total: number;
  offset: number;
  limit: number;
}

/**
 * `GET /tasks/{id}` response. `visibleToCustomer` is confirmed `false` on
 * every sampled record for this org — it is shown as a plain fact, never used
 * to drive conditional UI.
 */
export interface BeTaskDetail {
  id: string;
  subject: string;
  state: BeTaskState | null;
  dueDate: string | null;
  visibleToCustomer: boolean;
  assignedTo: BeEntityRef | null;
  requestType: string | null;
  requestTypeLabel: string | null;
  environment: string | null;
  environmentLabel: string | null;
  product: BeEntityRef | null;
  parentCase: BeCaseNumberRef | null;
  createdOn: string;
  updatedOn: string;
}

/** `POST /cases/{caseId}/tasks` request body. Only `subject` is required. */
export interface BeCreateCaseTaskPayload {
  subject: string;
  /** ISO date-time; null/absent when the task carries no due date. */
  dueDate?: string | null;
  /** Email of the engineer to assign the new task to. */
  assignedToEmail?: string | null;
  /** Whether the task should be visible to the customer. */
  visibleToCustomer?: boolean | null;
}

/**
 * Fields never allowed alongside another `PATCH /tasks/{id}` variant — mirrors
 * {@link BeCaseUpdateNever}'s exactly-one-field pattern for the case PATCH.
 */
interface BeUpdateTaskNever {
  state?: never;
  assignedToEmail?: never;
  dueDate?: never;
}

/**
 * Request body for `PATCH /tasks/{id}`. **Exactly one** of `state` /
 * `assignedToEmail` / `dueDate` is sent per call — the backend rejects zero
 * or more than one.
 */
export type BeUpdateTaskPayload =
  | (Omit<BeUpdateTaskNever, "state"> & { state: string })
  | (Omit<BeUpdateTaskNever, "assignedToEmail"> & { assignedToEmail: string })
  | (Omit<BeUpdateTaskNever, "dueDate"> & { dueDate: string });
