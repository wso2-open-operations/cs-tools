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

import type {
  BeCaseAccountRef,
  BeCaseIssueType,
  BeCaseSortField,
  BeCaseState,
  BeCaseType,
  BeCaseWorkState,
  BeEntityRef,
  BeUserReference,
} from "./cases";
import type { BePagination, BeSearchResponseBase } from "./shared";

/**
 * `field` enum accepted by {@link BeCaseFieldFilter}. Mirrors the
 * entity-service's `caseFilterFieldSet` (see `case_filters.go`) exactly —
 * anything else is rejected by the backend.
 */
export type BeCaseFieldFilterField =
  | "type"
  | "state"
  | "severity"
  | "engagementType"
  | "issueType"
  | "workState"
  | "tag"
  | "projectId"
  | "accountId"
  | "deploymentId"
  | "assignedUserId"
  | "createdBy"
  | "createdOn"
  | "updatedOn"
  | "closedOn"
  | "resolvedOn"
  | "product"
  | "projectOnboardingStatus"
  | "projectType"
  | "creTeam"
  | "sreTeam"
  /** `in` only: the account's sales region, matched case-insensitively. */
  | "salesRegion"
  | "resolutionNotes"
  | "parentId"
  | "taskSLABusinessElapsedPercent"
  | "escalationLevel"
  | "escalation"
  | "number"
  | "internalId"
  /** `eq` `"true"`/`"false"`: at least one SLA of the case has breached. */
  | "slaBreached"
  /** `eq` `"true"`/`"false"`: the case's account has an active escalation.
   * Only the ServiceNow data source can answer it; a Postgres-backed
   * entity-service rejects the request, so the cases list never offers it. */
  | "accountEscalationActive"
  /** `in` case states: the case's logged state history has a change into one
   * of them ("moved to Waiting on WSO2"), whatever its state is now. */
  | "stateEntered"
  /** `gte` / `lte` one date: when that change was logged. Only with a
   * `stateEntered`. */
  | "stateEnteredOn";

/**
 * `op` enum accepted by {@link BeCaseFieldFilter}, independent of `field` —
 * which ops a given field actually supports is enforced only on the backend
 * (see `ParseCaseFieldFilters` in `case_filters.go`), not narrowed here.
 */
export type BeCaseFieldFilterOp =
  | "eq"
  | "in"
  | "notIn"
  | "isEmpty"
  | "isNotEmpty"
  | "gte"
  | "lte";

/**
 * One entry in `POST /cases/search`'s generic filter DSL — replaces the old
 * ~20 named filter fields (`states`, `severities`, `assignedUserIds`, ...)
 * with a single typed array. `values` is required by every op except
 * `isEmpty`/`isNotEmpty` (the backend rejects a missing/empty array
 * otherwise — see `requireCaseFilterValues`).
 *
 * Date-range bounds (`createdOn`/`updatedOn`/`closedOn`) are two separate
 * entries — one `gte`, one `lte` — instead of the old paired
 * `start`/`end` named fields; each `values` is a single RFC3339 timestamp or
 * `YYYY-MM-DD` date string.
 *
 * The old `createdByMe: true` boolean is now
 * `{ field: "createdBy", op: "eq", values: ["__current_user_email__"] }` —
 * see {@link BE_CURRENT_USER_FILTER_PLACEHOLDER}.
 */
export interface BeCaseFieldFilter {
  field: BeCaseFieldFilterField;
  op: BeCaseFieldFilterOp;
  values?: string[];
}

/**
 * The literal `values` entry a `createdBy`+`eq` filter must carry to mean
 * "the authenticated caller" — mirrors the old `createdByMe: true` request
 * field. See `currentUserFilterPlaceholder` in `case_filters.go`.
 */
export const BE_CURRENT_USER_FILTER_PLACEHOLDER = "__current_user_email__";

/**
 * Filter block for `POST /cases/search`; both fields are optional. Replaces
 * the old ~20 named filter fields with the generic `filters` array — see
 * {@link BeCaseFieldFilter}.
 */
export interface BeCaseSearchFilters {
  /** Searches across subject, number, and wso2Id (case-insensitive). */
  searchQuery?: string;
  /** The generic field/op/values filter array. Omit (or send `[]`) for an
   * unfiltered cross-project search. */
  filters?: BeCaseFieldFilter[];
  /**
   * Cross-field OR groups: each entry's own `filters` are ANDed, the entries
   * themselves are OR'd together, then the whole `anyOf` result is ANDed
   * with the top-level `filters` array above. Only a restricted field subset
   * is accepted inside a branch (`type`, `state` `in`-only, `severity`,
   * `engagementType`, `issueType`, `workState`, `projectId`, `deploymentId`,
   * `assignedUserId` `in`-only, `escalationLevel`) — see
   * `features/csm-cases/utils/anyOfFilters.ts`'s own doc comment for the
   * FE-side allowlist this mirrors. An empty branch (`{filters: []}`/`{}`)
   * is rejected by the backend (400) rather than silently OR-widening the
   * result set — never emit one.
   */
  anyOf?: { filters: BeCaseFieldFilter[] }[];
}

export interface BeCaseSearchPayload {
  /** All filter fields are nested here; `sortBy`/`pagination` stay top-level. */
  filters?: BeCaseSearchFilters;
  pagination?: BePagination;
  sortBy?: {
    field?: BeCaseSortField;
    order?: "asc" | "desc";
  };
  /**
   * Skip counting every matching record: the response's `total` is then -1 and
   * only the requested page is read. For callers that never show a total
   * (the quick-nav palette lists a handful of hits). Needs an entity service
   * that declares the field; it rejects unknown request fields.
   */
  skipTotal?: boolean;
  /**
   * Response fields to leave out of each row. Only `"description"` is accepted
   * (anything else is a 400); an excluded row carries `description: null`.
   * For list callers that never render the body. Needs an entity service that
   * declares the field; it rejects unknown request fields.
   */
  excludeFields?: "description"[];
  /**
   * The mirror image of `skipTotal`: skip the page query entirely and return
   * `cases: []`, reading only `total`. For a count or pie/bar dashboard
   * widget, whose only use for a search is `total` -- the page it would
   * otherwise also pay for is never read. Rejected together with `skipTotal`.
   * Needs an entity service that declares the field; it rejects unknown
   * request fields.
   */
  countOnly?: boolean;
}

/**
 * Item shape returned by `POST /cases/search`. Like {@link BeCaseView} it
 * embeds the related entities, so the list gets project / deployment /
 * deployed-product names without extra lookups. (The account/customer is not
 * embedded.)
 */
export interface BeCaseSearchView {
  id: string;
  number?: string;
  /** Project-scoped WSO2 case reference (customer portal calls this the same). */
  internalId?: string;
  /**
   * Case subject. The search response now returns `subject`, matching the
   * `GET /cases/{id}` CaseView (the earlier `title` naming inconsistency is gone).
   */
  subject?: string;
  /** `null` when the request excluded it via `excludeFields`. */
  description?: string | null;
  /** Free-form display string from the backend, e.g. "Low (P4)", "Critical (P1)". */
  severity?: string;
  issueType?: BeCaseIssueType;
  /** Case type (e.g. `case`, `service_request`). */
  type?: BeCaseType;
  state?: BeCaseState;
  /** Work sub-state; only meaningful while `state` is `work_in_progress`. */
  workState?: BeCaseWorkState | null;
  /** The CS engineer the case is assigned to, or null when unassigned. See
   * {@link BeUserReference}. */
  assignedEngineer?: BeUserReference | null;
  createdOn?: string;
  /** Often absent on the search view (unlike the GET view); tolerate it missing. */
  updatedOn?: string;
  /** When the case moved to solution proposed (kept through closure). */
  resolvedOn?: string | null;
  /** Only set once the case is closed. */
  closedOn?: string | null;
  /** Canonical reference to the case creator. `id` is always null here. See
   * {@link BeUserReference}. */
  createdBy?: BeUserReference | null;
  project?: BeEntityRef;
  /** Nullable: ServiceNow-sourced cases may have no deployment / product. */
  deployment?: BeEntityRef | null;
  /** Embedded as `{ id, name }` (name already includes the version), not the
   * `displayName`-shaped ref the GET view uses. */
  deployedProduct?: BeEntityRef | null;
  /** The product itself (distinct from `deployedProduct`); used to populate the
   * list Product column when no deployed product is set (e.g. cloud cases). */
  product?: BeEntityRef | null;
  /** The case's customer account. Same shape as the GET view's own {@link
   * BeCaseAccountRef} -- populates the Cases list's optional Customer column. */
  account?: BeCaseAccountRef | null;
  /** The case's current escalation level -- see {@link BeCaseView.escalationLevel}. */
  escalationLevel?: string | null;
}

export interface BeCaseSearchResponse extends BeSearchResponseBase {
  cases: BeCaseSearchView[];
}
