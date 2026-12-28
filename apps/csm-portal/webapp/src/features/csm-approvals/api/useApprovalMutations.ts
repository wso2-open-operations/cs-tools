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

import { useMutation, useQueryClient, type QueryClient, type UseMutationResult } from "@tanstack/react-query";
import { useBackendApi } from "@api/backend/client";
import { ApiQueryKeys } from "@constants/apiConstants";
import type { ApprovalRequest } from "@features/csm-approvals/types/approvalRequests";

/** A decision changes the list, the request itself, the banners' chips and an announcement's own state. */
function refreshApprovals(queryClient: QueryClient, id: string): void {
  void queryClient.invalidateQueries({ queryKey: [ApiQueryKeys.APPROVAL_REQUESTS_SEARCH] });
  void queryClient.invalidateQueries({ queryKey: [ApiQueryKeys.APPROVAL_REQUEST_DETAIL, id] });
  void queryClient.invalidateQueries({ queryKey: ["admin", "portal-banners"] });
  void queryClient.invalidateQueries({ queryKey: [ApiQueryKeys.ANNOUNCEMENT_REQUESTS_SEARCH] });
  void queryClient.invalidateQueries({ queryKey: [ApiQueryKeys.ANNOUNCEMENT_REQUEST_DETAIL] });
}

/** `POST /approval-requests/{id}/approve` with an optional note. */
export function useApproveApprovalRequest(): UseMutationResult<ApprovalRequest, Error, { id: string; note?: string }> {
  const api = useBackendApi();
  const queryClient = useQueryClient();
  return useMutation<ApprovalRequest, Error, { id: string; note?: string }>({
    mutationFn: ({ id, note }) =>
      api.post<{ note?: string }, ApprovalRequest>(`/approval-requests/${encodeURIComponent(id)}/approve`, {
        ...(note?.trim() ? { note: note.trim() } : {}),
      }),
    onSuccess: (_result, { id }) => refreshApprovals(queryClient, id),
  });
}

/** `POST /approval-requests/{id}/reject`; the note is required. */
export function useRejectApprovalRequest(): UseMutationResult<ApprovalRequest, Error, { id: string; note: string }> {
  const api = useBackendApi();
  const queryClient = useQueryClient();
  return useMutation<ApprovalRequest, Error, { id: string; note: string }>({
    mutationFn: ({ id, note }) =>
      api.post<{ note: string }, ApprovalRequest>(`/approval-requests/${encodeURIComponent(id)}/reject`, {
        note: note.trim(),
      }),
    onSuccess: (_result, { id }) => refreshApprovals(queryClient, id),
  });
}

/** `POST /approval-requests/{id}/cancel`; only the requester may. */
export function useCancelApprovalRequest(): UseMutationResult<ApprovalRequest, Error, { id: string }> {
  const api = useBackendApi();
  const queryClient = useQueryClient();
  return useMutation<ApprovalRequest, Error, { id: string }>({
    mutationFn: ({ id }) => api.postEmpty<ApprovalRequest>(`/approval-requests/${encodeURIComponent(id)}/cancel`),
    onSuccess: (_result, { id }) => refreshApprovals(queryClient, id),
  });
}

/** `POST /approval-requests` for a banner. The BFF resolves who to email. */
export function useRequestBannerApproval(): UseMutationResult<
  ApprovalRequest,
  Error,
  { bannerId: string; title?: string; extraRecipients?: string[] }
> {
  const api = useBackendApi();
  const queryClient = useQueryClient();
  return useMutation<ApprovalRequest, Error, { bannerId: string; title?: string; extraRecipients?: string[] }>({
    mutationFn: ({ bannerId, title, extraRecipients }) =>
      api.post<
        { entityType: "banner"; entityId: string; title?: string; extraRecipients?: string[] },
        ApprovalRequest
      >("/approval-requests", {
        entityType: "banner",
        entityId: bannerId,
        ...(title?.trim() ? { title: title.trim() } : {}),
        ...(extraRecipients?.length ? { extraRecipients } : {}),
      }),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["admin", "portal-banners"] });
      void queryClient.invalidateQueries({ queryKey: [ApiQueryKeys.APPROVAL_REQUESTS_SEARCH] });
    },
  });
}
