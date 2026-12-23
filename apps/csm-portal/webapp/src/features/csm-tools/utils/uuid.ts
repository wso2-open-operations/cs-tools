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

import { fail, ok, type ToolResult } from "./result";

export const UUID_MAX_COUNT = 100;

/** How many UUIDs to make from the field's text: 1 to {@link UUID_MAX_COUNT}, 1 when unreadable. */
export function clampUuidCount(raw: string): number {
  const n = Number(raw.trim());
  if (!Number.isFinite(n)) return 1;
  return Math.min(UUID_MAX_COUNT, Math.max(1, Math.trunc(n)));
}

/** Random (version 4) UUIDs from the browser's crypto source. */
export function generateUuids(
  count: number,
  randomUUID: (() => string) | undefined = typeof crypto !== "undefined" && crypto.randomUUID
    ? () => crypto.randomUUID()
    : undefined,
): ToolResult<string[]> {
  if (!randomUUID) return fail("crypto.randomUUID() requires HTTPS or localhost.");
  return ok(Array.from({ length: clampUuidCount(String(count)) }, () => randomUUID()));
}
