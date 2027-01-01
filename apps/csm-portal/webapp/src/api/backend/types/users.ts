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

import type { BePagination, BeSearchResponseBase } from "./shared";

// ---------------------------------------------------------------------------
// Users
// ---------------------------------------------------------------------------

export type BeUserType = "internal" | "customer";

export interface BeUser {
  id?: string;
  userName?: string;
  firstName?: string;
  lastName?: string;
  email?: string;
  phone?: string;
  timezone?: string;
  userType?: BeUserType;
  createdAt?: string;
  updatedAt?: string;
}

/**
 * `POST /users` request body. At least one of firstName/lastName is
 * required. `roles` is accepted by the backend and, beyond the allow-list
 * check every role goes through, is also how `AddUserDialog.tsx` sets the
 * new user's type: entity-service derives `user_type` from role membership
 * (no plain settable column exists), so sending `["internal"]`/`["external"]`
 * is what resolves it to INTERNAL/EXTERNAL — see that service's own
 * `user_service.go` doc comment on `recompute_user_type`.
 */
export interface BeCreateUserPayload {
  firstName?: string;
  lastName?: string;
  email: string;
  roles?: string[];
  /**
   * Portal role keys (see `GET /roles/grantable`) to additionally grant via
   * SCIM once the user is created — admin-only, same as this whole endpoint.
   * Distinct from `roles` above: this never reaches entity-service, it only
   * controls which identity-provider role(s) the new user is added to.
   */
  grantRoles?: string[];
}

/** One portal role key `GET /roles/grantable` reports as grantable in this
 * deployment — pass `key` back in `BeCreateUserPayload.grantRoles`. */
export interface BeGrantableRole {
  key: string;
}

export interface BeGrantableRolesResponse {
  roles: BeGrantableRole[];
}

/** `PATCH /users/{id}/roles` request body — the changes to make to an
 * already-existing user's portal roles, as role keys (see `GET
 * /roles/grantable`). A role named in neither list is left alone; at least one
 * key is required overall, and none may be in both lists. */
export interface BePatchUserRolesPayload {
  add?: string[];
  remove?: string[];
}

/** `PATCH /users/{id}/roles` response. `added` and `removed` are always
 * present (empty arrays, never `null`); `failed` lists the keys whose change
 * was not made, from either list, and is omitted entirely on full success
 * rather than sent as an empty array. */
export interface BePatchUserRolesResponse {
  added: string[];
  removed: string[];
  failed?: string[];
}

export interface BeUserSearchFilters {
  /** Case-insensitive match against username and email. */
  searchQuery?: string;
  /** Filter by one or more role keys, as returned by `/roles/search`. Backing
   * data source only. */
  roleIds?: string[];
  /** Restrict to specific users. Intersects with the other filters and lifts
   * the active-only default. Backing data source only. */
  userIds?: string[];
  /** Restrict to members of these groups (group UUIDs). Backing data source
   * only. */
  groupIds?: string[];
  /** Restrict to members of these teams, by team registry key. Backing data
   * source only. */
  teamIds?: string[];
  /** Exact match. */
  userNames?: string[];
  /** Exact match. */
  emails?: string[];
  /** When set, restricts results to active or inactive users. Backing data
   * source only. */
  active?: boolean | null;
}

export interface BeUserSearchPayload {
  pagination?: BePagination;
  filters?: BeUserSearchFilters;
}

export interface BeUserSearchResponse extends BeSearchResponseBase {
  users: BeUser[];
}

/** `PATCH /users/{id}` request body — both fields optional, at least one
 * required. See `apps/csm-portal/backend`'s own CLAUDE.md: restricted to
 * cs_engineer/admin, for updating someone else's profile by id.
 *
 * makeInternal is narrower: admin-only, and only for a @wso2.com target --
 * true grants the "internal" role and revokes the external-side role set,
 * the only way to actually change the backend's user_type. Combinable with
 * timeZone/phone in the same call, or sent alone.
 *
 * active is admin-only too: true activates, false deactivates the user. The
 * backend refuses an admin deactivating their own account. */
export interface BeUpdateUserPayload {
  timeZone?: string;
  phone?: string;
  makeInternal?: boolean;
  active?: boolean;
}

// ---------------------------------------------------------------------------
// Users
// ---------------------------------------------------------------------------

/**
 * Minimal shape read out of `POST /users/search`'s response for the
 * email-to-id resolution lookup (see `useResolvedUserId`). The full response
 * is a `oneOf` (postgres `User` vs ServiceNow `SnUser` — see
 * `features/csm-users/types/csmUsers.ts`), but `id`/`email` are common to
 * both and are all this lookup reads.
 */
export interface BeUserSearchByEmailResponse {
  users?: Array<{ id: string; email: string }>;
}
