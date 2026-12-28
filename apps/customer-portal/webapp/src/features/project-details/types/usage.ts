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

import type {
  PaginationResponse,
  IdLabelRef,
  SearchRequestBase,
} from "@/types/common";

// Filter type for instance metrics and usage requests.
export type DateRangeFilter = {
  startDate: string;
  endDate: string;
};

// Enum for usage time ranges.
export enum UsageTimeRange {
  ONE_MONTH = "1m",
  THREE_MONTHS = "3m",
  SIX_MONTHS = "6m",
  TWELVE_MONTHS = "12m",
  CUSTOM = "custom",
}

// Response type for GET /projects/:projectId/stats/usage.
export type UsageStatsResponse = {
  deploymentCount: number;
  deployedProductCount: number;
  instanceCount: number;
};

// Model type for deployment metadata within instance metadata.
export type InstanceDeploymentMetadata = {
  os?: string;
  osVersion?: string;
  osArchitecture?: string;
  jdkVersion?: string;
  jdkVendor?: string;
  updateLevel?: string;
  numberOfCores?: string;
};

// Model type for instance metadata nested inside an InstanceItem.
export type InstanceMetadata = {
  id: string;
  coreCount: number | null;
  updates: number | null;
  jdkVersion: string | null;
  deploymentMetadata: InstanceDeploymentMetadata | null;
  createdOn: string;
  updatedOn: string;
  customCreatedOn: string | null;
  customUpdatedOn: string | null;
};

// Item type for a single instance object from POST .../instances/search.
export type InstanceItem = {
  id: string;
  key: string;
  project: IdLabelRef | null;
  deployment: IdLabelRef | null;
  product: IdLabelRef | null;
  deployedProduct: IdLabelRef | null;
  createdOn: string;
  updatedOn: string;
  metadata: InstanceMetadata | null;
};

// Response type for POST .../instances/search.
export type InstancesResponse = PaginationResponse & {
  instances: InstanceItem[];
};

// Item type for a single period summary entry within an instance usage.
export type InstancePeriodSummary = {
  period: string;
  counts: Record<string, number>;
};

// Item type for per-instance entry in an instance usage response.
export type InstanceUsageEntry = {
  instanceId: string;
  instanceKey: string;
  project: IdLabelRef | null;
  deployment: IdLabelRef | null;
  product: IdLabelRef | null;
  deployedProduct: IdLabelRef | null;
  periodSummaries: InstancePeriodSummary[];
};

// Response type for POST .../instances/usages/search.
export type InstanceUsageResponse = {
  usages: InstanceUsageEntry[];
  totalInstances: number;
  startDate: string;
  endDate: string;
};

// Item type for a single data point within an instance metric entry.
export type InstanceMetricDataPoint = {
  date: string;
  createdOn: string;
  coreCount: number | null;
  jdkVersion: string | null;
  updates: number | null;
  deploymentMetadata: InstanceDeploymentMetadata | null;
};

// Item type for per-instance entry in an instance metrics response.
export type InstanceMetricEntry = {
  instanceId: string;
  instanceKey: string;
  project: IdLabelRef | null;
  deployment: IdLabelRef | null;
  product: IdLabelRef | null;
  deployedProduct: IdLabelRef | null;
  dataPoints: InstanceMetricDataPoint[];
};

// Response type for POST .../instances/metrics/search.
export type InstanceMetricsResponse = {
  metrics: InstanceMetricEntry[];
  totalInstances: number;
  startDate: string;
  endDate: string;
};

// Instance Search Filters
export type InstanceSearchFilters = {
  startDate?: string;
  endDate?: string;
};

// Request type for POST .../instances/search.
export type InstanceSearchRequest = SearchRequestBase & {
  filters?: InstanceSearchFilters;
};

// Request type for POST .../instances/usages/search and POST .../instances/metrics/search.
export type InstanceMetricsRequest = {
  startDate: string;
  endDate: string;
};

// Item type for a single instance's core count on a product metrics chart day.
export type ProductMetricsChartInstance = {
  id: string;
  name: string;
  cores: number;
};

// Item type for a single day on a product metrics (core usage) chart.
export type ProductMetricsChartPoint = {
  date: string;
  instanceCount: number;
  totalCores: number;
  minCores: number;
  maxCores: number;
  avgCores: number;
  instances: ProductMetricsChartInstance[];
};

// Aggregated core-usage summary for a product over a date range.
export type ProductMetricsSummary = {
  dateRange: { start: string; end: string };
  totalInstances: number;
  minCores: number;
  maxCores: number;
  avgCores: number;
  // Daily instance count over the range, worked out by the backend; null when no day has a reading.
  instanceCount: { min: number; max: number; avg: number } | null;
};

// Response type for POST .../deployments/:deploymentId/products/:productId/metrics/search.
export type ProductMetricsResponse = {
  product: IdLabelRef;
  summary: ProductMetricsSummary;
  chartData: ProductMetricsChartPoint[];
};

// Aggregation applied to a usage-count metric type ("max", "avg", "sum", ...).
export type ProductUsageCountAggregation = string;

// Summary stat for one usage-count metric type (e.g. TOTAL_USERS) over the date range.
export type ProductUsageCountTypeSummary = {
  aggregation: ProductUsageCountAggregation;
  min: number;
  max: number;
  avg: number;
  // The figure to display for this metric type, chosen by the backend.
  headline: number;
};

// Aggregated usage-counts summary for a product over a date range.
export type ProductUsageCountsSummary = {
  dateRange: { start: string; end: string };
  countTypes: Record<string, ProductUsageCountTypeSummary>;
};

// Item type for a single instance's value for a usage-count metric on a chart day.
export type ProductUsageCountChartInstance = {
  id: string;
  name: string;
  value: number;
};

// Value for one usage-count metric type on a single chart day.
export type ProductUsageCountChartValue = {
  value: number;
  aggregation: ProductUsageCountAggregation;
  instances: ProductUsageCountChartInstance[];
};

// Item type for a single day on a product usage-counts chart.
export type ProductUsageCountsChartPoint = {
  date: string;
  counts: Record<string, ProductUsageCountChartValue>;
};

// Response type for POST .../deployments/:deploymentId/products/:productId/metrics/usage-counts/search.
export type ProductUsageCountsResponse = {
  product: IdLabelRef;
  summary: ProductUsageCountsSummary;
  chartData: ProductUsageCountsChartPoint[];
};

// Item type for a single point for Recharts / LineChart x-axis rows.
export type UsageTrendRow = {
  name: string;
  value?: number;
  current?: number;
  average?: number;
};

// Model type for summary counts on the overview tab.
export type UsageOverviewSummary = {
  environments: number;
  products: number;
  instances: number;
};

// Item type for a product row inside an expanded environment on the overview tab.
export type UsageOverviewProductCard = {
  id: string;
  name: string;
  version: string;
  instances: number;
  cores: number;
  transactionsLabel: string;
};

// Item type for a collapsible environment row on the overview tab.
export type UsageEnvironmentBreakdownRow = {
  id: string;
  kind: string;
  title: string;
  subtitle: string;
  totalCores: number;
  transactionsLabel: string;
  products: UsageOverviewProductCard[];
};

export type UsageAggregatedMetricDefinition = {
  id: string;
  title: string;
  caption: string;
  headlineValue: string;
  deltaLabel: string;
  stroke: string;
  data: UsageTrendRow[];
  secondaryStroke?: string;
  secondaryName?: string;
};

// Curr/Avg/Min/Max summary for a metric over a time range.
export type CurrMinMaxAvg = {
  curr: number;
  avg: number;
  min: number;
  max: number;
};

// Data source values for filtering usage stats.
export enum DataSource {
  API_CALL = 1,
  FILE_UPLOAD = 2,
}

// Response type for POST .../instances/stats/usages/search.
export type InstanceUsageStatsResponse = {
  stats: Record<string, Record<string, number>>;
  totalRecords: number;
  startDate: string;
  endDate: string;
};

// Summary statistics derived from a date-keyed stats map for a single metric type.
export type MetricTypeSummary = {
  id: string;
  label: string;
  curr: number;
  min: number;
  max: number;
  avg: number;
  trend: { date: string; value: number }[];
};

// Item type for a mini line chart shown when an instance row is expanded.
export type UsageInstanceChartBlock = {
  title: string;
  caption: string;
  headlineValue: string;
  deltaLabel: string;
  deltaPositive: boolean;
  stroke: string;
  data: UsageTrendRow[];
};

// A single trend chart to render inside the product expanded view.
export type ProductChartTrend = {
  title: string;
  caption: string;
  stroke: string;
  data: UsageTrendRow[];
};

// Item type for per-instance row when a product is expanded.
export type UsageProductInstanceRow = {
  id: string;
  hostName: string;
  os: string;
  javaVersion: string;
  u2Level: string;
  summaryStats: { label: string; value: string }[];
  coreSummary: CurrMinMaxAvg;
  charts: UsageInstanceChartBlock[];
};

// Item type for core metric pill labels on the environment product row.
export type UsageCoreMetricStat = {
  label: string;
  value: string;
};

// Item type for an expandable product within Production / Test / Development tabs.
export type UsageEnvironmentProduct = {
  id: string;
  name: string;
  version: string;
  runningInstances: number;
  metricKeys: string[];
  summaryStats: { label: string; value: string }[];
  coreMetrics: UsageCoreMetricStat[];
  chartTrends: ProductChartTrend[];
  instances: UsageProductInstanceRow[];
  instanceSummary: CurrMinMaxAvg;
  coreSummary: CurrMinMaxAvg;
};
