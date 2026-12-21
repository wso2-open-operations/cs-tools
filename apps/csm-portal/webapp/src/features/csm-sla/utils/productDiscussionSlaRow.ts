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
import { normalizeStage } from "@features/csm-sla/utils/workItemSlaMapping";
import type { WorkItemSla } from "@features/csm-sla/types/workItemSla";

function plural(n: number, unit: string): string {
  return `${n} ${unit}${n === 1 ? "" : "s"}`;
}

/** Seconds as hours and minutes: "24 Hours", "21 Hours 55 Minutes", "10
 * Minutes". There is no day unit: product discussion clocks run on business-hour
 * schedules (e.g. CS 12x5), where a "day" would be ambiguous. Zero units are
 * left out; negative or non-finite input counts as zero. */
export function formatBusinessDuration(seconds: number): string {
  const total = Number.isFinite(seconds) && seconds > 0 ? Math.floor(seconds / 60) : 0;
  const hours = Math.floor(total / 60);
  const minutes = total % 60;
  const parts: string[] = [];
  if (hours > 0) parts.push(plural(hours, "Hour"));
  if (minutes > 0 || parts.length === 0) parts.push(plural(minutes, "Minute"));
  return parts.join(" ");
}

const STAGE_OF_STATE: Record<string, string> = {
  OK: "in_progress",
  AT_RISK: "in_progress",
  PAUSED: "paused",
  MET: "completed",
  BREACHED: "breached",
};

export interface ProductDiscussionSlaRowOptions {
  /** Which clock this is; sets the row id. Default "resolution". */
  kind?: "response" | "resolution";
  /** Clock name used as the definition when the policy name is blank. Default "Resolution". */
  name?: string;
}

/**
 * One of a product discussion's own SLA standings as a row of the SLA table (the
 * work item search never returns a product discussion's clock). No clock (state
 * NONE) or no standing gives no row.
 */
export function productDiscussionSlaToRow(
  sla: ProductDiscussionSla | null | undefined,
  opts: ProductDiscussionSlaRowOptions = {},
): WorkItemSla | null {
  if (!sla || sla.state === "NONE") return null;
  const { stage, label } = normalizeStage(STAGE_OF_STATE[sla.state] ?? null);
  return {
    id: opts.kind === "response" ? "product-discussion-response-sla" : "product-discussion-sla",
    definition: sla.policyName?.trim() || opts.name || "Resolution",
    target: sla.budgetSeconds > 0 ? formatBusinessDuration(sla.budgetSeconds) : null,
    stage,
    stageLabel: label,
    hasBreached: sla.state === "BREACHED",
    businessTimeLeftLabel: formatBusinessDuration(sla.remainingSeconds),
    businessElapsedLabel: formatBusinessDuration(sla.consumedSeconds),
    businessElapsedPercent: sla.percentage,
    startTime: sla.startOn ?? null,
    stopTime: sla.endOn ?? null,
    schedule: null,
    scheduleState: null,
  };
}
