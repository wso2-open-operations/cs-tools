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
import { useCallAlertStopPermission, type CallAlertTargetType } from "@features/csm-operations/api/useCallAlertStops";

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
  it("starts with the reason False alarm, so Stop calls works at once", async () => {
    api.post.mockResolvedValue({ id: "x", status: "sent" });
    const onClose = vi.fn();
    wrap(<StopCallAlertsDialog targetType="case" targetId={ID} noun="case" onClose={onClose} />);
    expect(reason()).toHaveValue("False alarm");
    fireEvent.click(screen.getByRole("button", { name: "Stop calls" }));
    await waitFor(() => expect(onClose).toHaveBeenCalled());
    expect(api.post).toHaveBeenCalledWith("/call-alert-stops", { targetType: "case", targetId: ID, reason: "False alarm" });
  });

  it("blocks a reason shorter than 3 characters", () => {
    wrap(<StopCallAlertsDialog targetType="case" targetId={ID} noun="case" onClose={vi.fn()} />);
    const stop = screen.getByRole("button", { name: "Stop calls" });
    fireEvent.change(reason(), { target: { value: "" } });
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

describe("useCallAlertStopPermission", () => {
  function Probe({ targetType }: { targetType?: CallAlertTargetType }) {
    const { data, isSuccess } = useCallAlertStopPermission(targetType);
    return <div data-testid="answer">{isSuccess ? String(data) : "loading"}</div>;
  }

  it("asks about the record's own kind: a case's calls are CRE's, an incident's SRE's", async () => {
    api.get.mockResolvedValue({ canStop: true });
    wrap(
      <>
        <Probe targetType="case" />
        <Probe targetType="incident" />
      </>,
    );
    await waitFor(() => expect(api.get).toHaveBeenCalledTimes(2));
    expect(api.get).toHaveBeenCalledWith("/call-alert-stops/permission?targetType=case");
    expect(api.get).toHaveBeenCalledWith("/call-alert-stops/permission?targetType=incident");
  });

  it("asks about any target when no kind is given", async () => {
    api.get.mockResolvedValue({ canStop: true });
    wrap(<Probe />);
    await waitFor(() => expect(api.get).toHaveBeenCalledWith("/call-alert-stops/permission"));
  });

  it("reads a 403 as a definite no", async () => {
    api.get.mockRejectedValue(new BackendApiError(403, "nope", undefined));
    wrap(<Probe targetType="case" />);
    expect(await screen.findByText("false")).toBeInTheDocument();
  });

  it("reads a 401 as a definite no", async () => {
    api.get.mockRejectedValue(new BackendApiError(401, "nope", undefined));
    wrap(<Probe targetType="case" />);
    expect(await screen.findByText("false")).toBeInTheDocument();
  });

  it("does not turn an outage into a cached no: it errors, so the query's retry runs", async () => {
    api.get.mockRejectedValueOnce(new BackendApiError(500, "boom", undefined));
    api.get.mockResolvedValue({ canStop: true });
    const qc = new QueryClient({ defaultOptions: { queries: { retryDelay: 1 } } });
    function ErrProbe() {
      const { data, isError, isSuccess } = useCallAlertStopPermission("case");
      return <div data-testid="answer">{isError ? "error" : isSuccess ? String(data) : "loading"}</div>;
    }
    render(
      <QueryClientProvider client={qc}>
        <ErrProbe />
      </QueryClientProvider>,
    );
    expect(await screen.findByText("true")).toBeInTheDocument();
    expect(api.get).toHaveBeenCalledTimes(2);
  });

  it("is an error (not false) once the retries are used up", async () => {
    api.get.mockRejectedValue(new BackendApiError(500, "boom", undefined));
    const qc = new QueryClient({ defaultOptions: { queries: { retryDelay: 1 } } });
    function ErrProbe() {
      const { data, isError } = useCallAlertStopPermission("case");
      return <div data-testid="answer">{isError ? "error" : String(data)}</div>;
    }
    render(
      <QueryClientProvider client={qc}>
        <ErrProbe />
      </QueryClientProvider>,
    );
    expect(await screen.findByText("error")).toBeInTheDocument();
  });
});
