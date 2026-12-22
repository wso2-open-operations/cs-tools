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

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";

const api = { get: vi.fn(), post: vi.fn() };
vi.mock("@api/backend/client", async (orig) => ({
  ...(await orig<typeof import("@api/backend/client")>()),
  useBackendApi: () => api,
}));
vi.mock("@config/apiConfig", () => ({ apiConfig: { backendUrl: "https://example.test" } }));

import { BackendApiError } from "@api/backend/client";
import StopCallAlertsPage from "./StopCallAlertsPage";

function renderAt(url: string) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false, retryDelay: 1 } } });
  return render(
    <QueryClientProvider client={qc}>
      <MemoryRouter initialEntries={[url]}>
        <StopCallAlertsPage />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

const typeSelect = (): HTMLElement => screen.getByRole("combobox", { name: /type/i });
const stopButton = (): HTMLElement => screen.getByRole("button", { name: "Stop calls" });
const openLink = (): HTMLElement | null => screen.queryByRole("link", { name: /^Open the / });

beforeEach(() => {
  api.get.mockReset();
  api.post.mockReset();
});
afterEach(cleanup);

describe("StopCallAlertsPage type from the link", () => {
  it("falls back to Case when ?type is missing", async () => {
    api.get.mockResolvedValue({ canStop: true });
    renderAt("/operations/call-alerts/stop?id=abc");
    await screen.findByLabelText(/target/i);
    expect(typeSelect()).toHaveTextContent("Case");
    await waitFor(() => expect(api.get).toHaveBeenCalledWith("/call-alert-stops/permission?targetType=case"));
  });

  it("falls back to Case when ?type is unknown", async () => {
    api.get.mockResolvedValue({ canStop: true });
    renderAt("/operations/call-alerts/stop?id=abc&type=banana");
    await screen.findByLabelText(/target/i);
    expect(typeSelect()).toHaveTextContent("Case");
    await waitFor(() => expect(api.get).toHaveBeenCalledWith("/call-alert-stops/permission?targetType=case"));
  });

  it("shows the mail_alert hint and submits mail_alert", async () => {
    api.get.mockResolvedValue({ canStop: true });
    api.post.mockResolvedValue({ id: "x", status: "sent" });
    renderAt("/operations/call-alerts/stop?id=example-rule&type=mail_alert");
    expect(await screen.findByText("The alert email rule's name.")).toBeInTheDocument();
    expect(typeSelect()).toHaveTextContent("Alert email rule");
    await waitFor(() => expect(stopButton()).toBeEnabled());
    fireEvent.click(stopButton());
    await waitFor(() =>
      expect(api.post).toHaveBeenCalledWith("/call-alert-stops", {
        targetType: "mail_alert",
        targetId: "example-rule",
        reason: "False alarm",
      }),
    );
  });

  it("shows no record link for git_issue and mail_alert, before or after a stop", async () => {
    api.get.mockResolvedValue({ canStop: true });
    api.post.mockResolvedValue({ id: "x", status: "sent" });
    const first = renderAt("/operations/call-alerts/stop?id=example-org%2Frepo%2342&type=git_issue");
    await screen.findByLabelText(/target/i);
    expect(openLink()).toBeNull();
    await waitFor(() => expect(stopButton()).toBeEnabled());
    fireEvent.click(stopButton());
    expect(await screen.findByText("Stop request sent.")).toBeInTheDocument();
    expect(openLink()).toBeNull();
    first.unmount();

    renderAt("/operations/call-alerts/stop?id=example-rule&type=mail_alert");
    await screen.findByLabelText(/target/i);
    expect(openLink()).toBeNull();
  });
});

describe("StopCallAlertsPage record link and id", () => {
  it("shows 'Open the case' with the case href before a stop and after success, using the trimmed id", async () => {
    api.get.mockResolvedValue({ canStop: true });
    api.post.mockResolvedValue({ id: "x", status: "sent" });
    renderAt("/operations/call-alerts/stop?id=%20case-1%20&type=case");
    await screen.findByLabelText(/target/i);
    expect(screen.getByRole("link", { name: "Open the case" })).toHaveAttribute("href", "/cases/case-1");
    await waitFor(() => expect(stopButton()).toBeEnabled());
    fireEvent.click(stopButton());
    expect(await screen.findByText("Stop request sent.")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Open the case" })).toHaveAttribute("href", "/cases/case-1");
    expect(api.post).toHaveBeenCalledWith("/call-alert-stops", {
      targetType: "case",
      targetId: "case-1",
      reason: "False alarm",
    });
  });

  it("shows 'Open the incident' with the incident href before a stop and after success", async () => {
    api.get.mockResolvedValue({ canStop: true });
    api.post.mockResolvedValue({ id: "x", status: "sent" });
    renderAt("/operations/call-alerts/stop?id=inc-1&type=incident");
    await screen.findByLabelText(/target/i);
    expect(screen.getByRole("link", { name: "Open the incident" })).toHaveAttribute(
      "href",
      "/operations/incidents/inc-1",
    );
    await waitFor(() => expect(stopButton()).toBeEnabled());
    fireEvent.click(stopButton());
    expect(await screen.findByText("Stop request sent.")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Open the incident" })).toHaveAttribute(
      "href",
      "/operations/incidents/inc-1",
    );
  });

  it("keeps Stop disabled while the id is empty or only spaces", async () => {
    api.get.mockResolvedValue({ canStop: true });
    renderAt("/operations/call-alerts/stop?type=case");
    const target = await screen.findByLabelText(/target/i);
    await waitFor(() => expect(api.get).toHaveBeenCalled());
    await waitFor(() => expect(screen.queryByText("Checking your access...")).not.toBeInTheDocument());
    expect(stopButton()).toBeDisabled();
    fireEvent.change(target, { target: { value: "   " } });
    expect(stopButton()).toBeDisabled();
    fireEvent.change(target, { target: { value: "case-1" } });
    expect(stopButton()).toBeEnabled();
  });
});

describe("StopCallAlertsPage permission and sending states", () => {
  it("shows 'Checking your access...' while the permission loads", async () => {
    api.get.mockReturnValue(new Promise(() => {}));
    renderAt("/operations/call-alerts/stop?id=abc&type=case");
    expect(await screen.findByText("Checking your access...")).toBeInTheDocument();
    expect(stopButton()).toBeDisabled();
  });

  it("treats a 401 on the permission check as a denial, not an error", async () => {
    api.get.mockRejectedValue(new BackendApiError(401, "no", undefined));
    renderAt("/operations/call-alerts/stop?id=abc&type=case");
    expect(await screen.findByText(/only CRE, SRE and SME rota admins/i)).toBeInTheDocument();
    expect(screen.queryByText("We couldn't check whether you may stop call alerts.")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Try again" })).not.toBeInTheDocument();
    expect(stopButton()).toBeDisabled();
  });

  it("hides the form on success", async () => {
    api.get.mockResolvedValue({ canStop: true });
    api.post.mockResolvedValue({ id: "x", status: "sent" });
    renderAt("/operations/call-alerts/stop?id=abc&type=case");
    await waitFor(() => expect(stopButton()).toBeEnabled());
    fireEvent.click(stopButton());
    expect(await screen.findByText("Stop request sent.")).toBeInTheDocument();
    expect(screen.queryByLabelText(/reason/i)).not.toBeInTheDocument();
    expect(screen.queryByLabelText(/target/i)).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Stop calls" })).not.toBeInTheDocument();
  });

  it("disables the type select, the target and the reason while sending", async () => {
    api.get.mockResolvedValue({ canStop: true });
    api.post.mockReturnValue(new Promise(() => {}));
    renderAt("/operations/call-alerts/stop?id=abc&type=case");
    await waitFor(() => expect(stopButton()).toBeEnabled());
    expect(typeSelect()).not.toHaveAttribute("aria-disabled", "true");
    fireEvent.click(stopButton());
    await waitFor(() => expect(typeSelect()).toHaveAttribute("aria-disabled", "true"));
    expect(screen.getByLabelText(/target/i)).toBeDisabled();
    expect(screen.getByLabelText(/reason/i)).toBeDisabled();
    expect(screen.getByRole("button", { name: /stop calls/i })).toBeDisabled();
  });
});
