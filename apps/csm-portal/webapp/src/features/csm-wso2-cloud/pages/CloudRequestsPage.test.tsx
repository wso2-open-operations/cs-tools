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
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { fakeCloudBackend } from "@features/csm-wso2-cloud/test/fakeCloudRequestsBackend";
import { WSO2_CLOUD_REQUESTS_REFRESH_MS } from "@features/csm-wso2-cloud/api/queryKeys";
import CloudRequestsPage from "./CloudRequestsPage";

/** The number shown beside a tab's label, or null when it shows none. */
function tabCount(label: string): string | null {
  const tab = screen.getByRole("tab", { name: new RegExp(`^${label}`) });
  return within(tab).queryByLabelText(/pending$/)?.textContent ?? null;
}

vi.mock("@api/backend/client", async () => {
  const { fakeCloudBackend } = await import("@features/csm-wso2-cloud/test/fakeCloudRequestsBackend");
  return { useBackendApi: () => fakeCloudBackend.api };
});
vi.mock("@hooks/useIdTokenClaims", () => ({
  useIdTokenClaims: () => ({ email: "engineer@example.com" }),
}));

function renderPage(tab: string) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={[`/wso2-cloud/requests?tab=${tab}`]}>
        <Routes>
          <Route path="/wso2-cloud/requests" element={<CloudRequestsPage />} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

describe("CloudRequestsPage", () => {
  beforeEach(() => fakeCloudBackend.reset());
  afterEach(() => vi.useRealTimers());

  it("shows how many requests are pending next to My requests and Pending approvals", async () => {
    // One pending request is seeded (someone else's); add one of yours.
    fakeCloudBackend.raise({ type: "disable_user", targetId: "u-1003", reason: "Customer asked us to." });
    renderPage("pending");

    await waitFor(() => expect(tabCount("My requests")).toBe("1"));
    expect(tabCount("Pending approvals")).toBe("2");
    expect(tabCount("Resolved")).toBeNull();
  });

  it("counts your requests whatever the letter case of the email they were raised with", async () => {
    fakeCloudBackend.raise(
      { type: "disable_user", targetId: "u-1003", reason: "Customer asked us to." },
      " Engineer@Example.com ",
    );
    renderPage("mine");

    await waitFor(() => expect(tabCount("My requests")).toBe("1"));
    // Lists show the id: the email is not stored (WSO2 Cloud's Directory API terms).
    expect(screen.getByText("u-1003")).toBeInTheDocument();
  });

  it("shows no number on a tab with nothing pending", async () => {
    renderPage("mine");

    await waitFor(() => expect(tabCount("Pending approvals")).toBe("1"));
    expect(tabCount("My requests")).toBeNull();
  });

  it("still queues a pending request that more than 2,000 newer ones came after", async () => {
    const [old] = fakeCloudBackend.requests.filter((r) => r.status === "pending");
    const newer = Array.from({ length: 2001 }, (_, i) => ({
      ...old,
      id: `decided-${i}`,
      number: `WCR9${String(i).padStart(6, "0")}`,
      status: "rejected" as const,
      requestedOn: "2030-01-01T00:00:00Z",
    }));
    fakeCloudBackend.requests = [...newer, old];
    renderPage("pending");

    expect(await screen.findByText(old.number)).toBeInTheDocument();
    expect(tabCount("Pending approvals")).toBe("1");
    expect(screen.getByText(/Every pending request is listed/)).toBeInTheDocument();
  });

  it("picks up a request raised by someone else without a reload", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    renderPage("pending");
    await waitFor(() => expect(tabCount("Pending approvals")).toBe("1"));

    const request = fakeCloudBackend.raise(
      { type: "lock_user", targetId: "u-1001", reason: "Suspicious sign-ins." },
      "someone@example.com",
    );
    await vi.advanceTimersByTimeAsync(WSO2_CLOUD_REQUESTS_REFRESH_MS);

    expect(await screen.findByText(request.number)).toBeInTheDocument();
    expect(tabCount("Pending approvals")).toBe("2");
  });

  it("cancels one of your own pending requests from My requests", async () => {
    const request = fakeCloudBackend.raise({
      type: "disable_user",
      targetId: "u-1003",
      reason: "Customer asked us to.",
    });
    renderPage("mine");

    const row = (await screen.findByText(request.number)).closest("tr");
    if (!row) throw new Error("request row not rendered");
    fireEvent.click(within(row).getByRole("button", { name: "Cancel" }));

    const dialog = await screen.findByRole("dialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "Cancel request" }));

    expect(await screen.findByText("You have not raised any requests.")).toBeInTheDocument();
  });

  it("asks for a reason before rejecting, and shows it with the decision", async () => {
    const request = fakeCloudBackend.raise(
      { type: "lock_user", targetId: "u-1001", reason: "Suspicious sign-ins." },
      "someone@example.com",
    );
    renderPage("pending");

    const row = (await screen.findByText(request.number)).closest("tr");
    if (!row) throw new Error("request row not rendered");
    fireEvent.click(within(row).getByRole("button", { name: `Reject ${request.number}` }));

    const dialog = await screen.findByRole("dialog");
    const confirm = within(dialog).getByRole("button", { name: "Reject request" });
    expect(confirm).toBeDisabled();

    fireEvent.change(within(dialog).getByRole("textbox", { name: /Reason/ }), {
      target: { value: "Raised for the wrong account." },
    });
    fireEvent.click(confirm);

    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(screen.queryByText(request.number)).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("tab", { name: "Resolved" }));

    const resolved = (await screen.findByText(request.number)).closest("tr");
    if (!resolved) throw new Error("resolved row not rendered");
    expect(within(resolved).getByText("Rejected")).toBeInTheDocument();
    expect(within(resolved).getByText("Raised for the wrong account.")).toBeInTheDocument();
  });

  it("keeps an approval that could not be applied pending and says why", async () => {
    const lock = fakeCloudBackend.raise(
      { type: "lock_user", targetId: "u-1002", reason: "Suspicious sign-ins." },
      "someone@example.com",
    );
    fakeCloudBackend.applyError = "WSO2 Cloud is not connected yet, so the change cannot be applied. The request stays pending.";
    renderPage("pending");

    const row = (await screen.findByText(lock.number)).closest("tr");
    if (!row) throw new Error("request row not rendered");
    fireEvent.click(within(row).getByRole("button", { name: `Approve ${lock.number}` }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "Approve request" }));

    expect(await within(dialog).findByText(/WSO2 Cloud is not connected yet/)).toBeInTheDocument();
    expect(within(row).getByText("Pending")).toBeInTheDocument();
  });

  it("asks before approving, restating the change, and approves nothing on Go back", async () => {
    const lock = fakeCloudBackend.raise(
      { type: "lock_user", targetId: "u-1003", reason: "Suspicious sign-ins." },
      "someone@example.com",
    );
    renderPage("pending");

    const row = (await screen.findByText(lock.number)).closest("tr");
    if (!row) throw new Error("request row not rendered");
    fireEvent.click(within(row).getByRole("button", { name: `Approve ${lock.number}` }));

    const dialog = await screen.findByRole("dialog", { name: `Approve ${lock.number}?` });
    expect(within(dialog).getByText(/raised by someone@example.com/)).toBeInTheDocument();
    expect(within(dialog).getByText("Reason: Suspicious sign-ins.")).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "Go back" }));

    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(fakeCloudBackend.requests.find((r) => r.id === lock.id)?.status).toBe("pending");
  });
});
