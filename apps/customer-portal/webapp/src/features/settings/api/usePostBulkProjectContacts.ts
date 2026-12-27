// Copyright (c) 2026 WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
// Version 2.0 (the "License"); you may not use this file except
// in compliance with the License. You may obtain a copy of the License
// at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on
// an "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

import {
  useMutation,
  useQueryClient,
  type UseMutationResult,
} from "@tanstack/react-query";
import { useAsgardeo } from "@asgardeo/react";
import { useAuthApiClient } from "@/hooks/useAuthApiClient";
import { useLogger } from "@hooks/useLogger";
import { ApiQueryKeys } from "@constants/apiConstants";
import { parseApiResponseMessage } from "@utils/ApiError";

export type BulkContactAction =
  | "update_roles"
  | "deactivate"
  | "resend_invitation";

/** Request body of POST /projects/:projectId/memberships/bulk. */
export interface BulkContactsRequest {
  action: BulkContactAction;
  /** Membership row ids from GET /projects/:projectId/contacts (at most 10). */
  membershipIds: string[];
  /** The four role flags; only for update_roles (at least one true). */
  isCsAdmin?: boolean;
  isLead?: boolean;
  isPortalUser?: boolean;
  isSecurityContact?: boolean;
}

export interface BulkContactResult {
  membershipId: string;
  status: "ok" | "failed" | "skipped";
  /** For a failed item: the status the single-contact route would give. */
  code?: number;
  message?: string;
}

export interface BulkContactsResponse {
  results: BulkContactResult[];
  succeeded: number;
  failed: number;
  skipped: number;
}

/** The most contacts one bulk request may name; the backend refuses more. */
export const BULK_CONTACTS_MAX = 10;

/**
 * Hook to change several project contacts at once
 * (POST /projects/:projectId/memberships/bulk). Each contact is its own write
 * on the server, so the answer lists an outcome per contact instead of failing
 * as a whole; the contacts list is refreshed whatever the mix.
 *
 * @param {string} projectId - The ID of the project.
 * @returns {UseMutationResult<BulkContactsResponse, Error, BulkContactsRequest>} Mutation result.
 */
export function usePostBulkProjectContacts(
  projectId: string,
): UseMutationResult<BulkContactsResponse, Error, BulkContactsRequest> {
  const logger = useLogger();
  const queryClient = useQueryClient();
  const { isSignedIn, isLoading: isAuthLoading } = useAsgardeo();
  const authFetch = useAuthApiClient();

  return useMutation<BulkContactsResponse, Error, BulkContactsRequest>({
    mutationFn: async (request): Promise<BulkContactsResponse> => {
      logger.debug("[usePostBulkProjectContacts] Changing project contacts");

      try {
        if (!isSignedIn || isAuthLoading) {
          throw new Error("User must be signed in to change project contacts");
        }

        const baseUrl = window.config?.CUSTOMER_PORTAL_BACKEND_BASE_URL;
        if (!baseUrl) {
          throw new Error("CUSTOMER_PORTAL_BACKEND_BASE_URL is not configured");
        }

        const response = await authFetch(
          `${baseUrl}/projects/${projectId}/memberships/bulk`,
          {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify(request),
          },
        );

        logger.debug(
          `[usePostBulkProjectContacts] Response status: ${response.status}`,
        );

        if (!response.ok) {
          const text = await response.text();
          throw new Error(
            parseApiResponseMessage(text, response.status, response.statusText),
          );
        }
        return (await response.json()) as BulkContactsResponse;
      } catch (error) {
        logger.error("[usePostBulkProjectContacts] Error:", error);
        throw error;
      }
    },
    // Some contacts may have changed even when the request as a whole failed
    // (a timeout), so the list is refreshed on every outcome.
    onSettled: async () => {
      await queryClient.invalidateQueries({
        queryKey: [ApiQueryKeys.PROJECT_CONTACTS, projectId],
      });
    },
  });
}
