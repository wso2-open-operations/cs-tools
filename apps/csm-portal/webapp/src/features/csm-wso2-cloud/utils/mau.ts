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

import type { CloudOrganizationMauMonth } from "@features/csm-wso2-cloud/types/wso2Cloud";

/** The UTC month of `now` as YYYY-MM: MAU months are calendar months in UTC. */
export function utcMonthKey(now: Date): string {
  return `${now.getUTCFullYear()}-${String(now.getUTCMonth() + 1).padStart(2, "0")}`;
}

/** The month before `month` (YYYY-MM). */
export function previousMonthKey(month: string): string {
  const [y, m] = month.split("-").map(Number);
  return m === 1 ? `${y - 1}-12` : `${y}-${String(m - 1).padStart(2, "0")}`;
}

/** "November 2026" for "2026-11". */
export function monthLabel(month: string): string {
  const d = new Date(`${month}-01T00:00:00Z`);
  return Number.isNaN(d.getTime())
    ? month
    : d.toLocaleDateString("en-US", { year: "numeric", month: "long", timeZone: "UTC" });
}

/** "November" for "2026-11". */
export function monthName(month: string): string {
  const d = new Date(`${month}-01T00:00:00Z`);
  return Number.isNaN(d.getTime()) ? month : d.toLocaleDateString("en-US", { month: "long", timeZone: "UTC" });
}

export interface MauSummary {
  /** This month so far; undefined when it has not been counted yet. */
  thisMonth?: CloudOrganizationMauMonth;
  /** The month before; undefined when it was not counted. */
  lastMonth?: CloudOrganizationMauMonth;
}

/** This month's and last month's counts out of the computed months. */
export function summarizeMau(months: CloudOrganizationMauMonth[], now: Date): MauSummary {
  const current = utcMonthKey(now);
  return {
    thisMonth: months.find((m) => m.month === current),
    lastMonth: months.find((m) => m.month === previousMonthKey(current)),
  };
}
