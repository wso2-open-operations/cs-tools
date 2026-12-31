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

import type { BePagination, BeSearchResponseBase } from "./shared";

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
  /** Filter to projects belonging to this account (ServiceNow data source only). */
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
