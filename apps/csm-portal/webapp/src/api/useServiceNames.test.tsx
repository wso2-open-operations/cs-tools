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
import { useServiceNames } from "@api/useServiceNames";

const post = vi.fn();
vi.mock("@api/backend/client", () => ({
  useBackendApi: () => ({ post }),
}));

const ID = "00000000-0000-0000-0000-00000000000a";

let client: QueryClient;

function wrapper({ children }: { children: ReactNode }) {
  return <QueryClientProvider client={client}>{children}</QueryClientProvider>;
}

describe("useServiceNames", () => {
  beforeEach(() => {
    post.mockReset();
    client = new QueryClient();
  });

  it("resolves ids to names with one ids-filtered search", async () => {
    post.mockResolvedValue({ services: [{ id: ID, name: "Acme Service" }], total: 1, offset: 0, limit: 1 });
    const { result } = renderHook(() => useServiceNames([ID]), { wrapper });
    await waitFor(() => expect(result.current.get(ID)).toBe("Acme Service"));
    expect(post).toHaveBeenCalledTimes(1);
    expect(post).toHaveBeenCalledWith("/services/search", {
      filters: { ids: [ID] },
      pagination: { offset: 0, limit: 1 },
    });
  });

  it("makes no request when there are no ids", async () => {
    const { result } = renderHook(() => useServiceNames([]), { wrapper });
    await new Promise((r) => setTimeout(r, 20));
    expect(post).not.toHaveBeenCalled();
    expect(result.current.size).toBe(0);
  });

  const makeIds = (n: number): string[] =>
    Array.from({ length: n }, (_, i) => `00000000-0000-0000-0000-${String(i).padStart(12, "0")}`);
  const echo = (_url: string, body: { filters: { ids: string[] } }) =>
    Promise.resolve({
      services: body.filters.ids.map((id) => ({ id, name: `Name ${id}` })),
      total: body.filters.ids.length,
      offset: 0,
      limit: body.filters.ids.length,
    });

  it("sends exactly 50 ids in one request", async () => {
    post.mockImplementation(echo);
    renderHook(() => useServiceNames(makeIds(50)), { wrapper });
    await waitFor(() => expect(post).toHaveBeenCalledTimes(1));
    expect(post.mock.calls[0][1].pagination).toEqual({ offset: 0, limit: 50 });
  });

  it("splits 51 ids into 50 + 1, each limit at most 50, and merges every name", async () => {
    post.mockImplementation(echo);
    const ids = makeIds(51);
    const { result } = renderHook(() => useServiceNames(ids), { wrapper });
    await waitFor(() => expect(result.current.size).toBe(51));
    expect(post).toHaveBeenCalledTimes(2);
    const sizes = post.mock.calls.map((c) => c[1].filters.ids.length).sort((a, b) => b - a);
    expect(sizes).toEqual([50, 1]);
    for (const c of post.mock.calls) expect(c[1].pagination.limit).toBeLessThanOrEqual(50);
    expect(result.current.get(ids[50])).toBe(`Name ${ids[50]}`);
  });

  it("sends at most 200 ids, as 4 requests of 50", async () => {
    post.mockImplementation(echo);
    renderHook(() => useServiceNames(makeIds(250)), { wrapper });
    await waitFor(() => expect(post).toHaveBeenCalledTimes(4));
    expect(post.mock.calls.flatMap((c) => c[1].filters.ids)).toHaveLength(200);
    for (const c of post.mock.calls) expect(c[1].pagination.limit).toBe(50);
  });

  it("keeps the names of the other requests when one rejects", async () => {
    let n = 0;
    post.mockImplementation((u: string, body: { filters: { ids: string[] } }) =>
      n++ === 1 ? Promise.reject(new Error("boom")) : echo(u, body),
    );
    const { result } = renderHook(() => useServiceNames(makeIds(150)), { wrapper });
    await waitFor(() => expect(result.current.size).toBe(100));
    expect(post).toHaveBeenCalledTimes(3);
  });

  it("returns an empty map, without retrying, when the lookup fails", async () => {
    post.mockRejectedValue(new Error("boom"));
    const { result } = renderHook(() => useServiceNames([ID]), { wrapper });
    await waitFor(() => expect(post).toHaveBeenCalledTimes(1));
    await new Promise((r) => setTimeout(r, 50));
    expect(post).toHaveBeenCalledTimes(1);
    expect(result.current.size).toBe(0);
  });
});
