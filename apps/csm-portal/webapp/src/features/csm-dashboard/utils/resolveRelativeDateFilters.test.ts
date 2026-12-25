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

import { describe, expect, it, vi } from "vitest";
import { resolveRelativeDateFilters } from "./resolveRelativeDateFilters";

// A fixed reference instant so every assertion is deterministic regardless of
// the machine/timezone running the test — 2026-08-15 14:30 in whatever
// timezone the test runner's `Date` constructor treats as local. Every
// assertion below re-derives its expectation from this same `now`'s own
// getters, so it holds under any local timezone (CI included).
const NOW = new Date(2026, 7, 15, 14, 30, 0, 0); // Aug 15, 2026, 14:30 local

function localMidnightIso(year: number, month: number, date: number): string {
  return new Date(year, month, date, 0, 0, 0, 0).toISOString();
}

/** One nanosecond-can't-be-represented-in-JS-so-one-millisecond before the
 * next day's local midnight — the `lte` "inclusive of the whole day" bound. */
function localEndOfDayIso(year: number, month: number, date: number): string {
  return new Date(new Date(year, month, date + 1, 0, 0, 0, 0).getTime() - 1).toISOString();
}

describe("resolveRelativeDateFilters", () => {
  it("resolves a createdOn gte/lte 'today' range in a widget's filters", () => {
    const filters = {
      filters: [
        { field: "type", op: "in", values: ["case"] },
        { field: "createdOn", op: "gte", values: ["__today__"] },
      ],
    };

    const resolved = resolveRelativeDateFilters(filters, NOW);

    expect(resolved).toEqual({
      filters: [
        { field: "type", op: "in", values: ["case"] },
        { field: "createdOn", op: "gte", values: [localMidnightIso(2026, 7, 15)] },
      ],
    });
  });

  it("resolves a stateEnteredOn 'today' window to the viewer's local day, leaving stateEntered alone", () => {
    const filters = {
      filters: [
        { field: "stateEntered", op: "in", values: ["waiting_on_wso2"] },
        { field: "stateEnteredOn", op: "gte", values: ["__today__"] },
        { field: "stateEnteredOn", op: "lte", values: ["__today__"] },
      ],
    };

    expect(resolveRelativeDateFilters(filters, NOW)).toEqual({
      filters: [
        { field: "stateEntered", op: "in", values: ["waiting_on_wso2"] },
        { field: "stateEnteredOn", op: "gte", values: [localMidnightIso(2026, 7, 15)] },
        { field: "stateEnteredOn", op: "lte", values: [localEndOfDayIso(2026, 7, 15)] },
      ],
    });
  });

  it("resolves placeholders in a mixed array, leaving non-predicate entries untouched", () => {
    const filters = {
      filters: [
        { preset: "activeCaseStates" },
        { field: "createdOn", op: "gte", values: ["__today__"] },
      ],
    };

    expect(resolveRelativeDateFilters(filters, NOW)).toEqual({
      filters: [
        { preset: "activeCaseStates" },
        { field: "createdOn", op: "gte", values: [localMidnightIso(2026, 7, 15)] },
      ],
    });
  });

  it("leaves a literal (non-placeholder) filter value untouched", () => {
    const filters = {
      filters: [
        { field: "projectType", op: "in", values: ["cb4a87bd-0000-0000-0000-000000000000"] },
        { field: "createdOn", op: "gte", values: ["2026-01-01"] },
      ],
    };

    expect(resolveRelativeDateFilters(filters, NOW)).toBe(filters);
  });

  it("returns non-case-filter-shaped filters (other resourceTypes) unchanged", () => {
    const filters = { states: ["open"] };
    expect(resolveRelativeDateFilters(filters, NOW)).toBe(filters);
  });

  it("passes through an empty filters array unchanged", () => {
    const filters = { filters: [] };
    expect(resolveRelativeDateFilters(filters, NOW)).toBe(filters);
  });

  it("only resolves the placeholder entry, leaving sibling entries and other values in the same array alone", () => {
    const filters = {
      filters: [
        { field: "state", op: "in", values: ["open"] },
        { field: "resolvedOn", op: "lte", values: ["__daysAgo:30__"] },
        { field: "resolvedOn", op: "gte", values: ["2026-01-01"] },
      ],
    };

    const resolved = resolveRelativeDateFilters(filters, NOW);

    expect(resolved).toEqual({
      filters: [
        { field: "state", op: "in", values: ["open"] },
        { field: "resolvedOn", op: "lte", values: [localEndOfDayIso(2026, 6, 16)] },
        { field: "resolvedOn", op: "gte", values: ["2026-01-01"] },
      ],
    });
  });

  it("defaults to real wall-clock time when no reference instant is passed", () => {
    // The function reads `new Date()` itself and the expectation below reads
    // it again; without a frozen clock the two reads can land on either side
    // of local midnight and belong to different calendar days.
    vi.useFakeTimers();
    vi.setSystemTime(NOW);
    try {
      const filters = {
        filters: [{ field: "createdOn", op: "gte", values: ["__today__"] }],
      };

      const resolved = resolveRelativeDateFilters(filters) as {
        filters: { values: string[] }[];
      };

      expect(resolved.filters[0].values[0]).toBe(localMidnightIso(2026, 7, 15));
    } finally {
      vi.useRealTimers();
    }
  });

  describe("a time card's flat startDate / endDate", () => {
    it("resolves both to plain local dates (whole days, no time)", () => {
      const filters = { states: ["pending"], startDate: "__daysAgo:30__", endDate: "__today__" };
      expect(resolveRelativeDateFilters(filters, NOW)).toEqual({
        states: ["pending"],
        startDate: "2026-07-16",
        endDate: "2026-08-15",
      });
    });

    it("resolves month and quarter bounds", () => {
      expect(
        resolveRelativeDateFilters({ startDate: "__startOfMonth:-1__", endDate: "__endOfMonth:-1__" }, NOW),
      ).toEqual({ startDate: "2026-07-01", endDate: "2026-07-31" });
      expect(
        resolveRelativeDateFilters({ startDate: "__startOfQuarter:0__", endDate: "__endOfQuarter:0__" }, NOW),
      ).toEqual({ startDate: "2026-07-01", endDate: "2026-09-30" });
    });

    it("leaves a literal date, a malformed placeholder and other keys alone", () => {
      const filters = { startDate: "2026-01-01", endDate: "__daysAgo:abc__", userIds: ["__current_user__"] };
      expect(resolveRelativeDateFilters(filters, NOW)).toBe(filters);
    });

    it("resolves a project's endDateFrom / endDateTo the same way", () => {
      expect(
        resolveRelativeDateFilters({ onboardingStatus: ["In-Progress"], endDateFrom: "__startOfQuarter:0__", endDateTo: "__endOfQuarter:0__" }, NOW),
      ).toEqual({ onboardingStatus: ["In-Progress"], endDateFrom: "2026-07-01", endDateTo: "2026-09-30" });
    });

    it("resolves every onboarding date bound of a project search to a plain local date", () => {
      const filters = {
        onboardingStatus: ["In-Progress"],
        onboardingStartDateFrom: "__startOfQuarter:0__",
        onboardingStartDateTo: "__today__",
        goLivePlanDateFrom: "__today__",
        goLivePlanDateTo: "__endOfQuarter:0__",
        goLiveDateFrom: "__daysAgo:30__",
        goLiveDateTo: "__today__",
        onboardingExpiryDateFrom: "__today__",
        onboardingExpiryDateTo: "__endOfMonth:0__",
        productionReadinessCompletionDateFrom: "__startOfMonth:0__",
        productionReadinessCompletionDateTo: "__today__",
      };
      expect(resolveRelativeDateFilters(filters, NOW)).toEqual({
        onboardingStatus: ["In-Progress"],
        onboardingStartDateFrom: "2026-07-01",
        onboardingStartDateTo: "2026-08-15",
        goLivePlanDateFrom: "2026-08-15",
        goLivePlanDateTo: "2026-09-30",
        goLiveDateFrom: "2026-07-16",
        goLiveDateTo: "2026-08-15",
        onboardingExpiryDateFrom: "2026-08-15",
        onboardingExpiryDateTo: "2026-08-31",
        productionReadinessCompletionDateFrom: "2026-08-01",
        productionReadinessCompletionDateTo: "2026-08-15",
      });
    });

    it("leaves literal onboarding date bounds untouched", () => {
      const filters = { goLiveDateFrom: "2026-01-01", closureStates: ["Open"] };
      expect(resolveRelativeDateFilters(filters, NOW)).toBe(filters);
    });

    it("resolves a PLG widget's registeredFrom / registeredTo against the UTC date", () => {
      // 23:30 UTC on Aug 31 is already Sep 1 for a viewer east of UTC (05:00
      // in Colombo); the bounds are UTC days, as the trend's window is, so
      // "this month" and "today" are still August's, in any local timezone.
      expect(
        resolveRelativeDateFilters(
          { productCodes: ["IAM"], registeredFrom: "__startOfMonth:0__", registeredTo: "__today__" },
          new Date(Date.UTC(2026, 7, 31, 23, 30)),
        ),
      ).toEqual({ productCodes: ["IAM"], registeredFrom: "2026-08-01", registeredTo: "2026-08-31" });
    });

    it("resolves a project's licence download and usage day bounds against the UTC date", () => {
      // The usage rows and the licence download time are kept by UTC day, so
      // "today" is Aug 31 here even for a viewer already in Sep 1 locally.
      expect(
        resolveRelativeDateFilters(
          {
            usagePublished: true,
            usagePublishedFrom: "__daysAgo:30__",
            usagePublishedTo: "__today__",
            licenseDownloadedFrom: "__startOfMonth:0__",
            licenseDownloadedTo: "__today__",
          },
          new Date(Date.UTC(2026, 7, 31, 23, 30)),
        ),
      ).toEqual({
        usagePublished: true,
        usagePublishedFrom: "2026-08-01",
        usagePublishedTo: "2026-08-31",
        licenseDownloadedFrom: "2026-08-01",
        licenseDownloadedTo: "2026-08-31",
      });
    });

    it("does not touch a case_feedback widget's own dateFrom / dateTo", () => {
      const filters = { dateFrom: "__daysAgo:7__", dateTo: "__today__" };
      expect(resolveRelativeDateFilters(filters, NOW)).toBe(filters);
    });
  });
});

