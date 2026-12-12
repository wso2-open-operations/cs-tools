// Copyright (c) 2026 WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
// Version 2.0 (the "License"); you may not use this file except
// in compliance with the License. You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

import { act, renderHook } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { useUrlSyncedText } from "@hooks/useUrlSyncedText";

describe("useUrlSyncedText", () => {
  it("shows what was typed at once, before the URL catches up, and commits it", () => {
    const commit = vi.fn();
    const { result } = renderHook(({ url }) => useUrlSyncedText(url, commit), {
      initialProps: { url: "" },
    });

    act(() => result.current[1]("ab"));

    expect(result.current[0]).toBe("ab");
    expect(commit).toHaveBeenCalledWith("ab");
  });

  it("keeps newer text when an older commit comes back from the URL", () => {
    const { result, rerender } = renderHook(({ url }) => useUrlSyncedText(url, () => {}), {
      initialProps: { url: "" },
    });

    act(() => result.current[1]("a"));
    act(() => result.current[1]("ab"));
    rerender({ url: "a" });

    expect(result.current[0]).toBe("ab");

    rerender({ url: "ab" });
    expect(result.current[0]).toBe("ab");
  });

  it("adopts a URL change that did not come from typing", () => {
    const { result, rerender } = renderHook(({ url }) => useUrlSyncedText(url, () => {}), {
      initialProps: { url: "jane" },
    });

    act(() => result.current[1]("janet"));
    rerender({ url: "janet" });
    rerender({ url: "" });

    expect(result.current[0]).toBe("");
  });
});
