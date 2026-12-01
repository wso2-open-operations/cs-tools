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
import { describe, expect, it, vi, beforeEach } from "vitest";
import type { ReactElement } from "react";
import { CaseRouteOverrideProvider } from "@context/case-tabs/CaseRouteOverrideContext";
import { MemoryRouter, Route, Routes, useLocation } from "react-router";
import "@testing-library/jest-dom/vitest";
import type { ProductDiscussionSummary } from "@features/csm-cases/types/productWorkItems";

const getMock = vi.fn();
const postMock = vi.fn();
const deleteMock = vi.fn();

// The real client reads runtime config at module load (same approach as
// LinkedIncidentsListWidget.test.tsx).
vi.mock("@api/backend/client", () => ({
  useBackendApi: () => ({ get: getMock, post: postMock, delete: deleteMock }),
}));

import { ProductDiscussionsTable } from "@features/csm-cases/components/ProductDiscussionsWidget";
import { sortProductDiscussions } from "@features/csm-cases/utils/productWorkItems";

function IssuePage() {
  const location = useLocation();
  return (
    <div data-testid="issue-page">
      {location.pathname}|{(location.state as { from?: string } | null)?.from}
      <span data-testid="issue-state">{JSON.stringify(location.state)}</span>
    </div>
  );
}

function renderWithProviders(ui: ReactElement, path = "/cases/case-1") {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={[path]}>
        <Routes>
          <Route path="/cases/:id" element={ui} />
          <Route path="/somewhere-else" element={ui} />
          <Route path="/product-discussions/:id" element={<IssuePage />} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

function row(over: Record<string, unknown> = {}) {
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
      labels: [],
    },
    boardStatus: "WAITING_ON_PRODUCT_TEAM",
    boardStatusRaw: "Waiting on product team",
    lastActivityOn: "2026-01-01T00:00:00Z",
    linkState: "ACTIVE",
    ...over,
  } as unknown as ProductDiscussionSummary;
}

function table(items: ProductDiscussionSummary[], canWrite = false) {
  return <ProductDiscussionsTable items={items} caseId="case-1" canWrite={canWrite} />;
}

describe("ProductDiscussionsTable", () => {
  beforeEach(() => {
    getMock.mockReset();
  });

  it("renders the columns and a hidden Actions column", () => {
    renderWithProviders(table([row()]));
    const headers = screen.getAllByRole("columnheader").map((h) => h.textContent);
    expect(headers).toEqual([
      "Discussion",
      "Status",
      "Priority",
      "SLA",
      "Last activity",
      "Linked on",
      "Actions",
    ]);
  });

  it("the hidden Actions header is 1px, not 100% of the table", () => {
    renderWithProviders(table([row()]));
    const actions = screen.getByText("Actions");
    expect(getComputedStyle(actions).width).toBe("1px");
    expect(getComputedStyle(actions.closest("th") as HTMLElement).width).toBe("1%");
  });

  it("renders status labels, repo#number with the title below it, link state and the non-GitHub link", () => {
    renderWithProviders(
      table([
        row(),
        row({
          id: "wi-2",
          number: "PD0000002",
          title: "Second",
          boardStatus: null,
          boardStatusRaw: null,
          github: { ...row().github, issueNumber: 13, state: "CLOSED" },
          linkState: "INACCESSIBLE",
        }),
        row({ id: "wi-3", number: "PD0000003", title: "Third", boardStatus: "OTHER", boardStatusRaw: "Needs triage" }),
      ]),
    );
    expect(screen.getByText("product-is#13")).toBeInTheDocument();
    expect(screen.getByText("Waiting on product team")).toBeInTheDocument();
    expect(screen.getByText("Closed")).toBeInTheDocument();
    expect(screen.getByText("No longer accessible")).toBeInTheDocument();
    expect(screen.getByText("Needs triage")).toBeInTheDocument();
    expect(screen.queryByText("Other")).not.toBeInTheDocument();
    expect(screen.getByText("Login fails")).toBeInTheDocument();
    expect(screen.getByText("Second")).toBeInTheDocument();
    // the cells link only to the discussion page, never to GitHub
    expect(document.querySelector("a[href]")).toBeNull();
  });

  it("shows priority, the worst SLA clock and the linked-on time", () => {
    const sla = (state: string) => ({
      state,
      budgetSeconds: 3600,
      consumedSeconds: 60,
      remainingSeconds: 3540,
      percentage: 2,
      running: true,
    });
    renderWithProviders(
      table([
        row({
          priority: "P1",
          responseSla: sla("MET"),
          sla: sla("BREACHED"),
          linkedOn: "2026-01-02T00:00:00Z",
        }),
        row({ id: "wi-2", priority: null, github: { ...row().github, issueNumber: 20 } }),
      ]),
    );
    expect(screen.getByText("P1 (High)")).toBeInTheDocument();
    expect(screen.queryByText("Met")).not.toBeInTheDocument();
  });

  it("shows the worst clock's elapsed percentage, red when breached, with a descriptive label", () => {
    const sla = (state: string, percentage: number) => ({
      state,
      budgetSeconds: 3600,
      consumedSeconds: 60,
      remainingSeconds: 0,
      percentage,
      running: false,
    });
    renderWithProviders(
      table([
        row({ priority: "P1", responseSla: sla("MET", 20), sla: sla("BREACHED", 111.6) }),
        row({ id: "wi-2", github: { ...row().github, issueNumber: 20 }, sla: sla("OK", 40) }),
        row({ id: "wi-3", github: { ...row().github, issueNumber: 21 } }),
      ]),
    );
    const breached = screen.getByText("112%");
    expect(breached).toHaveAttribute("data-sla-state", "BREACHED");
    expect(breached).toHaveAttribute(
      "aria-label",
      "Resolution SLA: Breached · 112% of budget used",
    );
    expect(screen.getByText("40%")).toHaveAttribute("data-sla-state", "OK");
    expect(screen.queryByText("Breached")).not.toBeInTheDocument();
  });

  it("lists open discussions first, then the newest activity, with no activity last", () => {
    renderWithProviders(
      table([
        row({ id: "a", github: { ...row().github, issueNumber: 1, state: "CLOSED" }, lastActivityOn: "2026-05-01T00:00:00Z" }),
        row({ id: "b", github: { ...row().github, issueNumber: 2 }, lastActivityOn: null }),
        row({ id: "c", github: { ...row().github, issueNumber: 3 }, lastActivityOn: "2026-02-01T00:00:00Z" }),
        row({ id: "d", github: { ...row().github, issueNumber: 4 }, lastActivityOn: "2026-03-01T00:00:00Z" }),
      ]),
    );
    const order = screen
      .getAllByRole("button", { name: /^Open product discussion/ })
      .map((b) => b.textContent);
    expect(order).toEqual(["product-is#4", "product-is#3", "product-is#2", "product-is#1"]);
  });

  it("sortProductDiscussions treats resolvedOrClosed as not open", () => {
    const sorted = sortProductDiscussions([
      row({ id: "x", resolvedOrClosed: true, lastActivityOn: "2026-09-01T00:00:00Z" }),
      row({ id: "y", lastActivityOn: "2026-01-01T00:00:00Z" }),
    ]);
    expect(sorted.map((i) => i.id)).toEqual(["y", "x"]);
  });

  it("puts owner/repo#n, the PD number and the title in the Discussion cell's tooltip", async () => {
    renderWithProviders(table([row()]));
    fireEvent.mouseOver(screen.getByText("product-is#12"));
    expect(await screen.findByRole("tooltip")).toHaveTextContent(
      "wso2/product-is#12 · PD0000001 · Login fails",
    );
  });

  it("navigates to the product discussion page, remembering this view, on a row click", () => {
    renderWithProviders(table([row()]), "/cases/case-1?tab=x");
    fireEvent.click(screen.getByText("product-is#12").closest("tr") as HTMLElement);
    expect(screen.getByTestId("issue-page")).toHaveTextContent("/product-discussions/wi-1|/cases/case-1?tab=x");
  });

  it("the Open icon button opens the discussion too", () => {
    renderWithProviders(table([row()]));
    fireEvent.click(screen.getByRole("button", { name: "Open discussion" }));
    expect(screen.getByTestId("issue-page")).toHaveTextContent("/product-discussions/wi-1");
  });

  it("uses the real router, not the case tab's override navigate, and hands the tab's state on", () => {
    const overrideNavigate = vi.fn();
    renderWithProviders(
      <CaseRouteOverrideProvider
        value={{
          caseId: "case-1",
          kind: "case",
          pathname: "/cases/case-1",
          search: "?tab=y",
          hash: "",
          state: { from: "/customers/projects/p1" },
          navigate: overrideNavigate,
        }}
      >
        {table([row()])}
      </CaseRouteOverrideProvider>,
      "/somewhere-else",
    );
    fireEvent.click(screen.getByRole("button", { name: "Open product discussion product-is#12" }));
    expect(screen.getByTestId("issue-page")).toHaveTextContent("/product-discussions/wi-1");
    expect(JSON.parse(screen.getByTestId("issue-state").textContent ?? "")).toEqual({
      from: "/cases/case-1?tab=y",
      parentState: { from: "/customers/projects/p1" },
    });
    expect(overrideNavigate).not.toHaveBeenCalled();
  });

  it("offers a focusable native control that opens the issue; the row itself is not a button", () => {
    renderWithProviders(table([row()]));
    const control = screen.getByRole("button", { name: "Open product discussion product-is#12" });
    expect(control.tagName).toBe("BUTTON");
    expect(control).not.toHaveAttribute("tabindex", "-1");
    control.focus();
    expect(control).toHaveFocus();
    fireEvent.click(control);
    expect(screen.getByTestId("issue-page")).toHaveTextContent("/product-discussions/wi-1");
    const tr = control.closest("tr") as HTMLElement;
    expect(tr).not.toHaveAttribute("role");
    expect(tr).not.toHaveAttribute("tabindex");
  });

  it("hints at a non-standard board column", () => {
    renderWithProviders(
      table([row({ boardStatus: "OTHER", boardStatusRaw: "Needs triage", nonStandardColumn: true })]),
    );
    expect(screen.getByText("Non-standard board column: Needs triage")).toBeInTheDocument();
  });
});

describe("ProductDiscussionsTable — unlinking", () => {
  beforeEach(() => {
    getMock.mockReset();
    postMock.mockReset();
    deleteMock.mockReset();
  });

  const originating = {
    id: "case-1",
    number: "CS0000001",
    linkSource: "CREATION",
    originating: true,
  };
  const manual = { id: "case-1", number: "CS0000001", linkSource: "MANUAL", originating: false };

  it("marks the originating row with the 'Created from this case' icon and no unlink button, even with canWrite", () => {
    renderWithProviders(table([row({ linkedCases: [originating] })], true));
    expect(screen.getByRole("img", { name: "Created from this case" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Unlink from this case" })).not.toBeInTheDocument();
  });

  it("treats a CREATION link as originating on an older backend", () => {
    renderWithProviders(
      table([row({ case: { id: "case-1", number: "CS0000001" }, linkSource: "CREATION" })], true),
    );
    expect(screen.getByRole("img", { name: "Created from this case" })).toBeInTheDocument();
  });

  it("shows no unlink button without canWrite", () => {
    renderWithProviders(table([row({ linkedCases: [manual] })]));
    expect(screen.queryByRole("button", { name: "Unlink from this case" })).not.toBeInTheDocument();
  });

  it("unlink does not open the row, and confirming sends DELETE", async () => {
    deleteMock.mockResolvedValue(undefined);
    renderWithProviders(table([row({ linkedCases: [manual] })], true));
    fireEvent.click(screen.getByRole("button", { name: "Unlink from this case" }));
    expect(screen.queryByTestId("issue-page")).not.toBeInTheDocument();
    expect(await screen.findByText("Unlink product discussion?")).toBeInTheDocument();
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Unlink" }));
    await waitFor(() =>
      expect(deleteMock).toHaveBeenCalledWith("/cases/case-1/product-work-items/wi-1/link"),
    );
    expect(screen.queryByTestId("issue-page")).not.toBeInTheDocument();
  });

  it("shows the server message when the unlink fails", async () => {
    deleteMock.mockRejectedValue(new Error("The originating case cannot be unlinked."));
    renderWithProviders(table([row({ linkedCases: [manual] })], true));
    fireEvent.click(screen.getByRole("button", { name: "Unlink from this case" }));
    fireEvent.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Unlink" }));
    expect(await screen.findByText("The originating case cannot be unlinked.")).toBeInTheDocument();
  });
});
