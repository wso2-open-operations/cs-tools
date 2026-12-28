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
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useBackendApi } from "@api/backend/client";
import {
  getOrganizationSalesforce,
  getSalesforceAccount,
  SALESFORCE_ACCOUNT_ID_PATTERN,
} from "@features/csm-wso2-cloud/api/cloudRequestsApi";
import { WSO2_CLOUD_QUERY_KEY } from "@features/csm-wso2-cloud/api/queryKeys";
import type {
  CloudSalesforceAccount,
  CloudSalesforceStatus,
  CloudUpgradeKind,
} from "@features/csm-wso2-cloud/types/wso2Cloud";

/**
 * What Salesforce knows about an organisation: its record and the account it is
 * under. Not retried: a 503 means Salesforce is not connected.
 */
export function useGetCloudOrganizationSalesforce(organizationId: string | undefined) {
  const api = useBackendApi();
  return useQuery<CloudSalesforceStatus, Error>({
    queryKey: [WSO2_CLOUD_QUERY_KEY, "salesforce-organization", organizationId],
    queryFn: () => getOrganizationSalesforce(api, organizationId as string),
    enabled: !!organizationId,
    retry: false,
    // The Upgrade button has just read it; the upgrade page need not read it again at once.
    staleTime: 30_000,
  });
}

/**
 * A Salesforce account and whether it has an active subscription; null when
 * Salesforce has no account with that id. Asked only for a well-formed id.
 */
export function useGetSalesforceAccount(accountId: string | undefined) {
  const api = useBackendApi();
  const id = accountId?.trim();
  return useQuery<CloudSalesforceAccount | null, Error>({
    queryKey: [WSO2_CLOUD_QUERY_KEY, "salesforce-account", id],
    queryFn: () => getSalesforceAccount(api, id as string),
    enabled: !!id && SALESFORCE_ACCOUNT_ID_PATTERN.test(id),
    retry: false,
  });
}

/**
 * The check the org page's Upgrade button runs: reads the organisation's
 * Salesforce record afresh and says which kind of upgrade it is. Under an
 * account with an active subscription it is a customer upgrade; with no
 * record, no account, a lapsed subscription, Salesforce not connected or the
 * read failing, an internal one. The read is cached for the upgrade page.
 */
export function useCheckUpgradeKind(): (organizationId: string) => Promise<CloudUpgradeKind> {
  const api = useBackendApi();
  const queryClient = useQueryClient();
  return async (organizationId) => {
    try {
      const status = await queryClient.fetchQuery<CloudSalesforceStatus, Error>({
        queryKey: [WSO2_CLOUD_QUERY_KEY, "salesforce-organization", organizationId],
        queryFn: () => getOrganizationSalesforce(api, organizationId),
        staleTime: 0,
      });
      return status.account?.hasActiveSubscription ? "customer" : "internal";
    } catch {
      return "internal";
    }
  };
}
