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

import type { BeWatchListUser } from "./caseUpdates";

// ---------------------------------------------------------------------------
// Cases
// ---------------------------------------------------------------------------

export type BeCaseSeverity =
  | "catastrophic"
  | "critical"
  | "high"
  | "medium"
  | "low";

export type BeCaseIssueType =
  | "error"
  | "partial_outage"
  | "performance_degradation"
  | "question"
  | "security_or_compliance"
  | "total_outage";

/** Case type (entity `type`). Only `case` is creatable from the portal. */
export type BeCaseType =
  | "case"
  | "service_request"
  | "security_report_analysis"
  | "announcement"
  | "engagement"
  | "product_discussion";

export type BeCaseState =
  | "open"
  | "work_in_progress"
  | "waiting_on_wso2"
  | "awaiting_info"
  | "reopened"
  | "solution_proposed"
  | "closed";

/**
 * Work sub-state of a `work_in_progress` case (entity `CaseWorkState`). `null`
 * when the case is not in progress. The backend rejects comment creation unless
 * the case is `work_in_progress` AND `ongoing`.
 */
export type BeCaseWorkState = "ongoing" | "paused";

/**
 * Resolution code for a closed or solution-proposed case (the Post
 * Resolution Activity — see UseCases.md ISSU-026). Only accepted by
 * `PATCH /cases/{id}` alongside `state: "closed"` or `"solution_proposed"`.
 */
export type BeCaseResolutionCode =
  | "SOLVED_FIXED_BY_SUPPORT_GUIDANCE_PROVIDED"
  | "SOLVED_FIXED_BY_CLOSING_RELATED_INCIDENT"
  | "SOLVED_FIXED_BY_CLOSING_RELATED_RD_TICKET"
  | "SOLVED_WORKAROUND_PROVIDED"
  | "SOLVED_BY_CUSTOMER"
  | "CONSIDERED_FOR_ROADMAP"
  | "INCONCLUSIVE_OUT_OF_SCOPE"
  | "INCONCLUSIVE_CANNOT_REPRODUCE"
  | "INCONCLUSIVE_NO_WORKAROUND"
  | "DUPLICATE_ISSUE"
  | "VOIDED_CANCELED"
  | "ON_HOLD"
  | "CONSIDERED_FOR_ROADMAP_ALT"
  | "SOLVED_FIXED_THE_ISSUE"
  | "SOLVED_WORKAROUND_PROVIDED_ALT"
  | "SOLVED_BY_CONTRIBUTOR"
  | "SOLVED_BY_NOVERA"
  | "ABRUPTLY_CLOSED_DUE_TO_NON_RESPONSIVENESS";

/** Root-cause category for a closed or solution-proposed case. Same gating as {@link BeCaseResolutionCode}. */
export type BeCaseCause =
  | "SOLUTION_ARCHITECTURE"
  | "DEPLOYMENT_ARCHITECTURE"
  | "USER_ERROR_CONFIGURATION"
  | "USER_ERROR_PRODUCT_CONCEPT"
  | "USER_ERROR_RUNTIME"
  | "USER_ERROR_RECOMMENDATION_BEST_PRACTICES"
  | "CUSTOMIZATION_LIMITATION"
  | "CUSTOMIZATION_BUG"
  | "DOCUMENTATION_GAP"
  | "DOCUMENTATION_ERROR"
  | "PRODUCT_LIMITATION"
  | "PRODUCT_BUG"
  | "PRODUCT_REGRESSION"
  | "PRODUCT_MIGRATION"
  | "INFRASTRUCTURE_DATABASE"
  | "INFRASTRUCTURE_OS"
  | "INFRASTRUCTURE_NETWORK"
  | "INFRASTRUCTURE_JDK"
  | "INFRASTRUCTURE_LDAP"
  | "INFRASTRUCTURE_LOAD_BALANCER"
  | "INFRASTRUCTURE_IAAS"
  | "INFRASTRUCTURE_EXTERNAL_PRODUCT"
  | "INFRASTRUCTURE_PROXY"
  | "INFRASTRUCTURE_OTHER"
  | "UNKNOWN";

export type BeCaseSortField =
  | "createdOn"
  | "updatedOn"
  | "severity"
  | "state"
  | "assignee";

/**
 * Where a case sits in the backing data source's staged auto-closure sequence
 * (DEFAULT -> FIRST_COMMENT -> ON_HOLD -> SECOND_COMMENT). Read-only — the
 * only supported write is `autocloseHoldUntil` on `PATCH /cases/{id}`. Only
 * `ON_HOLD` is a hold; the `*_COMMENT` steps are later stages of the countdown
 * to closure.
 */
export type BeCaseAutoclosureStep =
  | "DEFAULT"
  | "FIRST_COMMENT"
  | "ON_HOLD"
  | "SECOND_COMMENT";

export interface BeCase {
  id: string;
  number?: string;
  wso2Id?: string;
  createdBy?: string;
  projectId?: string;
  deploymentId?: string;
  deployedProductId?: string;
  subject?: string;
  description?: string;
  severity?: BeCaseSeverity;
  issueType?: BeCaseIssueType;
  type?: BeCaseType;
  state?: BeCaseState;
  createdAt?: string;
  updatedAt?: string;
  closedOn?: string;
}

/**
 * Canonical reference to a person: id, email and display name, nothing else.
 * Emitted as a sibling of whatever actor field a response already carried
 * (`createdBy`, `assignedEngineer`, the watch-list entry, ...), so every
 * "who did this" value has one shape.
 *
 * `id` is nullable by design: it is populated only where the backing data
 * source already resolves the actor to a user record (comment/attachment
 * authors, the case assignee); it is deliberately left null elsewhere (case
 * creator, activity-feed actors, watchers) rather than adding a per-row user
 * lookup to hot list endpoints shared with the customer portal. `email` and
 * `name` are always populated, so a consumer that needs the id resolves it
 * from the email through its own cached user lookup — see
 * `useResolvedUserId`. The whole object is `null`/absent when there is no
 * actor at all, or when talking to a backend that predates this field.
 */
export interface BeUserReference {
  id: string | null;
  /** The actor as recorded. Usually an email, but can be a non-user
   * identifier such as an automation account (e.g. "system"). */
  email: string;
  name: string;
  /** True when the person resolved to an INTERNAL-type user (WSO2 staff).
   * Only set on comment authors; absent means "not known to be internal",
   * never "known external". */
  isInternal?: boolean;
}

/** A referenced entity carrying its display name (project, deployment, ...). */
export interface BeEntityRef {
  id: string;
  name: string;
}

/** A referenced case carrying only its display number, e.g. the related case. */
export type BeParentCaseType = "case" | "incident" | "change_request" | "problem";

export interface BeCaseNumberRef {
  id: string;
  number?: string;
  /** Only populated on `parentCase`, since a case's parent can be any of these
   * task-derived record types; absent/undefined elsewhere (e.g. `relatedCase`,
   * always another case). */
  type?: BeParentCaseType | null;
}

/**
 * A service-request case whose parent points to this case or incident (the reverse
 * of `parentId`). Carries a display name in addition to {@link BeCaseNumberRef}'s
 * id/number.
 */
export interface BeLinkedServiceRequestRef {
  id: string;
  number: string;
  name: string;
}

/**
 * A change request raised from this service-request case (the reverse of the
 * change request's `caseId` link). One-to-many: promoting the same change
 * through multiple environments produces one change request per environment,
 * all pointing back at the same service request. Carries only id/number/name —
 * no state or target environment; fetch `GET /change-requests/{id}` per entry
 * for those.
 */
export interface BeLinkedChangeRequestRef {
  id: string;
  number: string;
  /** Subject, or `null` when the record has none — never `""`. */
  name: string | null;
}

/**
 * The assigned CS engineer embedded in case views. Carries `email` so the FE
 * can tell whether the case is assigned to the signed-in user (the only stable
 * identity the FE has from the JWT). `email` may be `null` depending on the data
 * source / endpoint — the GET populates it where available.
 */
export interface BeAssignedEngineerRef {
  id: string;
  name?: string;
  email?: string | null;
}

/**
 * A deployed product instance, together with the product catalogue entry it
 * was deployed from. The two are different records with different ids: `id`/
 * `displayName` describe the deployed instance (`displayName` is the product
 * name combined with its version), while `product` is the catalogue entry.
 * `id` and `displayName` are `null` when the case names a catalogue product
 * but no deployed instance of it — `product` is then the only populated
 * field.
 */
export interface BeDeployedProductRef {
  id: string | null;
  displayName: string | null;
  product?: BeEntityRef | null;
}

/**
 * Account summary embedded in the CaseView. `type` is the account/support tier
 * (e.g. "Enterprise"); it is a free-form string, not the PG `basic|enterprise`
 * enum, because ServiceNow-sourced cases pass their support tier through as-is.
 */
export interface BeCaseAccountRef {
  id: string;
  name?: string;
  type?: string;
  /** The account's assigned CRE (customer reliability engineering) team, when set (ServiceNow only). */
  creTeam?: BeEntityRef | null;
  /** The account's assigned SRE (site reliability engineering) team, when set (ServiceNow only). */
  sreTeam?: BeEntityRef | null;
}

/**
 * One answered catalog-item question on a service request, as returned inside
 * `GET /cases/{id}`. Both fields are always present and non-null; `value` is
 * `""` when the question was asked but left blank.
 */
export interface BeCaseVariableAnswer {
  name: string;
  value: string;
}

/**
 * `GET /cases/{id}` response — the rich CaseView. Unlike {@link BeCase} (the
 * flat create/legacy shape), it embeds the related entities as objects, so the
 * UI gets account / project / deployment / deployed-product / reporter names
 * without any extra lookups.
 */
export interface BeCaseView {
  id: string;
  number?: string;
  /** Project-scoped WSO2 case reference (customer portal calls this the same). */
  internalId?: string;
  subject?: string;
  description?: string;
  /** Free-form display string from the backend, e.g. "Critical (P1)", "Low (P4)". */
  severity?: string;
  issueType?: BeCaseIssueType;
  type?: BeCaseType | null;
  /** Engagement type; only meaningful for `engagement` cases. Null otherwise. */
  engagementType?: string | null;
  /** Engagement payment type as the data source's display label (e.g. "Paid",
   * "FOC"), not the {@link BeEngagementPaymentType} code; only meaningful for
   * `engagement` cases. Not populated by every data source. */
  engagementPaymentType?: string | null;
  state?: BeCaseState;
  /** Work sub-state; only meaningful while `state` is `work_in_progress`. */
  workState?: BeCaseWorkState | null;
  /**
   * States this case may transition into next. For a closed case, `reopened`
   * appearing here is not a real reopen (the data source has no such
   * transition) — it signals that a new case may still be created as related
   * to this one, within its 60-day window.
   */
  nextStates?: BeCaseState[];
  /** The case this one was created as related to, when any. */
  relatedCase?: BeCaseNumberRef | null;
  /** Canonical reference to the case creator. `id` is always null here — the
   * data source doesn't resolve the reporter to a user record on this view.
   * See {@link BeUserReference}. */
  createdBy?: BeUserReference | null;
  /** The CS engineer the case is assigned to, or null when unassigned. See
   * {@link BeUserReference}. */
  assignedEngineer?: BeUserReference | null;
  /**
   * The CS engineer who acknowledged the case — a first-write-wins claim that
   * someone has seen it and picked it up, which is **not** the same as being
   * assigned to it. `null` until someone acknowledges. The backing data source
   * clears it again when the case's type or severity changes or it is reopened,
   * so a materially changed case has to be acknowledged afresh.
   */
  acknowledgedBy?: BeAssignedEngineerRef | null;
  /**
   * When the case's workaround was marked provided, or `null` until marked (and
   * cleared again on recall). Pauses the case's Workaround SLA clock while set.
   */
  workaroundProvidedOn?: string | null;
  /** The CS engineer who marked the workaround as provided, or `null` until marked. */
  workaroundProvidedBy?: BeAssignedEngineerRef | null;
  account?: BeCaseAccountRef;
  project?: BeEntityRef;
  /** Nullable: ServiceNow-sourced cases may have no deployment / product. */
  deployment?: BeEntityRef | null;
  /**
   * Deployed product instance named by the case, together with the product
   * catalogue entry it was deployed from. A case can name a catalogue product
   * without naming a deployed instance of it, in which case this object is
   * still returned with `id`/`displayName` null and `product` populated. See
   * {@link BeDeployedProductRef}.
   */
  deployedProduct?: BeDeployedProductRef | null;
  /** SR catalog refs (managed-cloud); null for non-catalog cases. */
  catalog?: BeEntityRef | null;
  catalogItem?: BeEntityRef | null;
  /**
   * The answers the requester gave to the catalog item's questions, in the
   * backing data source's display order. Omitted entirely (never `null`,
   * never `[]`) when the case has no answers or is not a catalog request, so
   * "omitted" and "asked but left blank" stay distinguishable: `value` is
   * always a string and may be `""` for a question that was left blank.
   */
  variables?: BeCaseVariableAnswer[];
  /** Assigned team and linked chat conversation; null when not set. */
  assignedTeam?: BeEntityRef | null;
  conversation?: BeEntityRef | null;
  createdOn?: string;
  updatedOn?: string;
  closedOn?: string | null;
  /** Timestamp when the case was resolved. Populated for resolved/closed cases; null otherwise. */
  resolvedOn?: string | null;
  /** Resolution code from a prior close/propose-solution. Populated for resolved/closed cases; null otherwise. */
  resolutionCode?: BeCaseResolutionCode | null;
  /** Root-cause category from a prior close/propose-solution. Populated for resolved/closed cases; null otherwise. */
  cause?: BeCaseCause | null;
  /** Free-text resolution/close notes from a prior close/propose-solution. Populated for resolved/closed cases; null otherwise. */
  resolutionNotes?: string | null;
  /**
   * Close notes from a prior close. Populated for closed cases; null
   * otherwise. Some data sources return the close notes here and leave
   * `resolutionNotes` null, so readers should prefer this and fall back to
   * `resolutionNotes`.
   */
  closeNotes?: string | null;
  /**
   * Service-request cases whose parent points to this case. Populated on every
   * case detail response, not just high-severity cases.
   */
  linkedServiceRequests?: BeLinkedServiceRequestRef[] | null;
  /**
   * Change requests raised from this case. Only service-request cases carry
   * these; absent/null/empty otherwise. See {@link BeLinkedChangeRequestRef}.
   */
  linkedChangeRequests?: BeLinkedChangeRequestRef[] | null;
  /**
   * The case, incident, change request, or problem this case is linked to as
   * its parent (the hierarchical major-case/child-case relationship, set via
   * the PATCH `parentId` field). Null/absent when not linked.
   */
  parentCase?: BeCaseNumberRef | null;
  /**
   * Users on the case watch list (ServiceNow only). Null/absent when not set
   * or not supported by the current data source.
   */
  watchList?: BeWatchListUser[] | null;
  /**
   * Where the case sits in the backing data source's staged auto-closure
   * sequence. Read-only — see {@link BeCaseAutoclosureStep}.
   */
  autoclosureStep?: BeCaseAutoclosureStep | null;
  /**
   * When the auto-closure sequence next advances — e.g. the "eligible again
   * after" date for a held case. Read-only.
   */
  autoclosureStateTime?: string | null;
  /**
   * Internal-only best-case fix estimate, as a date-only "YYYY-MM-DD"
   * string. Settable via `PATCH /cases/{id}` (`bestCaseFixEta`). Never
   * surfaced to the customer.
   */
  bestCaseFixEta?: string | null;
  /**
   * Internal-only most-likely fix estimate, as a date-only "YYYY-MM-DD"
   * string. Settable via `PATCH /cases/{id}` (`mostLikelyFixEta`). Never
   * surfaced to the customer.
   */
  mostLikelyFixEta?: string | null;
  /**
   * Internal-only worst-case fix estimate, as a date-only "YYYY-MM-DD"
   * string. Settable via `PATCH /cases/{id}` (`worstCaseFixEta`). Never
   * surfaced to the customer.
   */
  worstCaseFixEta?: string | null;
  /** Free-text labels attached to the case. Null/absent when none are set. */
  tags?: BeTag[] | null;
  /**
   * The case's current escalation level: one of the raw escalation-level ids
   * `"0"` through `"5"` (EL0 "not escalated" through EL5 "CEO") — the same id
   * space `GET /cases/{id}/escalations` and `POST /cases/{id}/escalations`
   * both use. Null when the backing case carries no escalation level (e.g.
   * non-ServiceNow-backed cases).
   */
  escalationLevel?: string | null;
}

/** A free-text tag attached to a case (`GET /cases/{id}`, `POST /cases/{id}/tags`). */
export interface BeTag {
  id: string;
  label: string;
  /** Display color for the tag, if one is set. Null when not set. */
  color?: string | null;
}

/** `POST /cases/{id}/tags` request body. */
export interface BeAddCaseTagPayload {
  label: string;
}

/** `POST /tags/search` request body. */
export interface BeSearchTagsPayload {
  filters?: {
    /** Partial, case-insensitive match against tag labels. Empty returns all known tags. */
    searchQuery?: string;
  };
  /** Maximum number of tags to return; defaults to 20 upstream, capped at 100. */
  limit?: number;
}

/** `POST /tags/search` response: existing free-text tag labels matching the query. */
export interface BeSearchTagsResponse {
  tags?: BeTag[];
  total?: number;
}
