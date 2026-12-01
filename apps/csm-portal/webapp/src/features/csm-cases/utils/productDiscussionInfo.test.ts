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
  hasText,
  productPriorityLabel,
  productPriorityRole,
  productResponseSlaName,
  splitProductLabel,
} from "@features/csm-cases/utils/productDiscussionInfo";

describe("splitProductLabel", () => {
  it("splits product and version at the last hyphen before a digit-led suffix", () => {
    expect(splitProductLabel("wso2is-6.1.0")).toEqual({ product: "wso2is", version: "6.1.0" });
    expect(splitProductLabel("e2ea-1.0.0")).toEqual({ product: "e2ea", version: "1.0.0" });
  });

  it("keeps hyphens inside the product name", () => {
    expect(splitProductLabel("api-manager-4.3.0")).toEqual({ product: "api-manager", version: "4.3.0" });
  });

  it("takes a label without a version as all product", () => {
    expect(splitProductLabel("wso2is")).toEqual({ product: "wso2is", version: null });
    expect(splitProductLabel("choreo-enterprise")).toEqual({ product: "choreo-enterprise", version: null });
  });

  it("does not treat a non-numeric suffix as a version", () => {
    expect(splitProductLabel("wso2is-beta")).toEqual({ product: "wso2is-beta", version: null });
    expect(splitProductLabel("-1.0")).toEqual({ product: "-1.0", version: null });
  });

  it("gives nulls for blank or absent input and trims", () => {
    expect(splitProductLabel(null)).toEqual({ product: null, version: null });
    expect(splitProductLabel(undefined)).toEqual({ product: null, version: null });
    expect(splitProductLabel("   ")).toEqual({ product: null, version: null });
    expect(splitProductLabel("  wso2is-6.1.0 ")).toEqual({ product: "wso2is", version: "6.1.0" });
  });
});

describe("productPriorityRole", () => {
  it("gives only P0 the most severe colour and is neutral otherwise", () => {
    expect(productPriorityRole("P0")).toBe("error");
    expect(productPriorityRole("p0")).toBe("error");
    expect(productPriorityRole("P1")).toBe("warning");
    expect(productPriorityRole("P2")).toBe("info");
    expect(productPriorityRole("P3")).toBe("default");
    expect(productPriorityRole("P9")).toBe("default");
    expect(productPriorityRole("")).toBe("default");
    expect(productPriorityRole(null)).toBe("default");
  });
});

describe("productPriorityLabel", () => {
  it("spells out P0-P3 case-insensitively and trims", () => {
    expect(productPriorityLabel("P0")).toBe("P0 (Immediate)");
    expect(productPriorityLabel("P1")).toBe("P1 (High)");
    expect(productPriorityLabel(" p2 ")).toBe("P2 (Medium)");
    expect(productPriorityLabel("p3")).toBe("P3 (Low)");
  });

  it("returns other values trimmed and blank as null", () => {
    expect(productPriorityLabel(" urgent ")).toBe("urgent");
    expect(productPriorityLabel("  ")).toBeNull();
    expect(productPriorityLabel(null)).toBeNull();
    expect(productPriorityLabel(undefined)).toBeNull();
  });
});

describe("productResponseSlaName", () => {
  it("is Response for P0 and Acknowledgement otherwise", () => {
    expect(productResponseSlaName("P0")).toBe("Response");
    expect(productResponseSlaName(" p0 ")).toBe("Response");
    expect(productResponseSlaName("P1")).toBe("Acknowledgement");
    expect(productResponseSlaName("P3")).toBe("Acknowledgement");
    expect(productResponseSlaName(null)).toBe("Acknowledgement");
  });
});

describe("hasText", () => {
  it("is false for blank, null and undefined", () => {
    expect(hasText("  \n")).toBe(false);
    expect(hasText(null)).toBe(false);
    expect(hasText(undefined)).toBe(false);
    expect(hasText("x")).toBe(true);
  });
});
