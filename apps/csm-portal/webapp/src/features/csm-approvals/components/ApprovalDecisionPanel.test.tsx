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
import { beforeEach, describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";
import ApprovalDecisionPanel from "@features/csm-approvals/components/ApprovalDecisionPanel";
import type { ApprovalRequest } from "@features/csm-approvals/types/approvalRequests";

const mocks = vi.hoisted(() => ({
  canApproveRequests: true,
  email: "approver@example.com" as string | undefined,
  post: vi.fn(async () => ({})),
  postEmpty: vi.fn(async () => ({})),
}));

vi.mock("@api/backend/client", () => ({
  useBackendApi: () => ({ post: mocks.post, postEmpty: mocks.postEmpty }),
}));
vi.mock("@context/current-user/usePortalAccess", () => ({
  usePortalAccess: () => ({ canApproveRequests: mocks.canApproveRequests }),
}));
vi.mock("@hooks/useIdTokenClaims", () => ({
  useIdTokenClaims: () => (mocks.email ? { email: mocks.email } : undefined),
}));

const request = (partial: Partial<ApprovalRequest> = {}): ApprovalRequest => ({
  id: "req-1",
  entityType: "banner",
  entityId: "b-1",
  title: "Planned maintenance",
  summary: null,
  status: "pending",
  requestedBy: "requester@example.com",
  requestedByName: null,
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

function renderPanel(r: ApprovalRequest): void {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <ApprovalDecisionPanel request={r} />
    </QueryClientProvider>,
  );
}

describe("ApprovalDecisionPanel", () => {
  beforeEach(() => {
    mocks.canApproveRequests = true;
    mocks.email = "approver@example.com";
    mocks.post.mockClear();
    mocks.postEmpty.mockClear();
  });

  it("renders nothing once the request is decided", () => {
    renderPanel(request({ status: "approved" }));
    expect(screen.queryByTestId("approval-decision-panel")).not.toBeInTheDocument();
  });

  it("lets an approver approve with a note", async () => {
    renderPanel(request());
    fireEvent.change(screen.getByLabelText(/note/i), { target: { value: "Looks good" } });
    fireEvent.click(screen.getByRole("button", { name: "Approve" }));
    await waitFor(() =>
      expect(mocks.post).toHaveBeenCalledWith("/approval-requests/req-1/approve", { note: "Looks good" }),
    );
  });

  it("needs a note before it asks for changes", async () => {
    renderPanel(request());
    fireEvent.click(screen.getByRole("button", { name: "Request changes" }));
    expect(mocks.post).not.toHaveBeenCalled();
    expect(screen.getByRole("button", { name: "Request changes" })).toBeDisabled();
    fireEvent.change(screen.getByLabelText(/what needs to change/i), { target: { value: "Wrong date" } });
    fireEvent.click(screen.getByRole("button", { name: "Request changes" }));
    await waitFor(() =>
      expect(mocks.post).toHaveBeenCalledWith("/approval-requests/req-1/reject", { note: "Wrong date" }),
    );
  });

  it("hides Approve and Request changes from the requester, who can cancel", async () => {
    mocks.email = "Requester@example.com";
    renderPanel(request());
    expect(screen.queryByRole("button", { name: "Approve" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Request changes" })).not.toBeInTheDocument();
    expect(screen.getByText(/someone else has to approve/i)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Cancel request" }));
    await waitFor(() => expect(mocks.postEmpty).toHaveBeenCalledWith("/approval-requests/req-1/cancel"));
  });

  it("offers a non-approver no decision", () => {
    mocks.canApproveRequests = false;
    renderPanel(request());
    expect(screen.queryByRole("button", { name: "Approve" })).not.toBeInTheDocument();
    expect(screen.getByText(/waiting for an approver/i)).toBeInTheDocument();
  });
});
