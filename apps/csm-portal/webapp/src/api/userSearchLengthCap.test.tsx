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

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { renderHook, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { useSearchInternalUsersByName, useSearchUsersByName } from "@api/useSearchUsersByName";
import { useInfiniteUserSearch } from "@features/csm-cases/api/useUserSearch";
import { useSearchUsers } from "@features/csm-users/api/useSearchUsers";

const { post, authFetch } = vi.hoisted(() => ({ post: vi.fn(), authFetch: vi.fn() }));

vi.mock("@config/apiConfig", () => ({ apiConfig: { backendUrl: "https://example.test" } }));
vi.mock("@api/backend/client", () => ({ useBackendApi: () => ({ post }) }));
vi.mock("@hooks/useAuthApiClient", () => ({ useAuthApiClient: () => authFetch }));

function wrapper({ children }: { children: ReactNode }) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return <QueryClientProvider client={client}>{children}</QueryClientProvider>;
}

const LONG_QUERY = "a".repeat(250);

describe("user search query length", () => {
  beforeEach(() => {
    post.mockReset().mockResolvedValue({ users: [] });
    authFetch.mockReset().mockResolvedValue({ ok: true, json: async () => ({ users: [] }) });
  });

  const hooks: [string, () => unknown][] = [
    ["useSearchUsersByName", () => useSearchUsersByName(LONG_QUERY, true)],
    ["useSearchInternalUsersByName", () => useSearchInternalUsersByName(LONG_QUERY, true)],
    ["useInfiniteUserSearch", () => useInfiniteUserSearch(LONG_QUERY, true)],
  ];

  it.each(hooks)("%s sends at most 200 characters", async (_name, hook) => {
    renderHook(hook, { wrapper });
    await waitFor(() => expect(post).toHaveBeenCalled());
    expect(post.mock.calls[0][1].filters.searchQuery).toHaveLength(200);
  });

  it("useSearchUsers sends at most 200 characters", async () => {
    renderHook(() => useSearchUsers({ filters: { searchQuery: LONG_QUERY } }), { wrapper });
    await waitFor(() => expect(authFetch).toHaveBeenCalled());
    expect(JSON.parse(authFetch.mock.calls[0][1].body).filters.searchQuery).toHaveLength(200);
  });
});
