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
import { fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { DIRECTORY_DOWN, fakeCloudBackend, ORGS, USERS } from "@features/csm-wso2-cloud/test/fakeCloudRequestsBackend";
import CloudUsersPage from "./CloudUsersPage";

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
    </div>
  );
}

function renderPage(initialEntry = "/wso2-cloud/users") {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={[initialEntry]}>
        <Routes>
          <Route path="/wso2-cloud/users" element={<CloudUsersPage />} />
          <Route path="/wso2-cloud/users/:userId" element={<DetailProbe />} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

function search(value: string) {
  fireEvent.change(screen.getByLabelText("Find a user"), { target: { value } });
  fireEvent.click(screen.getByRole("button", { name: "Search" }));
}

describe("CloudUsersPage", () => {
  beforeEach(() => fakeCloudBackend.reset());

  it("lists nobody before a search, and says only an ID can be searched", () => {
    renderPage();
    expect(screen.getByText("Enter a user's ID to find them.")).toBeInTheDocument();
    expect(screen.getByText(/does not offer search by email, name or part of an ID/)).toBeInTheDocument();
    expect(fakeCloudBackend.userLookups).toEqual([]);
  });

  it("finds a user by their ID, case ignored, and opens them keeping the search", async () => {
    renderPage();
    search(USERS.jane.id.toUpperCase());

    const link = await screen.findByRole("link", { name: USERS.jane.email });
    expect(screen.getByText(ORGS.acme.id)).toBeInTheDocument();
    expect(screen.getByText("US")).toBeInTheDocument();
    expect(fakeCloudBackend.userLookups).toEqual([USERS.jane.id]);

    fireEvent.click(link);
    expect(await screen.findByText("detail page")).toBeInTheDocument();
    expect(screen.getByTestId("from")).toHaveTextContent(`/wso2-cloud/users?search=${USERS.jane.id.toUpperCase()}`);
  });

  it("shows a user with no email on file", async () => {
    renderPage(`/wso2-cloud/users?search=${USERS.noEmail.id}`);
    expect(await screen.findByRole("link", { name: "No email on file" })).toBeInTheDocument();
  });

  it("says so when no user has the ID", async () => {
    const missing = "11111111-2222-4333-8444-555555555555";
    renderPage(`/wso2-cloud/users?search=${missing}`);
    expect(await screen.findByText(`No WSO2 Cloud user has the ID "${missing}".`)).toBeInTheDocument();
  });

  it("refuses an email or a name without asking WSO2 Cloud", () => {
    renderPage();
    search("jane.doe@acme.example");
    expect(screen.getByText(/cannot find a user by email/)).toBeInTheDocument();
    search("jane");
    expect(screen.getByText(/That is not a user ID/)).toBeInTheDocument();
    expect(fakeCloudBackend.userLookups).toEqual([]);
  });

  it("shows the backend's words when the directory is not connected, and looks the user up again on Try again", async () => {
    fakeCloudBackend.directoryDown = true;
    renderPage(`/wso2-cloud/users?search=${USERS.jane.id}`);
    expect(await screen.findByText(DIRECTORY_DOWN)).toBeInTheDocument();

    fakeCloudBackend.directoryDown = false;
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(await screen.findByRole("link", { name: USERS.jane.email })).toBeInTheDocument();
  });

  it("looks a failed ID up again when the same ID is searched", async () => {
    fakeCloudBackend.directoryDown = true;
    renderPage(`/wso2-cloud/users?search=${USERS.jane.id}`);
    expect(await screen.findByText(DIRECTORY_DOWN)).toBeInTheDocument();

    fakeCloudBackend.directoryDown = false;
    fireEvent.click(screen.getByRole("button", { name: "Search" }));
    expect(await screen.findByRole("link", { name: USERS.jane.email })).toBeInTheDocument();
  });
});
