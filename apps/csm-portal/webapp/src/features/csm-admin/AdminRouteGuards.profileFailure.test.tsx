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
import { MemoryRouter, Route, Routes } from "react-router";
import type { JSX } from "react";
import { ApiError } from "@utils/ApiError";

const profile = vi.hoisted(() => ({
  value: {} as Record<string, unknown>,
  refetch: vi.fn(),
}));

vi.mock("@config/apiConfig", () => ({ apiConfig: { backendUrl: "https://example.test" } }));
vi.mock("@context/current-user/CurrentUserContext", () => ({
  useCurrentUser: () => ({ ...profile.value, refetch: profile.refetch }),
}));

import CsmAuditLogRouteGuard from "@features/csm-admin/audit-log/CsmAuditLogRouteGuard";
import CsmBannersRouteGuard from "@features/csm-admin/banners/CsmBannersRouteGuard";
import CsmInternalAccountsRouteGuard from "@features/csm-admin/internal-accounts/CsmInternalAccountsRouteGuard";
import CsmSlaEngineRouteGuard from "@features/csm-admin/sla-engine/CsmSlaEngineRouteGuard";
import DashboardBuilderRouteGuard from "@features/csm-admin/dashboards/pages/DashboardBuilderRouteGuard";

const GUARDS: Array<[string, () => JSX.Element]> = [
  ["audit log", CsmAuditLogRouteGuard],
  ["banners", CsmBannersRouteGuard],
  ["internal accounts", CsmInternalAccountsRouteGuard],
  ["SLA engine", CsmSlaEngineRouteGuard],
  ["dashboard builder", DashboardBuilderRouteGuard],
];

function renderGuard(Guard: () => JSX.Element): void {
  render(
    <MemoryRouter initialEntries={["/admin/x"]}>
      <Routes>
        <Route path="/admin/x" element={<Guard />}>
          <Route index element={<div>Guarded content</div>} />
        </Route>
      </Routes>
    </MemoryRouter>,
  );
}

describe.each(GUARDS)("%s route guard when the profile fails to load", (_name, Guard) => {
  beforeEach(() => {
    profile.refetch.mockClear();
  });

  it("shows a retryable load error, not a 403, for a server error", () => {
    profile.value = {
      user: undefined,
      isLoading: false,
      isError: true,
      error: new ApiError(500, "Internal Server Error", "boom"),
    };
    renderGuard(Guard);
    expect(screen.getByText(/couldn't check your access/i)).toBeInTheDocument();
    expect(screen.queryByText("Guarded content")).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(profile.refetch).toHaveBeenCalledTimes(1);
  });

  it("still denies access on a confirmed 403", () => {
    profile.value = {
      user: undefined,
      isLoading: false,
      isError: true,
      error: new ApiError(403, "Forbidden", "no"),
    };
    renderGuard(Guard);
    expect(screen.queryByText(/couldn't check your access/i)).not.toBeInTheDocument();
    expect(screen.queryByText("Guarded content")).not.toBeInTheDocument();
  });

  it("renders the route for an admin", () => {
    profile.value = {
      user: { roles: ["admin"] },
      isLoading: false,
      isError: false,
      error: null,
    };
    renderGuard(Guard);
    expect(screen.getByText("Guarded content")).toBeInTheDocument();
  });
});
