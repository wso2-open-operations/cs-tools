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

import { BE_MAX_PAGE_LIMIT } from "@constants/apiConstants";
import { useSearchTeams } from "@features/csm-admin/api/useSearchTeams";
import { teamKeyToSegment } from "@features/csm-admin/utils/teamRoute";

const UUID_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

export interface TeamKeyResult {
  /** The registry key the `/admin/teams/:id` segment stands for; the segment itself when no team matches (a UUID, or an unknown team). */
  teamKey: string | undefined;
  isLoading: boolean;
}

/**
 * Resolves the kebab-case `:id` of `/admin/teams/:id` back to the team's
 * registry key, which is what the member filter and the team-schedule routes
 * need. It matches the registry's own keys by their kebab form instead of
 * swapping hyphens for underscores, because a key can contain hyphens. A UUID
 * needs no lookup.
 */
export function useTeamKeyFromSegment(segment: string | undefined): TeamKeyResult {
  const isUuid = !!segment && UUID_RE.test(segment);
  const { data, isLoading } = useSearchTeams(
    { pagination: { limit: BE_MAX_PAGE_LIMIT, offset: 0 } },
    !!segment && !isUuid,
  );

  if (!segment || isUuid) return { teamKey: segment, isLoading: false };
  const match = data?.teams.find((t) => teamKeyToSegment(t.id) === segment);
  return { teamKey: match?.id ?? (isLoading ? undefined : segment), isLoading };
}
