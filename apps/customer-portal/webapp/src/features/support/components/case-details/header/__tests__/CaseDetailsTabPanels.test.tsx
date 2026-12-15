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

import { act, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import CaseDetailsTabPanels from "@case-details/CaseDetailsTabPanels";
import { ThemeProvider, createTheme } from "@wso2/oxygen-ui";
import { ErrorBannerProvider } from "@context/error-banner/ErrorBannerContext";
import { SuccessBannerProvider } from "@context/success-banner/SuccessBannerContext";
import LoggerProvider from "@context/logger/LoggerProvider";
import type { CaseDetails } from "@features/support/types/cases";

const queryClient = new QueryClient({
  defaultOptions: { queries: { retry: false } },
});

const mockCaseDetails = {
  id: "case-001",
  internalId: "INT-1",
  number: "CS0001001",
  createdOn: "2026-01-31 10:45:12",
  updatedOn: "2026-02-10 23:47:57",
  title: "Test case",
  description: "Desc",
  slaResponseTime: "129671000",
  product: null,
  account: { type: null, id: "acc-1", label: "Account" },
  csManager: null,
  assignedEngineer: null,
  project: { id: "p1", label: "Project" },
  type: { id: "1", label: "Incident" },
  deployment: { id: "d1", label: "Production" },
  deployedProduct: null,
  relatedCase: null,
  conversation: null,
  issueType: null,
  status: { id: "1", label: "Open" },
  severity: { id: "60", label: "S0" },
  closedOn: null,
  closedBy: null,
  hasAutoClosed: null,
};

const mockCaseComments = [
  {
    id: "c1",
    content: "Thanks for the detailed recommendations. I'll review.",
    type: "comments",
    createdOn: "2026-02-12T11:15:42",
    createdBy: "user@test.com",
    isEscalated: false,
  },
  {
    id: "c2",
    content: "Show more content here.",
    type: "comments",
    createdOn: "2026-02-12T10:30:15",
    createdBy: "support@wso2.com",
    createdByIsInternal: true,
    isEscalated: false,
  },
];

const mockCaseAttachments = [
  {
    id: "a1",
    name: "file.txt",
    type: "text/plain",
    downloadUrl: "/file",
    createdOn: "2026-02-01",
    createdBy: "user@test.com",
  },
];

const mockUserDetails = {
  id: "u1",
  email: "user@test.com",
  lastName: "User",
  firstName: "Test",
  timeZone: "UTC",
};

vi.mock("@case-details-attachments/UploadAttachmentModal", () => ({
  __esModule: true,
  default: () => null,
}));

vi.mock("@features/support/api/useGetCaseAttachments", () => ({
  useGetCaseAttachments: vi.fn(() => ({
    data: {
      pages: [
        {
          attachments: mockCaseAttachments,
          totalRecords: mockCaseAttachments.length,
          limit: 10,
          offset: 0,
        },
      ],
      pageParams: [0],
    },
    isLoading: false,
    isError: false,
    hasNextPage: false,
    isFetchingNextPage: false,
    fetchNextPage: vi.fn(),
    isFetchNextPageError: false,
  })),
  flattenCaseAttachments: (data: any) =>
    data?.pages?.flatMap((p: any) => p.attachments ?? []) ?? [],
}));

// The Knowledge Base tab builds its request from the case's AI chat history.
vi.mock("@features/support/api/useGetAIChatHistory", () => ({
  __esModule: true,
  default: vi.fn(() => ({
    comments: mockCaseComments,
    isLoading: false,
    isError: false,
    error: null,
  })),
}));

// The Activity tab reads case comments via the infinite comments query (the AI
// chat history hook below only feeds the Knowledge Base recommendations).
vi.mock("@features/support/api/useGetCaseCommentsInfinite", () => ({
  __esModule: true,
  default: vi.fn(() => ({
    data: {
      pages: [
        {
          comments: mockCaseComments,
          totalRecords: mockCaseComments.length,
          offset: 0,
          limit: 10,
        },
      ],
      pageParams: [0],
    },
    isLoading: false,
    isError: false,
    error: null,
    hasNextPage: false,
    isFetchingNextPage: false,
    fetchNextPage: vi.fn(),
  })),
}));

vi.mock("@hooks/useCustomerPermissions", () => ({
  useCustomerPermissions: () => ({
    isLoading: false,
    isExternalUser: true,
    canCreateCase: true,
    canUpdateCase: true,
  }),
}));

// The Activity tab reads its comments through useGetCaseCommentsInfinite.
vi.mock("@features/support/api/useGetCaseCommentsInfinite", () => ({
  __esModule: true,
  default: vi.fn(() => ({
    data: {
      pages: [
        {
          comments: mockCaseComments,
          totalRecords: mockCaseComments.length,
          offset: 0,
          limit: 10,
        },
      ],
      pageParams: [0],
    },
    isLoading: false,
    isError: false,
    error: null,
    hasNextPage: false,
    isFetchingNextPage: false,
    fetchNextPage: vi.fn(),
  })),
}));

// The comment box is only drawn for callers who may create cases.
vi.mock("@hooks/useCustomerPermissions", () => ({
  useCustomerPermissions: () => ({
    canCreateCase: true,
    isLoading: false,
    isExternalUser: true,
    isContactOfProject: () => false,
  }),
}));

vi.mock("@features/settings/api/useGetUserDetails", () => ({
  __esModule: true,
  default: vi.fn(() => ({
    data: mockUserDetails,
    isLoading: false,
    isError: false,
  })),
}));

vi.mock("@features/support/api/usePostComment", () => ({
  usePostComment: vi.fn(() => ({
    mutate: vi.fn(),
    isPending: false,
  })),
}));

vi.mock("@features/support/api/useConversationRecommendationsSearch", () => ({
  useConversationRecommendationsSearch: vi.fn(() => ({
    data: { query: "", recommendations: [] },
    isLoading: false,
    isError: false,
  })),
}));

vi.mock("@asgardeo/react", () => ({
  useAsgardeo: vi.fn(() => ({
    isSignedIn: true,
    isLoading: false,
  })),
}));

// The attachments list keeps its skeleton for a minimum time (4000 ms,
// SKELETON_MIN_DISPLAY_MS in the panel); tests use fake timers and step past it.
const SKELETON_MIN_DISPLAY_MS = 4000;

function renderTabPanels(
  panelIndex: number,
  caseId = "case-1",
  options?: { data?: CaseDetails; isError?: boolean },
) {
  const view = renderTabPanelsTree(panelIndex, caseId, options);
  act(() => {
    vi.advanceTimersByTime(SKELETON_MIN_DISPLAY_MS);
  });
  return view;
}

function renderTabPanelsTree(
  panelIndex: number,
  caseId: string,
  options?: { data?: CaseDetails; isError?: boolean },
) {
  return render(
    <MemoryRouter>
      <QueryClientProvider client={queryClient}>
        <ThemeProvider theme={createTheme()}>
          <LoggerProvider>
            <ErrorBannerProvider>
              <SuccessBannerProvider>
                <CaseDetailsTabPanels
                  panelIndex={panelIndex}
                  caseId={caseId}
                  data={options?.data ?? (mockCaseDetails as CaseDetails)}
                  isError={options?.isError ?? false}
                />
              </SuccessBannerProvider>
            </ErrorBannerProvider>
          </LoggerProvider>
        </ThemeProvider>
      </QueryClientProvider>
    </MemoryRouter>,
  );
}

describe("CaseDetailsTabPanels", () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it("should show Activity panel with chat messages when activeTab is 0", () => {
    renderTabPanels(0);
    expect(
      screen.getByText(/Thanks for the detailed recommendations/),
    ).toBeInTheDocument();
    expect(screen.getByText(/Show more/)).toBeInTheDocument();
    // Internal authors are marked with the "Technical Team" avatar badge (the
    // old "Support Engineer" text chip was replaced by it).
    expect(screen.getAllByLabelText("Technical Team").length).toBeGreaterThan(0);
  });

  it("should show Activity placeholder when projectId is missing", () => {
    renderTabPanels(0, "case-1", {
      data: { ...mockCaseDetails, project: null } as CaseDetails,
    });
    expect(
      screen.getByText("Activity timeline will appear here."),
    ).toBeInTheDocument();
  });

  it("should show Details panel with case overview and cards when activeTab is 1", () => {
    renderTabPanels(1);
    expect(screen.getByText("CS0001001")).toBeInTheDocument();
    expect(screen.getByText("Product & Environment")).toBeInTheDocument();
    expect(screen.getByText("Customer Information")).toBeInTheDocument();
  });

  it("should show Attachments panel with list and download when activeTab is 2", () => {
    // The attachments tab keeps its skeleton up for a minimum of 4s (SKELETON_MIN_DISPLAY_MS).
    vi.useFakeTimers();
    try {
      renderTabPanels(2);
      act(() => {
        vi.advanceTimersByTime(4000);
      });
    } finally {
      vi.useRealTimers();
    }
    expect(
      screen.getByRole("button", { name: /upload attachment/i }),
    ).toBeInTheDocument();
    expect(screen.getByText("file.txt")).toBeInTheDocument();
    expect(
      screen.getAllByRole("button", { name: /download/i }).length,
    ).toBeGreaterThan(0);
  });

  it("should show Calls placeholder when activeTab is 3 and project is missing", () => {
    renderTabPanels(3, "case-1", {
      data: { ...mockCaseDetails, project: null } as CaseDetails,
    });
    expect(
      screen.getByText("Call requests will appear here."),
    ).toBeInTheDocument();
  });

  it("should show Knowledge Base recommendations panel when activeTab is 4", () => {
    renderTabPanels(4);
    expect(
      screen.getByText(/No matching knowledge base articles were found for this case/i),
    ).toBeInTheDocument();
  });
});
