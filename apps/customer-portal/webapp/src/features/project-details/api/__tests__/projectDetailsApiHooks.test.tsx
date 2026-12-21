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
import { useGetProducts } from "@features/project-details/api/useGetProducts";
import useGetProjectUsageStats from "@features/project-details/api/useGetProjectUsageStats";

const mockAuthFetch = vi.fn();
let mockIsSignedIn = true;
let mockIsAuthLoading = false;

vi.mock("@/hooks/useAuthApiClient", () => ({
  useAuthApiClient: () => mockAuthFetch,
}));

vi.mock("@asgardeo/react", () => ({
  useAsgardeo: () => ({
    isSignedIn: mockIsSignedIn,
    isLoading: mockIsAuthLoading,
    getIdToken: vi.fn().mockResolvedValue("mock-token"),
  }),
}));

vi.mock("@hooks/useLogger", () => ({
  useLogger: () => ({ debug: vi.fn(), error: vi.fn(), warn: vi.fn() }),
}));

function createWrapper() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  );
}

describe("project-details API hooks", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mockIsSignedIn = true;
    mockIsAuthLoading = false;
    (
      window as unknown as { config?: { CUSTOMER_PORTAL_BACKEND_BASE_URL?: string } }
    ).config = { CUSTOMER_PORTAL_BACKEND_BASE_URL: "https://api.test" };
  });

  it("useGetProducts fetches products list", async () => {
    mockAuthFetch.mockResolvedValueOnce({
      ok: true,
      json: async () => ({ products: [], totalRecords: 0, offset: 0, limit: 10 }),
    });

    const { result } = renderHook(() => useGetProducts({ offset: 0, limit: 10 }), {
      wrapper: createWrapper(),
    });

    await waitFor(() => expect(result.current.isSuccess).toBe(true));
    expect(mockAuthFetch).toHaveBeenCalledTimes(1);
    const [url, init] = mockAuthFetch.mock.calls[0];
    expect(url).toBe("https://api.test/products/search");
    expect(init.method).toBe("POST");
    expect(JSON.parse(init.body)).toEqual({
      pagination: { offset: 0, limit: 10 },
      class: "product_model",
    });
  });

  it("useGetProducts sends a trimmed searchQuery only when there is one", async () => {
    mockAuthFetch.mockResolvedValue({
      ok: true,
      json: async () => ({ products: [], totalRecords: 0, offset: 0, limit: 10 }),
    });

    const { result } = renderHook(
      () => useGetProducts({ offset: 0, limit: 10, searchQuery: "  ident  " }),
      { wrapper: createWrapper() },
    );
    await waitFor(() => expect(result.current.isSuccess).toBe(true));
    expect(JSON.parse(mockAuthFetch.mock.calls[0][1].body)).toEqual({
      pagination: { offset: 0, limit: 10 },
      class: "product_model",
      searchQuery: "ident",
    });

    mockAuthFetch.mockClear();
    const blank = renderHook(
      () => useGetProducts({ offset: 0, limit: 10, searchQuery: "   " }),
      { wrapper: createWrapper() },
    );
    await waitFor(() => expect(blank.result.current.isSuccess).toBe(true));
    expect(JSON.parse(mockAuthFetch.mock.calls[0][1].body)).not.toHaveProperty(
      "searchQuery",
    );
  });

  it("useGetProducts caps the searchQuery at 200 characters", async () => {
    mockAuthFetch.mockResolvedValue({
      ok: true,
      json: async () => ({ products: [], totalRecords: 0, offset: 0, limit: 10 }),
    });
    const { result } = renderHook(
      () => useGetProducts({ searchQuery: "a".repeat(500) }),
      { wrapper: createWrapper() },
    );
    await waitFor(() => expect(result.current.isSuccess).toBe(true));
    expect(
      JSON.parse(mockAuthFetch.mock.calls[0][1].body).searchQuery,
    ).toHaveLength(200);
  });

  it("useGetProducts ignores a slow response for an older searchQuery", async () => {
    let resolveOld: (v: unknown) => void = () => {};
    const page = (name: string) => ({
      ok: true,
      json: async () => ({
        products: [{ id: name, name }],
        totalRecords: 1,
        offset: 0,
        limit: 10,
      }),
    });
    mockAuthFetch.mockImplementation((_url: string, init: { body: string }) => {
      const q = JSON.parse(init.body).searchQuery;
      if (q === "old") {
        return new Promise((resolve) => {
          resolveOld = resolve;
        });
      }
      return Promise.resolve(page("new-result"));
    });

    const { result, rerender } = renderHook(
      ({ q }: { q: string }) => useGetProducts({ searchQuery: q }),
      { wrapper: createWrapper(), initialProps: { q: "old" } },
    );
    rerender({ q: "new" });
    await waitFor(() =>
      expect(result.current.data?.products[0].id).toBe("new-result"),
    );

    resolveOld(page("old-result"));
    await new Promise((r) => setTimeout(r, 20));
    expect(result.current.data?.products[0].id).toBe("new-result");
  });

  it("useGetProjectUsageStats fetches usage stats", async () => {
    mockAuthFetch.mockResolvedValueOnce({
      ok: true,
      json: async () => ({ instances: [] }),
    });

    const { result } = renderHook(() => useGetProjectUsageStats("proj-1"), {
      wrapper: createWrapper(),
    });

    await waitFor(() => expect(result.current.isSuccess).toBe(true));
    expect(mockAuthFetch).toHaveBeenCalledWith(
      "https://api.test/projects/proj-1/stats/usage",
    );
  });
});
