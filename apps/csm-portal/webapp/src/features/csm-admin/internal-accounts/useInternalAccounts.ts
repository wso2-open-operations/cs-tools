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
  useQuery,
  useQueryClient,
  type UseMutationResult,
  type UseQueryResult,
} from "@tanstack/react-query";
import { useBackendApi } from "@api/backend/client";
import { ApiQueryKeys } from "@constants/apiConstants";
import type {
  BeCreateInternalAccountPayload,
  BeCreateInternalProjectPayload,
  BeCreatedInternalProject,
  BeInternalAccount,
  BeInviteInternalContactPayload,
  BeUpdateInternalContactRolesPayload,
} from "@api/backend/types";
import type {
  SearchAccountsRequest,
  SearchAccountsResponse,
} from "@features/csm-accounts/types/csmAccounts";

const INTERNAL_ACCOUNTS_KEY = "internal-accounts";

/**
 * One page of the internal accounts (the ones with no Salesforce record),
 * newest first, from `POST /accounts/search` with the `internalOnly` filter.
 */
export function useInternalAccountList(
  searchQuery: string,
  offset: number,
  limit: number,
): UseQueryResult<SearchAccountsResponse, Error> {
  const api = useBackendApi();
  const q = searchQuery.trim();
  return useQuery<SearchAccountsResponse, Error>({
    queryKey: [INTERNAL_ACCOUNTS_KEY, q, offset, limit],
    queryFn: () =>
      api.post<SearchAccountsRequest, SearchAccountsResponse>(
        "/accounts/search",
        {
          pagination: { offset, limit },
          filters: { internalOnly: true, ...(q ? { searchQuery: q } : {}) },
        },
      ),
    staleTime: 15_000,
  });
}

/** Create an account with no Salesforce record (`POST /accounts`, admin only). */
export function useCreateInternalAccount(): UseMutationResult<
  BeInternalAccount,
  Error,
  BeCreateInternalAccountPayload
> {
  const api = useBackendApi();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (input) =>
      api.post<BeCreateInternalAccountPayload, BeInternalAccount>(
        "/accounts",
        input,
      ),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: [INTERNAL_ACCOUNTS_KEY] }),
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
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (input) =>
      api.post<BeCreateInternalProjectPayload, BeCreatedInternalProject>(
        `/accounts/${encodeURIComponent(accountId)}/projects`,
        input,
      ),
    onSuccess: () =>
      queryClient.invalidateQueries({
        queryKey: [ApiQueryKeys.CSM_ACCOUNT_PROJECTS, accountId],
      }),
  });
}

/** Invite a person to an Internal App Support project (`POST /projects/{id}/contacts`). */
export function useInviteInternalContact(
  projectId: string,
): UseMutationResult<unknown, Error, BeInviteInternalContactPayload> {
  const api = useBackendApi();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (input) =>
      api.post<BeInviteInternalContactPayload, unknown>(
        `/projects/${encodeURIComponent(projectId)}/contacts`,
        input,
      ),
    onSuccess: () =>
      queryClient.invalidateQueries({
        queryKey: [ApiQueryKeys.PROJECT_CONTACTS, projectId],
      }),
  });
}

/**
 * Replace a person's roles on an Internal App Support project
 * (`POST /projects/{id}/contacts/roles`, email in the body, admin only).
 */
export function useUpdateInternalContactRoles(
  projectId: string,
): UseMutationResult<unknown, Error, BeUpdateInternalContactRolesPayload> {
  const api = useBackendApi();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (input) =>
      api.post<BeUpdateInternalContactRolesPayload, unknown>(
        `/projects/${encodeURIComponent(projectId)}/contacts/roles`,
        input,
      ),
    onSuccess: () =>
      queryClient.invalidateQueries({
        queryKey: [ApiQueryKeys.PROJECT_CONTACTS, projectId],
      }),
  });
}

/**
 * Deactivate a person on an Internal App Support project
 * (`POST /projects/{id}/contacts/remove` with the email in the body, admin only).
 * The contact is deactivated, not deleted, so adding them again later works.
 */
export function useRemoveInternalContact(
  projectId: string,
): UseMutationResult<unknown, Error, string> {
  const api = useBackendApi();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (email) =>
      api.post<{ email: string }, unknown>(
        `/projects/${encodeURIComponent(projectId)}/contacts/remove`,
        { email },
      ),
    onSuccess: () =>
      queryClient.invalidateQueries({
        queryKey: [ApiQueryKeys.PROJECT_CONTACTS, projectId],
      }),
  });
}
