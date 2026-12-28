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

import { render, screen, waitFor, fireEvent } from "@testing-library/react";
import { describe, expect, it, vi, beforeEach } from "vitest";
import CasesTable from "@features/dashboard/components/cases-table/CasesTable";
import { useGetProjectCasesPage } from "@api/useGetProjectCasesPage";
import useGetProjectFilters from "@api/useGetProjectFilters";
import { ThemeProvider, createTheme } from "@wso2/oxygen-ui";

const mockNavigate = vi.fn();

// Mock dependencies
vi.mock("react-router", () => ({
  useNavigate: () => mockNavigate,
  useLocation: () => ({ pathname: "/projects/p1/dashboard", state: null }),
}));

vi.mock("@api/useGetProjectCasesPage");
vi.mock("@api/useGetProjectFilters");
vi.mock("@api/useGetProjectCases", () => ({
  default: () => ({
    data: undefined,
    isLoading: false,
    isError: false,
    hasNextPage: false,
    isFetchingNextPage: false,
    fetchNextPage: vi.fn(),
  }),
}));
vi.mock("@api/usePostProjectDeploymentsSearch", () => ({
  usePostProjectDeploymentsSearchInfinite: () => ({
    data: undefined,
    isLoading: false,
    hasNextPage: false,
    isFetchingNextPage: false,
    fetchNextPage: vi.fn(),
  }),
}));
vi.mock("@api/usePostProjectDeploymentsSearch", () => ({
  usePostProjectDeploymentsSearchInfinite: () => ({
    data: undefined,
    isLoading: false,
    hasNextPage: false,
    isFetchingNextPage: false,
    fetchNextPage: vi.fn(),
  }),
}));

// Mutable so a test can report the contacts as still loading.
const mockContactsState = { isLoading: false };
vi.mock("@features/settings/api/useGetProjectContacts", () => ({
  default: () => ({ data: [], isLoading: mockContactsState.isLoading }),
}));

vi.mock("@asgardeo/react", () => ({
  useAsgardeo: () => ({
    isLoading: false,
    isSignedIn: true,
  }),
}));


vi.mock("@hooks/useLogger", () => ({
  useLogger: () => ({
    debug: vi.fn(),
    error: vi.fn(),
  }),
}));

vi.mock("@wso2/oxygen-ui", async (importOriginal) => {
  const actual = (await importOriginal()) as any;
  return {
    ...actual,
    ListingTable: {
      ...actual.ListingTable,
      Container: ({ children }: any) => <div>{children}</div>,
    },
  };
});

// The header toggles the filter panel with onFilterToggle; once any filter has a
// value the same control clears all filters instead of opening the panel.
vi.mock("../CasesTableHeader", () => ({
  default: ({
    activeFiltersCount,
    isFiltersOpen,
    onFilterToggle,
  }: any) => (
    <div data-testid="cases-table-header">
      <span data-testid="active-filters-count">{activeFiltersCount}</span>
      <span data-testid="filters-open">{String(isFiltersOpen)}</span>
      <button onClick={onFilterToggle} data-testid="filter-button">
        Filter
      </button>
    </div>
  ),
}));

// The inline filter panel; each field is listed with its loading flag, and a
// button sets the status filter the way picking an option would.
vi.mock("../CasesFilters", () => ({
  default: ({
    filterFields,
    onFilterChange,
  }: {
    filterFields: { id: string; isLoading?: boolean }[];
    onFilterChange: (field: string, value: string[]) => void;
  }) => (
    <div data-testid="cases-filters">
      {filterFields.map((field) => (
        <span
          key={field.id}
          data-testid={`filter-field-${field.id}`}
          data-loading={String(Boolean(field.isLoading))}
        />
      ))}
      <button onClick={() => onFilterChange("statusIds", ["1"])}>
        Pick status 1
      </button>
    </div>
  ),
}));

vi.mock("../CasesList", () => ({
  default: ({
    data,
    onPageChange,
    onRowsPerPageChange,
    onCaseClick,
  }: any) => (
    <div data-testid="cases-list">
      <span data-testid="case-count">{data?.cases.length || 0}</span>
      <span data-testid="total-records">{data?.totalRecords || 0}</span>
      <button onClick={() => onPageChange(null, 2)}>Change Page</button>
      <button onClick={() => onRowsPerPageChange({ target: { value: "25" } })}>
        Change Rows
      </button>
      {onCaseClick && (
        <button
          onClick={() => onCaseClick({ id: "case-1", title: "Case 1" })}
          data-testid="case-title-click"
        >
          Case 1
        </button>
      )}
    </div>
  ),
}));

describe("CasesTable", () => {
  const theme = createTheme();
  const mockProjectId = "proj-123";
  const mockUseGetProjectCasesPage = vi.mocked(useGetProjectCasesPage);
  const mockUseGetCasesFilters = vi.mocked(useGetProjectFilters);

  beforeEach(() => {
    vi.clearAllMocks();
    mockUseGetProjectCasesPage.mockReturnValue({
      data: { cases: [], totalRecords: 0, offset: 0, limit: 10 },
      isFetching: false,
      isError: false,
    } as unknown as ReturnType<typeof useGetProjectCasesPage>);
    mockUseGetCasesFilters.mockReturnValue({
      data: undefined,
      isFetching: false,
      isError: false,
    } as unknown as ReturnType<typeof useGetProjectFilters>);
  });

  it("should render correctly", () => {
    render(
      <ThemeProvider theme={theme}>
        <CasesTable projectId={mockProjectId} />
      </ThemeProvider>,
    );

    expect(screen.getByTestId("cases-table-header")).toBeInTheDocument();
    expect(screen.getByTestId("cases-list")).toBeInTheDocument();
    expect(mockUseGetProjectCasesPage).toHaveBeenCalledWith(
      mockProjectId,
      expect.objectContaining({
        sortBy: { field: "updatedOn", order: "desc" },
      }),
      expect.any(Number),
      expect.any(Number),
      expect.objectContaining({ enabled: true }),
    );
  });

  // The filters now open as an inline panel (CasesFilters) toggled from the
  // header, not as a popover; the name is kept so the test stays traceable.
  it("should open and close filter popover", () => {
    render(
      <ThemeProvider theme={theme}>
        <CasesTable projectId={mockProjectId} />
      </ThemeProvider>,
    );

    expect(screen.queryByTestId("cases-filters")).toBeNull();

    // Open filters
    fireEvent.click(screen.getByTestId("filter-button"));
    expect(screen.getByTestId("cases-filters")).toBeInTheDocument();
    expect(screen.getByTestId("filters-open")).toHaveTextContent("true");

    // Close filters
    fireEvent.click(screen.getByTestId("filter-button"));
    expect(screen.queryByTestId("cases-filters")).toBeNull();
  });

  // Filters are now chosen in the inline panel, not confirmed with a Search button.
  it("should update filters and fetch data when searching", async () => {
    mockUseGetProjectCasesPage.mockReturnValue({
      data: {
        cases: [
          { id: "1", status: { id: "1" }, severity: { id: "2" } } as never,
          { id: "2", status: { id: "2" }, severity: { id: "2" } } as never,
        ],
        totalRecords: 2,
        offset: 0,
        limit: 10,
      },
      isFetching: false,
      isError: false,
    } as unknown as ReturnType<typeof useGetProjectCasesPage>);

    render(
      <ThemeProvider theme={theme}>
        <CasesTable projectId={mockProjectId} />
      </ThemeProvider>,
    );

    // Open filters and pick a status
    fireEvent.click(screen.getByTestId("filter-button"));
    fireEvent.click(screen.getByText("Pick status 1"));

    await waitFor(() => {
      const [, request] = mockUseGetProjectCasesPage.mock.calls.at(-1)!;
      expect((request as { filters: { statusIds: number[] } }).filters.statusIds).toEqual([1]);
      expect(screen.getByTestId("active-filters-count")).toHaveTextContent("1");
      expect(screen.getByTestId("case-count")).toHaveTextContent("2");
      expect(screen.getByTestId("total-records")).toHaveTextContent("2");
    });
  });

  it("should show 0 total records when no cases match filter", async () => {
    mockUseGetProjectCasesPage.mockReturnValue({
      data: {
        cases: [],
        totalRecords: 0,
        offset: 0,
        limit: 10,
      },
      isFetching: false,
      isError: false,
    } as unknown as ReturnType<typeof useGetProjectCasesPage>);

    render(
      <ThemeProvider theme={theme}>
        <CasesTable projectId={mockProjectId} />
      </ThemeProvider>,
    );

    await waitFor(() => {
      expect(screen.getByTestId("case-count")).toHaveTextContent("0");
      expect(screen.getByTestId("total-records")).toHaveTextContent("0");
    });
  });

  it("should handle page changes", async () => {
    render(
      <ThemeProvider theme={theme}>
        <CasesTable projectId={mockProjectId} />
      </ThemeProvider>,
    );

    fireEvent.click(screen.getByText("Change Page"));

    await waitFor(() => {
      const calls = mockUseGetProjectCasesPage.mock.calls;
      const lastCall = calls[calls.length - 1];
      const rowsPerPage = 5;
      expect(lastCall[2]).toBe(2 * rowsPerPage); // offset for page 2
      expect(lastCall[3]).toBe(rowsPerPage); // limit
    });
  });

  it("should handle rows per page changes", async () => {
    render(
      <ThemeProvider theme={theme}>
        <CasesTable projectId={mockProjectId} />
      </ThemeProvider>,
    );

    fireEvent.click(screen.getByText("Change Rows"));

    await waitFor(() => {
      const calls = mockUseGetProjectCasesPage.mock.calls;
      const lastCall = calls[calls.length - 1];
      expect(lastCall[2]).toBe(0); // offset (page reset to 0)
      expect(lastCall[3]).toBe(25); // new rows per page
    });
  });

  // Filters are removed from the header control: once a filter has a value it
  // clears them all instead of opening the panel.
  it("should handle remove filter", async () => {
    mockUseGetProjectCasesPage.mockReturnValue({
      data: {
        cases: [{ id: "1", status: { id: "1" } }] as never[],
        totalRecords: 1,
        offset: 0,
        limit: 10,
      },
      isFetching: false,
      isError: false,
    } as unknown as ReturnType<typeof useGetProjectCasesPage>);

    render(
      <ThemeProvider theme={theme}>
        <CasesTable projectId={mockProjectId} />
      </ThemeProvider>,
    );

    const lastRequest = () =>
      mockUseGetProjectCasesPage.mock.calls.at(-1)![1] as {
        filters: { statusIds: number[] };
      };
    const defaultStatusIds = lastRequest().filters.statusIds;

    // Filter by status "1"
    fireEvent.click(await screen.findByTestId("filter-button"));
    fireEvent.click(screen.getByText("Pick status 1"));

    await waitFor(() => {
      expect(screen.getByTestId("active-filters-count")).toHaveTextContent("1");
      expect(lastRequest().filters.statusIds).toEqual([1]);
      expect(screen.getByTestId("case-count")).toHaveTextContent("1");
    });

    // Remove the filter
    fireEvent.click(screen.getByTestId("filter-button"));

    await waitFor(() => {
      expect(screen.getByTestId("active-filters-count")).toHaveTextContent("0");
      expect(lastRequest().filters.statusIds).toEqual(defaultStatusIds);
      expect(screen.getByTestId("case-count")).toHaveTextContent("1");
    });
  });

  it("should navigate to case details when onCaseClick is triggered from list", () => {
    render(
      <ThemeProvider theme={theme}>
        <CasesTable projectId={mockProjectId} />
      </ThemeProvider>,
    );

    const caseTitleButton = screen.getByTestId("case-title-click");
    fireEvent.click(caseTitleButton);

    // useModifierAwareNavigate forwards the (absent) navigate options as well.
    expect(mockNavigate).toHaveBeenCalledWith(
      `/projects/${mockProjectId}/support/cases/case-1`,
      undefined,
    );
  });

  // There is no popover to receive the filter metadata's loading/error state any
  // more; the one loading flag the inline panel still takes is the Created By
  // field's, from the project contacts query.
  it("should propagate the contacts loading state to the Created By filter", () => {
    mockContactsState.isLoading = true;
    try {
      render(
        <ThemeProvider theme={theme}>
          <CasesTable projectId={mockProjectId} />
        </ThemeProvider>,
      );

      fireEvent.click(screen.getByTestId("filter-button"));

      expect(screen.getByTestId("filter-field-createdBy")).toHaveAttribute(
        "data-loading",
        "true",
      );
      expect(screen.getByTestId("filter-field-statusIds")).toHaveAttribute(
        "data-loading",
        "false",
      );
    } finally {
      mockContactsState.isLoading = false;
    }
  });
});
