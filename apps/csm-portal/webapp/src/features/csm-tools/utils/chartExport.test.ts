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

import { afterEach, describe, expect, it, vi } from "vitest";
import { legendLayout, renderChartPng, serializeSvg } from "./chartExport";

describe("legendLayout", () => {
  const items = [{ textWidth: 40 }, { textWidth: 60 }, { textWidth: 50 }];

  it("is empty with no entries", () => {
    expect(legendLayout([], "top", 300, 12)).toEqual({ positions: [], width: 0, height: 0 });
  });

  it("flows a top legend on one row when it fits", () => {
    const layout = legendLayout(items, "top", 600, 12);
    expect(new Set(layout.positions.map((p) => p.y)).size).toBe(1);
    expect(layout.positions[1].x).toBeGreaterThan(layout.positions[0].x);
    expect(layout.width).toBe(600);
  });

  it("wraps to another row when the width runs out", () => {
    const layout = legendLayout(items, "bottom", 100, 12);
    expect(layout.positions[1].y).toBeGreaterThan(layout.positions[0].y);
    expect(layout.positions[1].x).toBe(layout.positions[0].x);
  });

  it("stacks a side legend in one column sized to the widest entry", () => {
    const layout = legendLayout(items, "right", 600, 10);
    expect(layout.positions.map((p) => p.x)).toEqual([12, 12, 12]);
    expect(layout.positions[2].y).toBeGreaterThan(layout.positions[1].y);
    expect(layout.width).toBe(10 + 6 + 60 + 24);
  });
});

describe("serializeSvg", () => {
  it("returns a standalone document with a namespace, size and font", () => {
    const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
    svg.setAttribute("width", "320");
    svg.setAttribute("height", "200");
    const out = serializeSvg(svg);
    expect([out.width, out.height]).toEqual([320, 200]);
    expect(out.markup).toContain('xmlns="http://www.w3.org/2000/svg"');
    expect(out.markup).toContain('font-family="sans-serif"');
  });
});

describe("renderChartPng canvas size", () => {
  afterEach(() => vi.restoreAllMocks());

  async function canvasHeight(position: "top" | "left", entries: number, fontSize: number): Promise<number> {
    const canvases: HTMLCanvasElement[] = [];
    const ctx = new Proxy({ measureText: () => ({ width: 40 }) } as unknown as CanvasRenderingContext2D, {
      get: (t, p) => (p in t ? (t as never)[p] : () => undefined),
      set: () => true,
    });
    vi.spyOn(HTMLCanvasElement.prototype, "getContext").mockImplementation(function (this: HTMLCanvasElement) {
      canvases.push(this);
      return ctx;
    } as never);
    vi.spyOn(HTMLCanvasElement.prototype, "toBlob").mockImplementation((cb: BlobCallback) => cb(new Blob(["x"])));
    Object.defineProperty(URL, "createObjectURL", { value: () => "blob:test/1", configurable: true });
    Object.defineProperty(URL, "revokeObjectURL", { value: () => undefined, configurable: true });
    vi.stubGlobal(
      "Image",
      class {
        onload: (() => void) | null = null;
        onerror: (() => void) | null = null;
        set src(_v: string) {
          queueMicrotask(() => this.onload?.());
        }
      },
    );
    const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
    svg.setAttribute("width", "400");
    svg.setAttribute("height", "360");
    await renderChartPng({
      svg,
      title: "",
      legend: Array.from({ length: entries }, (_, i) => ({ label: `s${i}`, color: "#000000" })),
      legendPosition: position,
      showLegend: true,
      background: "#ffffff",
      textColor: "#000000",
      fontSize,
    });
    vi.unstubAllGlobals();
    return canvases[0].height;
  }

  it("grows to hold a side legend taller than the plot", async () => {
    // 12 entries at 24px: 12 * 38 + 24 = 480, taller than the 360px plot (scaled by the export factor).
    const tall = await canvasHeight("left", 12, 24);
    const short = await canvasHeight("left", 2, 12);
    expect(tall / short).toBeCloseTo(480 / 360, 5);
  });

  it("still adds a top legend to the plot's height", async () => {
    const withLegend = await canvasHeight("top", 2, 12);
    const side = await canvasHeight("left", 2, 12);
    expect(withLegend).toBeGreaterThan(side);
  });
});
