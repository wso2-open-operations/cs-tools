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
import { wheelEase, wheelFrame } from "./wheelFrame";

describe("WheelLoader", () => {
  it("draws the mark's ten ring slots, named for screen readers", () => {
    const { container } = render(<WheelLoader label="Loading cases" />);

    expect(screen.getByRole("progressbar", { name: "Loading cases" })).toBeTruthy();
    expect(container.querySelectorAll("ellipse")).toHaveLength(10);
  });

  it("is what a page shows while it loads", () => {
    render(<RouteSuspenseFallback />);

    expect(screen.getByRole("progressbar", { name: "Loading" })).toBeTruthy();
  });
});

describe("wheelFrame", () => {
  it("shows nine ovals and the gap from its first frame", () => {
    for (const at of [0, 800]) {
      const frame = wheelFrame(at);
      expect(frame.filter((s) => s.opacity === 1)).toHaveLength(9);
      expect(frame.filter((s) => s.opacity === 0)).toHaveLength(1);
    }
  });

  it("moves each oval one slot clockwise per step", () => {
    const before = wheelFrame(920);
    const after = wheelFrame(920 + 460);
    expect(after[0].cx).toBeCloseTo(before[1].cx);
    expect(after[0].cy).toBeCloseTo(before[1].cy);
  });

  it("eases each step past its slot a little before it settles", () => {
    expect(wheelEase(0)).toBeCloseTo(0);
    expect(wheelEase(1)).toBeCloseTo(1);
    expect(Math.max(...[0.5, 0.6, 0.7, 0.8].map(wheelEase))).toBeGreaterThan(1);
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
