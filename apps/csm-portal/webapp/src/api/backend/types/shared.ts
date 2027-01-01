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
// Shared
// ---------------------------------------------------------------------------

export interface BePagination {
  /** Zero-based offset. */
  offset?: number;
  /** Page size; capped per endpoint (typically 100). */
  limit?: number;
}

export interface BeErrorPayload {
  /** The reason, worded for people: it can change, so never branch on it. */
  message?: string;
  /**
   * The stable machine-readable name of the refusal, when the backend names it
   * (e.g. `change_request_approval_not_pending`): what a client may branch on.
   * Absent for a refusal that has none, and for an older backend. Kept on
   * {@link BackendApiError.payload}. The change request page branches on the codes of the
   * answers to a proposed time (`ChangeRequestErrorCode` in `csm-operations/utils/changeRequests.ts`);
   * every other caller keys on the status.
   */
  errorCode?: string;
}

export interface BeSearchResponseBase {
  /** Matching records, or -1 when the request set `skipTotal` and the count was
   * skipped (not counted, not a lower bound: never display it). The ServiceNow
   * data source and a grouped case search ignore `skipTotal` and report their own
   * total, so only treat -1 as "no total", never the reverse. */
  total: number;
  limit: number;
  offset: number;
  hasMore: boolean;
}
