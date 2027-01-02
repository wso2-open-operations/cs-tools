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
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";
import { EMPTY_BANNER_CONTENT, buildBannerHtml } from "@features/csm-admin/banners/bannerHtml";
import CsmBannersPage from "@features/csm-admin/banners/CsmBannersPage";

const api = vi.hoisted(() => ({
  banners: [] as Array<Record<string, unknown>>,
  post: vi.fn(async (_path: string, body: Record<string, unknown>) => ({
    id: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
    recipients: ["approver@example.test"],
    ...body,
  })),
  put: vi.fn(async (_path: string, body: Record<string, unknown>) => body),
}));

vi.mock("@features/csm-approvals/api/useSavedApprovalRecipients", () => ({ useSavedApprovalRecipients: () => [] }));
vi.mock("@api/backend/client", () => ({
  useBackendApi: () => ({
    get: async () => ({ banners: api.banners }),
    post: api.post,
    put: api.put,
  }),
}));

vi.mock("@components/rich-text-editor/Editor", () => ({
  default: ({
    value,
    onChange,
  }: {
    value?: string;
    onChange?: (html: string) => void;
  }) => (
    <textarea aria-label="Message" value={value ?? ""} onChange={(event) => onChange?.(event.target.value)} />
  ),
}));

function banner(partial: {
  id: string;
  status: string;
  sortOrder: number;
  visibleInCustomerPortal: boolean;
  visibleInCsmPortal: boolean;
  startsAt: string | null;
  expiresAt: string | null;
  html: string;
}): Record<string, unknown> {
  return partial;
}

api.banners = [
  banner({
    id: "11111111-1111-4111-8111-111111111111",
    status: "published",
    sortOrder: 0,
    visibleInCustomerPortal: true,
    visibleInCsmPortal: false,
    startsAt: "2020-01-01T00:00:00.000Z",
    expiresAt: "2099-01-01T00:00:00.000Z",
    html: buildBannerHtml(
      {
        ...EMPTY_BANNER_CONTENT,
        type: "image",
        title: "Event banner",
        textColor: "#ffffff",
        backgroundColor: "#000000",
        imageUrl: "https://cdn.example.com/event-banner.png",
        linkUrl: "https://example.com",
      },
      "11111111-1111-4111-8111-111111111111",
    ),
  }),
  banner({
    id: "22222222-2222-4222-8222-222222222222",
    status: "draft",
    sortOrder: 1,
    visibleInCustomerPortal: true,
    visibleInCsmPortal: true,
    startsAt: null,
    expiresAt: null,
    html: buildBannerHtml(
      {
        ...EMPTY_BANNER_CONTENT,
        type: "info",
        title: "Portal upgrade",
        message: "Portal upgrade this weekend.",
        closeable: true,
      },
      "22222222-2222-4222-8222-222222222222",
    ),
  }),
  banner({
    id: "33333333-3333-4333-8333-333333333333",
    status: "unpublished",
    sortOrder: 2,
    visibleInCustomerPortal: false,
    visibleInCsmPortal: false,
    startsAt: "2026-06-01T00:00:00.000Z",
    expiresAt: "2026-06-15T00:00:00.000Z",
    html: buildBannerHtml(
      {
        ...EMPTY_BANNER_CONTENT,
        type: "error",
        title: "June sale",
        message: "June sale — ended",
      },
      "33333333-3333-4333-8333-333333333333",
    ),
  }),
];

function renderPage(): void {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <MemoryRouter>
        <CsmBannersPage />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

function renderPageWithCleanup(): () => void {
  renderPage();
  return cleanup;
}

describe("CsmBannersPage", () => {
  beforeEach(() => {
    api.post.mockClear();
    api.put.mockClear();
  });

  it("lists each banner as an open card with its preview", async () => {
    renderPage();
    expect(screen.queryByText(/Preview only/)).not.toBeInTheDocument();
    expect(screen.queryByTestId("portal-preview")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Delete" })).not.toBeInTheDocument();
    expect(await screen.findByRole("tab", { name: "Published (1)" })).toHaveAttribute("aria-selected", "true");
    expect(screen.getByText("Image")).toBeInTheDocument();
    expect(screen.getByTestId("banner-body-11111111-1111-4111-8111-111111111111")).toBeVisible();
    expect(screen.queryByText("Portal upgrade this weekend.")).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("tab", { name: "Draft (1)" }));
    expect(screen.getAllByText("Portal upgrade this weekend.").length).toBeGreaterThan(0);
    fireEvent.click(screen.getByRole("tab", { name: "Unpublished (1)" }));
    expect(screen.getAllByText("June sale — ended").length).toBeGreaterThan(0);
  });

  it("previews a text banner while the engineer types, and fills the next place in the stack", async () => {
    renderPage();
    await screen.findByRole("tab", { name: "Published (1)" });
    fireEvent.click(screen.getByRole("button", { name: "New banner" }));
    expect(screen.queryByRole("textbox", { name: "HTML" })).not.toBeInTheDocument();
    expect(screen.queryByRole("textbox", { name: "Image URL" })).not.toBeInTheDocument();
    expect(screen.getByRole("spinbutton", { name: "Place in the stack" })).toHaveValue(2);
    expect(screen.getByRole("button", { name: "Banner Text" })).toHaveAttribute("aria-pressed", "true");
    expect(screen.getByRole("button", { name: "Banner type Info" })).toHaveAttribute("aria-pressed", "true");
    fireEvent.change(screen.getByRole("textbox", { name: "Message" }), { target: { value: "Hello engineers" } });
    const preview = screen.getByTestId("banner-preview");
    expect(preview).toHaveTextContent("Hello engineers");
    expect(preview.innerHTML).toContain('data-banner-type="info"');
    fireEvent.click(screen.getByRole("button", { name: "Banner type Warning" }));
    expect(preview.innerHTML).toContain('data-banner-type="warning"');
    expect(preview.innerHTML).not.toContain('data-banner-type="info"');
  });

  it("asks for pasted HTML when Custom is chosen, with no colour pickers or text editor", async () => {
    renderPage();
    await screen.findByRole("tab", { name: "Published (1)" });
    fireEvent.click(screen.getByRole("button", { name: "New banner" }));
    fireEvent.click(screen.getByRole("button", { name: "Banner type Custom" }));
    expect(screen.getByText("Paste your own HTML to make the banner.")).toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: /Banner HTML/ })).toBeInTheDocument();
    expect(screen.getByText(/Paste your own HTML here to make a custom banner/)).toBeInTheDocument();
    expect(screen.getByText(/3rem \(48px\) tall/)).toBeInTheDocument();
    expect(screen.queryByRole("textbox", { name: "Message" })).not.toBeInTheDocument();
    expect(screen.queryByRole("textbox", { name: "Text hex" })).not.toBeInTheDocument();
    expect(screen.queryByRole("textbox", { name: "Background hex" })).not.toBeInTheDocument();
    expect(screen.queryByLabelText("Text")).not.toBeInTheDocument();
    expect(screen.queryByLabelText("Background")).not.toBeInTheDocument();
  });

  it("previews and saves a custom banner from pasted HTML", async () => {
    renderPage();
    await screen.findByRole("tab", { name: "Published (1)" });
    fireEvent.click(screen.getByRole("button", { name: "New banner" }));
    fireEvent.click(screen.getByRole("button", { name: "Banner type Custom" }));
    const pasted = '<div style="background:#112233;color:#fff;line-height:3rem">Planned downtime <script>alert(1)</script></div>';
    fireEvent.change(screen.getByRole("textbox", { name: /Banner HTML/ }), { target: { value: pasted } });
    const preview = screen.getByTestId("banner-preview");
    expect(preview).toHaveTextContent("Planned downtime");
    expect(preview.innerHTML).toContain('data-banner-type="custom"');
    expect(preview.innerHTML).not.toContain("<script");
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(api.post).toHaveBeenCalledTimes(1));
    const [, body] = api.post.mock.calls[0] as [string, { html: string }];
    expect(body.html).toContain("data-banner-custom");
    expect(body.html).toContain("background:#112233");
    expect(body.html).not.toContain("<script");
  });

  it("marks a custom banner without HTML as required", async () => {
    renderPage();
    await screen.findByRole("tab", { name: "Published (1)" });
    fireEvent.click(screen.getByRole("button", { name: "New banner" }));
    fireEvent.click(screen.getByRole("button", { name: "Banner type Custom" }));
    fireEvent.change(screen.getByRole("textbox", { name: /Banner HTML/ }), { target: { value: "<script>alert(1)</script>" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(screen.getByText(/Required\. Paste the HTML for the banner\./)).toBeInTheDocument();
    expect(api.post).not.toHaveBeenCalled();
  });

  it("does not save a custom banner whose HTML shows nothing, but accepts a picture", async () => {
    renderPage();
    await screen.findByRole("tab", { name: "Published (1)" });
    fireEvent.click(screen.getByRole("button", { name: "New banner" }));
    fireEvent.click(screen.getByRole("button", { name: "Banner type Custom" }));
    const box = screen.getByRole("textbox", { name: /Banner HTML/ });
    fireEvent.change(box, { target: { value: '<div style="background:red"></div>' } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(screen.getByText(/Required\. Paste the HTML for the banner\./)).toBeInTheDocument();
    expect(api.post).not.toHaveBeenCalled();
    fireEvent.change(box, { target: { value: '<img src="https://cdn.example.com/banner.png" alt="">' } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(api.post).toHaveBeenCalledTimes(1));
  });

  it("marks a missing message as required when save is pressed", async () => {
    renderPage();
    await screen.findByRole("tab", { name: "Published (1)" });
    fireEvent.click(screen.getByRole("button", { name: "New banner" }));
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(screen.getByRole("heading", { name: "New banner" })).toBeInTheDocument();
    expect(screen.queryByRole("textbox", { name: "Title" })).not.toBeInTheDocument();
    expect(screen.getAllByText("Required").length).toBeGreaterThanOrEqual(1);
    fireEvent.change(screen.getByRole("textbox", { name: "Message" }), { target: { value: "Hello engineers" } });
    expect(screen.queryByText("Required")).not.toBeInTheDocument();
    expect(api.post).not.toHaveBeenCalled();
  });

  it("saves a new banner through the API", async () => {
    renderPage();
    await screen.findByRole("tab", { name: "Published (1)" });
    fireEvent.click(screen.getByRole("button", { name: "New banner" }));
    fireEvent.change(screen.getByRole("textbox", { name: "Message" }), { target: { value: "Weekend notice" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(api.post).toHaveBeenCalledTimes(1));
    const [path, body] = api.post.mock.calls[0] as [string, { status: string; html: string }];
    expect(path).toBe("/portal-banners");
    expect(body.status).toBe("draft");
    expect(body.html).toContain("Weekend notice");
    expect(body.html).not.toContain("data-title=");
    expect(body.html).not.toContain("data-id=");
    await waitFor(() => expect(screen.queryByRole("heading", { name: "New banner" })).not.toBeInTheDocument());
  });

  it("opens an image banner with the picture and the link, and no message", async () => {
    renderPage();
    fireEvent.click(await screen.findByRole("button", { name: "Edit" }));
    expect(screen.getByRole("heading", { name: "Edit banner" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Banner Image" })).toHaveAttribute("aria-pressed", "true");
    expect(screen.queryByRole("textbox", { name: "Message" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Banner type Info" })).not.toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: "Image URL" })).toHaveValue(
      "https://cdn.example.com/event-banner.png",
    );
    expect(screen.getByRole("textbox", { name: "Link URL" })).toHaveValue("https://example.com");
    expect(screen.getByRole("checkbox", { name: "Closeable" })).toBeInTheDocument();
  });
});

describe("CsmBannersPage approval", () => {
  const DRAFT_ID = "22222222-2222-4222-8222-222222222222";
  const original = api.banners;
  const withApproval = (approval: Record<string, unknown> | null): void => {
    api.banners = original.map((row) => (row.id === DRAFT_ID ? { ...row, approval } : row));
  };

  beforeEach(() => {
    api.post.mockClear();
    api.put.mockClear();
  });

  afterEach(() => {
    api.banners = original;
  });

  it("shows a draft with no request as not requested and lets the admin request approval", async () => {
    withApproval(null);
    renderPage();
    await screen.findByRole("tab", { name: "Published (1)" });
    fireEvent.click(screen.getByRole("tab", { name: "Draft (1)" }));
    expect(screen.getByText("Approval not requested")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Request approval" }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "Request approval" }));
    await waitFor(() =>
      expect(api.post).toHaveBeenCalledWith("/approval-requests", { entityType: "banner", entityId: DRAFT_ID }),
    );
    expect(await screen.findByText(/approvers have been notified/i)).toBeInTheDocument();
  });

  it("says no approver was emailed when the request was made without anyone to email", async () => {
    withApproval(null);
    api.post.mockResolvedValueOnce({ id: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", recipients: [] });
    renderPage();
    await screen.findByRole("tab", { name: "Published (1)" });
    fireEvent.click(screen.getByRole("tab", { name: "Draft (1)" }));
    fireEvent.click(screen.getByRole("button", { name: "Request approval" }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "Request approval" }));
    expect(await screen.findByText(/no approver was emailed/i)).toBeInTheDocument();
    expect(screen.queryByText(/approvers have been notified/i)).not.toBeInTheDocument();
  });

  it("does not offer approval for an unpublished banner that is on no portal", async () => {
    const UNPUBLISHED_ID = "33333333-3333-4333-8333-333333333333";
    api.banners = original.map((row) => (row.id === UNPUBLISHED_ID ? { ...row, approval: null } : row));
    renderPage();
    await screen.findByRole("tab", { name: "Published (1)" });
    fireEvent.click(screen.getByRole("tab", { name: "Unpublished (1)" }));
    expect(screen.queryByRole("button", { name: "Request approval" })).not.toBeInTheDocument();
    expect(screen.getByText(/choose a portal and save it as a draft/i)).toBeInTheDocument();
  });

  it("shows a pending request with a link to it and no second request button", async () => {
    withApproval({ id: "req-9", status: "pending", approvedBy: null, approvedOn: null, stale: false, decisionNote: null });
    renderPage();
    await screen.findByRole("tab", { name: "Published (1)" });
    // Waiting for a decision, so it is listed under Pending Approval, not Draft.
    expect(screen.getByRole("tab", { name: "Draft (0)" })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("tab", { name: "Pending Approval (1)" }));
    expect(screen.getByText("Pending")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "View approval" })).toHaveAttribute("href", "/approvals/req-9");
    expect(screen.queryByRole("button", { name: "Request approval" })).not.toBeInTheDocument();
  });

  it("returns to Pending Approval after a save that leaves a pending banner's content as it was", async () => {
    withApproval({ id: "req-9", status: "pending", approvedBy: null, approvedOn: null, stale: false, decisionNote: null });
    renderPage();
    await screen.findByRole("tab", { name: "Published (1)" });
    fireEvent.click(screen.getByRole("tab", { name: "Pending Approval (1)" }));
    fireEvent.click(screen.getByRole("button", { name: "Edit" }));
    fireEvent.change(screen.getByRole("spinbutton", { name: "Place in the stack" }), { target: { value: "5" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(api.put).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(screen.queryByRole("button", { name: "Save" })).not.toBeInTheDocument());
    expect(screen.getByRole("tab", { name: /^Pending Approval/ })).toHaveAttribute("aria-selected", "true");
  });

  it("keeps a banner whose changes were requested under Draft, with a Changes requested chip", async () => {
    withApproval({ id: "req-9", status: "rejected", approvedBy: null, approvedOn: null, stale: false, decisionNote: "Fix the dates" });
    renderPage();
    await screen.findByRole("tab", { name: "Published (1)" });
    expect(screen.getByRole("tab", { name: "Pending Approval (0)" })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("tab", { name: "Draft (1)" }));
    expect(screen.getByText("Changes requested")).toBeInTheDocument();
    expect(screen.queryByText("Rejected")).not.toBeInTheDocument();
  });

  it("offers Published in the edit form only once the banner is approved", async () => {
    withApproval(null);
    const first = renderPageWithCleanup();
    await screen.findByRole("tab", { name: "Published (1)" });
    fireEvent.click(screen.getByRole("tab", { name: "Draft (1)" }));
    fireEvent.click(screen.getByRole("button", { name: "Edit" }));
    fireEvent.mouseDown(await screen.findByRole("combobox", { name: "Status" }));
    expect(screen.getByRole("option", { name: /^Published/ })).toHaveAttribute("aria-disabled", "true");
    first();

    withApproval({
      id: "req-9",
      status: "approved",
      approvedBy: "boss@example.com",
      approvedOn: "2026-07-02T10:00:00Z",
      stale: false,
      decisionNote: null,
    });
    renderPage();
    await screen.findByRole("tab", { name: "Published (1)" });
    fireEvent.click(screen.getByRole("tab", { name: "Draft (1)" }));
    fireEvent.click(screen.getByRole("button", { name: "Edit" }));
    fireEvent.mouseDown(await screen.findByRole("combobox", { name: "Status" }));
    expect(screen.getByRole("option", { name: /^Published/ })).not.toHaveAttribute("aria-disabled", "true");
  });

  it("stops offering Published once the draft's content is changed after approval", async () => {
    withApproval({
      id: "req-9",
      status: "approved",
      approvedBy: "boss@example.com",
      approvedOn: "2026-07-02T10:00:00Z",
      stale: false,
      decisionNote: null,
    });
    renderPage();
    await screen.findByRole("tab", { name: "Published (1)" });
    fireEvent.click(screen.getByRole("tab", { name: "Draft (1)" }));
    fireEvent.click(screen.getByRole("button", { name: "Edit" }));
    fireEvent.click(await screen.findByLabelText("Show on the CSM portal"));
    fireEvent.mouseDown(await screen.findByRole("combobox", { name: "Status" }));
    expect(screen.getByRole("option", { name: /^Published/ })).toHaveAttribute("aria-disabled", "true");
  });
});
