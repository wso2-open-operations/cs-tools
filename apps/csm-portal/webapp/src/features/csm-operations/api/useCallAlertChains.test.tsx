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
import { act, renderHook, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const api = { get: vi.fn(), post: vi.fn() };
vi.mock("@api/backend/client", async (orig) => ({
  ...(await orig<typeof import("@api/backend/client")>()),
  useBackendApi: () => api,
}));
vi.mock("@config/apiConfig", () => ({ apiConfig: { backendUrl: "https://example.test" } }));

import { CALL_ALERT_CHAINS_POLL_MS, useCallAlertChains, type CallAlertChain } from "./useCallAlertChains";

function wrapper({ children }: { children: ReactNode }) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return <QueryClientProvider client={qc}>{children}</QueryClientProvider>;
}

function chain(status: CallAlertChain["status"]): CallAlertChain {
  return {
    chainId: `CRE:case:case-1:${status}`,
    targetType: "case",
    targetId: "case-1",
    ladder: "CRE",
    status,
    startedAt: "2026-12-09T08:00:00Z",
    reportedAt: "2026-12-09T08:01:00Z",
    levels: [],
  };
}

beforeEach(() => {
  api.get.mockReset();
});
afterEach(() => {
  vi.useRealTimers();
});

describe("useCallAlertChains", () => {
  it("sends no request without an id", async () => {
    const { result, rerender } = renderHook(({ id }: { id: string | null | undefined }) => useCallAlertChains("case", id), {
      wrapper,
      initialProps: { id: undefined as string | null | undefined },
    });
    rerender({ id: null });
    rerender({ id: "" });
    await new Promise((r) => setTimeout(r, 20));
    expect(api.get).not.toHaveBeenCalled();
    expect(result.current.fetchStatus).toBe("idle");
    expect(result.current.data).toBeUndefined();
  });

  it("reads null chains as an empty list", async () => {
    api.get.mockResolvedValue({ chains: null });
    const { result } = renderHook(() => useCallAlertChains("incident", "inc-1"), { wrapper });
    await waitFor(() => expect(result.current.isSuccess).toBe(true));
    expect(result.current.data).toEqual([]);
    expect(api.get).toHaveBeenCalledWith("/call-alert-chains?targetType=incident&targetId=inc-1");
  });

  it("refetches every 15 s while a chain is running, and stops polling once none is", async () => {
    vi.useFakeTimers();
    api.get
      .mockResolvedValueOnce({ chains: [chain("running")] })
      .mockResolvedValueOnce({ chains: [chain("running")] })
      .mockResolvedValue({ chains: [chain("acknowledged")] });
    renderHook(() => useCallAlertChains("case", "case-1"), { wrapper });
    const advance = async (ms: number): Promise<void> => {
      await act(async () => {
        await vi.advanceTimersByTimeAsync(ms);
      });
    };

    await advance(0);
    expect(api.get).toHaveBeenCalledTimes(1);

    await advance(CALL_ALERT_CHAINS_POLL_MS - 1000);
    expect(api.get).toHaveBeenCalledTimes(1);
    await advance(1000);
    expect(api.get).toHaveBeenCalledTimes(2);

    // Still running: the next tick reads again, and now the answer says it ended.
    await advance(CALL_ALERT_CHAINS_POLL_MS);
    expect(api.get).toHaveBeenCalledTimes(3);

    await advance(CALL_ALERT_CHAINS_POLL_MS * 4);
    expect(api.get).toHaveBeenCalledTimes(3);
  });
});
