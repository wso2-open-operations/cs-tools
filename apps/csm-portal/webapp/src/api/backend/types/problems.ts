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

import type { BeEntityRef } from "./cases";
import type { BePagination } from "./shared";

// ---------------------------------------------------------------------------
// Problems (SRE-owned; ServiceNow data source only). Enum casing mirrors
// incidents (UPPER_SNAKE_CASE on the wire), not change requests.
// ---------------------------------------------------------------------------

export type BeProblemState =
  | "NEW"
  | "ASSESS"
  | "ROOT_CAUSE_ANALYSIS"
  | "FIX_IN_PROGRESS"
  | "RESOLVED"
  | "CLOSED";

/**
 * A reference to another record embedded within a problem. Deliberately
 * generic (id + number only, no record-type discriminant): the backend does
 * not tag these with a type, and `originCase` in particular can point at
 * either a Case or an Incident depending on the underlying data despite its
 * name. Render as a plain, non-navigable reference unless the caller
 * independently knows the target record type and has a route for it.
 */
export interface BeProblemRef {
  id: string;
  number?: string;
}

/**
 * List-item shape for `POST /problems/search`. Includes `state` plus the
 * assignment refs alongside id/number/subject; full record detail (priority,
 * category, resolution fields, etc.) is still only on `GET /problems/{id}`
 * (see {@link BeProblemDetail}).
 */
export interface BeProblemSearchView {
  id: string;
  number?: string;
  subject?: string;
  state?: BeProblemState;
  assignmentGroup?: BeEntityRef | null;
  /** The problem's own service, else its primary incident's. */
  service?: BeEntityRef | null;
  assignedTo?: BeEntityRef | null;
}

/**
 * `field` enum accepted by a problem search's generic `filters` array —
 * mirrors the entity-service's `problemFilterFieldSet` (see
 * `problem_filters.go`) exactly. Notably smaller than incidents'/change
 * requests' own field sets — don't assume parity across resources.
 */
export type BeProblemFieldFilterField =
  | "state"
  | "assignmentGroupId"
  | "serviceId"
  | "assignedUserId";

/** `op` enum accepted by a problem search's generic `filters` array —
 * mirrors `problemFilterOpSet` in `problem_filters.go`; today every
 * supported field only accepts `"in"`. */
export type BeProblemFieldFilterOp = "in";

/** One entry in a problem search's generic `filters` array. */
export interface BeProblemFieldFilter {
  field: BeProblemFieldFilterField;
  op: BeProblemFieldFilterOp;
  values?: string[];
}

export interface BeProblemSearchFilters {
  searchQuery?: string;
  /**
   * A single problem number (e.g. "PRB0040192"); matches exactly. Routed as
   * a first-class filter rather than through the free-text searchQuery scan.
   */
  number?: string;
  /**
   * The generic field/op/values filter array (see {@link BeProblemFieldFilter}).
   * The only way to filter by state (`state`/`"in"`) or SRE team
   * (`assignmentGroupId`/`"in"`); the search body has no named `states`
   * field and the backend rejects unknown fields.
   */
  filters?: BeProblemFieldFilter[];
}

export interface BeProblemSearchPayload {
  filters?: BeProblemSearchFilters;
  pagination?: BePagination;
  /**
   * Skip counting every matching record: the response's `total` is then -1 and
   * only the requested page is read. For callers that never show a total
   * (the quick-nav palette lists a handful of hits). Needs an entity service
   * that declares the field; it rejects unknown request fields.
   */
  skipTotal?: boolean;
}

/** Note: mirrors the change-request/incident search responses — no `hasMore`. */
export interface BeProblemSearchResponse {
  problems: BeProblemSearchView[];
  total: number;
  limit: number;
  offset: number;
}

/**
 * `GET /problems/{id}` response. `originCase` / `primaryIncident` /
 * `linkedChangeRequest` are singular refs (each may reference a different
 * record type — see {@link BeProblemRef}); `linkedIncidents` is a genuine
 * one-to-many and must be rendered as a list, not a single value.
 */
export interface BeProblemDetail {
  id: string;
  number?: string;
  subject?: string;
  /** Free-text description of the problem. May be null/empty on many records — render blank gracefully, not as an awkward empty field. */
  description?: string | null;
  state?: BeProblemState;
  priority?: string | null;
  /** May be null/empty on many records — render blank gracefully, not as an awkward empty field. */
  category?: string | null;
  subcategory?: string | null;
  /** Despite the name, may reference an Incident rather than a Case. */
  originCase?: BeProblemRef | null;
  primaryIncident?: BeProblemRef | null;
  linkedIncidents?: BeProblemRef[];
  linkedChangeRequest?: BeProblemRef | null;
  assignedTo?: BeEntityRef | null;
  /** The problem's assignment group; null when it has none. */
  assignmentGroup?: BeEntityRef | null;
  resolutionCode?: string | null;
  causeNotes?: string | null;
  fixNotes?: string | null;
  workaround?: string | null;
  resolvedOn?: string | null;
  resolvedBy?: BeEntityRef | null;
  openedOn?: string | null;
  closedOn?: string | null;
}

/**
 * `PATCH /problems/{id}` body (ServiceNow data source only, `minProperties:
 * 1`). Two mutually-non-exclusive shapes in one payload: a `transition`
 * request may also carry any of the plain-field keys in the same call (this
 * is in fact required for `assess` on a bare New problem with no prior
 * owner — see `transition`'s own doc comment).
 */
export interface BeUpdateProblemPayload {
  /**
   * One of `assess` | `confirm` | `fix` | `resolve` | `close`, matching the
   * live 6-state forward chain `New -> Assess -> Root Cause Analysis -> Fix
   * in Progress -> Resolved -> Closed`. Deliberately typed as a plain
   * string, not a closed union, mirroring every layer below this one
   * (ServiceNow, Ballerina, Go entity-service, CSM BFF): a closed-enum
   * check here would swallow ServiceNow's own actionable "Invalid
   * transition: ...must be one of: ..." error behind a generic one. Do not
   * add client-side value validation beyond the state-machine-driven
   * button set already in `getNextProblemTransition`.
   *
   * A bare `assess` on a New problem with no existing owner 409s (a real
   * ServiceNow precondition: Problem Management requires an owner before
   * any state move) — pair it with `assignedToId` in the same request,
   * which is also enough on its own to trigger `assess` as a side effect
   * (see `assignedToId` below).
   */
  transition?: string;
  /**
   * Setting this on a New problem with no prior owner auto-promotes it to
   * Assess as a ServiceNow business-rule side effect, even with no
   * `transition` key present — the response (and the refetched detail)
   * always reflects the real resulting state, never the caller's
   * assumption.
   */
  assignedToId?: string | null;
  assignmentGroupId?: string | null;
  /** Free text; closest real field to "root cause". */
  causeNotes?: string;
  /** Free text; closest real field to a permanent-fix description. */
  fixNotes?: string;
  workaround?: string;
  /**
   * `YYYY-MM-DD HH:mm:ss`. Backed by the generic `task.due_date` column —
   * confirmed writable and persistent, but **not on the native ServiceNow
   * Problem form at all**, so a value set here won't be visible to an SRE
   * looking at the record in ServiceNow directly.
   */
  targetResolutionDate?: string;
}

/**
 * `PATCH /problems/{id}` response. Deliberately narrower than
 * `BeProblemDetail` — only the fields the update response actually
 * carries (`causeNotes`/`fixNotes`/`workaround`/`targetResolutionDate` are
 * not echoed back; refetch `GET /problems/{id}` to see them, which
 * `usePatchProblem` does automatically).
 */
export interface BeProblemUpdateView {
  id: string;
  updatedOn?: string;
  updatedBy?: string;
  state?: BeProblemState;
  resolutionCode?: string | null;
  assignedTo?: BeEntityRef | null;
  assignmentGroup?: BeEntityRef | null;
}

export interface BePatchProblemResponse {
  message: string;
  problem: BeProblemUpdateView;
}

/**
 * `POST /problems` body (ServiceNow data source only). `subject` is the only
 * required field. There is no `priority` field — priority is not settable on
 * create (SN computes/defaults it server-side, confirmed by live testing), so
 * it's deliberately omitted here and from the create form.
 */
export interface BeCreateProblemPayload {
  subject: string;
  // Sanitized rich-text HTML (see sanitizeRichTextHtml), same convention as
  // BeCreateCaseRequest.description. Not yet forwarded to ServiceNow — see
  // entity-service's own CreateProblem doc comment.
  description?: string;
  category?: string;
  subcategory?: string;
  originCaseId?: string;
  primaryIncidentId?: string;
}
