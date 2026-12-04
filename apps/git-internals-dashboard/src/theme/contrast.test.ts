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
import { TIER_PALETTE } from "@lib/palette";
import css from "./global.css?raw";

type Scheme = "light" | "dark";

// WCAG 2.x relative luminance and contrast ratio of sRGB hex colours.
type Rgb = [number, number, number];

function hexToRgb(hex: string): Rgb {
  const h = hex.replace("#", "");
  return [0, 2, 4].map((i) => parseInt(h.slice(i, i + 2), 16)) as Rgb;
}

function luminance([r, g, b]: Rgb): number {
  const [lr, lg, lb] = [r, g, b].map((c) => {
    const s = c / 255;
    return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * lr + 0.7152 * lg + 0.0722 * lb;
}

function contrast(a: Rgb, b: Rgb): number {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x);
  return (hi + 0.05) / (lo + 0.05);
}

/** color-mix(in srgb, fg pct%, bg): the foreground faded toward the background. */
function mix(fg: Rgb, bg: Rgb, pct: number): Rgb {
  return fg.map((c, i) => (c * pct) / 100 + (bg[i] * (100 - pct)) / 100) as Rgb;
}

function hueAndSaturation([r, g, b]: Rgb): { hue: number; saturation: number } {
  const [nr, ng, nb] = [r, g, b].map((c) => c / 255);
  const max = Math.max(nr, ng, nb);
  const min = Math.min(nr, ng, nb);
  const d = max - min;
  const l = (max + min) / 2;
  const saturation = d === 0 ? 0 : d / (1 - Math.abs(2 * l - 1));
  let hue = 0;
  if (d !== 0) {
    if (max === nr) hue = ((ng - nb) / d) % 6;
    else if (max === ng) hue = (nb - nr) / d + 2;
    else hue = (nr - ng) / d + 4;
  }
  return { hue: (hue * 60 + 360) % 360, saturation };
}

// The declarations of the stylesheet's rule for each theme, comments removed.
function declarations(selector: string): Map<string, string> {
  const start = css.indexOf(`${selector} {`);
  const body = css.slice(css.indexOf("{", start) + 1, css.indexOf("\n}", start)).replace(/\/\*[\s\S]*?\*\//g, "");
  return new Map(
    body
      .split(";")
      .map((d) => d.trim())
      .filter((d) => d.startsWith("--"))
      .map((d): [string, string] => [d.slice(0, d.indexOf(":")), d.slice(d.indexOf(":") + 1).trim()]),
  );
}

const RULES: Record<Scheme, Map<string, string>> = {
  light: declarations(":root"),
  dark: declarations('html[data-color-scheme="dark"]'),
};

/** A token's value in a theme: the dark rule overrides the root one. */
function declared(scheme: Scheme, name: string): string {
  const value = RULES[scheme].get(name) ?? RULES.light.get(name);
  if (value == null) throw new Error(`${name} is not declared`);
  return value;
}

// The theme's own colours the tokens are measured against: Oxygen UI's Acrylic
// base text and page background, and MUI's default status colours (which the
// Acrylic Purple theme does not override). Importing the theme object itself
// pulls in stylesheets Node cannot load.
const THEME = {
  light: { fg: "#40404b", page: "#f5f5f5", statuses: ["#d32f2f", "#ed6c02", "#2e7d32"] },
  dark: { fg: "#efefef", page: "#000000", statuses: ["#f44336", "#ffa726", "#66bb6a"] },
} as const;

function palette(scheme: Scheme) {
  const t = THEME[scheme];
  return {
    fg: hexToRgb(t.fg),
    page: hexToRgb(t.page),
    card: hexToRgb(declared(scheme, "--sla-card-solid")),
    statuses: t.statuses as readonly string[],
  };
}

/** A token's colour as the stylesheet declares it: a hex, or the foreground mixed toward the page. */
function resolve(scheme: Scheme, name: string): Rgb {
  const { fg, page } = palette(scheme);
  const value = declared(scheme, name);
  if (value.startsWith("#")) return hexToRgb(value);
  const alias = /^var\((--[\w-]+)\)$/.exec(value);
  if (alias) return resolve(scheme, alias[1]);
  const pct = /color-mix\(in srgb, var\(--sla-fg\) (\d+)%, var\(--sla-bg\)\)/.exec(value);
  if (!pct) throw new Error(`${name} has an unexpected value: ${value}`);
  return mix(fg, page, Number(pct[1]));
}

const SCHEMES: Scheme[] = ["light", "dark"];

describe.each(SCHEMES)("%s theme contrast", (scheme) => {
  const { fg, page, card, statuses } = palette(scheme);
  const surfaces: [string, Rgb][] = [["page", page], ["card", card]];

  it.each(["--sla-fg3", "--sla-no-sla"])("%s reaches 4.5:1 on the page and the card, and still reads lighter than the foreground", (name) => {
    const color = resolve(scheme, name);
    for (const [, surface] of surfaces) {
      expect(contrast(color, surface)).toBeGreaterThanOrEqual(4.5);
      expect(contrast(color, surface)).toBeLessThan(contrast(fg, surface));
    }
  });

  it("gives every tier colour 4.5:1 with the chip text and 3:1 against the page and card", () => {
    const text = resolve(scheme, "--sla-tier-text");
    const neutral = resolve(scheme, "--sla-no-sla");
    const colors = [...TIER_PALETTE.map((v) => resolve(scheme, v.slice(4, -1))), neutral];
    for (const color of colors) {
      expect(contrast(color, text)).toBeGreaterThanOrEqual(4.5);
      for (const [, surface] of surfaces) expect(contrast(color, surface)).toBeGreaterThanOrEqual(3);
    }
  });

  it("has eight distinct tier hues, none a status colour, the neutral grey, red or pink", () => {
    const hexes = TIER_PALETTE.map((v) => declared(scheme, v.slice(4, -1)).toLowerCase());
    expect(hexes).toHaveLength(8);
    expect(new Set(hexes).size).toBe(8);
    for (const hex of hexes) {
      expect(statuses).not.toContain(hex);
      const { hue, saturation } = hueAndSaturation(hexToRgb(hex));
      expect(saturation).toBeGreaterThan(0.2);
      expect(hue < 12 || hue >= 330).toBe(false);
    }
  });
});

describe("contrast helpers", () => {
  it("computes the WCAG ratio", () => {
    expect(contrast([0, 0, 0], [255, 255, 255])).toBeCloseTo(21, 5);
    expect(contrast([118, 118, 118], [255, 255, 255])).toBeCloseTo(4.54, 2);
  });
});
