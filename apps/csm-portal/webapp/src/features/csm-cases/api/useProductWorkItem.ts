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

import { useQuery, useQueryClient, type UseQueryResult } from "@tanstack/react-query";
import { ApiQueryKeys } from "@constants/apiConstants";
import { useBackendApi } from "@api/backend/client";
import { contentFetchStartedAt, productWorkItemContentKey } from "@features/csm-cases/api/useProductWorkItemContent";
import { isAwaitingGithubFor } from "@features/csm-cases/utils/productWorkItems";
import type { ProductDiscussionDetail } from "@features/csm-cases/types/productWorkItems";

export const PENDING_POLL_MS = 5000;

/** True when a command that `prev` still showed as not on GitHub (PENDING or FAILED, or backing a
 * pending comment) is DELIVERED in `next`. Only two detail responses are compared: a command
 * `prev` never saw is not a change (the content is read on mount anyway). */
export function commandDeliveredBetween(
  prev: ProductDiscussionDetail | null | undefined,
  next: ProductDiscussionDetail | null | undefined,
): boolean {
  if (!prev || !next) return false;
  const prevOpen = new Set<string>([
    ...(prev.commands ?? []).filter((c) => c.status !== "DELIVERED").map((c) => c.id),
    ...(prev.pendingComments ?? []).map((p) => p.commandId),
  ]);
  return (next.commands ?? []).some((c) => c.status === "DELIVERED" && prevOpen.has(c.id));
}

/** One product discussion (database only: no GitHub content) with status history, via
 * `GET /product-work-items/{id}`. `null` when the id is unknown (404). The GitHub content is
 * `useProductWorkItemContent`; polling this query never requests it, except that a command seen
 * turning DELIVERED between two responses refetches the content once. */
export function useProductWorkItem(
  id: string | undefined,
): UseQueryResult<ProductDiscussionDetail | null, Error> {
  const api = useBackendApi();
  const queryClient = useQueryClient();

  return useQuery<ProductDiscussionDetail | null, Error>({
    queryKey: [ApiQueryKeys.CSM_PRODUCT_WORK_ITEM, id ?? ""],
    queryFn: async (): Promise<ProductDiscussionDetail | null> => {
      const key = [ApiQueryKeys.CSM_PRODUCT_WORK_ITEM, id ?? ""];
      const previous = queryClient.getQueryData<ProductDiscussionDetail | null>(key);
      const startedAt = Date.now();
      const response = await api.get<ProductDiscussionDetail>(`/product-work-items/${encodeURIComponent(id as string)}`);
      const next = response ? { ...response, clientReceivedAt: Date.now() } : response;
      // Here, not in an observer, so it runs once per fetch however many components watch the detail.
      if (commandDeliveredBetween(previous, next)) {
        const contentKey = productWorkItemContentKey(id as string);
        // A content read already in flight is not cancelled and restarted when it is at least as
        // new as this detail request: it is the first load (no data yet) or it began after the
        // detail request did (e.g. both started at mount).
        const inFlight = queryClient.isFetching({ queryKey: contentKey }) > 0;
        const firstLoad = queryClient.getQueryData(contentKey) === undefined;
        const startedAfterDetail = (contentFetchStartedAt.get(id as string) ?? 0) >= startedAt;
        if (!(inFlight && (firstLoad || startedAfterDetail))) {
          void queryClient.invalidateQueries({ queryKey: contentKey });
        }
      }
      return next;
    },
    enabled: !!id,
    // The conversation changes on GitHub; always refetch when the dialog opens.
    staleTime: 0,
    refetchOnMount: "always",
    // While GitHub has not confirmed a queued write, poll until it does. Only the newest
    // move and the newest state change count (commands are newest first): an older close
    // still inside its grace window must not keep polling after a re-open is confirmed.
    refetchInterval: (query) => {
      const d = query.state.data;
      if (!d?.commands) return false;
      const now = Date.now();
      const newest = (["SET_STATE", "SET_BOARD_STATUS"] as const)
        .map((kind) => d.commands?.find((c) => c.kind === kind))
        .filter((c) => c !== undefined);
      const waiting =
        d.commands.some((c) => c.status === "PENDING") || newest.some((c) => isAwaitingGithubFor(d, c, now));
      return waiting ? PENDING_POLL_MS : false;
    },
  });
}
