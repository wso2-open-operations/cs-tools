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
import { setViewportWidth } from "@/testing/viewport";
import { HeroCard } from "./HeroCard";

describe("HeroCard", () => {
  it("renders the count, label, and an 'at target' badge when n is zero", () => {
    render(<HeroCard label="Violated" n={0} delta={0} spark={[1, 2, 3]} accent="var(--sla-violated)" />);
    expect(screen.getByText("Violated")).toBeInTheDocument();
    expect(screen.getByText("0")).toBeInTheDocument();
    expect(screen.getByText("✓ at target")).toBeInTheDocument();
  });

  it("is a flex column whose number block takes the free space above it, so numbers align across tiles", () => {
    render(<HeroCard label="Violated" n={3} delta={1} spark={[1, 2, 3]} accent="var(--sla-violated)" />);
    const tile = screen.getByText("Violated").parentElement!;
    expect(declaredStyle(tile)).toContain("flex-direction:column");
    expect(declaredStyle(screen.getByText("3").parentElement!.parentElement!)).toContain("margin-top:auto");
  });

  it("does not render the 'at target' badge when n is non-zero", () => {
    render(<HeroCard label="Violated" n={3} delta={1} spark={[1, 2, 3]} accent="var(--sla-violated)" />);
    expect(screen.getByText("3")).toBeInTheDocument();
    expect(screen.queryByText("at target")).not.toBeInTheDocument();
  });

  it("shows an up-arrow delta with a plus sign when the count increased", () => {
    render(<HeroCard label="Violated" n={3} delta={2} spark={[1, 2, 3]} accent="var(--sla-violated)" />);
    expect(screen.getByText("▲ +2")).toBeInTheDocument();
  });

  it("shows a down-arrow delta without a plus sign when the count decreased", () => {
    render(<HeroCard label="Violated" n={3} delta={-2} spark={[1, 2, 3]} accent="var(--sla-violated)" />);
    expect(screen.getByText("▼ -2")).toBeInTheDocument();
  });

  it("shows a flat delta when unchanged", () => {
    render(<HeroCard label="Violated" n={3} delta={0} spark={[1, 2, 3]} accent="var(--sla-violated)" />);
    expect(screen.getByText("• 0")).toBeInTheDocument();
  });

  it("is a button as a whole tile, and invokes onClick from any part of it", () => {
    const onClick = vi.fn();
    render(<HeroCard label="Violated" n={3} delta={0} spark={[1, 2, 3]} accent="var(--sla-violated)" onClick={onClick} />);
    const tile = screen.getByRole("button");
    expect(tile).toContainElement(screen.getByText("3"));
    expect(tile).toContainElement(screen.getByText("Violated"));
    fireEvent.click(screen.getByText("vs. yesterday"));
    fireEvent.click(screen.getByText("3"));
    expect(onClick).toHaveBeenCalledTimes(2);
  });

  it("is one focusable tile: the number sits inside the button, which takes the global focus ring", () => {
    render(<HeroCard label="Violated" n={3} delta={0} spark={[1]} accent="var(--sla-violated)" onClick={vi.fn()} />);
    expect(screen.getByText("3").closest("button")).toBe(screen.getByRole("button"));
    expect(declaredStyle(screen.getByRole("button"))).not.toContain("outline");
  });

  it("below sm is a compact column with the label and number only: no sparkline, delta or at-target note", () => {
    setViewportWidth(390);
    const { container } = render(<HeroCard label="Violated" n={0} delta={2} spark={[1, 2]} accent="var(--sla-violated)" onClick={vi.fn()} />);
    expect(screen.getByText("Violated")).toBeInTheDocument();
    expect(screen.getByText("0")).toBeInTheDocument();
    expect(container.querySelector("svg")).toBeNull();
    expect(screen.queryByText("vs. yesterday")).toBeNull();
    expect(screen.queryByText(/at target/)).toBeNull();
  });

  it("renders as plain content (not a button) when onClick is omitted", () => {
    render(<HeroCard label="Violated" n={3} delta={0} spark={[1, 2, 3]} accent="var(--sla-violated)" />);
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
  });

  it("uses drillTitle as the tile's tooltip when given", () => {
    render(
      <HeroCard label="Violated" drillTitle="View violated resolution issues" n={3} delta={0} spark={[1]} accent="var(--sla-violated)" onClick={vi.fn()} />,
    );
    expect(screen.getByTitle("View violated resolution issues")).toBe(screen.getByRole("button"));
  });

  it("colours an up delta red by default and neutrally when neutralDelta is set", () => {
    const { rerender } = render(<HeroCard label="Violated" n={3} delta={2} spark={[1]} accent="var(--sla-violated)" />);
    expect(declaredStyle(screen.getByText("▲ +2"))).toContain("var(--sla-violated)");
    rerender(<HeroCard label="On Product Team side" n={3} delta={2} spark={[1]} accent="var(--sla-primary)" neutralDelta />);
    const neutral = declaredStyle(screen.getByText("▲ +2"));
    expect(neutral).toContain("var(--sla-fg2)");
    expect(neutral).not.toContain("var(--sla-violated)");
  });
});
