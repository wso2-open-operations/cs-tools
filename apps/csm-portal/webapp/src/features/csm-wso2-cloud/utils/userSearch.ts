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
 * What a user search box holds. WSO2 Cloud's Directory API finds a user only by
 * their id, so anything else (an email, a name, part of an id) cannot be searched
 * and is said so before any call.
 */
export type UserSearchQuery =
  | { kind: "empty" }
  | { kind: "id"; id: string }
  | { kind: "invalid"; reason: string };

const UUID_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;

export const USER_SEARCH_HINT =
  "Enter a user's ID. WSO2 Cloud does not offer search by email, name or part of an ID.";

export function parseUserSearch(raw: string): UserSearchQuery {
  const q = raw.trim().toLowerCase();
  if (!q) return { kind: "empty" };
  if (UUID_RE.test(q)) return { kind: "id", id: q };
  if (q.includes("@")) {
    return { kind: "invalid", reason: "WSO2 Cloud cannot find a user by email. Enter their user ID." };
  }
  return { kind: "invalid", reason: "That is not a user ID: a user ID has 36 characters, like xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx." };
}
