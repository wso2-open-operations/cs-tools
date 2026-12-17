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

import type { JSX, ReactElement } from "react";
import { fireEvent, render as rtlRender, screen, waitFor, within } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { describe, expect, it, vi, beforeEach } from "vitest";
import { MemoryRouter, Route, Routes, useLocation } from "react-router";
import "@testing-library/jest-dom/vitest";
import IncidentsTab from "@features/csm-operations/components/IncidentsTab";
import { useSearchIncidents } from "@features/csm-operations/api/useSearchIncidents";
import type { BeIncident } from "@api/backend/types";

// The bulk actions' requests, and whether the signed-in user may write.
const { apiMock, access } = vi.hoisted(() => ({
  apiMock: { post: vi.fn(), get: vi.fn(), patch: vi.fn() },
  access: { canWrite: false, canAssignIncidentToSelf: false },
}));

// The backend client reads runtime config at module load, which isn't present
// under vitest (same approach as ChangeRequestsTab.test.tsx).
vi.mock("@api/backend/client", () => ({
  BackendApiError: class BackendApiError extends Error {
    status: number;
    constructor(status: number, message: string) {
      super(message);
      this.status = status;
    }
  },
  useBackendApi: () => apiMock,
}));
vi.mock("@context/current-user/usePortalAccess", () => ({
  usePortalAccess: () => ({ canWrite: access.canWrite, canAssignIncidentToSelf: access.canAssignIncidentToSelf }),
}));
// The bulk edit dialog's pickers.
vi.mock("@api/useSearchUsersByName", () => ({
  useSearchInternalUsersByName: () => ({
    data: [{ id: "user-7", name: "Wanda Watcher", email: "wanda@example.test" }],
    isFetching: false,
    isError: false,
  }),
}));
const { noResults } = vi.hoisted(() => ({ noResults: () => ({ data: [], isFetching: false, isError: false }) }));
vi.mock("@api/useSearchServiceOfferings", () => ({ useSearchServiceOfferings: noResults }));
vi.mock("@api/useSearchConfigurationItems", () => ({ useSearchConfigurationItems: noResults }));
vi.mock("@features/csm-operations/api/useSearchIncidentsForSelect", () => ({ useSearchIncidentsExcludingIds: noResults }));
vi.mock("@features/csm-operations/api/useSearchChangeRequestsForSelect", () => ({ useSearchChangeRequestsForSelect: noResults }));
vi.mock("@features/csm-operations/api/useSearchProblemsForSelect", () => ({ useSearchProblemsForSelect: noResults }));
vi.mock("@api/useSearchGroups", () => ({
  useSearchGroups: () => ({ data: [], isFetching: false, isError: false }),
  useSearchIncidentExtraGroups: () => ({ data: [], isFetching: false, isError: false }),
}));
vi.mock("@api/useSearchItServices", () => ({
  useSearchItServices: () => ({ data: [], isFetching: false, isError: false }),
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

vi.mock("@features/csm-operations/api/useSearchIncidents", () => ({
  useSearchIncidents: vi.fn(),
}));

// Only the column picker's storage key derives from the signed-in user.
vi.mock("@context/current-user/CurrentUserContext", () => ({
  useCurrentUser: () => ({ user: { id: "user-1" }, isLoading: false, isError: false }),
}));
vi.mock("@hooks/useIdTokenClaims", () => ({
  useIdTokenClaims: () => ({ email: "user@example.test" }),
}));

// The real export menu needs an `ErrorBannerProvider` ancestor this test
// doesn't set up (same approach as ChangeRequestsTab.test.tsx); it has its own test.
const exportProps = vi.hoisted(() => ({
  current: undefined as undefined | { header: string[]; toRow: (row: never) => string[] },
}));
vi.mock("@components/FilteredExportMenu", () => ({
  default: (props: { title: string; header: string[]; toRow: (row: never) => string[] }) => {
    exportProps.current = props;
    return <div>Export {props.title}</div>;
  },
}));

const mockedUseSearch = vi.mocked(useSearchIncidents);
// The picker lists every column: the original seven, shown by default, and
// the seven optional ones.
const INCIDENT_COLUMN_COUNT = 15;

let queryClient: QueryClient;

function render(ui: ReactElement): ReturnType<typeof rtlRender> {
  queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return rtlRender(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter>{ui}</MemoryRouter>
    </QueryClientProvider>,
  );
}

const INCIDENT: BeIncident = {
  id: "inc-1",
  number: "INC0000001",
  openedOn: "2026-07-01T00:00:00Z",
  subject: "Cluster degraded",
  caller: { id: "user-3", name: "Caller Person" },
  priority: "HIGH",
  state: "IN_PROGRESS",
  category: "SERVICE_INTERRUPTION",
  parent: { id: "inc-0", name: "INC0000000" },
  assignmentGroup: { id: "team-1", name: "Platform CRE" },
  assignedTo: { id: "user-2", name: "Jane Doe" },
  service: { id: "svc-1", name: "Choreo" },
  createdOn: "2026-06-30T00:00:00Z",
  createdBy: "system",
  updatedOn: "2026-07-02T00:00:00Z",
  updatedBy: "jane.doe",
};

function mockResult(overrides: Partial<ReturnType<typeof useSearchIncidents>>): void {
  mockedUseSearch.mockReturnValue({
    data: undefined,
    isLoading: false,
    isFetching: false,
    isError: false,
    error: null,
    refetch: vi.fn(),
    dataUpdatedAt: 0,
    ...overrides,
  } as unknown as ReturnType<typeof useSearchIncidents>);
}

beforeEach(() => {
  mockedUseSearch.mockReset();
  apiMock.patch.mockReset();
  apiMock.get.mockReset();
  access.canWrite = false;
  access.canAssignIncidentToSelf = false;
  window.localStorage?.clear();
});

describe("IncidentsTab — list states", () => {
  it("renders a row from the search result with only the original seven columns visible", () => {
    mockResult({ data: { incidents: [INCIDENT], total: 1, limit: 20, offset: 0 } });
    render(<IncidentsTab />);

    expect(screen.getByText("INC0000001")).toBeInTheDocument();
    expect(screen.getByText("Cluster degraded")).toBeInTheDocument();
    expect(screen.getByText("Caller Person")).toBeInTheDocument();
    // The optional columns are hidden by default.
    expect(screen.queryByRole("columnheader", { name: "Category" })).not.toBeInTheDocument();
    expect(screen.queryByRole("columnheader", { name: "Assignment group" })).not.toBeInTheDocument();
  });

  it("marks a smart incident with a Smart badge, and no other row", () => {
    mockResult({
      data: {
        incidents: [{ ...INCIDENT, smart: true }, { ...INCIDENT, id: "inc-9", number: "INC0000009" }],
        total: 2,
        limit: 20,
        offset: 0,
      },
    });
    render(<IncidentsTab />);
    expect(screen.getAllByText("Smart")).toHaveLength(1);
    expect(screen.getByText("Smart").closest("tr")).toHaveTextContent("INC0000001");
  });

  it("shows the empty state when there are no incidents", () => {
    mockResult({ data: { incidents: [], total: 0, limit: 20, offset: 0 } });
    render(<IncidentsTab />);
    expect(screen.getByText(/no incidents found/i)).toBeInTheDocument();
  });
});

/** Toggles a column by its label in the picker (the row's text is its own button). */
function toggleColumn(label: string): void {
  fireEvent.click(
    within(screen.getByRole("list", { name: "Customise incident columns" })).getByText(label),
  );
}

describe("IncidentsTab — customise columns", () => {
  it("offers every column in the picker, the original seven included", () => {
    mockResult({ data: { incidents: [INCIDENT], total: 1, limit: 20, offset: 0 } });
    render(<IncidentsTab />);

    fireEvent.click(screen.getByRole("button", { name: "Customise incident columns" }));

    const list = within(screen.getByRole("list", { name: "Customise incident columns" }));
    for (const label of [
      "Number",
      "Subject",
      "Caller",
      "State",
      "Priority",
      "Service",
      "Category",
      "Assignment group",
      "Assigned to",
      "Parent",
      "Created by",
      "Updated by",
      "Created",
      "Opened",
      "Updated",
    ]) {
      // Scoped to the picker: the filter bar has a "Category" field too.
      expect(list.getByText(label)).toBeInTheDocument();
    }
    expect(list.getAllByRole("checkbox")).toHaveLength(INCIDENT_COLUMN_COUNT);
  });

  it("hides a default column when unchecked", () => {
    mockResult({ data: { incidents: [INCIDENT], total: 1, limit: 20, offset: 0 } });
    render(<IncidentsTab />);
    expect(screen.getByRole("columnheader", { name: "Caller" })).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Customise incident columns" }));
    toggleColumn("Caller");

    expect(screen.queryByRole("columnheader", { name: "Caller", hidden: true })).not.toBeInTheDocument();
    expect(screen.queryByText("Caller Person")).not.toBeInTheDocument();
    // The others stay.
    expect(screen.getByRole("columnheader", { name: "Number", hidden: true })).toBeInTheDocument();
    expect(screen.getByText("Cluster degraded")).toBeInTheDocument();
  });

  it("adds the Category column when checked, and it renders the row's category", () => {
    mockResult({ data: { incidents: [INCIDENT], total: 1, limit: 20, offset: 0 } });
    render(<IncidentsTab />);

    fireEvent.click(screen.getByRole("button", { name: "Customise incident columns" }));
    toggleColumn("Category");

    expect(screen.getByRole("columnheader", { name: "Category", hidden: true })).toBeInTheDocument();
    expect(screen.getByText("SERVICE_INTERRUPTION")).toBeInTheDocument();
  });

  it("adds the Assigned to column, falling back to Unassigned when no one is assigned", () => {
    mockResult({
      data: { incidents: [{ ...INCIDENT, assignedTo: null }], total: 1, limit: 20, offset: 0 },
    });
    render(<IncidentsTab />);

    fireEvent.click(screen.getByRole("button", { name: "Customise incident columns" }));
    toggleColumn("Assigned to");

    expect(screen.getByText("Unassigned")).toBeInTheDocument();
  });

  it("adds the Service column, and shows a dash for an incident without a service", () => {
    mockResult({
      data: {
        incidents: [INCIDENT, { ...INCIDENT, id: "inc-2", number: "INC0000002", service: null }],
        total: 2,
        limit: 20,
        offset: 0,
      },
    });
    render(<IncidentsTab />);
    // Hidden until chosen, like the other optional columns.
    expect(screen.queryByRole("columnheader", { name: "Service" })).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Customise incident columns" }));
    toggleColumn("Service");

    // The open picker hides the table from the accessibility tree.
    expect(screen.getByRole("columnheader", { name: "Service", hidden: true })).toBeInTheDocument();
    const rows = screen.getAllByRole("row", { hidden: true });
    const cells = (number: string) =>
      within(rows.find((r) => within(r).queryByText(number))!).getAllByRole("cell", { hidden: true });
    const column = screen
      .getAllByRole("columnheader", { hidden: true })
      .findIndex((h) => h.textContent === "Service");
    expect(cells("INC0000001")[column]).toHaveTextContent("Choreo");
    expect(cells("INC0000002")[column]).toHaveTextContent("—");
    // A long name is capped on the cell itself and readable in full on hover.
    expect(cells("INC0000001")[column]).toHaveStyle({ maxWidth: "260px" });
    expect(within(cells("INC0000001")[column]).getByText("Choreo")).toHaveAttribute("title", "Choreo");
  });

  it("never lets the last column be unchecked", () => {
    mockResult({ data: { incidents: [INCIDENT], total: 1, limit: 20, offset: 0 } });
    render(<IncidentsTab />);

    fireEvent.click(screen.getByRole("button", { name: "Customise incident columns" }));
    for (let i = 0; i < INCIDENT_COLUMN_COUNT; i++) {
      const checkbox = screen.getAllByRole("checkbox")[i];
      if (checkbox && !checkbox.hasAttribute("disabled") && (checkbox as HTMLInputElement).checked) {
        fireEvent.click(checkbox);
      }
    }

    const remainingChecked = screen
      .getAllByRole("checkbox")
      .filter((checkbox) => (checkbox as HTMLInputElement).checked);
    expect(remainingChecked.length).toBe(1);
    expect(remainingChecked[0]).toBeDisabled();
  });
});

// --- Bulk edit, Assign to me, export -----------------------------------------

const INCIDENT_NEW: BeIncident = { ...INCIDENT, id: "inc-2", number: "INC0000002", state: "NEW" };
const INCIDENT_CLOSED: BeIncident = { ...INCIDENT, id: "inc-3", number: "INC0000003", state: "CLOSED" };

function showRows(rows: BeIncident[]): void {
  mockResult({ data: { incidents: rows, total: rows.length, limit: 20, offset: 0 } });
}

describe("IncidentsTab — bulk selection", () => {
  it("offers no selection without write access", () => {
    showRows([INCIDENT]);
    render(<IncidentsTab />);
    expect(screen.queryByRole("checkbox", { name: "Select INC0000001" })).not.toBeInTheDocument();
  });

  it("selects the open incidents of the page, never a closed one", () => {
    access.canWrite = true;
    access.canAssignIncidentToSelf = true;
    showRows([INCIDENT, INCIDENT_NEW, INCIDENT_CLOSED]);
    render(<IncidentsTab />);

    expect(screen.getByRole("checkbox", { name: "INC0000003 is closed and can't be selected" })).toBeDisabled();
    fireEvent.click(screen.getByRole("checkbox", { name: "Select all incidents on this page" }));
    const bar = screen.getByRole("region", { name: "Selected rows" });
    expect(within(bar).getByText("2 incidents selected")).toBeInTheDocument();
    expect(within(bar).getByRole("button", { name: "Edit (2)" })).toBeEnabled();

    // A second click on the page's box clears it.
    fireEvent.click(screen.getByRole("checkbox", { name: "Select all incidents on this page" }));
    expect(screen.queryByRole("region", { name: "Selected rows" })).not.toBeInTheDocument();
  });
});

describe("IncidentsTab — assign-only caller (no write)", () => {
  it("hides Create incident and offers Assign to me without Edit", () => {
    access.canAssignIncidentToSelf = true;
    showRows([INCIDENT, INCIDENT_NEW]);
    render(<IncidentsTab />);

    expect(screen.queryByRole("button", { name: "Create incident" })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("checkbox", { name: "Select all incidents on this page" }));
    const bar = screen.getByRole("region", { name: "Selected rows" });
    expect(within(bar).getByRole("button", { name: "Assign to me (2)" })).toBeEnabled();
    expect(within(bar).queryByRole("button", { name: /^Edit/ })).not.toBeInTheDocument();
  });

  it("shows Create incident for a write caller", () => {
    access.canWrite = true;
    access.canAssignIncidentToSelf = true;
    showRows([INCIDENT]);
    render(<IncidentsTab />);
    expect(screen.getByRole("button", { name: "Create incident" })).toBeInTheDocument();
  });
});

describe("IncidentsTab — Assign to me", () => {
  it("assigns every selected incident to the signed-in user", async () => {
    access.canWrite = true;
    access.canAssignIncidentToSelf = true;
    apiMock.patch.mockResolvedValue({ id: "x" });
    showRows([INCIDENT, INCIDENT_NEW]);
    render(<IncidentsTab />);

    fireEvent.click(screen.getByRole("checkbox", { name: "Select all incidents on this page" }));
    fireEvent.click(screen.getByRole("button", { name: "Assign to me (2)" }));

    await waitFor(() => expect(screen.getByText("Assigned to you 2 of 2 incidents.")).toBeInTheDocument());
    expect(apiMock.patch).toHaveBeenCalledWith("/incidents/inc-1", { assignedEngineerId: "user-1" });
    expect(apiMock.patch).toHaveBeenCalledWith("/incidents/inc-2", { assignedEngineerId: "user-1" });
  });

  it("reports an incident the backend refuses, in its words, and updates the rest", async () => {
    access.canWrite = true;
    access.canAssignIncidentToSelf = true;
    const { BackendApiError } = await import("@api/backend/client");
    apiMock.patch.mockImplementation((path: string) =>
      path.endsWith("inc-2")
        ? Promise.reject(new BackendApiError(403, "only the assignee can close this incident"))
        : Promise.resolve({ id: "inc-1" }),
    );
    showRows([INCIDENT, INCIDENT_NEW]);
    render(<IncidentsTab />);

    fireEvent.click(screen.getByRole("checkbox", { name: "Select all incidents on this page" }));
    fireEvent.click(screen.getByRole("button", { name: "Assign to me (2)" }));

    await waitFor(() =>
      expect(screen.getByText("Assigned to you 1 of 2 incidents. 1 could not be updated.")).toBeInTheDocument(),
    );
    const notUpdated = screen.getByRole("list", { name: "Not updated" });
    expect(within(notUpdated).getByText("INC0000002")).toBeInTheDocument();
    expect(within(notUpdated).getByText(/only the assignee can close this incident/)).toBeInTheDocument();
  });
});

// These drive the whole edit dialog, which takes a while to render under a loaded suite.
describe("IncidentsTab — bulk edit", { timeout: 20_000 }, () => {
  it("applies only the changed fields to every selected incident", async () => {
    access.canWrite = true;
    access.canAssignIncidentToSelf = true;
    apiMock.patch.mockResolvedValue({ id: "x" });
    showRows([INCIDENT, INCIDENT_NEW]);
    render(<IncidentsTab />);

    fireEvent.click(screen.getByRole("checkbox", { name: "Select all incidents on this page" }));
    fireEvent.click(screen.getByRole("button", { name: "Edit (2)" }));
    const dialog = screen.getByRole("dialog", { name: "Edit 2 incidents" });

    fireEvent.mouseDown(within(dialog).getByRole("combobox", { name: "Urgency" }));
    fireEvent.click(screen.getAllByRole("option").find((o) => o.textContent !== "No change")!);
    const urgency = within(dialog).getByRole("combobox", { name: "Urgency" }).textContent;
    fireEvent.change(within(dialog).getByRole("textbox", { name: "Work note (internal)" }), {
      target: { value: "Bulk triage" },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: "Apply to 2 incidents" }));

    await waitFor(() => expect(screen.getByText("Updated 2 of 2 incidents.")).toBeInTheDocument());
    expect(apiMock.patch).toHaveBeenCalledTimes(2);
    const [, body] = apiMock.patch.mock.calls[0] as [string, Record<string, unknown>];
    expect(Object.keys(body).sort()).toEqual(["urgency", "workNotes"]);
    expect(body.workNotes).toBe("Bulk triage");
    expect(urgency).toBeTruthy();
  });
});

describe("IncidentsTab — export", () => {
  it("offers the export menu for the filtered list", () => {
    showRows([INCIDENT]);
    render(<IncidentsTab />);
    expect(screen.getByText("Export Incidents")).toBeInTheDocument();
  });

  it("exports the columns picked in Customise incident columns, in the order shown", () => {
    showRows([INCIDENT]);
    render(<IncidentsTab />);
    expect(exportProps.current?.header).toEqual([
      "Number",
      "Subject",
      "Caller",
      "State",
      "Priority",
      "Opened",
      "Updated",
    ]);

    // Hide a default column and add two optional ones.
    fireEvent.click(screen.getByRole("button", { name: "Customise incident columns" }));
    toggleColumn("Caller");
    toggleColumn("Category");
    toggleColumn("Assignment group");
    toggleColumn("Service");

    const { header, toRow } = exportProps.current!;
    expect(header).not.toContain("Caller");
    expect(header).toContain("Category");
    expect(header).toContain("Assignment group");
    const row = toRow(INCIDENT as never);
    expect(row).toHaveLength(header.length);
    expect(row[header.indexOf("Category")]).toBe("SERVICE_INTERRUPTION");
    expect(row[header.indexOf("Assignment group")]).toBe("Platform CRE");
    expect(row[header.indexOf("Service")]).toBe("Choreo");
    expect(toRow({ ...INCIDENT, service: null } as never)[header.indexOf("Service")]).toBe("");
    // An unassigned incident reads "Unassigned" in the export, as in the table.
    toggleColumn("Assigned to");
    const after = exportProps.current!;
    expect(
      after.toRow({ ...INCIDENT, assignedTo: null } as never)[after.header.indexOf("Assigned to")],
    ).toBe("Unassigned");
  });
});

// These drive the whole edit dialog, which takes a while to render under a loaded suite.
describe("IncidentsTab — bulk runs follow the incident as it is now", { timeout: 20_000 }, () => {
  it("skips an incident already assigned to the user, and one closed since it was picked, saying why", async () => {
    access.canWrite = true;
    access.canAssignIncidentToSelf = true;
    apiMock.patch.mockResolvedValue({ id: "x" });
    const mine = { ...INCIDENT_NEW, id: "inc-4", number: "INC0000004", assignedTo: { id: "user-1", name: "Me" } };
    showRows([INCIDENT, INCIDENT_NEW, mine]);
    const view = render(<IncidentsTab />);
    fireEvent.click(screen.getByRole("checkbox", { name: "Select all incidents on this page" }));

    // The list refetches: INC0000002 was closed meanwhile.
    showRows([INCIDENT, { ...INCIDENT_NEW, state: "CLOSED" }, mine]);
    view.rerender(
      <QueryClientProvider client={queryClient}>
        <MemoryRouter>
          <IncidentsTab />
        </MemoryRouter>
      </QueryClientProvider>,
    );
    expect(screen.getByRole("checkbox", { name: "Deselect INC0000002, now closed" })).toBeChecked();

    fireEvent.click(screen.getByRole("button", { name: "Assign to me (3)" }));
    await waitFor(() => expect(screen.getByText("Assigned to you 1 of 3 incidents. 2 skipped.")).toBeInTheDocument());
    expect(apiMock.patch).toHaveBeenCalledTimes(1);
    expect(apiMock.patch).toHaveBeenCalledWith("/incidents/inc-1", { assignedEngineerId: "user-1" });
    const notUpdated = screen.getByRole("list", { name: "Not updated" });
    expect(within(notUpdated).getByText(/Closed or cancelled: it can't be edited/)).toBeInTheDocument();
    expect(within(notUpdated).getByText(/Already assigned to you/)).toBeInTheDocument();
  });

  it("leaves an incident closed since it was picked out of the states the dialog offers", () => {
    access.canWrite = true;
    access.canAssignIncidentToSelf = true;
    showRows([INCIDENT, INCIDENT_NEW]);
    const view = render(<IncidentsTab />);
    fireEvent.click(screen.getByRole("checkbox", { name: "Select all incidents on this page" }));
    showRows([INCIDENT, { ...INCIDENT_NEW, state: "CANCELLED" }]);
    view.rerender(
      <QueryClientProvider client={queryClient}>
        <MemoryRouter>
          <IncidentsTab />
        </MemoryRouter>
      </QueryClientProvider>,
    );
    fireEvent.click(screen.getByRole("button", { name: "Edit (2)" }));
    const dialog = screen.getByRole("dialog", { name: "Edit 2 incidents" });
    expect(within(dialog).getByText(/1 of the selected incidents has been closed or cancelled/)).toBeInTheDocument();
    fireEvent.mouseDown(within(dialog).getByRole("combobox", { name: "State" }));
    expect(screen.getAllByRole("option").map((o) => o.textContent)).toEqual([
      "No change",
      "On Hold",
      "Resolved",
      "Cancelled",
    ]);
  });

  it("refreshes each incident's detail and tasks the way a single edit does", async () => {
    access.canWrite = true;
    access.canAssignIncidentToSelf = true;
    apiMock.patch.mockResolvedValue({ id: "x" });
    showRows([INCIDENT, INCIDENT_NEW]);
    render(<IncidentsTab />);
    const invalidate = vi.spyOn(queryClient, "invalidateQueries");

    fireEvent.click(screen.getByRole("checkbox", { name: "Select all incidents on this page" }));
    fireEvent.click(screen.getByRole("button", { name: "Assign to me (2)" }));
    await waitFor(() => expect(screen.getByText("Assigned to you 2 of 2 incidents.")).toBeInTheDocument());

    const keys = invalidate.mock.calls.map(([arg]) => JSON.stringify((arg as { queryKey: unknown }).queryKey));
    for (const id of ["inc-1", "inc-2"]) {
      expect(keys).toContain(JSON.stringify(["incident-details", id]));
      expect(keys).toContain(JSON.stringify(["csm-incident-tasks", id]));
    }
    expect(keys).toContain(JSON.stringify(["incidents"]));
    // Every update writes a field-change entry, so the activity feed is refreshed too.
    expect(keys).toContain(JSON.stringify(["incident-activities", "inc-1"]));
    // The outcome takes focus: the button that started the run has gone.
    expect(screen.getByText("Assigned to you 2 of 2 incidents.").closest("[role=status]")).toHaveFocus();
  });

  it("refreshes each incident's comments and activity when the edit writes a note", async () => {
    access.canWrite = true;
    access.canAssignIncidentToSelf = true;
    apiMock.patch.mockResolvedValue({ id: "x" });
    showRows([INCIDENT, INCIDENT_NEW]);
    render(<IncidentsTab />);
    const invalidate = vi.spyOn(queryClient, "invalidateQueries");

    fireEvent.click(screen.getByRole("checkbox", { name: "Select all incidents on this page" }));
    fireEvent.click(screen.getByRole("button", { name: "Edit (2)" }));
    const dialog = screen.getByRole("dialog", { name: "Edit 2 incidents" });
    fireEvent.change(within(dialog).getByRole("textbox", { name: "Work note (internal)" }), { target: { value: "Investigating." } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Apply to 2 incidents" }));
    await waitFor(() => expect(screen.getByText("Updated 2 of 2 incidents.")).toBeInTheDocument());

    const keys = invalidate.mock.calls.map(([arg]) => JSON.stringify((arg as { queryKey: unknown }).queryKey));
    for (const id of ["inc-1", "inc-2"]) {
      expect(keys).toContain(JSON.stringify(["incident-comments", id]));
      expect(keys).toContain(JSON.stringify(["incident-activities", id]));
    }
  });
  // Resolving resolves child incidents the page does not know, so every
  // incident's records are refreshed: once for the run, not once per incident.
  it("refreshes every incident's records once for a bulk resolve", async () => {
    access.canWrite = true;
    access.canAssignIncidentToSelf = true;
    apiMock.patch.mockResolvedValue({ id: "x" });
    const other = { ...INCIDENT, id: "inc-5", number: "INC0000005" };
    showRows([INCIDENT, other]);
    render(<IncidentsTab />);
    const invalidate = vi.spyOn(queryClient, "invalidateQueries");

    fireEvent.click(screen.getByRole("checkbox", { name: "Select all incidents on this page" }));
    fireEvent.click(screen.getByRole("button", { name: "Edit (2)" }));
    const dialog = screen.getByRole("dialog", { name: "Edit 2 incidents" });
    const pick = (field: string, option: string): void => {
      fireEvent.mouseDown(within(dialog).getByRole("combobox", { name: field }));
      fireEvent.click(screen.getByRole("option", { name: option }));
    };
    pick("State", "Resolved");
    pick("Resolution code", "Solved (Permanently)");
    fireEvent.change(within(dialog).getByRole("textbox", { name: /Resolution notes/ }), { target: { value: "Fixed." } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Apply to 2 incidents" }));
    await waitFor(() => expect(screen.getByText("Updated 2 of 2 incidents.")).toBeInTheDocument());

    const keys = invalidate.mock.calls.map(([arg]) => JSON.stringify((arg as { queryKey: unknown }).queryKey));
    const times = (key: unknown[]): number => keys.filter((k) => k === JSON.stringify(key)).length;
    expect(times(["incident-details"])).toBe(1);
    expect(times(["incident-activities"])).toBe(1);
    expect(times(["incident-comments"])).toBe(1);
    for (const id of ["inc-1", "inc-5"]) expect(times(["csm-incident-tasks", id])).toBe(1);
  });
});

// These drive the whole edit dialog, which takes a while to render under a loaded suite.
describe("IncidentsTab — bulk watch list", { timeout: 20_000 }, () => {
  it("adds a person to each selected incident by naming only that person, reading no list first", async () => {
    access.canWrite = true;
    access.canAssignIncidentToSelf = true;
    apiMock.patch.mockResolvedValue({ id: "x" });
    showRows([INCIDENT, INCIDENT_NEW]);
    render(<IncidentsTab />);

    fireEvent.click(screen.getByRole("checkbox", { name: "Select all incidents on this page" }));
    fireEvent.click(screen.getByRole("button", { name: "Edit (2)" }));
    const dialog = screen.getByRole("dialog", { name: "Edit 2 incidents" });
    const watchInput = within(dialog).getByRole("combobox", { name: "Watch list" });
    watchInput.focus();
    fireEvent.keyDown(watchInput, { key: "ArrowDown" });
    fireEvent.click(await screen.findByRole("option", { name: /wanda@example.test/ }));
    fireEvent.click(within(dialog).getByRole("button", { name: "Apply to 2 incidents" }));

    await waitFor(() => expect(screen.getByText("Updated 2 of 2 incidents.")).toBeInTheDocument());
    // Only the person added is sent, so each incident keeps whoever is on its list by the time the
    // edit lands (a watcher added since this page loaded is never overwritten), and nothing is read.
    expect(apiMock.patch).toHaveBeenCalledWith("/incidents/inc-1", { addWatchers: ["user-7"] });
    expect(apiMock.patch).toHaveBeenCalledWith("/incidents/inc-2", { addWatchers: ["user-7"] });
    expect(apiMock.get).not.toHaveBeenCalledWith("/incidents/inc-1");
    expect(apiMock.get).not.toHaveBeenCalledWith("/incidents/inc-2");
  });
});

describe("IncidentsTab — rows keep the page's own way back", () => {
  // Operations reached from a dashboard is `{ from: <dashboard> }`; a row
  // nests that as `parentState`, so the record's Back can hand it back and
  // the Operations page keeps its own Back button.
  function StateProbe(): JSX.Element {
    const location = useLocation();
    return <div data-testid="state-probe">{JSON.stringify(location.state)}</div>;
  }

  it("passes the page's own state as parentState", async () => {
    showRows([INCIDENT]);
    rtlRender(
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <MemoryRouter initialEntries={[{ pathname: "/operations", search: "?tab=incidents", state: { from: "/dashboard/my/d-1" } }]}>
          <Routes>
            <Route path="/operations" element={<IncidentsTab />} />
            <Route path="/operations/incidents/:id" element={<StateProbe />} />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    );
    fireEvent.click(screen.getByText("INC0000001"));
    await waitFor(() =>
      expect(JSON.parse(screen.getByTestId("state-probe").textContent ?? "")).toEqual({
        from: "/operations?tab=incidents",
        parentState: { from: "/dashboard/my/d-1" },
      }),
    );
  });
});
