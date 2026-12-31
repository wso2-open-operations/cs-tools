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

import { clampSearchQuery } from "@utils/searchQuery";
import { keepPreviousData, useQuery, type UseQueryResult } from "@tanstack/react-query";
import { ApiQueryKeys } from "@constants/apiConstants";
import { useBackendApi } from "@api/backend/client";
import type {
  BeCaseSearchPayload,
  BeCaseSearchResponse,
  BeCaseSearchView,
} from "@api/backend/types";

/** A single page of matches is plenty for a type-ahead picker. */
const CASE_SEARCH_LIMIT = 20;

/**
 * Type-ahead case search (`POST /cases/search`, `filters.searchQuery`) for
 * the problem create form's "Origin case" picker. Matches the
 * `(query, enabled) => {data, isFetching, isError}` shape `AsyncEntitySelect`
 * expects — same template as `useSearchGroups`/`useSearchUsersByName`. Fires
 * as soon as the dropdown opens, even with an empty query, so the picker
 * shows a default page instead of looking broken until the caller types
 * something.
 *
 * A problem's origin case must be a plain case, not a service request,
 * engagement, or other case type, so the search is pinned to `types:
 * ["case"]` rather than relying on the backend's (now cross-type) default.
 */
export function useSearchCasesForSelect(
  query: string,
  enabled: boolean,
): UseQueryResult<BeCaseSearchView[], Error> {
  const api = useBackendApi();
  const q = clampSearchQuery(query);

  return useQuery<BeCaseSearchView[], Error>({
    queryKey: [ApiQueryKeys.CASES_SEARCH_FOR_SELECT, q],
    queryFn: async (): Promise<BeCaseSearchView[]> => {
      const res = await api.post<BeCaseSearchPayload, BeCaseSearchResponse>(
        "/cases/search",
        {
          filters: {
            searchQuery: q,
            filters: [{ field: "type", op: "in", values: ["case"] }],
          },
          pagination: { offset: 0, limit: CASE_SEARCH_LIMIT },
        },
      );
      return res.cases ?? [];
    },
    enabled,
    placeholderData: keepPreviousData,
    staleTime: 60_000,
  });
}
