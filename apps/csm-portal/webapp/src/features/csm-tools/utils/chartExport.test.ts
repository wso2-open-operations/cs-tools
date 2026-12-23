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
import { legendLayout, serializeSvg } from "./chartExport";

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
