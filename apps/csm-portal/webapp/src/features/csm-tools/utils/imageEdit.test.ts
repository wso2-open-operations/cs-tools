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
  arrowHead,
  clampRegion,
  exportExtension,
  exportQuality,
  fitWithin,
  humanSize,
  linkedDimension,
  normRect,
  parseDimensions,
  pixelate,
  pushHistory,
  parseWholeNumber,
} from "./imageEdit";

describe("normRect", () => {
  it("is the same whichever corner the drag started at", () => {
    expect(normRect({ x: 10, y: 20 }, { x: 4, y: 50 })).toEqual({ x: 4, y: 20, w: 6, h: 30 });
  });
});

describe("fitWithin", () => {
  it("leaves a small image alone and scales a large one by its longest side", () => {
    expect(fitWithin(800, 600)).toEqual({ width: 800, height: 600, scaled: false });
    expect(fitWithin(8000, 4000)).toEqual({ width: 4000, height: 2000, scaled: true });
    expect(fitWithin(1, 10000)).toEqual({ width: 1, height: 4000, scaled: true });
    expect(fitWithin(10000, 1)).toEqual({ width: 4000, height: 1, scaled: true });
    expect(fitWithin(3000, 6000, 3000)).toEqual({ width: 1500, height: 3000, scaled: true });
  });
});

describe("humanSize", () => {
  it("picks B, KB or MB", () => {
    expect(humanSize(512)).toBe("512 B");
    expect(humanSize(2048)).toBe("2.0 KB");
    expect(humanSize(3 * 1048576)).toBe("3.00 MB");
  });
});

describe("linkedDimension", () => {
  it("keeps the ratio in both directions and rejects bad input", () => {
    expect(linkedDimension("w", 400, 800, 600)).toBe(300);
    expect(linkedDimension("h", 300, 800, 600)).toBe(400);
    expect(linkedDimension("w", 0, 800, 600)).toBeNull();
    expect(linkedDimension("w", Number.NaN, 800, 600)).toBeNull();
  });
});

describe("parseDimensions", () => {
  it("accepts whole sizes within the limit", () => {
    expect(parseDimensions("640", "480")).toEqual({ ok: true, value: { w: 640, h: 480 } });
  });
  it("reads the whole string: 1e3 is 1000, partial or fractional input is rejected", () => {
    expect(parseDimensions("1e3", "20")).toEqual({ ok: true, value: { w: 1000, h: 20 } });
    expect(parseDimensions("12abc", "20")).toMatchObject({ ok: false });
    expect(parseDimensions("1.5", "20")).toMatchObject({ ok: false });
    expect(parseDimensions("1e", "20")).toMatchObject({ ok: false });
    expect(parseWholeNumber("1e3")).toBe(1000);
    expect(parseWholeNumber("12abc")).toBeNaN();
    expect(parseWholeNumber("")).toBeNaN();
  });
  it("rejects empty, zero and oversized values", () => {
    expect(parseDimensions("", "10")).toEqual({ ok: false, error: "Enter a valid width and height." });
    expect(parseDimensions("0", "10")).toMatchObject({ ok: false });
    expect(parseDimensions("9000", "10")).toEqual({ ok: false, error: "Max dimension is 8000px." });
  });
});

describe("clampRegion", () => {
  it("rounds and trims a region to the image", () => {
    expect(clampRegion({ x: -5.4, y: 2.2, w: 50.6, h: 500 }, 100, 40)).toEqual({ x: 0, y: 2, w: 45, h: 38 });
  });
  it("keeps only the visible part of a drag that starts off the image", () => {
    expect(clampRegion({ x: -20, y: 0, w: 50, h: 10 }, 100, 40)).toEqual({ x: 0, y: 0, w: 30, h: 10 });
    expect(clampRegion({ x: 0, y: -8, w: 10, h: 20 }, 100, 40)).toEqual({ x: 0, y: 0, w: 10, h: 12 });
  });
  it("returns null when nothing is inside the image", () => {
    expect(clampRegion({ x: -30, y: 0, w: 20, h: 10 }, 100, 40)).toBeNull();
    expect(clampRegion({ x: 120, y: 0, w: 10, h: 10 }, 100, 40)).toBeNull();
    expect(clampRegion({ x: 0, y: 0, w: 0.2, h: 10 }, 100, 40)).toBeNull();
  });
});

describe("arrowHead", () => {
  it("puts both barbs behind the tip, symmetric about the line", () => {
    const { left, right } = arrowHead({ x: 0, y: 0 }, { x: 100, y: 0 }, 2);
    expect(left.x).toBeCloseTo(100 - 12 * Math.cos(Math.PI / 6));
    expect(right.x).toBeCloseTo(left.x);
    expect(left.y).toBeCloseTo(-right.y);
  });
});

describe("pixelate", () => {
  const px = (v: number): number[] => [v, v, v, 255];
  it("averages each block and leaves the input untouched", () => {
    // 2x1 image: black, white. One block of 2 gives mid grey in both.
    const data = new Uint8ClampedArray([...px(0), ...px(255)]);
    const out = pixelate({ data, width: 2, height: 1 }, 2);
    expect(Array.from(out)).toEqual([...px(128), ...px(128)]);
    expect(Array.from(data)).toEqual([...px(0), ...px(255)]);
  });
  it("handles edge blocks smaller than the block size", () => {
    // 3x1: block 2 averages the first two, the last pixel stands alone.
    const data = new Uint8ClampedArray([...px(0), ...px(100), ...px(40)]);
    expect(Array.from(pixelate({ data, width: 3, height: 1 }, 2))).toEqual([...px(50), ...px(50), ...px(40)]);
  });
});

describe("export helpers", () => {
  it("maps formats to extensions and gives PNG no quality", () => {
    expect(exportExtension("image/jpeg")).toBe("jpg");
    expect(exportExtension("image/webp")).toBe("webp");
    expect(exportExtension("image/png")).toBe("png");
    expect(exportQuality("image/png", 80)).toBeUndefined();
    expect(exportQuality("image/jpeg", 80)).toBe(0.8);
    expect(exportQuality("image/jpeg", 500)).toBe(1);
  });
});

describe("pushHistory", () => {
  it("drops redo steps and caps the length", () => {
    expect(pushHistory(["a", "b", "c"], 1, "d")).toEqual({ history: ["a", "b", "d"], index: 2 });
    expect(pushHistory(["a", "b", "c"], 2, "d", 3)).toEqual({ history: ["b", "c", "d"], index: 2 });
  });
});
