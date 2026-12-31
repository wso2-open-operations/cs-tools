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

import type { BePagination } from "./shared";

// ---------------------------------------------------------------------------
// Outages (ServiceNow data source only, `cmdb_ci_outage`). Seven resources —
// see `entity-service/internal/domain/entity.go`'s "Outages" section, which
// this mirrors field-for-field since the BFF is a raw passthrough here.
// `status` is always derived (never stored/sent): `in_progress` while `end`
// is unset, `resolved` once it is. Closing an outage is `PATCH { end: … }` —
// there is no separate close verb or state field.
// ---------------------------------------------------------------------------

export type BeOutageType = "outage" | "degradation" | "planned";

export type BeOutageStatus = "in_progress" | "resolved";

export type BeOutageCommunicationChannel = "external" | "internal" | "additional";

export type BeOutageSortField = "begin" | "end" | "number" | "createdOn" | "updatedOn";

export type BeOutageSortOrder = "asc" | "desc";

/**
 * A configuration item as seen from an outage. `className` is carried
 * alongside `id`/`name` because whether an outage is publicly visible
 * depends on the CI's class (only `service_offering` is linkable at all) —
 * see {@link BeOutage.publishesToStatusPage}.
 */
export interface BeOutageConfigurationItemRef {
  id: string;
  name: string;
  className: string;
}

export interface BeOutageIncidentRef {
  id: string;
  number: string;
  shortDescription: string;
  state: string | null;
}

/**
 * The full outage representation returned on create, update and search.
 * `publishesToStatusPage`/`statusPageCloud` are computed by the backing data
 * source, never stored — they are the single most important fields here:
 * the only thing that makes an outage's communications public is which CI it
 * points at. Always render them, and warn the user about publication
 * *before* save using `BeOutageMetadataResponse.statusPageClouds` — after a
 * `409` is too late.
 */
export interface BeOutage {
  id: string;
  number: string;
  type: BeOutageType | string | null;
  status: BeOutageStatus | string | null;
  /** Raw backend timestamp, `YYYY-MM-DD HH:mm:ss` UTC. */
  begin: string;
  /** `null` while the outage is ongoing. */
  end: string | null;
  /** Derived; `null` only if not yet computable. */
  duration: string | null;
  shortDescription: string;
  configurationItem: BeOutageConfigurationItemRef | null;
  incident: BeOutageIncidentRef | null;
  /** Maintained by the backing data source's own business rules; can be `null`, not just empty. */
  affectedConfigurationItems: BeOutageConfigurationItemRef[] | null;
  publishesToStatusPage: boolean;
  statusPageCloud: string | null;
  /** Opt-in for the internal-stakeholder notification email. */
  notifyInternalStakeholders?: boolean;
  /** Opt-in for the SRE outage-communication email. */
  outageCommunication?: boolean;
  /** "Impact:" line of the outage-communication email. */
  impact?: string | null;
  /** "Current Status:" line of the outage-communication email. */
  state?: string | null;
  createdOn: string;
  createdBy: string;
  updatedOn: string;
  updatedBy: string;
}

export interface BeOutageCommunicationCounts {
  external: number;
  internal: number;
  additional: number;
}

/** `GET /outages/{id}` response — the full outage plus per-channel counts. */
export interface BeOutageDetail extends BeOutage {
  communicationCounts: BeOutageCommunicationCounts;
}

/**
 * `POST /outages` body. `type`, `begin` and `shortDescription` are required.
 * `end` is intentionally omittable — an open-ended create is the normal
 * case; close later with a PATCH. `acknowledgePublicPublication` is required
 * only when `configurationItemId` resolves to a monitored cloud (a `409`
 * names the cloud if it's missing) — check
 * `BeOutageMetadataResponse.statusPageClouds` client-side first so the
 * checkbox can be surfaced proactively instead of reactively.
 */
export interface BeCreateOutagePayload {
  type: BeOutageType;
  /** `YYYY-MM-DD HH:mm:ss` UTC (ISO-8601 also accepted by the backend). */
  begin: string;
  /** Omit for an open/ongoing outage. */
  end?: string;
  shortDescription: string;
  configurationItemId?: string;
  incidentId?: string;
  /** Seeds the PUBLIC communications journal. */
  externalCommunication?: string;
  internalCommunication?: string;
  acknowledgePublicPublication?: boolean;
  notifyInternalStakeholders?: boolean;
  outageCommunication?: boolean;
  impact?: string;
  state?: string;
  /** Service offerings this outage also affects (ServiceNow Affected CIs). On
   *  PATCH the list replaces the whole set; [] clears it. */
  affectedConfigurationItemIds?: string[];
}

/** `POST /outages` response. */
export interface BeCreateOutageResponse {
  message: string;
  outage: BeOutage;
}

/**
 * `PATCH /outages/{id}` body. At least one field required. `end` is
 * genuinely tri-state on the wire — omit to leave unchanged, send `null` to
 * reopen a closed outage, send a value to close (or move) it — so it must
 * always be sent as an explicit key when the caller means to touch it, never
 * defaulted away by `JSON.stringify` dropping `undefined`.
 */
export interface BePatchOutagePayload {
  type?: BeOutageType;
  begin?: string;
  end?: string | null;
  shortDescription?: string;
  configurationItemId?: string | null;
  incidentId?: string | null;
  acknowledgePublicPublication?: boolean;
  notifyInternalStakeholders?: boolean;
  outageCommunication?: boolean;
  /** An empty string clears it. */
  impact?: string;
  /** An empty string clears it. */
  state?: string;
  /** Service offerings this outage also affects (ServiceNow Affected CIs). On
   *  PATCH the list replaces the whole set; [] clears it. */
  affectedConfigurationItemIds?: string[];
}

/** `PATCH /outages/{id}` response. */
export interface BePatchOutageResponse {
  message: string;
  outage: BeOutage;
}

export interface BeSearchOutagesFilters {
  types?: BeOutageType[];
  statuses?: BeOutageStatus[];
  configurationItemIds?: string[];
  incidentIds?: string[];
  /** UTC bound; defaults to six months back when omitted (see
   * `BeSearchOutagesResponse.beginFromDefaulted`). */
  beginFrom?: string;
  beginTo?: string;
  publishedOnly?: boolean;
  searchTerm?: string;
}

export interface BeSearchOutagesPayload {
  filters?: BeSearchOutagesFilters;
  sortBy?: { field: BeOutageSortField; order: BeOutageSortOrder };
  pagination?: BePagination;
}

/**
 * Paginated outage search result. `appliedBeginFrom`/`beginFromDefaulted`
 * report what bound was actually used so the list never has to guess whether
 * an implicit six-month default was applied.
 */
export interface BeSearchOutagesResponse {
  outages: BeOutage[];
  total: number;
  limit: number;
  offset: number;
  appliedBeginFrom: string;
  beginFromDefaulted: boolean;
}

export interface BeAddOutageCommunicationPayload {
  channel: BeOutageCommunicationChannel;
  body: string;
  /** Required by the backend (409 otherwise) only for an external entry on an
   *  outage that publishes to the status page; omit it everywhere else. */
  acknowledgePublicPublication?: boolean;
}

/** A single communication journal entry. `isPublic` is true only for the
 * `external` channel — those entries are echoed verbatim on the public
 * status page when the outage publishes. */
export interface BeOutageCommunication {
  id: string;
  channel: BeOutageCommunicationChannel;
  body: string;
  isPublic: boolean;
  createdOn: string;
  createdBy: string;
}

export interface BeAddOutageCommunicationResponse {
  message: string;
  communication: BeOutageCommunication;
}

export interface BeSearchOutageCommunicationsPayload {
  channels?: BeOutageCommunicationChannel[];
  pagination?: BePagination;
}

export interface BeSearchOutageCommunicationsResponse {
  communications: BeOutageCommunication[];
  total: number;
  limit: number;
  offset: number;
}

export interface BeOutageChoice {
  value: string;
  label: string;
}

export interface BeOutageCommunicationChannelMeta {
  value: BeOutageCommunicationChannel | string;
  label: string;
  isPublic: boolean;
}

/**
 * `GET /outages/metadata` response — the live choice lists needed to render
 * an outage create/edit form, including the monitored-cloud list
 * (`statusPageClouds`) so the caller can warn about public visibility
 * *before* a save rather than after a `409`.
 */
export interface BeOutageMetadataResponse {
  types: BeOutageChoice[];
  statuses: BeOutageChoice[];
  communicationChannels: BeOutageCommunicationChannelMeta[];
  statusPageClouds: string[];
}
