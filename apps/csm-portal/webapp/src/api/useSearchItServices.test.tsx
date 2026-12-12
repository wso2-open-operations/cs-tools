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
import { beforeEach, describe, expect, it, vi } from "vitest";

const postMock = vi.fn();
vi.mock("@api/backend/client", () => ({ useBackendApi: () => ({ post: postMock }) }));

// Imported after the mock above so the module picks it up.
import { useSearchItServices } from "@api/useSearchItServices";

function wrapper({ children }: { children: ReactNode }) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>;
}

const svc = (n: number) => ({ id: `svc-${n}`, name: `Service ${n}` });
const page = (from: number, count: number, total: number) => ({
  services: Array.from({ length: count }, (_, i) => svc(from + i)),
  total,
  limit: 20,
  offset: from,
});

describe("useSearchItServices", () => {
  beforeEach(() => postMock.mockReset());

  it("loads the next page at the offset of what is already loaded, and stops at the total", async () => {
    postMock.mockResolvedValueOnce(page(0, 20, 25)).mockResolvedValueOnce(page(20, 5, 25));
    const { result } = renderHook(() => useSearchItServices("", true), { wrapper });

    await waitFor(() => expect(result.current.data).toHaveLength(20));
    expect(result.current.hasNextPage).toBe(true);
    expect(postMock).toHaveBeenLastCalledWith("/services/search", {
      filters: { searchQuery: "" },
      pagination: { offset: 0, limit: 20 },
    });

    act(() => result.current.fetchNextPage());

    await waitFor(() => expect(result.current.data).toHaveLength(25));
    expect(postMock).toHaveBeenLastCalledWith("/services/search", {
      filters: { searchQuery: "" },
      pagination: { offset: 20, limit: 20 },
    });
    expect(result.current.hasNextPage).toBe(false);
  });

  it("has no next page when the first page already holds every match", async () => {
    postMock.mockResolvedValueOnce(page(0, 3, 3));
    const { result } = renderHook(() => useSearchItServices("choreo", true), { wrapper });

    await waitFor(() => expect(result.current.data).toHaveLength(3));
    expect(result.current.hasNextPage).toBe(false);
  });

  it("shows a service once when new rows shift the offsets and it comes back on the next page", async () => {
    postMock.mockResolvedValueOnce(page(0, 20, 40)).mockResolvedValueOnce(page(19, 20, 41));
    const { result } = renderHook(() => useSearchItServices("", true), { wrapper });

    await waitFor(() => expect(result.current.data).toHaveLength(20));
    act(() => result.current.fetchNextPage());

    await waitFor(() => expect(result.current.data).toHaveLength(39));
    const ids = result.current.data.map((s) => s.id);
    expect(new Set(ids).size).toBe(ids.length);
  });

  it("stops on an empty page instead of requesting the same offset again", async () => {
    postMock.mockResolvedValueOnce(page(0, 20, 50)).mockResolvedValueOnce(page(20, 0, 50));
    const { result } = renderHook(() => useSearchItServices("", true), { wrapper });

    await waitFor(() => expect(result.current.data).toHaveLength(20));
    act(() => result.current.fetchNextPage());

    await waitFor(() => expect(postMock).toHaveBeenCalledTimes(2));
    await waitFor(() => expect(result.current.hasNextPage).toBe(false));
  });

  it("sends nothing while the dropdown is closed", () => {
    renderHook(() => useSearchItServices("", false), { wrapper });
    expect(postMock).not.toHaveBeenCalled();
  });
});
