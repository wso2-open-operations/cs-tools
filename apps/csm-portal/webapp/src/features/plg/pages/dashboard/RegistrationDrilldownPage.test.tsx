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

import { fireEvent, render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";

const state = vi.hoisted(() => ({ search: "", canUsePlg: true, navigated: [] as string[], redirected: "" }));

vi.mock("react-router", () => ({
  useSearchParams: () => [new URLSearchParams(state.search)],
  useNavigate: () => (to: string) => state.navigated.push(to),
  Navigate: ({ to }: { to: string }) => {
    state.redirected = to;
    return null;
  },
}));
vi.mock("@context/current-user/usePortalAccess", () => ({ usePortalAccess: () => ({ canUsePlg: state.canUsePlg }) }));
vi.mock("@features/plg/components/DrilldownTable", () => ({
  DrilldownTable: ({ query, from }: { query: unknown; from: string }) => (
    <div>table:{JSON.stringify(query)}:{from}</div>
  ),
}));

import RegistrationDrilldownPage from "./RegistrationDrilldownPage";

describe("RegistrationDrilldownPage", () => {
  beforeEach(() => {
    state.search = "dimension=region&label=us&title=Region%3A+us&days=30&from=2026-11-01";
    state.canUsePlg = true;
    state.navigated.length = 0;
    state.redirected = "";
  });

  it("shows the segment from the address, over its period", () => {
    render(<RegistrationDrilldownPage />);
    expect(screen.getByText("Region: us")).toBeInTheDocument();
    expect(screen.getByText(/Last 30 days/)).toBeInTheDocument();
    expect(screen.getByText('table:{"dimension":"region","label":"us"}:2026-11-01')).toBeInTheDocument();
  });

  it("goes back to the overview on the period it was left on", () => {
    render(<RegistrationDrilldownPage />);
    fireEvent.click(screen.getByRole("button", { name: "Back" }));
    expect(state.navigated).toEqual(["/plg/overview?days=30"]);
  });

  it("says so for a link that names no chart segment", () => {
    state.search = "dimension=nope&label=x";
    render(<RegistrationDrilldownPage />);
    expect(screen.getByText(/does not name a chart segment/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Back" }));
    expect(state.navigated).toEqual(["/plg/overview"]);
  });

  it("sends a role that may only read the overview back to it", () => {
    state.canUsePlg = false;
    render(<RegistrationDrilldownPage />);
    expect(state.redirected).toBe("/plg/overview");
  });
});
