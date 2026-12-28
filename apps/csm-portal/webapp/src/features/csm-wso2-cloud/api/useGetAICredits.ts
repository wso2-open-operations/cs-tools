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

import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { useBackendApi } from "@api/backend/client";
import {
  getAICreditStats,
  listAICreditOverrides,
  listAICredits,
} from "@features/csm-wso2-cloud/api/cloudRequestsApi";
import { WSO2_CLOUD_QUERY_KEY } from "@features/csm-wso2-cloud/api/queryKeys";
import type {
  AICreditOverride,
  AICreditPeriod,
  AICreditStats,
  AICreditUsagePage,
  CloudRegion,
} from "@features/csm-wso2-cloud/types/wso2Cloud";

/**
 * Every WSO2 Cloud billing call, reads included, writes an audit row there, and billing's totals change only every 5
 * minutes. So these are read when the page asks, kept for 5 minutes, and never read again just because the browser tab
 * regains focus; the page has a Refresh button. Not retried: a 503 means WSO2 Cloud is not connected, a 404 that
 * billing has no AI credits in that region yet.
 */
const STALE_TIME = 5 * 60 * 1000;

/** A page of the organisations' AI credit usage. Waits until `enabled` (a region is chosen, where there are any). */
export function useGetAICredits(
  options: { region?: CloudRegion; period: AICreditPeriod; limit: number; offset: number },
  enabled = true,
) {
  const api = useBackendApi();
  return useQuery<AICreditUsagePage, Error>({
    queryKey: [WSO2_CLOUD_QUERY_KEY, "ai-credits", options.region ?? null, options.period, options.limit, options.offset],
    queryFn: () => listAICredits(api, options),
    enabled,
    retry: false,
    refetchOnWindowFocus: false,
    staleTime: STALE_TIME,
    placeholderData: keepPreviousData,
  });
}

/** The period's AI credit totals. */
export function useGetAICreditStats(options: { region?: CloudRegion; period: AICreditPeriod }, enabled = true) {
  const api = useBackendApi();
  return useQuery<AICreditStats, Error>({
    queryKey: [WSO2_CLOUD_QUERY_KEY, "ai-credit-stats", options.region ?? null, options.period],
    queryFn: () => getAICreditStats(api, options),
    enabled,
    retry: false,
    refetchOnWindowFocus: false,
    staleTime: STALE_TIME,
  });
}

/** One organisation's AI credit overrides, read when its raise dialog opens. */
export function useGetAICreditOverrides(organizationId: string | undefined, region?: CloudRegion) {
  const api = useBackendApi();
  return useQuery<AICreditOverride[], Error>({
    queryKey: [WSO2_CLOUD_QUERY_KEY, "ai-credit-overrides", organizationId, region ?? null],
    queryFn: () => listAICreditOverrides(api, organizationId as string, region),
    enabled: !!organizationId,
    retry: false,
    refetchOnWindowFocus: false,
    staleTime: STALE_TIME,
  });
}
