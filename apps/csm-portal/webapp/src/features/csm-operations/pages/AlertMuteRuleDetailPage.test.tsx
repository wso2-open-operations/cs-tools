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


import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router";
import { beforeEach, describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";
import { createFakeAlertMuteRulesApi } from "@features/csm-operations/api/alertMuteRulesFakeApi.test-utils";
import AlertMuteRuleDetailPage from "@features/csm-operations/pages/AlertMuteRuleDetailPage";

const backend = vi.hoisted(() => ({ current: null as ReturnType<typeof createFakeAlertMuteRulesApi> | null }));
vi.mock("@api/backend/client", () => ({
  BackendApiError: class BackendApiError extends Error {},
  useBackendApi: () => backend.current!.api,
}));
vi.mock("@context/current-user/usePortalAccess", () => ({
  usePortalAccess: () => ({ canWrite: true }),
  useSafeCurrentUserId: () => "u1",
}));

describe("AlertMuteRuleDetailPage", () => {
  beforeEach(() => {
    backend.current = createFakeAlertMuteRulesApi();
  });

  it("shows the conditions the engineer added in their own card, apart from the Overview", async () => {
    const start = Date.now() + 24 * 3_600_000;
    const rule = backend.current!.seed({
      name: "DB upgrade",
      description: "Planned upgrade",
      timeZone: "Asia/Colombo",
      startOn: new Date(start - (start % 60_000)).toISOString(),
      endOn: new Date(start - (start % 60_000) + 2 * 3_600_000).toISOString(),
      conditions: [
        { field: "service", value: "payments" },
        { field: "environment", value: "prod" },
        { field: "metric_name", value: "cpu_high" },
      ],
    });
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(
      <QueryClientProvider client={client}>
        <MemoryRouter initialEntries={[`/operations/alert-mute-rules/${rule.id}`]}>
          <Routes>
            <Route path="/operations/alert-mute-rules/:id" element={<AlertMuteRuleDetailPage />} />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    );

    const conditions = (await screen.findByRole("button", { name: "Hide conditions" })).parentElement!;
    const overview = screen.getByRole("button", { name: "Hide overview" }).parentElement!;
    expect(conditions).not.toBe(overview);

    for (const text of ["service", "payments", "environment", "prod", "metric name", "cpu_high"]) {
      expect(conditions).toHaveTextContent(text);
      expect(overview).not.toHaveTextContent(new RegExp(`^${text}$`));
    }
    for (const text of ["Start", "End", "Length", "Time zone", "Created by", "Description", "Planned upgrade"]) {
      expect(overview).toHaveTextContent(text);
      expect(conditions).not.toHaveTextContent(text);
    }

    // Each card collapses on its own.
    fireEvent.click(screen.getByRole("button", { name: "Hide conditions" }));
    expect(screen.getByRole("button", { name: "Show conditions" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Hide overview" })).toBeInTheDocument();
  }, 30_000);
});
