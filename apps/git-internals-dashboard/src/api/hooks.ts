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

// TanStack React Query hooks wrapping the api client's endpoint functions.
import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { api } from "./endpoints";
import type { ItemFilters, OverviewFilters, TimeseriesParams } from "./types";

const POLL_MS = 60_000;

/**
 * GET /product-dashboard/overview, optionally scoped to products/priorities;
 * polls every 60s. Keeps the previous filter's data on screen
 * (isPlaceholderData) while a new filter's fetch is in flight, instead of
 * flipping isLoading.
 */
export function useOverview(filters: OverviewFilters = {}) {
  return useQuery({
    queryKey: ["overview", filters.products, filters.priorities],
    queryFn: () => api.getOverview(filters),
    refetchInterval: POLL_MS,
    placeholderData: keepPreviousData,
    staleTime: 30_000,
  });
}

/** GET /product-dashboard/timeseries for the given parameters; polls every 60s. */
export function useTimeseries(params: TimeseriesParams) {
  return useQuery({
    queryKey: ["timeseries", params],
    queryFn: () => api.getTimeseries(params),
    refetchInterval: POLL_MS,
    placeholderData: keepPreviousData,
    staleTime: 30_000,
  });
}

/** GET /product-dashboard/items for the given filters. Keeps the previous filter's rows on screen while a new fetch is in flight. */
export function useItems(filters: ItemFilters) {
  return useQuery({
    queryKey: ["items", filters],
    queryFn: () => api.listItems(filters),
    refetchInterval: POLL_MS,
    placeholderData: keepPreviousData,
    staleTime: 30_000,
  });
}
