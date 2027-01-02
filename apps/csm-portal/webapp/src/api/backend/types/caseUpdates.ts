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

import type {
  BeAssignedEngineerRef,
  BeCaseCause,
  BeCaseIssueType,
  BeCaseNumberRef,
  BeCaseResolutionCode,
  BeCaseSeverity,
  BeCaseState,
  BeCaseWorkState,
  BeEntityRef,
  BeUserReference,
} from "./cases";

/**
 * Fields never allowed alongside another `PATCH /cases/{id}` variant — the
 * exactly-one-field contract. Every discriminated-union member below spreads
 * this (minus its own field) so a new variant only has to add its field name
 * here once, instead of updating every sibling variant by hand.
 */
interface BeCaseUpdateNever {
  state?: never;
  severity?: never;
  type?: never;
  engagementType?: never;
  engagementPaymentType?: never;
  workState?: never;
  assigneeEmail?: never;
  watchList?: never;
  addWatchers?: never;
  removeWatchers?: never;
  parentId?: never;
  subject?: never;
  description?: never;
  deploymentId?: never;
  deployedProductId?: never;
  relatedCaseId?: never;
  autocloseHoldUntil?: never;
  bestCaseFixEta?: never;
  mostLikelyFixEta?: never;
  worstCaseFixEta?: never;
  addPublicComment?: never;
  product?: never;
  publicTicket?: never;
  acknowledge?: never;
  workaroundProvided?: never;
}

/**
 * Request body for `PATCH /cases/{id}` (mirrors the entity `UpdateCaseRequest`).
 * **Exactly one** of `state` / `severity` / `type` (+ `engagementType` and
 * `engagementPaymentType` when `type` is `"engagement"`) / `workState` / `assigneeEmail` / `watchList` /
 * `parentId` / `subject` / `description` / `deploymentId` /
 * `deployedProductId` / `relatedCaseId` / `autocloseHoldUntil` / the combined
 * fix-ETA variant (below) is sent per call — the backend rejects zero or more
 * than one. Encoded as a discriminated union (each variant carries every
 * other field as `never`, via {@link BeCaseUpdateNever}) so the
 * exactly-one-field contract is enforced at compile time, not just in docs.
 * `assigneeEmail`, `watchList`, `parentId`, and `autocloseHoldUntil` are
 * supported **only** for the ServiceNow data source. `workState` is only
 * accepted while the case is `work_in_progress`.
 */
export type BeCaseUpdatePayload =
  | (Omit<BeCaseUpdateNever, "state"> & {
      state: BeCaseState;
      /** Post Resolution Activity — only meaningful (and only accepted by the backend) alongside `state: "closed"` or `"solution_proposed"`. */
      resolutionCode?: BeCaseResolutionCode;
      cause?: BeCaseCause;
      closeNotes?: string;
      /**
       * Optional free-text note on why a closed case is being reopened.
       * Only meaningful when the case's current state is `closed` and the
       * caller holds the admin role — every other caller gets a 403 for that
       * transition regardless of this field. Write-only: never returned by
       * this or any other endpoint, and never shown anywhere in the portal.
       */
      reopenReason?: string;
    })
  | (Omit<BeCaseUpdateNever, "severity"> & { severity: BeCaseSeverity })
  /**
   * Case type transfer into `case` — converts the case to a plain support
   * case. `severity` and `issueType` are both required in the *same* call:
   * the backend selects the concrete case type from the severity and stores
   * the issue type on the resulting record, and it rejects a transfer that
   * omits either. Only `case` and `engagement` are wired up in the UI today;
   * see `features/csm-cases/utils/caseTypeTransfer.ts` for the full 4-type
   * proposal this is scoped down from.
   */
  | (Omit<BeCaseUpdateNever, "type" | "severity" | "issueType"> & {
      type: "case";
      severity: BeCaseSeverity;
      issueType: BeCaseIssueType;
    })
  /** Case type transfer into `engagement` — `engagementType` and
   * `engagementPaymentType` are both required alongside `type` in the same
   * call, mirroring the create payload's own requirement for this type (same
   * `BeEngagementType` / `BeEngagementPaymentType` string enums as
   * {@link BeEngagementCreatePayload}, not raw ServiceNow choice-list
   * integers — that translation is a backend concern). */
  | (Omit<BeCaseUpdateNever, "type" | "engagementType" | "engagementPaymentType"> & {
      type: "engagement";
      engagementType: BeEngagementType;
      engagementPaymentType: BeEngagementPaymentType;
    })
  /** Case type transfer into `service_request` — the target catalog item and a
   * non-empty set of answers to its questions are required in the same call.
   * The backend rejects a service request with no variable values, exactly as
   * it does at create time. */
  | (Omit<BeCaseUpdateNever, "type" | "catalogId" | "catalogItemId" | "variables"> & {
      type: "service_request";
      catalogId: string;
      catalogItemId: string;
      variables: { id: string; value: string }[];
    })
  /** Case type transfer into `security_report_analysis` — carries no companion
   * fields of its own. */
  | (Omit<BeCaseUpdateNever, "type"> & { type: "security_report_analysis" })
  /** Work sub-state toggle (`ongoing` / `paused`) for an in-progress case. */
  | (Omit<BeCaseUpdateNever, "workState"> & { workState: BeCaseWorkState })
  /**
   * Email of the engineer to assign (ServiceNow only). `null` clears the
   * assignee instead of assigning one — distinct from omitting the field,
   * which the backend rejects as an empty update.
   */
  | (Omit<BeCaseUpdateNever, "assigneeEmail"> & { assigneeEmail: string | null })
  /**
   * Full replacement watch list, as platform user UUIDs — not a delta, and
   * not emails: the backend resolves each id to whatever identifier the
   * backing data source's own payload declares. Cannot be empty: the request
   * shape can't distinguish an empty list from an absent field, so `[]` is
   * rejected as an empty update (an incident's watch list *can* be cleared —
   * see {@link BeUpdateIncidentPayload}).
   */
  | (Omit<BeCaseUpdateNever, "watchList"> & { watchList: string[] })
  /**
   * Add one or more users to the watch list (platform user UUIDs), applied by
   * the backend against the list stored at that moment — unlike `watchList`,
   * it cannot drop a watcher someone else added since this page loaded.
   * PostgreSQL data source only. Still exactly one field per request.
   */
  | (Omit<BeCaseUpdateNever, "addWatchers"> & { addWatchers: string[] })
  /** Remove users from the watch list; the counterpart of `addWatchers`. */
  | (Omit<BeCaseUpdateNever, "removeWatchers"> & { removeWatchers: string[] })
  /**
   * UUID of another case, incident, change request, or problem to link this
   * case to as its parent (ServiceNow only, the hierarchical
   * major-case/child-case relationship).
   */
  | (Omit<BeCaseUpdateNever, "parentId"> & { parentId: string })
  /** New subject/title for the case. */
  | (Omit<BeCaseUpdateNever, "subject"> & { subject: string })
  /** New description for the case. */
  | (Omit<BeCaseUpdateNever, "description"> & { description: string })
  /** UUID of the deployment to associate with this case, replacing the existing one. */
  | (Omit<BeCaseUpdateNever, "deploymentId"> & { deploymentId: string })
  /** UUID of the deployed product to associate with this case, replacing the existing one. */
  | (Omit<BeCaseUpdateNever, "deployedProductId"> & { deployedProductId: string })
  /** UUID of another case to cross-link to this one as a related case (looser than `parentId`; ServiceNow only). */
  | (Omit<BeCaseUpdateNever, "relatedCaseId"> & { relatedCaseId: string })
  /**
   * Acknowledge the case as the signed-in engineer. Typed as the literal `true`
   * because that is the only accepted value: acknowledgement is first-write-wins
   * and there is no way to remove one. Acknowledging an already-acknowledged
   * case succeeds and changes nothing, and the response then carries
   * `alreadyAcknowledged: true` with whoever claimed it first.
   */
  | (Omit<BeCaseUpdateNever, "acknowledge"> & { acknowledge: true })
  /**
   * Mark (`true`) or recall (`false`) the case's workaround (ServiceNow only).
   * Marking it stamps the signed-in engineer as the provider and pauses the
   * case's Workaround SLA clock; recalling clears both.
   */
  | (Omit<BeCaseUpdateNever, "workaroundProvided"> & { workaroundProvided: boolean })
  /**
   * Places the case on hold in the backing data source's staged auto-closure
   * sequence until this ISO date-time (ServiceNow only). The raw
   * `autoclosureStep` is not directly settable.
   */
  | (Omit<BeCaseUpdateNever, "autocloseHoldUntil"> & { autocloseHoldUntil: string })
  /**
   * Sets any combination of the three internal-only fix-ETA estimates
   * (date-only "YYYY-MM-DD") in one call — unlike the other variants, this is
   * a **combined** field, so at least one of the three must be present, but
   * all three are independently optional. When `addPublicComment` is true,
   * the backend also posts a customer-visible comment built from `product` /
   * `publicTicket` / the estimate(s) above to the case's comment thread; that
   * mode requires at least one estimate plus non-empty `product` and
   * `publicTicket`.
   */
  | (Omit<
      BeCaseUpdateNever,
      | "bestCaseFixEta"
      | "mostLikelyFixEta"
      | "worstCaseFixEta"
      | "addPublicComment"
      | "product"
      | "publicTicket"
    > & {
      bestCaseFixEta?: string;
      mostLikelyFixEta?: string;
      worstCaseFixEta?: string;
      addPublicComment?: boolean;
      product?: string;
      publicTicket?: string;
    });

/** A user in the case watch list, as echoed by `PATCH /cases/{id}`. */
export interface BeWatchListUser {
  id: string;
  userName: string;
  name?: string;
  email?: string;
  /** Canonical reference to this watcher. Its `id` is the watcher's user id (the
   * same as this entry's `id`). See {@link BeUserReference}. */
  user?: BeUserReference | null;
}

/** The mutated case fields echoed by `PATCH /cases/{id}`. */
export interface BeUpdatedCase {
  id: string;
  updatedOn?: string;
  updatedBy?: string;
  state?: BeCaseState;
  severity?: BeCaseSeverity;
  workState?: BeCaseWorkState | null;
  watchList?: BeWatchListUser[];
  assignedTo?: BeEntityRef | null;
  /** Canonical reference to the newly assigned engineer, `id` populated. Key
   * is omitted entirely (not just null) when this update didn't set an
   * assignee — the FE currently ignores this echoed body and refetches the
   * case detail instead, but the field is typed here to match the contract.
   * See {@link BeUserReference}. */
  assignedToUser?: BeUserReference | null;
  /** Present when the update set `parentId` — the record this case is now linked to as its parent. */
  parentCase?: BeCaseNumberRef | null;
  /** Echoes the updated internal-only best-case fix estimate. Present when the update set `bestCaseFixEta`. */
  bestCaseFixEta?: string | null;
  /** Echoes the updated internal-only most-likely fix estimate. Present when the update set `mostLikelyFixEta`. */
  mostLikelyFixEta?: string | null;
  /** Echoes the updated internal-only worst-case fix estimate. Present when the update set `worstCaseFixEta`. */
  worstCaseFixEta?: string | null;
  /** Human-readable case number. Present when the update set `acknowledge`. */
  number?: string;
  /**
   * True when the case already had an acknowledger, so the request changed
   * nothing and `acknowledgedBy` names whoever claimed it first. Present when
   * the update set `acknowledge`.
   */
  alreadyAcknowledged?: boolean;
  /** Whoever now holds the acknowledgement. Present when the update set `acknowledge`. */
  acknowledgedBy?: BeAssignedEngineerRef | null;
}

/** `PATCH /cases/{id}` response: a message plus the mutated case fields. */
export interface BeUpdateCaseResponse {
  message?: string;
  case: BeUpdatedCase;
  /** Non-fatal notices about what the update did; the update succeeded. Absent when there are none. */
  warnings?: BeResponseWarning[];
}

/**
 * A machine-readable, non-fatal notice attached to a successful response.
 * `SEVERITY_DOWNGRADED`: a case moved to a service request had a severity a
 * service request cannot hold (`catastrophic`) and was stored one level lower
 * (`critical`); `from`/`to` are the wire severity values. Build UI on `code`;
 * `message` is English fallback text.
 */
export interface BeResponseWarning {
  code: "SEVERITY_DOWNGRADED" | (string & {});
  message: string;
  from?: string;
  to?: string;
}

export type BeEngagementType =
  | "migration"
  | "consultancy"
  | "new_feature_improvement"
  | "follow_up"
  | "onboarding";

/** Whether an engagement is billed to the customer or delivered free of charge. */
export type BeEngagementPaymentType = "paid" | "foc";
