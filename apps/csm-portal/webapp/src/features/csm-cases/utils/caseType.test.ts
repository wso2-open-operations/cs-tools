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
import {
  ALL_CASE_TYPES,
  CASE_TYPE_LABEL,
  filterableCaseTypes,
  caseTypeDetailBasePath,
} from "./caseType";

describe("product discussion case type", () => {
  it("routes to the product discussion detail page", () => {
    expect(caseTypeDetailBasePath("product_discussion")).toBe("/product-discussions");
  });

  it("is offered by the filter only when git internals is on, and never searched by default", () => {
    expect(ALL_CASE_TYPES).not.toContain("product_discussion");
    window.config = { ...window.config, CSM_GIT_INTERNALS_ENABLED: undefined } as Window["config"];
    expect(filterableCaseTypes()).toEqual(ALL_CASE_TYPES);
    window.config = { ...window.config, CSM_GIT_INTERNALS_ENABLED: true } as Window["config"];
    expect(filterableCaseTypes()).toContain("product_discussion");
    window.config = { ...window.config, CSM_GIT_INTERNALS_ENABLED: undefined } as Window["config"];
    expect(CASE_TYPE_LABEL.product_discussion).toBe("Product discussion");
  });
});
