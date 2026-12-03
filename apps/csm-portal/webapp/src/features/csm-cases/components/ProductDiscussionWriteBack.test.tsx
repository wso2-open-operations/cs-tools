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

const getMock = vi.fn();
const postMock = vi.fn();
const accessMock = vi.fn();

// main has no shared test setup for the backend URL: each test file mocks the config it loads.
vi.mock("@config/apiConfig", () => ({ apiConfig: { backendUrl: "https://example.test" } }));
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

import {
  PRODUCT_DISCUSSION_CLOSED_REASON,
  ProductDiscussionActionsProvider,
  ProductDiscussionComposer,
  ProductDiscussionStateMenu,
  productDiscussionCommentDisabledReason,
} from "@features/csm-cases/components/ProductDiscussionWriteBack";
import type { ProductDiscussionDetail } from "@features/csm-cases/types/productWorkItems";
import ProductDiscussionDetailPage from "@features/csm-cases/pages/ProductDiscussionDetailPage";
import { routeProductGet } from "@features/csm-cases/testing/productDiscussionApi";

function cmd(over: Record<string, unknown> = {}) {
  return {
    id: "cmd-1",
    kind: "SET_BOARD_STATUS",
    status: "PENDING",
    attempts: 0,
    requestedBy: "u",
    createdOn: "2026-01-02T00:00:00Z",
    ...over,
  };
}

function detail(over: Record<string, unknown> = {}) {
  return {
    id: "wi-1",
    number: "PD0000001",
    title: "Login fails",
    github: { owner: "wso2", repository: "product-is", issueNumber: 12, state: "OPEN" },
    boardStatus: "WAITING_ON_CS",
    linkState: "ACTIVE",
    conversation: [],
    statusHistory: [],
    commands: [],
    ...over,
  };
}

function renderDialog(queryClient?: QueryClient) {
  const qc = queryClient ?? new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return {
    qc,
    ...render(
      <QueryClientProvider client={qc}>
        <MemoryRouter initialEntries={["/product-discussions/wi-1"]}>
          <Routes>
            <Route path="/product-discussions/:id" element={<ProductDiscussionDetailPage />} />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    ),
  };
}

async function loaded() {
  await screen.findByText("Login fails");
}

const OPEN_COMPOSER = /Comment on the GitHub discussion/;

/** Opens the collapsed composer and switches to the Markdown source textarea. */
async function openComposerSource(): Promise<HTMLElement> {
  fireEvent.click(await screen.findByRole("button", { name: OPEN_COMPOSER }));
  fireEvent.click(screen.getByRole("switch", { name: "Markdown source" }));
  return screen.getByRole("textbox", { name: "Markdown source" });
}

const SEND = "Send to GitHub";

const MOVE = /^Waiting on Product Team/;
const CLOSE = /^Close\b/;
const CLOSED_GH = { owner: "wso2", repository: "product-is", issueNumber: 12, state: "CLOSED" };

function openMenu() {
  fireEvent.click(screen.getByRole("button", { name: "Change state" }));
}

/** The "Change state" menu item, opening the menu first when it is closed. */
function stateItem(name: RegExp) {
  if (!screen.queryByRole("menu")) openMenu();
  return screen.getByRole("menuitem", { name });
}

function pressItem(name: RegExp) {
  fireEvent.click(stateItem(name));
}

function expectEnabled(name: RegExp) {
  expect(stateItem(name)).not.toHaveAttribute("aria-disabled", "true");
}

function expectDisabled(name: RegExp, reason: string) {
  const el = stateItem(name);
  expect(el).toHaveAttribute("aria-disabled", "true");
  expect(el).toHaveTextContent(reason);
}

function keyOf(call: unknown[]): string | undefined {
  return (call[2] as { headers?: Record<string, string> } | undefined)?.headers?.["Idempotency-Key"];
}

describe("product discussion write-back", () => {
  beforeEach(() => {
    getMock.mockReset();
    postMock.mockReset();
    accessMock.mockReset();
    accessMock.mockReturnValue({ canWrite: true });
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  describe("Change state menu", () => {
    it("offers both state changes, enabled, for an open WOC issue with an active link", async () => {
      getMock.mockResolvedValue(detail());
      renderDialog();
      await loaded();
      expectEnabled(MOVE);
      expectEnabled(CLOSE);
    });

    it("disables Waiting on Product Team unless the board status is WAITING_ON_CS", async () => {
      getMock.mockResolvedValue(detail({ boardStatus: "IN_PROGRESS" }));
      renderDialog();
      await loaded();
      expectDisabled(MOVE, "Only when waiting on CS");
      expectEnabled(CLOSE);
    });

    it("disables both items and hides the comment box when the link is not active", async () => {
      getMock.mockResolvedValue(detail({ linkState: "INACCESSIBLE" }));
      renderDialog();
      await loaded();
      expectDisabled(MOVE, "The GitHub link is no longer active");
      expectDisabled(CLOSE, "The GitHub link is no longer active");
      expect(screen.queryByLabelText("Comment")).toBeNull();
    });

    it("offers no Close or Waiting on Product Team when the GitHub issue is closed", async () => {
      getMock.mockResolvedValue(detail({ github: CLOSED_GH }));
      renderDialog();
      await loaded();
      openMenu();
      expect(screen.queryByRole("menuitem", { name: CLOSE })).toBeNull();
      expect(screen.queryByRole("menuitem", { name: MOVE })).toBeNull();
      expect(screen.queryByRole("menuitem", { name: /Re-open/ })).toBeNull();
    });

    it("never offers Re-open, on an open issue either", async () => {
      getMock.mockResolvedValue(detail());
      renderDialog();
      await loaded();
      openMenu();
      expect(screen.queryByRole("menuitem", { name: /Re-open/ })).toBeNull();
    });

    it("shows 'Move to WOW pending' and disables the move while a move is pending", async () => {
      getMock.mockResolvedValue(detail({ commands: [cmd()] }));
      renderDialog();
      await loaded();
      expect(screen.getByText("Move to WOW pending")).toBeInTheDocument();
      expectDisabled(MOVE, "A move is already pending");
      expectEnabled(CLOSE);
    });

    it("shows 'Close pending' and disables Close while a close is pending", async () => {
      getMock.mockResolvedValue(detail({ commands: [cmd({ id: "c2", kind: "SET_STATE" })] }));
      renderDialog();
      await loaded();
      expect(screen.getByText("Close pending")).toBeInTheDocument();
      expectDisabled(CLOSE, "A state change is already pending");
      expectEnabled(MOVE);
    });
  });

  describe("keyboard and busy state", () => {
    it("reaches a disabled item with ArrowDown, and its reason stays readable", async () => {
      getMock.mockResolvedValue(detail({ commands: [cmd({ id: "c9", kind: "SET_STATE" })] }));
      renderDialog();
      await loaded();
      openMenu();
      const move = screen.getByRole("menuitem", { name: MOVE });
      await waitFor(() => expect(move).toHaveFocus());
      fireEvent.keyDown(move, { key: "ArrowDown" });
      const close = screen.getByRole("menuitem", { name: CLOSE });
      expect(close).toHaveAttribute("aria-disabled", "true");
      expect(close).toHaveFocus();
      expect(close).toHaveStyle({ opacity: "1" });
    });

    it("keeps the Change state button enabled while a request is in flight and disables the items instead", async () => {
      getMock.mockResolvedValue(detail());
      postMock.mockReturnValue(new Promise(() => {}));
      renderDialog();
      await loaded();
      pressItem(MOVE);
      await waitFor(() => expectDisabled(MOVE, "Another change is in progress"));
      expectDisabled(CLOSE, "Another change is in progress");
      // (aria-hidden while the menu is open, hence `hidden: true`)
      expect(screen.getByRole("button", { name: "Change state", hidden: true })).not.toBeDisabled();
    });
  });

  describe("permission", () => {
    it("replaces the composer with the reason, and hides the Change state menu and every Retry, without write access", async () => {
      accessMock.mockReturnValue({ canWrite: false });
      getMock.mockResolvedValue(
        detail({
          conversation: [
            { id: "cm-1", author: "Me", body: "b", createdOn: "2026-01-02T00:00:00Z", delivery: "FAILED", commandId: "cmd-c" },
          ],
          commands: [
            cmd({ id: "cmd-c", kind: "ADD_COMMENT", status: "FAILED", lastError: "e1" }),
            cmd({ id: "c4", status: "FAILED", lastError: "e2" }),
          ],
        }),
      );
      renderDialog();
      await loaded();
      expect(screen.getByText("Failed")).toBeInTheDocument();
      expect(screen.getByText("You have read-only access")).toBeInTheDocument();
      expect(screen.queryByRole("button", { name: OPEN_COMPOSER })).toBeNull();
      expect(screen.queryByRole("button", { name: "Change state" })).toBeNull();
      expect(screen.queryByRole("button", { name: "Retry" })).toBeNull();
    });
  });

  describe("awaiting GitHub after delivery", () => {
    it("judges only the newest SET_STATE command, so a confirmed re-open frees Close", async () => {
      getMock.mockResolvedValue(
        detail({
          commands: [
            cmd({ id: "c9", kind: "SET_STATE", status: "DELIVERED", targetState: "OPEN", deliveredOn: new Date(Date.now() - 10_000).toISOString() }),
            cmd({ id: "c8", kind: "SET_STATE", status: "DELIVERED", targetState: "CLOSED", deliveredOn: new Date(Date.now() - 50_000).toISOString() }),
          ],
        }),
      );
      renderDialog();
      await loaded();
      expect(screen.queryByText("Waiting for GitHub to confirm")).toBeNull();
      expectEnabled(CLOSE);
    });

    it("disables the move and shows a waiting note for 2 minutes after delivery, then restores it", async () => {
      vi.useFakeTimers({ shouldAdvanceTime: true });
      const deliveredOn = new Date(Date.now() - 60_000).toISOString();
      getMock.mockResolvedValue(detail({ commands: [cmd({ status: "DELIVERED", deliveredOn })] }));
      renderDialog();
      await loaded();
      expect(screen.getByText("Waiting for GitHub to confirm")).toBeInTheDocument();
      expectDisabled(MOVE, "Waiting for GitHub");
      const n = getMock.mock.calls.length;
      await act(async () => {
        await vi.advanceTimersByTimeAsync(5100);
      });
      expect(getMock.mock.calls.length).toBeGreaterThan(n);
      await act(async () => {
        await vi.advanceTimersByTimeAsync(61_000);
      });
      expect(screen.queryByText("Waiting for GitHub to confirm")).toBeNull();
      expectEnabled(MOVE);
      const settled = getMock.mock.calls.length;
      await act(async () => {
        await vi.advanceTimersByTimeAsync(20_000);
      });
      expect(getMock.mock.calls.length).toBe(settled);
    });

    it("stops waiting once the item shows the close", async () => {
      vi.useFakeTimers({ shouldAdvanceTime: true });
      getMock.mockResolvedValue(
        detail({
          github: { owner: "wso2", repository: "product-is", issueNumber: 12, state: "CLOSED" },
          commands: [
            cmd({ id: "c5", kind: "SET_STATE", status: "DELIVERED", deliveredOn: new Date(Date.now() - 5_000).toISOString() }),
          ],
        }),
      );
      renderDialog();
      await loaded();
      expect(screen.queryByText("Waiting for GitHub to confirm")).toBeNull();
      const n = getMock.mock.calls.length;
      await act(async () => {
        await vi.advanceTimersByTimeAsync(11_000);
      });
      expect(getMock.mock.calls.length).toBe(n);
    });

    it("stops waiting once the board status shows the move", async () => {
      vi.useFakeTimers({ shouldAdvanceTime: true });
      getMock.mockResolvedValue(
        detail({
          boardStatus: "WAITING_ON_PRODUCT_TEAM",
          commands: [cmd({ status: "DELIVERED", deliveredOn: new Date(Date.now() - 5_000).toISOString() })],
        }),
      );
      renderDialog();
      await loaded();
      expect(screen.queryByText("Waiting for GitHub to confirm")).toBeNull();
      expectDisabled(MOVE, "Only when waiting on CS");
    });

    it("does not wait for a delivered command older than the window", async () => {
      const deliveredOn = new Date(Date.now() - 10 * 60_000).toISOString();
      getMock.mockResolvedValue(detail({ commands: [cmd({ status: "DELIVERED", deliveredOn })] }));
      renderDialog();
      await loaded();
      expect(screen.queryByText("Waiting for GitHub to confirm")).toBeNull();
      expectEnabled(MOVE);
    });

    it("disables Close while a delivered close awaits confirmation", async () => {
      const deliveredOn = new Date(Date.now() - 5_000).toISOString();
      getMock.mockResolvedValue(
        detail({ commands: [cmd({ id: "c5", kind: "SET_STATE", status: "DELIVERED", deliveredOn })] }),
      );
      renderDialog();
      await loaded();
      expect(screen.getByText("Waiting for GitHub to confirm")).toBeInTheDocument();
      expectDisabled(CLOSE, "Waiting for GitHub");
    });
  });

  describe("action errors", () => {
    it("shows the comment-row Retry error", async () => {
      getMock.mockResolvedValue(
        detail({
          conversation: [
            { id: "cm-1", author: "Me", body: "b", createdOn: "2026-01-02T00:00:00Z", delivery: "FAILED", commandId: "cmd-c" },
          ],
          commands: [cmd({ id: "cmd-c", kind: "ADD_COMMENT", status: "FAILED", lastError: "x" })],
        }),
      );
      postMock.mockRejectedValue(new Error("Retry refused."));
      renderDialog();
      await loaded();
      fireEvent.click(screen.getByRole("button", { name: "Retry" }));
      expect(await screen.findByRole("alert")).toHaveTextContent("Retry refused.");
    });

    it("shows a failed comment inline in the composer and leaves the page-top action error alone", async () => {
      getMock.mockResolvedValue(detail());
      postMock
        .mockRejectedValueOnce(new Error("Move refused."))
        .mockRejectedValueOnce(new Error("Comment refused."));
      renderDialog();
      await loaded();
      pressItem(MOVE);
      expect(await screen.findByText("Move refused.")).toBeInTheDocument();
      fireEvent.change(await openComposerSource(), { target: { value: "hi" } });
      fireEvent.click(screen.getByRole("button", { name: SEND }));
      const inline = await screen.findByText("Comment refused.");
      expect(screen.getByTestId("markdown-comment-composer")).toContainElement(inline);
      expect(screen.getByText("Move refused.")).toBeInTheDocument();
    });
  });

  describe("idempotency keys for move and close", () => {
    const answered = (message: string) => Object.assign(new Error(message), { status: 409 });

    it("drops the key after a server answer and keeps it after a network failure", async () => {
      getMock.mockResolvedValue(detail());
      postMock
        .mockRejectedValueOnce(new Error("Failed to fetch"))
        .mockRejectedValueOnce(answered("nope"))
        .mockRejectedValueOnce(answered("nope again"));
      renderDialog();
      await loaded();
      const click = async (n: number) => {
        pressItem(MOVE);
        await waitFor(() => expect(postMock).toHaveBeenCalledTimes(n));
        await waitFor(() => expectEnabled(MOVE));
      };
      await click(1);
      await click(2);
      await click(3);
      const [k1, k2, k3] = postMock.mock.calls.map(keyOf);
      expect(k2).toBe(k1);
      expect(k3).not.toBe(k2);
    });

    it("keeps the Close key after a network failure and drops it after a server answer", async () => {
      getMock.mockResolvedValue(detail());
      postMock
        .mockRejectedValueOnce(new Error("Failed to fetch"))
        .mockRejectedValueOnce(answered("nope"))
        .mockRejectedValueOnce(answered("nope again"));
      renderDialog();
      await loaded();
      const close = async (n: number) => {
        pressItem(CLOSE);
        const confirm = await screen.findByText(/Close wso2\/product-is#12 on GitHub\?/);
        const dlg = confirm.closest('[role="dialog"]') as HTMLElement;
        fireEvent.click(within(dlg).getByRole("button", { name: "Close discussion" }));
        await waitFor(() => expect(postMock).toHaveBeenCalledTimes(n));
        await waitFor(() => expect(screen.queryByText(/on GitHub\?/)).toBeNull());
        await waitFor(() => expectEnabled(CLOSE));
      };
      await close(1);
      await close(2);
      await close(3);
      const [k1, k2, k3] = postMock.mock.calls.map(keyOf);
      expect(k1).toBeTruthy();
      expect(k2).toBe(k1);
      expect(k3).not.toBe(k2);
    });
  });

  describe("comment box and confirm dialog", () => {
    it("disables the comment field while sending", async () => {
      getMock.mockResolvedValue(detail());
      postMock.mockReturnValue(new Promise(() => {}));
      renderDialog();
      await loaded();
      fireEvent.change(await openComposerSource(), { target: { value: "x" } });
      fireEvent.click(screen.getByRole("button", { name: SEND }));
      await waitFor(() => expect(screen.getByRole("textbox", { name: "Markdown source" })).toBeDisabled());
    });

    it("labels the confirm dialog, focuses Cancel, and closes it when Close stops being available", async () => {
      getMock.mockResolvedValue(detail());
      const { qc } = renderDialog();
      await loaded();
      pressItem(CLOSE);
      const dlg = await screen.findByRole("dialog", { name: "Close discussion" });
      expect(within(dlg).getByRole("button", { name: "Cancel" })).toHaveFocus();
      await act(async () => {
        qc.setQueryData(["csm-product-work-item", "wi-1"], detail({ commands: [cmd({ id: "c6", kind: "SET_STATE" })] }));
      });
      await waitFor(() => expect(screen.queryByText(/on GitHub\?/)).toBeNull());
    });
  });

  describe("cancelled comments", () => {
    const pendingEntry = (over: Record<string, unknown> = {}) => ({
      commandId: "cmd-c",
      body: "never sent",
      author: "Me",
      createdOn: "2026-01-02T00:00:00Z",
      status: "CANCELLED",
      ...over,
    });
    const cancelled = cmd({
      id: "cmd-c",
      kind: "ADD_COMMENT",
      status: "CANCELLED",
      lastError: "the GitHub issue is no longer linked",
    });

    it("shows Not sent with the reason and no Retry", async () => {
      getMock.mockResolvedValue(detail({ pendingComments: [pendingEntry()], commands: [cancelled] }));
      renderDialog();
      await loaded();
      expect(screen.getByText("never sent")).toBeInTheDocument();
      expect(screen.getByText("Not sent")).toBeInTheDocument();
      expect(screen.getByText("the GitHub issue is no longer linked")).toBeInTheDocument();
      expect(screen.queryByRole("button", { name: "Retry" })).toBeNull();
      expect(screen.queryByText("Failed")).toBeNull();
    });

    it("derives Not sent from the command when the entry's own status lags", async () => {
      getMock.mockResolvedValue(
        detail({ pendingComments: [pendingEntry({ status: "PENDING" })], commands: [cancelled] }),
      );
      renderDialog();
      await loaded();
      expect(screen.getByText("Not sent")).toBeInTheDocument();
      expect(screen.queryByRole("button", { name: "Retry" })).toBeNull();
    });

    it("shows Not sent from the entry alone when its command is not listed", async () => {
      getMock.mockResolvedValue(detail({ pendingComments: [pendingEntry()] }));
      renderDialog();
      await loaded();
      expect(screen.getByText("Not sent")).toBeInTheDocument();
    });
  });

  describe("failed commands", () => {
    it("shows the error and retries the failed move", async () => {
      getMock.mockResolvedValue(
        detail({ commands: [cmd({ status: "FAILED", lastError: "GitHub said no" })] }),
      );
      postMock.mockResolvedValue({ command: cmd() });
      renderDialog();
      await loaded();
      expect(screen.getByText(/Move to WOW failed: GitHub said no/)).toBeInTheDocument();
      fireEvent.click(screen.getByRole("button", { name: "Retry" }));
      await waitFor(() =>
        expect(postMock).toHaveBeenCalledWith(
          "/product-work-items/wi-1/commands/cmd-1/retry",
          {},
        ),
      );
    });

    it("shows a cancelled move as a notice with its text, and no Retry; it can be dismissed", async () => {
      const recent = new Date(Date.now() - 60_000).toISOString();
      getMock.mockResolvedValue(
        detail({
          commands: [
            cmd({
              status: "CANCELLED",
              createdOn: recent,
              lastError: 'The card was moved on GitHub to "Done" after this action was requested.',
            }),
          ],
        }),
      );
      renderDialog();
      await loaded();
      expect(
        screen.getByText('Not done: The card was moved on GitHub to "Done" after this action was requested.'),
      ).toBeInTheDocument();
      expect(screen.queryByRole("button", { name: "Retry" })).toBeNull();
      expect(screen.queryByText(/failed/)).toBeNull();
      fireEvent.click(screen.getByRole("button", { name: "Close" }));
      expect(screen.queryByText(/Not done:/)).toBeNull();
    });

    it("shows a cancelled close or re-open with its text, and a fallback text when there is none", async () => {
      const recent = new Date(Date.now() - 60_000).toISOString();
      getMock.mockResolvedValue(
        detail({
          commands: [
            cmd({ id: "c9", kind: "SET_STATE", status: "CANCELLED", createdOn: recent, targetState: "OPEN", lastError: "The discussion was not re-opened, so this note was not posted." }),
          ],
        }),
      );
      const first = renderDialog();
      await loaded();
      expect(screen.getByText("Not done: The discussion was not re-opened, so this note was not posted.")).toBeInTheDocument();
      first.unmount();
      getMock.mockResolvedValue(detail({ commands: [cmd({ id: "c9", kind: "SET_STATE", status: "CANCELLED", createdOn: recent })] }));
      renderDialog();
      await loaded();
      expect(await screen.findByText("This action was cancelled.")).toBeInTheDocument();
    });

    it("does not show a cancellation older than 24 hours, nor one a newer command of its kind has replaced", async () => {
      const old = new Date(Date.now() - 25 * 3600_000).toISOString();
      const recent = new Date(Date.now() - 60_000).toISOString();
      getMock.mockResolvedValue(
        detail({ commands: [cmd({ status: "CANCELLED", createdOn: old, lastError: "too old" })] }),
      );
      const first = renderDialog();
      await loaded();
      expect(screen.queryByText(/too old/)).toBeNull();
      first.unmount();
      getMock.mockResolvedValue(
        detail({
          commands: [
            cmd({ id: "new", status: "DELIVERED", createdOn: recent }),
            cmd({ id: "older", status: "CANCELLED", createdOn: recent, lastError: "superseded" }),
          ],
        }),
      );
      renderDialog();
      await loaded();
      expect(screen.queryByText(/superseded/)).toBeNull();
    });

    it("shows a failed close with its error", async () => {
      getMock.mockResolvedValue(
        detail({ commands: [cmd({ id: "c3", kind: "SET_STATE", status: "FAILED", lastError: "boom" })] }),
      );
      renderDialog();
      await loaded();
      expect(screen.getByText(/Close failed: boom/)).toBeInTheDocument();
    });
  });

  describe("comments", () => {
    it("shows a sent comment at once with a Pending badge and clears the box", async () => {
      getMock.mockResolvedValue(detail());
      const comment = {
        id: "cm-1",
        author: "Me",
        body: "hello team",
        createdOn: "2026-01-02T00:00:00Z",
        origin: "PORTAL",
        delivery: "PENDING",
        commandId: "cmd-c",
      };
      const command = cmd({ id: "cmd-c", kind: "ADD_COMMENT" });
      postMock.mockResolvedValue({
        pendingComment: { commandId: "cmd-c", body: "hello team", author: "Me", createdOn: "2026-01-02T00:00:00Z", status: "PENDING" },
        command,
      });
      // The refetch after the action returns what the server now holds.
      getMock.mockResolvedValueOnce(detail()).mockResolvedValue(
        detail({ conversation: [comment], commands: [command] }),
      );
      renderDialog();
      await loaded();
      fireEvent.change(await openComposerSource(), { target: { value: "hello team" } });
      fireEvent.click(screen.getByRole("button", { name: SEND }));
      expect(await screen.findByText("hello team", { selector: "p" })).toBeInTheDocument();
      expect(screen.getByText("Pending")).toBeInTheDocument();
      expect(postMock).toHaveBeenCalledWith(
        "/product-work-items/wi-1/comments",
        { body: "hello team" },
        expect.objectContaining({ headers: { "Idempotency-Key": expect.any(String) } }),
      );
      // the composer collapsed and its draft was cleared
      expect(await screen.findByRole("button", { name: OPEN_COMPOSER })).toBeInTheDocument();
      fireEvent.click(screen.getByRole("button", { name: OPEN_COMPOSER }));
      fireEvent.click(screen.getByRole("switch", { name: "Markdown source" }));
      expect(screen.getByRole("textbox", { name: "Markdown source" })).toHaveValue("");
    });

    it("adds a sent comment to the cached detail's pendingComments, never to the GitHub content", async () => {
      let postDone = false;
      getMock.mockImplementation((url: string) => {
        if (String(url).endsWith("/content")) return Promise.resolve({ description: null, conversation: [], fetchedOn: "2026-01-02T14:05:00Z" });
        // after the send the refetch is held back so only the optimistic merge is visible
        return postDone ? new Promise(() => {}) : Promise.resolve(detail());
      });
      postMock.mockImplementation(async () => {
        postDone = true;
        return {
          pendingComment: { commandId: "cmd-c", body: "hello team", author: "me@wso2.com", createdOn: "2026-01-02T00:00:00Z", status: "PENDING" },
          command: cmd({ id: "cmd-c", kind: "ADD_COMMENT", requestedBy: "me@wso2.com" }),
        };
      });
      const { qc } = renderDialog();
      await loaded();
      fireEvent.change(await openComposerSource(), { target: { value: "hello team" } });
      fireEvent.click(screen.getByRole("button", { name: SEND }));
      expect(await screen.findByText("hello team", { selector: "p" })).toBeInTheDocument();
      const cached = qc.getQueryData<ProductDiscussionDetail>(["csm-product-work-item", "wi-1"]);
      expect(cached?.pendingComments).toEqual([
        expect.objectContaining({ commandId: "cmd-c", body: "hello team", status: "PENDING" }),
      ]);
      expect(cached).not.toHaveProperty("conversation");
      const content = qc.getQueryData<{ conversation: unknown[] }>(["csm-product-work-item-content", "wi-1"]);
      expect(content?.conversation).toEqual([]);
      expect(screen.getByText("Pending")).toBeInTheDocument();
    });

    it("inserts nothing and reads the detail and the content again when the answer has no pendingComment (a replay)", async () => {
      const contentCalls = (): number => getMock.mock.calls.filter(([u]) => String(u).endsWith("/content")).length;
      const detailCalls = (): number => getMock.mock.calls.filter(([u]) => !String(u).endsWith("/content")).length;
      getMock.mockImplementation((url: string) =>
        Promise.resolve(
          String(url).endsWith("/content")
            ? { description: null, conversation: [], conversationTotal: 0, conversationTruncated: false, fetchedOn: "2026-01-02T14:05:00Z", stale: false }
            : detail(),
        ),
      );
      postMock.mockResolvedValue({
        command: cmd({ id: "cmd-c", kind: "ADD_COMMENT", status: "DELIVERED", deliveredOn: "2026-01-02T00:00:03Z", githubCommentId: 77 }),
      });
      const { qc } = renderDialog();
      await loaded();
      await waitFor(() => expect(contentCalls()).toBe(1));
      const detailBefore = detailCalls();
      fireEvent.change(await openComposerSource(), { target: { value: "hello again" } });
      fireEvent.click(screen.getByRole("button", { name: SEND }));
      await waitFor(() => expect(contentCalls()).toBe(2));
      await waitFor(() => expect(detailCalls()).toBeGreaterThan(detailBefore));
      const cached = qc.getQueryData<ProductDiscussionDetail>(["csm-product-work-item", "wi-1"]);
      expect(cached?.pendingComments ?? []).toEqual([]);
      expect(screen.queryByText("Pending")).toBeNull();
    });

    it("replaces an optimistic pending entry that has the same command id", async () => {
      getMock.mockResolvedValue(detail());
      postMock.mockResolvedValue({
        pendingComment: { commandId: "cmd-c", body: "server body", author: "me@wso2.com", createdOn: "2026-01-02T00:00:00Z", status: "PENDING" },
        command: cmd({ id: "cmd-c", kind: "ADD_COMMENT" }),
      });
      const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
      renderDialog(qc);
      await loaded();
      qc.setQueryData(["csm-product-work-item", "wi-1"], {
        ...detail(),
        pendingComments: [{ commandId: "cmd-c", body: "optimistic", author: "x", createdOn: "2026-01-01T00:00:00Z", status: "PENDING" }],
      });
      getMock.mockImplementation(() => new Promise(() => {}));
      fireEvent.change(await openComposerSource(), { target: { value: "typed" } });
      fireEvent.click(screen.getByRole("button", { name: SEND }));
      await waitFor(() => expect(postMock).toHaveBeenCalled());
      await waitFor(() => {
        const cached = qc.getQueryData<ProductDiscussionDetail>(["csm-product-work-item", "wi-1"]);
        expect(cached?.pendingComments).toEqual([expect.objectContaining({ commandId: "cmd-c", body: "server body" })]);
      });
    });

    it("shows a failed comment with its error and retries its command", async () => {
      getMock.mockResolvedValue(
        detail({
          conversation: [
            {
              id: "cm-1",
              author: "Me",
              body: "lost words",
              createdOn: "2026-01-02T00:00:00Z",
              origin: "PORTAL",
              delivery: "FAILED",
              commandId: "cmd-c",
            },
          ],
          commands: [
            cmd({ id: "cmd-c", kind: "ADD_COMMENT", status: "FAILED", lastError: "rate limited" }),
          ],
        }),
      );
      postMock.mockResolvedValue({ command: cmd({ id: "cmd-c", kind: "ADD_COMMENT" }) });
      renderDialog();
      await loaded();
      expect(screen.getByText("Failed")).toBeInTheDocument();
      expect(screen.getByText("rate limited")).toBeInTheDocument();
      fireEvent.click(screen.getByRole("button", { name: "Retry" }));
      await waitFor(() =>
        expect(postMock).toHaveBeenCalledWith(
          "/product-work-items/wi-1/commands/cmd-c/retry",
          {},
        ),
      );
    });

    it("shows the server message on a 409 inline and keeps the text", async () => {
      getMock.mockResolvedValue(detail());
      postMock.mockRejectedValue(new Error("This issue is no longer linked."));
      renderDialog();
      await loaded();
      fireEvent.change(await openComposerSource(), { target: { value: "x" } });
      fireEvent.click(screen.getByRole("button", { name: SEND }));
      expect(await screen.findByText("This issue is no longer linked.")).toBeInTheDocument();
      expect(screen.getByRole("textbox", { name: "Markdown source" })).toHaveValue("x");
    });

    it("disables Send while the request is in flight (no double submit)", async () => {
      getMock.mockResolvedValue(detail());
      let resolve: (v: unknown) => void = () => {};
      postMock.mockReturnValue(new Promise((r) => (resolve = r)));
      renderDialog();
      await loaded();
      fireEvent.change(await openComposerSource(), { target: { value: "x" } });
      const send = screen.getByRole("button", { name: SEND });
      fireEvent.click(send);
      const sending = await screen.findByRole("button", { name: "Sending…" });
      expect(sending).toBeDisabled();
      fireEvent.click(sending);
      expect(postMock).toHaveBeenCalledTimes(1);
      await act(async () => {
        resolve({
          comment: { id: "cm-1", author: "Me", body: "x", createdOn: "2026-01-02T00:00:00Z", delivery: "PENDING" },
          command: cmd({ kind: "ADD_COMMENT" }),
        });
      });
    });

    it("reuses the key when the same comment is resent after an unanswered failure, and uses a new key for the next comment", async () => {
      getMock.mockResolvedValue(detail());
      const ok = {
        comment: { id: "cm-1", author: "Me", body: "same", createdOn: "2026-01-02T00:00:00Z", delivery: "PENDING" },
        command: cmd({ kind: "ADD_COMMENT" }),
      };
      postMock
        .mockRejectedValueOnce(new Error("network"))
        .mockResolvedValueOnce(ok)
        .mockResolvedValueOnce(ok);
      renderDialog();
      await loaded();
      fireEvent.change(await openComposerSource(), { target: { value: "same" } });
      fireEvent.click(screen.getByRole("button", { name: SEND }));
      await screen.findByText("network");
      fireEvent.click(screen.getByRole("button", { name: SEND }));
      await waitFor(() => expect(postMock).toHaveBeenCalledTimes(2));
      // success collapses the composer; the next composed comment, identical text: still a new key.
      fireEvent.change(await openComposerSource(), { target: { value: "same" } });
      fireEvent.click(screen.getByRole("button", { name: SEND }));
      await waitFor(() => expect(postMock).toHaveBeenCalledTimes(3));
      const [k1, k2, k3] = postMock.mock.calls.map(keyOf);
      expect(k1).toBeTruthy();
      expect(k2).toBe(k1);
      expect(k3).not.toBe(k1);
    });

    it("drops the key after an answered failure, so the resend gets a new one", async () => {
      getMock.mockResolvedValue(detail());
      postMock
        .mockRejectedValueOnce(Object.assign(new Error("refused"), { status: 409 }))
        .mockRejectedValueOnce(new Error("network"));
      renderDialog();
      await loaded();
      fireEvent.change(await openComposerSource(), { target: { value: "same" } });
      fireEvent.click(screen.getByRole("button", { name: SEND }));
      await screen.findByText("refused");
      fireEvent.click(screen.getByRole("button", { name: SEND }));
      await screen.findByText("network");
      const [k1, k2] = postMock.mock.calls.map(keyOf);
      expect(k1).toBeTruthy();
      expect(k2).not.toBe(k1);
    });

    it("keeps the key after a 5xx, so the resend of the same comment dedupes", async () => {
      getMock.mockResolvedValue(detail());
      const ok = {
        comment: { id: "cm-1", author: "Me", body: "same", createdOn: "2026-01-02T00:00:00Z", delivery: "PENDING" },
        command: cmd({ kind: "ADD_COMMENT" }),
      };
      postMock
        .mockRejectedValueOnce(Object.assign(new Error("gateway"), { status: 502 }))
        .mockResolvedValueOnce(ok);
      renderDialog();
      await loaded();
      fireEvent.change(await openComposerSource(), { target: { value: "same" } });
      fireEvent.click(screen.getByRole("button", { name: SEND }));
      await screen.findByText("gateway");
      fireEvent.click(screen.getByRole("button", { name: SEND }));
      await waitFor(() => expect(postMock).toHaveBeenCalledTimes(2));
      const [k1, k2] = postMock.mock.calls.map(keyOf);
      expect(k1).toBeTruthy();
      expect(k2).toBe(k1);
    });

    it("keeps the key through Cancel: the same text re-sent after an unanswered failure reuses it", async () => {
      getMock.mockResolvedValue(detail());
      postMock.mockRejectedValue(new Error("network"));
      renderDialog();
      await loaded();
      fireEvent.change(await openComposerSource(), { target: { value: "same" } });
      fireEvent.click(screen.getByRole("button", { name: SEND }));
      await screen.findByText("network");
      fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
      fireEvent.click(screen.getByRole("button", { name: OPEN_COMPOSER }));
      fireEvent.click(screen.getByRole("switch", { name: "Markdown source" }));
      expect(screen.getByRole("textbox", { name: "Markdown source" })).toHaveValue("");
      fireEvent.change(screen.getByRole("textbox", { name: "Markdown source" }), { target: { value: "same" } });
      fireEvent.click(screen.getByRole("button", { name: SEND }));
      await waitFor(() => expect(postMock).toHaveBeenCalledTimes(2));
      const [k1, k2] = postMock.mock.calls.map(keyOf);
      expect(k1).toBeTruthy();
      expect(k2).toBe(k1);
    });

    it("disables Cancel while the comment is being sent", async () => {
      getMock.mockResolvedValue(detail());
      let resolvePost: (v: unknown) => void = () => undefined;
      postMock.mockReturnValue(new Promise((r) => (resolvePost = r)));
      renderDialog();
      await loaded();
      fireEvent.change(await openComposerSource(), { target: { value: "slow" } });
      fireEvent.click(screen.getByRole("button", { name: SEND }));
      await waitFor(() => expect(screen.getByRole("button", { name: "Cancel" })).toBeDisabled());
      resolvePost({ command: cmd() });
    });

    it("does not show a stale error after Cancel and reopen", async () => {
      getMock.mockResolvedValue(detail());
      postMock.mockRejectedValue(new Error("boom stale"));
      renderDialog();
      await loaded();
      fireEvent.change(await openComposerSource(), { target: { value: "x" } });
      fireEvent.click(screen.getByRole("button", { name: SEND }));
      await screen.findByText("boom stale");
      fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
      fireEvent.click(screen.getByRole("button", { name: OPEN_COMPOSER }));
      expect(screen.queryByText("boom stale")).toBeNull();
    });
  });

  describe("productDiscussionCommentDisabledReason", () => {
    const base = { linkState: "ACTIVE", github: { state: "OPEN" } } as ProductDiscussionDetail;

    it("is null for a writer on an active link to an open issue", () => {
      expect(productDiscussionCommentDisabledReason(base, true)).toBeNull();
      expect(productDiscussionCommentDisabledReason({ ...base, github: { state: "OPEN" } } as ProductDiscussionDetail, true)).toBeNull();
    });
    it("is the closed reason for a closed issue", () => {
      const closed = { ...base, github: { state: "CLOSED" } } as ProductDiscussionDetail;
      expect(productDiscussionCommentDisabledReason(closed, true)).toBe(PRODUCT_DISCUSSION_CLOSED_REASON);
    });
    it("names a lost link before the closed state", () => {
      const lost = { ...base, linkState: "DELETED", github: { state: "CLOSED" } } as ProductDiscussionDetail;
      expect(productDiscussionCommentDisabledReason(lost, true)).toContain("no longer accessible");
    });
    it("names read-only access first", () => {
      expect(productDiscussionCommentDisabledReason({ ...base, linkState: "DELETED" }, false)).toBe(
        "You have read-only access",
      );
    });
    it.each([
      ["INACCESSIBLE", "access was lost"],
      ["DELETED", "deleted on GitHub"],
      ["TRANSFERRED", "transferred to another repository"],
    ])("reads naturally for %s", (state, detailText) => {
      expect(
        productDiscussionCommentDisabledReason({ ...base, linkState: state as ProductDiscussionDetail["linkState"] }, true),
      ).toBe(`The GitHub discussion is no longer accessible (${detailText})`);
    });
  });

  describe("closed discussion", () => {
    const closedDetail = (over: Record<string, unknown> = {}) => detail({ github: CLOSED_GH, ...over });

    it("replaces the composer with the closed reason and no Re-open button", async () => {
      getMock.mockResolvedValue(closedDetail());
      renderDialog();
      await loaded();
      expect(screen.getByText(PRODUCT_DISCUSSION_CLOSED_REASON)).toBeInTheDocument();
      expect(screen.queryByRole("button", { name: OPEN_COMPOSER })).toBeNull();
      expect(screen.queryByRole("button", { name: "Re-open" })).toBeNull();
      expect(screen.queryByRole("button", { name: "Open follow-up discussion" })).toBeNull();
    });

    it("shows the follow-up button only when offered, with its reason, and calls onRaise", () => {
      const onRaise = vi.fn();
      const item = closedDetail() as unknown as ProductDiscussionDetail;
      const composer = (
        <ProductDiscussionComposer
          item={item}
          open={false}
          onOpenChange={vi.fn()}
          draft=""
          onDraftChange={vi.fn()}
          sourceMode={false}
          onSourceModeChange={vi.fn()}
          composedKey={{ keyFor: () => "k", clear: vi.fn() }}
        />
      );
      const ui = (followUp?: { onRaise: () => void; disabledReason: string | null }) => (
        <QueryClientProvider client={new QueryClient()}>
          <ProductDiscussionActionsProvider
            item={item}
            ctx={{ setActionError: vi.fn(), retry: vi.fn(), retrying: false, followUp }}
          >
            {composer}
          </ProductDiscussionActionsProvider>
        </QueryClientProvider>
      );
      const first = render(ui());
      expect(screen.queryByRole("button", { name: "Open follow-up discussion" })).toBeNull();
      first.unmount();
      const second = render(ui({ onRaise, disabledReason: null }));
      fireEvent.click(screen.getByRole("button", { name: "Open follow-up discussion" }));
      expect(onRaise).toHaveBeenCalledTimes(1);
      second.unmount();
      render(ui({ onRaise, disabledReason: "No project" }));
      expect(screen.getByRole("button", { name: "Open follow-up discussion" })).toBeDisabled();
    });

    it("shows the closed reason when the server answers discussion_closed", async () => {
      getMock.mockResolvedValue(detail());
      postMock.mockRejectedValueOnce(
        Object.assign(new Error("closed"), { status: 409, payload: { errorCode: "discussion_closed" } }),
      );
      renderDialog();
      await loaded();
      fireEvent.change(await openComposerSource(), { target: { value: "hi" } });
      fireEvent.click(screen.getByRole("button", { name: SEND }));
      const inline = await screen.findByText(PRODUCT_DISCUSSION_CLOSED_REASON);
      expect(screen.getByTestId("markdown-comment-composer")).toContainElement(inline);
    });

    it("shows follow-up, but no Re-open, Close or Waiting on Product Team, in the menu of a closed issue", () => {
      const onRaise = vi.fn();
      const item = closedDetail() as unknown as ProductDiscussionDetail;
      render(
        <QueryClientProvider client={new QueryClient()}>
          <ProductDiscussionActionsProvider
            item={item}
            ctx={{ setActionError: vi.fn(), retry: vi.fn(), retrying: false, followUp: { onRaise, disabledReason: null } }}
          >
            <ProductDiscussionStateMenu item={item} />
          </ProductDiscussionActionsProvider>
        </QueryClientProvider>,
      );
      openMenu();
      expect(screen.queryByRole("menuitem", { name: CLOSE })).toBeNull();
      expect(screen.queryByRole("menuitem", { name: MOVE })).toBeNull();
      expect(screen.queryByRole("menuitem", { name: /Re-open/ })).toBeNull();
      fireEvent.click(screen.getByRole("menuitem", { name: "Open follow-up discussion" }));
      expect(onRaise).toHaveBeenCalledTimes(1);
    });

  });

  describe("actions", () => {
    it("sends the move with the contract body and refetches the detail and case list", async () => {
      getMock.mockResolvedValue(detail());
      postMock.mockResolvedValue({ command: cmd() });
      const { qc } = renderDialog();
      const invalidate = vi.spyOn(qc, "invalidateQueries");
      await loaded();
      pressItem(MOVE);
      await waitFor(() =>
        expect(postMock).toHaveBeenCalledWith(
          "/product-work-items/wi-1/board-status",
          { status: "WAITING_ON_PRODUCT_TEAM" },
          expect.objectContaining({ headers: { "Idempotency-Key": expect.any(String) } }),
        ),
      );
      await waitFor(() => {
        const keys = invalidate.mock.calls.map((c) => (c[0] as { queryKey: unknown[] }).queryKey[0]);
        expect(keys).toContain("csm-product-work-item");
        expect(keys).toContain("csm-case-product-work-items");
      });
    });

    it("closes only after the confirmation dialog", async () => {
      getMock.mockResolvedValue(detail());
      postMock.mockResolvedValue({ command: cmd({ id: "c9", kind: "SET_STATE" }) });
      renderDialog();
      await loaded();
      pressItem(CLOSE);
      expect(postMock).not.toHaveBeenCalled();
      const confirm = await screen.findByText(/Close wso2\/product-is#12 on GitHub\?/);
      const dlg = confirm.closest('[role="dialog"]') as HTMLElement;
      fireEvent.click(within(dlg).getByRole("button", { name: "Close discussion" }));
      await waitFor(() =>
        expect(postMock).toHaveBeenCalledWith(
          "/product-work-items/wi-1/close",
          {},
          expect.objectContaining({ headers: { "Idempotency-Key": expect.any(String) } }),
        ),
      );
    });

    it("cancelling the confirmation sends nothing", async () => {
      getMock.mockResolvedValue(detail());
      renderDialog();
      await loaded();
      pressItem(CLOSE);
      fireEvent.click(await screen.findByRole("button", { name: "Cancel" }));
      expect(postMock).not.toHaveBeenCalled();
    });

    it("shows the server's message when the move is refused with 409", async () => {
      getMock.mockResolvedValue(detail());
      postMock.mockRejectedValue(new Error("Issue is not waiting on CS."));
      renderDialog();
      await loaded();
      pressItem(MOVE);
      expect(await screen.findByText("Issue is not waiting on CS.")).toBeInTheDocument();
    });
  });

  describe("polling", () => {
    it("polls every 5 s while a command is pending and stops once none is", async () => {
      vi.useFakeTimers({ shouldAdvanceTime: true });
      getMock.mockResolvedValue(detail({ commands: [cmd()] }));
      renderDialog();
      await loaded();
      const after = getMock.mock.calls.length;
      await act(async () => {
        await vi.advanceTimersByTimeAsync(5100);
      });
      expect(getMock.mock.calls.length).toBeGreaterThan(after);

      getMock.mockResolvedValue(detail({ commands: [cmd({ status: "DELIVERED" })] }));
      await act(async () => {
        await vi.advanceTimersByTimeAsync(5100);
      });
      const settled = getMock.mock.calls.length;
      await act(async () => {
        await vi.advanceTimersByTimeAsync(20000);
      });
      expect(getMock.mock.calls.length).toBe(settled);
    });

    it("does not poll when no command is pending", async () => {
      vi.useFakeTimers({ shouldAdvanceTime: true });
      getMock.mockResolvedValue(detail());
      renderDialog();
      await loaded();
      const n = getMock.mock.calls.length;
      await act(async () => {
        await vi.advanceTimersByTimeAsync(20000);
      });
      expect(getMock.mock.calls.length).toBe(n);
    });
  });
});
