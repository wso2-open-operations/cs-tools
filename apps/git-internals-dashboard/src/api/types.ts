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

// Wire types of the CSM Product Dashboard API
// (integrations/csm-integration-service/product-dashboard.openapi.yaml).
// Fields and query params use camelCase. Priority tiers are data, never an
// enumeration: every priority is an open string.
import type { IssueSortField, IssueSortOrder } from "./issueSort";

export type SlaClock = "acknowledgement" | "resolution";

/** One value per SLA clock; neither clock is primary. */
export type ByClock<T> = Record<SlaClock, T>;

export type SlaBucket = "violated" | "atRisk" | "onTrack" | "paused" | "finished" | "none";

/** `productSide`, `attention` and `untracked` take no clock. */
export type ScopeBucket = "productSide" | "attention" | "untracked";

export type ItemBucket = SlaBucket | ScopeBucket;

export type SlaCounts = Record<SlaBucket, number>;

export interface Stat {
  n: number;
  delta: number;
  /** Sixteen counts, oldest first. */
  spark: number[];
}

export interface ProductRef {
  /** Null for a repository with no product. */
  productName: string | null;
  owner: string;
  repository: string;
}

export interface PriorityTarget {
  budgetSeconds: number;
  schedule: string;
}

export interface PriorityTier {
  priority: string;
  /** Null when the tier has no such clock. */
  acknowledgement: PriorityTarget | null;
  resolution: PriorityTarget | null;
}

export interface StatusOption {
  status: string;
  waitsOn: string;
}

export interface ByProductRow extends ProductRef {
  open: number;
  sla: ByClock<SlaCounts>;
  worst: boolean;
}

export interface ByPriorityRow {
  /** Null for no priority. */
  priority: string | null;
  open: number;
  sla: ByClock<SlaCounts>;
}

export interface VolumeWeek {
  weekStart: string; // "YYYY-MM-DD"
  total: number;
  byPriority: Array<{ priority: string | null; n: number }>;
}

export interface VolumeEntry extends ProductRef {
  total: number;
  weeks: VolumeWeek[];
}

export interface Overview {
  generatedOn: string;
  filters: { products: string[]; priorities: string[] };
  options: {
    products: ProductRef[];
    priorities: PriorityTier[];
    statuses: StatusOption[];
  };
  hero: {
    violated: ByClock<Stat>;
    atRisk: ByClock<Stat>;
    productSide: Stat;
  };
  open: number;
  byProduct: ByProductRow[];
  byPriority: ByPriorityRow[];
  volume: VolumeEntry[];
}

export interface TimeseriesSeries {
  key: string;
  label: string;
  points: number[];
}

export type TimeseriesMetric = "violated" | "atRisk" | "open";

export interface Timeseries {
  days: number;
  metric: string;
  groupBy: string;
  /** Null when metric=open is asked without a clock. */
  clock: string | null;
  dates: string[];
  series: TimeseriesSeries[];
}

export type SlaApiState = "NONE" | "OK" | "AT_RISK" | "PAUSED" | "MET" | "BREACHED";

export interface Sla {
  state: SlaApiState;
  budgetSeconds: number;
  consumedSeconds: number;
  remainingSeconds: number;
  /** Elapsed share of the budget, 0 to 100 (may exceed 100). */
  percentage: number;
  running: boolean;
  priority: string | null;
  policyName: string | null;
  schedule: string | null;
  startOn: string | null;
  endOn: string | null;
  pausedSince: string | null;
}

export interface ClockStanding {
  bucket: SlaBucket;
  sla: Sla;
}

export interface Item {
  id: string;
  /** The work item number, e.g. PD0000123. */
  number: string;
  title: string;
  productName: string | null;
  owner: string;
  repository: string;
  issueNumber: number;
  htmlUrl: string | null;
  /** The discussion's effective state; an open set, not an enumeration. */
  status: string;
  boardStatusRaw: string | null;
  waitsOn: string;
  priority: string | null;
  openedOn: string;
  updatedOn: string | null;
  acknowledgement: ClockStanding;
  resolution: ClockStanding;
}

export interface ItemsResponse {
  items: Item[];
  total: number;
  limit: number;
  offset: number;
}

/** Filters shared by the overview and timeseries reads. Each list is sent as repeated keys. */
export interface OverviewFilters {
  products?: string[];
  priorities?: string[];
}

export interface ItemFilters extends OverviewFilters {
  bucket?: ItemBucket;
  clock?: SlaClock;
  statuses?: string[];
  acknowledgementBuckets?: SlaBucket[];
  resolutionBuckets?: SlaBucket[];
  q?: string;
  sort?: IssueSortField;
  order?: IssueSortOrder;
  limit?: number;
  offset?: number;
}

export interface TimeseriesParams {
  clock?: SlaClock;
  days?: number;
  metric?: TimeseriesMetric;
  groupBy?: "priority" | "none";
  products?: string[];
}
