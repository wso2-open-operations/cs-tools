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

import { act, renderHook } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { ReactNode } from "react";

const api = { get: vi.fn(), post: vi.fn(), put: vi.fn(), patch: vi.fn(), del: vi.fn() };
vi.mock("@api/backend/client", () => ({ useBackendApi: () => api }));

import { useAddSmeMember, useDeleteSmeMember, usePostSmeTeam, usePutSmeMember } from "./useSmeGitIssueAlerts";

function wrapper() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const spy = vi.spyOn(qc, "invalidateQueries");
  const W = ({ children }: { children: ReactNode }) => <QueryClientProvider client={qc}>{children}</QueryClientProvider>;
  return { W, spy };
}

beforeEach(() => {
  for (const fn of Object.values(api)) fn.mockReset();
});

// A team or a member change moves the schedule catalogue's teams and member lists, so it is read again.
describe("SME Git issue team and member writes also refresh the schedule catalogue", () => {
  const CATALOGUE = { queryKey: ["team-schedule", "catalogue"] };
  const ALERTS = { queryKey: ["team-schedule", "sme-git-issue-alerts"] };

  it("usePostSmeTeam", async () => {
    api.post.mockResolvedValue({});
    const { W, spy } = wrapper();
    const { result } = renderHook(() => usePostSmeTeam(), { wrapper: W });
    await act(() => result.current.mutateAsync({ name: "A", key: "a", repository: "o/r" }));
    expect(spy).toHaveBeenCalledWith(ALERTS);
    expect(spy).toHaveBeenCalledWith(CATALOGUE);
  });

  it("useAddSmeMember", async () => {
    api.put.mockResolvedValue({});
    const { W, spy } = wrapper();
    const { result } = renderHook(() => useAddSmeMember(), { wrapper: W });
    await act(() => result.current.mutateAsync({ teamKey: "a", userId: "u" }));
    expect(spy).toHaveBeenCalledWith(ALERTS);
    expect(spy).toHaveBeenCalledWith(CATALOGUE);
  });

  it("usePutSmeMember", async () => {
    api.put.mockResolvedValue({});
    const { W, spy } = wrapper();
    const { result } = renderHook(() => usePutSmeMember(), { wrapper: W });
    await act(() => result.current.mutateAsync({ teamKey: "a", userId: "u" }));
    expect(spy).toHaveBeenCalledWith(CATALOGUE);
  });

  it("useDeleteSmeMember", async () => {
    api.del.mockResolvedValue(null);
    const { W, spy } = wrapper();
    const { result } = renderHook(() => useDeleteSmeMember(), { wrapper: W });
    await act(() => result.current.mutateAsync({ teamKey: "a", userId: "u" }));
    expect(spy).toHaveBeenCalledWith(ALERTS);
    expect(spy).toHaveBeenCalledWith(CATALOGUE);
  });
});
