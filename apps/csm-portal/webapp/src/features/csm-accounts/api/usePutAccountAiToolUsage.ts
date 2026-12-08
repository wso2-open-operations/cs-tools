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
import { ApiQueryKeys } from "@constants/apiConstants";
import { useBackendApi } from "@api/backend/client";
import type { Account } from "@features/csm-accounts/types/csmAccounts";

/**
 * Turn the AI tools on or off for an account via
 * `PUT /accounts/{id}/ai-tool-usage`. Admin only on the backend; on success the
 * account's detail query is invalidated so it refetches the stored value.
 */
export function usePutAccountAiToolUsage(
  accountId: string | undefined,
): UseMutationResult<Account, Error, boolean> {
  const api = useBackendApi();
  const queryClient = useQueryClient();

  return useMutation<Account, Error, boolean>({
    mutationFn: async (enabled): Promise<Account> => {
      if (!accountId) {
        throw new Error("Cannot update an account without an id.");
      }
      return api.put<{ enabled: boolean }, Account>(
        `/accounts/${encodeURIComponent(accountId)}/ai-tool-usage`,
        { enabled },
      );
    },
    onSuccess: () => {
      queryClient.invalidateQueries({
        queryKey: [ApiQueryKeys.CSM_ACCOUNT_DETAIL, accountId ?? ""],
      });
    },
  });
}
