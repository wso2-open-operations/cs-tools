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


import { useQueries, useQuery } from "@tanstack/react-query";
import { useMemo } from "react";
import { ApiQueryKeys, BE_MAX_PAGE_LIMIT } from "@constants/apiConstants";
import { useBackendApi } from "@api/backend/client";
import type {
  BeProductSearchPayload,
  BeProductSearchResponse,
  BeProductVersionSearchPayload,
  BeProductVersionSearchResponse,
} from "@api/backend/types";

const PAGE_LIMIT = BE_MAX_PAGE_LIMIT;

/** One product the projects list's Product filter offers. */
export interface ProductOption {
  id: string;
  name: string;
}

/** One version of a product, for the Product version filter. */
export interface ProductVersionOption {
  id: string;
  productId: string;
  version: string;
}

/**
 * Every product (`POST /products/search`, paged to the end), sorted by name,
 * for the projects list's Product filter. The catalogue is small, so it is read
 * whole once and filtered in the picker.
 *
 * @param enabled - Fetch only while the picker is open or a product is chosen.
 */
export function useProductOptions(enabled: boolean): {
  data: ProductOption[] | undefined;
  isLoading: boolean;
  isError: boolean;
  refetch: () => void;
} {
  const api = useBackendApi();
  const q = useQuery<ProductOption[], Error>({
    queryKey: [ApiQueryKeys.PRODUCTS, "filter-options"],
    queryFn: async (): Promise<ProductOption[]> => {
      const all: ProductOption[] = [];
      for (let offset = 0; ; offset += PAGE_LIMIT) {
        const res = await api.post<BeProductSearchPayload, BeProductSearchResponse>("/products/search", {
          pagination: { offset, limit: PAGE_LIMIT },
        });
        const page = res.products ?? [];
        for (const p of page) {
          const name = p.name?.trim();
          if (p.id && name) all.push({ id: p.id, name });
        }
        if (page.length < PAGE_LIMIT || !res.hasMore) break;
      }
      return all.sort((a, b) => a.name.localeCompare(b.name));
    },
    enabled,
    staleTime: 10 * 60_000,
  });
  return { data: q.data, isLoading: q.isLoading, isError: q.isError, refetch: () => void q.refetch() };
}

/**
 * The versions of each of these products (`POST /products/{id}/versions/search`,
 * one cached query per product, under a key of its own: the dialogs cache the
 * full records under the shared prefix), flattened and ordered newest-looking first within a product. Nothing is
 * read for an empty list, which is what makes the Product version filter depend
 * on the Product filter.
 */
export function useProductVersionOptions(productIds: string[]): {
  data: ProductVersionOption[];
  isLoading: boolean;
  /** No result yet, which includes a request paused while offline (that is not `isLoading`). */
  isPending: boolean;
  isError: boolean;
  refetch: () => void;
} {
  const api = useBackendApi();
  const results = useQueries({
    queries: productIds.map((productId) => ({
      // Not the key useSearchProductVersions uses: that one caches the full
      // BeProductVersion records (EOL dates and all) for the dialogs, and this one
      // caches only what the picker needs. The prefix is kept, so an invalidation of
      // a product's versions still reaches this query too.
      queryKey: [ApiQueryKeys.PRODUCT_VERSIONS_SEARCH, productId, "filter-options"],
      queryFn: async (): Promise<ProductVersionOption[]> => {
        const all: ProductVersionOption[] = [];
        for (let offset = 0; ; offset += PAGE_LIMIT) {
          const res = await api.post<BeProductVersionSearchPayload, BeProductVersionSearchResponse>(
            `/products/${encodeURIComponent(productId)}/versions/search`,
            { pagination: { offset, limit: PAGE_LIMIT } },
          );
          const page = res.productVersions ?? [];
          for (const v of page) if (v.id && v.version) all.push({ id: v.id, productId, version: v.version });
          if (page.length < PAGE_LIMIT) break;
        }
        return all;
      },
      staleTime: 5 * 60_000,
    })),
  });
  const data = useMemo(
    () => results.flatMap((r) => r.data ?? []).sort(byProductThenVersionDesc(productIds)),
    // The query results' identity changes every render; their data does not.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [productIds.join(","), results.map((r) => r.dataUpdatedAt).join(",")],
  );
  return {
    data,
    isLoading: results.some((r) => r.isLoading),
    isPending: results.some((r) => r.isPending),
    isError: results.some((r) => r.isError),
    refetch: () => results.forEach((r) => void r.refetch()),
  };
}

/** Versions grouped in the order the products were picked, highest version first. */
function byProductThenVersionDesc(productIds: string[]) {
  return (a: ProductVersionOption, b: ProductVersionOption): number => {
    const pa = productIds.indexOf(a.productId);
    const pb = productIds.indexOf(b.productId);
    if (pa !== pb) return pa - pb;
    return b.version.localeCompare(a.version, undefined, { numeric: true });
  };
}
