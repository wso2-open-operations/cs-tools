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
import css from "./global.css?raw";

describe("global.css", () => {
  it("has one focus ring, and names the MUI controls whose own rules set outline: 0", () => {
    expect(css).toMatch(/:focus-visible\s*\{\s*outline:\s*2px solid var\(--sla-primary\);\s*outline-offset:\s*2px;/);
    for (const selector of [".MuiButtonBase-root:focus-visible", ".MuiSelect-select:focus-visible"]) {
      expect(css).toContain(selector);
    }
    expect(css).toMatch(/\.MuiSelect-select:focus-visible\s*\{\s*outline:[^;]*!important/);
  });

  it("declares the solid card token as an opaque colour in both themes", () => {
    const solid = [...css.matchAll(/--sla-card-solid:\s*(#[0-9a-fA-F]+);/g)].map((m) => m[1]);
    expect(solid).toHaveLength(2);
    for (const hex of solid) expect(hex).toHaveLength(7);
  });
});
