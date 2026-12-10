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
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";

const api = { get: vi.fn(), post: vi.fn() };
vi.mock("@api/backend/client", async (orig) => ({
  ...(await orig<typeof import("@api/backend/client")>()),
  useBackendApi: () => api,
}));
vi.mock("@config/apiConfig", () => ({ apiConfig: { backendUrl: "https://example.test" } }));
const showSuccess = vi.fn();
vi.mock("@context/success-banner/SuccessBannerContext", () => ({ useSuccessBanner: () => ({ showSuccess }) }));

import { BackendApiError } from "@api/backend/client";
import StopCallAlertsDialog from "./StopCallAlertsDialog";
import StopCallAlertsButton from "./StopCallAlertsButton";
import { CaseTabVisibilityProvider } from "@context/case-tabs/CaseTabVisibilityContext";

function wrap(ui: React.ReactElement) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false, retryDelay: 1 } } });
  return render(<QueryClientProvider client={qc}>{ui}</QueryClientProvider>);
}
const ID = "11111111-1111-1111-1111-111111111111";
const reason = (): HTMLElement => screen.getByLabelText(/reason/i);

beforeEach(() => {
  api.get.mockReset();
  api.post.mockReset();
  showSuccess.mockReset();
});
afterEach(cleanup);

describe("StopCallAlertsDialog", () => {
  it("blocks a reason shorter than 3 characters", () => {
    wrap(<StopCallAlertsDialog targetType="case" targetId={ID} noun="case" onClose={vi.fn()} />);
    const stop = screen.getByRole("button", { name: "Stop calls" });
    expect(stop).toBeDisabled();
    fireEvent.change(reason(), { target: { value: " ab " } });
    expect(stop).toBeDisabled();
    fireEvent.change(reason(), { target: { value: "abc" } });
    expect(stop).toBeEnabled();
  });

  it("sends the trimmed reason with the target, then confirms and closes", async () => {
    api.post.mockResolvedValue({ id: "x", status: "sent" });
    const onClose = vi.fn();
    wrap(<StopCallAlertsDialog targetType="incident" targetId={ID} noun="incident" onClose={onClose} />);
    expect(screen.getByText(/ringing now for this incident/i)).toBeInTheDocument();
    fireEvent.change(reason(), { target: { value: "  Customer confirmed fixed  " } });
    fireEvent.click(screen.getByRole("button", { name: "Stop calls" }));
    await waitFor(() => expect(onClose).toHaveBeenCalled());
    expect(api.post).toHaveBeenCalledWith("/call-alert-stops", {
      targetType: "incident",
      targetId: ID,
      reason: "Customer confirmed fixed",
    });
    expect(showSuccess).toHaveBeenCalledWith("Stop request sent.");
  });

  it("shows the backend's message and stays open on failure", async () => {
    api.post.mockRejectedValue(new BackendApiError(403, "Only rota admins can stop calls", undefined));
    const onClose = vi.fn();
    wrap(<StopCallAlertsDialog targetType="case" targetId={ID} noun="case" onClose={onClose} />);
    fireEvent.change(reason(), { target: { value: "because" } });
    fireEvent.click(screen.getByRole("button", { name: "Stop calls" }));
    expect(await screen.findByText("Only rota admins can stop calls")).toBeInTheDocument();
    expect(onClose).not.toHaveBeenCalled();
    expect(showSuccess).not.toHaveBeenCalled();
  });
});

describe("StopCallAlertsDialog reason length", () => {
  it("counts Unicode code points: 499 letters and one emoji is accepted and counts 500", () => {
    wrap(<StopCallAlertsDialog targetType="case" targetId={ID} noun="case" onClose={vi.fn()} />);
    fireEvent.change(reason(), { target: { value: `${"a".repeat(499)}\u{1F642}` } });
    expect(screen.getByRole("button", { name: "Stop calls" })).toBeEnabled();
    expect(screen.getByText("500/500")).toBeInTheDocument();
  });

  it("rejects a reason of 2 code points (an emoji and a letter)", () => {
    wrap(<StopCallAlertsDialog targetType="case" targetId={ID} noun="case" onClose={vi.fn()} />);
    fireEvent.change(reason(), { target: { value: "\u{1F642}a" } });
    expect(screen.getByRole("button", { name: "Stop calls" })).toBeDisabled();
    expect(screen.getByText("2/500")).toBeInTheDocument();
  });

  it("counts a run of control characters as one space", () => {
    wrap(<StopCallAlertsDialog targetType="case" targetId={ID} noun="case" onClose={vi.fn()} />);
    fireEvent.change(reason(), { target: { value: "a\u0000\u0001\u0002b" } });
    expect(screen.getByText("3/500")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Stop calls" })).toBeEnabled();
  });
});

describe("StopCallAlertsDialog submission error", () => {
  it("clears the old error when the reason is edited, and keeps it until then", async () => {
    api.post.mockRejectedValue(new BackendApiError(403, "Only rota admins can stop calls", undefined));
    wrap(<StopCallAlertsDialog targetType="case" targetId={ID} noun="case" onClose={vi.fn()} />);
    fireEvent.change(reason(), { target: { value: "because" } });
    fireEvent.click(screen.getByRole("button", { name: "Stop calls" }));
    expect(await screen.findByText("Only rota admins can stop calls")).toBeInTheDocument();
    fireEvent.change(reason(), { target: { value: "because 2" } });
    await waitFor(() => expect(screen.queryByText("Only rota admins can stop calls")).not.toBeInTheDocument());
  });
});

describe("StopCallAlertsButton", () => {
  it("is hidden when the caller cannot stop calls", async () => {
    api.get.mockResolvedValue({ canStop: false });
    wrap(<StopCallAlertsButton targetType="case" targetId={ID} noun="case" />);
    await waitFor(() => expect(api.get).toHaveBeenCalledWith("/call-alert-stops/permission"));
    expect(screen.queryByRole("button", { name: /stop call alerts/i })).not.toBeInTheDocument();
  });

  it("is hidden, without an error, when the check answers 403", async () => {
    api.get.mockRejectedValue(new BackendApiError(403, "no", undefined));
    wrap(<StopCallAlertsButton targetType="case" targetId={ID} noun="case" />);
    await waitFor(() => expect(api.get).toHaveBeenCalledTimes(1));
    await new Promise((r) => setTimeout(r, 50));
    expect(api.get).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole("button", { name: /stop call alerts/i })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Try again" })).not.toBeInTheDocument();
  });

  it("retries a failed check once, then shows an error with Try again instead of the button", async () => {
    api.get.mockRejectedValue(new BackendApiError(500, "boom", undefined));
    wrap(<StopCallAlertsButton targetType="case" targetId={ID} noun="case" />);
    expect(await screen.findByText("We couldn't check whether you may stop call alerts.")).toBeInTheDocument();
    expect(api.get).toHaveBeenCalledTimes(2);
    expect(screen.queryByRole("button", { name: /stop call alerts/i })).not.toBeInTheDocument();
  });

  it("offers the button once Try again succeeds", async () => {
    api.get.mockRejectedValueOnce(new BackendApiError(500, "boom", undefined));
    api.get.mockRejectedValueOnce(new BackendApiError(500, "boom", undefined));
    api.get.mockResolvedValue({ canStop: true });
    wrap(<StopCallAlertsButton targetType="case" targetId={ID} noun="case" />);
    fireEvent.click(await screen.findByRole("button", { name: "Try again" }));
    expect(await screen.findByRole("button", { name: /stop call alerts/i })).toBeInTheDocument();
    expect(screen.queryByText("We couldn't check whether you may stop call alerts.")).not.toBeInTheDocument();
  });

  it("opens the dialog when the caller can stop calls", async () => {
    api.get.mockResolvedValue({ canStop: true });
    wrap(<StopCallAlertsButton targetType="case" targetId={ID} noun="case" />);
    fireEvent.click(await screen.findByRole("button", { name: /stop call alerts/i }));
    expect(screen.getByRole("heading", { name: "Stop call alerts" })).toBeInTheDocument();
  });
});

describe("StopCallAlertsButton in a kept-alive case tab", () => {
  // The dialog portals outside the tab's panel: with case tabs, moving to
  // another tab only hides this one, so an open dialog would stay over the
  // other record and still stop this one.
  it("closes its dialog when the tab goes into the background, and stays closed on return", async () => {
    api.get.mockResolvedValue({ canStop: true });
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const ui = (visible: boolean) => (
      <QueryClientProvider client={qc}>
        <CaseTabVisibilityProvider isVisible={visible}>
          <StopCallAlertsButton targetType="case" targetId={ID} noun="case" />
        </CaseTabVisibilityProvider>
      </QueryClientProvider>
    );
    const { rerender } = render(ui(true));
    fireEvent.click(await screen.findByRole("button", { name: "Stop call alerts" }));
    expect(screen.getByRole("dialog")).toBeInTheDocument();
    rerender(ui(false));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    rerender(ui(true));
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });
});
