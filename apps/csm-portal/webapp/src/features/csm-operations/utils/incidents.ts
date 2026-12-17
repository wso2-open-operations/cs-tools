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
  BeIncidentPriority,
  BeIncidentSearchPayload,
  BeIncidentState,
} from "@api/backend/types";
import { anyOfPayload, completeAnyOfGroups, type AnyOfGroup } from "@features/csm-operations/utils/operationsAnyOf";

type ChipColor = "default" | "info" | "warning" | "success" | "error";

const STATE_LABEL: Record<BeIncidentState, string> = {
  NEW: "New",
  IN_PROGRESS: "In Progress",
  ON_HOLD: "On Hold",
  RESOLVED: "Resolved",
  CLOSED: "Closed",
  CANCELLED: "Cancelled",
};

// New is unstarted (default), in-progress/on-hold are in-flight (info/warning),
// resolved/closed are terminal-good, cancelled is a terminal-problem state.
const STATE_COLOR: Record<BeIncidentState, ChipColor> = {
  NEW: "default",
  IN_PROGRESS: "info",
  ON_HOLD: "warning",
  RESOLVED: "success",
  CLOSED: "success",
  CANCELLED: "error",
};

const PRIORITY_LABEL: Record<BeIncidentPriority, string> = {
  CRITICAL: "Critical",
  HIGH: "High",
  MODERATE: "Moderate",
  LOW: "Low",
  PLANNING: "Planning",
};

const PRIORITY_COLOR: Record<BeIncidentPriority, ChipColor> = {
  CRITICAL: "error",
  HIGH: "error",
  MODERATE: "warning",
  LOW: "default",
  PLANNING: "default",
};

/** All incident priorities, for a filter control. */
export const INCIDENT_PRIORITIES = Object.keys(PRIORITY_LABEL) as BeIncidentPriority[];

/** All incident states, for the Edit dialog's State select. */
export const INCIDENT_STATES = Object.keys(STATE_LABEL) as BeIncidentState[];

/**
 * Legal forward transitions per state, modeled on the standard ITSM incident
 * lifecycle. This is a net-new CSM-platform guardrail, not a port of SN
 * behavior — ServiceNow enforces no old-state -> new-state legality check
 * for incidents in this org (only role-gating), so there's no SN precedent
 * to mirror here. `CLOSED` and `CANCELLED` are terminal: no outgoing edges.
 * `NEW` can only be started: Cancelled is offered once work is under way
 * (In Progress / On Hold), not on an incident nobody has picked up yet.
 */
const STATE_TRANSITIONS: Record<BeIncidentState, BeIncidentState[]> = {
  NEW: ["IN_PROGRESS"],
  IN_PROGRESS: ["ON_HOLD", "RESOLVED", "CANCELLED"],
  ON_HOLD: ["IN_PROGRESS", "CANCELLED"],
  RESOLVED: ["CLOSED", "IN_PROGRESS"],
  CLOSED: [],
  CANCELLED: [],
};

/**
 * States the Edit dialog's State select should offer for an incident
 * currently in `current`: `current` itself (so "no change" always stays
 * selectable) plus its legal next states. Returns just `[current]` for the
 * two terminal states, which the dialog uses to render the select as
 * effectively non-actionable for state changes.
 */
export function getLegalNextIncidentStates(current: BeIncidentState): BeIncidentState[] {
  return [current, ...STATE_TRANSITIONS[current]];
}

/** Whether an incident in `state` is closed for good (no transition out, no bulk edit). */
export function isIncidentTerminal(state?: string | null): boolean {
  return state === "CLOSED" || state === "CANCELLED";
}

/** Whether resolving this incident's parent would resolve it too: every state
 * but Resolved, Closed and Cancelled, New and On Hold included. */
export function isIncidentOpen(state?: string | null): boolean {
  return state !== "RESOLVED" && !isIncidentTerminal(state);
}

/**
 * Whether an incident in `state` is over (Resolved, Closed or Cancelled): no
 * outage may be open under it, and moving an incident to one of these states
 * has to close its open outages.
 */
export function isIncidentOver(state?: string | null): boolean {
  return state === "RESOLVED" || state === "CLOSED" || state === "CANCELLED";
}

/**
 * The states every one of `current` can move to (the same table as the Edit
 * dialog's): what a bulk edit may set on all of them at once, Resolved and
 * Closed included when legal for each. Empty when they share none, or when one
 * is in a state the table does not know.
 */
export function bulkIncidentTargetStates(current: Array<string | null | undefined>): BeIncidentState[] {
  if (current.length === 0) return [];
  return INCIDENT_STATES.filter((target) =>
    current.every((s) => !!s && (STATE_TRANSITIONS[s as BeIncidentState] ?? []).includes(target)),
  );
}

function humanize(value: string): string {
  return value.replace(/_/g, " ");
}

export function incidentStateLabel(state?: string | null): string {
  if (!state) return "—";
  return STATE_LABEL[state as BeIncidentState] ?? humanize(state);
}

export function incidentStateColor(state?: string | null): ChipColor {
  return STATE_COLOR[state as BeIncidentState] ?? "default";
}

/**
 * Human-readable reason a comment cannot be posted on this incident right now,
 * or `null` when it can. Unlike the case comment gate, incidents don't share
 * the work-in-progress/ongoing model — the only gate is terminal state.
 */
export function incidentCommentGateReason(
  state?: string | null,
): string | null {
  if (state === "CLOSED" || state === "CANCELLED") {
    return "Comments are disabled on a closed or cancelled incident.";
  }
  return null;
}

export function incidentPriorityLabel(priority?: string | null): string {
  if (!priority) return "—";
  return PRIORITY_LABEL[priority as BeIncidentPriority] ?? humanize(priority);
}

export function incidentPriorityColor(priority?: string | null): ChipColor {
  return PRIORITY_COLOR[priority as BeIncidentPriority] ?? "default";
}

/**
 * Router state carried from an incident's own "Create child incident…"
 * action (`CsmIncidentDetailPage`) to `/operations/incidents/new`, mirroring
 * `CreateIncidentFromCaseNavState` — seeds the new incident's dedicated
 * `parentIncidentId` (ServiceNow's own incident-to-incident "major incident"
 * link, distinct from the generic `parentId` used for case/CR/problem
 * parents) with this incident's id. Every field is just a starting value the
 * form leaves editable.
 */
export interface CreateIncidentFromIncidentNavState {
  incidentId: string;
  incidentNumber?: string;
  subject?: string;
  /** Same `{ from }` convention as every other create page (see this app's
   * "Page conventions: Back navigation" doc) — the source incident's own
   * path, so Back/Cancel and the newly created incident's own Back button
   * return there instead of falling back to the generic incidents list. */
  from?: string;
}

/**
 * Filters for the incidents list. The backend's `IncidentSearchPayload.filters`
 * only has flat named keys for `searchQuery`, `priorities`, `parentIds`, and
 * `number` (see openapi.yaml); `slaViolated`, `createdOn` (date range), and
 * `productName` all route through the generic `filters` array (see
 * {@link buildIncidentSearchFilters}), same as `sreTeamIds`' own
 * `assignmentGroupId`/`"in"` entry, as do state, category, service, assignee
 * and the updated-date range.
 */
export interface IncidentFilters {
  search: string;
  priorities: BeIncidentPriority[];
  /** At least one breached SLA record. See `buildIncidentSearchFilters` —
   * `false` is never sent, only omitted. */
  slaViolated: boolean;
  /** `YYYY-MM-DD`, interpreted as a UTC calendar date, or empty. */
  createdStartDate: string;
  /** `YYYY-MM-DD`, interpreted as a UTC calendar date, or empty. */
  createdEndDate: string;
  /** Selected service/product names — see `productNames`' coverage caveat
   * at the API (`BeIncidentSearchPayload`). */
  products: string[];
  /** Selected SRE team `sreGroupId`s — sent as a generic
   * `{ field: "assignmentGroupId", op: "in" }` filter entry (see
   * `buildIncidentSearchFilters`), not a named payload field. */
  sreTeamIds: string[];
  /** `{ field: "state", op: "in" }`. */
  states: BeIncidentState[];
  /** `{ field: "category", op: "in" }` (PostgreSQL only). */
  categories: string[];
  /** Service ids — `{ field: "businessServiceId", op: "in" }`. */
  serviceIds: string[];
  /** Assignee user ids — `{ field: "assignedUserId", op: "in" }`. */
  assigneeIds: string[];
  /** `YYYY-MM-DD` UTC dates bounding the last update, or empty. */
  updatedStartDate: string;
  updatedEndDate: string;
  /** Advanced OR groups, sent as `filters.anyOf`. */
  anyOf: AnyOfGroup[];
  /** Only smart incidents: the flat `filters.smartOnly` key, sent only when on
   * (PostgreSQL only; the ServiceNow data source refuses it with a 400). */
  smartOnly: boolean;
}

/** The search fields an incident OR group condition can use. */
export const INCIDENT_ANY_OF_FIELDS = [
  "state",
  "priority",
  "category",
  "businessServiceId",
  "assignmentGroupId",
  "assignedUserId",
] as const;

/** Every incident category the data holds (ServiceNow's choices, synced),
 * not only the three the create form offers — a filter must reach the
 * incidents that carry the others. */
export const INCIDENT_FILTER_CATEGORIES: string[] = [
  "INQUIRY", "SERVICE_INTERRUPTION", "SECURITY", "NETWORK", "DATABASE", "HARDWARE",
  "SOFTWARE", "APPLICATION", "CONNECTIVITY", "EC2_INSTANCE", "ELASTIC_LOAD_BALANCER",
  "ERRORS", "METRICS", "MONITORING", "PERFORMANCE", "RDS_DATABASE",
  "RESOURCE_EXHAUSTION", "TECHNICAL_FAULTS",
];

export const DEFAULT_INCIDENT_FILTERS: IncidentFilters = {
  search: "",
  priorities: [],
  slaViolated: false,
  createdStartDate: "",
  createdEndDate: "",
  products: [],
  sreTeamIds: [],
  states: [],
  categories: [],
  serviceIds: [],
  assigneeIds: [],
  updatedStartDate: "",
  updatedEndDate: "",
  anyOf: [],
  smartOnly: false,
};

/** Count non-search active filters (used for the badge on the Filters button). */
export function countActiveIncidentFilters(filters: IncidentFilters): number {
  return (
    (filters.priorities.length > 0 ? 1 : 0) +
    (filters.slaViolated ? 1 : 0) +
    (filters.smartOnly ? 1 : 0) +
    (filters.createdStartDate ? 1 : 0) +
    (filters.createdEndDate ? 1 : 0) +
    (filters.products.length > 0 ? 1 : 0) +
    (filters.sreTeamIds.length > 0 ? 1 : 0) +
    (filters.states.length > 0 ? 1 : 0) +
    (filters.categories.length > 0 ? 1 : 0) +
    (filters.serviceIds.length > 0 ? 1 : 0) +
    (filters.assigneeIds.length > 0 ? 1 : 0) +
    (filters.updatedStartDate ? 1 : 0) +
    (filters.updatedEndDate ? 1 : 0) +
    completeAnyOfGroups(filters.anyOf).length
  );
}

/** `YYYY-MM-DD` (interpreted as a UTC calendar date) to the inclusive
 * start-of-day UTC instant the backend expects. */
export function incidentDateOnlyToUTCStart(dateOnly: string): string {
  return `${dateOnly}T00:00:00Z`;
}

/** `YYYY-MM-DD` (interpreted as a UTC calendar date) to the inclusive
 * end-of-day UTC instant the backend expects. Deliberately the last
 * microsecond of the day (the precision Postgres stores), so a record updated at
 * `23:59:59.500Z` is still inside the range, and not `T00:00:00Z` of the next
 * day — the backend truncates a date-time bound to date-only without erroring,
 * so an off-by-one there silently drops the last day of the range instead of
 * failing loudly. */
export function incidentDateOnlyToUTCEnd(dateOnly: string): string {
  return `${dateOnly}T23:59:59.999999Z`;
}

/**
 * Build `IncidentSearchPayload.filters` from the UI's {@link IncidentFilters}
 * plus the (separately debounced) search text. `searchQuery`/`priorities`
 * remain flat named keys — the backend's `SearchIncidentsRequest.filters` has
 * no flat key for `slaViolated`, `createdOn`, `productName`, or
 * `assignmentGroupId`; each of those is only accepted through the generic
 * `filters` array (`IncidentFieldFilter`), so they're all merged into one
 * array here rather than sent as top-level scalars — the entity-service
 * rejects unknown top-level fields outright (400) rather than ignoring them.
 * `slaViolated` is included only when the toggle is on — the backend treats
 * `false` and "absent" as the same thing, so sending `false` would be
 * meaningless and misleading to read back. `createdOn` becomes up to two
 * separate `gte`/`lte` entries (one value each), not a single ranged entry.
 */
export function buildIncidentSearchFilters(
  filters: IncidentFilters,
  debouncedSearch: string,
): NonNullable<BeIncidentSearchPayload["filters"]> {
  const fieldFilters: NonNullable<BeIncidentSearchPayload["filters"]>["filters"] = [
    ...(filters.slaViolated
      ? [{ field: "slaViolated" as const, op: "eq" as const, values: ["true"] }]
      : []),
    ...(filters.createdStartDate
      ? [
          {
            field: "createdOn" as const,
            op: "gte" as const,
            values: [incidentDateOnlyToUTCStart(filters.createdStartDate)],
          },
        ]
      : []),
    ...(filters.createdEndDate
      ? [
          {
            field: "createdOn" as const,
            op: "lte" as const,
            values: [incidentDateOnlyToUTCEnd(filters.createdEndDate)],
          },
        ]
      : []),
    ...(filters.products.length > 0
      ? [{ field: "productName" as const, op: "in" as const, values: filters.products }]
      : []),
    ...(filters.sreTeamIds.length > 0
      ? [{ field: "assignmentGroupId" as const, op: "in" as const, values: filters.sreTeamIds }]
      : []),
    ...(filters.states.length > 0
      ? [{ field: "state" as const, op: "in" as const, values: filters.states }]
      : []),
    ...(filters.categories.length > 0
      ? [{ field: "category" as const, op: "in" as const, values: filters.categories }]
      : []),
    ...(filters.serviceIds.length > 0
      ? [{ field: "businessServiceId" as const, op: "in" as const, values: filters.serviceIds }]
      : []),
    ...(filters.assigneeIds.length > 0
      ? [{ field: "assignedUserId" as const, op: "in" as const, values: filters.assigneeIds }]
      : []),
    ...(filters.updatedStartDate
      ? [
          {
            field: "updatedOn" as const,
            op: "gte" as const,
            values: [incidentDateOnlyToUTCStart(filters.updatedStartDate)],
          },
        ]
      : []),
    ...(filters.updatedEndDate
      ? [
          {
            field: "updatedOn" as const,
            op: "lte" as const,
            values: [incidentDateOnlyToUTCEnd(filters.updatedEndDate)],
          },
        ]
      : []),
  ];

  const anyOf = anyOfPayload(filters.anyOf);
  return {
    ...(debouncedSearch.length > 0 && { searchQuery: debouncedSearch }),
    ...(filters.priorities.length > 0 && { priorities: filters.priorities }),
    ...(fieldFilters.length > 0 && { filters: fieldFilters }),
    ...(anyOf && { anyOf }),
    ...(filters.smartOnly && { smartOnly: true }),
  };
}

/** Path of an incident's Related tab, where its tasks are listed. */
export function incidentRelatedTabPath(incidentId: string): string {
  return `/operations/incidents/${encodeURIComponent(incidentId)}?tab=related`;
}

/** Closed incident-task states (ServiceNow's 3, 4, 7). Any other state, or
 * none, is still open. */
export const CLOSED_INCIDENT_TASK_STATES: readonly string[] = [
  "CLOSED_COMPLETE",
  "CLOSED_INCOMPLETE",
  "CLOSED_SKIPPED",
];

export function isIncidentTaskOpen(state?: string | null): boolean {
  return !state || !CLOSED_INCIDENT_TASK_STATES.includes(state.toUpperCase());
}
