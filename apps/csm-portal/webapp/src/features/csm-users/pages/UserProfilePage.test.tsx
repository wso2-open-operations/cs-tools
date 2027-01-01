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

import type { ReactElement } from "react";
import { fireEvent, render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";
import { MemoryRouter, Route, Routes, useLocation } from "react-router";
import { QueryClient, QueryClientProvider, type UseQueryResult } from "@tanstack/react-query";
import type { NormalizedUserDetail } from "@features/csm-users/types/csmUsers";

const useGetUserByIdMock = vi.fn();

// The backend client reads runtime config (`CSM_PORTAL_BACKEND_BASE_URL`) at
// module load, which isn't present under vitest. `QueryErrorState` imports
// `BackendApiError` from it directly, so stub the module with a real class
// (so `instanceof` still works) — same approach as
// CsmChangeRequestDetailPage.test.tsx. `useBackendApi` also needs a working
// `post`: `PermissionsCard` resolves role display names via `useSearchRoles`,
// which goes through this same client.
const backendPostMock = vi.fn();
const backendGetMock = vi.fn();
const backendPatchMock = vi.fn();
vi.mock("@api/backend/client", () => ({
  BackendApiError: class BackendApiError extends Error {
    status: number;
    constructor(status: number, message: string) {
      super(message);
      this.status = status;
    }
  },
  useBackendApi: () => ({ post: backendPostMock, get: backendGetMock, patch: backendPatchMock }),
}));
vi.mock("@features/csm-users/api/useGetUserById", () => ({
  useGetUserById: () => useGetUserByIdMock(),
}));

// PermissionsCard reads usePortalAccess for the "Make internal" icon's
// admin-only gate -- mocked directly (not via the real hook's own
// CurrentUserContext/config chain) the same way CsmProjectDetailPage.test.tsx
// mocks it for its own admin-only icons. Defaults to true so the existing
// tests above, written before this gate existed, keep seeing the icon.
let mockCanMakeUserInternal = true;
// The "Deactivate user" button's admin gate and its own-profile exclusion.
let mockCanSetUserActive = true;
let mockCurrentUserId: string | undefined = "admin-1";
vi.mock("@context/current-user/usePortalAccess", () => ({
  usePortalAccess: () => ({
    canMakeUserInternal: mockCanMakeUserInternal,
    canSetUserActive: mockCanSetUserActive,
  }),
  useSafeCurrentUserId: () => mockCurrentUserId,
}));

// Imported after the mocks above so the module picks them up.
import UserProfilePage from "@features/csm-users/pages/UserProfilePage";

const INTERNAL_USER: NormalizedUserDetail = {
  id: "user-1",
  userName: "jane.doe",
  name: "Jane Doe",
  email: "jane.doe@example.com",
  timezone: "UTC",
  userType: "internal",
  active: true,
  roles: ["internal", "agent"],
  phone: "+10000000000",
  createdOn: "2025-01-01T00:00:00Z",
  updatedOn: "2025-06-01T00:00:00Z",
  groups: [{ id: "grp-1", name: "Tier 2 support" }],
  teams: [{ id: "team-1", name: "CRE", family: "CRE" }],
};

const BLOCKED_EXTERNAL_USER: NormalizedUserDetail = {
  id: "user-2",
  userName: "john.smith",
  name: "John Smith",
  email: "john.smith@example.com",
  timezone: null,
  userType: "external",
  active: true,
  roles: ["customer"],
  createdOn: "2025-01-01T00:00:00Z",
  updatedOn: "2025-06-01T00:00:00Z",
  projectAccess: [
    {
      projectId: "proj-1",
      projectName: "Payments Platform",
      projectKey: "PAYPLAT",
      contactEmail: "john.smith@example.com",
      contactRecordPresent: false,
      grantsCaseAccess: false,
    },
    {
      projectId: "proj-2",
      projectName: "Identity Platform",
      projectKey: "IDPLAT",
      contactEmail: "john.smith@example.com",
      contactRecordPresent: true,
      contactRecordEmail: "john.smith@example.com",
      registrationState: "registered",
      notificationsEnabled: true,
      roles: ["viewer"],
      grantsCaseAccess: true,
    },
  ],
};

function mockQueryResult(
  overrides: Partial<UseQueryResult<NormalizedUserDetail | null, Error>>,
): void {
  useGetUserByIdMock.mockReturnValue({
    data: null,
    isLoading: false,
    isError: false,
    error: null,
    ...overrides,
  });
}

/** Destination probe: renders wherever a Back click actually lands, showing
 * both the resulting path and the location.state that came with it — so
 * tests assert on real router navigation, not a mocked navigate function. */
function LocationProbe() {
  const location = useLocation();
  return (
    <>
      <div data-testid="location-probe">{location.pathname + location.search}</div>
      <div data-testid="location-state-probe">{JSON.stringify(location.state ?? null)}</div>
    </>
  );
}

function pageUi(
  routeState?: { from?: string; parentState?: unknown },
  queryClient: QueryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } }),
): ReactElement {
  return (
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={[{ pathname: "/people/user-1", state: routeState ?? null }]}>
        <Routes>
          <Route path="/people/:id" element={<UserProfilePage />} />
          <Route path="/admin/users" element={<LocationProbe />} />
          <Route path="/dashboard" element={<LocationProbe />} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>
  );
}

function renderPage(
  routeState?: { from?: string; parentState?: unknown },
): ReturnType<typeof render> {
  return render(pageUi(routeState));
}

const ROLES_RESPONSE = {
  roles: [
    { id: "internal", name: "Internal" },
    { id: "agent", name: "Agent" },
    { id: "customer", name: "Customer" },
  ],
  total: 3,
  limit: 50,
  offset: 0,
};

describe("UserProfilePage", () => {
  beforeEach(() => {
    backendPostMock.mockReset();
    backendPostMock.mockResolvedValue(ROLES_RESPONSE);
    backendGetMock.mockReset();
    backendGetMock.mockResolvedValue({ roles: [{ key: "cs_engineer" }, { key: "escalator" }] });
    backendPatchMock.mockReset();
    backendPatchMock.mockResolvedValue({ id: "user-2", userType: "internal" });
    mockCanMakeUserInternal = true;
    mockCanSetUserActive = true;
    mockCurrentUserId = "admin-1";
  });

  it("renders a loading skeleton while the query is pending", () => {
    mockQueryResult({ isLoading: true });
    const { container } = renderPage();
    expect(container.querySelectorAll(".MuiSkeleton-root").length).toBeGreaterThan(0);
  });

  it("renders an error state when the query fails", () => {
    mockQueryResult({ isError: true, error: new Error("boom") });
    renderPage();
    expect(screen.getByText("boom")).toBeInTheDocument();
  });

  it("renders a not-found state when the user is null", () => {
    mockQueryResult({ data: null });
    renderPage();
    expect(screen.getByText(/User not found/i)).toBeInTheDocument();
  });

  it("renders an internal user's team inline in the Overview card, plus groups and roles", async () => {
    mockQueryResult({ data: INTERNAL_USER });
    renderPage();
    expect(screen.getByText("Jane Doe")).toBeInTheDocument();
    expect(screen.getByText("+10000000000")).toBeInTheDocument();
    expect(screen.getByText("Tier 2 support")).toBeInTheDocument();
    expect(screen.getByText("CRE (CRE)")).toBeInTheDocument();

    // Role labels resolve through the roles catalogue, same as the users
    // list, so this reads "Agent" (and "Internal", appearing twice: once as
    // the account-type chip, once as a role chip) rather than the raw keys
    // "agent"/"internal".
    expect(await screen.findByText("Agent", { selector: ".MuiChip-label" })).toBeInTheDocument();
    expect(screen.getAllByText("Internal", { selector: ".MuiChip-label" }).length).toBeGreaterThan(
      0,
    );
    expect(screen.queryByText("agent", { selector: ".MuiChip-label" })).not.toBeInTheDocument();
  });

  it("does not render a CSM Platform roles section for a non-wso2.com internal user, and keeps the plain 'Platform roles' label", async () => {
    mockQueryResult({ data: INTERNAL_USER });
    renderPage();
    expect(screen.queryByText(/CSM Platform roles/i)).not.toBeInTheDocument();
    expect(await screen.findByText(/^Platform roles \(2\)/i)).toBeInTheDocument();
    expect(screen.queryByText(/Customer Portal roles/i)).not.toBeInTheDocument();
    // "Edit roles" rides along with the CSM Platform roles section, which a
    // non-wso2.com internal user doesn't have.
    expect(screen.queryByRole("button", { name: /edit roles/i })).not.toBeInTheDocument();
  });

  it("renders a CSM Platform roles section, with resolved labels, for a wso2.com-email user", async () => {
    mockQueryResult({
      data: { ...INTERNAL_USER, email: "jane.doe@wso2.com", csmPlatformRoles: ["cs_engineer", "admin"] },
    });
    renderPage();
    expect(await screen.findByText(/CSM Platform roles \(2\)/i)).toBeInTheDocument();
    expect(screen.getByText("CS Engineer", { selector: ".MuiChip-label" })).toBeInTheDocument();
    expect(screen.getByText("Admin", { selector: ".MuiChip-label" })).toBeInTheDocument();
  });

  it("opens the Edit roles dialog, showing held roles as ticked, for a wso2.com-email user", async () => {
    mockQueryResult({
      data: { ...INTERNAL_USER, email: "jane.doe@wso2.com", csmPlatformRoles: ["cs_engineer"] },
    });
    renderPage();

    fireEvent.click(await screen.findByRole("button", { name: /edit roles/i }));

    expect(await screen.findByRole("checkbox", { name: "CS Engineer" })).toBeChecked();
    expect(screen.getByRole("checkbox", { name: "Escalator" })).not.toBeChecked();
  });

  it("renders the CSM Platform roles section with an empty state for a wso2.com-email user holding none", () => {
    mockQueryResult({ data: { ...INTERNAL_USER, email: "jane.doe@wso2.com", csmPlatformRoles: [] } });
    renderPage();
    expect(screen.getByText(/CSM Platform roles \(0\)/i)).toBeInTheDocument();
    expect(screen.getByText("No CSM Platform roles assigned.")).toBeInTheDocument();
  });

  // csmPlatformRoles is absent (not []) when the backend's SCIM lookup itself
  // failed, or no AccessGuard was wired -- that must read as "couldn't check",
  // never as the false "confirmed zero roles" a plain `?? []` would collapse
  // it to, matching the pattern already established by ExternalAccountMetaCell.
  it("renders 'Unavailable', with no count, when csmPlatformRoles is absent (the SCIM lookup itself failed)", () => {
    mockQueryResult({
      data: { ...INTERNAL_USER, email: "jane.doe@wso2.com", csmPlatformRoles: undefined },
    });
    renderPage();
    expect(screen.getByText("CSM Platform roles")).toBeInTheDocument();
    expect(screen.queryByText(/CSM Platform roles \(/i)).not.toBeInTheDocument();
    expect(screen.getByText("Unavailable")).toBeInTheDocument();
    expect(screen.queryByText("No CSM Platform roles assigned.")).not.toBeInTheDocument();
  });

  // The CSM Platform roles section is gated on email domain, not userType --
  // a wso2.com account can be mistakenly tagged external in the backing data
  // source and still have a real Asgardeo CSM role assignment worth showing.
  it("renders the CSM Platform roles section for a wso2.com email even when userType is external", () => {
    mockQueryResult({
      data: { ...BLOCKED_EXTERNAL_USER, email: "tester@wso2.com", csmPlatformRoles: ["viewer"] },
    });
    renderPage();
    expect(screen.getByText(/CSM Platform roles \(1\)/i)).toBeInTheDocument();
    expect(screen.getByText("Viewer", { selector: ".MuiChip-label" })).toBeInTheDocument();
  });

  it("still shows Customer Portal roles (entity-service's own vocabulary) alongside CSM Platform roles", async () => {
    mockQueryResult({
      data: { ...INTERNAL_USER, email: "jane.doe@wso2.com", csmPlatformRoles: ["admin"] },
    });
    renderPage();
    expect(await screen.findByText(/Customer Portal roles \(2\)/i)).toBeInTheDocument();
    expect(screen.getByText(/CSM Platform roles \(1\)/i)).toBeInTheDocument();
  });

  it("shows a 'Make user internal' icon for a wso2.com external user when the admin gate allows it", async () => {
    mockQueryResult({ data: { ...BLOCKED_EXTERNAL_USER, email: "tester@wso2.com" } });
    renderPage();
    expect(await screen.findByRole("button", { name: /make user internal/i })).toBeInTheDocument();
  });

  it("hides the 'Make user internal' icon once the user is already internal", () => {
    mockQueryResult({ data: { ...INTERNAL_USER, email: "jane.doe@wso2.com" } });
    renderPage();
    expect(screen.queryByRole("button", { name: /make user internal/i })).not.toBeInTheDocument();
  });

  it("hides the 'Make user internal' icon for a non-wso2.com user", () => {
    mockQueryResult({ data: BLOCKED_EXTERNAL_USER });
    renderPage();
    expect(screen.queryByRole("button", { name: /make user internal/i })).not.toBeInTheDocument();
  });

  it("hides the 'Make user internal' icon when the caller lacks canMakeUserInternal (not an admin)", () => {
    mockCanMakeUserInternal = false;
    mockQueryResult({ data: { ...BLOCKED_EXTERNAL_USER, email: "tester@wso2.com" } });
    renderPage();
    expect(screen.queryByRole("button", { name: /make user internal/i })).not.toBeInTheDocument();
  });

  it("opens the Make Internal dialog and confirms, flipping the user", async () => {
    mockQueryResult({ data: { ...BLOCKED_EXTERNAL_USER, email: "tester@wso2.com" } });
    renderPage();

    fireEvent.click(await screen.findByRole("button", { name: /make user internal/i }));
    expect(await screen.findByText(/This grants/i)).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Make internal" }));

    expect(await screen.findByText(/is now internal/i)).toBeInTheDocument();
    expect(backendPatchMock).toHaveBeenCalledWith("/users/user-2", { makeInternal: true });
  });

  it("an admin deactivates an active user after confirming", async () => {
    mockQueryResult({ data: INTERNAL_USER });
    renderPage();

    fireEvent.click(await screen.findByRole("button", { name: "Deactivate user" }));
    expect(await screen.findByText(/will be refused by the services/i)).toBeInTheDocument();
    expect(backendPatchMock).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole("button", { name: "Deactivate" }));

    expect(await screen.findByText(/is now inactive/i)).toBeInTheDocument();
    expect(backendPatchMock).toHaveBeenCalledWith("/users/user-1", { active: false });
  });

  // The profile refetches after the PATCH and comes back with the new state;
  // the open dialog must keep reporting the action that was confirmed, not flip
  // to the opposite one.
  it("keeps the confirmed action when the refreshed profile arrives with the dialog open", async () => {
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    mockQueryResult({ data: INTERNAL_USER });
    const { rerender } = render(pageUi(undefined, queryClient));

    fireEvent.click(await screen.findByRole("button", { name: "Deactivate user" }));
    fireEvent.click(await screen.findByRole("button", { name: "Deactivate" }));
    expect(await screen.findByText(/is now inactive/i)).toBeInTheDocument();

    mockQueryResult({ data: { ...INTERNAL_USER, active: false } });
    rerender(pageUi(undefined, queryClient));

    expect(screen.getByText(/is now inactive/i)).toBeInTheDocument();
    expect(screen.queryByText(/is now active/i)).not.toBeInTheDocument();
    expect(screen.getByText("Deactivate this user")).toBeInTheDocument();
  });

  it("offers Activate for an inactive user and sends active: true", async () => {
    mockQueryResult({ data: { ...INTERNAL_USER, active: false } });
    renderPage();

    fireEvent.click(await screen.findByRole("button", { name: "Activate user" }));
    fireEvent.click(await screen.findByRole("button", { name: "Activate" }));

    expect(await screen.findByText(/is now active/i)).toBeInTheDocument();
    expect(backendPatchMock).toHaveBeenCalledWith("/users/user-1", { active: true });
  });

  it("shows the backend's reason when the change is refused", async () => {
    backendPatchMock.mockRejectedValueOnce(new Error("you cannot deactivate your own account"));
    mockQueryResult({ data: INTERNAL_USER });
    renderPage();

    fireEvent.click(await screen.findByRole("button", { name: "Deactivate user" }));
    fireEvent.click(await screen.findByRole("button", { name: "Deactivate" }));

    expect(await screen.findByText("you cannot deactivate your own account")).toBeInTheDocument();
  });

  it("hides the activate/deactivate button from a non-admin", () => {
    mockCanSetUserActive = false;
    mockQueryResult({ data: INTERNAL_USER });
    renderPage();
    expect(screen.queryByRole("button", { name: /(de)?activate user/i })).not.toBeInTheDocument();
  });

  it("hides the activate/deactivate button on the signed-in admin's own profile", () => {
    mockCurrentUserId = INTERNAL_USER.id;
    mockQueryResult({ data: INTERNAL_USER });
    renderPage();
    expect(screen.queryByRole("button", { name: /(de)?activate user/i })).not.toBeInTheDocument();
  });

  it("shows the Asgardeo ID with a copy button for staff and external users, and Not available without one", () => {
    const asgardeoUserId = "70aa5b28-c8ca-4fc7-9da4-6a9ebfaad99e";
    mockQueryResult({ data: { ...INTERNAL_USER, asgardeoUserId } });
    const first = renderPage();
    expect(screen.getByText("Asgardeo ID")).toBeInTheDocument();
    expect(screen.getByText(asgardeoUserId)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Copy Asgardeo ID" })).toBeInTheDocument();
    first.unmount();

    mockQueryResult({ data: { ...BLOCKED_EXTERNAL_USER, asgardeoUserId } });
    const second = renderPage();
    expect(screen.getByText(asgardeoUserId)).toBeInTheDocument();
    second.unmount();

    mockQueryResult({ data: INTERNAL_USER });
    renderPage();
    expect(screen.getByText("Asgardeo ID")).toBeInTheDocument();
    expect(screen.getAllByText("Not available").length).toBeGreaterThan(0);
    expect(screen.queryByRole("button", { name: /Asgardeo ID/ })).not.toBeInTheDocument();
  });

  it("does not carry the copied tick over to the next profile shown on the same route", async () => {
    Object.defineProperty(navigator, "clipboard", {
      value: { writeText: vi.fn().mockResolvedValue(undefined) },
      configurable: true,
    });
    mockQueryResult({ data: { ...INTERNAL_USER, asgardeoUserId: "first-id" } });
    const { rerender } = renderPage();
    fireEvent.click(screen.getByRole("button", { name: "Copy Asgardeo ID" }));
    expect(await screen.findByRole("button", { name: "Copied Asgardeo ID" })).toBeInTheDocument();

    mockQueryResult({ data: { ...BLOCKED_EXTERNAL_USER, asgardeoUserId: "second-id" } });
    rerender(pageUi());

    expect(screen.getByText("second-id")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Copy Asgardeo ID" })).toBeInTheDocument();
  });

  it("links an external user's Salesforce ID to its record when a URL is present", () => {
    const url = "https://example.lightning.force.com/lightning/r/Contact/003000000000001AAA/view";
    mockQueryResult({
      data: { ...BLOCKED_EXTERNAL_USER, sfId: "003000000000001AAA", salesforceUrl: url },
    });
    renderPage();
    expect(screen.getByText("Salesforce ID")).toBeInTheDocument();
    const link = screen.getByRole("link", { name: /open salesforce record 003000000000001AAA/i });
    expect(link).toHaveAttribute("href", url);
    expect(link).toHaveAttribute("target", "_blank");
  });

  it("shows the Salesforce ID as plain text when there is no URL, and a dash when there is no id", () => {
    mockQueryResult({ data: { ...BLOCKED_EXTERNAL_USER, sfId: "003000000000001AAA" } });
    const { unmount } = renderPage();
    expect(screen.getByText("003000000000001AAA")).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: /salesforce record/i })).not.toBeInTheDocument();
    unmount();

    mockQueryResult({ data: { ...BLOCKED_EXTERNAL_USER, sfId: null } });
    renderPage();
    expect(screen.getByText("Salesforce ID")).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: /salesforce record/i })).not.toBeInTheDocument();
  });

  it("does not show a Salesforce ID cell for an internal user", () => {
    mockQueryResult({ data: INTERNAL_USER });
    renderPage();
    expect(screen.queryByText("Salesforce ID")).not.toBeInTheDocument();
  });

  it("shows an internal user's mobile number under a 'Mobile number' label", () => {
    mockQueryResult({ data: INTERNAL_USER });
    renderPage();
    expect(screen.getByText("Mobile number")).toBeInTheDocument();
    expect(screen.getByText("+10000000000")).toBeInTheDocument();
  });

  it("shows an external user's mobile number too (the cell is not gated by user type)", () => {
    mockQueryResult({ data: { ...BLOCKED_EXTERNAL_USER, phone: "+15550100000" } });
    renderPage();
    expect(screen.getByText("Mobile number")).toBeInTheDocument();
    expect(screen.getByText("+15550100000")).toBeInTheDocument();
  });

  it("shows 'Not set' when the phone is absent, null or an empty string", () => {
    for (const phone of [undefined, null, "", "  "]) {
      mockQueryResult({ data: { ...INTERNAL_USER, phone } });
      const { unmount } = renderPage();
      expect(screen.getByText("Mobile number")).toBeInTheDocument();
      expect(screen.getByText("Not set")).toBeInTheDocument();
      unmount();
    }
  });

  it("shows a stored value that is not valid E.164 as-is", () => {
    mockQueryResult({ data: { ...INTERNAL_USER, phone: "+1 555-010-0000" } });
    renderPage();
    expect(screen.getByText("+1 555-010-0000")).toBeInTheDocument();
  });

  it("renders 'Unassigned' rather than hiding the field when an internal user has no team", () => {
    mockQueryResult({ data: { ...INTERNAL_USER, teams: [] } });
    renderPage();
    expect(screen.getByText("Unassigned")).toBeInTheDocument();
  });

  it("does not render a team field or a User groups cluster for an external user", () => {
    mockQueryResult({ data: BLOCKED_EXTERNAL_USER });
    renderPage();
    expect(screen.queryByText("Team")).not.toBeInTheDocument();
    expect(screen.queryByText(/User groups/i)).not.toBeInTheDocument();
  });

  it("renders the project key and the blocking reason for a project that doesn't grant an external user case access", () => {
    mockQueryResult({ data: BLOCKED_EXTERNAL_USER });
    renderPage();

    // The blocked project surfaces its reason...
    expect(screen.getByText("Payments Platform")).toBeInTheDocument();
    expect(screen.getByText("PAYPLAT")).toBeInTheDocument();
    expect(screen.getByText("No access", { selector: ".MuiChip-label" })).toBeInTheDocument();
    expect(
      screen.getByText(/No contact record is linked to this project/i),
    ).toBeInTheDocument();

    // ...while the granted, registered project shows "Has access" and no reason.
    expect(screen.getByText("Identity Platform")).toBeInTheDocument();
    expect(screen.getByText("IDPLAT")).toBeInTheDocument();
    expect(screen.getByText("Has access", { selector: ".MuiChip-label" })).toBeInTheDocument();

    expect(screen.getByText(/Blocked on 1 of 2 projects/i)).toBeInTheDocument();
  });

  it("renders 'Invited' rather than 'Has access' for a granted row still pending registration", () => {
    mockQueryResult({
      data: {
        ...BLOCKED_EXTERNAL_USER,
        projectAccess: [
          {
            projectId: "proj-3",
            projectName: "Analytics Platform",
            projectKey: "ANALYTICS",
            contactEmail: "john.smith@example.com",
            contactRecordPresent: true,
            contactRecordEmail: "john.smith@example.com",
            registrationState: "invited",
            grantsCaseAccess: true,
          },
        ],
      },
    });
    renderPage();
    expect(screen.getByText("Invited", { selector: ".MuiChip-label" })).toBeInTheDocument();
    expect(screen.queryByText("Has access", { selector: ".MuiChip-label" })).not.toBeInTheDocument();
  });

  it("shows a removed (deactivated) membership as Deactivated, not Invited, and does not count it as blocked", () => {
    mockQueryResult({
      data: {
        ...BLOCKED_EXTERNAL_USER,
        projectAccess: [
          {
            projectId: "proj-4",
            projectName: "Retired Platform",
            projectKey: "RETIRED",
            contactEmail: "john.smith@example.com",
            contactRecordPresent: true,
            contactRecordEmail: "john.smith@example.com",
            registrationState: "DEACTIVATED",
            grantsCaseAccess: false,
          },
        ],
      },
    });
    renderPage();
    expect(screen.getByText("Deactivated", { selector: ".MuiChip-label" })).toBeInTheDocument();
    expect(screen.getByText(/This membership was removed/i)).toBeInTheDocument();
    expect(screen.queryByText("Invited", { selector: ".MuiChip-label" })).not.toBeInTheDocument();
    expect(screen.queryByText("No access", { selector: ".MuiChip-label" })).not.toBeInTheDocument();
    expect(screen.queryByText(/Blocked on/i)).not.toBeInTheDocument();
  });

  it("leaves a deactivated membership out of both sides of the blocked banner", () => {
    mockQueryResult({
      data: {
        ...BLOCKED_EXTERNAL_USER,
        projectAccess: [
          {
            projectId: "proj-5",
            projectName: "Blocked Platform",
            projectKey: "BLOCKED",
            contactEmail: "john.smith@example.com",
            contactRecordPresent: false,
            grantsCaseAccess: false,
          },
          {
            projectId: "proj-6",
            projectName: "Working Platform",
            projectKey: "WORKING",
            contactEmail: "john.smith@example.com",
            contactRecordPresent: true,
            contactRecordEmail: "john.smith@example.com",
            registrationState: "registered",
            grantsCaseAccess: true,
          },
          {
            projectId: "proj-7",
            projectName: "Removed Platform",
            projectKey: "REMOVED",
            contactEmail: "john.smith@example.com",
            contactRecordPresent: true,
            contactRecordEmail: "john.smith@example.com",
            registrationState: "DEACTIVATED",
            grantsCaseAccess: false,
          },
        ],
      },
    });
    renderPage();
    expect(screen.getByText(/Blocked on 1 of 2 projects/i)).toBeInTheDocument();
    expect(screen.queryByText(/of 3 projects/i)).not.toBeInTheDocument();
  });

  it("shows a linked row whose addresses agree but is not yet registered as Invited, not as a mismatch", () => {
    mockQueryResult({
      data: {
        ...BLOCKED_EXTERNAL_USER,
        projectAccess: [
          {
            projectId: "proj-5",
            projectName: "Pending Platform",
            projectKey: "PENDING",
            contactEmail: "John.Smith@example.com",
            contactRecordPresent: true,
            contactRecordEmail: "john.smith@example.com",
            registrationState: "invited",
            grantsCaseAccess: false,
          },
        ],
      },
    });
    renderPage();
    expect(screen.getByText("Invited", { selector: ".MuiChip-label" })).toBeInTheDocument();
    expect(screen.queryByText(/but linked to a contact whose own address/i)).not.toBeInTheDocument();
    expect(screen.queryByText(/Blocked on/i)).not.toBeInTheDocument();
  });

  // Same two-causes distinction the project contacts tab makes: "No access"
  // on its own does not say what to fix.
  it("names both addresses when a row is linked but invited under a different address", () => {
    mockQueryResult({
      data: {
        ...BLOCKED_EXTERNAL_USER,
        projectAccess: [
          {
            projectId: "proj-4",
            projectName: "Query Platform",
            projectKey: "QUERYPLAT",
            contactEmail: "someone.else@example.com",
            contactRecordPresent: true,
            contactRecordEmail: "john.smith@example.com",
            registrationState: "invited",
            grantsCaseAccess: false,
          },
        ],
      },
    });
    renderPage();
    expect(screen.getByText("No access", { selector: ".MuiChip-label" })).toBeInTheDocument();
    expect(
      screen.getByText(
        /Invited as someone\.else@example\.com but linked to a contact whose own address is john\.smith@example\.com/i,
      ),
    ).toBeInTheDocument();
    expect(
      screen.queryByText(/No contact record is linked to this project/i),
    ).not.toBeInTheDocument();
  });

  it("renders 'No project access records found' rather than hiding the card for an external user with none", () => {
    mockQueryResult({ data: { ...BLOCKED_EXTERNAL_USER, projectAccess: [] } });
    renderPage();
    expect(
      screen.getByText(/No project access records found for this user/i),
    ).toBeInTheDocument();
  });

  it("renders a 'Locked out' chip when the account is locked out", () => {
    mockQueryResult({ data: { ...INTERNAL_USER, lockedOut: true } });
    renderPage();
    expect(screen.getByText("Locked out", { selector: ".MuiChip-label" })).toBeInTheDocument();
  });

  it("does not render a 'Locked out' chip when the account isn't locked out", () => {
    mockQueryResult({ data: { ...INTERNAL_USER, lockedOut: false } });
    renderPage();
    expect(screen.queryByText("Locked out", { selector: ".MuiChip-label" })).not.toBeInTheDocument();
  });

  it("shows only the 'Locked out' chip in the header — not 'Active' — for an active-but-locked-out user", () => {
    mockQueryResult({ data: { ...INTERNAL_USER, active: true, lockedOut: true } });
    renderPage();
    // Exactly one "Locked out" chip (header) and exactly one "Active" chip
    // (the Overview card's own, unconditional "Account status" field) — the
    // header itself must not also render a second "Active" chip.
    expect(screen.getAllByText("Locked out", { selector: ".MuiChip-label" })).toHaveLength(1);
    expect(screen.getAllByText("Active", { selector: ".MuiChip-label" })).toHaveLength(1);
  });

  it("still shows both Account status and Locked out as separate fields in the Overview card", () => {
    mockQueryResult({ data: { ...INTERNAL_USER, active: true, lockedOut: true } });
    renderPage();
    expect(screen.getByText("Account status")).toBeInTheDocument();
    // "Locked out" appears twice: the header chip's label and the Overview
    // field's caption — both are expected here, not a duplicate bug.
    expect(screen.getAllByText("Locked out").length).toBeGreaterThanOrEqual(2);
    // The header collapses to one "Locked out" chip; the Overview card still
    // shows "Active" for account status and "Yes" for locked-out separately.
    expect(screen.getByText("Active", { selector: ".MuiChip-label" })).toBeInTheDocument();
    expect(screen.getByText("Yes", { selector: ".MuiChip-label" })).toBeInTheDocument();
  });

  it("calls out an inactive account as blocking access to every project", () => {
    mockQueryResult({ data: { ...BLOCKED_EXTERNAL_USER, active: false } });
    renderPage();
    expect(screen.getByText(/account is inactive/i)).toBeInTheDocument();
  });

  it("renders the external account's exists/locked chips for an external user", () => {
    mockQueryResult({
      data: { ...BLOCKED_EXTERNAL_USER, externalAccount: { exists: true, locked: false } },
    });
    renderPage();
    expect(screen.getByText("External account")).toBeInTheDocument();
    expect(screen.getByText("Exists", { selector: ".MuiChip-label" })).toBeInTheDocument();
    expect(screen.getByText("Unlocked", { selector: ".MuiChip-label" })).toBeInTheDocument();
  });

  it("calls out a locked external account, both as a chip and as a blocking alert", () => {
    mockQueryResult({
      data: { ...BLOCKED_EXTERNAL_USER, externalAccount: { exists: true, locked: true } },
    });
    renderPage();
    expect(screen.getByText("Locked", { selector: ".MuiChip-label" })).toBeInTheDocument();
    expect(screen.getByText(/external account is locked/i)).toBeInTheDocument();
  });

  it("renders 'Not found' without a lock chip when the external account doesn't exist", () => {
    mockQueryResult({
      data: { ...BLOCKED_EXTERNAL_USER, externalAccount: { exists: false, locked: null } },
    });
    renderPage();
    expect(screen.getByText("Not found", { selector: ".MuiChip-label" })).toBeInTheDocument();
    expect(screen.queryByText("Locked", { selector: ".MuiChip-label" })).not.toBeInTheDocument();
    expect(screen.queryByText("Unlocked", { selector: ".MuiChip-label" })).not.toBeInTheDocument();
  });

  it("renders 'Unavailable' rather than a false 'Not found' when the SCIM lookup itself failed", () => {
    mockQueryResult({ data: { ...BLOCKED_EXTERNAL_USER, externalAccount: undefined } });
    renderPage();
    expect(screen.getByText("Unavailable")).toBeInTheDocument();
  });

  it("does not render an External account field for an internal user", () => {
    mockQueryResult({ data: INTERNAL_USER });
    renderPage();
    expect(screen.queryByText("External account")).not.toBeInTheDocument();
  });

  // A wso2.com contact can be tagged with a customer-facing userType/role in
  // the directory (e.g. for testing) despite never being able to exist in the
  // SCIM "external" org, which is reserved for WSO2 staff. The field/alert
  // must stay hidden even when externalAccount data is present.
  it("does not render the External account field or locked alert for a wso2.com email, even if externalAccount data is present", () => {
    mockQueryResult({
      data: {
        ...BLOCKED_EXTERNAL_USER,
        email: "tester@wso2.com",
        externalAccount: { exists: true, locked: true },
      },
    });
    renderPage();
    expect(screen.queryByText("External account")).not.toBeInTheDocument();
    expect(screen.queryByText(/external account is locked/i)).not.toBeInTheDocument();
  });

  it("falls back to browser history when no origin was captured (e.g. a bookmarked/direct link)", () => {
    mockQueryResult({ data: INTERNAL_USER });
    // Two history entries (unlike renderPage's single-entry default) so
    // `navigate(-1)` has something real to pop back to — verified through
    // the actual router, not a mocked navigate function.
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(
      <QueryClientProvider client={queryClient}>
        <MemoryRouter
          initialEntries={["/admin/users", "/people/user-1"]}
          initialIndex={1}
        >
          <Routes>
            <Route path="/people/:id" element={<UserProfilePage />} />
            <Route path="/admin/users" element={<LocationProbe />} />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    );

    fireEvent.click(screen.getByRole("button", { name: "Back" }));

    expect(screen.getByTestId("location-probe")).toHaveTextContent("/admin/users");
  });

  it("returns to the captured origin (e.g. a dashboard widget or an admin users list) when one is known", () => {
    mockQueryResult({ data: INTERNAL_USER });
    renderPage({ from: "/admin/users" });

    fireEvent.click(screen.getByRole("button", { name: "Back" }));

    expect(screen.getByTestId("location-probe")).toHaveTextContent("/admin/users");
  });

  it("restores the users list's own dashboard-return state after a round trip (dashboard → users → profile → users → dashboard)", () => {
    mockQueryResult({ data: INTERNAL_USER });
    renderPage({ from: "/admin/users", parentState: { from: "/dashboard" } });

    fireEvent.click(screen.getByRole("button", { name: "Back" }));

    expect(screen.getByTestId("location-probe")).toHaveTextContent("/admin/users");
    expect(screen.getByTestId("location-state-probe")).toHaveTextContent(
      JSON.stringify({ from: "/dashboard" }),
    );
  });
});
