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

import { useSearchApprovalRequests } from "@features/csm-approvals/api/useSearchApprovalRequests";
import { isCompanyEmail } from "@features/csm-approvals/utils/approvalRecipients";
import type { ApprovalEntityType } from "@features/csm-approvals/types/approvalRequests";

const NONE: string[] = [];

/**
 * The people the requester added to the entity's latest approval request
 * email (Cc), for a banner or announcement that is sent for approval again
 * (its changes were requested, or it was unpublished). Company addresses only,
 * which is all the "Also notify" field accepts; the approvers are looked up
 * again by the backend. Empty while loading, on a failed read or when there
 * was no earlier request.
 */
export function useSavedApprovalRecipients(
  entityType: ApprovalEntityType,
  entityId: string | undefined,
  enabled: boolean,
): string[] {
  const query = useSearchApprovalRequests({ entityType, entityId }, 0, 1, { enabled: enabled && !!entityId });
  // keepPreviousData shows the last entity's rows until this one's arrive, which
  // would offer (and then email) another entity's people.
  if (query.isPlaceholderData) return NONE;
  const recipients = query.data?.requests[0]?.ccRecipients;
  if (!recipients?.length) return NONE;
  return recipients.filter(isCompanyEmail);
}
