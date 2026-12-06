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

import {
  useMutation,
  useQueryClient,
  type UseMutationResult,
} from "@tanstack/react-query";
import { useBackendApi } from "@api/backend/client";
import type { BePatchUserRolesPayload, BePatchUserRolesResponse } from "@api/backend/types";

export interface PatchUserRolesInput {
  userId: string;
  /** Portal role keys to grant. */
  add?: string[];
  /** Portal role keys to revoke. */
  remove?: string[];
}

/**
 * Grant and/or revoke portal roles (see `GET /roles/grantable`) on an
 * already-existing user via `PATCH /users/{id}/roles` — admin-only on the
 * backend (`PermAdmin`), same as `POST /users`'s own "Portal roles" grant at
 * creation time. A 403 reaches this hook as an ordinary error; the backend is
 * what actually protects the endpoint, not whatever shows this control.
 *
 * The body is the changes only (`add`/`remove`), so a role the user holds that
 * is named in neither is left alone. The backend reports success per-role
 * (`added`/`removed`/`failed`) rather than failing the whole call for a
 * partial SCIM failure (HTTP 200 vs 207 — both resolve here, the caller reads
 * the body to tell them apart). On success, invalidates the profile query so
 * the changed roles show up in `UserProfilePage.tsx`'s "CSM Platform roles"
 * list without a manual refresh.
 */
export function usePatchUserRoles(): UseMutationResult<
  BePatchUserRolesResponse,
  Error,
  PatchUserRolesInput
> {
  const api = useBackendApi();
  const queryClient = useQueryClient();

  return useMutation<BePatchUserRolesResponse, Error, PatchUserRolesInput>({
    mutationFn: ({ userId, add, remove }) =>
      api.patch<BePatchUserRolesPayload, BePatchUserRolesResponse>(
        `/users/${encodeURIComponent(userId)}/roles`,
        { add, remove },
      ),
    onSuccess: (_data, { userId }) => {
      queryClient.invalidateQueries({ queryKey: ["csm-user-by-id", userId] });
    },
  });
}
