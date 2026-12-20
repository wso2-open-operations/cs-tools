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
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router";
import { beforeEach, describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";
import CsmApprovalsPage from "@features/csm-approvals/pages/CsmApprovalsPage";
import CsmApprovalDetailPage from "@features/csm-approvals/pages/CsmApprovalDetailPage";

const mocks = vi.hoisted(() => ({
  get: vi.fn(),
  post: vi.fn(async () => ({})),
}));

vi.mock("@api/backend/client", () => ({
  BackendApiError: class extends Error {},
  useBackendApi: () => ({ get: mocks.get, post: mocks.post, postEmpty: vi.fn() }),
}));
vi.mock("@context/current-user/usePortalAccess", () => ({
  usePortalAccess: () => ({ canApproveRequests: true }),
}));
vi.mock("@hooks/useIdTokenClaims", () => ({
  useIdTokenClaims: () => ({ email: "approver@example.com" }),
}));

const row = (id: string, partial: Record<string, unknown> = {}): Record<string, unknown> => ({
  id,
  entityType: "banner",
  entityId: "b-1",
  title: `Request ${id}`,
  summary: null,
  status: "pending",
  requestedBy: "requester@example.com",
  requestedByName: "Riley Requester",
  requestedOn: "2026-07-01T10:00:00Z",
  approvedBy: null,
  approvedOn: null,
  rejectedBy: null,
  rejectedOn: null,
  decisionNote: null,
  cancelledOn: null,
  stale: false,
  ...partial,
});

function renderAt(path: string): void {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={[path]}>
        <Routes>
          <Route path="/approvals" element={<CsmApprovalsPage />} />
          <Route path="/approvals/:approvalId" element={<CsmApprovalDetailPage />} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

describe("CsmApprovalsPage", () => {
  beforeEach(() => {
    mocks.get.mockReset();
    mocks.post.mockClear();
  });

  it("lists pending requests first and asks for every one on the All tab", async () => {
    mocks.get.mockResolvedValue({ requests: [row("r1")], total: 1, limit: 20, offset: 0 });
    renderAt("/approvals");
    expect(await screen.findByText("Request r1")).toBeInTheDocument();
    expect(mocks.get.mock.calls[0][0]).toContain("status=pending");
    expect(screen.getByText("Riley Requester")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("tab", { name: "All" }));
    await waitFor(() => {
      const last = mocks.get.mock.calls[mocks.get.mock.calls.length - 1][0] as string;
      expect(last).not.toContain("status=");
    });
  });

  it("says when nothing is waiting", async () => {
    mocks.get.mockResolvedValue({ requests: [], total: 0, limit: 20, offset: 0 });
    renderAt("/approvals");
    expect(await screen.findByText("Nothing is waiting for approval.")).toBeInTheDocument();
  });
});

describe("CsmApprovalDetailPage", () => {
  beforeEach(() => {
    mocks.get.mockReset();
  });

  it("shows the banner preview and the decision buttons for an approver", async () => {
    mocks.get.mockResolvedValue(
      row("r1", {
        entity: {
          banner: {
            html: '<div data-banner="1">Maintenance tonight</div>',
            visibleInCustomerPortal: true,
            visibleInCsmPortal: false,
            startsAt: null,
            expiresAt: null,
          },
        },
      }),
    );
    renderAt("/approvals/r1");
    expect(await screen.findByTestId("approval-banner-preview")).toHaveTextContent("Maintenance tonight");
    expect(screen.getByText(/Customer portal/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Approve" })).toBeInTheDocument();
  });

  it("shows the announcement and who approved it, with no decision buttons", async () => {
    mocks.get.mockResolvedValue(
      row("r2", {
        entityType: "announcement",
        status: "approved",
        approvedBy: "boss@example.com",
        approvedOn: "2026-07-02T10:00:00Z",
        entity: { announcement: { subject: "Upgrade window", description: "<p>Details</p>" } },
      }),
    );
    renderAt("/approvals/r2");
    expect(await screen.findByTestId("approval-announcement-preview")).toHaveTextContent("Upgrade window");
    expect(screen.getByText(/boss@example.com/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Approve" })).not.toBeInTheDocument();
  });

  it("warns when an approved banner changed afterwards", async () => {
    mocks.get.mockResolvedValue(
      row("r3", { status: "approved", stale: true, approvedBy: "boss@example.com", approvedOn: "2026-07-02T10:00:00Z" }),
    );
    renderAt("/approvals/r3");
    expect(await screen.findByText(/needs approval again/i)).toBeInTheDocument();
  });

  it("says so when the request does not exist", async () => {
    mocks.get.mockResolvedValue(null);
    renderAt("/approvals/missing");
    expect(await screen.findByText(/does not exist/i)).toBeInTheDocument();
  });
});
