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
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { describe, expect, it, vi } from "vitest";
import { ThemeProvider, createTheme } from "@wso2/oxygen-ui";
import CaseDetailsActivityPanel from "@case-details-activity/CaseDetailsActivityPanel";
import { ErrorBannerProvider } from "@context/error-banner/ErrorBannerContext";
import LoggerProvider from "@context/logger/LoggerProvider";

const mockCaseComments = [
  {
    id: "c1",
    content:
      "Thanks for the detailed recommendations. I'll review with our team.",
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
  {
    id: "c3",
    content: "Automated note without an author.",
    type: "comments",
    createdOn: "2026-02-12T09:00:00",
    createdBy: null,
    isEscalated: false,
  },
];

const mockUserDetails = {
  id: "u1",
  email: "user@test.com",
  lastName: "User",
  firstName: "Test",
  timeZone: "UTC",
};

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

// The comment input is only rendered for users who may create cases.
vi.mock("@hooks/useCustomerPermissions", () => ({
  useCustomerPermissions: () => ({
    isLoading: false,
    isExternalUser: true,
    canCreateCase: true,
    canUpdateCase: true,
  }),
}));

// The comment box is only drawn for callers who may create cases.
vi.mock("@hooks/useCustomerPermissions", () => ({
  useCustomerPermissions: () => ({ canCreateCase: true, isLoading: false }),
}));

vi.mock("@asgardeo/react", () => ({
  useAsgardeo: vi.fn(() => ({
    isSignedIn: true,
    isLoading: false,
  })),
}));

function renderPanel(
  props: {
    projectId?: string;
    caseId?: string;
    caseCreatedOn?: string | null;
  } = {},
) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <ThemeProvider theme={createTheme()}>
        <LoggerProvider>
          <ErrorBannerProvider>
            <CaseDetailsActivityPanel
              projectId={props.projectId ?? "project-001"}
              caseId={props.caseId ?? "case-001"}
              caseCreatedOn={props.caseCreatedOn}
            />
          </ErrorBannerProvider>
        </LoggerProvider>
      </ThemeProvider>
    </QueryClientProvider>,
  );
}

describe("CaseDetailsActivityPanel", () => {
  it("should render comments from API", () => {
    renderPanel();
    expect(
      screen.getByText(/Thanks for the detailed recommendations/),
    ).toBeInTheDocument();
    expect(screen.getByText(/Show more/)).toBeInTheDocument();
  });

  it("shows System as the author of a comment with a null createdBy", () => {
    renderPanel();
    expect(screen.getByText(/Automated note without an author/)).toBeInTheDocument();
    expect(screen.getAllByText("System").length).toBeGreaterThan(0);
    expect(screen.queryByText("Unknown")).not.toBeInTheDocument();
  });

  // The "Support Engineer" text chip was replaced by a "Technical Team" badge
  // on the avatar, driven by the backend's createdByIsInternal flag.
  it("should badge the avatar of a comment from an internal author", () => {
    renderPanel();
    expect(screen.getAllByLabelText("Technical Team")).toHaveLength(1);
  });

  // The "Case created on" divider was removed from the activity timeline in
  // 0af76cc7d ("caseCreatedOn is no longer passed through"), so supplying the
  // date must not bring it back.
  it("should not show the case created divider even when caseCreatedOn is provided", () => {
    renderPanel({ caseCreatedOn: "2026-01-31 10:45:12" });
    expect(screen.queryByText(/Case created on/)).not.toBeInTheDocument();
  });

  it("should not show case created section when caseCreatedOn is null", () => {
    renderPanel({ caseCreatedOn: null });
    expect(screen.queryByText(/Case created on/)).not.toBeInTheDocument();
  });

  it("should not show You label for current user comments", () => {
    renderPanel();
    expect(screen.queryByText("You")).not.toBeInTheDocument();
  });

  it("should render input field and send button", () => {
    renderPanel();
    expect(
      screen.getByRole("button", { name: /send comment/i }),
    ).toBeInTheDocument();
    expect(screen.getByRole("textbox")).toBeInTheDocument();
  });
});
