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
import { MemoryRouter } from "react-router";
import { beforeEach, describe, expect, it, vi } from "vitest";
import ProjectHub from "@features/project-hub/pages/ProjectHub";
import { TestProviders } from "@utils/test-utils/TestProviders";
import { ApiError } from "@utils/ApiError";

vi.mock("react-router", async (importOriginal) => {
  const actual = await importOriginal<typeof import("react-router")>();
  return { ...actual, useNavigate: () => vi.fn() };
});

vi.mock("@hooks/useLogger", () => ({
  useLogger: () => ({ debug: vi.fn(), error: vi.fn() }),
}));

vi.mock("@context/linear-loader/LoaderContext", () => ({
  useLoader: () => ({ showLoader: vi.fn(), hideLoader: vi.fn() }),
}));

vi.mock("@asgardeo/react", () => ({
  useAsgardeo: () => ({ isSignedIn: true, isLoading: false }),
}));

vi.mock("@api/useGetMetadata", () => ({
  default: () => ({ data: {}, isLoading: false }),
}));

const oneProject = {
  pages: [
    {
      projects: [
        {
          id: "p1",
          key: "PRJ",
          name: "Demo Project",
          createdOn: "2024-01-01",
          closureState: null,
        },
      ],
      totalRecords: 1,
    },
  ],
};

const projectsState = vi.hoisted(() => ({
  value: { data: undefined as unknown, isLoading: false },
}));

vi.mock("@api/useGetProjects", () => ({
  default: () => ({
    ...projectsState.value,
    isError: false,
    hasNextPage: false,
    fetchNextPage: vi.fn(),
    isFetchingNextPage: false,
  }),
  flattenProjectPages: (data: { pages: { projects: unknown[] }[] } | undefined) =>
    data?.pages.flatMap((p) => p.projects) ?? [],
  getTotalRecords: () => 1,
}));

const userDetailsState = vi.hoisted(() => ({
  value: { data: undefined, isLoading: false, isPending: false, isError: false, error: null } as {
    data: undefined;
    isLoading: boolean;
    isPending: boolean;
    isError: boolean;
    error: unknown;
  },
}));

vi.mock("@features/settings/api/useGetUserDetails", () => ({
  default: () => userDetailsState.value,
}));

vi.mock("@hooks/useDebouncedValue", () => ({
  useDebouncedValue: (value: string) => value,
}));

const idleUserDetails = {
  data: undefined,
  isLoading: false,
  isPending: false,
  isError: false,
  error: null,
};

describe("ProjectHub", () => {
  beforeEach(() => {
    projectsState.value = { data: oneProject, isLoading: false };
    userDetailsState.value = { ...idleUserDetails };
  });

  it("renders project hub title with count", () => {
    render(
      <TestProviders><MemoryRouter>
        <ProjectHub />
      </MemoryRouter></TestProviders>,
    );
    expect(screen.getByText("Your Projects (1)")).toBeInTheDocument();
  });

  it("shows the server error state, not the empty state, when user details fail", () => {
    userDetailsState.value = {
      data: undefined,
      isLoading: false,
      isPending: false,
      isError: true,
      error: new ApiError(500, "Internal Server Error", "boom", "corr-1"),
    };
    render(
      <TestProviders><MemoryRouter>
        <ProjectHub />
      </MemoryRouter></TestProviders>,
    );
    expect(screen.queryByText("No Projects Yet")).not.toBeInTheDocument();
    expect(screen.getByText("Something went wrong")).toBeInTheDocument();
    expect(screen.getByTestId("server-error-illustration")).toBeInTheDocument();
    expect(screen.getByText(/An internal server error prevented your projects from loading/)).toBeInTheDocument();
    expect(screen.getByText("support@choreolabs.com")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Try again" })).toBeInTheDocument();
    expect(screen.queryByAltText("500 server error illustration")).not.toBeInTheDocument();
  });

  it.each([
    ["is loading", { isLoading: true, isPending: true }],
    ["is pending but paused", { isLoading: false, isPending: true }],
  ])("shows the loading view, not the empty state, while user details %s", (_label, state) => {
    // The projects query is disabled until user details load: no data, not loading.
    projectsState.value = { data: undefined, isLoading: false };
    userDetailsState.value = { ...idleUserDetails, ...state };
    render(
      <TestProviders><MemoryRouter>
        <ProjectHub />
      </MemoryRouter></TestProviders>,
    );
    expect(screen.queryByText("No Projects Yet")).not.toBeInTheDocument();
    expect(screen.getByText("Loading...")).toBeInTheDocument();
  });
});
