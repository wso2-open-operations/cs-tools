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
import { getCloudTargetName } from "@features/csm-wso2-cloud/api/cloudRequestsApi";
import { WSO2_CLOUD_QUERY_KEY } from "@features/csm-wso2-cloud/api/queryKeys";
import type { CloudRequestTarget } from "@features/csm-wso2-cloud/types/wso2Cloud";

/**
 * A request target's handle or email, read from WSO2 Cloud's Directory API. Requests
 * store only the id (the API's terms: names, handles and emails are looked up each
 * time, not stored), so the request page reads it here. `null` when WSO2 Cloud does
 * not know the id; an error (not connected, busy) leaves the page showing the id.
 * Not retried and not refetched on focus: the API allows 600 calls a minute in all.
 */
export function useGetCloudTargetName(target: Pick<CloudRequestTarget, "kind" | "id"> | undefined, region?: string) {
  const api = useBackendApi();
  return useQuery<string | null, Error>({
    queryKey: [WSO2_CLOUD_QUERY_KEY, "target-name", target?.kind, target?.id, region ?? null],
    queryFn: () => getCloudTargetName(api, target as Pick<CloudRequestTarget, "kind" | "id">, region),
    enabled: !!target?.id,
    retry: false,
    refetchOnWindowFocus: false,
    staleTime: 5 * 60 * 1000,
  });
}
