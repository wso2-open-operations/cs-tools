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
// Attachments
// ---------------------------------------------------------------------------

/**
 * Entity an attachment is linked to. Attachments are no longer case-scoped:
 * the same endpoints serve change requests, deployments, and conversations.
 */
export type BeReferenceType =
  | "case"
  | "conversation"
  | "change_request"
  | "deployment"
  | "incident";

/** A attachment as returned by `POST /attachments/search`. */
export interface BeAttachment {
  id: string;
  referenceId: string;
  referenceType: BeReferenceType;
  name: string;
  /** MIME type (e.g. image/png, application/pdf). */
  type: string;
  sizeBytes: number;
  description?: string | null;
  /** Uploader, in the canonical {@link BeUserReference} shape. Null when the
   * uploader isn't resolvable. */
  createdBy: BeUserReference | null;
  createdOn: string;
  downloadUrl?: string | null;
  previewUrl?: string | null;
  /** `"deleted"` on a deleted attachment, which only an admin's list carries
   * (with {@link deletedOn} and {@link deletedBy}); `"complete"` otherwise. */
  status?: string;
  deletedOn?: string | null;
  deletedBy?: BeUserReference | null;
}

/**
 * Search payload for `POST /attachments/search`. `referenceId` + `referenceType`
 * scope the search to one entity (both required by the BE).
 */
export interface BeAttachmentSearchPayload {
  referenceId: string;
  referenceType: BeReferenceType;
  pagination?: BePagination;
  /** List the deleted attachments instead of the available ones (admin only). */
  deletedOnly?: boolean;
}

export interface BeAttachmentSearchResponse extends BeSearchResponseBase {
  attachments: BeAttachment[];
}
