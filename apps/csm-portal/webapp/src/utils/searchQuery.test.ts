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

import { describe, expect, it } from "vitest";
import { SEARCH_QUERY_MAX_LENGTH, clampSearchQuery } from "./searchQuery";

describe("clampSearchQuery", () => {
  it("passes a query of exactly the limit through unchanged", () => {
    const q = "a".repeat(SEARCH_QUERY_MAX_LENGTH);
    expect(clampSearchQuery(q)).toBe(q);
  });

  it("caps a 250 character query at the limit", () => {
    const out = clampSearchQuery("b".repeat(250));
    expect(out).toHaveLength(SEARCH_QUERY_MAX_LENGTH);
    expect(out).toBe("b".repeat(SEARCH_QUERY_MAX_LENGTH));
  });

  it("trims surrounding whitespace", () => {
    expect(clampSearchQuery("  hello  ")).toBe("hello");
  });

  it("counts code points, not UTF-16 units, and never splits a surrogate pair", () => {
    const emoji = "\u{1F600}";
    const atLimit = emoji.repeat(SEARCH_QUERY_MAX_LENGTH);
    expect(clampSearchQuery(atLimit)).toBe(atLimit);
    const out = clampSearchQuery(emoji.repeat(250));
    expect(Array.from(out)).toHaveLength(SEARCH_QUERY_MAX_LENGTH);
  });
});
