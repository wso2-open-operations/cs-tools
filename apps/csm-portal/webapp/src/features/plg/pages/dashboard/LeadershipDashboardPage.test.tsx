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
