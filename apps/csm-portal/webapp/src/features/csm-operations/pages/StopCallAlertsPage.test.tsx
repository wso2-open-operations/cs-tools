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

beforeEach(() => {
  api.get.mockReset();
  api.post.mockReset();
});
afterEach(cleanup);

describe("StopCallAlertsPage", () => {
  it("prefills the type and id from the query string and posts them", async () => {
    api.get.mockResolvedValue({ canStop: true });
    api.post.mockResolvedValue({ id: "x", status: "sent" });
    renderAt("/operations/call-alerts/stop?id=abc-123&type=incident");
    const target = await screen.findByLabelText(/target/i);
    expect(target).toHaveValue("abc-123");
    expect(screen.getByRole("combobox", { name: /type/i })).toHaveTextContent("Incident");
    fireEvent.change(screen.getByLabelText(/reason/i), { target: { value: " done now " } });
    fireEvent.click(screen.getByRole("button", { name: "Stop calls" }));
    await waitFor(() =>
      expect(api.post).toHaveBeenCalledWith("/call-alert-stops", {
        targetType: "incident",
        targetId: "abc-123",
        reason: "done now",
      }),
    );
    expect(await screen.findByText(/Stop request sent\./)).toBeInTheDocument();
  });

  it("decodes a URL-encoded git issue id", async () => {
    api.get.mockResolvedValue({ canStop: true });
    renderAt("/operations/call-alerts/stop?id=example-org%2Frepo%2342&type=git_issue");
    expect(await screen.findByLabelText(/target/i)).toHaveValue("example-org/repo#42");
    expect(screen.getByRole("combobox", { name: /type/i })).toHaveTextContent("SME Git issue");
  });

  it("explains who may stop calls and keeps Stop calls disabled when canStop is false", async () => {
    api.get.mockResolvedValue({ canStop: false });
    renderAt("/operations/call-alerts/stop?id=x&type=case");
    expect(await screen.findByText(/only CRE, SRE and SME rota admins/i)).toBeInTheDocument();
    expect(screen.getByRole("combobox", { name: /type/i })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Stop calls" })).toBeDisabled();
  });

  it("keeps the type selector after a denial for the selected type, so the type can be switched back", async () => {
    api.get.mockImplementation(async (path: string) => ({ canStop: path.includes("targetType=case") }));
    renderAt("/operations/call-alerts/stop?id=x&type=incident");
    expect(await screen.findByText(/only CRE, SRE and SME rota admins/i)).toBeInTheDocument();
    const select = screen.getByRole("combobox", { name: /type/i });
    expect(screen.getByRole("button", { name: "Stop calls" })).toBeDisabled();
    fireEvent.mouseDown(select);
    fireEvent.click(await screen.findByRole("option", { name: "Case" }));
    await waitFor(() => expect(screen.getByRole("button", { name: "Stop calls" })).toBeEnabled());
    expect(screen.queryByText(/only CRE, SRE and SME rota admins/i)).not.toBeInTheDocument();
  });

  it("keeps Stop calls unavailable and shows a retryable error when the permission check fails, until Try again succeeds", async () => {
    api.get.mockRejectedValueOnce(new BackendApiError(500, "boom", undefined));
    api.get.mockRejectedValueOnce(new BackendApiError(500, "boom", undefined));
    api.get.mockResolvedValue({ canStop: true });
    renderAt("/operations/call-alerts/stop?id=x&type=case");
    expect(await screen.findByText("We couldn't check whether you may stop call alerts.")).toBeInTheDocument();
    expect(screen.queryByText(/only CRE, SRE and SME rota admins/i)).not.toBeInTheDocument();
    fireEvent.change(screen.getByLabelText(/reason/i), { target: { value: "done now" } });
    expect(screen.getByRole("button", { name: "Stop calls" })).toBeDisabled();
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    await waitFor(() => expect(screen.getByRole("button", { name: "Stop calls" })).toBeEnabled());
    expect(screen.queryByText("We couldn't check whether you may stop call alerts.")).not.toBeInTheDocument();
  });

  it("treats a 403 on the permission check as a denial, not an error", async () => {
    api.get.mockRejectedValue(new BackendApiError(403, "no", undefined));
    renderAt("/operations/call-alerts/stop?id=x&type=case");
    expect(await screen.findByText(/only CRE, SRE and SME rota admins/i)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Try again" })).not.toBeInTheDocument();
  });

  it("counts the reason in Unicode code points", async () => {
    api.get.mockResolvedValue({ canStop: true });
    renderAt("/operations/call-alerts/stop?id=x&type=case");
    const field = await screen.findByLabelText(/reason/i);
    fireEvent.change(field, { target: { value: `${"a".repeat(499)}\u{1F642}` } });
    expect(screen.getByText("500/500")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Stop calls" })).toBeEnabled();
    fireEvent.change(field, { target: { value: "\u{1F642}a" } });
    expect(screen.getByText("2/500")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Stop calls" })).toBeDisabled();
  });

  it("clears the old submission error when any editable field changes", async () => {
    api.get.mockResolvedValue({ canStop: true });
    api.post.mockRejectedValue(new BackendApiError(403, "Only rota admins can stop calls", undefined));
    renderAt("/operations/call-alerts/stop?id=x&type=case");
    const submitFailing = async (): Promise<void> => {
      fireEvent.change(screen.getByLabelText(/reason/i), { target: { value: "because" } });
      fireEvent.click(screen.getByRole("button", { name: "Stop calls" }));
      expect(await screen.findByText("Only rota admins can stop calls")).toBeInTheDocument();
    };
    await screen.findByLabelText(/reason/i);
    await submitFailing();
    fireEvent.change(screen.getByLabelText(/reason/i), { target: { value: "because 2" } });
    await waitFor(() => expect(screen.queryByText("Only rota admins can stop calls")).not.toBeInTheDocument());
    await submitFailing();
    fireEvent.change(screen.getByLabelText(/target/i), { target: { value: "y" } });
    await waitFor(() => expect(screen.queryByText("Only rota admins can stop calls")).not.toBeInTheDocument());
    await submitFailing();
    fireEvent.mouseDown(screen.getByRole("combobox", { name: /type/i }));
    fireEvent.click(await screen.findByRole("option", { name: "Incident" }));
    await waitFor(() => expect(screen.queryByText("Only rota admins can stop calls")).not.toBeInTheDocument());
  });
});
