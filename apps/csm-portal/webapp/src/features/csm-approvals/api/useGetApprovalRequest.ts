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

import { useQuery, type UseQueryResult } from "@tanstack/react-query";
import { useBackendApi } from "@api/backend/client";
import { ApiQueryKeys } from "@constants/apiConstants";
import type { ApprovalRequest } from "@features/csm-approvals/types/approvalRequests";

/** `GET /approval-requests/{id}`, with the entity preview. A 404 resolves to null. */
export function useGetApprovalRequest(id: string | undefined): UseQueryResult<ApprovalRequest | null, Error> {
  const api = useBackendApi();
  return useQuery<ApprovalRequest | null, Error>({
    queryKey: [ApiQueryKeys.APPROVAL_REQUEST_DETAIL, id],
    queryFn: (): Promise<ApprovalRequest | null> =>
      api.get<ApprovalRequest>(`/approval-requests/${encodeURIComponent(id ?? "")}`),
    enabled: !!id,
    staleTime: 10_000,
  });
}
