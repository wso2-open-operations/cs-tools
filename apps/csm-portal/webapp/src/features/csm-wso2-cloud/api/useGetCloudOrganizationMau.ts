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
import { getCloudOrganizationMau } from "@features/csm-wso2-cloud/api/cloudRequestsApi";
import { WSO2_CLOUD_QUERY_KEY } from "@features/csm-wso2-cloud/api/queryKeys";
import type { CloudOrganizationMauMonth } from "@features/csm-wso2-cloud/types/wso2Cloud";

/**
 * An organisation's monthly active users for the last 12 computed months, newest first. The
 * counts change once a day, so they are kept for 5 minutes and not refetched on focus.
 */
export function useGetCloudOrganizationMau(id: string | undefined) {
  const api = useBackendApi();
  return useQuery<CloudOrganizationMauMonth[], Error>({
    queryKey: [WSO2_CLOUD_QUERY_KEY, "organization-mau", id],
    queryFn: () => getCloudOrganizationMau(api, id as string),
    enabled: !!id,
    retry: false,
    refetchOnWindowFocus: false,
    staleTime: 5 * 60 * 1000,
  });
}
