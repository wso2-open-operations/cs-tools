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
import { useBackendApi } from "@api/backend/client";
import { listAllCloudRequests, listCloudRequests } from "@features/csm-wso2-cloud/api/cloudRequestsApi";
import { WSO2_CLOUD_QUERY_KEY, WSO2_CLOUD_REQUESTS_REFRESH_MS } from "@features/csm-wso2-cloud/api/queryKeys";
import type { CloudRequest, CloudRequestList, CloudRequestTarget } from "@features/csm-wso2-cloud/types/wso2Cloud";

/**
 * Every request, newest first. The Requests page splits them into its three
 * tabs. Read again while the page is open, and on returning to it, so requests
 * raised or decided by others show up without a reload.
 */
export function useGetCloudRequests() {
  const api = useBackendApi();
  return useQuery<CloudRequestList, Error>({
    queryKey: [WSO2_CLOUD_QUERY_KEY, "requests"],
    queryFn: () => listAllCloudRequests(api),
    refetchInterval: WSO2_CLOUD_REQUESTS_REFRESH_MS,
    refetchOnWindowFocus: true,
  });
}

/**
 * The pending requests of one organisation or user, for its own pages: asked for by target and status, so they do not
 * page through every request, and an old one is found however many came after it. Keyed under the request lists, so
 * every request write refreshes it.
 */
export function useGetPendingCloudRequests(kind: CloudRequestTarget["kind"], targetId: string | undefined) {
  const api = useBackendApi();
  return useQuery<CloudRequest[], Error>({
    queryKey: [WSO2_CLOUD_QUERY_KEY, "requests", "pending", kind, targetId],
    queryFn: async () => {
      const { requests } = await listCloudRequests(api, { statuses: ["pending"], targetId });
      return requests.filter((r) => r.target.kind === kind);
    },
    enabled: !!targetId,
    refetchInterval: WSO2_CLOUD_REQUESTS_REFRESH_MS,
    refetchOnWindowFocus: true,
  });
}
