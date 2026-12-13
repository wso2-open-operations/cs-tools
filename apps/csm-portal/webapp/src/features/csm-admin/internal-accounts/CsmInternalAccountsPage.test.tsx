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
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";

const postMock = vi.fn();

vi.mock("@api/backend/client", () => ({
  BackendApiError: class BackendApiError extends Error {},
  useBackendApi: () => ({ post: postMock }),
}));

import CsmInternalAccountsPage from "@features/csm-admin/internal-accounts/CsmInternalAccountsPage";

const ACCOUNT_ID = "11111111-1111-1111-1111-111111111111";
const PROJECT_ID = "22222222-2222-2222-2222-222222222222";

function renderPage(): void {
  const queryClient = new QueryClient({
    defaultOptions: { mutations: { retry: false } },
  });
  render(<CsmInternalAccountsPage />, {
    wrapper: ({ children }: { children: ReactNode }) => (
      <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
    ),
  });
}

function type(label: string, value: string): void {
  fireEvent.change(screen.getByLabelText(new RegExp(label, "i")), {
    target: { value },
  });
}

describe("CsmInternalAccountsPage", () => {
  beforeEach(() => {
    postMock.mockReset();
  });

  it("carries the new account into the project step and the project into the invite step", async () => {
    postMock
      .mockResolvedValueOnce({ id: ACCOUNT_ID, name: "Acme" })
      .mockResolvedValueOnce({
        id: PROJECT_ID,
        accountId: ACCOUNT_ID,
        name: "Portal",
        key: "PORTAL",
      })
      .mockResolvedValueOnce({});
    renderPage();

    type("account name", "Acme");
    fireEvent.click(screen.getByRole("button", { name: "Create account" }));
    await waitFor(() =>
      expect(postMock).toHaveBeenCalledWith("/accounts", { name: "Acme" }),
    );
    await waitFor(() =>
      expect(screen.getByLabelText(/account id/i)).toHaveValue(ACCOUNT_ID),
    );

    type("project name", "Portal");
    type("project key", "PORTAL");
    fireEvent.click(screen.getByRole("button", { name: "Create project" }));
    await waitFor(() =>
      expect(postMock).toHaveBeenCalledWith(
        `/accounts/${ACCOUNT_ID}/projects`,
        { name: "Portal", key: "PORTAL" },
      ),
    );
    await waitFor(() =>
      expect(screen.getByLabelText(/project id/i)).toHaveValue(PROJECT_ID),
    );

    type("email", "dev@example.com");
    fireEvent.click(screen.getByLabelText(/also an admin/i));
    fireEvent.click(screen.getByRole("button", { name: "Send invitation" }));
    await waitFor(() =>
      expect(postMock).toHaveBeenCalledWith(
        `/projects/${PROJECT_ID}/contacts`,
        {
          email: "dev@example.com",
          roles: ["Portal user", "Admin"],
        },
      ),
    );
  });

  it("keeps the project and invite buttons off until the ids are valid", () => {
    renderPage();
    expect(
      screen.getByRole("button", { name: "Create project" }),
    ).toBeDisabled();
    expect(
      screen.getByRole("button", { name: "Send invitation" }),
    ).toBeDisabled();
  });
});
