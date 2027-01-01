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

// ---------------------------------------------------------------------------
// Case escalations
// ---------------------------------------------------------------------------

/** Whether a `POST /cases/{id}/escalations` call raises or lowers the case's
 * escalation level. */
export type BeEscalationAction = "ESCALATE" | "DEESCALATE";

/** A compact reference to a user notified about an escalation-level change,
 * as returned inline on a {@link BeCaseEscalation}. `id` can be empty when the
 * backing data source could not resolve a platform user record for the
 * notified recipient -- match by `email` in that case. */
export interface BeCaseEscalationNotifiedUser {
  id?: string | null;
  userName: string;
  name?: string | null;
  email?: string | null;
}

/** A `{id, label}` escalation-level choice, e.g. `{id: "2", label: "EL2"}`. */
export interface BeCaseEscalationLevel {
  id: string;
  label: string;
}

/** A compact case reference, as returned inline on a {@link BeCaseEscalation}. */
export interface BeCaseEscalationCaseRef {
  id: string;
  name: string;
}

/**
 * One escalation-level change recorded against a case: either an escalate or
 * a de-escalate step, with the level it moved from and to. `currentLevel` /
 * `previousLevel` are the same raw escalation-level id space (`"0"`-`"5"`) as
 * {@link BeCaseView.escalationLevel}, via their own `id` field. ServiceNow
 * data source only.
 */
export interface BeCaseEscalation {
  id: string;
  case: BeCaseEscalationCaseRef;
  currentLevel: BeCaseEscalationLevel;
  previousLevel: BeCaseEscalationLevel;
  createdBy: string;
  createdOn: string;
  updatedOn: string;
  reason?: string | null;
  notificationSentTo?: BeCaseEscalationNotifiedUser[];
}

/** The response for `POST /cases/{id}/escalations` -- like {@link BeCaseEscalation}
 * but with no `updatedOn` (the create response doesn't carry one). */
export interface BeCreatedCaseEscalation {
  id: string;
  case: BeCaseEscalationCaseRef;
  currentLevel: BeCaseEscalationLevel;
  previousLevel: BeCaseEscalationLevel;
  createdBy: string;
  createdOn: string;
  reason?: string | null;
  notificationSentTo?: BeCaseEscalationNotifiedUser[];
}

/** Response for `GET /cases/{id}/escalations` -- the case's full escalation
 * history, newest first, plus who's authorized to de-escalate it.
 * Deliberately not `BeSearchResponseBase`: the wire response carries no
 * `offset`/`limit`/`hasMore` fields. */
export interface BeCaseEscalationSearchResponse {
  escalations: BeCaseEscalation[];
  total: number;
  /** The notified-users list of the case's most recent escalation record
   * (empty/absent when the case has never been escalated). */
  currentNotifiedUsers?: BeCaseEscalationNotifiedUser[];
  /** The leads of the case's account's CRE (ABT) team -- the only users who
   * may de-escalate the case. */
  teamLeads?: BeCaseEscalationNotifiedUser[];
  /** Users an admin named as allowed to de-escalate any case, besides the
   * team leads above. */
  deescalators?: BeCaseEscalationNotifiedUser[];
}

/** One person an admin named as allowed to de-escalate any case
 * (`GET /case-escalation-access/deescalators`). `active` is false when the
 * holder is no longer active internal staff: listed so it can be removed, but
 * it lets nobody de-escalate. */
export interface BeCaseDeescalator {
  userId: string;
  name: string;
  email: string;
  grantedBy: string;
  grantedOn: string;
  active: boolean;
}

/** Response of `GET /case-escalation-access/deescalators`. */
export interface BeCaseDeescalatorsResponse {
  deescalators: BeCaseDeescalator[];
}

/**
 * Request body for `POST /cases/{id}/escalations`. `action` defaults to
 * `"ESCALATE"` when omitted; `reason` is required when escalating and
 * optional when de-escalating (enforced server-side).
 */
export interface BeCaseEscalationCreatePayload {
  reason?: string;
  action?: BeEscalationAction;
}
