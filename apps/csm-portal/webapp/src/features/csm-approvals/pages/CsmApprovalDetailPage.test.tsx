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
import { MemoryRouter, Route, Routes } from "react-router";
import { describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";
import type { ApprovalRequest } from "@features/csm-approvals/types/approvalRequests";
import CsmApprovalDetailPage from "./CsmApprovalDetailPage";

const mocks = vi.hoisted(() => ({ request: undefined as unknown, canViewProjects: true }));

vi.mock("@context/current-user/usePortalAccess", () => ({
  usePortalAccess: () => ({ canViewPlgOverview: mocks.canViewProjects }),
}));

vi.mock("@api/backend/client", () => ({
  BackendApiError: class extends Error {},
  useBackendApi: () => ({ get: vi.fn(), post: vi.fn(), postEmpty: vi.fn() }),
}));
vi.mock("@features/csm-approvals/api/useGetApprovalRequest", () => ({
  useGetApprovalRequest: () => ({ isPending: false, isError: false, data: mocks.request, refetch: vi.fn() }),
}));
vi.mock("@features/csm-approvals/components/ApprovalDecisionPanel", () => ({ default: () => <div /> }));

const base: ApprovalRequest = {
  id: "req-1",
  entityType: "announcement",
  entityId: "ann-1",
  title: "Version end of life",
  summary: "<p>Raw html summary</p>",
  status: "rejected",
  requestedBy: "req@example.com",
  requestedByName: "Sam Requester",
  requestedOn: "2026-12-10T09:30:00Z",
  approvedBy: null,
  approvedOn: null,
  rejectedBy: "appr@example.com",
  rejectedOn: "2026-12-10T10:00:00Z",
  decisionNote: "Fix the dates",
  cancelledOn: null,
  stale: false,
  announcement: {
    subject: "Version end of life",
    description: "<p>Body</p>",
    dryRunCaseId: "case-1",
    audience: "Specific projects (2 selected)",
    projects: [
      { id: "p-1", key: "ACME-1" },
      { id: "p-2", key: "BETA-2" },
    ],
    projectsMore: 3,
  },
};

function renderPage(): void {
  render(
    <MemoryRouter initialEntries={["/approvals/req-1"]}>
      <Routes>
        <Route path="/approvals/:approvalId" element={<CsmApprovalDetailPage />} />
      </Routes>
    </MemoryRouter>,
  );
}

describe("CsmApprovalDetailPage", () => {
  it("shows who it is sent to and the sample link, not the html summary, and says changes were requested", () => {
    mocks.request = base;
    renderPage();
    expect(screen.getByText("Specific projects (2 selected)")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "ACME-1" })).toHaveAttribute("href", "/customers/projects/p-1");
    expect(screen.getByRole("link", { name: "BETA-2" })).toHaveAttribute("href", "/customers/projects/p-2");
    expect(screen.getByTestId("approval-projects")).toHaveTextContent("and 3 more");
    expect(screen.getByTestId("approval-sample-link")).toHaveAttribute("href", "/cases/case-1");
    expect(screen.queryByText(/Raw html summary/)).not.toBeInTheDocument();
    expect(screen.getByText("Changes requested by")).toBeInTheDocument();
    expect(screen.getByText("What needs to change")).toBeInTheDocument();
  });

  it("shows the project keys as plain text to someone who cannot open projects", () => {
    mocks.request = base;
    mocks.canViewProjects = false;
    renderPage();
    expect(screen.getByTestId("approval-projects")).toHaveTextContent("ACME-1, BETA-2");
    expect(screen.queryByRole("link", { name: "ACME-1" })).not.toBeInTheDocument();
    mocks.canViewProjects = true;
  });

  it("shows no sample link when the dry run has not made one", () => {
    mocks.request = { ...base, announcement: { ...base.announcement!, dryRunCaseId: undefined } };
    renderPage();
    expect(screen.queryByTestId("approval-sample-link")).not.toBeInTheDocument();
  });
});
