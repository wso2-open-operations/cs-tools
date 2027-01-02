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

import { keepPreviousData, useQuery, type UseQueryResult } from "@tanstack/react-query";
import { useBackendApi } from "@api/backend/client";
import { ApiQueryKeys } from "@constants/apiConstants";
import type {
  ApprovalEntityType,
  ApprovalStatus,
  SearchApprovalRequestsResponse,
} from "@features/csm-approvals/types/approvalRequests";

export interface ApprovalRequestFilters {
  status?: ApprovalStatus;
  entityType?: ApprovalEntityType;
  entityId?: string;
}

const EMPTY: SearchApprovalRequestsResponse = { requests: [], total: 0, limit: 0, offset: 0 };

/** `GET /approval-requests?status=&entityType=&entityId=&limit=&offset=`, newest first. */
export function useSearchApprovalRequests(
  filters: ApprovalRequestFilters,
  page: number,
  pageSize: number,
  options: { enabled?: boolean } = {},
): UseQueryResult<SearchApprovalRequestsResponse, Error> {
  const api = useBackendApi();
  return useQuery<SearchApprovalRequestsResponse, Error>({
    queryKey: [
      ApiQueryKeys.APPROVAL_REQUESTS_SEARCH,
      filters.status ?? "",
      filters.entityType ?? "",
      filters.entityId ?? "",
      page,
      pageSize,
    ],
    queryFn: async (): Promise<SearchApprovalRequestsResponse> => {
      const params = new URLSearchParams();
      if (filters.status) params.set("status", filters.status);
      if (filters.entityType) params.set("entityType", filters.entityType);
      if (filters.entityId) params.set("entityId", filters.entityId);
      params.set("limit", String(pageSize));
      params.set("offset", String(page * pageSize));
      return (await api.get<SearchApprovalRequestsResponse>(`/approval-requests?${params.toString()}`)) ?? EMPTY;
    },
    placeholderData: keepPreviousData,
    staleTime: 10_000,
    enabled: options.enabled ?? true,
  });
}
