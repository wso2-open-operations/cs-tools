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

import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";
import { useState, type JSX } from "react";
import { MemoryRouter, Route, Routes, useLocation, useNavigate, type InitialEntry } from "react-router";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { UseQueryResult } from "@tanstack/react-query";
import type { BeIncidentDetail, BeIncidentSmartIncident, BeSreAlert } from "@api/backend/types";
import type { ChildIncidentRow } from "@features/csm-operations/api/useSearchChildIncidents";
import { CaseTabsProvider, useCaseTabsController } from "@context/case-tabs/CaseTabsContext";
import { CaseTabsBehaviorProvider } from "@context/case-tabs/CaseTabsBehaviorContext";
import { useCaseTabCloseConfirm } from "@features/case-tabs/hooks/useCaseTabCloseConfirm";
import LoggerProvider from "@context/logger/LoggerProvider";

const navigateMock = vi.fn();
const useGetIncidentMock = vi.fn();
const patchMutateMock = vi.fn();
// The outages still open under the incident; none unless a test says so.
const fetchOpenOutagesMock = vi.fn().mockResolvedValue([]);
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
  useBackendApi: () => ({ get: vi.fn(), patch: vi.fn(), post: vi.fn() }),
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
vi.mock("@features/csm-operations/api/fetchOpenIncidentOutages", () => ({
  fetchOpenIncidentOutages: (...args: unknown[]) => fetchOpenOutagesMock(...args),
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

// The child incidents of the incident on the page: read by the page (the
// resolve dialog's count) and by the Related tab's ChildIncidentsWidget.
// Reset to none after each test.
let childIncidentRows: ChildIncidentRow[] = [];
vi.mock("@features/csm-operations/api/useSearchChildIncidents", () => ({
  CHILD_INCIDENTS_QUERY_KEY: ["incidents", "child-incidents"],
  useSearchChildIncidents: () => ({
    data: { incidents: childIncidentRows, total: childIncidentRows.length },
    isLoading: false,
    isError: false,
    isFetching: false,
    dataUpdatedAt: 0,
    refetch: vi.fn(),
  }),
}));

// The Alerts tab's search: records each payload and returns `sreAlertRows`.
const sreAlertSearchMock = vi.hoisted(() => vi.fn());
let sreAlertRows: BeSreAlert[] = [];
// The smart incident side of the incident on the page; none unless a test sets it.
let smartIncidentData: BeIncidentSmartIncident | null = null;
vi.mock("@features/csm-operations/api/useSmartIncidents", () => ({
  useGetIncidentSmartIncident: () => ({
    data: smartIncidentData,
    isLoading: false,
    isError: false,
    isFetching: false,
    dataUpdatedAt: 0,
    refetch: vi.fn(),
  }),
}));
vi.mock("@features/csm-operations/api/useSreAlerts", () => ({
  useGetIncidentDeploymentAlerts: () => ({
    data: { status: "no_alerts", service: "", environment: "", windowStart: null, windowEnd: null, alerts: [], total: 0 },
    isLoading: false,
    isError: false,
    isFetching: false,
    dataUpdatedAt: 0,
    refetch: vi.fn(),
  }),
  useSearchSreAlerts: (payload: unknown) => {
    sreAlertSearchMock(payload);
    return {
      data: { alerts: sreAlertRows, total: sreAlertRows.length, offset: 0, limit: 10 },
      isLoading: false,
      isError: false,
      isFetching: false,
      dataUpdatedAt: 0,
      refetch: vi.fn(),
    };
  },
}));

vi.mock("@api/useSearchUsersByName", () => ({
  useSearchUsersByName: () => ({ data: [], isFetching: false, isError: false }),
  useSearchInternalUsersByName: () => ({ data: [], isFetching: false, isError: false }),
}));

// Imported after the mocks above so the module picks them up.
import { BackendApiError } from "@api/backend/client";
import CsmIncidentDetailPage, {
  HANDOFF_NEEDS_ASSIGNEE_REASON,
} from "@features/csm-operations/pages/CsmIncidentDetailPage";

const WATCHER_ID = "00000000-0000-0000-0000-000000000001";
const NEW_WATCHER_ID = "00000000-0000-0000-0000-000000000002";

const BASE_INCIDENT: BeIncidentDetail = {
  id: "inc-1",
  number: "INC0012345",
  openedOn: "2026-01-01T00:00:00Z",
  subject: "Gateway 502s",
  priority: null,
  state: "IN_PROGRESS" as BeIncidentDetail["state"],
  category: null,
  parentIncident: { id: "inc-parent", name: "INC0011111" },
  parent: { id: "cs-parent", name: "CS0007777" },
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

function clickChip(text: string): void {
  screen
    .getByText(text)
    .closest('[role="button"]')
    ?.dispatchEvent(new MouseEvent("click", { bubbles: true }));
}

function goToTab(name: RegExp): void {
  fireEvent.click(screen.getByRole("tab", { name }));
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

/**
 * Wraps the real page in a real open case-tab (`CaseTabsProvider` +
 * `useCaseTabCloseConfirm`), exposing a "close-this-tab" trigger — for the
 * `hasDraft`/close-confirm regression test below, which needs the real
 * `useReportCaseTabDraft` wiring inside the page to actually reach the tab
 * strip's own close-confirm dialog, not just a mocked stand-in for it.
 */
function CloseTabHarness({ caseId }: { caseId: string }): JSX.Element {
  const { openTab, tabs } = useCaseTabsController();
  const { requestClose, dialog } = useCaseTabCloseConfirm();
  return (
    <div>
      <button onClick={() => openTab(caseId, "incident", `/operations/incidents/${caseId}`)}>
        open-tab
      </button>
      <button
        onClick={() => {
          const tab = tabs.find((t) => t.caseId === caseId);
          if (tab) requestClose(tab);
        }}
      >
        close-tab
      </button>
      {dialog}
    </div>
  );
}

function renderPageWithOpenTab(
  initialEntry = "/operations/incidents/inc-1",
): ReturnType<typeof render> {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return render(
    <LoggerProvider>
      <QueryClientProvider client={queryClient}>
        <MemoryRouter initialEntries={[initialEntry]}>
          <CaseTabsBehaviorProvider>
            <CaseTabsProvider>
              <CloseTabHarness caseId="inc-1" />
              <Routes>
                <Route path="/operations/incidents/:id" element={<CsmIncidentDetailPage />} />
              </Routes>
            </CaseTabsProvider>
          </CaseTabsBehaviorProvider>
        </MemoryRouter>
      </QueryClientProvider>
    </LoggerProvider>,
  );
}

// `patchMutateMock`/`showErrorMock`/`navigateMock` are module-scoped `vi.fn()`s
// shared across every test in this file — without a reset, a call recorded by
// an earlier test (e.g. the direct-PATCH transition test) is still present
// when a later test asserts `not.toHaveBeenCalled()`, failing on someone else's
// call instead of its own.
afterEach(() => {
  vi.clearAllMocks();
  childIncidentRows = [];
});

describe("CsmIncidentDetailPage — description", () => {
  it("renders an HTML description (a monitoring webhook's payload table) as content, not as its source", () => {
    mockQueryResult({
      data: {
        ...BASE_INCIDENT,
        description:
          '<table border="1" style="width:100%;"><tbody><tr>' +
          '<td style="font-weight:bold;background:#f5f5f5;width:30%;">alertRule</td>' +
          "<td>pods-not-ready-001</td></tr><tr>" +
          '<td style="font-weight:bold;">severity</td><td>Sev0</td></tr></tbody></table>',
      },
    });
    renderPage();

    const html = screen.getByTestId("incident-description-html");
    expect(within(html).getByRole("table")).toBeInTheDocument();
    expect(within(html).getByText("alertRule")).toBeInTheDocument();
    expect(within(html).getByText("pods-not-ready-001")).toBeInTheDocument();
    expect(within(html).getByText("Sev0")).toBeInTheDocument();
    expect(html.textContent).not.toContain("<td");
    // Emphasis and width survive; the webhook's background does not (theme-neutral).
    const style = within(html).getByText("alertRule").getAttribute("style") ?? "";
    expect(style).toContain("font-weight");
    expect(style).not.toContain("background");
  });

  it("removes scripts, javascript: links, styles and images from an HTML description", () => {
    mockQueryResult({
      data: {
        ...BASE_INCIDENT,
        description:
          "<table><tbody><tr><td>k</td><td>v</td></tr></tbody></table>" +
          "<style>body{display:none}</style><script>window.__pwned = true</script>" +
          '<img src="https://tracker.example.com/p.png"><a href="javascript:alert(1)">x</a>',
      },
    });
    renderPage();

    const html = screen.getByTestId("incident-description-html");
    expect(html.querySelector("script")).toBeNull();
    expect(html.querySelector("style")).toBeNull();
    expect(html.querySelector("img")).toBeNull();
    expect(html.textContent).not.toContain("display:none");
    expect(html.querySelector("a")?.getAttribute("href")).toBeNull();
  });

  it("opens links in a new tab and linkifies bare URLs", () => {
    mockQueryResult({
      data: {
        ...BASE_INCIDENT,
        description:
          '<table><tbody><tr><td><a href="https://runbook.example.com/a">runbook</a></td>' +
          "<td>https://portal.example.com/x</td></tr></tbody></table>",
      },
    });
    renderPage();

    const links = screen.getByTestId("incident-description-html").querySelectorAll("a");
    expect(links).toHaveLength(2);
    links.forEach((a) => {
      expect(a.getAttribute("target")).toBe("_blank");
      expect(a.getAttribute("rel")).toBe("noopener noreferrer");
    });
  });

  it("keeps a plain-text description as text with its line breaks (no HTML container)", () => {
    mockQueryResult({
      data: { ...BASE_INCIDENT, description: "Gateway returns 502\nsince 09:00 UTC. 1 < 2 and a & b." },
    });
    renderPage();

    expect(screen.queryByTestId("incident-description-html")).toBeNull();
    const text = screen.getByText(/Gateway returns 502/);
    expect(text).toHaveStyle({ whiteSpace: "pre-wrap" });
    expect(text.textContent).toBe("Gateway returns 502\nsince 09:00 UTC. 1 < 2 and a & b.");
  });

  it("keeps literal angle-bracket placeholders in a plain-text description", () => {
    mockQueryResult({
      data: { ...BASE_INCIDENT, description: "Run kubectl get pod <pod-name> -n <namespace>" },
    });
    renderPage();

    expect(screen.queryByTestId("incident-description-html")).toBeNull();
    expect(screen.getByText(/<pod-name>/).textContent).toBe("Run kubectl get pod <pod-name> -n <namespace>");
  });
});

describe("CsmIncidentDetailPage — tabs", () => {
  it("renders all five tabs and defaults to Activities", () => {
    mockQueryResult({ data: BASE_INCIDENT });
    renderPage();

    expect(screen.getByRole("tab", { name: /activities/i })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    expect(screen.getByRole("tab", { name: /details/i })).toBeInTheDocument();
    expect(screen.getByRole("tab", { name: /related/i })).toBeInTheDocument();
    expect(screen.getByRole("tab", { name: /watchers/i })).toBeInTheDocument();
    expect(screen.getByRole("tab", { name: /attachments/i })).toBeInTheDocument();
  });

  it("shows the work item's SLA records on an SLA tab, only once that tab is opened", () => {
    mockQueryResult({ data: BASE_INCIDENT });
    renderPage();

    expect(screen.queryByTestId("work-item-sla-table")).toBeNull();
    goToTab(/^sla$/i);
    const table = screen.getByTestId("work-item-sla-table");
    expect(table).toHaveAttribute("data-id", "inc-1");
    expect(table).toHaveAttribute("data-label", "incident");
  });

  it("lists the incident's SRE alerts on its Alerts tab, each opening the alert", () => {
    sreAlertRows = [
      {
        id: "01a21bb0-c1a4-7954-8ee2-f7cb2d4b63f7",
        number: "ALT000000042",
        source: "Azure Monitor",
        service: "svc-a",
        environment: "prod",
        metricName: "cpu",
        severity: "critical",
        category: "",
        tier: "priority",
        receivedOn: "2026-11-27T10:00:00Z",
        createdOn: "2026-11-27T10:00:01Z",
        incident: null,
      },
    ];
    mockQueryResult({ data: BASE_INCIDENT });
    renderPage();
    // Lazy: nothing is searched until the tab is opened.
    expect(sreAlertSearchMock).not.toHaveBeenCalled();
    goToTab(/^alerts$/i);

    expect(sreAlertSearchMock).toHaveBeenLastCalledWith({
      filters: { incidentId: "inc-1" },
      sortBy: { field: "receivedOn", order: "desc" },
      pagination: { offset: 0, limit: 10 },
    });
    expect(screen.getByTestId("search-probe")).toHaveTextContent("tab=alerts");
    for (const col of ["Number", "Gateway received", "Severity", "Metric", "Environment"]) {
      expect(screen.getByRole("columnheader", { name: col })).toBeInTheDocument();
    }
    expect(screen.getByRole("link", { name: "ALT000000042" })).toHaveAttribute(
      "href",
      "/operations/alerts/01a21bb0-c1a4-7954-8ee2-f7cb2d4b63f7",
    );
    expect(screen.getByText("Critical")).toBeInTheDocument();

    fireEvent.click(screen.getByText("cpu"));
    expect(navigateMock).toHaveBeenLastCalledWith("/operations/alerts/01a21bb0-c1a4-7954-8ee2-f7cb2d4b63f7", {
      state: { from: "/operations/incidents/inc-1?tab=alerts", parentState: null },
    });
    sreAlertRows = [];
  });

  it("says when no alerts are linked to the incident", () => {
    sreAlertRows = [];
    mockQueryResult({ data: BASE_INCIDENT });
    renderPage("/operations/incidents/inc-1?tab=alerts");
    expect(screen.getByText("No alerts are linked to this incident.")).toBeInTheDocument();
  });

  it("opens the SLA tab straight from ?tab=sla", () => {
    mockQueryResult({ data: BASE_INCIDENT });
    renderPage("/operations/incidents/inc-1?tab=sla");
    expect(screen.getByTestId("work-item-sla-table")).toBeInTheDocument();
  });

  it("gates AttachmentsWidget's onDownload the same way as the feed's, not unconditionally", () => {
    mockQueryResult({ data: BASE_INCIDENT });
    renderPage();
    goToTab(/attachments/i);
    // The mocked current user carries no roles, so canDownloadAttachment is
    // false — the page must pass onDownload as undefined, not the real
    // callback, or the widget's Download button stays clickable for a caller
    // with no attachment-download access.
    expect(screen.getByTestId("attachments-widget")).toHaveAttribute(
      "data-can-download",
      "false",
    );
  });

  it("switches to the Details tab and shows classification fields", () => {
    mockQueryResult({ data: { ...BASE_INCIDENT, category: "INQUIRY" } });
    renderPage();
    goToTab(/details/i);
    expect(screen.getByText("Classification")).toBeInTheDocument();
    expect(screen.getByText("INQUIRY")).toBeInTheDocument();
  });

  it("renders parent incident, change request, and problem as clickable references under Related", () => {
    mockQueryResult({ data: BASE_INCIDENT });
    renderPage();
    goToTab(/related/i);

    // The parent incident (`parentIncident`), not the generic parent; Back on
    // it returns to this child. The Overview shows the same chip, so scope to
    // the Related tab's card.
    const linked = screen.getByText("Linked records").closest(".MuiCard-root") as HTMLElement;
    within(linked)
      .getByText("INC0011111")
      .closest('[role="button"]')
      ?.dispatchEvent(new MouseEvent("click", { bubbles: true }));
    expect(navigateMock).toHaveBeenCalledWith("/operations/incidents/inc-parent", {
      state: { from: "/operations/incidents/inc-1" },
    });

    clickChip("CHG0009988");
    expect(navigateMock).toHaveBeenCalledWith("/operations/change-requests/chg-1");

    clickChip("PRB0040157");
    expect(navigateMock).toHaveBeenCalledWith("/operations/problems/prb-1");
  });

  it("shows the generic parent as a Parent record, as text: the ref does not say what it is", () => {
    mockQueryResult({ data: BASE_INCIDENT });
    renderPage();
    goToTab(/related/i);

    const parentRecord = screen.getByText("CS0007777");
    expect(parentRecord.closest('[role="button"]')).toBeNull();
    expect(screen.getByText("Parent record")).toBeInTheDocument();
  });

  it("lists the incident's child incidents on the Related tab, after its tasks", () => {
    childIncidentRows = [
      { id: "inc-child", number: "INC0022222", subject: "Child of the outage", state: "IN_PROGRESS" },
    ];
    mockQueryResult({ data: BASE_INCIDENT });
    renderPage();
    goToTab(/related/i);

    const tasksTitle = screen.getByText(/^Incident tasks/);
    const childrenTitle = screen.getByText("Child incidents (1)");
    expect(tasksTitle.compareDocumentPosition(childrenTitle) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(
      screen.getByRole("link", { name: "INC0022222 — Child of the outage" }),
    ).toHaveAttribute("href", "/operations/incidents/inc-child");
  });

  it("renders 'Caused by' as plain, non-navigable text since its target type is unconfirmed", () => {
    mockQueryResult({ data: BASE_INCIDENT });
    renderPage();
    goToTab(/related/i);

    const causedByText = screen.getByText("Some obscure record");
    expect(causedByText.closest('[role="button"]')).toBeNull();
  });

  it("shows the watch list under the Watchers tab", () => {
    mockQueryResult({
      data: {
        ...BASE_INCIDENT,
        watchList: [
          { id: WATCHER_ID, name: "Jane Doe", email: "jane.doe@example.com" },
        ],
      },
    });
    renderPage();
    goToTab(/watchers/i);
    expect(screen.getByText("Jane Doe")).toBeInTheDocument();
  });

  it("does not render a Comments & notes card on the Details tab (duplicates the Activities tab)", () => {
    mockQueryResult({
      data: {
        ...BASE_INCIDENT,
        additionalComments: "Customer says the issue recurred.",
        workNotes: "Checked the gateway logs.",
      },
    });
    renderPage();
    goToTab(/details/i);
    expect(screen.queryByText("Comments & notes")).not.toBeInTheDocument();
    expect(screen.queryByText("Customer says the issue recurred.")).not.toBeInTheDocument();
    expect(screen.queryByText("Checked the gateway logs.")).not.toBeInTheDocument();
  });
});

describe("CsmIncidentDetailPage — Call alerts tab", () => {
  afterEach(() => {
    callAlertPermission.data = false;
    callAlertPermission.isSuccess = true;
    callAlertPermission.isError = false;
    callAlertPermission.refetch.mockReset();
    askedFor.length = 0;
  });

  it("asks only about an incident's (SRE) calls, and the header has no Stop call alerts button", () => {
    callAlertPermission.data = true;
    mockQueryResult({ data: BASE_INCIDENT });
    renderPage("/operations/incidents/inc-1");
    expect(askedFor.length).toBeGreaterThan(0);
    expect(new Set(askedFor)).toEqual(new Set(["incident"]));
    expect(screen.getByRole("tab", { name: /call alerts/i })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /stop call alerts/i })).not.toBeInTheDocument();
  });

  it("is shown to someone who may stop calls, and opens from ?tab=call-alerts", () => {
    callAlertPermission.data = true;
    mockQueryResult({ data: BASE_INCIDENT });
    renderPage("/operations/incidents/inc-1?tab=call-alerts");
    expect(screen.getByRole("tab", { name: /call alerts/i })).toHaveAttribute("aria-selected", "true");
    expect(screen.getByTestId("call-alerts-tab-probe")).toHaveTextContent("incident:inc-1");
  });

  it("is hidden from everyone else, and a ?tab=call-alerts link falls back to Activities", async () => {
    mockQueryResult({ data: BASE_INCIDENT });
    renderPage("/operations/incidents/inc-1?tab=call-alerts");
    expect(screen.queryByRole("tab", { name: /call alerts/i })).not.toBeInTheDocument();
    expect(screen.queryByTestId("call-alerts-tab-probe")).not.toBeInTheDocument();
    await waitFor(() =>
      expect(screen.getByRole("tab", { name: /activities/i })).toHaveAttribute("aria-selected", "true"),
    );
  });

  it("when the permission check errors: shows the tab with a retryable error, keeps the ?tab link", () => {
    callAlertPermission.data = undefined;
    callAlertPermission.isSuccess = false;
    callAlertPermission.isError = true;
    mockQueryResult({ data: BASE_INCIDENT });
    renderPage("/operations/incidents/inc-1?tab=call-alerts");
    expect(screen.getByRole("tab", { name: /call alerts/i })).toHaveAttribute("aria-selected", "true");
    expect(screen.getByText("We couldn't check whether you may see call alerts.")).toBeInTheDocument();
    expect(screen.queryByTestId("call-alerts-tab-probe")).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(callAlertPermission.refetch).toHaveBeenCalledTimes(1);
  });

  it("remounts the Call alerts tab when the page shows another incident", () => {
    callAlertPermission.data = true;
    mockQueryResult({ data: BASE_INCIDENT });
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const tree = () => (
      <QueryClientProvider client={queryClient}>
        <MemoryRouter initialEntries={["/operations/incidents/inc-1?tab=call-alerts"]}>
          <Routes>
            <Route path="/operations/incidents/:id" element={<CsmIncidentDetailPage />} />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>
    );
    const view = render(tree());
    const mount = screen.getByTestId("call-alerts-tab-probe").getAttribute("data-mount");
    mockQueryResult({ data: { ...BASE_INCIDENT, id: "inc-2" } });
    view.rerender(tree());
    expect(screen.getByTestId("call-alerts-tab-probe")).toHaveTextContent("incident:inc-2");
    expect(screen.getByTestId("call-alerts-tab-probe").getAttribute("data-mount")).not.toBe(mount);
  });
});

describe("CsmIncidentDetailPage — Watchers tab is editable", () => {
  const WATCHING: BeIncidentDetail = {
    ...BASE_INCIDENT,
    watchList: [
      { id: WATCHER_ID, name: "Jane Doe", email: "jane.doe@example.com" },
    ],
  };

  function openWatchers(incident: BeIncidentDetail = WATCHING): void {
    mockQueryResult({ data: incident });
    renderPage();
    goToTab(/watchers/i);
  }

  it("renders the watch list as an incident's, not a case's", () => {
    openWatchers();
    expect(screen.getByTestId("watchers-widget")).toHaveAttribute(
      "data-entity-kind",
      "incident",
    );
  });

  it("PATCHes only the added user, never a whole list that could drop a concurrent watcher", () => {
    openWatchers();
    fireEvent.click(screen.getByRole("button", { name: /stub add watcher/i }));

    expect(patchMutateMock).toHaveBeenCalledWith(
      { id: "inc-1", patch: { addWatchers: [NEW_WATCHER_ID] } },
      expect.anything(),
    );
  });

  it("PATCHes only the removed user, which can be the incident's last watcher", () => {
    openWatchers();
    fireEvent.click(
      screen.getByRole("button", { name: /stub remove last watcher/i }),
    );

    expect(patchMutateMock).toHaveBeenCalledWith(
      { id: "inc-1", patch: { removeWatchers: [WATCHER_ID] } },
      expect.anything(),
    );
  });

  it("surfaces the backend's own message when a watch-list write is rejected, leaving the list as it was", () => {
    openWatchers();
    fireEvent.click(screen.getByRole("button", { name: /stub add watcher/i }));

    const handlers = patchMutateMock.mock.calls.at(-1)?.[1] as {
      onError: (err: unknown) => void;
    };
    handlers.onError(
      new BackendApiError(
        400,
        `watchList contains an unknown user id: "${NEW_WATCHER_ID}"`,
      ),
    );

    expect(showErrorMock).toHaveBeenCalledWith(
      `watchList contains an unknown user id: "${NEW_WATCHER_ID}"`,
      expect.anything(),
    );
    // Nothing was applied locally ahead of the write, so the failure leaves
    // the rendered list exactly as the server still has it.
    expect(screen.getByText("Jane Doe")).toBeInTheDocument();
  });

  it("falls back to a generic message on a server error, which carries nothing worth showing", () => {
    openWatchers();
    fireEvent.click(screen.getByRole("button", { name: /stub add watcher/i }));

    const handlers = patchMutateMock.mock.calls.at(-1)?.[1] as {
      onError: (err: unknown) => void;
    };
    handlers.onError(new BackendApiError(500, "sql: no rows in result set"));

    expect(showErrorMock).toHaveBeenCalledWith(
      "Could not update the watch list. Please try again.",
      expect.anything(),
    );
  });
});

describe("CsmIncidentDetailPage — tab lives in the URL", () => {
  it("writes the selected tab to ?tab= when switching tabs", () => {
    mockQueryResult({ data: BASE_INCIDENT });
    renderPage();

    goToTab(/watchers/i);

    expect(screen.getByTestId("search-probe")).toHaveTextContent("tab=watchers");
  });

  it("restores the tab named in the URL on a direct/cold load, instead of always defaulting to Activities", () => {
    mockQueryResult({ data: BASE_INCIDENT });
    renderPage("/operations/incidents/inc-1?tab=details");

    expect(screen.getByRole("tab", { name: /details/i })).toHaveAttribute(
      "aria-selected",
      "true",
    );
  });

  it("falls back to Activities for an unrecognised ?tab= value, without crashing", () => {
    mockQueryResult({ data: BASE_INCIDENT });
    renderPage("/operations/incidents/inc-1?tab=not-a-real-tab");

    expect(screen.getByRole("tab", { name: /activities/i })).toHaveAttribute(
      "aria-selected",
      "true",
    );
  });
});

describe("CsmIncidentDetailPage — state-transition action bar", () => {
  // IN_PROGRESS has three legal next states (ON_HOLD, RESOLVED, CANCELLED),
  // so IncidentActionBar renders a "Change state" menu rather than a single
  // button — open it first, same interaction as CaseActionBar's multi-target
  // case.
  function openChangeState(): void {
    fireEvent.click(screen.getByRole("button", { name: /change state/i }));
  }

  it("dispatches a direct PATCH for a simple transition (IN_PROGRESS -> ON_HOLD)", () => {
    mockQueryResult({ data: { ...BASE_INCIDENT, state: "IN_PROGRESS" } });
    renderPage();
    openChangeState();
    fireEvent.click(screen.getByRole("menuitem", { name: /on hold/i }));
    expect(patchMutateMock).toHaveBeenCalledWith(
      { id: "inc-1", patch: { state: "ON_HOLD" } },
      expect.objectContaining({ onError: expect.any(Function) }),
    );
  });

  it("opens the resolution dialog for RESOLVED instead of PATCHing immediately", () => {
    mockQueryResult({ data: { ...BASE_INCIDENT, state: "IN_PROGRESS" } });
    renderPage();
    openChangeState();
    fireEvent.click(screen.getByRole("menuitem", { name: /resolved/i }));
    expect(patchMutateMock).not.toHaveBeenCalled();
    // The dialog title and its submit button both read "Move to Resolved" —
    // scope to the heading so this doesn't trip over the multiple-match error
    // a plain getByText(/move to resolved/i) would throw.
    expect(screen.getByRole("heading", { name: /move to resolved/i })).toBeInTheDocument();
  });

  it("submits the resolution dialog with state + resolutionCode + resolutionNotes", async () => {
    mockQueryResult({ data: { ...BASE_INCIDENT, state: "IN_PROGRESS" } });
    renderPage();
    openChangeState();
    fireEvent.click(screen.getByRole("menuitem", { name: /resolved/i }));

    fireEvent.mouseDown(
      document
        .getElementById("incident-resolution-code-label")!
        .parentElement!.querySelector('[role="combobox"]')!,
    );
    fireEvent.click(within(screen.getByRole("listbox")).getByText(/^solved \(permanently\)$/i));
    fireEvent.change(screen.getByLabelText(/resolution notes/i), {
      target: { value: "Restarted the service." },
    });
    fireEvent.click(screen.getByRole("button", { name: /^move to resolved$/i }));

    await waitFor(() =>
      expect(patchMutateMock).toHaveBeenCalledWith(
        {
          id: "inc-1",
          patch: {
            state: "RESOLVED",
            resolutionCode: "SOLVED_PERMANENTLY",
            resolutionNotes: "Restarted the service.",
          },
        },
        expect.objectContaining({
          onSuccess: expect.any(Function),
          onError: expect.any(Function),
        }),
      ),
    );
  });

  it("claims an unassigned incident for the signed-in engineer when starting work (-> IN_PROGRESS)", () => {
    mockQueryResult({ data: { ...BASE_INCIDENT, state: "NEW", assignedTo: null } });
    renderPage();
    // NEW has one legal next state, so the bar is a single In Progress button.
    fireEvent.click(screen.getByRole("button", { name: /in progress/i }));
    expect(patchMutateMock).toHaveBeenCalledWith(
      {
        id: "inc-1",
        patch: {
          state: "IN_PROGRESS",
          assignedEngineerId: "00000000-0000-0000-0000-00000000000c",
        },
      },
      expect.objectContaining({ onError: expect.any(Function) }),
    );
  });

  it("does not reassign an already-assigned incident when starting work (-> IN_PROGRESS)", () => {
    mockQueryResult({
      data: {
        ...BASE_INCIDENT,
        state: "NEW",
        assignedTo: { id: "someone-else", name: "Someone Else" },
      },
    });
    renderPage();
    // NEW has one legal next state, so the bar is a single In Progress button.
    fireEvent.click(screen.getByRole("button", { name: /in progress/i }));
    expect(patchMutateMock).toHaveBeenCalledWith(
      { id: "inc-1", patch: { state: "IN_PROGRESS" } },
      expect.objectContaining({ onError: expect.any(Function) }),
    );
  });

  it("asks for confirmation before cancelling, and PATCHes only on confirm", async () => {
    mockQueryResult({ data: { ...BASE_INCIDENT, state: "IN_PROGRESS" } });
    renderPage();
    openChangeState();
    fireEvent.click(screen.getByRole("menuitem", { name: /cancelled/i }));
    expect(patchMutateMock).not.toHaveBeenCalled();
    const dialog = screen.getByRole("dialog", { name: /cancel this incident\?/i });
    fireEvent.click(within(dialog).getByRole("button", { name: /go back/i }));
    expect(patchMutateMock).not.toHaveBeenCalled();

    openChangeState();
    fireEvent.click(screen.getByRole("menuitem", { name: /cancelled/i }));
    fireEvent.click(screen.getByRole("button", { name: /^cancel incident$/i }));
    await waitFor(() =>
      expect(patchMutateMock).toHaveBeenCalledWith(
        { id: "inc-1", patch: { state: "CANCELLED" } },
        expect.objectContaining({ onSuccess: expect.any(Function), onError: expect.any(Function) }),
      ),
    );
  });

  describe("an open outage under the incident", () => {
    const OPEN_OUTAGE = {
      id: "55555555-5555-5555-5555-555555555555",
      number: "OUT0010001",
      shortDescription: "Gateway down",
      begin: "2026-12-01 08:00:00",
      end: null,
    };

    it("holds the resolve back until the outage is ticked, then closes it in the same request", async () => {
      fetchOpenOutagesMock.mockResolvedValueOnce([OPEN_OUTAGE]);
      mockQueryResult({ data: { ...BASE_INCIDENT, state: "IN_PROGRESS" } });
      renderPage();
      openChangeState();
      fireEvent.click(screen.getByRole("menuitem", { name: /resolved/i }));
      fireEvent.mouseDown(
        document
          .getElementById("incident-resolution-code-label")!
          .parentElement!.querySelector('[role="combobox"]')!,
      );
      fireEvent.click(within(screen.getByRole("listbox")).getByText(/^solved \(permanently\)$/i));
      fireEvent.change(screen.getByLabelText(/resolution notes/i), { target: { value: "Restarted." } });
      fireEvent.click(screen.getByRole("button", { name: /^move to resolved$/i }));

      const dialog = await screen.findByRole("dialog", { name: /close this outage too\?/i });
      expect(patchMutateMock).not.toHaveBeenCalled();
      expect(within(dialog).getByText(/close outage OUT0010001 before resolving this incident/i)).toBeInTheDocument();
      const move = within(dialog).getByRole("button", { name: /^move to resolved$/i });
      expect(move).toBeDisabled();

      fireEvent.click(within(dialog).getByRole("checkbox"));
      expect(within(dialog).getAllByText(/outage end/i).length).toBeGreaterThan(0);
      expect(move).toBeEnabled();
      fireEvent.click(move);

      expect(patchMutateMock).toHaveBeenCalledTimes(1);
      const [vars] = patchMutateMock.mock.calls[0] as [{ id: string; patch: Record<string, unknown> }];
      expect(vars.id).toBe("inc-1");
      expect(vars.patch).toMatchObject({ state: "RESOLVED", resolutionCode: "SOLVED_PERMANENTLY" });
      expect(vars.patch.closeOutages).toEqual([
        { outageId: OPEN_OUTAGE.id, end: expect.stringMatching(/^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}$/) },
      ]);
    });

    it("asks the same when cancelling, and going back sends nothing", async () => {
      fetchOpenOutagesMock.mockResolvedValueOnce([OPEN_OUTAGE]);
      mockQueryResult({ data: { ...BASE_INCIDENT, state: "IN_PROGRESS" } });
      renderPage();
      openChangeState();
      fireEvent.click(screen.getByRole("menuitem", { name: /cancelled/i }));
      fireEvent.click(screen.getByRole("button", { name: /^cancel incident$/i }));

      const dialog = await screen.findByRole("dialog", { name: /close this outage too\?/i });
      expect(within(dialog).getByText(/before cancelling this incident/i)).toBeInTheDocument();
      fireEvent.click(within(dialog).getByRole("button", { name: /go back/i }));
      expect(screen.queryByRole("dialog", { name: /close this outage too\?/i })).not.toBeInTheDocument();
      expect(patchMutateMock).not.toHaveBeenCalled();
    });

    it("sends the patch as it is when the outage lookup fails: the backend still refuses it", async () => {
      fetchOpenOutagesMock.mockRejectedValueOnce(new Error("down"));
      mockQueryResult({ data: { ...BASE_INCIDENT, state: "IN_PROGRESS" } });
      renderPage();
      openChangeState();
      fireEvent.click(screen.getByRole("menuitem", { name: /cancelled/i }));
      fireEvent.click(screen.getByRole("button", { name: /^cancel incident$/i }));
      await waitFor(() => expect(patchMutateMock).toHaveBeenCalledTimes(1));
      expect(patchMutateMock.mock.calls[0][0]).toEqual({ id: "inc-1", patch: { state: "CANCELLED" } });
    });
  });

  it("keeps the confirmation open and shows the backend's words when the cancel PATCH is refused", async () => {
    patchMutateMock.mockImplementationOnce(
      (_vars: unknown, opts: { onError: (err: unknown) => void }) =>
        opts.onError(new BackendApiError(400, "Invalid state transition.")),
    );
    mockQueryResult({ data: { ...BASE_INCIDENT, state: "IN_PROGRESS" } });
    renderPage();
    openChangeState();
    fireEvent.click(screen.getByRole("menuitem", { name: /cancelled/i }));
    fireEvent.click(screen.getByRole("button", { name: /^cancel incident$/i }));

    await waitFor(() =>
      expect(showErrorMock).toHaveBeenCalledWith("Invalid state transition.", expect.any(BackendApiError)),
    );
    // Still open, so a refused cancellation never looks finished.
    expect(screen.getByRole("dialog", { name: /cancel this incident\?/i })).toBeInTheDocument();
  });

  it("asks for the same confirmation when the Edit dialog sets Cancelled, keeping its other edits", async () => {
    // Every field the Edit dialog requires before Save is enabled.
    mockQueryResult({
      data: {
        ...BASE_INCIDENT,
        state: "IN_PROGRESS",
        category: "SERVICE_INTERRUPTION",
        contactType: "PHONE",
        impact: "MEDIUM",
        urgency: "MEDIUM",
      },
    });
    renderPage();
    fireEvent.click(screen.getByRole("button", { name: /^edit$/i }));
    const edit = screen.getByRole("dialog");
    fireEvent.change(within(edit).getByLabelText(/subject/i), { target: { value: "Duplicate of INC0000001" } });
    fireEvent.mouseDown(within(edit).getByRole("combobox", { name: /state/i }));
    fireEvent.click(within(screen.getByRole("listbox")).getByRole("option", { name: /cancelled/i }));
    fireEvent.click(within(edit).getByRole("button", { name: /^save$/i }));
    expect(patchMutateMock).not.toHaveBeenCalled();

    // Go back returns to the Edit dialog with nothing sent.
    fireEvent.click(screen.getByRole("button", { name: /go back/i }));
    expect(screen.queryByRole("dialog", { name: /cancel this incident\?/i })).not.toBeInTheDocument();
    expect(patchMutateMock).not.toHaveBeenCalled();

    fireEvent.click(within(edit).getByRole("button", { name: /^save$/i }));
    fireEvent.click(screen.getByRole("button", { name: /^cancel incident$/i }));
    await waitFor(() => expect(patchMutateMock).toHaveBeenCalledTimes(1));
    expect(patchMutateMock).toHaveBeenCalledWith(
      {
        id: "inc-1",
        patch: expect.objectContaining({ state: "CANCELLED", subject: "Duplicate of INC0000001" }),
      },
      expect.objectContaining({ onSuccess: expect.any(Function), onError: expect.any(Function) }),
    );
  });

  it("never sends a pending cancellation to another incident when the id changes under it", () => {
    // With case tabs off the page stays mounted across an id change.
    function GoToOtherIncident(): JSX.Element {
      const navigate = useNavigate();
      return <button type="button" data-testid="go-inc-2" onClick={() => navigate("/operations/incidents/inc-2")} />;
    }
    mockQueryResult({ data: { ...BASE_INCIDENT, state: "IN_PROGRESS" } });
    render(
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <MemoryRouter initialEntries={["/operations/incidents/inc-1"]}>
          <Routes>
            <Route
              path="/operations/incidents/:id"
              element={
                <>
                  <CsmIncidentDetailPage />
                  <GoToOtherIncident />
                </>
              }
            />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    );
    openChangeState();
    fireEvent.click(screen.getByRole("menuitem", { name: /cancelled/i }));
    expect(screen.getByRole("dialog", { name: /cancel this incident\?/i })).toBeInTheDocument();

    mockQueryResult({ data: { ...BASE_INCIDENT, id: "inc-2", number: "INC0099999", state: "IN_PROGRESS" } });
    fireEvent.click(screen.getByTestId("go-inc-2"));

    expect(screen.queryByRole("dialog", { name: /cancel this incident\?/i })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /^cancel incident$/i })).not.toBeInTheDocument();
    expect(patchMutateMock).not.toHaveBeenCalled();
  });

  it("offers no Cancelled on a NEW incident", () => {
    mockQueryResult({ data: { ...BASE_INCIDENT, state: "NEW" } });
    renderPage();
    expect(screen.queryByRole("button", { name: /change state/i })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /cancelled/i })).not.toBeInTheDocument();
  });

  it("renders no state-transition buttons for a terminal incident (CLOSED)", () => {
    mockQueryResult({ data: { ...BASE_INCIDENT, state: "CLOSED" } });
    renderPage();
    expect(screen.queryByRole("button", { name: /in progress/i })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /change state/i })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /cancelled/i })).not.toBeInTheDocument();
  });

  it("renders no state-transition buttons for a terminal incident (CANCELLED)", () => {
    mockQueryResult({ data: { ...BASE_INCIDENT, state: "CANCELLED" } });
    renderPage();
    expect(screen.queryByRole("button", { name: /in progress/i })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /change state/i })).not.toBeInTheDocument();
  });
});

describe("CsmIncidentDetailPage — Escalate to specialist team", () => {
  // Mirrors ServiceNow, which shows "Escalate to Special Ops" only while
  // canEscalateToSpecialOps holds; the backend sends that as the flag.
  const button = (): HTMLElement | null =>
    screen.queryByRole("button", { name: /escalate to specialist team/i });

  it("is offered when the backend says the incident can be handed off", () => {
    mockQueryResult({
      data: {
        ...BASE_INCIDENT,
        canHandOffToSpecialist: true,
        assignedTo: { id: "u-1", name: "Jane Doe" },
      },
    });
    renderPage();
    expect(button()).toBeEnabled();
  });

  it("is hidden when the backend says it cannot (not In Progress, unrouted service, or already with Special Ops)", () => {
    mockQueryResult({ data: { ...BASE_INCIDENT, canHandOffToSpecialist: false } });
    renderPage();
    expect(button()).not.toBeInTheDocument();
  });

  it("stays offered when the backend does not say (ServiceNow data source)", () => {
    mockQueryResult({ data: BASE_INCIDENT });
    renderPage();
    expect(button()).toBeInTheDocument();
  });

  it("is disabled, saying why, while nobody is assigned: the assignee answers for the SME page", () => {
    mockQueryResult({ data: { ...BASE_INCIDENT, canHandOffToSpecialist: true, assignedTo: null } });
    renderPage();
    expect(button()).toBeDisabled();
    expect(
      screen.getByLabelText(`Escalate to specialist team: ${HANDOFF_NEEDS_ASSIGNEE_REASON}`),
    ).toBeInTheDocument();
  });
});

describe("CsmIncidentDetailPage — caller without write access (own incidents only)", () => {
  beforeEach(() => {
    accessMock.canWrite = false;
    accessMock.canAssignIncidentToSelf = true;
  });
  afterEach(() => {
    accessMock.canWrite = true;
    accessMock.canAssignIncidentToSelf = true;
  });

  it("hides the escalate, Create and Edit controls", () => {
    mockQueryResult({ data: BASE_INCIDENT });
    renderPage();

    expect(screen.queryByRole("button", { name: /escalate to specialist team/i })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /^create$/i })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /^edit$/i })).not.toBeInTheDocument();
  });

  it("offers In Progress on a new, unassigned incident, and it claims the incident", () => {
    mockQueryResult({ data: { ...BASE_INCIDENT, state: "NEW", assignedTo: null } });
    renderPage();

    expect(screen.queryByRole("button", { name: "Assign to me" })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /in progress/i }));
    expect(patchMutateMock).toHaveBeenCalledWith(
      {
        id: "inc-1",
        patch: { state: "IN_PROGRESS", assignedEngineerId: "00000000-0000-0000-0000-00000000000c" },
      },
      expect.any(Object),
    );
  });

  it("offers Change state on an incident assigned to the caller", () => {
    mockQueryResult({
      data: {
        ...BASE_INCIDENT,
        state: "IN_PROGRESS",
        assignedTo: { id: "00000000-0000-0000-0000-00000000000c", name: "Me" },
      },
    });
    renderPage();

    expect(screen.getByRole("button", { name: /change state/i })).toBeInTheDocument();
    // Still no Create, Edit or escalation for this caller.
    expect(screen.queryByRole("button", { name: /^edit$/i })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /^create$/i })).not.toBeInTheDocument();
  });

  it("offers no lifecycle button on an incident assigned to someone else", () => {
    mockQueryResult({
      data: { ...BASE_INCIDENT, state: "IN_PROGRESS", assignedTo: { id: "someone-else", name: "Someone Else" } },
    });
    renderPage();

    expect(screen.queryByRole("button", { name: /change state/i })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /in progress/i })).not.toBeInTheDocument();
  });
});

describe("CsmIncidentDetailPage — Create change request entry point", () => {
  // Regression/new-feature test: this action used to not exist at all on the
  // incident detail page (unlike the service request's own "Create change
  // request…" action) — see CreateChangeRequestFromIncidentNavState's doc
  // comment for why the create form still gates submitting on this pre-fill
  // until the backend accepts an incident-linked change request.
  it("navigates to the change-request create form with this incident pre-selected as the intended parent", () => {
    mockQueryResult({ data: BASE_INCIDENT });
    renderPage();

    fireEvent.click(screen.getByRole("button", { name: /^create$/i }));
    fireEvent.click(screen.getByRole("menuitem", { name: /create change request/i }));

    expect(navigateMock).toHaveBeenCalledWith("/operations/change-requests/new", {
      state: {
        incidentId: "inc-1",
        incidentNumber: "INC0012345",
        incidentSubject: "Gateway 502s",
      },
    });
  });
});

describe("CsmIncidentDetailPage — reports its own draft state to the tab strip", () => {
  // Regression test for bug: this page only called `useReportCaseTabMeta`,
  // not `useReportCaseTabDraft` (unlike `CsmCaseDetailPage`, which calls
  // both) — its tab's `hasDraft` never became `true`, so closing an
  // incident's tab with a reply half-written skipped the discard-confirm
  // dialog entirely, unlike a case tab in the same situation.
  it("closing this incident's tab with an open (unsent) reply asks for confirmation, same as a case tab does", async () => {
    localStorage.setItem("csm.caseTabs.enabled", "1");
    mockQueryResult({ data: BASE_INCIDENT });
    renderPageWithOpenTab();

    fireEvent.click(screen.getByText("open-tab"));
    fireEvent.click(screen.getByText("Add a comment…"));

    fireEvent.click(screen.getByText("close-tab"));
    expect(screen.getByText("Close this case tab?")).toBeInTheDocument();
  });

  it("closing this incident's tab with no reply open closes it immediately, without confirming", async () => {
    localStorage.setItem("csm.caseTabs.enabled", "1");
    mockQueryResult({ data: BASE_INCIDENT });
    renderPageWithOpenTab();

    fireEvent.click(screen.getByText("open-tab"));
    fireEvent.click(screen.getByText("close-tab"));
    expect(screen.queryByText("Close this case tab?")).not.toBeInTheDocument();
  });
});

describe("CsmIncidentDetailPage — Channel through the incident lifecycle", () => {
  const ME_ID = "00000000-0000-0000-0000-00000000000c";
  const RESOLUTION = {
    resolutionCode: "SOLVED_PERMANENTLY",
    resolutionNotes: "Rolled back the bad gateway config.",
  } as const;
  // Same record at each lifecycle stage, as GET /incidents/{id} returns it
  // after the previous transition: Channel (wire field `contactType`) set at
  // create time, no subcategory.
  const atStage = (state: BeIncidentDetail["state"]): BeIncidentDetail => ({
    ...BASE_INCIDENT,
    state,
    category: "SERVICE_INTERRUPTION",
    subcategory: null,
    contactType: "PHONE",
    assignedTo: state === "NEW" ? null : { id: ME_ID, name: "Jane Doe" },
  });

  /** The Details tab's Channel cell: its label and the value beside it. */
  const expectChannelShown = (stage: string): void => {
    goToTab(/details/i);
    expect(screen.queryByText(/contact type/i), stage).not.toBeInTheDocument();
    const label = screen.getByText("Channel");
    expect(label.parentElement, stage).toHaveTextContent(/^Channel\s*PHONE$/);
  };

  /** A state with exactly one legal next state (NEW) renders it as a single button. */
  const clickSingleAction = (target: RegExp): void => {
    expect(screen.queryByRole("button", { name: /change state/i })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: target }));
  };

  /** A state with several legal next states renders them in the "Change state" menu. */
  const chooseFromMenu = (target: RegExp): void => {
    fireEvent.click(screen.getByRole("button", { name: /change state/i }));
    fireEvent.click(screen.getByRole("menuitem", { name: target }));
  };

  const submitResolutionDialog = (submit: RegExp): void => {
    fireEvent.mouseDown(
      document
        .getElementById("incident-resolution-code-label")!
        .parentElement!.querySelector('[role="combobox"]')!,
    );
    fireEvent.click(within(screen.getByRole("listbox")).getByText(/^solved \(permanently\)$/i));
    fireEvent.change(screen.getByLabelText(/resolution notes/i), {
      target: { value: RESOLUTION.resolutionNotes },
    });
    fireEvent.click(screen.getByRole("button", { name: submit }));
  };

  const lastPatch = (): Record<string, unknown> => {
    const calls = patchMutateMock.mock.calls;
    expect(calls.length).toBeGreaterThan(0);
    return (calls[calls.length - 1][0] as { patch: Record<string, unknown> }).patch;
  };

  it("labels the field Channel and keeps its value at every stage, New -> In Progress -> Resolved -> Closed", async () => {
    // New: start work (claims the unassigned incident).
    mockQueryResult({ data: atStage("NEW") });
    const newStage = renderPage();
    expectChannelShown("NEW");
    clickSingleAction(/in progress/i);
    expect(lastPatch()).toEqual({ state: "IN_PROGRESS", assignedEngineerId: ME_ID });
    newStage.unmount();

    // In Progress: resolve through the resolution dialog.
    mockQueryResult({ data: atStage("IN_PROGRESS") });
    const inProgress = renderPage();
    expectChannelShown("IN_PROGRESS");
    chooseFromMenu(/resolved/i);
    submitResolutionDialog(/^move to resolved$/i);
    await waitFor(() => expect(lastPatch()).toEqual({ state: "RESOLVED", ...RESOLUTION }));
    inProgress.unmount();

    // Resolved: close, which also goes through the resolution dialog.
    mockQueryResult({ data: atStage("RESOLVED") });
    const resolved = renderPage();
    expectChannelShown("RESOLVED");
    chooseFromMenu(/closed/i);
    submitResolutionDialog(/^move to closed$/i);
    await waitFor(() => expect(lastPatch()).toMatchObject({ state: "CLOSED" }));
    resolved.unmount();

    // Closed: terminal, and Channel is still shown.
    mockQueryResult({ data: atStage("CLOSED") });
    renderPage();
    expectChannelShown("CLOSED");
    expect(screen.queryByRole("button", { name: /change state/i })).not.toBeInTheDocument();

    // No transition re-sent (or cleared) the channel or the subcategory.
    expect(patchMutateMock).toHaveBeenCalledTimes(3);
    for (const [{ patch }] of patchMutateMock.mock.calls as Array<[{ patch: Record<string, unknown> }]>) {
      expect(patch).not.toHaveProperty("contactType");
      expect(patch).not.toHaveProperty("subcategory");
    }
  // Four full page renders plus two resolution dialogs in one test: about 1s
  // alone, but several times that when the whole suite runs in parallel on a
  // shared runner, which overran the 5s default ("Test timed out"). The
  // assertions are unchanged; only the wall-clock allowance is.
  }, 30_000);
});

describe("CsmIncidentDetailPage — parent and child incidents", () => {
  function openResolveDialog(): void {
    fireEvent.click(screen.getByRole("button", { name: /change state/i }));
    fireEvent.click(screen.getByRole("menuitem", { name: /resolved/i }));
  }

  it("shows a child's parent incident in the Overview, linking to it with Back returning here", () => {
    mockQueryResult({ data: BASE_INCIDENT });
    renderPage();

    const label = screen.getByText("Parent incident");
    const cell = label.parentElement as HTMLElement;
    within(cell)
      .getByText("INC0011111")
      .closest('[role="button"]')
      ?.dispatchEvent(new MouseEvent("click", { bubbles: true }));
    expect(navigateMock).toHaveBeenCalledWith("/operations/incidents/inc-parent", {
      state: { from: "/operations/incidents/inc-1" },
    });
  });

  it("has no Parent incident cell in the Overview for an incident without one", () => {
    mockQueryResult({ data: { ...BASE_INCIDENT, parentIncident: null } });
    renderPage();
    expect(screen.queryByText("Parent incident")).not.toBeInTheDocument();
  });

  it("says how many open child incidents resolving will also resolve, not counting finished ones", () => {
    childIncidentRows = [
      { id: "c1", subject: "New one", state: "NEW" },
      { id: "c2", subject: "On hold one", state: "ON_HOLD" },
      { id: "c3", subject: "Working one", state: "IN_PROGRESS" },
      { id: "c4", subject: "Resolved one", state: "RESOLVED" },
      { id: "c5", subject: "Closed one", state: "CLOSED" },
      { id: "c6", subject: "Cancelled one", state: "CANCELLED" },
    ];
    mockQueryResult({ data: { ...BASE_INCIDENT, state: "IN_PROGRESS" } });
    renderPage();
    openResolveDialog();

    expect(
      within(screen.getByRole("dialog")).getByText(/this will also resolve 3 open child incidents/i),
    ).toBeInTheDocument();
  });

  it("warns, before resolving a smart incident, that its open linked incidents are resolved too", () => {
    smartIncidentData = {
      incidentId: "inc-1",
      partOf: [],
      smartIncident: {
        title: "t",
        summary: "s",
        reasoning: "r",
        aiGenerated: true,
        leftover: false,
        mode: "on",
        analysisStatus: "SUCCEEDED",
        service: "checkout",
        environment: "prod",
        windowStart: "2026-12-01T10:00:00Z",
        windowEnd: "2026-12-01T10:02:00Z",
        rootCauses: [],
        members: [
          { alertId: "a1", alertNumber: "ALT1", source: "g", metricName: "m", severity: "critical", receivedOn: null, incidentId: "m1", incidentNumber: "INC0020001", incidentState: "NEW" },
          { alertId: "a2", alertNumber: "ALT2", source: "g", metricName: "m", severity: "critical", receivedOn: null, incidentId: "m2", incidentNumber: "INC0020002", incidentState: "RESOLVED" },
        ],
      },
    };
    try {
      mockQueryResult({ data: { ...BASE_INCIDENT, state: "IN_PROGRESS" } });
      renderPage();
      openResolveDialog();
      const warning = within(screen.getByRole("dialog")).getByTestId("smart-resolve-warning");
      expect(warning).toHaveTextContent("all 1 open incident linked to it: INC0020001");
      expect(warning).not.toHaveTextContent("INC0020002");
    } finally {
      smartIncidentData = null;
    }
  });

  it("does not mention child incidents when every child is already finished", () => {
    childIncidentRows = [{ id: "c4", subject: "Resolved one", state: "RESOLVED" }];
    mockQueryResult({ data: { ...BASE_INCIDENT, state: "IN_PROGRESS" } });
    renderPage();
    openResolveDialog();

    expect(within(screen.getByRole("dialog")).queryByText(/child incident/i)).not.toBeInTheDocument();
  });
});

describe("CsmIncidentDetailPage — resolution", () => {
  const RESOLVED: BeIncidentDetail = {
    ...BASE_INCIDENT,
    state: "RESOLVED",
    resolutionCode: "SOLVED_PERMANENTLY",
    resolutionNotes: "Rolled back the bad config.\nVerified the gateway.",
    resolvedBy: "Jane Doe",
    resolvedOn: "2026-02-03T04:05:06Z",
    resolvedWithParent: false,
  };

  it("shows the code's label, the notes, who resolved it and when", () => {
    mockQueryResult({ data: RESOLVED });
    renderPage();

    const card = screen.getByTestId("incident-resolution");
    expect(within(card).getByText("Solved (Permanently)")).toBeInTheDocument();
    expect(within(card).getByText(/Rolled back the bad config\./)).toBeInTheDocument();
    expect(within(card).getByText("Jane Doe")).toBeInTheDocument();
    expect(within(card).getByText("Resolved on").parentElement).not.toHaveTextContent(/—$/);
    expect(within(card).queryByText("Resolved with parent incident")).not.toBeInTheDocument();
  });

  it("names the parent incident for a child resolved with it", () => {
    mockQueryResult({ data: { ...RESOLVED, resolvedWithParent: true } });
    renderPage();

    const card = screen.getByTestId("incident-resolution");
    const cell = within(card).getByText("Resolved with parent incident").parentElement as HTMLElement;
    expect(within(cell).getByText("INC0011111")).toBeInTheDocument();
  });

  it("shows a code it has no label for as stored", () => {
    mockQueryResult({ data: { ...RESOLVED, resolutionCode: "SOME_NEW_CODE" } });
    renderPage();
    expect(within(screen.getByTestId("incident-resolution")).getByText("SOME_NEW_CODE")).toBeInTheDocument();
  });

  it("is shown for a Closed incident and hidden once it is re-opened", () => {
    mockQueryResult({ data: { ...RESOLVED, state: "CLOSED" } });
    const closed = renderPage();
    expect(screen.getByTestId("incident-resolution")).toBeInTheDocument();
    closed.unmount();

    mockQueryResult({ data: { ...RESOLVED, state: "IN_PROGRESS" } });
    renderPage();
    expect(screen.queryByTestId("incident-resolution")).not.toBeInTheDocument();
  });
});

describe("CsmIncidentDetailPage — Back restores the list's own way back", () => {
  // Operations reached from a dashboard is `{ from: <dashboard> }`; its row
  // nests that as `parentState`, and Back must hand it back, or Operations
  // loses its own Back button.
  it("goes back to the list with the list's own state", () => {
    navigateMock.mockClear();
    renderPage({
      pathname: "/operations/incidents/inc-1",
      state: { from: "/operations?tab=x", parentState: { from: "/dashboard/my/d-1" } },
    });
    fireEvent.click(screen.getByRole("button", { name: "Back" }));
    expect(navigateMock).toHaveBeenLastCalledWith("/operations?tab=x", { state: { from: "/dashboard/my/d-1" } });
  });
});
