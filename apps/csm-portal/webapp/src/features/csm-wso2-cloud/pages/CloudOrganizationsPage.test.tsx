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

import "@testing-library/jest-dom/vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { DIRECTORY_DOWN, fakeCloudBackend, ORGS } from "@features/csm-wso2-cloud/test/fakeCloudRequestsBackend";
import { searchFromState } from "@features/csm-wso2-cloud/utils/searchState";
import CloudOrganizationsPage from "./CloudOrganizationsPage";

// QueryErrorState reaches the real API config, which reads window.config at load.
vi.mock("@config/apiConfig", () => ({ apiConfig: { backendUrl: "https://example.test" } }));
vi.mock("@api/backend/client", async (importOriginal) => {
  const { fakeCloudBackend } = await import("@features/csm-wso2-cloud/test/fakeCloudRequestsBackend");
  return { ...(await importOriginal<object>()), useBackendApi: () => fakeCloudBackend.api };
});

function DetailProbe() {
  const location = useLocation();
  return (
    <div>
      <span>detail page</span>
      <span data-testid="from">{(location.state as { from?: string } | null)?.from}</span>
      <span data-testid="from-search">{searchFromState((location.state as { fromState?: unknown } | null)?.fromState)}</span>
    </div>
  );
}

/** Renders the page, with `search` in the history entry's state as a search page keeps it. */
function renderPage(search?: string) {
  const initialEntry = { pathname: "/wso2-cloud/organizations", state: search ? { search } : null };
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={[initialEntry]}>
        <Routes>
          <Route path="/wso2-cloud/organizations" element={<CloudOrganizationsPage />} />
          <Route path="/wso2-cloud/organizations/:organizationId" element={<DetailProbe />} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

function search(value: string) {
  fireEvent.change(screen.getByLabelText("Find an organization"), { target: { value } });
  fireEvent.click(screen.getByRole("button", { name: "Search" }));
}

describe("CloudOrganizationsPage", () => {
  beforeEach(() => fakeCloudBackend.reset());

  it("asks for an exact handle or ID before searching, and says what WSO2 Cloud cannot search", () => {
    renderPage();
    expect(screen.getByText("Enter an organization's exact handle or ID to find it.")).toBeInTheDocument();
    expect(screen.getByText(/does not offer search by part of a handle, name or email/)).toBeInTheDocument();
  });

  it("opens an organisation directly when its exact handle is searched, case ignored", async () => {
    renderPage();
    search("GLOBEX");

    expect(await screen.findByText("detail page")).toBeInTheDocument();
    expect(screen.getByTestId("from")).toHaveTextContent(/^\/wso2-cloud\/organizations$/);
    expect(screen.getByTestId("from-search")).toHaveTextContent("GLOBEX");
    expect(fakeCloudBackend.handleLookups).toEqual(["globex"]);
  });

  it("opens an organisation by its ID without a handle lookup", async () => {
    renderPage();
    search(ORGS.acme.id.toUpperCase());

    expect(await screen.findByText("detail page")).toBeInTheDocument();
    expect(fakeCloudBackend.handleLookups).toEqual([]);
  });

  it("refuses an email or a partial name without asking WSO2 Cloud", () => {
    renderPage();
    search("jane.doe@example.com");
    expect(screen.getByText(/cannot find an organization by email/)).toBeInTheDocument();
    search("Acme Corp");
    expect(screen.getByText(/That is not a handle/)).toBeInTheDocument();
    expect(fakeCloudBackend.handleLookups).toEqual([]);
  });

  it("says when no organisation has the handle", async () => {
    renderPage();
    search("nobody");
    expect(await screen.findByText('No WSO2 Cloud organization has the handle "nobody".')).toBeInTheDocument();
  });

  it("shows WSO2 Cloud's refusal: an ambiguous handle, or the directory not connected", async () => {
    fakeCloudBackend.ambiguousHandles = ["acme"];
    renderPage();
    search("acme");
    expect(await screen.findByText(/More than one WSO2 Cloud organization has this handle/)).toBeInTheDocument();

    fakeCloudBackend.directoryDown = true;
    search("acme-dev");
    expect(await screen.findByText(DIRECTORY_DOWN)).toBeInTheDocument();
  });

  it("lists the match instead of reopening it when reached with the query already in its state", async () => {
    renderPage("globex");

    expect(await screen.findByText("Globex Corporation")).toBeInTheDocument();
    expect(screen.getByText(ORGS.globex.id)).toBeInTheDocument();
    expect(screen.getByText("EU")).toBeInTheDocument();
    expect(screen.queryByText("detail page")).not.toBeInTheDocument();
  });

  it("still opens a match submitted after an empty search", async () => {
    renderPage();
    search("nobody");
    expect(await screen.findByText(/No WSO2 Cloud organization has the handle/)).toBeInTheDocument();
    search("");
    search("acme");

    expect(await screen.findByText("detail page")).toBeInTheDocument();
  });

  it("opens the match when the same query is submitted again", async () => {
    renderPage("globex");
    expect(await screen.findByText("Globex Corporation")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Search" }));

    expect(await screen.findByText("detail page")).toBeInTheDocument();
  });

  it("looks a failed search up again, from Try again or by searching the same handle", async () => {
    fakeCloudBackend.directoryDown = true;
    renderPage("globex");
    expect(await screen.findByText(DIRECTORY_DOWN)).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    await waitFor(() => expect(fakeCloudBackend.handleLookups).toEqual(["globex", "globex"]));

    fakeCloudBackend.directoryDown = false;
    fireEvent.click(screen.getByRole("button", { name: "Search" }));
    expect(await screen.findByText("detail page")).toBeInTheDocument();
  });

  it("keeps the handle out of the URL: it goes back to the list in the history state", async () => {
    renderPage();
    search("acme");
    expect(await screen.findByTestId("from")).toHaveTextContent(/^\/wso2-cloud\/organizations$/);
    expect(screen.getByTestId("from-search")).toHaveTextContent("acme");
  });

  it("opens a found organisation from the keyboard through a link on its handle", async () => {
    renderPage("globex");
    const link = await screen.findByRole("link", { name: ORGS.globex.handle });
    expect(link).toHaveAttribute("href", `/wso2-cloud/organizations/${ORGS.globex.id}`);
    fireEvent.click(link);
    expect(await screen.findByText("detail page")).toBeInTheDocument();
    expect(screen.getByTestId("from-search")).toHaveTextContent("globex");
  });
});
