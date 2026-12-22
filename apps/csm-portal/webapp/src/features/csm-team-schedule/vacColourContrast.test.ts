/**
 * Copyright (c) 2026 WSO2 LLC. (https://www.wso2.com).
 *
 * WSO2 LLC. licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License.
 * You may obtain a copy of the License at
 *
 * http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

import { describe, expect, it } from "vitest";
import css from "./teamSchedule.css?raw";

// White text on the year-end vacation's teal must meet WCAG AA (4.5:1): the
// tag and the header badge are 9-11px text.

function luminance(hex: string): number {
  const [r, g, b] = [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16) / 255);
  const lin = (c: number) => (c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4);
  return 0.2126 * lin(r) + 0.7152 * lin(g) + 0.0722 * lin(b);
}

function contrast(a: string, b: string): number {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x);
  return (hi + 0.05) / (lo + 0.05);
}

describe("year-end vacation colour", () => {
  // Every declared value, whatever its form, so none escapes the checks below.
  const declared = (name: string) => [...css.matchAll(new RegExp(`${name}:\\s*([^;}]+)`, "g"))].map((m) => m[1].trim());
  const backgrounds = declared("--vac-bg");
  const foregrounds = declared("--vac-fg");

  it("is set for the light theme and both dark ones", () => {
    expect(backgrounds).toHaveLength(3);
    expect(foregrounds.length).toBeGreaterThan(0);
  });

  it("is written as six-digit hex, the only form this test can measure", () => {
    for (const value of [...backgrounds, ...foregrounds]) expect(value).toMatch(/^#[0-9a-fA-F]{6}$/);
  });

  it.each(backgrounds)("draws white text on %s at 4.5:1 or more", (bg) => {
    for (const fg of foregrounds) expect(contrast(fg, bg)).toBeGreaterThanOrEqual(4.5);
  });
});
