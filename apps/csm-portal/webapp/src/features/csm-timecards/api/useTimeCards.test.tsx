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

import { act, renderHook, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { describe, expect, it, vi } from "vitest";
import type { ReactNode } from "react";
import { usePostTimeCard } from "@features/csm-timecards/api/useTimeCards";
import { emptyBreakdown } from "@features/csm-timecards/utils/timeCardTotals";
import type { BeCreateTimeCardPayload } from "@api/backend/types";

// useTimeCards.ts reads window.config transitively; mock the client and
// config so only the create payload mapping is exercised.
const postMock = vi.fn();
vi.mock("@api/backend/client", () => ({
  useBackendApi: () => ({ post: postMock }),
}));
vi.mock("@config/apiConfig", () => ({ apiConfig: { backendUrl: "https://example.test" } }));

describe("usePostTimeCard", () => {
  it("sends every selected approver id, in selection order", async () => {
    postMock.mockResolvedValue({
      timeCard: {
        id: "card-1",
        totalTime: 60,
        workDate: "2026-07-13",
        createdOn: "2026-07-13",
        hasBillable: true,
        state: "submitted",
      },
    });
    const client = new QueryClient({ defaultOptions: { mutations: { retry: false } } });
    const wrapper = ({ children }: { children: ReactNode }): ReactNode => (
      <QueryClientProvider client={client}>{children}</QueryClientProvider>
    );
    const { result } = renderHook(() => usePostTimeCard(), { wrapper });

    await act(async () => {
      result.current.mutate({
        caseId: "case-1",
        caseNumber: "CS0000001",
        projectId: "proj-1",
        projectName: "Acme",
        date: "2026-07-13",
        breakdown: { ...emptyBreakdown(), analysisDebugging: 60 },
        billable: true,
        workLogComment: "<p>Investigated.</p>",
        issueComplexity: "Low",
        approvers: [
          { id: "lead-2", name: "Sam Lead" },
          { id: "lead-1", name: "Priya Lead" },
        ],
      });
    });

    await waitFor(() => expect(postMock).toHaveBeenCalledTimes(1));
    const [path, payload] = postMock.mock.calls[0] as [string, BeCreateTimeCardPayload];
    expect(path).toBe("/time-cards");
    expect(payload.approverIds).toEqual(["lead-2", "lead-1"]);
  });
});
