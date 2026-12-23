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

/**
 * Types mirroring `apps/csm-portal/backend/openapi.yaml`. The CSM portal
 * backend proxies these calls to the entity service. Keep this file in sync
 * with the OpenAPI spec: every endpoint hook below imports its request /
 * response from here. Types are prefixed `Be` to distinguish them from
 * existing UI-shape types (`Case`, `Project`, etc.) without namespace imports.
 */

// ---------------------------------------------------------------------------
// Shared
// ---------------------------------------------------------------------------

export interface BePagination {
  /** Zero-based offset. */
  offset?: number;
  /** Page size; capped per endpoint (typically 100). */
  limit?: number;
}

export interface BeErrorPayload {
  /** The reason, worded for people: it can change, so never branch on it. */
  message?: string;
  /**
   * The stable machine-readable name of the refusal, when the backend names it
   * (e.g. `change_request_approval_not_pending`): what a client may branch on.
   * Absent for a refusal that has none, and for an older backend. Kept on
   * {@link BackendApiError.payload}. The change request page branches on the codes of the
   * answers to a proposed time (`ChangeRequestErrorCode` in `csm-operations/utils/changeRequests.ts`);
   * every other caller keys on the status.
   */
  errorCode?: string;
}

/** CSM list that owns a saved filter view. Isolated so views never leak across lists. */
export type BeSavedFilterListKey = "cases" | "incidents" | "change_requests" | "problems";

/** Named bookmark of a list URL query string. `qs` is opaque. */
export interface BeSavedFilterView {
  name: string;
  qs: string;
}

export interface BeSavedFilterViewList {
  views: BeSavedFilterView[];
}

export interface BeSaveSavedFilterViewPayload {
  listKey: BeSavedFilterListKey;
  name: string;
  qs: string;
}

export interface BeReorderSavedFilterViewPayload {
  listKey: BeSavedFilterListKey;
  name: string;
  /** One-slot move. Omit when `position` is set. */
  direction?: "up" | "down";
  /** 0-based target index. Wins over `direction` when both are set. */
  position?: number;
}

export interface BeSearchResponseBase {
  /** Matching records, or -1 when the request set `skipTotal` and the count was
   * skipped (not counted, not a lower bound: never display it). The ServiceNow
   * data source and a grouped case search ignore `skipTotal` and report their own
   * total, so only treat -1 as "no total", never the reverse. */
  total: number;
  limit: number;
  offset: number;
  hasMore: boolean;
}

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

// ---------------------------------------------------------------------------
// Service catalogs (ServiceNow only) — drive service-request creation
// ---------------------------------------------------------------------------

/** A catalog item (request form) within a catalog. */
export interface BeCatalogItemRef {
  id: string;
  name?: string;
}

/** A service catalog and the catalog items it offers. */
export interface BeCatalogRef {
  id: string;
  name?: string;
  catalogItems?: BeCatalogItemRef[];
}

/** Request body for `POST /catalogs/search`. */
export interface BeSearchCatalogsPayload {
  /** Deployed product to scope catalogs to (required). */
  deployedProductId: string;
  pagination?: { offset?: number; limit?: number };
}

/** `POST /catalogs/search` response. */
export interface BeSearchCatalogsResponse {
  catalogs?: BeCatalogRef[];
  total?: number;
  limit?: number;
  offset?: number;
}

/**
 * One selectable option on a choice-type catalog-item variable. Note the
 * asymmetry with {@link BeCatalogItemVariable.choices}: the array itself is
 * omitted when the variable has no choices, but once present every option
 * object carries all three keys, each of which may be `null`. An option whose
 * `value` is `null` cannot be submitted and is skipped by the form.
 */
export interface BeCatalogItemVariableChoice {
  /** Submitted value. `null` for a malformed option — not renderable. */
  value: string | null;
  /** Display label; falls back to `value` when `null`. */
  text: string | null;
  /** Display order within the choice list. */
  order: number | null;
}

/**
 * A single resolved validation rule for a catalog variable (`question_regex`),
 * or `null`/absent when the variable declares no `validate_regex`, or the
 * referenced rule is inactive.
 */
export interface BeCatalogItemVariableValidation {
  name: string;
  regex: string;
  /** Human-readable message to show when the pattern doesn't match. */
  message: string;
}

/**
 * A catalog-item variable (form field). The contract carries the question
 * text, display order, a free-form `type` hint and, for choice-type
 * variables, the list of selectable options.
 *
 * The nine keys from `name` down are additive (2026-08-21) — see
 * `CHANGES-sr-variable-metadata.md`. `hasMandatory` (above) is a
 * pre-existing, permanently-broken flag (`getValue('mandatory') === 'true'`
 * on a boolean column never actually matches) and is NOT the field to use;
 * `mandatory` below is. `active`/`hidden` are surfaced as read data (the
 * endpoint has always returned inactive/hidden variables; now a caller can
 * tell), so the form should skip rendering a variable where either is true.
 */
export interface BeCatalogItemVariable {
  id: string;
  questionText?: string;
  order?: number;
  type?: string;
  /**
   * Selectable options for a choice-type variable. Omitted entirely (never
   * `null`, never `[]`) on non-choice variables.
   */
  choices?: BeCatalogItemVariableChoice[];
  /** Always broken — see the doc comment above. Present for completeness only. */
  hasMandatory?: boolean;

  /** The key this variable writes into the case payload's `variables[].id`
   * mapping is still `id` above; `name` is the underlying SN field name,
   * informational only. */
  name?: string;
  /** Correct required-ness flag — use this, not `hasMandatory`. */
  mandatory?: boolean;
  /** `false` for an inactive variable; the endpoint still returns these. */
  active?: boolean;
  /** `read_only` in ServiceNow — render disabled, not hidden. */
  readOnly?: boolean;
  /** `hidden` in ServiceNow — do not render this variable at all. */
  hidden?: boolean;
  defaultValue?: string | null;
  /** Declared max length for a text-type variable, parsed from ServiceNow's
   * `attributes` string; `null` when not declared. */
  maxLength?: number | null;
  /**
   * The referenced table name for a reference-type variable (e.g.
   * `sys_user_group`), or `null`. There is no dedicated reference-picker
   * component in this portal yet — a variable carrying this key still
   * renders through the existing type/choice heuristics (a plain text input
   * if it has no `choices`), same as before this field existed. Building a
   * real searchable picker keyed off `referenceTable` is a follow-up, not
   * done here — see this feature's `/help` note.
   */
  referenceTable?: string | null;
  validation?: BeCatalogItemVariableValidation | null;
}

/** `GET /catalogs/{catalogId}/items/{catalogItemId}/variables` response. */
export interface BeGetCatalogItemVariablesResponse {
  variables?: BeCatalogItemVariable[];
}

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
  /** Canonical reference to this watcher. `id` is always null here. See
   * {@link BeUserReference}. */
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

/**
 * `field` enum accepted by {@link BeCaseFieldFilter}. Mirrors the
 * entity-service's `caseFilterFieldSet` (see `case_filters.go`) exactly —
 * anything else is rejected by the backend.
 */
export type BeCaseFieldFilterField =
  | "type"
  | "state"
  | "severity"
  | "engagementType"
  | "issueType"
  | "workState"
  | "tag"
  | "projectId"
  | "accountId"
  | "deploymentId"
  | "assignedUserId"
  | "createdBy"
  | "createdOn"
  | "updatedOn"
  | "closedOn"
  | "resolvedOn"
  | "product"
  | "projectOnboardingStatus"
  | "projectType"
  | "creTeam"
  | "sreTeam"
  /** `in` only: the account's sales region, matched case-insensitively. */
  | "salesRegion"
  | "resolutionNotes"
  | "parentId"
  | "taskSLABusinessElapsedPercent"
  | "escalationLevel"
  | "escalation"
  | "number"
  | "internalId"
  /** `eq` `"true"`/`"false"`: at least one SLA of the case has breached. */
  | "slaBreached"
  /** `eq` `"true"`/`"false"`: the case's account has an active escalation.
   * Only the ServiceNow data source can answer it; a Postgres-backed
   * entity-service rejects the request, so the cases list never offers it. */
  | "accountEscalationActive"
  /** `in` case states: the case's logged state history has a change into one
   * of them ("moved to Waiting on WSO2"), whatever its state is now. */
  | "stateEntered"
  /** `gte` / `lte` one date: when that change was logged. Only with a
   * `stateEntered`. */
  | "stateEnteredOn";

/**
 * `op` enum accepted by {@link BeCaseFieldFilter}, independent of `field` —
 * which ops a given field actually supports is enforced only on the backend
 * (see `ParseCaseFieldFilters` in `case_filters.go`), not narrowed here.
 */
export type BeCaseFieldFilterOp =
  | "eq"
  | "in"
  | "notIn"
  | "isEmpty"
  | "isNotEmpty"
  | "gte"
  | "lte";

/**
 * One entry in `POST /cases/search`'s generic filter DSL — replaces the old
 * ~20 named filter fields (`states`, `severities`, `assignedUserIds`, ...)
 * with a single typed array. `values` is required by every op except
 * `isEmpty`/`isNotEmpty` (the backend rejects a missing/empty array
 * otherwise — see `requireCaseFilterValues`).
 *
 * Date-range bounds (`createdOn`/`updatedOn`/`closedOn`) are two separate
 * entries — one `gte`, one `lte` — instead of the old paired
 * `start`/`end` named fields; each `values` is a single RFC3339 timestamp or
 * `YYYY-MM-DD` date string.
 *
 * The old `createdByMe: true` boolean is now
 * `{ field: "createdBy", op: "eq", values: ["__current_user_email__"] }` —
 * see {@link BE_CURRENT_USER_FILTER_PLACEHOLDER}.
 */
export interface BeCaseFieldFilter {
  field: BeCaseFieldFilterField;
  op: BeCaseFieldFilterOp;
  values?: string[];
}

/**
 * The literal `values` entry a `createdBy`+`eq` filter must carry to mean
 * "the authenticated caller" — mirrors the old `createdByMe: true` request
 * field. See `currentUserFilterPlaceholder` in `case_filters.go`.
 */
export const BE_CURRENT_USER_FILTER_PLACEHOLDER = "__current_user_email__";

/**
 * Filter block for `POST /cases/search`; both fields are optional. Replaces
 * the old ~20 named filter fields with the generic `filters` array — see
 * {@link BeCaseFieldFilter}.
 */
export interface BeCaseSearchFilters {
  /** Searches across subject, number, and wso2Id (case-insensitive). */
  searchQuery?: string;
  /** The generic field/op/values filter array. Omit (or send `[]`) for an
   * unfiltered cross-project search. */
  filters?: BeCaseFieldFilter[];
  /**
   * Cross-field OR groups: each entry's own `filters` are ANDed, the entries
   * themselves are OR'd together, then the whole `anyOf` result is ANDed
   * with the top-level `filters` array above. Only a restricted field subset
   * is accepted inside a branch (`type`, `state` `in`-only, `severity`,
   * `engagementType`, `issueType`, `workState`, `projectId`, `deploymentId`,
   * `assignedUserId` `in`-only, `escalationLevel`) — see
   * `features/csm-cases/utils/anyOfFilters.ts`'s own doc comment for the
   * FE-side allowlist this mirrors. An empty branch (`{filters: []}`/`{}`)
   * is rejected by the backend (400) rather than silently OR-widening the
   * result set — never emit one.
   */
  anyOf?: { filters: BeCaseFieldFilter[] }[];
}

export interface BeCaseSearchPayload {
  /** All filter fields are nested here; `sortBy`/`pagination` stay top-level. */
  filters?: BeCaseSearchFilters;
  pagination?: BePagination;
  sortBy?: {
    field?: BeCaseSortField;
    order?: "asc" | "desc";
  };
  /**
   * Skip counting every matching record: the response's `total` is then -1 and
   * only the requested page is read. For callers that never show a total
   * (the quick-nav palette lists a handful of hits). Needs an entity service
   * that declares the field; it rejects unknown request fields.
   */
  skipTotal?: boolean;
  /**
   * Response fields to leave out of each row. Only `"description"` is accepted
   * (anything else is a 400); an excluded row carries `description: null`.
   * For list callers that never render the body. Needs an entity service that
   * declares the field; it rejects unknown request fields.
   */
  excludeFields?: "description"[];
  /**
   * The mirror image of `skipTotal`: skip the page query entirely and return
   * `cases: []`, reading only `total`. For a count or pie/bar dashboard
   * widget, whose only use for a search is `total` -- the page it would
   * otherwise also pay for is never read. Rejected together with `skipTotal`.
   * Needs an entity service that declares the field; it rejects unknown
   * request fields.
   */
  countOnly?: boolean;
}

/**
 * Item shape returned by `POST /cases/search`. Like {@link BeCaseView} it
 * embeds the related entities, so the list gets project / deployment /
 * deployed-product names without extra lookups. (The account/customer is not
 * embedded.)
 */
export interface BeCaseSearchView {
  id: string;
  number?: string;
  /** Project-scoped WSO2 case reference (customer portal calls this the same). */
  internalId?: string;
  /**
   * Case subject. The search response now returns `subject`, matching the
   * `GET /cases/{id}` CaseView (the earlier `title` naming inconsistency is gone).
   */
  subject?: string;
  /** `null` when the request excluded it via `excludeFields`. */
  description?: string | null;
  /** Free-form display string from the backend, e.g. "Low (P4)", "Critical (P1)". */
  severity?: string;
  issueType?: BeCaseIssueType;
  /** Case type (e.g. `case`, `service_request`). */
  type?: BeCaseType;
  state?: BeCaseState;
  /** Work sub-state; only meaningful while `state` is `work_in_progress`. */
  workState?: BeCaseWorkState | null;
  /** The CS engineer the case is assigned to, or null when unassigned. See
   * {@link BeUserReference}. */
  assignedEngineer?: BeUserReference | null;
  createdOn?: string;
  /** Often absent on the search view (unlike the GET view); tolerate it missing. */
  updatedOn?: string;
  /** When the case moved to solution proposed (kept through closure). */
  resolvedOn?: string | null;
  /** Only set once the case is closed. */
  closedOn?: string | null;
  /** Canonical reference to the case creator. `id` is always null here. See
   * {@link BeUserReference}. */
  createdBy?: BeUserReference | null;
  project?: BeEntityRef;
  /** Nullable: ServiceNow-sourced cases may have no deployment / product. */
  deployment?: BeEntityRef | null;
  /** Embedded as `{ id, name }` (name already includes the version), not the
   * `displayName`-shaped ref the GET view uses. */
  deployedProduct?: BeEntityRef | null;
  /** The product itself (distinct from `deployedProduct`); used to populate the
   * list Product column when no deployed product is set (e.g. cloud cases). */
  product?: BeEntityRef | null;
  /** The case's customer account. Same shape as the GET view's own {@link
   * BeCaseAccountRef} -- populates the Cases list's optional Customer column. */
  account?: BeCaseAccountRef | null;
  /** The case's current escalation level -- see {@link BeCaseView.escalationLevel}. */
  escalationLevel?: string | null;
}

export interface BeCaseSearchResponse extends BeSearchResponseBase {
  cases: BeCaseSearchView[];
}

// ---------------------------------------------------------------------------
// Case escalations
// ---------------------------------------------------------------------------

/** Whether a `POST /cases/{id}/escalations` call raises or lowers the case's
 * escalation level. */
export type BeEscalationAction = "ESCALATE" | "DEESCALATE";

/** A compact reference to a user notified about an escalation-level change,
 * as returned inline on a {@link BeCaseEscalation}. `id` can be empty when the
 * backing data source could not resolve a platform user record for the
 * notified recipient -- match by `email` in that case. */
export interface BeCaseEscalationNotifiedUser {
  id?: string | null;
  userName: string;
  name?: string | null;
  email?: string | null;
}

/** A `{id, label}` escalation-level choice, e.g. `{id: "2", label: "EL2"}`. */
export interface BeCaseEscalationLevel {
  id: string;
  label: string;
}

/** A compact case reference, as returned inline on a {@link BeCaseEscalation}. */
export interface BeCaseEscalationCaseRef {
  id: string;
  name: string;
}

/**
 * One escalation-level change recorded against a case: either an escalate or
 * a de-escalate step, with the level it moved from and to. `currentLevel` /
 * `previousLevel` are the same raw escalation-level id space (`"0"`-`"5"`) as
 * {@link BeCaseView.escalationLevel}, via their own `id` field. ServiceNow
 * data source only.
 */
export interface BeCaseEscalation {
  id: string;
  case: BeCaseEscalationCaseRef;
  currentLevel: BeCaseEscalationLevel;
  previousLevel: BeCaseEscalationLevel;
  createdBy: string;
  createdOn: string;
  updatedOn: string;
  reason?: string | null;
  notificationSentTo?: BeCaseEscalationNotifiedUser[];
}

/** The response for `POST /cases/{id}/escalations` -- like {@link BeCaseEscalation}
 * but with no `updatedOn` (the create response doesn't carry one). */
export interface BeCreatedCaseEscalation {
  id: string;
  case: BeCaseEscalationCaseRef;
  currentLevel: BeCaseEscalationLevel;
  previousLevel: BeCaseEscalationLevel;
  createdBy: string;
  createdOn: string;
  reason?: string | null;
  notificationSentTo?: BeCaseEscalationNotifiedUser[];
}

/** Response for `GET /cases/{id}/escalations` -- the case's full escalation
 * history, newest first, plus who's authorized to de-escalate it.
 * Deliberately not `BeSearchResponseBase`: the wire response carries no
 * `offset`/`limit`/`hasMore` fields. */
export interface BeCaseEscalationSearchResponse {
  escalations: BeCaseEscalation[];
  total: number;
  /** The notified-users list of the case's most recent escalation record
   * (empty/absent when the case has never been escalated). */
  currentNotifiedUsers?: BeCaseEscalationNotifiedUser[];
  /** The leads of the case's account's CRE (ABT) team -- the only users who
   * may de-escalate the case. */
  teamLeads?: BeCaseEscalationNotifiedUser[];
  /** Users an admin named as allowed to de-escalate any case, besides the
   * team leads above. */
  deescalators?: BeCaseEscalationNotifiedUser[];
}

/** One person an admin named as allowed to de-escalate any case
 * (`GET /case-escalation-access/deescalators`). `active` is false when the
 * holder is no longer active internal staff: listed so it can be removed, but
 * it lets nobody de-escalate. */
export interface BeCaseDeescalator {
  userId: string;
  name: string;
  email: string;
  grantedBy: string;
  grantedOn: string;
  active: boolean;
}

/** Response of `GET /case-escalation-access/deescalators`. */
export interface BeCaseDeescalatorsResponse {
  deescalators: BeCaseDeescalator[];
}

/**
 * Request body for `POST /cases/{id}/escalations`. `action` defaults to
 * `"ESCALATE"` when omitted; `reason` is required when escalating and
 * optional when de-escalating (enforced server-side).
 */
export interface BeCaseEscalationCreatePayload {
  reason?: string;
  action?: BeEscalationAction;
}

// ---------------------------------------------------------------------------
// Case comments
// ---------------------------------------------------------------------------

export type BeCaseCommentType = "work_note" | "comment" | "activity";

/** Author block embedded in a comment; the BE hydrates it from the user store. */
export interface BeCaseCommentAuthor {
  id: string;
  firstName?: string;
  lastName?: string;
  fullName?: string;
}

export interface BeCaseComment {
  id: string;
  caseId: string;
  type: BeCaseCommentType;
  /** Rich-text HTML body (sanitised at render time). */
  content: string;
  createdBy: BeCaseCommentAuthor;
  createdOn: string;
}

/** Comment types a client may create. `activity` is system-generated only. */
export type BeCreatableCommentType = Exclude<BeCaseCommentType, "activity">;

export interface BeCaseCommentCreatePayload {
  type: BeCreatableCommentType;
  /** Rich-text HTML body. */
  content: string;
  /** Post as "system". Announcement updates only; ignored elsewhere. */
  asSystem?: boolean;
}

export interface BeCaseCommentSearchPayload {
  pagination?: BePagination;
}

export interface BeCaseCommentSearchResponse extends BeSearchResponseBase {
  comments: BeCaseComment[];
}

/**
 * Comment shape returned by the generic `POST /comments/search`, which — since
 * the entity-service refactor — backs BOTH `/cases/{id}/comments/search` and
 * `/conversations/{id}/messages`. It reuses `referenceId` (the case or
 * conversation id) rather than `caseId`; the backend normalizes `type` to the
 * `BeCaseCommentType` enum (unknown SN types default to `comment`).
 *
 * `createdBy` carries the canonical {@link BeUserReference} shape; `null`
 * when the comment has no resolvable author.
 */
export interface BeComment {
  id: string;
  /** Parent reference id — the case id or conversation id per the endpoint. */
  referenceId?: string;
  /** Rich-text HTML (case comment) or Markdown (Novera chat) body. Once
   * `isDeleted` is true, this is the literal string `"[deleted]"` for a
   * non-admin internal caller, or the real (never-destroyed) content for an
   * admin — the frontend renders whatever is given here, no client-side
   * redaction. */
  content: string;
  /** Normalized comment type; `string` (not the enum) to tolerate new values. */
  type: string;
  createdOn: string;
  createdBy: BeUserReference | null;
  /** ISO timestamp of the comment's most recent edit. Present once a comment
   * has been edited at least once via `PATCH /comments/{id}`; absent on a
   * never-edited comment. */
  lastEditedOn?: string;
  /** True once the comment has been soft-deleted via `DELETE /comments/{id}`.
   * A customer-role caller never receives a soft-deleted row at all, so this
   * only ever appears for an internal caller. `omitempty` on the wire — absent
   * or false on a never-deleted comment. */
  isDeleted?: boolean;
}

export interface BeCommentSearchResponse extends BeSearchResponseBase {
  /** Optional: the backend may omit the array on an empty result. */
  comments?: BeComment[];
}

/** Body of `PATCH /comments/{id}`. */
export interface BeCommentPatchPayload {
  content: string;
}

// ---------------------------------------------------------------------------
// "Request update" nudges — POST /cases/{id}/request-update,
// GET /case-update-request-templates
// ---------------------------------------------------------------------------

/**
 * Which fixed reminder stage (or a caller-supplied custom message) to post.
 * The category (generic vs. migration) is never part of the request — the
 * backend derives it itself from the case's own `type`/`engagementType`.
 */
export type BeCaseUpdateRequestStage = "first" | "second" | "final" | "custom";

/** Body of `POST /cases/{id}/request-update`. */
export interface BeCaseUpdateRequestPayload {
  stage: BeCaseUpdateRequestStage;
  /** Required (non-empty) iff `stage` is `"custom"`; omitted/rejected otherwise. */
  customContent?: string;
}

/** One category's fixed HTML message for each of the three reminder stages. */
export interface BeCaseUpdateRequestTemplateSet {
  first: string;
  second: string;
  final: string;
}

/** `GET /case-update-request-templates` response — both categories' full sets. */
export interface BeCaseUpdateRequestTemplates {
  generic: BeCaseUpdateRequestTemplateSet;
  migration: BeCaseUpdateRequestTemplateSet;
}

// ---------------------------------------------------------------------------
// Conversations (Novera chat sessions)
// ---------------------------------------------------------------------------

export type BeConversationState =
  | "OPEN"
  | "ACTIVE"
  | "RESOLVED"
  | "CONVERTED"
  | "ABANDONED"
  | "CLOSED";

/**
 * A chat session as returned by `POST /conversations/search` — the ServiceNow
 * "conversation" record a case may originate from. `id`/`number`/`state` are
 * nullable on the wire (a conversation that never resolved to a real SN
 * record can have gaps); `case` is null for a chat that never became a case.
 *
 * `createdBy` carries the canonical {@link BeUserReference} shape, same as
 * case `createdBy`. Known limitation specific to conversations: the upstream
 * data only carries a single identity string for the initiator, so only ONE
 * of `email`/`name` is usually populated (never both) — unlike cases, which
 * usually have both. `null` when the initiator has no resolvable identity.
 */
export interface BeConversationView {
  id: string | null;
  number: string | null;
  initialMessage: string | null;
  messageCount: number;
  project: BeEntityRef | null;
  case: BeEntityRef | null;
  state: BeConversationState | null;
  createdOn: string;
  createdBy: BeUserReference | null;
}

export interface BeSearchConversationsFilters {
  projectIds?: string[];
  states?: BeConversationState[];
  /** Free-text search across the conversation (matches the same fields the
   * data source indexes for it — number, initiator, initial message). */
  searchQuery?: string;
  /** A single conversation number (e.g. "CHAT0000012345"), matched exactly —
   * a first-class indexed filter rather than the free-text `searchQuery`
   * scan. See `classifyConversationQuery`. */
  number?: string;
  /** When `true`, scopes results to conversations initiated by the
   * signed-in user. */
  createdByMe?: boolean;
  /** Filter to conversations initiated by any of these email addresses. */
  createdBy?: string[];
}

export interface BeSearchConversationsPayload {
  filters?: BeSearchConversationsFilters;
  sortBy?: { field: "createdOn" | "updatedOn"; order: "asc" | "desc" };
  pagination?: BePagination;
  /**
   * Skip counting every matching record: the response's `total` is then -1 and
   * only the requested page is read. For callers that never show a total
   * (the quick-nav palette lists a handful of hits). Needs an entity service
   * that declares the field; it rejects unknown request fields.
   */
  skipTotal?: boolean;
}

/** No `hasMore` on this response (unlike {@link BeSearchResponseBase}) —
 * `total` is the only continuation signal the entity service gives here. */
export interface BeSearchConversationsResponse {
  conversations: BeConversationView[];
  total: number;
  limit: number;
  offset: number;
}

// ---------------------------------------------------------------------------
// Case activities (unified comment / attachment / field-change stream)
// ---------------------------------------------------------------------------

/** One field changed within a single audited save-transaction. */
export interface BeFieldChange {
  /** Wire field name (e.g. `state`, `priority`, `assignedEngineer`). */
  field: string;
  /** Human-readable label for the field (e.g. "State", "Severity"). */
  fieldLabel: string;
  /** Absent/empty when the field was previously unset. */
  previousValue?: string;
  /** Absent/empty when the field was cleared. */
  newValue?: string;
}

export type BeCaseActivityType = "comment" | "attachment" | "field_change";

/**
 * One entry from `POST /cases/{id}/activities/search`. Shared fields are
 * present on every entry regardless of `type`; `changes` is populated only
 * for `type === "field_change"`. This endpoint intentionally excludes work
 * notes — the comments/work-notes feed continues to read from
 * `/cases/{id}/comments/search` (see {@link BeComment}).
 */
export interface BeCaseActivityEntry {
  id: string;
  type: BeCaseActivityType;
  content?: string;
  createdOn: string;
  createdByFirstName?: string;
  createdByLastName?: string;
  /** Canonical reference to the actor, `id` always null here. Its `name`
   * field is the actor's full display name; `createdByFirstName`/
   * `createdByLastName` remain separate because a full name cannot be split
   * back into them reliably. See {@link BeUserReference}. */
  createdBy?: BeUserReference | null;
  /** Only present on `type === "field_change"` entries. */
  changes?: BeFieldChange[];
}

export interface BeCaseActivitiesSearchPayload {
  pagination?: BePagination;
  /** Whether the response should include `field_change` entries. */
  includeFieldChanges?: boolean;
}

export interface BeCaseActivitiesSearchResponse extends BeSearchResponseBase {
  activity?: BeCaseActivityEntry[];
}

// ---------------------------------------------------------------------------
// Attachments
// ---------------------------------------------------------------------------

/**
 * Entity an attachment is linked to. Attachments are no longer case-scoped:
 * the same endpoints serve change requests, deployments, and conversations.
 */
export type BeReferenceType =
  | "case"
  | "conversation"
  | "change_request"
  | "deployment"
  | "incident";

/** A attachment as returned by `POST /attachments/search`. */
export interface BeAttachment {
  id: string;
  referenceId: string;
  referenceType: BeReferenceType;
  name: string;
  /** MIME type (e.g. image/png, application/pdf). */
  type: string;
  sizeBytes: number;
  description?: string | null;
  /** Uploader, in the canonical {@link BeUserReference} shape. Null when the
   * uploader isn't resolvable. */
  createdBy: BeUserReference | null;
  createdOn: string;
  downloadUrl?: string | null;
  previewUrl?: string | null;
  /** `"deleted"` on a deleted attachment, which only an admin's list carries
   * (with {@link deletedOn} and {@link deletedBy}); `"complete"` otherwise. */
  status?: string;
  deletedOn?: string | null;
  deletedBy?: BeUserReference | null;
}

/**
 * Search payload for `POST /attachments/search`. `referenceId` + `referenceType`
 * scope the search to one entity (both required by the BE).
 */
export interface BeAttachmentSearchPayload {
  referenceId: string;
  referenceType: BeReferenceType;
  pagination?: BePagination;
  /** List the deleted attachments instead of the available ones (admin only). */
  deletedOnly?: boolean;
}

export interface BeAttachmentSearchResponse extends BeSearchResponseBase {
  attachments: BeAttachment[];
}

// ---------------------------------------------------------------------------
// Users
// ---------------------------------------------------------------------------

export type BeUserType = "internal" | "customer";

export interface BeUser {
  id?: string;
  userName?: string;
  firstName?: string;
  lastName?: string;
  email?: string;
  phone?: string;
  timezone?: string;
  userType?: BeUserType;
  createdAt?: string;
  updatedAt?: string;
}

/**
 * `POST /users` request body. At least one of firstName/lastName is
 * required. `roles` is accepted by the backend and, beyond the allow-list
 * check every role goes through, is also how `AddUserDialog.tsx` sets the
 * new user's type: entity-service derives `user_type` from role membership
 * (no plain settable column exists), so sending `["internal"]`/`["external"]`
 * is what resolves it to INTERNAL/EXTERNAL — see that service's own
 * `user_service.go` doc comment on `recompute_user_type`.
 */
export interface BeCreateUserPayload {
  firstName?: string;
  lastName?: string;
  email: string;
  roles?: string[];
  /**
   * Portal role keys (see `GET /roles/grantable`) to additionally grant via
   * SCIM once the user is created — admin-only, same as this whole endpoint.
   * Distinct from `roles` above: this never reaches entity-service, it only
   * controls which identity-provider role(s) the new user is added to.
   */
  grantRoles?: string[];
}

/** One portal role key `GET /roles/grantable` reports as grantable in this
 * deployment — pass `key` back in `BeCreateUserPayload.grantRoles`. */
export interface BeGrantableRole {
  key: string;
}

export interface BeGrantableRolesResponse {
  roles: BeGrantableRole[];
}

/** `PATCH /users/{id}/roles` request body — the changes to make to an
 * already-existing user's portal roles, as role keys (see `GET
 * /roles/grantable`). A role named in neither list is left alone; at least one
 * key is required overall, and none may be in both lists. */
export interface BePatchUserRolesPayload {
  add?: string[];
  remove?: string[];
}

/** `PATCH /users/{id}/roles` response. `added` and `removed` are always
 * present (empty arrays, never `null`); `failed` lists the keys whose change
 * was not made, from either list, and is omitted entirely on full success
 * rather than sent as an empty array. */
export interface BePatchUserRolesResponse {
  added: string[];
  removed: string[];
  failed?: string[];
}

export interface BeUserSearchFilters {
  /** Case-insensitive match against username and email. */
  searchQuery?: string;
  /** Filter by one or more role keys, as returned by `/roles/search`. Backing
   * data source only. */
  roleIds?: string[];
  /** Restrict to specific users. Intersects with the other filters and lifts
   * the active-only default. Backing data source only. */
  userIds?: string[];
  /** Restrict to members of these groups (group UUIDs). Backing data source
   * only. */
  groupIds?: string[];
  /** Restrict to members of these teams, by team registry key. Backing data
   * source only. */
  teamIds?: string[];
  /** Exact match. */
  userNames?: string[];
  /** Exact match. */
  emails?: string[];
  /** When set, restricts results to active or inactive users. Backing data
   * source only. */
  active?: boolean | null;
}

export interface BeUserSearchPayload {
  pagination?: BePagination;
  filters?: BeUserSearchFilters;
}

export interface BeUserSearchResponse extends BeSearchResponseBase {
  users: BeUser[];
}

// ---------------------------------------------------------------------------
// Accounts
// ---------------------------------------------------------------------------

export type BeAccountTier = "basic" | "enterprise";

export interface BeAccount {
  id: string;
  sfId?: string;
  /** Direct link to the account's Salesforce record; omitted when not configured. */
  salesforceUrl?: string;
  name?: string;
  tier?: BeAccountTier;
  region?: string;
  activationDate?: string;
  deactivationDate?: string;
  ownerId?: string;
  technicalOwnerId?: string;
  agentEnabled?: boolean;
  kbReferencesEnabled?: boolean;
  createdAt?: string;
  updatedAt?: string;
}

export interface BeAccountSearchPayload {
  pagination?: BePagination;
  searchQuery?: string;
}

export interface BeAccountSearchResponse extends BeSearchResponseBase {
  accounts: BeAccount[];
}

// ---------------------------------------------------------------------------
// Projects
// ---------------------------------------------------------------------------

export type BeSubscriptionType =
  | "development_support"
  | "managed_cloud_subscription"
  | "evaluation_subscription"
  | "subscription"
  | "cloud_evaluation_support"
  | "internal"
  | "platformer_subscription"
  | "cloud_support"
  | "professional_services"
  | "internal_app_support";

export interface BeProject {
  id: string;
  /** Nested on the wire (ServiceNow data source); absent when the project has no linked account. */
  account?: { id: string; name: string };
  sfId?: string;
  /** Direct link to the project's Salesforce record; omitted when not configured. */
  salesforceUrl?: string;
  name?: string;
  projectKey?: string;
  /** The project's short key, e.g. "WSO2-1000" (ServiceNow/entity-service field name: `key`). */
  key?: string;
  subscriptionType?: BeSubscriptionType;
  /** Whether this project is eligible to raise service requests, as
   *  precomputed by the backing data source. Distinct from
   *  `BeProjectMetadata.features.hasServiceRequestReadAccess`, a
   *  viewer-permission flag rather than a project eligibility flag — gate SR
   *  creation on both. */
  hasSr?: boolean;
  /** "Open" | "Suspended" | "Restricted" (ServiceNow data source only). */
  closureState?: string | null;
  startDate?: string | null;
  endDate?: string | null;
  createdAt?: string;
  updatedAt?: string;
}

export interface BeProjectSearchPayload {
  pagination?: BePagination;
  searchQuery?: string;
  /** Filter to projects belonging to this account (both data sources). */
  accountId?: string;
  /** Excludes projects whose closure state is any of the given values, e.g.
   *  ["Restricted", "Suspended"] (ServiceNow data source only). */
  excludeClosureStates?: string[];
  /** Excludes projects whose subscription type is any of the given values
   *  (ServiceNow data source only). */
  excludeSubscriptionTypes?: BeSubscriptionType[];
}

export interface BeProjectSearchResponse extends BeSearchResponseBase {
  projects: BeProject[];
}

/**
 * `GET /projects/{id}/metadata` — reference data (choice lists, feature
 * flags) for building the project's UI, not project-specific field values.
 * Only the subset this webapp currently reads is typed; the entity service's
 * response carries more (choice lists for case/change-request states, etc.).
 */
export interface BeProjectMetadata {
  features?: {
    /**
     * Whether the current viewer has read access to this project's service
     * requests at all — a permission flag, distinct from `BeProject.hasSr`
     * (see that field's doc comment) which is a project-level "can this
     * project raise SRs" eligibility check. Gate SR creation UI on this
     * being `true`, alongside `hasSr`.
     */
    hasServiceRequestReadAccess?: boolean;
    /**
     * Plain opaque category-code strings (not a named enum), matching the
     * entity service's own convention. When present and non-empty, only
     * deployed products whose `category` is in this list are eligible for a
     * service request against this project.
     */
    srProductCategories?: string[] | null;
    /** The project's type; `name` is "Internal App Support" for an internal project. */
    projectType?: { id: string; name: string };
  };
}

/**
 * A contact's attributes for one project, from `POST /projects/{id}/contacts/search`
 * (also the shape of `GET /projects/{id}/contacts/{contactId}`).
 */
export interface BeProjectContact {
  /**
   * The contact's user id, for linking the row to that user's profile.
   * Absent when the row has no contact record linked, or when the backing
   * instance predates the field — render the row unlinked rather than
   * treating it as an error.
   */
  id?: string;
  /**
   * Empty when the row has no contact record linked — the name is only ever
   * known from that record.
   */
  name?: string;
  /**
   * The contact's address. Falls back to the address the row was invited
   * under when no contact record is linked, so a row whose contact record was
   * never created is still identifiable rather than carrying no name and no
   * address at all.
   */
  email?: string;
  registrationState?: string;
  notificationsEnabled?: boolean;
  /**
   * Project roles this membership's groups grant: PORTAL_USER,
   * SECURITY_CONTACT, LEAD_USER, ADMIN, BUSINESS_CONTACT.
   */
  roles?: string[];
  /**
   * Account-level roles of the linked user (external, customer, partner,
   * customer_admin, partner_admin). Separate from `roles`. The contacts
   * list does not draw chips from this list; Admin comes from the project
   * role ADMIN. Empty when no user is linked.
   */
  accountRoles?: string[];
  /** True when the linked user is an integration account that never signs in. */
  isCsIntegrationUser?: boolean;
  /**
   * Whether a contact record is linked to this row at all. False is the same
   * fault an absent `id` signals, restated as an explicit boolean.
   */
  customerContactPresent?: boolean;
  /**
   * Whether this row would actually grant its person visibility into this
   * project's cases: a linked contact record AND the address the row was
   * invited under matching that record's own address, compared
   * case-insensitively. Deliberately not a restatement of
   * `customerContactPresent` — a row invited under one address but linked to a
   * contact whose own address differs is invisible to both people, and that
   * does happen on genuine customer rows.
   */
  grantsCaseAccess?: boolean;
}

export interface BeProjectContactSearchPayload {
  filters?: { searchQuery?: string };
  pagination?: BePagination;
}

export interface BeProjectContactSearchResponse {
  contacts: BeProjectContact[];
  offset: number;
  limit: number;
  total: number;
}

// ---------------------------------------------------------------------------
// Project onboarding steps (GET /projects/{id}/onboarding-steps — behind the
// CSM_MIGRATION_ONBOARDING_STATUS_ENABLED flag on both backend and webapp)
// ---------------------------------------------------------------------------

/**
 * One step of the customer onboarding flow, in the order it runs. DATABASE is
 * the csm-platform write done by the Salesforce membership ingest; IDENTITY
 * the Asgardeo user provisioned via the SCIM service; EMAIL the invitation
 * email; REGISTRATION the member's first sign-in.
 */
export type BeOnboardingStepName = "IDENTITY" | "DATABASE" | "EMAIL" | "REGISTRATION";

/** SKIPPED marks a step that does not apply (e.g. IDENTITY and EMAIL for an integration user). */
export type BeOnboardingStepStatus = "SUCCEEDED" | "FAILED" | "SKIPPED";

/**
 * The latest recorded outcome of one onboarding step for one membership,
 * exactly as the entity service's ledger holds it — nothing is derived.
 */
export interface BeProjectOnboardingStep {
  step: BeOnboardingStepName;
  status: BeOnboardingStepStatus;
  /** How many times this step has been recorded for the membership; 1 on first write. */
  attemptCount: number;
  /**
   * The error of the most recent FAILED write, null once the step succeeds.
   * Upstream error text — render it as plain text only.
   */
  lastError: string | null;
  /** The Salesforce event type (CREATED, UPDATED, RESTORED, ...) or caller-defined trigger. */
  eventType: string;
  eventModifiedOn: string;
  updatedOn: string;
}

/**
 * Every recorded onboarding step of one Salesforce Project_Contact__c
 * membership (one invited email on this project), in flow order. Matched to
 * a {@link BeProjectContact} row by lower-cased `email` — the contact row
 * carries no membership or `project_contact` id.
 */
export interface BeProjectOnboardingMembership {
  membershipSfId: string;
  contactSfId: string | null;
  /** The invited email, lower-cased. */
  email: string;
  /** csm-platform project_contact row, set once DATABASE succeeded. */
  projectContactId: string | null;
  steps: BeProjectOnboardingStep[];
}

export interface BeProjectOnboardingStepsResponse {
  /** Ordered by email, then membership id. */
  memberships: BeProjectOnboardingMembership[];
  /** Number of memberships (not of step rows). */
  total: number;
  /**
   * True when the project's ledger had more rows than the backend walks, so
   * some memberships may be missing or incomplete.
   */
  truncated: boolean;
}

// ---------------------------------------------------------------------------
// Deployments
// ---------------------------------------------------------------------------

export type BeDeploymentType =
  | "primary_production"
  | "staging"
  | "qa"
  | "stress"
  | "uat"
  | "development";

export interface BeDeployment {
  id: string;
  /** @deprecated The search/get response carries `project` (an id+name ref), not this
   * field — it is never populated by the backend. Kept only so any external caller
   * still typing against the old (wrong) shape doesn't break; use `project.id` instead. */
  projectId?: string;
  project?: BeEntityRef;
  name?: string;
  type?: BeDeploymentType;
  description?: string;
  createdBy?: string;
  createdOn?: string;
  updatedOn?: string;
  /**
   * Whether the deployment's products cannot reach WSO2, so its licences tell
   * them not to publish usage online. `null` when the entity service runs on
   * ServiceNow, which has no such field (and no way to set it).
   */
  airGapped?: boolean | null;
}

/** Body of `PUT /deployments/{id}/air-gapped`. */
export interface BeDeploymentAirGappedPayload {
  airGapped: boolean;
}

/** Response of `PUT /deployments/{id}/air-gapped`. */
export interface BeDeploymentAirGappedResponse {
  id: string;
  number?: string | null;
  airGapped: boolean;
  updatedOn: string;
  updatedBy: string;
}

/**
 * Detail-field update for `PATCH /deployments/{id}`. At least one field must be
 * present (BE rejects an empty body). `description: null` clears the value.
 * `active` is forbidden on this variant — use `BeDeploymentDeactivatePayload`.
 *
 * Per PR #957: the BE now accepts the string `type` enum directly, so
 * `typeKey` (the old integer) is gone.
 */
export type BeDeploymentDetailUpdatePayload = {
  name?: string;
  type?: BeDeploymentType;
  description?: string | null;
  active?: never;
} & ({ name: string } | { type: BeDeploymentType } | { description: string | null });

/** Deactivation for `PATCH /deployments/{id}`: `active` must be `false`, alone. */
export interface BeDeploymentDeactivatePayload {
  active: false;
  name?: never;
  type?: never;
  description?: never;
}

export type BeDeploymentUpdatePayload =
  | BeDeploymentDetailUpdatePayload
  | BeDeploymentDeactivatePayload;

export interface BeDeploymentUpdateResponse {
  message: string;
  deployment: {
    id: string;
    updatedOn: string;
    updatedBy: string;
  };
}

/**
 * Request body for `POST /deployments`. All four fields are required per the
 * BE contract (PR #957: `type` is the string enum, `typeKey` integer is gone).
 */
export interface BeDeploymentCreatePayload {
  projectId: string;
  name: string;
  type: BeDeploymentType;
  description: string;
}

export interface BeDeploymentCreateResponse {
  message: string;
  deployment: {
    id: string;
    projectId: string;
    name: string;
    type: BeDeploymentType;
    description: string;
    createdOn: string;
    createdBy: string;
  };
}

export interface BeDeploymentSearchPayload {
  pagination?: BePagination;
  searchQuery?: string;
  projectIds?: string[];
  deploymentTypes?: BeDeploymentType[];
}

export interface BeDeploymentSearchResponse extends BeSearchResponseBase {
  deployments: BeDeployment[];
}

// ---------------------------------------------------------------------------
// Products + product versions
// ---------------------------------------------------------------------------

export type BeProductClass = "software" | "service" | "internal_app";
export type BeProductSupportStatus =
  | "available"
  | "extended"
  | "deprecated"
  | "discontinued";

export interface BeProduct {
  id: string;
  name?: string;
  class?: BeProductClass;
  createdAt?: string;
  updatedAt?: string;
}

export interface BeProductSearchPayload {
  pagination?: BePagination;
  searchQuery?: string;
}

export interface BeProductSearchResponse extends BeSearchResponseBase {
  products: BeProduct[];
}

export interface BeProductVersion {
  id: string;
  productId?: string;
  version?: string;
  currentSupportStatus?: BeProductSupportStatus;
  releaseDate?: string;
  supportEolDate?: string;
  earliestPossibleSupportEolDate?: string;
  createdAt?: string;
  updatedAt?: string;
}

export interface BeProductVersionSearchPayload {
  pagination?: BePagination;
  searchQuery?: string;
}

export interface BeProductVersionSearchResponse extends BeSearchResponseBase {
  productVersions: BeProductVersion[];
}

/**
 * `POST /deployed-products/projects/search` — resolves which projects are
 * running a given product version, for the EOL/product-version announcement
 * flow's audience. The result already excludes Restricted/Suspended projects
 * and Cloud Support/Cloud Evaluation Support subscriptions unconditionally
 * (see entity-service's own doc comment on this endpoint) — there is
 * deliberately no exclude filter on this payload for the caller to set.
 */
export interface BeProjectsByProductVersionSearchPayload {
  pagination?: BePagination;
  productId: string;
  productVersionId: string;
}

export interface BeProjectsByProductVersionSearchResponse extends BeSearchResponseBase {
  projects: BeEntityRef[];
}

// ---------------------------------------------------------------------------
// Deployed products (deployment ↔ product link)
// ---------------------------------------------------------------------------

/** Product version as embedded in a deployed-product record. */
export interface BeDeployedProductVersion {
  id: string;
  name: string;
  releasedDate?: string | null;
  supportEoLDate?: string | null;
}

/** A single update-level entry in a deployed product's update history. */
export interface BeProductUpdate {
  updateLevel: number;
  date: string;
  details?: string | null;
}

export interface BeDeployedProduct {
  id: string;
  deployment?: BeEntityRef;
  product?: BeEntityRef;
  version?: BeDeployedProductVersion | null;
  // SN-only sizing fields; the entity service returns them as numbers (and
  // always null for the Postgres data source).
  cores?: number | null;
  tps?: number | null;
  category?: string | null;
  /** Update-level history for this deployed product, oldest/newest order as
   * returned by the BE. Absent when the BE omits the field entirely. */
  updates?: BeProductUpdate[];
  createdOn?: string;
  updatedOn?: string;
}

export interface BeDeployedProductSearchPayload {
  pagination?: BePagination;
  /**
   * Restricts results to deployed products in one of these opaque category
   * codes (e.g. "pdp"). Optional, combines with (does not replace) the
   * deployment scoping the BFF injects server-side; omit for unfiltered
   * results.
   */
  productCategories?: string[];
}

export interface BeDeployedProductSearchResponse extends BeSearchResponseBase {
  deployedProducts: BeDeployedProduct[];
}

/**
 * Request body for `POST /deployments/{id}/products`. `versionId` is left out
 * for an internal_app product. Sizing fields are optional.
 */
export interface BeDeployedProductCreatePayload {
  projectId: string;
  productId: string;
  versionId?: string;
  cores?: number;
  tps?: number;
  description?: string;
  /**
   * Opaque category code ("pdp" | "ms" | "ps" | "cl" | "pc", case-insensitive
   * on write). Postgres-only -- never mirrored to ServiceNow. Omit to leave
   * it unset.
   */
  category?: string;
}

export interface BeDeployedProductCreateResponse {
  message?: string;
  deployedProduct?: {
    id: string;
    createdOn: string;
    createdBy: string;
  };
}

/**
 * Detail-field update for `PATCH /deployments/{deploymentId}/products/{productId}`.
 * At least one field required. All fields nullable (clears the value).
 * `active` is forbidden on this variant -- use `BeDeployedProductDeactivatePayload`.
 */
export interface BeDeployedProductDetailUpdatePayload {
  cores?: number | null;
  tps?: number | null;
  description?: string | null;
  /**
   * Whole-array replace: to add/edit/delete one update-history entry, read
   * the current full array (`BeDeployedProduct.updates`), mutate it
   * client-side, and send the complete resulting array back. There is no
   * per-entry endpoint.
   */
  updates?: BeProductUpdate[] | null;
  /**
   * Opaque category code ("pdp" | "ms" | "ps" | "cl" | "pc", case-insensitive
   * on write) -- unlike every other field on this payload, this one is
   * set-only: the BE has no way to clear it back to unset once set (the
   * underlying column is COALESCEd, not overwritten, on this field), so
   * `null` is not an accepted value here. Omit to leave it unchanged.
   */
  category?: string;
  active?: never;
}

/** Deactivation variant: `active` must be `false`, alone. */
export interface BeDeployedProductDeactivatePayload {
  active: false;
  cores?: never;
  tps?: never;
  description?: never;
  updates?: never;
}

export type BeDeployedProductUpdatePayload =
  | BeDeployedProductDetailUpdatePayload
  | BeDeployedProductDeactivatePayload;

export interface BeDeployedProductUpdateResponse {
  message?: string;
  deployedProduct?: {
    id: string;
    updatedOn: string;
    updatedBy: string;
  };
}

// ---------------------------------------------------------------------------
// Call requests
// ---------------------------------------------------------------------------

/**
 * State of a call request. `id` may be an integer or string (per the OpenAPI
 * spec -- treat it as opaque and use `label` for display). `label` is the
 * human-readable state name.
 */
export interface BeCallRequestState {
  id: number | string;
  label?: string;
}

/**
 * The 8 state keys that `SearchCallRequestsPayload.filters.states` and
 * `UpdateCallRequestPayload.state` accept as plain string enums.
 */
export type BeCallRequestStateKey =
  | "pending_on_customer"
  | "pending_on_wso2"
  | "scheduled"
  | "customer_rejected"
  | "wso2_rejected"
  | "canceled"
  | "notes_pending"
  | "concluded";

/** A call request list/detail item returned by `POST /cases/{id}/call-requests/search`. */
export interface BeCallRequestView {
  id: string;
  number?: string;
  case?: {
    id: string;
    name?: string;
    number?: string;
  };
  reason?: string;
  preferredTimes?: string[];
  durationMin?: number;
  scheduleTime?: string;
  meetingLink?: string;
  createdOn?: string;
  updatedOn?: string;
  state?: BeCallRequestState;
  cancellationReason?: string;
  /** Agent (or team) assigned to run the call, once scheduled. */
  assignee?: string;
  /** Call notes recorded after the call concludes. */
  notes?: string;
  /** Follow-up plan recorded alongside the call notes. */
  plan?: string;
  /** Attendee list recorded alongside the call notes. */
  attendees?: string;
  /** Action items recorded alongside the call notes. */
  actionItems?: string;
  /** Actual call duration in minutes, recorded alongside the call notes. */
  actualDurationMin?: number;
}

/** `POST /cases/{id}/call-requests` request body. */
export interface BeCreateCallRequestPayload {
  reason: string;
  /** One or more preferred UTC datetimes (ISO strings). */
  utcTimes: string[];
  /** Duration of the call in minutes (min 1). */
  durationInMinutes: number;
}

/** `POST /cases/{id}/call-requests` response. */
export interface BeCreateCallRequestResponse {
  message?: string;
  callRequest?: {
    id: string;
    createdOn?: string;
    createdBy?: string;
    state?: BeCallRequestState;
  };
}

// ---------------------------------------------------------------------------
// GitHub issue creation from a case — `POST /cases/{id}/github-issues`
// (ServiceNow data source only; the BFF forwards the body opaquely to the
// entity service, which validates and routes it to the SN scoped app).
// ---------------------------------------------------------------------------

/**
 * Why the issue is being filed. Selects the label set applied on the GitHub
 * issue and collapses the three legacy "open git issue" flows into one:
 * `default` (Open Git Issue), `migration` (Open Migration Git Issue),
 * `rd_ticket` (Open R&D ticket).
 */
export type BeCaseGithubIssueReason = "default" | "migration" | "rd_ticket";

/** Explicit owner/repo, overriding the product-based routing lookup on the SN side. */
export interface BeCaseGithubIssueRepoOverride {
  owner: string;
  repo: string;
}

/** `POST /cases/{id}/github-issues` request body. */
export interface BeCreateCaseGithubIssuePayload {
  reason: BeCaseGithubIssueReason;
  title: string;
  description: string;
  /** Explicit target repo; when omitted, the SN side routes by the case's product unit. */
  repoOverride?: BeCaseGithubIssueRepoOverride;
  /** Product update level, appended to the issue body. */
  updateLevel?: string;
  /** Link to a related public-facing GitHub issue, appended to the issue body. */
  publicIssueUrl?: string;
  /** When true: adds a `regression` label and tags the case as a regression. */
  regression?: boolean;
  /** When true: appends "Hotfix Required : Yes" to the issue body. */
  hotFixRequired?: boolean;
  /** Issue-type label to apply on GitHub: "Type/Patch", "Type/Discussion" or "Type/Feature". */
  issueTypeLabel?: string;
  /** Priority label for Discussion: Priority/Immediate(P0), Priority/High(P1), Priority/Medium(P2) or Priority/Low(P3). */
  priorityLevel?: string;
  /** Why the issue is P0, P1 or P2 (free text). Written to the issue body. */
  priorityJustification?: string;
  /** Steps to reproduce, written to the issue body. */
  reproducingSteps?: string;
  /** Why a hotfix is required (one of the dialog's fixed options). Sent only with hotFixRequired. */
  hotFixReason?: string;
  /** Related internal issue links or numbers, written to the issue body. */
  relatedInternalIssues?: string;
  /** Project onboarding status is In-Progress. Adds Affected/Onboarding. */
  onboardingInProgress?: boolean;
  /** Feature Request: business use case, written to the issue body. */
  businessUseCase?: string;
  /** Feature Request: related Git issue links or numbers, written to the issue body. */
  relatedGitIssues?: string;
}

/** `POST /cases/{id}/github-issues` response. */
export interface BeCreateCaseGithubIssueResponse {
  message?: string;
  issue?: {
    /** URL of the created GitHub issue. */
    url: string;
    /** GitHub issue number. */
    number: number;
    /** Repo the issue was created in. */
    repo: string;
  };
  /** Present only with GIT_INTERNALS_ENABLED=true. */
  kind?: "PRODUCT_DISCUSSION" | "UNTRACKED_PATCH";
  /** The registered product discussion; null for an untracked patch. Present only with GIT_INTERNALS_ENABLED=true. */
  workItem?: { id: string; number: string } | null;
}

/** `GET /products/github-repo` — the repository an issue for this product is filed in. */
export interface BeProductRepoMapping {
  productName: string;
  abbreviation?: string;
  owner: string;
  repository: string;
  githubLabel: string;
}

/**
 * `GET /announcements/audience/excluded-project-keys` response: the
 * read-only, backend-configured denylist of project keys that never receive
 * an "All customer projects" customer announcement (see
 * CSM_ANNOUNCEMENT_EXCLUDED_PROJECT_KEYS). Never null, even when nothing is
 * configured — always a real (possibly empty) array.
 */
export interface BeExcludedProjectKeysResponse {
  excludedProjectKeys: string[];
}

/** `POST /cases/{id}/call-requests/search` request body. */
export interface BeSearchCallRequestsPayload {
  filters?: {
    states?: BeCallRequestStateKey[];
  };
  pagination?: {
    offset?: number;
    /** Default 20, max 100. */
    limit?: number;
  };
}

/** `POST /cases/{id}/call-requests/search` response. */
export interface BeSearchCallRequestsResponse {
  callRequests: BeCallRequestView[];
  total: number;
  offset: number;
  limit: number;
}

/**
 * `PATCH /cases/{caseId}/call-requests/{callRequestId}` request body.
 * `state` selects the transition; the optional fields below are interpreted
 * according to the target `state`:
 * - `scheduled` (agent schedule/reschedule): `meetingDate` + `durationInMinutes`
 *   required, `assignee` optional.
 * - `wso2_rejected` (agent reject) / `canceled`: `cancellationReason` optional
 *   (used as the reject/cancel reason).
 * - `concluded`: agent "send call notes" supplies `notes` (plus optional
 *   `plan`/`attendees`/`actionItems`/`actualDurationMin`); agent "mark as
 *   completed" sends no notes at all.
 * - `pending_on_wso2` (reschedule request back to the customer): `utcTimes` +
 *   `durationInMinutes`.
 */
export interface BeUpdateCallRequestPayload {
  state: BeCallRequestStateKey;
  /** Used as the reject/cancellation reason for `wso2_rejected`/`canceled`. */
  cancellationReason?: string;
  /** Updated preferred UTC datetimes (used when `state` is `pending_on_wso2`). */
  utcTimes?: string[];
  /** Updated duration in minutes (min 1); used for `pending_on_wso2`/`scheduled`. */
  durationInMinutes?: number;
  /** UTC datetime (ISO string) the call is scheduled for; required for `scheduled`. */
  meetingDate?: string;
  /** Agent (or team) assigned to run the call; used for `scheduled`. */
  assignee?: string;
  /** Call notes for `concluded`. Optional: "Mark as completed" concludes a call
   * with none (the backend then only accepts it for a scheduled / notes-pending
   * call); "Send call notes" always supplies them. */
  notes?: string;
  /** Follow-up plan recorded alongside the call notes; used for `concluded`. */
  plan?: string;
  /** Attendee list recorded alongside the call notes; used for `concluded`. */
  attendees?: string;
  /** Action items recorded alongside the call notes; used for `concluded`. */
  actionItems?: string;
  /** Actual call duration in minutes; used for `concluded`. */
  actualDurationMin?: number;
}

/** `PATCH /cases/{caseId}/call-requests/{callRequestId}` response. */
export interface BeUpdateCallRequestResponse {
  message?: string;
  callRequest?: {
    id: string;
    updatedOn?: string;
    updatedBy?: string;
  };
}

// ---------------------------------------------------------------------------
// Tasks — a lightweight, case-scoped to-do item (distinct from call requests
// and change requests: no multi-stage lifecycle). Only 2 real live `state`
// values are seen in this org's data (`OPEN`/`CLOSED`); `OTHER` is a genuine
// fallback for undocumented raw values and must be handled, not treated as
// unreachable. `dueDate` is sparsely populated (~13% of records) — render its
// absence as a normal, expected case rather than a broken layout.
// ---------------------------------------------------------------------------

export type BeTaskState = "OPEN" | "CLOSED" | "OTHER";

/** A task list item returned by `POST /cases/{caseId}/tasks/search`. */
export interface BeTaskSummary {
  id: string;
  subject: string;
  state: BeTaskState | null;
  dueDate: string | null;
  assignedTo: BeEntityRef | null;
  updatedOn: string;
}

/** `POST /cases/{caseId}/tasks/search` request payload. */
export interface BeCaseTasksSearchPayload {
  pagination?: BePagination;
}

/** `POST /cases/{caseId}/tasks/search` response. */
export interface BeListCaseTasksResponse {
  tasks: BeTaskSummary[];
  total: number;
  offset: number;
  limit: number;
}

/**
 * `GET /tasks/{id}` response. `visibleToCustomer` is confirmed `false` on
 * every sampled record for this org — it is shown as a plain fact, never used
 * to drive conditional UI.
 */
export interface BeTaskDetail {
  id: string;
  subject: string;
  state: BeTaskState | null;
  dueDate: string | null;
  visibleToCustomer: boolean;
  assignedTo: BeEntityRef | null;
  requestType: string | null;
  requestTypeLabel: string | null;
  environment: string | null;
  environmentLabel: string | null;
  product: BeEntityRef | null;
  parentCase: BeCaseNumberRef | null;
  createdOn: string;
  updatedOn: string;
}

/** `POST /cases/{caseId}/tasks` request body. Only `subject` is required. */
export interface BeCreateCaseTaskPayload {
  subject: string;
  /** ISO date-time; null/absent when the task carries no due date. */
  dueDate?: string | null;
  /** Email of the engineer to assign the new task to. */
  assignedToEmail?: string | null;
  /** Whether the task should be visible to the customer. */
  visibleToCustomer?: boolean | null;
}

/**
 * Fields never allowed alongside another `PATCH /tasks/{id}` variant — mirrors
 * {@link BeCaseUpdateNever}'s exactly-one-field pattern for the case PATCH.
 */
interface BeUpdateTaskNever {
  state?: never;
  assignedToEmail?: never;
  dueDate?: never;
}

/**
 * Request body for `PATCH /tasks/{id}`. **Exactly one** of `state` /
 * `assignedToEmail` / `dueDate` is sent per call — the backend rejects zero
 * or more than one.
 */
export type BeUpdateTaskPayload =
  | (Omit<BeUpdateTaskNever, "state"> & { state: string })
  | (Omit<BeUpdateTaskNever, "assignedToEmail"> & { assignedToEmail: string })
  | (Omit<BeUpdateTaskNever, "dueDate"> & { dueDate: string });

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

/** One active member of a group (`GET /groups/{id}`). */
export interface BeGroupMember {
  /** The member's user id. */
  id: string;
  name: string;
  email?: string | null;
  /** INTERNAL, EXTERNAL, ... ; null when unset. */
  userType?: string | null;
  /** `"lead"` when the user leads the group, else `"member"`. */
  role?: "member" | "lead" | string | null;
}

/** `GET /groups/{id}` response: a group and its active members (name order). */
export interface BeGroupDetail {
  id: string;
  name: string;
  description?: string | null;
  /** The group email. */
  email?: string | null;
  manager?: { id: string; name: string } | null;
  members: BeGroupMember[];
  /** Number of members. */
  total: number;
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
 * them: the live ServiceNow CR form has no `Service`/`Service offering`/
 * `Configuration item`/`Risk` fields at all (see
 * `notes/2026-08-19-sn-prod-cr-form-spec.md` in the planning repo). The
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

// ---------------------------------------------------------------------------
// Change-request reference lookups (ServiceNow CMDB — groups, IT services,
// service offerings, configuration items). Each search response carries no
// `hasMore` (same as change requests), so these don't extend
// BeSearchResponseBase.
// ---------------------------------------------------------------------------

/** `GET /attachments/limits`: the sizes entity-service enforces. */
export interface BeAttachmentLimits {
  /** Largest single attachment, in bytes. */
  maxFileBytes: number;
  /** Most inline-image bytes in one comment or description, and the largest single image. */
  maxInlineImagesTotalBytes: number;
  /** Files above this many bytes are downloaded straight from storage; 0 when direct transfers are off. */
  directTransferThresholdBytes: number;
}

export interface BeGroup {
  id: string;
  name: string;
  active: boolean;
  parent?: BeEntityRef | null;
}

export interface BeGroupSearchPayload {
  filters?: {
    searchQuery?: string;
    /** Only groups that are the support group of at least one service — the
     * groups an incident may be assigned to on create. Omitted (not `false`)
     * when unset, so older callers send the same body as before. */
    supportGroupsOnly?: boolean;
    /** Only the extra groups an incident may be assigned to besides the
     * support groups (the security operations group). Wins over
     * `supportGroupsOnly`. Omitted when unset. */
    incidentExtraGroupsOnly?: boolean;
  };
  pagination: BePagination;
}

export interface BeGroupSearchResponse {
  groups: BeGroup[];
  total: number;
  limit: number;
  offset: number;
}

// ---------------------------------------------------------------------------
// Roles & teams — the platform's own directory catalogues (`/roles/search`,
// `/teams/search`). Unlike `BeGroup` above, which is a live query against the
// backing data source's assignment groups, these two are curated vocabularies:
// `/roles/search` is the set of assignable role keys that
// `UserSearchFilters.roleIds` accepts, and `/teams/search` is the team
// registry. A team's `id` is its registry key (e.g. "alpha"), not a UUID —
// registry keys are stable across environments, whereas the backing group's id
// is not, which is why the key is what this API exposes.
// ---------------------------------------------------------------------------

export interface BeRole {
  id: string;
  name: string;
}

export interface BeRoleSearchPayload {
  filters?: { searchQuery?: string };
  pagination?: BePagination;
}

export interface BeRoleSearchResponse {
  roles: BeRole[];
  total: number;
  limit: number;
  offset: number;
}

export interface BeTeam {
  /** Registry team key, e.g. "alpha" — not the backing group's UUID. */
  id: string;
  name: string;
  family?: string;
  /** The backing CRE (Customer Renewal & Expansion) group's id, reformatted
   * as this platform's UUID — present only when the deployment's team
   * registry has one configured for this team. This is the id a `creTeam`
   * case filter entry actually needs (see
   * `BE_CURRENT_USER_FILTER_PLACEHOLDER`-style team filter substitution in
   * `teamFilterPlaceholder.ts`) — never `id` above, which is just the
   * registry key. */
  creGroupId?: string;
  /** The backing SRE (Site Reliability Engineering) group's id, reformatted
   * as this platform's UUID — present only when the deployment's team
   * registry has one configured for this team. This is the id an `sreTeam`
   * case filter entry actually needs — never `id` above, which is just the
   * registry key. */
  sreGroupId?: string;
}

export interface BeTeamSearchPayload {
  filters?: { searchQuery?: string };
  pagination?: BePagination;
}

/** One row of `GET /teams/{id}/members` — the team's real CRE/SRE roster
 * (role "lead"/"member"), not the registry entry `BeTeam` above describes. */
export interface BeTeamMember {
  name: string;
  email: string;
  role: string;
}

/** `GET`/`PATCH /teams/{id}` response — the team's own id/name/type plus its
 * configured Google Chat space link, `null` when unset. A single generic
 * team resource (mirroring `BeSnUserDetail`/`GET /users/{id}`) rather than a
 * dedicated `/teams/{id}/chat-webhook` shape — `chatWebhookUrl` is the only
 * settable field today. */
export interface BeTeamDetail {
  id: string;
  name: string;
  type: string;
  chatWebhookUrl: string | null;
}

/** `PATCH /teams/{id}` request body. `chatWebhookUrl` is the only settable
 * field today and is required. */
export interface BeUpdateTeamPayload {
  chatWebhookUrl: string;
}

export interface BeAssignTeamLeadPayload {
  userId: string;
}

/** `PATCH /users/{id}` request body — both fields optional, at least one
 * required. See `apps/csm-portal/backend`'s own CLAUDE.md: restricted to
 * cs_engineer/admin, for updating someone else's profile by id.
 *
 * makeInternal is narrower: admin-only, and only for a @wso2.com target --
 * true grants the "internal" role and revokes the external-side role set,
 * the only way to actually change the backend's user_type. Combinable with
 * timeZone/phone in the same call, or sent alone.
 *
 * active is admin-only too: true activates, false deactivates the user. The
 * backend refuses an admin deactivating their own account. */
export interface BeUpdateUserPayload {
  timeZone?: string;
  phone?: string;
  makeInternal?: boolean;
  active?: boolean;
}

export interface BeTeamSearchResponse {
  teams: BeTeam[];
  total: number;
  limit: number;
  offset: number;
}

export interface BeItService {
  id: string;
  name?: string | null;
  class?: string | null;
  businessCriticality?: string | null;
  serviceClassification?: string | null;
  supportGroup?: BeEntityRef | null;
}

export interface BeItServiceSearchPayload {
  /** `ids` narrows to those services. Absent or empty means no id filter (the
   * whole catalogue), so callers must not send an empty list. Max 200. */
  filters?: { searchQuery?: string; ids?: string[] };
  pagination: BePagination;
}

export interface BeItServiceSearchResponse {
  services: BeItService[];
  total: number;
  limit: number;
  offset: number;
}

export interface BeServiceOffering {
  id: string;
  name: string;
  service?: BeEntityRef | null;
}

export interface BeServiceOfferingSearchPayload {
  /** Narrow to offerings under a specific service (its portal UUID). */
  filters?: { serviceIds?: string[]; searchQuery?: string };
  pagination: BePagination;
}

export interface BeServiceOfferingSearchResponse {
  serviceOfferings: BeServiceOffering[];
  total: number;
  limit: number;
  offset: number;
}

export interface BeConfigurationItem {
  id: string;
  name?: string | null;
  description?: string | null;
  class?: string | null;
}

export interface BeConfigurationItemSearchPayload {
  filters?: { searchQuery?: string };
  pagination: BePagination;
}

export interface BeConfigurationItemSearchResponse {
  configurationItems: BeConfigurationItem[];
  total: number;
  limit: number;
  offset: number;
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

// ---------------------------------------------------------------------------
// Incidents (ServiceNow data source only). Unlike change requests, every
// enum here is UPPER_SNAKE_CASE on the wire (matches
// apps/csm-portal/backend/internal/handler/incidents.go's validation maps
// exactly) — don't copy change requests' lowercase convention for these.
// ---------------------------------------------------------------------------

export type BeIncidentPriority = "CRITICAL" | "HIGH" | "MODERATE" | "LOW" | "PLANNING";

export type BeIncidentState =
  | "NEW"
  | "IN_PROGRESS"
  | "ON_HOLD"
  | "RESOLVED"
  | "CLOSED"
  | "CANCELLED";

export type BeIncidentCategory = "INQUIRY" | "SERVICE_INTERRUPTION" | "SECURITY";

export type BeIncidentSubcategory =
  | "DHCP"
  | "ORACLE"
  | "CPU"
  | "KEYBOARD"
  | "DOS_DDOS"
  | "PRIVILEGE_ESCALATIONS"
  | "THREAT_INTELLIGENCE"
  | "SCANS_AND_PROBES"
  | "APPLICATION_SECURITY"
  | "CONFIG_CHANGE_REQUEST"
  | "IP_ADDRESS"
  | "FULL_OUTAGE"
  | "SQL_SERVER"
  | "SLOWNESS"
  | "MEMORY"
  | "MOUSE"
  | "PRIVACY"
  | "DATA_BREACH"
  | "SYSTEM_COMPROMISES"
  | "DNS"
  | "OS"
  | "DISK"
  | "VPN"
  | "MALWARE"
  | "VULNERABILITY"
  | "UNAUTHORIZED_ACCESS"
  | "IDENTITY_PROTECTION"
  | "PHISHING"
  | "IMPROPER_CONFIGURATION"
  | "INFORMATION_REQUEST"
  | "DB2"
  | "PARTIAL_OUTAGE"
  | "EMAIL"
  | "MONITOR"
  | "WIRELESS";

export type BeIncidentContactType =
  | "SELF_SERVICE"
  | "EMAIL"
  | "WALK_IN"
  | "AZURE"
  | "EMAIL_INTERNAL"
  | "SITE_247"
  | "DIRECT"
  | "PHONE"
  | "SENTINEL"
  | "VIRTUAL_AGENT"
  | "CHAT"
  | "EMAIL_EXTERNAL";

export type BeIncidentImpact = "HIGH" | "MEDIUM" | "LOW";
export type BeIncidentUrgency = "HIGH" | "MEDIUM" | "LOW";

/** List-item shape for an incident (`POST /incidents/search`). */
export interface BeIncident {
  id: string | null;
  number: string | null;
  openedOn: string | null;
  subject: string | null;
  caller?: BeEntityRef | null;
  priority: BeIncidentPriority | null;
  state: BeIncidentState | null;
  category: BeIncidentCategory | null;
  /** The generic parent link (`work_item.parent_id`): a case, change request,
   * problem or incident, with no type on the ref to tell which. */
  parent?: BeEntityRef | null;
  /** The incident this one is a child of (`incident.parent_incident_id`,
   * ServiceNow's `parent_incident`); `name` is its number. Resolving the
   * parent resolves its open children. */
  parentIncident?: BeEntityRef | null;
  assignmentGroup?: BeEntityRef | null;
  assignedTo?: BeEntityRef | null;
  /** The incident's service; absent or null when it has none (the list endpoint returns it). */
  service?: BeEntityRef | null;
  createdOn?: string;
  createdBy?: string;
  updatedOn?: string;
  updatedBy?: string;
  /** A smart incident: one incident the AI raised for a group of alerts with one root cause. */
  smart?: boolean;
}

export interface BeIncidentWatchListItem {
  id: string;
  name: string;
  email: string;
}

/**
 * `GET /incidents/{id}` — the search view plus the fields only the detail
 * endpoint returns (subcategory, service/serviceOffering/configurationItem,
 * contactType, impact/urgency, the changeRequest/problem/causedBy links,
 * comments, and the watch list).
 */
export interface BeIncidentDetail extends BeIncident {
  /** ServiceNow's incident.description field — the full free-text body, separate from the shorter Subject. */
  description?: string | null;
  subcategory?: BeIncidentSubcategory | null;
  service?: BeEntityRef | null;
  serviceOffering?: BeEntityRef | null;
  configurationItem?: BeEntityRef | null;
  contactType?: BeIncidentContactType | null;
  impact?: BeIncidentImpact | null;
  urgency?: BeIncidentUrgency | null;
  environment?: string | null;
  changeRequest?: BeEntityRef | null;
  problem?: BeEntityRef | null;
  causedBy?: BeEntityRef | null;
  additionalComments?: string | null;
  workNotes?: string | null;
  watchList?: BeIncidentWatchListItem[];
  /** Service-request cases whose parent points to this incident. */
  linkedServiceRequests?: BeLinkedServiceRequestRef[] | null;
  /**
   * Present once this incident has been handed off to a specialist group
   * (via `POST /incidents/{id}/specialist-handoffs` or the equivalent
   * ServiceNow UI action), `null` otherwise. See
   * {@link BeSpecialistHandoffSummary}.
   */
  specialistHandoff?: BeSpecialistHandoffSummary | null;
  /** Whether "Escalate to specialist team" applies now (In Progress, a
   * routed service, not already with its Special Ops group) -- ServiceNow's
   * canEscalateToSpecialOps. Absent when the backend does not say
   * (ServiceNow data source), in which case the action stays offered. */
  canHandOffToSpecialist?: boolean;
  /** Set once the incident is resolved, and kept through Closed and a
   * re-open. Normally a {@link BeIncidentResolutionCode}; an unmapped stored
   * value comes through as-is. */
  resolutionCode?: string | null;
  /** The close notes. */
  resolutionNotes?: string | null;
  /** Display name of whoever resolved it. */
  resolvedBy?: string | null;
  resolvedOn?: string | null;
  /** True when this incident was resolved because its parent incident was
   * (the cascade copies the parent's resolution code), false once it is
   * resolved on its own. */
  resolvedWithParent?: boolean;
}

/**
 * `POST /incidents` body. `callerId`, `category`, `serviceId`, `impact`,
 * `urgency`, and `subject` are required by the backend
 * (`validateCreateIncidentBody` in incidents.go); everything else is
 * optional. There is no `priority` field here — ServiceNow computes it
 * server-side from `impact` × `urgency`, so it only ever appears on read
 * (see {@link BeIncident.priority}).
 */
export interface BeCreateIncidentPayload {
  callerId: string;
  category: BeIncidentCategory;
  subcategory?: BeIncidentSubcategory;
  serviceId: string;
  serviceOfferingId?: string;
  configurationItemId?: string;
  contactType?: BeIncidentContactType;
  impact: BeIncidentImpact;
  urgency: BeIncidentUrgency;
  /** Optional. When sent it must be the support group of some service (the
   * backend 400s otherwise). When omitted the backend uses `serviceId`'s
   * support group, else the Default service's support group. */
  assignmentGroupId?: string;
  assignedEngineerId?: string;
  subject: string;
  watchList?: string[];
  additionalComments?: string;
  workNotes?: string;
  parentId?: string;
  /** Links this incident to another incident as its parent (ServiceNow's
   * dedicated `parent_incident` self-reference on the Incident table) —
   * distinct from the generic `parentId` above, which links to a case,
   * change request, or problem instead. */
  parentIncidentId?: string;
  changeRequestId?: string;
  problemId?: string;
  causedById?: string;
  environment?: string;
}

/**
 * `GET /incidents/create-defaults` — what the create form falls back to when
 * the picked Service has no support group of its own: the Default service and
 * its support group (the "default team"). Either is `null` when not configured.
 */
export interface BeIncidentCreateDefaults {
  defaultServiceId: string | null;
  defaultGroup: BeEntityRef | null;
}

/** `POST /incidents` response — the created identifiers. */
export interface BeCreateIncidentResponse {
  message: string;
  incident: {
    id: string;
    number: string;
    createdOn: string;
    createdBy: string;
  };
}

/**
 * Resolution code for an incident moving to `RESOLVED`/`CLOSED`. Only accepted
 * by `PATCH /incidents/{id}` alongside `state: "RESOLVED"` or `"CLOSED"`.
 * Closed to the backend's domain keys for the backing data source's real
 * 6-value choice list (see `INCIDENT_RESOLUTION_CODE_LABELS` for display text).
 */
export type BeIncidentResolutionCode =
  | "SOLVED_WORKAROUND"
  | "SOLVED_PERMANENTLY"
  | "NOT_SOLVED_NOT_REPRODUCIBLE"
  | "FALSE_ALARM"
  | "DUPLICATE"
  | "NOT_ACTIONABLE";

/**
 * `PATCH /incidents/{id}` body (`minProperties: 1`). Covers the in-scope
 * subset the Edit dialog sends; the full `UpdateIncidentPayload` schema also
 * documents `resolvedById`, left out here. `resolutionCode` /
 * `resolutionNotes` are required to move an incident to `RESOLVED`/`CLOSED`
 * (those two state values are refused without them), and are read back on
 * {@link BeIncidentDetail}. Moving an incident to `RESOLVED` also resolves its
 * open child incidents, in the same update.
 */
export interface BeUpdateIncidentPayload {
  subject?: string;
  category?: BeIncidentCategory;
  subcategory?: BeIncidentSubcategory;
  contactType?: BeIncidentContactType;
  impact?: BeIncidentImpact;
  urgency?: BeIncidentUrgency;
  state?: BeIncidentState;
  resolutionCode?: BeIncidentResolutionCode;
  resolutionNotes?: string;
  // Reference/note fields are `nullable: true` on the documented schema — the
  // portal sends an explicit `null` to clear one (e.g. unassign an engineer),
  // as distinct from omitting the field entirely, which the BE treats as
  // "leave unchanged".
  serviceId?: string | null;
  serviceOfferingId?: string | null;
  configurationItemId?: string | null;
  assignmentGroupId?: string | null;
  assignedEngineerId?: string | null;
  /**
   * Full replacement watch list, as platform user UUIDs. An explicitly empty
   * array is meaningful and clears the watch list; omitting the key leaves it
   * unchanged. It overwrites whatever is stored, so a page working from a stale
   * copy drops watchers added since: prefer `addWatchers` / `removeWatchers`.
   * Not combinable with them.
   */
  watchList?: string[];
  /**
   * Users to add to the watch list (platform user UUIDs), applied by the backend
   * against the list stored at that moment, so concurrent changes are kept.
   * PostgreSQL data source only. May be sent with `removeWatchers` and other
   * fields.
   */
  addWatchers?: string[];
  /** Users to remove from the watch list; the counterpart of `addWatchers`. */
  removeWatchers?: string[];
  /**
   * Open outages of the incident to close in the same request as a move to
   * RESOLVED, CLOSED or CANCELLED. Every open outage must be listed or the
   * backend refuses the move (409, naming the outage). `end` is a backend
   * `YYYY-MM-DD HH:mm:ss` UTC string; omitted means now.
   */
  closeOutages?: { outageId: string; end?: string }[];
  workNotes?: string | null;
  additionalComments?: string | null;
  /** The generic parent (`work_item.parent_id`), not the parent incident. */
  parentId?: string | null;
  /** The parent incident (see {@link BeIncident.parentIncident}). The backend
   * 400s on the incident itself or one of its own descendants. */
  parentIncidentId?: string | null;
  changeRequestId?: string | null;
  problemId?: string | null;
  causedById?: string | null;
  environment?: string | null;
  /** The incident report (HTML); replaces what is stored. Write-only: the detail does not read it back. */
  incidentReport?: string;
}

/** `PATCH /incidents/{id}` response — the full updated incident. */
export interface BePatchIncidentResponse {
  message: string;
  incident: BeIncidentDetail;
}

/**
 * `field` enum accepted by an incident search's generic `filters` array —
 * mirrors the entity-service's `incidentFilterFieldSet` (see
 * `incident_filters.go`) exactly. The Incidents filter bar builds controls for
 * all of them except `madeSla`.
 */
export type BeIncidentFieldFilterField =
  | "state"
  | "assignmentGroupId"
  | "businessServiceId"
  | "createdOn"
  | "slaViolated"
  | "madeSla"
  | "productName"
  | "assignedUserId"
  /** PostgreSQL only: incident category labels, `in`. */
  | "category"
  /** PostgreSQL only: last update, `gte`/`lte`. */
  | "updatedOn";

/**
 * `op` enum accepted by an incident search's generic `filters` array,
 * independent of `field` — mirrors `incidentFilterOpSet` in
 * `incident_filters.go`. Field/op compatibility is enforced only on the
 * backend, not narrowed here.
 */
export type BeIncidentFieldFilterOp = "in" | "gte" | "lte" | "eq";

/** One entry in an incident search's generic `filters` array — same "field
 * op values" shape as {@link BeCaseFieldFilter}, scoped to incidents' own
 * field/op allow-list. */
export interface BeIncidentFieldFilter {
  field: BeIncidentFieldFilterField;
  op: BeIncidentFieldFilterOp;
  values?: string[];
}

export interface BeIncidentSearchPayload {
  filters?: {
    searchQuery?: string;
    priorities?: BeIncidentPriority[];
    /** Matches the generic parent (`work_item.parent_id`). */
    parentIds?: string[];
    /** Child incidents of these incident ids (`incident.parent_incident_id`).
     * PostgreSQL only. */
    parentIncidentIds?: string[];
    /**
     * A single incident number (e.g. "INC0090472"); matches exactly. Routed
     * as a first-class filter rather than through the free-text searchQuery
     * scan.
     */
    number?: string;
    /**
     * The generic field/op/values filter array (see {@link BeIncidentFieldFilter}).
     * This is the ONLY way to express `state`, `assignmentGroupId`,
     * `businessServiceId`, `createdOn`, `slaViolated`, `madeSla`, and
     * `productName` — the backend's `SearchIncidentsRequest.filters` has no
     * flat named keys for any of these (there used to be `slaViolated`/
     * `startCreatedDate`/`endCreatedDate`/`productNames` scalars here, but
     * the backend now rejects them as unknown fields; always route through
     * this array instead). `searchQuery`/`priorities`/`parentIds`/
     * `parentIncidentIds`/`number` above remain flat — only those five.
     */
    filters?: BeIncidentFieldFilter[];
    /** OR groups (PostgreSQL only): each branch's filters ANDed, branches OR'd. */
    anyOf?: Array<{ filters: Array<{ field: string; op: "in"; values: string[] }> }>;
    /** Only smart incidents (PostgreSQL only; the ServiceNow data source refuses it). */
    smartOnly?: boolean;
  };
  sortBy?: {
    field?: "createdOn" | "updatedOn" | "openedOn";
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

export interface BeIncidentSearchResponse {
  incidents: BeIncident[];
  total: number;
  limit: number;
  offset: number;
}

// ---------------------------------------------------------------------------
// SRE alerts (`/sre-alerts/*`): the alerts stored in entity-service's own alert
// table, each with a UUID `id` and a human number (`ALT000000042`). Not the
// ServiceNow incident_alert behind `/alerts/{id}`.
// ---------------------------------------------------------------------------

export type BeSreAlertTier = "priority" | "standard";
export type BeSreAlertIncidentFilter = "all" | "linked" | "unlinked";
export type BeSreAlertSortField = "receivedOn" | "number" | "severity" | "environment" | "service";

export interface BeSreAlertSearchPayload {
  filters?: {
    searchQuery?: string;
    environments?: string[];
    services?: string[];
    severities?: string[];
    sources?: string[];
    tiers?: BeSreAlertTier[];
    incident?: BeSreAlertIncidentFilter;
    /** UUID: only the alerts of this incident. */
    incidentId?: string;
    /** RFC3339, inclusive. */
    receivedFrom?: string;
    /** RFC3339, exclusive. */
    receivedTo?: string;
  };
  sortBy?: { field: BeSreAlertSortField; order: "asc" | "desc" };
  pagination?: { offset: number; limit: number };
}

/** One alert as the list returns it. Source, service, environment and metric name are "" (never null) when unset. */
export interface BeSreAlert {
  id: string;
  number: string;
  source: string;
  service: string;
  environment: string;
  metricName: string;
  /** Null when the source sent none. */
  severity: string | null;
  /** Null when the source sent none. */
  category: string | null;
  tier: BeSreAlertTier;
  receivedOn: string;
  createdOn: string;
  /** The incident the alert was grouped into; null when it isn't linked to one. */
  incident: BeSreAlertIncident | null;
}

/** The incident an SRE alert is linked to (the alert's incident_id), as the alert endpoints embed it. */
export interface BeSreAlertIncident {
  id: string;
  number: string;
  subject: string;
  /** Incident state enum text, e.g. NEW, IN_PROGRESS, RESOLVED, CLOSED, CANCELED. */
  state: string;
  priority: string | null;
  impact: string;
  urgency: string;
  openedOn: string | null;
}

/** A field an SRE alert's payload did not carry, and the default its source's transform used instead. */
export interface BeSreAlertDefaultedField {
  field: "service" | "metric_name" | "severity" | "category" | "environment";
  value: string;
}

export interface BeSreAlertDetail extends BeSreAlert {
  /** The source's own id for the alert, shared by its repeats; null when the source sent none. */
  alertIdentifier: string | null;
  /** The key the alert's queue message was stored under: the gateway's request id, else <queue>/<message id>. Null on alerts stored before it was kept. */
  deliveryId: string | null;
  /** The fields the payload did not carry and the default used for each, in the order filled; empty when it carried them all. */
  defaultedFields: BeSreAlertDefaultedField[];
  /** The source's request body as text, kept on every alert of a message; null when no body was stored. */
  rawBody: string | null;
}

export interface BeSreAlertSearchResponse {
  alerts: BeSreAlert[];
  total: number;
  offset: number;
  limit: number;
}

/**
 * Why an incident's deployment panel lists alerts or not: `listed` (its first alert names a deployment; the list may
 * still be empty), `no_alerts` (no alert is linked), `no_deployment` (the first alert has a blank service or
 * environment) or `default_service` (the incident is on the default service, so its service name is no deployment).
 */
export type BeDeploymentAlertsStatus = "listed" | "no_alerts" | "no_deployment" | "default_service";

/** `GET /incidents/{id}/deployment-alerts`: other alerts from the same deployment around the incident's first alert. */
export interface BeIncidentDeploymentAlerts {
  status: BeDeploymentAlertsStatus;
  /** The deployment's service, lower case and trimmed; empty unless `status` is `listed`. */
  service: string;
  /** The deployment's environment, lower case and trimmed; empty unless `status` is `listed`. */
  environment: string;
  windowStart: string | null;
  windowEnd: string | null;
  /** Oldest first, at most 100; never the incident's own alerts. */
  alerts: BeSreAlert[];
  /** Every match; can exceed `alerts.length`. */
  total: number;
}

/** One alert a smart incident's root cause names as its evidence. */
export interface BeSmartEvidenceAlert {
  alertId: string;
  alertNumber: string;
}

/** A root cause of a smart incident, ranked by the AI analysis (1 = most likely). */
export interface BeSmartRootCause {
  rank: number;
  description: string;
  /** 0-100. */
  confidenceScore: number;
  evidence: BeSmartEvidenceAlert[];
}

/** An alert grouped into a smart incident, with the per-alert incident it raised (if any). */
export interface BeSmartIncidentMember {
  alertId: string;
  alertNumber: string;
  source: string;
  metricName: string;
  severity: string;
  receivedOn: string | null;
  incidentId?: string;
  incidentNumber?: string;
  incidentState?: string;
}

/** The smart incident side of an incident: what the AI grouped and why. */
export interface BeSmartIncidentDetail {
  title: string;
  summary: string;
  reasoning: string;
  aiGenerated: boolean;
  /** True for the group of alerts the analysis could not place under a root cause. */
  leftover: boolean;
  mode: string;
  analysisStatus: string;
  service: string;
  environment: string;
  windowStart: string;
  windowEnd: string;
  rootCauses: BeSmartRootCause[];
  members: BeSmartIncidentMember[];
}

/** A smart incident an incident's alerts were grouped into. */
export interface BeSmartIncidentRef {
  incidentId: string;
  number: string;
  subject: string;
  state: string;
}

/**
 * `GET /incidents/{id}/smart-incident`: `smartIncident` is set when the incident is a smart incident; `partOf` lists
 * the smart incidents that grouped this incident's alerts (resolving one resolves this incident too).
 */
export interface BeIncidentSmartIncident {
  incidentId: string;
  smartIncident: BeSmartIncidentDetail | null;
  partOf: BeSmartIncidentRef[] | null;
}

/** Distinct filter values of the alerts received in the last 30 days. */
export interface BeSreAlertFacets {
  environments: string[];
  services: string[];
  severities: string[];
  sources: string[];
}

// ---------------------------------------------------------------------------
// Problems (SRE-owned; ServiceNow data source only). Enum casing mirrors
// incidents (UPPER_SNAKE_CASE on the wire), not change requests.
// ---------------------------------------------------------------------------

export type BeProblemState =
  | "NEW"
  | "ASSESS"
  | "ROOT_CAUSE_ANALYSIS"
  | "FIX_IN_PROGRESS"
  | "RESOLVED"
  | "CLOSED";

/**
 * A reference to another record embedded within a problem. Deliberately
 * generic (id + number only, no record-type discriminant): the backend does
 * not tag these with a type, and `originCase` in particular can point at
 * either a Case or an Incident depending on the underlying data despite its
 * name. Render as a plain, non-navigable reference unless the caller
 * independently knows the target record type and has a route for it.
 */
export interface BeProblemRef {
  id: string;
  number?: string;
}

/**
 * List-item shape for `POST /problems/search`. Includes `state` plus the
 * assignment refs alongside id/number/subject; full record detail (priority,
 * category, resolution fields, etc.) is still only on `GET /problems/{id}`
 * (see {@link BeProblemDetail}).
 */
export interface BeProblemSearchView {
  id: string;
  number?: string;
  subject?: string;
  state?: BeProblemState;
  assignmentGroup?: BeEntityRef | null;
  /** The problem's own service, else its primary incident's. */
  service?: BeEntityRef | null;
  assignedTo?: BeEntityRef | null;
}

/**
 * `field` enum accepted by a problem search's generic `filters` array —
 * mirrors the entity-service's `problemFilterFieldSet` (see
 * `problem_filters.go`) exactly. Notably smaller than incidents'/change
 * requests' own field sets — don't assume parity across resources.
 */
export type BeProblemFieldFilterField =
  | "state"
  | "assignmentGroupId"
  | "serviceId"
  | "assignedUserId";

/** `op` enum accepted by a problem search's generic `filters` array —
 * mirrors `problemFilterOpSet` in `problem_filters.go`; today every
 * supported field only accepts `"in"`. */
export type BeProblemFieldFilterOp = "in";

/** One entry in a problem search's generic `filters` array. */
export interface BeProblemFieldFilter {
  field: BeProblemFieldFilterField;
  op: BeProblemFieldFilterOp;
  values?: string[];
}

export interface BeProblemSearchFilters {
  searchQuery?: string;
  /**
   * A single problem number (e.g. "PRB0040192"); matches exactly. Routed as
   * a first-class filter rather than through the free-text searchQuery scan.
   */
  number?: string;
  /**
   * The generic field/op/values filter array (see {@link BeProblemFieldFilter}).
   * The only way to filter by state (`state`/`"in"`) or SRE team
   * (`assignmentGroupId`/`"in"`); the search body has no named `states`
   * field and the backend rejects unknown fields.
   */
  filters?: BeProblemFieldFilter[];
}

export interface BeProblemSearchPayload {
  filters?: BeProblemSearchFilters;
  pagination?: BePagination;
  /**
   * Skip counting every matching record: the response's `total` is then -1 and
   * only the requested page is read. For callers that never show a total
   * (the quick-nav palette lists a handful of hits). Needs an entity service
   * that declares the field; it rejects unknown request fields.
   */
  skipTotal?: boolean;
}

/** Note: mirrors the change-request/incident search responses — no `hasMore`. */
export interface BeProblemSearchResponse {
  problems: BeProblemSearchView[];
  total: number;
  limit: number;
  offset: number;
}

/**
 * `GET /problems/{id}` response. `originCase` / `primaryIncident` /
 * `linkedChangeRequest` are singular refs (each may reference a different
 * record type — see {@link BeProblemRef}); `linkedIncidents` is a genuine
 * one-to-many and must be rendered as a list, not a single value.
 */
export interface BeProblemDetail {
  id: string;
  number?: string;
  subject?: string;
  /** Free-text description of the problem. May be null/empty on many records — render blank gracefully, not as an awkward empty field. */
  description?: string | null;
  state?: BeProblemState;
  priority?: string | null;
  /** May be null/empty on many records — render blank gracefully, not as an awkward empty field. */
  category?: string | null;
  subcategory?: string | null;
  /** Despite the name, may reference an Incident rather than a Case. */
  originCase?: BeProblemRef | null;
  primaryIncident?: BeProblemRef | null;
  linkedIncidents?: BeProblemRef[];
  linkedChangeRequest?: BeProblemRef | null;
  assignedTo?: BeEntityRef | null;
  /** The problem's assignment group; null when it has none. */
  assignmentGroup?: BeEntityRef | null;
  resolutionCode?: string | null;
  causeNotes?: string | null;
  fixNotes?: string | null;
  workaround?: string | null;
  resolvedOn?: string | null;
  resolvedBy?: BeEntityRef | null;
  openedOn?: string | null;
  closedOn?: string | null;
}

/**
 * `PATCH /problems/{id}` body (ServiceNow data source only, `minProperties:
 * 1`). Two mutually-non-exclusive shapes in one payload: a `transition`
 * request may also carry any of the plain-field keys in the same call (this
 * is in fact required for `assess` on a bare New problem with no prior
 * owner — see `transition`'s own doc comment).
 */
export interface BeUpdateProblemPayload {
  /**
   * One of `assess` | `confirm` | `fix` | `resolve` | `close`, matching the
   * live 6-state forward chain `New -> Assess -> Root Cause Analysis -> Fix
   * in Progress -> Resolved -> Closed`. Deliberately typed as a plain
   * string, not a closed union, mirroring every layer below this one
   * (ServiceNow, Ballerina, Go entity-service, CSM BFF): a closed-enum
   * check here would swallow ServiceNow's own actionable "Invalid
   * transition: ...must be one of: ..." error behind a generic one. Do not
   * add client-side value validation beyond the state-machine-driven
   * button set already in `getNextProblemTransition`.
   *
   * A bare `assess` on a New problem with no existing owner 409s (a real
   * ServiceNow precondition: Problem Management requires an owner before
   * any state move) — pair it with `assignedToId` in the same request,
   * which is also enough on its own to trigger `assess` as a side effect
   * (see `assignedToId` below).
   */
  transition?: string;
  /**
   * Setting this on a New problem with no prior owner auto-promotes it to
   * Assess as a ServiceNow business-rule side effect, even with no
   * `transition` key present — the response (and the refetched detail)
   * always reflects the real resulting state, never the caller's
   * assumption.
   */
  assignedToId?: string | null;
  assignmentGroupId?: string | null;
  /** Free text; closest real field to "root cause". */
  causeNotes?: string;
  /** Free text; closest real field to a permanent-fix description. */
  fixNotes?: string;
  workaround?: string;
  /**
   * `YYYY-MM-DD HH:mm:ss`. Backed by the generic `task.due_date` column —
   * confirmed writable and persistent, but **not on the native ServiceNow
   * Problem form at all**, so a value set here won't be visible to an SRE
   * looking at the record in ServiceNow directly.
   */
  targetResolutionDate?: string;
}

/**
 * `PATCH /problems/{id}` response. Deliberately narrower than
 * `BeProblemDetail` — only the fields the update response actually
 * carries (`causeNotes`/`fixNotes`/`workaround`/`targetResolutionDate` are
 * not echoed back; refetch `GET /problems/{id}` to see them, which
 * `usePatchProblem` does automatically).
 */
export interface BeProblemUpdateView {
  id: string;
  updatedOn?: string;
  updatedBy?: string;
  state?: BeProblemState;
  resolutionCode?: string | null;
  assignedTo?: BeEntityRef | null;
  assignmentGroup?: BeEntityRef | null;
}

export interface BePatchProblemResponse {
  message: string;
  problem: BeProblemUpdateView;
}

/**
 * List-item shape for `POST /incident-tasks/search`. The detail page reads
 * `GET /incident-tasks/{id}` instead (`BeIncidentTaskDetail`).
 * `stateLabel` is a pre-humanized display string the data source already
 * resolves server-side — prefer it over trying to humanize `state` (a raw,
 * data-source-specific integer with no stable domain enum here; see the
 * `state` field's own doc comment).
 */
export interface BeIncidentTaskSearchView {
  id?: string;
  number?: string;
  subject?: string;
  /** Raw integer state value as a string, NOT a translated enum — the
   * underlying state choice list is inconsistent across task subtypes, so
   * there is no confirmed-complete, unambiguous domain enum to translate
   * through. Use `stateLabel` for display. */
  state?: string;
  stateLabel?: string;
  /** The parent incident this task belongs to. */
  incident?: BeCaseNumberRef | null;
  assignmentGroup?: BeEntityRef | null;
  assignedTo?: BeEntityRef | null;
}

/** `GET /incident-tasks/{id}` response: the search view plus the fields only
 * the detail page shows. */
export interface BeIncidentTaskDetail extends BeIncidentTaskSearchView {
  description?: string | null;
  /** CRITICAL | HIGH | MODERATE | LOW | PLANNING on Postgres. */
  priority?: string | null;
  openedOn?: string | null;
  closedOn?: string | null;
  closeNotes?: string | null;
}

/** incident_task_state_enum labels, as Postgres returns them in `state`. */
export type BeIncidentTaskState =
  | "PENDING"
  | "OPEN"
  | "WORK_IN_PROGRESS"
  | "CLOSED_COMPLETE"
  | "CLOSED_INCOMPLETE"
  | "CLOSED_SKIPPED";

/** `PATCH /incident-tasks/{id}` body; at least one field. Returns `BeIncidentTaskDetail`. */
export interface BeUpdateIncidentTaskPayload {
  state?: BeIncidentTaskState;
  closeNotes?: string;
}

/** `POST /incident-tasks/search` body. The only per-incident filter is the
 * generic `{ field: "incidentId", op: "in" }` entry; there is no flat key. */
export interface BeIncidentTaskSearchPayload {
  filters?: {
    searchQuery?: string;
    number?: string;
    filters?: { field: "state" | "assignmentGroupId" | "incidentId"; op: "in"; values: string[] }[];
  };
  pagination: { offset: number; limit: number };
}

/** Note: mirrors the problem/change-request/incident search responses — no `hasMore`. */
export interface BeIncidentTaskSearchResponse {
  incidentTasks: BeIncidentTaskSearchView[];
  total: number;
  limit: number;
  offset: number;
}

/**
 * `POST /problems` body (ServiceNow data source only). `subject` is the only
 * required field. There is no `priority` field — priority is not settable on
 * create (SN computes/defaults it server-side, confirmed by live testing), so
 * it's deliberately omitted here and from the create form.
 */
export interface BeCreateProblemPayload {
  subject: string;
  // Sanitized rich-text HTML (see sanitizeRichTextHtml), same convention as
  // BeCreateCaseRequest.description. Not yet forwarded to ServiceNow — see
  // entity-service's own CreateProblem doc comment.
  description?: string;
  category?: string;
  subcategory?: string;
  originCaseId?: string;
  primaryIncidentId?: string;
}

// ---------------------------------------------------------------------------
// Product vulnerabilities (managed-cloud; ServiceNow data source only)
// ---------------------------------------------------------------------------

/** Priority enum for product vulnerabilities. */
export type BeVulnerabilityPriority =
  | "info"
  | "low"
  | "medium"
  | "high"
  | "critical"
  | "unknown";

/**
 * Single product vulnerability as returned by both the search list and the
 * `GET /products/vulnerabilities/{id}` detail endpoint.
 */
export interface BeProductVulnerabilityView {
  id: string;
  cveId?: string;
  vulnerabilityId?: string;
  /** Priority label from the upstream (e.g. "High", "Critical"). */
  priority?: string;
  productName?: string | null;
  productVersion?: string | null;
  componentName?: string;
  version?: string;
  type?: string;
  componentType?: string | null;
  updateLevel?: string | null;
  useCase?: string | null;
  justification?: string | null;
  resolution?: string | null;
}

export interface BeSearchProductVulnerabilitiesFilters {
  searchQuery?: string;
  priority?: BeVulnerabilityPriority;
  productName?: string;
  productVersion?: string;
}

export interface BeSearchProductVulnerabilitiesPayload {
  filters?: BeSearchProductVulnerabilitiesFilters;
  pagination?: BePagination;
}

/** Note: the vulnerabilities search response carries no `hasMore`. */
export interface BeSearchProductVulnerabilitiesResponse {
  productVulnerabilities: BeProductVulnerabilityView[];
  total: number;
  limit: number;
  offset: number;
}

/**
 * Generic `{id, label}` pair entity-service uses for reference/choice-list
 * metadata (e.g. `GetVulnerabilityMeta`'s severities). `id` here is a
 * string-encoded integer (the upstream's own severity id scheme), not a
 * `BeVulnerabilityPriority` enum value — see `vulnerabilityMetaToPriority`
 * in `csm-security-center/utils/vulnerabilities.ts` for the mapping.
 */
export interface BeChoiceListItem {
  id: string;
  label: string;
}

/** Response of `GET /products/vulnerabilities/meta`. */
export interface BeVulnerabilityMetaResponse {
  severities: BeChoiceListItem[];
  /** Distinct products with their distinct versions; names and versions are
   *  the exact stored strings, sorted, so they match the search's exact
   *  `productName` / `productVersion` filters. `versions` may be empty. */
  products?: BeVulnerabilityMetaProduct[];
}

export interface BeVulnerabilityMetaProduct {
  name: string;
  versions: string[];
}

export type BeTimeCardState =
  | "pending"
  | "submitted"
  | "approved"
  | "rejected"
  | "processed"
  | "recalled";

export interface BeTimeCardRef {
  id: string;
  name: string;
}

export interface BeTimeCardCaseRef {
  id: string;
  name: string;
  number: string;
}

/**
 * A time card as returned by search and the mutation endpoints. Previously
 * documented as never echoing back category / issue complexity / hour
 * breakdown / lead comment, even though those are accepted on write — that
 * was wrong for issue complexity and the hour breakdown: confirmed live
 * against the real entity-service (`POST /time-cards/search`) that both come
 * back on every card, not just the one just created. `workLogComment` is also
 * echoed back — confirmed live separately. "Category" and any lead comment
 * other than {@link rejectionReason} are still write-only/unconfirmed.
 */
export interface BeTimeCardView {
  id: string;
  totalTime: number;
  /** ServiceNow rich-text HTML (same convention as the log-time form's
   * editor) — sanitize with `sanitizeRichTextHtml` before rendering. */
  workLogComment?: string;
  /**
   * The date the work was actually carried out (YYYY-MM-DD) — what the engineer
   * picked in the log form, so it can be in the past. This is the field to
   * display and to group/sort by ("the week this work happened").
   */
  workDate: string;
  /**
   * @deprecated Superseded by {@link workDate}; don't build new logic on it. It
   * currently reads the same underlying field, so the two hold the same value.
   */
  createdOn: string;
  hasBillable: boolean;
  state: BeTimeCardState;
  user?: BeTimeCardRef;
  /**
   * The approver who accepted the card — populated **only** when `state` is
   * `approved`. ServiceNow does not record who rejected a card, so this is null
   * for a `rejected` card (and for an undecided one); see {@link rejectionReason}.
   */
  approvedBy?: BeTimeCardRef | null;
  /**
   * The approver's comment when rejecting — populated **only** when `state` is
   * `rejected`, otherwise null. It's the only trace a rejection leaves: there is
   * no "rejected by" / "rejected on" field (a known backend gap).
   */
  rejectionReason?: string | null;
  project?: BeTimeCardRef;
  case?: BeTimeCardCaseRef;
  /**
   * The engineers eligible to decide this card (SN `approver_list`). Not in
   * the BFF's `openapi.yaml` (stale doc — `time-cards` responses are a raw
   * passthrough of the entity-service's `TimeCardView`, which does return
   * this), but confirmed present on the wire. Used to gate the "Review"
   * action in the UI: the backend 403s a decision from anyone not in this
   * list, regardless of team-lead status.
   */
  approvers?: BeTimeCardRef[];
  /** Per-activity whole minutes — confirmed live on `POST /time-cards/search`
   * responses, both for a just-created card and a pre-existing one. */
  timeAnalyzing?: number;
  timeSettingUp?: number;
  timeReproducingDebugging?: number;
  timeProvidingSolution?: number;
  timePatching?: number;
  /** Confirmed live on `POST /time-cards/search` responses. */
  issueComplexity?: string;
}

/**
 * `entity-service`'s `openapi.yaml` also documents a `caseId` filter here
 * (and it's genuinely implemented end-to-end, forwarded through to
 * ServiceNow) — deliberately omitted: confirmed live to be non-functional,
 * always returning `total: 0` even for a case with cards provably matching
 * that exact id. See the note on `useCaseTimeCards` in `useTimeCards.ts`
 * before re-adding it.
 */
export interface BeSearchTimeCardsFilters {
  projectIds?: string[];
  /** Only time cards logged against this case. */
  caseId?: string;
  /** Only time cards submitted by this user. */
  userId?: string;
  /** Only time cards submitted by any of these users (multi-engineer filter). */
  userIds?: string[];
  /** Only time cards this user is eligible to approve (SN `approver_list`);
   * the caller's own cards are excluded unconditionally when this is set. */
  approverId?: string;
  /** Only time cards actually approved by this user (SN `approved_by`). */
  approvedById?: string;
  /** ISO 8601 date (YYYY-MM-DD). */
  startDate?: string;
  /** ISO 8601 date (YYYY-MM-DD). */
  endDate?: string;
  states?: BeTimeCardState[];
}

export interface BeSearchTimeCardsPayload {
  filters?: BeSearchTimeCardsFilters;
  /** Defaults to updatedOn desc server-side when omitted. */
  sortBy?: { field: "workDate" | "updatedOn"; order: "asc" | "desc" };
  pagination?: BePagination;
}

export interface BeSearchTimeCardsResponse {
  timeCards: BeTimeCardView[];
  total: number;
  limit: number;
  offset: number;
}

export interface BeCreateTimeCardPayload {
  caseId: string;
  projectId: string;
  /** ISO 8601 date (YYYY-MM-DD). */
  date: string;
  /** Eligible approvers (approver_list). Must be non-empty. */
  approverIds: string[];
  isBillable?: boolean;
  issueComplexity?: string;
  workLogComment?: string;
  timeAnalyzing?: number;
  timeSettingUp?: number;
  timeReproducingDebugging?: number;
  timeProvidingSolution?: number;
  timePatching?: number;
}

/**
 * Either editable fields (no `state`), or a state transition (`state`:
 * "approved", or "rejected" with a `leadComment`) — mutually exclusive, per
 * the backend contract, and enforced server-side as submitter-only +
 * `submitted`-state-only (matches ServiceNow's own edit-in-place behavior).
 * Confirmed live: a content-fields PATCH with no `state` key persists and
 * round-trips correctly on the next search.
 */
export interface BeUpdateTimeCardPayload {
  state?: Extract<BeTimeCardState, "approved" | "rejected">;
  leadComment?: string;
  /** ISO 8601 date (YYYY-MM-DD). */
  date?: string;
  isBillable?: boolean;
  issueComplexity?: string;
  workLogComment?: string;
  timeAnalyzing?: number;
  timeSettingUp?: number;
  timeReproducingDebugging?: number;
  timeProvidingSolution?: number;
  timePatching?: number;
}

export interface BeTimeCardMutationResponse {
  message?: string;
  timeCard: BeTimeCardView;
}

export interface BeDeleteTimeCardResponse {
  message?: string;
}

// ---------------------------------------------------------------------------
// Users
// ---------------------------------------------------------------------------

/**
 * Minimal shape read out of `POST /users/search`'s response for the
 * email-to-id resolution lookup (see `useResolvedUserId`). The full response
 * is a `oneOf` (postgres `User` vs ServiceNow `SnUser` — see
 * `features/csm-users/types/csmUsers.ts`), but `id`/`email` are common to
 * both and are all this lookup reads.
 */
export interface BeUserSearchByEmailResponse {
  users?: Array<{ id: string; email: string }>;
}

// ---------------------------------------------------------------------------
// Dashboards
// ---------------------------------------------------------------------------

/**
 * Which resource a widget's filters search against — the widget resolves its
 * own data by issuing a `POST /{resourceType}s/search`-shaped request (see
 * `widgetResourceConfig.ts` for the real endpoint per type) with `filters`
 * forwarded verbatim.
 *
 * `service_request`, `security_report_analysis`, `announcement`, and
 * `engagement` are additional values of the case-search `type` field (see
 * `BeCaseType`/`ALL_CASE_TYPES` in `caseType.ts`) exposed as their own widget
 * resourceType alongside `case` itself — all five route to the same `POST
 * /cases/search`, the backend auto-injecting the implied `type` filter for
 * each at dashboard-load time when a widget doesn't already carry one
 * explicitly.
 */
export type BeWidgetResourceType =
  | "case"
  | "incident"
  | "change_request"
  | "account"
  | "project"
  | "user"
  | "time_card"
  | "problem"
  | "product_vulnerability"
  | "task"
  | "call_request"
  | "service_request"
  | "security_report_analysis"
  | "announcement"
  | "engagement"
  | "incident_task"
  | "case_feedback"
  | "plg_organization"
  | "plg_registration"
  | "product_discussion"
  | "mttr";

/**
 * How a widget's resolved data should be rendered. `pie` and `bar` both
 * resolve the same way `count` does, just once per slice — see
 * {@link BeDashboardWidget.slices} — differing only in how the frontend
 * renders the resolved data (wedges vs. bars), not in how it's fetched.
 * `line` is its own fixed resolution path — see {@link BeDashboardWidget.days}
 * and `useCaseVolumeTrendData` — always two named series (Opened/Closed),
 * never slice/groupBy configured.
 */
export type BeWidgetShape = "count" | "list" | "pie" | "bar" | "line";

/** Palette key a dashboard config can use to color a pie slice — the same
 * vocabulary `WidgetResourceConfig.iconColor` already uses elsewhere in this
 * system, so one dashboard has one consistent color language. */
export type BeWidgetPaletteColor =
  | "primary"
  | "secondary"
  | "success"
  | "error"
  | "info"
  | "warning";

/** One wedge of a `shape: "pie"` widget. Resolved by issuing this
 * resourceType's own `POST /{resourceType}s/search` with this slice's
 * `query` merged under the widget's own base `query` (this slice's keys win
 * on conflict) and `pagination: { limit: 1 }`, reading `total` — the exact
 * same mechanism `shape: "count"` uses, just once per slice. */
export interface BeDashboardPieSlice {
  label: string;
  /** Falls back to a fixed rotation over the same palette if omitted. */
  color?: BeWidgetPaletteColor;
  /** `null` when a hand-authored dashboard config's slice omits its own
   * `query` entirely — the backend's `PieSlice.Query` (a bare
   * `map[string]any`) has no load-time requirement that a slice carry one,
   * so it marshals to JSON `null` rather than `{}` when absent. Treat the
   * same as an empty object: this slice contributes only the widget's own
   * base `query` (see {@link BeDashboardWidget.query}). */
  query: Record<string, unknown> | null;
}

/** Aggregation granularity for a `case_feedback` trend/distribution widget's
 * `groupBy.bucket` and the matching `POST /cases/feedback/aggregate`
 * `bucket` request field. `"day"`/`"week"`/`"month"` bucket by submission
 * date; `"rating"` groups by rating value instead of time (each bucket's
 * `bucketStart` then carries the rating's own label, e.g. "Very Satisfied",
 * rather than a date); each `"reasons_*"` value groups by which free-text
 * reason was selected for that specific rating level (each bucket's
 * `bucketStart` then carries the reason's own label, e.g. "Unhelpful
 * support"). */
export type BeCaseFeedbackBucket =
  | "day"
  | "week"
  | "month"
  | "rating"
  | "reasons_very_dissatisfied"
  | "reasons_dissatisfied"
  | "reasons_neutral"
  | "reasons_satisfied"
  | "reasons_very_satisfied";

/** Only for shape "count" on resourceType "case": show the number of distinct
 * values of `field` among the widget's matching records instead of the record
 * total. Resolved by `useWidgetData` via one `POST /cases/aggregate` call whose
 * returned group count is the displayed number. Mutually exclusive with
 * `groupBy`/`slices` (backend-enforced at config-load time). */
export interface BeDashboardDistinctByConfig {
  /** What to count distinct values of (`account`, `state`, `severity` or
   * `type`) — forwarded as the aggregate request's `groupBy`. */
  field: string;
  /** Forwarded as the aggregate request's `maxGroups`. Always present on a
   * dashboard response (the backend fills in its default at load time). */
  maxGroups: number;
}

/** Alternative to {@link BeDashboardPieSlice}[] for shapes "pie"/"bar":
 * one server-side `POST /{resourceType}/aggregate` call instead of one
 * `search` per hand-authored slice. Mutually exclusive with `slices` —
 * the backend enforces exactly one of the two at config-load time. */
export interface BeDashboardGroupByConfig {
  /** The field to aggregate on — forwarded verbatim as that request's
   * `groupBy` key. Mutually exclusive with `bucket` (backend-enforced at
   * config-load time): a widget sets exactly one. Optional (rather than
   * required) only because of that mutual exclusivity — a `bucket`-configured
   * widget carries no `field` at all. */
  field?: string;
  /** Date-bucketed grouping instead of field-value grouping — the shape a
   * `case_feedback` trend/distribution widget uses (`shape: "bar"` or
   * `"pie"`). Mutually exclusive with `field`. Resolved by
   * `useCaseFeedbackTrendData`, a dedicated hook (not `useWidgetGroupByData`,
   * whose `POST {resourceType}/aggregate` request/response shape this
   * doesn't match) that calls `POST /cases/feedback/aggregate` with this
   * value and maps its bucketed response into the same per-slice
   * `PieSliceResult[]` shape every other pie/bar widget already renders. See
   * {@link BeCaseFeedbackBucket} for what each value means.
   *
   * `"severity"` is the parallel case for `resourceType: "mttr"` — its one
   * fixed bucket, resolved by `useMttrReportData` (`GET /reports/mttr`), not
   * `useCaseFeedbackTrendData`. */
  bucket?: BeCaseFeedbackBucket | "severity";
  /** Caps the number of returned buckets; anything beyond that rolls up
   * into the response's `othersCount`. Meaningless when `bucket` is set — a
   * date-bucketed aggregation has no "Others" folding. */
  maxGroups?: number;
  /** Label for the synthetic "everything else" bucket built from
   * `othersCount`. Defaults to `"Others"` when omitted. Meaningless when
   * `bucket` is set, same as `maxGroups`. */
  othersLabel?: string;
  /** Opts this widget into sending each bucket's click-through to THIS
   * other resourceType's own detail page (by the bucket's own `key` — e.g.
   * an account UUID for `field: "account"`) instead of the widget's own
   * `resourceType`'s list page filtered to that bucket. The one case this
   * exists for today: "cases grouped by account" linking each bar to that
   * account's own page rather than a cases list filtered by it. Backend-
   * enforced at config-load time to only ever accompany `field`, never
   * `bucket` (a case-feedback date/rating bucket has no detail page to link
   * to). Omitted is a no-op — every existing groupBy widget keeps its
   * original list-page click-through unchanged. */
  linkResourceType?: BeWidgetResourceType;
  /** Drops the synthetic "everything else" bucket entirely instead of
   * rendering it as an extra, non-navigable bar/wedge — for a widget where
   * the long tail beyond `maxGroups` isn't meaningful on its own (e.g. "Top
   * customers by open cases", where an "Others" column mixing together every
   * account past the top N adds noise rather than information). Defaults to
   * `false` (the pre-existing behavior: show it) when omitted, so every
   * existing widget config is unaffected. Meaningless when `bucket` is set,
   * same as `maxGroups`/`othersLabel`. */
  hideOthers?: boolean;
  /** What a `time_card` widget's slices show: `"count"` (the default, the
   * number of cards) or `"hours"` (the time logged on them). Sent to
   * `POST /time-cards/aggregate` as `"count"` / `"minutes"`, which also
   * decides which buckets survive `maxGroups`. Backend-enforced to appear
   * only on a field-grouped `time_card` widget; absent everywhere else. */
  measure?: BeTimeCardMeasure;
}

/** `BeDashboardGroupByConfig.measure`'s values. */
export type BeTimeCardMeasure = "count" | "hours";

/** One bucket of a `POST /{resourceType}/aggregate` response. */
export interface BeGroupByBucket {
  key: string;
  label: string;
  count: number;
  /** Time logged on this bucket's cards, in minutes. Only
   * `POST /time-cards/aggregate` sets it. */
  totalMinutes?: number;
}

/** Response shape of `POST /{resourceType}/aggregate`. `othersCount` covers
 * every record outside the returned `groups` (capped by `maxGroups`);
 * `totalRecords` is the grand total across `groups` plus `othersCount`. */
export interface BeGroupByResponse {
  groups: BeGroupByBucket[];
  othersCount: number;
  totalRecords: number;
  /** The minutes counterparts of `othersCount` / `totalRecords`. Only
   * `POST /time-cards/aggregate` sets them. */
  othersMinutes?: number;
  totalMinutes?: number;
}

/**
 * A single case-feedback (satisfaction rating) record, as returned by both
 * `POST /cases/feedback/search`'s `results` array and, opaquely, read by the
 * `case_feedback` widget resourceType's `columns`-driven list renderer (see
 * `widgetResourceConfig.ts`'s `case_feedback` entry). Distinct id space from
 * `BeCaseSearchView` — `caseId` is the only link back to a real case (there
 * is no `number`/`subject` on this view; the entity service does not join
 * the owning case's own fields into this response).
 */
export interface BeCaseFeedback {
  instanceId: string;
  caseId: string;
  /** `null` if the case record could not be resolved. */
  caseNumber: string | null;
  /** WSO2 internal case id (e.g. "SCTPSUB-88") for caseId. `null` if the case
   * record could not be resolved or has no internal id assigned. */
  caseInternalId: string | null;
  rating: number;
  ratingLabel: string;
  /** `null` for feedback submitted without a comment. */
  comment: string | null;
  submittedAt: string;
  /** `null` if the submitting user record could not be resolved. */
  submitterName: string | null;
  /** `null`, same as submitterName. */
  submitterEmail: string | null;
}

/** Body of `POST /cases/feedback/search` — deliberately NOT the
 * `{ pagination: { offset, limit } }` shape every other resourceType's
 * search endpoint takes (see `BeDashboardWidget.query`'s sibling contracts);
 * this one takes flat `page`/`pageSize` instead, mirrored on `WidgetResourceConfig`'s
 * `case_feedback` entry via `buildSearchRequestBody`. */
export interface BeCaseFeedbackSearchFilters {
  /** Restrict results to a single case. Not accepted by
   * `/cases/feedback/aggregate` — see {@link BeCaseFeedbackAggregateFilters}. */
  caseId?: string;
  accountIds?: string[];
  /** Restrict results to feedback with this exact rating value (1-5). */
  rating?: number;
  dateFrom?: string;
  dateTo?: string;
}

export interface BeCaseFeedbackSearchResponse {
  results: BeCaseFeedback[];
  totalRecords: number;
}

/** Narrower than {@link BeCaseFeedbackSearchFilters} — `/cases/feedback/
 * aggregate` is the many-cases trend endpoint, not scoped to a single case,
 * so `caseId` is not accepted here. */
export interface BeCaseFeedbackAggregateFilters {
  accountIds?: string[];
  dateFrom?: string;
  dateTo?: string;
}

export interface BeCaseFeedbackAggregatePayload {
  filters?: BeCaseFeedbackAggregateFilters;
  bucket: BeCaseFeedbackBucket;
}

/** One aggregated time bucket in a `POST /cases/feedback/aggregate`
 * response. */
export interface BeFeedbackBucket {
  bucketStart: string;
  avgRating: number;
  count: number;
}

export interface BeCaseFeedbackAggregateResponse {
  buckets: BeFeedbackBucket[];
  totalRecords: number;
}

/** The MTTR severity bands `GET /reports/mttr` always returns, in this
 * order -- see `useMttrReportData`. */
export type BeMttrBand = "S1-S4" | "S1-S3" | "S0" | "S1" | "S2" | "S3" | "S4";

/** One severity band's MTTR in a `GET /reports/mttr` response. */
export interface BeMttrReportBand {
  band: BeMttrBand;
  caseCount: number;
  avgResolutionHours: number;
}

/** `GET /reports/mttr` response: MTTR (mean time to resolution) by severity
 * band, over a trailing window -- backs `resourceType: "mttr"`
 * (`useMttrReportData`). */
export interface BeMttrReport {
  generatedOn: string;
  /** 0 when the report was asked for a day window (`windowDays`). */
  windowMonths: 0 | 1 | 3 | 6 | 12;
  windowDays?: 7;
  windowStart: string;
  windowEnd: string;
  creTeamIds: string[];
  bands: BeMttrReportBand[];
}

/** Rendering hint for a {@link BeDashboardWidgetColumn}'s resolved value.
 * Omitted (or `"text"`) renders plain text; `"date"` formats a date/
 * date-time string the same way the app's existing hardcoded list renderers
 * already format one (see `formatDate` in `widgetListConfig.tsx`). */
export type BeDashboardWidgetColumnFormat = "text" | "date";

/** One column of a `shape: "list"` widget's generic column renderer (see
 * {@link BeDashboardWidget.columns}). Opaque config: the BE never resolves
 * `path` or interprets `format`, it only forwards this object. */
export interface BeDashboardWidgetColumn {
  /**
   * Dot-separated path into one item of that widget's own resourceType
   * search response, reaching into nested objects to arbitrary depth (e.g.
   * `"project.key"`, `"project.account.tier"`) — every resource's search
   * response embeds related entities as nested JSON objects, not flat
   * records. A path that resolves to nothing on a given row renders that
   * cell empty rather than erroring the whole widget.
   */
  path: string;
  /** Column header text. */
  label: string;
  format?: BeDashboardWidgetColumnFormat;
}

/**
 * A single widget template, embedded in {@link BeDashboard}: display metadata
 * plus its already-resolved search criteria. The caller resolves the
 * widget's own data by issuing its own `POST /{resourceType}s/search`,
 * posting `query` as that request's `filters` and reading `total` (or the
 * item list) off the response.
 */
export interface BeDashboardWidget {
  widgetId: string;
  displayName: string;
  /** Explanatory subtitle shown under `displayName` — config-owned text,
   * not hardcoded per resourceType/shape on the frontend. */
  description?: string;
  resourceType: BeWidgetResourceType;
  shape: BeWidgetShape;
  /** CSS grid columns out of 12 this widget should occupy. */
  gridWidth: number;
  /**
   * Opaque search criteria, with any current-user placeholder already
   * substituted. Pass this directly as the `filters` of that
   * `resourceType`'s own `POST /{resourceType}s/search` request — the
   * request-body key stays `filters`; only this widget-config key is
   * `query`. For shapes "pie"/"bar" this is a shared base merged under
   * every slice's own `query` (see {@link BeDashboardPieSlice}), rather
   * than queried on its own.
   *
   * `null` for a shape "pie"/"bar" widget that carries no top-level
   * criteria of its own — a legitimate, backend-accepted config where every
   * slice supplies its own complete `query` (the backend's own
   * `WidgetTemplate.Query` requirement is only "slices OR groupBy OR
   * query", never "query" unconditionally — see
   * `apps/csm-portal/backend/internal/dashboard/registry.go`). Treat the
   * same as an empty object.
   */
  query: Record<string, unknown> | null;
  /** Only meaningful for shapes "pie"/"bar": one server-side
   * `POST /{resourceType}/aggregate` call instead of one `search` per
   * slice. Mutually exclusive with `slices` — the backend enforces
   * exactly one of the two for those shapes (never both, never neither). */
  groupBy?: BeDashboardGroupByConfig;
  /** Only meaningful for shape "count" (resourceType "case"): the widget
   * shows the number of distinct values of `distinctBy.field` instead of the
   * record total. Absent when unset — see {@link BeDashboardDistinctByConfig}. */
  distinctBy?: BeDashboardDistinctByConfig;
  /** Only meaningful for shapes "pie"/"bar": one search per slice, each
   * read via its own `total`. Mutually exclusive with `groupBy`. */
  slices?: BeDashboardPieSlice[];
  /** Only meaningful for shape list; how many records to show. */
  listLimit?: number;
  /** Groups widgets sharing the same (non-empty) value under a titled
   * sub-section within the dashboard, in the order that value first
   * appears among the dashboard's widgets. Widgets with no `section` (the
   * common case) render in one untitled group, same as before this field
   * existed. */
  section?: string;
  /** Only meaningful for shape "list": an ordered set of columns to render
   * instead of that resourceType's own hardcoded list renderer (see
   * `WIDGET_LIST_RENDERERS` in `widgetListConfig.tsx`). Absent/empty is a
   * no-op — the existing hardcoded per-resourceType renderer applies
   * exactly as before this field existed. */
  columns?: BeDashboardWidgetColumn[];
  /** Only meaningful for shape "list": opaque sort criteria, forwarded
   * verbatim as the `sortBy` of that resourceType's own
   * `POST /{resourceType}s/search` request — same passthrough philosophy
   * as `query`/`filters`. The caller is responsible for using a field name
   * valid for that resourceType's own search contract; an invalid one is
   * rejected by that search endpoint, not caught here. */
  sortBy?: Record<string, unknown>;
  /** Only meaningful for shapes "pie"/"bar": opts this widget into rendering
   * a clicked slice's filtered list inline, below the chart, on the same
   * tile — instead of navigating away to that resourceType's own list page
   * (the existing, still-default behavior for every widget that omits
   * this). See `DashboardWidgetTile`'s own `inlineDrilldown` prop. Absent/
   * `false` is a no-op — every existing pie/bar widget's navigate-away
   * click-through is unchanged. */
  inlineDrilldown?: boolean;
  /** Only meaningful for shape "pie": opts this widget into rendering each
   * slice's own "{label} {value}" outside the ring, connected to its wedge
   * by a leader line, instead of the default donut + separate legend list
   * below it (no percentage shown in these outer labels). Absent/`false` is
   * a no-op — every existing pie widget's donut+legend rendering is
   * unchanged. See `DashboardPieChart`'s own `inlineLabels` prop. */
  inlineLabels?: boolean;
  /** Only meaningful for shape "line": how many trailing days (ending
   * today, UTC) the two-series Opened/Closed trend covers. Defaults to 30
   * on the backend when omitted; the backend's own `/cases/volume-trend`
   * endpoint caps this at 90 — a widget configured above that cap fails
   * dashboard-config validation at load time, not at render time. */
  days?: number;
  /** Only meaningful for shape "line": which of the two lines to draw.
   * Absent draws both, as every line widget did before this field. The
   * backend refuses an empty list and an unknown or repeated value. */
  series?: BeLineSeries[];
  /** Only meaningful for shape "line": the first and last day (inclusive)
   * of a fixed window instead of `days`'s trailing one, e.g. "2025-12-01"
   * to "2025-12-31" for December 2025. Two plain `YYYY-MM-DD` dates or two
   * relative date placeholders; the backend refuses one without the other,
   * and either with `days`. */
  startDate?: string;
  endDate?: string;
  /** Only meaningful for shape "line" with `startDate`/`endDate`: one point
   * per day (the default), per week (Monday to Sunday) or per month. */
  bucket?: BeLineBucket;
  /** Only meaningful for shape "line": "bar" draws its points as bars (two
   * side by side when both series are shown); "line" or absent draws lines,
   * as every line widget did before this field. Same data and window either
   * way. */
  chart?: BeLineChart;
}

/** How a `shape: "line"` widget draws its points (`BeDashboardWidget.chart`). */
export type BeLineChart = "line" | "bar";

/** One of a `shape: "line"` widget's two lines (`BeDashboardWidget.series`). */
export type BeLineSeries = "opened" | "closed";

/** How a `shape: "line"` widget's fixed window groups its days
 * (`BeDashboardWidget.bucket`). */
export type BeLineBucket = "day" | "week" | "month";

/** One point in a `shape: "line"` widget's resolved trend — see
 * {@link BeCaseVolumeTrendResponse}. */
export interface BeCaseVolumeTrendPoint {
  /** `YYYY-MM-DD`, UTC; a week or month point's first day in the window. */
  date: string;
  /** A week or month point's last day in the window (`YYYY-MM-DD`, UTC);
   * absent for a day point. */
  endDate?: string;
  count: number;
}

/** One of the two fixed series ("Opened"/"Closed") in a `shape: "line"`
 * widget's resolved trend. */
export interface BeCaseVolumeTrendSeries {
  label: string;
  points: BeCaseVolumeTrendPoint[];
}

/** Response of `POST /cases/volume-trend` — the sole data source for a
 * `shape: "line"` widget. Always exactly two series, in a fixed order
 * (Opened, then Closed); every series carries the same set of dates. */
export interface BeCaseVolumeTrendResponse {
  days: number;
  /** A fixed window's resolved bounds and grouping; absent for the
   * trailing window. */
  startDate?: string;
  endDate?: string;
  bucket?: BeLineBucket;
  series: BeCaseVolumeTrendSeries[];
}

/**
 * One entry from `GET /dashboards`: every dashboard registered in the
 * config-driven pilot, without its widgets. A small static registry, not
 * user-configurable — drives the dashboard switcher and the initial
 * dashboard selection (the `isDefault` entry).
 */
export interface BeDashboardListItem {
  id: string;
  displayName: string;
  /** Who the dashboard is built for. Drives which team `family` the team
   * picker requests (see `abtFamilyForDashboardType` in `useTeams.ts`) —
   * `cre` teams see only `cre-abt` teams, `sre` only `sre-abt`. Omitted only
   * for a definition that predates the field (the deprecated single-variable
   * configuration path). */
  type?: "cre" | "sre" | "cs";
  isDefault: boolean;
  /** Whether this dashboard should show a team selector (from
   * `POST /teams/search`) alongside the dashboard switcher when selected —
   * and default that selector to the signed-in user's own team, once
   * resolved. The selected team scopes widget data client-side via the
   * `__current_team__` filter placeholder (see `teamFilterPlaceholder.ts`
   * in the webapp). */
  isTeamBased: boolean;
  /** Team keys (the signed-in user's own `team.teamKey`) that should land
   * on this dashboard outright as their default, regardless of this
   * dashboard's own `isDefault`/`isTeamBased`/`type` — for specialist,
   * non-team-based dashboards the `isDefault`+`isTeamBased`+`type` default
   * mechanism can't reach (e.g. `onboarding-engineer` for
   * `customer_onboarding`). Omitted where unused; see `CsmDashboardPage`'s
   * module doc comment for how this tier fits into default selection. */
  defaultForTeamKeys?: string[];
}

/**
 * Response of `GET /dashboards/{dashboardId}`: a dashboard's display
 * metadata plus every widget template registered for it. `widgets` is
 * always an array; every dashboard in the registry has at least one.
 */
/**
 * One entry of the deployment's shared filter-preset catalogue
 * (`GET /dashboards/filter-presets`).
 *
 * A dashboard definition may reference a preset by name in place of a filter
 * predicate, and the backend expands every reference when it loads the
 * definition. A dashboard returned by `GET /dashboards/{id}` therefore never
 * contains a preset reference — which is exactly why this endpoint exists:
 * the dashboard builder cannot otherwise know a preset exists, or what it
 * means.
 */
export interface BeDashboardFilterPreset {
  /** The name a definition references this preset by; unique in the catalogue. */
  name: string;
  /** The single filter predicate this preset stands for, verbatim as
   * authored — the same field/op/values shape a widget's own `query.filters`
   * entries use (see {@link BeCaseFieldFilter}). Typed loosely because the
   * backend forwards it without interpreting it. */
  filter: Record<string, unknown>;
}

/**
 * One entry of the deployment's shared reusable-section catalogue
 * (`GET /dashboards/sections`).
 *
 * ⚠️ `widgets` here is the AUTHORED form, not the resolved form every other
 * widget in this app carries: filter-preset references are NOT expanded and
 * no implied `type` filter has been injected, because a section is never put
 * through a dashboard's own load pipeline on its own. That is what the
 * builder wants — it edits the authored form — but it means these `query`
 * objects must never be handed to a `/search` endpoint as criteria.
 */
export interface BeDashboardSharedSection {
  /** The name a definition includes this section by; unique in the catalogue. */
  name: string;
  /** The heading the section's widgets are grouped under, unless the
   * including definition overrides it. */
  displayName: string;
  /** The section's widget run, as authored — see this type's own warning. */
  widgets: BeDashboardWidget[];
}

export interface BeDashboard {
  id: string;
  displayName: string;
  isDefault: boolean;
  /** Descriptive metadata for which team this dashboard targets; not
   * enforced — every dashboard is returned to every caller. */
  targetTeam?: string;
  /** See {@link BeDashboardListItem.isTeamBased}. */
  isTeamBased: boolean;
  widgets: BeDashboardWidget[];
}

/** `GET /alerts/{id}` response. Backs an alert reference embedded in an
 * incident's work notes/comments (see `snLinkRegistry`). */
export interface BeAlertDetail {
  id?: string;
  number?: string;
  environment?: string;
  metricName?: string;
  source?: string;
  category?: string;
  severity?: string;
  /** Opaque, free-form text — may be JSON; render with a parse-and-fall-back. */
  description?: string;
  /** ID of the linked incident, if any. */
  incidentId?: string;
  /** ID of the linked service, if any. */
  serviceId?: string;
  createdOn?: string;
}

/** `GET /smart-alerts/{id}` response. Backs a smart-alert reference embedded
 * in an incident's work notes/comments (see `snLinkRegistry`). */
export interface BeSmartAlertDetail {
  id?: string;
  /** ID of the linked alert, if any. */
  alertId?: string;
  /** Opaque identifier assigned by the originating alert source. */
  sourceAlertId?: string;
  alertStatus?: string;
  windowStatus?: string;
  severity?: string;
  urgency?: string;
  impact?: string;
  category?: string;
  source?: string;
  environment?: string;
  resourceName?: string;
  shortDescription?: string;
  /** Opaque, free-form text — may be JSON; render with a parse-and-fall-back. */
  details?: string;
  monitorUrl?: string;
  firedAt?: string;
  receivedAt?: string;
  fireCount?: number;
  /** ID of the linked incident, if any. */
  incidentId?: string;
}

// ---------------------------------------------------------------------------
// Outages (ServiceNow data source only, `cmdb_ci_outage`). Seven resources —
// see `entity-service/internal/domain/entity.go`'s "Outages" section, which
// this mirrors field-for-field since the BFF is a raw passthrough here.
// `status` is always derived (never stored/sent): `in_progress` while `end`
// is unset, `resolved` once it is. Closing an outage is `PATCH { end: … }` —
// there is no separate close verb or state field.
// ---------------------------------------------------------------------------

export type BeOutageType = "outage" | "degradation" | "planned";
export type BeOutageStatus = "in_progress" | "resolved";
export type BeOutageCommunicationChannel = "external" | "internal" | "additional";
export type BeOutageSortField = "begin" | "end" | "number" | "createdOn" | "updatedOn";
export type BeOutageSortOrder = "asc" | "desc";

/**
 * A configuration item as seen from an outage. `className` is carried
 * alongside `id`/`name` because whether an outage is publicly visible
 * depends on the CI's class (only `service_offering` is linkable at all) —
 * see {@link BeOutage.publishesToStatusPage}.
 */
export interface BeOutageConfigurationItemRef {
  id: string;
  name: string;
  className: string;
}

export interface BeOutageIncidentRef {
  id: string;
  number: string;
  shortDescription: string;
  state: string | null;
}

/**
 * The full outage representation returned on create, update and search.
 * `publishesToStatusPage`/`statusPageCloud` are computed by the backing data
 * source, never stored — they are the single most important fields here:
 * the only thing that makes an outage's communications public is which CI it
 * points at. Always render them, and warn the user about publication
 * *before* save using `BeOutageMetadataResponse.statusPageClouds` — after a
 * `409` is too late.
 */
export interface BeOutage {
  id: string;
  number: string;
  type: BeOutageType | string | null;
  status: BeOutageStatus | string | null;
  /** Raw backend timestamp, `YYYY-MM-DD HH:mm:ss` UTC. */
  begin: string;
  /** `null` while the outage is ongoing. */
  end: string | null;
  /** Derived; `null` only if not yet computable. */
  duration: string | null;
  shortDescription: string;
  configurationItem: BeOutageConfigurationItemRef | null;
  incident: BeOutageIncidentRef | null;
  /** Maintained by the backing data source's own business rules; can be `null`, not just empty. */
  affectedConfigurationItems: BeOutageConfigurationItemRef[] | null;
  publishesToStatusPage: boolean;
  statusPageCloud: string | null;
  /** Opt-in for the internal-stakeholder notification email. */
  notifyInternalStakeholders?: boolean;
  /** Opt-in for the SRE outage-communication email. */
  outageCommunication?: boolean;
  /** "Impact:" line of the outage-communication email. */
  impact?: string | null;
  /** "Current Status:" line of the outage-communication email. */
  state?: string | null;
  createdOn: string;
  createdBy: string;
  updatedOn: string;
  updatedBy: string;
}

export interface BeOutageCommunicationCounts {
  external: number;
  internal: number;
  additional: number;
}

/** `GET /outages/{id}` response — the full outage plus per-channel counts. */
export interface BeOutageDetail extends BeOutage {
  communicationCounts: BeOutageCommunicationCounts;
}

/**
 * `POST /outages` body. `type`, `begin` and `shortDescription` are required.
 * `end` is intentionally omittable — an open-ended create is the normal
 * case; close later with a PATCH. `acknowledgePublicPublication` is required
 * only when `configurationItemId` resolves to a monitored cloud (a `409`
 * names the cloud if it's missing) — check
 * `BeOutageMetadataResponse.statusPageClouds` client-side first so the
 * checkbox can be surfaced proactively instead of reactively.
 */
export interface BeCreateOutagePayload {
  type: BeOutageType;
  /** `YYYY-MM-DD HH:mm:ss` UTC (ISO-8601 also accepted by the backend). */
  begin: string;
  /** Omit for an open/ongoing outage. */
  end?: string;
  shortDescription: string;
  configurationItemId?: string;
  incidentId?: string;
  /** Seeds the PUBLIC communications journal. */
  externalCommunication?: string;
  internalCommunication?: string;
  acknowledgePublicPublication?: boolean;
  notifyInternalStakeholders?: boolean;
  outageCommunication?: boolean;
  impact?: string;
  state?: string;
  /** Service offerings this outage also affects (ServiceNow Affected CIs). On
   *  PATCH the list replaces the whole set; [] clears it. */
  affectedConfigurationItemIds?: string[];
}

/** `POST /outages` response. */
export interface BeCreateOutageResponse {
  message: string;
  outage: BeOutage;
}

/**
 * `PATCH /outages/{id}` body. At least one field required. `end` is
 * genuinely tri-state on the wire — omit to leave unchanged, send `null` to
 * reopen a closed outage, send a value to close (or move) it — so it must
 * always be sent as an explicit key when the caller means to touch it, never
 * defaulted away by `JSON.stringify` dropping `undefined`.
 */
export interface BePatchOutagePayload {
  type?: BeOutageType;
  begin?: string;
  end?: string | null;
  shortDescription?: string;
  configurationItemId?: string | null;
  incidentId?: string | null;
  acknowledgePublicPublication?: boolean;
  notifyInternalStakeholders?: boolean;
  outageCommunication?: boolean;
  /** An empty string clears it. */
  impact?: string;
  /** An empty string clears it. */
  state?: string;
  /** Service offerings this outage also affects (ServiceNow Affected CIs). On
   *  PATCH the list replaces the whole set; [] clears it. */
  affectedConfigurationItemIds?: string[];
}

/** `PATCH /outages/{id}` response. */
export interface BePatchOutageResponse {
  message: string;
  outage: BeOutage;
}

export interface BeSearchOutagesFilters {
  types?: BeOutageType[];
  statuses?: BeOutageStatus[];
  configurationItemIds?: string[];
  incidentIds?: string[];
  /** UTC bound; defaults to six months back when omitted (see
   * `BeSearchOutagesResponse.beginFromDefaulted`). */
  beginFrom?: string;
  beginTo?: string;
  publishedOnly?: boolean;
  searchTerm?: string;
}

export interface BeSearchOutagesPayload {
  filters?: BeSearchOutagesFilters;
  sortBy?: { field: BeOutageSortField; order: BeOutageSortOrder };
  pagination?: BePagination;
}

/**
 * Paginated outage search result. `appliedBeginFrom`/`beginFromDefaulted`
 * report what bound was actually used so the list never has to guess whether
 * an implicit six-month default was applied.
 */
export interface BeSearchOutagesResponse {
  outages: BeOutage[];
  total: number;
  limit: number;
  offset: number;
  appliedBeginFrom: string;
  beginFromDefaulted: boolean;
}

export interface BeAddOutageCommunicationPayload {
  channel: BeOutageCommunicationChannel;
  body: string;
  /** Required by the backend (409 otherwise) only for an external entry on an
   *  outage that publishes to the status page; omit it everywhere else. */
  acknowledgePublicPublication?: boolean;
}

/** A single communication journal entry. `isPublic` is true only for the
 * `external` channel — those entries are echoed verbatim on the public
 * status page when the outage publishes. */
export interface BeOutageCommunication {
  id: string;
  channel: BeOutageCommunicationChannel;
  body: string;
  isPublic: boolean;
  createdOn: string;
  createdBy: string;
}

export interface BeAddOutageCommunicationResponse {
  message: string;
  communication: BeOutageCommunication;
}

export interface BeSearchOutageCommunicationsPayload {
  channels?: BeOutageCommunicationChannel[];
  pagination?: BePagination;
}

export interface BeSearchOutageCommunicationsResponse {
  communications: BeOutageCommunication[];
  total: number;
  limit: number;
  offset: number;
}

export interface BeOutageChoice {
  value: string;
  label: string;
}

export interface BeOutageCommunicationChannelMeta {
  value: BeOutageCommunicationChannel | string;
  label: string;
  isPublic: boolean;
}

/**
 * `GET /outages/metadata` response — the live choice lists needed to render
 * an outage create/edit form, including the monitored-cloud list
 * (`statusPageClouds`) so the caller can warn about public visibility
 * *before* a save rather than after a `409`.
 */
export interface BeOutageMetadataResponse {
  types: BeOutageChoice[];
  statuses: BeOutageChoice[];
  communicationChannels: BeOutageCommunicationChannelMeta[];
  statusPageClouds: string[];
}

// ---------------------------------------------------------------------------
// Incident specialist handoff (`POST /incidents/{id}/specialist-handoffs`).
// Reproduces the "Escalate to Special Ops" workflow: hands an in-progress
// incident (Choreo or Asgardeo only — anything else is a 409) to the
// specialist group for that service, opens a `[Runbook Task]` incident task,
// and files an internal GitHub issue. The GitHub step is best-effort: it
// never gates the ServiceNow state, so a 200 can still carry
// `githubIssueError` — always check it and surface it distinctly rather than
// reporting a clean success.
// ---------------------------------------------------------------------------

export type BeHandoffReasonCode = "no-runbook" | "runbook-not-working";
/** A sub-team's key, e.g. "choreo-runtime-team". Teams are data
 * (`GET /specialist-handoff-teams`), not a fixed list. */
export type BeHandoffEscalationTeam = string;

/** One `GET /specialist-handoff-teams` entry: `key` is sent as the handoff's
 * `escalationTeam`, `label` is shown. */
export interface BeSpecialistHandoffTeam {
  key: BeHandoffEscalationTeam;
  label: string;
}

export interface BeSpecialistHandoffTeamsResponse {
  teams: BeSpecialistHandoffTeam[];
}

export interface BeHandOffIncidentPayload {
  reasonCode: BeHandoffReasonCode;
  /** A team key from `GET /specialist-handoff-teams`; a team the incident's
   * service has no route for is ignored (the service's default team is used). */
  escalationTeam?: BeHandoffEscalationTeam;
  /** Defaults to `true` on the backend when omitted. */
  createGithubIssue?: boolean;
}

export interface BeHandoffTaskRef {
  id: string;
  number: string;
  subject: string;
}

export interface BeHandoffGithubIssueRef {
  url: string;
  number: number;
  repo: string;
}

export interface BeIncidentHandoffResult {
  assignmentGroup: BeEntityRef;
  previousAssignmentGroup: BeEntityRef | null;
  reasonCode: BeHandoffReasonCode | string;
  reasonDescription: string;
  escalationTeam: BeHandoffEscalationTeam | string | null;
  task: BeHandoffTaskRef;
  githubIssue: BeHandoffGithubIssueRef | null;
  /**
   * Non-null when the ServiceNow state committed successfully but the
   * internal GitHub issue could not be created (e.g. `"GitHub issue creation
   * failed (401)"`). The handoff itself still succeeded — never treat this
   * response as a failure — but the receiving specialist team's GitHub
   * intake was missed, so this must be surfaced distinctly, not silently
   * swallowed.
   */
  githubIssueError: string | null;
  incident: BeIncidentDetail;
}

/** `POST /incidents/{id}/specialist-handoffs` response. */
export interface BeHandOffIncidentResponse {
  message: string;
  handoff: BeIncidentHandoffResult;
}

/**
 * Summary of a specialist handoff, embedded on `GET /incidents/{id}` as
 * `specialistHandoff` (`null` when the incident was never handed off — either
 * through this API or the ServiceNow UI button; the read side derives it from
 * the incident's own journal/assignment-group state either way).
 */
export interface BeSpecialistHandoffSummary {
  reasonCode: BeHandoffReasonCode | string;
  reasonDescription: string;
  escalationTeam: BeHandoffEscalationTeam | string | null;
  handedOffAt: string;
  handedOffBy: string;
  assignmentGroup: BeEntityRef;
  task: {
    id?: string;
    number: string;
    subject: string;
    state?: string | null;
    stateLabel?: string | null;
  };
  githubIssueUrl: string | null;
  /**
   * Whether this incident's product files a GitHub issue on a handoff at all:
   * `true` only for a product with a repository (Choreo, Asgardeo). A missing
   * issue is flagged only then.
   */
  githubIssueExpected?: boolean;
}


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
















/** One row of the audit log (`POST /audit-log/search`): one changed field of one
 * record. A delete is logged in one of two shapes: one row whose `fieldName` is
 * `__row__` and whose `oldValue` is the whole old row, or (rows written before that
 * shape was introduced) one row per column with that column's `oldValue`. The screen
 * shows both. A masked column's value is the string `"[hidden]"`. */
export interface BeAuditLogEntry {
  id: string;
  createdOn: string;
  schemaName: string;
  tableName: string;
  recordId: string;
  fieldName: string;
  action: "UPDATE" | "DELETE";
  /** Any JSON value, or null when there was none. */
  oldValue: unknown;
  newValue: unknown;
  createdBy: string;
  /** Rows of one database transaction share it. */
  transactionId: number;
  requestId: string | null;
}

/** Filters of `POST /audit-log/search`; every one is optional and an exact match.
 * `from`/`to` are ISO instants; the period may not be longer than 366 days. */
export interface BeAuditLogFilters {
  tableName?: string;
  recordId?: string;
  fieldName?: string;
  action?: "UPDATE" | "DELETE";
  createdBy?: string;
  from?: string;
  to?: string;
}

/** Request body of `POST /audit-log/search`. `cursor` is the previous page's `nextCursor`. */
export interface BeAuditLogSearchRequest {
  filters: BeAuditLogFilters;
  pagination: { limit: number; cursor?: string };
}

/** Response of `POST /audit-log/search`: one page, newest first. `nextCursor` is
 * empty on the last page; `from`/`to` are the period that was searched. */
export interface BeAuditLogSearchResponse {
  entries: BeAuditLogEntry[];
  nextCursor: string;
  from: string;
  to: string;
}

export type BeAuditTableStatus = "AUDITED" | "NOT_AUDITED" | "UNREGISTERED";

/** One table of the audit schema (`GET /audit-log/tables`). */
export interface BeAuditTable {
  schemaName: string;
  tableName: string;
  status: BeAuditTableStatus;
  keyColumns: string[];
  excludedColumns: string[];
  maskedColumns: string[];
  /** Why auditing was stopped; only for NOT_AUDITED. */
  reason: string | null;
  registeredOn: string | null;
  /** False for an audited table whose trigger is missing or disabled. */
  triggerPresent: boolean;
}

/** Response of `GET /audit-log/tables`. */
export interface BeAuditTablesResponse {
  tables: BeAuditTable[];
}

/** One column of a table (`GET /audit-log/tables/{table}/columns`). */
export interface BeAuditTableColumn {
  columnName: string;
  dataType: string;
  isKey: boolean;
  /** Never logged, whatever is chosen. */
  isBinary: boolean;
}

/** Response of `GET /audit-log/tables/{table}/columns`. */
export interface BeAuditTableColumnsResponse {
  columns: BeAuditTableColumn[];
}

/** What an admin can ask for: START an unregistered table, EDIT or STOP an audited one,
 * RESUME a stopped one. Another admin approves it before anything changes. */
export type BeAuditChangeAction = "START" | "EDIT" | "STOP" | "RESUME";

export type BeAuditRequestStatus = "PENDING" | "APPROVED" | "REJECTED" | "CANCELLED" | "EXPIRED";

/** Body of `POST /audit-log/requests`. Excluded columns are never logged; masked ones
 * are logged as changed with the value hidden (START and EDIT). `keyColumns` defaults
 * to the primary key. STOP needs a `reason`; RESUME takes nothing. */
export interface BeCreateAuditChangeRequestPayload {
  tableName: string;
  action: BeAuditChangeAction;
  keyColumns?: string[];
  excludedColumns?: string[];
  maskedColumns?: string[];
  reason?: string;
}

/** One request to change what is audited, and what became of it. */
export interface BeAuditChangeRequest {
  id: string;
  tableName: string;
  action: BeAuditChangeAction;
  keyColumns: string[];
  excludedColumns: string[];
  maskedColumns: string[];
  reason: string | null;
  requestedBy: string;
  requestedOn: string;
  expiresOn: string;
  status: BeAuditRequestStatus;
  decidedBy: string | null;
  decidedOn: string | null;
  decisionNote: string | null;
}

export interface BeAuditChangeRequestsResponse {
  requests: BeAuditChangeRequest[];
  /** True when older requests were left out (200 are returned at most). */
  truncated?: boolean;
}

/** Body of an approve, reject or cancel. A note is required to reject. */
export interface BeDecideAuditChangeRequestPayload {
  note?: string;
}

/** `POST /accounts`: an account with no Salesforce record. */
export interface BeCreateInternalAccountPayload {
  name: string;
}

export interface BeInternalAccount {
  id: string;
  name: string;
}

/** `POST /accounts/{id}/projects`: an Internal App Support project. */
export interface BeCreateInternalProjectPayload {
  name: string;
  key: string;
}

export interface BeCreatedInternalProject {
  id: string;
  accountId: string;
  name: string;
  key: string;
}

/** `POST /projects/{id}/contacts` for an Internal App Support project. */
export interface BeInviteInternalContactPayload {
  email: string;
  roles: string[];
}

/** `POST /projects/{id}/contacts/roles`: replaces the person's roles (at least one). */
export interface BeUpdateInternalContactRolesPayload {
  email: string;
  roles: string[];
}
