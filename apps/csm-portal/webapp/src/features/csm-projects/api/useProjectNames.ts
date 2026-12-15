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

import { useQueries } from "@tanstack/react-query";
import { useAuthApiClient } from "@hooks/useAuthApiClient";
import { ApiQueryKeys } from "@constants/apiConstants";
import { fetchProject } from "@features/csm-projects/api/useGetProject";
import type { ProjectDetails } from "@features/csm-projects/types/csmProjects";

/** id -> name map from the lookups; a stable module-level function so
 * `useQueries` re-runs it only when a lookup's result changes. */
function combineProjectNames(
  results: { data?: ProjectDetails | null }[],
): Map<string, string> {
  const names = new Map<string, string>();
  for (const r of results) if (r.data?.id && r.data.name) names.set(r.data.id, r.data.name);
  return names;
}

/**
 * Names of the given projects, by id, for a filter restored from the URL or a
 * saved view: a project the picker has not searched for this session would
 * otherwise show as its raw id. One `GET /projects/{id}` each, under the same
 * query key as `useGetProject` so a project loaded elsewhere is not fetched
 * again; a failed lookup is not retried. An id still loading or not found is
 * just missing from the map, which keeps its identity until a name changes.
 */
export function useProjectNames(ids: string[]): Map<string, string> {
  const authFetch = useAuthApiClient();
  return useQueries({
    queries: ids.map((id) => ({
      queryKey: [ApiQueryKeys.CSM_PROJECT_DETAIL, id],
      queryFn: (): Promise<ProjectDetails | null> => fetchProject(authFetch, id),
      staleTime: 30_000,
      retry: false,
    })),
    combine: combineProjectNames,
  });
}
