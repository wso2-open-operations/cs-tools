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

import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import type { ReactElement } from "react";
import { describe, expect, it, vi } from "vitest";
import type { Item } from "@api/types";
import { tiersOf } from "@/testing/fixtures";
import { setViewportWidth } from "@/testing/viewport";
import { AttentionSet } from "./AttentionSet";

const standing = (bucket: "violated" | "atRisk" | "onTrack") => ({ bucket, sla: {} });

/** Builds a minimal item whose two clocks are in the given buckets. */
const item = (n: number, acknowledgement: "violated" | "atRisk" | "onTrack", resolution: "violated" | "atRisk" | "onTrack") =>
  ({ id: String(n), issueNumber: n, acknowledgement: standing(acknowledgement), resolution: standing(resolution) }) as unknown as Item;

const items = [
  ...Array.from({ length: 12 }, (_, i) => item(i + 1, "violated", "onTrack")),
  ...Array.from({ length: 12 }, (_, i) => item(i + 101, "onTrack", "atRisk")),
];

const tiers = tiersOf(["P0", "P1"]);

const useItems = vi.fn<
  (filters: unknown) => { data: { items: Item[]; total: number } | undefined; isError?: boolean; error?: unknown; refetch?: () => void }
>(() => ({ data: { items, total: items.length } }));
vi.mock("@api/hooks", () => ({ useItems: (filters: unknown) => useItems(filters) }));
vi.mock("@components/IssueTimelineRow", () => ({
  IssueTimelineRow: ({ item, ackOnly }: { item: { issueNumber: number }; ackOnly?: boolean }) => (
    <div data-testid="row" data-ack-only={String(ackOnly)}>
      #{item.issueNumber}
    </div>
  ),
}));

const renderSet = (ui: ReactElement) => render(<MemoryRouter>{ui}</MemoryRouter>);

describe("AttentionSet", () => {
  it("shows the error message and a Retry button, not skeletons, when the first request fails", () => {
    const refetch = vi.fn();
    useItems.mockReturnValueOnce({ data: undefined, isError: true, error: new Error("boom"), refetch });
    renderSet(<AttentionSet tiers={tiers} />);
    expect(screen.queryAllByTestId("attention-skeleton")).toHaveLength(0);
    expect(screen.getByText(/boom|Failed to load issues/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(refetch).toHaveBeenCalledTimes(1);
  });

  it("requests the attention bucket sorted by slaPercentage, scoped to the filters", () => {
    renderSet(<AttentionSet tiers={tiers} products={["Alpha"]} priorities={["P1"]} />);
    expect(useItems).toHaveBeenCalledWith({
      bucket: "attention",
      sort: "slaPercentage",
      limit: 100,
      products: ["Alpha"],
      priorities: ["P1"],
    });
  });

  it("shows at most 10 rows even when more items qualify", () => {
    renderSet(<AttentionSet tiers={tiers} />);
    expect(screen.getAllByTestId("row")).toHaveLength(10);
  });

  it("offers only the Violated and At risk chips", () => {
    renderSet(<AttentionSet tiers={tiers} />);
    expect(screen.getAllByRole("button").map((b) => b.textContent)).toEqual(["Violated", "At risk"]);
    expect(screen.queryByText(/CS/)).toBeNull();
  });

  it("still fills up to 10 rows after the Violated chip is toggled off, keeping items at risk on either clock", () => {
    renderSet(<AttentionSet tiers={tiers} />);
    fireEvent.click(screen.getByRole("button", { name: /Violated/ }));
    const rows = screen.getAllByTestId("row");
    expect(rows).toHaveLength(10);
    expect(rows[0]).toHaveTextContent("#101");
  });

  it('is titled "Needs attention"', () => {
    renderSet(<AttentionSet tiers={tiers} />);
    expect(screen.getByRole("heading", { name: /^Needs attention/ })).toBeTruthy();
    expect(screen.queryByText(/Attention set/)).toBeNull();
  });

  it("lists the columns Issue, Resolution, Acknowledgement, Priority, Product, Status, Age", () => {
    renderSet(<AttentionSet tiers={tiers} />);
    const headers = ["Issue", "Resolution", "Acknowledgement", "Priority", "Product", "Status", "Age"].map((label) => screen.getByText(label));
    for (let i = 1; i < headers.length; i++) {
      expect(headers[i - 1].compareDocumentPosition(headers[i]) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    }
  });

  it("shows three skeleton rows and no count or all-clear while the query has no data yet", () => {
    useItems.mockReturnValueOnce({ data: undefined });
    renderSet(<AttentionSet tiers={tiers} />);
    expect(screen.getAllByTestId("attention-skeleton")).toHaveLength(3);
    expect(screen.queryByText(/issues?$/)).toBeNull();
    expect(screen.queryByText("No issues need attention")).toBeNull();
    expect(screen.queryByText(/None of the top/)).toBeNull();
    expect(screen.queryAllByTestId("row")).toHaveLength(0);
  });

  it("shows the server total in the heading and a View all link carrying the filters", () => {
    renderSet(<AttentionSet tiers={tiers} products={["Alpha"]} priorities={["P1"]} />);
    expect(screen.getByText("· 24 issues")).toBeTruthy();
    expect(screen.getByRole("link", { name: "View all 24" }).getAttribute("href")).toBe("/issues?bucket=attention&products=Alpha&priorities=P1");
  });

  it("keeps the server total in the heading and says which rows are showing when a chip is off", () => {
    renderSet(<AttentionSet tiers={tiers} />);
    expect(screen.queryByText(/^showing /)).toBeNull();
    // Items 1-12 violate acknowledgement, items 101-112 are at risk on resolution.
    fireEvent.click(screen.getByRole("button", { name: /Violated/ }));
    expect(screen.getByText("· 24 issues")).toBeTruthy();
    expect(screen.getByText("showing 12 at risk")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: /Violated/ }));
    fireEvent.click(screen.getByRole("button", { name: /At risk/ }));
    expect(screen.getByText("· 24 issues")).toBeTruthy();
    expect(screen.getByText("showing 12 violated")).toBeTruthy();
  });

  it("shows the server total in the heading and on the link even when it is larger than the fetched rows", () => {
    useItems.mockReturnValue({ data: { items, total: 250 } });
    renderSet(<AttentionSet tiers={tiers} />);
    expect(screen.getByText("· 250 issues")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: /Violated/ }));
    expect(screen.getByText("· 250 issues")).toBeTruthy();
    expect(screen.getByText("showing 12 at risk")).toBeTruthy();
    expect(screen.getByRole("link", { name: "View all 250" }).getAttribute("href")).toBe("/issues?bucket=attention");
    useItems.mockReturnValue({ data: { items, total: items.length } });
  });

  it("marks each chip as pressed while it is on", () => {
    renderSet(<AttentionSet tiers={tiers} />);
    const violated = screen.getByRole("button", { name: /Violated/ });
    expect(violated.getAttribute("aria-pressed")).toBe("true");
    fireEvent.click(violated);
    expect(violated.getAttribute("aria-pressed")).toBe("false");
    expect(screen.getByRole("button", { name: /At risk/ }).getAttribute("aria-pressed")).toBe("true");
  });

  it("is a table with column headers from lg, and a list with no header row below md", () => {
    renderSet(<AttentionSet tiers={tiers} />);
    expect(screen.getByRole("table", { name: "Needs attention issues" })).toBeTruthy();
    expect(screen.getAllByRole("columnheader")).toHaveLength(7);
    cleanup();
    setViewportWidth(390);
    renderSet(<AttentionSet tiers={tiers} />);
    expect(screen.getByRole("list", { name: "Needs attention issues" })).toBeTruthy();
    expect(screen.queryByRole("table")).toBeNull();
    expect(screen.queryByText("Resolution")).toBeNull();
  });

  it("uses the singular for a count of one", () => {
    useItems.mockReturnValueOnce({ data: { items: [item(1, "violated", "onTrack")], total: 1 } });
    renderSet(<AttentionSet tiers={tiers} />);
    expect(screen.getByText("· 1 issue")).toBeTruthy();
  });

  it("still links View all to the attention scope after a chip is toggled, since an either-clock chip has no per-clock filter form", () => {
    renderSet(<AttentionSet tiers={tiers} />);
    fireEvent.click(screen.getByRole("button", { name: /Violated/ }));
    expect(screen.getByRole("link", { name: "View all 24" }).getAttribute("href")).toBe("/issues?bucket=attention");
  });

  it("tells a row whether its tier has no resolution SLA, by the tier list and not by name", () => {
    const ackOnlyItem = { ...item(7, "atRisk", "onTrack"), priority: "P0", resolution: standing("none" as never) } as unknown as Item;
    useItems.mockReturnValueOnce({ data: { items: [ackOnlyItem, { ...ackOnlyItem, id: "8", priority: "P1" } as Item], total: 2 } });
    renderSet(<AttentionSet tiers={tiers} />);
    expect(screen.getAllByTestId("row").map((r) => r.getAttribute("data-ack-only"))).toEqual(["true", "false"]);
  });

  it("says none are among the fetched top rows, rather than all clear, when chips hide everything but the total is larger", () => {
    useItems.mockReturnValueOnce({ data: { items: [item(1, "onTrack", "onTrack")], total: 250 } });
    renderSet(<AttentionSet tiers={tiers} />);
    expect(screen.getByText("None of the top 1 match these chips")).toBeTruthy();
    expect(screen.getByRole("link", { name: "View all 250 on the issues page" })).toBeTruthy();
    expect(screen.queryByText("No issues need attention")).toBeNull();
  });

  it("claims all clear only when the fetched rows are the whole set", () => {
    useItems.mockReturnValueOnce({ data: { items: [], total: 0 } });
    renderSet(<AttentionSet tiers={tiers} />);
    expect(screen.getByText("No issues need attention")).toBeTruthy();
  });

  it("says none of the issues match, not all clear, when the chips filter out every row and total equals fetched", () => {
    const onlyViolated = Array.from({ length: 24 }, (_, i) => item(i + 1, "violated", "onTrack"));
    useItems.mockReturnValue({ data: { items: onlyViolated, total: 24 } });
    try {
      renderSet(<AttentionSet tiers={tiers} />);
      fireEvent.click(screen.getByRole("button", { name: /Violated/ }));
      fireEvent.click(screen.getByRole("button", { name: /At risk/ }));
      expect(screen.getByText("· 24 issues")).toBeTruthy();
      expect(screen.getByText("None of the 24 issues match these chips")).toBeTruthy();
      expect(screen.queryByText("No issues need attention")).toBeNull();
    } finally {
      useItems.mockImplementation(() => ({ data: { items, total: items.length } }));
    }
  });

  it("shows all clear only when the total is zero", () => {
    useItems.mockReturnValueOnce({ data: { items: [], total: 0 } });
    renderSet(<AttentionSet tiers={tiers} />);
    expect(screen.getByText("No issues need attention")).toBeTruthy();
  });

  it("shows a stale-data alert above the old rows when a refetch fails but data is present", () => {
    useItems.mockReturnValueOnce({ data: { items, total: items.length }, isError: true, error: new Error("boom") });
    renderSet(<AttentionSet tiers={tiers} />);
    expect(screen.getByRole("alert")).toHaveTextContent(/boom|Failed to refresh/);
    expect(screen.getAllByTestId("row")).toHaveLength(10);
  });
});
