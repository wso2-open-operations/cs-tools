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

const post = vi.fn();
vi.mock("@api/backend/client", () => ({ useBackendApi: () => ({ post }) }));

import { useTeamKeyFromSegment } from "@features/csm-admin/hooks/useTeamKeyFromSegment";

let client: QueryClient;
function wrapper({ children }: { children: ReactNode }) {
  return <QueryClientProvider client={client}>{children}</QueryClientProvider>;
}

const team = (id: string) => ({ id, name: id });

function registryOf(keys: string[]) {
  post.mockImplementation(async (_path: string, body: { pagination: { limit: number; offset: number } }) => {
    const { limit, offset } = body.pagination;
    return { teams: keys.slice(offset, offset + limit).map(team), total: keys.length, limit, offset };
  });
}

beforeEach(() => {
  post.mockReset();
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
});

describe("useTeamKeyFromSegment", () => {
  it("needs no lookup for a UUID", () => {
    const uuid = "0f6b1c52-3a4e-4c1d-9a55-2d7f0e8b9c10";
    const { result } = renderHook(() => useTeamKeyFromSegment(uuid), { wrapper });
    expect(result.current).toMatchObject({ teamKey: uuid, status: "resolved" });
    expect(post).not.toHaveBeenCalled();
  });

  it("uses the key carried by the link when its kebab form is the segment, with no lookup", () => {
    const { result } = renderHook(() => useTeamKeyFromSegment("zeta-team", "zeta_team"), { wrapper });
    expect(result.current).toMatchObject({ teamKey: "zeta_team", status: "resolved" });
    expect(post).not.toHaveBeenCalled();
  });

  it("ignores a carried key that does not belong to the segment", async () => {
    registryOf(["alpha"]);
    const { result } = renderHook(() => useTeamKeyFromSegment("alpha", "other_team"), { wrapper });
    await waitFor(() => expect(result.current.status).toBe("resolved"));
    expect(result.current.teamKey).toBe("alpha");
  });

  it("finds a team past the first page", async () => {
    const keys = Array.from({ length: 60 }, (_, i) => `team_${i}`);
    registryOf(keys);
    const { result } = renderHook(() => useTeamKeyFromSegment("team-57"), { wrapper });
    await waitFor(() => expect(result.current.status).toBe("resolved"));
    expect(result.current.teamKey).toBe("team_57");
    expect(post).toHaveBeenCalledTimes(2);
  });

  it("does not open one of a_b and a-b for a link with no key: both share the segment", async () => {
    registryOf(["a_b", "a-b"]);
    const { result } = renderHook(() => useTeamKeyFromSegment("a-b"), { wrapper });
    await waitFor(() => expect(result.current.status).toBe("ambiguous"));
    expect(result.current.teamKey).toBeUndefined();
  });

  it("opens each of a_b and a-b from a link that carries its key", () => {
    const first = renderHook(() => useTeamKeyFromSegment("a-b", "a_b"), { wrapper });
    const second = renderHook(() => useTeamKeyFromSegment("a-b", "a-b"), { wrapper });
    expect(first.result.current.teamKey).toBe("a_b");
    expect(second.result.current.teamKey).toBe("a-b");
  });

  it("reports a team that is only in the registry, not the listing, as not found for a direct link", async () => {
    registryOf(["alpha"]);
    const { result } = renderHook(() => useTeamKeyFromSegment("registry-only"), { wrapper });
    await waitFor(() => expect(result.current.status).toBe("notFound"));
    expect(result.current.teamKey).toBeUndefined();
  });

  it("reports two keys with the same kebab form as ambiguous instead of picking one", async () => {
    registryOf(["x_y-z", "x-y_z"]);
    const { result } = renderHook(() => useTeamKeyFromSegment("x-y-z"), { wrapper });
    await waitFor(() => expect(result.current.status).toBe("ambiguous"));
    expect(result.current.teamKey).toBeUndefined();
  });

  it("reports an unknown team as not found", async () => {
    registryOf(["alpha"]);
    const { result } = renderHook(() => useTeamKeyFromSegment("zeta-team"), { wrapper });
    await waitFor(() => expect(result.current.status).toBe("notFound"));
    expect(result.current.teamKey).toBeUndefined();
  });

  it("reports a failed lookup as an error, never as a key", async () => {
    post.mockRejectedValue(new Error("boom"));
    const { result } = renderHook(() => useTeamKeyFromSegment("zeta-team"), { wrapper });
    await waitFor(() => expect(result.current.status).toBe("error"));
    expect(result.current.teamKey).toBeUndefined();
  });
});
