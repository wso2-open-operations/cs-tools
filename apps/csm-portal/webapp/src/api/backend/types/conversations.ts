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

import type { BeEntityRef, BeUserReference } from "./cases";
import type { BePagination } from "./shared";

// ---------------------------------------------------------------------------
// Conversations (Novera chat sessions)
// ---------------------------------------------------------------------------

export type BeConversationState =
  | "OPEN"
  | "ACTIVE"
  | "RESOLVED"
  | "CONVERTED"
  | "ABANDONED"
  | "CLOSED";

/**
 * A chat session as returned by `POST /conversations/search` — the ServiceNow
 * "conversation" record a case may originate from. `id`/`number`/`state` are
 * nullable on the wire (a conversation that never resolved to a real SN
 * record can have gaps); `case` is null for a chat that never became a case.
 *
 * `createdBy` carries the canonical {@link BeUserReference} shape, same as
 * case `createdBy`. Known limitation specific to conversations: the upstream
 * data only carries a single identity string for the initiator, so only ONE
 * of `email`/`name` is usually populated (never both) — unlike cases, which
 * usually have both. `null` when the initiator has no resolvable identity.
 */
export interface BeConversationView {
  id: string | null;
  number: string | null;
  initialMessage: string | null;
  messageCount: number;
  project: BeEntityRef | null;
  case: BeEntityRef | null;
  state: BeConversationState | null;
  createdOn: string;
  createdBy: BeUserReference | null;
}

export interface BeSearchConversationsFilters {
  projectIds?: string[];
  states?: BeConversationState[];
  /** Free-text search across the conversation (matches the same fields the
   * data source indexes for it — number, initiator, initial message). */
  searchQuery?: string;
  /** A single conversation number (e.g. "CHAT0000012345"), matched exactly —
   * a first-class indexed filter rather than the free-text `searchQuery`
   * scan. See `classifyConversationQuery`. */
  number?: string;
  /** When `true`, scopes results to conversations initiated by the
   * signed-in user. */
  createdByMe?: boolean;
  /** Filter to conversations initiated by any of these email addresses. */
  createdBy?: string[];
}

export interface BeSearchConversationsPayload {
  filters?: BeSearchConversationsFilters;
  sortBy?: { field: "createdOn" | "updatedOn"; order: "asc" | "desc" };
  pagination?: BePagination;
  /**
   * Skip counting every matching record: the response's `total` is then -1 and
   * only the requested page is read. For callers that never show a total
   * (the quick-nav palette lists a handful of hits). Needs an entity service
   * that declares the field; it rejects unknown request fields.
   */
  skipTotal?: boolean;
}

/** No `hasMore` on this response (unlike {@link BeSearchResponseBase}) —
 * `total` is the only continuation signal the entity service gives here. */
export interface BeSearchConversationsResponse {
  conversations: BeConversationView[];
  total: number;
  limit: number;
  offset: number;
}
