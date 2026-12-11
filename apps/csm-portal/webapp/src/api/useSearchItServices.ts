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

import { keepPreviousData, useInfiniteQuery } from "@tanstack/react-query";
import { useMemo } from "react";
import { ApiQueryKeys } from "@constants/apiConstants";
import { useBackendApi } from "@api/backend/client";
import type {
  BeItService,
  BeItServiceSearchPayload,
  BeItServiceSearchResponse,
} from "@api/backend/types";

/** Services per page; the picker loads the next page as its list is scrolled to the end. */
const IT_SERVICE_PAGE_SIZE = 20;

/** The services loaded so far, and the paging state the picker reads to load more. */
export interface ItServiceSearch {
  data: BeItService[];
  isFetching: boolean;
  isError: boolean;
  hasNextPage: boolean;
  isFetchingNextPage: boolean;
  fetchNextPage: () => void;
}

/**
 * Type-ahead IT service search (`POST /services/search`) for the "Service"
 * pickers. Fires as soon as the dropdown opens, even with an empty query, so
 * the picker shows a first page of services instead of looking broken until the
 * caller types something, then pages through the rest as the list is scrolled.
 */
export function useSearchItServices(query: string, enabled: boolean): ItServiceSearch {
  const api = useBackendApi();
  const q = query.trim();

  const result = useInfiniteQuery<BeItServiceSearchResponse, Error>({
    queryKey: [ApiQueryKeys.IT_SERVICES_SEARCH, "paged", q],
    queryFn: ({ pageParam }) =>
      api.post<BeItServiceSearchPayload, BeItServiceSearchResponse>("/services/search", {
        filters: { searchQuery: q },
        pagination: { offset: pageParam as number, limit: IT_SERVICE_PAGE_SIZE },
      }),
    initialPageParam: 0,
    getNextPageParam: (lastPage, allPages) => {
      const loaded = allPages.reduce((n, p) => n + (p.services?.length ?? 0), 0);
      // An empty page would repeat the same offset forever; stop on it.
      if ((lastPage.services?.length ?? 0) === 0) return undefined;
      return loaded < lastPage.total ? loaded : undefined;
    },
    enabled,
    placeholderData: keepPreviousData,
    staleTime: 60_000,
  });

  const data = useMemo(() => {
    // Rows created while the user scrolls shift the offsets, so a service can
    // come back on two pages; keep the first.
    const seen = new Set<string>();
    return (result.data?.pages ?? [])
      .flatMap((p) => p.services ?? [])
      .filter((svc) => !seen.has(svc.id) && !!seen.add(svc.id));
  }, [result.data]);

  const { fetchNextPage } = result;
  return {
    data,
    isFetching: result.isFetching,
    isError: result.isError,
    hasNextPage: result.hasNextPage,
    isFetchingNextPage: result.isFetchingNextPage,
    fetchNextPage: () => {
      void fetchNextPage();
    },
  };
}
