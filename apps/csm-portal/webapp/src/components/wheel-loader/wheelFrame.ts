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

// The wheel loader's geometry and timing, as CSS keyframes. See WheelLoader.tsx.

export type Slot = { cx: number; cy: number; rx: number; ry: number; opacity: number };

/** The mark's drawing area, in its own units: x from -20, y from 0. */
const MARK_WIDTH = 1375;
const MARK_HEIGHT = 1402;
const MARK_LEFT = -20;
export const ASPECT = MARK_WIDTH / MARK_HEIGHT;

/** Ring order, clockwise from the top. The fourth is the gap. */
export const SLOTS: readonly Slot[] = [
  { cx: 742.48, cy: 38.71, rx: 223.72, ry: 38.71, opacity: 1 },
  { cx: 994.89, cy: 214.11, rx: 205.12, ry: 81.09, opacity: 1 },
  { cx: 1121.72, cy: 446.86, rx: 213.06, ry: 96.05, opacity: 1 },
  { cx: 1180, cy: 700, rx: 150, ry: 8, opacity: 0 },
  { cx: 1121.72, cy: 954.99, rx: 213.06, ry: 96.05, opacity: 1 },
  { cx: 994.89, cy: 1187.74, rx: 205.12, ry: 81.09, opacity: 1 },
  { cx: 742.48, cy: 1363.14, rx: 223.72, ry: 38.71, opacity: 1 },
  { cx: 287.14, cy: 933.67, rx: 173.98, ry: 81.09, opacity: 1 },
  { cx: 213.06, cy: 700.92, rx: 213.06, ry: 96.05, opacity: 1 },
  { cx: 287.14, cy: 468.17, rx: 173.98, ry: 81.09, opacity: 1 },
];

/** One slot per period; the move takes the first `MOVE_MS` of it. */
export const PERIOD_MS = 460;
const MOVE_MS = 300;
/** A back-out curve: the move passes the next slot a little, then settles. */
export const MOVE_EASING = "cubic-bezier(0.3, 1.5, 0.5, 1)";

/** Each oval is a circle of this size, scaled into its ellipse. */
export const OVAL_PX = 10;

/** The transform and opacity that put an oval in `slot`, for a mark `size` px high. */
export function slotStyle(slot: Slot, size: number): { transform: string; opacity: number } {
  const unit = size / MARK_HEIGHT;
  const x = (slot.cx - MARK_LEFT) * unit - OVAL_PX / 2;
  const y = slot.cy * unit - OVAL_PX / 2;
  const sx = (2 * slot.rx * unit) / OVAL_PX;
  const sy = Math.max((2 * slot.ry * unit) / OVAL_PX, 0.01);
  return {
    transform: `translate(${x.toFixed(2)}px, ${y.toFixed(2)}px) scale(${sx.toFixed(3)}, ${sy.toFixed(3)})`,
    opacity: slot.opacity,
  };
}

type Frames = Record<string, { transform: string; opacity: number; animationTimingFunction?: string }>;

/**
 * Keyframes for one full turn of an oval that starts at the top slot. Every
 * oval runs the same keyframes, each started a slot later (see `slotDelay`).
 * Only transform and opacity change, so the browser animates them off the
 * main thread and the wheel keeps turning while the page is busy.
 */
export function wheelKeyframes(size: number): Frames {
  const frames: Frames = {};
  const step = 100 / SLOTS.length;
  const move = (MOVE_MS / PERIOD_MS) * step;
  SLOTS.forEach((slot, k) => {
    const next = SLOTS[(k + 1) % SLOTS.length];
    frames[`${+(k * step).toFixed(3)}%`] = { ...slotStyle(slot, size), animationTimingFunction: MOVE_EASING };
    frames[`${+(k * step + move).toFixed(3)}%`] = { ...slotStyle(next, size), animationTimingFunction: "linear" };
  });
  frames["100%"] = slotStyle(SLOTS[0], size);
  return frames;
}

/** The negative delay that puts oval `i` at slot `i` when the wheel appears. */
export function slotDelay(i: number): string {
  return `-${((i * PERIOD_MS) / 1000).toFixed(2)}s`;
}
