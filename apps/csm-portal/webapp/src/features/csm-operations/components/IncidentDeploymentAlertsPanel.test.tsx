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
import type { JSX } from "react";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { MemoryRouter, Route, Routes, useLocation } from "react-router";
import "@testing-library/jest-dom/vitest";
import IncidentDeploymentAlertsPanel from "@features/csm-operations/components/IncidentDeploymentAlertsPanel";
import { useGetIncidentDeploymentAlerts } from "@features/csm-operations/api/useSreAlerts";
import type { BeIncidentDeploymentAlerts, BeSreAlert } from "@api/backend/types";

// The backend client reads runtime config at module load, which isn't present under vitest.
vi.mock("@api/backend/client", () => ({
  BackendApiError: class BackendApiError extends Error {},
  useBackendApi: () => ({ post: vi.fn(), get: vi.fn() }),
}));
vi.mock("@features/csm-operations/api/useSreAlerts", () => ({
  useGetIncidentDeploymentAlerts: vi.fn(),
}));

const mocked = vi.mocked(useGetIncidentDeploymentAlerts);
const INCIDENT_ID = "11111111-1111-4111-8111-111111111111";

const UNLINKED: BeSreAlert = {
  id: "02b32cc1-d2b5-4a65-9ff3-a8dc3e5c74a8",
  number: "ALT000000043",
  source: "Azure Monitor",
  service: "Checkout",
  environment: "PROD",
  metricName: "cpu",
  severity: "critical",
  category: null,
  tier: "priority",
  receivedOn: "2026-11-20T08:59:00Z",
  createdOn: "2026-11-20T08:59:01Z",
  incident: null,
};

const OTHER_INCIDENT: BeSreAlert = {
  ...UNLINKED,
  id: "03c43dd2-e3c6-4b76-8aa4-b9ed4f6d85b9",
  number: "ALT000000044",
  metricName: "memory",
  receivedOn: "2026-11-20T09:01:00Z",
  incident: {
    id: "22222222-2222-4222-8222-222222222222",
    number: "INC0012399",
    subject: "Checkout memory",
    state: "IN_PROGRESS",
    priority: null,
    impact: "HIGH",
    urgency: "HIGH",
    openedOn: null,
  },
};

function listed(overrides: Partial<BeIncidentDeploymentAlerts> = {}): BeIncidentDeploymentAlerts {
  return {
    status: "listed",
    service: "checkout",
    environment: "prod",
    windowStart: "2026-11-20T08:58:00Z",
    windowEnd: "2026-11-20T09:02:00Z",
    alerts: [UNLINKED, OTHER_INCIDENT],
    total: 2,
    ...overrides,
  };
}

function mockResult(overrides: Partial<ReturnType<typeof useGetIncidentDeploymentAlerts>>): void {
  mocked.mockReturnValue({
    data: listed(),
    isLoading: false,
    isFetching: false,
    isError: false,
    error: null,
    refetch: vi.fn(),
    dataUpdatedAt: 0,
    ...overrides,
  } as unknown as ReturnType<typeof useGetIncidentDeploymentAlerts>);
}

function LocationProbe(): JSX.Element {
  const location = useLocation();
  return <div data-testid="location">{location.pathname}</div>;
}

function renderPanel(): void {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={[`/operations/incidents/${INCIDENT_ID}`]}>
        <Routes>
          <Route path="*" element={<><IncidentDeploymentAlertsPanel incidentId={INCIDENT_ID} /><LocationProbe /></>} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

describe("IncidentDeploymentAlertsPanel", () => {
  beforeEach(() => {
    mocked.mockReset();
  });

  it("asks for the incident's deployment", () => {
    mockResult({});
    renderPanel();
    expect(mocked).toHaveBeenCalledWith(INCIDENT_ID);
  });

  it("lists the deployment's other alerts with the incident each went to", () => {
    mockResult({});
    renderPanel();
    expect(screen.getByText("Same deployment (2)")).toBeInTheDocument();
    expect(screen.getByText(/checkout · prod/)).toBeInTheDocument();
    expect(screen.getByText("ALT000000043")).toBeInTheDocument();
    expect(screen.getByText("Not linked")).toBeInTheDocument();
    const incidentLink = screen.getByRole("link", { name: "INC0012399" });
    expect(incidentLink).toHaveAttribute("href", "/operations/incidents/22222222-2222-4222-8222-222222222222");
    expect(screen.queryByText(/Showing the first/)).not.toBeInTheDocument();
  });

  it("says when it shows only the first of more alerts", () => {
    mockResult({ data: listed({ alerts: [UNLINKED], total: 140 }) });
    renderPanel();
    expect(screen.getByText("Showing the first 1 of 140.")).toBeInTheDocument();
  });

  it("says when the deployment has no other alerts around the first one", () => {
    mockResult({ data: listed({ alerts: [], total: 0 }) });
    renderPanel();
    expect(screen.getByText("Same deployment")).toBeInTheDocument();
    expect(screen.getByText("No other alerts from this deployment around this incident's first alert.")).toBeInTheDocument();
  });

  it.each([
    ["no_alerts", "No alerts are linked to this incident"],
    ["no_deployment", "names no service or environment"],
    ["default_service", "is on the default service"],
  ] as const)("explains status %s instead of a table", (status, text) => {
    mockResult({ data: { ...listed({ alerts: [], total: 0 }), status, service: "", environment: "" } });
    renderPanel();
    expect(screen.getByText(new RegExp(text))).toBeInTheDocument();
    expect(screen.queryByRole("table")).not.toBeInTheDocument();
  });

  it("says something for a status this build does not know, and for an empty answer", () => {
    mockResult({
      data: { ...listed({ alerts: [], total: 0 }), status: "paused" as never, service: "", environment: "" },
    });
    renderPanel();
    expect(screen.getByText("No deployment alerts to show for this incident.")).toBeInTheDocument();
    expect(screen.queryByRole("table")).not.toBeInTheDocument();
    cleanup();
    mockResult({ data: null });
    renderPanel();
    expect(screen.getByText("No deployment alerts to show for this incident.")).toBeInTheDocument();
  });

  it("shows an error when the panel cannot load", () => {
    mockResult({ data: undefined, isError: true });
    renderPanel();
    expect(screen.getByText("Could not load the alerts of this incident's deployment.")).toBeInTheDocument();
  });

  it("opens the alert when a row is clicked", () => {
    mockResult({});
    renderPanel();
    fireEvent.click(screen.getByText("cpu"));
    expect(screen.getByTestId("location")).toHaveTextContent(`/operations/alerts/${UNLINKED.id}`);
  });
});
