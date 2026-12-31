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

/**
 * List-item shape for `POST /incident-tasks/search`. The detail page reads
 * `GET /incident-tasks/{id}` instead (`BeIncidentTaskDetail`).
 * `stateLabel` is a pre-humanized display string the data source already
 * resolves server-side — prefer it over trying to humanize `state` (a raw,
 * data-source-specific integer with no stable domain enum here; see the
 * `state` field's own doc comment).
 */
export interface BeIncidentTaskSearchView {
  id?: string;
  number?: string;
  subject?: string;
  /** Raw integer state value as a string, NOT a translated enum — the
   * underlying state choice list is inconsistent across task subtypes, so
   * there is no confirmed-complete, unambiguous domain enum to translate
   * through. Use `stateLabel` for display. */
  state?: string;
  stateLabel?: string;
  /** The parent incident this task belongs to. */
  incident?: BeCaseNumberRef | null;
  assignmentGroup?: BeEntityRef | null;
  assignedTo?: BeEntityRef | null;
}

/** `GET /incident-tasks/{id}` response: the search view plus the fields only
 * the detail page shows. */
export interface BeIncidentTaskDetail extends BeIncidentTaskSearchView {
  description?: string | null;
  /** CRITICAL | HIGH | MODERATE | LOW | PLANNING on Postgres. */
  priority?: string | null;
  openedOn?: string | null;
  closedOn?: string | null;
  closeNotes?: string | null;
}

/** incident_task_state_enum labels, as Postgres returns them in `state`. */
export type BeIncidentTaskState =
  | "PENDING"
  | "OPEN"
  | "WORK_IN_PROGRESS"
  | "CLOSED_COMPLETE"
  | "CLOSED_INCOMPLETE"
  | "CLOSED_SKIPPED";

/** `PATCH /incident-tasks/{id}` body; at least one field. Returns `BeIncidentTaskDetail`. */
export interface BeUpdateIncidentTaskPayload {
  state?: BeIncidentTaskState;
  closeNotes?: string;
}

/** `POST /incident-tasks/search` body. The only per-incident filter is the
 * generic `{ field: "incidentId", op: "in" }` entry; there is no flat key. */
export interface BeIncidentTaskSearchPayload {
  filters?: {
    searchQuery?: string;
    number?: string;
    filters?: { field: "state" | "assignmentGroupId" | "incidentId"; op: "in"; values: string[] }[];
  };
  pagination: { offset: number; limit: number };
}

/** Note: mirrors the problem/change-request/incident search responses — no `hasMore`. */
export interface BeIncidentTaskSearchResponse {
  incidentTasks: BeIncidentTaskSearchView[];
  total: number;
  limit: number;
  offset: number;
}
