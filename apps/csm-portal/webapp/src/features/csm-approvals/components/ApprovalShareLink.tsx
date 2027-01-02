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

import { Box, Typography } from "@wso2/oxygen-ui";
import type { JSX } from "react";
import CopyableValue from "@components/CopyableValue";
import { useSearchApprovalRequests } from "@features/csm-approvals/api/useSearchApprovalRequests";
import { approvalPageLink } from "@features/csm-approvals/utils/approvalLink";
import type { ApprovalEntityType } from "@features/csm-approvals/types/approvalRequests";

interface ApprovalShareLinkProps {
  entityType: ApprovalEntityType;
  entityId: string;
  /**
   * Show the link only when nobody was emailed about the pending request, the
   * case where the requester has to pass the link on. Off shows it always.
   */
  onlyWhenNotEmailed?: boolean;
}

/**
 * The link to the entity's pending approval request, with a copy icon, for the
 * requester to paste to an approver. Renders nothing while it loads, when there
 * is no pending request, or (`onlyWhenNotEmailed`) when the approvers were emailed.
 */
export default function ApprovalShareLink({ entityType, entityId, onlyWhenNotEmailed }: ApprovalShareLinkProps): JSX.Element | null {
  const query = useSearchApprovalRequests({ entityType, entityId, status: "pending" }, 0, 1);
  const pending = query.data?.requests[0];
  if (!pending) return null;
  if (onlyWhenNotEmailed && ((pending.recipients?.length ?? 0) > 0 || (pending.ccRecipients?.length ?? 0) > 0)) return null;
  return (
    <Box>
      <Typography variant="body2" color="text.secondary" sx={{ mb: 0.5 }}>
        Approval link — paste it to an approver so they can approve or ask for changes
      </Typography>
      <CopyableValue label="approval link" value={approvalPageLink(pending.id)} />
    </Box>
  );
}
