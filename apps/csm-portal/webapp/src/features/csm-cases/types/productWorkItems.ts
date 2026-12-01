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

/** Wire shapes of `GET /cases/{id}/product-work-items` and
 * `GET /product-work-items/{id}` (entity-service `ProductDiscussionSummary` /
 * `ProductDiscussionDetail`). */

export type ProductBoardStatus =
  | "OPEN"
  | "IN_PROGRESS"
  | "WAITING_ON_PRODUCT_TEAM"
  | "WAITING_ON_CS"
  | "REOPENED"
  | "RESOLVED"
  | "CLOSED"
  | "OTHER";

export type ProductLinkState = "ACTIVE" | "INACCESSIBLE" | "DELETED" | "TRANSFERRED";

export interface ProductDiscussionGitHub {
  owner: string;
  repository: string;
  issueNumber: number;
  htmlUrl?: string | null;
  state: "OPEN" | "CLOSED";
  stateReason?: string | null;
  labels?: string[];
}

export type ProductDiscussionSlaState = "NONE" | "OK" | "AT_RISK" | "PAUSED" | "MET" | "BREACHED";

/** Resolution-clock standing of a product discussion, computed by entity-service at
 * read time. Always present; `state` NONE means no clock (numbers are 0 and
 * `pausedSince` / `policyName` / `schedule` are null). */
export interface ProductDiscussionSla {
  state: ProductDiscussionSlaState;
  budgetSeconds: number;
  consumedSeconds: number;
  remainingSeconds: number;
  percentage: number;
  running: boolean;
  pausedSince?: string | null;
  priority?: string | null;
  policyName?: string | null;
  schedule?: string | null;
  /** When the clock started; absent on an older backend. */
  startOn?: string | null;
  /** When the clock stopped (the issue closed); null while it is running. */
  endOn?: string | null;
}

/** One active case link of a product discussion; the originating case comes first. */
export interface ProductDiscussionLinkedCase {
  id: string;
  number: string;
  linkSource: "CREATION" | "MANUAL" | "BACKFILL";
  linkedOn?: string | null;
  originating: boolean;
}

export interface ProductDiscussionSummary {
  id: string;
  number: string;
  title: string;
  github: ProductDiscussionGitHub;
  boardStatus?: ProductBoardStatus | null;
  boardStatusRaw?: string | null;
  priority?: string | null;
  category?: string | null;
  case?: { id: string; number: string } | null;
  linkSource?: "CREATION" | "MANUAL" | "BACKFILL" | null;
  linkedOn?: string | null;
  /** Every active case link, originating first. Absent on an older backend. */
  linkedCases?: ProductDiscussionLinkedCase[];
  /** True when the issue is resolved or closed (cannot be linked any more). */
  resolvedOrClosed?: boolean;
  lastActivityOn?: string | null;
  linkState: ProductLinkState;
  /** Resolution-clock standing (P0 has no resolution clock; a Feature Request has no SLA). */
  sla?: ProductDiscussionSla | null;
  /** Response (P0) or Acknowledgement (P1-P3) clock standing, same shape as `sla`;
   * met by the first non-bot comment on GitHub. State NONE when there is no clock.
   * Absent on an older backend. */
  responseSla?: ProductDiscussionSla | null;
  /** True when the issue sits in a board column outside the standard set
   * (`boardStatus` OTHER; `boardStatusRaw` is the column name). */
  nonStandardColumn?: boolean;
}

export interface ProductDiscussionListResponse {
  items?: ProductDiscussionSummary[];
}

export type ProductDiscussionSearchSort = "created" | "pausedSince" | "slaPercentage";

/** Body of `POST /product-work-items/search`. */
export interface ProductDiscussionSearchRequest {
  filters: {
    query?: string;
    owner?: string;
    repository?: string;
    caseId?: string;
    boardStatuses?: ProductBoardStatus[];
    mine?: boolean;
    sort?: ProductDiscussionSearchSort;
  };
  pagination?: { limit: number; offset: number };
}

export interface ProductDiscussionSearchResponse {
  items?: ProductDiscussionSummary[];
  total?: number;
  limit?: number;
  offset?: number;
}

/** One comment as the timeline renders it. Built from `ProductDiscussionContentComment`
 * (delivered, on GitHub) or `ProductDiscussionPendingComment` (portal comment not on
 * GitHub yet); the wire shapes carry no such object. */
export interface ProductDiscussionComment {
  /** The GitHub comment id as text for a delivered comment; the command id for a pending one. */
  id: string;
  author: string;
  body: string;
  createdOn: string;
  origin?: "PORTAL" | "GITHUB" | null;
  githubCommentId?: number | null;
  authorLogin?: string | null;
  /** Portal-origin comments only: whether GitHub has it yet. null for a GitHub comment. */
  delivery?: "PENDING" | "DELIVERED" | "FAILED" | "CANCELLED" | null;
  commandId?: string | null;
  /** When the comment was last edited on GitHub. */
  lastEditedOn?: string | null;
  /** True for a portal comment shown from the pending list (or kept after delivery until
   * the content carries it): it is listed after the delivered comments. */
  awaitingGithub?: boolean;
}

/** A portal comment that is not on GitHub yet (`pendingComments` of the detail). */
export interface ProductDiscussionPendingComment {
  commandId: string;
  /** The user's own text. */
  body: string;
  author: string;
  createdOn: string;
  /** CANCELLED: the comment will not be sent (shown as "Not sent"). */
  status: "PENDING" | "FAILED" | "CANCELLED";
}

export type ProductCommandKind = "ADD_COMMENT" | "SET_BOARD_STATUS" | "SET_STATE";
export type ProductCommandStatus = "PENDING" | "DELIVERED" | "FAILED" | "CANCELLED";

/** A queued write to GitHub (`GitHubCommand` in entity-service). */
export interface ProductGitHubCommand {
  id: string;
  kind: ProductCommandKind;
  status: ProductCommandStatus;
  attempts: number;
  nextAttemptOn?: string | null;
  lastError?: string | null;
  requestedBy: string;
  createdOn: string;
  deliveredOn?: string | null;
  /** ADD_COMMENT only: the GitHub comment id once delivered. */
  githubCommentId?: number;
  targetStatus?: string | null;
  /** SET_STATE only: the state the command asks GitHub for; absent means close. */
  targetState?: "OPEN" | "CLOSED" | null;
}

/** 202 of `POST /product-work-items/{id}/comments`. `pendingComment` is absent when the request
 * was a replay of a comment that is already delivered. */
export interface ProductAddCommentResponse {
  pendingComment?: ProductDiscussionPendingComment | null;
  command: ProductGitHubCommand;
}

export interface ProductCommandResponse {
  command: ProductGitHubCommand;
}

export interface ProductDiscussionStatusEvent {
  id: string;
  fromStatus?: string | null;
  toStatus: string;
  waitsOn?: "CS" | "PRODUCT_TEAM" | "CUSTOMER" | "NOBODY";
  occurredOn: string;
  actor?: string | null;
  source: "WEBHOOK" | "RECONCILE" | "BACKFILL" | "PORTAL";
  rawStatus?: string | null;
}

/** Facts parsed from the GitHub issue body by entity-service; every field is
 * null when the body did not carry it. Untrusted text, render as plain text. */
export interface ProductDiscussionInfo {
  /** Combined product and version label, e.g. `wso2is-6.1.0`. */
  product: string | null;
  updateLevel: string | null;
  wso2CaseId: string | null;
  caseNumber: string | null;
  publicGitIssue: string | null;
  abtTeam: string | null;
  openedBy: string | null;
}

/** One comment of `GET /product-work-items/{id}/content`, read live from GitHub. */
export interface ProductDiscussionContentComment {
  githubCommentId: number;
  /** GitHub Markdown; untrusted. */
  body: string;
  createdOn: string;
  lastEditedOn: string | null;
  origin: "PORTAL" | "GITHUB";
  /** GitHub login (GITHUB origin). */
  authorLogin: string | null;
  /** The portal user's e-mail (PORTAL origin). */
  author: string | null;
  commandId: string | null;
}

/** `GET /product-work-items/{id}/content`: what lives on GitHub, read live (about a second,
 * can fail with 503 `github_unavailable`). */
export interface ProductDiscussionContent {
  /** The GitHub issue body. Untrusted GitHub Markdown, rendered as sanitized Markdown
   * (markdown-it html:false + sanitizeRichTextHtml), never as raw HTML. */
  description: string | null;
  descriptionEditedOn: string | null;
  issueInfo: ProductDiscussionInfo | null;
  /** Oldest first. */
  conversation: ProductDiscussionContentComment[];
  conversationTotal: number;
  /** True when `conversationTotal` is more than `conversation` holds (the newest 100 are returned). */
  conversationTruncated: boolean;
  fetchedOn: string;
  /** True when GitHub could not be reached and this is the last copy the server had. */
  stale: boolean;
  /** Set by the client (never sent by the server): when the request that returned this started
   * (epoch ms). Lets a retained pending comment be dropped by a read that began after its delivery. */
  clientRequestedAt?: number;
}

export interface ProductDiscussionDetail extends ProductDiscussionSummary {
  openedByEmail?: string | null;
  abtTeam?: string | null;
  publicIssueUrl?: string | null;
  createdOn?: string;
  lastSyncedOn?: string | null;
  /** Portal comments GitHub does not have yet. Absent on an older backend. */
  pendingComments?: ProductDiscussionPendingComment[];
  statusHistory?: ProductDiscussionStatusEvent[];
  /** Every PENDING or FAILED command plus the 10 newest others, newest first. */
  commands?: ProductGitHubCommand[];
  /** Set by the client (never sent by the server): when this response arrived (epoch ms). */
  clientReceivedAt?: number;
}
