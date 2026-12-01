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

/**
 * Test-only helpers for the product discussion endpoints. The detail
 * (`GET /product-work-items/{id}`) and the GitHub content
 * (`GET /product-work-items/{id}/content`) are separate responses; a test can still describe
 * one discussion as a single object that carries `description`, `issueInfo`, `conversation`
 * and `conversationTruncated`, and let `routeProductGet` hand each endpoint its part.
 * A body that already has the new shape (a `fetchedOn` for the content) passes unchanged.
 */

type Body = Record<string, unknown>;
type Legacy = { delivery?: string | null; commandId?: string | null; [k: string]: unknown };

const PENDING_STATUSES = new Set(["PENDING", "FAILED", "CANCELLED"]);

/** The detail response: the combined object without the GitHub fields, its queued comments as `pendingComments`. */
export function toDetailBody(body: Body): Body {
  const { description, issueInfo, conversation, conversationTruncated, ...rest } = body;
  void description;
  void issueInfo;
  void conversationTruncated;
  if (rest.pendingComments !== undefined) return rest;
  const pendingComments = ((conversation as Legacy[] | undefined) ?? [])
    .filter((c) => PENDING_STATUSES.has(String(c.delivery)))
    .map((c) => ({
      commandId: c.commandId ?? String(c.id),
      body: c.body,
      author: c.author,
      createdOn: c.createdOn,
      status: c.delivery,
    }));
  return { ...rest, pendingComments };
}

/** The content response: description, issue facts and the comments GitHub has. */
export function toContentBody(body: Body): Body {
  if (typeof body.fetchedOn === "string") return body;
  const legacy = ((body.conversation as Legacy[] | undefined) ?? []).filter(
    (c) => !PENDING_STATUSES.has(String(c.delivery)),
  );
  const conversation = legacy.map((c, i) => ({
    githubCommentId: typeof c.githubCommentId === "number" ? c.githubCommentId : i + 1,
    body: c.body,
    createdOn: c.createdOn,
    lastEditedOn: c.lastEditedOn ?? null,
    origin: c.origin ?? "GITHUB",
    authorLogin: c.authorLogin ?? null,
    author: c.origin === "PORTAL" ? c.author : null,
    commandId: c.commandId ?? null,
  }));
  return {
    description: body.description ?? null,
    descriptionEditedOn: null,
    issueInfo: body.issueInfo ?? null,
    conversation,
    conversationTotal: conversation.length,
    conversationTruncated: body.conversationTruncated ?? false,
    fetchedOn: "2026-01-02T14:05:00Z",
    stale: false,
  };
}

/** What the API client's `get` returns for `url` when the server answered with `body`. */
export function routeProductGet(url: string, body: unknown): unknown {
  if (body === null || typeof body !== "object" || Array.isArray(body)) return body;
  if (url.endsWith("/content")) return toContentBody(body as Body);
  return toDetailBody(body as Body);
}
