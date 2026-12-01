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


import { renderHook } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { useDiscussionComments } from "@features/csm-cases/components/useDiscussionComments";
import type {
  ProductDiscussionContent,
  ProductDiscussionDetail,
  ProductDiscussionPendingComment,
} from "@features/csm-cases/types/productWorkItems";

function pending(over: Partial<ProductDiscussionPendingComment> = {}): ProductDiscussionPendingComment {
  return {
    commandId: "cmd-1",
    body: "my words",
    author: "me@wso2.com",
    createdOn: "2026-01-02T10:00:00Z",
    status: "PENDING",
    ...over,
  };
}

function detail(over: Record<string, unknown> = {}): ProductDiscussionDetail {
  return { id: "wi-1", pendingComments: [], commands: [], ...over } as unknown as ProductDiscussionDetail;
}

function content(commandIds: string[] = []): ProductDiscussionContent {
  const conversation = [
    { githubCommentId: 1, body: "from github", createdOn: "2026-01-01T10:00:00Z", origin: "GITHUB", authorLogin: "octocat", commandId: null },
    ...commandIds.map((commandId, i) => ({
      githubCommentId: 10 + i,
      body: `on github ${commandId}`,
      createdOn: "2026-01-02T10:00:05Z",
      origin: "PORTAL",
      author: "me@wso2.com",
      commandId,
    })),
  ];
  return { conversation, conversationTotal: conversation.length } as unknown as ProductDiscussionContent;
}

const delivered = (id: string) => ({ id, kind: "ADD_COMMENT", status: "DELIVERED" });

type Props = { item: ProductDiscussionDetail | undefined; content: ProductDiscussionContent | undefined };
const run = (initial: Props) =>
  renderHook((p: Props) => useDiscussionComments(p.item, p.content), { initialProps: initial });
const bodies = (list: { body: string }[]) => list.map((c) => c.body);

describe("useDiscussionComments", () => {
  it("lists pending comments after the content's comments", () => {
    const { result } = run({ item: detail({ pendingComments: [pending()] }), content: content() });
    expect(bodies(result.current)).toEqual(["from github", "my words"]);
    expect(result.current[1].delivery).toBe("PENDING");
    expect(result.current[1].awaitingGithub).toBe(true);
  });

  it("does not duplicate a pending comment the content already carries", () => {
    const { result, rerender } = run({ item: detail({ pendingComments: [pending()] }), content: content() });
    rerender({ item: detail({ pendingComments: [pending()] }), content: content(["cmd-1"]) });
    expect(bodies(result.current)).toEqual(["from github", "on github cmd-1"]);
    rerender({ item: detail({ commands: [delivered("cmd-1")] }), content: content(["cmd-1"]) });
    expect(bodies(result.current)).toEqual(["from github", "on github cmd-1"]);
  });

  it("keeps a delivered comment until the content refetches, then drops the retained entry", () => {
    const { result, rerender } = run({ item: detail({ pendingComments: [pending()] }), content: content() });
    rerender({ item: detail({ pendingComments: [], commands: [delivered("cmd-1")] }), content: content() });
    expect(bodies(result.current)).toEqual(["from github", "my words"]);
    // a later render with the same inputs still shows it
    rerender({ item: detail({ pendingComments: [], commands: [delivered("cmd-1")] }), content: content() });
    expect(bodies(result.current)).toEqual(["from github", "my words"]);
    rerender({ item: detail({ pendingComments: [], commands: [delivered("cmd-1")] }), content: content(["cmd-1"]) });
    expect(bodies(result.current)).toEqual(["from github", "on github cmd-1"]);
    // gone for good even if the content were to lose it
    rerender({ item: detail({ pendingComments: [], commands: [delivered("cmd-1")] }), content: content() });
    expect(bodies(result.current)).toEqual(["from github"]);
  });

  it("clears retained entries when the discussion changes", () => {
    const { result, rerender } = run({ item: detail({ pendingComments: [pending()] }), content: content() });
    rerender({ item: detail({ pendingComments: [], commands: [delivered("cmd-1")] }), content: content() });
    expect(bodies(result.current)).toEqual(["from github", "my words"]);
    rerender({ item: detail({ id: "wi-2", pendingComments: [], commands: [delivered("cmd-1")] }), content: content() });
    expect(bodies(result.current)).toEqual(["from github"]);
  });

  it("never retains a FAILED or CANCELLED entry once the detail stops listing it", () => {
    const { result, rerender } = run({
      item: detail({
        pendingComments: [pending({ commandId: "cmd-f", body: "failed one", status: "FAILED" }), pending({ commandId: "cmd-c", body: "cancelled one", status: "CANCELLED" })],
      }),
      content: content(),
    });
    expect(bodies(result.current)).toEqual(["from github", "failed one", "cancelled one"]);
    expect(result.current.map((c) => c.delivery)).toEqual([null, "FAILED", "CANCELLED"]);
    // not listed any more and no delivered command: gone
    rerender({ item: detail({ pendingComments: [], commands: [{ id: "cmd-f", status: "FAILED" }, { id: "cmd-c", status: "CANCELLED" }] }), content: content() });
    expect(bodies(result.current)).toEqual(["from github"]);
  });

  it("orders pending and retained comments after the delivered ones", () => {
    const { result, rerender } = run({
      item: detail({ pendingComments: [pending({ commandId: "cmd-1", body: "first" })] }),
      content: content(),
    });
    rerender({
      item: detail({
        pendingComments: [pending({ commandId: "cmd-2", body: "second", createdOn: "2026-01-01T00:00:00Z" })],
        commands: [delivered("cmd-1")],
      }),
      content: content(["cmd-9"]),
    });
    expect(bodies(result.current)).toEqual(["from github", "on github cmd-9", "second", "first"]);
  });

  describe("a retained entry whose comment was deleted on GitHub", () => {
    const stamped = (commandIds: string[], requestedAt: number): ProductDiscussionContent =>
      ({ ...content(commandIds), clientRequestedAt: requestedAt }) as ProductDiscussionContent;
    const deliveredItem = (receivedAt: number | undefined) =>
      detail({ pendingComments: [], commands: [delivered("cmd-1")], clientReceivedAt: receivedAt });

    it("is dropped once a read that started after the delivery was seen still lacks it", () => {
      const { result, rerender } = run({ item: detail({ pendingComments: [pending()], clientReceivedAt: 900 }), content: stamped([], 800) });
      rerender({ item: deliveredItem(1000), content: stamped([], 800) });
      expect(bodies(result.current)).toEqual(["from github", "my words"]);
      // a read that started before the delivery was seen does not count
      rerender({ item: deliveredItem(1000), content: stamped([], 999) });
      expect(bodies(result.current)).toEqual(["from github", "my words"]);
      // a read that started after it does
      rerender({ item: deliveredItem(1000), content: stamped([], 1001) });
      expect(bodies(result.current)).toEqual(["from github"]);
      // and it stays gone on later renders
      rerender({ item: deliveredItem(1000), content: stamped([], 1001) });
      expect(bodies(result.current)).toEqual(["from github"]);
    });

    it("is dropped even when the detail was fetched again later (the delivery time is the first sighting)", () => {
      const { result, rerender } = run({ item: detail({ pendingComments: [pending()], clientReceivedAt: 900 }), content: stamped([], 800) });
      rerender({ item: deliveredItem(1000), content: stamped([], 800) });
      rerender({ item: deliveredItem(5000), content: stamped([], 1500) });
      expect(bodies(result.current)).toEqual(["from github"]);
    });

    it("stays when the read that started after the delivery carries the comment (it is shown from the content)", () => {
      const { result, rerender } = run({ item: detail({ pendingComments: [pending()], clientReceivedAt: 900 }), content: stamped([], 800) });
      rerender({ item: deliveredItem(1000), content: stamped([], 800) });
      rerender({ item: deliveredItem(1000), content: stamped(["cmd-1"], 1001) });
      expect(bodies(result.current)).toEqual(["from github", "on github cmd-1"]);
    });

    it("is kept while the timing is unknown (no stamps)", () => {
      const { result, rerender } = run({ item: detail({ pendingComments: [pending()] }), content: content() });
      rerender({ item: deliveredItem(undefined), content: content() });
      rerender({ item: deliveredItem(undefined), content: content() });
      expect(bodies(result.current)).toEqual(["from github", "my words"]);
    });
  });
});
