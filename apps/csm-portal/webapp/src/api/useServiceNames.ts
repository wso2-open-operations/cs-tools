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
import { useQuery } from "@tanstack/react-query";
import { useMemo } from "react";
import { ApiQueryKeys } from "@constants/apiConstants";
import { useBackendApi } from "@api/backend/client";
import type {
  BeItService,
  BeItServiceSearchPayload,
  BeItServiceSearchResponse,
} from "@api/backend/types";

/** The most ids one lookup resolves. */
export const IT_SERVICE_IDS_MAX = 200;
/** The most ids one search request carries: the service rejects a page limit above 50. */
export const IT_SERVICE_IDS_PAGE = 50;

/**
 * Names of the given services, by id, for a filter restored from the URL or a
 * saved view: a service the picker has not searched for this session would
 * otherwise show as its raw id. `POST /services/search` with `filters.ids`, in
 * requests of at most 50 ids each (at most 200 ids; the rest are left unresolved). Makes no request at all for
 * an empty list, because an empty `ids` filter would return the whole
 * catalogue. A failed lookup is not retried; ids it did not name are simply
 * missing from the map, so callers fall back to the id. The map keeps its
 * identity until the resolved names change.
 */
export function useServiceNames(ids: string[]): Map<string, string> {
  const api = useBackendApi();
  const wanted = useMemo(
    () => [...new Set(ids)].sort().slice(0, IT_SERVICE_IDS_MAX),
    // `ids` is usually a fresh array each render; key on its content.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [ids.join(",")],
  );

  const { data } = useQuery<BeItService[], Error>({
    queryKey: [ApiQueryKeys.IT_SERVICES_BY_IDS, wanted],
    queryFn: async (): Promise<BeItService[]> => {
      // One request per page of at most IT_SERVICE_IDS_PAGE ids (the service
      // caps a page's limit); a page that fails only loses its own names.
      const pages: string[][] = [];
      for (let i = 0; i < wanted.length; i += IT_SERVICE_IDS_PAGE) {
        pages.push(wanted.slice(i, i + IT_SERVICE_IDS_PAGE));
      }
      const settled = await Promise.allSettled(
        pages.map((chunk) =>
          api.post<BeItServiceSearchPayload, BeItServiceSearchResponse>("/services/search", {
            filters: { ids: chunk },
            pagination: { offset: 0, limit: chunk.length },
          }),
        ),
      );
      return settled.flatMap((r) => (r.status === "fulfilled" ? (r.value.services ?? []) : []));
    },
    enabled: wanted.length > 0,
    staleTime: 60_000,
    retry: false,
  });

  return useMemo(() => {
    const names = new Map<string, string>();
    for (const svc of data ?? []) if (svc.id && svc.name) names.set(svc.id, svc.name);
    return names;
  }, [data]);
}
