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

import type { DashboardDrilldownRequest, DrilldownDimension } from "@features/plg/api/types";
import { DEFAULT_RANGE_DAYS, RANGE_OPTIONS, isoDaysAgo } from "@features/plg/components/period";

/** The page a clicked chart segment opens. */
export const DRILLDOWN_PATH = "/plg/overview/registrations";

/** What a clicked segment asks for: the request without its page or period. */
export type DrilldownQuery = Omit<DashboardDrilldownRequest, "pagination" | "from" | "to">;

const DIMENSIONS: ReadonlySet<string> = new Set<DrilldownDimension>([
  "region",
  "entryProduct",
  "activatedProduct",
  "utmCampaign",
  "emailClassification",
  "qualification",
  "qualifiedByCampaign",
  "registrationTrend",
]);

/** A period the overview offers; anything else in a link falls back to the default. */
export function validDays(value: string | null): number {
  const days = Number(value);
  return RANGE_OPTIONS.some((o) => o.days === days) ? days : DEFAULT_RANGE_DAYS;
}

/** A YYYY-MM-DD that is a real day, else null. */
function validDate(value: string | null): string | null {
  if (!value || !/^\d{4}-\d{2}-\d{2}$/.test(value)) return null;
  const d = new Date(`${value}T00:00:00Z`);
  return Number.isNaN(d.getTime()) || d.toISOString().slice(0, 10) !== value ? null : value;
}

/**
 * The drill-down's address. Everything is in the URL, so the page can be
 * reloaded or shared, and Back restores the overview's period (`days`).
 * `title` is only the heading the chart gave the segment.
 */
export function drilldownUrl(query: DrilldownQuery, title: string, days: number, from: string): string {
  // `from` is the start date the chart itself was counted from. It is carried so
  // the table keeps it past a UTC midnight, when "N days ago" would move on.
  const p = new URLSearchParams({ dimension: query.dimension, label: query.label, title, days: String(days), from });
  if (query.outcome) p.set("outcome", query.outcome);
  if (query.series) p.set("series", query.series);
  return `${DRILLDOWN_PATH}?${p.toString()}`;
}

/** Reads the drill-down back from its address; null when it names no known chart or no segment. */
export function parseDrilldown(
  p: URLSearchParams,
): { query: DrilldownQuery; title: string; days: number; from: string } | null {
  const dimension = p.get("dimension");
  const label = p.get("label");
  if (!dimension || !DIMENSIONS.has(dimension) || !label) return null;
  const days = validDays(p.get("days"));
  return {
    query: {
      dimension: dimension as DrilldownDimension,
      label,
      outcome: p.get("outcome") ?? undefined,
      series: p.get("series") ?? undefined,
    },
    title: p.get("title") ?? label,
    days,
    // A link without a usable start date (one written before it was carried) counts back from today.
    from: validDate(p.get("from")) ?? isoDaysAgo(days),
  };
}

const MAX_PAGE = 1_000_000;

/** The page a link names (1-based in the address, 0-based here); anything else is the first. */
export function parsePage(p: URLSearchParams): number {
  const n = Number(p.get("page"));
  // Bounded well inside the safe-integer range, so the offset (page x size) stays an exact number.
  return Number.isSafeInteger(n) && n > 1 && n <= MAX_PAGE ? n - 1 : 0;
}

/** The address with its page set, the first page leaving no `page` at all. */
export function withPage(p: URLSearchParams, page: number): URLSearchParams {
  const next = new URLSearchParams(p);
  if (page > 0) next.set("page", String(page + 1));
  else next.delete("page");
  return next;
}
