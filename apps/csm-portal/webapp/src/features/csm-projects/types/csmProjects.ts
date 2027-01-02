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

export type SubscriptionType =
  | "development_support"
  | "managed_cloud_subscription"
  | "evaluation_subscription"
  | "subscription"
  | "cloud_evaluation_support"
  | "internal"
  | "platformer_subscription"
  | "cloud_support"
  | "professional_services";

export type ProjectOnboardingStatus =
  | "Not-Started"
  | "In-Progress"
  | "OnHold"
  | "On-Hold"
  | "Completed"
  | "Expired"
  | "Cancelled"
  | "Not-Applicable"
  | null;

/** The onboarding consultant/owner assigned to a project. `null` for most
 *  projects — only set for onboarding-enabled ones. `email` can genuinely be
 *  `null` (unlike `UserReference.email`, which the backend always populates
 *  with something, even a non-email placeholder) — this is a raw
 *  ServiceNow-sourced contact and may have no email on file. */
export interface ProjectOnboardingOwnerRef {
  id: string;
  name: string;
  email: string | null;
}

export interface Project {
  id: string;
  /** Null/absent when the project has no linked account. `region` is the
   *  account's region (e.g. "APAC"), null when none is recorded. */
  account?: { id: string; name: string; region?: string | null } | null;
  name: string;
  // The search endpoint returns this as `key` (not `projectKey`).
  key: string;
  subscriptionType: SubscriptionType;
  /** Start of the current renewed period. Only recently added to the search
   *  response, so treat as genuinely nullable. */
  startDate: string | null;
  /** End of the current renewed period. */
  endDate: string | null;
  /** When the project record was created. Never moves; distinct from
   *  `startDate`, which advances on each renewal. */
  createdOn: string;
  /** Free-form closure-state string (e.g. `open`, `notify`, `read_only`,
   *  `restricted`, `suspended`, `closed`). Unknown values must render as a
   *  neutral chip, not crash — see `closureStatePresentation`. */
  closureState: string | null;
  endDateClosureState: string | null;
  invoiceDueDateClosureState: string | null;
  complianceViolationClosureState: string | null;
  complianceViolationDate: string | null;
  /** Opaque JSON describing in-flight suspension processing; rendered
   *  defensively by the Closure tab (see `closureProcessState.ts`). */
  suspensionProcessState: unknown;
  /** True when an admin has excluded the project from the automatic closure
   *  process. Always present on a current backend; optional here so an older
   *  one (field absent) reads as "not set" rather than crashing. */
  suspensionProcessOverridden?: boolean;
  /** Onboarding engagement status. `null`/absent when the project has no
   *  onboarding engagement at all. Treat the project as onboarding-enabled —
   *  and only then show {@link onboardingOwner} — when this is present and
   *  not `"Not-Applicable"`. Also on the search row (not just the single-
   *  project detail response), per entity-service's `ProjectView` schema. */
  onboardingStatus?: ProjectOnboardingStatus;
  /** See {@link ProjectOnboardingOwnerRef}. Only meaningful when
   *  {@link onboardingStatus} indicates onboarding is enabled. */
  onboardingOwner?: ProjectOnboardingOwnerRef | null;
  /** Onboarding calendar dates on the search row. Each is an RFC 3339
   *  timestamp at midnight UTC, or `null`/absent when not set (and always
   *  `null` for projects from a data source that does not track them). Show
   *  the UTC calendar day -- see `formatUtcDateForDisplay` in `@utils/dateTime`. */
  onboardingStartDate?: string | null;
  /** Planned go-live date; see {@link onboardingStartDate}. */
  goLivePlanDate?: string | null;
  /** Actual go-live date; see {@link onboardingStartDate}. */
  goLiveDate?: string | null;
  /** Onboarding expiry date; see {@link onboardingStartDate}. */
  onboardingExpiryDate?: string | null;
  /** Production readiness completion date; see {@link onboardingStartDate}. */
  productionReadinessCompletionDate?: string | null;
  /** When the project's license (tracking) file was recorded as generated, as an
   *  RFC 3339 instant: when it completed setup, or a secret key changed after. Present
   *  only on a project search, for an internal caller, and only when recorded;
   *  absent otherwise. Absence does not prove no download: a legacy completed
   *  project can have none. */
  licenseDownloadedOn?: string | null;
}

/**
 * Parent-account reference embedded in the project detail response
 * (`GET /projects/{id}`). The backend JOINs the account, so the project view
 * gets the account name (and a few account facts) with no extra call. `tier` is
 * free-form here (e.g. "Enterprise"), not the lowercase {@link AccountTier} enum.
 */
export interface ProjectAccountRef {
  id: string;
  name: string;
  activationDate: string | null;
  tier: string;
  region?: string | null;
  agentEnabled: boolean;
  kbReferencesEnabled: boolean;
}

/**
 * Enriched single-project shape returned by `GET /projects/{id}`. Distinct from
 * {@link Project} (the search-result row): it embeds the full parent
 * `account`, and additionally carries `sfId` and `updatedOn`, neither of
 * which the search row returns.
 */
export interface ProjectDetails {
  id: string;
  account: ProjectAccountRef;
  sfId: string;
  /** Link to the project's Salesforce record; absent when not configured. */
  salesforceUrl?: string | null;
  name: string;
  key: string;
  subscriptionType: SubscriptionType;
  startDate: string | null;
  endDate: string | null;
  createdOn: string;
  updatedOn: string;
  /** Free-form closure-state string; see {@link Project.closureState}. */
  closureState: string | null;
  /** Per-track closure sub-states, mirroring {@link Project}. Only populated
   *  for projects from the backing data source; absent or `null` otherwise. */
  endDateClosureState?: string | null;
  invoiceDueDateClosureState?: string | null;
  complianceViolationClosureState?: string | null;
  complianceViolationDate?: string | null;
  /** Opaque JSON; see {@link Project.suspensionProcessState}. */
  suspensionProcessState?: unknown;
  /** See {@link Project.suspensionProcessOverridden}. */
  suspensionProcessOverridden?: boolean;
  /** Whether this project is eligible to raise service requests, as
   *  precomputed by the backing data source. */
  hasSr?: boolean;
  /** Onboarding engagement status (ServiceNow data source only; `null`/absent
   *  elsewhere and when the project has no onboarding engagement at all).
   *  Treat the project as onboarding-enabled — and only then show
   *  {@link onboardingOwner} — when this is present and not `"Not-Applicable"`. */
  onboardingStatus?: ProjectOnboardingStatus;
  /** See {@link ProjectOnboardingOwnerRef}. Only meaningful when
   *  {@link onboardingStatus} indicates onboarding is enabled. */
  onboardingOwner?: ProjectOnboardingOwnerRef | null;
  /** What the customer paid for the project's onboarding, in USD. `null`/absent
   *  when no priced onboarding line is linked, and for callers the backend
   *  withholds it from. Only meaningful when {@link onboardingStatus} indicates
   *  onboarding is enabled. Format with `formatUsdAmount`. */
  onboardingPackagePrice?: number | null;
  /** Onboarding calendar dates. Each is a date with no time of day, returned
   *  as an RFC 3339 timestamp at midnight UTC (or `null`/absent when not set).
   *  Render and edit the UTC calendar day, never the viewer's local day -- see
   *  `utcDateOnlyValue`/`formatUtcDateForDisplay` in `@utils/dateTime`. */
  onboardingStartDate?: string | null;
  /** Planned go-live date; see {@link onboardingStartDate} for the format. */
  goLivePlanDate?: string | null;
  /** Actual go-live date; see {@link onboardingStartDate} for the format. */
  goLiveDate?: string | null;
  /** Onboarding expiry date; see {@link onboardingStartDate} for the format. */
  onboardingExpiryDate?: string | null;
  /** Production readiness completion date; see {@link onboardingStartDate}. */
  productionReadinessCompletionDate?: string | null;
  /** Onboarding hours entitlement, in hours. `null`/absent when not tracked. */
  totalOnboardingHours?: number | null;
  /** Onboarding hours consumed, in hours. `null`/absent when not tracked. */
  consumedOnboardingHours?: number | null;
  /** Onboarding hours remaining, in hours. `null`/absent when not tracked;
   *  `0` means none remaining. */
  remainingOnboardingHours?: number | null;
}

export interface SearchProjectsRequest {
  pagination?: {
    limit?: number;
    offset?: number;
  };
  searchQuery?: string;
  /** Filter to projects belonging to this account (ServiceNow data source only). */
  accountId?: string;
  /** Filter to projects whose onboarding engagement is in one of these
   *  states — see {@link Project.onboardingStatus} for the value set. Also
   *  the field name a dashboard widget's `resourceType: "project"` tile uses
   *  on the wire (its `query` is passed verbatim as this request body). */
  onboardingStatus?: string[];
  /** Include list of closure states (`Open` | `Suspended` | `Restricted`).
   *  The existing `closureStatus`/`excludeClosureStates` stay supported. */
  closureStates?: string[];
  /** Single closure state (`Open` | `Suspended` | `Restricted`). */
  closureStatus?: string;
  excludeClosureStates?: string[];
  /** Account regions to keep (exact, case-insensitive). Postgres data sources only. */
  regions?: string[];
  /** Projects with an active deployment running one of these products. Together
   *  with `productVersionIds` and `deploymentTypes` it holds for the SAME
   *  deployment. Postgres data sources only. */
  productIds?: string[];
  /** Projects with an active deployment running one of these product versions. */
  productVersionIds?: string[];
  /** Projects with an active deployment of one of these types (`primary_production`,
   *  `staging`, `qa`, `stress`, `uat`, `development`). */
  deploymentTypes?: string[];
  /** Onboarding owners' platform user ids to keep. Postgres data sources only. */
  onboardingOwnerIds?: string[];
  /** Onboarding owners' emails to keep (case-insensitive); only arrives from a
   *  dashboard widget's click-through. Postgres data sources only. */
  onboardingOwnerEmails?: string[];
  /** Teams (Team Schedule team ids) the onboarding owner is a member of; only
   *  arrives from a dashboard widget. Postgres data sources only. */
  onboardingOwnerTeamIds?: string[];
  /** Inclusive `yyyy-MM-dd` bounds, one From/To pair per date column. */
  onboardingStartDateFrom?: string;
  onboardingStartDateTo?: string;
  goLivePlanDateFrom?: string;
  goLivePlanDateTo?: string;
  goLiveDateFrom?: string;
  goLiveDateTo?: string;
  onboardingExpiryDateFrom?: string;
  onboardingExpiryDateTo?: string;
  productionReadinessCompletionDateFrom?: string;
  productionReadinessCompletionDateTo?: string;
  endDateFrom?: string;
  endDateTo?: string;
  sortBy?: ProjectSortField;
  sortOrder?: "asc" | "desc";
}

/** Fields `POST /projects/search` can sort by. */
export type ProjectSortField =
  | "endDate"
  | "goLivePlanDate"
  | "goLiveDate"
  | "onboardingExpiryDate"
  | "productionReadinessCompletionDate";

export interface SearchProjectsResponse {
  projects: Project[];
  total: number;
  limit: number;
  offset: number;
  hasMore: boolean;
}

/**
 * A file attached to a deployment (`referenceType: "deployment"` on the
 * shared, reference-generic `/attachments*` endpoints — see
 * `BeAttachment` in `@api/backend/types`).
 */
export interface DeploymentAttachment {
  id: string;
  name: string;
  /** MIME type (e.g. image/png, application/pdf). */
  contentType: string;
  sizeBytes: number;
  description?: string | null;
  uploadedBy: string;
  uploadedOn: string;
  downloadUrl?: string | null;
}
