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

export type BeTimeCardState =
  | "pending"
  | "submitted"
  | "approved"
  | "rejected"
  | "processed"
  | "recalled";

export interface BeTimeCardRef {
  id: string;
  name: string;
}

export interface BeTimeCardCaseRef {
  id: string;
  name: string;
  number: string;
}

/**
 * A time card as returned by search and the mutation endpoints. Previously
 * documented as never echoing back category / issue complexity / hour
 * breakdown / lead comment, even though those are accepted on write — that
 * was wrong for issue complexity and the hour breakdown: confirmed live
 * against the real entity-service (`POST /time-cards/search`) that both come
 * back on every card, not just the one just created. `workLogComment` is also
 * echoed back — confirmed live separately. "Category" and any lead comment
 * other than {@link rejectionReason} are still write-only/unconfirmed.
 */
export interface BeTimeCardView {
  id: string;
  totalTime: number;
  /** ServiceNow rich-text HTML (same convention as the log-time form's
   * editor) — sanitize with `sanitizeRichTextHtml` before rendering. */
  workLogComment?: string;
  /**
   * The date the work was actually carried out (YYYY-MM-DD) — what the engineer
   * picked in the log form, so it can be in the past. This is the field to
   * display and to group/sort by ("the week this work happened").
   */
  workDate: string;
  /**
   * @deprecated Superseded by {@link workDate}; don't build new logic on it. It
   * currently reads the same underlying field, so the two hold the same value.
   */
  createdOn: string;
  hasBillable: boolean;
  state: BeTimeCardState;
  user?: BeTimeCardRef;
  /**
   * The approver who accepted the card — populated **only** when `state` is
   * `approved`. ServiceNow does not record who rejected a card, so this is null
   * for a `rejected` card (and for an undecided one); see {@link rejectionReason}.
   */
  approvedBy?: BeTimeCardRef | null;
  /**
   * The approver's comment when rejecting — populated **only** when `state` is
   * `rejected`, otherwise null. It's the only trace a rejection leaves: there is
   * no "rejected by" / "rejected on" field (a known backend gap).
   */
  rejectionReason?: string | null;
  project?: BeTimeCardRef;
  case?: BeTimeCardCaseRef;
  /**
   * The engineers eligible to decide this card (SN `approver_list`). Not in
   * the BFF's `openapi.yaml` (stale doc — `time-cards` responses are a raw
   * passthrough of the entity-service's `TimeCardView`, which does return
   * this), but confirmed present on the wire. Used to gate the "Review"
   * action in the UI: the backend 403s a decision from anyone not in this
   * list, regardless of team-lead status.
   */
  approvers?: BeTimeCardRef[];
  /** Per-activity whole minutes — confirmed live on `POST /time-cards/search`
   * responses, both for a just-created card and a pre-existing one. */
  timeAnalyzing?: number;
  timeSettingUp?: number;
  timeReproducingDebugging?: number;
  timeProvidingSolution?: number;
  timePatching?: number;
  /** Confirmed live on `POST /time-cards/search` responses. */
  issueComplexity?: string;
}

/**
 * `entity-service`'s `openapi.yaml` also documents a `caseId` filter here
 * (and it's genuinely implemented end-to-end, forwarded through to
 * ServiceNow) — deliberately omitted: confirmed live to be non-functional,
 * always returning `total: 0` even for a case with cards provably matching
 * that exact id. See the note on `useCaseTimeCards` in `useTimeCards.ts`
 * before re-adding it.
 */
export interface BeSearchTimeCardsFilters {
  projectIds?: string[];
  /** Only time cards logged against this case. */
  caseId?: string;
  /** Only time cards submitted by this user. */
  userId?: string;
  /** Only time cards submitted by any of these users (multi-engineer filter). */
  userIds?: string[];
  /** Only time cards this user is eligible to approve (SN `approver_list`);
   * the caller's own cards are excluded unconditionally when this is set. */
  approverId?: string;
  /** Only time cards actually approved by this user (SN `approved_by`). */
  approvedById?: string;
  /** ISO 8601 date (YYYY-MM-DD). */
  startDate?: string;
  /** ISO 8601 date (YYYY-MM-DD). */
  endDate?: string;
  states?: BeTimeCardState[];
}

export interface BeSearchTimeCardsPayload {
  filters?: BeSearchTimeCardsFilters;
  /** Defaults to updatedOn desc server-side when omitted. */
  sortBy?: { field: "workDate" | "updatedOn"; order: "asc" | "desc" };
  pagination?: BePagination;
}

export interface BeSearchTimeCardsResponse {
  timeCards: BeTimeCardView[];
  total: number;
  limit: number;
  offset: number;
}

export interface BeCreateTimeCardPayload {
  caseId: string;
  projectId: string;
  /** ISO 8601 date (YYYY-MM-DD). */
  date: string;
  /** Eligible approvers (approver_list). Must be non-empty. */
  approverIds: string[];
  isBillable?: boolean;
  issueComplexity?: string;
  workLogComment?: string;
  timeAnalyzing?: number;
  timeSettingUp?: number;
  timeReproducingDebugging?: number;
  timeProvidingSolution?: number;
  timePatching?: number;
}

/**
 * Either editable fields (no `state`), or a state transition (`state`:
 * "approved", or "rejected" with a `leadComment`) — mutually exclusive, per
 * the backend contract, and enforced server-side as submitter-only +
 * `submitted`-state-only (matches ServiceNow's own edit-in-place behavior).
 * Confirmed live: a content-fields PATCH with no `state` key persists and
 * round-trips correctly on the next search.
 */
export interface BeUpdateTimeCardPayload {
  state?: Extract<BeTimeCardState, "approved" | "rejected">;
  leadComment?: string;
  /** ISO 8601 date (YYYY-MM-DD). */
  date?: string;
  isBillable?: boolean;
  issueComplexity?: string;
  workLogComment?: string;
  timeAnalyzing?: number;
  timeSettingUp?: number;
  timeReproducingDebugging?: number;
  timeProvidingSolution?: number;
  timePatching?: number;
}

export interface BeTimeCardMutationResponse {
  message?: string;
  timeCard: BeTimeCardView;
}

export interface BeDeleteTimeCardResponse {
  message?: string;
}
