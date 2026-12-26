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
import { getCloudOrganization, lookupCloudOrganization } from "@features/csm-wso2-cloud/api/cloudRequestsApi";
import { WSO2_CLOUD_QUERY_KEY } from "@features/csm-wso2-cloud/api/queryKeys";
import type { CloudOrganization } from "@features/csm-wso2-cloud/types/wso2Cloud";
import { parseOrgSearch } from "@features/csm-wso2-cloud/utils/orgSearch";

/**
 * The organisation an exact handle or id names, read from WSO2 Cloud's Directory API:
 * an empty list when none matches, at most one otherwise (the API has no partial, name
 * or email search). Nothing is asked for blank or unsearchable input (`parseOrgSearch`).
 * Not retried and not refetched on focus: every call is audited and the API allows 600
 * calls a minute for all its callers together.
 */
export function useSearchCloudOrganizations(query: string) {
  const api = useBackendApi();
  const parsed = parseOrgSearch(query);
  const key = parsed.kind === "id" ? parsed.id : parsed.kind === "handle" ? parsed.handle : null;
  return useQuery<CloudOrganization[], Error>({
    queryKey: [WSO2_CLOUD_QUERY_KEY, "organizations", parsed.kind, key],
    queryFn: async () => {
      const org =
        parsed.kind === "id"
          ? await getCloudOrganization(api, parsed.id)
          : await lookupCloudOrganization(api, (parsed as { handle: string }).handle);
      return org ? [org] : [];
    },
    enabled: parsed.kind === "id" || parsed.kind === "handle",
    retry: false,
    refetchOnWindowFocus: false,
    staleTime: 5 * 60 * 1000,
  });
}
