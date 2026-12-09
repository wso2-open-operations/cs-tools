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
import type { JSX, ReactNode } from "react";
import { render, screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { MemoryRouter } from "react-router";
import "@testing-library/jest-dom/vitest";
import IncidentSmartIncidentPanel from "@features/csm-operations/components/IncidentSmartIncidentPanel";
import type { BeIncidentSmartIncident } from "@api/backend/types";

const SELF = "11111111-1111-4111-8111-111111111111";
const MEMBER_INC = "22222222-2222-4222-8222-222222222222";

const SMART: BeIncidentSmartIncident = {
  incidentId: SELF,
  partOf: [],
  smartIncident: {
    title: "Checkout database saturation",
    summary: "The checkout database ran out of connections.",
    reasoning: "CPU and latency alerts started together on the same database.",
    aiGenerated: true,
    leftover: false,
    mode: "on",
    analysisStatus: "SUCCEEDED",
    service: "checkout",
    environment: "prod",
    windowStart: "2026-12-01T10:00:00Z",
    windowEnd: "2026-12-01T10:02:00Z",
    rootCauses: [
      { rank: 2, description: "Noisy neighbour", confidenceScore: 30, evidence: [] },
      {
        rank: 1,
        description: "Connection pool exhausted",
        confidenceScore: 85,
        evidence: [{ alertId: "a-1", alertNumber: "ALT000000001" }],
      },
    ],
    members: [
      {
        alertId: "a-1",
        alertNumber: "ALT000000001",
        source: "Grafana",
        metricName: "db_connections",
        severity: "critical",
        receivedOn: "2026-12-01T10:00:00Z",
        incidentId: MEMBER_INC,
        incidentNumber: "INC0010001",
        incidentState: "NEW",
      },
      {
        alertId: "a-2",
        alertNumber: "ALT000000002",
        source: "Grafana",
        metricName: "latency_p99",
        severity: "warning",
        receivedOn: "2026-12-01T10:01:00Z",
      },
    ],
  },
};

function renderPanel(data: BeIncidentSmartIncident | null | undefined): ReturnType<typeof render> {
  const Wrapper = ({ children }: { children: ReactNode }): JSX.Element => <MemoryRouter>{children}</MemoryRouter>;
  return render(
    <IncidentSmartIncidentPanel data={data} isFetching={false} dataUpdatedAt={0} onRefresh={() => {}} />,
    { wrapper: Wrapper },
  );
}

describe("IncidentSmartIncidentPanel", () => {
  // G15 (RIA requirement BR 3, "mark AI incidents clearly"): a smart incident grouped without the AI (the analysis
  // failed or was too large) or the group the model left over is never labelled as AI output.
  it.each([
    ["a fallback grouping", { analysisStatus: "FALLBACK", leftover: false }],
    ["the leftover group", { analysisStatus: "SUCCEEDED", leftover: true }],
  ])("does not mark %s as AI generated", (_name, fields) => {
    renderPanel({
      ...SMART,
      smartIncident: {
        ...SMART.smartIncident!,
        ...fields,
        title: "checkout prod: 2 alerts (analysis unavailable)",
        aiGenerated: false,
        summary: "",
        reasoning: "",
        rootCauses: [],
      },
    });
    const panel = screen.getByTestId("smart-incident-panel");
    expect(within(panel).getByText("Smart incident (2 alerts)")).toBeInTheDocument();
    expect(within(panel).queryByText("AI generated")).not.toBeInTheDocument();
    expect(within(panel).queryByText(/An AI analysis grouped these alerts/)).not.toBeInTheDocument();
    expect(screen.queryAllByTestId("smart-root-cause")).toHaveLength(0);
    expect(within(panel).getByText("ALT000000001")).toBeInTheDocument();
    if (fields.leftover) {
      expect(within(panel).getByText(/could not be placed under a single root cause/)).toBeInTheDocument();
    }
  });

  it("shows a smart incident's analysis, root causes most likely first, and its grouped alerts", () => {
    renderPanel(SMART);
    const panel = screen.getByTestId("smart-incident-panel");
    expect(within(panel).getByText("Smart incident (2 alerts)")).toBeInTheDocument();
    expect(within(panel).getByText("AI generated")).toBeInTheDocument();
    expect(within(panel).getByText(/An AI analysis grouped these alerts/)).toBeInTheDocument();
    expect(within(panel).getByText(SMART.smartIncident!.summary)).toBeInTheDocument();
    expect(within(panel).getByText(SMART.smartIncident!.reasoning)).toBeInTheDocument();

    const causes = screen.getAllByTestId("smart-root-cause");
    expect(causes[0]).toHaveTextContent("Connection pool exhausted");
    expect(causes[0]).toHaveTextContent("Confidence 85%");
    expect(within(causes[0]).getByRole("link", { name: "ALT000000001" })).toHaveAttribute(
      "href",
      "/operations/alerts/a-1",
    );
    expect(causes[1]).toHaveTextContent("Noisy neighbour");

    const rows = screen.getAllByTestId("smart-member-row");
    expect(rows).toHaveLength(2);
    expect(within(rows[0]).getByRole("link", { name: "INC0010001" })).toHaveAttribute(
      "href",
      `/operations/incidents/${MEMBER_INC}`,
    );
    expect(within(rows[0]).getByText("New")).toBeInTheDocument();
    expect(within(rows[1]).getByText("Not linked")).toBeInTheDocument();
  });

  it("names the smart incidents an incident's alerts were grouped into", () => {
    renderPanel({
      incidentId: MEMBER_INC,
      smartIncident: null,
      partOf: [{ incidentId: SELF, number: "INC0010000", subject: "Checkout", state: "IN_PROGRESS" }],
    });
    const banner = screen.getByTestId("smart-incident-part-of");
    expect(within(banner).getByRole("link", { name: "INC0010000" })).toHaveAttribute(
      "href",
      `/operations/incidents/${SELF}`,
    );
    expect(banner).toHaveTextContent("Resolving it resolves this incident too.");
  });

  it("renders nothing for an incident with no smart incident side, or before the data loads", () => {
    const { container } = renderPanel({ incidentId: SELF, smartIncident: null, partOf: [] });
    expect(container).toBeEmptyDOMElement();
    const second = renderPanel(undefined);
    expect(second.container).toBeEmptyDOMElement();
  });
});
