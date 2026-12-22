import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { RANGE_OPTIONS, isoDaysAgo } from "./period";

describe("RANGE_OPTIONS", () => {
  // The shared vocabulary of every analytics surface, so a period dropped here
  // disappears from the dashboard, outreach and funnel at once.
  it("offers one day through thirty, shortest first", () => {
    expect(RANGE_OPTIONS.map((o) => o.days)).toEqual([1, 7, 14, 30]);
  });
});

describe("isoDaysAgo", () => {
  beforeEach(() => {
    vi.useFakeTimers();
    // 23:30 UTC on 29 Nov: late enough that a local-time implementation west of
    // UTC would already be on the next day.
    vi.setSystemTime(Date.UTC(2026, 10, 29, 23, 30));
  });
  afterEach(() => vi.useRealTimers());

  // The window is counted in UTC days, matching the backend, not the viewer's local days.
  it("starts a 7 day window six days before today (UTC)", () => {
    expect(isoDaysAgo(7)).toBe("2026-11-23");
  });

  it("is today (UTC) for a 1 day window", () => {
    expect(isoDaysAgo(1)).toBe("2026-11-29");
  });
});
