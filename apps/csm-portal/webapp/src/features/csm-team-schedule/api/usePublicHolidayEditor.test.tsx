/**
 * Copyright (c) 2026 WSO2 LLC. (https://www.wso2.com).
 *
 * WSO2 LLC. licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License.
 * You may obtain a copy of the License at
 *
 * http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

import type { ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, renderHook, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const api = { delete: vi.fn(), post: vi.fn(), get: vi.fn() };
vi.mock("@api/backend/client", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@api/backend/client")>()),
  useBackendApi: () => api,
}));
vi.mock("@config/apiConfig", () => ({ apiConfig: { backendUrl: "https://example.test" } }));

import { BackendApiError } from "@api/backend/client";
import { refreshHolidays, TAG_PLACEMENT_REREADS_MS, useRemoveYearEndVacation } from "./usePublicHolidayEditor";

function wrapper(qc = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })) {
  return ({ children }: { children: ReactNode }) => <QueryClientProvider client={qc}>{children}</QueryClientProvider>;
}

const path = (date: string) => `/team-schedule/public-holidays/Sri%20Lanka/${date}?kind=YEAR_END_VACATION`;

beforeEach(() => {
  api.delete.mockReset();
});

afterEach(() => {
  vi.useRealTimers();
});

describe("useRemoveYearEndVacation", () => {
  it("removes every day as a vacation day, one after another", async () => {
    api.delete.mockResolvedValue(undefined);
    const { result } = renderHook(() => useRemoveYearEndVacation(), { wrapper: wrapper() });
    await act(() => result.current.mutateAsync({ country: "Sri Lanka", dates: ["2026-12-21", "2026-12-22", "2026-12-23"] }));
    expect(api.delete.mock.calls.map((c) => c[0])).toEqual([path("2026-12-21"), path("2026-12-22"), path("2026-12-23")]);
  });

  it("leaves a day that is no longer a vacation day and goes on", async () => {
    api.delete.mockResolvedValueOnce(undefined).mockRejectedValueOnce(new BackendApiError(404, "Not found")).mockResolvedValueOnce(undefined);
    const { result } = renderHook(() => useRemoveYearEndVacation(), { wrapper: wrapper() });
    const done = await act(() =>
      result.current.mutateAsync({ country: "Sri Lanka", dates: ["2026-12-21", "2026-12-22", "2026-12-23"] }),
    );
    expect(api.delete).toHaveBeenCalledTimes(3);
    expect(done).toEqual({ cleared: 2, skipped: 1 });
  });

  it.each([
    ["the first day fails", ["503"], 1, "Cleared 0 of 3 days. 3 are not cleared yet. Try again."],
    ["a later day fails", ["ok", "503"], 2, "Cleared 1 of 3 days. 2 are not cleared yet. Try again."],
    ["only the last day fails", ["ok", "ok", "503"], 3, "Cleared 2 of 3 days. 1 is not cleared yet. Try again."],
    [
      "a day was skipped before the failure",
      ["ok", "404", "503"],
      3,
      "Cleared 1 of 3 days. 1 is no longer part of the vacation. 1 is not cleared yet. Try again.",
    ],
    [
      "two days were skipped before the failure",
      ["404", "404", "503"],
      3,
      "Cleared 0 of 3 days. 2 are no longer part of the vacation. 1 is not cleared yet. Try again.",
    ],
  ])("stops at the first failure and says what happened to each day: %s", async (_name, answers, calls, message) => {
    for (const a of answers) {
      if (a === "ok") api.delete.mockResolvedValueOnce(undefined);
      else api.delete.mockRejectedValueOnce(new BackendApiError(Number(a), a));
    }
    const { result } = renderHook(() => useRemoveYearEndVacation(), { wrapper: wrapper() });
    act(() => result.current.mutate({ country: "Sri Lanka", dates: ["2026-12-21", "2026-12-22", "2026-12-23"] }));
    await waitFor(() => expect(result.current.isError).toBe(true));
    expect(api.delete).toHaveBeenCalledTimes(calls);
    expect(result.current.error?.message).toBe(message);
  });
});

describe("refreshHolidays", () => {
  it("reads the holidays at once and the roster's tags again at each settle time", () => {
    vi.useFakeTimers();
    const qc = new QueryClient();
    const invalidate = vi.spyOn(qc, "invalidateQueries").mockResolvedValue();
    const keys = () => invalidate.mock.calls.map((c) => (c[0] as { queryKey: readonly string[] }).queryKey.join("/"));

    refreshHolidays(qc);
    expect(keys()).toEqual(["team-schedule/public-holiday-editor", "team-schedule/public-holidays"]);

    expect(TAG_PLACEMENT_REREADS_MS.length).toBeGreaterThan(1);
    let reads = 0;
    let elapsed = 0;
    for (const at of TAG_PLACEMENT_REREADS_MS) {
      vi.advanceTimersByTime(at - elapsed - 1);
      expect(keys().filter((k) => k === "team-schedule/absences")).toHaveLength(reads);
      vi.advanceTimersByTime(1);
      reads += 1;
      elapsed = at;
      expect(keys().filter((k) => k === "team-schedule/absences")).toHaveLength(reads);
    }
  });
});
