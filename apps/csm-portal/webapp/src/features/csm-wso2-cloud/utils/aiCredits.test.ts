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
  creditsToUsd,
  endOfMonth,
  isTicketUrl,
  maxRaise,
  percentUsed,
  raiseProblem,
  raiseReason,
  usageBand,
} from "@features/csm-wso2-cloud/utils/aiCredits";

const today = new Date(Date.UTC(2026, 11, 3, 12)); // 3 Dec 2026, midday UTC

describe("AI credit helpers", () => {
  it("prices credits at USD 0.001", () => {
    expect(creditsToUsd(1284600)).toBe("$1,284.60");
    expect(creditsToUsd(0)).toBe("$0.00");
  });

  it("bands usage: below 80 %, from 80 %, used up", () => {
    expect(percentUsed(17850, 20000)).toBe(89);
    expect(percentUsed(5, 0)).toBe(0);
    // Exact whole percentages are not lost to floating point.
    expect(percentUsed(11600, 20000)).toBe(58);
    expect(percentUsed(16000, 20000)).toBe(80);
    expect(usageBand(12600, 50000, false)).toBe("ok");
    expect(usageBand(16000, 20000, false)).toBe("high");
    expect(usageBand(20000, 20000, false)).toBe("usedUp");
    expect(usageBand(100, 20000, true)).toBe("usedUp");
  });

  it("caps a raise at ten times the plan's allowance", () => {
    expect(maxRaise("free", 40000)).toBe(200000);
    expect(maxRaise("Enterprise", 100000)).toBe(5000000);
    // A plan not known here: ten times the current allowance.
    expect(maxRaise("startup", 30000)).toBe(300000);
    expect(maxRaise(undefined, 0)).toBe(10);
    // Never more than the backend takes.
    expect(maxRaise("startup", 50_000_000)).toBe(100_000_000);
  });

  it("ends a raise on the last day of the month by default", () => {
    expect(endOfMonth(today)).toBe("2026-12-31");
    expect(endOfMonth(new Date(Date.UTC(2028, 1, 10, 12)))).toBe("2028-02-29");
  });

  it("checks a ticket link", () => {
    expect(isTicketUrl("https://support.example.com/T-1")).toBe(true);
    expect(isTicketUrl("http://support.example.com/T-1")).toBe(false);
    expect(isTicketUrl("T-1")).toBe(false);
    expect(isTicketUrl("https://...")).toBe(false);
    expect(isTicketUrl("https://x")).toBe(false);
    expect(isTicketUrl("https://-a.example.com/T-1")).toBe(false);
  });

  it("puts the ticket link first in the reason", () => {
    expect(raiseReason(" https://x.example/T-1 ", " PoC ")).toBe("https://x.example/T-1\nPoC");
  });

  describe("raiseProblem", () => {
    const ok = { limit: "40000", expiresOn: "2026-12-31", ticketUrl: "https://x.example/T-1", reason: "PoC" };
    it("accepts a complete raise, today included", () => {
      expect(raiseProblem(ok, 200000, today)).toBeUndefined();
      expect(raiseProblem({ ...ok, expiresOn: "2026-12-03" }, 200000, today)).toBeUndefined();
    });
    it("does not call the backend's ceiling ten times the plan's", () => {
      const problem = raiseProblem({ ...ok, limit: "100000001" }, 100_000_000, today);
      expect(problem).toBe("The new allowance can be at most 100,000,000 credits.");
    });
    it.each([
      [{ limit: "40k" }, "whole number"],
      [{ limit: "0" }, "whole number"],
      [{ limit: "200001" }, "at most 200,000"],
      [{ expiresOn: "2026-12-02" }, "today or later"],
      [{ expiresOn: "2027-12-04" }, "at most a year"],
      [{ ticketUrl: "" }, "ticket link"],
      [{ reason: " " }, "why the customer needs more"],
    ])("%o", (change, problem) => {
      expect(raiseProblem({ ...ok, ...change }, 200000, today)).toMatch(new RegExp(problem, "i"));
    });
  });
});
