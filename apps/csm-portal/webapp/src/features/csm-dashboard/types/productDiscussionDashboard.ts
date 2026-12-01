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

import type { ProductDiscussionSla } from "@features/csm-cases/types/productWorkItems";

/** Wire shape of `GET /product-work-items/dashboard` (entity-service
 * `ProductDiscussionDashboard`, passed through unchanged by the backend). */

export type ProductDiscussionDashboardBucket = "week" | "month";

export interface ProductDiscussionOpenBySla {
  ok: number;
  atRisk: number;
  breached: number;
  paused: number;
  none: number;
}

export interface ProductDiscussionDashboardTotals {
  open: number;
  openedInPeriod: number;
  resolvedInPeriod: number;
  waitingOnCs: number;
  waitingOnProductTeam: number;
  unmatchedOpen: number;
  nonStandardColumnOpen: number;
  openBySla: ProductDiscussionOpenBySla;
  slaMet: number;
  slaBreached: number;
  /** `null` when no clock finished in the period. */
  compliancePercentage: number | null;
}

export interface ProductDiscussionTrendBucket {
  start: string;
  end: string;
  opened: number;
  resolved: number;
}

export interface ProductDiscussionProductRow {
  /** `null`: no product mapped to the issue's repository ("Unmapped"). */
  productName: string | null;
  owner: string;
  repository: string;
  open: number;
  openedInPeriod: number;
  resolvedInPeriod: number;
  waitingOnCs: number;
  waitingOnProductTeam: number;
  openBySla: ProductDiscussionOpenBySla;
  slaMet: number;
  slaBreached: number;
  compliancePercentage: number | null;
}

export interface ProductDiscussionDashboardItem {
  id: string;
  number: string;
  title: string;
  productName: string | null;
  owner: string;
  repository: string;
  issueNumber: number;
  htmlUrl?: string | null;
  boardStatus?: string | null;
  priority?: string | null;
  openedOn: string;
  wocSince?: string | null;
  case?: { id: string; number: string } | null;
  /** Every case the issue is linked to; absent on an older backend. */
  linkedCases?: { id: string; number: string }[];
  openedByEmail?: string | null;
  sla: ProductDiscussionSla;
}

export interface ProductDiscussionWocBucket {
  label: string;
  count: number;
}

export interface ProductDiscussionBlockedCaseIssue {
  id: string;
  number: string;
  title: string;
  productName: string | null;
  boardStatus?: string | null;
  openedOn: string;
}

export interface ProductDiscussionBlockedCase {
  caseId: string;
  caseNumber: string;
  subject: string;
  issues: ProductDiscussionBlockedCaseIssue[];
  oldestOpenedOn: string;
}

export interface ProductDiscussionDashboard {
  periodStart: string;
  periodEnd: string;
  generatedOn: string;
  bucket: ProductDiscussionDashboardBucket;
  products: string[];
  totals: ProductDiscussionDashboardTotals;
  trend: ProductDiscussionTrendBucket[];
  byProduct: ProductDiscussionProductRow[];
  wocAgeing: {
    buckets: ProductDiscussionWocBucket[];
    oldest: ProductDiscussionDashboardItem[];
  };
  blockedCases: {
    total: number;
    byProduct: { productName: string | null; owner: string; repository: string; cases: number }[];
    cases: ProductDiscussionBlockedCase[];
  };
  breachedOpen: ProductDiscussionDashboardItem[];
}

/** Query of the dashboard request. `from`/`to` are `YYYY-MM-DD` (Asia/Kolkata,
 * `to` exclusive); `products` are product names, `Unmapped` for none. */
export interface ProductDiscussionDashboardParams {
  from: string;
  to: string;
  bucket: ProductDiscussionDashboardBucket;
  products: string[];
}
