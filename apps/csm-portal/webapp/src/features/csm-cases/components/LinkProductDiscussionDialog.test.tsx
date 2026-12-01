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

import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { beforeEach, describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";

const getMock = vi.fn();
const postMock = vi.fn();

vi.mock("@api/backend/client", () => ({
  useBackendApi: () => ({ get: getMock, post: postMock }),
}));

import LinkProductDiscussionDialog from "@features/csm-cases/components/LinkProductDiscussionDialog";

function issue(over: Record<string, unknown> = {}) {
  return {
    id: "wi-1",
    number: "PD0000001",
    title: "Login fails",
    github: { owner: "wso2", repository: "product-is", issueNumber: 12, state: "OPEN" },
    boardStatus: "WAITING_ON_PRODUCT_TEAM",
    linkState: "ACTIVE",
    linkedCases: [
      { id: "case-9", number: "CS0000009", linkSource: "CREATION", originating: true },
      { id: "case-8", number: "CS0000008", linkSource: "MANUAL", originating: false },
    ],
    resolvedOrClosed: false,
    sla: { state: "NONE", budgetSeconds: 0, consumedSeconds: 0, remainingSeconds: 0, percentage: 0, running: false },
    ...over,
  };
}

function searchBodies(): Array<{ filters: Record<string, unknown> }> {
  return postMock.mock.calls
    .filter((c) => c[0] === "/product-work-items/search")
    .map((c) => c[1] as { filters: Record<string, unknown> });
}

function setup(props: { productName?: string } = { productName: "WSO2 Identity Server" }) {
  const onClose = vi.fn();
  const onLinked = vi.fn();
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={queryClient}>
      <LinkProductDiscussionDialog
        caseId="case-1"
        caseNumber="CS0000001"
        productName={props.productName}
        onClose={onClose}
        onLinked={onLinked}
      />
    </QueryClientProvider>,
  );
  return { onClose, onLinked };
}

function type(text: string): void {
  fireEvent.change(screen.getByRole("combobox"), { target: { value: text } });
}

describe("LinkProductDiscussionDialog", () => {
  beforeEach(() => {
    getMock.mockReset();
    postMock.mockReset();
    getMock.mockResolvedValue({ owner: "wso2", repository: "product-is", productName: "WSO2 Identity Server" });
    postMock.mockImplementation((path: string) =>
      path === "/product-work-items/search"
        ? Promise.resolve({ items: [issue()], total: 1, limit: 20, offset: 0 })
        : Promise.resolve({}),
    );
  });

  it("is titled Link existing discussion", async () => {
    setup();
    expect(await screen.findByRole("heading", { name: "Link existing discussion" })).toBeInTheDocument();
  });

  it("searches the product repository first and drops it with All repositories", async () => {
    setup();
    expect(await screen.findByText("Searching wso2/product-is")).toBeInTheDocument();
    type("login");
    await waitFor(() =>
      expect(searchBodies()).toContainEqual(
        expect.objectContaining({ filters: { query: "login", owner: "wso2", repository: "product-is" } }),
      ),
    );
    fireEvent.click(screen.getByRole("switch", { name: "All repositories" }));
    expect(await screen.findByText("Searching all repositories")).toBeInTheDocument();
    await waitFor(() =>
      expect(searchBodies()).toContainEqual(expect.objectContaining({ filters: { query: "login" } })),
    );
  });

  it("starts on all repositories and disables the switch with no mapping", async () => {
    getMock.mockResolvedValue(null);
    setup();
    expect(await screen.findByText(/no repository mapping/i)).toBeInTheDocument();
    expect(screen.getByRole("switch", { name: "All repositories" })).toBeDisabled();
    type("login");
    await waitFor(() => expect(searchBodies()).toContainEqual({ filters: { query: "login" }, pagination: { limit: 20, offset: 0 } }));
  });

  it("sends the repository and issue number for repo#123", async () => {
    setup();
    await screen.findByText("Searching wso2/product-is");
    type("product-is#123");
    await waitFor(() =>
      expect(searchBodies()).toContainEqual(
        expect.objectContaining({
          filters: { owner: "wso2", repository: "product-is", query: "123" },
        }),
      ),
    );
  });

  it("for repo#12 keeps only issue 12 even when #120 is also returned", async () => {
    postMock.mockImplementation((path: string) =>
      path === "/product-work-items/search"
        ? Promise.resolve({
            items: [
              issue({ id: "wi-120", github: { owner: "wso2", repository: "product-is", issueNumber: 120, state: "OPEN" } }),
              issue({ id: "wi-12" }),
            ],
          })
        : Promise.resolve({}),
    );
    setup();
    await screen.findByText("Searching wso2/product-is");
    type("product-is#12");
    expect(await screen.findByText("product-is#12")).toBeInTheDocument();
    expect(screen.queryByText("product-is#120")).not.toBeInTheDocument();
    expect(screen.queryByText("Link wso2/product-is#12 from GitHub")).not.toBeInTheDocument();
  });

  it("offers the scoped owner's synthetic option when #12 is not in the results", async () => {
    postMock.mockImplementation((path: string) =>
      path === "/product-work-items/search"
        ? Promise.resolve({
            items: [issue({ id: "wi-120", github: { owner: "wso2", repository: "product-is", issueNumber: 120, state: "OPEN" } })],
          })
        : Promise.resolve({}),
    );
    setup();
    await screen.findByText("Searching wso2/product-is");
    type("product-is#12");
    expect(await screen.findByText("Link wso2/product-is#12 from GitHub")).toBeInTheDocument();
    expect(screen.queryByText("product-is#120")).not.toBeInTheDocument();
  });

  it("with All repositories, sends no owner for a bare repo#12 and asks for the owner", async () => {
    postMock.mockImplementation((path: string) =>
      path === "/product-work-items/search"
        ? Promise.resolve({ items: [] })
        : Promise.resolve({}),
    );
    setup();
    await screen.findByText("Searching wso2/product-is");
    fireEvent.click(screen.getByRole("switch", { name: "All repositories" }));
    await screen.findByText("Searching all repositories");
    type("product-is#12");
    await waitFor(() =>
      expect(searchBodies()).toContainEqual({ filters: { repository: "product-is", query: "12" }, pagination: { limit: 20, offset: 0 } }),
    );
    expect(await screen.findByText("Add the owner: owner/repo#n or paste the issue URL")).toBeInTheDocument();
    expect(screen.queryByText(/from GitHub/)).not.toBeInTheDocument();
  });

  it("does not flash 'No matching product discussions.' during the debounce", async () => {
    postMock.mockImplementation((path: string) =>
      path === "/product-work-items/search"
        ? Promise.resolve({ items: [] })
        : Promise.resolve({}),
    );
    setup();
    await screen.findByText("Searching wso2/product-is");
    type("nothing");
    expect(screen.queryByText("No matching product discussions.")).not.toBeInTheDocument();
    expect(await screen.findByText("No matching product discussions.")).toBeInTheDocument();
  });

  it("posts once on a double click of Link", async () => {
    setup();
    await screen.findByText("Searching wso2/product-is");
    type("login");
    fireEvent.click(await screen.findByText("Login fails"));
    const button = screen.getByRole("button", { name: "Link" });
    fireEvent.click(button);
    fireEvent.click(button);
    await waitFor(() =>
      expect(postMock.mock.calls.filter((c) => String(c[0]).endsWith("/links"))).toHaveLength(1),
    );
  });

  it("offers a synthetic option for an unknown issue URL and links it from GitHub", async () => {
    postMock.mockImplementation((path: string) =>
      path === "/product-work-items/search"
        ? Promise.resolve({ items: [], total: 0, limit: 20, offset: 0 })
        : Promise.resolve({}),
    );
    const { onLinked, onClose } = setup();
    await screen.findByText("Searching wso2/product-is");
    type("https://github.com/acme/widgets/issues/7");
    fireEvent.click(await screen.findByText("Link acme/widgets#7 from GitHub"));
    expect(screen.getByText("acme/widgets#7 will be read from GitHub and linked.")).toBeInTheDocument();
    expect(
      screen.getByText("A comment naming this case will be posted on the GitHub issue."),
    ).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Link" }));
    await waitFor(() =>
      expect(postMock).toHaveBeenCalledWith("/cases/case-1/product-work-items/links", {
        owner: "acme",
        repository: "widgets",
        issueNumber: 7,
      }),
    );
    await waitFor(() => expect(onClose).toHaveBeenCalled());
    expect(onLinked).toHaveBeenCalled();
  });

  it("disables options already linked to this case or resolved, with reasons", async () => {
    postMock.mockImplementation((path: string) =>
      path === "/product-work-items/search"
        ? Promise.resolve({
            items: [
              issue({
                id: "wi-a",
                linkedCases: [{ id: "case-1", number: "CS0000001", linkSource: "MANUAL", originating: false }],
                resolvedOrClosed: true,
              }),
              issue({ id: "wi-b", github: { owner: "wso2", repository: "product-is", issueNumber: 13, state: "CLOSED" }, resolvedOrClosed: true }),
            ],
          })
        : Promise.resolve({}),
    );
    setup();
    await screen.findByText("Searching wso2/product-is");
    type("login");
    expect(await screen.findByText("Already linked to this case")).toBeInTheDocument();
    expect(screen.getByText("Resolved or closed")).toBeInTheDocument();
    expect(screen.getByText("product-is#12").closest("li")).toHaveAttribute("aria-disabled", "true");
    expect(screen.getByText("product-is#13").closest("li")).toHaveAttribute("aria-disabled", "true");
  });

  it("shows the linked cases and the GitHub notice, then links by work item and closes", async () => {
    const { onClose, onLinked } = setup();
    await screen.findByText("Searching wso2/product-is");
    type("login");
    fireEvent.click(await screen.findByText("Login fails"));
    expect(screen.getByText("Linked cases: CS0000009 (raised from), CS0000008")).toBeInTheDocument();
    expect(
      screen.getByText("A comment naming this case will be posted on the GitHub issue."),
    ).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Link" }));
    await waitFor(() =>
      expect(postMock).toHaveBeenCalledWith("/cases/case-1/product-work-items/links", {
        workItemId: "wi-1",
      }),
    );
    await waitFor(() => expect(onClose).toHaveBeenCalled());
    expect(onLinked).toHaveBeenCalled();
  });

  it("shows the server message on a 409 and stays open", async () => {
    postMock.mockImplementation((path: string) =>
      path === "/product-work-items/search"
        ? Promise.resolve({ items: [issue()] })
        : Promise.reject(Object.assign(new Error("The case is closed."), { status: 409 })),
    );
    const { onClose } = setup();
    await screen.findByText("Searching wso2/product-is");
    type("login");
    fireEvent.click(await screen.findByText("Login fails"));
    fireEvent.click(screen.getByRole("button", { name: "Link" }));
    expect(await screen.findByText("The case is closed.")).toBeInTheDocument();
    expect(onClose).not.toHaveBeenCalled();
  });
});
