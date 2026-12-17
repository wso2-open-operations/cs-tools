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

import { render, screen, fireEvent } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { ThemeProvider, createTheme } from "@wso2/oxygen-ui";
import { MemoryRouter } from "react-router";
import CaseDetailsContent from "@case-details-details/CaseDetailsContent";
import { TestProviders } from "@utils/test-utils/TestProviders";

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
  severity: { id: "60", label: "S0" },
  status: { id: "1", label: "Open" },
  closedOn: null,
  closedBy: null,
  hasAutoClosed: null,
  engineerEmail: null,
  findingsResolved: null,
  findingsTotal: null,
};

vi.mock("@features/support/api/useGetAIChatHistory", () => ({
  default: () => ({ comments: [], isLoading: false }),
}));

vi.mock("@features/support/api/useConversationRecommendationsSearch", () => ({
  useConversationRecommendationsSearch: () => ({
    data: undefined,
    isLoading: false,
  }),
}));

vi.mock("@features/support/api/usePostCaseEscalationsSearch", () => ({
  usePostCaseEscalationsSearch: () => ({
    data: undefined,
    refetch: vi.fn(),
  }),
}));

vi.mock("@features/support/api/usePendingVerificationsSearch", () => ({
  usePendingVerificationsSearch: () => ({ data: undefined }),
}));

vi.mock("@features/settings/api/useGetProjectContacts", () => ({
  default: () => ({ data: [] }),
}));

vi.mock("@features/settings/api/useGetUserDetails", () => ({
  default: () => ({ data: undefined, isLoading: false }),
}));

vi.mock("@api/useGetProjectDetails", () => ({
  default: () => ({ data: undefined }),
}));

vi.mock("@hooks/useCustomerPermissions", () => ({
  useCustomerPermissions: () => ({
    isExternalUser: true,
    canCreateCase: true,
    canUpdateCase: true,
  }),
}));

vi.mock("@features/support/api/usePostCaseEscalation", () => ({
  usePostCaseEscalation: () => ({ mutate: vi.fn(), isPending: false }),
}));

vi.mock("@features/support/api/usePostComment", () => ({
  usePostComment: () => ({ mutate: vi.fn(), isPending: false }),
}));

vi.mock("@features/support/api/useCreatePendingVerification", () => ({
  useCreatePendingVerification: () => ({ mutate: vi.fn(), isPending: false }),
}));

vi.mock("@features/support/api/useVerifyPendingVerification", () => ({
  useVerifyPendingVerification: () => ({ mutate: vi.fn(), isPending: false }),
}));

vi.mock("@hooks/useLogger", () => ({
  useLogger: () => ({
    debug: vi.fn(),
    info: vi.fn(),
    warn: vi.fn(),
    error: vi.fn(),
  }),
}));

vi.mock("@api/useGetProjectFilters", () => ({
  default: () => ({
    data: { caseStates: [{ id: "3", label: "Closed" }] },
  }),
}));

vi.mock("@features/support/api/usePatchCase", () => ({
  usePatchCase: () => ({ mutate: vi.fn(), isPending: false }),
}));

vi.mock("@context/success-banner/SuccessBannerContext", () => ({
  useSuccessBanner: () => ({ showSuccess: vi.fn() }),
}));

vi.mock("@context/error-banner/ErrorBannerContext", () => ({
  useErrorBanner: () => ({ showError: vi.fn() }),
}));

vi.mock("@features/support/api/useGetCaseAttachments", () => ({
  useGetCaseAttachments: vi.fn(() => ({
    data: {
      pages: [{ totalRecords: 3, attachments: [], limit: 10, offset: 0 }],
      pageParams: [0],
    },
    isLoading: false,
    isError: false,
    hasNextPage: false,
    isFetchingNextPage: false,
    fetchNextPage: vi.fn(),
  })),
}));


vi.mock("@features/support/api/useGetCallRequests", () => ({
  useGetCallRequests: vi.fn(() => ({
    data: { pages: [{ totalRecords: 2, callRequests: [] }] },
  })),
}));

// Hooks that would otherwise call the backend; none of these tests depend on
// their data, only that they settle.
vi.mock("@features/settings/api/useGetUserDetails", () => ({
  default: () => ({ data: undefined, isLoading: false }),
}));

vi.mock("@features/settings/api/useGetProjectContacts", () => ({
  default: () => ({ data: undefined }),
}));

vi.mock("@api/useGetProjectDetails", () => ({
  default: () => ({ data: undefined }),
}));

// The action row only offers state actions to callers who can create and
// update cases.
vi.mock("@hooks/useCustomerPermissions", () => ({
  useCustomerPermissions: () => ({
    isExternalUser: true,
    isInternalUser: false,
    isReadOnly: false,
    isContactOfProject: () => false,
    canCreateCase: true,
    canUpdateCase: true,
    isLoading: false,
  }),
}));

vi.mock("@case-details/CaseDetailsTabPanels", () => ({
  __esModule: true,
  default: () => <div data-testid="tab-panels">Tab panels</div>,
}));

function renderContent(
  props: {
    data?: typeof mockCaseDetails;
    isLoading?: boolean;
    isError?: boolean;
    caseId?: string;
    onBack?: () => void;
  } = {},
) {
  return render(
    <TestProviders><MemoryRouter>
      <ThemeProvider theme={createTheme()}>
        <CaseDetailsContent
          data={props.data ?? mockCaseDetails}
          isLoading={props.isLoading ?? false}
          isError={props.isError ?? false}
          caseId={props.caseId ?? "case-001"}
          onBack={props.onBack ?? vi.fn()}
        />
      </ThemeProvider>
    </MemoryRouter></TestProviders>,
  );
}

describe("CaseDetailsContent", () => {
  it("should show loading skeleton when isLoading is true", () => {
    renderContent({ data: undefined, isLoading: true });
    expect(screen.getByRole("button", { name: /^back$/i })).toBeInTheDocument();
    const skeletons = document.querySelectorAll(".MuiSkeleton-root");
    expect(skeletons.length).toBeGreaterThan(0);
  });

  it("should render header and action row when not in focus mode", () => {
    renderContent();
    expect(screen.getByText("CS0001001")).toBeInTheDocument();
    // The action row's "Manage State" label was dropped (39773ca17); its state
    // buttons, here Close for an open case, are what marks it as rendered.
    expect(screen.getByRole("button", { name: "Close" })).toBeInTheDocument();
  });

  it("should hide header and action row when focus mode is on", () => {
    renderContent();
    expect(screen.getByText("CS0001001")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Close" })).toBeInTheDocument();
    const focusButton = screen.getByRole("button", { name: /focus mode/i });
    fireEvent.click(focusButton);
    expect(screen.queryByText("CS0001001")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Close" })).not.toBeInTheDocument();
  });

  it("should show attachment count in Attachments tab label when available", () => {
    renderContent();
    expect(screen.getByText("Attachments (3)")).toBeInTheDocument();
  });

  it("should omit Calls tab when case status is not eligible for call scheduling", () => {
    renderContent();
    expect(screen.queryByRole("tab", { name: /^calls/i })).not.toBeInTheDocument();
  });

  it("should show Calls tab when case status allows call scheduling", () => {
    renderContent({
      data: {
        ...mockCaseDetails,
        // Customers see the merged "In Progress" label (CaseStatus.WORK_IN_PROGRESS).
        status: { id: "2", label: "In Progress" },
      },
    });
    expect(screen.getByRole("tab", { name: /^calls/i })).toBeInTheDocument();
  });

  it("should render tab panels", () => {
    renderContent();
    expect(screen.getByTestId("tab-panels")).toBeInTheDocument();
  });
});
