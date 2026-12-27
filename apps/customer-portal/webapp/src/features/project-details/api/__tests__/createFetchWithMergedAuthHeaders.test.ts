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

import { afterEach, describe, expect, it, vi } from "vitest";
import { createFetchWithMergedAuthHeaders } from "@features/project-details/api/usePostDeploymentProductsSearch";

describe("createFetchWithMergedAuthHeaders", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("sets the bearer token, keeps caller headers, and sends no x-user-id-token", async () => {
    const fetchMock = vi.fn().mockResolvedValue({ ok: true });
    vi.stubGlobal("fetch", fetchMock);

    await createFetchWithMergedAuthHeaders("token-1")("https://api.test/search", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
    });

    const headers = fetchMock.mock.calls[0][1].headers as Headers;
    expect(headers.get("Authorization")).toBe("Bearer token-1");
    expect(headers.get("Content-Type")).toBe("application/json");
    expect(headers.has("x-user-id-token")).toBe(false);
  });
});
