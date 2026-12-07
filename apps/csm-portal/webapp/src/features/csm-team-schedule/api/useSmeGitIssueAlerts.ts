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
  SmeGitIssueMember,
  SmeGitIssueSettings,
  SmeGitIssueTeam,
} from "../utils/smeGitIssueAlerts";

const KEY = ["team-schedule", "sme-git-issue-alerts"] as const;
// The schedule catalogue (teams and their members): the same key useTeamSchedule's catalogue hook and useChangeRotaAccess use.
const CATALOGUE_KEY = ["team-schedule", "catalogue"] as const;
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

export interface SmeTeamCreate {
  name: string;
  key: string;
  repository: string;
}

export interface SmeTeamEdit {
  teamKey: string;
  name?: string;
  repository?: string;
}

export interface SmeMemberChange {
  teamKey: string;
  userId: string;
}

function teamPath(teamKey: string): string {
  return `${BASE}/teams/${encodeURIComponent(teamKey)}`;
}

function memberPath(teamKey: string, userId: string): string {
  return `${teamPath(teamKey)}/members/${encodeURIComponent(userId)}`;
}

export function usePostSmeTeam(): UseMutationResult<SmeGitIssueTeam, Error, SmeTeamCreate> {
  const api = useBackendApi();
  const qc = useQueryClient();
  return useMutation<SmeGitIssueTeam, Error, SmeTeamCreate>({
    mutationFn: (body) => api.post<SmeTeamCreate, SmeGitIssueTeam>(`${BASE}/teams`, body),
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: KEY });
      void qc.invalidateQueries({ queryKey: CATALOGUE_KEY });
    },
  });
}

export function usePatchSmeTeam(): UseMutationResult<SmeGitIssueTeam, Error, SmeTeamEdit> {
  const api = useBackendApi();
  const qc = useQueryClient();
  return useMutation<SmeGitIssueTeam, Error, SmeTeamEdit>({
    mutationFn: ({ teamKey, ...body }) => api.patch<Omit<SmeTeamEdit, "teamKey">, SmeGitIssueTeam>(teamPath(teamKey), body),
    onSettled: () => void qc.invalidateQueries({ queryKey: KEY }),
  });
}

export function usePutSmeMember(): UseMutationResult<SmeGitIssueTeam, Error, SmeMemberChange> {
  const api = useBackendApi();
  const qc = useQueryClient();
  return useMutation<SmeGitIssueTeam, Error, SmeMemberChange>({
    mutationFn: ({ teamKey, userId }) => api.put<Record<string, never>, SmeGitIssueTeam>(memberPath(teamKey, userId), {}),
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: KEY });
      void qc.invalidateQueries({ queryKey: CATALOGUE_KEY });
    },
  });
}

export interface SmeAddMember extends SmeMemberChange {
  /** When set, the person is made a lead after the member write lands. Empty `products` means all of the team's products. */
  lead?: { products: string[] };
}

/** The member was added, but the lead write after it failed. `message` is the lead write's. */
export class SmeLeadAfterMemberError extends Error {
  /** Read by the form (not `instanceof`), so a test double of this module needs no class. */
  readonly memberAdded = true;
  constructor(message: string, readonly status?: number) {
    super(message);
    this.name = "SmeLeadAfterMemberError";
  }
}

/**
 * Adds a member and, when asked, makes them a lead: the member PUT, then the
 * lead PUT, in ONE mutation so the second write still happens when the form
 * that started it is gone (the editor switched teams meanwhile). If only the
 * lead write fails the error carries `memberAdded: true`.
 */
export function useAddSmeMember(opts?: {
  /** Runs when the member was added but the lead write failed, even after the
   * component that started it unmounted (it is the mutation's own callback). */
  onLeadFailed?: (v: SmeAddMember, err: Error) => void;
}): UseMutationResult<SmeGitIssueTeam, Error, SmeAddMember> {
  const api = useBackendApi();
  const qc = useQueryClient();
  return useMutation<SmeGitIssueTeam, Error, SmeAddMember>({
    onError: (err, v) => {
      if ((err as { memberAdded?: boolean }).memberAdded === true) opts?.onLeadFailed?.(v, err);
    },
    mutationFn: async ({ teamKey, userId, lead }) => {
      const member = await api.put<Record<string, never>, SmeGitIssueTeam>(memberPath(teamKey, userId), {});
      if (!lead) return member;
      try {
        return await api.put<{ products: string[] }, SmeGitIssueTeam>(leadPath(teamKey, userId), {
          products: lead.products,
        });
      } catch (e) {
        const err = e as { message?: string; status?: number };
        throw new SmeLeadAfterMemberError(err.message ?? "The request failed.", err.status);
      }
    },
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: KEY });
      void qc.invalidateQueries({ queryKey: CATALOGUE_KEY });
    },
  });
}

export function useDeleteSmeMember(): UseMutationResult<null, Error, SmeMemberChange> {
  const api = useBackendApi();
  const qc = useQueryClient();
  return useMutation<null, Error, SmeMemberChange>({
    mutationFn: ({ teamKey, userId }) => api.del<null>(memberPath(teamKey, userId)),
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: KEY });
      void qc.invalidateQueries({ queryKey: CATALOGUE_KEY });
    },
  });
}

/** The settings sent on save. `rounds` is not sent: the entity service always stores 3 (L1-L3). */
export type SmeSettingsChange = Omit<SmeGitIssueSettings, "updatedOn" | "updatedBy" | "rounds"> & {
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
