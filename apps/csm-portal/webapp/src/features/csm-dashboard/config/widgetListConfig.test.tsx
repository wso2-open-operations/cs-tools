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

import { fireEvent, render, screen, within } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router";
import { afterEach, describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";

const postMock = vi.fn();

vi.mock("@api/backend/client", () => ({
  useBackendApi: () => ({ post: postMock }),
}));
// widgetListConfig.tsx pulls in useTimeSheets.ts (time_card's own mapper),
// which reads `window.config` at module load via `@config/apiConfig` --
// unavailable under vitest (see apps/csm-portal/webapp/CLAUDE.md).
vi.mock("@config/apiConfig", () => ({
  apiConfig: { backendUrl: "https://example.test" },
}));
// CaseWidgetList's own "Customise columns" wiring needs both of these --
// neither provider is set up by `renderRenderer` below.
// `mockUserRoles` lets a test sign in with a role (the project list's Usage
// column needs one that may open Usage Metrics); every other test has none.
let mockUserRoles: string[] | undefined;
vi.mock("@context/current-user/CurrentUserContext", () => ({
  useCurrentUser: () => ({ user: { id: "user-1", roles: mockUserRoles }, isLoading: false, isError: false }),
}));
vi.mock("@hooks/useIdTokenClaims", () => ({
  useIdTokenClaims: () => ({ email: "agent@example.test" }),
}));
// The PLG rows mask the name and email; nothing is revealed here.
vi.mock("@features/plg/api/hooks", () => ({
  useCompanyReveal: () => ({ identity: undefined }),
}));

import { WIDGET_LIST_RENDERERS } from "@features/csm-dashboard/config/widgetListConfig";
import { formatBackendTimestampForDisplay } from "@utils/dateTime";

function LocationProbe() {
  const location = useLocation();
  return (
    <div data-testid="location-probe" data-search={location.search}>
      {location.pathname}
    </div>
  );
}

/** Renders one renderer at `/dashboard`, with a matching destination route so
 * a row click's navigation is observable via `LocationProbe`, the same
 * pattern `DashboardWidgetTile.test.tsx`/`DashboardMiniTable.test.tsx` use. */
function renderRenderer(ui: React.ReactElement, destinationPath: string) {
  return render(
    <MemoryRouter initialEntries={["/dashboard"]}>
      <Routes>
        <Route path="/dashboard" element={ui} />
        <Route path={destinationPath} element={<LocationProbe />} />
      </Routes>
    </MemoryRouter>,
  );
}

describe("widgetListConfig — quick-preview icon per resourceType", () => {
  it("incident: renders the preview icon, opens the drawer without navigating, row click still navigates", () => {
    const Renderer = WIDGET_LIST_RENDERERS.incident;
    renderRenderer(
      <Renderer
        resourceType="incident"
        items={[
          {
            id: "inc-1",
            number: "INC0000001",
            subject: "Something broke",
            state: "in_progress",
            priority: "HIGH",
          },
        ]}
        isLoading={false}
      />,
      "/operations/incidents/:id",
    );

    fireEvent.click(screen.getByRole("button", { name: /quick preview inc0000001/i }));
    expect(screen.getAllByText("Something broke").length).toBeGreaterThan(0);
    expect(screen.queryByTestId("location-probe")).not.toBeInTheDocument();

    // Closing, then clicking the row itself navigates.
    fireEvent.click(screen.getByLabelText("Close preview"));
    fireEvent.click(screen.getByText("INC0000001"));
    expect(screen.getByTestId("location-probe")).toHaveTextContent("/operations/incidents/inc-1");
  });

  it("change_request: renders the preview icon and opens the drawer without navigating", () => {
    const Renderer = WIDGET_LIST_RENDERERS.change_request;
    renderRenderer(
      <Renderer
        resourceType="change_request"
        items={[
          {
            id: "cr-1",
            number: "CHG0000001",
            subject: "Upgrade the cluster",
            state: "scheduled",
            impact: "high",
          },
        ]}
        isLoading={false}
      />,
      "/operations/change-requests/:id",
    );

    fireEvent.click(screen.getByRole("button", { name: /quick preview chg0000001/i }));
    expect(screen.getAllByText("Upgrade the cluster").length).toBeGreaterThan(0);
    expect(screen.queryByTestId("location-probe")).not.toBeInTheDocument();
  });

  it("problem: renders the preview icon and opens the drawer without navigating", () => {
    const Renderer = WIDGET_LIST_RENDERERS.problem;
    renderRenderer(
      <Renderer
        resourceType="problem"
        items={[{ id: "prb-1", number: "PRB0000001", subject: "Recurring failure", state: "open" }]}
        isLoading={false}
      />,
      "/operations/problems/:id",
    );

    fireEvent.click(screen.getByRole("button", { name: /quick preview prb0000001/i }));
    expect(screen.getAllByText("Recurring failure").length).toBeGreaterThan(0);
    expect(screen.queryByTestId("location-probe")).not.toBeInTheDocument();
  });

  it("account: renders the preview icon, opens the drawer without navigating, row click still navigates", () => {
    const Renderer = WIDGET_LIST_RENDERERS.account;
    renderRenderer(
      <Renderer
        resourceType="account"
        items={[{ id: "acc-1", name: "Acme Corp", tier: "enterprise", region: "us-east" }]}
        isLoading={false}
      />,
      "/customers/accounts/:id",
    );

    fireEvent.click(screen.getByRole("button", { name: /quick preview acme corp/i }));
    expect(screen.getAllByText("Acme Corp").length).toBeGreaterThan(0);
    expect(screen.queryByTestId("location-probe")).not.toBeInTheDocument();

    fireEvent.click(screen.getByLabelText("Close preview"));
    fireEvent.click(screen.getByText("us-east"));
    expect(screen.getByTestId("location-probe")).toHaveTextContent("/customers/accounts/acc-1");
  });

  it("project: renders the preview icon and opens the drawer without navigating", () => {
    const Renderer = WIDGET_LIST_RENDERERS.project;
    renderRenderer(
      <Renderer
        resourceType="project"
        items={[
          {
            id: "proj-1",
            name: "Support Platform",
            key: "SPT",
            subscriptionType: "subscription",
            closureState: "open",
          },
        ]}
        isLoading={false}
      />,
      "/customers/projects/:id",
    );

    fireEvent.click(screen.getByRole("button", { name: /quick preview support platform/i }));
    expect(screen.getAllByText("Support Platform").length).toBeGreaterThan(0);
    expect(screen.queryByTestId("location-probe")).not.toBeInTheDocument();
  });

  describe("project: License downloaded column", () => {
    const Renderer = WIDGET_LIST_RENDERERS.project;
    const items = [
      { id: "p-1", name: "Support Platform", key: "SPT", closureState: "open", licenseDownloadedOn: "2026-10-01T10:20:27Z" },
      { id: "p-2", name: "Other Project", key: "OTH", closureState: "open" },
    ];
    const renderProjects = (filters: Record<string, unknown> | undefined) =>
      renderRenderer(<Renderer resourceType="project" items={items} isLoading={false} filters={filters} />, "/x");

    it("shows when each project downloaded its license, with a dash for one with no date", () => {
      renderProjects({ licenseDownloaded: true });

      expect(screen.getByText("License downloaded")).toBeInTheDocument();
      const when = formatBackendTimestampForDisplay("2026-10-01T10:20:27Z", {
        year: "numeric",
        month: "short",
        day: "numeric",
        hour: "numeric",
        minute: "2-digit",
      });
      expect(screen.getByText(when!)).toBeInTheDocument();
      expect(screen.getByText("—")).toBeInTheDocument();
    });

    it("shows for a download window alone, and not for the rest", () => {
      const { unmount } = renderProjects({ licenseDownloadedFrom: "2026-09-01" });
      expect(screen.getByText("License downloaded")).toBeInTheDocument();
      unmount();

      for (const filters of [undefined, {}, { licenseDownloaded: false }, { usagePublished: true }]) {
        const { unmount: done } = renderProjects(filters);
        expect(screen.queryByText("License downloaded")).not.toBeInTheDocument();
        done();
      }
    });
  });

  describe("project: Usage column", () => {
    const Renderer = WIDGET_LIST_RENDERERS.project;
    const items = [{ id: "6a0e1b52-0000-4000-8000-000000000001", name: "Support Platform", key: "SPT", closureState: "open" }];
    const renderProjects = (filters: Record<string, unknown> | undefined) =>
      renderRenderer(<Renderer resourceType="project" items={items} isLoading={false} filters={filters} />, "/usage-metrics");
    const usageButton = () => screen.queryByRole("button", { name: /open usage metrics for support platform/i });

    afterEach(() => {
      mockUserRoles = undefined;
    });

    it("opens that project's Usage Metrics page from a list of projects that published usage", () => {
      mockUserRoles = ["usage_metrics_viewer"];
      renderProjects({ usagePublished: true, usagePublishedFrom: "2026-11-09", usagePublishedTo: "2026-12-08" });

      expect(screen.getByText("Usage")).toBeInTheDocument();
      fireEvent.click(usageButton()!);

      const probe = screen.getByTestId("location-probe");
      expect(probe).toHaveTextContent("/usage-metrics");
      const params = new URLSearchParams(probe.getAttribute("data-search") ?? "");
      expect(params.get("projectId")).toBe("6a0e1b52-0000-4000-8000-000000000001");
      expect(params.get("projectName")).toBe("SPT – Support Platform");
    });

    it("has no Usage column without a usage filter, or for projects with no usage", () => {
      mockUserRoles = ["usage_metrics_viewer"];
      for (const filters of [undefined, {}, { licenseDownloaded: true }, { usagePublished: false, usagePublishedFrom: "2026-11-09" }]) {
        const { unmount } = renderProjects(filters);
        expect(usageButton()).not.toBeInTheDocument();
        expect(screen.queryByText("Usage")).not.toBeInTheDocument();
        unmount();
      }
    });

    it("has no Usage column for a role that may not open Usage Metrics", () => {
      mockUserRoles = ["viewer"];
      renderProjects({ usagePublished: true });
      expect(usageButton()).not.toBeInTheDocument();
      expect(screen.queryByText("Usage")).not.toBeInTheDocument();
    });
  });

  it("user: renders the preview icon and opens the drawer without navigating", () => {
    const Renderer = WIDGET_LIST_RENDERERS.user;
    renderRenderer(
      <Renderer
        resourceType="user"
        items={[
          {
            id: "user-1",
            userName: "jane.doe",
            name: "Jane Doe",
            email: "jane.doe@example.com",
            active: true,
          },
        ]}
        isLoading={false}
      />,
      "/people/:id",
    );

    fireEvent.click(screen.getByRole("button", { name: /quick preview jane doe/i }));
    expect(screen.getAllByText("Jane Doe").length).toBeGreaterThan(0);
    expect(screen.queryByTestId("location-probe")).not.toBeInTheDocument();
  });

  it("product_vulnerability: renders the preview icon and opens the drawer without navigating", () => {
    const Renderer = WIDGET_LIST_RENDERERS.product_vulnerability;
    renderRenderer(
      <Renderer
        resourceType="product_vulnerability"
        items={[
          {
            id: "vuln-1",
            cveId: "CVE-2026-0001",
            productName: "API Manager",
            priority: "Critical",
          },
        ]}
        isLoading={false}
      />,
      "/security-center/vulnerabilities/:id",
    );

    fireEvent.click(screen.getByRole("button", { name: /quick preview cve-2026-0001/i }));
    expect(screen.getAllByText("CVE-2026-0001").length).toBeGreaterThan(0);
    expect(screen.queryByTestId("location-probe")).not.toBeInTheDocument();
  });

  it("case: renders an Assignee column, falling back to Unassigned when no engineer is assigned", () => {
    const Renderer = WIDGET_LIST_RENDERERS.case;
    renderRenderer(
      <Renderer
        resourceType="case"
        items={[
          {
            id: "case-1",
            caseNumber: "CS0000001",
            subject: "Cluster degraded",
            assignedEngineer: { id: "u-1", email: "jane.doe@example.com", name: "Jane Doe" },
          },
          {
            id: "case-2",
            caseNumber: "CS0000002",
            subject: "Login failing",
            assignedEngineer: null,
          },
        ]}
        isLoading={false}
      />,
      "/cases/:id",
    );

    expect(screen.getByText("Assignee")).toBeInTheDocument();
    expect(screen.getByText("Jane Doe")).toBeInTheDocument();
    expect(screen.getByText("Unassigned")).toBeInTheDocument();
  });

  it("case: shows a 'Customise columns' picker on the dashboard tile, offering Severity", () => {
    // Reported live: the "Customise columns" control was missing on every
    // dashboard tile showing a case-family list (e.g. the "My Work" widget),
    // even though the main Cases tab, and this widget's own "View more"
    // preview, both already had it.
    const Renderer = WIDGET_LIST_RENDERERS.case;
    renderRenderer(
      <Renderer
        resourceType="case"
        items={[{ id: "case-1", caseNumber: "CS0000001", subject: "Cluster degraded" }]}
        isLoading={false}
      />,
      "/cases/:id",
    );

    fireEvent.click(screen.getByRole("button", { name: "Customise columns" }));
    const picker = screen.getByRole("list", { name: "Customise columns" });
    expect(within(picker).getByText("Severity")).toBeInTheDocument();
  });

  it("service_request: offers a Severity column in the picker, like case", () => {
    // A service request carries an internal S1-S4 severity, so the shared
    // case-family renderer offers the column for it too.
    const Renderer = WIDGET_LIST_RENDERERS.service_request;
    renderRenderer(
      <Renderer
        resourceType="service_request"
        items={[{ id: "sr-1", caseNumber: "CS0000002", subject: "Need a new environment" }]}
        isLoading={false}
      />,
      "/operations/service-requests/:id",
    );

    fireEvent.click(screen.getByRole("button", { name: "Customise columns" }));
    const picker = screen.getByRole("list", { name: "Customise columns" });
    expect(within(picker).getByText("Severity")).toBeInTheDocument();
  });

  it("security_report_analysis: does not offer a Severity column in the picker", () => {
    // Severity is not a concept for every case-family type; a widget for one
    // without it sharing this same renderer must not offer a column that
    // would only ever render "—".
    const Renderer = WIDGET_LIST_RENDERERS.security_report_analysis;
    renderRenderer(
      <Renderer
        resourceType="security_report_analysis"
        items={[{ id: "sra-1", caseNumber: "CS0000003", subject: "Report" }]}
        isLoading={false}
      />,
      "/security-center/:id",
    );

    fireEvent.click(screen.getByRole("button", { name: "Customise columns" }));
    expect(screen.queryByText("Severity")).not.toBeInTheDocument();
  });

  it("case_feedback: renders both the internal case id and the case number, falling back to the raw caseId when neither resolved", () => {
    const Renderer = WIDGET_LIST_RENDERERS.case_feedback;
    renderRenderer(
      <Renderer
        resourceType="case_feedback"
        items={[
          {
            instanceId: "fb-1",
            caseId: "case-1",
            caseNumber: "CS0440709",
            caseInternalId: "SCTPSUB-88",
            rating: 4,
            ratingLabel: "Satisfied",
            comment: null,
            submittedAt: "2026-08-03T04:37:50Z",
            submitterName: "Jane Customer",
          },
          {
            instanceId: "fb-2",
            caseId: "case-2",
            caseNumber: null,
            caseInternalId: null,
            rating: 5,
            ratingLabel: "Very Satisfied",
            comment: null,
            submittedAt: "2026-08-17T06:17:56Z",
            submitterName: null,
          },
        ]}
        isLoading={false}
      />,
      "/cases/:id",
    );

    expect(screen.getByText("SCTPSUB-88")).toBeInTheDocument();
    expect(screen.getByText("CS0440709")).toBeInTheDocument();
    expect(screen.getByText("case-2")).toBeInTheDocument();
    expect(screen.getByText("Jane Customer")).toBeInTheDocument();
    expect(screen.getByText("Customer")).toBeInTheDocument();
  });

  it("call_request: renders the preview icon, opens the existing detail modal without navigating the owning case", () => {
    const Renderer = WIDGET_LIST_RENDERERS.call_request;
    renderRenderer(
      <Renderer
        resourceType="call_request"
        items={[
          {
            id: "call-1",
            number: "CALL0000001",
            reason: "Escalation review",
            case: { id: "case-1", number: "CS0001" },
          },
        ]}
        isLoading={false}
      />,
      "/cases/:id",
    );

    fireEvent.click(screen.getByRole("button", { name: /quick preview call0000001/i }));
    expect(screen.getAllByText("Escalation review").length).toBeGreaterThan(0);
    expect(screen.queryByTestId("location-probe")).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /close/i }));
    fireEvent.click(screen.getByText("CALL0000001"));
    expect(screen.getByTestId("location-probe")).toHaveTextContent("/cases/case-1");
  });
});

describe("call_request list: the Scheduled / preferred column", () => {
  const dateTime = (value: string): string =>
    formatBackendTimestampForDisplay(value, {
      year: "numeric",
      month: "short",
      day: "numeric",
      hour: "numeric",
      minute: "2-digit",
    }) as string;

  function renderCalls(items: Record<string, unknown>[]) {
    const Renderer = WIDGET_LIST_RENDERERS.call_request;
    return renderRenderer(
      <Renderer resourceType="call_request" items={items as never} isLoading={false} />,
      "/cases/:id",
    );
  }

  const base = { reason: "Walk through the upgrade", case: { id: "case-1", number: "CS0001" } };

  it("shows the preferred time of a call nobody has scheduled yet, instead of a dash", () => {
    renderCalls([{ ...base, id: "c1", preferredTimes: ["2026-10-07T13:15:00Z"] }]);
    expect(screen.getByText(`Preferred: ${dateTime("2026-10-07T13:15:00Z")}`)).toBeInTheDocument();
  });

  it("shows the scheduled time, not the preferred one, once the call is scheduled", () => {
    renderCalls([
      {
        ...base,
        id: "c1",
        scheduleTime: "2026-10-08T09:00:00Z",
        preferredTimes: ["2026-10-07T13:15:00Z"],
      },
    ]);
    expect(screen.getByText(dateTime("2026-10-08T09:00:00Z"))).toBeInTheDocument();
    expect(screen.queryByText(/preferred:/i)).not.toBeInTheDocument();
  });

  it("shows the first preferred time with a count of the others, and lists them all on hover", () => {
    renderCalls([
      {
        ...base,
        id: "c1",
        preferredTimes: ["2026-10-07T13:15:00Z", "2026-10-08T10:00:00Z", "2026-10-09T10:00:00Z"],
      },
    ]);
    const cell = screen.getByText(`Preferred: ${dateTime("2026-10-07T13:15:00Z")} (+2)`);
    expect(cell).toHaveAttribute("title", expect.stringContaining("Preferred by the customer:"));
    expect(cell.getAttribute("title")?.split("; ")).toHaveLength(3);
  });

  it("keeps a dash when there is no scheduled or preferred time", () => {
    renderCalls([{ ...base, id: "c1" }, { ...base, id: "c2", preferredTimes: [] }]);
    expect(screen.queryByText(/preferred:/i)).not.toBeInTheDocument();
    expect(screen.getAllByText("—").length).toBeGreaterThanOrEqual(2);
  });

  it("skips a preferred time that is not a date rather than printing it", () => {
    renderCalls([
      { ...base, id: "c1", preferredTimes: ["Error: Missing parameters", "2026-10-07T13:15:00Z"] },
    ]);
    expect(screen.getByText(`Preferred: ${dateTime("2026-10-07T13:15:00Z")}`)).toBeInTheDocument();
    expect(screen.queryByText(/Missing parameters/)).not.toBeInTheDocument();
  });

  it("labels the column for both uses", () => {
    renderCalls([{ ...base, id: "c1" }]);
    expect(screen.getByText("Scheduled / preferred")).toBeInTheDocument();
  });
});

describe("widgetListConfig — rows keep the page's own way back", () => {
  // On View more the page's state is `{ from: <dashboard> }`; a row nests it
  // as `parentState`, so the record's Back can hand it back and View more's
  // own Back still returns to that dashboard.
  function StateProbe() {
    const location = useLocation();
    return <div data-testid="state-probe">{JSON.stringify(location.state)}</div>;
  }

  function renderFeedbackAt(state: unknown) {
    const Renderer = WIDGET_LIST_RENDERERS.case_feedback;
    return render(
      <MemoryRouter initialEntries={[{ pathname: "/dashboard/preview/case-feedback", search: "?w=w-1", state }]}>
        <Routes>
          <Route
            path="/dashboard/preview/case-feedback"
            element={
              <Renderer
                resourceType="case_feedback"
                items={[{ instanceId: "fb-1", caseId: "case-1", ratingLabel: "Satisfied" }] as never}
                isLoading={false}
              />
            }
          />
          <Route path="/cases/:id" element={<StateProbe />} />
        </Routes>
      </MemoryRouter>,
    );
  }

  it("passes the page's own state as parentState", () => {
    renderFeedbackAt({ from: "/dashboard/my/d-1" });
    fireEvent.click(screen.getByText("Satisfied"));
    expect(JSON.parse(screen.getByTestId("state-probe").textContent ?? "")).toEqual({
      from: "/dashboard/preview/case-feedback?w=w-1",
      parentState: { from: "/dashboard/my/d-1" },
    });
  });

  it("passes a null parentState when the page had no state", () => {
    renderFeedbackAt(null);
    fireEvent.click(screen.getByText("Satisfied"));
    expect(JSON.parse(screen.getByTestId("state-probe").textContent ?? "")).toEqual({
      from: "/dashboard/preview/case-feedback?w=w-1",
      parentState: null,
    });
  });
});

describe("plg_organization list", () => {
  function StateProbe() {
    const location = useLocation();
    return (
      <div data-testid="state-probe">
        {location.pathname} {JSON.stringify(location.state)}
      </div>
    );
  }

  const acme = {
    id: "org-1",
    organizationName: "Acme",
    moesifCompanyId: "01a1ba70-b841-718f-86f2-56d0de00d195",
    registeredEmail: "a@acme.test",
    registeredName: null,
    registeredOn: "2026-02-03T10:00:00Z",
    platformStages: [
      {
        orgPlatformId: "op-1",
        product: { id: "p-1", code: "IAM", name: "Identity" },
        lifecycleStage: "REGISTRATION",
        stageName: "Registration",
        registeredOn: "2026-02-03T10:00:00Z",
        isNew: false,
      },
      {
        orgPlatformId: "op-2",
        product: { id: "p-2", code: "API_PLATFORM", name: "API Platform" },
        lifecycleStage: "ACTIVATED",
        stageName: "Activated",
        registeredOn: "2026-02-04T10:00:00Z",
        isNew: false,
      },
    ],
    owner: { id: "u-1", email: "o@example.com", name: "Olivia Owner" },
  };

  function renderAt(items: Record<string, unknown>[], state: unknown = { from: "/dashboard/my/d-1" }) {
    const Renderer = WIDGET_LIST_RENDERERS.plg_organization;
    return render(
      <MemoryRouter
        initialEntries={[{ pathname: "/dashboard/preview/plg-organizations", search: "?w=w-1", state }]}
      >
        <Routes>
          <Route
            path="/dashboard/preview/plg-organizations"
            element={<Renderer resourceType="plg_organization" items={items} isLoading={false} />}
          />
          <Route path="/plg/organizations/:id" element={<StateProbe />} />
        </Routes>
      </MemoryRouter>,
    );
  }

  it("shows each product with its lifecycle stage, the owner and the registration date", () => {
    renderAt([acme]);
    expect(screen.getByText("01a1ba70-b841-718f-86f2-56d0de00d195")).toBeInTheDocument();
    expect(screen.getByLabelText("Email hidden")).toBeInTheDocument();
    expect(screen.queryByText("Acme")).not.toBeInTheDocument();
    expect(screen.queryByText("a@acme.test")).not.toBeInTheDocument();
    expect(screen.getByText("Identity")).toBeInTheDocument();
    expect(screen.getByText("API Platform")).toBeInTheDocument();
    expect(screen.getByText("Registration")).toBeInTheDocument();
    expect(screen.getByText("Activated")).toBeInTheDocument();
    expect(screen.getByText("Olivia Owner")).toBeInTheDocument();
    expect(
      screen.getByText(
        formatBackendTimestampForDisplay(acme.registeredOn, {
          year: "numeric",
          month: "short",
          day: "numeric",
        }) ?? "",
      ),
    ).toBeInTheDocument();
  });

  it("says Unassigned for an organisation with no owner", () => {
    renderAt([{ ...acme, owner: null }]);
    expect(screen.getByText("Unassigned")).toBeInTheDocument();
  });

  it("opens the organisation's PLG page, passing the page's own state as parentState", () => {
    renderAt([acme]);
    fireEvent.click(screen.getByText("01a1ba70-b841-718f-86f2-56d0de00d195"));
    expect(screen.getByTestId("state-probe").textContent).toBe(
      `/plg/organizations/org-1 ${JSON.stringify({
        from: "/dashboard/preview/plg-organizations?w=w-1",
        parentState: { from: "/dashboard/my/d-1" },
      })}`,
    );
  });

  it("says so when no organisation matches", () => {
    renderAt([]);
    expect(screen.getByText("No organisations match this widget's filters.")).toBeInTheDocument();
  });
});

describe("plg_registration list", () => {
  function StateProbe() {
    const location = useLocation();
    return (
      <div data-testid="state-probe">
        {location.pathname} {JSON.stringify(location.state)}
      </div>
    );
  }

  const registration = {
    orgPlatformId: "op-1",
    organizationId: "org-1",
    organizationName: "Acme",
    moesifCompanyId: "01a1ba70-b841-718f-86f2-56d0de00d195",
    product: { id: "p-1", code: "IAM", name: "Identity" },
    registeredEmail: "a@acme.test",
    registeredName: null,
    registeredOn: "2026-02-03T10:00:00Z",
    lifecycleStage: "ACTIVATED",
    stageName: "Activated",
    owner: null,
  };

  function renderAt(items: Record<string, unknown>[]) {
    const Renderer = WIDGET_LIST_RENDERERS.plg_registration;
    return render(
      <MemoryRouter
        initialEntries={[
          { pathname: "/dashboard/preview/plg-registrations", search: "?w=w-1", state: { from: "/dashboard/my/d-1" } },
        ]}
      >
        <Routes>
          <Route
            path="/dashboard/preview/plg-registrations"
            element={<Renderer resourceType="plg_registration" items={items} isLoading={false} />}
          />
          <Route path="/plg/organizations/:id/:product" element={<StateProbe />} />
        </Routes>
      </MemoryRouter>,
    );
  }

  it("shows the organisation, product, stage and owner", () => {
    renderAt([registration]);
    expect(screen.getByText("01a1ba70-b841-718f-86f2-56d0de00d195")).toBeInTheDocument();
    expect(screen.queryByText("Acme")).not.toBeInTheDocument();
    expect(screen.getByText("Identity")).toBeInTheDocument();
    expect(screen.getByText("Activated")).toBeInTheDocument();
    expect(screen.getByText("Unassigned")).toBeInTheDocument();
  });

  it("opens the product's tab on the organisation's PLG page, passing the page's own state as parentState", () => {
    renderAt([registration]);
    fireEvent.click(screen.getByText("01a1ba70-b841-718f-86f2-56d0de00d195"));
    expect(screen.getByTestId("state-probe").textContent).toBe(
      `/plg/organizations/org-1/IAM ${JSON.stringify({
        from: "/dashboard/preview/plg-registrations?w=w-1",
        parentState: { from: "/dashboard/my/d-1" },
      })}`,
    );
  });

  it("says so when no registration matches", () => {
    renderAt([]);
    expect(screen.getByText("No registrations match this widget's filters.")).toBeInTheDocument();
  });
});

describe("product_discussion list", () => {
  function StateProbe() {
    const location = useLocation();
    return <div data-testid="state-probe">{location.pathname}</div>;
  }

  const issue = {
    id: "wi-1",
    number: "PD0000001",
    title: "Login fails",
    github: { owner: "wso2", repository: "product-is", issueNumber: 12, state: "OPEN" },
    boardStatus: "WAITING_ON_PRODUCT_TEAM",
    linkState: "ACTIVE",
    case: { id: "case-9", number: "CS0001" },
    sla: { state: "BREACHED", budgetSeconds: 1, consumedSeconds: 2, remainingSeconds: 0, percentage: 200, running: true },
    lastActivityOn: "2026-02-03T10:00:00Z",
  };

  function renderAt(items: Record<string, unknown>[]) {
    const Renderer = WIDGET_LIST_RENDERERS.product_discussion;
    return render(
      <MemoryRouter initialEntries={["/dashboard"]}>
        <Routes>
          <Route
            path="/dashboard"
            element={<Renderer resourceType="product_discussion" items={items} isLoading={false} />}
          />
          <Route path="/cases/:id" element={<StateProbe />} />
        </Routes>
      </MemoryRouter>,
    );
  }

  it("shows the issue, status, SLA and case", () => {
    renderAt([issue]);
    expect(screen.getByText("Login fails")).toBeInTheDocument();
    expect(screen.getByText("PD0000001 · wso2/product-is#12")).toBeInTheDocument();
    expect(screen.getByText("Waiting on product team")).toBeInTheDocument();
    expect(screen.getByText("Breached")).toBeInTheDocument();
    expect(screen.getByText("CS0001")).toBeInTheDocument();
  });

  it("opens the linked case on a row click", () => {
    renderAt([issue]);
    fireEvent.click(screen.getByText("Login fails"));
    expect(screen.getByTestId("state-probe")).toHaveTextContent("/cases/case-9");
  });

  it("does nothing for an unmatched issue", () => {
    renderAt([{ ...issue, case: null }]);
    expect(screen.getByText("Unmatched")).toBeInTheDocument();
    fireEvent.click(screen.getByText("Login fails"));
    expect(screen.queryByTestId("state-probe")).not.toBeInTheDocument();
  });

  it("says so when no issue matches", () => {
    renderAt([]);
    expect(screen.getByText("No product discussions match this widget's filters.")).toBeInTheDocument();
  });
});
