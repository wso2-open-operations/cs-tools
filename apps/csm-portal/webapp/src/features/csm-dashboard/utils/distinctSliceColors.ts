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

import type { BeWidgetPaletteColor } from "@api/backend/types";

/** Used in order when a slice's own config omits `color`. */
export const DEFAULT_SLICE_COLOR_ROTATION: BeWidgetPaletteColor[] = [
  "primary",
  "warning",
  "secondary",
  "info",
  "success",
  "error",
];

/** The part of a theme palette entry this needs (`theme.palette[key]`). */
interface PaletteEntry {
  main: string;
  light?: string;
  dark?: string;
}

export type SlicePalette = Record<BeWidgetPaletteColor, PaletteEntry>;

/**
 * One colour per slice of a pie or bar widget, never the same colour twice
 * while the palette has an unused one.
 *
 * A slice keeps its configured colour (or its rotation colour when it has
 * none) unless an earlier slice already shows that exact colour. Compared by
 * the resolved value, not the key, because two roles can share a colour in a
 * theme. A slice that loses gets the first unused `main` from the rotation,
 * then the unused `dark` and `light` shades; only past those does a colour
 * repeat. Colours a slice asked for are claimed first, so a repeat never
 * takes a later slice's own colour.
 */
export function distinctSliceColors(
  slices: ReadonlyArray<{ color?: BeWidgetPaletteColor }>,
  palette: SlicePalette,
): string[] {
  // A slice's colour comes from the dashboard config unchecked, so a key the
  // palette doesn't have falls back to the rotation instead of crashing.
  const lookup: Partial<Record<string, PaletteEntry>> = palette;
  const preferred = slices.map((slice, i) => {
    const rotation = palette[DEFAULT_SLICE_COLOR_ROTATION[i % DEFAULT_SLICE_COLOR_ROTATION.length]];
    return ((slice.color && lookup[slice.color]) || rotation).main;
  });
  const used = new Set<string>();
  const result: (string | undefined)[] = preferred.map((color) => {
    const key = color.toLowerCase();
    if (used.has(key)) return undefined;
    used.add(key);
    return color;
  });

  const spares = [
    ...DEFAULT_SLICE_COLOR_ROTATION.map((key) => palette[key].main),
    ...DEFAULT_SLICE_COLOR_ROTATION.map((key) => palette[key].dark),
    ...DEFAULT_SLICE_COLOR_ROTATION.map((key) => palette[key].light),
  ].filter((color): color is string => Boolean(color));

  return result.map((color, i) => {
    if (color) return color;
    const spare = spares.find((candidate) => !used.has(candidate.toLowerCase()));
    if (!spare) return preferred[i];
    used.add(spare.toLowerCase());
    return spare;
  });
}
