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
import SettingsPage from "@features/settings/pages/SettingsPage";

const useParamsMock = vi.fn();
const consumePendingSettingsTabMock = vi.fn();
const useGetUserDetailsMock = vi.fn();
const useGetProjectDetailsMock = vi.fn();
const useGetProjectContactsMock = vi.fn();

vi.mock("react-router", () => ({
  useParams: () => useParamsMock(),
}));

vi.mock("@components/tab-bar/TabBar", () => ({
  default: ({
    activeTab,
    tabs,
  }: {
    activeTab: string;
    tabs: Array<{ id: string }>;
  }) => (
    <div>
      <div>tab:{activeTab}</div>
      <div>tabs:{tabs.map((t) => t.id).join(",")}</div>
    </div>
  ),
}));

vi.mock("@features/settings/components/SettingsAiAssistant", () => ({
  default: ({ canEdit }: { canEdit: boolean }) => (
    <div data-can-edit={String(canEdit)}>ai-settings</div>
  ),
}));

vi.mock("@features/settings/components/SettingsUserManagement", () => ({
  default: ({ canAddOrRemoveUsers }: { canAddOrRemoveUsers: boolean }) => (
    <div data-can-manage={String(canAddOrRemoveUsers)}>user-management</div>
  ),
}));

vi.mock("@features/settings/api/useGetProjectContacts", () => ({
  default: () => useGetProjectContactsMock(),
}));

vi.mock("@features/settings/components/SettingsRegistryTokens", () => ({
  default: ({ isAdmin }: { isAdmin: boolean }) => (
    <div data-is-admin={String(isAdmin)}>registry-settings</div>
  ),
}));

vi.mock("@features/settings/components/SettingsVerification", () => ({
  default: () => <div>verification-settings</div>,
}));

vi.mock("@features/settings/api/useGetUserDetails", () => ({
  default: () => useGetUserDetailsMock(),
}));

vi.mock("@api/useGetProjectDetails", () => ({
  default: () => useGetProjectDetailsMock(),
}));

vi.mock("@features/settings/utils/settingsStorage", () => ({
  consumePendingSettingsTab: () => consumePendingSettingsTabMock(),
}));

vi.mock("@utils/permission", () => ({
  isProjectRestricted: () => false,
  isInternalAppSupportProject: (label?: string) => label === "Internal App Support",
}));

describe("SettingsPage", () => {
  beforeEach(() => {
    useGetProjectContactsMock.mockReturnValue({ data: [] });
  });

  it("renders not-found message when project id is missing", () => {
    useParamsMock.mockReturnValue({});
    useGetUserDetailsMock.mockReturnValue({ data: { roles: [] } });
    useGetProjectDetailsMock.mockReturnValue({ data: {} });
    consumePendingSettingsTabMock.mockReturnValue(null);

    render(<SettingsPage />);
    expect(screen.getByText(/project not found/i)).toBeInTheDocument();
  });

  it("renders user-management tab composition by default", () => {
    useParamsMock.mockReturnValue({ projectId: "p-1" });
    useGetUserDetailsMock.mockReturnValue({ data: { roles: [] } });
    useGetProjectDetailsMock.mockReturnValue({ data: {} });
    consumePendingSettingsTabMock.mockReturnValue(null);

    render(<SettingsPage />);
    expect(screen.getByText("user-management")).toBeInTheDocument();
  });

  describe("an Internal App Support project", () => {
    const render_ = (contacts: unknown[]) => {
      useParamsMock.mockReturnValue({ projectId: "p-1" });
      useGetUserDetailsMock.mockReturnValue({
        data: { email: "Me@wso2.com", roles: ["internal"] },
      });
      useGetProjectDetailsMock.mockReturnValue({
        data: { type: { label: "Internal App Support" } },
      });
      useGetProjectContactsMock.mockReturnValue({ data: contacts });
      consumePendingSettingsTabMock.mockReturnValue(null);
      render(<SettingsPage />);
    };

    it("lets the project's own Admin manage users without an account-wide admin role", () => {
      render_([{ email: "me@wso2.com", isCsAdmin: true }]);
      expect(screen.getByText("user-management")).toHaveAttribute("data-can-manage", "true");
    });

    it("does not let a Portal user manage users", () => {
      render_([{ email: "me@wso2.com", isCsAdmin: false }]);
      expect(screen.getByText("user-management")).toHaveAttribute("data-can-manage", "false");
    });

    it("does not let an account-wide admin manage users unless they are the project's Admin", () => {
      for (const role of ["customer_admin", "partner_admin"]) {
        const { unmount } = (() => {
          useParamsMock.mockReturnValue({ projectId: "p-1" });
          useGetUserDetailsMock.mockReturnValue({ data: { email: "Me@wso2.com", roles: [role] } });
          useGetProjectDetailsMock.mockReturnValue({ data: { type: { label: "Internal App Support" } } });
          useGetProjectContactsMock.mockReturnValue({ data: [{ email: "me@wso2.com", isCsAdmin: false }] });
          consumePendingSettingsTabMock.mockReturnValue(null);
          return render(<SettingsPage />);
        })();
        expect(screen.getByText("user-management")).toHaveAttribute("data-can-manage", "false");
        unmount();
      }
    });
  });

  describe("WSO2 staff on a regular project", () => {
    const renderStaff = (contacts: unknown[]) => {
      useParamsMock.mockReturnValue({ projectId: "p-1" });
      useGetUserDetailsMock.mockReturnValue({ data: { email: "Me@wso2.com", roles: ["internal"], isReadOnly: true } });
      useGetProjectDetailsMock.mockReturnValue({ data: { type: { label: "Managed Cloud Support" } } });
      useGetProjectContactsMock.mockReturnValue({ data: contacts });
      consumePendingSettingsTabMock.mockReturnValue(null);
      render(<SettingsPage />);
    };

    it("lets staff who are an Admin contact of the project manage its users", () => {
      renderStaff([{ email: "me@wso2.com", isCsAdmin: true }]);
      expect(screen.getByText("user-management")).toHaveAttribute("data-can-manage", "true");
    });

    it("treats the admin role as internal too", () => {
      useParamsMock.mockReturnValue({ projectId: "p-1" });
      useGetUserDetailsMock.mockReturnValue({ data: { email: "me@wso2.com", roles: ["admin"] } });
      useGetProjectDetailsMock.mockReturnValue({ data: { type: { label: "Managed Cloud Support" } } });
      useGetProjectContactsMock.mockReturnValue({ data: [{ email: "me@wso2.com", isCsAdmin: true }] });
      consumePendingSettingsTabMock.mockReturnValue(null);
      render(<SettingsPage />);
      expect(screen.getByText("user-management")).toHaveAttribute("data-can-manage", "true");
    });

    it("keeps staff who are a plain contact read only", () => {
      renderStaff([{ email: "me@wso2.com", isCsAdmin: false }]);
      expect(screen.getByText("user-management")).toHaveAttribute("data-can-manage", "false");
    });

    it("keeps staff with no contact on the project read only", () => {
      renderStaff([{ email: "someone@else.com", isCsAdmin: true }]);
      expect(screen.getByText("user-management")).toHaveAttribute("data-can-manage", "false");
    });
  });

  describe("an internal user who is a project's own Admin contact without the global customer_admin role", () => {
    const renderAs = (label: string, isCsAdmin: boolean, tab: string) => {
      useParamsMock.mockReturnValue({ projectId: "p-1" });
      useGetUserDetailsMock.mockReturnValue({ data: { email: "Me@acme.com", roles: ["internal"] } });
      useGetProjectDetailsMock.mockReturnValue({ data: { type: { label } } });
      useGetProjectContactsMock.mockReturnValue({ data: [{ email: "me@acme.com", isCsAdmin }] });
      consumePendingSettingsTabMock.mockReturnValue(tab);
      render(<SettingsPage />);
    };

    it.each(["Managed Cloud Support", "Internal App Support"])("edits AI settings on %s", (label) => {
      renderAs(label, true, "ai");
      expect(screen.getByText("ai-settings")).toHaveAttribute("data-can-edit", "true");
    });

    it.each(["Managed Cloud Support", "Internal App Support"])("manages users on %s", (label) => {
      renderAs(label, true, null as unknown as string);
      expect(screen.getByText("user-management")).toHaveAttribute("data-can-manage", "true");
    });

    it("has registry-token admin powers on their project", () => {
      renderAs("Managed Cloud Support", true, "registryTokens");
      expect(screen.getByText("registry-settings")).toHaveAttribute("data-is-admin", "true");
    });

    it("gives an external user no admin powers from the contact row alone", () => {
      useParamsMock.mockReturnValue({ projectId: "p-1" });
      useGetUserDetailsMock.mockReturnValue({ data: { email: "Me@acme.com", roles: ["customer_user"] } });
      useGetProjectDetailsMock.mockReturnValue({ data: { type: { label: "Managed Cloud Support" } } });
      useGetProjectContactsMock.mockReturnValue({ data: [{ email: "me@acme.com", isCsAdmin: true }] });
      consumePendingSettingsTabMock.mockReturnValue("ai");
      render(<SettingsPage />);
      expect(screen.getByText("ai-settings")).toHaveAttribute("data-can-edit", "false");
    });

    it("has no admin powers as a plain contact", () => {
      renderAs("Managed Cloud Support", false, "ai");
      expect(screen.getByText("ai-settings")).toHaveAttribute("data-can-edit", "false");
    });

    it("cannot manage users as a plain contact", () => {
      renderAs("Managed Cloud Support", false, null as unknown as string);
      expect(screen.getByText("user-management")).toHaveAttribute("data-can-manage", "false");
    });
  });

  describe("customer_admin privileges on an Internal App Support project", () => {
    const renderAs = (label: string, isCsAdmin: boolean, tab: string) => {
      useParamsMock.mockReturnValue({ projectId: "p-1" });
      useGetUserDetailsMock.mockReturnValue({ data: { email: "Me@wso2.com", roles: ["customer_admin"] } });
      useGetProjectDetailsMock.mockReturnValue({ data: { type: { label } } });
      useGetProjectContactsMock.mockReturnValue({ data: [{ email: "me@wso2.com", isCsAdmin }] });
      consumePendingSettingsTabMock.mockReturnValue(tab);
      render(<SettingsPage />);
    };

    it("withholds AI settings editing from a global customer_admin who is not the project's Admin", () => {
      renderAs("Internal App Support", false, "ai");
      expect(screen.getByText("ai-settings")).toHaveAttribute("data-can-edit", "false");
    });

    it("lets a customer_admin who is also the project's Admin edit AI settings", () => {
      renderAs("Internal App Support", true, "ai");
      expect(screen.getByText("ai-settings")).toHaveAttribute("data-can-edit", "true");
    });

    it("leaves other project types on the account-wide role", () => {
      renderAs("Managed Cloud Support", false, "ai");
      expect(screen.getByText("ai-settings")).toHaveAttribute("data-can-edit", "true");
    });

    it("withholds registry-token admin from a global customer_admin who is not the project's Admin", () => {
      renderAs("Internal App Support", false, "registryTokens");
      expect(screen.getByText("registry-settings")).toHaveAttribute("data-is-admin", "false");
    });
  });

  describe("CUSTOMER_PORTAL_ALLOW_PENDING_VERIFICATION_SETTINGS kill switch", () => {
    afterEach(() => {
      window.config = {
        ...window.config,
        CUSTOMER_PORTAL_ALLOW_PENDING_VERIFICATION_SETTINGS: undefined,
      };
    });

    it("shows the Pending Verification tab and renders it when enabled (default)", () => {
      useParamsMock.mockReturnValue({ projectId: "p-1" });
      useGetUserDetailsMock.mockReturnValue({ data: { roles: [] } });
      useGetProjectDetailsMock.mockReturnValue({ data: {} });
      consumePendingSettingsTabMock.mockReturnValue("verification");

      render(<SettingsPage />);

      expect(screen.getByText(/tabs:.*verification/)).toBeInTheDocument();
      expect(screen.getByText("verification-settings")).toBeInTheDocument();
    });

    it("hides the tab from the tab bar when explicitly disabled", () => {
      window.config = {
        ...window.config,
        CUSTOMER_PORTAL_ALLOW_PENDING_VERIFICATION_SETTINGS: false,
      };
      useParamsMock.mockReturnValue({ projectId: "p-1" });
      useGetUserDetailsMock.mockReturnValue({ data: { roles: [] } });
      useGetProjectDetailsMock.mockReturnValue({ data: {} });
      consumePendingSettingsTabMock.mockReturnValue(null);

      render(<SettingsPage />);

      const tabsLine = screen.getByText(/^tabs:/);
      expect(tabsLine.textContent).not.toContain("verification");
    });

    it("redirects a stored/deep-linked verification tab to User Management when disabled", () => {
      window.config = {
        ...window.config,
        CUSTOMER_PORTAL_ALLOW_PENDING_VERIFICATION_SETTINGS: false,
      };
      useParamsMock.mockReturnValue({ projectId: "p-1" });
      useGetUserDetailsMock.mockReturnValue({ data: { roles: [] } });
      useGetProjectDetailsMock.mockReturnValue({ data: {} });
      consumePendingSettingsTabMock.mockReturnValue("verification");

      render(<SettingsPage />);

      expect(screen.queryByText("verification-settings")).not.toBeInTheDocument();
      expect(screen.getByText("user-management")).toBeInTheDocument();
    });
  });
});

