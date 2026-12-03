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


import { fireEvent, render, screen } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";
import type { ReactElement } from "react";
import { MemoryRouter } from "react-router";
import {
  ProductDiscussionTimelineCard,
  discussionTimelineCount,
  type DiscussionContentQuery,
} from "@features/csm-cases/components/ProductDiscussionTimeline";
import type {
  ProductDiscussionComment,
  ProductDiscussionContent,
  ProductDiscussionDetail,
  ProductDiscussionStatusEvent,
} from "@features/csm-cases/types/productWorkItems";

vi.mock("@features/csm-cases/api/useResolvedInlineImageHtml", () => ({
  useResolvedInlineImageHtml: vi.fn((html: string) => ({ resolvedHtml: html, isLoading: false })),
}));
vi.mock("@features/csm-cases/api/useGitHubAssetHtml", async () => {
  const assets = await import("@features/csm-cases/utils/githubAssets");
  return {
    // Real rewrite with every image resolved to a data URL; no proxy fetch in these tests.
    useGitHubAssetHtml: (html: string) => ({
      html: assets.rewriteGitHubAssetHtml(
        html,
        new Map(assets.collectGitHubImageUrls(html).map((u) => [u, "data:image/png;base64,AAAA"])),
      ),
    }),
  };
});
vi.mock("@api/backend/client", () => ({
  useBackendApi: () => ({ post: vi.fn().mockResolvedValue({ users: [] }), get: vi.fn() }),
}));
vi.mock("@features/csm-users/api/useResolvedUserId", () => ({
  useResolvedUserId: (email: string | undefined) => (email === "jane@wso2.com" ? "u1" : undefined),
}));
vi.mock("@features/csm-users/api/useGetUserById", () => ({
  useGetUserById: (id: string | undefined) => ({
    data: id === "u1" ? { id: "u1", name: "Jane Doe", email: "jane@wso2.com" } : undefined,
  }),
}));
vi.mock("@context/current-user/CurrentUserContext", () => ({
  useCurrentUser: () => ({ user: undefined, isLoading: false, isError: false, error: null }),
}));

function renderWithProviders(ui: ReactElement): ReturnType<typeof render> {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter>{ui}</MemoryRouter>
    </QueryClientProvider>,
  );
}

const gh = (id: string, createdOn: string, body = "hello", extra: Partial<ProductDiscussionComment> = {}): ProductDiscussionComment => ({
  id,
  author: "octocat",
  authorLogin: "octocat",
  origin: "GITHUB",
  body,
  createdOn,
  ...extra,
});

const status = (id: string, occurredOn: string, extra: Partial<ProductDiscussionStatusEvent> = {}): ProductDiscussionStatusEvent => ({
  id,
  fromStatus: "OPEN",
  toStatus: "IN_PROGRESS",
  occurredOn,
  source: "WEBHOOK",
  ...extra,
});

const base: ProductDiscussionDetail = {
  id: "wi-1",
  number: "PD0000001",
  title: "t",
  github: { owner: "wso2", repository: "product-is", issueNumber: 1, state: "OPEN" },
  linkState: "ACTIVE",
};

/** The detail's own fields plus what the content query would bring. */
type TimelineInput = Partial<ProductDiscussionDetail> & {
  conversation?: ProductDiscussionComment[];
  description?: string | null;
  issueInfo?: ProductDiscussionContent["issueInfo"];
  conversationTruncated?: boolean;
  stale?: boolean;
  fetchedOn?: string;
};

function contentOf(input: TimelineInput): ProductDiscussionContent {
  const conversation = input.conversation ?? [];
  return {
    description: input.description ?? null,
    descriptionEditedOn: null,
    issueInfo: input.issueInfo ?? null,
    conversation: [],
    conversationTotal: conversation.length + (input.conversationTruncated ? 50 : 0),
    conversationTruncated: input.conversationTruncated ?? false,
    fetchedOn: input.fetchedOn ?? "2026-01-02T14:05:00Z",
    stale: input.stale ?? false,
  };
}

function splitInput(input: TimelineInput): {
  item: ProductDiscussionDetail;
  content: ProductDiscussionContent;
  comments: ProductDiscussionComment[];
} {
  const { conversation, description, issueInfo, conversationTruncated, stale, fetchedOn, ...detail } = input;
  void description;
  void issueInfo;
  void conversationTruncated;
  void stale;
  void fetchedOn;
  const content = contentOf(input);
  // The timeline receives the composed comments; their number stands in for the returned ones.
  content.conversation = (conversation ?? []).map((c, i) => ({
    githubCommentId: i + 1,
    body: c.body,
    createdOn: c.createdOn,
    lastEditedOn: c.lastEditedOn ?? null,
    origin: c.origin ?? "GITHUB",
    authorLogin: c.authorLogin ?? null,
    author: c.author,
    commandId: c.commandId ?? null,
  }));
  return { item: { ...base, ...detail }, content, comments: conversation ?? [] };
}

function renderTimeline(
  input: TimelineInput,
  props: {
    onRefresh?: () => void;
    commentFooter?: (c: ProductDiscussionComment) => React.ReactNode;
    content?: Partial<DiscussionContentQuery>;
  } = {},
) {
  const { item, content, comments } = splitInput(input);
  return renderWithProviders(
    <ProductDiscussionTimelineCard
      item={item}
      content={{
        data: content,
        isPending: false,
        isError: false,
        isFetching: false,
        refetch: vi.fn() as unknown as DiscussionContentQuery["refetch"],
        ...props.content,
      }}
      comments={comments}
      isFetching={false}
      onRefresh={props.onRefresh ?? (() => undefined)}
      commentFooter={props.commentFooter}
    />,
  );
}

function order(container: HTMLElement, ids: string[]): string[] {
  const sel = [...ids.map((i) => `[id="${i}"]`), '[data-testid="discussion-status-row"]'].join(",");
  return Array.from(container.querySelectorAll(sel)).map((el) => el.getAttribute("id") ?? "status");
}

describe("markdown safety", () => {
  it("never renders script, event handlers, raw img or javascript: links", () => {
    const body = [
      "<script>alert(1)</script>",
      '<img src=x onerror="alert(1)">',
      "[click](javascript:alert(1))",
      '<a href="https://e.com" onclick="x()">a</a>',
    ].join("\n\n");
    const { container } = renderTimeline({ conversation: [gh("c1", "2026-01-01T10:00:00Z", body)] });
    expect(container.querySelector("script")).toBeNull();
    expect(container.querySelector("[onerror]")).toBeNull();
    expect(container.querySelector("[onclick]")).toBeNull();
    expect(container.querySelector("img")).toBeNull();
    // No anchor exists for the javascript: link: its label is plain text.
    expect(screen.queryByRole("link", { name: "click" })).toBeNull();
    expect(container.querySelector('a[href^="javascript:" i]')).toBeNull();
    expect(container).toHaveTextContent("click");
    // Raw HTML is now parsed (GitHub-flavoured) and sanitized, so the script is
    // dropped rather than shown as escaped text.
    expect(container).not.toHaveTextContent("alert(1)</script>");
  });

  it("renders no img with a javascript: src for a Markdown image", () => {
    const { container } = renderTimeline({
      conversation: [gh("c1", "2026-01-01T10:00:00Z", "![x](javascript:alert(1))")],
    });
    for (const img of Array.from(container.querySelectorAll("img"))) {
      expect((img.getAttribute("src") ?? "").toLowerCase().startsWith("javascript:")).toBe(false);
    }
    expect(container.querySelector('img[src^="javascript:" i]')).toBeNull();
  });

  it("renders no anchor with a javascript: href for an autolink", () => {
    const { container } = renderTimeline({
      conversation: [gh("c1", "2026-01-01T10:00:00Z", "<javascript:alert(1)>")],
    });
    expect(container.querySelector('a[href^="javascript:" i]')).toBeNull();
  });

  it("renders no anchor with a data: href", () => {
    const { container } = renderTimeline({
      conversation: [gh("c1", "2026-01-01T10:00:00Z", "[x](data:text/html,<script>alert(1)</script>)")],
    });
    expect(container.querySelector('a[href^="data:" i]')).toBeNull();
    expect(container.querySelector("script")).toBeNull();
  });

  it("renders Markdown structure and safe external links", () => {
    const body = "## Heading\n\n- item\n\n`code`\n\n```\nfenced\n```\n\n[GitHub](https://github.com)";
    const { container } = renderTimeline({ conversation: [gh("c1", "2026-01-01T10:00:00Z", body)] });
    expect(container.querySelector("h2")).toHaveTextContent("Heading");
    expect(container.querySelector("li")).toHaveTextContent("item");
    expect(container.querySelector("code")).not.toBeNull();
    expect(container.querySelector("pre")).toHaveTextContent("fenced");
    const a = container.querySelector('a[href="https://github.com"]');
    expect(a).not.toBeNull();
    expect(a).toHaveAttribute("rel", "noopener noreferrer");
    expect(a).toHaveAttribute("target", "_blank");
  });
});

describe("description as a timeline entry", () => {
  const withDesc = {
    description: "# Title\n\nBody\n\nProduct : undefined",
    createdOn: "2026-01-01T09:00:00Z",
    issueInfo: { openedBy: "octocat" } as ProductDiscussionContent["issueInfo"],
    conversation: [gh("c1", "2026-01-01T10:00:00Z")],
  };
  const DESC = "description-wi-1";

  it("renders the description as Markdown with a chip", () => {
    const { container } = renderTimeline(withDesc);
    expect(container.querySelector("h1")).toHaveTextContent("Title");
    expect(screen.getByText("Discussion description")).toBeInTheDocument();
  });

  it("moves to the other end when the sort is reversed", () => {
    const { container } = renderTimeline(withDesc);
    expect(order(container, [DESC, "c1"])).toEqual(["c1", DESC]);
    fireEvent.click(screen.getByRole("button", { name: /Sort: newest first/ }));
    expect(order(container, [DESC, "c1"])).toEqual([DESC, "c1"]);
  });

  it("is counted in the entries", () => {
    renderTimeline(withDesc);
    expect(screen.getByText("2 entries")).toBeInTheDocument();
    const a = splitInput(withDesc);
    expect(discussionTimelineCount(a.item, a.content, a.comments)).toBe(2);
    const b = splitInput({ description: " " });
    expect(discussionTimelineCount(b.item, b.content, b.comments)).toBe(0);
  });

  it("shows no description entry and the empty state without text", () => {
    renderTimeline({ description: " " });
    expect(screen.queryByText("Discussion description")).toBeNull();
    expect(screen.getByText("No comments yet.")).toBeInTheDocument();
  });

  it("shows a blank footer value as an em dash", () => {
    const { container } = renderTimeline(withDesc);
    expect(container).toHaveTextContent("Product : —");
    expect(container).not.toHaveTextContent("Product : undefined");
  });
});

describe("ProductDiscussionTimelineCard", () => {
  const item = {
    conversation: [gh("c1", "2026-01-01T10:00:00Z"), gh("c2", "2026-01-01T12:00:00Z")],
    statusHistory: [status("s1", "2026-01-01T11:00:00Z")],
  };

  it("sorts newest first by default, toggles, and interleaves status rows", () => {
    const { container } = renderTimeline(item);
    expect(order(container, ["c1", "c2"])).toEqual(["c2", "status", "c1"]);
    const chip = screen.getByRole("button", { name: /Sort: newest first/ });
    expect(screen.getByText("Newest first")).toBeInTheDocument();
    fireEvent.click(chip);
    expect(screen.getByText("Oldest first")).toBeInTheDocument();
    expect(order(container, ["c1", "c2"])).toEqual(["c1", "status", "c2"]);
  });

  it("has no filter control and shows the entry count", () => {
    renderTimeline(item);
    expect(screen.queryAllByRole("button", { name: /filter/i })).toHaveLength(0);
    expect(screen.queryByLabelText(/filter/i)).toBeNull();
    expect(screen.getByText("3 entries")).toBeInTheDocument();
    const a = splitInput(item);
    expect(discussionTimelineCount(a.item, a.content, a.comments)).toBe(3);
  });

  it("describes a status change", () => {
    renderTimeline({ statusHistory: [status("s1", "2026-01-01T11:00:00Z", { actor: "bot" })] });
    const row = screen.getByTestId("discussion-status-row");
    expect(row).toHaveTextContent("Status: Open → In progress");
    expect(row).toHaveTextContent("GitHub webhook");
    expect(row).toHaveTextContent("bot");
  });

  it("calls onRefresh", () => {
    const onRefresh = vi.fn();
    renderTimeline(item, { onRefresh });
    fireEvent.click(screen.getByRole("button", { name: "Refresh activity timeline" }));
    expect(onRefresh).toHaveBeenCalledTimes(1);
  });

  it("marks only edited comments", () => {
    renderTimeline({
      conversation: [
        gh("c1", "2026-01-01T10:00:00Z", "a", { lastEditedOn: "2026-01-02T00:00:00Z" }),
        gh("c2", "2026-01-01T11:00:00Z", "b"),
      ],
    });
    expect(screen.getAllByText("(edited)")).toHaveLength(1);
  });

  it("shows the GitHub login with a GitHub chip, and a resolved name for a portal author", () => {
    renderTimeline({
      conversation: [
        gh("c1", "2026-01-01T10:00:00Z"),
        { id: "c2", author: "jane@wso2.com", origin: "PORTAL", body: "from portal", createdOn: "2026-01-01T11:00:00Z" },
      ],
    });
    expect(screen.getByText("octocat")).toBeInTheDocument();
    expect(screen.getAllByText("GitHub")).toHaveLength(1);
    expect(screen.getByText("Jane Doe")).toBeInTheDocument();
  });

  it("renders the comment footer under its comment", () => {
    renderTimeline(item, { commentFooter: (c) => <span>footer-{c.id}</span> });
    expect(screen.getByText("footer-c1")).toBeInTheDocument();
    expect(document.getElementById("c1")).toContainElement(screen.getByText("footer-c1"));
  });

  it("shows the empty state", () => {
    renderTimeline({});
    expect(screen.getByText("No comments yet.")).toBeInTheDocument();
    expect(screen.getByText("0 entries")).toBeInTheDocument();
  });

  it("shows the truncated notice with a link to the issue", () => {
    renderTimeline({
      conversation: [gh("c1", "2026-01-01T10:00:00Z")],
      conversationTruncated: true,
      github: { ...base.github, htmlUrl: "https://github.com/wso2/product-is/issues/1" },
    });
    expect(screen.getByText(/Showing the latest 1 of 51 comments\./)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "View all on GitHub." })).toHaveAttribute(
      "href",
      "https://github.com/wso2/product-is/issues/1",
    );
  });

  it("shows the stale notice with the time the content was fetched", () => {
    renderTimeline({ stale: true, fetchedOn: "2026-01-02T14:05:00Z" });
    expect(screen.getByText(/Showing content from \d{2}:\d{2} — GitHub could not be reached\./)).toBeInTheDocument();
  });

  it("shows no content notice for a fresh, complete copy", () => {
    renderTimeline({});
    expect(screen.queryByText(/GitHub could not be reached/)).toBeNull();
    expect(screen.queryByText(/Showing the latest/)).toBeNull();
    expect(screen.queryByText("GitHub content could not be loaded.")).toBeNull();
  });

  it("shows a placeholder, not the empty state, while the content loads", () => {
    renderTimeline({ statusHistory: [status("s1", "2026-01-01T11:00:00Z")] }, {
      content: { data: undefined, isPending: true },
    });
    expect(screen.getByTestId("discussion-content-loading")).toBeInTheDocument();
    expect(screen.queryByText("No comments yet.")).toBeNull();
    // the status history is still there
    expect(screen.getByTestId("discussion-status-row")).toBeInTheDocument();
  });

  it("shows the error notice with Retry and Open on GitHub, and keeps the status rows", () => {
    const refetch = vi.fn();
    renderTimeline(
      {
        statusHistory: [status("s1", "2026-01-01T11:00:00Z")],
        github: { ...base.github, htmlUrl: "https://github.com/wso2/product-is/issues/1" },
      },
      { content: { data: undefined, isPending: false, isError: true, refetch: refetch as never } },
    );
    expect(screen.getByText("GitHub content could not be loaded.")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Open on GitHub" })).toHaveAttribute(
      "href",
      "https://github.com/wso2/product-is/issues/1",
    );
    expect(screen.queryByText("No comments yet.")).toBeNull();
    expect(screen.getByTestId("discussion-status-row")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(refetch).toHaveBeenCalledTimes(1);
  });
});

describe("image preview", () => {
  it("opens the fullscreen modal when a resolved image is clicked", () => {
    const body = '<img alt="shot" src="https://github.com/user-attachments/assets/0f15cbcc-c36b-4310-af2f-404599013196">';
    const { container } = renderTimeline({ conversation: [gh("c1", "2026-01-01T10:00:00Z", body)] });
    expect(screen.queryByRole("dialog")).toBeNull();
    fireEvent.click(container.querySelector("img") as HTMLElement);
    expect(screen.getByRole("dialog")).toBeInTheDocument();
  });
});
