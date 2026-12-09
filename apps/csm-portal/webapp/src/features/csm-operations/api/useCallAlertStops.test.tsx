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
import { renderHook, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const api = { get: vi.fn(), post: vi.fn() };
vi.mock("@api/backend/client", async (orig) => ({
  ...(await orig<typeof import("@api/backend/client")>()),
  useBackendApi: () => api,
}));
vi.mock("@config/apiConfig", () => ({ apiConfig: { backendUrl: "https://example.test" } }));

import { BackendApiError } from "@api/backend/client";
import {
  stopCallAlertsErrorMessage,
  useCallAlertStopPermission,
  useStopCallAlerts,
} from "./useCallAlertStops";

function wrapper({ children }: { children: ReactNode }) {
  const qc = new QueryClient({ defaultOptions: { queries: { retryDelay: 1 }, mutations: { retry: false } } });
  return <QueryClientProvider client={qc}>{children}</QueryClientProvider>;
}

const REQUEST = { targetType: "case", targetId: "case-1", reason: "False alarm" } as const;

beforeEach(() => {
  api.get.mockReset();
  api.post.mockReset();
});

describe("useCallAlertStopPermission network failure", () => {
  it("is an error state, not canStop=false, when the request fails with a plain network error", async () => {
    api.get.mockRejectedValue(new TypeError("Failed to fetch"));
    const { result } = renderHook(() => useCallAlertStopPermission("case"), { wrapper });
    await waitFor(() => expect(result.current.isError).toBe(true));
    expect(result.current.data).toBeUndefined();
    expect(result.current.data).not.toBe(false);
    expect(result.current.error?.message).toBe("Failed to fetch");
    // One try plus the hook's one retry.
    expect(api.get).toHaveBeenCalledTimes(2);
  });
});

describe("useStopCallAlerts failures", () => {
  it("gives the 503 message when the stop request is answered with a 503", async () => {
    api.post.mockRejectedValue(new BackendApiError(503, "upstream unavailable", undefined));
    const { result } = renderHook(() => useStopCallAlerts(), { wrapper });
    result.current.mutate({ ...REQUEST });
    await waitFor(() => expect(result.current.isError).toBe(true));
    expect(stopCallAlertsErrorMessage(result.current.error)).toBe(
      "The request could not be sent. Please try again in a moment.",
    );
  });

  it("gives the fallback message when the error has no text", async () => {
    api.post.mockRejectedValue(new Error(""));
    const { result } = renderHook(() => useStopCallAlerts(), { wrapper });
    result.current.mutate({ ...REQUEST });
    await waitFor(() => expect(result.current.isError).toBe(true));
    expect(stopCallAlertsErrorMessage(result.current.error)).toBe("Could not stop the call alerts. Please try again.");
    expect(stopCallAlertsErrorMessage(undefined)).toBe("Could not stop the call alerts. Please try again.");
  });
});
