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
import type { BeUserSearchByEmailResponse } from "@api/backend/types";
import { requestUserIdByEmail } from "@features/csm-users/api/userEmailResolutionLoader";
import { isPlausibleEmail } from "@features/csm-users/utils/isPlausibleEmail";

/** The user search's largest page (it refuses more), and how many pages one batch may read. */
const RESOLUTION_PAGE_SIZE = 50;
const MAX_RESOLUTION_PAGES = 5;

/**
 * `emails` search results carry a `oneOf` shape (postgres `User` vs
 * ServiceNow `SnUser`), but `id`/`email` are common to both — that's all this
 * lookup needs.
 */
async function fetchUserIdsByEmail(
  api: ReturnType<typeof useBackendApi>,
  emails: string[],
): Promise<Map<string, string>> {
  const map = new Map<string, string>();
  // Page through the matches. With no page size the search answers only its default
  // page (10 users), so every other email in a batch of up to 50 would resolve to
  // "no such user" and its name would not link; a full page with more behind it
  // (an email held by more than one user) is read on with the next offset.
  for (let page = 0; page < MAX_RESOLUTION_PAGES; page++) {
    const res = await api.post<
      { filters: { emails: string[] }; pagination: { limit: number; offset: number } },
      BeUserSearchByEmailResponse
    >("/users/search", {
      filters: { emails },
      pagination: { limit: RESOLUTION_PAGE_SIZE, offset: page * RESOLUTION_PAGE_SIZE },
    });
    const users = res.users ?? [];
    for (const u of users) {
      if (u.id && u.email) map.set(u.email.trim().toLowerCase(), u.id);
    }
    if (!(res.hasMore ?? users.length >= RESOLUTION_PAGE_SIZE)) break;
  }
  return map;
}

/**
 * Resolves a user's canonical id from their email, for a {@link UserReference}
 * that arrived with `id: null` (or from a pre-canonical-reference backend that
 * only ever sent an email). Never blocks rendering: while unresolved (or the
 * lookup fails) this returns `undefined` and the caller renders plain text —
 * see `UserRefLink`.
 *
 * - `knownId` (already-present) short-circuits with no network call.
 * - An email that doesn't look like an email (`"system"`, a bot name, ...) is
 *   never looked up.
 * - Requests for different emails made in a short window are coalesced into
 *   one `POST /users/search` call by `requestUserIdByEmail`; the result for
 *   *this* email is then cached under its own react-query key, so every other
 *   `UserRefLink` for the same person — on this page or later in the session —
 *   reuses it instead of re-fetching.
 */
export function useResolvedUserId(
  email: string | undefined,
  knownId?: string | null,
): string | undefined {
  const api = useBackendApi();
  const normalizedEmail = email?.trim().toLowerCase();
  const shouldResolve = !knownId && isPlausibleEmail(normalizedEmail);

  const { data } = useQuery<string | null>({
    queryKey: ["csm-user-id-by-email", normalizedEmail ?? ""],
    queryFn: () =>
      requestUserIdByEmail(normalizedEmail as string, (batch) =>
        fetchUserIdsByEmail(api, batch),
      ),
    enabled: shouldResolve,
    // The mapping is effectively static (an email changing owners is a rare
    // administrative event, not something a case-detail view needs to react
    // to live) — cache aggressively so the same person resolves once per
    // session rather than once per page visit.
    staleTime: 5 * 60_000,
    gcTime: 30 * 60_000,
    // A confirmed-empty result is cached by the loader itself (resolves to
    // `null`, which react-query treats as a normal, cacheable value); a
    // network failure rejects instead (see userEmailResolutionLoader), so
    // this bounded retry only covers genuine transient errors.
    retry: 1,
  });

  if (knownId) return knownId;
  return data ?? undefined;
}
