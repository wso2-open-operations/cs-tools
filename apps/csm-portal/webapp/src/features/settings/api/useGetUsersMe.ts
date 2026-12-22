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
import { useAuthApiClient } from "@hooks/useAuthApiClient";
import { apiConfig } from "@config/apiConfig";
import { setGitInternalsFromBackend } from "@config/gitInternalsConfig";
import { ApiError, parseApiResponseMessage } from "@utils/ApiError";
import { CORRELATION_ID_HEADER, getResponseReferenceId, newCorrelationId } from "@utils/correlationId";

// Matches csm-portal-backend openapi UserResponse. Identity fields
// (id/firstName/lastName/timeZone) come from the entity service; `roles` is the
// caller's portal roles (viewer, cs_engineer, admin, ...) decided from their
// token, not entity-service role data — see `getPortalAccess`; `id` is
// the caller's platform UUID, consumed by the cases assignee filter to resolve
// the `@me` sentinel. `id` is optional because the contract omits it when the
// entity service is unavailable (the assignee `@me` path degrades gracefully in
// that case). `phoneNumber` is sourced from SCIM.
export interface UsersMeResponse {
  id?: string;
  email?: string;
  firstName?: string;
  lastName?: string;
  timeZone?: string;
  roles?: string[];
  phoneNumber?: string;
  /** The backend's `GIT_INTERNALS_ENABLED`. Absent from a backend that
   * predates the field. Applied through `setGitInternalsFromBackend`. */
  gitInternalsEnabled?: boolean;
  /** The caller's ABT team membership, when resolvable; omitted/null when
   * the caller has no resolvable team membership. Consumed by the
   * team-based dashboards to default both the dashboard selection and its
   * team selector to the signed-in user's own team (see
   * `CsmDashboardPage.tsx`). */
  team?: {
    teamKey: string;
    teamName: string;
    family?: string;
  };
}

export function useGetUsersMe() {
  const authFetch = useAuthApiClient();

  return useQuery<UsersMeResponse, Error>({
    queryKey: ["users-me"],
    queryFn: async () => {
      // skipSignInRedirect: this call's own failure needs a fast, decisive
      // answer (does this account have access at all?) rather than risk
      // hanging forever behind a sign-in redirect that can silently no-op
      // when the IdP session is already fully valid — see
      // AuthGuard.tsx's AuthorizedAppShell and useAuthApiClient.ts's own
      // doc comment on skipSignInRedirect.
      // Keep the ID we send so the error still has a tracking ID when the
      // failed response carries neither the echoed ID nor a ray ID.
      const correlationId = newCorrelationId();
      const res = await authFetch(
        `${apiConfig.backendUrl}/users/me`,
        { headers: { [CORRELATION_ID_HEADER]: correlationId } },
        { skipSignInRedirect: true },
      );
      if (!res.ok) {
        const body = await res.text();
        throw new ApiError(
          res.status,
          res.statusText,
          parseApiResponseMessage(body, res.status, res.statusText),
          getResponseReferenceId(res, correlationId),
        );
      }
      const me = (await res.json()) as UsersMeResponse;
      // Before the result is published: pages only render once this settles.
      setGitInternalsFromBackend(me.gitInternalsEnabled);
      return me;
    },
    // The signed-in user's profile is effectively static for a session; this is
    // fetched once app-wide via CurrentUserProvider, so keep it fresh to avoid
    // refetches on incidental remounts.
    staleTime: 5 * 60_000,
  });
}
