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

import { fireEvent, render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";

import type { DashboardDrilldownRequest, DashboardDrilldownResponse } from "@features/plg/api/types";

const state = vi.hoisted(() => ({
  seen: [] as unknown[],
  result: { data: undefined, error: null, isFetching: false } as {
    data?: DashboardDrilldownResponse;
    error: unknown;
    isFetching: boolean;
  },
  navigated: [] as string[],
}));

vi.mock("@features/plg/api/hooks", () => ({
  useDashboardDrilldown: (req: DashboardDrilldownRequest) => {
    state.seen.push(req);
    return state.result;
  },
}));
vi.mock("react-router", () => ({ useNavigate: () => (to: string) => state.navigated.push(to) }));
// Identity is revealed per organisation by the same components as the registrations list.
vi.mock("@features/plg/components/CompanyIdentity", () => ({
  CompanyName: ({ companyId }: { companyId: string | null }) => <span>{companyId}</span>,
  MaskedEmail: () => <span>masked</span>,
  RevealButton: () => <button aria-label="reveal" />,
}));

import { DrilldownTable } from "./DrilldownTable";

const row = {
  orgPlatformId: "op-1",
  organizationId: "org-1",
  moesifCompanyId: "co-1",
  product: { id: "p", code: "WSO2_CLOUD", name: "Choreo Cloud" },
  registeredOn: "2026-12-08T10:00:00Z",
  lifecycleStage: "PLG_CS_ELIGIBLE" as const,
  stageName: "PLG CS Eligible",
  region: "us",
  utmSource: null,
  emailClassification: "CORPORATE",
  eligibilityOutcome: "ELIGIBLE",
};

const query = { dimension: "region" as const, label: "us" };
const result = (registrations: typeof row[], total = registrations.length) => ({
  data: { registrations, total, limit: 25, offset: 0 },
  error: null,
  isFetching: false,
});

describe("DrilldownTable", () => {
  beforeEach(() => {
    vi.useFakeTimers();
    vi.setSystemTime(Date.UTC(2026, 11, 14, 12, 0));
    state.seen.length = 0;
    state.navigated.length = 0;
    state.result = { data: undefined, error: null, isFetching: false };
  });

  it("asks for the segment over the period the overview showed, first page", () => {
    render(<DrilldownTable query={query} days={7} />);
    expect(state.seen[0]).toEqual({ ...query, from: "2026-12-08", pagination: { limit: 25, offset: 0 } });
  });

  it("shows the total, so it can be read against the chart", () => {
    state.result = result([row], 7);
    render(<DrilldownTable query={query} days={7} />);
    expect(screen.getByText("7 registrations")).toBeInTheDocument();
  });

  it("shows a registration with identity masked and what the validation decided", () => {
    state.result = result([row]);
    render(<DrilldownTable query={query} days={7} />);
    expect(screen.getByText("masked")).toBeInTheDocument();
    expect(screen.getByText("Choreo Cloud")).toBeInTheDocument();
    expect(screen.getByText("Corporate")).toBeInTheDocument();
    expect(screen.getByText("Eligible")).toBeInTheDocument();
    // No UTM source reads as a dash, not an empty cell.
    expect(screen.getByText("—")).toBeInTheDocument();
  });

  it("opens the organisation on the platform of the row", () => {
    state.result = result([row]);
    render(<DrilldownTable query={query} days={7} />);
    fireEvent.click(screen.getByText("co-1"));
    expect(state.navigated).toEqual(["/plg/organizations/co-1/WSO2_CLOUD"]);
  });

  it("says so when nothing is behind the segment", () => {
    state.result = result([]);
    render(<DrilldownTable query={query} days={7} />);
    expect(screen.getByText("No registrations behind this segment")).toBeInTheDocument();
  });

  it("shows a failure", () => {
    state.result = { data: undefined, error: new Error("nope"), isFetching: false };
    render(<DrilldownTable query={query} days={7} />);
    expect(screen.getByText("nope")).toBeInTheDocument();
  });
});
