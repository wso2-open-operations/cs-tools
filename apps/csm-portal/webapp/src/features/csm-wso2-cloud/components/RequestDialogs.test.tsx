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

import "@testing-library/jest-dom/vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import type { ComponentType } from "react";
import { describe, expect, it, vi } from "vitest";
import ApproveRequestDialog from "@features/csm-wso2-cloud/components/ApproveRequestDialog";
import CancelRequestDialog from "@features/csm-wso2-cloud/components/CancelRequestDialog";
import RejectRequestDialog from "@features/csm-wso2-cloud/components/RejectRequestDialog";
import type { CloudRequest } from "@features/csm-wso2-cloud/types/wso2Cloud";

vi.mock("@api/backend/client", () => ({ useBackendApi: () => ({}) }));

const request = (number: string): CloudRequest => ({
  id: number,
  number,
  type: "lock_user",
  target: { kind: "user", id: "user-1", label: "user-1" },
  summary: "Lock user user-1",
  status: "pending",
  requestedBy: "someone@example.com",
  requestedOn: "2026-12-01T10:00:00Z",
});

describe.each([
  ["Approve", ApproveRequestDialog],
  ["Reject", RejectRequestDialog],
  ["Cancel", CancelRequestDialog],
] as [string, ComponentType<{ request: CloudRequest | null; onClose: () => void }>][])("%s dialog", (verb, Dialog) => {
  it("keeps naming the request while it closes, and the next one when opened again", () => {
    const client = new QueryClient();
    const dialog = (r: CloudRequest | null) => (
      <QueryClientProvider client={client}>
        <Dialog request={r} onClose={() => {}} />
      </QueryClientProvider>
    );
    const { rerender } = render(dialog(request("WCR0000001")));
    // Closed, but still on screen for the closing animation.
    rerender(dialog(null));
    expect(screen.getByText(`${verb} WCR0000001?`)).toBeInTheDocument();
    expect(screen.getByText(/Lock user user-1/)).toBeInTheDocument();
    rerender(dialog(request("WCR0000002")));
    expect(screen.getByText(`${verb} WCR0000002?`)).toBeInTheDocument();
  });
});
