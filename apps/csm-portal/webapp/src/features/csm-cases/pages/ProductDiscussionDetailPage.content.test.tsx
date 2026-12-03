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


import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter, Route, Routes } from "react-router";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";

// The thin mirror: the detail (database) and the GitHub content are separate requests.
const getMock = vi.fn();
const postMock = vi.fn();

// main has no shared test setup for the backend URL: each test file mocks the config it loads.
vi.mock("@config/apiConfig", () => ({ apiConfig: { backendUrl: "https://example.test" } }));
vi.mock("@context/current-user/usePortalAccess", () => ({
  usePortalAccess: () => ({ canWrite: true }),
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
vi.mock("@features/csm-cases/api/useGitHubAssetHtml", () => ({
  useGitHubAssetHtml: (html: string) => ({ html }),
}));
vi.mock("@context/current-user/CurrentUserContext", () => ({
  useCurrentUser: () => ({ user: undefined, isLoading: false, isError: false, error: null }),
}));
vi.mock("@api/backend/client", () => ({
  useBackendApi: () => ({ get: getMock, post: postMock }),
}));
vi.mock("@features/case-tabs/hooks/useReportCaseTabMeta", () => ({ useReportCaseTabMeta: vi.fn() }));
vi.mock("@features/case-tabs/hooks/useReportCaseTabDraft", () => ({ useReportCaseTabDraft: vi.fn() }));
vi.mock("@features/csm-cases/utils/permalinkScroll", () => ({ scrollToFragmentWithRetry: vi.fn() }));
vi.mock("@features/csm-cases/api/useGetCsmCaseDetail", () => ({
  useGetCsmCaseDetail: () => ({ data: { state: "open" }, isPending: false }),
}));

import ProductDiscussionDetailPage from "@features/csm-cases/pages/ProductDiscussionDetailPage";

const ISSUE_URL = "https://github.com/wso2/product-is/issues/12";

function cmd(over: Record<string, unknown> = {}) {
  return {
    id: "cmd-1",
    kind: "ADD_COMMENT",
    status: "PENDING",
    attempts: 0,
    requestedBy: "me@wso2.com",
    createdOn: "2026-01-02T10:00:00Z",
    ...over,
  };
}

function pending(over: Record<string, unknown> = {}) {
  return {
    commandId: "cmd-1",
    body: "my pending words",
    author: "me@wso2.com",
    createdOn: "2026-01-02T10:00:00Z",
    status: "PENDING",
    ...over,
  };
}

/** The detail body: no description, issue facts or comments. */
function detail(over: Record<string, unknown> = {}) {
  return {
    id: "wi-1",
    number: "PD0000001",
    title: "Login fails",
    github: { owner: "wso2", repository: "product-is", issueNumber: 12, htmlUrl: ISSUE_URL, state: "OPEN" },
    boardStatus: "WAITING_ON_CS",
    linkState: "ACTIVE",
    createdOn: "2026-01-01T09:00:00Z",
    pendingComments: [],
    statusHistory: [
      { id: "s1", fromStatus: "OPEN", toStatus: "IN_PROGRESS", occurredOn: "2026-01-01T11:00:00Z", source: "WEBHOOK" },
    ],
    commands: [],
    ...over,
  };
}

function ghComment(id: number, body: string, over: Record<string, unknown> = {}) {
  return {
    githubCommentId: id,
    body,
    createdOn: `2026-01-01T1${id}:00:00Z`,
    lastEditedOn: null,
    origin: "GITHUB",
    authorLogin: "octocat",
    author: null,
    commandId: null,
    ...over,
  };
}

function content(over: Record<string, unknown> = {}) {
  const conversation = (over.conversation as unknown[] | undefined) ?? [ghComment(1, "first github comment")];
  return {
    description: "the issue description",
    descriptionEditedOn: null,
    issueInfo: { product: "wso2is-6.1.0", updateLevel: "U12", wso2CaseId: null, caseNumber: null, publicGitIssue: null, abtTeam: null, openedBy: "gh-alice" },
    conversationTotal: conversation.length,
    conversationTruncated: false,
    fetchedOn: "2026-01-02T14:05:00Z",
    stale: false,
    ...over,
    conversation,
  };
}

type Handler = (url: string) => unknown;
/** Routes by URL; the handlers may return a value, a promise, or throw. */
function serve(handlers: { detail: Handler; content: Handler }) {
  getMock.mockImplementation(async (url: string) =>
    url.endsWith("/content") ? handlers.content(url) : handlers.detail(url),
  );
}
const contentCalls = () => getMock.mock.calls.filter(([url]) => String(url).endsWith("/content")).length;
const detailCalls = () => getMock.mock.calls.filter(([url]) => !String(url).endsWith("/content")).length;

function renderPage(search = "", seed?: (qc: QueryClient) => void) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  seed?.(qc);
  return {
    qc,
    ...render(
      <QueryClientProvider client={qc}>
        <MemoryRouter initialEntries={[{ pathname: "/product-discussions/wi-1", search, state: { from: "/x" } }]}>
          <Routes>
            <Route path="/product-discussions/:id" element={<ProductDiscussionDetailPage />} />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    ),
  };
}

const unavailable = () => Object.assign(new Error("GitHub is unavailable"), { status: 503 });

describe("ProductDiscussionDetailPage with the GitHub content as its own request", () => {
  beforeEach(() => {
    getMock.mockReset();
    postMock.mockReset();
    postMock.mockResolvedValue({ slas: [], total: 0 });
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it("renders the description, the issue facts and the comments from the content", async () => {
    serve({ detail: () => detail(), content: () => content() });
    renderPage();
    expect(await screen.findByText("the issue description")).toBeInTheDocument();
    expect(screen.getByText("first github comment")).toBeInTheDocument();
    expect(screen.getByText("wso2is")).toBeInTheDocument();
    expect(screen.getByText("6.1.0")).toBeInTheDocument();
    expect(screen.getByText("U12")).toBeInTheDocument();
    expect(getMock).toHaveBeenCalledWith("/product-work-items/wi-1/content");
  });

  it("shows the header, the status timeline and placeholders while the content loads", async () => {
    serve({ detail: () => detail(), content: () => new Promise(() => {}) });
    renderPage();
    expect(await screen.findByText("Login fails")).toBeInTheDocument();
    expect(screen.getAllByTestId("overview-content-placeholder").length).toBeGreaterThanOrEqual(3);
    expect(screen.getByTestId("discussion-content-loading")).toBeInTheDocument();
    expect(screen.getByTestId("discussion-status-row")).toBeInTheDocument();
    expect(screen.queryByText("No comments yet.")).toBeNull();
    expect(screen.queryByText("the issue description")).toBeNull();
  });

  describe("when GitHub cannot be reached (503)", () => {
    it("shows the notice with Retry and Open on GitHub; the rest of the page stays usable", async () => {
      let fail = true;
      serve({
        detail: () => detail({ priority: "P2" }),
        content: () => {
          if (fail) throw unavailable();
          return content();
        },
      });
      renderPage();
      expect(await screen.findByText("GitHub content could not be loaded.")).toBeInTheDocument();
      // header, actions, status timeline and the SLA tab label are all there
      expect(screen.getByText("Login fails")).toBeInTheDocument();
      expect(screen.getByRole("button", { name: /Waiting on Product Team|Change state/ })).toBeInTheDocument();
      expect(screen.getByRole("button", { name: /Comment on the GitHub discussion/ })).toBeInTheDocument();
      expect(screen.getByTestId("discussion-status-row")).toBeInTheDocument();
      expect(screen.getByRole("tab", { name: /SLAs/ })).toBeInTheDocument();
      expect(screen.queryByTestId("discussion-content-loading")).toBeNull();
      expect(screen.getByRole("link", { name: "Open on GitHub" })).toHaveAttribute("href", ISSUE_URL);
      // the issue facts show a dash, not a placeholder
      expect(screen.queryByTestId("overview-content-placeholder")).toBeNull();

      const before = contentCalls();
      fail = false;
      fireEvent.click(screen.getByRole("button", { name: "Retry" }));
      expect(await screen.findByText("the issue description")).toBeInTheDocument();
      expect(contentCalls()).toBe(before + 1);
      expect(screen.queryByText("GitHub content could not be loaded.")).toBeNull();
    });
  });

  describe("a dead link or a refusal from the server", () => {
    const refused = (status: number, errorCode: string) =>
      Object.assign(new Error("refused"), { status, payload: { errorCode } });

    it.each([
      ["INACCESSIBLE", "inaccessible"],
      ["TRANSFERRED", "transferred"],
      ["DELETED", "deleted"],
    ])("never requests the content for a %s link and shows the neutral notice", async (linkState, words) => {
      serve({ detail: () => detail({ linkState }), content: () => content() });
      renderPage();
      expect(
        await screen.findByText(
          `This discussion's GitHub issue is no longer reachable (${words}). Its description and comments cannot be shown.`,
        ),
      ).toBeInTheDocument();
      expect(screen.getByRole("link", { name: "Open on GitHub" })).toHaveAttribute("href", ISSUE_URL);
      expect(screen.queryByRole("button", { name: "Retry" })).toBeNull();
      expect(screen.queryByText("GitHub content could not be loaded.")).toBeNull();
      expect(screen.queryByTestId("discussion-content-loading")).toBeNull();
      expect(screen.queryByTestId("overview-content-placeholder")).toBeNull();
      // the refresh button does not request it either
      fireEvent.click(screen.getByRole("button", { name: "Refresh activity timeline" }));
      await act(async () => {
        await new Promise((r) => setTimeout(r, 50));
      });
      expect(contentCalls()).toBe(0);
    });

    it("link_not_active (409): the same neutral notice, with Open on GitHub and no Retry", async () => {
      serve({
        detail: () => detail(),
        content: () => {
          throw refused(409, "link_not_active");
        },
      });
      renderPage();
      expect(await screen.findByText(/no longer reachable/)).toBeInTheDocument();
      expect(screen.getByRole("link", { name: "Open on GitHub" })).toHaveAttribute("href", ISSUE_URL);
      expect(screen.queryByRole("button", { name: "Retry" })).toBeNull();
      expect(screen.queryByText("GitHub content could not be loaded.")).toBeNull();
    });

    it("github_issue_not_found (404): says so, with Open on GitHub and no Retry", async () => {
      serve({
        detail: () => detail(),
        content: () => {
          throw refused(404, "github_issue_not_found");
        },
      });
      renderPage();
      expect(await screen.findByText("The issue was not found on GitHub.")).toBeInTheDocument();
      expect(screen.getByRole("link", { name: "Open on GitHub" })).toHaveAttribute("href", ISSUE_URL);
      expect(screen.queryByRole("button", { name: "Retry" })).toBeNull();
    });

    it("a plain 404 (the client's null) is the same as github_issue_not_found", async () => {
      serve({ detail: () => detail(), content: () => null });
      renderPage();
      expect(await screen.findByText("The issue was not found on GitHub.")).toBeInTheDocument();
      expect(screen.queryByRole("button", { name: "Retry" })).toBeNull();
    });

    it.each([
      ["github_unavailable", 503],
      ["something_else", 500],
    ])("%s (%i): the load-failed notice with Retry", async (code, status) => {
      serve({
        detail: () => detail(),
        content: () => {
          throw refused(status, code);
        },
      });
      renderPage();
      expect(await screen.findByText("GitHub content could not be loaded.")).toBeInTheDocument();
      expect(screen.getByRole("button", { name: "Retry" })).toBeInTheDocument();
      expect(screen.getByRole("link", { name: "Open on GitHub" })).toBeInTheDocument();
    });

    it("makes exactly one content request on a 503, however the app retries by default", async () => {
      serve({ detail: () => detail(), content: () => { throw unavailable(); } });
      const qc = new QueryClient({ defaultOptions: { queries: { retry: 2, retryDelay: 1 } } });
      render(
        <QueryClientProvider client={qc}>
          <MemoryRouter initialEntries={[{ pathname: "/product-discussions/wi-1", state: { from: "/x" } }]}>
            <Routes>
              <Route path="/product-discussions/:id" element={<ProductDiscussionDetailPage />} />
            </Routes>
          </MemoryRouter>
        </QueryClientProvider>,
      );
      expect(await screen.findByText("GitHub content could not be loaded.")).toBeInTheDocument();
      await act(async () => {
        await new Promise((r) => setTimeout(r, 100));
      });
      expect(contentCalls()).toBe(1);
    });
  });

  it("shows the stale notice with the time of the copy", async () => {
    serve({ detail: () => detail(), content: () => content({ stale: true }) });
    renderPage();
    expect(
      await screen.findByText(/Showing content from \d{2}:\d{2} — GitHub could not be reached\./),
    ).toBeInTheDocument();
    expect(screen.getByText("the issue description")).toBeInTheDocument();
  });

  it("shows the truncated notice with a link to the issue", async () => {
    serve({
      detail: () => detail(),
      content: () => content({ conversationTruncated: true, conversationTotal: 230 }),
    });
    renderPage();
    expect(await screen.findByText(/Showing the latest 1 of 230 comments\./)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "View all on GitHub." })).toHaveAttribute("href", ISSUE_URL);
  });

  it("lists pending and failed comments after the delivered ones, with their badges", async () => {
    serve({
      detail: () =>
        detail({
          pendingComments: [
            pending({ commandId: "cmd-p", body: "still pending", createdOn: "2026-01-01T05:00:00Z" }),
            pending({ commandId: "cmd-f", body: "this one failed", status: "FAILED" }),
          ],
          commands: [
            cmd({ id: "cmd-p" }),
            cmd({ id: "cmd-f", status: "FAILED", lastError: "rate limited" }),
          ],
        }),
      content: () => content({ conversation: [ghComment(1, "delivered one"), ghComment(2, "delivered two")] }),
    });
    renderPage();
    await screen.findByText("still pending");
    await screen.findByText("delivered two");
    // oldest first: description, delivered, then the portal comments GitHub does not have yet
    fireEvent.click(screen.getByRole("button", { name: /Sort: newest first/ }));
    const text = document.body.textContent ?? "";
    const at = (s: string) => text.indexOf(s);
    expect(at("delivered one")).toBeLessThan(at("delivered two"));
    expect(at("delivered two")).toBeLessThan(at("still pending"));
    expect(at("still pending")).toBeLessThan(at("this one failed"));
    expect(screen.getByText("Pending")).toBeInTheDocument();
    expect(screen.getByText("Failed")).toBeInTheDocument();
    expect(screen.getByText("rate limited")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    postMock.mockResolvedValue({ command: cmd({ id: "cmd-f" }) });
    await waitFor(() =>
      expect(postMock).toHaveBeenCalledWith("/product-work-items/wi-1/commands/cmd-f/retry", {}),
    );
  });

  describe("polling", () => {
    it("never requests the content while the detail polls", async () => {
      vi.useFakeTimers({ shouldAdvanceTime: true });
      serve({
        detail: () =>
          detail({ pendingComments: [pending()], commands: [cmd()] }),
        content: () => content(),
      });
      renderPage();
      await screen.findByText("my pending words");
      expect(contentCalls()).toBe(1);
      const polledFrom = detailCalls();
      await act(async () => {
        await vi.advanceTimersByTimeAsync(5_100 * 4);
      });
      expect(detailCalls()).toBeGreaterThanOrEqual(polledFrom + 4);
      expect(contentCalls()).toBe(1);
    });

    it("refetches the content exactly once when a command flips to DELIVERED, and the pending entry never leaves a gap or a duplicate", async () => {
      vi.useFakeTimers({ shouldAdvanceTime: true });
      let delivered = false;
      let contentHasIt = false;
      let releaseContent: () => void = () => {};
      serve({
        detail: () =>
          delivered
            ? detail({ pendingComments: [], commands: [cmd({ status: "DELIVERED", deliveredOn: "2026-01-02T10:00:03Z" })] })
            : detail({ pendingComments: [pending()], commands: [cmd()] }),
        content: async () => {
          if (!contentHasIt) return content();
          // the refetch after the delivery: held back so the gap between detail and content is visible
          await new Promise<void>((r) => (releaseContent = r));
          return content({
            conversation: [
              ghComment(1, "first github comment"),
              ghComment(2, "my pending words", { origin: "PORTAL", authorLogin: null, author: "me@wso2.com", commandId: "cmd-1" }),
            ],
          });
        },
      });
      renderPage();
      await screen.findByText("my pending words");
      expect(screen.getByText("Pending")).toBeInTheDocument();
      expect(contentCalls()).toBe(1);

      delivered = true;
      contentHasIt = true;
      await act(async () => {
        await vi.advanceTimersByTimeAsync(5_100);
      });
      // the detail dropped the pending comment; the content has not caught up: still shown once, no badge
      await waitFor(() => expect(contentCalls()).toBe(2));
      expect(screen.getAllByText("my pending words")).toHaveLength(1);
      expect(screen.queryByText("Pending")).toBeNull();

      await act(async () => {
        releaseContent();
      });
      await waitFor(() => expect(screen.getAllByText("my pending words")).toHaveLength(1));
      expect(screen.getByText("first github comment")).toBeInTheDocument();
      // later ticks do not request the content again
      await act(async () => {
        await vi.advanceTimersByTimeAsync(20_000);
      });
      expect(contentCalls()).toBe(2);
    });
  });

  it("reads the content once when the fresh detail at mount shows a command delivered that the cached detail had pending", async () => {
    serve({
      detail: () => detail({ pendingComments: [], commands: [cmd({ status: "DELIVERED", deliveredOn: "2026-01-02T10:00:03Z" })] }),
      content: () => content(),
    });
    renderPage("", (qc) => {
      qc.setQueryData(["csm-product-work-item", "wi-1"], detail({ pendingComments: [pending()], commands: [cmd()] }));
    });
    expect(await screen.findByText("the issue description")).toBeInTheDocument();
    await waitFor(() => expect(detailCalls()).toBeGreaterThanOrEqual(1));
    expect(contentCalls()).toBe(1);
  });

  it("does not request the content for a discussion whose detail did not load", async () => {
    serve({ detail: () => Promise.reject(Object.assign(new Error("forbidden"), { status: 403 })), content: () => content() });
    renderPage();
    await waitFor(() => expect(detailCalls()).toBeGreaterThanOrEqual(1));
    await act(async () => {
      await new Promise((r) => setTimeout(r, 50));
    });
    expect(contentCalls()).toBe(0);
  });

  it("does not read the content again on a remount inside the freshness window", async () => {
    serve({ detail: () => detail(), content: () => content() });
    const first = renderPage();
    await screen.findByText("the issue description");
    expect(contentCalls()).toBe(1);
    const qc = first.qc;
    first.unmount();
    render(
      <QueryClientProvider client={qc}>
        <MemoryRouter initialEntries={[{ pathname: "/product-discussions/wi-1", state: { from: "/x" } }]}>
          <Routes>
            <Route path="/product-discussions/:id" element={<ProductDiscussionDetailPage />} />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    );
    expect(await screen.findByText("the issue description")).toBeInTheDocument();
    await waitFor(() => expect(detailCalls()).toBe(2));
    expect(contentCalls()).toBe(1);
  });

  it("refetches the detail and the content on the timeline's refresh button", async () => {
    serve({ detail: () => detail(), content: () => content() });
    renderPage();
    await screen.findByText("the issue description");
    const d = detailCalls();
    const c = contentCalls();
    fireEvent.click(screen.getByRole("button", { name: "Refresh activity timeline" }));
    await waitFor(() => expect(contentCalls()).toBe(c + 1));
    expect(detailCalls()).toBe(d + 1);
  });

  it("keeps the Overview facts from the detail while the content is loading", async () => {
    serve({ detail: () => detail({ openedByEmail: "alice@example.com", priority: "P2" }), content: () => new Promise(() => {}) });
    renderPage();
    await screen.findByText("Login fails");
    const created = screen.getByText("Created by").parentElement as HTMLElement;
    expect(within(created).getByText("alice@example.com")).toBeInTheDocument();
  });
});
