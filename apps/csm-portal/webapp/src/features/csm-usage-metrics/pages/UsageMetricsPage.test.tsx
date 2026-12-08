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

import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router";
import { beforeEach, describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";

const postApiData = vi.fn();

// The page's data layer is imperative (see useUsageMetricsApi.ts); these stubs
// record the calls it makes and never return data.
vi.mock("@features/csm-usage-metrics/api/useUsageMetricsApi", () => ({
  usePostApi: () => ({ data: undefined, loading: false, error: undefined, postApiData }),
  useParallelPostApi: () => ({
    dataMap: new Map(),
    loading: false,
    postAll: vi.fn(),
    clearAll: vi.fn(),
  }),
}));
vi.mock("@context/current-user/usePortalAccess", () => ({
  usePortalAccess: () => ({ canViewUsageMetrics: true }),
}));

import UsageMetricsPage from "@features/csm-usage-metrics/pages/UsageMetricsPage";

const ID = "6a0e1b52-0000-4000-8000-000000000001";

function renderAt(url: string, state?: unknown) {
  return render(
    <MemoryRouter initialEntries={[{ pathname: url.split("?")[0], search: url.includes("?") ? `?${url.split("?")[1]}` : "", state }]}>
      <UsageMetricsPage />
    </MemoryRouter>,
  );
}

function LocationProbe() {
  const location = useLocation();
  return (
    <div data-testid="where" data-state={JSON.stringify(location.state ?? null)}>
      {location.pathname}
      {location.search}
    </div>
  );
}

describe("UsageMetricsPage — project from the link", () => {
  beforeEach(() => postApiData.mockReset());

  it("opens with the linked project selected and loads its deployments", async () => {
    renderAt(`/usage-metrics?projectId=${ID}&projectName=${encodeURIComponent("SPT – Support Platform")}`);

    expect(screen.getByText("SPT – Support Platform")).toBeInTheDocument();
    expect(screen.queryByText("Select a project to view usage and metrics.")).not.toBeInTheDocument();
    await waitFor(() =>
      expect(postApiData).toHaveBeenCalledWith(
        { filters: { projectIds: [ID] }, pagination: { offset: 0, limit: 50 } },
        "/usage-metrics/deployments/search",
      ),
    );
  });

  it("shows the id until a name is known, when the link carries none", () => {
    renderAt(`/usage-metrics?projectId=${ID}`);
    expect(screen.getByText(ID)).toBeInTheDocument();
  });

  it("starts with no project for no link or a malformed id, and sends nothing on", () => {
    for (const url of ["/usage-metrics", "/usage-metrics?projectId=not-a-uuid"]) {
      const { unmount } = renderAt(url);
      expect(screen.getByText("Select a project to view usage and metrics.")).toBeInTheDocument();
      unmount();
    }
    expect(postApiData).not.toHaveBeenCalledWith(expect.anything(), "/usage-metrics/deployments/search");
  });

  describe("Back", () => {
    it("is absent when the page was opened directly", () => {
      renderAt(`/usage-metrics?projectId=${ID}`);
      expect(screen.queryByRole("button", { name: "Back" })).not.toBeInTheDocument();
    });

    it("returns to the list that linked here and restores that list's state", () => {
      const parentState = { from: "/dashboards" };
      render(
        <MemoryRouter
          initialEntries={[
            "/dashboards/widget/projects?w=usage",
            { pathname: "/usage-metrics", search: `?projectId=${ID}`, state: { from: "/dashboards/widget/projects?w=usage", parentState } },
          ]}
          initialIndex={1}
        >
          <Routes>
            <Route path="/usage-metrics" element={<UsageMetricsPage />} />
            <Route path="*" element={<LocationProbe />} />
          </Routes>
        </MemoryRouter>,
      );

      fireEvent.click(screen.getByRole("button", { name: "Back" }));

      const probe = screen.getByTestId("where");
      expect(probe).toHaveTextContent("/dashboards/widget/projects?w=usage");
      expect(JSON.parse(probe.getAttribute("data-state") ?? "null")).toEqual(parentState);
    });
  });
});
