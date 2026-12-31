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
import { render, screen } from "@testing-library/react";
import RouteSuspenseFallback from "@components/route-fallback/RouteSuspenseFallback";
import WheelLoader from "./WheelLoader";
import { MOVE_EASING, SLOTS, slotDelay, slotStyle, wheelKeyframes } from "./wheelFrame";

describe("WheelLoader", () => {
  it("draws the mark's ten ring slots, named for screen readers", () => {
    const { container } = render(<WheelLoader label="Loading cases" />);

    expect(screen.getByRole("progressbar", { name: "Loading cases" })).toBeTruthy();
    expect(container.querySelectorAll("[data-wheel-oval]")).toHaveLength(10);
  });

  it("shows the whole mark from its first frame: nine ovals and the gap, each in its own slot", () => {
    const { container } = render(<WheelLoader />);
    const ovals = [...container.querySelectorAll<HTMLElement>("[data-wheel-oval]")];

    expect(ovals.filter((o) => o.style.opacity === "1")).toHaveLength(9);
    expect(ovals.filter((o) => o.style.opacity === "0")).toHaveLength(1);
    ovals.forEach((o, i) => {
      expect(o.style.transform).toBe(slotStyle(SLOTS[i], 48).transform);
      expect(o.style.animationDelay).toBe(slotDelay(i));
    });
  });

  it("is what a page shows while it loads", () => {
    render(<RouteSuspenseFallback />);

    expect(screen.getByRole("progressbar", { name: "Loading" })).toBeTruthy();
  });
});

describe("wheelKeyframes", () => {
  const frames = wheelKeyframes(48);

  it("animates only transform and opacity, so it runs off the main thread", () => {
    for (const frame of Object.values(frames)) {
      expect(Object.keys(frame).filter((k) => k !== "animationTimingFunction").sort()).toEqual([
        "opacity",
        "transform",
      ]);
    }
  });

  it("moves an oval to the next slot with the overshooting curve, then holds it there", () => {
    expect(frames["0%"]).toMatchObject({ ...slotStyle(SLOTS[0], 48), animationTimingFunction: MOVE_EASING });
    // 300ms of each 460ms slot is the move.
    expect(frames["6.522%"]).toMatchObject({ ...slotStyle(SLOTS[1], 48), animationTimingFunction: "linear" });
    expect(frames["10%"]).toMatchObject(slotStyle(SLOTS[1], 48));
    expect(frames["100%"]).toEqual(slotStyle(SLOTS[0], 48));
  });

  it("starts each oval a slot later than the one before", () => {
    expect(slotDelay(0)).toBe("-0.00s");
    expect(slotDelay(1)).toBe("-0.46s");
    expect(slotDelay(9)).toBe("-4.14s");
  });
});

describe("RouteSuspenseFallback", () => {
  it("centres the wheel on the window for a full-page load, and on its area otherwise", () => {
    const { rerender } = render(<RouteSuspenseFallback centerOnWindow />);
    const frame = () => screen.getByRole("progressbar").parentElement as HTMLElement;
    expect(getComputedStyle(frame()).position).toBe("fixed");

    rerender(<RouteSuspenseFallback />);
    expect(getComputedStyle(frame()).position).not.toBe("fixed");
  });
});
