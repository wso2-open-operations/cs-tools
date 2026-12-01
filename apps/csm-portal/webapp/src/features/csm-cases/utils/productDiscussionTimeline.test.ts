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


import { describe, expect, it } from "vitest";
import type {
  ProductDiscussionComment,
  ProductDiscussionContent,
  ProductDiscussionContentComment,
  ProductDiscussionDetail,
  ProductDiscussionPendingComment,
  ProductDiscussionStatusEvent,
} from "@features/csm-cases/types/productWorkItems";
import {
  buildDiscussionTimeline,
  composeDiscussionComments,
  contentCommentToTimeline,
  descriptionToCaseComment,
  discussionCommentToCaseComment,
  displayIssueInfoFooter,
} from "@features/csm-cases/utils/productDiscussionTimeline";

const comment = (id: string, createdOn: string, extra: Partial<ProductDiscussionComment> = {}): ProductDiscussionComment => ({
  id,
  author: "octocat",
  body: "hi",
  createdOn,
  ...extra,
});
const status = (id: string, occurredOn: string): ProductDiscussionStatusEvent => ({
  id,
  toStatus: "IN_PROGRESS",
  occurredOn,
  source: "WEBHOOK",
});

const ids = (list: ReturnType<typeof buildDiscussionTimeline>): string[] =>
  list.map((e) => (e.kind === "comment" ? e.comment.id : e.kind === "status" ? e.event.id : "description"));

describe("buildDiscussionTimeline", () => {
  const comments = [comment("c1", "2026-01-01T10:00:00Z"), comment("c2", "2026-01-01T12:00:00Z")];
  const events = [status("s1", "2026-01-01T11:00:00Z"), status("s2", "2026-01-01T13:00:00Z")];

  it("interleaves by time, oldest first", () => {
    expect(ids(buildDiscussionTimeline(comments, events, "oldest"))).toEqual(["c1", "s1", "c2", "s2"]);
  });

  it("interleaves by time, newest first", () => {
    expect(ids(buildDiscussionTimeline(comments, events, "newest"))).toEqual(["s2", "c2", "s1", "c1"]);
  });

  it("breaks ties deterministically and newest is the exact reverse of oldest", () => {
    const t = "2026-01-01T10:00:00Z";
    const cs = [comment("b", t), comment("a", t)];
    const ss = [status("z", t)];
    const oldest = ids(buildDiscussionTimeline(cs, ss, "oldest"));
    expect(oldest).toEqual(["z", "a", "b"]);
    expect(ids(buildDiscussionTimeline([...cs].reverse(), ss, "oldest"))).toEqual(oldest);
    expect(ids(buildDiscussionTimeline(cs, ss, "newest"))).toEqual([...oldest].reverse());
  });

  it("treats an unparsable time as 0 and handles absent lists", () => {
    expect(ids(buildDiscussionTimeline([comment("c1", "nope"), comment("c2", "2026-01-01T00:00:00Z")], undefined, "oldest"))).toEqual(["c1", "c2"]);
    expect(buildDiscussionTimeline(undefined, undefined, "newest")).toEqual([]);
  });
});

describe("buildDiscussionTimeline with a description", () => {
  const comments = [comment("c1", "2026-01-01T10:00:00Z"), comment("c2", "2026-01-01T12:00:00Z")];
  const events = [status("s1", "2026-01-01T11:00:00Z")];

  it("sorts the description by time in both orders", () => {
    const opts = { descriptionAt: "2026-01-01T10:30:00Z" };
    expect(ids(buildDiscussionTimeline(comments, events, "oldest", opts))).toEqual(["c1", "description", "s1", "c2"]);
    expect(ids(buildDiscussionTimeline(comments, events, "newest", opts))).toEqual(["c2", "s1", "description", "c1"]);
  });

  it("puts the description first on a tie in oldest order and last in newest order", () => {
    const t = "2026-01-01T10:00:00Z";
    const cs = [comment("c", t)];
    const ss = [status("s", t)];
    expect(ids(buildDiscussionTimeline(cs, ss, "oldest", { descriptionAt: t }))).toEqual(["description", "s", "c"]);
    expect(ids(buildDiscussionTimeline(cs, ss, "newest", { descriptionAt: t }))).toEqual(["c", "s", "description"]);
  });

  it("adds no description entry for a 3-arg call or an absent option", () => {
    expect(ids(buildDiscussionTimeline(comments, events, "oldest"))).toEqual(["c1", "s1", "c2"]);
    expect(ids(buildDiscussionTimeline(comments, events, "oldest", {}))).toEqual(["c1", "s1", "c2"]);
  });
});

describe("displayIssueInfoFooter", () => {
  const labels = ["Product", "Update level", "WSO2 case id", "Case number", "Public Git Issue", "ABT Team", "Opened by"];

  it("turns all seven undefined footer values into an em dash", () => {
    const md = labels.map((l) => `${l} : undefined`).join("\n");
    expect(displayIssueInfoFooter(md)).toBe(labels.map((l) => `${l} : —`).join("\n"));
  });

  it("leaves everything else alone", () => {
    const md = "Product : undefined-ish\nNote: undefined\nsee Product : undefined here\nFoo : undefined\nProduct : IS 7.0";
    expect(displayIssueInfoFooter(md)).toBe(md);
  });

  it("handles CRLF line endings", () => {
    expect(displayIssueInfoFooter("Product : undefined\r\nOpened by : undefined\r\n")).toBe(
      "Product : —\r\nOpened by : —\r\n",
    );
  });
});

describe("discussionCommentToCaseComment", () => {
  it("maps a GitHub comment", () => {
    const out = discussionCommentToCaseComment(
      comment("c1", "2026-01-01T10:00:00Z", { lastEditedOn: "2026-01-02T00:00:00Z" }),
      { workItemId: "wi-1", authorName: "octocat" },
    );
    expect(out).toMatchObject({
      id: "c1",
      caseId: "wi-1",
      authorName: "octocat",
      authorRole: "wso2_engineer",
      bodyHtml: "hi",
      bodyFormat: "markdown",
      isEdited: true,
      lastEditedOn: "2026-01-02T00:00:00Z",
    });
    expect(out.authorEmail).toBeUndefined();
  });

  it("keeps an email author and marks unedited", () => {
    const out = discussionCommentToCaseComment(comment("c1", "x", { author: "a@b.com", lastEditedOn: null }), {
      workItemId: "wi-1",
      authorName: "A B",
    });
    expect(out.authorEmail).toBe("a@b.com");
    expect(out.isEdited).toBe(false);
    expect(out.lastEditedOn).toBeUndefined();
  });
});

describe("descriptionToCaseComment", () => {
  const item: ProductDiscussionDetail = {
    id: "wi-1",
    number: "PD1",
    title: "t",
    github: { owner: "o", repository: "r", issueNumber: 1, state: "OPEN" },
    linkState: "ACTIVE",
    createdOn: "2026-01-01T00:00:00Z",
  };

  it("is null without text", () => {
    expect(descriptionToCaseComment(item, "  ", "x")).toBeNull();
    expect(descriptionToCaseComment(item, null, "x")).toBeNull();
  });

  it("applies the footer display rule", () => {
    expect(descriptionToCaseComment(item, "x\nProduct : undefined", "o")?.bodyHtml).toBe(
      "x\nProduct : —",
    );
  });

  it("builds a synthetic markdown entry", () => {
    expect(descriptionToCaseComment(item, "## Hi", "octocat")).toMatchObject({
      id: "description-wi-1",
      synthetic: true,
      bodyFormat: "markdown",
      authorRole: "wso2_engineer",
      createdAt: "2026-01-01T00:00:00Z",
      bodyHtml: "## Hi",
      authorName: "octocat",
    });
  });
});

describe("composing the comments from the content and the detail", () => {
  const delivered = (id: number, createdOn: string, extra: Partial<ProductDiscussionContentComment> = {}): ProductDiscussionContentComment => ({
    githubCommentId: id,
    body: `body ${id}`,
    createdOn,
    lastEditedOn: null,
    origin: "GITHUB",
    authorLogin: "octocat",
    author: null,
    commandId: null,
    ...extra,
  });
  const contentOf = (conversation: ProductDiscussionContentComment[]): ProductDiscussionContent => ({
    description: null,
    descriptionEditedOn: null,
    issueInfo: null,
    conversation,
    conversationTotal: conversation.length,
    conversationTruncated: false,
    fetchedOn: "2026-01-01T00:00:00Z",
    stale: false,
  });
  const pending = (commandId: string, status: "PENDING" | "FAILED", createdOn = "2026-01-01T09:00:00Z"): ProductDiscussionPendingComment => ({
    commandId,
    body: `mine ${commandId}`,
    author: "jane@wso2.com",
    createdOn,
    status,
  });

  it("maps a GitHub and a portal comment from the content", () => {
    expect(contentCommentToTimeline(delivered(7, "2026-01-01T10:00:00Z"))).toMatchObject({
      id: "7", author: "octocat", origin: "GITHUB", delivery: null, authorLogin: "octocat",
    });
    expect(
      contentCommentToTimeline(delivered(8, "2026-01-01T10:00:00Z", { origin: "PORTAL", author: "jane@wso2.com", authorLogin: null, commandId: "cmd-1" })),
    ).toMatchObject({ id: "8", author: "jane@wso2.com", origin: "PORTAL", delivery: "DELIVERED", commandId: "cmd-1" });
  });

  it("lists pending and failed comments after the delivered ones, whatever their time", () => {
    const out = composeDiscussionComments(
      contentOf([delivered(1, "2026-01-01T10:00:00Z"), delivered(2, "2026-01-01T12:00:00Z")]),
      [pending("p1", "PENDING", "2026-01-01T08:00:00Z"), pending("p2", "FAILED")],
    );
    expect(out.map((c) => c.id)).toEqual(["1", "2", "p1", "p2"]);
    expect(out.slice(2).map((c) => c.delivery)).toEqual(["PENDING", "FAILED"]);
    // the timeline places them after the newest delivered comment too
    expect(ids(buildDiscussionTimeline(out, undefined, "oldest"))).toEqual(["1", "2", "p1", "p2"]);
  });

  it("drops a pending entry once the content has a comment with its command id", () => {
    const out = composeDiscussionComments(
      contentOf([delivered(5, "2026-01-01T10:00:00Z", { origin: "PORTAL", author: "jane@wso2.com", commandId: "p1" })]),
      [pending("p1", "PENDING")],
      [pending("p1", "PENDING")],
    );
    expect(out.map((c) => c.id)).toEqual(["5"]);
  });

  it("works without content", () => {
    expect(composeDiscussionComments(undefined, [pending("p1", "PENDING")]).map((c) => c.id)).toEqual(["p1"]);
    expect(composeDiscussionComments(undefined, undefined)).toEqual([]);
  });
});
