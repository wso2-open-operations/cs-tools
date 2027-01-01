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

import type { BeCaseFeedbackBucket } from "./dashboards";

/**
 * A single case-feedback (satisfaction rating) record, as returned by both
 * `POST /cases/feedback/search`'s `results` array and, opaquely, read by the
 * `case_feedback` widget resourceType's `columns`-driven list renderer (see
 * `widgetResourceConfig.ts`'s `case_feedback` entry). Distinct id space from
 * `BeCaseSearchView` — `caseId` is the only link back to a real case (there
 * is no `number`/`subject` on this view; the entity service does not join
 * the owning case's own fields into this response).
 */
export interface BeCaseFeedback {
  instanceId: string;
  caseId: string;
  /** `null` if the case record could not be resolved. */
  caseNumber: string | null;
  /** WSO2 internal case id (e.g. "SCTPSUB-88") for caseId. `null` if the case
   * record could not be resolved or has no internal id assigned. */
  caseInternalId: string | null;
  rating: number;
  ratingLabel: string;
  /** `null` for feedback submitted without a comment. */
  comment: string | null;
  submittedAt: string;
  /** `null` if the submitting user record could not be resolved. */
  submitterName: string | null;
  /** `null`, same as submitterName. */
  submitterEmail: string | null;
}

/** Body of `POST /cases/feedback/search` — deliberately NOT the
 * `{ pagination: { offset, limit } }` shape every other resourceType's
 * search endpoint takes (see `BeDashboardWidget.query`'s sibling contracts);
 * this one takes flat `page`/`pageSize` instead, mirrored on `WidgetResourceConfig`'s
 * `case_feedback` entry via `buildSearchRequestBody`. */
export interface BeCaseFeedbackSearchFilters {
  /** Restrict results to a single case. Not accepted by
   * `/cases/feedback/aggregate` — see {@link BeCaseFeedbackAggregateFilters}. */
  caseId?: string;
  accountIds?: string[];
  /** Restrict results to feedback with this exact rating value (1-5). */
  rating?: number;
  dateFrom?: string;
  dateTo?: string;
}

export interface BeCaseFeedbackSearchResponse {
  results: BeCaseFeedback[];
  totalRecords: number;
}

/** Narrower than {@link BeCaseFeedbackSearchFilters} — `/cases/feedback/
 * aggregate` is the many-cases trend endpoint, not scoped to a single case,
 * so `caseId` is not accepted here. */
export interface BeCaseFeedbackAggregateFilters {
  accountIds?: string[];
  dateFrom?: string;
  dateTo?: string;
}

export interface BeCaseFeedbackAggregatePayload {
  filters?: BeCaseFeedbackAggregateFilters;
  bucket: BeCaseFeedbackBucket;
}

/** One aggregated time bucket in a `POST /cases/feedback/aggregate`
 * response. */
export interface BeFeedbackBucket {
  bucketStart: string;
  avgRating: number;
  count: number;
}

export interface BeCaseFeedbackAggregateResponse {
  buckets: BeFeedbackBucket[];
  totalRecords: number;
}
