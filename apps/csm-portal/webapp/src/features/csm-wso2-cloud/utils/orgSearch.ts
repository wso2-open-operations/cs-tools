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
 * What an organisation search box holds. WSO2 Cloud's Directory API finds an
 * organisation only by its id or its exact handle, so anything else (part of a
 * handle, a name, an email) cannot be searched and is said so before any call.
 */
export type OrgSearchQuery =
  | { kind: "empty" }
  | { kind: "id"; id: string }
  | { kind: "handle"; handle: string }
  | { kind: "invalid"; reason: string };

const UUID_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;
/** The Directory API's handle rule, once lower-cased (the backend checks the same). */
const HANDLE_RE = /^[a-z0-9][a-z0-9-]{1,62}$/;

export const ORG_SEARCH_HINT =
  "Enter an organization's exact handle or its ID. WSO2 Cloud does not offer search by part of a handle, name or email.";

export function parseOrgSearch(raw: string): OrgSearchQuery {
  const q = raw.trim().toLowerCase();
  if (!q) return { kind: "empty" };
  if (UUID_RE.test(q)) return { kind: "id", id: q };
  if (q.includes("@")) {
    return { kind: "invalid", reason: "WSO2 Cloud cannot find an organization by email. Enter its handle or ID." };
  }
  if (HANDLE_RE.test(q)) return { kind: "handle", handle: q };
  return {
    kind: "invalid",
    reason: "That is not a handle: a handle is 2 to 63 letters, digits and hyphens, starting with a letter or digit.",
  };
}
