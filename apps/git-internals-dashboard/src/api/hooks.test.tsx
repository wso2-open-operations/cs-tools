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

import type { ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { renderHook, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { useItems, useOverview, useTimeseries } from "./hooks";

/** Wraps a hook under test in its own fresh QueryClient. */
function wrapper({ children }: { children: ReactNode }) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>;
}

const okResponse = (body: unknown) =>
  new Response(JSON.stringify(body), { status: 200, headers: { "Content-Type": "application/json" } });

describe("api hooks", () => {
  beforeEach(() => {
    // @ts-expect-error -- partial config is fine for these tests
    window.config = { GID_BACKEND_BASE_URL: "https://backend.example.test" };
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    // @ts-expect-error -- test-only cleanup of the global window.config
    delete window.config;
  });

  it("useOverview requests /product-dashboard/overview with each filter as repeated keys", async () => {
    const fetchMock = vi.fn().mockResolvedValue(okResponse({ generatedOn: "2026-01-01T00:00:00Z" }));
    vi.stubGlobal("fetch", fetchMock);

    const { result } = renderHook(
      () => useOverview({ products: ["Alpha", "Unmapped:org/gamma"], priorities: ["P1", "none"] }),
      { wrapper },
    );

    await waitFor(() => expect(result.current.isSuccess).toBe(true));
    expect(fetchMock).toHaveBeenCalledTimes(1);
    const [url] = fetchMock.mock.calls[0] as [string];
    expect(url).toBe(
      "https://backend.example.test/product-dashboard/overview?products=Alpha&products=Unmapped%3Aorg%2Fgamma&priorities=P1&priorities=none",
    );
  });

  it("useOverview without filters requests the bare route", async () => {
    const fetchMock = vi.fn().mockResolvedValue(okResponse({}));
    vi.stubGlobal("fetch", fetchMock);

    const { result } = renderHook(() => useOverview(), { wrapper });

    await waitFor(() => expect(result.current.isSuccess).toBe(true));
    expect((fetchMock.mock.calls[0] as [string])[0]).toBe("https://backend.example.test/product-dashboard/overview");
  });

  it("useTimeseries requests /product-dashboard/timeseries with its parameters", async () => {
    const fetchMock = vi.fn().mockResolvedValue(okResponse({ series: [] }));
    vi.stubGlobal("fetch", fetchMock);

    const { result } = renderHook(
      () => useTimeseries({ clock: "resolution", days: 30, metric: "atRisk", groupBy: "priority", products: ["Alpha"] }),
      { wrapper },
    );

    await waitFor(() => expect(result.current.isSuccess).toBe(true));
    const url = new URL((fetchMock.mock.calls[0] as [string])[0]);
    expect(url.pathname).toBe("/product-dashboard/timeseries");
    expect(Object.fromEntries(url.searchParams)).toEqual({
      clock: "resolution",
      days: "30",
      metric: "atRisk",
      groupBy: "priority",
      products: "Alpha",
    });
  });

  it("useItems requests /product-dashboard/items with repeatable filters as repeated keys", async () => {
    const fetchMock = vi.fn().mockResolvedValue(okResponse({ items: [], total: 0, limit: 20, offset: 0 }));
    vi.stubGlobal("fetch", fetchMock);

    const { result } = renderHook(
      () =>
        useItems({
          bucket: "attention",
          statuses: ["OPEN", "WAITING_ON_CS"],
          acknowledgementBuckets: ["violated", "atRisk"],
          resolutionBuckets: ["paused"],
          sort: "resolutionPercentage",
          order: "asc",
          limit: 10,
          offset: 20,
        }),
      { wrapper },
    );

    await waitFor(() => expect(result.current.isSuccess).toBe(true));
    const url = new URL((fetchMock.mock.calls[0] as [string])[0]);
    expect(url.pathname).toBe("/product-dashboard/items");
    expect(url.searchParams.getAll("statuses")).toEqual(["OPEN", "WAITING_ON_CS"]);
    expect(url.searchParams.getAll("acknowledgementBuckets")).toEqual(["violated", "atRisk"]);
    expect(url.searchParams.getAll("resolutionBuckets")).toEqual(["paused"]);
    expect(url.searchParams.get("bucket")).toBe("attention");
    expect(url.searchParams.get("sort")).toBe("resolutionPercentage");
    expect(url.searchParams.get("order")).toBe("asc");
    expect(url.searchParams.get("limit")).toBe("10");
    expect(url.searchParams.get("offset")).toBe("20");
  });

  it("useOverview keeps the previous filter's data on screen while the new filter's fetch is pending", async () => {
    const fetchMock = vi.fn((input: RequestInfo | URL) => {
      const body = String(input).includes("products=b") ? { products: "b" } : { products: "a" };
      return Promise.resolve(okResponse(body));
    });
    vi.stubGlobal("fetch", fetchMock);

    // A single shared QueryClient across both renders, so the key change on
    // rerender can hit the first render's cache entry as its placeholder.
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const localWrapper = ({ children }: { children: ReactNode }) => (
      <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
    );

    const { result, rerender } = renderHook(({ product }: { product: string }) => useOverview({ products: [product] }), {
      wrapper: localWrapper,
      initialProps: { product: "a" },
    });

    await waitFor(() => expect(result.current.isSuccess).toBe(true));
    expect(result.current.data).toEqual({ products: "a" });

    rerender({ product: "b" });

    // The new query key is a cache miss, but keepPreviousData holds the
    // prior filter's data on screen instead of flipping isLoading.
    expect(result.current.isLoading).toBe(false);
    expect(result.current.isPlaceholderData).toBe(true);
    expect(result.current.data).toEqual({ products: "a" });

    await waitFor(() => expect(result.current.data).toEqual({ products: "b" }));
    expect(result.current.isPlaceholderData).toBe(false);
  });
});
