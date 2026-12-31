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

import type { BeEntityRef, BeUserReference } from "./cases";
import type {
  BeChangeRequestCategory,
  BeChangeRequestImpact,
} from "./changeRequests";
import type { BePagination } from "./shared";

// ---------------------------------------------------------------------------
// Standard changes: the CAB-approved template catalogue and its proposals
// (`/standard-change-templates/...`, `/standard-change-proposals/...`; entity
// service `domain/standard_change.go`)
// ---------------------------------------------------------------------------

export type BeStandardChangeTemplateState = "active" | "suspended" | "retired";

export type BeStandardChangeProposalKind = "new" | "modify" | "retire";

export type BeStandardChangeProposalState = "draft" | "cab_review" | "approved" | "rejected" | "withdrawn";

export type BeStandardChangeParameterType = "text" | "textarea" | "number" | "date" | "select";

/** A change request's risk (`change_request_risk_enum`). A standard change is never `high`. */
export type BeChangeRequestRisk = "high" | "moderate" | "low";

/** One value a template leaves open; the template's text refers to it as `{{key}}`. */
export interface BeStandardChangeParameter {
  /** Lower-case letters, digits and underscores, starting with a letter (at most 50). */
  key: string;
  label: string;
  type: BeStandardChangeParameterType;
  required: boolean;
  helpText?: string | null;
  /** The choices of a select parameter, in the order shown. */
  options?: string[] | null;
}

/** What a template fixes on every change request raised from it. On a draft proposal any part may be missing. */
export interface BeStandardChangeContent {
  /** Plain text: the change request's subject. */
  subject: string | null;
  description: string | null;
  justification: string | null;
  implementationPlan: string | null;
  riskImpactAnalysis: string | null;
  backoutPlan: string | null;
  testPlan: string | null;
  category: BeChangeRequestCategory | null;
  impact: BeChangeRequestImpact | null;
  risk: BeChangeRequestRisk | null;
  rollbackDurationText: string | null;
  isPlanningVisibleToCustomers: boolean;
  customerApprovalRequired: boolean;
  customerReviewRequired: boolean;
  parameters: BeStandardChangeParameter[] | null;
}

export interface BeStandardChangeTemplateUsage {
  total: number;
  /** Not yet closed, canceled or rolled back. */
  open: number;
  closed: number;
  rolledBack: number;
  canceled: number;
  lastUsedOn: string | null;
}

/** One CAB-approved version of a template; never changed once written. */
export interface BeStandardChangeTemplateVersion extends BeStandardChangeContent {
  id: string;
  templateId: string;
  version: number;
  /** The proposal it was approved from. */
  proposal: BeEntityRef | null;
  approvedOn: string;
  approvedBy: string;
}

export interface BeStandardChangeTemplateVersionSummary {
  id: string;
  version: number;
  proposal: BeEntityRef | null;
  approvedOn: string;
  approvedBy: string;
}

export interface BeStandardChangeTemplate {
  id: string;
  /** STD number. */
  number: string;
  name: string;
  state: BeStandardChangeTemplateState;
  /**
   * The customer (account) the template belongs to: a change request is raised
   * from it only for one of this customer's projects, and its name is unique
   * among this customer's live templates. Null only on an older template whose
   * customer could not be told (it cannot be changed or used until one is set).
   */
  customer?: BeEntityRef | null;
  owner: BeUserReference | null;
  /** The version a new change request follows. */
  currentVersion: BeStandardChangeTemplateVersion | null;
  /** Raised when a change raised from it was rolled back or deviated from its plan. */
  reviewRequired: boolean;
  reviewRequiredReason: string | null;
  reviewRequiredOn: string | null;
  reviewRequiredChangeRequest: BeEntityRef | null;
  /**
   * Why, when and by whom (an email) the template was suspended; all null unless
   * it is suspended. The reason is optional, so it may be null on a suspended one.
   */
  suspendedReason: string | null;
  suspendedOn: string | null;
  suspendedBy: string | null;
  /** The modification or retirement now in draft or CAB review, if any. */
  openProposal: BeEntityRef | null;
  usage: BeStandardChangeTemplateUsage;
  createdOn: string;
  createdBy: string;
  updatedOn: string;
  updatedBy: string;
  /** On `GET /standard-change-templates/{id}` only, newest first. */
  versions?: BeStandardChangeTemplateVersionSummary[];
}

/** Body of `POST /standard-change-templates/{id}/suspend` (optional). */
export interface BeSuspendStandardChangeTemplatePayload {
  /** Why it is suspended: optional, at most 1000 characters. */
  reason?: string;
}

export interface BeSearchStandardChangeTemplatesPayload {
  /** Empty means active and suspended. */
  states?: BeStandardChangeTemplateState[];
  /** Matches the name or number, ignoring case. */
  query?: string;
  /** Narrows the list to one customer's (account's) templates. */
  accountId?: string;
  pagination: BePagination;
}

export interface BeSearchStandardChangeTemplatesResponse {
  templates: BeStandardChangeTemplate[] | null;
  total: number;
  limit: number;
  offset: number;
}

/** A closed change request a proposal cites as evidence. */
export interface BeStandardChangeEvidence {
  id: string;
  number: string;
  subject: string;
  state: string | null;
  closedOn: string | null;
  /** The change request's customer now (its project's account); null when it has none. */
  customer?: BeEntityRef | null;
}

/** One CAB member asked to decide a proposal. */
export interface BeStandardChangeProposalApprover {
  id: string;
  approver: BeUserReference | null;
  /** REQUESTED, APPROVED, REJECTED or CANCELLED. */
  state: string;
  comments: string | null;
  updatedOn: string;
  /** The caller's own REQUESTED row while the proposal is in CAB review. */
  canDecide: boolean;
}

export interface BeStandardChangeProposal extends BeStandardChangeContent {
  id: string;
  /** SCP number. */
  number: string;
  kind: BeStandardChangeProposalKind;
  state: BeStandardChangeProposalState;
  /** The template's name. */
  name: string;
  /**
   * The customer (account) the proposal is for: what a new proposal names, or
   * takes from the change request it starts from or the proposal it copies; the
   * template's for a modification or retirement. Null on a new draft that has
   * not named one yet (it cannot be submitted).
   */
  customer?: BeEntityRef | null;
  rationale: string | null;
  /** The template acted on (modify, retire), or the one an approved new proposal created. */
  template: BeEntityRef | null;
  /** The version a modification was started from. */
  baseVersion: number | null;
  /**
   * The closed change request a new proposal started from (or that a copy carried
   * over); it must be a closed change request of the proposal's customer.
   */
  sourceChangeRequest: BeEntityRef | null;
  /**
   * The proposal a new draft was copied from (`name` is its number); null or
   * absent when it was not copied. A copy keeps the copied proposal's customer.
   */
  copiedFrom?: BeEntityRef | null;
  evidence: BeStandardChangeEvidence[] | null;
  approvers: BeStandardChangeProposalApprover[] | null;
  proposedBy: BeUserReference | null;
  createdOn: string;
  updatedOn: string;
  submittedOn: string | null;
  decidedOn: string | null;
  decidedBy: BeUserReference | null;
  decisionComment: string | null;
  /** The version an approved new or modify proposal wrote. */
  resultingVersion: number | null;
  /** What the caller may do now (advisory: every action re-checks). */
  canEdit: boolean;
  canSubmit: boolean;
  canWithdraw: boolean;
}

/** `POST /standard-change-proposals`. */
export interface BeCreateStandardChangeProposalPayload {
  kind: BeStandardChangeProposalKind;
  /** modify / retire: the template. */
  templateId?: string;
  /** new: a closed change request to start from (it becomes the first evidence). */
  sourceChangeRequestId?: string;
  /** new: another proposal whose content the draft starts from. */
  copyFromProposalId?: string;
  name?: string;
  /**
   * new: the customer (account) it is for. One started from a change request
   * takes that change request's customer, a copy the copied proposal's, and a
   * modify / retire its template's: a different one is a 400.
   */
  accountId?: string;
}

/** `PATCH /standard-change-proposals/{id}`: absent fields are left as they are; the two lists replace the whole list. */
export interface BeUpdateStandardChangeProposalPayload {
  name?: string;
  /**
   * Names or changes the customer of a new draft that did not start from a
   * change request; its evidence must then be that customer's (else a 400).
   */
  accountId?: string;
  rationale?: string;
  subject?: string;
  description?: string;
  justification?: string;
  implementationPlan?: string;
  riskImpactAnalysis?: string;
  backoutPlan?: string;
  testPlan?: string;
  /** An empty string clears it (the editor's "-- Select --"). */
  category?: BeChangeRequestCategory | "";
  impact?: BeChangeRequestImpact | "";
  risk?: BeChangeRequestRisk | "";
  rollbackDurationText?: string;
  isPlanningVisibleToCustomers?: boolean;
  customerApprovalRequired?: boolean;
  customerReviewRequired?: boolean;
  parameters?: BeStandardChangeParameter[];
  evidenceChangeRequestIds?: string[];
}

export interface BeDecideStandardChangeProposalPayload {
  decision: "approved" | "rejected";
  /** Required for a rejection. */
  comment?: string;
}

export interface BeSearchStandardChangeProposalsPayload {
  states?: BeStandardChangeProposalState[];
  kinds?: BeStandardChangeProposalKind[];
  templateId?: string;
  /** Narrows the list to the proposals for one customer (account). */
  accountId?: string;
  proposedByMe?: boolean;
  /** In CAB review, with a pending approval of the caller's. */
  awaitingMyDecision?: boolean;
  query?: string;
  pagination: BePagination;
}

export interface BeStandardChangeProposalSummary {
  id: string;
  number: string;
  kind: BeStandardChangeProposalKind;
  state: BeStandardChangeProposalState;
  name: string;
  /** Null on a new draft that has not named its customer yet. */
  customer?: BeEntityRef | null;
  template: BeEntityRef | null;
  proposedBy: BeUserReference | null;
  createdOn: string;
  updatedOn: string;
  submittedOn: string | null;
  decidedOn: string | null;
}

export interface BeSearchStandardChangeProposalsResponse {
  proposals: BeStandardChangeProposalSummary[] | null;
  total: number;
  limit: number;
  offset: number;
}

/** What a change request raised from a template carries about it. */
export interface BeChangeRequestStandardChange {
  template: BeEntityRef;
  /** The template's STD number. */
  templateNumber: string;
  /** The template's customer, which is the account of this change request's project. */
  customer?: BeEntityRef | null;
  /**
   * True when the change request's project is no longer a project of the
   * template's customer (the project sync moved it to another account after the
   * change was raised). Request Approval is then refused (400
   * `standard_change_template_other_customer`).
   */
  customerMismatch?: boolean;
  versionId: string;
  version: number;
  /** The version's parameters with the values the change request was raised with. */
  parameters: Array<BeStandardChangeParameter & { value: string | null }> | null;
}
