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
import { parseUserSearch } from "@features/csm-wso2-cloud/utils/userSearch";

/**
 * The user an id names, read from WSO2 Cloud's Directory API: an empty list when none
 * matches, one otherwise (the API has no email, name or partial search). Nothing is
 * asked for blank or unsearchable input (`parseUserSearch`). Not retried and not
 * refetched on focus: every call is audited and the API allows 600 calls a minute for
 * all its callers together.
 */
export function useSearchCloudUsers(query: string) {
  const api = useBackendApi();
  const parsed = parseUserSearch(query);
  const id = parsed.kind === "id" ? parsed.id : null;
  return useQuery<CloudUser[], Error>({
    queryKey: [WSO2_CLOUD_QUERY_KEY, "users", id],
    queryFn: async () => {
      const user = await getCloudUser(api, id as string);
      return user ? [user] : [];
    },
    enabled: id !== null,
    retry: false,
    refetchOnWindowFocus: false,
    staleTime: 5 * 60 * 1000,
  });
}
