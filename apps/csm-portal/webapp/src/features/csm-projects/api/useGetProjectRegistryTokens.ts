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

import { useQuery, type UseQueryResult } from "@tanstack/react-query";
import { ApiQueryKeys } from "@constants/apiConstants";
import { useBackendApi } from "@api/backend/client";
import type { RegistryTokensResponse } from "@features/csm-projects/types/registryTokens";

/**
 * A project's container registry tokens, read-only, via
 * `GET /projects/{id}/registry-tokens`. Disabled and expired tokens are
 * included. A failed call (including 503 when the registry integration is not
 * configured and 502 when the registry service is unreachable) rejects, so the
 * caller shows the backend's message instead of an empty list. The query stays
 * disabled until a project id is provided.
 */
export function useGetProjectRegistryTokens(
  projectId: string | undefined,
): UseQueryResult<RegistryTokensResponse, Error> {
  const api = useBackendApi();

  return useQuery<RegistryTokensResponse, Error>({
    queryKey: [ApiQueryKeys.PROJECT_REGISTRY_TOKENS, projectId ?? ""],
    queryFn: async (): Promise<RegistryTokensResponse> => {
      const res = await api.get<RegistryTokensResponse>(
        `/projects/${encodeURIComponent(projectId ?? "")}/registry-tokens`,
      );
      // `get` resolves a 404 to null; an unknown project is not "no tokens".
      if (!res) throw new Error("Project not found.");
      return { tokens: res.tokens ?? [], total: res.total ?? res.tokens?.length ?? 0 };
    },
    enabled: !!projectId,
    staleTime: 30_000,
  });
}
