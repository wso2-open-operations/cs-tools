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

const getMock = vi.fn();
vi.mock("@api/backend/client", () => ({
  useBackendApi: () => ({ get: getMock }),
}));

const gitInternalsEnabledMock = vi.fn(() => true);
vi.mock("@config/gitInternalsConfig", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@config/gitInternalsConfig")>()),
  isGitInternalsEnabled: () => gitInternalsEnabledMock(),
}));

// Imported after the mocks above so the module picks them up.
import { useCaseProductWorkItems } from "@features/csm-cases/api/useCaseProductWorkItems";

function wrapper({ children }: { children: ReactNode }) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>;
}

describe("useCaseProductWorkItems", () => {
  beforeEach(() => {
    getMock.mockReset();
    gitInternalsEnabledMock.mockReturnValue(true);
  });

  it("requests the case's product work items while git internals is on", async () => {
    getMock.mockResolvedValue({ items: [{ id: "pd-1" }] });
    const { result } = renderHook(() => useCaseProductWorkItems("case-1"), { wrapper });
    await waitFor(() => expect(result.current.isSuccess).toBe(true));
    expect(getMock).toHaveBeenCalledWith("/cases/case-1/product-work-items");
  });

  it("sends no request while git internals is off", async () => {
    gitInternalsEnabledMock.mockReturnValue(false);
    const { result } = renderHook(() => useCaseProductWorkItems("case-1"), { wrapper });
    await new Promise((r) => setTimeout(r, 20));
    expect(getMock).not.toHaveBeenCalled();
    expect(result.current.fetchStatus).toBe("idle");
  });
});
