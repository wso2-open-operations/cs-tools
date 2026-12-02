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

import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import type { ByPriorityRow } from "@api/types";
import { makeTierColorOf } from "@lib/palette";
import { declaredStyle } from "@/testing/declaredStyle";
import { setViewportWidth } from "@/testing/viewport";
import { FIVE_TIERS, RENAMED_TIERS, makeOverview, tiersOf } from "@/testing/fixtures";
import { PriorityStateMatrix } from "./PriorityStateMatrix";

const overview = makeOverview(FIVE_TIERS);
const tiers = tiersOf(FIVE_TIERS);

const STATE_LABELS = ["violated", "at risk", "on track", "paused", "resolved", "no sla"];

function renderMatrix(props: Partial<Parameters<typeof PriorityStateMatrix>[0]> = {}) {
  const onDrill = vi.fn();
  const onAckDrill = vi.fn();
  render(
    <PriorityStateMatrix tiers={tiers} rows={overview.byPriority} colorOf={makeTierColorOf(tiers)} onDrill={onDrill} onAckDrill={onAckDrill} {...props} />,
  );
  return { onDrill, onAckDrill };
}

/** The count shown in a named cell (a button, or plain text at zero). */
const cell = (name: string): HTMLElement => {
  const el = document.querySelector<HTMLElement>(`[data-cell="${name}"]`);
  if (!el) throw new Error(`no cell ${name}`);
  return el;
};
const count = (name: string) => Number(cell(name).textContent);

/** The drill button of a named cell: its accessible name is "<cell>: N issue(s)". */
const drill = (name: string) => screen.getByRole("button", { name: (accessible) => accessible.startsWith(`${name}: `) });

describe("PriorityStateMatrix", () => {
  it("always shows the resolution clock, with the columns Violated, At risk, On track, Paused, Resolved, No SLA and Total", () => {
    renderMatrix();
    for (const label of ["Violated", "At risk", "On track", "Paused", "Resolved", "No SLA", "Total"]) {
      expect(screen.getByText(label)).toBeTruthy();
    }
    expect(screen.queryByText("Acknowledged")).toBeNull();
    expect(screen.queryByText("Clock running")).toBeNull();
    // P4: resolution violated = 20 + 4 (acknowledgement would be 5)
    expect(count("P4 violated")).toBe(24);
  });

  it("has one row per tier in the API's order, then No priority", () => {
    renderMatrix();
    const labels = [...FIVE_TIERS, "No priority"];
    const order = screen.getAllByTitle(/^(P\d|No priority)$/).map((el) => el.getAttribute("title"));
    expect(order).toEqual(labels);
  });

  it("shows each tier's resolution budget beside its label, and none for a tier without a resolution SLA or for no priority", () => {
    renderMatrix();
    // P1: 2 * 24h
    expect(document.querySelector('[data-row="P1"]')?.textContent).toContain("48h");
    expect(document.querySelector('[data-row="P4"]')?.textContent).toContain("120h");
    expect(document.querySelector('[data-row="P0"]')?.textContent).not.toMatch(/\d+h/);
    expect(document.querySelector('[data-row="none"]')?.textContent).not.toMatch(/\d+h/);
  });

  it.each([
    ["five tiers", FIVE_TIERS],
    ["renamed tiers", RENAMED_TIERS],
  ])("adds every row's state cells up to its Total (%s)", (_, names) => {
    const o = makeOverview(names);
    const t = tiersOf(names);
    renderMatrix({ tiers: t, rows: o.byPriority, colorOf: makeTierColorOf(t) });
    // The first tier has no resolution SLA and so no state cells; every other row, No priority included, has them.
    const labels = [...names.slice(1), "No priority"];
    expect(labels.length).toBeGreaterThan(1);
    for (const label of labels) {
      const sum = STATE_LABELS.reduce((total, state) => total + count(`${label} ${state}`), 0);
      expect(sum).toBe(count(`${label} open`));
    }
    // The All row adds up too: its Total is every row's open, its cells every row's counts.
    expect(STATE_LABELS.reduce((total, state) => total + count(`All ${state}`), 0)).toBe(count("All open"));
  });

  it("shows a tier with no resolution SLA as one 'No resolution SLA' cell, its Total, and ack buttons for its overdue and due-soon counts", () => {
    const { onAckDrill } = renderMatrix();
    const row = document.querySelector('[data-row="P0"]') as HTMLElement;
    expect(row.textContent).toContain("No resolution SLA");
    for (const state of STATE_LABELS) expect(document.querySelector(`[data-cell="P0 ${state}"]`)).toBeNull();
    expect(count("P0 open")).toBe(27);

    // P0's acknowledgement: violated 1, at risk 1.
    fireEvent.click(drill("P0 ack overdue"));
    expect(onAckDrill).toHaveBeenLastCalledWith("violated", "P0");
    fireEvent.click(drill("P0 ack due soon"));
    expect(onAckDrill).toHaveBeenLastCalledWith("atRisk", "P0");
    expect(drill("P0 ack overdue").textContent).toBe("1 ack overdue");
  });

  it("shows no ack button for a tier with no resolution SLA whose acknowledgement counts are zero, and finds the tier by its null option, not its name", () => {
    const names = RENAMED_TIERS;
    const t = tiersOf(names);
    const rows = makeOverview(names).byPriority.map((r): ByPriorityRow =>
      r.priority === "T1" ? { ...r, sla: { ...r.sla, acknowledgement: { ...r.sla.acknowledgement, violated: 0, atRisk: 0 } } } : r,
    );
    renderMatrix({ tiers: t, rows, colorOf: makeTierColorOf(t) });
    const row = document.querySelector('[data-row="T1"]') as HTMLElement;
    expect(row.textContent).toContain("No resolution SLA");
    expect(row.querySelector("button")?.getAttribute("aria-label")).toMatch(/^T1 open: \d+ issues?$/);
    // T2 has a resolution SLA.
    expect(document.querySelector('[data-row="T2"]')?.textContent).not.toContain("No resolution SLA");
  });

  it("clicking a tier's cell drills with the cell's bucket and the tier", () => {
    const { onDrill } = renderMatrix();
    fireEvent.click(drill("P2 at risk"));
    expect(onDrill).toHaveBeenCalledWith("atRisk", "P2");
  });

  it("clicking the No priority row drills with the none priority filter value", () => {
    const { onDrill } = renderMatrix();
    fireEvent.click(drill("No priority open"));
    expect(onDrill).toHaveBeenCalledWith(undefined, "none");
  });

  it("clicking the All row's cell, or All open, drills with no priority", () => {
    const { onDrill } = renderMatrix();
    fireEvent.click(drill("All paused"));
    expect(onDrill).toHaveBeenLastCalledWith("paused");
    fireEvent.click(drill("All open"));
    expect(onDrill).toHaveBeenLastCalledWith();
  });

  it("shows a zero as plain muted text, not a button, and drills nothing from it", () => {
    const { onDrill } = renderMatrix();
    // P4 has no resolved resolution items.
    const zero = cell("P4 resolved");
    expect(zero.textContent).toBe("0");
    expect(zero.tagName).toBe("SPAN");
    expect(screen.queryByRole("button", { name: (n) => n.startsWith("P4 resolved") })).toBeNull();
    fireEvent.click(zero);
    expect(onDrill).not.toHaveBeenCalled();
    expect(declaredStyle(zero)).toContain("color:var(--sla-fg3)");
    expect(declaredStyle(zero)).not.toContain("color-mix");
  });

  it("shows zeros for a tier the API returned no counts for", () => {
    renderMatrix({ rows: [] });
    expect(cell("P4 violated").textContent).toBe("0");
    expect(count("P4 open")).toBe(0);
  });

  it("fills the violated, at risk and on track cells with --sla-fg text, and leaves the paused, resolved and no SLA cells unfilled and muted", () => {
    renderMatrix();
    const violated = declaredStyle(drill("P4 violated"));
    expect(violated).toMatch(/background:color-mix\(in srgb,\s*var\(--sla-violated\)\s*\d+%,\s*transparent\)/);
    expect(violated).toMatch(/(^|;)color:var\(--sla-fg\)(;|$)/);
    for (const state of ["paused", "no sla"]) {
      const muted = declaredStyle(drill(`P4 ${state}`));
      expect(muted).not.toContain("color-mix");
      expect(muted).toMatch(/(^|;)color:var\(--sla-fg2\)(;|$)/);
    }
  });

  it("emphasises the row of the header priority filter and dims the others, without changing any count", () => {
    renderMatrix({ activePriority: "P1" });
    expect(screen.getByTitle("P1").getAttribute("aria-current")).toBe("true");
    expect(screen.getByTitle("P2").getAttribute("aria-current")).toBeNull();
    expect(declaredStyle(document.querySelector('[data-row="P2"]')!)).toContain("opacity:0.45");
    expect(declaredStyle(document.querySelector('[data-row="P1"]')!)).toContain("opacity:1");
    expect(declaredStyle(document.querySelector('[data-row="none"]')!)).toContain("opacity:0.45");
    expect(count("P4 violated")).toBe(24);
    expect(count("All violated")).toBe(21 + 22 + 23 + 24);
  });

  it("emphasises the No priority row for the none filter value", () => {
    renderMatrix({ activePriority: "none" });
    expect(screen.getByTitle("No priority").getAttribute("aria-current")).toBe("true");
    expect(declaredStyle(document.querySelector('[data-row="P1"]')!)).toContain("opacity:0.45");
  });

  it("emphasises and dims nothing without a header priority filter", () => {
    renderMatrix();
    for (const el of document.querySelectorAll("[data-row]")) expect(declaredStyle(el)).toContain("opacity:1");
    expect(document.querySelector("[aria-current]")).toBeNull();
  });

  it("names a count with its number and titles it 'Open N issues', underlined on hover and focus", () => {
    renderMatrix();
    expect(drill("P4 violated").getAttribute("aria-label")).toBe("P4 violated: 24 issues");
    expect(drill("P4 violated").getAttribute("title")).toBe("Open 24 issues");
    expect(declaredStyle(drill("P4 violated"))).not.toContain("underline");
    expect(document.head.textContent).toMatch(/:hover[^{]*,[^{]*:focus-visible\{[^}]*text-decoration:underline/);
  });

  it("says a number lists issues, and footnotes the All row only when a tier has no resolution SLA", () => {
    renderMatrix();
    expect(screen.getByText("Click a number to list issues.")).toBeTruthy();
    expect(screen.getByText("Totals include tiers without a resolution SLA.")).toBeTruthy();
    cleanup();
    const withResolution = tiers.map((t) => ({ ...t, resolution: t.resolution ?? { ...tiers[1].resolution! } }));
    renderMatrix({ tiers: withResolution });
    expect(screen.queryByText("Totals include tiers without a resolution SLA.")).toBeNull();
  });

  it("never truncates the No priority label: it wraps instead of ending in an ellipsis", () => {
    renderMatrix();
    const label = screen.getByTitle("No priority");
    expect(label.textContent).toBe("No priority");
    expect(declaredStyle(label)).not.toContain("ellipsis");
    expect(declaredStyle(label)).not.toContain("max-width");
  });

  it("caps the matrix at 640px from lg", () => {
    renderMatrix();
    expect(document.head.textContent).toMatch(/min-width:1200px\)\{[^}]*max-width:640px/);
  });

  describe("below sm", () => {
    it("shows only the tier, Violated, At risk and Total, with a 'Show all states' toggle that reveals the rest", () => {
      setViewportWidth(390);
      renderMatrix();
      expect(screen.getByText("Violated")).toBeTruthy();
      expect(screen.getByText("At risk")).toBeTruthy();
      expect(screen.getByText("Total")).toBeTruthy();
      for (const label of ["On track", "Paused", "Resolved", "No SLA"]) expect(screen.queryByText(label)).toBeNull();
      expect(document.querySelector('[data-cell="P4 on track"]')).toBeNull();

      const toggle = screen.getByRole("button", { name: "Show all states" });
      expect(toggle.getAttribute("aria-pressed")).toBe("false");
      fireEvent.click(toggle);
      for (const label of ["On track", "Paused", "Resolved", "No SLA"]) expect(screen.getByText(label)).toBeTruthy();
      expect(count("P4 on track")).toBeGreaterThan(0);
      expect(screen.getByRole("button", { name: "Show fewer states" }).getAttribute("aria-pressed")).toBe("true");
    });

    it("still drills from the visible cells", () => {
      setViewportWidth(390);
      const { onDrill } = renderMatrix();
      fireEvent.click(drill("P2 violated"));
      expect(onDrill).toHaveBeenCalledWith("violated", "P2");
      fireEvent.click(drill("All open"));
      expect(onDrill).toHaveBeenLastCalledWith();
    });

    it("gives the note of a tier with no resolution SLA its own full-width line", () => {
      setViewportWidth(390);
      renderMatrix();
      const note = within(document.querySelector('[data-row="P0"]') as HTMLElement).getByText("No resolution SLA").parentElement as HTMLElement;
      expect(declaredStyle(note)).toMatch(/grid-column:1 ?\/ ?-1/);
      expect(note.textContent).toContain("1 ack overdue");
    });

    it("has no toggle from sm up", () => {
      setViewportWidth(600);
      renderMatrix();
      expect(screen.queryByRole("button", { name: /states$/ })).toBeNull();
      expect(screen.getByText("No SLA")).toBeTruthy();
    });
  });

  it("adds a row, counted in the totals, for a priority in the data that is not a known tier, keeping No priority last", () => {
    const known = overview.byPriority.find((r) => r.priority === "P4")!;
    const extra: ByPriorityRow = { ...known, priority: "Urgent" };
    renderMatrix({ rows: [...overview.byPriority, extra] });
    const keys = [...document.querySelectorAll("[data-row]")].map((e) => e.getAttribute("data-row"));
    expect(keys).toContain("Urgent");
    expect(keys.indexOf("Urgent")).toBeGreaterThan(keys.indexOf("P4"));
    expect(keys.at(-1)).not.toBe("Urgent");
    expect(keys.indexOf("Urgent")).toBe(keys.length - 2);
    expect(count("Urgent violated")).toBe(count("P4 violated"));
  });
});
