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

import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { CaseRouteOverrideProvider } from "@context/case-tabs/CaseRouteOverrideContext";
import { MemoryRouter, Route, Routes, useLocation } from "react-router";
import { beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";

const getMock = vi.fn();
const postMock = vi.fn();
const metaMock = vi.fn();
const draftMock = vi.fn();

const accessMock = vi.fn();
vi.mock("@context/current-user/usePortalAccess", () => ({
  usePortalAccess: () => accessMock(),
}));
vi.mock("@hooks/useLogger", () => ({
  useLogger: () => ({ warn: vi.fn(), error: vi.fn(), info: vi.fn(), debug: vi.fn() }),
}));
vi.mock("@context/error-banner/ErrorBannerContext", () => ({
  useErrorBanner: () => ({ showError: vi.fn(), clearError: vi.fn(), showErrorBanner: vi.fn() }),
}));
beforeAll(() => {
  if (!Range.prototype.getBoundingClientRect) {
    Range.prototype.getBoundingClientRect = () =>
      ({ x: 0, y: 0, width: 0, height: 0, top: 0, left: 0, right: 0, bottom: 0 }) as DOMRect;
  }
  if (!Range.prototype.getClientRects) {
    Range.prototype.getClientRects = () => [] as unknown as DOMRectList;
  }
});
vi.mock("@features/csm-cases/api/useResolvedInlineImageHtml", () => ({
  useResolvedInlineImageHtml: vi.fn((html: string) => ({ resolvedHtml: html, isLoading: false })),
}));
vi.mock("@context/current-user/CurrentUserContext", () => ({
  useCurrentUser: () => ({ user: undefined, isLoading: false, isError: false, error: null }),
}));
vi.mock("@api/backend/client", () => ({
  useBackendApi: () => ({
    // The detail and the GitHub content are separate endpoints; `getMock` answers both with one
    // combined object (see `routeProductGet`) or, for the content, a body of its own.
    get: async (url: string, ...rest: unknown[]) => routeProductGet(url, await getMock(url, ...rest)),
    post: postMock,
  }),
}));
vi.mock("@features/case-tabs/hooks/useReportCaseTabMeta", () => ({
  useReportCaseTabMeta: (...args: unknown[]) => metaMock(...args),
}));
vi.mock("@features/case-tabs/hooks/useReportCaseTabDraft", () => ({
  useReportCaseTabDraft: (...args: unknown[]) => draftMock(...args),
}));

const scrollMock = vi.fn();
vi.mock("@features/csm-cases/utils/permalinkScroll", () => ({
  scrollToFragmentWithRetry: (...args: unknown[]) => scrollMock(...args),
}));

const caseDetailMock = vi.fn();
vi.mock("@features/csm-cases/api/useGetCsmCaseDetail", () => ({
  useGetCsmCaseDetail: (id: string | undefined) => caseDetailMock(id),
}));
vi.mock("@features/csm-cases/components/RaiseProductDiscussionDialog", () => ({
  RaiseProductDiscussionDialog: (props: { caseId: string; open: boolean; initialValues?: unknown }) =>
    props.open ? (
      <div data-testid="raise-probe" data-case-id={props.caseId}>
        {JSON.stringify(props.initialValues)}
      </div>
    ) : null,
}));

import ProductDiscussionDetailPage from "@features/csm-cases/pages/ProductDiscussionDetailPage";
import { routeProductGet } from "@features/csm-cases/testing/productDiscussionApi";

function detail(over: Record<string, unknown> = {}) {
  return {
    id: "wi-1",
    number: "PD0000001",
    title: "Login fails",
    github: {
      owner: "wso2",
      repository: "product-is",
      issueNumber: 12,
      htmlUrl: "https://github.com/wso2/product-is/issues/12",
      state: "OPEN",
    },
    boardStatus: "WAITING_ON_CS",
    linkState: "ACTIVE",
    conversation: [],
    statusHistory: [],
    commands: [],
    ...over,
  };
}

function BackTarget() {
  const location = useLocation();
  return (
    <div data-testid="back-target">
      {location.pathname}
      <span data-testid="back-state">{JSON.stringify(location.state)}</span>
    </div>
  );
}

function SearchProbe() {
  const location = useLocation();
  return <div data-testid="search">{location.search}</div>;
}

function renderPage(state: unknown = { from: "/dashboard/product-discussions" }, search = "", hash = "") {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return { qc, ...render(
    <QueryClientProvider client={qc}>
      <MemoryRouter initialEntries={[{ pathname: "/product-discussions/wi-1", search, hash, state }]}>
        <SearchProbe />
        <Routes>
          <Route path="/product-discussions/:id" element={<ProductDiscussionDetailPage />} />
          <Route path="*" element={<BackTarget />} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  ) };
}

/** The description card around a rendered body: the nearest ancestor holding the "Discussion description" chip. */
function descriptionCardOf(body: HTMLElement): HTMLElement {
  let el: HTMLElement = body;
  while (el.parentElement && within(el).queryAllByText("Discussion description").length === 0) el = el.parentElement;
  return el;
}

/** The content is requested after the detail has loaded: wait until it has arrived. */
async function contentLoaded() {
  await waitFor(() => expect(screen.queryByTestId("discussion-content-loading")).toBeNull());
}

const OPEN_COMPOSER = /Comment on the GitHub discussion/;

/** Opens the collapsed composer and switches to the Markdown source textarea. */
async function openComposerSource(): Promise<HTMLElement> {
  fireEvent.click(await screen.findByRole("button", { name: OPEN_COMPOSER }));
  fireEvent.click(screen.getByRole("switch", { name: "Markdown source" }));
  return screen.getByRole("textbox", { name: "Markdown source" });
}

describe("ProductDiscussionDetailPage", () => {
  beforeEach(() => {
    getMock.mockReset();
    postMock.mockReset();
    metaMock.mockReset();
    draftMock.mockReset();
    accessMock.mockReset();
    accessMock.mockReturnValue({ canWrite: true });
    postMock.mockResolvedValue({ slas: [], total: 0 });
    caseDetailMock.mockReset();
    caseDetailMock.mockReturnValue({ data: { state: "work_in_progress", workState: "ongoing" }, isPending: false });
  });

  it("shows a loading skeleton first", () => {
    getMock.mockReturnValue(new Promise(() => {}));
    renderPage();
    expect(screen.queryByText("Login fails")).toBeNull();
    expect(screen.getByRole("button", { name: "Back" })).toBeInTheDocument();
  });

  it("shows an error with Retry that refetches", async () => {
    getMock.mockRejectedValue(Object.assign(new Error("boom"), { status: 500 }));
    renderPage();
    expect(await screen.findByText("Could not load this product discussion.")).toBeInTheDocument();
    const calls = getMock.mock.calls.length;
    getMock.mockResolvedValue(detail());
    fireEvent.click(screen.getByRole("button", { name: /retry/i }));
    expect(await screen.findByText("Login fails")).toBeInTheDocument();
    expect(getMock.mock.calls.length).toBeGreaterThan(calls);
  });

  it("keeps the loaded page and shows a refresh notice when a refetch fails", async () => {
    getMock.mockResolvedValue(detail());
    const { qc } = renderPage();
    await screen.findByText("Login fails");
    fireEvent.change(await openComposerSource(), { target: { value: "my draft" } });
    getMock.mockRejectedValue(Object.assign(new Error("boom"), { status: 500 }));
    await qc.invalidateQueries({ queryKey: ["csm-product-work-item", "wi-1"] });
    expect(await screen.findByText(/Could not refresh this product discussion/)).toBeInTheDocument();
    expect(screen.getByText("Login fails")).toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: "Markdown source" })).toHaveValue("my draft");
    expect(screen.queryByText("Could not load this product discussion.")).toBeNull();
    getMock.mockResolvedValue(detail());
    fireEvent.click(screen.getByRole("button", { name: /retry/i }));
    await waitFor(() => expect(screen.queryByText(/Could not refresh this product discussion/)).toBeNull());
  });

  it("shows a not-found state when the issue no longer exists", async () => {
    getMock.mockResolvedValue(null);
    renderPage();
    expect(await screen.findByText("This product discussion was not found.")).toBeInTheDocument();
  });

  it("reports repo#number as the tab label, with the PD number and title", async () => {
    getMock.mockResolvedValue(detail());
    renderPage();
    await screen.findByText("Login fails");
    expect(metaMock).toHaveBeenLastCalledWith("wi-1", {
      label: "product-is#12",
      internalId: "PD0000001",
      subject: "Login fails",
    });
    expect(screen.getByText("PD0000001")).toBeInTheDocument();
  });

  it("renders comment bodies as sanitized Markdown, never as live script or handlers", async () => {
    getMock.mockResolvedValue(
      detail({
        conversation: [
          {
            id: "c1",
            author: "alice",
            body: "## Title\n\n- a\n\n<script>window.__pwned = 1</script>\n\n<img src=x onerror=\"window.__pwned = 2\">",
            createdOn: "2026-01-01T00:00:00Z",
            origin: "GITHUB",
          },
        ],
      }),
    );
    const { container } = renderPage();
    await waitFor(() => expect(container.querySelector("h2")).toHaveTextContent("Title"));
    expect(container.querySelector("li")).toHaveTextContent("a");
    expect(container.querySelector("script")).toBeNull();
    expect(container.querySelector("img")).toBeNull();
    expect(container.querySelector("[onerror]")).toBeNull();
    expect((window as unknown as { __pwned?: number }).__pwned).toBeUndefined();
  });

  it("links to GitHub safely", async () => {
    getMock.mockResolvedValue(detail());
    renderPage();
    const link = await screen.findByRole("link", { name: "Git issue wso2/product-is#12 on GitHub" });
    expect(link).toHaveAttribute("href", "https://github.com/wso2/product-is/issues/12");
    expect(link).toHaveAttribute("target", "_blank");
    expect(link).toHaveAttribute("rel", "noopener noreferrer");
  });

  it("shows the SLA as the one row of the SLA table, and the status history under the timeline", async () => {
    getMock.mockResolvedValue(
      detail({
        priority: "P2",
        sla: {
          state: "BREACHED",
          budgetSeconds: 86400,
          consumedSeconds: 90000,
          remainingSeconds: 0,
          percentage: 104,
          running: true,
          policyName: "P2 resolution",
          startOn: "2026-01-01T00:00:00Z",
          endOn: null,
        },
        statusHistory: [
          { id: "s1", fromStatus: "OPEN", toStatus: "IN_PROGRESS", occurredOn: "2026-01-02T00:00:00Z", source: "WEBHOOK" },
        ],
      }),
    );
    renderPage(undefined, "?tab=sla");
    const row = await screen.findByRole("row", { name: "P2 resolution 100% elapsed" });
    expect(within(row).getByText("P2 resolution")).toBeInTheDocument();
    expect(within(row).getByText("Breached")).toBeInTheDocument();
    expect(within(row).getByText("25 Hours")).toBeInTheDocument();
    expect(within(row).getByText("104%")).toBeInTheDocument();
    expect(screen.getByText("1 total")).toBeInTheDocument();
    // the search endpoint never holds a product discussion's clock: it is not asked
    expect(postMock).not.toHaveBeenCalled();
    expect(screen.queryByRole("button", { name: "Show details" })).toBeNull();
    expect(
      within(screen.getByLabelText("Status timeline")).getByRole("button", { name: /Open → In progress/ }),
    ).toBeInTheDocument();
  });

  it("shows a MET clock as a Completed row with its stop time", async () => {
    getMock.mockResolvedValue(
      detail({
        priority: "P2",
        sla: {
          state: "MET", budgetSeconds: 86400, consumedSeconds: 3600, remainingSeconds: 82800, percentage: 4, running: false,
          startOn: "2026-01-01T00:00:00Z", endOn: "2026-01-03T00:00:00Z",
        },
      }),
    );
    renderPage(undefined, "?tab=sla");
    const row = await screen.findByRole("row", { name: "Resolution 4% elapsed" });
    const cells = within(row).getAllByRole("cell");
    expect(within(row).getByText("Completed")).toBeInTheDocument();
    // Start time and Stop time are the last two columns
    expect(cells[5]).not.toHaveTextContent("—");
    expect(cells[6]).not.toHaveTextContent("—");
  });

  it("shows a PAUSED clock as a Paused row with no stop time", async () => {
    getMock.mockResolvedValue(
      detail({
        priority: "P2",
        sla: {
          state: "PAUSED", budgetSeconds: 86400, consumedSeconds: 7200, remainingSeconds: 79200, percentage: 8, running: false,
          pausedSince: "2026-01-02T00:00:00Z", startOn: "2026-01-01T00:00:00Z", endOn: null,
        },
      }),
    );
    renderPage(undefined, "?tab=sla");
    const row = await screen.findByRole("row", { name: "Resolution 8% elapsed" });
    const cells = within(row).getAllByRole("cell");
    expect(within(row).getByText("Paused")).toBeInTheDocument();
    expect(cells[5]).not.toHaveTextContent("—");
    expect(cells[6]).toHaveTextContent("—");
  });

  describe("SLA standings", () => {
    const clock = (over: Record<string, unknown> = {}) => ({
      state: "OK", budgetSeconds: 86400, consumedSeconds: 600, remainingSeconds: 85800, percentage: 1,
      running: true, ...over,
    });
    const none = clock({ state: "NONE", budgetSeconds: 0, consumedSeconds: 0, remainingSeconds: 0, percentage: 0, running: false });
    const ack = (over: Record<string, unknown> = {}) =>
      clock({ budgetSeconds: 28800, consumedSeconds: 1200, remainingSeconds: 27600, policyName: "P1 Acknowledgement", schedule: "CS 24x7", ...over });
    const res = (over: Record<string, unknown> = {}) =>
      clock({ policyName: "P1 Resolution", schedule: "CS 12x5 IST", ...over });

    it("shows the clocks only as table rows for P1, with no per-clock sections", async () => {
      getMock.mockResolvedValue(detail({ priority: "P1", responseSla: ack(), sla: res() }));
      renderPage(undefined, "?tab=sla");
      await screen.findByRole("row", { name: "P1 Acknowledgement 1% elapsed" });
      expect(screen.getByRole("row", { name: "P1 Resolution 1% elapsed" })).toBeInTheDocument();
      expect(screen.getByText("2 total")).toBeInTheDocument();
      expect(screen.queryByRole("region", { name: /Acknowledgement|Response|Resolution/ })).toBeNull();
      expect(screen.getByRole("tab", { name: "SLAs (2)" })).toBeInTheDocument();
    });

    it("shows only the Response row for P0, with no extra line about the resolution SLA", async () => {
      getMock.mockResolvedValue(
        detail({ priority: "P0", responseSla: ack({ budgetSeconds: 3600, remainingSeconds: 3000, policyName: "P0 Response" }), sla: none }),
      );
      renderPage(undefined, "?tab=sla");
      await screen.findByRole("row", { name: "P0 Response 1% elapsed" });
      expect(screen.queryByText(/No resolution SLA/)).toBeNull();
      expect(screen.queryByRole("region", { name: /Acknowledgement|Response|Resolution/ })).toBeNull();
      expect(screen.getByText("1 total")).toBeInTheDocument();
    });

    it("shows one line, no table and a bare tab for a blank priority even with clocks in the payload", async () => {
      getMock.mockResolvedValue(detail({ sla: res(), responseSla: ack() }));
      renderPage(undefined, "?tab=sla");
      expect(await screen.findByText("No SLA (no priority)")).toBeInTheDocument();
      expect(screen.queryByRole("region", { name: /Acknowledgement|Response|Resolution/ })).toBeNull();
      expect(screen.queryByText(/total$/)).toBeNull();
      expect(screen.queryByText("No SLAs on this product discussion.")).toBeNull();
      expect(screen.getByRole("tab", { name: "SLAs" })).toBeInTheDocument();
    });

    it("shows no SLA for an unrecognised priority", async () => {
      getMock.mockResolvedValue(detail({ priority: "Priority/Whatever", sla: none, responseSla: none }));
      renderPage(undefined, "?tab=sla");
      expect(await screen.findByText("No SLA (unrecognised priority: Priority/Whatever)")).toBeInTheDocument();
      expect(screen.queryByRole("region", { name: /Acknowledgement|Response|Resolution/ })).toBeNull();
      expect(screen.queryByText(/total$/)).toBeNull();
    });

    it("still gives standings to a lowercase padded priority", async () => {
      getMock.mockResolvedValue(detail({ priority: " p1 ", responseSla: ack(), sla: res() }));
      renderPage(undefined, "?tab=sla");
      expect(await screen.findByRole("row", { name: "P1 Acknowledgement 1% elapsed" })).toBeInTheDocument();
      expect(screen.getByRole("row", { name: "P1 Resolution 1% elapsed" })).toBeInTheDocument();
    });

    it("shows a Met acknowledgement while Resolution runs", async () => {
      getMock.mockResolvedValue(
        detail({
          priority: "P2",
          responseSla: ack({ state: "MET", running: false, endOn: "2026-01-02T00:00:00Z" }),
          sla: res(),
        }),
      );
      renderPage(undefined, "?tab=sla");
      const ackRow = await screen.findByRole("row", { name: /P1 Acknowledgement/ });
      const resRow = screen.getByRole("row", { name: /P1 Resolution/ });
      expect(within(ackRow).getByText("Completed")).toBeInTheDocument();
      expect(within(resRow).queryByText("Completed")).toBeNull();
    });

    it("shows only the resolution row when responseSla is absent", async () => {
      getMock.mockResolvedValue(detail({ priority: "P1", sla: res() }));
      renderPage(undefined, "?tab=sla");
      expect(await screen.findByRole("row", { name: "P1 Resolution 1% elapsed" })).toBeInTheDocument();
      expect(screen.queryByRole("row", { name: /Acknowledgement/ })).toBeNull();
      expect(screen.getByText("1 total")).toBeInTheDocument();
    });
  });

  it("shows the empty SLA state without a clock", async () => {
    getMock.mockResolvedValue(detail({ priority: "P2", sla: { state: "NONE", budgetSeconds: 0, consumedSeconds: 0, remainingSeconds: 0, percentage: 0, running: false } }));
    renderPage(undefined, "?tab=sla");
    expect(await screen.findByText("No SLAs on this product discussion.")).toBeInTheDocument();
    expect(screen.getByText("0 total")).toBeInTheDocument();
  });

  it("refreshes the SLA by refetching the product discussion", async () => {
    getMock.mockResolvedValue(detail({ priority: "P2", sla: { state: "OK", budgetSeconds: 86400, consumedSeconds: 600, remainingSeconds: 85800, percentage: 1, running: true } }));
    renderPage(undefined, "?tab=sla");
    await screen.findByRole("row", { name: "Resolution 1% elapsed" });
    const calls = getMock.mock.calls.length;
    fireEvent.click(screen.getByRole("button", { name: "Refresh SLAs" }));
    await waitFor(() => expect(getMock.mock.calls.length).toBeGreaterThan(calls));
  });

  it("keeps the non-standard column hint in the header", async () => {
    getMock.mockResolvedValue(
      detail({ boardStatus: "OTHER", boardStatusRaw: "Needs triage", nonStandardColumn: true }),
    );
    renderPage();
    expect(await screen.findByText("Non-standard board column: Needs triage")).toBeInTheDocument();
  });

  it("reports an unsent comment draft to the tab", async () => {
    getMock.mockResolvedValue(detail());
    renderPage();
    await screen.findByText("Login fails");
    expect(draftMock).toHaveBeenLastCalledWith("wi-1", false);
    const box = await openComposerSource();
    expect(draftMock).toHaveBeenLastCalledWith("wi-1", true);
    fireEvent.change(box, { target: { value: "hello" } });
    expect(draftMock).toHaveBeenLastCalledWith("wi-1", true);
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    expect(draftMock).toHaveBeenLastCalledWith("wi-1", false);
  });

  it("stops reporting a draft once the composer is gone (link no longer active)", async () => {
    getMock.mockResolvedValue(detail());
    const { qc } = renderPage();
    fireEvent.change(await openComposerSource(), { target: { value: "hello" } });
    expect(draftMock).toHaveBeenLastCalledWith("wi-1", true);
    getMock.mockResolvedValue(detail({ linkState: "INACCESSIBLE" }));
    await qc.invalidateQueries();
    await waitFor(() => expect(screen.queryByRole("textbox", { name: "Markdown source" })).toBeNull());
    expect(draftMock).toHaveBeenLastCalledWith("wi-1", false);
  });

  it("Back goes to the page the user came from", async () => {
    getMock.mockResolvedValue(detail());
    renderPage();
    await screen.findByText("Login fails");
    fireEvent.click(screen.getByRole("button", { name: "Back" }));
    expect(await screen.findByTestId("back-target")).toHaveTextContent("/dashboard/product-discussions");
  });

  it("inside a case tab: the id and Back target come from the override, Back uses the real router with parentState", async () => {
    getMock.mockResolvedValue(detail());
    const overrideNavigate = vi.fn();
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(
      <QueryClientProvider client={qc}>
        <MemoryRouter initialEntries={["/cases/case-9"]}>
          <Routes>
            <Route
              path="/cases/:caseId"
              element={
                <CaseRouteOverrideProvider
                  value={{
                    caseId: "wi-1",
                    kind: "product_discussion",
                    pathname: "/product-discussions/wi-1",
                    search: "",
                    hash: "",
                    state: { from: "/dashboard/product-discussions", parentState: { from: "/customers/projects/p1" } },
                    navigate: overrideNavigate,
                  }}
                >
                  <ProductDiscussionDetailPage />
                </CaseRouteOverrideProvider>
              }
            />
            <Route path="*" element={<BackTarget />} />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    );
    await screen.findByText("Login fails");
    expect(getMock).toHaveBeenCalledWith("/product-work-items/wi-1");
    fireEvent.click(screen.getByRole("button", { name: "Back" }));
    expect(await screen.findByTestId("back-target")).toHaveTextContent("/dashboard/product-discussions");
    expect(JSON.parse(screen.getByTestId("back-state").textContent ?? "")).toEqual({
      from: "/customers/projects/p1",
    });
    expect(overrideNavigate).not.toHaveBeenCalled();
  });

  it("Back falls back to /cases without a state", async () => {
    getMock.mockResolvedValue(detail());
    renderPage(null);
    await screen.findByText("Login fails");
    fireEvent.click(screen.getByRole("button", { name: "Back" }));
    expect(await screen.findByTestId("back-target")).toHaveTextContent("/cases");
  });
  describe("header", () => {
    it("shows the id line, chips and title in the case page's order", async () => {
      getMock.mockResolvedValue(
        detail({ priority: "P1", category: "Type/Incident", boardStatus: "WAITING_ON_PRODUCT_TEAM" }),
      );
      renderPage();
      const title = await screen.findByRole("heading", { name: "Login fails" });
      const idLine = screen.getByText("product-is#12").closest("h6") as HTMLElement;
      expect(idLine).toHaveTextContent("PD0000001/product-is#12");
      expect(screen.getByText("Product Discussion")).toBeInTheDocument();
      expect(screen.getAllByText("P1 (High)")[0]).toBeInTheDocument();
      expect(screen.getByText("Waiting on product team")).toBeInTheDocument();
      // the category chip only: the Overview has no Category cell any more
      expect(screen.getAllByText("Type/Incident")).toHaveLength(1);
      // id line above chips above the title
      expect(idLine.compareDocumentPosition(screen.getByText("Product Discussion")) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
      expect(screen.getAllByText("P1 (High)")[0].compareDocumentPosition(title) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    });

    it("renders no priority chip for a whitespace-only priority", async () => {
      getMock.mockResolvedValue(detail({ priority: "  " }));
      const { container } = renderPage();
      await screen.findByRole("heading", { name: "Login fails" });
      const labels = Array.from(container.querySelectorAll(".MuiChip-label")).map((el) => el.textContent ?? "");
      expect(labels.filter((t) => t.trim() === "")).toEqual([]);
      expect(screen.getByText("Product Discussion")).toBeInTheDocument();
    });

    it("notes a link that is no longer active", async () => {
      getMock.mockResolvedValue(detail({ linkState: "DELETED" }));
      renderPage();
      expect(await screen.findByText("Deleted on GitHub")).toBeInTheDocument();
    });
  });

  describe("overview", () => {
    const issueInfo = {
      product: "wso2is-6.1.0",
      updateLevel: "U12",
      wso2CaseId: "WSO2-1",
      caseNumber: "CS0001",
      publicGitIssue: null,
      abtTeam: "ABT-Info",
      openedBy: "gh-alice",
    };

    function cell(label: string): HTMLElement {
      return screen.getByText(label).parentElement as HTMLElement;
    }

    it("fills the cells from issueInfo and the item, splitting product and version", async () => {
      getMock.mockResolvedValue(
        detail({
          issueInfo,
          category: "Type/Incident",
          openedByEmail: "alice@example.com",
          createdOn: "2026-01-01T00:00:00Z",
          lastSyncedOn: "2026-01-03T00:00:00Z",
          case: { id: "case-9", number: "CS0009" },
        }),
      );
      renderPage();
      await screen.findByText("Login fails");
      await contentLoaded();
      expect(cell("Product")).toHaveTextContent("wso2is");
      expect(cell("Product version")).toHaveTextContent("6.1.0");
      expect(cell("Update level")).toHaveTextContent("U12");
      expect(cell("Git Issue")).toHaveTextContent("wso2/product-is#12");
      expect(within(cell("Git Issue")).getByRole("link", { name: "Git issue wso2/product-is#12 on GitHub" })).toHaveAttribute(
        "href",
        "https://github.com/wso2/product-is/issues/12",
      );
      expect(cell("Created by")).toHaveTextContent("alice@example.com");
      // ABT team, Category and Priority are header chips, not Overview cells
      expect(screen.queryByText("ABT team")).toBeNull();
      expect(screen.queryByText("Category")).toBeNull();
      expect(screen.queryByText("Priority")).toBeNull();
      expect(cell("Created on")).not.toHaveTextContent("—");
      expect(cell("Last synced")).not.toHaveTextContent("—");
      const link = within(cell("Linked cases (1)")).getByRole("link", { name: "CS0009" });
      expect(link).toHaveAttribute("href", "/cases/case-9");
    });

    it("falls back to issueInfo for created-by", async () => {
      getMock.mockResolvedValue(detail({ issueInfo }));
      renderPage();
      await screen.findByText("Login fails");
      await contentLoaded();
      expect(cell("Created by")).toHaveTextContent("gh-alice");
    });

    it("takes a product label without a version as all product", async () => {
      getMock.mockResolvedValue(detail({ issueInfo: { ...issueInfo, product: "wso2is" } }));
      renderPage();
      await screen.findByText("Login fails");
      await contentLoaded();
      expect(cell("Product")).toHaveTextContent("wso2is");
      expect(cell("Product version")).toHaveTextContent("—");
    });

    it("shows dashes when issueInfo and the optional fields are absent (older backend)", async () => {
      getMock.mockResolvedValue(detail());
      renderPage();
      await screen.findByText("Login fails");
      await contentLoaded();
      for (const label of [
        "Product",
        "Product version",
        "Update level",
        "Created by",
        "Created on",
        "Linked cases (0)",
        "Last synced",
      ]) {
        expect(cell(label)).toHaveTextContent("—");
      }
    });

    it("collapses and expands", async () => {
      getMock.mockResolvedValue(detail());
      renderPage();
      await screen.findByText("Login fails");
      await contentLoaded();
      fireEvent.click(screen.getByRole("button", { name: "Hide product discussion details" }));
      expect(screen.queryByText("Update level")).toBeNull();
      fireEvent.click(screen.getByRole("button", { name: "Show product discussion details" }));
      expect(screen.getByText("Update level")).toBeInTheDocument();
    });

    it("opens the linked case through the real router with Back returning here", async () => {
      getMock.mockResolvedValue(detail({ case: { id: "case-9", number: "CS0009" } }));
      renderPage({ from: "/dashboard/product-discussions" }, "?tab=sla");
      await screen.findByText("Login fails");
      await contentLoaded();
      fireEvent.click(screen.getByRole("link", { name: "CS0009" }));
      expect(await screen.findByTestId("back-target")).toHaveTextContent("/cases/case-9");
      expect(JSON.parse(screen.getByTestId("back-state").textContent ?? "")).toEqual({
        from: "/product-discussions/wi-1?tab=sla",
        parentState: { from: "/dashboard/product-discussions" },
      });
    });
  });

  describe("description", () => {
    it("is an entry of the Activities timeline (after a later comment when newest first), rendered as sanitized Markdown", async () => {
      getMock.mockResolvedValue(
        detail({
          description: "<b>x</b> **bold**\nsecond line",
          issueInfo: { product: null, updateLevel: null, wso2CaseId: null, caseNumber: null, publicGitIssue: null, abtTeam: null, openedBy: "gh-alice" },
          createdOn: "2026-01-01T00:00:00Z",
          conversation: [
            { id: "c1", author: "bob", body: "a comment", createdOn: "2026-01-02T00:00:00Z", origin: "GITHUB" },
          ],
        }),
      );
      const { container } = renderPage();
      const body = await screen.findByText(/second line/);
      expect(body.querySelector("strong")).toHaveTextContent("bold");
      expect(container.querySelector("script")).toBeNull();
      const entry = descriptionCardOf(body);
      expect(within(entry).getByText("Discussion description")).toBeInTheDocument();
      expect(within(entry).getByText("gh-alice")).toBeInTheDocument();
      // newest first by default: the later comment comes before the description
      expect(
        screen.getByText("a comment").compareDocumentPosition(body) & Node.DOCUMENT_POSITION_FOLLOWING,
      ).toBeTruthy();
      expect(screen.getByText("2 entries")).toBeInTheDocument();
    });

    it("is labelled with the opener's email when issueInfo has no opener", async () => {
      getMock.mockResolvedValue(detail({ description: "text", openedByEmail: "alice@example.com" }));
      renderPage();
      const entry = descriptionCardOf(await screen.findByText("text"));
      expect(within(entry).getByText("alice@example.com")).toBeInTheDocument();
    });

    it.each([
      ["absent", {}],
      ["null", { description: null }],
      ["blank", { description: "  \n " }],
    ])("is hidden when %s", async (_name, over) => {
      getMock.mockResolvedValue(detail(over));
      renderPage();
      await screen.findByText("Login fails");
      await contentLoaded();
      expect(screen.queryByText("Discussion description")).toBeNull();
      expect(screen.getByText("No comments yet.")).toBeInTheDocument();
    });
  });

  describe("tabs", () => {
    it("starts on Activities and switches to SLAs and back through ?tab=", async () => {
      getMock.mockResolvedValue(detail());
      renderPage();
      await screen.findByText("Login fails");
      expect(screen.getByRole("tab", { name: "Activities" })).toHaveAttribute("aria-selected", "true");
      expect(screen.getByRole("button", { name: OPEN_COMPOSER })).toBeInTheDocument();
      expect(screen.queryByLabelText("Status timeline")).toBeNull();

      fireEvent.click(screen.getByRole("tab", { name: "SLAs" }));
      expect(await screen.findByLabelText("Status timeline")).toBeInTheDocument();
      expect(screen.getByTestId("search")).toHaveTextContent("tab=sla");
      expect(screen.getByRole("button", { name: OPEN_COMPOSER, hidden: true })).not.toBeVisible();

      fireEvent.click(screen.getByRole("tab", { name: "Activities" }));
      await waitFor(() => expect(screen.getByRole("button", { name: OPEN_COMPOSER })).toBeVisible());
      expect(screen.getByTestId("search")).toHaveTextContent("tab=activities");
    });

    it("opens on the tab named in the URL and ignores an unknown one", async () => {
      getMock.mockResolvedValue(detail());
      const first = renderPage(undefined, "?tab=sla");
      expect(await screen.findByLabelText("Status timeline")).toBeInTheDocument();
      first.unmount();
      renderPage(undefined, "?tab=nope");
      expect(await screen.findByRole("button", { name: OPEN_COMPOSER })).toBeInTheDocument();
    });

    it("inside a case tab, a tab switch goes through the override and stays in that tab", async () => {
      getMock.mockResolvedValue(detail());
      const overrideNavigate = vi.fn();
      const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
      render(
        <QueryClientProvider client={qc}>
          <MemoryRouter initialEntries={["/cases/case-9"]}>
            <Routes>
              <Route
                path="/cases/:caseId"
                element={
                  <CaseRouteOverrideProvider
                    value={{
                      caseId: "wi-1",
                      kind: "product_discussion",
                      pathname: "/product-discussions/wi-1",
                      search: "",
                      hash: "",
                      state: { from: "/dashboard/product-discussions" },
                      navigate: overrideNavigate,
                    }}
                  >
                    <ProductDiscussionDetailPage />
                  </CaseRouteOverrideProvider>
                }
              />
            </Routes>
          </MemoryRouter>
        </QueryClientProvider>,
      );
      await screen.findByText("Login fails");
      fireEvent.click(screen.getByRole("tab", { name: "SLAs" }));
      expect(overrideNavigate).toHaveBeenCalledWith(
        { pathname: "/product-discussions/wi-1", search: "?tab=sla", hash: "" },
        expect.objectContaining({ state: { from: "/dashboard/product-discussions" } }),
      );
    });
  });

  describe("across tabs", () => {
    it("keeps a half-written comment, and the draft flag, through a tab switch", async () => {
      getMock.mockResolvedValue(detail());
      renderPage();
      fireEvent.change(await openComposerSource(), { target: { value: "half written" } });
      expect(draftMock).toHaveBeenLastCalledWith("wi-1", true);

      fireEvent.click(screen.getByRole("tab", { name: "SLAs" }));
      expect(await screen.findByLabelText("Status timeline")).toBeInTheDocument();
      expect(draftMock).toHaveBeenLastCalledWith("wi-1", true);

      fireEvent.click(screen.getByRole("tab", { name: "Activities" }));
      await waitFor(() => expect(screen.getByRole("textbox", { name: "Markdown source" })).toBeVisible());
      expect(screen.getByRole("textbox", { name: "Markdown source" })).toHaveValue("half written");
      expect(draftMock).toHaveBeenLastCalledWith("wi-1", true);
    });

    it("shows a failed state change on the SLA tab too", async () => {
      getMock.mockResolvedValue(detail());
      postMock.mockImplementation((url: string) =>
        url.endsWith("/board-status")
          ? Promise.reject(new Error("Move refused."))
          : Promise.resolve({ slas: [], total: 0 }),
      );
      renderPage(undefined, "?tab=sla");
      await screen.findByLabelText("Status timeline");
      fireEvent.click(screen.getByRole("button", { name: "Change state" }));
      fireEvent.click(screen.getByRole("menuitem", { name: /^Waiting on Product Team/ }));
      const alert = await screen.findByRole("alert");
      expect(alert).toHaveTextContent("Move refused.");
      expect(alert).toBeVisible();
    });
  });

  describe("creator", () => {
    const info = (openedBy: string | null) => ({
      product: null, updateLevel: null, wso2CaseId: null, caseNumber: null, publicGitIssue: null, abtTeam: null, openedBy,
    });

    it("uses the same rule for the description author and Created by: email, else opener, blank falls through", async () => {
      getMock.mockResolvedValue(
        detail({ description: "text", openedByEmail: "", issueInfo: info("gh-alice") }),
      );
      renderPage();
      const entry = descriptionCardOf(await screen.findByText("text"));
      expect(within(entry).getByText("gh-alice")).toBeInTheDocument();
      expect(screen.getByText("Created by").parentElement).toHaveTextContent("gh-alice");
    });

    it("prefers the email over the opener in both places", async () => {
      getMock.mockResolvedValue(
        detail({ description: "text", openedByEmail: "alice@example.com", issueInfo: info("gh-alice") }),
      );
      renderPage();
      const entry = descriptionCardOf(await screen.findByText("text"));
      expect(within(entry).getByText("alice@example.com")).toBeInTheDocument();
      expect(screen.getByText("Created by").parentElement).toHaveTextContent("alice@example.com");
    });

    it("falls back to the description label and a dash when neither is usable", async () => {
      getMock.mockResolvedValue(detail({ description: "text", openedByEmail: " ", issueInfo: info("") }));
      renderPage();
      const entry = descriptionCardOf(await screen.findByText("text"));
      expect(within(entry).getAllByText("Discussion description").length).toBeGreaterThan(0);
      expect(screen.getByText("Created by").parentElement).toHaveTextContent("—");
    });
  });

  describe("status timeline", () => {
    const history = [
      { id: "s1", fromStatus: "OPEN", toStatus: "WAITING_ON_CS", waitsOn: "CS", occurredOn: "2026-01-02T00:00:00Z", actor: "alice", source: "WEBHOOK" },
      { id: "s2", fromStatus: "WAITING_ON_CS", toStatus: "WAITING_ON_PRODUCT_TEAM", waitsOn: "PRODUCT_TEAM", occurredOn: "2026-01-04T00:00:00Z", actor: "bob", source: "PORTAL" },
      { id: "s3", fromStatus: "WAITING_ON_PRODUCT_TEAM", toStatus: "CLOSED", waitsOn: "NOBODY", occurredOn: "2026-01-06T00:00:00Z", source: "RECONCILE" },
    ];

    it("renders a marker per event with its details in the tooltip", async () => {
      getMock.mockResolvedValue(detail({ createdOn: "2026-01-01T00:00:00Z", statusHistory: history }));
      renderPage(undefined, "?tab=sla");
      const group = await screen.findByRole("group", { name: "Status changes, oldest to newest" });
      const markers = within(group).getAllByRole("button");
      expect(markers).toHaveLength(3);
      expect(markers[0]).toHaveAccessibleName(/Open → Waiting on CS, .*GitHub webhook, alice/);

      fireEvent.mouseOver(markers[1]);
      const tip = await screen.findByRole("tooltip");
      expect(tip).toHaveTextContent("Waiting on CS → Waiting on product team");
      expect(tip).toHaveTextContent("Product team side");
      expect(tip).toHaveTextContent("Portal · bob");
      expect(tip).toHaveTextContent(/2026/);
    });

    it("lists the three sides in the legend and has no Show details list", async () => {
      getMock.mockResolvedValue(detail({ statusHistory: history }));
      renderPage(undefined, "?tab=sla");
      const card = await screen.findByLabelText("Status timeline");
      for (const label of ["Product team side", "CS side", "Closed"]) {
        expect(within(card).getByText(label)).toBeInTheDocument();
      }
      expect(within(card).queryByRole("list")).toBeNull();
      expect(screen.queryByRole("button", { name: "Show details" })).toBeNull();
      expect(
        within(card).getByRole("button", { name: /Waiting on product team → Closed/ }),
      ).toBeInTheDocument();
    });

    it("says so when there are no status changes", async () => {
      getMock.mockResolvedValue(detail());
      renderPage(undefined, "?tab=sla");
      expect(await screen.findByText("No status changes recorded.")).toBeInTheDocument();
    });
  });

  describe("composer", () => {
    const sent = {
      pendingComment: { commandId: "cmd-c", author: "Me", body: "hi", createdOn: "2026-01-02T00:00:00Z", status: "PENDING" },
      command: { id: "cmd-c", kind: "ADD_COMMENT", status: "PENDING", attempts: 0, requestedBy: "u", createdOn: "2026-01-02T00:00:00Z" },
    };

    it("sits above the activity timeline", async () => {
      getMock.mockResolvedValue(detail());
      renderPage();
      const button = await screen.findByRole("button", { name: OPEN_COMPOSER });
      const heading = screen.getByText("Activity timeline");
      expect(button.compareDocumentPosition(heading) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    });

    it("shows the blocked composer for a closed discussion", async () => {
      getMock.mockResolvedValue(detail({ github: { ...detail().github, state: "CLOSED" } }));
      renderPage();
      await screen.findByText("Login fails");
      expect(
        screen.getByText("This discussion is closed."),
      ).toBeInTheDocument();
      expect(screen.queryByRole("button", { name: OPEN_COMPOSER })).toBeNull();
    });

    it("opens the card on click, and Cancel collapses it and clears the draft", async () => {
      getMock.mockResolvedValue(detail());
      renderPage();
      fireEvent.change(await openComposerSource(), { target: { value: "draft text" } });
      expect(screen.queryByRole("button", { name: OPEN_COMPOSER })).toBeNull();
      expect(screen.getByText("Comment", { selector: "h6, .MuiTypography-subtitle2" })).toBeInTheDocument();
      fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
      expect(screen.getByRole("button", { name: OPEN_COMPOSER })).toBeInTheDocument();
      fireEvent.click(screen.getByRole("button", { name: OPEN_COMPOSER }));
      // source mode was reset too, so the editor (not the textarea) is back, empty
      expect(screen.queryByRole("textbox", { name: "Markdown source" })).toBeNull();
      fireEvent.click(screen.getByRole("switch", { name: "Markdown source" }));
      expect(screen.getByRole("textbox", { name: "Markdown source" })).toHaveValue("");
    });

    it.each([
      ["Ctrl", { ctrlKey: true }],
      ["Meta", { metaKey: true }],
    ])("%s+Enter sends the Markdown with an idempotency key", async (_n, mods) => {
      getMock.mockResolvedValue(detail());
      postMock.mockResolvedValue(sent);
      renderPage();
      const box = await openComposerSource();
      fireEvent.change(box, { target: { value: "  **hi**  " } });
      fireEvent.keyDown(box, { key: "Enter", ...mods });
      await waitFor(() =>
        expect(postMock).toHaveBeenCalledWith(
          "/product-work-items/wi-1/comments",
          { body: "**hi**" },
          expect.objectContaining({ headers: { "Idempotency-Key": expect.any(String) } }),
        ),
      );
      // collapses after a successful send
      expect(await screen.findByRole("button", { name: OPEN_COMPOSER })).toBeInTheDocument();
    });

    it("shows a failed send inside the composer, not in the page-top alert", async () => {
      getMock.mockResolvedValue(detail());
      postMock.mockRejectedValue(new Error("GitHub is unavailable."));
      renderPage();
      const box = await openComposerSource();
      fireEvent.change(box, { target: { value: "x" } });
      fireEvent.click(screen.getByRole("button", { name: "Send to GitHub" }));
      const alert = await screen.findByRole("alert");
      expect(alert).toHaveTextContent("GitHub is unavailable.");
      expect(screen.getByTestId("markdown-comment-composer")).toContainElement(alert);
      expect(screen.getAllByRole("alert")).toHaveLength(1);
      expect(screen.getByRole("textbox", { name: "Markdown source" })).toHaveValue("x");
    });

    it("tells a read-only user why there is no composer", async () => {
      accessMock.mockReturnValue({ canWrite: false });
      getMock.mockResolvedValue(detail());
      renderPage();
      expect(await screen.findByText("You have read-only access")).toBeInTheDocument();
      expect(screen.queryByRole("button", { name: OPEN_COMPOSER })).toBeNull();
    });

    it("tells the user the discussion is no longer accessible when the link is not active", async () => {
      getMock.mockResolvedValue(detail({ linkState: "INACCESSIBLE" }));
      renderPage();
      expect(
        await screen.findByText("The GitHub discussion is no longer accessible (access was lost)"),
      ).toBeInTheDocument();
      expect(screen.queryByRole("button", { name: OPEN_COMPOSER })).toBeNull();
    });
  });

  describe("activities", () => {
    it("counts the timeline in the Activities tab label, and leaves SLAs bare without a clock", async () => {
      getMock.mockResolvedValue(
        detail({
          conversation: [{ id: "c1", author: "bob", body: "hi", createdOn: "2026-01-02T00:00:00Z", origin: "GITHUB" }],
          statusHistory: [
            { id: "s1", fromStatus: "OPEN", toStatus: "IN_PROGRESS", occurredOn: "2026-01-02T00:00:00Z", source: "WEBHOOK" },
          ],
        }),
      );
      renderPage();
      expect(await screen.findByRole("tab", { name: "Activities (2)" })).toBeInTheDocument();
      expect(screen.getByRole("tab", { name: "SLAs" })).toBeInTheDocument();
    });

    it("counts the description as an entry in the Activities tab label", async () => {
      getMock.mockResolvedValue(
        detail({
          description: "text",
          conversation: [{ id: "c1", author: "bob", body: "hi", createdOn: "2026-01-02T00:00:00Z", origin: "GITHUB" }],
        }),
      );
      renderPage();
      expect(await screen.findByRole("tab", { name: "Activities (2)" })).toBeInTheDocument();
    });

    it("counts one SLA when the discussion has a clock", async () => {
      getMock.mockResolvedValue(
        detail({
          priority: "P2",
          sla: { state: "OK", budgetSeconds: 86400, consumedSeconds: 600, remainingSeconds: 85800, percentage: 1, running: true },
        }),
      );
      renderPage();
      expect(await screen.findByRole("tab", { name: "SLAs (1)" })).toBeInTheDocument();
    });

    it("marks an edited comment", async () => {
      getMock.mockResolvedValue(
        detail({
          conversation: [
            { id: "c1", author: "bob", body: "fixed", createdOn: "2026-01-02T00:00:00Z", lastEditedOn: "2026-01-03T00:00:00Z", origin: "GITHUB" },
          ],
        }),
      );
      renderPage();
      expect(await screen.findByText(/\(edited\)/)).toBeInTheDocument();
    });
  });

  describe("permalinks", () => {
    beforeEach(() => scrollMock.mockReset());

    it("opens on Activities for ?tab=sla#<commentId> and scrolls to the comment once loaded", async () => {
      getMock.mockResolvedValue(detail());
      renderPage(undefined, "?tab=sla", "#c42");
      await screen.findByText("Login fails");
      await waitFor(() => expect(screen.getByRole("tab", { name: /Activities/ })).toHaveAttribute("aria-selected", "true"));
      await waitFor(() => expect(scrollMock).toHaveBeenCalledWith("c42", expect.objectContaining({ onNotFound: expect.any(Function) })));
    });

    it("does not scroll before the item has loaded, and not at all without a fragment", async () => {
      getMock.mockResolvedValue(detail());
      renderPage(undefined, "?tab=sla");
      await screen.findByText("Login fails");
      expect(scrollMock).not.toHaveBeenCalled();
      expect(screen.getByRole("tab", { name: /SLAs/ })).toHaveAttribute("aria-selected", "true");
    });

    it("says so when the linked entry is not found", async () => {
      getMock.mockResolvedValue(detail());
      scrollMock.mockImplementation((_f: string, opts?: { onNotFound?: () => void }) => {
        opts?.onNotFound?.();
        return () => undefined;
      });
      renderPage(undefined, "", "#gone");
      expect(await screen.findByText(/Could not find the linked entry/)).toBeInTheDocument();
    });
  });

  describe("follow-up discussion", () => {
    const ORIGIN = "11111111-1111-4111-8111-111111111111";
    const OTHER = "22222222-2222-4222-8222-222222222222";
    const STRANGER = "33333333-3333-4333-8333-333333333333";
    const closed = (over: Record<string, unknown> = {}) =>
      detail({
        priority: "P2",
        github: { ...detail().github, state: "CLOSED" },
        case: { id: ORIGIN, number: "CS1" },
        linkedCases: [
          { id: ORIGIN, number: "CS1", linkSource: "CREATION", originating: true },
          { id: OTHER, number: "CS2", linkSource: "MANUAL", originating: false },
        ],
        ...over,
      });

    it("does not offer a follow-up on an open discussion", async () => {
      getMock.mockResolvedValue(detail({ case: { id: ORIGIN, number: "CS1" } }));
      renderPage({ from: `/cases/${ORIGIN}` });
      await screen.findByText("Login fails");
      expect(screen.queryByRole("button", { name: /Open follow-up discussion/ })).toBeNull();
    });

    it("raises it on the linked case the user came from, with the prefilled values", async () => {
      getMock.mockResolvedValue(closed());
      renderPage({ from: `/cases/${OTHER}?tab=product-discussions` });
      fireEvent.click(await screen.findByRole("button", { name: /Open follow-up discussion/ }));
      const probe = await screen.findByTestId("raise-probe");
      expect(probe).toHaveAttribute("data-case-id", OTHER);
      expect(JSON.parse(probe.textContent ?? "")).toMatchObject({
        issueTypeLabel: "Type/Discussion",
        title: "Follow-up: Login fails",
        priorityLevel: "Priority/Medium(P2)",
        relatedInternalIssues: [{ owner: "wso2", repository: "product-is", issueNumber: 12 }],
      });
      expect(caseDetailMock).toHaveBeenCalledWith(OTHER);
    });

    it("falls back to the originating case when the case in Back is not linked", async () => {
      getMock.mockResolvedValue(closed());
      renderPage({ from: `/cases/${STRANGER}` });
      fireEvent.click(await screen.findByRole("button", { name: /Open follow-up discussion/ }));
      expect(await screen.findByTestId("raise-probe")).toHaveAttribute("data-case-id", ORIGIN);
    });

    it("falls back to the originating case without a case in Back", async () => {
      getMock.mockResolvedValue(closed());
      renderPage({ from: "/dashboard/product-discussions" });
      fireEvent.click(await screen.findByRole("button", { name: /Open follow-up discussion/ }));
      expect(await screen.findByTestId("raise-probe")).toHaveAttribute("data-case-id", ORIGIN);
    });

    it("offers no follow-up when there is no target case", async () => {
      getMock.mockResolvedValue(closed({ case: null, linkedCases: [] }));
      renderPage({ from: "/dashboard/product-discussions" });
      await screen.findByText("Login fails");
      expect(screen.queryByRole("button", { name: /Open follow-up discussion/ })).toBeNull();
    });

    it("is disabled while the case is in a state that blocks raising", async () => {
      getMock.mockResolvedValue(closed());
      caseDetailMock.mockReturnValue({ data: { state: "closed" }, isPending: false });
      renderPage({ from: `/cases/${OTHER}` });
      expect(await screen.findByRole("button", { name: /Open follow-up discussion/ })).toBeDisabled();
    });

    it("is not offered to a read-only user", async () => {
      accessMock.mockReturnValue({ canWrite: false });
      getMock.mockResolvedValue(closed());
      renderPage({ from: `/cases/${OTHER}` });
      await screen.findByText("Login fails");
      expect(screen.queryByRole("button", { name: /Open follow-up discussion/ })).toBeNull();
    });
  });
});
