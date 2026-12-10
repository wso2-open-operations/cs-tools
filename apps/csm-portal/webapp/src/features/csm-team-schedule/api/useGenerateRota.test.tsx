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

import type { ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, renderHook } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

const api = { put: vi.fn() };
vi.mock("@api/backend/client", () => ({ useBackendApi: () => api }));
vi.mock("@config/apiConfig", () => ({ apiConfig: { backendUrl: "https://example.test" } }));

import { useSetSpecialRotation } from "./useGenerateRota";

describe("useSetSpecialRotation", () => {
  it("refreshes the catalogue and Case Alerts' readiness once the span is saved", async () => {
    api.put.mockResolvedValue({ code: "SRE_SAAS" });
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const spy = vi.spyOn(qc, "invalidateQueries");
    const W = ({ children }: { children: ReactNode }) => <QueryClientProvider client={qc}>{children}</QueryClientProvider>;
    const { result } = renderHook(() => useSetSpecialRotation(), { wrapper: W });
    await act(() => result.current.mutateAsync({ startsOn: "2026-12-21", endsOn: null }));
    expect(api.put).toHaveBeenCalledWith("/team-schedule/rotas/SRE_SAAS/special-rotation", { startsOn: "2026-12-21", endsOn: null });
    expect(spy).toHaveBeenCalledWith({ queryKey: ["team-schedule", "catalogue"] });
    expect(spy).toHaveBeenCalledWith({ queryKey: ["team-schedule", "paging-readiness"] });
  });
});
