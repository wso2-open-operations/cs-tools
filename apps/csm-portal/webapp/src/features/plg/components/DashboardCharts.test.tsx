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

import { fireEvent, render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";

import type { DashboardAnalytics } from "@features/plg/api/types";

// Recharts needs a layout jsdom lacks; the cards and their data are under test.
// A chart that takes onSelect renders one extra button that clicks its first segment.
vi.mock("@features/plg/components/charts", () => ({
  DonutChart: ({
    data,
    solid,
    onSelect,
  }: {
    data: { label: string; count: number }[];
    solid?: boolean;
    onSelect?: (row: { label: string; count: number }) => void;
  }) => (
    <div>
      {solid ? "pie" : "donut"}:{data.map((d) => `${d.label}=${d.count}`).join(",")}
      {onSelect ? <button aria-label={`click ${solid ? "pie" : "donut"}`} onClick={() => onSelect(data[0])} /> : null}
    </div>
  ),
  MultiLineChart: ({
    data,
    onSelect,
  }: {
    data: { series: { label: string }[] };
    onSelect?: (bucket: string, series: string | null) => void;
  }) => (
    <div>
      lines:{data.series.map((s) => s.label).join(",")}
      {onSelect ? <button aria-label="click day" onClick={() => onSelect("2026-01-01", "sri lanka")} /> : null}
    </div>
  ),
  CountBarChart: ({ data, onSelect }: { data: { label: string }[]; onSelect?: (row: { label: string }) => void }) => (
    <div>
      bars:{data.map((d) => d.label).join(",")}
      {onSelect ? <button aria-label={`click bars ${data[0].label}`} onClick={() => onSelect(data[0])} /> : null}
    </div>
  ),
  StackedBarChart: ({
    rows,
    onSelect,
  }: {
    rows: { label: string }[];
    onSelect?: (row: { label: string }, segment: { key: string; label: string }) => void;
  }) => (
    <div>
      stack:{rows.map((r) => r.label).join(",")}
      {onSelect ? (
        <button aria-label="click stack" onClick={() => onSelect(rows[0], { key: "notAssessed", label: "Not assessed" })} />
      ) : null}
    </div>
  ),
}));

const navigated = vi.hoisted(() => [] as string[]);
vi.mock("react-router", () => ({ useNavigate: () => (to: string) => navigated.push(to) }));

import { DashboardCharts } from "./DashboardCharts";

const data: DashboardAnalytics = {
  summary: {
    totalOrganizations: 2,
    totalRegistrations: 3,
    newRegistrations: 0,
    pairingsNeedingAttention: 0,
    trialsEndingSoon: 0,
    unresolvedIngestFailures: 0,
  },
  registrationsByProduct: [{ label: "Choreo Cloud", count: 9 }],
  registrationsByEntryProduct: [{ label: "API Platform", count: 2 }],
  activationsByProduct: [{ label: "Identity Platform", count: 4 }],
  registrationsByLifecycleStage: [],
  subscriptionMix: [],
  registrationsOverTime: {
    buckets: ["2026-01-01"],
    series: [
      { label: "Choreo Cloud Registrations", counts: [4] },
      { label: "sri lanka", counts: [4] },
    ],
  },
  utmCampaigns: [
    { label: "google", count: 2 },
    { label: "NOT_RECORDED", count: 1 },
    { label: "OTHER", count: 4 },
  ],
  registrationsByRegion: [
    { label: "Sri Lanka", count: 3 },
    { label: "OTHER", count: 1 },
  ],
  emailClassification: [
    { label: "CORPORATE", count: 3 },
    { label: "UNKNOWN", count: 2 },
  ],
  qualificationOverview: [{ label: "ELIGIBLE", count: 1 }],
  qualifiedByCampaign: [{ label: "google", eligible: 1, monitor: 0, excluded: 0, notAssessed: 1, total: 2 }],
};

describe("DashboardCharts", () => {
  it("draws the eight overview cards", () => {
    render(<DashboardCharts data={data} />);
    for (const title of [
      "Registration Trends",
      "Registrations by Region",
      "Registrations by Entry Product",
      "UTM Campaigns of the Registrations",
      "Email Classification by Registration",
      "Registration Qualification Overview",
      "Qualified Registrations with UTM Campaign",
      "Organisations by Activated Product",
    ]) {
      expect(screen.getByText(title)).toBeInTheDocument();
    }
    // A registration with no UTM campaign and the folded remainder read as words, a real campaign as itself.
    expect(screen.getByText("pie:google=2,Not recorded=1,Other=4")).toBeInTheDocument();
    // The validation's "could not tell" is not a class of email.
    // The four email classes are always listed; Unknown is left out.
    expect(
      screen.getByText("donut:CORPORATE=3,PERSONAL=0,DISPOSABLE=0,INTERNAL=0"),
    ).toBeInTheDocument();
    expect(screen.queryByText(/UNKNOWN/)).not.toBeInTheDocument();
    // The entry product is a bar chart too, not a ring.
    expect(screen.getByText("bars:API Platform")).toBeInTheDocument();
    expect(screen.queryByText(/Choreo Cloud(?! Registrations)/)).not.toBeInTheDocument();
    expect(screen.getByText("stack:google")).toBeInTheDocument();
    // The trend is the total first, then a line per region.
    expect(screen.getByText("lines:Choreo Cloud Registrations,sri lanka")).toBeInTheDocument();
    // The activation chart says what it counts, and is a bar chart of the products.
    expect(screen.getByText(/console access events/)).toBeInTheDocument();
    expect(screen.getByText("bars:Identity Platform")).toBeInTheDocument();
    // The region bars read the folded remainder as words.
    expect(screen.getByText("bars:Sri Lanka,Other")).toBeInTheDocument();
  });

  describe("drill-down", () => {
    const scope = { days: 30, from: "2026-11-01" };
    const last = () => {
      const url = navigated.at(-1) ?? "";
      const [path, query] = url.split("?");
      return { path, params: new URLSearchParams(query) };
    };

    beforeEach(() => {
      navigated.length = 0;
    });

    it("makes nothing clickable without a scope", () => {
      render(<DashboardCharts data={data} />);
      expect(screen.queryByRole("button", { name: /^click / })).not.toBeInTheDocument();
    });

    it("opens the registrations page with the raw label, not the one on screen", () => {
      render(<DashboardCharts data={data} drilldown={scope} />);
      fireEvent.click(screen.getByRole("button", { name: "click bars Sri Lanka" }));
      expect(last().path).toBe("/plg/overview/registrations");
      expect(Object.fromEntries(last().params)).toEqual({
        dimension: "region",
        label: "Sri Lanka",
        title: "Region: Sri Lanka",
        days: "30",
        from: "2026-11-01",
      });
    });

    it("sends a placeholder segment by the label the API uses and shows it as words", () => {
      render(<DashboardCharts data={data} drilldown={scope} />);
      fireEvent.click(screen.getByRole("button", { name: "click pie" }));
      expect(last().params.get("dimension")).toBe("utmCampaign");
      expect(last().params.get("label")).toBe("google");
    });

    it("asks for the outcome of the clicked segment of Qualified by campaign", () => {
      render(<DashboardCharts data={data} drilldown={scope} />);
      fireEvent.click(screen.getByRole("button", { name: "click stack" }));
      expect(Object.fromEntries(last().params)).toMatchObject({
        dimension: "qualifiedByCampaign",
        label: "google",
        outcome: "NOT_ASSESSED",
      });
    });

    it("asks for the day and the line of a clicked trend point", () => {
      render(<DashboardCharts data={data} drilldown={scope} />);
      fireEvent.click(screen.getByRole("button", { name: "click day" }));
      expect(Object.fromEntries(last().params)).toMatchObject({
        dimension: "registrationTrend",
        label: "2026-01-01",
        series: "sri lanka",
      });
    });

    it("opens the registrations of an activated product", () => {
      render(<DashboardCharts data={data} drilldown={scope} />);
      fireEvent.click(screen.getByRole("button", { name: "click bars Identity Platform" }));
      expect(Object.fromEntries(last().params)).toMatchObject({
        dimension: "activatedProduct",
        label: "Identity Platform",
        title: "Activated product: Identity Platform",
      });
    });

    it("stays on the overview: nothing is rendered under the charts", () => {
      render(<DashboardCharts data={data} drilldown={scope} />);
      fireEvent.click(screen.getByRole("button", { name: "click pie" }));
      expect(screen.queryByRole("table")).not.toBeInTheDocument();
    });
  });

  it("orders the cards: region after the trends, activations beside the entry product, UTM campaigns after them, qualification after email classification", () => {
    render(<DashboardCharts data={data} />);
    const order = [
      "Registration Trends",
      "Registrations by Region",
      "Registrations by Entry Product",
      "Organisations by Activated Product",
      "UTM Campaigns of the Registrations",
      "Email Classification by Registration",
      "Registration Qualification Overview",
      "Qualified Registrations with UTM Campaign",
    ].map((t) => screen.getByText(t));
    for (let i = 1; i < order.length; i++) {
      expect(order[i - 1].compareDocumentPosition(order[i]) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    }
  });
});
