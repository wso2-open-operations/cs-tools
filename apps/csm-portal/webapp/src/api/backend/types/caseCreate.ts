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

import type { BeEngagementPaymentType, BeEngagementType } from "./caseUpdates";
import type { BeCaseIssueType, BeCaseSeverity } from "./cases";

export interface BeCaseCreatePayload {
  /** Standard support case. */
  type: "case";
  projectId: string;
  deploymentId: string;
  deployedProductId: string;
  subject: string;
  description: string;
  severity: BeCaseSeverity;
  issueType: BeCaseIssueType;
  /**
   * UUID of the closed case this one is related to. The data source only
   * accepts this for a case closed within the last 60 days — otherwise it
   * rejects the create with a "related case too old" error.
   */
  relatedCaseId?: string;
  /**
   * People to notify about the case, as emails. Send emails for every entry
   * (works for contacts with no linked user); every entry must be an email or
   * every entry a user id, never mixed. Registered project contacts are always
   * eligible, and an internal-user caller may also add internal users; any
   * ineligible entry rejects the whole create with a 400. Omit (or send empty)
   * for no watchers.
   */
  watchList?: string[];
}

/** A single answered catalog-item variable in a service-request create. */
export interface BeCaseVariable {
  /** Variable (question) id, as returned by the catalog-item variables endpoint. */
  id: string;
  /** The engineer's answer for this variable. */
  value: string;
}

/**
 * Catalog-based service request (`type: "service_request"`). ServiceNow-only:
 * the catalog/catalog-item come from `POST /catalogs/search` (filtered by the
 * deployed product) and the variables from the catalog-item variables endpoint.
 */
export interface BeServiceRequestCreatePayload {
  type: "service_request";
  projectId: string;
  deploymentId: string;
  deployedProductId: string;
  catalogId: string;
  catalogItemId: string;
  variables: BeCaseVariable[];
  /**
   * The service request's internal severity (`critical`, `high`, `medium` or
   * `low`; `catastrophic` is rejected). Omit to let the server apply its
   * configured default: the form leaves it out unless the engineer picks one.
   */
  severity?: BeCaseSeverity;
  /**
   * UUID of the case this service request is linked to as its parent, when
   * created from a case's "Create service request" action. Mirrors
   * {@link BeCaseCreatePayload.relatedCaseId}, but for a service request the
   * link is to the (typically still-open) originating case rather than a
   * closed case within a reopen window.
   */
  relatedCaseId?: string;
  /** Watchers as emails; same rules as {@link BeCaseCreatePayload.watchList}. */
  watchList?: string[];
}

/**
 * Security report analysis (`type: "security_report_analysis"`). ServiceNow-only;
 * requires a subject, a description and at least one report file. The file bytes
 * are not part of the request: they are uploaded first as drafts of the project
 * and named in `attachmentIds`, which the backend links to the report it creates
 * and refuses the request without (see `CreateSecurityReportPage.tsx`).
 */
export interface BeSecurityReportCreatePayload {
  type: "security_report_analysis";
  projectId: string;
  deploymentId: string;
  deployedProductId: string;
  subject: string;
  description: string;
  /** Files already uploaded as drafts of `projectId`; at least one is required. */
  attachmentIds: string[];
  /** Watchers as emails; same rules as {@link BeCaseCreatePayload.watchList}. */
  watchList?: string[];
}

/**
 * Engagement (`type: "engagement"`). ServiceNow-only; no severity/issueType —
 * engagements aren't triaged like support cases.
 */
export interface BeEngagementCreatePayload {
  type: "engagement";
  projectId: string;
  deploymentId: string;
  deployedProductId: string;
  subject: string;
  description: string;
  engagementType: BeEngagementType;
  engagementPaymentType: BeEngagementPaymentType;
  /** Watchers as emails; same rules as {@link BeCaseCreatePayload.watchList}. */
  watchList?: string[];
}

/**
 * Announcement (`type: "announcement"`). A broadcast, not a worked case — no
 * severity/issueType/deployment/deployedProduct/attachments. Always created
 * against a single project; a multi-project announcement is fanned out into
 * one create call per project by the caller (see
 * `CsmAnnouncementCreatePage.tsx`), not expressed as one payload with a
 * target list.
 */
export interface BeAnnouncementCreatePayload {
  type: "announcement";
  projectId: string;
  subject: string;
  description: string;
  /** Decides the case's default email audience on the backend: SECURITY_CONTACT project-role contacts when true, PORTAL_USER contacts otherwise. */
  isSecurityAnnouncement: boolean;
}

/**
 * Any body accepted by `POST /cases`: a standard support case, a catalog
 * service request, a security report analysis, an engagement, or an
 * announcement.
 */
export type BeCaseCreateBody =
  | BeCaseCreatePayload
  | BeServiceRequestCreatePayload
  | BeSecurityReportCreatePayload
  | BeEngagementCreatePayload
  | BeAnnouncementCreatePayload;

/** The case summary embedded in the `POST /cases` success envelope. */
export interface BeCreatedCase {
  id: string;
  internalId?: string;
  number?: string;
  createdBy?: string;
  createdOn?: string;
  state?: string;
}

/** `POST /cases` response: a message plus the created case. */
export interface BeCaseCreateResponse {
  message?: string;
  case: BeCreatedCase;
}
