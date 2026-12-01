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

export type ProductDiscussionLinkQuery =
  | { kind: "empty" }
  | { kind: "url"; owner: string; repository: string; issueNumber: number }
  | { kind: "ref"; owner?: string; repository: string; issueNumber: number }
  | { kind: "text"; query: string };

const URL_RE =
  /^(?:https?:\/\/)?(?:www\.)?github\.com\/([^/\s#?]+)\/([^/\s#?]+)\/issues\/(\d+)\/?(?:[#?].*)?$/i;
const REF_RE = /^(?:([A-Za-z0-9_.-]+)\/)?([A-Za-z0-9_.-]+)#(\d+)$/;

/**
 * Reads what the engineer typed in the link dialog's search box: a GitHub issue
 * URL, a `repo#123` / `owner/repo#123` reference, or plain text (a PD number,
 * title words or a bare issue number). A pull request URL is plain text.
 */
export function parseProductDiscussionLinkQuery(input: string): ProductDiscussionLinkQuery {
  const text = input.trim();
  if (!text) return { kind: "empty" };
  const url = URL_RE.exec(text);
  if (url) {
    return { kind: "url", owner: url[1], repository: url[2], issueNumber: Number(url[3]) };
  }
  const ref = REF_RE.exec(text);
  if (ref) {
    return {
      kind: "ref",
      ...(ref[1] ? { owner: ref[1] } : {}),
      repository: ref[2],
      issueNumber: Number(ref[3]),
    };
  }
  return { kind: "text", query: text };
}
