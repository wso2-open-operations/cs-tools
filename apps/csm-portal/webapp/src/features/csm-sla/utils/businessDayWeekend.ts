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

import type { WorkItemSla } from "@features/csm-sla/types/workItemSla";

/** Schedule name of clocks that only accrue Monday to Friday (New York time). */
export const BUSINESS_DAYS_SCHEDULE = "WSO2 Business days";

const NEW_YORK_WEEKDAY = new Intl.DateTimeFormat("en-US", {
  timeZone: "America/New_York",
  weekday: "short",
});

/**
 * True when `now` falls on a Saturday or Sunday in America/New_York, the
 * zone the business-day clock math uses (never the viewer's local zone).
 */
export function isBusinessDayWeekend(now: Date): boolean {
  const day = NEW_YORK_WEEKDAY.format(now);
  return day === "Sat" || day === "Sun";
}

/**
 * Whether to show the "Weekend, not counting" note: an in-progress clock on
 * the business-days schedule, viewed on a New York weekend.
 */
export function showsWeekendNotCounting(sla: WorkItemSla, now: Date): boolean {
  return (
    sla.schedule === BUSINESS_DAYS_SCHEDULE &&
    sla.stage === "in_progress" &&
    isBusinessDayWeekend(now)
  );
}
