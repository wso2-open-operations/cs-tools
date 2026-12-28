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

import StopCallAlertsDialog from "./StopCallAlertsDialog";

function wrap(ui: React.ReactElement) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false, retryDelay: 1 } } });
  return render(<QueryClientProvider client={qc}>{ui}</QueryClientProvider>);
}
const ID = "11111111-1111-1111-1111-111111111111";
const reason = (): HTMLElement => screen.getByLabelText(/reason/i);
const stopButton = (): HTMLElement => screen.getByRole("button", { name: /stop calls/i });

beforeEach(() => {
  api.get.mockReset();
  api.post.mockReset();
  showSuccess.mockReset();
});
afterEach(cleanup);

describe("StopCallAlertsDialog while a request is pending", () => {
  it("sends nothing more on a second click on Stop while the first request is pending", async () => {
    api.post.mockReturnValue(new Promise(() => {}));
    wrap(<StopCallAlertsDialog targetType="case" targetId={ID} noun="case" onClose={vi.fn()} />);
    fireEvent.click(stopButton());
    await waitFor(() => expect(api.post).toHaveBeenCalledTimes(1));
    fireEvent.click(stopButton());
    fireEvent.click(stopButton());
    await new Promise((r) => setTimeout(r, 20));
    expect(api.post).toHaveBeenCalledTimes(1);
  });

  it("closes on Cancel", () => {
    const onClose = vi.fn();
    wrap(<StopCallAlertsDialog targetType="case" targetId={ID} noun="case" onClose={onClose} />);
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it("while sending, Cancel, Escape and a backdrop click do not close it, and the reason field and Stop button are disabled", async () => {
    api.post.mockReturnValue(new Promise(() => {}));
    const onClose = vi.fn();
    wrap(<StopCallAlertsDialog targetType="case" targetId={ID} noun="case" onClose={onClose} />);
    fireEvent.click(stopButton());
    await waitFor(() => expect(reason()).toBeDisabled());
    expect(stopButton()).toBeDisabled();
    const cancel = screen.getByRole("button", { name: "Cancel" });
    expect(cancel).toBeDisabled();

    fireEvent.click(cancel);
    fireEvent.keyDown(screen.getByRole("dialog"), { key: "Escape", code: "Escape" });
    const container = document.querySelector(".MuiDialog-container") as HTMLElement;
    expect(container).not.toBeNull();
    fireEvent.mouseDown(container);
    fireEvent.click(container);

    expect(onClose).not.toHaveBeenCalled();
    expect(screen.getByRole("dialog")).toBeInTheDocument();
  });
});

describe("StopCallAlertsDialog reason validation", () => {
  it("shows the 'at least 3' message after the field is left with a too-short reason", () => {
    wrap(<StopCallAlertsDialog targetType="case" targetId={ID} noun="case" onClose={vi.fn()} />);
    expect(screen.queryByText(/at least 3 characters/)).not.toBeInTheDocument();
    fireEvent.change(reason(), { target: { value: "ab" } });
    fireEvent.blur(reason());
    expect(screen.getByText(/Reason must be at least 3 characters\./)).toBeInTheDocument();
    expect(stopButton()).toBeDisabled();
  });

  it("shows the 'at most 500' message for 501 characters and keeps Stop disabled", () => {
    wrap(<StopCallAlertsDialog targetType="case" targetId={ID} noun="case" onClose={vi.fn()} />);
    fireEvent.change(reason(), { target: { value: "a".repeat(501) } });
    fireEvent.blur(reason());
    expect(screen.getByText(/Reason must be at most 500 characters\./)).toBeInTheDocument();
    expect(screen.getByText(/501\/500/)).toBeInTheDocument();
    expect(stopButton()).toBeDisabled();
    fireEvent.click(stopButton());
    expect(api.post).not.toHaveBeenCalled();
  });
});
