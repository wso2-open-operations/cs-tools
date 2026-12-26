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

import { render } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import ServiceRequestDetailContent from "@features/operations/components/service-requests/ServiceRequestDetailContent";
import { mapActivityToComment } from "@features/support/api/caseCommentsRefresh";

const { RESOLVED_URL, COMMENT_HTML, previewState } = vi.hoisted(() => ({
  previewState: { isLoading: false },
  RESOLVED_URL: "data:image/png;base64,AAAA",
  COMMENT_HTML:
    '<p>hi</p><img src="/0123456789abcdef0123456789abcdef.iix" alt="resolved">' +
    '<img src="/fedcba9876543210fedcba9876543210.iix" alt="unmatched">' +
    '<img src="fedcba9876543210fedcba9876543211" alt="bare">' +
    '<img src="https://files.example.com/a/fedcba9876543210fedcba9876543212.iix?x=1" alt="legacy">',
}));

// The activity feed carries no per-comment attachment metadata, so the SR
// comment list resolves attachment image references through the authenticated
// preview fetch (mocked here at the fetch boundary): a resolved image renders,
// an unresolved one shows the unavailable message, and remote images are dropped.
vi.mock("@api/useAttachmentPreview", () => ({
  useAttachmentPreviews: (ids: string[]) => ({
    dataUrls: new Map(
      ids.filter((id) => id === "0123456789abcdef0123456789abcdef").map((id) => [id, RESOLVED_URL] as const),
    ),
    removedIds: new Set<string>(),
    isLoading: previewState.isLoading,
  }),
}));
vi.unmock("@features/support/hooks/useResolvedInlineImageHtml");
vi.mock("@api/useGetProjectFilters", () => ({
  default: () => ({ data: {}, isLoading: false }),
}));
vi.mock("@features/support/api/usePatchCase", () => ({
  usePatchCase: () => ({ mutateAsync: vi.fn(), isPending: false }),
}));
vi.mock("@context/error-banner/ErrorBannerContext", () => ({
  useErrorBanner: () => ({ showError: vi.fn() }),
}));
vi.mock("@context/success-banner/SuccessBannerContext", () => ({
  useSuccessBanner: () => ({ showSuccess: vi.fn() }),
}));
vi.mock("@features/settings/api/useGetUserDetails", () => ({
  default: () => ({ data: { email: "user@test.dev" }, isLoading: false }),
}));
vi.mock("@features/support/api/useGetCaseCommentsInfinite", () => ({
  default: () => ({
    data: {
      pages: [
        {
          // The real activity mapper, fed an image-bearing activity as the API sends it.
          comments: [
            mapActivityToComment({
              id: "c1",
              content: COMMENT_HTML,
              createdOn: "2026-10-12T10:16:00Z",
              createdBy: "csm@wso2.com",
              createdByFullName: "CSM",
              type: "comments",
            }),
          ],
        },
      ],
    },
    isLoading: false,
    isError: false,
    hasNextPage: false,
    isFetchingNextPage: false,
    fetchNextPage: vi.fn(),
  }),
}));
vi.mock("@features/support/api/usePostComment", () => ({
  usePostComment: () => ({ mutateAsync: vi.fn(), isPending: false }),
}));
vi.mock("@hooks/useLogger", () => ({
  useLogger: () => ({ error: vi.fn(), debug: vi.fn() }),
}));
vi.mock("@case-details-attachments/CaseDetailsAttachmentsPanel", () => ({
  default: () => <div data-testid="attachments-panel" />,
}));
vi.mock("@components/rich-text-editor/Editor", () => ({
  default: () => <div data-testid="comment-editor" />,
}));

const caseDetails = {
  id: "case-1",
  number: "SR100",
  title: "Renew certificate",
  description: "Details",
  status: { id: "1", label: "Open" },
  severity: { id: "3", label: "S3" },
  createdOn: "2026-01-01",
} as never;

const renderContent = () =>
  render(
    <ServiceRequestDetailContent
      data={caseDetails}
      isLoading={false}
      isError={false}
      caseId="case-1"
      projectId="proj-1"
      onBack={() => {}}
    />,
  );

describe("ServiceRequestDetailContent comment images", () => {
  beforeEach(() => {
    previewState.isLoading = false;
  });

  it("shows a loading placeholder, not the unavailable message, while previews are pending", () => {
    previewState.isLoading = true;
    const { container } = renderContent();
    expect(container.textContent).not.toContain("This image is not available.");
    expect(container.querySelectorAll("img")).toHaveLength(0);
    expect(container.querySelector(".MuiSkeleton-root")).not.toBeNull();
  });

  it("renders the resolved attachment image, marks unresolved ones unavailable and drops remote images", () => {
    const { container } = render(
      <ServiceRequestDetailContent
        data={caseDetails}
        isLoading={false}
        isError={false}
        caseId="case-1"
        projectId="proj-1"
        onBack={() => {}}
      />,
    );
    const srcs = Array.from(container.querySelectorAll("img")).map((i) => i.getAttribute("src"));
    expect(srcs).toEqual([RESOLVED_URL]);
    expect(container.textContent).toContain("This image is not available.");
    expect(container.innerHTML).not.toContain("files.example.com");
  });
});
