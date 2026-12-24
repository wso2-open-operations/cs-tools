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

// The wheel loader's geometry and timing. See WheelLoader.tsx.

export type Slot = { cx: number; cy: number; rx: number; ry: number; opacity: number };

export const VIEW_BOX = "-20 0 1375 1402";
export const ASPECT = 1375 / 1402;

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

const PERIOD_MS = 460;
const MOVE_MS = 300;

/** Back-out easing for each step: it passes the next slot slightly, then settles. */
export function wheelEase(x: number): number {
  const c = 1.9;
  return 1 + (c + 1) * Math.pow(x - 1, 3) + c * Math.pow(x - 1, 2);
}

/** Where each oval is `elapsed` ms after the loader appeared. */
// No fade-in: the wheel is drawn whole from its first frame, since it takes
// over from the boot screen's wheel, and a wait shorter than a fade would
// otherwise show nothing at all.
export function wheelFrame(elapsed: number): Slot[] {
  const step = Math.floor(elapsed / PERIOD_MS);
  const within = elapsed - step * PERIOD_MS;
  const p = within < MOVE_MS ? wheelEase(within / MOVE_MS) : 1;
  return SLOTS.map((_, i) => {
    const from = SLOTS[(i + step) % SLOTS.length];
    const to = SLOTS[(i + step + 1) % SLOTS.length];
    const at = (a: number, b: number) => a + (b - a) * p;
    return {
      cx: at(from.cx, to.cx),
      cy: at(from.cy, to.cy),
      rx: at(from.rx, to.rx),
      ry: at(from.ry, to.ry),
      opacity: Math.min(1, Math.max(0, at(from.opacity, to.opacity))),
    };
  });
}
