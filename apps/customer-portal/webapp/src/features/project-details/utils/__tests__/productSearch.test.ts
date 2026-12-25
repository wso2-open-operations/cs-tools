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
import { normalizeProductSearchQuery } from "@features/project-details/utils/productSearch";

describe("normalizeProductSearchQuery", () => {
  it("trims and treats missing or blank input as empty", () => {
    expect(normalizeProductSearchQuery("  gat ")).toBe("gat");
    expect(normalizeProductSearchQuery("   ")).toBe("");
    expect(normalizeProductSearchQuery(undefined)).toBe("");
  });

  it("keeps 200 characters and cuts 201 down to 200", () => {
    expect(normalizeProductSearchQuery("a".repeat(200))).toHaveLength(200);
    expect(normalizeProductSearchQuery("a".repeat(201))).toHaveLength(200);
  });

  it("counts code points, not UTF-16 units, and never splits a pair", () => {
    const emoji200 = "😀".repeat(200);
    expect(normalizeProductSearchQuery(emoji200)).toBe(emoji200);
    const cut = normalizeProductSearchQuery("😀".repeat(201));
    expect(Array.from(cut)).toHaveLength(200);
    expect(cut.endsWith("😀")).toBe(true);
  });
});
