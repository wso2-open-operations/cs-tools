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

import { renderHook } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const authFetchMock = vi.fn();
vi.mock("@hooks/useAuthApiClient", () => ({
  useAuthApiClient: () => authFetchMock,
}));

import { useBackendApi } from "@api/backend/client";

describe("useBackendApi patch", () => {
  beforeEach(() => {
    authFetchMock.mockReset();
    window.config = { CSM_PORTAL_BACKEND_BASE_URL: "https://be.test" } as typeof window.config;
  });

  it("resolves a 204 with no body instead of failing to parse one", async () => {
    // A body-less 204 has no JSON: reading it would throw after the change was made.
    authFetchMock.mockResolvedValue({
      ok: true,
      status: 204,
      json: () => Promise.reject(new SyntaxError("Unexpected end of JSON input")),
    });
    const { result } = renderHook(() => useBackendApi());
    await expect(result.current.patch("/audit-log/tables/account", { enabled: true })).resolves.toBeNull();
  });

  it("still reads the body of any other success", async () => {
    authFetchMock.mockResolvedValue({ ok: true, status: 200, json: () => Promise.resolve({ ok: 1 }) });
    const { result } = renderHook(() => useBackendApi());
    await expect(result.current.patch("/x", {})).resolves.toEqual({ ok: 1 });
  });
});
