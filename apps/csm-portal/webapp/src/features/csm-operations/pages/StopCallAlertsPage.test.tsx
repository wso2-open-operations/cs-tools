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

import StopCallAlertsPage from "./StopCallAlertsPage";

function renderAt(url: string) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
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
    expect(await screen.findByText(/Call alerts stopped\. The calls end within a minute\./)).toBeInTheDocument();
  });

  it("decodes a URL-encoded git issue id", async () => {
    api.get.mockResolvedValue({ canStop: true });
    renderAt("/operations/call-alerts/stop?id=example-org%2Frepo%2342&type=git_issue");
    expect(await screen.findByLabelText(/target/i)).toHaveValue("example-org/repo#42");
    expect(screen.getByRole("combobox", { name: /type/i })).toHaveTextContent("SME Git issue");
  });

  it("hides the form and explains who may stop calls when canStop is false", async () => {
    api.get.mockResolvedValue({ canStop: false });
    renderAt("/operations/call-alerts/stop?id=x&type=case");
    expect(await screen.findByText(/only CRE, SRE and SME rota admins/i)).toBeInTheDocument();
    expect(screen.queryByLabelText(/reason/i)).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Stop calls" })).not.toBeInTheDocument();
  });
});
