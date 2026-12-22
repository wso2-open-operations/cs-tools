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
import { fireEvent, render, screen, within } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { DIRECTORY_DOWN, fakeCloudBackend, ORGS, USERS } from "@features/csm-wso2-cloud/test/fakeCloudRequestsBackend";
import CloudUserDetailPage from "./CloudUserDetailPage";

// QueryErrorState reaches the real API config, which reads window.config at load.
vi.mock("@config/apiConfig", () => ({ apiConfig: { backendUrl: "https://example.test" } }));
vi.mock("@api/backend/client", async (importOriginal) => {
  const { fakeCloudBackend } = await import("@features/csm-wso2-cloud/test/fakeCloudRequestsBackend");
  return { ...(await importOriginal<object>()), useBackendApi: () => fakeCloudBackend.api };
});
vi.mock("@hooks/useIdTokenClaims", () => ({
  useIdTokenClaims: () => ({ email: "engineer@example.com" }),
}));

const JANE = USERS.jane;

/** Shows the state the user's organization link was opened with. */
function OrganizationProbe() {
  return <span data-testid="state">{JSON.stringify(useLocation().state)}</span>;
}

function renderPage(userId: string, state?: unknown) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={[{ pathname: `/wso2-cloud/users/${userId}`, state }]}>
        <Routes>
          <Route path="/wso2-cloud/users/:userId" element={<CloudUserDetailPage />} />
          <Route path="/wso2-cloud/organizations/:organizationId" element={<OrganizationProbe />} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

describe("CloudUserDetailPage", () => {
  beforeEach(() => fakeCloudBackend.reset());

  it("shows the user's email, organisation and region, and what WSO2 Cloud does not give", async () => {
    renderPage(JANE.id);

    expect(await screen.findByRole("heading", { name: JANE.email })).toBeInTheDocument();
    expect(await screen.findByRole("link", { name: ORGS.acme.handle })).toHaveAttribute(
      "href",
      `/wso2-cloud/organizations/${ORGS.acme.id}`,
    );
    expect(screen.getByText("US")).toBeInTheDocument();
    expect(screen.getAllByText("Not available from WSO2 Cloud yet")).toHaveLength(6);
  });

  it("gives the organization this page's own way back, so Back twice returns to the search", async () => {
    const state = { from: "/wso2-cloud/users", fromState: { search: JANE.id } };
    renderPage(JANE.id, state);
    fireEvent.click(await screen.findByRole("link", { name: ORGS.acme.handle }));
    expect(JSON.parse((await screen.findByTestId("state")).textContent ?? "")).toEqual({
      from: `/wso2-cloud/users/${JANE.id}`,
      fromState: state,
    });
  });

  it("asks only for this user's pending requests", async () => {
    fakeCloudBackend.raise({ type: "lock_user", targetId: JANE.id, reason: "Suspicious sign-ins." }, "someone@example.com");
    const post = vi.spyOn(fakeCloudBackend.api, "post");
    renderPage(JANE.id);
    expect(await screen.findByText(/Waiting for approval: Lock user/)).toBeInTheDocument();
    const searches = post.mock.calls.filter(([path]) => path === "/wso2-cloud-requests/search");
    post.mockRestore();
    expect(searches).toHaveLength(1);
    expect(searches[0][1]).toMatchObject({ filters: { statuses: ["pending"], targetId: JANE.id } });
  });

  it("offers every action, because WSO2 Cloud does not say whether a user is locked or disabled", async () => {
    renderPage(JANE.id);
    await screen.findByRole("heading", { name: JANE.email });
    for (const name of ["Lock", "Unlock", "Disable", "Enable", "Delete"]) {
      expect(screen.getByRole("button", { name })).toBeInTheDocument();
    }
  });

  it("raises a request instead of changing the user, and says it is waiting", async () => {
    renderPage(JANE.id);
    fireEvent.click(await screen.findByRole("button", { name: "Disable" }));

    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText(/Nothing changes until it is approved/)).toBeInTheDocument();
    fireEvent.change(within(dialog).getByRole("textbox", { name: /Reason/ }), {
      target: { value: "Customer asked us to." },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: "Request disable" }));

    expect(await screen.findByText(/Request raised/)).toBeInTheDocument();
    expect(await screen.findByText(/Waiting for approval: Disable user/)).toBeInTheDocument();
    expect(fakeCloudBackend.requests[0]).toMatchObject({ type: "disable_user", targetId: JANE.id });
  });

  it("says why when the same request is already waiting", async () => {
    fakeCloudBackend.raise({ type: "lock_user", targetId: JANE.id, reason: "Suspicious sign-ins." }, "someone@example.com");
    renderPage(JANE.id);
    fireEvent.click(await screen.findByRole("button", { name: "Lock" }));

    const dialog = await screen.findByRole("dialog");
    fireEvent.change(within(dialog).getByRole("textbox", { name: /Reason/ }), {
      target: { value: "Suspicious sign-ins." },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: "Request lock" }));

    expect(await within(dialog).findByText(/lock user request for this target is already pending/)).toBeInTheDocument();
  });

  it("needs a reason before a lock or disable can be requested", async () => {
    renderPage(JANE.id);
    fireEvent.click(await screen.findByRole("button", { name: "Lock" }));

    const dialog = await screen.findByRole("dialog");
    const request = within(dialog).getByRole("button", { name: "Request lock" });
    expect(request).toBeDisabled();

    const reason = within(dialog).getByRole("textbox", { name: /Reason/ });
    fireEvent.change(reason, { target: { value: "   " } });
    expect(request).toBeDisabled();
    fireEvent.change(reason, { target: { value: "Suspicious sign-ins." } });
    expect(request).toBeEnabled();
  });

  it("does not ask for a reason to unlock, enable or delete", async () => {
    renderPage(JANE.id);
    for (const [button, confirm] of [
      ["Unlock", "Request unlock"],
      ["Enable", "Request enable"],
      ["Delete", "Request deletion"],
    ]) {
      fireEvent.click(await screen.findByRole("button", { name: button }));
      const dialog = await screen.findByRole("dialog");
      expect(within(dialog).queryByRole("textbox", { name: /Reason/ })).not.toBeInTheDocument();
      expect(within(dialog).getByRole("button", { name: confirm })).toBeEnabled();
      fireEvent.click(within(dialog).getByRole("button", { name: "Go back" }));
      await vi.waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    }
  });

  it("titles a user with no email by their ID", async () => {
    renderPage(USERS.noEmail.id);
    expect(await screen.findByRole("heading", { name: USERS.noEmail.id })).toBeInTheDocument();
  });

  it("says so when there is no such user", async () => {
    renderPage("11111111-2222-4333-8444-555555555555");
    expect(await screen.findByText("User not found")).toBeInTheDocument();
  });

  it("shows the backend's words when the directory is not connected", async () => {
    fakeCloudBackend.directoryDown = true;
    renderPage(JANE.id);
    expect(await screen.findByText(DIRECTORY_DOWN)).toBeInTheDocument();
  });
});
