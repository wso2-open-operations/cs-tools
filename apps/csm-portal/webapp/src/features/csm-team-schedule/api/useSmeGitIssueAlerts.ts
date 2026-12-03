/**
 * Copyright (c) 2026 WSO2 LLC. (https://www.wso2.com).
 *
 * WSO2 LLC. licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License.
 * You may obtain a copy of the License at
 *
 * http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

import {
  useMutation,
  useQuery,
  useQueryClient,
  type UseMutationResult,
  type UseQueryResult,
} from "@tanstack/react-query";
import { useBackendApi } from "@api/backend/client";

import type { SmeGitIssueAlerts, SmeGitIssueSettings, SmeGitIssueTeam } from "../utils/smeGitIssueAlerts";

export type {
  SmeGitIssueAlerts,
  SmeGitIssueChannel,
  SmeGitIssueLead,
  SmeGitIssueSettings,
  SmeGitIssueTeam,
} from "../utils/smeGitIssueAlerts";

const KEY = ["team-schedule", "sme-git-issue-alerts"] as const;
const BASE = "/team-schedule/sme-git-issue-alerts";

export function useGetSmeGitIssueAlerts(enabled = true): UseQueryResult<SmeGitIssueAlerts, Error> {
  const api = useBackendApi();
  return useQuery<SmeGitIssueAlerts, Error>({
    queryKey: KEY,
    queryFn: async () => {
      const res = await api.get<SmeGitIssueAlerts>(BASE);
      // A null body (the client's answer to a 404) is a failed load, not an
      // empty configuration; a real answer with `teams: []` is the valid empty state.
      if (res == null) throw new Error("The SME alert chain was not found.");
      return {
        teams: res.teams ?? [],
        settings: res.settings ?? {
          enabled: false,
          channel: "log",
          initialWaitMinutes: 10,
          intervalMinutes: 10,
          rounds: 3,
        },
        canEdit: res.canEdit ?? false,
      };
    },
    enabled,
    staleTime: 60 * 1000,
  });
}

export interface SmeLeadChange {
  teamKey: string;
  userId: string;
  /** Empty means all of the team's products. */
  products: string[];
}

function leadPath(teamKey: string, userId: string): string {
  return `${BASE}/teams/${encodeURIComponent(teamKey)}/leads/${encodeURIComponent(userId)}`;
}

export function usePutSmeLead(): UseMutationResult<SmeGitIssueTeam, Error, SmeLeadChange> {
  const api = useBackendApi();
  const qc = useQueryClient();
  return useMutation<SmeGitIssueTeam, Error, SmeLeadChange>({
    mutationFn: ({ teamKey, userId, products }) =>
      api.put<{ products: string[] }, SmeGitIssueTeam>(leadPath(teamKey, userId), { products }),
    onSettled: () => void qc.invalidateQueries({ queryKey: KEY }),
  });
}

export function useDeleteSmeLead(): UseMutationResult<null, Error, Omit<SmeLeadChange, "products">> {
  const api = useBackendApi();
  const qc = useQueryClient();
  return useMutation<null, Error, Omit<SmeLeadChange, "products">>({
    mutationFn: ({ teamKey, userId }) => api.del<null>(leadPath(teamKey, userId)),
    onSettled: () => void qc.invalidateQueries({ queryKey: KEY }),
  });
}

export type SmeSettingsChange = Omit<SmeGitIssueSettings, "updatedOn" | "updatedBy"> & {
  /** The saved `updatedOn` the change is based on (omitted when never saved).
   * If someone else saved since, the entity service answers 409 with a readable
   * message, which the mutation's `error.message` carries (`BackendApiError`
   * reads the body's `message`; `status` is 409). */
  expectedUpdatedOn?: string;
};

export function usePutSmeSettings(): UseMutationResult<SmeGitIssueSettings, Error, SmeSettingsChange> {
  const api = useBackendApi();
  const qc = useQueryClient();
  return useMutation<SmeGitIssueSettings, Error, SmeSettingsChange>({
    mutationFn: (body) => api.put<SmeSettingsChange, SmeGitIssueSettings>(`${BASE}/settings`, body),
    // The saved row (with its new `updatedOn`) goes into the cache at once, so a
    // failed refetch cannot leave the old settings and a stale `expectedUpdatedOn`.
    onSuccess: (saved) =>
      qc.setQueryData<SmeGitIssueAlerts>(KEY, (old) => (old ? { ...old, settings: saved } : old)),
    // Returned, so the mutation stays pending until the refreshed settings are in.
    onSettled: () => qc.invalidateQueries({ queryKey: KEY }),
  });
}
