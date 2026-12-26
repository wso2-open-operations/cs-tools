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
import { getCloudUser } from "@features/csm-wso2-cloud/api/cloudRequestsApi";
import { WSO2_CLOUD_QUERY_KEY } from "@features/csm-wso2-cloud/api/queryKeys";
import type { CloudUser } from "@features/csm-wso2-cloud/types/wso2Cloud";

/**
 * One user, read from WSO2 Cloud's Directory API: `null` when no region knows the id.
 * Not retried and not refetched on focus: every call is audited and counts toward the
 * API's 600 calls a minute for all its callers together.
 */
export function useGetCloudUser(id: string | undefined) {
  const api = useBackendApi();
  const key = id?.trim().toLowerCase();
  return useQuery<CloudUser | null, Error>({
    queryKey: [WSO2_CLOUD_QUERY_KEY, "user", key],
    queryFn: () => getCloudUser(api, key as string),
    enabled: !!key,
    retry: false,
    refetchOnWindowFocus: false,
    staleTime: 5 * 60 * 1000,
  });
}
