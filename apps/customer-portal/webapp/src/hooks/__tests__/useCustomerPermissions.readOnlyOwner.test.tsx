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

import { renderHook } from "@testing-library/react";
import type { ReactNode } from "react";
import { MemoryRouter, Outlet, Route, Routes } from "react-router";
import { beforeEach, describe, expect, it, vi } from "vitest";
import useGetUserDetails from "@features/settings/api/useGetUserDetails";
import { useCustomerPermissions } from "../useCustomerPermissions";

vi.mock("@features/settings/api/useGetUserDetails");

const CONTACT_PROJECT = "11111111-1111-1111-1111-111111111111";
const OTHER_PROJECT = "22222222-2222-2222-2222-222222222222";

function mockUser(overrides: Record<string, unknown>): void {
  vi.mocked(useGetUserDetails).mockReturnValue({
    data: {
      id: "usr-1",
      email: "owner@wso2.com",
      firstName: "Account",
      lastName: "Owner",
      timeZone: "UTC",
      roles: ["internal"],
      ...overrides,
    },
    isLoading: false,
    isError: false,
  } as ReturnType<typeof useGetUserDetails>);
}

// The hook is mounted above the :projectId route, as the header and layouts are.
function at(path: string) {
  return function Wrapper({ children }: { children: ReactNode }) {
    return (
      <MemoryRouter initialEntries={[path]}>
        <Routes>
          <Route element={<>{children}<Outlet /></>}>
            <Route path="/" element={null} />
            <Route path="/projects/:projectId/*" element={null} />
          </Route>
        </Routes>
      </MemoryRouter>
    );
  };
}

describe("useCustomerPermissions: a read-only account owner", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mockUser({ isReadOnly: true, contactProjectIds: [CONTACT_PROJECT] });
  });

  it("can write on a project they are a contact of", () => {
    const { result } = renderHook(() => useCustomerPermissions(), {
      wrapper: at(`/projects/${CONTACT_PROJECT}/support/cases`),
    });

    expect(result.current.canCreateCase).toBe(true);
    expect(result.current.canUpdateCase).toBe(true);
    expect(result.current.can("cases", "create")).toBe(true);
  });

  it("matches the project id ignoring case and dashes", () => {
    const { result } = renderHook(() => useCustomerPermissions(), {
      wrapper: at(`/projects/${CONTACT_PROJECT.replace(/-/g, "").toUpperCase()}/x`),
    });

    expect(result.current.canCreateCase).toBe(true);
  });

  it("stays read only on a project they are not a contact of", () => {
    const { result } = renderHook(() => useCustomerPermissions(), {
      wrapper: at(`/projects/${OTHER_PROJECT}/support/cases`),
    });

    expect(result.current.canCreateCase).toBe(false);
    expect(result.current.canUpdateCase).toBe(false);
    expect(result.current.canManageContacts).toBe(false);
    expect(result.current.can("cases", "read")).toBe(true);
  });

  it("stays read only on a page with no project", () => {
    const { result } = renderHook(() => useCustomerPermissions(), {
      wrapper: at("/"),
    });

    expect(result.current.canCreateCase).toBe(false);
    expect(result.current.can("cases", "read")).toBe(true);
  });

  it("never gets a write the role matrix refuses, even on a contact project", () => {
    const { result } = renderHook(() => useCustomerPermissions(), {
      wrapper: at(`/projects/${CONTACT_PROJECT}/x`),
    });

    // "internal" holds no customer_admin/admin role, so no contact management or deletes.
    expect(result.current.canManageContacts).toBe(false);
    expect(result.current.canDeleteCase).toBe(false);
  });

  it("manages contacts on a contact project only with the admin role", () => {
    mockUser({
      isReadOnly: true,
      contactProjectIds: [CONTACT_PROJECT],
      roles: ["internal", "customer_admin"],
    });
    const { result } = renderHook(() => useCustomerPermissions(), {
      wrapper: at(`/projects/${CONTACT_PROJECT}/x`),
    });

    expect(result.current.canManageContacts).toBe(true);
  });

  it("is unchanged for a user who is not read only", () => {
    mockUser({ roles: ["agent"], contactProjectIds: [] });
    const { result } = renderHook(() => useCustomerPermissions(), {
      wrapper: at(`/projects/${OTHER_PROJECT}/x`),
    });

    expect(result.current.canCreateCase).toBe(true);
  });
});
