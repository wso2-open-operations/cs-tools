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

import { describe, expect, it } from "vitest";
import { isFetchNetworkError } from "@utils/fetchNetworkError";

describe("isFetchNetworkError", () => {
  it.each([
    "Failed to fetch",
    "NetworkError when attempting to fetch resource.",
    "Load failed",
    "Network request failed",
  ])("recognises the browser's network failure %j", (message) => {
    expect(isFetchNetworkError(new TypeError(message))).toBe(true);
  });

  it("does not take a backend answer or an unrelated bug for one", () => {
    expect(isFetchNetworkError(new Error("Failed to fetch"))).toBe(false);
    expect(isFetchNetworkError(new TypeError("Cannot read properties of undefined (reading 'id')"))).toBe(false);
    expect(isFetchNetworkError(new DOMException("The user aborted a request.", "AbortError"))).toBe(false);
    expect(isFetchNetworkError("Failed to fetch")).toBe(false);
  });
});
