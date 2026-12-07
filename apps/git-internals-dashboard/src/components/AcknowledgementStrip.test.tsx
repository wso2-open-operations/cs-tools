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

import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { declaredStyle } from "@/testing/declaredStyle";
import { AcknowledgementStrip } from "./AcknowledgementStrip";

describe("AcknowledgementStrip", () => {
  it("shows 'Awaiting acknowledgement:' with overdue and due soon as two separate buttons that drill", () => {
    const onDrill = vi.fn();
    render(<AcknowledgementStrip overdue={4} dueSoon={2} onTrack={0} paused={0} onDrill={onDrill} />);
    expect(screen.getByText("Awaiting acknowledgement:")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "4 overdue" }));
    expect(onDrill).toHaveBeenLastCalledWith("violated");
    fireEvent.click(screen.getByRole("button", { name: "2 due soon" }));
    expect(onDrill).toHaveBeenLastCalledWith("atRisk");
  });

  it("keeps the counts together in one wrapping container, with the strip's own gaps set", () => {
    render(<AcknowledgementStrip overdue={4} dueSoon={2} onTrack={0} paused={0} onDrill={vi.fn()} />);
    const group = screen.getByRole("button", { name: "4 overdue" }).parentElement!;
    expect(group).toContainElement(screen.getByRole("button", { name: "2 due soon" }));
    expect(declaredStyle(group)).toContain("flex-wrap:wrap");
    expect(declaredStyle(group)).not.toContain("white-space:nowrap");
    expect(declaredStyle(group)).toContain("row-gap:2px");
    const strip = declaredStyle(screen.getByRole("region", { name: "Acknowledgement" }));
    expect(strip).toContain("column-gap:14px");
    expect(strip).toContain("row-gap:2px");
  });

  it("uses the violated tint when something is overdue", () => {
    render(<AcknowledgementStrip overdue={1} dueSoon={3} onTrack={0} paused={0} onDrill={vi.fn()} />);
    expect(declaredStyle(screen.getByRole("region", { name: "Acknowledgement" }))).toContain("var(--sla-violated-tint)");
  });

  it("uses the at-risk tint when nothing is overdue, and shows the zero as plain muted text, not a button", () => {
    render(<AcknowledgementStrip overdue={0} dueSoon={3} onTrack={0} paused={0} onDrill={vi.fn()} />);
    expect(declaredStyle(screen.getByRole("region", { name: "Acknowledgement" }))).toContain("var(--sla-at-risk-tint)");
    expect(screen.getByText("0 overdue").tagName).toBe("SPAN");
    expect(screen.queryByRole("button", { name: "0 overdue" })).toBeNull();
    expect(screen.getByRole("button", { name: "3 due soon" })).toBeInTheDocument();
  });

  it("shows a zero due soon as plain text beside an overdue button", () => {
    render(<AcknowledgementStrip overdue={4} dueSoon={0} onTrack={0} paused={0} onDrill={vi.fn()} />);
    expect(screen.getByRole("button", { name: "4 overdue" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "0 due soon" })).toBeNull();
    expect(screen.getByText("0 due soon")).toBeInTheDocument();
  });

  it("shows the on-track count and drills with onTrack", () => {
    const onDrill = vi.fn();
    render(<AcknowledgementStrip overdue={1} dueSoon={0} onTrack={7} paused={0} onDrill={onDrill} />);
    fireEvent.click(screen.getByRole("button", { name: "7 on track" }));
    expect(onDrill).toHaveBeenLastCalledWith("onTrack");
  });

  it("hides paused at 0 and shows it, drilling with paused, when above 0", () => {
    const onDrill = vi.fn();
    const { rerender } = render(<AcknowledgementStrip overdue={1} dueSoon={0} onTrack={2} paused={0} onDrill={onDrill} />);
    expect(screen.queryByText(/paused/)).toBeNull();
    rerender(<AcknowledgementStrip overdue={1} dueSoon={0} onTrack={2} paused={3} onDrill={onDrill} />);
    fireEvent.click(screen.getByRole("button", { name: "3 paused" }));
    expect(onDrill).toHaveBeenLastCalledWith("paused");
  });

  it("uses the neutral border and no tint when only on-track is non-zero", () => {
    render(<AcknowledgementStrip overdue={0} dueSoon={0} onTrack={5} paused={0} onDrill={vi.fn()} />);
    const strip = declaredStyle(screen.getByRole("region", { name: "Acknowledgement" }));
    expect(strip).toContain("var(--sla-border)");
    expect(strip).not.toContain("-tint");
    expect(screen.getByText("0 overdue")).toBeInTheDocument();
  });

  it("shows the quiet sentence only when all four are zero", () => {
    const { rerender } = render(<AcknowledgementStrip overdue={0} dueSoon={0} onTrack={0} paused={0} onDrill={vi.fn()} />);
    expect(screen.getByText("No open issues awaiting acknowledgement")).toBeInTheDocument();
    expect(screen.queryByRole("button")).toBeNull();
    expect(screen.queryByText("Awaiting acknowledgement:")).toBeNull();
    rerender(<AcknowledgementStrip overdue={0} dueSoon={0} onTrack={0} paused={1} onDrill={vi.fn()} />);
    expect(screen.queryByText("No open issues awaiting acknowledgement")).toBeNull();
    expect(screen.getByText("Awaiting acknowledgement:")).toBeInTheDocument();
  });

  it("titles each count 'Open N issues', singular for one", () => {
    render(<AcknowledgementStrip overdue={1} dueSoon={3} onTrack={0} paused={0} onDrill={vi.fn()} />);
    expect(screen.getByRole("button", { name: "1 overdue" })).toHaveAttribute("title", "Open 1 issue");
    expect(screen.getByRole("button", { name: "3 due soon" })).toHaveAttribute("title", "Open 3 issues");
  });
});
