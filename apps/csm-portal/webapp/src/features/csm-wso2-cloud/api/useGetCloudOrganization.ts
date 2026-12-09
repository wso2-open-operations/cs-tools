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
import { getCloudOrganization } from "@features/csm-wso2-cloud/api/cloudRequestsApi";
import { WSO2_CLOUD_QUERY_KEY } from "@features/csm-wso2-cloud/api/queryKeys";
import type { CloudOrganization } from "@features/csm-wso2-cloud/types/wso2Cloud";

/**
 * One organisation from WSO2 Cloud's Directory API, or `null` when no region knows the id.
 * Looked up each time it is shown, never stored (the API's terms). Not retried and not
 * refetched on focus: every call is audited, and a 503 means WSO2 Cloud is not connected.
 */
export function useGetCloudOrganization(id: string | undefined) {
  const api = useBackendApi();
  return useQuery<CloudOrganization | null, Error>({
    queryKey: [WSO2_CLOUD_QUERY_KEY, "organization", id],
    queryFn: () => getCloudOrganization(api, id as string),
    enabled: !!id,
    retry: false,
    refetchOnWindowFocus: false,
    staleTime: 5 * 60 * 1000,
  });
}
