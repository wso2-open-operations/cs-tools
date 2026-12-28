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

import { resolveDisplayTimeZone } from "@utils/dateTime";
import type { SlaScheduleState } from "@features/csm-sla/types/workItemSla";

export interface ScheduleStateNote {
  /** Caption shown beside the stage chip. */
  text: string;
  /** Tooltip explaining the schedule rule. */
  tooltip: string;
}

/** "America/New_York" -> "New York"; falls back to the raw id. */
export function zoneLabel(timeZone: string): string {
  const city = timeZone.split("/").pop() ?? timeZone;
  return city.replace(/_/g, " ");
}

function formatBoundary(date: Date, timeZone: string, withOffset: boolean): string | null {
  try {
    const parts = new Intl.DateTimeFormat("en-US", {
      weekday: "short",
      hour: "numeric",
      minute: "2-digit",
      timeZone,
      timeZoneName: "shortOffset",
    }).formatToParts(date);
    // Assemble by hand so the shape is "Sat 10:30 AM GMT+5:30" regardless of
    // the locale's punctuation between the weekday and the time.
    const get = (type: string): string => parts.find((p) => p.type === type)?.value ?? "";
    const text = `${get("weekday")} ${get("hour")}:${get("minute")} ${get("dayPeriod")}`;
    return withOffset ? `${text} ${get("timeZoneName")}` : text;
  } catch {
    return null;
  }
}

/**
 * Builds the schedule note for a clock's server-computed {@link SlaScheduleState}
 * with the boundary shown in the schedule's zone and in the viewer's zone.
 * Returns null when there is no state, the boundary is unparseable, or `now`
 * is already past the boundary (the state has flipped; hide until refetch).
 */
export function buildScheduleStateNote(
  state: SlaScheduleState | null | undefined,
  now: Date,
): ScheduleStateNote | null {
  if (!state) return null;
  const boundary = new Date(state.nextChangeOn);
  if (Number.isNaN(boundary.getTime()) || now.getTime() >= boundary.getTime()) {
    return null;
  }
  const label = zoneLabel(state.timezone);
  const inZone = formatBoundary(boundary, state.timezone, false);
  const inViewer = formatBoundary(boundary, resolveDisplayTimeZone(), true);
  if (!inZone || !inViewer) return null;
  const zoneText = `${inZone} ${label} time`;
  return {
    text: state.counting
      ? `Counting until ${zoneText} (${inViewer})`
      : `Weekend in ${label}, resumes ${zoneText} (${inViewer})`,
    tooltip: `This clock only counts Monday to Friday in ${label}; it does not advance over the weekend.`,
  };
}
