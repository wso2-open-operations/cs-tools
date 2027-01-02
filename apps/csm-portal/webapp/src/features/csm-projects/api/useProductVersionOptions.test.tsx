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
import { describe, expect, it, vi } from "vitest";
import { ApiQueryKeys } from "@constants/apiConstants";
import { useProductVersionOptions } from "@features/csm-projects/api/useProductVersionOptions";
import { useSearchProductVersions } from "@features/csm-projects/api/useSearchProductVersions";

// One full record, with the fields only the dialogs read.
const FULL = { id: "v1", productId: "p1", version: "5.2.0", supportEolDate: "2030-01-01", currentSupportStatus: "active" };
vi.mock("@api/backend/client", () => ({
  useBackendApi: () => ({ post: vi.fn(async () => ({ productVersions: [FULL] })) }),
}));

describe("product version caches", () => {
  it("keep the picker's reduced options apart from the full records the dialogs read", async () => {
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={qc}>{children}</QueryClientProvider>;

    // The picker's hook runs first, which is what used to poison the shared key.
    const options = renderHook(() => useProductVersionOptions(["p1"]), { wrapper });
    await waitFor(() => expect(options.result.current.data).toHaveLength(1));
    expect(options.result.current.data[0]).toEqual({ id: "v1", productId: "p1", version: "5.2.0" });

    const full = renderHook(() => useSearchProductVersions("p1"), { wrapper });
    await waitFor(() => expect(full.result.current.data).toHaveLength(1));
    // The dialogs still get the whole record, EOL date included.
    expect(full.result.current.data?.[0]).toMatchObject({ supportEolDate: "2030-01-01", currentSupportStatus: "active" });

    // Two entries under the one prefix, so invalidating a product's versions reaches both.
    const entries = qc.getQueryCache().findAll({ queryKey: [ApiQueryKeys.PRODUCT_VERSIONS_SEARCH, "p1"] });
    expect(entries).toHaveLength(2);
    expect(new Set(entries.map((e) => JSON.stringify(e.queryKey))).size).toBe(2);
  });
});
