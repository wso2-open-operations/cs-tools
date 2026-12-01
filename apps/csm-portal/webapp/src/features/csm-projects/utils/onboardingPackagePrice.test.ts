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
import { formatOnboardingPackagePrice } from "@features/csm-projects/utils/onboardingPackagePrice";

describe("formatOnboardingPackagePrice", () => {
  it.each([undefined, null, Number.NaN, Number.POSITIVE_INFINITY])("shows a dash for %s", (v) => {
    expect(formatOnboardingPackagePrice(v)).toBe("—");
  });

  it("shows whole amounts without decimals and with thousands separators", () => {
    expect(formatOnboardingPackagePrice(5000)).toBe("5,000");
    expect(formatOnboardingPackagePrice(1250000)).toBe("1,250,000");
  });

  it("shows other amounts with two decimals", () => {
    expect(formatOnboardingPackagePrice(12500.5)).toBe("12,500.50");
    expect(formatOnboardingPackagePrice(0.5)).toBe("0.50");
  });

  it("shows a real zero as 0, not as a dash", () => {
    expect(formatOnboardingPackagePrice(0)).toBe("0");
  });

  it("adds no currency symbol, since the amount has no currency", () => {
    expect(formatOnboardingPackagePrice(5000)).not.toMatch(/[$€£]|USD/);
  });
});
