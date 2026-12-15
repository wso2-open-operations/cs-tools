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

import { render } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router";
import { beforeEach, describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";

// The "Export CSV" action must export the columns the list shows: the user's own
// column layout (the optional columns, in their order), not a fixed set. The
// export button is stubbed to hand over its `header` and `toRow`.

const postMock = vi.fn();
vi.mock("@api/backend/client", () => ({
  useBackendApi: () => ({ post: postMock }),
}));
vi.mock("@config/apiConfig", () => ({
  apiConfig: { backendUrl: "https://example.test" },
}));
vi.mock("@context/current-user/CurrentUserContext", () => ({
  useCurrentUser: () => ({
    user: { id: "user-1", roles: ["cs_engineer"] },
    isLoading: false,
    isError: false,
  }),
}));
vi.mock("@context/error-banner/ErrorBannerContext", () => ({
  useErrorBanner: () => ({ showError: vi.fn() }),
}));
vi.mock("@context/success-banner/SuccessBannerContext", () => ({
  useSuccessBanner: () => ({ showSuccess: vi.fn() }),
}));
vi.mock("@hooks/useIdTokenClaims", () => ({
  useIdTokenClaims: () => ({ email: "user@example.test" }),
}));
vi.mock("@api/useDirectoryUsers", () => ({
  useDirectoryUsers: () => ({ data: [] }),
}));
vi.mock("@features/csm-cases/api/useGetCsmCases", () => ({
  useGetCsmCases: () => ({
    data: { cases: [], total: 5, hasMore: false },
    isLoading: false,
    isFetching: false,
    isError: false,
    error: null,
    refetch: vi.fn(),
    dataUpdatedAt: 0,
  }),
}));
vi.mock("@features/csm-cases/components/CasesFilterBar", () => ({
  default: () => <div>FilterBar</div>,
}));
vi.mock("@features/csm-cases/components/CasesList", () => ({
  default: () => <div>CasesList</div>,
}));
let exportHeader: string[] = [];
let exportToRow: ((row: unknown) => string[]) | undefined;
vi.mock("@components/FilteredCsvExportButton", () => ({
  default: ({ header, toRow }: { header: string[]; toRow: (row: unknown) => string[] }) => {
    exportHeader = header;
    exportToRow = toRow;
    return <div>ExportButton</div>;
  },
}));
vi.mock("@components/RefreshButton", () => ({
  default: () => <div>RefreshButton</div>,
}));

import CsmIssuesView from "@features/csm-cases/components/CsmIssuesView";

// Node 26 exposes `window.localStorage` as undefined unless the process was
// started with `--localstorage-file`, which hides jsdom's own Storage.
function installLocalStorage(): void {
  if (typeof window.localStorage?.clear === "function") return;
  const store = new Map<string, string>();
  Object.defineProperty(window, "localStorage", {
    configurable: true,
    value: {
      getItem: (key: string) => store.get(key) ?? null,
      setItem: (key: string, value: string) => {
        store.set(key, String(value));
      },
      removeItem: (key: string) => {
        store.delete(key);
      },
      clear: () => {
        store.clear();
      },
      key: (index: number) => [...store.keys()][index] ?? null,
      get length() {
        return store.size;
      },
    },
  });
}

beforeEach(() => {
  installLocalStorage();
  window.localStorage.clear();
  postMock.mockReset();
  postMock.mockResolvedValue({ cases: [], total: 0 });
  exportHeader = [];
  exportToRow = undefined;
});

describe("CsmIssuesView Export CSV columns", () => {
  const renderView = (): void => {
    render(
      <MemoryRouter initialEntries={["/cases"]}>
        <Routes>
          <Route
            path="/cases"
            element={<CsmIssuesView title="Cases" enableColumnCustomization columnsViewId="export-columns" />}
          />
        </Routes>
      </MemoryRouter>,
    );
  };

  it("exports the default optional columns when the user has not changed the layout", () => {
    renderView();
    expect(exportHeader).toEqual([
      "Case ID", "Subject", "Project", "Product", "Type", "Severity",
      "State", "Updated", "Created", "Resolved", "Closed",
    ]);
  });

  it("exports the columns the user chose, in their order", () => {
    window.localStorage.setItem(
      "csm:user-1:case-list:export-columns:columns",
      JSON.stringify({
        order: ["customer", "assignee", "product", "type", "issueType", "severity", "createdBy", "createdAt", "escalationLevel"],
        visible: ["customer", "assignee", "createdBy", "escalationLevel"],
      }),
    );
    renderView();
    expect(exportHeader).toEqual([
      "Case ID", "Subject", "Project", "Customer", "Assignee", "Reporter", "Escalation",
      "State", "Updated", "Created", "Resolved", "Closed",
    ]);
    const row = exportToRow!({
      wso2CaseId: "CS1", caseNumber: "7", subject: "S", projectName: "P", customer: "Acme",
      assignee: "A", createdBy: "R", escalationLevel: "3", state: "open",
    });
    expect(row).toHaveLength(exportHeader.length);
    expect(row.slice(0, 7)).toEqual(["CS1/7", "S", "P", "Acme", "A", "R", "EL3"]);
  });
});
