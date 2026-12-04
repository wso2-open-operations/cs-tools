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

import { createElement, type ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { renderHook, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const postMock = vi.fn();
vi.mock("@api/backend/client", () => ({ useBackendApi: () => ({ post: postMock }) }));
const gitInternalsEnabledMock = vi.fn(() => true);
vi.mock("@config/gitInternalsConfig", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@config/gitInternalsConfig")>()),
  isGitInternalsEnabled: () => gitInternalsEnabledMock(),
}));

const { classifyQuickProductDiscussionQuery, useQuickProductDiscussionSearch } = await import(
  "./useQuickProductDiscussionSearch"
);

function wrapper({ children }: { children: ReactNode }) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return createElement(QueryClientProvider, { client: queryClient }, children);
}

describe("useQuickProductDiscussionSearch", () => {
  beforeEach(() => {
    postMock.mockReset();
    gitInternalsEnabledMock.mockReturnValue(true);
  });

  it("searches while git internals is on", async () => {
    postMock.mockResolvedValue({ items: [{ id: "pd-1" }] });
    const { result } = renderHook(() => useQuickProductDiscussionSearch("login"), { wrapper });
    await waitFor(() => expect(result.current.isSuccess).toBe(true));
    expect(postMock).toHaveBeenCalledWith("/product-work-items/search", expect.anything());
  });

  it("sends nothing while git internals is off", async () => {
    gitInternalsEnabledMock.mockReturnValue(false);
    const { result } = renderHook(() => useQuickProductDiscussionSearch("login"), { wrapper });
    await new Promise((r) => setTimeout(r, 20));
    expect(postMock).not.toHaveBeenCalled();
    expect(result.current.fetchStatus).toBe("idle");
  });
});

describe("classifyQuickProductDiscussionQuery", () => {
  it.each(["PD0000003", "pd0000003", "Pd1234567"])("treats %s as a PD number", (q) => {
    expect(classifyQuickProductDiscussionQuery(q)).toBe("number");
  });

  it.each(["PD000003", "PD00000033", "PD", "xPD0000003", "PD0000003x", "login bug", "42"])(
    "treats %s as free text",
    (q) => {
      expect(classifyQuickProductDiscussionQuery(q)).toBe("text");
    },
  );
});
