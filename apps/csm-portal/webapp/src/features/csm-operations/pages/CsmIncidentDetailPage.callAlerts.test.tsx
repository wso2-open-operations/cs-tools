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
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";
import { useState, type JSX } from "react";
import { MemoryRouter, Route, Routes, useLocation, type InitialEntry } from "react-router";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { UseQueryResult } from "@tanstack/react-query";
import type { BeIncidentDetail } from "@api/backend/types";

const navigateMock = vi.fn();
const useGetIncidentMock = vi.fn();
const patchMutateMock = vi.fn();
const showErrorMock = vi.fn();
// Mutable so a test can render the page as a caller without full write access.
const accessMock = { canWrite: true, canAssignIncidentToSelf: true };

// The backend client reads runtime config (`CSM_PORTAL_BACKEND_BASE_URL`) at
// module load, which isn't present under vitest. The page imports
// `BackendApiError` from it directly, so stub the module with a real class
// (so `instanceof` still works) — same approach as
// CsmChangeRequestDetailPage.test.tsx.
vi.mock("@api/backend/client", () => ({
  BackendApiError: class BackendApiError extends Error {
    status: number;
    constructor(status: number, message: string) {
      super(message);
      this.status = status;
    }
  },
  useBackendApi: () => ({ get: vi.fn(), patch: vi.fn() }),
}));

// Who may see the Call alerts tab: the same answer as "may stop this kind of
// record's calls" (askedFor records the kind asked about). The tab itself has
// its own tests (CallAlertsTab.test.tsx); here it is a probe.
const { callAlertPermission, askedFor, probeMounts } = vi.hoisted(() => ({
  probeMounts: { n: 0 },
  callAlertPermission: { data: false as boolean | undefined, isSuccess: true, isError: false, refetch: vi.fn() },
  askedFor: [] as (string | undefined)[],
}));
vi.mock("@features/csm-operations/api/useCallAlertStops", async (orig) => ({
  ...(await orig<typeof import("@features/csm-operations/api/useCallAlertStops")>()),
  useCallAlertStopPermission: (targetType?: string) => {
    askedFor.push(targetType);
    return callAlertPermission;
  },
}));
vi.mock("@features/csm-operations/components/CallAlertsTab", () => ({
  default: function Probe({ targetType, targetId }: { targetType: string; targetId: string }) {
    // The mount number shows when the tab was remounted (its open dialog would close with it).
    const [mount] = useState(() => ++probeMounts.n);
    return <div data-testid="call-alerts-tab-probe" data-mount={mount}>{`${targetType}:${targetId}`}</div>;
  },
}));

vi.mock("@hooks/useNavTransition", () => ({
  useNavTransition: () => navigateMock,
}));
vi.mock("@features/csm-operations/api/useGetIncident", () => ({
  useGetIncident: () => useGetIncidentMock(),
}));
vi.mock("@features/csm-operations/api/usePatchIncident", () => ({
  usePatchIncident: () => ({ isPending: false, mutate: patchMutateMock }),
}));
vi.mock("@context/error-banner/ErrorBannerContext", () => ({
  useErrorBanner: () => ({ showError: showErrorMock }),
}));
vi.mock("@context/current-user/CurrentUserContext", () => ({
  useCurrentUser: () => ({
    user: { id: "00000000-0000-0000-0000-00000000000c", email: "jane.doe@example.com" },
    isLoading: false,
    isError: false,
    error: null,
  }),
}));
vi.mock("@context/current-user/usePortalAccess", () => ({
  usePortalAccess: () => ({
    canWrite: accessMock.canWrite,
    canAssignIncidentToSelf: accessMock.canAssignIncidentToSelf,
    canDownloadAttachment: false,
    isAdmin: false,
  }),
}));
vi.mock("@hooks/useIdTokenClaims", () => ({
  useIdTokenClaims: () => ({ email: "jane.doe@example.com", name: "Jane Doe" }),
}));
vi.mock("@features/csm-operations/api/useCsmIncidentComments", () => ({
  useGetCsmIncidentComments: () => ({ data: [] }),
  usePostCsmIncidentComment: () => ({ isPending: false, mutate: vi.fn() }),
}));
vi.mock("@features/csm-operations/api/useCsmIncidentActivities", () => ({
  useGetCsmIncidentActivities: () => ({ data: [] }),
}));
vi.mock("@features/csm-cases/api/useCsmCaseAttachments", () => ({
  useGetCsmDeletedCaseAttachments: () => ({
    data: undefined,
    isLoading: false,
    isError: false,
    refetch: vi.fn(),
  }),
  useGetCsmCaseAttachments: () => ({ data: [] }),
  usePostCsmCaseAttachment: () => ({ isPending: false, mutate: vi.fn() }),
  useDownloadCsmCaseAttachment: () => vi.fn(),
  useDeleteCsmCaseAttachment: () => ({ isPending: false, mutate: vi.fn() }),
  useGetCsmCaseAttachmentPreviewSource: () => vi.fn(),
}));
vi.mock("@features/csm-cases/components/CaseActivitiesFeed", () => ({
  default: () => null,
}));
// The real WatchersWidget's list arithmetic and its case-vs-incident rules are
// covered in CaseDetailWidgets.test.tsx. Here it's a probe: it reports the
// props the page hands it and gives a test two buttons to fire `onChange`
// with, so these tests assert what the *page* does with the one-user change.
vi.mock("@features/csm-cases/components/CaseDetailWidgets", () => ({
  // A probe, not a stub: whether the page hands this a real onDownload or
  // leaves it undefined is exactly what regressed once before (the page
  // gated its inline CaseActivitiesFeed download button on
  // canDownloadAttachment but passed this one through unconditionally) — see
  // "gates AttachmentsWidget's onDownload the same way as the feed's" below.
  AttachmentsWidget: ({ onDownload }: { onDownload?: (a: unknown) => void }) => (
    <div
      data-testid="attachments-widget"
      data-can-download={onDownload ? "true" : "false"}
    />
  ),
  WatchersWidget: ({
    entityKind,
    watchers,
    onChange,
    isSaving,
  }: {
    entityKind: string;
    watchers: Array<{ id: string; name: string }>;
    onChange?: (change: { userId: string; action: "add" | "remove" }) => void;
    isSaving?: boolean;
  }) => (
    <div data-testid="watchers-widget" data-entity-kind={entityKind}>
      {watchers.map((w) => (
        <span key={w.id}>{w.name}</span>
      ))}
      <button
        type="button"
        disabled={isSaving}
        onClick={() => onChange?.({ userId: NEW_WATCHER_ID, action: "add" })}
      >
        stub add watcher
      </button>
      <button
        type="button"
        disabled={isSaving}
        onClick={() => onChange?.({ userId: watchers[0].id, action: "remove" })}
      >
        stub remove last watcher
      </button>
    </div>
  ),
}));
vi.mock("@features/csm-sla/components/WorkItemSlaTable", () => ({
  WorkItemSlaTable: ({
    workItemId,
    workItemLabel,
  }: {
    workItemId: string;
    workItemLabel: string;
  }) => (
    <div data-testid="work-item-sla-table" data-id={workItemId} data-label={workItemLabel} />
  ),
}));

vi.mock("@api/useSearchUsersByName", () => ({
  useSearchUsersByName: () => ({ data: [], isFetching: false, isError: false }),
  useSearchInternalUsersByName: () => ({ data: [], isFetching: false, isError: false }),
}));

// Imported after the mocks above so the module picks them up.
import CsmIncidentDetailPage from "@features/csm-operations/pages/CsmIncidentDetailPage";

const NEW_WATCHER_ID = "00000000-0000-0000-0000-000000000002";

const BASE_INCIDENT: BeIncidentDetail = {
  id: "inc-1",
  number: "INC0012345",
  openedOn: "2026-01-01T00:00:00Z",
  subject: "Gateway 502s",
  priority: null,
  state: "IN_PROGRESS" as BeIncidentDetail["state"],
  category: null,
  parent: { id: "inc-parent", name: "INC0011111" },
  changeRequest: { id: "chg-1", name: "CHG0009988" },
  problem: { id: "prb-1", name: "PRB0040157" },
  causedBy: { id: "obscure-1", name: "Some obscure record" },
};

function mockQueryResult(
  overrides: Partial<UseQueryResult<BeIncidentDetail | null, Error>>,
): void {
  useGetIncidentMock.mockReturnValue({
    data: null,
    isLoading: false,
    isError: false,
    error: null,
    ...overrides,
  });
}

/** Surfaces the router's current search string, for the `?tab=` sync tests
 * below. */
function LocationSearchProbe(): JSX.Element {
  const location = useLocation();
  return <div data-testid="search-probe">{location.search}</div>;
}

/**
 * Real `<MemoryRouter>`/`<Routes>` (not a mocked `react-router`), matching
 * this app's own convention for a hook/page that reads the router itself
 * (see `useNormalizedIdParam.test.tsx`) — `useQueryParamTabs` needs a real
 * `useSearchParams` to actually read/write the URL, which a mocked
 * `react-router` module can't provide.
 */
function renderPage(initialEntry: InitialEntry = "/operations/incidents/inc-1"): ReturnType<typeof render> {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={[initialEntry]}>
        <Routes>
          <Route
            path="/operations/incidents/:id"
            element={
              <>
                <CsmIncidentDetailPage />
                <LocationSearchProbe />
              </>
            }
          />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

beforeEach(() => {
  mockQueryResult({ data: BASE_INCIDENT });
});

afterEach(() => {
  callAlertPermission.data = false;
  callAlertPermission.isSuccess = true;
  callAlertPermission.isError = false;
  callAlertPermission.refetch.mockReset();
  askedFor.length = 0;
});

describe("CsmIncidentDetailPage — Call alerts link while the permission loads", () => {
  it("keeps a ?tab=call-alerts link while the answer loads, selecting nothing yet", () => {
    callAlertPermission.data = undefined;
    callAlertPermission.isSuccess = false;
    renderPage("/operations/incidents/inc-1?tab=call-alerts");
    expect(screen.queryByRole("tab", { name: /call alerts/i })).not.toBeInTheDocument();
    expect(screen.queryByRole("tab", { selected: true })).not.toBeInTheDocument();
    expect(screen.queryByTestId("call-alerts-tab-probe")).not.toBeInTheDocument();
    expect(screen.getByTestId("search-probe")).toHaveTextContent("tab=call-alerts");
  });
});
