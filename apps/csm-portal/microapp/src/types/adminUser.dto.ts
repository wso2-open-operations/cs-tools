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

export type AdminUserType = "internal" | "customer" | "system";

/** Role names as stored by the platform. Also the values the users-list role filter sends. */
export type AdminUserRole =
  | "internal"
  | "agent"
  | "admin"
  | "commenter"
  | "external"
  | "customer"
  | "customer_admin"
  | "partner"
  | "partner_admin";

export type AdminUserSortField = "name" | "createdOn" | "updatedOn";
export type AdminUserSortOrder = "asc" | "desc";

/** User row returned by `POST /users/search`. */
export interface UserDto {
  id: string;
  userName: string;
  firstName: string;
  lastName: string;
  email: string;
  phone?: string | null;
  timezone?: string | null;
  userType: AdminUserType;
  /** Role names assigned to the user; an empty array when none. */
  roles: string[];
  createdOn: string;
  updatedOn: string;
  /** Not part of the search row today; read when a response carries it. */
  active?: boolean;
  /** Not part of the search row today; used instead of `firstName`/`lastName` when a response carries it. */
  name?: string;
}

export interface UserSearchFiltersDto {
  searchQuery?: string;
  /** Named `roleIds` (not `roles`) to match the backend contract — a role's "id" is its key
   * (e.g. "agent"), not a separate numeric identifier. Plain `string[]` rather than
   * `AdminUserRole[]` because this also carries permission-group ids (e.g. "timecard_approver" —
   * see adminUsers.ts's approver search) that aren't part of the `AdminUserRole` enum. */
  roleIds?: string[];
  active?: boolean;
}

export interface UserSearchPayloadDto {
  pagination?: {
    limit?: number;
    offset?: number;
  };
  filters?: UserSearchFiltersDto;
  sortBy?: {
    field: AdminUserSortField;
    order?: AdminUserSortOrder;
  };
}

/** Paged envelope returned by `POST /users/search`. */
export interface UserSearchResponseDto {
  users: UserDto[];
  total: number;
  limit: number;
  offset: number;
  /** Sent by the backend; derived from `offset`/`total` when missing. */
  hasMore?: boolean;
}
