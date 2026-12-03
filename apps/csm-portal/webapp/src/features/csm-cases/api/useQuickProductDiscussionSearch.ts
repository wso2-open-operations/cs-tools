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

import { useQuery, type UseQueryResult } from "@tanstack/react-query";
import { ApiQueryKeys } from "@constants/apiConstants";
import { useBackendApi } from "@api/backend/client";
import { isGitInternalsEnabled } from "@config/gitInternalsConfig";
import type {
  ProductDiscussionSearchRequest,
  ProductDiscussionSearchResponse,
  ProductDiscussionSummary,
} from "@features/csm-cases/types/productWorkItems";

/** Don't fire a search until the user has typed something searchable — mirrors
 * `QUICK_INCIDENT_MIN_QUERY_LEN`. */
export const QUICK_PRODUCT_DISCUSSION_MIN_QUERY_LEN = 2;

/** A small result page — the palette only shows the top few hits. */
const QUICK_PRODUCT_DISCUSSION_LIMIT = 5;

/** A product discussion number, e.g. "PD0000003" — "PD" plus exactly 7 digits. */
const PRODUCT_DISCUSSION_NUMBER_RE = /^PD\d{7}$/i;

/** What kind of lookup a typed quick-search string should run as. */
export type QuickProductDiscussionSearchScope = "number" | "text";

/** Classifies a typed (already-trimmed) quick-search string. */
export function classifyQuickProductDiscussionQuery(
  query: string,
): QuickProductDiscussionSearchScope {
  return PRODUCT_DISCUSSION_NUMBER_RE.test(query) ? "number" : "text";
}

/**
 * Product discussion lookup for the global quick-nav palette. Calls
 * `POST /product-work-items/search` with `filters.query` (the backend matches a
 * substring of the PD number or the title, and a plain number also matches the
 * GitHub issue number). A PD number is sent upper-cased. Pass `forceFreeText`
 * to opt back into the free-text path for a PD-number-shaped query.
 *
 * With git internals off the route does not exist, so nothing is sent. A failed search is not retried and the
 * palette treats it as "no results" (no banner).
 * Disabled until the trimmed text reaches
 * {@link QUICK_PRODUCT_DISCUSSION_MIN_QUERY_LEN}.
 */
export function useQuickProductDiscussionSearch(
  query: string,
  options?: { forceFreeText?: boolean },
): UseQueryResult<ProductDiscussionSummary[], Error> {
  const api = useBackendApi();
  const q = query.trim();
  const scope = options?.forceFreeText ? "text" : classifyQuickProductDiscussionQuery(q);
  const sent = scope === "number" ? q.toUpperCase() : q;

  return useQuery<ProductDiscussionSummary[], Error>({
    queryKey: [ApiQueryKeys.CSM_PRODUCT_DISCUSSION_QUICK_SEARCH, sent, scope],
    queryFn: async (): Promise<ProductDiscussionSummary[]> => {
      const res = await api.post<ProductDiscussionSearchRequest, ProductDiscussionSearchResponse>(
        "/product-work-items/search",
        {
          filters: { query: sent },
          pagination: { limit: QUICK_PRODUCT_DISCUSSION_LIMIT, offset: 0 },
        },
      );
      return res?.items ?? [];
    },
    enabled: q.length >= QUICK_PRODUCT_DISCUSSION_MIN_QUERY_LEN && isGitInternalsEnabled(),
    staleTime: 15_000,
    // A failed search (for example a 404 from a backend with git internals off) must not retry.
    retry: false,
  });
}
