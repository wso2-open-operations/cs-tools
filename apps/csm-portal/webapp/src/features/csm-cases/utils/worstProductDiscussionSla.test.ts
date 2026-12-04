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
import type {
  ProductDiscussionSla,
  ProductDiscussionSlaState,
} from "@features/csm-cases/types/productWorkItems";
import {
  productDiscussionSlaPercentText,
  worstProductDiscussionSla,
} from "@features/csm-cases/utils/productWorkItems";

function sla(state: ProductDiscussionSlaState, name: string = state): ProductDiscussionSla {
  return {
    state,
    budgetSeconds: 100,
    consumedSeconds: 10,
    remainingSeconds: 90,
    percentage: 10,
    running: state === "OK",
    policyName: name,
  };
}

describe("worstProductDiscussionSla", () => {
  it("orders breached > at risk > running > paused > met > none", () => {
    const order: ProductDiscussionSlaState[] = ["BREACHED", "AT_RISK", "OK", "PAUSED", "MET", "NONE"];
    for (let i = 0; i < order.length; i++) {
      for (let j = i + 1; j < order.length; j++) {
        expect(worstProductDiscussionSla(sla(order[j]), sla(order[i]))?.state).toBe(order[i]);
        expect(worstProductDiscussionSla(sla(order[i]), sla(order[j]))?.state).toBe(order[i]);
      }
    }
  });

  it("returns the response clock on a tie", () => {
    const response = sla("OK", "response");
    expect(worstProductDiscussionSla(response, sla("OK", "resolution"))).toBe(response);
  });

  it("returns the one clock that exists, or null", () => {
    const only = sla("MET");
    expect(worstProductDiscussionSla(undefined, only)).toBe(only);
    expect(worstProductDiscussionSla(only, null)).toBe(only);
    expect(worstProductDiscussionSla(null, undefined)).toBeNull();
  });
});

describe("productDiscussionSlaPercentText", () => {
  it("rounds the percentage, including values over 100", () => {
    expect(productDiscussionSlaPercentText({ ...sla("OK"), percentage: 42.4 })).toBe("42%");
    expect(productDiscussionSlaPercentText({ ...sla("BREACHED"), percentage: 111.6 })).toBe("112%");
  });

  it("is null for no clock or state NONE", () => {
    expect(productDiscussionSlaPercentText(null)).toBeNull();
    expect(productDiscussionSlaPercentText(undefined)).toBeNull();
    expect(productDiscussionSlaPercentText(sla("NONE"))).toBeNull();
  });
});
