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
import { render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import ApprovalShareLink from "./ApprovalShareLink";

const get = vi.fn();
vi.mock("@api/backend/client", () => ({ useBackendApi: () => ({ get }) }));

const ID = "00000000-0000-0000-0000-00000000000a";
const APPROVAL = "00000000-0000-0000-0000-00000000000b";

function renderLink(onlyWhenNotEmailed?: boolean) {
  return render(
    <QueryClientProvider client={new QueryClient()}>
      <ApprovalShareLink entityType="announcement" entityId={ID} onlyWhenNotEmailed={onlyWhenNotEmailed} />
    </QueryClientProvider>,
  );
}

function pending(row: Record<string, unknown>) {
  return { requests: [{ id: APPROVAL, entityType: "announcement", entityId: ID, ...row }], total: 1, limit: 1, offset: 0 };
}

describe("ApprovalShareLink", () => {
  beforeEach(() => get.mockReset());

  it("shows the approval page link of the pending request, with a copy button", async () => {
    get.mockResolvedValue(pending({ recipients: [], ccRecipients: [] }));
    renderLink(true);
    expect(await screen.findByText(`${window.location.origin}/approvals/${APPROVAL}`)).toBeTruthy();
    expect(screen.getByRole("button", { name: /copy approval link/i })).toBeTruthy();
    expect(get).toHaveBeenCalledWith(expect.stringContaining(`entityType=announcement&entityId=${ID}`));
    expect(get).toHaveBeenCalledWith(expect.stringContaining("status=pending"));
  });

  it("is hidden when the approvers were emailed and only the no-email case is wanted", async () => {
    get.mockResolvedValue(pending({ recipients: ["a@wso2.com"], ccRecipients: [] }));
    const { container } = renderLink(true);
    await waitFor(() => expect(get).toHaveBeenCalled());
    expect(container.innerHTML).toBe("");
  });

  it("is hidden when there is no pending request", async () => {
    get.mockResolvedValue({ requests: [], total: 0, limit: 1, offset: 0 });
    const { container } = renderLink();
    await waitFor(() => expect(get).toHaveBeenCalled());
    expect(container.innerHTML).toBe("");
  });
});
