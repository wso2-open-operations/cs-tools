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

import { useMutation, type UseMutationResult } from "@tanstack/react-query";
import { useBackendApi } from "@api/backend/client";
import type {
  BeCreateInternalAccountPayload,
  BeCreateInternalProjectPayload,
  BeCreatedInternalProject,
  BeInternalAccount,
  BeInviteInternalContactPayload,
} from "@api/backend/types";

/** Create an account with no Salesforce record (`POST /accounts`, admin only). */
export function useCreateInternalAccount(): UseMutationResult<
  BeInternalAccount,
  Error,
  BeCreateInternalAccountPayload
> {
  const api = useBackendApi();
  return useMutation({
    mutationFn: (input) =>
      api.post<BeCreateInternalAccountPayload, BeInternalAccount>(
        "/accounts",
        input,
      ),
  });
}

/** Create an Internal App Support project under an account made by the hook above. */
export function useCreateInternalProject(
  accountId: string,
): UseMutationResult<
  BeCreatedInternalProject,
  Error,
  BeCreateInternalProjectPayload
> {
  const api = useBackendApi();
  return useMutation({
    mutationFn: (input) =>
      api.post<BeCreateInternalProjectPayload, BeCreatedInternalProject>(
        `/accounts/${encodeURIComponent(accountId)}/projects`,
        input,
      ),
  });
}

/** Invite a person to an Internal App Support project (`POST /projects/{id}/contacts`). */
export function useInviteInternalContact(
  projectId: string,
): UseMutationResult<unknown, Error, BeInviteInternalContactPayload> {
  const api = useBackendApi();
  return useMutation({
    mutationFn: (input) =>
      api.post<BeInviteInternalContactPayload, unknown>(
        `/projects/${encodeURIComponent(projectId)}/contacts`,
        input,
      ),
  });
}
