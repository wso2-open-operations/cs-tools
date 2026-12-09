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
  monthLabel,
  monthName,
  previousMonthKey,
  summarizeMau,
  utcMonthKey,
} from "@features/csm-wso2-cloud/utils/mau";

describe("MAU helpers", () => {
  it("uses the UTC month", () => {
    expect(utcMonthKey(new Date("2026-12-01T00:30:00Z"))).toBe("2026-12");
    expect(utcMonthKey(new Date("2026-11-30T23:59:00Z"))).toBe("2026-11");
  });

  it("steps back across a year", () => {
    expect(previousMonthKey("2027-01")).toBe("2026-12");
    expect(previousMonthKey("2026-10")).toBe("2026-09");
  });

  it("labels months", () => {
    expect(monthLabel("2026-11")).toBe("November 2026");
    expect(monthName("2026-01")).toBe("January");
    expect(monthLabel("bad")).toBe("bad");
  });

  it("picks this month and last month", () => {
    const months = [
      { month: "2026-12", activeUsers: 4, computedAt: "2026-12-09T02:00:00Z" },
      { month: "2026-11", activeUsers: 9, computedAt: "2026-12-01T02:00:00Z" },
    ];
    const s = summarizeMau(months, new Date("2026-12-09T10:00:00Z"));
    expect(s.thisMonth?.activeUsers).toBe(4);
    expect(s.lastMonth?.activeUsers).toBe(9);
    expect(summarizeMau(months, new Date("2027-01-02T00:00:00Z"))).toEqual({
      thisMonth: undefined,
      lastMonth: months[0],
    });
  });
});
