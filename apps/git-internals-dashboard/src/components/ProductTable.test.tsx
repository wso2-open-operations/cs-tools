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

import { fireEvent, render, screen, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import type { ByProductRow, SlaCounts } from "@api/types";
import { FIVE_TIERS, makeOverview } from "@/testing/fixtures";
import { setViewportWidth } from "@/testing/viewport";
import { ProductTable } from "./ProductTable";

const [ALPHA, GAMMA] = makeOverview(FIVE_TIERS).byProduct;

const counts = (c: Partial<SlaCounts>): SlaCounts => ({ violated: 0, atRisk: 0, onTrack: 0, paused: 0, finished: 0, none: 0, ...c });
const product = (name: string, resolution: Partial<SlaCounts>, acknowledgement: Partial<SlaCounts> = {}): ByProductRow => ({
  productName: name,
  owner: "org",
  repository: name.toLowerCase(),
  open: 9,
  sla: { resolution: counts(resolution), acknowledgement: counts(acknowledgement) },
  worst: false,
});

function renderTable(products: ByProductRow[] = [ALPHA, GAMMA], overrides: Partial<Parameters<typeof ProductTable>[0]> = {}) {
  const props = { products, onFocus: vi.fn(), onDrill: vi.fn(), ...overrides };
  render(<ProductTable {...props} />);
  return props;
}

/** The product names in row order. */
const order = () => screen.getAllByRole("button", { name: /^Filter dashboard to / }).map((b) => b.getAttribute("aria-label")?.replace("Filter dashboard to ", ""));

describe("ProductTable", () => {
  it("has the columns Product, Violated, At risk, On track and Open", () => {
    renderTable();
    for (const label of ["Product", "Violated", "At risk", "On track", "Open"]) expect(screen.getByText(label)).toBeTruthy();
  });

  it("shows each product's name with its repository in small text, an unmapped one by owner/repository, and its resolution counts", () => {
    renderTable();
    expect(screen.getByText("org/alpha")).toBeTruthy();
    expect(screen.getAllByText("org/gamma")).toHaveLength(2);
    expect(screen.getByRole("button", { name: "Alpha violated: 6 issues" }).textContent).toBe("6");
    expect(screen.getByRole("button", { name: "Alpha at risk: 2 issues" }).textContent).toBe("2");
    expect(screen.getByRole("button", { name: "Alpha on track: 4 issues" }).textContent).toBe("4");
    expect(screen.getByRole("button", { name: "Alpha open: 12 issues" }).textContent).toBe("12");
    expect(screen.queryByText(/CS/)).toBeNull();
    expect(screen.queryByText("Worst")).toBeNull();
  });

  it("sorts worst first: resolution violated, then at risk, both descending, then name", () => {
    const rows = [
      product("Delta", { violated: 1, atRisk: 9 }),
      product("Beta", { violated: 3, atRisk: 0 }),
      product("Zulu", { violated: 3, atRisk: 2 }),
      product("Alpha", { violated: 1, atRisk: 9 }),
      product("Calm", { onTrack: 5 }),
    ];
    renderTable(rows);
    expect(order()).toEqual(["Zulu", "Beta", "Alpha", "Delta", "Calm"]);
  });

  it("sorts the same whatever order the API returns", () => {
    renderTable([GAMMA, ALPHA]);
    expect(order()).toEqual(["Alpha", "org/gamma"]);
  });

  it("drills a count with the product's filter value, its resolution bucket and clock", () => {
    const { onDrill } = renderTable();
    fireEvent.click(screen.getByRole("button", { name: "Alpha at risk: 2 issues" }));
    expect(onDrill).toHaveBeenLastCalledWith("Alpha", { bucket: "atRisk", clock: "resolution" });
    fireEvent.click(screen.getByRole("button", { name: "org/gamma on track: 4 issues" }));
    expect(onDrill).toHaveBeenLastCalledWith("Unmapped:org/gamma", { bucket: "onTrack", clock: "resolution" });
  });

  it("drills the Open count with no bucket", () => {
    const { onDrill } = renderTable();
    fireEvent.click(screen.getByRole("button", { name: "Alpha open: 12 issues" }));
    expect(onDrill).toHaveBeenLastCalledWith("Alpha");
  });

  it("shows an 'N ack overdue' marker only for a product whose acknowledgement violated count is above zero, and it drills to acknowledgement violated", () => {
    const { onDrill } = renderTable();
    // Alpha: acknowledgement violated 3; gamma: none.
    const marker = screen.getByRole("button", { name: "Alpha ack overdue: 3 issues" });
    expect(marker.textContent).toBe("3 ack overdue");
    expect(screen.queryByRole("button", { name: /^org\/gamma ack overdue/ })).toBeNull();
    expect(screen.getAllByText(/ack overdue$/)).toHaveLength(1);
    fireEvent.click(marker);
    expect(onDrill).toHaveBeenLastCalledWith("Alpha", { bucket: "violated", clock: "acknowledgement" });
  });

  it("toggles the header Product filter from the product name, without drilling", () => {
    const { onFocus, onDrill } = renderTable();
    fireEvent.click(screen.getByRole("button", { name: "Filter dashboard to Alpha" }));
    expect(onFocus).toHaveBeenCalledWith("Alpha");
    fireEvent.click(screen.getByRole("button", { name: "Filter dashboard to org/gamma" }));
    expect(onFocus).toHaveBeenLastCalledWith("Unmapped:org/gamma");
    expect(onDrill).not.toHaveBeenCalled();
  });

  it("marks the focused product as pressed and the others not", () => {
    renderTable([ALPHA, GAMMA], { activeProduct: "Alpha" });
    expect(screen.getByRole("button", { name: "Filter dashboard to Alpha" }).getAttribute("aria-pressed")).toBe("true");
    expect(screen.getByRole("button", { name: "Filter dashboard to org/gamma" }).getAttribute("aria-pressed")).toBe("false");
  });

  it("keeps a row's counts within that row", () => {
    renderTable();
    const row = screen.getByRole("button", { name: "Filter dashboard to org/gamma" }).parentElement as HTMLElement;
    expect(within(row).getByRole("button", { name: "org/gamma open: 4 issues" }).textContent).toBe("4");
  });

  it("is a card with an in-card h2 and a line saying what a name and a number do", () => {
    renderTable();
    expect(screen.getByRole("heading", { level: 2, name: "Product breakdown" })).toBeTruthy();
    expect(screen.getByText("Click a name to filter, a number to list issues.")).toBeTruthy();
  });

  it("titles a count 'Open N issues' (singular for one) and a name 'Filter dashboard to <name>' or 'Clear filter' when active", () => {
    renderTable([product("One", { violated: 1 }), ALPHA], { activeProduct: "Alpha" });
    expect(screen.getByRole("button", { name: "One violated: 1 issue" }).getAttribute("title")).toBe("Open 1 issue");
    expect(screen.getByRole("button", { name: "One at risk: 0 issues" }).getAttribute("title")).toBe("Open 0 issues");
    expect(screen.getByRole("button", { name: "Alpha violated: 6 issues" }).getAttribute("title")).toBe("Open 6 issues");
    expect(screen.getByRole("button", { name: "Filter dashboard to One" }).getAttribute("title")).toBe("Filter dashboard to One");
    expect(screen.getByRole("button", { name: "Filter dashboard to Alpha" }).getAttribute("title")).toBe("Clear filter");
  });

  describe("below sm", () => {
    it("has no header row; each product has its name, four labelled counts and the ack chip", () => {
      setViewportWidth(390);
      renderTable([ALPHA]);
      expect(screen.queryByText("Product")).toBeNull();
      const name = screen.getByRole("button", { name: "Filter dashboard to Alpha" });
      const row = name.parentElement as HTMLElement;
      for (const label of ["Violated", "At risk", "On track", "Open"]) expect(within(row).getByText(label)).toBeTruthy();
      expect(within(row).getByRole("button", { name: "Alpha violated: 6 issues" }).previousElementSibling?.textContent).toBe("Violated");
      expect(within(row).getByRole("button", { name: "Alpha ack overdue: 3 issues" })).toBeTruthy();
    });

    it("still drills and filters", () => {
      setViewportWidth(390);
      const { onDrill, onFocus } = renderTable([ALPHA]);
      fireEvent.click(screen.getByRole("button", { name: "Alpha at risk: 2 issues" }));
      expect(onDrill).toHaveBeenLastCalledWith("Alpha", { bucket: "atRisk", clock: "resolution" });
      fireEvent.click(screen.getByRole("button", { name: "Filter dashboard to Alpha" }));
      expect(onFocus).toHaveBeenCalledWith("Alpha");
    });
  });
});
