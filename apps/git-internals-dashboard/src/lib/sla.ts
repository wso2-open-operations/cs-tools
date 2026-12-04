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

// SLA display formatting shared by SlaBadge, IssueTimelineRow, and every
// card that shows a bucket or a budget.
import type { Item, PriorityTier, Sla, SlaBucket, SlaClock } from "@api/types";
import { formatShortInstant } from "@lib/time";

export const SLA_BUCKETS: SlaBucket[] = ["violated", "atRisk", "onTrack", "paused", "finished", "none"];

export const SLA_CLOCK_LABEL: Record<SlaClock, string> = {
  acknowledgement: "Acknowledgement",
  resolution: "Resolution",
};

const BUCKET_LABEL: Record<Exclude<SlaBucket, "finished">, string> = {
  violated: "Violated",
  atRisk: "At risk",
  onTrack: "On track",
  paused: "Paused",
  none: "No SLA",
};

/** Display name of a bucket; a finished clock reads "Acknowledged" or "Resolved" by its clock. An unknown bucket shows as its raw value. */
export function bucketLabel(bucket: string, clock: SlaClock): string {
  if (bucket === "finished") return clock === "acknowledgement" ? "Acknowledged" : "Resolved";
  return Object.hasOwn(BUCKET_LABEL, bucket) ? BUCKET_LABEL[bucket as keyof typeof BUCKET_LABEL] : bucket;
}

// CSS-variable color refs — usable in both SVG (Recharts) and sx/style props.
export const SLA_BUCKET_COLOR: Record<SlaBucket, string> = {
  violated: "var(--sla-violated)",
  atRisk: "var(--sla-at-risk)",
  onTrack: "var(--sla-ok)",
  paused: "var(--sla-no-sla)",
  finished: "var(--sla-terminal)",
  none: "var(--sla-no-sla)",
};

/** Colour of a bucket; an unknown bucket gets the `none` style. */
export function bucketColor(bucket: string): string {
  return Object.hasOwn(SLA_BUCKET_COLOR, bucket) ? SLA_BUCKET_COLOR[bucket as SlaBucket] : SLA_BUCKET_COLOR.none;
}

/** sx-prop style bundle for a badge of the given bucket. */
export function badgeSx(bucket: string): { borderColor: string; backgroundColor: string; color: string } {
  const color = bucketColor(bucket);
  return {
    borderColor: `color-mix(in srgb, ${color} 30%, transparent)`,
    backgroundColor: `color-mix(in srgb, ${color} 10%, transparent)`,
    color,
  };
}

const ACRONYMS = new Set(["CS", "SLA"]);

/** Sentence-cases an open status string, underscores to spaces, known acronyms upper-case ("WAITING_ON_CS" -> "Waiting on CS"). */
export function prettifyStatus(status: string): string {
  const words = status
    .split("_")
    .filter((w) => w !== "")
    .map((w) => (ACRONYMS.has(w.toUpperCase()) ? w.toUpperCase() : w.toLowerCase()));
  const [first, ...rest] = words;
  if (first === undefined) return "";
  return [ACRONYMS.has(first) ? first : first.charAt(0).toUpperCase() + first.slice(1), ...rest].join(" ");
}

/** Budget seconds -> display in hours ("60h"), or minutes when under one hour ("30m"). */
export function fmtBudget(seconds: number | null | undefined): string {
  if (seconds == null) return "—";
  if (seconds < 3600) return `${Math.round(seconds / 60)}m`;
  return `${Math.round((seconds / 3600) * 10) / 10}h`;
}

/** A span of SLA time in the schedule's hours: whole hours ("118h"), or minutes under one hour ("30m"). */
export function fmtDuration(seconds: number): string {
  const s = Math.max(0, seconds);
  if (s < 3600) return `${Math.round(s / 60)}m`;
  return `${Math.round(s / 3600)}h`;
}

/**
 * The time text beside a clock's state badge, in SLA hours: "Overdue by 36h",
 * "6h left", or "since Nov 26" for a paused clock. A finished clock, a clock
 * with no SLA and a bucket this code does not know have none.
 */
export function fmtSlaTime(bucket: string, sla: Sla): string {
  switch (bucket) {
    case "violated":
      return `Overdue by ${fmtDuration(sla.consumedSeconds - sla.budgetSeconds)}`;
    case "atRisk":
    case "onTrack":
      return `${fmtDuration(sla.remainingSeconds)} left`;
    case "paused":
      return sla.pausedSince ? `since ${formatShortInstant(sla.pausedSince)}` : "";
    default:
      return "";
  }
}

/** Tooltip detail of a clock: "246% of 24h budget · SLA hours on business". Empty when there is no SLA. */
export function slaDetail(bucket: string, sla: Sla): string {
  if (bucket === "none") return "";
  const pct = `${Math.round(sla.percentage)}% of ${fmtBudget(sla.budgetSeconds)} budget`;
  return sla.schedule ? `${pct} · SLA hours on ${sla.schedule}` : pct;
}

/** The tiers that have no resolution clock, by the API's own tier list. */
export function tiersWithoutResolution(tiers: PriorityTier[] | undefined): Set<string> {
  return new Set((tiers ?? []).filter((t) => t.resolution == null).map((t) => t.priority));
}

/** Whether the item's tier has no resolution SLA, so only its acknowledgement clock applies. */
export function isAckOnly(item: Item, noResolution: Set<string>): boolean {
  return item.resolution.bucket === "none" && item.priority != null && noResolution.has(item.priority);
}
