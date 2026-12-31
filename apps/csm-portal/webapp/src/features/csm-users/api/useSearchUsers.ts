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
import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { useAuthApiClient } from "@hooks/useAuthApiClient";
import { apiConfig } from "@config/apiConfig";
import { ApiError, parseApiResponseMessage } from "@utils/ApiError";
import {
  normalizeUserSearchResponse,
  type NormalizedUserSearchResult,
  type SearchUsersRequest,
  type SearchUsersResponse,
} from "@features/csm-users/types/csmUsers";

/**
 * Searches users via `POST /users/search`. The endpoint returns a `oneOf`
 * (postgres `User` vs ServiceNow `SnUser`); the result is normalized into a
 * source-agnostic {@link NormalizedUserSearchResult} so callers don't branch
 * on the live data source.
 *
 * `enabled` (default `true`) skips the query entirely — for a caller that
 * only wants to search once it has something to filter by (e.g. a `userIds`
 * scope derived from another query), rather than firing against an empty or
 * not-yet-known filter set.
 */
export function useSearchUsers(request: SearchUsersRequest, enabled = true) {
  const authFetch = useAuthApiClient();
  const searchQuery = request.filters?.searchQuery;
  const body: SearchUsersRequest = searchQuery
    ? { ...request, filters: { ...request.filters, searchQuery: clampSearchQuery(searchQuery) } }
    : request;

  return useQuery<SearchUsersResponse, Error, NormalizedUserSearchResult>({
    queryKey: ["csm-users-search", body],
    queryFn: async () => {
      const res = await authFetch(`${apiConfig.backendUrl}/users/search`, {
        method: "POST",
        body: JSON.stringify(body),
      });
      if (!res.ok) {
        const body = await res.text();
        throw new ApiError(
          res.status,
          res.statusText,
          parseApiResponseMessage(body, res.status, res.statusText),
        );
      }
      return (await res.json()) as SearchUsersResponse;
    },
    select: normalizeUserSearchResponse,
    placeholderData: keepPreviousData,
    staleTime: 30_000,
    enabled,
  });
}
