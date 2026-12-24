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
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";

const api = { get: vi.fn(), post: vi.fn() };
vi.mock("@api/backend/client", async (orig) => ({
  ...(await orig<typeof import("@api/backend/client")>()),
  useBackendApi: () => api,
}));
vi.mock("@config/apiConfig", () => ({ apiConfig: { backendUrl: "https://example.test" } }));
vi.mock("@context/success-banner/SuccessBannerContext", () => ({ useSuccessBanner: () => ({ showSuccess: vi.fn() }) }));

import { BackendApiError } from "@api/backend/client";
import type { CallAlertChain } from "@features/csm-operations/api/useCallAlertChains";
import CallAlertsTab from "./CallAlertsTab";

const ID = "11111111-1111-1111-1111-111111111111";

function wrap(ui: React.ReactElement) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(<QueryClientProvider client={qc}>{ui}</QueryClientProvider>);
}

const base: CallAlertChain = {
  chainId: `CRE:case:${ID}:1765267200`,
  targetType: "case",
  targetId: ID,
  ladder: "CRE",
  priority: "P1",
  channel: "call",
  status: "running",
  startedAt: "2026-12-09T08:00:00Z",
  nextAt: "2026-12-09T08:21:00Z",
  reportedAt: "2026-12-09T08:07:00Z",
  levels: [
    {
      level: "L0",
      role: "First responders",
      at: "2026-12-09T08:06:00Z",
      calls: [{ name: "Amy Example", attempt: 1, at: "2026-12-09T08:06:00Z", outcome: "called" }],
    },
    {
      level: "L1",
      role: "Team lead",
      at: "2026-12-09T08:21:00Z",
      calls: [{ name: "Bo Example", attempt: 1, at: "2026-12-09T08:21:00Z", outcome: "scheduled" }],
    },
  ],
};

beforeEach(() => {
  api.get.mockReset();
  api.post.mockReset();
});
afterEach(cleanup);

describe("CallAlertsTab stop dialog", () => {
  it("refetches the chains when the stop dialog is closed", async () => {
    api.get.mockResolvedValue({ chains: [base] });
    wrap(<CallAlertsTab targetType="case" targetId={ID} noun="case" />);
    fireEvent.click(await screen.findByRole("button", { name: "Stop calls" }));
    const dialog = await screen.findByRole("dialog", { name: "Stop call alerts" });
    expect(api.get).toHaveBeenCalledTimes(1);
    fireEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(api.get).toHaveBeenCalledTimes(2));
    expect(api.get).toHaveBeenLastCalledWith(`/call-alert-chains?targetType=case&targetId=${ID}`);
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Stop call alerts" })).not.toBeInTheDocument());
  });
});

describe("CallAlertsTab current level", () => {
  it("puts the Now marker and the highlight on the current level only", async () => {
    api.get.mockResolvedValue({ chains: [base] });
    wrap(<CallAlertsTab targetType="case" targetId={ID} noun="case" />);
    const section = await screen.findByRole("region", { name: "Current CRE call chain" });
    const l0 = within(section).getByRole("row", { name: /Amy Example/ });
    const l1 = within(section).getByRole("row", { name: /Bo Example/ });
    expect(within(section).getAllByText("Now")).toHaveLength(1);
    expect(within(l0).getByText("Now")).toBeInTheDocument();
    expect(within(l1).queryByText("Now")).not.toBeInTheDocument();
    // The highlight is a background on the current level's row only.
    expect(getComputedStyle(l0).backgroundColor).not.toBe("");
    expect(getComputedStyle(l0).backgroundColor).not.toBe(getComputedStyle(l1).backgroundColor);
  });

  it("shows no Now marker on a chain that is not running", async () => {
    api.get.mockResolvedValue({ chains: [{ ...base, status: "acknowledged", endedAt: "2026-12-09T08:10:00Z" }] });
    wrap(<CallAlertsTab targetType="case" targetId={ID} noun="case" />);
    await screen.findByRole("region", { name: "Latest CRE call chain" });
    expect(screen.queryByText("Now")).not.toBeInTheDocument();
  });
});

describe("CallAlertsTab states", () => {
  it("shows the no-access text on a 401", async () => {
    api.get.mockRejectedValue(new BackendApiError(401, "no", undefined));
    wrap(<CallAlertsTab targetType="case" targetId={ID} noun="case" />);
    expect(await screen.findByText("You don't have access to call alerts.")).toBeInTheDocument();
    expect(screen.queryByText("Could not load the call alerts.")).not.toBeInTheDocument();
  });

  it("shows a loading skeleton while the chains load", () => {
    api.get.mockReturnValue(new Promise(() => {}));
    const { container } = wrap(<CallAlertsTab targetType="case" targetId={ID} noun="case" />);
    expect(container.querySelectorAll(".MuiSkeleton-root").length).toBeGreaterThan(0);
    expect(screen.queryByText(/No call alerts for this/)).not.toBeInTheDocument();
  });

  it("words the empty state for a case: 'No call alerts for this case yet.'", async () => {
    api.get.mockResolvedValue({ chains: [] });
    wrap(<CallAlertsTab targetType="case" targetId={ID} noun="case" />);
    expect(await screen.findByText("No call alerts for this case yet.")).toBeInTheDocument();
  });
});

describe("CallAlertsTab levels table", () => {
  it("says 'No calls were planned.' for a chain with no levels", async () => {
    api.get.mockResolvedValue({ chains: [{ ...base, status: "ended", levels: [] }] });
    wrap(<CallAlertsTab targetType="case" targetId={ID} noun="case" />);
    expect(await screen.findByText("No calls were planned.")).toBeInTheDocument();
    expect(screen.queryByRole("table")).not.toBeInTheDocument();
  });

  it("says 'Nobody to call' for a level that has nobody", async () => {
    const chain: CallAlertChain = {
      ...base,
      levels: [{ level: "L0", role: "First responders", at: "2026-12-09T08:06:00Z", calls: [], issues: ["NO_RECIPIENTS"] }],
    };
    api.get.mockResolvedValue({ chains: [chain] });
    wrap(<CallAlertsTab targetType="case" targetId={ID} noun="case" />);
    expect(await screen.findByText("Nobody to call")).toBeInTheDocument();
    expect(screen.getByText("Nobody on duty")).toBeInTheDocument();
  });

  it("adds an '(attempt n)' suffix from the second attempt on", async () => {
    const chain: CallAlertChain = {
      ...base,
      levels: [
        {
          level: "L0",
          role: "First responders",
          at: "2026-12-09T08:06:00Z",
          calls: [
            { name: "Amy Example", attempt: 1, at: "2026-12-09T08:06:00Z", outcome: "called" },
            { name: "Amy Example", attempt: 2, at: "2026-12-09T08:11:00Z", outcome: "called" },
          ],
        },
      ],
    };
    api.get.mockResolvedValue({ chains: [chain] });
    wrap(<CallAlertsTab targetType="case" targetId={ID} noun="case" />);
    expect(await screen.findByText("Amy Example (attempt 2)")).toBeInTheDocument();
    expect(screen.queryByText(/\(attempt 1\)/)).not.toBeInTheDocument();
    expect(screen.getByText("Amy Example")).toBeInTheDocument();
  });

  it.each([
    ["call", "Calls"],
    ["chat", "Chat cards"],
    ["log", "Log only"],
  ])("labels the %s channel as '%s'", async (channel, label) => {
    api.get.mockResolvedValue({ chains: [{ ...base, channel }] });
    wrap(<CallAlertsTab targetType="case" targetId={ID} noun="case" />);
    const section = await screen.findByRole("region", { name: "Current CRE call chain" });
    expect(within(section).getByText(`CRE ladder · P1 · ${label}`)).toBeInTheDocument();
  });

  it("shows 'Logged only (nobody contacted)' for a called step on a log-only chain", async () => {
    api.get.mockResolvedValue({ chains: [{ ...base, channel: "log" }] });
    wrap(<CallAlertsTab targetType="case" targetId={ID} noun="case" />);
    const section = await screen.findByRole("region", { name: "Current CRE call chain" });
    const row = within(section).getByRole("row", { name: /Amy Example/ });
    expect(within(row).getByText("Logged only (nobody contacted)")).toBeInTheDocument();
    expect(within(row).queryByText("Called")).not.toBeInTheDocument();
  });
});
