/**
 * Copyright (c) 2026 WSO2 LLC. (https://www.wso2.com).
 *
 * WSO2 LLC. licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License.
 * You may obtain a copy of the License at
 *
 * http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

import { describe, expect, it } from "vitest";
import { isProductSmeRota, rotaGroupOf, rotaPickerMatters } from "./rotaGroups";

describe("rotaGroupOf", () => {
  it("groups SME rotas by SMEG_ prefix and leaves other families ungrouped", () => {
    expect(rotaGroupOf("SME", "SME_CLOUD")).toBe("Cloud SMEs");
    expect(rotaGroupOf("SME", "SMEG_INTEGRATION")).toBe("Product SMEs");
    expect(rotaGroupOf("SRE", "SRE_SAAS")).toBeUndefined();
    expect(rotaGroupOf("CRE", "CRE_X")).toBeUndefined();
  });
});

describe("isProductSmeRota", () => {
  it("is true only for a Product SME team's SMEG_ rota", () => {
    expect(isProductSmeRota("SMEG_1A2B")).toBe(true);
    expect(isProductSmeRota("SME_CLOUD")).toBe(false);
    expect(isProductSmeRota(undefined)).toBe(false);
  });
});

describe("rotaPickerMatters", () => {
  it("hides the picker for SME on the Roster and This week views only", () => {
    expect(rotaPickerMatters("SME", "roster")).toBe(false);
    expect(rotaPickerMatters("SME", "week")).toBe(false);
    expect(rotaPickerMatters("SME", "today")).toBe(true);
    expect(rotaPickerMatters("SRE", "roster")).toBe(true);
    expect(rotaPickerMatters("CRE", "week")).toBe(true);
  });
});
