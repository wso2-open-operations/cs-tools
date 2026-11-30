import { render } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { DEFAULT_RANGE_DAYS } from "@features/plg/components/period";

import LeadershipDashboardPage from "./LeadershipDashboardPage";

const seen = vi.hoisted(() => ({ from: [] as string[] }));

vi.mock("@features/plg/api/hooks", () => ({
  useDashboard: (from: string) => {
    seen.from.push(from);
    return { data: undefined, error: null };
  },
}));
vi.mock("@features/plg/components/DashboardCharts", () => ({ DashboardCharts: () => <div>charts</div> }));
vi.mock("@features/plg/components/PeriodSelect", () => ({ PeriodSelect: () => <div>period</div> }));

describe("LeadershipDashboardPage", () => {
  beforeEach(() => {
    vi.useFakeTimers();
    vi.setSystemTime(Date.UTC(2026, 10, 29, 12, 0));
    seen.from.length = 0;
  });
  afterEach(() => vi.useRealTimers());

  it("opens on the last 7 days", () => {
    expect(DEFAULT_RANGE_DAYS).toBe(7);
    render(<LeadershipDashboardPage />);
    // Today plus the six UTC days before it.
    expect(seen.from[0]).toBe("2026-11-23");
  });
});
