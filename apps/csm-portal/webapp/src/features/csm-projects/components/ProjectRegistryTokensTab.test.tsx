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

import { act, fireEvent, render, screen, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";
import type { RegistryToken } from "@features/csm-projects/types/registryTokens";

const useGetProjectRegistryTokensMock = vi.fn();

vi.mock("@features/csm-projects/api/useGetProjectRegistryTokens", () => ({
  useGetProjectRegistryTokens: () => useGetProjectRegistryTokensMock(),
}));
// The backend client reads runtime config at module load, absent under
// vitest; `QueryErrorState` imports `BackendApiError` from it.
vi.mock("@api/backend/client", () => ({
  BackendApiError: class BackendApiError extends Error {
    status: number;
    constructor(status: number, message: string) {
      super(message);
      this.status = status;
    }
  },
}));

// Imported after the mocks above so the module picks them up.
import ProjectRegistryTokensTab from "@features/csm-projects/components/ProjectRegistryTokensTab";

const DAY_S = 24 * 60 * 60;

function token(overrides: Partial<RegistryToken>): RegistryToken {
  return { name: "token", disable: false, duration: 30, permissions: [], ...overrides };
}

function mockResult(overrides: Record<string, unknown>): void {
  useGetProjectRegistryTokensMock.mockReturnValue({
    data: { tokens: [], total: 0 },
    isLoading: false,
    isError: false,
    error: null,
    refetch: vi.fn(),
    ...overrides,
  });
}

function mockTokens(tokens: RegistryToken[]): void {
  mockResult({ data: { tokens, total: tokens.length } });
}

function rowFor(text: string): HTMLElement {
  return screen.getByText(text).closest("tr") as HTMLElement;
}

describe("ProjectRegistryTokensTab", () => {
  beforeEach(() => {
    useGetProjectRegistryTokensMock.mockReset();
  });

  it("shows loading skeleton rows and no count while loading", () => {
    mockResult({ data: undefined, isLoading: true });
    render(<ProjectRegistryTokensTab projectId="p1" />);
    expect(screen.queryByText(/No registry tokens/)).not.toBeInTheDocument();
    expect(screen.queryByText(/Showing/)).not.toBeInTheDocument();
    expect(screen.getAllByRole("columnheader")).toHaveLength(8);
  });

  it("shows the empty state", () => {
    mockTokens([]);
    render(<ProjectRegistryTokensTab projectId="p1" />);
    expect(screen.getByText("No registry tokens for this project.")).toBeInTheDocument();
    expect(screen.getByText("Showing 0 of 0 tokens")).toBeInTheDocument();
  });

  it("shows the backend's message on error and never the empty state", () => {
    mockResult({
      data: undefined,
      isError: true,
      error: new Error("Registry token listing is not configured."),
    });
    render(<ProjectRegistryTokensTab projectId="p1" />);
    // Once in the visible error state, once in the polite live region so a
    // screen reader announces the failure while focus stays on the filter.
    expect(screen.getAllByText("Registry token listing is not configured.")).toHaveLength(2);
    expect(screen.getByRole("status")).toHaveTextContent("Registry token listing is not configured.");
    expect(screen.queryByText("No registry tokens for this project.")).not.toBeInTheDocument();
    expect(screen.queryByText(/Showing/)).not.toBeInTheDocument();
  });

  it("announces a retry in the live region while a failed query refetches", () => {
    mockResult({
      data: undefined,
      isError: true,
      isFetching: true,
      error: new Error("Registry token listing is not configured."),
    });
    render(<ProjectRegistryTokensTab projectId="p1" />);
    expect(screen.getByRole("status")).toHaveTextContent("Retrying registry tokens.");
  });

  it("flips a token to Expired when its expiry passes while the tab stays open", () => {
    vi.useFakeTimers();
    try {
      vi.setSystemTime(new Date("2026-06-01T00:00:00Z"));
      const expiresAt = Math.floor(Date.now() / 1000) + 90;
      mockTokens([token({ id: 1, name: "soon-one", expiresAt })]);
      render(<ProjectRegistryTokensTab projectId="p1" />);
      expect(within(rowFor("soon-one")).getByText("Active")).toBeInTheDocument();
      act(() => {
        vi.advanceTimersByTime(120_000);
      });
      expect(within(rowFor("soon-one")).getByText("Expired")).toBeInTheDocument();
    } finally {
      vi.useRealTimers();
    }
  });

  it("renders tokens: unknown type as-is, disabled, expired, active and no-expiry", () => {
    mockTokens([
      token({
        id: 1,
        name: "disabled-one",
        tokenType: "Robot",
        disable: true,
        creationTime: "2026-01-01T00:00:00Z",
        expiresAt: 4102444800,
        createdBy: "jane.doe@example.com",
        createdFor: "svc-account@example.com",
        permissions: [{ namespace: "team-a" }, { namespace: "team-b" }],
      }),
      token({ id: 2, name: "expired-one", displayName: "Expired display", tokenType: "User", creationTime: "2026-02-01T00:00:00Z", expiresAt: 1000000000 }),
      token({ id: 3, name: "forever-one", tokenType: "Service", creationTime: "2026-03-01T00:00:00Z", expiresAt: -1 }),
      token({ id: 4, name: "future-one", creationTime: "2026-04-01T00:00:00Z", expiresAt: Math.floor(Date.now() / 1000) + 30 * DAY_S }),
    ]);
    render(<ProjectRegistryTokensTab projectId="p1" />);

    expect(screen.getByText("Showing 4 of 4 tokens")).toBeInTheDocument();

    const disabled = rowFor("disabled-one");
    expect(within(disabled).getByText("Robot")).toBeInTheDocument();
    expect(within(disabled).getByText("Disabled")).toBeInTheDocument();
    expect(within(disabled).getByText("team-a")).toBeInTheDocument();
    expect(within(disabled).getByText("team-b")).toBeInTheDocument();
    expect(within(disabled).getByText("jane.doe@example.com")).toBeInTheDocument();
    expect(within(disabled).getByText("svc-account@example.com")).toBeInTheDocument();

    const expired = rowFor("Expired display");
    expect(within(expired).getByText("Expired")).toBeInTheDocument();
    expect(within(expired).getByText("None")).toBeInTheDocument();

    const forever = rowFor("forever-one");
    expect(within(forever).getByText("No expiry")).toBeInTheDocument();
    expect(within(forever).getByText("Active")).toBeInTheDocument();

    expect(within(rowFor("future-one")).getByText("Active")).toBeInTheDocument();
  });

  it("lists newest created first", () => {
    mockTokens([
      token({ id: 1, name: "oldest", creationTime: "2026-01-01T00:00:00Z" }),
      token({ id: 2, name: "newest", creationTime: "2026-05-01T00:00:00Z" }),
      token({ id: 3, name: "middle", creationTime: "2026-03-01T00:00:00Z" }),
    ]);
    render(<ProjectRegistryTokensTab projectId="p1" />);
    const names = screen
      .getAllByRole("row")
      .slice(1)
      .map((r) => within(r).getAllByRole("cell")[0].textContent);
    expect(names).toEqual(["newest", "middle", "oldest"]);
  });

  it("filters by name, created for and created by, and updates the count", () => {
    mockTokens([
      token({ id: 1, name: "alpha", createdBy: "jane.doe@example.com" }),
      token({ id: 2, name: "beta", createdFor: "svc-account@example.com" }),
    ]);
    render(<ProjectRegistryTokensTab projectId="p1" />);
    const input = screen.getByLabelText("Filter tokens");

    fireEvent.change(input, { target: { value: "jane.doe" } });
    expect(screen.getByText("alpha")).toBeInTheDocument();
    expect(screen.queryByText("beta")).not.toBeInTheDocument();
    expect(screen.getByText("Showing 1 of 2 tokens")).toBeInTheDocument();

    fireEvent.change(input, { target: { value: "svc-account" } });
    expect(screen.getByText("beta")).toBeInTheDocument();
    expect(screen.queryByText("alpha")).not.toBeInTheDocument();

    fireEvent.change(input, { target: { value: "zzz" } });
    expect(screen.getByText("No registry tokens match the filter.")).toBeInTheDocument();
    expect(screen.getByText("Showing 0 of 2 tokens")).toBeInTheDocument();
  });

  it("offers no action buttons", () => {
    mockTokens([token({ id: 1, name: "alpha" })]);
    render(<ProjectRegistryTokensTab projectId="p1" />);
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
  });
});
