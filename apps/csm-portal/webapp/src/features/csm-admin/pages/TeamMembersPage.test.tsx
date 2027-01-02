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

import { render, screen } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router";
import { beforeEach, describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";

vi.mock("@config/apiConfig", () => ({ apiConfig: { backendUrl: "https://example.test" } }));

const access = { isAdmin: false };
vi.mock("@context/current-user/usePortalAccess", () => ({ usePortalAccess: () => access }));
vi.mock("@context/current-user/CurrentUserContext", () => ({ useCurrentUser: () => ({ user: undefined }) }));
const registry: Record<string, string> = { "vega-team": "vega_team" };
const hookCalls: Array<{ segment?: string; hint?: string }> = [];
let lookupStatus: "resolved" | "loading" | "error" | "notFound" | "ambiguous" = "resolved";
vi.mock("@features/csm-admin/hooks/useTeamKeyFromSegment", () => ({
  useTeamKeyFromSegment: (segment: string | undefined, hint?: string) => {
    hookCalls.push({ segment, hint });
    return {
      teamKey: lookupStatus === "resolved" && segment ? (hint ?? registry[segment] ?? segment) : undefined,
      status: lookupStatus,
      refetch: () => {},
    };
  },
}));
vi.mock("@features/csm-admin/hooks/useTeamEntityId", () => ({
  useTeamEntityId: () => ({ teamEntityId: undefined, isLoading: false }),
}));
vi.mock("@features/csm-admin/api/useTeamMembers", () => ({ useGetTeamMembers: () => ({ data: undefined }) }));
vi.mock("@features/csm-admin/components/DirectoryMemberPage", () => ({
  default: ({ children }: { children?: React.ReactNode }) => (
    <div>
      <span>member list</span>
      {children}
    </div>
  ),
}));
vi.mock("@features/csm-admin/components/TeamMembersManageCard", () => ({
  default: (p: { teamKey: string; isAdmin: boolean }) => <div>manage {p.teamKey}</div>,
}));

import TeamMembersPage from "@features/csm-admin/pages/TeamMembersPage";

function LocationProbe() {
  const location = useLocation();
  return <div data-testid="location">{`${location.pathname}${location.search}${location.hash}`}</div>;
}

function renderPage(path = "/admin/teams/vega") {
  render(
    <MemoryRouter initialEntries={[path]}>
      <Routes>
        <Route path="/admin/teams/:id" element={<TeamMembersPage />} />
      </Routes>
      <LocationProbe />
    </MemoryRouter>,
  );
}

beforeEach(() => {
  access.isAdmin = false;
  lookupStatus = "resolved";
  hookCalls.length = 0;
});

describe("TeamMembersPage Manage members", () => {
  it("is not rendered for a non-admin, who still sees the member list", () => {
    renderPage();
    expect(screen.getByText("member list")).toBeInTheDocument();
    expect(screen.queryByText(/^manage /)).not.toBeInTheDocument();
  });

  it("is rendered for an admin with the team's registry key from the route", () => {
    access.isAdmin = true;
    renderPage();
    expect(screen.getByText("manage vega")).toBeInTheDocument();
    expect(screen.getByText("member list")).toBeInTheDocument();
  });

  it("resolves a kebab-case segment to the team's real registry key", () => {
    access.isAdmin = true;
    renderPage("/admin/teams/vega-team");
    expect(screen.getByText("manage vega_team")).toBeInTheDocument();
    expect(screen.getByTestId("location")).toHaveTextContent("/admin/teams/vega-team");
  });
});

describe("TeamMembersPage snake-case redirect", () => {
  it("redirects a snake-case team key to its kebab-case URL, keeping the query and hash", () => {
    renderPage("/admin/teams/americas_cre_team?tab=members#top");
    expect(screen.getByTestId("location")).toHaveTextContent("/admin/teams/americas-cre-team?tab=members#top");
    expect(screen.getByText("member list")).toBeInTheDocument();
  });

  it("leaves a team UUID alone", () => {
    const uuid = "0f6b1c52-3a4e-4c1d-9a55-2d7f0e8b9c10";
    renderPage(`/admin/teams/${uuid}`);
    expect(screen.getByTestId("location")).toHaveTextContent(`/admin/teams/${uuid}`);
  });

  it("hands the original snake-case key to the kebab-case page, so nothing is guessed", () => {
    access.isAdmin = true;
    renderPage("/admin/teams/americas_cre_team");
    expect(screen.getByText("manage americas_cre_team")).toBeInTheDocument();
    expect(hookCalls.at(-1)).toEqual({ segment: "americas-cre-team", hint: "americas_cre_team" });
  });
});

describe("TeamMembersPage when the team cannot be identified", () => {
  it("offers a retry when the registry lookup failed, and shows no member list", () => {
    lookupStatus = "error";
    renderPage("/admin/teams/vega-team");
    expect(screen.getByText("Could not load this team")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Retry" })).toBeInTheDocument();
    expect(screen.queryByText("member list")).not.toBeInTheDocument();
  });

  it("says so when no team matches, without a member list", () => {
    lookupStatus = "notFound";
    renderPage("/admin/teams/zeta-team");
    expect(screen.getByText("Team not found")).toBeInTheDocument();
    expect(screen.queryByText("member list")).not.toBeInTheDocument();
  });
});
