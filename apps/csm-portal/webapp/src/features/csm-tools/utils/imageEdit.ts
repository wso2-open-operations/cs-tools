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

/** Larger images are scaled down to this longest side when loaded. */
export const IMAGE_MAX_LOAD = 4000;
/** The most a manual resize may ask for, on either side. */
export const IMAGE_MAX_DIM = 8000;
/** Undo steps kept: each is a full copy of the pixels. */
export const IMAGE_HISTORY = 12;

export interface Point {
  x: number;
  y: number;
}

export interface Rect {
  x: number;
  y: number;
  w: number;
  h: number;
}

/** The rectangle between two corners, whichever way it was dragged. */
export function normRect(a: Point, b: Point): Rect {
  return { x: Math.min(a.x, b.x), y: Math.min(a.y, b.y), w: Math.abs(a.x - b.x), h: Math.abs(a.y - b.y) };
}

/** The size to load an image at: unchanged, or scaled so its longest side is `max`. */
export function fitWithin(
  width: number,
  height: number,
  max: number = IMAGE_MAX_LOAD,
): { width: number; height: number; scaled: boolean } {
  const longest = Math.max(width, height);
  if (longest <= max) return { width, height, scaled: false };
  const scale = max / longest;
  return {
    width: Math.max(1, Math.round(width * scale)),
    height: Math.max(1, Math.round(height * scale)),
    scaled: true,
  };
}

export function humanSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1048576) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / 1048576).toFixed(2)} MB`;
}

/**
 * The other side of a resize when the ratio is locked: the width gives the
 * height and the other way round. `null` when the typed side is not a positive number.
 */
export function linkedDimension(changed: "w" | "h", value: number, width: number, height: number): number | null {
  if (!Number.isFinite(value) || value <= 0 || width <= 0 || height <= 0) return null;
  const ratio = width / height;
  return Math.round(changed === "w" ? value / ratio : value * ratio);
}

/** A typed whole number, read in full: `NaN` for empty, fractional or trailing-text input. */
export function parseWholeNumber(text: string): number {
  if (text.trim() === "") return Number.NaN;
  const n = Number(text);
  return Number.isInteger(n) ? n : Number.NaN;
}

/** The size typed into the resize boxes, checked against the limits. */
export function parseDimensions(width: string, height: string): ToolResult<{ w: number; h: number }> {
  const w = parseWholeNumber(width);
  const h = parseWholeNumber(height);
  if (!Number.isInteger(w) || !Number.isInteger(h) || w < 1 || h < 1) return fail("Enter a valid width and height.");
  if (w > IMAGE_MAX_DIM || h > IMAGE_MAX_DIM) return fail(`Max dimension is ${IMAGE_MAX_DIM}px.`);
  return ok({ w, h });
}

/**
 * A rectangle snapped to whole pixels and held inside a `width` x `height`
 * image. `null` when nothing of it is left.
 */
export function clampRegion(rect: Rect, width: number, height: number): Rect | null {
  const left = Math.round(rect.x);
  const top = Math.round(rect.y);
  const x = Math.max(0, left);
  const y = Math.max(0, top);
  // The right and bottom edges come from the original rectangle, so a part
  // that hangs off the left or top is cut away rather than made up elsewhere.
  const w = Math.min(width, Math.round(rect.x + rect.w)) - x;
  const h = Math.min(height, Math.round(rect.y + rect.h)) - y;
  if (w <= 0 || h <= 0) return null;
  return { x, y, w, h };
}

/** The two barbs of an arrow head at `b`, for an arrow drawn from `a`. */
export function arrowHead(a: Point, b: Point, stroke: number): { left: Point; right: Point } {
  const head = Math.max(12, stroke * 3);
  const angle = Math.atan2(b.y - a.y, b.x - a.x);
  return {
    left: { x: b.x - head * Math.cos(angle - Math.PI / 6), y: b.y - head * Math.sin(angle - Math.PI / 6) },
    right: { x: b.x - head * Math.cos(angle + Math.PI / 6), y: b.y - head * Math.sin(angle + Math.PI / 6) },
  };
}

/** The part of canvas ImageData the pixelate step reads and returns. */
export interface PixelBlock {
  data: Uint8ClampedArray;
  width: number;
  height: number;
}

/**
 * Replaces each `block` x `block` square of the pixels with its average colour
 * (edge squares may be smaller). Returns new pixels; the input is not changed.
 */
export function pixelate(source: PixelBlock, block: number): Uint8ClampedArray<ArrayBuffer> {
  const size = Math.max(1, Math.round(block));
  const { data, width, height } = source;
  const out = new Uint8ClampedArray(data.length);
  for (let by = 0; by < height; by += size) {
    for (let bx = 0; bx < width; bx += size) {
      let r = 0;
      let g = 0;
      let b = 0;
      let a = 0;
      let n = 0;
      const endY = Math.min(by + size, height);
      const endX = Math.min(bx + size, width);
      for (let y = by; y < endY; y++) {
        for (let x = bx; x < endX; x++) {
          const i = (y * width + x) * 4;
          r += data[i];
          g += data[i + 1];
          b += data[i + 2];
          a += data[i + 3];
          n++;
        }
      }
      const avg = [Math.round(r / n), Math.round(g / n), Math.round(b / n), Math.round(a / n)];
      for (let y = by; y < endY; y++) {
        for (let x = bx; x < endX; x++) {
          const i = (y * width + x) * 4;
          out[i] = avg[0];
          out[i + 1] = avg[1];
          out[i + 2] = avg[2];
          out[i + 3] = avg[3];
        }
      }
    }
  }
  return out;
}

export const EXPORT_FORMATS = [
  { mime: "image/png", label: "PNG", extension: "png" },
  { mime: "image/jpeg", label: "JPEG", extension: "jpg" },
  { mime: "image/webp", label: "WebP", extension: "webp" },
] as const;

export type ExportMime = (typeof EXPORT_FORMATS)[number]["mime"];

export function exportExtension(mime: string): string {
  return EXPORT_FORMATS.find((f) => f.mime === mime)?.extension ?? "png";
}

/** PNG is lossless, so it takes no quality. */
export function exportQuality(mime: string, percent: number): number | undefined {
  if (mime === "image/png") return undefined;
  return Math.min(100, Math.max(1, percent)) / 100;
}

/** Push `snapshot` as the newest step after `index`, dropping redo steps and the oldest beyond the cap. */
export function pushHistory<T>(history: T[], index: number, snapshot: T, cap: number = IMAGE_HISTORY): { history: T[]; index: number } {
  const next = [...history.slice(0, index + 1), snapshot];
  while (next.length > cap) next.shift();
  return { history: next, index: next.length - 1 };
}
