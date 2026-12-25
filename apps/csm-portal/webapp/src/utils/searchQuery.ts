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

/**
 * Longest free-text `searchQuery` (in characters) the backend accepts on its
 * search endpoints; anything longer is rejected with a 400. The backend counts
 * Unicode characters, not UTF-16 code units.
 */
export const SEARCH_QUERY_MAX_LENGTH = 200;

/**
 * Trim a free-text search query and cap it at {@link SEARCH_QUERY_MAX_LENGTH}
 * characters so an over-long query is never sent. Truncation is by Unicode code
 * point so a surrogate pair is never split.
 */
export function clampSearchQuery(query: string): string {
  const trimmed = query.trim();
  if (trimmed.length <= SEARCH_QUERY_MAX_LENGTH) return trimmed;
  const chars = Array.from(trimmed);
  if (chars.length <= SEARCH_QUERY_MAX_LENGTH) return trimmed;
  return chars.slice(0, SEARCH_QUERY_MAX_LENGTH).join("").trim();
}
