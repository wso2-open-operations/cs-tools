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

/// <reference types="node" />
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { describe, expect, it } from "vitest";
import { filterInlineStyle } from "@utils/sanitizeInlineStyle";

const readSource = (relative: string): string => readFileSync(fileURLToPath(new URL(relative, import.meta.url)), "utf8");

describe("sanitizeInlineStyle copies", () => {
  it("is byte-identical in the CSM portal and the customer portal", () => {
    // The two apps keep their own copy of this filter. Change both together.
    expect(readSource("../../../../../csm-portal/webapp/src/utils/sanitizeInlineStyle.ts")).toBe(readSource("../sanitizeInlineStyle.ts"));
  });
});

describe("filterInlineStyle font-weight", () => {
  it.each(["normal", "bold", "bolder", "lighter", "100", "400", "900", "BOLD"])("keeps %s", (value) => {
    expect(filterInlineStyle(`font-weight: ${value}`)).toBe(`font-weight: ${value}`);
  });

  it.each(["huge", "boldest", "50", "950", "1000", "bold bold", "inherit"])("drops %s", (value) => {
    expect(filterInlineStyle(`font-weight: ${value}`)).toBe("");
  });
});
