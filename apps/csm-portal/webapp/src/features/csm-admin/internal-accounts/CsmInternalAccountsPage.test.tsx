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

import { beforeEach, describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";

const postMock = vi.fn();
const getAccountMock = vi.fn();
const accountProjectsMock = vi.fn();
const getProjectMock = vi.fn();
const projectContactsMock = vi.fn();

vi.mock("@api/backend/client", () => ({
  BackendApiError: class BackendApiError extends Error {},
  useBackendApi: () => ({ post: postMock }),
}));
vi.mock("@features/csm-accounts/api/useGetAccount", () => ({
  useGetAccount: () => getAccountMock(),
}));
vi.mock("@features/csm-accounts/api/useAccountProjects", () => ({
  useAccountProjects: () => accountProjectsMock(),
}));
vi.mock("@features/csm-projects/api/useGetProject", () => ({
  useGetProject: () => getProjectMock(),
}));
vi.mock("@features/csm-projects/api/useSearchProjectContacts", () => ({
  useSearchProjectContacts: () => projectContactsMock(),
}));
vi.mock("@components/QueryErrorState", () => ({
  default: () => <div>query error</div>,
}));

import CsmInternalAccountsPage from "@features/csm-admin/internal-accounts/CsmInternalAccountsPage";
import CsmInternalAccountDetailPage from "@features/csm-admin/internal-accounts/CsmInternalAccountDetailPage";
import CsmInternalProjectDetailPage from "@features/csm-admin/internal-accounts/CsmInternalProjectDetailPage";

const ACCOUNT_ID = "11111111-1111-1111-1111-111111111111";
const PROJECT_ID = "22222222-2222-2222-2222-222222222222";

function Where(): ReactNode {
  return <div data-testid="where">{useLocation().pathname}</div>;
}

function renderAt(path: string): void {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={[path]}>
        <Where />
        <Routes>
          <Route path="/admin/internal-accounts" element={<CsmInternalAccountsPage />} />
          <Route path="/admin/internal-accounts/:accountId" element={<CsmInternalAccountDetailPage />} />
          <Route
            path="/admin/internal-accounts/:accountId/projects/:projectId"
            element={<CsmInternalProjectDetailPage />}
          />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

function type(label: string, value: string): void {
  fireEvent.change(screen.getByLabelText(new RegExp(label, "i")), { target: { value } });
}

describe("internal accounts admin", () => {
  beforeEach(() => {
    postMock.mockReset();
    getAccountMock.mockReset();
    accountProjectsMock.mockReset();
    getProjectMock.mockReset();
    projectContactsMock.mockReset();
    // A create moves on to the next page, so every page's data has a default.
    const loading = { data: undefined, isLoading: true, isError: false };
    getAccountMock.mockReturnValue(loading);
    accountProjectsMock.mockReturnValue(loading);
    getProjectMock.mockReturnValue(loading);
    projectContactsMock.mockReturnValue(loading);
  });

  describe("account list", () => {
    it("lists only internal accounts and opens one", async () => {
      postMock.mockResolvedValue({
        accounts: [{ id: ACCOUNT_ID, name: "Digital Team", number: "ACCT1" }],
        total: 1,
        limit: 20,
        offset: 0,
        hasMore: false,
      });
      renderAt("/admin/internal-accounts");

      await screen.findByText("Digital Team");
      expect(postMock).toHaveBeenCalledWith("/accounts/search", {
        pagination: { offset: 0, limit: 20 },
        filters: { internalOnly: true },
      });
      fireEvent.click(screen.getByText("Digital Team"));
      expect(screen.getByTestId("where")).toHaveTextContent(`/admin/internal-accounts/${ACCOUNT_ID}`);
    });

    it("creates an account and goes into it", async () => {
      postMock.mockImplementation((path: string) =>
        path === "/accounts/search"
          ? Promise.resolve({ accounts: [], total: 0, limit: 20, offset: 0, hasMore: false })
          : Promise.resolve({ id: ACCOUNT_ID, name: "Acme" }),
      );
      renderAt("/admin/internal-accounts");

      await screen.findByText(/no internal accounts yet/i);
      fireEvent.click(screen.getByRole("button", { name: "Create account" }));
      type("account name", "Acme");
      fireEvent.click(screen.getAllByRole("button", { name: "Create account" }).at(-1)!);

      await waitFor(() => expect(postMock).toHaveBeenCalledWith("/accounts", { name: "Acme" }));
      await waitFor(() =>
        expect(screen.getByTestId("where")).toHaveTextContent(`/admin/internal-accounts/${ACCOUNT_ID}`),
      );
    });

    it("says why a repeated name was refused", async () => {
      postMock.mockImplementation((path: string) =>
        path === "/accounts/search"
          ? Promise.resolve({ accounts: [], total: 0, limit: 20, offset: 0, hasMore: false })
          : Promise.reject(new Error("an account with this name already exists")),
      );
      renderAt("/admin/internal-accounts");

      await screen.findByText(/no internal accounts yet/i);
      fireEvent.click(screen.getByRole("button", { name: "Create account" }));
      type("account name", "Digital Team");
      fireEvent.click(screen.getAllByRole("button", { name: "Create account" }).at(-1)!);

      expect(await screen.findByText("an account with this name already exists")).toBeInTheDocument();
      expect(screen.getByTestId("where")).toHaveTextContent("/admin/internal-accounts");
    });
  });

  describe("account page", () => {
    beforeEach(() => {
      getAccountMock.mockReturnValue({ data: { id: ACCOUNT_ID, name: "Digital Team" }, isLoading: false, isError: false });
      accountProjectsMock.mockReturnValue({
        data: { projects: [{ id: PROJECT_ID, name: "People Ops", key: "POCL", createdOn: "2026-12-01T00:00:00Z" }] },
        isLoading: false,
        isError: false,
      });
    });

    it("lists the account's projects and opens one", () => {
      renderAt(`/admin/internal-accounts/${ACCOUNT_ID}`);
      expect(screen.getByText("Digital Team")).toBeInTheDocument();
      fireEvent.click(screen.getByText("People Ops"));
      expect(screen.getByTestId("where")).toHaveTextContent(
        `/admin/internal-accounts/${ACCOUNT_ID}/projects/${PROJECT_ID}`,
      );
    });

    it("adds a project under the account", async () => {
      postMock.mockResolvedValue({ id: PROJECT_ID, accountId: ACCOUNT_ID, name: "Portal", key: "PORTAL" });
      renderAt(`/admin/internal-accounts/${ACCOUNT_ID}`);

      fireEvent.click(screen.getByRole("button", { name: "Add project" }));
      type("project name", "Portal");
      type("project key", "PORTAL");
      fireEvent.click(screen.getAllByRole("button", { name: "Add project" }).at(-1)!);

      await waitFor(() =>
        expect(postMock).toHaveBeenCalledWith(`/accounts/${ACCOUNT_ID}/projects`, {
          name: "Portal",
          key: "PORTAL",
        }),
      );
    });

    it("says why a project was refused", async () => {
      postMock.mockRejectedValue(new Error("a project with this key already exists"));
      renderAt(`/admin/internal-accounts/${ACCOUNT_ID}`);

      fireEvent.click(screen.getByRole("button", { name: "Add project" }));
      type("project name", "Portal");
      type("project key", "POCL");
      fireEvent.click(screen.getAllByRole("button", { name: "Add project" }).at(-1)!);

      expect(await screen.findByText("a project with this key already exists")).toBeInTheDocument();
    });
  });

  describe("project page", () => {
    beforeEach(() => {
      getProjectMock.mockReturnValue({
        data: { id: PROJECT_ID, name: "People Ops", key: "POCL", account: { id: ACCOUNT_ID, name: "Digital Team" } },
        isLoading: false,
        isError: false,
      });
      projectContactsMock.mockReturnValue({
        data: [{ email: "dev@example.com", name: "Dev", registrationState: "INVITED", roles: ["PORTAL_USER"] }],
        isLoading: false,
        isError: false,
      });
    });

    it("lists the people on the project", () => {
      renderAt(`/admin/internal-accounts/${ACCOUNT_ID}/projects/${PROJECT_ID}`);
      expect(screen.getByText("dev@example.com")).toBeInTheDocument();
      expect(screen.getByText("INVITED")).toBeInTheDocument();
    });

    it("pages the people list, 20 to a page", () => {
      projectContactsMock.mockReturnValue({
        data: Array.from({ length: 25 }, (_, i) => ({
          email: `user${i}@example.com`,
          name: `User ${i}`,
          registrationState: "REGISTERED",
          roles: ["PORTAL_USER"],
        })),
        isLoading: false,
        isError: false,
      });
      renderAt(`/admin/internal-accounts/${ACCOUNT_ID}/projects/${PROJECT_ID}`);

      expect(screen.getByText("user19@example.com")).toBeInTheDocument();
      expect(screen.queryByText("user20@example.com")).not.toBeInTheDocument();
      fireEvent.click(screen.getByRole("button", { name: /next page/i }));
      expect(screen.getByText("user20@example.com")).toBeInTheDocument();
    });

    it("invites a person as an admin", async () => {
      postMock.mockResolvedValue({});
      renderAt(`/admin/internal-accounts/${ACCOUNT_ID}/projects/${PROJECT_ID}`);

      fireEvent.click(screen.getByRole("button", { name: "Add user" }));
      type("email", "new@example.com");
      fireEvent.click(screen.getByLabelText(/also an admin/i));
      fireEvent.click(screen.getByRole("button", { name: "Add user", hidden: false }));

      await waitFor(() =>
        expect(postMock).toHaveBeenCalledWith(`/projects/${PROJECT_ID}/contacts`, {
          email: "new@example.com",
          roles: ["Portal user", "Admin"],
        }),
      );
    });

    it("makes a person an admin by posting the roles and the address in the body", async () => {
      postMock.mockResolvedValue({});
      renderAt(`/admin/internal-accounts/${ACCOUNT_ID}/projects/${PROJECT_ID}`);

      fireEvent.click(screen.getByRole("button", { name: /^Edit / }));
      const save = screen.getByRole("button", { name: "Save" });
      expect(save).toBeDisabled();
      fireEvent.click(screen.getByLabelText(/also an admin/i));
      fireEvent.click(save);

      await waitFor(() =>
        expect(postMock).toHaveBeenCalledWith(`/projects/${PROJECT_ID}/contacts/roles`, {
          email: "dev@example.com",
          roles: ["Portal user", "Admin"],
        }),
      );
    });

    it("starts the edit with Admin ticked for an admin and can switch it off", async () => {
      projectContactsMock.mockReturnValue({
        data: [{ email: "boss@example.com", name: "Boss", registrationState: "REGISTERED", roles: ["PORTAL_USER", "ADMIN"] }],
        isLoading: false,
        isError: false,
      });
      postMock.mockResolvedValue({});
      renderAt(`/admin/internal-accounts/${ACCOUNT_ID}/projects/${PROJECT_ID}`);

      fireEvent.click(screen.getByRole("button", { name: /^Edit / }));
      const admin = screen.getByLabelText(/also an admin/i) as HTMLInputElement;
      expect(admin.checked).toBe(true);
      fireEvent.click(admin);
      fireEvent.click(screen.getByRole("button", { name: "Save" }));

      await waitFor(() =>
        expect(postMock).toHaveBeenCalledWith(`/projects/${PROJECT_ID}/contacts/roles`, {
          email: "boss@example.com",
          roles: ["Portal user"],
        }),
      );
    });

    it("keeps a role the Admin toggle does not manage when saving", async () => {
      projectContactsMock.mockReturnValue({
        data: [{ email: "lead@example.com", name: "Lead", registrationState: "REGISTERED", roles: ["PORTAL_USER", "SECURITY_CONTACT"] }],
        isLoading: false,
        isError: false,
      });
      postMock.mockResolvedValue({});
      renderAt(`/admin/internal-accounts/${ACCOUNT_ID}/projects/${PROJECT_ID}`);

      fireEvent.click(screen.getByRole("button", { name: /^Edit / }));
      fireEvent.click(screen.getByLabelText(/also an admin/i));
      fireEvent.click(screen.getByRole("button", { name: "Save" }));

      await waitFor(() =>
        expect(postMock).toHaveBeenCalledWith(`/projects/${PROJECT_ID}/contacts/roles`, {
          email: "lead@example.com",
          roles: ["Portal user", "Security Contact", "Admin"],
        }),
      );
    });

    it("deactivates a person from a chip, posting the address in the body, not the URL", async () => {
      postMock.mockResolvedValue({});
      renderAt(`/admin/internal-accounts/${ACCOUNT_ID}/projects/${PROJECT_ID}`);

      fireEvent.click(screen.getByRole("button", { name: "Deactivate contact from this project" }));
      fireEvent.click(screen.getByRole("button", { name: "Deactivate" }));

      await waitFor(() =>
        expect(postMock).toHaveBeenCalledWith(`/projects/${PROJECT_ID}/contacts/remove`, {
          email: "dev@example.com",
        }),
      );
    });

    it("says why an invitation was refused", async () => {
      postMock.mockRejectedValue(new Error("this address is not in an allowed domain"));
      renderAt(`/admin/internal-accounts/${ACCOUNT_ID}/projects/${PROJECT_ID}`);

      fireEvent.click(screen.getByRole("button", { name: "Add user" }));
      type("email", "someone@other.org");
      fireEvent.click(screen.getByRole("button", { name: "Add user", hidden: false }));

      expect(await screen.findByText("this address is not in an allowed domain")).toBeInTheDocument();
    });
  });
});
