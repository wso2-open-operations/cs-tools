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

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { createMemoryRouter, RouterProvider } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { FIVE_TIERS, fetchMockFor, makeItems } from "@/testing/fixtures";
import { setViewportWidth } from "@/testing/viewport";
import IssuesPage from "./IssuesPage";

/** Renders IssuesPage under a fresh QueryClient and a memory router at /issues. */
function renderIssuesPage(initialEntries: string[] = ["/issues"]) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const router = createMemoryRouter([{ path: "/issues", element: <IssuesPage /> }], { initialEntries });
  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
  return router;
}

/** Lets the pending fetches and their React Query updates settle under fake timers. */
async function settle() {
  await act(async () => {
    await vi.runOnlyPendingTimersAsync();
  });
}

/** The URLs the fetch mock was called with for a route. */
const callsTo = (route: string) =>
  vi
    .mocked(fetch)
    .mock.calls.map(([input]) => new URL(String(input)))
    .filter((u) => u.pathname.endsWith(route));

describe("IssuesPage", () => {
  beforeEach(() => {
    vi.useFakeTimers();
    // @ts-expect-error -- partial config is fine for this test
    window.config = { GID_BACKEND_BASE_URL: "https://backend.example.test" };
    vi.stubGlobal("fetch", fetchMockFor(FIVE_TIERS));
  });

  afterEach(() => {
    vi.runOnlyPendingTimers();
    vi.useRealTimers();
    vi.unstubAllGlobals();
    // @ts-expect-error -- test-only cleanup of the global window.config
    delete window.config;
  });

  it.each([
    ["Created", "created"],
    ["Updated", "updated"],
  ])("clicking the sortable %s column header sets sort=%s", async (label, field) => {
    const router = renderIssuesPage();
    await settle();

    act(() => {
      fireEvent.click(screen.getByText(label));
    });

    expect(router.state.location.search).toContain(`sort=${field}`);
  });

  it("clicking the Acknowledgement header sorts by acknowledgementPercentage, descending first", async () => {
    const router = renderIssuesPage();
    await settle();

    act(() => {
      fireEvent.click(screen.getAllByText("Acknowledgement").at(-1)!);
    });
    await settle();

    expect(router.state.location.search).toBe("?sort=acknowledgementPercentage");
    expect(callsTo("/items").at(-1)!.searchParams.get("sort")).toBe("acknowledgementPercentage");
    expect(callsTo("/items").at(-1)!.searchParams.get("order")).toBe("desc");
  });

  it("clicking the Resolution header, already the default sort, toggles it to ascending", async () => {
    const router = renderIssuesPage();
    await settle();

    act(() => {
      fireEvent.click(screen.getByText("Resolution"));
    });

    await settle();

    expect(router.state.location.search).toBe("?order=asc");
    expect(callsTo("/items").at(-1)!.searchParams.get("sort")).toBe("resolutionPercentage");
    expect(callsTo("/items").at(-1)!.searchParams.get("order")).toBe("asc");
  });

  it("sorts by resolutionPercentage descending by default, without sort or order in the URL", async () => {
    const router = renderIssuesPage();
    await settle();

    const items = callsTo("/items")[0];
    expect(items.searchParams.get("sort")).toBe("resolutionPercentage");
    expect(items.searchParams.get("order")).toBe("desc");
    expect(router.state.location.search).toBe("");
  });

  it("offers sorting by Resolution, Acknowledgement, Created and Updated only, with Resolution as the active default", async () => {
    renderIssuesPage();
    await settle();

    const sortable = document.querySelectorAll("[aria-sort]");
    expect([...sortable].map((el) => el.textContent)).toEqual(["Resolution", "Acknowledgement", "Created", "Updated"]);
    expect(screen.getByText("Resolution").closest("[aria-sort]")?.getAttribute("aria-sort")).toBe("descending");
  });

  it("shows the column headers Issue, Resolution, Acknowledgement, Priority, Product, Status, Created, Updated, in that order, with no Opened by", async () => {
    renderIssuesPage();
    await settle();

    // Product, Status, Priority and Resolution are also filter labels (or part of one), so a header is among the matches.
    const labels = ["Issue", "Resolution", "Acknowledgement", "Priority", "Product", "Status", "Created", "Updated"];
    const headers = labels.map((label) => screen.getAllByText(label).at(-1)!);
    for (let i = 1; i < headers.length; i++) {
      expect(headers[i - 1].compareDocumentPosition(headers[i]) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    }
    expect(screen.queryByText("Opened by")).toBeNull();
  });

  it("renders each item's row: title, product, tier label, status, and the resolution clock in hours with the acknowledgement in its own column", async () => {
    renderIssuesPage();
    await settle();

    expect(screen.getByText("Fix the widget")).toBeTruthy();
    expect(screen.getByText("Untitled thing")).toBeTruthy();
    expect(screen.getAllByText("Alpha")).toHaveLength(2);
    expect(screen.getByText("org/gamma")).toBeTruthy();
    // The first item is at the last tier.
    expect(screen.getByText("P4")).toBeTruthy();
    expect(screen.getByText("Waiting on product team")).toBeTruthy();
    expect(screen.getByText("Waiting on CS")).toBeTruthy();
    expect(screen.getByText("5h left")).toBeTruthy();
    // Acknowledgement is its own column badge, with no marker under the resolution badge.
    expect(screen.queryByText(/^Ack( due| overdue|:)/)).toBeNull();
    expect(document.querySelectorAll('[data-clock="acknowledgement"]')).toHaveLength(makeItems(FIVE_TIERS).items.length);
    expect(screen.getByText("Overdue by 3h")).toBeTruthy();
    expect(screen.getByText("6m left")).toBeTruthy();
    expect(document.body.textContent).not.toMatch(/\d+%/);
  });

  it("shows 'No resolution SLA' for an item whose tier has no resolution SLA, taking the tier from the overview's options", async () => {
    renderIssuesPage();
    await settle();

    expect(screen.getAllByText("No resolution SLA")).toHaveLength(1);
    // The unprioritised item has no resolution SLA either, but no tier to say so.
    expect(screen.getAllByText("No SLA")).toHaveLength(1);
  });

  it("talks only to the overview and items routes", async () => {
    renderIssuesPage();
    await settle();

    const paths = new Set(vi.mocked(fetch).mock.calls.map(([input]) => new URL(String(input)).pathname));
    expect(paths).toEqual(new Set(["/product-dashboard/items", "/product-dashboard/overview"]));
  });

  it("renders exactly the five filter dropdowns, none of the app header's own selects", async () => {
    renderIssuesPage();
    await settle();

    // The table's rows-per-page select is a sixth combobox, but not a filter.
    const filters = screen.getAllByRole("combobox").filter((c) => c.id.startsWith("filter-"));
    expect(filters.map((c) => c.id)).toEqual([
      "filter-products",
      "filter-priorities",
      "filter-statuses",
      "filter-resolutionBuckets",
      "filter-acknowledgementBuckets",
    ]);
    for (const label of ["Product", "Priority", "Status", "Resolution SLA", "Acknowledgement SLA"]) {
      expect(screen.getByLabelText(label)).toBeTruthy();
    }
    expect(screen.queryByLabelText("ABT Team")).toBeNull();
  });

  it("lists every tier from the API's priority options, P4 included, plus No priority", async () => {
    renderIssuesPage();
    await settle();

    act(() => {
      fireEvent.mouseDown(screen.getByLabelText("Priority"));
    });
    expect(screen.getAllByRole("option").map((o) => o.textContent)).toEqual([...FIVE_TIERS, "No priority"]);
  });

  it("lists the products from the API's options, and filters an unmapped one as Unmapped:<owner>/<repository>", async () => {
    const router = renderIssuesPage();
    await settle();

    act(() => {
      fireEvent.mouseDown(screen.getByLabelText("Product"));
    });
    expect(screen.getAllByRole("option").map((o) => o.textContent)).toEqual(["Alpha", "org/gamma"]);
    act(() => {
      fireEvent.click(screen.getByRole("option", { name: "org/gamma" }));
    });
    expect(new URLSearchParams(router.state.location.search).getAll("products")).toEqual(["Unmapped:org/gamma"]);
  });

  it("ticking two Status options sets repeated statuses= URL params, from the API's statuses prettified", async () => {
    const router = renderIssuesPage();
    await settle();

    act(() => {
      fireEvent.mouseDown(screen.getByLabelText("Status"));
    });
    expect(screen.getAllByRole("option").map((o) => o.textContent)).toEqual(["Open", "Waiting on CS", "Waiting on product team"]);
    act(() => {
      fireEvent.click(screen.getByRole("option", { name: "Open" }));
    });
    act(() => {
      fireEvent.click(screen.getByRole("option", { name: "Waiting on CS" }));
    });

    expect(new URLSearchParams(router.state.location.search).getAll("statuses")).toEqual(["OPEN", "WAITING_ON_CS"]);
  });

  it("offers each clock's buckets, naming a finished clock Acknowledged or Resolved", async () => {
    renderIssuesPage();
    await settle();

    act(() => {
      fireEvent.mouseDown(screen.getByLabelText("Acknowledgement SLA"));
    });
    expect(screen.getAllByRole("option").map((o) => o.textContent)).toEqual([
      "Violated",
      "At risk",
      "On track",
      "Paused",
      "Acknowledged",
      "No SLA",
    ]);
  });

  it("sends the two SLA filters as acknowledgementBuckets and resolutionBuckets", async () => {
    const router = renderIssuesPage(["/issues?acknowledgementBuckets=violated&acknowledgementBuckets=atRisk&resolutionBuckets=paused"]);
    await settle();

    const items = callsTo("/items").at(-1)!;
    expect(items.searchParams.getAll("acknowledgementBuckets")).toEqual(["violated", "atRisk"]);
    expect(items.searchParams.getAll("resolutionBuckets")).toEqual(["paused"]);
    // An SLA bucket has a dropdown, so it never shows a scope chip.
    expect(document.querySelector(".MuiChip-deleteIcon")).toBeNull();
    expect(router.state.location.search).toContain("resolutionBuckets=paused");
  });

  it("sends products and priorities filters as repeated keys", async () => {
    renderIssuesPage(["/issues?products=Alpha&products=Unmapped%3Aorg%2Fgamma&priorities=P4&priorities=none"]);
    await settle();

    const items = callsTo("/items").at(-1)!;
    expect(items.searchParams.getAll("products")).toEqual(["Alpha", "Unmapped:org/gamma"]);
    expect(items.searchParams.getAll("priorities")).toEqual(["P4", "none"]);
  });

  it('shows "Clear filters (n)" once a filter is active, and clears the filter keys and bucket', async () => {
    const router = renderIssuesPage(["/issues?statuses=OPEN&bucket=attention"]);
    await settle();

    // 1 dropdown with a selection (statuses) + 1 for the bucket scope chip = 2.
    act(() => {
      fireEvent.click(screen.getByText("Clear filters (2)"));
    });

    const search = router.state.location.search;
    expect(search).not.toContain("statuses=");
    expect(search).not.toContain("bucket=");
  });

  it("counts the search in 'Clear filters (n)' and clears it too", async () => {
    const router = renderIssuesPage(["/issues?statuses=OPEN&q=12"]);
    await settle();

    // 1 dropdown with a selection + 1 for the search = 2.
    act(() => {
      fireEvent.click(screen.getByText("Clear filters (2)"));
    });

    expect(router.state.location.search).toBe("");
  });

  it("shows 'Clear filters (1)' for a search alone", async () => {
    renderIssuesPage(["/issues?q=12"]);
    await settle();

    expect(screen.getByText("Clear filters (1)")).toBeTruthy();
  });

  it.each([
    ["productSide", "On Product Team side"],
    ["attention", "Needs attention"],
    ["untracked", "No priority"],
  ])("renders a removable scope chip for the %s bucket, which has no dropdown equivalent", async (bucket, label) => {
    const router = renderIssuesPage([`/issues?bucket=${bucket}`]);
    await settle();

    expect(callsTo("/items").at(-1)!.searchParams.get("bucket")).toBe(bucket);
    const chip = screen.getByText(label).closest(".MuiChip-root")!;
    act(() => {
      fireEvent.click(chip.querySelector(".MuiChip-deleteIcon")!);
    });

    expect(router.state.location.search).not.toContain("bucket=");
  });

  it("does not send a bucket value that is not a scope bucket, such as the retired cs bucket", async () => {
    renderIssuesPage(["/issues?bucket=cs"]);
    await settle();

    expect(callsTo("/items").at(-1)!.searchParams.has("bucket")).toBe(false);
    expect(document.querySelector(".MuiChip-deleteIcon")).toBeNull();
  });

  describe("the match count and the empty state", () => {
    const withItems = (items: unknown[], total: number) => {
      const base = fetchMockFor(FIVE_TIERS);
      vi.stubGlobal(
        "fetch",
        vi.fn((input: RequestInfo | URL) =>
          new URL(String(input)).pathname.endsWith("/items")
            ? Promise.resolve(new Response(JSON.stringify({ items, total, limit: 10, offset: 0 }), { status: 200, headers: { "Content-Type": "application/json" } }))
            : base(input),
        ),
      );
    };

    it("says 'matching open issues' for several and 'matching open issue' for exactly one", async () => {
      renderIssuesPage();
      await settle();
      expect(screen.getByText(/matching open issues ·/)).toBeTruthy();
      cleanup();

      withItems(makeItems(FIVE_TIERS).items.slice(0, 1), 1);
      renderIssuesPage();
      await settle();
      expect(screen.getByText(/matching open issue ·/)).toBeTruthy();
      expect(screen.queryByText(/matching open issues/)).toBeNull();
    });

    it("shows a neutral empty state without a success tick, and a Clear filters button when a filter is active", async () => {
      withItems([], 0);
      const router = renderIssuesPage(["/issues?statuses=OPEN"]);
      await settle();

      expect(screen.getByText("No issues match these filters")).toBeTruthy();
      expect(screen.queryByText("✓")).toBeNull();
      expect(screen.queryByText("No matching issues")).toBeNull();
      act(() => {
        fireEvent.click(screen.getByRole("button", { name: "Clear filters" }));
      });
      expect(router.state.location.search).toBe("");
    });

    it("offers no Clear filters button in the empty state when no filter is active", async () => {
      withItems([], 0);
      renderIssuesPage();
      await settle();

      expect(screen.getByText("No issues match these filters")).toBeTruthy();
      expect(screen.queryByRole("button", { name: /Clear filters/ })).toBeNull();
    });
  });

  describe("wording", () => {
    it("says to open an issue on GitHub from its number", async () => {
      renderIssuesPage();
      await settle();
      expect(screen.getByText(/matching open issues · open an issue on GitHub from its number/)).toBeTruthy();
    });

    it("says 'No issues match these filters or search.' when a search is active", async () => {
      const base = fetchMockFor(FIVE_TIERS);
      vi.stubGlobal(
        "fetch",
        vi.fn((input: RequestInfo | URL) =>
          new URL(String(input)).pathname.endsWith("/items")
            ? Promise.resolve(new Response(JSON.stringify({ items: [], total: 0, limit: 10, offset: 0 }), { status: 200, headers: { "Content-Type": "application/json" } }))
            : base(input),
        ),
      );
      renderIssuesPage(["/issues?q=999"]);
      await settle();
      expect(screen.getByText("No issues match these filters or search.")).toBeTruthy();
    });
  });

  describe("table semantics and layout", () => {
    it("is a table with a rowgroup of column headers and rows of cells, the sortable headers carrying aria-sort", async () => {
      renderIssuesPage();
      await settle();

      const table = screen.getByRole("table", { name: "Open issues" });
      expect(within(table).getAllByRole("rowgroup")).toHaveLength(2);
      const headers = within(table).getAllByRole("columnheader");
      expect(headers.map((h) => h.textContent)).toEqual(["Issue", "Resolution", "Acknowledgement", "Priority", "Product", "Status", "Created", "Updated"]);
      expect(headers.filter((h) => h.hasAttribute("aria-sort")).map((h) => h.textContent)).toEqual(["Resolution", "Acknowledgement", "Created", "Updated"]);
      expect(headers[1].getAttribute("aria-sort")).toBe("descending");
      expect(within(table).getAllByRole("row")).toHaveLength(1 + makeItems(FIVE_TIERS).items.length);
      expect(within(table).getAllByRole("link").map((l) => l.getAttribute("aria-label"))).toContain("#101 Fix the widget");
    });

    it("below lg is a list of items with no column header row", async () => {
      setViewportWidth(1000);
      renderIssuesPage();
      await settle();
      expect(screen.getByRole("list", { name: "Open issues" })).toBeTruthy();
      expect(screen.queryByRole("table")).toBeNull();
      expect(screen.queryAllByRole("columnheader")).toHaveLength(0);
    });

    it("below md is a list of items with no column header row", async () => {
      setViewportWidth(390);
      renderIssuesPage();
      await settle();

      const list = screen.getByRole("list", { name: "Open issues" });
      expect(within(list).getAllByRole("listitem")).toHaveLength(makeItems(FIVE_TIERS).items.length);
      expect(screen.queryByRole("table")).toBeNull();
      expect(screen.queryAllByRole("columnheader")).toHaveLength(0);
    });
  });

  describe("on a phone", () => {
    it("drops the first and last page buttons, shortens the rows label and lets the pagination toolbar wrap", async () => {
      setViewportWidth(390);
      renderIssuesPage();
      await settle();

      expect(screen.queryByRole("button", { name: "Go to first page" })).toBeNull();
      expect(screen.queryByRole("button", { name: "Go to last page" })).toBeNull();
      expect(screen.getByRole("button", { name: "Go to next page" })).toBeTruthy();
      expect(screen.getByText("Rows")).toBeTruthy();
      const css = Array.from(document.querySelectorAll("style")).map((style) => style.textContent ?? "").join("");
      expect(css).toMatch(/\.MuiTablePagination-toolbar\{[^}]*flex-wrap:wrap/);
    });

    it("keeps the first and last page buttons and the full label from sm up", async () => {
      renderIssuesPage();
      await settle();

      expect(screen.getByRole("button", { name: "Go to first page" })).toBeTruthy();
      expect(screen.getByRole("button", { name: "Go to last page" })).toBeTruthy();
      expect(screen.getByText("Rows per page:")).toBeTruthy();
    });

    it("collapses the filters behind a Filters button that counts the active ones and toggles them", async () => {
      setViewportWidth(390);
      renderIssuesPage(["/issues?products=Alpha&statuses=OPEN"]);
      await settle();

      const toggle = screen.getByRole("button", { name: /^Filters \(2\)$/ });
      expect(toggle.getAttribute("aria-expanded")).toBe("false");
      const panel = document.getElementById(toggle.getAttribute("aria-controls")!)!;
      expect(panel.className).toContain("MuiCollapse-hidden");
      expect(screen.getByRole("button", { name: "Clear filters (2)" })).toBeTruthy();

      act(() => {
        fireEvent.click(toggle);
      });
      expect(toggle.getAttribute("aria-expanded")).toBe("true");
      expect(panel.className).not.toContain("MuiCollapse-hidden");
    });

    it("labels the toggle just Filters when none is active, and shows the filters without a toggle from sm up", async () => {
      setViewportWidth(390);
      renderIssuesPage();
      await settle();
      expect(screen.getByRole("button", { name: "Filters" })).toBeTruthy();
      cleanup();

      setViewportWidth(1280);
      renderIssuesPage();
      await settle();
      expect(screen.queryByRole("button", { name: /^Filters/ })).toBeNull();
      expect(document.querySelector(".MuiCollapse-hidden")).toBeNull();
    });
  });

  describe("the sort select below lg", () => {
    const chooseSort = (label: string) => {
      act(() => {
        fireEvent.mouseDown(screen.getByRole("combobox", { name: "Sort" }));
      });
      act(() => {
        fireEvent.click(screen.getByRole("option", { name: label }));
      });
    };

    it("offers the six sort choices and writes the same sort and order URL state as the column headers", async () => {
      setViewportWidth(390);
      const router = renderIssuesPage();
      await settle();

      act(() => {
        fireEvent.mouseDown(screen.getByRole("combobox", { name: "Sort" }));
      });
      expect(screen.getAllByRole("option").map((o) => o.textContent)).toEqual([
        "Resolution: most urgent",
        "Resolution: least urgent",
        "Acknowledgement: most urgent",
        "Newest",
        "Oldest",
        "Recently updated",
      ]);
      act(() => {
        fireEvent.click(screen.getByRole("option", { name: "Oldest" }));
      });
      expect(router.state.location.search).toBe("?sort=created&order=asc");
      await settle();
      expect(callsTo("/items").at(-1)!.searchParams.get("sort")).toBe("created");
      expect(callsTo("/items").at(-1)!.searchParams.get("order")).toBe("asc");

      chooseSort("Recently updated");
      expect(router.state.location.search).toBe("?sort=updated");
      chooseSort("Resolution: least urgent");
      expect(router.state.location.search).toBe("?order=asc");
      chooseSort("Resolution: most urgent");
      expect(router.state.location.search).toBe("");
    });

    it("reflects a sort from the URL", async () => {
      setViewportWidth(390);
      renderIssuesPage(["/issues?sort=created"]);
      await settle();
      expect(screen.getByRole("combobox", { name: "Sort" }).textContent).toBe("Newest");
    });

    it("is shown at 1000px, between md and lg, and offers Acknowledgement: most urgent", async () => {
      setViewportWidth(1000);
      const router = renderIssuesPage();
      await settle();
      act(() => {
        fireEvent.mouseDown(screen.getByRole("combobox", { name: "Sort" }));
      });
      act(() => {
        fireEvent.click(screen.getByRole("option", { name: "Acknowledgement: most urgent" }));
      });
      expect(router.state.location.search).toBe("?sort=acknowledgementPercentage");
    });

    it("is not rendered from lg up", async () => {
      renderIssuesPage();
      await settle();
      expect(screen.queryByRole("combobox", { name: "Sort" })).toBeNull();
    });
  });

  it("titles the product-side scope 'On Product Team side issues'", async () => {
    renderIssuesPage(["/issues?bucket=productSide"]);
    await settle();
    expect(screen.getByRole("heading", { level: 1, name: "On Product Team side issues" })).toBeTruthy();
  });

  describe("paging from the URL", () => {
    it("falls back to the default page size for one that is not an option, so limit never exceeds 100", async () => {
      renderIssuesPage(["/issues?pageSize=500"]);
      await settle();
      expect(callsTo("/items").at(-1)!.searchParams.get("limit")).toBe("10");
    });

    it("keeps a page size that is an option", async () => {
      renderIssuesPage(["/issues?pageSize=50"]);
      await settle();
      expect(callsTo("/items").at(-1)!.searchParams.get("limit")).toBe("50");
    });

    it("treats a negative page as the first page", async () => {
      renderIssuesPage(["/issues?page=-3"]);
      await settle();
      expect(callsTo("/items").at(-1)!.searchParams.get("offset")).toBe("0");
    });

    it.each(["Infinity", "1e21", "2.5", "1234567890"])("treats page=%s as the first page", async (raw) => {
      renderIssuesPage([`/issues?page=${raw}`]);
      await settle();
      expect(callsTo("/items").at(-1)!.searchParams.get("offset")).toBe("0");
    });

    it("moves to the last page when the total shrinks below the current page, instead of showing no matches", async () => {
      // The fixture's total is 3, so page 3 (offset 30) is past the end.
      const router = renderIssuesPage(["/issues?page=3"]);
      await settle();

      expect(router.state.location.search).not.toContain("page=");
      expect(screen.queryByText("No issues match these filters")).toBeNull();
      expect(screen.getByText("Fix the widget")).toBeTruthy();
    });
  });
});
