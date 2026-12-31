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

/** One active member of a group (`GET /groups/{id}`). */
export interface BeGroupMember {
  /** The member's user id. */
  id: string;
  name: string;
  email?: string | null;
  /** INTERNAL, EXTERNAL, ... ; null when unset. */
  userType?: string | null;
  /** `"lead"` when the user leads the group, else `"member"`. */
  role?: "member" | "lead" | string | null;
}

/** `GET /groups/{id}` response: a group and its active members (name order). */
export interface BeGroupDetail {
  id: string;
  name: string;
  description?: string | null;
  /** The group email. */
  email?: string | null;
  manager?: { id: string; name: string } | null;
  members: BeGroupMember[];
  /** Number of members. */
  total: number;
}

// ---------------------------------------------------------------------------
// Change-request reference lookups (ServiceNow CMDB — groups, IT services,
// service offerings, configuration items). Each search response carries no
// `hasMore` (same as change requests), so these don't extend
// BeSearchResponseBase.
// ---------------------------------------------------------------------------

/** `GET /attachments/limits`: the sizes entity-service enforces. */
export interface BeAttachmentLimits {
  /** Largest single attachment, in bytes. */
  maxFileBytes: number;
  /** Most inline-image bytes in one comment or description, and the largest single image. */
  maxInlineImagesTotalBytes: number;
  /** Files above this many bytes are downloaded straight from storage; 0 when direct transfers are off. */
  directTransferThresholdBytes: number;
}

export interface BeGroup {
  id: string;
  name: string;
  active: boolean;
  parent?: BeEntityRef | null;
}

export interface BeGroupSearchPayload {
  filters?: {
    searchQuery?: string;
    /** Only groups that are the support group of at least one service — the
     * groups an incident may be assigned to on create. Omitted (not `false`)
     * when unset, so older callers send the same body as before. */
    supportGroupsOnly?: boolean;
    /** Only the extra groups an incident may be assigned to besides the
     * support groups (the security operations group). Wins over
     * `supportGroupsOnly`. Omitted when unset. */
    incidentExtraGroupsOnly?: boolean;
  };
  pagination: BePagination;
}

export interface BeGroupSearchResponse {
  groups: BeGroup[];
  total: number;
  limit: number;
  offset: number;
}

// ---------------------------------------------------------------------------
// Roles & teams — the platform's own directory catalogues (`/roles/search`,
// `/teams/search`). Unlike `BeGroup` above, which is a live query against the
// backing data source's assignment groups, these two are curated vocabularies:
// `/roles/search` is the set of assignable role keys that
// `UserSearchFilters.roleIds` accepts, and `/teams/search` is the team
// registry. A team's `id` is its registry key (e.g. "alpha"), not a UUID —
// registry keys are stable across environments, whereas the backing group's id
// is not, which is why the key is what this API exposes.
// ---------------------------------------------------------------------------

export interface BeRole {
  id: string;
  name: string;
}

export interface BeRoleSearchPayload {
  filters?: { searchQuery?: string };
  pagination?: BePagination;
}

export interface BeRoleSearchResponse {
  roles: BeRole[];
  total: number;
  limit: number;
  offset: number;
}

export interface BeTeam {
  /** Registry team key, e.g. "alpha" — not the backing group's UUID. */
  id: string;
  name: string;
  family?: string;
  /** The backing CRE (Customer Renewal & Expansion) group's id, reformatted
   * as this platform's UUID — present only when the deployment's team
   * registry has one configured for this team. This is the id a `creTeam`
   * case filter entry actually needs (see
   * `BE_CURRENT_USER_FILTER_PLACEHOLDER`-style team filter substitution in
   * `teamFilterPlaceholder.ts`) — never `id` above, which is just the
   * registry key. */
  creGroupId?: string;
  /** The backing SRE (Site Reliability Engineering) group's id, reformatted
   * as this platform's UUID — present only when the deployment's team
   * registry has one configured for this team. This is the id an `sreTeam`
   * case filter entry actually needs — never `id` above, which is just the
   * registry key. */
  sreGroupId?: string;
}

export interface BeTeamSearchPayload {
  filters?: { searchQuery?: string };
  pagination?: BePagination;
}

/** One row of `GET /teams/{id}/members` — the team's real CRE/SRE roster
 * (role "lead"/"member"), not the registry entry `BeTeam` above describes. */
export interface BeTeamMember {
  name: string;
  email: string;
  role: string;
}

/** `GET`/`PATCH /teams/{id}` response — the team's own id/name/type plus its
 * configured Google Chat space link, `null` when unset. A single generic
 * team resource (mirroring `GET /users/{id}`) rather than a
 * dedicated `/teams/{id}/chat-webhook` shape — `chatWebhookUrl` is the only
 * settable field today. */
export interface BeTeamDetail {
  id: string;
  name: string;
  type: string;
  chatWebhookUrl: string | null;
}

/** `PATCH /teams/{id}` request body. `chatWebhookUrl` is the only settable
 * field today and is required. */
export interface BeUpdateTeamPayload {
  chatWebhookUrl: string;
}

export interface BeAssignTeamLeadPayload {
  userId: string;
}

export interface BeTeamSearchResponse {
  teams: BeTeam[];
  total: number;
  limit: number;
  offset: number;
}
