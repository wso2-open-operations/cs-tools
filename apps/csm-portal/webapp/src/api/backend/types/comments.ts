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

import type { BeUserReference } from "./cases";
import type { BePagination, BeSearchResponseBase } from "./shared";

// ---------------------------------------------------------------------------
// Case comments
// ---------------------------------------------------------------------------

export type BeCaseCommentType = "work_note" | "comment" | "activity";

/** Author block embedded in a comment; the BE hydrates it from the user store. */
export interface BeCaseCommentAuthor {
  id: string;
  firstName?: string;
  lastName?: string;
  fullName?: string;
}

export interface BeCaseComment {
  id: string;
  caseId: string;
  type: BeCaseCommentType;
  /** Rich-text HTML body (sanitised at render time). */
  content: string;
  createdBy: BeCaseCommentAuthor;
  createdOn: string;
}

/** Comment types a client may create. `activity` is system-generated only. */
export type BeCreatableCommentType = Exclude<BeCaseCommentType, "activity">;

export interface BeCaseCommentCreatePayload {
  type: BeCreatableCommentType;
  /** Rich-text HTML body. */
  content: string;
  /** Post as "system". Announcement updates only; ignored elsewhere. */
  asSystem?: boolean;
}

export interface BeCaseCommentSearchPayload {
  pagination?: BePagination;
}

export interface BeCaseCommentSearchResponse extends BeSearchResponseBase {
  comments: BeCaseComment[];
}

/**
 * Comment shape returned by the generic `POST /comments/search`, which — since
 * the entity-service refactor — backs BOTH `/cases/{id}/comments/search` and
 * `/conversations/{id}/messages`. It reuses `referenceId` (the case or
 * conversation id) rather than `caseId`; the backend normalizes `type` to the
 * `BeCaseCommentType` enum (unknown SN types default to `comment`).
 *
 * `createdBy` carries the canonical {@link BeUserReference} shape; `null`
 * when the comment has no resolvable author.
 */
export interface BeComment {
  id: string;
  /** Parent reference id — the case id or conversation id per the endpoint. */
  referenceId?: string;
  /** Rich-text HTML (case comment) or Markdown (Novera chat) body. Once
   * `isDeleted` is true, this is the literal string `"[deleted]"` for a
   * non-admin internal caller, or the real (never-destroyed) content for an
   * admin — the frontend renders whatever is given here, no client-side
   * redaction. */
  content: string;
  /** Normalized comment type; `string` (not the enum) to tolerate new values. */
  type: string;
  createdOn: string;
  createdBy: BeUserReference | null;
  /** ISO timestamp of the comment's most recent edit. Present once a comment
   * has been edited at least once via `PATCH /comments/{id}`; absent on a
   * never-edited comment. */
  lastEditedOn?: string;
  /** True once the comment has been soft-deleted via `DELETE /comments/{id}`.
   * A customer-role caller never receives a soft-deleted row at all, so this
   * only ever appears for an internal caller. `omitempty` on the wire — absent
   * or false on a never-deleted comment. */
  isDeleted?: boolean;
}

export interface BeCommentSearchResponse extends BeSearchResponseBase {
  /** Optional: the backend may omit the array on an empty result. */
  comments?: BeComment[];
}

/** Body of `PATCH /comments/{id}`. */
export interface BeCommentPatchPayload {
  content: string;
}
