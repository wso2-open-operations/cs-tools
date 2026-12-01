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
import { colorAt, makeTierColorOf, NEUTRAL_TIER_COLOR, TIER_PALETTE, tierLabel } from "./palette";

const tier = (priority: string) => ({ priority, acknowledgement: null, resolution: null });

describe("palette", () => {
  it("colours a tier by its position in the tier list, whatever its name", () => {
    const colorOf = makeTierColorOf([tier("T1"), tier("Urgent"), tier("whatever")]);
    expect(colorOf("T1")).toBe(TIER_PALETTE[0]);
    expect(colorOf("Urgent")).toBe(TIER_PALETTE[1]);
    expect(colorOf("whatever")).toBe(TIER_PALETTE[2]);
  });

  it("gives no priority, an unknown tier, and a position past the palette the neutral colour", () => {
    const many = Array.from({ length: TIER_PALETTE.length + 1 }, (_, i) => tier(`tier-${i}`));
    const colorOf = makeTierColorOf(many);
    expect(colorOf(null)).toBe(NEUTRAL_TIER_COLOR);
    expect(colorOf("not-in-the-list")).toBe(NEUTRAL_TIER_COLOR);
    expect(colorOf(`tier-${TIER_PALETTE.length}`)).toBe(NEUTRAL_TIER_COLOR);
    expect(colorAt(TIER_PALETTE.length)).toBe(NEUTRAL_TIER_COLOR);
    expect(colorAt(-1)).toBe(NEUTRAL_TIER_COLOR);
  });

  it("is neutral for everything before the tier list has loaded", () => {
    expect(makeTierColorOf(undefined)("T1")).toBe(NEUTRAL_TIER_COLOR);
  });

  it("labels a tier by its key and null as No priority", () => {
    expect(tierLabel("T1")).toBe("T1");
    expect(tierLabel(null)).toBe("No priority");
  });

  it("has at least eight distinct entries, none of them the neutral colour or a status colour", () => {
    expect(TIER_PALETTE.length).toBeGreaterThanOrEqual(8);
    expect(new Set(TIER_PALETTE).size).toBe(TIER_PALETTE.length);
    for (const color of TIER_PALETTE) {
      expect(color).not.toBe(NEUTRAL_TIER_COLOR);
      expect(color).not.toMatch(/violated|at-risk|ok|no-sla/);
    }
  });
});
