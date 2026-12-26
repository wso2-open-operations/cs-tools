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
 * Where the Organizations and Users searches keep their query: in the browser history entry's state, never in the
 * URL. A handle is personal data (it often names the customer), and a URL lands in the browser history, in anything
 * that logs page URLs, and in links people share. (Not `?q=` either: the header's QuickNav owns that.)
 */
type SearchState = { search?: unknown } | null | undefined;

/** The search a history entry's state carries, or "". */
export function searchFromState(state: unknown): string {
  const search = (state as SearchState)?.search;
  return typeof search === "string" ? search : "";
}

/** The history state of a search page showing `query` (none when the query is empty). */
export function searchState(query: string): { search: string } | null {
  return query ? { search: query } : null;
}

/**
 * What a page opened from a search page carries so its Back button returns to the same result: the search page's
 * path in `from` and its history state in `fromState`.
 */
export type ReturnState = { from?: string; fromState?: unknown };

/** Where Back goes from a page opened with `state` (a ReturnState), with `fallback` when it was opened directly. */
export function backTarget(state: unknown, fallback: string): { path: string; state: unknown } {
  const s = (state ?? {}) as ReturnState;
  return typeof s.from === "string" ? { path: s.from, state: s.fromState ?? null } : { path: fallback, state: null };
}
