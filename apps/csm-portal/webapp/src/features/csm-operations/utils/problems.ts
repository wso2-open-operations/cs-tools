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
  BeProblemFieldFilter,
  BeProblemSearchFilters,
  BeProblemState,
} from "@api/backend/types";

type ChipColor = "default" | "info" | "warning" | "success" | "error";

const STATE_LABEL: Record<BeProblemState, string> = {
  NEW: "New",
  ASSESS: "Assess",
  ROOT_CAUSE_ANALYSIS: "Root Cause Analysis",
  FIX_IN_PROGRESS: "Fix In Progress",
  RESOLVED: "Resolved",
  CLOSED: "Closed",
};

// New/assess are unstarted-ish (default/info), the analysis/fix states are
// active work (info/warning), resolved/closed are terminal-good.
const STATE_COLOR: Record<BeProblemState, ChipColor> = {
  NEW: "default",
  ASSESS: "info",
  ROOT_CAUSE_ANALYSIS: "info",
  FIX_IN_PROGRESS: "warning",
  RESOLVED: "success",
  CLOSED: "success",
};

/** All problem states, for a filter control. */
export const PROBLEM_STATES = Object.keys(STATE_LABEL) as BeProblemState[];

function humanize(value: string): string {
  return value.replace(/_/g, " ");
}

export function problemStateLabel(state?: string | null): string {
  if (!state) return "—";
  return STATE_LABEL[state as BeProblemState] ?? humanize(state);
}

/**
 * Router state carried from an incident's own "Create problem…" action
 * (`CsmIncidentDetailPage`) to `/operations/problems/new`, mirroring
 * `CreateChangeRequestFromIncidentNavState` — pre-selects that incident as
 * the problem's `primaryIncidentId` so the picker starts populated rather
 * than blank; the field stays editable on the form.
 */
export interface CreateProblemFromIncidentNavState {
  incidentId: string;
  incidentNumber?: string;
  incidentSubject?: string;
  /** Same `{ from }` convention as every other create page (see this app's
   * "Page conventions: Back navigation" doc) — the source incident's own
   * path, so Back/Cancel and the newly created problem's own Back button
   * return there instead of falling back to the generic problems list. */
  from?: string;
}

export function problemStateColor(state?: string | null): ChipColor {
  return STATE_COLOR[state as BeProblemState] ?? "default";
}

/**
 * The single forward transition legal from a given state, per the live
 * 6-state ServiceNow Problem Management engine (`CHANGES-problem-update.md`
 * §1/§3) — a strictly linear chain, unlike Incident/Change Request, which
 * both allow multiple legal next states from a given point. `null` once the
 * problem is `CLOSED` (terminal) or in a state this CSM-platform doesn't
 * expose a forward action for. `Mark Duplicate`/`Cancel`/`Re-Analyze` are
 * deliberately not modeled here — see the contract doc's "Not built" note.
 */
const PROBLEM_TRANSITIONS: Partial<
  Record<BeProblemState, { transition: string; target: BeProblemState }>
> = {
  NEW: { transition: "assess", target: "ASSESS" },
  ASSESS: { transition: "confirm", target: "ROOT_CAUSE_ANALYSIS" },
  ROOT_CAUSE_ANALYSIS: { transition: "fix", target: "FIX_IN_PROGRESS" },
  FIX_IN_PROGRESS: { transition: "resolve", target: "RESOLVED" },
  RESOLVED: { transition: "close", target: "CLOSED" },
};

export interface ProblemNextTransition {
  /** The `transition` key to send in the `PATCH /problems/{id}` body. */
  transition: string;
  /** The state this transition moves the problem into, for the button label. */
  target: BeProblemState;
}

/**
 * The one legal forward transition from `current`, or `null` if there isn't
 * one (terminal state, or an unrecognized value from a future backend
 * state this CSM-platform guardrail doesn't know about yet).
 */
export function getNextProblemTransition(
  current?: BeProblemState | null,
): ProblemNextTransition | null {
  if (!current) return null;
  return PROBLEM_TRANSITIONS[current] ?? null;
}

/**
 * Filters for the problems list: search, state, SRE team, service and
 * assignee; all but search are sent as generic `filters` entries.
 */
export interface ProblemFilters {
  search: string;
  states: BeProblemState[];
  /** Selected SRE team `sreGroupId`s, sent as a generic
   * `{ field: "assignmentGroupId", op: "in" }` filter entry (see
   * `buildProblemSearchFilters`). */
  sreTeamIds: string[];
  /** Selected service ids, sent as `{ field: "serviceId", op: "in" }`. The
   * backend matches a problem's own service, else its primary incident's. */
  serviceIds: string[];
  /** Selected assignee user ids, sent as `{ field: "assignedUserId", op: "in" }`. */
  assigneeIds: string[];
}

export const DEFAULT_PROBLEM_FILTERS: ProblemFilters = {
  search: "",
  states: [],
  sreTeamIds: [],
  serviceIds: [],
  assigneeIds: [],
};

/** Count active (non-search) filters, used for the badge on the Filters button. */
export function countActiveProblemFilters(filters: ProblemFilters): number {
  return (
    (filters.states.length > 0 ? 1 : 0) +
    (filters.sreTeamIds.length > 0 ? 1 : 0) +
    (filters.serviceIds.length > 0 ? 1 : 0) +
    (filters.assigneeIds.length > 0 ? 1 : 0)
  );
}

/**
 * Build `ProblemSearchPayload.filters` from the UI's {@link ProblemFilters}
 * plus the (separately debounced) search text — mirrors
 * `buildIncidentSearchFilters` in `incidents.ts`.
 */
export function buildProblemSearchFilters(
  filters: ProblemFilters,
  debouncedSearch: string,
): BeProblemSearchFilters {
  const predicates: BeProblemFieldFilter[] = [
    ...(filters.states.length > 0
      ? [{ field: "state" as const, op: "in" as const, values: [...filters.states] }]
      : []),
    ...(filters.sreTeamIds.length > 0
      ? [{ field: "assignmentGroupId" as const, op: "in" as const, values: filters.sreTeamIds }]
      : []),
    ...(filters.serviceIds.length > 0
      ? [{ field: "serviceId" as const, op: "in" as const, values: filters.serviceIds }]
      : []),
    ...(filters.assigneeIds.length > 0
      ? [{ field: "assignedUserId" as const, op: "in" as const, values: filters.assigneeIds }]
      : []),
  ];
  return {
    ...(debouncedSearch.length > 0 && { searchQuery: debouncedSearch }),
    ...(predicates.length > 0 && { filters: predicates }),
  };
}
