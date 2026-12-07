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

import { render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { JSX } from "react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router";
import "@testing-library/jest-dom/vitest";
import { resetFeatureStatesForTests } from "@config/featureFlags";

// `SectionTabs.tsx` imports `@hooks/useSectionTabs`, which now also exports
// `useRouteTabs` (reads `usePortalAccess`) -- pulling in the real
// `@api/backend/client`/`@config/apiConfig` transitively at module load, even
// though this file only exercises the unrelated `LegacyQueryTabRedirect`.
// Same boilerplate this repo's own convention already uses wherever a test
// transitively imports those two modules.
vi.mock("@api/backend/client", () => ({
  useBackendApi: () => ({ get: vi.fn(), post: vi.fn() }),
}));
vi.mock("@config/apiConfig", () => ({
  apiConfig: { backendUrl: "https://example.test" },
}));

// `LegacyQueryTabRedirect` resolves the caller's own access (Operations has
// `requires`-gated child tabs), so the signed-in roles are supplied here,
// through the real `getPortalAccess` resolution, and switched per test.
const mockUser = vi.hoisted(() => ({ roles: ["cs_engineer"] as string[] }));
vi.mock("@context/current-user/usePortalAccess", async () => {
  const { getPortalAccess } = await import("@context/current-user/portalAccess");
  return {
    usePortalAccess: () => getPortalAccess(mockUser.roles),
    useSafeCurrentUserId: () => undefined,
  };
});

import { LegacyQueryTabRedirect } from "@components/section-tabs/SectionTabs";

function setOverrides(value: unknown): void {
  window.config = {
    ...window.config,
    CSM_PORTAL_FEATURE_OVERRIDES: value,
  } as Window["config"];
  resetFeatureStatesForTests();
}

beforeEach(() => {
  setOverrides(undefined);
  mockUser.roles = ["cs_engineer"];
});
afterEach(() => setOverrides(undefined));

function LocationProbe(): JSX.Element {
  const location = useLocation();
  return (
    <div data-testid="location-probe">
      {location.pathname}
      {location.search}
      {location.hash}
    </div>
  );
}

function renderAt(initialEntry: string) {
  return render(
    <MemoryRouter initialEntries={[initialEntry]}>
      <Routes>
        <Route
          path="/operations"
          element={
            <LegacyQueryTabRedirect sectionId="operations" basePath="/operations" />
          }
        />
        <Route path="/operations/:tab" element={<div>tab page</div>} />
      </Routes>
      <LocationProbe />
    </MemoryRouter>,
  );
}

describe("LegacyQueryTabRedirect", () => {
  it("sends a bare section URL (no ?tab=) to the first enabled tab's path segment", () => {
    renderAt("/operations");
    expect(screen.getByTestId("location-probe")).toHaveTextContent(
      "/operations/service-requests",
    );
  });

  it("translates an old ?tab= link to the new path-segment form", () => {
    renderAt("/operations?tab=incidents");
    expect(screen.getByTestId("location-probe")).toHaveTextContent(
      "/operations/incidents",
    );
  });

  it("falls back to the first enabled tab for an unrecognised legacy ?tab= value", () => {
    renderAt("/operations?tab=not_a_real_tab");
    expect(screen.getByTestId("location-probe")).toHaveTextContent(
      "/operations/service-requests",
    );
  });

  it("falls back to the first enabled tab for a legacy ?tab= value naming a restricted tab", () => {
    setOverrides({ "operations.incidents": "hidden" });
    renderAt("/operations?tab=incidents");
    expect(screen.getByTestId("location-probe")).toHaveTextContent(
      "/operations/service-requests",
    );
  });

  it("preserves other existing search params and the hash on the redirect", () => {
    renderAt("/operations?tab=incidents&severity=s1#top");
    const probe = screen.getByTestId("location-probe").textContent ?? "";
    expect(probe).toContain("/operations/incidents");
    expect(probe).toContain("severity=s1");
    expect(probe).not.toContain("tab=incidents");
    expect(probe).toContain("#top");
  });

  it("falls back to the dashboard but keeps other search params and the hash when every tab is restricted", () => {
    setOverrides({ operations: "hidden" });
    renderAt("/operations?tab=incidents&severity=s1#top");
    const probe = screen.getByTestId("location-probe").textContent ?? "";
    expect(probe).toContain("/dashboard");
    expect(probe).toContain("severity=s1");
    expect(probe).not.toContain("tab=incidents");
    expect(probe).toContain("#top");
  });

  // The redirect must honour the caller's own `requires`-gated tabs, not just
  // the deployment's flags: a product_team-only caller holds the Operations
  // section (canViewIncidents) but none of the canUseOperations tabs, so both
  // the bare path and a legacy link to such a tab must land on Incidents --
  // the only tab the route guard would let them stay on.
  describe("for a product_team-only caller", () => {
    beforeEach(() => {
      mockUser.roles = ["product_team"];
    });

    it("sends the bare section URL to Incidents, not to the first tab in nav order", () => {
      renderAt("/operations");
      expect(screen.getByTestId("location-probe")).toHaveTextContent(
        "/operations/incidents",
      );
    });

    it("redirects a legacy ?tab= link naming a tab their roles do not unlock to Incidents", () => {
      renderAt("/operations?tab=service_requests");
      expect(screen.getByTestId("location-probe")).toHaveTextContent(
        "/operations/incidents",
      );
    });

    it("still lands a cs_engineer on the first tab in nav order", () => {
      mockUser.roles = ["cs_engineer"];
      renderAt("/operations");
      expect(screen.getByTestId("location-probe")).toHaveTextContent(
        "/operations/service-requests",
      );
    });
  });
});
