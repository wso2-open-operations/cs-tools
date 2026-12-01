import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { isoDaysAgo } from "./period";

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
