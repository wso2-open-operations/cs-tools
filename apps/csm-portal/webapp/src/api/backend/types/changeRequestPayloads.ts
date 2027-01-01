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

import type { BeEntityRef } from "./cases";
import type {
  BeChangeRequestCategory,
  BeChangeRequestImpact,
  BeChangeRequestPriority,
  BeChangeRequestSearchView,
  BeChangeRequestState,
  BeChangeRequestType,
} from "./changeRequests";
import type { BePagination } from "./shared";

/**
 * `POST /change-requests` body (ServiceNow data source only). `subject` is
 * the only required field; every ID field (`groupId`, `assignedEngineerId`,
 * `requestedById`) is a portal UUID resolved server-side against the backing
 * data source, via the matching `/*\/search` endpoint (see `AsyncEntitySelect`
 * usages in `CreateChangeRequestPage.tsx`). `state` accepts any valid
 * lifecycle state, but the create form restricts the selectable options to
 * the pre-workflow states (new/assess/authorize), defaulting to "new", so a
 * CR can't be created already past its own approval flow.
 * `plannedStartDate`/`plannedEndDate` are `YYYY-MM-DD HH:MM:SS` strings.
 *
 * `serviceId`, `serviceOfferingId`, `configurationItemId` and `risk` are
 * deliberately not part of this type even though the backend still accepts
 * them: the change request form has no `Service`/`Service offering`/
 * `Configuration item`/`Risk` fields at all. The
 * backend contract is left untouched — only the webapp stops sending them.
 *
 * `projectId`, `deploymentIds`, `deploymentProductIds`, `category`, `comment`
 * and `workNote` mirror the real ServiceNow CR form's Customer Project /
 * Deployments / Deployment products / Category / Additional comments
 * (customer visible) / Work notes fields. Deployments and deployment products
 * are scoped to the chosen project; the backend rejects an inconsistent
 * combination with a 400 whose message the form shows verbatim. Every one is
 * optional and is omitted (arrays when empty) rather than sent blank.
 *
 * There is deliberately no `customerGroupId` and no `environmentIds`: the
 * Customer Group is derived from the project's registered contacts (read-only,
 * see {@link BeCustomerContact}) and a deployment carries its environment; the
 * backend answers a client that still sends either with a 400.
 */
export interface BeCreateChangeRequestPayload {
  /** Required, except for a change raised from a standard change template
   * ({@link standardChangeTemplateId}), whose subject the template gives: it is
   * then never sent. */
  subject?: string;
  priority?: BeChangeRequestPriority;
  impact?: BeChangeRequestImpact;
  /** Required: one of "normal" | "standard" | "emergency" (the create form
   * offers exactly these three). Drives the approval flow server-side: Normal =
   * Peer then CAB, Standard = none, Emergency = a single CAB stage. */
  type: BeChangeRequestType;
  state?: BeChangeRequestState;
  groupId?: string;
  assignedEngineerId?: string;
  requestedById?: string;
  description?: string;
  justification?: string;
  implementationPlan?: string;
  /** The deviation from the implementation plan, sent only by a clone of a change
   * request that has one. The new change request then has to fold it into its
   * implementation plan and clear it before Request Approval. */
  implementationDeviation?: string;
  riskImpactAnalysis?: string;
  backoutPlan?: string;
  testPlan?: string;
  plannedStartDate?: string;
  plannedEndDate?: string;
  /** "Additional comments (Customer visible)". */
  comment?: string;
  /** "Work notes" (internal). */
  workNote?: string;
  /** "Customer Project". */
  projectId?: string;
  /** Deployments of {@link projectId}. */
  deploymentIds?: string[];
  /** Deployment products derived from the chosen deployments. */
  deploymentProductIds?: string[];
  /** Defaults to `other` on the legacy ServiceNow form. */
  category?: BeChangeRequestCategory;
  /** "Implementation Plan visible to customers" in this portal's UI. */
  isPlanningVisibleToCustomers?: boolean;
  /** "Customer Approval" checkbox: adds a customer approval step after
   * internal approval, before scheduling. The create form always sends it
   * (`false` for an Emergency change, which proceeds without customer consent). */
  customerApprovalRequired?: boolean;
  /** "Customer Review" checkbox: adds a customer review step after Review,
   * before closing. The create form always sends it (`false` for an Emergency
   * change, which proceeds without customer consent). */
  customerReviewRequired?: boolean;
  /**
   * Raises the change request from a standard change template (type
   * `standard`). The template's current version gives the subject, the plans,
   * the risk and impact analysis, category, impact, risk, rollback duration,
   * planning visibility and the two customer boxes: none of them may be sent
   * with it (400 `change_request_standard_template_field`). A template that is
   * not active is a 409 `standard_change_template_unavailable`.
   */
  standardChangeTemplateId?: string;
  /** The template version the form showed; a template revised since is the same 409. */
  standardChangeTemplateVersionId?: string;
  /** The values of the version's parameters, by key. */
  standardChangeParameters?: Record<string, string>;
}

/**
 * `POST /change-requests/link-options` body: the lookup behind the change
 * request form's Customer Project -> Deployments -> Deployment products
 * cascade, plus the project's read-only Customer Group.
 */
export interface BeChangeRequestLinkOptionsPayload {
  /** The selected Customer Project. */
  projectId: string;
  /** Deployments chosen so far; the response derives the deployment products
   * from them. */
  deploymentIds?: string[];
}

/** One selectable deployment of the project. */
export interface BeChangeRequestDeploymentOption {
  id: string;
  name: string;
  /** Deployment type, i.e. its environment role (primary_production, staging, qa, ...). */
  type?: string;
}

/** A registered portal-user contact of a project: a member of the change request's read-only Customer Group. */
export interface BeCustomerContact {
  id: string;
  name: string;
  email?: string;
}

/** One deployment product (deployed product) that follows from the chosen deployments. */
export interface BeChangeRequestDeploymentProductOption {
  id: string;
  /** "<product> <version>". */
  name: string;
  /** The chosen deployment this product is deployed in. */
  deployment?: BeEntityRef;
}

export interface BeChangeRequestLinkOptionsResponse {
  /** The project's deployments (all of them, regardless of the chosen ones). */
  deployments: BeChangeRequestDeploymentOption[];
  /** Deployment products that follow from the chosen deployments. */
  deploymentProducts: BeChangeRequestDeploymentProductOption[];
  /** The project's registered contacts — the read-only Customer Group (name order, empty when none). */
  customerContacts?: BeCustomerContact[];
}

/** `POST /change-requests` response — the created identifiers. */
export interface BeCreateChangeRequestResponse {
  message: string;
  changeRequest: {
    id: string;
    number: string;
    createdOn: string;
    createdBy: string;
  };
}

/** `GET /attachments/limits`: the sizes entity-service enforces. */
export interface BeAttachmentLimits {
  /** Largest single attachment, in bytes. */
  maxFileBytes: number;
  /** Most inline-image bytes in one comment or description, and the largest single image. */
  maxInlineImagesTotalBytes: number;
  /** Files above this many bytes are downloaded straight from storage; 0 when direct transfers are off. */
  directTransferThresholdBytes: number;
}

/**
 * `PATCH /change-requests/{id}` body (ServiceNow data source only). At least
 * one field is required by the BE (`minProperties: 1`). `plannedStartOn` and
 * `plannedEndOn` are `YYYY-MM-DD HH:MM:SS` strings.
 *
 * `isCustomerApproved` / `isCustomerReviewed` are deliberately not modeled:
 * they ARE the customer's answer, which only the customer gives (in the
 * Customer Portal), and the backend refuses them from staff outright.
 *
 * This is a subset of what the endpoint accepts, not the whole contract: only
 * the fields the portal actually writes are modeled here. Add a field when a
 * UI starts sending it, after checking it against the published contract.
 */
export interface BePatchChangeRequestPayload {
  /** The subject. */
  title?: string;
  /** Rich-text description; `""` clears it. */
  description?: string;
  /** Rich-text justification; `""` clears it. */
  justification?: string;
  /** Rich-text "Risk and impact analysis" (read back as `impactDescription`); `""` clears it. */
  impactDescription?: string;
  impact?: BeChangeRequestImpact;
  priority?: BeChangeRequestPriority;
  /**
   * The change type. It decides the approval flow, so the backend accepts a
   * change only while the change request is New (a resend of the stored type is
   * accepted in every state). Re-typing into `emergency` must turn both customer
   * boxes off in the same request.
   */
  type?: BeChangeRequestType;
  /**
   * An internal work note, appended to the journal (never blank). It can still
   * be added once the change request has been approved, when every other field
   * is read-only (400 `change_request_approved_read_only`) except
   * `implementationDeviation` (from implement on).
   */
  workNote?: string;
  plannedStartOn?: string;
  plannedEndOn?: string;
  assignedTeamId?: string;
  /** Individual assignee (portal user UUID). Distinct from `assignedTeamId`
   * (the assignment group) — a CR can carry both, one, or neither. */
  assignedEngineerId?: string;
  requestApproval?: true;
  /**
   * Target lifecycle state, for a transition listed in the record's own
   * `legalNextStates` (see {@link BeChangeRequestDetail}). Typed open rather
   * than as `BeChangeRequestState` so a transition the backend adds can be
   * driven straight from `legalNextStates` without a frontend change.
   *
   * The New -> Assess transition is the one exception: it goes through
   * `requestApproval` instead, because that also kicks off the approval
   * request, which setting `state` alone does not.
   */
  state?: string;
  /** Backout plan. Long-form; stored and re-rendered as rich text. */
  rollbackPlan?: string;
  /** Test plan. Long-form; stored and re-rendered as rich text. */
  testPlan?: string;
  /**
   * UUID of the service-request case this change request was raised from.
   * Only settable via PATCH — `POST /change-requests` does not accept it, so
   * the link is set by a follow-up PATCH once the change request exists.
   */
  caseId?: string;

  // --- CR field parity (2026-08-20) — bypass-branch-only write keys ---
  // The regular (non-bypass) branch on `PATCH /change-requests/{id}` still
  // only accepts `plannedStartOn`/`isCustomerApproved`/`isCustomerReviewed`/
  // `requestApproval`, unchanged; every CSM engineer using this portal is a
  // bypass user, so these keys reach the backend. `priorityKey` and
  // `durationInput` are also accepted by the backend but are deliberately NOT
  // modeled here yet:
  //   - `priorityKey` has no picker in this portal yet (no metadata endpoint
  //     for the 4 SN priority choices) — left for a follow-up.
  //   - `comment`/`workNote` append journal entries; the existing CR comments
  //     feature (`useCsmChangeRequestComments`, `/change-requests/{id}/comments`)
  //     already covers that surface for one change request — the edit dialog
  //     does not duplicate it (the list's bulk edit does send them).
  //   - `durationInput` only succeeds when it exactly matches the effective
  //     planned window in whole seconds (see `CHANGES-cr-field-parity.md`
  //     §"durationInput"); building that validation is deferred rather than
  //     shipped half-right.
  /** Rich-text implementation plan; `""` clears it. */
  implementationPlan?: string;
  /** Rich-text deviation from the implementation plan; `""` clears it. Recorded in
   * implement, review and customer_review (judged on the stored state). Before that a
   * change is a 400 `change_request_deviation_not_yet`, except clearing one a clone
   * carried over while the change request is new; once it is closed, canceled or
   * rolled back a 400 `change_request_deviation_final`. Request Approval is a 400
   * `change_request_deviation_not_incorporated` while one is stored, unless the same
   * request clears it. */
  implementationDeviation?: string;
  affectedServicesText?: string;
  affectedComponentsText?: string;
  rollbackDurationText?: string;
  requestedById?: string;
  category?: BeChangeRequestCategory;
  /**
   * Customer Project / Deployments / Deployment products. The
   * backend validates them as a unit (deployments must belong to the project,
   * deployment products must be exactly those of the chosen deployments) and
   * refuses (400) any
   * change once the CR has reached `implement`, so the edit dialog sends them
   * together, and only when one of them changed.
   */
  projectId?: string;
  deploymentIds?: string[];
  deploymentProductIds?: string[];
  /** "Implementation Plan visible to customers" in this portal's UI. */
  isPlanningVisibleToCustomers?: boolean;
  /** Customer Approval checkbox. The backend refuses (400) a change once the
   * CR has reached `scheduled` or later, or is in `customer_approval`. */
  customerApprovalRequired?: boolean;
  /** Customer Review checkbox. The backend refuses (400) a change once the CR
   * has reached `customer_review`, `closed`, `rollback` or `canceled`. */
  customerReviewRequired?: boolean;
  /** The IT service and its offering (portal UUIDs: the incident form's pickers). */
  serviceId?: string;
  serviceOfferingId?: string;
  /** "Service outage / downtime" and "Communication plan" (plain text). */
  serviceOutage?: string;
  communicationPlan?: string;
  /**
   * Puts the change request on hold (`true`) or takes it off (`false`). While a
   * change request is on hold its state can't change, unless the same request
   * takes it off hold. `true` replaces the hold reason with `onHoldReason` (or
   * clears it when that is not sent); `false` always clears it.
   */
  onHold?: boolean;
  /** Why it is on hold; sent alone it edits the reason of an existing hold. */
  onHoldReason?: string;
  /**
   * A customer-visible "Additional comments" journal entry (never blank). Like
   * `workNote` it can still be added once the change request has been approved.
   */
  comment?: string;
  /**
   * ACCEPT the customer's proposed time (WSO2's answer, the previous system's "Agree"):
   * the proposal is applied to the planned window (the planned length kept) and the
   * change goes straight to Scheduled in one step. No CAB approval, no new customer
   * request: the change itself has not changed. Only `"agree"` exists (to decline a
   * proposal, Re-schedule with `state: "authorize"`: the previous system's "Disagree"), and it
   * cannot be combined with any field but the three `expected*` ones below, which
   * are REQUIRED here (`expectedCustomerUpdatedOn`) or expected (the planned
   * window: stale = 409). Staff only; never a state, so the no-Bypass rule is untouched.
   */
  confirmCustomerUpdatedDate?: "agree";
  /**
   * The customer's proposal the page is showing (`customerProposal.startOn`,
   * as received): the version check of every staff answer to it (Accept, or a
   * Re-schedule that counters or declines). Required with `confirmCustomerUpdatedDate`.
   */
  expectedCustomerUpdatedOn?: string;
  /** The planned window the page is showing (as received); a changed window is a 409, never an answer to a time its reader did not see. */
  expectedPlannedStartOn?: string;
  expectedPlannedEndOn?: string;
}

/** `PATCH /change-requests/{id}` response — the touched identifiers. */
export interface BePatchChangeRequestResponse {
  id: string;
  updatedOn?: string;
  updatedBy?: string;
}

/**
 * `field` enum accepted by a change-request search's generic `filters`
 * array — mirrors the entity-service's `changeRequestFilterFieldSet` (see
 * `change_request_filters.go`) exactly. This is separate from the
 * pre-existing named fields below (`states`/`impacts`/`closedOn`/...),
 * which stay outside this array.
 */
export type BeChangeRequestFieldFilterField =
  | "createdOn"
  | "assignmentGroupId"
  | "approval"
  | "assignedUserId"
  /** Tag names, `in` (carries any) or `notIn` (carries none); staff only. */
  | "tag"
  /** PostgreSQL only, `gte`/`lte`. */
  | "updatedOn"
  | "plannedStartOn"
  | "plannedEndOn"
  /** PostgreSQL only, `in`: change types (standard, normal, ...). */
  | "type";

/** `op` enum accepted by a change-request search's generic `filters` array
 * — mirrors `changeRequestFilterOpSet` in `change_request_filters.go`.
 * Field/op compatibility is enforced only on the backend. */
export type BeChangeRequestFieldFilterOp = "gte" | "lte" | "in" | "eq" | "notIn";

/** One entry in a change-request search's generic `filters` array. */
export interface BeChangeRequestFieldFilter {
  field: BeChangeRequestFieldFilterField;
  op: BeChangeRequestFieldFilterOp;
  values?: string[];
}

export interface BeChangeRequestSearchPayload {
  filters?: {
    projectIds?: string[];
    searchQuery?: string;
    states?: BeChangeRequestState[];
    impacts?: BeChangeRequestImpact[];
    closedStartDate?: string;
    closedEndDate?: string;
    /**
     * A single change request number (e.g. "CHG0038721"); matches exactly.
     * Routed as a first-class filter rather than through the free-text
     * searchQuery scan.
     */
    number?: string;
    /**
     * The generic field/op/values filter array (see
     * {@link BeChangeRequestFieldFilter}) — additive alongside the named
     * fields above. Only the SRE Team control (`assignmentGroupId`/`"in"`)
     * populates this today.
     */
    filters?: BeChangeRequestFieldFilter[];
    /** OR groups (PostgreSQL only): each branch's filters ANDed, branches OR'd. */
    anyOf?: Array<{ filters: Array<{ field: string; op: "in"; values: string[] }> }>;
  };
  sortBy?: {
    /** `plannedStartOn` / `plannedEndOn`: PostgreSQL only. */
    field?: "createdOn" | "updatedOn" | "plannedStartOn" | "plannedEndOn";
    order?: "asc" | "desc";
  };
  pagination?: BePagination;
  /**
   * Skip counting every matching record: the response's `total` is then -1 and
   * only the requested page is read. For callers that never show a total
   * (the quick-nav palette lists a handful of hits). Needs an entity service
   * that declares the field; it rejects unknown request fields.
   */
  skipTotal?: boolean;
}

/** Note: the CR search response carries no `hasMore` (unlike the other searches). */
export interface BeChangeRequestSearchResponse {
  changeRequests: BeChangeRequestSearchView[];
  total: number;
  limit: number;
  offset: number;
}
