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

import { describe, expect, it } from "vitest";
import {
  baselineMax,
  baselineMin,
  colorCount,
  distinctColors,
  MAX_CHART_SERIES,
  categoryRows,
  CHART_EXAMPLES,
  CHART_PALETTES,
  CHART_PALETTE_SIZE,
  CHART_TYPES,
  chartFileName,
  countRows,
  defaultChartColors,
  gridColor,
  hexToRgba,
  legendEntries,
  parseBound,
  parseChartData,
  type ChartType,
} from "./chartData";

describe("parseChartData: multi-series", () => {
  it("reads labels and one series per value column", () => {
    const r = parseChartData("Labels, A, B\nQ1, 1, 2\nQ2, 3, 4", "bar");
    expect(r).toEqual({
      ok: true,
      value: {
        kind: "category",
        labels: ["Q1", "Q2"],
        series: [
          { name: "A", values: [1, 3] },
          { name: "B", values: [2, 4] },
        ],
      },
    });
  });

  it("uses 0 for a non-numeric or missing cell and a default series name for a blank header", () => {
    const r = parseChartData("L, , B\nx, oops, 2", "line");
    expect(r.ok && r.value).toMatchObject({
      series: [
        { name: "Series 1", values: [0] },
        { name: "B", values: [2] },
      ],
    });
  });

  it("explains what is missing", () => {
    expect(parseChartData("  \n ", "bar")).toEqual({ ok: false, error: "No data provided" });
    expect(parseChartData("Labels, A", "bar")).toMatchObject({ ok: false, error: expect.stringMatching(/at least 2 rows/) });
    expect(parseChartData("Labels\nx", "bar")).toEqual({ ok: false, error: "Need at least 2 columns" });
    expect(parseChartData("Labels, A\nonlylabel", "area")).toEqual({ ok: false, error: "No data rows found" });
  });
});

describe("parseChartData: pie and scatter", () => {
  it("keeps only rows with a numeric value, so a header row is skipped", () => {
    const r = parseChartData("Category, Value\nAlpha, 40\nBravo, 25", "doughnut");
    expect(r).toEqual({ ok: true, value: { kind: "single", labels: ["Alpha", "Bravo"], values: [40, 25] } });
    expect(parseChartData("Category, Value\nnone", "pie")).toMatchObject({ ok: false });
  });

  it("reads numeric X, Y pairs and skips a header", () => {
    const r = parseChartData("X, Y\n1.5, 2\n3, 4.25", "scatter");
    expect(r).toEqual({ ok: true, value: { kind: "scatter", points: [{ x: 1.5, y: 2 }, { x: 3, y: 4.25 }] } });
    expect(parseChartData("X, Y\na, b", "scatter")).toEqual({
      ok: false,
      error: "No valid numeric rows found (expected: X, Y)",
    });
  });

  it("parses every built-in example for its own type", () => {
    for (const { id } of CHART_TYPES) expect(parseChartData(CHART_EXAMPLES[id as ChartType], id).ok).toBe(true);
  });
});

describe("chart rows and legend", () => {
  it("keys each series by position, so a name with a dot is safe", () => {
    const parsed = { labels: ["a", "b"], series: [{ name: "x.y", values: [1, 2] }, { name: "z", values: [3, 4] }] };
    expect(categoryRows(parsed)).toEqual([
      { label: "a", s0: 1, s1: 3 },
      { label: "b", s0: 2, s1: 4 },
    ]);
  });

  it("lists series, or slices for a pie, cycling through the palette", () => {
    const colors = ["#111111", "#222222"];
    expect(legendEntries({ kind: "category", labels: [], series: [{ name: "A", values: [] }, { name: "B", values: [] }, { name: "C", values: [] }] }, colors)).toEqual([
      { label: "A", color: "#111111" },
      { label: "B", color: "#222222" },
      { label: "C", color: "#111111" },
    ]);
    expect(legendEntries({ kind: "single", labels: ["x"], values: [1] }, colors)).toEqual([{ label: "x", color: "#111111" }]);
  });
});

describe("colours and options", () => {
  it("has full palettes", () => {
    for (const colors of Object.values(CHART_PALETTES)) expect(colors).toHaveLength(CHART_PALETTE_SIZE);
  });
  it("converts hex to rgba and leaves other values alone", () => {
    expect(hexToRgba("#ff7300", 0.5)).toBe("rgba(255,115,0,0.5)");
    expect(hexToRgba("red", 0.5)).toBe("red");
  });
  it("draws the grid in the text colour, or grey when it matches the background", () => {
    expect(gridColor("#ffffff", "#000000")).toBe("rgba(0,0,0,0.1)");
    expect(gridColor("#AAAAAA", "#aaaaaa")).toBe("rgba(128,128,128,0.15)");
  });
  it("defaults to light or dark colours", () => {
    expect(defaultChartColors(false).bg).toBe("#ffffff");
    expect(defaultChartColors(true).bg).toBe("#161821");
  });
  it("treats an empty or invalid bound as automatic", () => {
    expect(parseBound("")).toBeNull();
    expect(parseBound("abc")).toBeNull();
    expect(parseBound("-2.5")).toBe(-2.5);
    expect(parseBound("0")).toBe(0);
  });
  it("builds a safe file name", () => {
    expect(chartFileName("Q1/Q2: results?")).toBe("Q1Q2 results.png");
    expect(chartFileName("  ")).toBe("chart.png");
  });
  it("counts non-blank rows", () => {
    expect(countRows("a\n\n b \n")).toBe(2);
  });
});

describe("baselineMax", () => {
  const category = (values: number[]) => ({ kind: "category" as const, labels: ["a"], series: [{ name: "s", values }] });
  it("keeps zero as the top of a bar chart whose values are all negative", () => {
    expect(baselineMax("bar", category([-8, -3]))).toBe(0);
    expect(baselineMax("horizontalBar", category([-8, -3]))).toBe(0);
  });
  it("is the highest value otherwise, and automatic for other charts", () => {
    expect(baselineMax("bar", category([-5, 7]))).toBe(7);
    expect(baselineMax("line", category([-8, -3]))).toBe("auto");
    expect(baselineMax("scatter", { kind: "scatter", points: [{ x: 1, y: 2 }] })).toBe("auto");
  });
  it("copes with a very large dataset", () => {
    const values = Array.from({ length: 300000 }, (_, i) => (i % 2 ? -i : i));
    expect(baselineMax("bar", category(values))).toBe(299998);
    expect(baselineMin("bar", category(values))).toBe(-299999);
  });
});

describe("distinctColors", () => {
  it("keeps the palette's colours and makes more, all different, when it runs out", () => {
    const out = distinctColors(CHART_PALETTES.Default, 20);
    expect(out.slice(0, 8)).toEqual([...CHART_PALETTES.Default]);
    expect(new Set(out.map((c) => c.toUpperCase())).size).toBe(20);
    for (const c of out) expect(c).toMatch(/^#[0-9a-f]{6}$/i);
  });
  it("replaces a colour that repeats an earlier one", () => {
    const out = distinctColors(["#FF0000", "#00ff00", "#FF0000"], 3);
    expect(out[0]).toBe("#FF0000");
    expect(out[1]).toBe("#00ff00");
    expect(new Set(out.map((c) => c.toUpperCase())).size).toBe(3);
  });
  it("is the same on every call, and the legend uses the same list", () => {
    expect(distinctColors(CHART_PALETTES.Warm, 12)).toEqual(distinctColors(CHART_PALETTES.Warm, 12));
    const parsed = { kind: "single" as const, labels: Array.from({ length: 10 }, (_, i) => `s${i}`), values: Array(10).fill(1) };
    const colors = distinctColors(CHART_PALETTES.Default, colorCount(parsed));
    expect(new Set(legendEntries(parsed, colors).map((e) => e.color)).size).toBe(10);
  });
});

describe("chart size limits", () => {
  const rows = (n: number): string => Array.from({ length: n }, (_, i) => `s${i},1`).join("\n");

  it("gives the maximum count all different colours quickly", () => {
    const started = performance.now();
    const out = distinctColors(CHART_PALETTES.Default, MAX_CHART_SERIES);
    expect(performance.now() - started).toBeLessThan(1000);
    expect(out).toHaveLength(MAX_CHART_SERIES);
    expect(new Set(out.map((c) => c.toUpperCase())).size).toBe(MAX_CHART_SERIES);
    for (const c of out) expect(c).toMatch(/^#[0-9a-f]{6}$/i);
  });

  it("still ends, with all different colours, far beyond the limit", () => {
    const started = performance.now();
    const out = distinctColors([], 5000);
    expect(performance.now() - started).toBeLessThan(2000);
    expect(new Set(out.map((c) => c.toUpperCase())).size).toBe(5000);
  });

  it("rejects 2000 slices quickly, and accepts exactly the maximum", () => {
    const started = performance.now();
    const r = parseChartData(rows(2000), "pie");
    expect(performance.now() - started).toBeLessThan(1000);
    expect(r).toEqual({ ok: false, error: `Too many slices: 2000. A chart can show at most ${MAX_CHART_SERIES}.` });
    expect(parseChartData(rows(MAX_CHART_SERIES), "pie").ok).toBe(true);
    expect(parseChartData(rows(MAX_CHART_SERIES + 1), "doughnut").ok).toBe(false);
  });

  it("rejects too many series in a multi-series chart", () => {
    const header = `Labels,${Array.from({ length: MAX_CHART_SERIES + 1 }, (_, i) => `S${i}`).join(",")}`;
    const r = parseChartData(`${header}\nQ1,${Array(MAX_CHART_SERIES + 1).fill(1).join(",")}`, "bar");
    expect(r.ok).toBe(false);
    expect(!r.ok && r.error).toMatch(/^Too many series: 201/);
  });
});

describe("baselineMin", () => {
  const category = { kind: "category" as const, labels: ["a"], series: [{ name: "s", values: [40, 200] }] };
  it("starts bars and areas at zero, or at a negative minimum", () => {
    expect(baselineMin("bar", category)).toBe(0);
    expect(baselineMin("horizontalBar", category)).toBe(0);
    expect(baselineMin("area", category)).toBe(0);
    expect(baselineMin("bar", { ...category, series: [{ name: "s", values: [-5, 3] }] })).toBe(-5);
  });
  it("lets lines and scatter fit their data", () => {
    expect(baselineMin("line", category)).toBe("auto");
    expect(baselineMin("scatter", { kind: "scatter", points: [{ x: 1, y: 2 }] })).toBe("auto");
  });
});
