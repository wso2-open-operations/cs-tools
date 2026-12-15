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
import { MemoryRouter, Route, Routes, useLocation } from "react-router";
import { describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";

vi.mock("@features/csm-usage-metrics/pages/UsageMetricsPage", () => ({
  default: () => <div>usage page</div>,
}));
vi.mock(
  "@features/csm-usage-metrics/components/SubscriptionDownloadsTab",
  () => ({
    SubscriptionDownloadsTab: () => <div>downloads tab</div>,
  }),
);

import UsageMetricsTabsPage from "@features/csm-usage-metrics/pages/UsageMetricsTabsPage";

const ID = "6a0e1b52-0000-4000-8000-000000000001";

function LocationProbe() {
  const location = useLocation();
  return (
    <div
      data-testid="where"
      data-state={JSON.stringify(location.state ?? null)}
    >{`${location.pathname}${location.search}`}</div>
  );
}

describe("UsageMetricsTabsPage", () => {
  it("switches to the subscription downloads tab", () => {
    render(
      <MemoryRouter initialEntries={["/usage-metrics"]}>
        <UsageMetricsTabsPage />
      </MemoryRouter>,
    );
    expect(screen.getByText("usage page")).toBeInTheDocument();
    fireEvent.click(
      screen.getByRole("tab", { name: "License Download Summary" }),
    );
    expect(screen.getByText("downloads tab")).toBeInTheDocument();
  });

  it("puts the tooltips on the focusable tabs themselves", () => {
    render(
      <MemoryRouter initialEntries={["/usage-metrics"]}>
        <UsageMetricsTabsPage />
      </MemoryRouter>,
    );
    expect(screen.getByRole("tab", { name: "Usage" })).toHaveAttribute(
      "title",
      "Projects that have submitted usage metrics.",
    );
    expect(screen.getByRole("tab", { name: "License Download Summary" })).toHaveAttribute(
      "title",
      "Shows each project and whether its license file has been downloaded.",
    );
    expect(screen.getByRole("tab", { name: "Usage" })).toHaveAttribute("aria-selected", "true");
  });

  describe("Back", () => {
    it("is absent when the page was opened directly", () => {
      render(
        <MemoryRouter initialEntries={[`/usage-metrics?projectId=${ID}`]}>
          <UsageMetricsTabsPage />
        </MemoryRouter>,
      );
      expect(
        screen.queryByRole("button", { name: "Back" }),
      ).not.toBeInTheDocument();
    });

    it("returns to the list that linked here and restores that list's state", () => {
      const parentState = { from: "/dashboards" };
      render(
        <MemoryRouter
          initialEntries={[
            "/dashboards/widget/projects?w=usage",
            {
              pathname: "/usage-metrics",
              search: `?projectId=${ID}`,
              state: {
                from: "/dashboards/widget/projects?w=usage",
                parentState,
              },
            },
          ]}
          initialIndex={1}
        >
          <Routes>
            <Route path="/usage-metrics" element={<UsageMetricsTabsPage />} />
            <Route path="*" element={<LocationProbe />} />
          </Routes>
        </MemoryRouter>,
      );

      fireEvent.click(screen.getByRole("button", { name: "Back" }));

      const probe = screen.getByTestId("where");
      expect(probe).toHaveTextContent("/dashboards/widget/projects?w=usage");
      expect(JSON.parse(probe.getAttribute("data-state") ?? "null")).toEqual(
        parentState,
      );
    });
  });

  it("keeps Back on the subscription downloads tab", () => {
    render(
      <MemoryRouter
        initialEntries={[
          { pathname: "/usage-metrics", state: { from: "/dashboards" } },
        ]}
      >
        <UsageMetricsTabsPage />
      </MemoryRouter>,
    );
    fireEvent.click(
      screen.getByRole("tab", { name: "License Download Summary" }),
    );
    expect(screen.getByRole("button", { name: "Back" })).toBeInTheDocument();
  });
});
