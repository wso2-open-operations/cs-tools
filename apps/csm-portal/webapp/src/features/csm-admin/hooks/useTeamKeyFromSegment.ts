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
import type { BeTeamSearchPayload, BeTeamSearchResponse } from "@api/backend/types";
import { ApiQueryKeys, BE_MAX_PAGE_LIMIT } from "@constants/apiConstants";
import { teamKeyToSegment } from "@features/csm-admin/utils/teamRoute";

const UUID_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

/** A registry holds a few dozen teams; the cap only stops a runaway `total`. */
const MAX_PAGES = 20;

export type TeamKeyStatus = "resolved" | "loading" | "error" | "notFound" | "ambiguous";

export interface TeamKeyResult {
  /** The registry key the `/admin/teams/:id` segment stands for; set only when `status` is `resolved`. */
  teamKey: string | undefined;
  status: TeamKeyStatus;
  /** Retries a failed registry lookup. */
  refetch: () => void;
}

/** Every team key in the registry listing, all pages. */
function useAllTeamKeys(enabled: boolean) {
  const api = useBackendApi();
  return useQuery<string[], Error>({
    queryKey: [ApiQueryKeys.CSM_ADMIN_TEAMS, "all-keys"],
    queryFn: async () => {
      const keys: string[] = [];
      for (let page = 0; page < MAX_PAGES; page++) {
        const offset = page * BE_MAX_PAGE_LIMIT;
        const res = await api.post<BeTeamSearchPayload, BeTeamSearchResponse>("/teams/search", {
          pagination: { limit: BE_MAX_PAGE_LIMIT, offset },
        });
        keys.push(...res.teams.map((t) => t.id));
        if (res.teams.length === 0 || offset + res.teams.length >= res.total) break;
      }
      return keys;
    },
    enabled,
    staleTime: 5 * 60_000,
  });
}

/**
 * Resolves the kebab-case `:id` of `/admin/teams/:id` back to the team's
 * registry key, which is what the member filter and the team-schedule routes
 * need.
 *
 * Three ways, in order. A UUID needs no lookup. `hintKey` is the key the
 * link or the snake-case redirect carried in router state: it is used when
 * its kebab form is this segment, so in-app navigation never has to guess,
 * and it works for a team that is in the registry but not in the team
 * listing. Otherwise the whole listing is searched (every page): a key equal
 * to the segment wins, else the one key whose kebab form matches. Two keys
 * sharing a kebab form (`a_b` and `a-b`) with no hint is `ambiguous`, and
 * no match is `notFound`; neither is guessed. A failed lookup is `error`,
 * never a made-up key.
 */
export function useTeamKeyFromSegment(
  segment: string | undefined,
  hintKey?: string,
): TeamKeyResult {
  const isUuid = !!segment && UUID_RE.test(segment);
  const hinted = hintKey && teamKeyToSegment(hintKey) === segment ? hintKey : undefined;
  const lookup = useAllTeamKeys(!!segment && !isUuid && !hinted);

  const resolved = (teamKey: string): TeamKeyResult => ({ teamKey, status: "resolved", refetch: () => {} });
  if (!segment) return { teamKey: undefined, status: "notFound", refetch: () => {} };
  if (isUuid) return resolved(segment);
  if (hinted) return resolved(hinted);

  const refetch = (): void => void lookup.refetch();
  if (lookup.isError) return { teamKey: undefined, status: "error", refetch };
  if (!lookup.data) return { teamKey: undefined, status: "loading", refetch };

  if (lookup.data.includes(segment)) return { ...resolved(segment), refetch };
  const matches = lookup.data.filter((key) => teamKeyToSegment(key) === segment);
  if (matches.length === 1) return { ...resolved(matches[0]), refetch };
  return { teamKey: undefined, status: matches.length > 1 ? "ambiguous" : "notFound", refetch };
}
