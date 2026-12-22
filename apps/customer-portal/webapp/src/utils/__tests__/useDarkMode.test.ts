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

import { act, renderHook, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { useDarkMode } from "@utils/useDarkMode";

// Exercise the real hook; undo the global mock from vitest.setup.ts.
vi.unmock("@utils/useDarkMode");

// vitest.setup.ts replaces this hook with a stub for component tests; this file
// tests the real one.
vi.unmock("@utils/useDarkMode");

describe("useDarkMode", () => {
  it("reflects data-color-scheme changes", async () => {
    document.documentElement.setAttribute("data-color-scheme", "light");
    const { result } = renderHook(() => useDarkMode());
    expect(result.current).toBe(false);

    act(() => {
      document.documentElement.setAttribute("data-color-scheme", "dark");
    });

    await waitFor(() => expect(result.current).toBe(true));
  });
});
