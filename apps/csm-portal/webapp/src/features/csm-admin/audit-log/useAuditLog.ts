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

import {
  keepPreviousData,
  useMutation,
  useQuery,
  useQueryClient,
  type UseMutationResult,
  type UseQueryResult,
} from "@tanstack/react-query";
import { ApiQueryKeys } from "@constants/apiConstants";
import { useBackendApi } from "@api/backend/client";
import type {
  BeAuditLogSearchRequest,
  BeAuditLogSearchResponse,
  BeAuditTable,
  BeAuditTableColumn,
  BeAuditTableColumnsResponse,
  BeAuditTablesResponse,
  BeRegisterAuditTablePayload,
  BeUpdateAuditTablePayload,
} from "@api/backend/types";

const PATH = "/audit-log";

/**
 * One page of the audit log (`POST /audit-log/search`, admin-only server-side).
 * The request is the whole key, so a new filter, cursor or page size is its own
 * cached page; the previous page stays on screen while the next one loads.
 */
export function useSearchAuditLog(
  request: BeAuditLogSearchRequest,
  enabled = true,
): UseQueryResult<BeAuditLogSearchResponse, Error> {
  const api = useBackendApi();
  return useQuery<BeAuditLogSearchResponse, Error>({
    queryKey: [ApiQueryKeys.CSM_ADMIN_AUDIT_LOG, request],
    queryFn: async (): Promise<BeAuditLogSearchResponse> =>
      (await api.post<BeAuditLogSearchRequest, BeAuditLogSearchResponse>(`${PATH}/search`, request)) ?? {
        entries: [],
        nextCursor: "",
        from: "",
        to: "",
      },
    enabled,
    placeholderData: keepPreviousData,
  });
}

/** Every table of the audit schema and whether it is audited (`GET /audit-log/tables`). */
export function useGetAuditTables(enabled = true): UseQueryResult<BeAuditTable[], Error> {
  const api = useBackendApi();
  return useQuery<BeAuditTable[], Error>({
    queryKey: [ApiQueryKeys.CSM_ADMIN_AUDIT_TABLES],
    queryFn: async (): Promise<BeAuditTable[]> => {
      const response = await api.get<BeAuditTablesResponse>(`${PATH}/tables`);
      // No body is a failure, not "no tables": an empty list reads as a schema with nothing in it.
      if (!response) throw new Error("The audit log tables could not be read.");
      return response.tables ?? [];
    },
    enabled,
    staleTime: 30_000,
  });
}

/** The columns of one table, for choosing what to leave out or hide. Off until a table is named. */
export function useGetAuditTableColumns(
  table: string | null,
): UseQueryResult<BeAuditTableColumn[], Error> {
  const api = useBackendApi();
  return useQuery<BeAuditTableColumn[], Error>({
    queryKey: [ApiQueryKeys.CSM_ADMIN_AUDIT_TABLE_COLUMNS, table],
    queryFn: async (): Promise<BeAuditTableColumn[]> => {
      const response = await api.get<BeAuditTableColumnsResponse>(
        `${PATH}/tables/${encodeURIComponent(table ?? "")}/columns`,
      );
      // No body is a failure, so the settings dialog is not offered with no columns to choose from.
      if (!response) throw new Error("The table's columns could not be read.");
      return response.columns ?? [];
    },
    enabled: table !== null,
    staleTime: 30_000,
  });
}

interface SaveAuditTableVariables {
  table: string;
  payload: BeRegisterAuditTablePayload;
}

/**
 * Starts auditing a table, or changes what is logged for it
 * (`PUT /audit-log/tables/{table}`), then refreshes the table list. From the
 * moment it succeeds, updates and deletes of the table are logged.
 */
export function useSaveAuditTable(): UseMutationResult<void, Error, SaveAuditTableVariables> {
  const api = useBackendApi();
  const queryClient = useQueryClient();
  return useMutation<void, Error, SaveAuditTableVariables>({
    mutationFn: async ({ table, payload }): Promise<void> => {
      await api.put<BeRegisterAuditTablePayload, void>(`${PATH}/tables/${encodeURIComponent(table)}`, payload);
    },
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: [ApiQueryKeys.CSM_ADMIN_AUDIT_TABLES] });
    },
  });
}

interface UpdateAuditTableVariables {
  table: string;
  payload: BeUpdateAuditTablePayload;
}

/**
 * Stops auditing a table (a reason is required) or starts it again with the
 * settings it had (`PATCH /audit-log/tables/{table}`), then refreshes the list.
 */
export function useUpdateAuditTable(): UseMutationResult<void, Error, UpdateAuditTableVariables> {
  const api = useBackendApi();
  const queryClient = useQueryClient();
  return useMutation<void, Error, UpdateAuditTableVariables>({
    mutationFn: async ({ table, payload }): Promise<void> => {
      await api.patch<BeUpdateAuditTablePayload, void>(`${PATH}/tables/${encodeURIComponent(table)}`, payload);
    },
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: [ApiQueryKeys.CSM_ADMIN_AUDIT_TABLES] });
    },
  });
}
