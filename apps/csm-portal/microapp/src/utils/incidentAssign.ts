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

import type { IncidentState } from "@src/types";

// States in which an incident is finished: nobody can pick it up any more.
const TERMINAL_INCIDENT_STATES: readonly IncidentState[] = ["RESOLVED", "CLOSED", "CANCELLED"];

// Roles that hold the backend's PermWrite, which PATCH /incidents/{id} requires.
const INCIDENT_EDITOR_ROLES = ["cs_engineer", "admin"];

const UUID_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

// Incident numbers as ServiceNow issues them, e.g. INC0012345.
const INCIDENT_NUMBER_RE = /^INC\d+$/i;

/** Which incident the super app opened this micro app for: its UUID or its number. */
export type IncidentLaunchTarget = { kind: "id"; id: string } | { kind: "number"; number: string };

/**
 * The incident named in the super app's launch data (`{ "incidentId": "..." }`, as an object or
 * as a JSON string). CSM puts the incident UUID there; an incident number is accepted too.
 * @returns null when the launch data names no usable incident
 */
export function incidentFromLaunchData(data: unknown): IncidentLaunchTarget | null {
  let value = data;
  if (typeof value === "string") {
    try {
      value = JSON.parse(value);
    } catch {
      return null;
    }
  }
  if (typeof value !== "object" || value === null) return null;

  const incidentId = (value as Record<string, unknown>).incidentId;
  if (typeof incidentId !== "string") return null;
  const trimmed = incidentId.trim();
  if (UUID_RE.test(trimmed)) return { kind: "id", id: trimmed };
  if (INCIDENT_NUMBER_RE.test(trimmed)) return { kind: "number", number: trimmed.toUpperCase() };
  return null;
}

/** True when `roles` (from `GET /users/me`) allow assigning incidents. */
export function isIncidentEditor(roles: string[]): boolean {
  const lower = roles.map((r) => r.toLowerCase());
  return INCIDENT_EDITOR_ROLES.some((role) => lower.includes(role));
}

/** The incident fields the "Assign to me" decision needs. */
export interface AssignableIncident {
  state: IncidentState | null;
  assignedTo: { id: string; name?: string | null } | null;
}

/** What "Assign to me" can do for an incident, from the caller's point of view. */
export type AssignToMePlan =
  | { kind: "assign"; payload: { assignedEngineerId: string; state?: "IN_PROGRESS" } }
  | { kind: "mine" }
  | { kind: "taken"; assigneeName: string | null }
  | { kind: "finished" };

/**
 * Decides what "Assign to me" does, matching the webapp's claim: an unassigned, unfinished
 * incident is assigned to the caller, and a NEW one also moves to IN_PROGRESS in the same PATCH.
 * An incident someone else already has is not taken over.
 */
export function assignToMePlan(incident: AssignableIncident, currentUserId: string): AssignToMePlan {
  if (incident.state && TERMINAL_INCIDENT_STATES.includes(incident.state)) return { kind: "finished" };
  if (incident.assignedTo?.id === currentUserId) return { kind: "mine" };
  if (incident.assignedTo?.id) return { kind: "taken", assigneeName: incident.assignedTo.name ?? null };
  return {
    kind: "assign",
    payload:
      incident.state === "NEW"
        ? { assignedEngineerId: currentUserId, state: "IN_PROGRESS" }
        : { assignedEngineerId: currentUserId },
  };
}
