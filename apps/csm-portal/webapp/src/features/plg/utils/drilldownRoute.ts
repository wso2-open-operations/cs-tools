import type { DashboardDrilldownRequest, DrilldownDimension } from "@features/plg/api/types";
import { DEFAULT_RANGE_DAYS, RANGE_OPTIONS } from "@features/plg/components/period";

/** The page a clicked chart segment opens. */
export const DRILLDOWN_PATH = "/plg/overview/registrations";

/** What a clicked segment asks for: the request without its page or period. */
export type DrilldownQuery = Omit<DashboardDrilldownRequest, "pagination" | "from" | "to">;

const DIMENSIONS: ReadonlySet<string> = new Set<DrilldownDimension>([
  "region",
  "entryProduct",
  "utmSource",
  "emailClassification",
  "qualification",
  "qualifiedByUtm",
  "registrationTrend",
]);

/** A period the overview offers; anything else in a link falls back to the default. */
export function validDays(value: string | null): number {
  const days = Number(value);
  return RANGE_OPTIONS.some((o) => o.days === days) ? days : DEFAULT_RANGE_DAYS;
}

/**
 * The drill-down's address. Everything is in the URL, so the page can be
 * reloaded or shared, and Back restores the overview's period (`days`).
 * `title` is only the heading the chart gave the segment.
 */
export function drilldownUrl(query: DrilldownQuery, title: string, days: number): string {
  const p = new URLSearchParams({ dimension: query.dimension, label: query.label, title, days: String(days) });
  if (query.outcome) p.set("outcome", query.outcome);
  if (query.series) p.set("series", query.series);
  return `${DRILLDOWN_PATH}?${p.toString()}`;
}

/** Reads the drill-down back from its address; null when it names no known chart or no segment. */
export function parseDrilldown(
  p: URLSearchParams,
): { query: DrilldownQuery; title: string; days: number } | null {
  const dimension = p.get("dimension");
  const label = p.get("label");
  if (!dimension || !DIMENSIONS.has(dimension) || !label) return null;
  return {
    query: {
      dimension: dimension as DrilldownDimension,
      label,
      outcome: p.get("outcome") ?? undefined,
      series: p.get("series") ?? undefined,
    },
    title: p.get("title") ?? label,
    days: validDays(p.get("days")),
  };
}
