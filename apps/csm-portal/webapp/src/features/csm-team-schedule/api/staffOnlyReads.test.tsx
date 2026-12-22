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

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { renderHook, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import { describe, expect, it, vi } from "vitest";

const get = vi.fn();
vi.mock("@api/backend/client", () => ({ useBackendApi: () => ({ get }) }));
vi.mock("@config/apiConfig", () => ({ apiConfig: { backendUrl: "https://example.test" } }));

const { useMyLeadTeams, useMarkerOnlyTeams } = await import("./useTeamSchedule");
const { useRotaAccess } = await import("./useRotaAccess");
const { useCaseAlertSettings } = await import("./useCaseAlertSettings");
const { useGetPagingChain } = await import("./usePagingChain");

function wrapper({ children }: { children: ReactNode }): JSX.Element {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return <QueryClientProvider client={client}>{children}</QueryClientProvider>;
}

// A reader limited to their own SME teams (product_team) is refused every one
// of these reads, so the page turns them off for them instead of asking.
const reads: Array<[string, (enabled?: boolean) => unknown]> = [
  ["my lead teams", (e) => useMyLeadTeams(e)],
  ["my marker-only teams", (e) => useMarkerOnlyTeams(e)],
  ["rota access", (e) => useRotaAccess(e)],
  ["case alert settings", (e) => useCaseAlertSettings(e)],
  ["the paging chain", (e) => useGetPagingChain("CRE", e)],
];

describe("reads only a lead, a rota admin or a paging role can use", () => {
  it.each(reads)("%s: is not requested when switched off", async (_name, use) => {
    get.mockReset();
    get.mockResolvedValue(undefined);
    renderHook(() => use(false), { wrapper });
    // Give a query that wrongly ran time to call.
    await new Promise((r) => setTimeout(r, 20));
    expect(get).not.toHaveBeenCalled();
  });

  it.each(reads)("%s: is still requested by default", async (_name, use) => {
    get.mockReset();
    get.mockResolvedValue(undefined);
    renderHook(() => use(), { wrapper });
    await waitFor(() => expect(get).toHaveBeenCalled());
  });
});
