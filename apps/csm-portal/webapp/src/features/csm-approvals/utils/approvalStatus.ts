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

import type { SemanticRole } from "@components/SemanticChip";
import type {
  ApprovalEntityType,
  ApprovalStatus,
  BannerApproval,
} from "@features/csm-approvals/types/approvalRequests";

export const APPROVAL_STATUS_LABEL: Record<ApprovalStatus, string> = {
  pending: "Pending",
  approved: "Approved",
  rejected: "Changes requested",
  cancelled: "Cancelled",
};

export const APPROVAL_ENTITY_LABEL: Record<ApprovalEntityType, string> = {
  banner: "Banner",
  announcement: "Announcement",
  announcement_update: "Announcement update",
};

/** Label and colour of the chip for a request; an approved one whose content changed reads as such. */
export function approvalChip(status: ApprovalStatus, stale: boolean): { role: SemanticRole; label: string } {
  if (status === "approved" && stale) return { role: "warning", label: "Approved, changed since" };
  switch (status) {
    case "approved":
      return { role: "success", label: APPROVAL_STATUS_LABEL.approved };
    case "rejected":
      return { role: "warning", label: APPROVAL_STATUS_LABEL.rejected };
    case "pending":
      return { role: "info", label: APPROVAL_STATUS_LABEL.pending };
    default:
      return { role: "default", label: APPROVAL_STATUS_LABEL.cancelled };
  }
}

/** The chip a banner card shows: no request yet (or a cancelled one) reads "Approval not requested". */
export function bannerApprovalChip(approval: BannerApproval | null | undefined): { role: SemanticRole; label: string } {
  if (!approval || approval.status === "cancelled") return { role: "default", label: "Approval not requested" };
  return approvalChip(approval.status, approval.stale);
}

/** A banner may be published only on an approved request whose content has not changed. */
export function isBannerPublishable(approval: BannerApproval | null | undefined): boolean {
  return approval?.status === "approved" && !approval.stale;
}

/** A request can be made when none is pending and the last approval (if any) is no longer valid. */
export function canRequestBannerApproval(approval: BannerApproval | null | undefined): boolean {
  if (!approval) return true;
  if (approval.status === "pending") return false;
  if (approval.status === "approved") return approval.stale;
  return true;
}

/** Whether `a` and `b` are the same person; emails compare ignoring case. */
export function sameEmail(a: string | null | undefined, b: string | null | undefined): boolean {
  return !!a && !!b && a.trim().toLowerCase() === b.trim().toLowerCase();
}
