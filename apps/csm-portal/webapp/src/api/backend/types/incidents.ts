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

import type { BeEntityRef, BeLinkedServiceRequestRef } from "./cases";
import type { BePagination } from "./shared";
import type { BeSpecialistHandoffSummary } from "./specialistHandoffs";

// ---------------------------------------------------------------------------
// Incidents (ServiceNow data source only). Unlike change requests, every
// enum here is UPPER_SNAKE_CASE on the wire (matches
// apps/csm-portal/backend/internal/handler/incidents.go's validation maps
// exactly) — don't copy change requests' lowercase convention for these.
// ---------------------------------------------------------------------------

export type BeIncidentPriority = "CRITICAL" | "HIGH" | "MODERATE" | "LOW" | "PLANNING";

export type BeIncidentState =
  | "NEW"
  | "IN_PROGRESS"
  | "ON_HOLD"
  | "RESOLVED"
  | "CLOSED"
  | "CANCELLED";

export type BeIncidentCategory = "INQUIRY" | "SERVICE_INTERRUPTION" | "SECURITY";

export type BeIncidentSubcategory =
  | "DHCP"
  | "ORACLE"
  | "CPU"
  | "KEYBOARD"
  | "DOS_DDOS"
  | "PRIVILEGE_ESCALATIONS"
  | "THREAT_INTELLIGENCE"
  | "SCANS_AND_PROBES"
  | "APPLICATION_SECURITY"
  | "CONFIG_CHANGE_REQUEST"
  | "IP_ADDRESS"
  | "FULL_OUTAGE"
  | "SQL_SERVER"
  | "SLOWNESS"
  | "MEMORY"
  | "MOUSE"
  | "PRIVACY"
  | "DATA_BREACH"
  | "SYSTEM_COMPROMISES"
  | "DNS"
  | "OS"
  | "DISK"
  | "VPN"
  | "MALWARE"
  | "VULNERABILITY"
  | "UNAUTHORIZED_ACCESS"
  | "IDENTITY_PROTECTION"
  | "PHISHING"
  | "IMPROPER_CONFIGURATION"
  | "INFORMATION_REQUEST"
  | "DB2"
  | "PARTIAL_OUTAGE"
  | "EMAIL"
  | "MONITOR"
  | "WIRELESS";

export type BeIncidentContactType =
  | "SELF_SERVICE"
  | "EMAIL"
  | "WALK_IN"
  | "AZURE"
  | "EMAIL_INTERNAL"
  | "SITE_247"
  | "DIRECT"
  | "PHONE"
  | "SENTINEL"
  | "VIRTUAL_AGENT"
  | "CHAT"
  | "EMAIL_EXTERNAL";

export type BeIncidentImpact = "HIGH" | "MEDIUM" | "LOW";

export type BeIncidentUrgency = "HIGH" | "MEDIUM" | "LOW";

/** List-item shape for an incident (`POST /incidents/search`). */
export interface BeIncident {
  id: string | null;
  number: string | null;
  openedOn: string | null;
  subject: string | null;
  caller?: BeEntityRef | null;
  priority: BeIncidentPriority | null;
  state: BeIncidentState | null;
  category: BeIncidentCategory | null;
  /** The generic parent link (`work_item.parent_id`): a case, change request,
   * problem or incident, with no type on the ref to tell which. */
  parent?: BeEntityRef | null;
  /** The incident this one is a child of (`incident.parent_incident_id`,
   * ServiceNow's `parent_incident`); `name` is its number. Resolving the
   * parent resolves its open children. */
  parentIncident?: BeEntityRef | null;
  assignmentGroup?: BeEntityRef | null;
  assignedTo?: BeEntityRef | null;
  /** The incident's service; absent or null when it has none (the list endpoint returns it). */
  service?: BeEntityRef | null;
  createdOn?: string;
  createdBy?: string;
  updatedOn?: string;
  updatedBy?: string;
  /** A smart incident: one incident the AI raised for a group of alerts with one root cause. */
  smart?: boolean;
}

export interface BeIncidentWatchListItem {
  id: string;
  name: string;
  email: string;
}

/**
 * `GET /incidents/{id}` — the search view plus the fields only the detail
 * endpoint returns (subcategory, service/serviceOffering/configurationItem,
 * contactType, impact/urgency, the changeRequest/problem/causedBy links,
 * comments, and the watch list).
 */
export interface BeIncidentDetail extends BeIncident {
  /** ServiceNow's incident.description field — the full free-text body, separate from the shorter Subject. */
  description?: string | null;
  subcategory?: BeIncidentSubcategory | null;
  service?: BeEntityRef | null;
  serviceOffering?: BeEntityRef | null;
  configurationItem?: BeEntityRef | null;
  contactType?: BeIncidentContactType | null;
  impact?: BeIncidentImpact | null;
  urgency?: BeIncidentUrgency | null;
  environment?: string | null;
  changeRequest?: BeEntityRef | null;
  problem?: BeEntityRef | null;
  causedBy?: BeEntityRef | null;
  additionalComments?: string | null;
  workNotes?: string | null;
  watchList?: BeIncidentWatchListItem[];
  /** Service-request cases whose parent points to this incident. */
  linkedServiceRequests?: BeLinkedServiceRequestRef[] | null;
  /**
   * Present once this incident has been handed off to a specialist group
   * (via `POST /incidents/{id}/specialist-handoffs` or the equivalent
   * ServiceNow UI action), `null` otherwise. See
   * {@link BeSpecialistHandoffSummary}.
   */
  specialistHandoff?: BeSpecialistHandoffSummary | null;
  /** Whether "Escalate to specialist team" applies now (In Progress, a
   * routed service, not already with its Special Ops group) -- ServiceNow's
   * canEscalateToSpecialOps. Absent when the backend does not say
   * (ServiceNow data source), in which case the action stays offered. */
  canHandOffToSpecialist?: boolean;
  /** Set once the incident is resolved, and kept through Closed and a
   * re-open. Normally a {@link BeIncidentResolutionCode}; an unmapped stored
   * value comes through as-is. */
  resolutionCode?: string | null;
  /** The close notes. */
  resolutionNotes?: string | null;
  /** Display name of whoever resolved it. */
  resolvedBy?: string | null;
  resolvedOn?: string | null;
  /** True when this incident was resolved because its parent incident was
   * (the cascade copies the parent's resolution code), false once it is
   * resolved on its own. */
  resolvedWithParent?: boolean;
}

/**
 * `POST /incidents` body. `callerId`, `category`, `serviceId`, `impact`,
 * `urgency`, and `subject` are required by the backend
 * (`validateCreateIncidentBody` in incidents.go); everything else is
 * optional. There is no `priority` field here — ServiceNow computes it
 * server-side from `impact` × `urgency`, so it only ever appears on read
 * (see {@link BeIncident.priority}).
 */
export interface BeCreateIncidentPayload {
  callerId: string;
  category: BeIncidentCategory;
  subcategory?: BeIncidentSubcategory;
  serviceId: string;
  serviceOfferingId?: string;
  configurationItemId?: string;
  contactType?: BeIncidentContactType;
  impact: BeIncidentImpact;
  urgency: BeIncidentUrgency;
  /** Optional. When sent it must be the support group of some service (the
   * backend 400s otherwise). When omitted the backend uses `serviceId`'s
   * support group, else the Default service's support group. */
  assignmentGroupId?: string;
  assignedEngineerId?: string;
  subject: string;
  watchList?: string[];
  additionalComments?: string;
  workNotes?: string;
  parentId?: string;
  /** Links this incident to another incident as its parent (ServiceNow's
   * dedicated `parent_incident` self-reference on the Incident table) —
   * distinct from the generic `parentId` above, which links to a case,
   * change request, or problem instead. */
  parentIncidentId?: string;
  changeRequestId?: string;
  problemId?: string;
  causedById?: string;
  environment?: string;
}

/**
 * `GET /incidents/create-defaults` — what the create form falls back to when
 * the picked Service has no support group of its own: the Default service and
 * its support group (the "default team"). Either is `null` when not configured.
 */
export interface BeIncidentCreateDefaults {
  defaultServiceId: string | null;
  defaultGroup: BeEntityRef | null;
}

/** `POST /incidents` response — the created identifiers. */
export interface BeCreateIncidentResponse {
  message: string;
  incident: {
    id: string;
    number: string;
    createdOn: string;
    createdBy: string;
  };
}

/**
 * Resolution code for an incident moving to `RESOLVED`/`CLOSED`. Only accepted
 * by `PATCH /incidents/{id}` alongside `state: "RESOLVED"` or `"CLOSED"`.
 * Closed to the backend's domain keys for the backing data source's real
 * 6-value choice list (see `INCIDENT_RESOLUTION_CODE_LABELS` for display text).
 */
export type BeIncidentResolutionCode =
  | "SOLVED_WORKAROUND"
  | "SOLVED_PERMANENTLY"
  | "NOT_SOLVED_NOT_REPRODUCIBLE"
  | "FALSE_ALARM"
  | "DUPLICATE"
  | "NOT_ACTIONABLE";

/**
 * `PATCH /incidents/{id}` body (`minProperties: 1`). Covers the in-scope
 * subset the Edit dialog sends; the full `UpdateIncidentPayload` schema also
 * documents `resolvedById`, left out here. `resolutionCode` /
 * `resolutionNotes` are required to move an incident to `RESOLVED`/`CLOSED`
 * (those two state values are refused without them), and are read back on
 * {@link BeIncidentDetail}. Moving an incident to `RESOLVED` also resolves its
 * open child incidents, in the same update.
 */
export interface BeUpdateIncidentPayload {
  subject?: string;
  category?: BeIncidentCategory;
  subcategory?: BeIncidentSubcategory;
  contactType?: BeIncidentContactType;
  impact?: BeIncidentImpact;
  urgency?: BeIncidentUrgency;
  state?: BeIncidentState;
  resolutionCode?: BeIncidentResolutionCode;
  resolutionNotes?: string;
  // Reference/note fields are `nullable: true` on the documented schema — the
  // portal sends an explicit `null` to clear one (e.g. unassign an engineer),
  // as distinct from omitting the field entirely, which the BE treats as
  // "leave unchanged".
  serviceId?: string | null;
  serviceOfferingId?: string | null;
  configurationItemId?: string | null;
  assignmentGroupId?: string | null;
  assignedEngineerId?: string | null;
  /**
   * Full replacement watch list, as platform user UUIDs. An explicitly empty
   * array is meaningful and clears the watch list; omitting the key leaves it
   * unchanged. It overwrites whatever is stored, so a page working from a stale
   * copy drops watchers added since: prefer `addWatchers` / `removeWatchers`.
   * Not combinable with them.
   */
  watchList?: string[];
  /**
   * Users to add to the watch list (platform user UUIDs), applied by the backend
   * against the list stored at that moment, so concurrent changes are kept.
   * PostgreSQL data source only. May be sent with `removeWatchers` and other
   * fields.
   */
  addWatchers?: string[];
  /** Users to remove from the watch list; the counterpart of `addWatchers`. */
  removeWatchers?: string[];
  /**
   * Open outages of the incident to close in the same request as a move to
   * RESOLVED, CLOSED or CANCELLED. Every open outage must be listed or the
   * backend refuses the move (409, naming the outage). `end` is a backend
   * `YYYY-MM-DD HH:mm:ss` UTC string; omitted means now.
   */
  closeOutages?: { outageId: string; end?: string }[];
  workNotes?: string | null;
  additionalComments?: string | null;
  /** The generic parent (`work_item.parent_id`), not the parent incident. */
  parentId?: string | null;
  /** The parent incident (see {@link BeIncident.parentIncident}). The backend
   * 400s on the incident itself or one of its own descendants. */
  parentIncidentId?: string | null;
  changeRequestId?: string | null;
  problemId?: string | null;
  causedById?: string | null;
  environment?: string | null;
  /** The incident report (HTML); replaces what is stored. Write-only: the detail does not read it back. */
  incidentReport?: string;
}

/** `PATCH /incidents/{id}` response — the full updated incident. */
export interface BePatchIncidentResponse {
  message: string;
  incident: BeIncidentDetail;
}

/**
 * `field` enum accepted by an incident search's generic `filters` array —
 * mirrors the entity-service's `incidentFilterFieldSet` (see
 * `incident_filters.go`) exactly. The Incidents filter bar builds controls for
 * all of them except `madeSla`.
 */
export type BeIncidentFieldFilterField =
  | "state"
  | "assignmentGroupId"
  | "businessServiceId"
  | "createdOn"
  | "slaViolated"
  | "madeSla"
  | "productName"
  | "assignedUserId"
  /** PostgreSQL only: incident category labels, `in`. */
  | "category"
  /** PostgreSQL only: last update, `gte`/`lte`. */
  | "updatedOn";

/**
 * `op` enum accepted by an incident search's generic `filters` array,
 * independent of `field` — mirrors `incidentFilterOpSet` in
 * `incident_filters.go`. Field/op compatibility is enforced only on the
 * backend, not narrowed here.
 */
export type BeIncidentFieldFilterOp = "in" | "gte" | "lte" | "eq";

/** One entry in an incident search's generic `filters` array — same "field
 * op values" shape as {@link BeCaseFieldFilter}, scoped to incidents' own
 * field/op allow-list. */
export interface BeIncidentFieldFilter {
  field: BeIncidentFieldFilterField;
  op: BeIncidentFieldFilterOp;
  values?: string[];
}

export interface BeIncidentSearchPayload {
  filters?: {
    searchQuery?: string;
    priorities?: BeIncidentPriority[];
    /** Matches the generic parent (`work_item.parent_id`). */
    parentIds?: string[];
    /** Child incidents of these incident ids (`incident.parent_incident_id`).
     * PostgreSQL only. */
    parentIncidentIds?: string[];
    /**
     * A single incident number (e.g. "INC0090472"); matches exactly. Routed
     * as a first-class filter rather than through the free-text searchQuery
     * scan.
     */
    number?: string;
    /**
     * The generic field/op/values filter array (see {@link BeIncidentFieldFilter}).
     * This is the ONLY way to express `state`, `assignmentGroupId`,
     * `businessServiceId`, `createdOn`, `slaViolated`, `madeSla`, and
     * `productName` — the backend's `SearchIncidentsRequest.filters` has no
     * flat named keys for any of these (there used to be `slaViolated`/
     * `startCreatedDate`/`endCreatedDate`/`productNames` scalars here, but
     * the backend now rejects them as unknown fields; always route through
     * this array instead). `searchQuery`/`priorities`/`parentIds`/
     * `parentIncidentIds`/`number` above remain flat — only those five.
     */
    filters?: BeIncidentFieldFilter[];
    /** OR groups (PostgreSQL only): each branch's filters ANDed, branches OR'd. */
    anyOf?: Array<{ filters: Array<{ field: string; op: "in"; values: string[] }> }>;
    /** Only smart incidents (PostgreSQL only; the ServiceNow data source refuses it). */
    smartOnly?: boolean;
  };
  sortBy?: {
    field?: "createdOn" | "updatedOn" | "openedOn";
    order?: "asc" | "desc";
  };
  pagination?: BePagination;
  /**
   * Skip counting every matching record: the response's `total` is then -1 and
   * only the requested page is read. For callers that never show a total
   * (the quick-nav palette lists a handful of hits). Needs an entity service
   * that declares the field; it rejects unknown request fields.
   */
  skipTotal?: boolean;
}

export interface BeIncidentSearchResponse {
  incidents: BeIncident[];
  total: number;
  limit: number;
  offset: number;
}
