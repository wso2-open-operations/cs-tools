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
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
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
import { CaseTabVisibilityProvider } from "@context/case-tabs/CaseTabVisibilityContext";
import CallAlertsTab from "./CallAlertsTab";

const ID = "11111111-1111-1111-1111-111111111111";

function wrap(ui: React.ReactElement) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(<QueryClientProvider client={qc}>{ui}</QueryClientProvider>);
}

const running: CallAlertChain = {
  chainId: `CRE:case:${ID}:1765267200`,
  targetType: "case",
  targetId: ID,
  ladder: "CRE",
  reference: "CS0001234",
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
      calls: [
        { name: "Amy Example", attempt: 1, at: "2026-12-09T08:06:00Z", outcome: "called" },
        { name: "Unnamed", attempt: 1, at: "2026-12-09T08:06:00Z", outcome: "called", held: true },
      ],
      issues: ["NO_NUMBER"],
    },
    {
      level: "L1",
      role: "Team lead",
      at: "2026-12-09T08:21:00Z",
      calls: [{ name: "Bo Example", attempt: 1, at: "2026-12-09T08:21:00Z", outcome: "scheduled" }],
    },
  ],
};

const earlier: CallAlertChain = {
  ...running,
  chainId: `CRE:case:${ID}:1765180800`,
  status: "acknowledged",
  endReason: "Acknowledged",
  startedAt: "2026-12-08T08:00:00Z",
  endedAt: "2026-12-08T08:09:00Z",
  nextAt: undefined,
  levels: [
    {
      level: "L0",
      role: "First responders",
      at: "2026-12-08T08:06:00Z",
      calls: [{ name: "Cal Example", attempt: 1, at: "2026-12-08T08:06:00Z", outcome: "called" }],
    },
  ],
};

const sreFinished: CallAlertChain = {
  ...earlier,
  chainId: `SRE:case:${ID}:1765267201`,
  ladder: "SRE",
  priority: "CATASTROPHIC",
  status: "finished",
  endReason: undefined,
  startedAt: "2026-12-09T08:00:01Z",
  endedAt: "2026-12-09T08:05:00Z",
  levels: [
    { level: "L1", role: "L1 Support", at: "2026-12-09T08:00:01Z", calls: [], issues: ["NO_RECIPIENTS"] },
    {
      level: "L2",
      role: "L2 Support",
      at: "2026-12-09T08:05:00Z",
      calls: [{ name: "Dee Example", attempt: 1, at: "2026-12-09T08:05:00Z", outcome: "called" }],
    },
  ],
};

beforeEach(() => {
  api.get.mockReset();
  api.post.mockReset();
});
afterEach(cleanup);

describe("CallAlertsTab", () => {
  it("asks for this record's chains", async () => {
    api.get.mockResolvedValue({ chains: [] });
    wrap(<CallAlertsTab targetType="incident" targetId={ID} noun="incident" />);
    expect(await screen.findByText("No call alerts for this incident yet.")).toBeInTheDocument();
    expect(api.get).toHaveBeenCalledWith(`/call-alert-chains?targetType=incident&targetId=${ID}`);
  });

  it("shows where a ringing chain is, who each level calls and how it went", async () => {
    api.get.mockResolvedValue({ chains: [running] });
    wrap(<CallAlertsTab targetType="case" targetId={ID} noun="case" />);
    const current = await screen.findByRole("region", { name: "Current CRE call chain" });
    expect(within(current).getByText("Calling · L0")).toBeInTheDocument();
    expect(within(current).getByText(/CRE ladder/)).toBeInTheDocument();
    expect(within(current).getByText(/Next call/)).toBeInTheDocument();
    const l0 = within(current).getByRole("row", { name: /Amy Example/ });
    expect(within(l0).getByText("Called")).toBeInTheDocument();
    expect(within(current).getByText("Card only (phone number not verified)")).toBeInTheDocument();
    expect(within(current).getByText("No phone number")).toBeInTheDocument();
    const l1 = within(current).getByRole("row", { name: /Bo Example/ });
    expect(within(l1).getByText("Scheduled")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Stop calls" })).toBeEnabled();
  });

  it("opens the stop dialog from the tab", async () => {
    api.get.mockResolvedValue({ chains: [running] });
    wrap(<CallAlertsTab targetType="case" targetId={ID} noun="case" />);
    fireEvent.click(await screen.findByRole("button", { name: "Stop calls" }));
    expect(await screen.findByRole("dialog", { name: "Stop call alerts" })).toBeInTheDocument();
  });

  it("says why an ended chain ended, and keeps only a quiet stop for calls the tab may not show", async () => {
    api.get.mockResolvedValue({ chains: [earlier] });
    wrap(<CallAlertsTab targetType="case" targetId={ID} noun="case" />);
    const current = await screen.findByRole("region", { name: "Latest CRE call chain" });
    expect(within(current).getByText("Acknowledged", { selector: ".MuiChip-label" })).toBeInTheDocument();
    expect(within(current).getByText(/Ended .*: Acknowledged/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Stop calls" })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Stop calls anyway" }));
    expect(await screen.findByRole("dialog", { name: "Stop call alerts" })).toBeInTheDocument();
  });

  // A missing snapshot does not mean nothing rings: the reporter can drop one,
  // and the stop works on the record, not on a listed chain.
  it("keeps a stop when no chain is listed", async () => {
    api.get.mockResolvedValue({ chains: [] });
    wrap(<CallAlertsTab targetType="incident" targetId={ID} noun="incident" />);
    expect(await screen.findByText("No call alerts for this incident yet.")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Stop calls anyway" }));
    expect(await screen.findByRole("dialog", { name: "Stop call alerts" })).toBeInTheDocument();
  });

  it("keeps earlier chains below, folded", async () => {
    api.get.mockResolvedValue({ chains: [running, earlier] });
    wrap(<CallAlertsTab targetType="case" targetId={ID} noun="case" />);
    const list = await screen.findByRole("region", { name: "Earlier call chains" });
    const summary = within(list).getByRole("button", { name: /Acknowledged/ });
    expect(summary).toHaveAttribute("aria-expanded", "false");
    fireEvent.click(summary);
    expect(summary).toHaveAttribute("aria-expanded", "true");
    expect(within(list).getByText("Cal Example")).toBeInTheDocument();
  });

  it("says when the chains could not be loaded", async () => {
    api.get.mockRejectedValue(new BackendApiError(500, "boom", undefined));
    wrap(<CallAlertsTab targetType="case" targetId={ID} noun="case" />);
    expect(await screen.findByText("Could not load the call alerts.")).toBeInTheDocument();
  });

  it("says plainly when the caller may not see them", async () => {
    api.get.mockRejectedValue(new BackendApiError(403, "only admins", undefined));
    wrap(<CallAlertsTab targetType="case" targetId={ID} noun="case" />);
    expect(await screen.findByText("You don't have access to call alerts.")).toBeInTheDocument();
  });

  // An S0 case rings the CRE and the SRE ladder at once.
  it.each([
    ["SRE listed first", (cre: CallAlertChain, sre: CallAlertChain) => [sre, cre]],
    ["CRE listed first", (cre: CallAlertChain, sre: CallAlertChain) => [cre, sre]],
  ])("shows both ladders in full, CRE first (%s)", async (_name, order) => {
    api.get.mockResolvedValue({ chains: order({ ...earlier, startedAt: sreFinished.startedAt }, sreFinished) });
    wrap(<CallAlertsTab targetType="case" targetId={ID} noun="case" />);
    const cre = await screen.findByRole("region", { name: "Latest CRE call chain" });
    const sre = screen.getByRole("region", { name: "Latest SRE call chain" });
    expect(within(cre).getByText("Acknowledged", { selector: ".MuiChip-label" })).toBeInTheDocument();
    expect(within(cre).getByText("Cal Example")).toBeInTheDocument();
    expect(within(sre).getByText("Nobody answered")).toBeInTheDocument();
    expect(within(sre).getByText("Dee Example")).toBeInTheDocument();
    expect(cre.compareDocumentPosition(sre) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(screen.queryByRole("region", { name: "Earlier call chains" })).not.toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: "Stop calls anyway" })).toHaveLength(1);
  });

  it("offers one Stop calls for the record while either ladder rings", async () => {
    api.get.mockResolvedValue({ chains: [sreFinished, running] });
    wrap(<CallAlertsTab targetType="case" targetId={ID} noun="case" />);
    await screen.findByRole("region", { name: "Current CRE call chain" });
    expect(screen.getByRole("region", { name: "Latest SRE call chain" })).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: "Stop calls" })).toHaveLength(1);
    expect(screen.queryByRole("button", { name: "Stop calls anyway" })).not.toBeInTheDocument();
  });

  it("folds only the older chains of each ladder", async () => {
    api.get.mockResolvedValue({ chains: [sreFinished, { ...sreFinished, chainId: "SRE:old", status: "replaced" }, running, earlier] });
    wrap(<CallAlertsTab targetType="case" targetId={ID} noun="case" />);
    const list = await screen.findByRole("region", { name: "Earlier call chains" });
    expect(within(list).getAllByRole("button")).toHaveLength(2);
    expect(within(list).getByRole("button", { name: /Replaced by a newer chain.*SRE ladder/ })).toBeInTheDocument();
    expect(within(list).getByRole("button", { name: /Acknowledged.*CRE ladder/ })).toBeInTheDocument();
  });

  it("shows a ladder's running chain in full, even if a finished one is listed first", async () => {
    api.get.mockResolvedValue({ chains: [earlier, running] });
    wrap(<CallAlertsTab targetType="case" targetId={ID} noun="case" />);
    await screen.findByRole("region", { name: "Current CRE call chain" });
    expect(screen.getByRole("button", { name: "Stop calls" })).toBeEnabled();
  });

  it("closes the stop dialog when the record changes (the pages key the tab by record id)", async () => {
    api.get.mockResolvedValue({ chains: [running] });
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const ui = (id: string) => (
      <QueryClientProvider client={qc}>
        <CallAlertsTab key={id} targetType="case" targetId={id} noun="case" />
      </QueryClientProvider>
    );
    const { rerender } = render(ui(ID));
    fireEvent.click(await screen.findByRole("button", { name: "Stop calls" }));
    expect(await screen.findByRole("dialog", { name: "Stop call alerts" })).toBeInTheDocument();
    rerender(ui("22222222-2222-2222-2222-222222222222"));
    expect(screen.queryByRole("dialog", { name: "Stop call alerts" })).not.toBeInTheDocument();
  });

  // The dialog portals outside the tab's panel: with case tabs, moving to
  // another tab only hides this one, so an open dialog would stay over the
  // other record and still stop this one.
  it("closes the stop dialog when its case tab goes into the background, and stays closed on return", async () => {
    api.get.mockResolvedValue({ chains: [running] });
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const ui = (visible: boolean) => (
      <QueryClientProvider client={qc}>
        <CaseTabVisibilityProvider isVisible={visible}>
          <CallAlertsTab targetType="case" targetId={ID} noun="case" />
        </CaseTabVisibilityProvider>
      </QueryClientProvider>
    );
    const { rerender } = render(ui(true));
    fireEvent.click(await screen.findByRole("button", { name: "Stop calls" }));
    expect(await screen.findByRole("dialog", { name: "Stop call alerts" })).toBeInTheDocument();
    rerender(ui(false));
    expect(screen.queryByRole("dialog", { name: "Stop call alerts" })).not.toBeInTheDocument();
    rerender(ui(true));
    expect(screen.queryByRole("dialog", { name: "Stop call alerts" })).not.toBeInTheDocument();
  });
});
