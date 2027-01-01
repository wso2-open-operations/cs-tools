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
// Case activities (unified comment / attachment / field-change stream)
// ---------------------------------------------------------------------------

/** One field changed within a single audited save-transaction. */
export interface BeFieldChange {
  /** Wire field name (e.g. `state`, `priority`, `assignedEngineer`). */
  field: string;
  /** Human-readable label for the field (e.g. "State", "Severity"). */
  fieldLabel: string;
  /** Absent/empty when the field was previously unset. */
  previousValue?: string;
  /** Absent/empty when the field was cleared. */
  newValue?: string;
}

export type BeCaseActivityType = "comment" | "attachment" | "field_change";

/**
 * One entry from `POST /cases/{id}/activities/search`. Shared fields are
 * present on every entry regardless of `type`; `changes` is populated only
 * for `type === "field_change"`. This endpoint intentionally excludes work
 * notes — the comments/work-notes feed continues to read from
 * `/cases/{id}/comments/search` (see {@link BeComment}).
 */
export interface BeCaseActivityEntry {
  id: string;
  type: BeCaseActivityType;
  content?: string;
  createdOn: string;
  createdByFirstName?: string;
  createdByLastName?: string;
  /** Canonical reference to the actor, `id` always null here. Its `name`
   * field is the actor's full display name; `createdByFirstName`/
   * `createdByLastName` remain separate because a full name cannot be split
   * back into them reliably. See {@link BeUserReference}. */
  createdBy?: BeUserReference | null;
  /** Only present on `type === "field_change"` entries. */
  changes?: BeFieldChange[];
}

export interface BeCaseActivitiesSearchPayload {
  pagination?: BePagination;
  /** Whether the response should include `field_change` entries. */
  includeFieldChanges?: boolean;
}

export interface BeCaseActivitiesSearchResponse extends BeSearchResponseBase {
  activity?: BeCaseActivityEntry[];
}
