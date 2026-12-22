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
import { describe, expect, it, vi } from "vitest";
import AddUserModal from "@features/settings/components/AddUserModal";

const mutateMock = vi.fn();

vi.mock("@features/settings/api/useValidateProjectContact", () => ({
  useValidateProjectContact: () => ({
    mutate: mutateMock,
    reset: vi.fn(),
    isPending: false,
  }),
}));

describe("AddUserModal", () => {
  it("runs email validation on next click", () => {
    render(
      <AddUserModal
        open
        projectId="p-1"
        onClose={vi.fn()}
        onSubmit={vi.fn()}
      />,
    );
    fireEvent.change(screen.getByLabelText("Email Address *"), {
      target: { value: "user@test.dev" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Next" }));
    expect(mutateMock).toHaveBeenCalledWith(
      { contactEmail: "user@test.dev" },
      expect.any(Object),
    );
  });
  describe("Internal App Support project", () => {
    const openRolesStep = (projectTypeLabel: string) => {
      mutateMock.mockImplementation((_vars, opts) =>
        opts.onSuccess({ isContactValid: true }),
      );
      render(
        <AddUserModal
          open
          projectId="p-1"
          projectTypeLabel={projectTypeLabel}
          onClose={vi.fn()}
          onSubmit={vi.fn()}
        />,
      );
      fireEvent.change(screen.getByLabelText("Email Address *"), {
        target: { value: "user@test.dev" },
      });
      fireEvent.click(screen.getByRole("button", { name: "Next" }));
    };
    const roleBox = (name: string) =>
      screen.getByText(name).closest("label")!.querySelector("input")!;

    it("accepts only Admin and Portal User, the rest are disabled", () => {
      openRolesStep("Internal App Support");
      expect(roleBox("Admin")).not.toBeDisabled();
      expect(roleBox("Portal User")).not.toBeDisabled();
      expect(roleBox("Lead")).toBeDisabled();
      expect(roleBox("Security Contact")).toBeDisabled();
      expect(roleBox("System User")).toBeDisabled();
    });

    it("shows the identity provider's name read-only and offers Add User", () => {
      mutateMock.mockImplementation((_vars, opts) =>
        opts.onSuccess({
          isContactValid: true,
          contactDetails: { email: "user@test.dev", firstName: "Jane", lastName: "Doe" },
        }),
      );
      render(
        <AddUserModal
          open
          projectId="p-1"
          projectTypeLabel="Internal App Support"
          onClose={vi.fn()}
          onSubmit={vi.fn()}
        />,
      );
      fireEvent.change(screen.getByLabelText("Email Address *"), {
        target: { value: "user@test.dev" },
      });
      fireEvent.click(screen.getByRole("button", { name: "Next" }));
      expect(screen.getByLabelText(/First Name/)).toHaveValue("Jane");
      expect(screen.getByLabelText(/First Name/)).toBeDisabled();
      expect(screen.getByLabelText(/Last Name/)).toBeDisabled();
      expect(screen.getByRole("button", { name: "Add User" })).toBeEnabled();
      expect(screen.queryByRole("button", { name: "Send Invitation" })).toBeNull();
    });

    it("keeps Send Invitation on other project types", () => {
      openRolesStep("Subscription");
      expect(screen.getByRole("button", { name: "Send Invitation" })).toBeInTheDocument();
      expect(screen.queryByRole("button", { name: "Add User" })).toBeNull();
    });

    it("keeps every role selectable on other project types", () => {
      openRolesStep("Subscription");
      expect(roleBox("Lead")).not.toBeDisabled();
      expect(roleBox("Security Contact")).not.toBeDisabled();
      expect(roleBox("System User")).not.toBeDisabled();
    });
  });

  describe("details step", () => {
    const openDetails = (onSubmit = vi.fn()) => {
      mutateMock.mockImplementation(
        (_vars: unknown, opts: { onSuccess: (d: { isContactValid: boolean }) => void }) =>
          opts.onSuccess({ isContactValid: true }),
      );
      render(<AddUserModal open projectId="p-1" onClose={vi.fn()} onSubmit={onSubmit} />);
      fireEvent.change(screen.getByLabelText("Email Address *"), {
        target: { value: "jane.doe@example.com" },
      });
      fireEvent.click(screen.getByRole("button", { name: "Next" }));
      return onSubmit;
    };

    it("keeps the invitation wording for portal users", () => {
      openDetails();
      expect(
        screen.getByText("Send an invitation to a new user to access the portal"),
      ).toBeInTheDocument();
      expect(screen.getByRole("button", { name: "Send Invitation" })).toBeInTheDocument();
      expect(screen.queryByRole("button", { name: "Add User" })).not.toBeInTheDocument();
    });

    it("shows system-user wording and button label when System User is selected", () => {
      const onSubmit = openDetails();
      fireEvent.change(screen.getByLabelText("First Name *"), { target: { value: "Jane" } });
      fireEvent.change(screen.getByLabelText("Last Name *"), { target: { value: "Doe" } });
      fireEvent.click(screen.getByRole("checkbox", { name: /System User/ }));

      expect(
        screen.getByText(
          "Add a system user for system to system integrations. No invitation email is sent; the user is active immediately.",
        ),
      ).toBeInTheDocument();
      expect(
        screen.queryByText("Send an invitation to a new user to access the portal"),
      ).not.toBeInTheDocument();
      expect(screen.queryByRole("button", { name: "Send Invitation" })).not.toBeInTheDocument();

      fireEvent.click(screen.getByRole("button", { name: "Add User" }));
      expect(onSubmit).toHaveBeenCalledWith(
        expect.objectContaining({ contactEmail: "jane.doe@example.com", isCsIntegrationUser: true }),
      );
    });
  });
});
