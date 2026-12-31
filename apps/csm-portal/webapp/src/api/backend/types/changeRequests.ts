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

import type { BeEntityRef, BeTag } from "./cases";
import type { BeCustomerContact } from "./changeRequestPayloads";
import type { BeChangeRequestStandardChange } from "./standardChanges";

// ---------------------------------------------------------------------------
// Change requests (managed-cloud; ServiceNow data source only)
// ---------------------------------------------------------------------------

export type BeChangeRequestState =
  | "new"
  | "assess"
  | "authorize"
  | "customer_approval"
  | "scheduled"
  | "implement"
  | "review"
  | "customer_review"
  | "rollback"
  | "closed"
  | "canceled";

export type BeChangeRequestImpact = "high" | "medium" | "low";

export type BeChangeRequestType =
  | "standard"
  | "normal"
  | "emergency"
  | "model"
  | "site_reliability_ops"
  | "azure";

export type BeChangeRequestPriority = "critical" | "high" | "moderate" | "low";

/**
 * Change-request `category` as accepted by `POST /change-requests` (the
 * ServiceNow `category` choice list). The legacy ServiceNow form defaults it
 * to `other`.
 */
export type BeChangeRequestCategory =
  | "hardware"
  | "software"
  | "service"
  | "system_software"
  | "applications_software"
  | "network"
  | "telecom"
  | "documentation"
  | "other"
  | "regular_release_cloud"
  | "hotfix_release_cloud"
  | "devops"
  | "cloud_computing";

/** List-item / shared shape for a change request (`POST /change-requests/search`). */
export interface BeChangeRequestSearchView {
  id: string;
  number?: string;
  subject?: string | null;
  description?: string | null;
  project?: BeEntityRef;
  case?: BeEntityRef | null;
  deployment?: BeEntityRef | null;
  deployedProduct?: BeEntityRef | null;
  product?: BeEntityRef | null;
  assignedEngineer?: BeEntityRef | null;
  assignedTeam?: BeEntityRef | null;
  plannedStartOn?: string | null;
  plannedEndOn?: string | null;
  duration?: string | null;
  impact?: string | null;
  state?: string | null;
  type?: string | null;
  createdOn?: string;
  updatedOn?: string;
}

/** `GET /change-requests/{id}` — the search view plus the heavy plan fields. */
export interface BeChangeRequestDetail extends BeChangeRequestSearchView {
  createdBy?: string;
  justification?: string | null;
  impactDescription?: string | null;
  serviceOutage?: string | null;
  communicationPlan?: string | null;
  rollbackPlan?: string | null;
  testPlan?: string | null;
  hasCustomerApproved?: boolean;
  hasCustomerReviewed?: boolean;
  /**
   * The two ServiceNow-style creation checkboxes. `customerApprovalRequired`
   * adds a `customer_approval` step after internal (CAB/Standard)
   * approval and before `scheduled`; `customerReviewRequired` adds a
   * `customer_review` step after `review` and before `closed`. Distinct from
   * `hasCustomerApproved` / `hasCustomerReviewed`, which are the customer's
   * confirmation outcome. Optional so a response from a backend that
   * predates them still type-checks; absent is treated as `false`. An Emergency
   * change acts without customer consent: both are `false` on it (a change of
   * that type raised before the rule can still carry one set).
   */
  customerApprovalRequired?: boolean;
  customerReviewRequired?: boolean;
  approvedBy?: BeEntityRef | null;
  approvedOn?: string | null;
  /**
   * Backend-supplied legal transitions out of the CR's current state, mirroring
   * `nextStates` on a case (`CaseActionBar.tsx`) — render one action per entry
   * rather than hardcoding a `state === 'new'` check. Deliberately typed as an
   * open `string[]`, not `BeChangeRequestState[]`: `ChangeRequestActionBar`
   * renders an entry it has no curated config for via a generic fallback, so a
   * transition added on the backend needs no frontend change to appear.
   */
  legalNextStates?: string[] | null;

  // --- CR field parity (2026-08-20) -----------------------------------
  // 20 keys the ServiceNow layer newly exposes on `GET /change-requests/{id}`
  // (and therefore also the PATCH receipt, which returns the same mapper).
  // Deliberately absent from the search/list view — the summary mapper was
  // left untouched so the list endpoint pays nothing for them.
  //
  // `priority`/`category` are read-only here on purpose: the live
  // ServiceNow CR form has no fine-grained Priority control the portal
  // should offer, and `category`/`categoryKey` must never get an editable
  // control (see `notes/2026-08-19-sn-prod-cr-form-spec.md` in the planning
  // repo) — confirmed multiple times across this workstream's decisions.

  /** Rich-text implementation plan. Also present (write-only) on
   * {@link BeCreateChangeRequestPayload}; this is the read-back. */
  implementationPlan?: string | null;
  /** Rich-text "Deviation from the implementation plan": what the implementation or
   * the review actually did differently from `implementationPlan`. Unlike the plan it
   * is written after the approval: in implement, review and customer_review, final
   * once the change request is closed, canceled or rolled back. A clone copies it,
   * and the clone must fold it into its plan and clear it before Request Approval.
   * Internal (the backend never returns it to a customer); absent or null when the
   * backing data source has no such field. */
  implementationDeviation?: string | null;
  /** On the PostgreSQL data source the stored value in lower case: critical, high,
   * moderate or low, or planning on a change request migrated from the previous system
   * (no create or PATCH sets it). The data source that talks to the previous system
   * directly sends critical, high, moderate or low, or that system's own label for any
   * other choice. Shown through `changeRequestChoiceLabel`; the edit form reads it
   * through `changeRequestPriorityValue`. */
  priority?: string | null;
  /** The `category` enum value (`other`, `devops`, ...) as the Postgres data
   * source returns it, or an `{ id, label }` ref as the ServiceNow-backed
   * response did — read both through `changeRequestCategoryValue` /
   * `changeRequestCategoryLabel`. Writable through
   * {@link BeCreateChangeRequestPayload} / {@link BePatchChangeRequestPayload}
   * `category`. */
  category?: string | { id: string; label?: string; name?: string } | null;
  requestedBy?: BeEntityRef | null;

  /** Real SRE content the ServiceNow layer previously never surfaced. */
  affectedServicesText?: string | null;
  affectedComponentsText?: string | null;
  /** Free-form; e.g. `"10 mins"`. Parsing into a structured duration, if
   * ever needed, is CSM policy, not something ServiceNow enforces. */
  rollbackDurationText?: string | null;
  deploymentProducts?: BeEntityRef[] | null;
  /**
   * The change request's "Customer Group": the REGISTERED portal-user contacts
   * of its Customer Project, derived live by the backend and READ-ONLY (never
   * picked or sent back). Always an array on the PostgreSQL data source (empty
   * without a project or without registered contacts); absent on other data
   * sources. They are the customer's approvers at Customer Approval / Review.
   */
  customerContacts?: BeCustomerContact[] | null;

  /**
   * Read-through only — no write path is exposed anywhere in the stack for
   * this group (see `CHANGES-cr-field-parity.md`'s "group C2"). Do not add
   * editable controls for these without first adding the write support at
   * every lower layer.
   *
   * On the PostgreSQL data source the stored value in lower case
   * (`changeRequestType`: infra or general; `likelihood`: low, medium or high);
   * the data source that talks to the previous system directly sends that
   * system's own label. Shown through `changeRequestChoiceLabel`.
   */
  changeRequestType?: string | null;
  likelihood?: string | null;
  /**
   * "Implementation Plan visible to customers" in this portal's UI. Writable
   * on both {@link BeCreateChangeRequestPayload} and
   * {@link BePatchChangeRequestPayload} — unlike `changeRequestType`/
   * `likelihood` above, this one has a write path all the way down.
   */
  isPlanningVisibleToCustomers?: boolean;
  /**
   * WSO2's answer to the customer's proposed time (the confirmation of the proposed
   * date, entity-service `change_request.customer_updated_date_confirmation`):
   * `"agree"` or `"disagree"`, absent while
   * nothing was answered. Read-through; the answer is given by the two actions
   * of {@link BePatchChangeRequestPayload} (`confirmCustomerUpdatedDate`, or a
   * Re-schedule that names a time), never by writing this field.
   */
  confirmCustomerUpdatedDate?: string | null;
  /** The customer's proposed planned START (the proposed date, entity-service `change_request.customer_updated_on`), when there is one. */
  customerUpdatedOn?: string | null;
  /**
   * The conversation about a time the customer proposed, derived by the backend
   * from `customerUpdatedOn` and the answer: omitted when nobody proposed
   * anything. `answer: "pending"` is the one that needs WSO2 (see
   * {@link BeChangeRequestCustomerProposal}).
   */
  customerProposal?: BeChangeRequestCustomerProposal | null;
  /** On hold: a change that is on hold cannot change state, Accept proposed time included. */
  onHold?: boolean | null;
  /** Why it is on hold; `null` while it is not. */
  onHoldReason?: string | null;
  /** `read_only` in the ServiceNow dictionary — inherently read-only. */
  labels?: string[] | null;
  /**
   * The tags attached to the change request — the same shape as a case's
   * {@link BeCaseView.tags}, and managed through the same case tag routes
   * (`POST /cases/{id}/tags`, `DELETE /cases/{id}/tags/{tagId}`, which take a
   * work item id; `useAddCaseTag` / `useRemoveCaseTag` with this detail's
   * query key). An array (empty when none) on the PostgreSQL data source;
   * null/absent when the backend did not load them (another data source).
   */
  tags?: BeTag[] | null;
  deployments?: BeEntityRef[] | null;

  /** System-maintained, `read_only` in the ServiceNow dictionary. */
  workStart?: string | null;
  workEnd?: string | null;
  gitReference?: string | null;
  /** The standard change template this change request was raised from (staff
   * only; absent on one not raised from a template, and on another data source).
   * What the template specifies cannot be edited (400
   * `change_request_standard_template_field`). */
  standardChange?: BeChangeRequestStandardChange | null;
}

/**
 * Where the conversation about a customer's proposed time stands. Only
 * `pending` is actionable by WSO2: the customer proposed a time (their own
 * answer is outstanding too: the change stays in Customer Approval) and nobody
 * at WSO2 has answered it. `agreed` / `disagreed` are WSO2's answers; `unanswered`
 * is a proposal the change moved on without (the customer approved the planned
 * time anyway, or a user of the previous system changed the date): history, no action.
 */
export type BeCustomerProposalAnswer = "pending" | "agreed" | "disagreed" | "unanswered";

/**
 * A time the customer proposed, as `GET /change-requests/{id}` derives it from
 * the proposed date and its confirmation (`customer_updated_on` /
 * `customer_updated_date_confirmation`, no extra table or column): the proposal
 * waits in Customer Approval, the planned window stays what WSO2 planned until
 * WSO2 answers.
 */
export interface BeChangeRequestCustomerProposal {
  /** The proposed planned START, RFC 3339 (the customer proposes a start and keeps the planned length). */
  startOn: string;
  /** The proposed END (start + the planned length); present only while `answer` is `pending`. */
  endOn?: string | null;
  answer: BeCustomerProposalAnswer | string;
  /**
   * Whether the backend can name the proposer (present only while `answer` is `pending`): `true` while
   * the customer's proposal recorded its proposer, the record is about the stored time and that person is
   * still a registered contact of the project (a later staff edit does not change it; a plain Re-schedule or
   * re-entering Customer Approval starts a new round and voids it; a time stored with no record -- before the
   * record existed, or written later by another writer on a change request that has had no proposal since it
   * entered Customer Approval -- is judged by the change request's last writer when that is a registered
   * contact, and since entity-service migration 0250 a later write by anyone else records that contact as its
   * proposer first when they have a user record); `false` when it is not knowable -- a date a WSO2 user wrote
   * in the previous system, one left over from an older cycle, one whose contact has left the project, or a
   * sync rewrite. The page must then say the proposer is not recorded rather than guess. Absent on a backend
   * that predates it: the page falls back to whether a name or an email came with it.
   */
  proposerRecorded?: boolean | null;
  /** Who proposed it and when: only while `pending` and `proposerRecorded` is true (never an empty guess). */
  proposedByName?: string | null;
  proposedByEmail?: string | null;
  proposedOn?: string | null;
  /**
   * Whether "Accept proposed time" would be accepted right now, while `pending`; when it would not,
   * `acceptBlockedReason` says why in the words of the refusal the PATCH would give (the proposed
   * start has passed, the change is on hold, the planned window has no length to keep). The server
   * stays the authority: every act re-checks under the row lock.
   */
  canAccept?: boolean | null;
  acceptBlockedReason?: string | null;
}

/** An approval stage seen on a change request, e.g. Assess, Authorize. */
export type BeChangeRequestApprovalStage = "Assess" | "Authorize" | "Customer Approval";

// Stage names are an open, backend-owned string (`BeChangeRequestApproval.stage`):
// beyond the above, the Peer / CAB stages may arrive as "Peer Approval" or
// "CAB Approval". An Emergency change has a single CAB stage; "ECAB Approval" /
// "Emergency CAB" only remain on Emergency changes raised before ECAB was retired,
// and are still tolerated (and shown as "ECAB Approval"). Labelled by
// `approvalStageLabel` in `changeRequests.ts`.

/** Who a change-request approval stage is assigned to. */
export type BeChangeRequestApproverType = "STATIC_GROUP" | "DYNAMIC_CONTACT";

/**
 * An individual approver's response within an approval stage
 * (`GET /change-requests/{id}/approvals`). `status` is an open, backend-passthrough
 * string (seen live: `APPROVED`, `NOT_REQUIRED`, `REQUESTED`; also possible:
 * `REJECTED`, `CANCELLED`, `NO_CONSENSUS`, or an unrecognized value) — the backend
 * does not validate/whitelist it, so render with a fallback rather than a closed union.
 */
export interface BeChangeRequestApprover {
  id: string;
  name?: string | null;
  status: string;
  createdOn?: string | null;
  respondedOn?: string | null;
  comments?: string | null;
  /**
   * Set by the backend (Postgres source): true only on the caller's own
   * REQUESTED row, and only when they may decide it (not the creator, not an
   * external user on an internal stage, and the change request is still in the
   * state the row's stage belongs to -- a REQUESTED row of a stage the change
   * has moved past is `false`). `false` makes the UI disable Approve/Reject for
   * that row; absent (ServiceNow source / older backend) means "unknown", and
   * the UI falls back to its own creator check plus the backend's 403 / 409.
   */
  canDecide?: boolean;
}

/**
 * The group an approval stage is assigned to (`assignmentGroup` on
 * {@link BeChangeRequestApproval}); its `id` opens `GET /groups/{id}`.
 */
export interface BeChangeRequestApprovalGroup {
  id: string;
  name: string;
}

/** One approval stage on a change request, with its individual approvers. */
export interface BeChangeRequestApproval {
  stage: string;
  approverType: BeChangeRequestApproverType | string;
  approverName?: string | null;
  /**
   * The group this stage was provisioned from (PostgreSQL data source), so its
   * members can be listed. `null`/absent for the Customer Approval / Customer
   * Review stages -- their approvers are the project's registered contacts
   * (`BeChangeRequestDetail.customerContacts`), not a group -- and on the
   * ServiceNow data source.
   */
  assignmentGroup?: BeChangeRequestApprovalGroup | null;
  status: string;
  approvers: BeChangeRequestApprover[];
}

/** `GET /change-requests/{id}/approvals` response. */
export interface BeChangeRequestApprovalsView {
  approvals: BeChangeRequestApproval[];
}

/** Caller's decision on their own pending change-request approval. */
export type BeChangeRequestApprovalDecision = "approved" | "rejected";

/** `POST /change-requests/{id}/approvals/decision` request body. */
export interface BeChangeRequestApprovalDecisionPayload {
  decision: BeChangeRequestApprovalDecision;
}

/** `POST /change-requests/{id}/approvals/decision` response. */
export interface BeChangeRequestApprovalDecisionResponse {
  id: string;
  state: string;
}
