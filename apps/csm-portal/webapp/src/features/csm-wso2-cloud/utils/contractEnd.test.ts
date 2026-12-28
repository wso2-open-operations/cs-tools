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
  contractEndProblem,
  suggestContractEnd,
} from "@features/csm-wso2-cloud/utils/contractEnd";
import type { CloudSalesforceAccount } from "@features/csm-wso2-cloud/types/wso2Cloud";

const today = new Date(Date.UTC(2026, 11, 3, 12)); // 3 Dec 2026, midday UTC

const account = (endDates: (string | undefined)[]): CloudSalesforceAccount => ({
  id: "001000000000001AAA",
  hasActiveSubscription: true,
  activeOpportunities: endDates.map((endDate, i) => ({ id: `006${i}`, endDate })),
  projects: [],
});

describe("suggestContractEnd", () => {
  it("takes the latest end date still to come", () => {
    expect(suggestContractEnd(account(["2027-06-30", "2028-11-30", "2026-01-01"]), today)).toEqual({
      value: "2028-11-30",
      fromSalesforce: true,
    });
  });

  it("falls back to one year from today", () => {
    expect(suggestContractEnd(undefined, today)).toEqual({ value: "2027-12-03", fromSalesforce: false });
    expect(suggestContractEnd(account([undefined, "2025-01-01"]), today)).toEqual({
      value: "2027-12-03",
      fromSalesforce: false,
    });
  });

  it("ignores an end date the backend would refuse", () => {
    expect(suggestContractEnd(account(["2099-01-01"]), today).fromSalesforce).toBe(false);
  });

  it("keeps a valid end date when a later one would be refused", () => {
    expect(suggestContractEnd(account(["2028-11-30", "2099-01-01"]), today)).toEqual({
      value: "2028-11-30",
      fromSalesforce: true,
    });
  });

  it("counts days in UTC, as the backend does", () => {
    // 20:00 on 3 Dec in UTC-8 is already 4 Dec in UTC, so 4 Dec is not after today.
    const lateWest = new Date(Date.UTC(2026, 11, 4, 4));
    expect(contractEndProblem("2026-12-04", lateWest)).toBe("The contract end must be after today.");
    expect(contractEndProblem("2026-12-05", lateWest)).toBeUndefined();
  });
});

describe("contractEndProblem", () => {
  it.each([
    ["", "Enter the contract's last day."],
    ["2026-12-03", "The contract end must be after today."],
    ["2036-12-04", "The contract end must be within 10 years."],
  ])("%s", (value, problem) => {
    expect(contractEndProblem(value, today)).toBe(problem);
  });

  it("accepts a date ahead", () => {
    expect(contractEndProblem("2026-12-04", today)).toBeUndefined();
    expect(contractEndProblem("2036-12-03", today)).toBeUndefined();
  });
});
