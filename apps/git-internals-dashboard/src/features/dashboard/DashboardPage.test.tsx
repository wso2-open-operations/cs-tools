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
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { createMemoryRouter, RouterProvider } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Overview, SlaBucket } from "@api/types";
import { FetchProgressBar, FetchProgressProvider } from "@components/FetchProgressBar";
import { useFetchProgressActive } from "@lib/fetchProgress";
import { priorityFilterValue } from "@lib/filters";
import { countName } from "@/testing/names";
import { setViewportWidth } from "@/testing/viewport";
import { FIVE_TIERS, fetchMockFor, jsonResponse, makeOverview, makeTimeseries } from "@/testing/fixtures";
import DashboardPage from "./DashboardPage";

// Mirrors how AppShell wires the page-reported placeholder-data state into
// the progress bar it renders above its own header — DashboardPage itself no
// longer renders a progress bar in its own DOM.
function ProgressBarHost() {
  const active = useFetchProgressActive();
  return <FetchProgressBar active={active} />;
}

/** Renders DashboardPage under a fresh QueryClient and a memory router at /, with a stub /issues route so a drill navigation has somewhere to land. */
function renderDashboardPage(fetchMock: ReturnType<typeof vi.fn>, initialEntries: string[] = ["/"]) {
  vi.stubGlobal("fetch", fetchMock);
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const router = createMemoryRouter(
    [
      { path: "/", element: <DashboardPage /> },
      { path: "/issues", element: <div>Issues</div> },
    ],
    { initialEntries },
  );
  render(
    <QueryClientProvider client={queryClient}>
      <FetchProgressProvider>
        <ProgressBarHost />
        <RouterProvider router={router} />
      </FetchProgressProvider>
    </QueryClientProvider>,
  );
  return router;
}

/** The URLs the fetch mock was called with for a route. */
/** A product's filter button in the Product breakdown card (the volume panels have one of the same name). */
const productFilter = async (name: string) =>
  within(await screen.findByRole("region", { name: "Product breakdown" })).getByRole("button", { name: `Filter dashboard to ${name}` });
const productFilterNames = async () =>
  within(await screen.findByRole("region", { name: "Product breakdown" }))
    .getAllByRole("button", { name: /^Filter dashboard to / })
    .map((b) => b.getAttribute("aria-label"));

const callsTo = (fetchMock: ReturnType<typeof vi.fn>, route: string) =>
  fetchMock.mock.calls.map(([input]) => new URL(String(input))).filter((u) => u.pathname.endsWith(route));

/** Waits for a drill to land on /issues and returns its query parameters. */
async function drilledSearch(router: ReturnType<typeof renderDashboardPage>) {
  await waitFor(() => expect(router.state.location.pathname).toBe("/issues"));
  return new URLSearchParams(router.state.location.search);
}

describe("DashboardPage", () => {
  beforeEach(() => {
    // @ts-expect-error -- partial config is fine for this test
    window.config = { GID_BACKEND_BASE_URL: "https://backend.example.test" };
    // jsdom has no ResizeObserver; recharts' ResponsiveContainer (used by TimeseriesChart) needs one.
    vi.stubGlobal(
      "ResizeObserver",
      class {
        observe() {}
        unobserve() {}
        disconnect() {}
      },
    );
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    // @ts-expect-error -- test-only cleanup of the global window.config
    delete window.config;
  });

  it("shows the progress bar (not the full skeleton) while a filter change's fetch is in flight", async () => {
    let resolveFocusedOverview: ((r: Response) => void) | undefined;
    const base = fetchMockFor(FIVE_TIERS);

    const fetchMock = vi.fn((input: RequestInfo | URL) => {
      const url = new URL(String(input));
      if (url.pathname.endsWith("/overview") && url.searchParams.has("products")) {
        return new Promise<Response>((resolve) => {
          resolveFocusedOverview = resolve;
        });
      }
      return base(input);
    });

    renderDashboardPage(fetchMock);

    // Cold load settles: the product card renders, no progress bar yet.
    const focusButton = await productFilter("Alpha");
    expect(screen.queryByRole("progressbar")).not.toBeInTheDocument();

    // Focus that product — this changes the `products` filter and the overview
    // query key, which the held promise above turns into a pending fetch.
    fireEvent.click(focusButton);

    await waitFor(() => expect(screen.getByRole("progressbar")).toBeInTheDocument());
    // The full-page skeleton must not reappear, and the previous data stays visible.
    expect(document.querySelectorAll(".MuiSkeleton-root")).toHaveLength(0);
    expect(await productFilter("Alpha")).toBeInTheDocument();

    resolveFocusedOverview?.(jsonResponse(makeOverview(FIVE_TIERS)));

    await waitFor(() => expect(screen.queryByRole("progressbar")).not.toBeInTheDocument());
  });

  describe("with five tiers, P0 to P4", () => {
    it("shows three hero tiles, each a whole-tile button: Resolution SLA violated, Resolution SLA at risk and On Product Team side, and no Acknowledgement hero group", async () => {
      renderDashboardPage(fetchMockFor(FIVE_TIERS));

      const tiles = (await screen.findAllByTitle(/^View .* issues$/)).filter((el) => el.tagName === "BUTTON");
      expect(tiles.map((t) => t.getAttribute("title"))).toEqual([
        "View violated resolution issues",
        "View at risk resolution issues",
        "View On Product Team side issues",
      ]);
      expect(screen.getByTitle("View violated resolution issues")).toContainElement(screen.getByText("Resolution SLA violated"));
      expect(screen.getByTitle("View at risk resolution issues")).toContainElement(screen.getByText("Resolution SLA at risk"));
      expect(screen.getByTitle("View On Product Team side issues")).toContainElement(screen.getByText("On Product Team side"));
      expect(screen.queryByTitle("View violated acknowledgement issues")).not.toBeInTheDocument();
      expect(screen.queryByRole("group", { name: "Acknowledgement SLA" })).not.toBeInTheDocument();
      expect(screen.queryByText(/CS/)).not.toBeInTheDocument();
    });

    it("shows the acknowledgement strip from hero.violated/atRisk.acknowledgement: 4 overdue as a button, 0 due soon as plain text", async () => {
      renderDashboardPage(fetchMockFor(FIVE_TIERS));

      const strip = await screen.findByRole("region", { name: "Acknowledgement" });
      expect(within(strip).getByText("Awaiting acknowledgement:")).toBeInTheDocument();
      expect(within(strip).getByRole("button", { name: "4 overdue" })).toBeInTheDocument();
      expect(within(strip).queryByRole("button", { name: /due soon/ })).not.toBeInTheDocument();
      expect(within(strip).getByText("0 due soon")).toBeInTheDocument();
    });

    it("shows on-track from the sum of byProduct acknowledgement onTrack, hides paused at 0, and drills on track", async () => {
      const router = renderDashboardPage(fetchMockFor(FIVE_TIERS));

      const strip = await screen.findByRole("region", { name: "Acknowledgement" });
      expect(within(strip).queryByText(/paused/)).not.toBeInTheDocument();
      fireEvent.click(within(strip).getByRole("button", { name: "12 on track" }));
      expect((await drilledSearch(router)).getAll("acknowledgementBuckets")).toEqual(["onTrack"]);
    });

    it("with a product selected, sums on-track and paused over that product's byProduct row only", async () => {
      const overview = makeOverview(FIVE_TIERS);
      overview.byProduct[0].sla.acknowledgement.paused = 3;
      overview.byProduct[1].sla.acknowledgement.paused = 5;
      const base = fetchMockFor(FIVE_TIERS);
      const fetchMock = vi.fn((input: RequestInfo | URL) =>
        new URL(String(input)).pathname.endsWith("/product-dashboard/overview") ? Promise.resolve(jsonResponse(overview)) : base(input),
      );
      renderDashboardPage(fetchMock, ["/?products=Alpha"]);

      const strip = await screen.findByRole("region", { name: "Acknowledgement" });
      expect(within(strip).getByRole("button", { name: "8 on track" })).toBeInTheDocument();
      expect(within(strip).getByRole("button", { name: "3 paused" })).toBeInTheDocument();
    });

    it("orders the page: hero, acknowledgement strip, Needs attention, matrix and trend, product breakdown, volume", async () => {
      renderDashboardPage(fetchMockFor(FIVE_TIERS));

      await screen.findByText("Fix the widget");
      const marks = [
        screen.getByTitle("View violated resolution issues"),
        screen.getByRole("region", { name: "Acknowledgement" }),
        screen.getByRole("heading", { name: /^Needs attention/ }),
        screen.getByRole("heading", { name: "Resolution SLA by priority" }),
        screen.getByRole("heading", { name: "Trend" }),
        screen.getByRole("heading", { name: "Product breakdown" }),
        screen.getByRole("region", { name: "New-issue volume" }),
      ];
      for (let i = 1; i < marks.length; i++) {
        expect(marks[i - 1].compareDocumentPosition(marks[i]) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
      }
    });

    it("below sm shows the hero tiles as compact columns with no deltas, the matrix with its states folded away, and the product table as stacked blocks", async () => {
      setViewportWidth(390);
      renderDashboardPage(fetchMockFor(FIVE_TIERS));

      await productFilter("Alpha");
      expect(screen.queryByText("vs. yesterday")).not.toBeInTheDocument();
      expect(screen.getByTitle("View violated resolution issues")).toContainElement(screen.getByText("Resolution SLA violated"));
      expect(screen.getByRole("button", { name: "Show all states" })).toBeInTheDocument();
      expect(screen.queryByText("Paused")).not.toBeInTheDocument();
      expect(await screen.findByRole("list", { name: "Needs attention issues" })).toBeInTheDocument();
    });

    it("says in the Product breakdown card and the matrix card what a name and a number do", async () => {
      renderDashboardPage(fetchMockFor(FIVE_TIERS));
      await productFilter("Alpha");
      expect(screen.getByText("Click a name to filter, a number to list issues.")).toBeInTheDocument();
      expect(screen.getByText("Click a number to list issues.")).toBeInTheDocument();
    });

    it("has no 'SLA load by priority' section and no priority cards: the matrix carries the budgets and counts", async () => {
      renderDashboardPage(fetchMockFor(FIVE_TIERS));

      await screen.findByRole("button", { name: countName("P4 violated") });
      expect(screen.queryByText("SLA load by priority")).not.toBeInTheDocument();
      expect(screen.queryByRole("button", { name: /^Toggle focus on/ })).not.toBeInTheDocument();
      expect(screen.queryByText("SLA load by product")).not.toBeInTheDocument();
    });

    it("renders a matrix row for every tier, P4 included, plus No priority, and 'No resolution SLA' once, for the tier without that clock", async () => {
      renderDashboardPage(fetchMockFor(FIVE_TIERS));

      await screen.findByRole("button", { name: countName("P4 violated") });
      for (const tier of FIVE_TIERS.slice(1)) {
        expect(screen.getByRole("button", { name: countName(`${tier} violated`) })).toBeInTheDocument();
      }
      expect(screen.getByRole("button", { name: countName("No priority no sla") })).toBeInTheDocument();
      expect(screen.getAllByText("No resolution SLA")).toHaveLength(1);
      expect(screen.queryByRole("button", { name: countName("P0 violated") })).not.toBeInTheDocument();
    });

    it("lists every tier in the volume legend, P4 included, and No priority when some volume has none", async () => {
      renderDashboardPage(fetchMockFor(FIVE_TIERS));

      const legend = await screen.findByRole("list", { name: "Volume legend" });
      expect(within(legend).getAllByRole("listitem").map((li) => li.textContent)).toEqual([...FIVE_TIERS, "No priority"]);
    });

    it("renders a trend series for every tier, P4 included", async () => {
      renderDashboardPage(fetchMockFor(FIVE_TIERS));

      for (const tier of FIVE_TIERS) {
        expect(await screen.findByRole("button", { name: `Filter dashboard to ${tier}` })).toBeInTheDocument();
      }
    });

    it("has no global clock switch: the matrix always shows Resolution, and the trend chart's own toggle (stored in the URL's clock parameter) only changes the trend", async () => {
      const fetchMock = fetchMockFor(FIVE_TIERS);
      const router = renderDashboardPage(fetchMock);

      // Resolution by default: P4 violated = 24.
      expect((await screen.findByRole("button", { name: countName("P4 violated") })).textContent).toBe("24");
      expect(screen.queryByRole("group", { name: "SLA clock" })).not.toBeInTheDocument();
      await waitFor(() => expect(callsTo(fetchMock, "/timeseries").map((u) => u.searchParams.get("clock"))).toContain("resolution"));

      const toggle = screen.getByRole("group", { name: "Trend SLA clock" });
      expect(within(toggle).getAllByRole("button").map((b) => b.textContent)).toEqual(["Resolution", "Acknowledgement"]);
      expect(within(toggle).getByRole("button", { name: "Resolution" }).getAttribute("aria-pressed")).toBe("true");
      fireEvent.click(within(toggle).getByRole("button", { name: "Acknowledgement" }));

      expect(router.state.location.search).toContain("clock=acknowledgement");
      await waitFor(() => expect(callsTo(fetchMock, "/timeseries").map((u) => u.searchParams.get("clock"))).toContain("acknowledgement"));
      expect(screen.getByRole("button", { name: countName("P4 violated") }).textContent).toBe("24");
      expect(screen.getByRole("heading", { name: "Trend" })).toBeInTheDocument();

      fireEvent.click(within(toggle).getByRole("button", { name: "Resolution" }));
      expect(router.state.location.search).not.toContain("clock=");
    });

    it("reads the trend's clock from the URL, leaving the matrix on Resolution", async () => {
      const fetchMock = fetchMockFor(FIVE_TIERS);
      renderDashboardPage(fetchMock, ["/?clock=acknowledgement"]);
      expect((await screen.findByRole("button", { name: countName("P4 violated") })).textContent).toBe("24");
      await waitFor(() => expect(callsTo(fetchMock, "/timeseries").map((u) => u.searchParams.get("clock"))).toEqual(["acknowledgement"]));
    });

    it("requests the overview and timeseries scoped to the product filter in the URL", async () => {
      const fetchMock = fetchMockFor(FIVE_TIERS);
      renderDashboardPage(fetchMock, ["/?products=Alpha&priorities=P4"]);

      await productFilter("Alpha");
      const overview = callsTo(fetchMock, "/overview")[0];
      expect(overview.searchParams.getAll("products")).toEqual(["Alpha"]);
      expect(overview.searchParams.getAll("priorities")).toEqual(["P4"]);
      await waitFor(() => expect(callsTo(fetchMock, "/timeseries").length).toBeGreaterThan(0));
      expect(callsTo(fetchMock, "/timeseries")[0].searchParams.getAll("products")).toEqual(["Alpha"]);
    });

    it("lists the Needs attention items with the resolution clock, and 'No resolution SLA' for a tier without a resolution SLA", async () => {
      renderDashboardPage(fetchMockFor(FIVE_TIERS));
      expect(await screen.findByText("Fix the widget")).toBeInTheDocument();
      const list = screen.getByRole("table", { name: "Needs attention issues" });
      expect(within(list).getByText("Acknowledgement")).toBeInTheDocument();
      expect(screen.queryByText("Ack overdue by 3h")).toBeNull();
      expect(within(list).getByText("No resolution SLA")).toBeInTheDocument();
    });

    it("says in the footer that closed issues are excluded from counts and trend", async () => {
      renderDashboardPage(fetchMockFor(FIVE_TIERS));
      expect(await screen.findByText(/Closed issues excluded from counts and trend/)).toBeInTheDocument();
      expect(screen.queryByText(/all KPIs and graphs/)).toBeNull();
    });

    it("shows the product table, worst first, with an N ack overdue marker only where acknowledgement is violated", async () => {
      renderDashboardPage(fetchMockFor(FIVE_TIERS));

      await productFilter("Alpha");
      expect(await productFilterNames()).toEqual([
        "Filter dashboard to Alpha",
        "Filter dashboard to org/gamma",
      ]);
      const markers = screen.getAllByRole("button", { name: /^(Alpha|org\/gamma) ack overdue: / });
      expect(markers.map((m) => m.textContent)).toEqual(["3 ack overdue"]);
    });
  });

  describe("drills", () => {
    it("drills a hero tile to /issues through the resolution bucket filter", async () => {
      const router = renderDashboardPage(fetchMockFor(FIVE_TIERS));
      fireEvent.click(await screen.findByTitle("View violated resolution issues"));

      const search = await drilledSearch(router);
      expect(search.getAll("resolutionBuckets")).toEqual(["violated"]);
      expect(search.has("acknowledgementBuckets")).toBe(false);
    });

    it("drills the At risk tile to the resolution filter", async () => {
      const router = renderDashboardPage(fetchMockFor(FIVE_TIERS));
      fireEvent.click(await screen.findByTitle("View at risk resolution issues"));

      expect((await drilledSearch(router)).getAll("resolutionBuckets")).toEqual(["atRisk"]);
    });

    it("drills the acknowledgement strip's overdue count to the acknowledgement filter, carrying the header filters", async () => {
      const router = renderDashboardPage(fetchMockFor(FIVE_TIERS), ["/?products=Alpha&priorities=P2"]);
      fireEvent.click(await screen.findByRole("button", { name: "4 overdue" }));

      const search = await drilledSearch(router);
      expect(search.getAll("acknowledgementBuckets")).toEqual(["violated"]);
      expect(search.has("resolutionBuckets")).toBe(false);
      expect(search.getAll("products")).toEqual(["Alpha"]);
      expect(search.getAll("priorities")).toEqual(["P2"]);
    });

    it("drills the strip's due soon count to acknowledgement at risk", async () => {
      const base = fetchMockFor(FIVE_TIERS);
      const overview = makeOverview(FIVE_TIERS);
      overview.hero.atRisk.acknowledgement = { n: 6, delta: 0, spark: [] };
      const fetchMock = vi.fn((input: RequestInfo | URL) =>
        new URL(String(input)).pathname.endsWith("/overview") ? Promise.resolve(jsonResponse(overview)) : base(input),
      );
      const router = renderDashboardPage(fetchMock);
      fireEvent.click(await screen.findByRole("button", { name: "6 due soon" }));

      expect((await drilledSearch(router)).getAll("acknowledgementBuckets")).toEqual(["atRisk"]);
    });

    it("drills On Product Team side to the productSide scope", async () => {
      const router = renderDashboardPage(fetchMockFor(FIVE_TIERS));
      fireEvent.click(await screen.findByTitle("View On Product Team side issues"));

      expect((await drilledSearch(router)).get("bucket")).toBe("productSide");
    });

    it("carries the product filter through a drill link", async () => {
      const router = renderDashboardPage(fetchMockFor(FIVE_TIERS), ["/?products=Alpha"]);
      fireEvent.click(await screen.findByTitle("View violated resolution issues"));

      const search = await drilledSearch(router);
      expect(search.getAll("products")).toEqual(["Alpha"]);
      expect(search.getAll("resolutionBuckets")).toEqual(["violated"]);
    });

    it("drills a product table count with the product's filter value", async () => {
      const router = renderDashboardPage(fetchMockFor(FIVE_TIERS));
      fireEvent.click(await screen.findByRole("button", { name: countName("Alpha violated") }));
      const alpha = await drilledSearch(router);
      expect(alpha.getAll("products")).toEqual(["Alpha"]);
      expect(alpha.getAll("resolutionBuckets")).toEqual(["violated"]);
    });

    it("drills an unmapped product's count with Unmapped:<owner>/<repository>", async () => {
      const router = renderDashboardPage(fetchMockFor(FIVE_TIERS));
      fireEvent.click(await screen.findByRole("button", { name: countName("org/gamma on track") }));
      const search = await drilledSearch(router);
      expect(search.getAll("products")).toEqual(["Unmapped:org/gamma"]);
      expect(search.getAll("resolutionBuckets")).toEqual(["onTrack"]);
    });

    it("drills a product's Ack overdue marker to acknowledgement violated for that product", async () => {
      const router = renderDashboardPage(fetchMockFor(FIVE_TIERS));
      fireEvent.click(await screen.findByRole("button", { name: countName("Alpha ack overdue") }));
      const search = await drilledSearch(router);
      expect(search.getAll("products")).toEqual(["Alpha"]);
      expect(search.getAll("acknowledgementBuckets")).toEqual(["violated"]);
    });

    it("toggles the header Product filter from a product name", async () => {
      const router = renderDashboardPage(fetchMockFor(FIVE_TIERS));
      fireEvent.click(await productFilter("Alpha"));
      await waitFor(() => expect(router.state.location.search).toContain("products=Alpha"));
      fireEvent.click(await productFilter("Alpha"));
      await waitFor(() => expect(router.state.location.search).not.toContain("products="));
    });

    it("drills a matrix cell with the resolution bucket and the tier", async () => {
      const router = renderDashboardPage(fetchMockFor(FIVE_TIERS));
      fireEvent.click(await screen.findByRole("button", { name: countName("P4 paused") }));
      const search = await drilledSearch(router);
      expect(search.getAll("priorities")).toEqual(["P4"]);
      expect(search.getAll("resolutionBuckets")).toEqual(["paused"]);
    });

    it("drills the No priority matrix row with the none priority value", async () => {
      const router = renderDashboardPage(fetchMockFor(FIVE_TIERS));
      fireEvent.click(await screen.findByRole("button", { name: countName("No priority no sla") }));
      expect((await drilledSearch(router)).getAll("priorities")).toEqual(["none"]);
    });

    it("drills a tier without a resolution SLA's ack buttons to that tier's acknowledgement bucket, carrying the product filter", async () => {
      const router = renderDashboardPage(fetchMockFor(FIVE_TIERS), ["/?products=Alpha"]);
      fireEvent.click(await screen.findByRole("button", { name: countName("P0 ack due soon") }));
      const search = await drilledSearch(router);
      expect(search.getAll("priorities")).toEqual(["P0"]);
      expect(search.getAll("acknowledgementBuckets")).toEqual(["atRisk"]);
      expect(search.getAll("products")).toEqual(["Alpha"]);
      expect(search.has("resolutionBuckets")).toBe(false);
    });
  });

  describe("matrix drills with an active header filter", () => {
    // The matrix counts (byPriority) are not narrowed by the header Priority
    // filter, so a drill must not apply it either: the list's total is what
    // the cell shows. The fixture's byPriority rows say what a URL selects.
    const selectedBy = (search: URLSearchParams): number => {
      const priorities = search.getAll("priorities");
      const buckets = search.getAll("resolutionBuckets") as SlaBucket[];
      return makeOverview(FIVE_TIERS)
        .byPriority.filter((r) => priorities.length === 0 || priorities.includes(priorityFilterValue(r.priority)))
        .reduce((sum, r) => sum + (buckets.length === 0 ? r.open : buckets.reduce((n, b) => n + r.sla.resolution[b], 0)), 0);
    };

    it.each([
      ["All violated"],
      ["All at risk"],
      ["All paused"],
      ["All no sla"],
      ["All open"],
      ["P3 violated"],
      ["P2 open"],
      ["P4 on track"],
      ["No priority no sla"],
      ["No priority open"],
    ])("with ?priorities=P1, the %s cell's count equals what its drill URL selects", async (name) => {
      const router = renderDashboardPage(fetchMockFor(FIVE_TIERS), ["/?products=Alpha&priorities=P1"]);
      const button = await screen.findByRole("button", { name: countName(name) });
      const shown = Number(button.textContent);
      expect(shown).toBeGreaterThan(0);
      fireEvent.click(button);

      const search = await drilledSearch(router);
      expect(selectedBy(search)).toBe(shown);
      // The header Product filter narrows the matrix's data, so it is carried.
      expect(search.getAll("products")).toEqual(["Alpha"]);
    });

    it("sends no priorities from the All row and All open even though the header filter is set", async () => {
      const router = renderDashboardPage(fetchMockFor(FIVE_TIERS), ["/?priorities=P1"]);
      fireEvent.click(await screen.findByRole("button", { name: countName("All violated") }));
      const search = await drilledSearch(router);
      expect(search.has("priorities")).toBe(false);
      expect(search.getAll("resolutionBuckets")).toEqual(["violated"]);
    });

    it("sends no priorities from All open", async () => {
      const router = renderDashboardPage(fetchMockFor(FIVE_TIERS), ["/?priorities=P1"]);
      fireEvent.click(await screen.findByRole("button", { name: countName("All open") }));
      expect((await drilledSearch(router)).has("priorities")).toBe(false);
    });

    it("sends the row's own tier from a tier row even when the header filter differs", async () => {
      const router = renderDashboardPage(fetchMockFor(FIVE_TIERS), ["/?priorities=P1"]);
      fireEvent.click(await screen.findByRole("button", { name: countName("P3 violated") }));
      expect((await drilledSearch(router)).getAll("priorities")).toEqual(["P3"]);
    });

    it("sends none only from the No priority row", async () => {
      const router = renderDashboardPage(fetchMockFor(FIVE_TIERS), ["/?priorities=P1"]);
      fireEvent.click(await screen.findByRole("button", { name: countName("No priority no sla") }));
      expect((await drilledSearch(router)).getAll("priorities")).toEqual(["none"]);
    });

    it("emphasises the header-filtered tier's row and dims the others", async () => {
      renderDashboardPage(fetchMockFor(FIVE_TIERS), ["/?priorities=P1"]);
      await screen.findByRole("button", { name: countName("P1 violated") });
      expect(screen.getByTitle("P1").getAttribute("aria-current")).toBe("true");
      expect(screen.getByTitle("P3").getAttribute("aria-current")).toBeNull();
    });
  });

  describe("tiers without counts", () => {
    it("still renders a matrix row for a tier in the options that has no byPriority row, with zeros", async () => {
      const base = fetchMockFor(FIVE_TIERS);
      const overview = makeOverview(FIVE_TIERS);
      overview.byPriority = overview.byPriority.filter((r) => r.priority !== "P3");
      const fetchMock = vi.fn((input: RequestInfo | URL) =>
        new URL(String(input)).pathname.endsWith("/overview") ? Promise.resolve(jsonResponse(overview)) : base(input),
      );
      renderDashboardPage(fetchMock);

      expect(await screen.findByTitle("P3")).toBeInTheDocument();
      expect(document.querySelector('[data-cell="P3 violated"]')?.textContent).toBe("0");
    });
  });

  describe("trend chart", () => {
    it("is dimmed and marked busy while a new clock's series is pending, instead of showing old lines as current", async () => {
      let resolveSeries: ((r: Response) => void) | undefined;
      const base = fetchMockFor(FIVE_TIERS);
      const fetchMock = vi.fn((input: RequestInfo | URL) => {
        const url = new URL(String(input));
        if (url.pathname.endsWith("/timeseries") && url.searchParams.get("clock") === "acknowledgement") {
          return new Promise<Response>((resolve) => {
            resolveSeries = resolve;
          });
        }
        return base(input);
      });
      renderDashboardPage(fetchMock);
      await screen.findByRole("button", { name: "Filter dashboard to P4" });
      expect(document.querySelector('[aria-busy="true"]')).toBeNull();

      fireEvent.click(within(screen.getByRole("group", { name: "Trend SLA clock" })).getByRole("button", { name: "Acknowledgement" }));

      await waitFor(() => expect(document.querySelector('[aria-busy="true"]')).not.toBeNull());
      resolveSeries?.(jsonResponse(makeTimeseries(FIVE_TIERS)));
      await waitFor(() => expect(document.querySelector('[aria-busy="true"]')).toBeNull());
    });
  });

  describe("all clear", () => {
    const zeroed = (): Overview => {
      const overview = makeOverview(FIVE_TIERS);
      for (const row of overview.byProduct) {
        row.sla.acknowledgement.onTrack = 0;
        row.sla.acknowledgement.paused = 0;
      }
      for (const clock of ["acknowledgement", "resolution"] as const) {
        overview.hero.violated[clock] = { n: 0, delta: 0, spark: [] };
        overview.hero.atRisk[clock] = { n: 0, delta: 0, spark: [] };
      }
      return overview;
    };

    it("shows the banner, mentioning violated and at risk only, when both are zero on both clocks", async () => {
      const base = fetchMockFor(FIVE_TIERS);
      const fetchMock = vi.fn((input: RequestInfo | URL) =>
        new URL(String(input)).pathname.endsWith("/overview") ? Promise.resolve(jsonResponse(zeroed())) : base(input),
      );
      renderDashboardPage(fetchMock);

      expect(await screen.findByText("Violated and at risk are at zero.")).toBeInTheDocument();
      expect(screen.queryByText(/CS/)).not.toBeInTheDocument();
    });

    it("qualifies the banner when a header filter is active, since the counts are scoped to it", async () => {
      const base = fetchMockFor(FIVE_TIERS);
      const fetchMock = vi.fn((input: RequestInfo | URL) =>
        new URL(String(input)).pathname.endsWith("/overview") ? Promise.resolve(jsonResponse(zeroed())) : base(input),
      );
      renderDashboardPage(fetchMock, ["/?priorities=P1"]);

      expect(await screen.findByText(/within SLA across every area for the selected filters/)).toBeInTheDocument();
    });

    it("shows the strip's single muted line when nothing is awaiting acknowledgement", async () => {
      const base = fetchMockFor(FIVE_TIERS);
      const fetchMock = vi.fn((input: RequestInfo | URL) =>
        new URL(String(input)).pathname.endsWith("/overview") ? Promise.resolve(jsonResponse(zeroed())) : base(input),
      );
      renderDashboardPage(fetchMock);

      const strip = await screen.findByRole("region", { name: "Acknowledgement" });
      expect(within(strip).getByText("No open issues awaiting acknowledgement")).toBeInTheDocument();
      expect(within(strip).queryByRole("button")).not.toBeInTheDocument();
    });

    it("hides the banner when either clock has a violated or at-risk item", async () => {
      renderDashboardPage(fetchMockFor(FIVE_TIERS));
      await screen.findByRole("button", { name: countName("P4 violated") });
      expect(screen.queryByText("Violated and at risk are at zero.")).not.toBeInTheDocument();
    });
  });
});
