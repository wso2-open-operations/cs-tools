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

/** The MTTR severity bands `GET /reports/mttr` always returns, in this
 * order -- see `useMttrReportData`. */
export type BeMttrBand = "S1-S4" | "S1-S3" | "S0" | "S1" | "S2" | "S3" | "S4";

/** One severity band's MTTR in a `GET /reports/mttr` response. */
export interface BeMttrReportBand {
  band: BeMttrBand;
  caseCount: number;
  avgResolutionHours: number;
}

/** `GET /reports/mttr` response: MTTR (mean time to resolution) by severity
 * band, over a trailing window -- backs `resourceType: "mttr"`
 * (`useMttrReportData`). */
export interface BeMttrReport {
  generatedOn: string;
  /** 0 when the report was asked for a day window (`windowDays`). */
  windowMonths: 0 | 1 | 3 | 6 | 12;
  windowDays?: 7;
  windowStart: string;
  windowEnd: string;
  creTeamIds: string[];
  bands: BeMttrReportBand[];
}

/** How a `shape: "line"` widget draws its points (`BeDashboardWidget.chart`). */
export type BeLineChart = "line" | "bar";

/** One of a `shape: "line"` widget's two lines (`BeDashboardWidget.series`). */
export type BeLineSeries = "opened" | "closed";

/** How a `shape: "line"` widget's fixed window groups its days
 * (`BeDashboardWidget.bucket`). */
export type BeLineBucket = "day" | "week" | "month";

/** One point in a `shape: "line"` widget's resolved trend — see
 * {@link BeCaseVolumeTrendResponse}. */
export interface BeCaseVolumeTrendPoint {
  /** `YYYY-MM-DD`, UTC; a week or month point's first day in the window. */
  date: string;
  /** A week or month point's last day in the window (`YYYY-MM-DD`, UTC);
   * absent for a day point. */
  endDate?: string;
  count: number;
}

/** One of the two fixed series ("Opened"/"Closed") in a `shape: "line"`
 * widget's resolved trend. */
export interface BeCaseVolumeTrendSeries {
  label: string;
  points: BeCaseVolumeTrendPoint[];
}

/** Response of `POST /cases/volume-trend` — the sole data source for a
 * `shape: "line"` widget. Always exactly two series, in a fixed order
 * (Opened, then Closed); every series carries the same set of dates. */
export interface BeCaseVolumeTrendResponse {
  days: number;
  /** A fixed window's resolved bounds and grouping; absent for the
   * trailing window. */
  startDate?: string;
  endDate?: string;
  bucket?: BeLineBucket;
  series: BeCaseVolumeTrendSeries[];
}
