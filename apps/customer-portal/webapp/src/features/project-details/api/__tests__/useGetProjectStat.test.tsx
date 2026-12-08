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

import { renderHook, waitFor } from "@testing-library/react";
import { describe, expect, it, vi, beforeEach } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { useGetProjectStat } from "@features/project-details/api/useGetProjectStat";
import type { ReactNode } from "react";

const validProjectId = "1890347890";

const mockProjectStats = {
  projectStats: {
    openCases: 3,
    activeChats: 1,
    deployments: 2,
    slaStatus: "All Good",
    outstandingCaseCount: 3,
    outstandingServiceRequestCount: 0,
    outstandingEngagementCount: 0,
    outstandingSraCount: 0,
    outstandingChangeRequestCount: 0,
    outstandingAnnouncementCount: 0,
  },
  recentActivity: {
    totalHours: 10,
    billableHours: 8,
    lastDeploymentOn: "2026-01-01 00:00:00",
  },
};

// The hook calls the backend through the authenticated client. The stand-in
// backend has stats for one project and answers any other id with a 404.
const mockAuthFetch = vi.fn(async (url: string) =>
  url === `https://api.test/projects/${validProjectId}/stats`
    ? { ok: true, status: 200, json: async () => mockProjectStats }
    : { ok: false, status: 404, statusText: "Not Found" },
);

vi.mock("@/hooks/useAuthApiClient", () => ({
  useAuthApiClient: () => mockAuthFetch,
}));

vi.mock("@asgardeo/react", () => ({
  useAsgardeo: () => ({
    getIdToken: vi.fn().mockResolvedValue("mock-token"),
    isSignedIn: true,
    isLoading: false,
  }),
}));

vi.mock("@hooks/useLogger", () => ({
  useLogger: () => ({
    debug: vi.fn(),
    info: vi.fn(),
    warn: vi.fn(),
    error: vi.fn(),
  }),
}));

const createWrapper = () => {
  const queryClient = new QueryClient({
    defaultOptions: {
      queries: {
        retry: false,
      },
    },
  });
  return ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  );
};

describe("useGetProjectStat", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    (
      window as unknown as {
        config?: { CUSTOMER_PORTAL_BACKEND_BASE_URL?: string };
      }
    ).config = {
      CUSTOMER_PORTAL_BACKEND_BASE_URL: "https://api.test",
    };
  });

  it("should return project stats for a valid project ID", async () => {
    const { result } = renderHook(() => useGetProjectStat(validProjectId), {
      wrapper: createWrapper(),
    });

    await waitFor(() => expect(result.current.isSuccess).toBe(true));

    const response = result.current.data;
    expect(response).toBeDefined();
    expect(response?.projectStats).toEqual(mockProjectStats.projectStats);
    expect(response?.recentActivity).toEqual(mockProjectStats.recentActivity);
  });

  it("should error for an invalid project ID", async () => {
    const invalidProjectId = "invalid-id";

    const { result } = renderHook(() => useGetProjectStat(invalidProjectId), {
      wrapper: createWrapper(),
    });

    await waitFor(() => expect(result.current.isError).toBe(true));

    expect(result.current.error).toBeDefined();
    // The hook reports the backend's status text; the older "not found for
    // ID" wording came from the mock mode removed in 80bfbe284.
    expect(result.current.error?.message).toContain(
      "Error fetching project stats: Not Found",
    );
  });
});
