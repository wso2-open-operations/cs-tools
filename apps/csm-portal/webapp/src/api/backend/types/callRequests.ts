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
// Call requests
// ---------------------------------------------------------------------------

/**
 * State of a call request. `id` may be an integer or string (per the OpenAPI
 * spec -- treat it as opaque and use `label` for display). `label` is the
 * human-readable state name.
 */
export interface BeCallRequestState {
  id: number | string;
  label?: string;
}

/**
 * The 8 state keys that `SearchCallRequestsPayload.filters.states` and
 * `UpdateCallRequestPayload.state` accept as plain string enums.
 */
export type BeCallRequestStateKey =
  | "pending_on_customer"
  | "pending_on_wso2"
  | "scheduled"
  | "customer_rejected"
  | "wso2_rejected"
  | "canceled"
  | "notes_pending"
  | "concluded";

/** A call request list/detail item returned by `POST /cases/{id}/call-requests/search`. */
export interface BeCallRequestView {
  id: string;
  number?: string;
  case?: {
    id: string;
    name?: string;
    number?: string;
  };
  reason?: string;
  preferredTimes?: string[];
  durationMin?: number;
  scheduleTime?: string;
  meetingLink?: string;
  createdOn?: string;
  updatedOn?: string;
  state?: BeCallRequestState;
  cancellationReason?: string;
  /** Agent (or team) assigned to run the call, once scheduled. */
  assignee?: string;
  /** Call notes recorded after the call concludes. */
  notes?: string;
  /** Follow-up plan recorded alongside the call notes. */
  plan?: string;
  /** Attendee list recorded alongside the call notes. */
  attendees?: string;
  /** Action items recorded alongside the call notes. */
  actionItems?: string;
  /** Actual call duration in minutes, recorded alongside the call notes. */
  actualDurationMin?: number;
}

/** `POST /cases/{id}/call-requests` request body. */
export interface BeCreateCallRequestPayload {
  reason: string;
  /** One or more preferred UTC datetimes (ISO strings). */
  utcTimes: string[];
  /** Duration of the call in minutes (min 1). */
  durationInMinutes: number;
}

/** `POST /cases/{id}/call-requests` response. */
export interface BeCreateCallRequestResponse {
  message?: string;
  callRequest?: {
    id: string;
    createdOn?: string;
    createdBy?: string;
    state?: BeCallRequestState;
  };
}

/** `POST /cases/{id}/call-requests/search` request body. */
export interface BeSearchCallRequestsPayload {
  filters?: {
    states?: BeCallRequestStateKey[];
  };
  pagination?: {
    offset?: number;
    /** Default 20, max 100. */
    limit?: number;
  };
}

/** `POST /cases/{id}/call-requests/search` response. */
export interface BeSearchCallRequestsResponse {
  callRequests: BeCallRequestView[];
  total: number;
  offset: number;
  limit: number;
}

/**
 * `PATCH /cases/{caseId}/call-requests/{callRequestId}` request body.
 * `state` selects the transition; the optional fields below are interpreted
 * according to the target `state`:
 * - `scheduled` (agent schedule/reschedule): `meetingDate` + `durationInMinutes`
 *   required, `assignee` optional.
 * - `wso2_rejected` (agent reject) / `canceled`: `cancellationReason` optional
 *   (used as the reject/cancel reason).
 * - `concluded`: agent "send call notes" supplies `notes` (plus optional
 *   `plan`/`attendees`/`actionItems`/`actualDurationMin`); agent "mark as
 *   completed" sends no notes at all.
 * - `pending_on_wso2` (reschedule request back to the customer): `utcTimes` +
 *   `durationInMinutes`.
 */
export interface BeUpdateCallRequestPayload {
  state: BeCallRequestStateKey;
  /** Used as the reject/cancellation reason for `wso2_rejected`/`canceled`. */
  cancellationReason?: string;
  /** Updated preferred UTC datetimes (used when `state` is `pending_on_wso2`). */
  utcTimes?: string[];
  /** Updated duration in minutes (min 1); used for `pending_on_wso2`/`scheduled`. */
  durationInMinutes?: number;
  /** UTC datetime (ISO string) the call is scheduled for; required for `scheduled`. */
  meetingDate?: string;
  /** Agent (or team) assigned to run the call; used for `scheduled`. */
  assignee?: string;
  /** Call notes for `concluded`. Optional: "Mark as completed" concludes a call
   * with none (the backend then only accepts it for a scheduled / notes-pending
   * call); "Send call notes" always supplies them. */
  notes?: string;
  /** Follow-up plan recorded alongside the call notes; used for `concluded`. */
  plan?: string;
  /** Attendee list recorded alongside the call notes; used for `concluded`. */
  attendees?: string;
  /** Action items recorded alongside the call notes; used for `concluded`. */
  actionItems?: string;
  /** Actual call duration in minutes; used for `concluded`. */
  actualDurationMin?: number;
}

/** `PATCH /cases/{caseId}/call-requests/{callRequestId}` response. */
export interface BeUpdateCallRequestResponse {
  message?: string;
  callRequest?: {
    id: string;
    updatedOn?: string;
    updatedBy?: string;
  };
}
