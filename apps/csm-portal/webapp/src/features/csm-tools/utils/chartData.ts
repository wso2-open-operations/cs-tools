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

import { fail, ok, type ToolResult } from "./result";

export type ChartType = "bar" | "horizontalBar" | "line" | "area" | "pie" | "doughnut" | "scatter";

export const CHART_TYPES: ReadonlyArray<{ id: ChartType; label: string }> = [
  { id: "bar", label: "Bar" },
  { id: "horizontalBar", label: "Horizontal bar" },
  { id: "line", label: "Line" },
  { id: "area", label: "Area" },
  { id: "pie", label: "Pie" },
  { id: "doughnut", label: "Doughnut" },
  { id: "scatter", label: "Scatter" },
];

/** Pie and doughnut take one series and have no axes. */
export function isSingleSeries(type: ChartType): boolean {
  return type === "pie" || type === "doughnut";
}

export const CHART_PALETTE_NAMES = ["Default", "Blues", "Warm", "Cool", "Monochrome", "Custom"] as const;
export type ChartPaletteName = (typeof CHART_PALETTE_NAMES)[number];

export const CHART_PALETTE_SIZE = 8;

export const CHART_PALETTES: Readonly<Record<ChartPaletteName, readonly string[]>> = {
  Default: ["#FF7300", "#254A72", "#44C7F4", "#7DC242", "#F4A022", "#E84C3D", "#9B59B6", "#1ABC9C"],
  Blues: ["#254A72", "#44C7F4", "#2980B9", "#3498DB", "#1ABC9C", "#16A085", "#2C3E50", "#1A5276"],
  Warm: ["#FF7300", "#F4A022", "#E84C3D", "#E67E22", "#D35400", "#C0392B", "#E91E63", "#FF5722"],
  Cool: ["#44C7F4", "#7DC242", "#254A72", "#2ECC71", "#1ABC9C", "#9B59B6", "#8E44AD", "#27AE60"],
  Monochrome: ["#2C3E50", "#566573", "#808B96", "#AAB7B8", "#BDC3C7", "#D5D8DC", "#E8EAED", "#F2F3F4"],
  Custom: ["#FF7300", "#254A72", "#44C7F4", "#7DC242", "#F4A022", "#E84C3D", "#9B59B6", "#1ABC9C"],
};

/** Fictional sample data, one per chart type. */
export const CHART_EXAMPLES: Readonly<Record<ChartType, string>> = {
  bar: "Labels, Products, Services, Support\nQ1, 120, 80, 45\nQ2, 180, 90, 55\nQ3, 150, 110, 60\nQ4, 200, 130, 70",
  horizontalBar: "Labels, Score\nAlpha, 85\nBravo, 72\nCharlie, 91\nDelta, 68\nEcho, 79",
  line: "Labels, Revenue, Target\nJan, 42000, 45000\nFeb, 48000, 45000\nMar, 55000, 50000\nApr, 51000, 55000\nMay, 62000, 60000\nJun, 70000, 65000",
  area: "Labels, Licenses, Cloud\nJan, 120, 80\nFeb, 145, 95\nMar, 160, 105\nApr, 152, 115\nMay, 180, 130\nJun, 210, 155",
  pie: "Category, Value\nAlpha, 40\nBravo, 25\nCharlie, 20\nDelta, 15",
  doughnut: "Category, Value\nNew, 45\nExpansion, 30\nRenewals, 25",
  scatter: "X, Y\n1.2, 3.4\n2.5, 5.1\n3.1, 4.8\n4.0, 7.2\n5.3, 6.9\n6.1, 9.0\n7.2, 8.5\n8.0, 10.2",
};

export const CHART_HINTS: Readonly<Record<ChartType, string>> = {
  bar: "Multi-series: row 1 is Labels, then a name per series. Each following row is a label and one value per series.",
  horizontalBar: "Multi-series: row 1 is Labels, then a name per series. Each following row is a label and one value per series.",
  line: "Multi-series: row 1 is Labels, then a name per series. Each following row is a label and one value per series.",
  area: "Multi-series: row 1 is Labels, then a name per series. Each following row is a label and one value per series.",
  pie: "Single series: two columns, Category and Value.",
  doughnut: "Single series: two columns, Category and Value.",
  scatter: "Two columns, X and Y (numbers; a non-numeric header row is ignored).",
};

/**
 * The most series (or pie slices) one chart takes. Every one needs its own
 * colour and legend entry, and {@link distinctColors} can always supply this
 * many apart from each other; far beyond it a chart is unreadable anyway.
 */
export const MAX_CHART_SERIES = 200;

export interface ChartSeries {
  name: string;
  values: number[];
}

export type ParsedChart =
  | { kind: "category"; labels: string[]; series: ChartSeries[] }
  | { kind: "single"; labels: string[]; values: number[] }
  | { kind: "scatter"; points: Array<{ x: number; y: number }> };

/**
 * Reads the comma-separated text for a chart type. Cells are split on commas and
 * trimmed (no quoting). A missing or non-numeric value in a multi-series row is 0.
 */
export function parseChartData(text: string, type: ChartType): ToolResult<ParsedChart> {
  const parsed = parseRows(text, type);
  if (!parsed.ok) return parsed;
  const count = colorCount(parsed.value);
  if (count > MAX_CHART_SERIES) {
    const what = parsed.value.kind === "single" ? "slices" : "series";
    return fail(`Too many ${what}: ${count}. A chart can show at most ${MAX_CHART_SERIES}.`);
  }
  return parsed;
}

function parseRows(text: string, type: ChartType): ToolResult<ParsedChart> {
  const lines = text
    .trim()
    .split("\n")
    .map((line) => line.split(",").map((cell) => cell.trim()))
    .filter((cells) => cells.some((cell) => cell !== ""));

  if (lines.length === 0) return fail("No data provided");

  if (type === "scatter") {
    const rows = lines.filter((r) => !Number.isNaN(parseFloat(r[0])) && !Number.isNaN(parseFloat(r[1])));
    if (rows.length === 0) return fail("No valid numeric rows found (expected: X, Y)");
    return ok({ kind: "scatter", points: rows.map((r) => ({ x: parseFloat(r[0]), y: parseFloat(r[1]) })) });
  }

  if (isSingleSeries(type)) {
    const rows = lines.filter((r) => r.length >= 2 && !Number.isNaN(parseFloat(r[1])));
    if (rows.length === 0) return fail("No valid data rows found (expected: Category, Value)");
    return ok({ kind: "single", labels: rows.map((r) => r[0]), values: rows.map((r) => parseFloat(r[1])) });
  }

  if (lines.length < 2) return fail("Need at least 2 rows: a header row and one data row");
  const headers = lines[0];
  if (headers.length < 2) return fail("Need at least 2 columns");
  const rows = lines.slice(1).filter((r) => r.length >= 2);
  if (rows.length === 0) return fail("No data rows found");

  const series: ChartSeries[] = [];
  for (let s = 0; s < headers.length - 1; s++) {
    series.push({
      name: headers[s + 1] || `Series ${s + 1}`,
      values: rows.map((r) => {
        const v = parseFloat(r[s + 1]);
        return Number.isNaN(v) ? 0 : v;
      }),
    });
  }
  return ok({ kind: "category", labels: rows.map((r) => r[0]), series });
}

/** The data key of series `index` in the rows below. Not the series name, which may hold a dot. */
export function seriesKey(index: number): string {
  return `s${index}`;
}

/** One row per label with `label` and a value under each series key, as the chart library reads it. */
export function categoryRows(parsed: { labels: string[]; series: ChartSeries[] }): Array<Record<string, string | number>> {
  return parsed.labels.map((label, i) => {
    const row: Record<string, string | number> = { label };
    parsed.series.forEach((s, k) => {
      row[seriesKey(k)] = s.values[i];
    });
    return row;
  });
}

/** What the legend lists: the series, or for a pie each slice. */
export function legendEntries(parsed: ParsedChart, colors: readonly string[]): Array<{ label: string; color: string }> {
  const color = (i: number): string => colors[i % colors.length];
  if (parsed.kind === "category") return parsed.series.map((s, i) => ({ label: s.name, color: color(i) }));
  if (parsed.kind === "single") return parsed.labels.map((label, i) => ({ label, color: color(i) }));
  return [{ label: "Data", color: color(0) }];
}

const HEX = /^#([0-9a-f]{6})$/i;

export function isHexColor(value: string): boolean {
  return HEX.test(value);
}

export function hexToRgba(hex: string, alpha: number): string {
  const match = HEX.exec(hex);
  if (!match) return hex;
  const n = parseInt(match[1], 16);
  return `rgba(${(n >> 16) & 255},${(n >> 8) & 255},${n & 255},${alpha})`;
}

/** Faint grid lines in the text colour; neutral grey when text and background are the same colour. */
export function gridColor(bg: string, text: string): string {
  return bg.toLowerCase() === text.toLowerCase() ? "rgba(128,128,128,0.15)" : hexToRgba(text, 0.1);
}

/** Default chart colours for the page's light or dark scheme. */
export function defaultChartColors(dark: boolean): { bg: string; text: string } {
  return dark ? { bg: "#161821", text: "#e2e8f0" } : { bg: "#ffffff", text: "#1a1d2e" };
}

/** A typed axis bound: a number, or `null` for "automatic" when empty or not a number. */
export function parseBound(value: string): number | null {
  if (value.trim() === "") return null;
  const n = parseFloat(value);
  return Number.isFinite(n) ? n : null;
}

/** A file name for the exported PNG: the chart title with characters files do not allow removed. */
export function chartFileName(title: string): string {
  // eslint-disable-next-line no-control-regex
  const cleaned = title.replace(/[\\/:*?"<>|\u0000-\u001f]/g, "").trim();
  return `${cleaned || "chart"}.png`;
}

/** The rows after the first, counted, for the "N rows configured" hint. */
export function countRows(text: string): number {
  return text.split("\n").filter((l) => l.trim()).length;
}

/**
 * The value axis' lower bound when the user has not typed one. Bars and areas
 * are read by their length, so they start at zero (or at the lowest negative
 * value); lines and scatter fit the data.
 */
export function baselineMin(type: ChartType, parsed: ParsedChart): number | "auto" {
  if (parsed.kind !== "category" || !(type === "bar" || type === "horizontalBar" || type === "area")) return "auto";
  return Math.min(0, extremeValue(parsed, "min"));
}

/**
 * The value axis' upper bound when the user has not typed one. Bars are read by
 * their length from zero, so when every value is negative the top must stay at
 * zero rather than at whatever tick the chart library picks; otherwise it is
 * left automatic.
 */
export function baselineMax(type: ChartType, parsed: ParsedChart): number | "auto" {
  if (parsed.kind !== "category" || !(type === "bar" || type === "horizontalBar")) return "auto";
  return Math.max(0, extremeValue(parsed, "max"));
}

/** The lowest or highest value across all series, by a loop: a spread into Math.min throws on a very large dataset. */
function extremeValue(parsed: Extract<ParsedChart, { kind: "category" }>, which: "min" | "max"): number {
  let best = which === "min" ? Infinity : -Infinity;
  for (const s of parsed.series) {
    for (const v of s.values) {
      if (which === "min" ? v < best : v > best) best = v;
    }
  }
  return best;
}

/** How many distinct colours a chart needs: a series or slice each, one for scatter. */
export function colorCount(parsed: ParsedChart): number {
  if (parsed.kind === "category") return parsed.series.length;
  if (parsed.kind === "single") return parsed.labels.length;
  return 1;
}

function hslToHex(h: number, s: number, l: number): string {
  const a = s * Math.min(l, 1 - l);
  const channel = (n: number): string => {
    const k = (n + h / 30) % 12;
    const v = l - a * Math.max(-1, Math.min(k - 3, 9 - k, 1));
    return Math.round(v * 255).toString(16).padStart(2, "0");
  };
  return `#${channel(0)}${channel(8)}${channel(4)}`.toUpperCase();
}

/** Saturation and lightness values the generator cycles through; their lengths are coprime, so the pairs do not repeat soon. */
const SATURATIONS = [0.85, 0.65, 0.45] as const;
const LIGHTNESSES = [0.5, 0.38, 0.62, 0.3, 0.72] as const;

/** The `step`-th generated colour: the hue advances by the golden angle, saturation and lightness cycle. */
function generatedColor(step: number): string {
  return hslToHex((step * 137.508) % 360, SATURATIONS[step % SATURATIONS.length], LIGHTNESSES[step % LIGHTNESSES.length]);
}

/**
 * `count` colours that are all different: the palette's own, in order, then
 * ones made by rotating the hue (the golden angle apart, so neighbours differ)
 * while cycling saturation and lightness, where the palette runs out or
 * repeats an earlier colour. The same list is for the chart and its legend so
 * they agree. The search is bounded: after a fixed number of tries it walks
 * the RGB cube instead, so it always ends. Callers keep `count` to
 * {@link MAX_CHART_SERIES}, far below what the generated space supplies.
 */
export function distinctColors(palette: readonly string[], count: number): string[] {
  const out: string[] = [];
  const used = new Set<string>();
  const maxTries = count * 20 + 1000;
  let step = 0;
  let tries = 0;
  let walk = 0;
  for (let i = 0; i < count; i++) {
    const own = palette[i]?.toUpperCase();
    if (own && !used.has(own)) {
      out.push(palette[i]);
      used.add(own);
      continue;
    }
    let made = generatedColor(step++);
    while (used.has(made) && tries < maxTries) {
      tries++;
      made = generatedColor(step++);
    }
    // Only reached if the tries ran out: take the next unused colour in RGB order.
    while (used.has(made)) {
      made = `#${(walk++ & 0xffffff).toString(16).padStart(6, "0")}`.toUpperCase();
    }
    out.push(made);
    used.add(made);
  }
  return out;
}
