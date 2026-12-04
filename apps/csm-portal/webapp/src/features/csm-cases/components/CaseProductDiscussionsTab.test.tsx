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
import { MemoryRouter, Route, Routes, useLocation } from "react-router";
import { beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";

// Git internals is on for these tests unless a test turns it off.
const gitInternalsEnabledMock = vi.fn(() => true);
vi.mock("@config/gitInternalsConfig", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@config/gitInternalsConfig")>()),
  isGitInternalsEnabled: () => gitInternalsEnabledMock(),
}));

const getMock = vi.fn();
const postMock = vi.fn();
const accessMock = vi.fn();
const draftMock = vi.fn();
vi.mock("@features/case-tabs/hooks/useReportCaseTabDraft", () => ({
  useReportCaseTabDraft: (...args: unknown[]) => draftMock(...args),
}));
vi.mock("@context/current-user/usePortalAccess", () => ({
  usePortalAccess: () => accessMock(),
}));
vi.mock("@hooks/useLogger", () => ({
  useLogger: () => ({ warn: vi.fn(), error: vi.fn(), info: vi.fn(), debug: vi.fn() }),
}));
vi.mock("@context/error-banner/ErrorBannerContext", () => ({
  useErrorBanner: () => ({ showError: vi.fn(), clearError: vi.fn(), showErrorBanner: vi.fn() }),
}));
vi.mock("@features/csm-cases/api/useResolvedInlineImageHtml", () => ({
  useResolvedInlineImageHtml: vi.fn((html: string) => ({ resolvedHtml: html, isLoading: false })),
}));
vi.mock("@context/current-user/CurrentUserContext", () => ({
  useCurrentUser: () => ({ user: undefined, isLoading: false, isError: false, error: null }),
}));
vi.mock("@api/backend/client", () => ({
  useBackendApi: () => ({ get: getMock, post: postMock, delete: vi.fn() }),
}));
vi.mock("@features/csm-cases/components/LinkProductDiscussionDialog", () => ({
  default: (props: { caseId: string; caseNumber?: string; productName?: string }) => (
    <div data-testid="link-probe">{`${props.caseId}|${props.caseNumber}|${props.productName}`}</div>
  ),
}));
vi.mock("@features/csm-cases/components/RaiseProductDiscussionDialog", () => ({
  RaiseProductDiscussionDialog: (props: { caseId: string; open: boolean; initialValues?: unknown }) =>
    props.open ? (
      <div data-testid="raise-probe" data-case-id={props.caseId}>
        {JSON.stringify(props.initialValues)}
      </div>
    ) : null,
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

import { CaseProductDiscussionsTab } from "@features/csm-cases/components/CaseProductDiscussionsTab";
import { routeProductGet } from "@features/csm-cases/testing/productDiscussionApi";

function summary(over: Record<string, unknown> = {}) {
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
    boardStatus: "WAITING_ON_PRODUCT_TEAM",
    priority: "P2",
    lastActivityOn: "2026-01-01T00:00:00Z",
    linkState: "ACTIVE",
    ...over,
  };
}

function detail(over: Record<string, unknown> = {}) {
  return {
    ...summary(),
    conversation: [1, 2, 3, 4].map((n) => ({
      id: `c${n}`,
      author: "someone",
      authorLogin: "someone",
      origin: "GITHUB",
      body: `comment-body-${n}`,
      createdOn: `2026-02-0${n}T00:00:00Z`,
    })),
    statusHistory: [],
    commands: [],
    ...over,
  };
}

function IssuePage() {
  const location = useLocation();
  return (
    <div data-testid="issue-page">
      {location.pathname}
      <span data-testid="issue-state">{JSON.stringify(location.state)}</span>
    </div>
  );
}

function mockApi(items: unknown[], detailOver: Record<string, unknown> = {}) {
  getMock.mockImplementation((url: string) => {
    if (url === "/cases/case-1/product-work-items") return Promise.resolve({ items });
    if (url.startsWith("/product-work-items/")) return Promise.resolve(routeProductGet(url, detail(detailOver)));
    return Promise.resolve(null);
  });
}

type TabProps = Partial<React.ComponentProps<typeof CaseProductDiscussionsTab>>;

function renderTab(props: TabProps = {}, path = "/cases/case-1?tab=product-discussions") {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={qc}>
      <MemoryRouter initialEntries={[{ pathname: path.split("?")[0], search: path.includes("?") ? "?" + path.split("?")[1] : "", state: { from: "/cases" } }]}>
        <Routes>
          <Route
            path="/cases/:id"
            element={
              <CaseProductDiscussionsTab
                caseId="case-1"
                caseNumber="CS0000001"
                productName="WSO2 IS"
                canWrite
                readOnlyReason={null}
                raiseDisabledReason={null}
                onRaise={vi.fn()}
                {...props}
              />
            }
          />
          <Route path="/product-discussions/:id" element={<IssuePage />} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

describe("CaseProductDiscussionsTab", () => {
  beforeEach(() => {
    getMock.mockReset();
    postMock.mockReset();
    accessMock.mockReset();
    accessMock.mockReturnValue({ canWrite: true });
    postMock.mockResolvedValue({ slas: [], total: 0 });
  });

  it("shows a skeleton while loading", () => {
    getMock.mockReturnValue(new Promise(() => {}));
    renderTab();
    expect(screen.getByText("Discussions")).toBeInTheDocument();
    expect(screen.queryByText(/No product discussion is linked/)).toBeNull();
  });

  it("shows an error with Retry for a server error", async () => {
    getMock.mockRejectedValue(Object.assign(new Error("boom"), { status: 500 }));
    renderTab();
    expect(await screen.findByText("Could not load product discussions.")).toBeInTheDocument();
    const calls = getMock.mock.calls.length;
    mockApi([]);
    fireEvent.click(screen.getByRole("button", { name: /retry/i }));
    expect(await screen.findByText(/No product discussion is linked/)).toBeInTheDocument();
    expect(getMock.mock.calls.length).toBeGreaterThan(calls);
  });

  describe("empty state", () => {
    it("offers Raise and Link existing; Raise calls onRaise, Link opens the dialog", async () => {
      mockApi([]);
      const onRaise = vi.fn();
      renderTab({ onRaise });
      expect(await screen.findByText("No product discussion is linked to this case yet.")).toBeInTheDocument();
      fireEvent.click(screen.getByRole("button", { name: "Open product discussion" }));
      expect(onRaise).toHaveBeenCalledTimes(1);
      fireEvent.click(screen.getByRole("button", { name: "Link existing discussion" }));
      expect(screen.getByTestId("link-probe")).toHaveTextContent("case-1|CS0000001|WSO2 IS");
    });

    it("disables Raise and explains why in a tooltip", async () => {
      mockApi([]);
      const onRaise = vi.fn();
      renderTab({ onRaise, raiseDisabledReason: "Git issues can only be raised while the case is Open." });
      const raise = await screen.findByRole("button", { name: "Open product discussion" });
      expect(raise).toBeDisabled();
      fireEvent.mouseOver(raise.parentElement as HTMLElement);
      expect(await screen.findByRole("tooltip")).toHaveTextContent("Git issues can only be raised while the case is Open.");
      expect(screen.getByRole("button", { name: "Link existing discussion" })).toBeEnabled();
    });

    it("shows the read-only reason instead of the buttons", async () => {
      mockApi([]);
      renderTab({ canWrite: false, readOnlyReason: "You have read-only access." });
      expect(await screen.findByText("You have read-only access.")).toBeInTheDocument();
      expect(screen.queryByRole("button", { name: "Open product discussion" })).toBeNull();
      expect(screen.queryByRole("button", { name: "Link existing discussion" })).toBeNull();
    });
  });

  describe("one discussion", () => {
    it("shows the single card with the identifier, title, count header and no Raise button", async () => {
      mockApi([summary()]);
      renderTab();
      expect(await screen.findByText("Discussions (1)")).toBeInTheDocument();
      // The title shows from the summary first; wait for the loaded body (its header owns Change state).
      await screen.findByRole("button", { name: /Change state/ });
      expect(screen.getByText("Login fails")).toBeInTheDocument();
      const header = screen.getByTestId("product-discussion-card-header");
      expect(header).toHaveTextContent("PD0000001/product-is#12");
      // The Change state menu sits in the same header row as the identifier.
      expect(within(header).getByRole("button", { name: /Change state/ })).toBeInTheDocument();
      expect(screen.queryByRole("button", { name: /Open on GitHub/ })).toBeNull();
      expect(screen.queryByRole("link", { name: /Open on GitHub/ })).toBeNull();
      expect(screen.queryByText(/Acknowledgement/)).toBeNull();
      expect(screen.queryByText("Resolution")).toBeNull();
      expect(screen.queryByRole("button", { name: "Open product discussion" })).toBeNull();
      // With discussions present, Open and Link live only in the case's More menu.
      expect(screen.queryByRole("button", { name: "Link existing discussion" })).toBeNull();
      expect(screen.getByRole("button", { name: "Refresh discussions" })).toBeInTheDocument();
      expect(screen.queryByRole("table")).toBeNull();
    });

    it("shows only the 3 newest timeline entries, the composer and the Change state menu", async () => {
      mockApi([summary()]);
      renderTab();
      expect(await screen.findByText("comment-body-4")).toBeInTheDocument();
      expect(screen.getByText("comment-body-3")).toBeInTheDocument();
      expect(screen.getByText("comment-body-2")).toBeInTheDocument();
      expect(screen.queryByText("comment-body-1")).toBeNull();
      expect(screen.getByRole("button", { name: /Comment on the GitHub discussion/ })).toBeInTheDocument();
      expect(screen.getByRole("button", { name: /Change state/ })).toBeInTheDocument();
    });

    it("reads the GitHub content for the single card, and shows the notice with Retry when it fails", async () => {
      let fail = true;
      getMock.mockImplementation((url: string) => {
        if (url === "/cases/case-1/product-work-items") return Promise.resolve({ items: [summary()] });
        if (url.endsWith("/content")) {
          return fail ? Promise.reject(Object.assign(new Error("down"), { status: 503 })) : Promise.resolve(routeProductGet(url, detail()));
        }
        return Promise.resolve(routeProductGet(url, detail()));
      });
      renderTab();
      expect(await screen.findByText("GitHub content could not be loaded.")).toBeInTheDocument();
      // title, chips and the controls do not wait for GitHub
      expect(screen.getByText("Login fails")).toBeInTheDocument();
      expect(screen.getByRole("button", { name: /Change state/ })).toBeInTheDocument();
      expect(screen.getByRole("link", { name: "Open on GitHub" })).toHaveAttribute(
        "href",
        "https://github.com/wso2/product-is/issues/12",
      );
      fail = false;
      fireEvent.click(screen.getByRole("button", { name: "Retry" }));
      expect(await screen.findByText("comment-body-4")).toBeInTheDocument();
      expect(getMock).toHaveBeenCalledWith("/product-work-items/wi-1/content");
    });

    it("does not read the content of a discussion that is only listed in the table", async () => {
      mockApi([
        summary({ id: "wi-1", github: { ...summary().github, issueNumber: 1 } }),
        summary({ id: "wi-2", github: { ...summary().github, issueNumber: 2 } }),
      ]);
      renderTab();
      await screen.findByText("Discussions (2)");
      expect(getMock.mock.calls.filter(([u]) => String(u).includes("/content"))).toHaveLength(0);
      expect(getMock.mock.calls.filter(([u]) => String(u).startsWith("/product-work-items/"))).toHaveLength(0);
    });

    it("reports an open composer as a draft of the case tab", async () => {
      mockApi([summary()]);
      renderTab();
      fireEvent.click(await screen.findByRole("button", { name: /Comment on the GitHub discussion/ }));
      expect(draftMock).toHaveBeenLastCalledWith("case-1", true);
    });

    it("View full discussion navigates with from and parentState", async () => {
      mockApi([summary()]);
      renderTab();
      fireEvent.click(await screen.findByRole("button", { name: "View full discussion" }));
      expect(screen.getByTestId("issue-page")).toHaveTextContent("/product-discussions/wi-1");
      expect(JSON.parse(screen.getByTestId("issue-state").textContent ?? "")).toEqual({
        from: "/cases/case-1?tab=product-discussions",
        parentState: { from: "/cases" },
      });
    });

    it("hides Unlink for the originating case and offers it otherwise", async () => {
      mockApi([summary({ linkedCases: [{ id: "case-1", number: "CS1", linkSource: "CREATION", originating: true }] })]);
      const { unmount } = renderTab();
      await screen.findByText("comment-body-4");
      expect(screen.queryByRole("button", { name: "Unlink from this case" })).toBeNull();
      expect(screen.getByRole("img", { name: "Created from this case" })).toBeInTheDocument();
      unmount();
      mockApi([summary({ linkedCases: [{ id: "case-1", number: "CS1", linkSource: "MANUAL", originating: false }] })]);
      renderTab();
      const unlink = await screen.findByRole("button", { name: "Unlink from this case" });
      // Unlink sits in the header row, next to Change state.
      const header = screen.getByTestId("product-discussion-card-header");
      expect(header).toContainElement(unlink);
      expect(within(header).getByRole("button", { name: /change state/i })).toBeInTheDocument();
    });

    it("on a closed discussion the composer is replaced by a box with Raise follow-up, which opens the dialog with the prefill", async () => {
      const closedGithub = { ...summary().github, state: "CLOSED" };
      mockApi([summary({ github: closedGithub })], { github: closedGithub });
      renderTab();
      const raise = await screen.findByRole("button", { name: /Open follow-up discussion/ });
      expect(screen.queryByRole("button", { name: /Re-open/ })).toBeNull();
      fireEvent.click(raise);
      const probe = await screen.findByTestId("raise-probe");
      expect(probe).toHaveAttribute("data-case-id", "case-1");
      expect(JSON.parse(probe.textContent ?? "")).toMatchObject({
        title: "Follow-up: Login fails",
        priorityLevel: "Priority/Medium(P2)",
      });
    });

    it("keeps the follow-up dialog open when the new discussion turns the card into the table", async () => {
      const closedGithub = { ...summary().github, state: "CLOSED" };
      mockApi([summary({ github: closedGithub })], { github: closedGithub });
      renderTab();
      fireEvent.click(await screen.findByRole("button", { name: /Open follow-up discussion/ }));
      expect(await screen.findByTestId("raise-probe")).toBeInTheDocument();
      // The raise succeeded: the case's list now holds two discussions.
      mockApi(
        [
          summary({ github: closedGithub }),
          summary({ id: "wi-2", github: { ...summary().github, issueNumber: 13 } }),
        ],
        { github: closedGithub },
      );
      fireEvent.click(screen.getByRole("button", { name: /Refresh discussions/ }));
      expect(await screen.findByText("Discussions (2)")).toBeInTheDocument();
      expect(screen.getByRole("table")).toBeInTheDocument();
      expect(screen.getByTestId("raise-probe")).toHaveAttribute("data-case-id", "case-1");
    });

    it("disables the follow-up when the case does not allow raising", async () => {
      const closedGithub = { ...summary().github, state: "CLOSED" };
      mockApi([summary({ github: closedGithub })], { github: closedGithub });
      renderTab({ raiseDisabledReason: "Not now." });
      expect(await screen.findByRole("button", { name: /Open follow-up discussion/ })).toBeDisabled();
    });
  });

  describe("several discussions", () => {
    it("shows the table, open first then newest activity, and the header controls", async () => {
      mockApi([
        summary({ id: "wi-1", github: { ...summary().github, issueNumber: 1, state: "CLOSED" }, lastActivityOn: "2026-06-01T00:00:00Z" }),
        summary({ id: "wi-2", github: { ...summary().github, issueNumber: 2 }, lastActivityOn: "2026-02-01T00:00:00Z" }),
        summary({ id: "wi-3", github: { ...summary().github, issueNumber: 3 }, lastActivityOn: "2026-03-01T00:00:00Z" }),
      ]);
      renderTab();
      expect(await screen.findByText("Discussions (3)")).toBeInTheDocument();
      const rows = within(await screen.findByRole("table")).getAllByRole("row").slice(1);
      expect(rows.map((r) => within(r).getByRole("button", { name: /^Open product discussion/ }).textContent)).toEqual([
        "product-is#3",
        "product-is#2",
        "product-is#1",
      ]);
      expect(screen.queryByRole("button", { name: "Link existing discussion" })).toBeNull();
      expect(screen.queryByRole("button", { name: "Open product discussion" })).toBeNull();
      await waitFor(() => expect(screen.queryByTestId("issue-page")).toBeNull());
    });
  });
});
