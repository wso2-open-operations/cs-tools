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
import { MemoryRouter, Route, Routes } from "react-router";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "@utils/ApiError";
import ProjectGuard from "@layouts/ProjectGuard";
import { ErrorPageProvider } from "@context/error-page/ErrorPageContext";
import LoggerProvider from "@context/logger/LoggerProvider";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";

const mockUseGetProjectDetails = vi.fn();

vi.mock("@api/useGetProjectDetails", () => ({
  default: () => mockUseGetProjectDetails(),
}));

const mockUseGetUserDetails = vi.fn();

vi.mock("@features/settings/api/useGetUserDetails", () => ({
  default: () => mockUseGetUserDetails(),
}));

vi.mock("@components/error/ErrorRecoveryAction", () => ({
  default: () => <button type="button">Recovery action</button>,
}));

vi.mock("react-router", async (importOriginal) => {
  const actual = await importOriginal<typeof import("react-router")>();
  return {
    ...actual,
    Outlet: () => <div data-testid="outlet">Child route</div>,
  };
});

describe("ProjectGuard", () => {
  beforeEach(() => {
    mockUseGetUserDetails.mockReturnValue({ data: undefined });
  });

  const renderGuard = (): void => {
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(
      <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={["/projects/proj/dashboard"]}>
        <LoggerProvider config={{ level: "ERROR", prefix: "Test" }}>
        <ErrorPageProvider>
          <Routes>
            <Route path="/projects/:projectId/*" element={<ProjectGuard />} />
          </Routes>
        </ErrorPageProvider>
        </LoggerProvider>
      </MemoryRouter>
      </QueryClientProvider>,
    );
  };

  it("tells an internal user a 404 project is one they are not a contact of", () => {
    mockUseGetUserDetails.mockReturnValue({ data: { contactProjectIds: [] } });
    mockUseGetProjectDetails.mockReturnValue({
      data: undefined,
      error: new ApiError(404, "Not Found", "project not found"),
      isLoading: false,
    });
    renderGuard();
    expect(screen.getByText(/not a contact of this project/i)).toBeInTheDocument();
    expect(screen.getByText(/use the CSM Portal/i)).toBeInTheDocument();
  });

  it("shows the server error state, not the 500 illustration, when project details fail with a 5xx", () => {
    mockUseGetProjectDetails.mockReturnValue({
      data: undefined,
      error: new ApiError(500, "Internal Server Error", "boom", "corr-1"),
      isLoading: false,
      refetch: vi.fn(),
    });
    renderGuard();
    expect(screen.getByText("Something went wrong")).toBeInTheDocument();
    expect(screen.getByText(/prevented this project from loading/i)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Try again" })).toBeInTheDocument();
    expect(screen.queryByAltText("500 server error illustration")).not.toBeInTheDocument();
  });

  it("keeps the existing error page for a non-5xx failure", () => {
    mockUseGetProjectDetails.mockReturnValue({
      data: undefined,
      error: new ApiError(429, "Too Many Requests", "slow down"),
      isLoading: false,
      refetch: vi.fn(),
    });
    renderGuard();
    expect(screen.queryByText(/internal server error/i)).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Try again" })).not.toBeInTheDocument();
  });

  it("keeps the generic message for a customer on a 404 project", () => {
    mockUseGetProjectDetails.mockReturnValue({
      data: undefined,
      error: new ApiError(404, "Not Found", "project not found"),
      isLoading: false,
    });
    renderGuard();
    expect(screen.queryByText(/CSM Portal/i)).not.toBeInTheDocument();
  });

  it("renders outlet when project loads successfully and is active", () => {
    mockUseGetProjectDetails.mockReturnValue({
      data: { id: "proj", name: "Project", closureState: "Active" },
      error: null,
      isLoading: false,
    });

    render(
      <MemoryRouter initialEntries={["/projects/proj/dashboard"]}>
        <ErrorPageProvider>
          <Routes>
            <Route path="/projects/:projectId/*" element={<ProjectGuard />} />
          </Routes>
        </ErrorPageProvider>
      </MemoryRouter>,
    );
    expect(screen.getByTestId("outlet")).toBeInTheDocument();
  });

  it("renders ProjectSuspendedNoticePage when closureState is Suspended", () => {
    mockUseGetProjectDetails.mockReturnValue({
      data: { id: "proj", name: "Project", closureState: "Suspended" },
      error: null,
      isLoading: false,
    });

    render(
      <MemoryRouter initialEntries={["/projects/proj/dashboard"]}>
        <ErrorPageProvider>
          <Routes>
            <Route path="/projects/:projectId/*" element={<ProjectGuard />} />
          </Routes>
        </ErrorPageProvider>
      </MemoryRouter>,
    );
    expect(screen.queryByTestId("outlet")).not.toBeInTheDocument();
    expect(screen.getByText(/Project Suspension Notice/i)).toBeInTheDocument();
  });

  it("renders ProjectSuspendedNoticePage when closureState is lowercase suspended", () => {
    mockUseGetProjectDetails.mockReturnValue({
      data: { id: "proj", name: "Project", closureState: "suspended" },
      error: null,
      isLoading: false,
    });

    render(
      <MemoryRouter initialEntries={["/projects/proj/dashboard"]}>
        <ErrorPageProvider>
          <Routes>
            <Route path="/projects/:projectId/*" element={<ProjectGuard />} />
          </Routes>
        </ErrorPageProvider>
      </MemoryRouter>,
    );
    expect(screen.queryByTestId("outlet")).not.toBeInTheDocument();
    expect(screen.getByText(/Project Suspension Notice/i)).toBeInTheDocument();
  });

  // A lapsed contract used to render the suspension notice, locking the customer
  // out of the project the moment it expired. Per customer request an expired
  // project now behaves exactly like an active one.
  it("renders outlet when the project contract has ended (past endDate)", () => {
    mockUseGetProjectDetails.mockReturnValue({
      data: {
        id: "proj",
        name: "MC test",
        closureState: "Open",
        endDate: "2026-04-26",
      },
      error: null,
      isLoading: false,
    });

    render(
      <MemoryRouter initialEntries={["/projects/proj/dashboard"]}>
        <ErrorPageProvider>
          <Routes>
            <Route path="/projects/:projectId/*" element={<ProjectGuard />} />
          </Routes>
        </ErrorPageProvider>
      </MemoryRouter>,
    );
    expect(screen.getByTestId("outlet")).toBeInTheDocument();
    expect(screen.queryByText(/Project Suspension Notice/i)).not.toBeInTheDocument();
  });

  it("renders outlet when endDate is in the future", () => {
    mockUseGetProjectDetails.mockReturnValue({
      data: {
        id: "proj",
        name: "Active Project",
        closureState: "Open",
        endDate: "2099-12-31",
      },
      error: null,
      isLoading: false,
    });

    render(
      <MemoryRouter initialEntries={["/projects/proj/dashboard"]}>
        <ErrorPageProvider>
          <Routes>
            <Route path="/projects/:projectId/*" element={<ProjectGuard />} />
          </Routes>
        </ErrorPageProvider>
      </MemoryRouter>,
    );
    expect(screen.getByTestId("outlet")).toBeInTheDocument();
  });

  describe("error copy", () => {
    const renderGuard = () =>
      render(
        <MemoryRouter initialEntries={["/projects/proj/dashboard"]}>
          <ErrorPageProvider>
            <Routes>
              <Route path="/projects/:projectId/*" element={<ProjectGuard />} />
            </Routes>
          </ErrorPageProvider>
        </MemoryRouter>,
      );

    it.each([
      [403, "Forbidden"],
      [404, "Not Found"],
    ])("shows access copy and a recovery action for %i", (status, text) => {
      mockUseGetProjectDetails.mockReturnValue({
        data: undefined,
        error: new ApiError(status, text, "backend reason that must not leak"),
        isLoading: false,
      });
      renderGuard();

      expect(
        screen.getByText("You don't have access to this project, or it doesn't exist."),
      ).toBeInTheDocument();
      expect(screen.queryByText(/try again later/i)).not.toBeInTheDocument();
      expect(screen.queryByText(/backend reason/)).not.toBeInTheDocument();
      expect(screen.getByRole("button", { name: "Recovery action" })).toBeInTheDocument();
    });
  });
});
