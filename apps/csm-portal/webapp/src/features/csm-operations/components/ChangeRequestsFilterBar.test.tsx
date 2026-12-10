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
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { beforeEach, describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";
import type { ReactNode } from "react";
import ChangeRequestsFilterBar from "@features/csm-operations/components/ChangeRequestsFilterBar";
import { DEFAULT_CR_FILTERS } from "@features/csm-operations/utils/changeRequests";
import { useTeams } from "@features/csm-dashboard/api/useTeams";

const postMock = vi.fn();
const authFetchMock = vi.fn();

vi.mock("@hooks/useAuthApiClient", () => ({
  useAuthApiClient: () => authFetchMock,
}));

vi.mock("@api/backend/client", () => ({
  useBackendApi: () => ({ post: postMock, get: vi.fn() }),
}));

vi.mock("@config/apiConfig", () => ({
  apiConfig: { backendUrl: "https://example.test" },
}));

// Mocked directly (same approach as `CasesFilterBar.test.tsx` mocking
// `useSearchTags`) so tests don't have to drive the real SRE-team network
// query — this bar's own control, unrelated to the project filter under test.
vi.mock("@api/useSearchGroups", () => ({
  useSearchGroups: () => ({ data: [], isFetching: false, isError: false }),
}));
vi.mock("@features/csm-cases/api/useUserSearch", () => ({
  useInfiniteUserSearch: () => ({
    users: [],
    isFetching: false,
    isError: false,
    hasNextPage: false,
    fetchNextPage: () => {},
    isFetchingNextPage: false,
  }),
}));
vi.mock("@features/csm-dashboard/api/useTeams", () => ({
  useTeams: vi.fn(),
}));
vi.mock("@features/saved-filter-views/useSavedFilterViews", () => ({
  useSavedFilterViews: () => ({
    views: [],
    isLoading: false,
    saveFilterView: vi.fn(),
    deleteFilterView: vi.fn(),
    moveFilterView: vi.fn(),
  }),
}));
const mockedUseTeams = vi.mocked(useTeams);

beforeEach(() => {
  authFetchMock.mockReset();
  authFetchMock.mockResolvedValue({ ok: false, status: 404, statusText: "Not Found", text: async () => "" });
  postMock.mockReset();
  postMock.mockResolvedValue({ projects: [] });
  mockedUseTeams.mockReturnValue({
    data: [],
    isLoading: false,
    isError: false,
  } as unknown as ReturnType<typeof useTeams>);
});

function renderBar(
  filters = DEFAULT_CR_FILTERS,
  onChange = vi.fn(),
): { onChange: ReturnType<typeof vi.fn> } {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  render(
    (
      <QueryClientProvider client={queryClient}>
        <ChangeRequestsFilterBar
          filters={filters}
          onChange={onChange}
          onReset={() => {}}
          isFiltersOpen
          onFiltersToggle={() => {}}
        />
      </QueryClientProvider>
    ) as ReactNode,
  );
  return { onChange };
}

describe("ChangeRequestsFilterBar — Project filter", () => {
  it("renders a Project control alongside the existing filters", () => {
    renderBar();
    expect(screen.getByRole("combobox", { name: "Project" })).toBeInTheDocument();
    expect(screen.getByRole("combobox", { name: "State" })).toBeInTheDocument();
    expect(screen.getByRole("combobox", { name: "Impact" })).toBeInTheDocument();
  });

  it("shows the selected project count in the active-filters badge", () => {
    renderBar({ ...DEFAULT_CR_FILTERS, projectIds: ["proj-1"] });
    expect(screen.getByRole("button", { name: "Filters (1)" })).toBeInTheDocument();
  });

  it("shows a Clear filters action once a project is selected", () => {
    renderBar({ ...DEFAULT_CR_FILTERS, projectIds: ["proj-1"] });
    expect(screen.getByRole("button", { name: /Clear filters/i })).toBeInTheDocument();
  });
});

describe("ChangeRequestsFilterBar — restored Project filter", () => {
  it("shows a project restored from the URL by name, not id, without searching for it", async () => {
    const id = "00000000-0000-0000-0000-000000000000";
    authFetchMock.mockImplementation(async (url: string) =>
      url.endsWith(`/projects/${id}`)
        ? { ok: true, status: 200, json: async () => ({ id, name: "Acme Corp" }) }
        : { ok: false, status: 404, statusText: "Not Found", text: async () => "" },
    );
    renderBar({ ...DEFAULT_CR_FILTERS, projectIds: [id] });
    expect(await screen.findByText("Acme Corp")).toBeInTheDocument();
    expect(screen.queryByText(id)).not.toBeInTheDocument();
  });
});

describe("ChangeRequestsFilterBar — field order", () => {
  it("groups Closed from and Closed to together, after Project", () => {
    // Reported live: Closed from/to used to sit apart (Closed from ending
    // row 1, Project + Closed to on row 2) — moved so Project follows SRE
    // Team and the two closed-date fields are adjacent on row 2.
    const { container } = render(
      (
        <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
          <ChangeRequestsFilterBar
            filters={DEFAULT_CR_FILTERS}
            onChange={vi.fn()}
            onReset={() => {}}
            isFiltersOpen
            onFiltersToggle={() => {}}
          />
        </QueryClientProvider>
      ) as ReactNode,
    );
    const html = container.innerHTML;
    const sreTeamIdx = html.indexOf("SRE Team");
    const projectIdx = html.indexOf(">Project<");
    const closedFromIdx = html.indexOf("Closed from");
    const closedToIdx = html.indexOf("Closed to");
    expect(sreTeamIdx).toBeLessThan(projectIdx);
    expect(projectIdx).toBeLessThan(closedFromIdx);
    expect(closedFromIdx).toBeLessThan(closedToIdx);
  });
});
