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

/** What an approval request is for. The table is generic; these are the types the portal knows. */
export type ApprovalEntityType = "banner" | "announcement" | "announcement_update";

export type ApprovalStatus = "pending" | "approved" | "rejected" | "cancelled";

export interface ApprovalBannerPreview {
  html: string;
  visibleInCustomerPortal: boolean;
  visibleInCsmPortal: boolean;
  startsAt: string | null;
  expiresAt: string | null;
}

export interface ApprovalAnnouncementPreview {
  subject: string;
  description: string;
  /** The sample case the dry run created, when there is one. */
  dryRunCaseId?: string;
  /** Who it is sent to, in plain words: the criteria chosen and how many projects they resolve to. */
  audience?: string;
  /** For an audience of specific projects, the ones chosen; `projectsMore` counts any beyond those named. */
  projects?: { id: string; key: string }[];
  projectsMore?: number;
  /** For a follow-up (`announcement_update`), the text to post on every case; the rest describes its announcement. */
  updateContent?: string;
}

/** `GET /approval-requests/{id}` and the rows of the search. */
export interface ApprovalRequest {
  id: string;
  entityType: ApprovalEntityType;
  entityId: string;
  title: string;
  summary: string | null;
  status: ApprovalStatus;
  requestedBy: string;
  requestedByName: string | null;
  requestedOn: string;
  approvedBy: string | null;
  approvedOn: string | null;
  rejectedBy: string | null;
  rejectedOn: string | null;
  decisionNote: string | null;
  cancelledOn: string | null;
  /** Approved, but the content changed afterwards (a banner whose hash no longer matches). */
  stale: boolean;
  /** The approvers emailed (To) when the request was opened; empty when no email was sent. */
  recipients?: string[];
  /** The people the requester added to that email (Cc). */
  ccRecipients?: string[];
  /** The requester's note to the approvers, as HTML; empty when there is none. Sanitise before rendering. */
  message?: string;
  /** Detail read only: a preview of what is being approved, one of the two. */
  banner?: ApprovalBannerPreview;
  announcement?: ApprovalAnnouncementPreview;
}

export interface SearchApprovalRequestsResponse {
  requests: ApprovalRequest[];
  total: number;
  limit: number;
  offset: number;
}

/** The latest approval request of a banner, as `GET /portal-banners/manage` carries it. */
export interface BannerApproval {
  id: string;
  status: ApprovalStatus;
  approvedBy: string | null;
  approvedOn: string | null;
  stale: boolean;
  decisionNote: string | null;
}
