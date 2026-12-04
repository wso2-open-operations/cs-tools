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
 * Shapes for the WSO2 Cloud section: the organisation and user management that
 * used to live in the separate Ops portal.
 *
 * These are the frontend's own types. Requests come from the portal backend
 * (`../api/cloudRequestsApi.ts` maps them onto these types). Organisations and
 * users have no backend yet (the WSO2 Cloud API is still to come), so their
 * hooks serve sample data in this shape; when the real API is known, map its
 * responses onto these types rather than changing the pages.
 */

export type CloudTier = "free" | "payg" | "enterprise";

export const CLOUD_TIER_LABELS: Record<CloudTier, string> = {
  free: "Free",
  payg: "Pay as you go",
  enterprise: "Enterprise",
};

export type CloudSupportLevel = "community" | "standard" | "premium";

export const CLOUD_SUPPORT_LEVEL_LABELS: Record<CloudSupportLevel, string> = {
  community: "Community",
  standard: "Standard",
  premium: "Premium",
};

/** What an organisation's subscription allows. */
export interface CloudOrganizationLimits {
  monthlyActiveUsers: number;
  serviceProviders: number;
  identityProviders: number;
  subOrganizations: number;
  supportLevel: CloudSupportLevel;
}

export const CLOUD_LIMIT_LABELS: Record<keyof CloudOrganizationLimits, string> = {
  monthlyActiveUsers: "Monthly active users",
  serviceProviders: "Service providers",
  identityProviders: "Identity providers",
  subOrganizations: "Sub-organizations",
  supportLevel: "Support level",
};

export interface CloudUserRef {
  id: string;
  email: string;
}

export interface CloudOrganization {
  /** The organisation's UUID. */
  id: string;
  /** The unique handle (shown as "Domain" in the Ops portal). */
  handle: string;
  name: string;
  owner: CloudUserRef;
  tier: CloudTier;
  limits: CloudOrganizationLimits;
  createdOn: string;
}

export interface CloudOrganizationRef {
  id: string;
  handle: string;
}

export interface CloudUser {
  /** The user's SCIM id. */
  id: string;
  username: string;
  email: string;
  createdOn: string;
  lastModifiedOn: string;
  lastLoginOn?: string;
  locked: boolean;
  lockedReason?: string;
  disabled: boolean;
  failedLoginAttempts: number;
  organizations: CloudOrganizationRef[];
}

/**
 * Every change made from this section is a request, as in the Ops portal.
 * Someone other than the requester approves it, except a customer upgrade:
 * its active Salesforce subscription is the proof, so it is applied as soon as
 * it is raised and then linked in Salesforce.
 */
export type CloudRequestType =
  | "upgrade_organization"
  | "delete_organization"
  | "lock_user"
  | "unlock_user"
  | "disable_user"
  | "enable_user"
  | "delete_user"
  | "raise_ai_credit_limit";

export const CLOUD_REQUEST_TYPE_LABELS: Record<CloudRequestType, string> = {
  upgrade_organization: "Upgrade organisation",
  delete_organization: "Delete organisation",
  lock_user: "Lock user",
  unlock_user: "Unlock user",
  disable_user: "Disable user",
  enable_user: "Enable user",
  delete_user: "Delete user",
  raise_ai_credit_limit: "Raise AI credits",
};

export type CloudRequestStatus = "pending" | "approved" | "rejected";

export interface CloudRequestTarget {
  kind: "organization" | "user";
  id: string;
  /**
   * What lists and dialogs show. A stored request has only the id here: handles and emails
   * are not stored (WSO2 Cloud's Directory API terms), so the request page reads them live.
   * When raising a request it is the handle or email the page has; it is not sent.
   */
  label: string;
}

export interface CloudRequest {
  id: string;
  /** WCR0000001: what people see and quote; never reused. */
  number: string;
  type: CloudRequestType;
  target: CloudRequestTarget;
  /** One line saying what changes, e.g. "Upgrade identity to identity-enterprise" (derived, not stored). */
  summary: string;
  /**
   * Why the requester raised it. Lock and disable ask for one, as in the Ops
   * portal. It stays on the request: no user action is carried out yet.
   */
  reason?: string;
  /** The subject of the customer's consent email, when one was given (deletions). */
  customerConsent?: string;
  /**
   * Present on an upgrade request. An upgrade moves one subscription (one
   * product of the organisation) to an Enterprise plan billed by wire transfer,
   * through WSO2 Cloud's billing admin API.
   */
  upgrade?: CloudUpgrade;
  /** Present on a request to raise an organisation's AI credit allowance. */
  creditLimit?: CloudCreditLimit;
  requestedBy: string;
  requestedOn: string;
  status: CloudRequestStatus;
  resolvedBy?: string;
  resolvedOn?: string;
  /** Why it was rejected. The Ops portal keeps one remark per decision. */
  remark?: string;
}

/** Every request, and whether the list reached the end (false: older requests were left out). */
export interface CloudRequestList {
  requests: CloudRequest[];
  complete: boolean;
}

export interface NewCloudRequest {
  type: CloudRequestType;
  target: CloudRequestTarget;
  reason?: string;
  customerConsent?: string;
  upgrade?: NewCloudUpgrade;
  creditLimit?: CloudCreditLimit;
}

/**
 * A raise of an organisation's monthly allowance of console agent AI credits. Someone else approves it; then WSO2
 * Cloud's billing makes `limit` the whole allowance until the end (UTC) of `expiresOn`.
 */
export interface CloudCreditLimit {
  /** The full new allowance, not an amount to add. */
  limit: number;
  /** The last day it applies (YYYY-MM-DD). */
  expiresOn: string;
  region?: CloudRegion | string;
  /** What the requester saw: the allowance then and the organisation's plan. */
  previousLimit?: number;
  planCode?: string;
}

/** Usage periods of the AI credit list and totals: the calendar month (UTC) so far, or the one before. */
export type AICreditPeriod = "current" | "previous";

/** An entitlement override of the AI credit allowance. */
export interface AICreditOverride {
  id?: string;
  operation?: string;
  limit: number;
  expiresAt?: string;
  reason?: string;
  createdAt?: string;
  createdBy?: string;
  active: boolean;
}

/** One organisation's AI credit usage in a period. */
export interface AICreditUsage {
  organizationId: string;
  /** Set only when billing returns one. */
  organizationName?: string;
  used: number;
  /** The effective allowance: the plan's, or the active override's. */
  limit: number;
  exceeded: boolean;
  planCode?: string;
  /** Set only when billing returns the active override with the list. */
  override?: AICreditOverride;
}

export interface AICreditUsagePage {
  periodStart?: string;
  organizations: AICreditUsage[];
  total: number;
}

export interface AICreditStats {
  totalUsage: number;
  organizationsTracked: number;
  /** Organisations at 80 % of their allowance or more. */
  atSoftLimit: number;
  /** Organisations that used it all. */
  atHardLimit: number;
}

/**
 * Whether an upgrade is for a paying customer or internal. A customer upgrade
 * names the customer's Salesforce account, which must have an active
 * subscription (an active opportunity); it needs no second person: it is
 * applied as soon as it is raised, and then the organisation is linked to that
 * account in Salesforce. An internal upgrade waits for someone else's approval
 * and never touches Salesforce.
 */
export type CloudUpgradeKind = "customer" | "internal";

/** The WSO2 Cloud regions an organisation can be in (Salesforce's region picklist). */
export const CLOUD_REGIONS = ["us", "eu"] as const;
export type CloudRegion = (typeof CLOUD_REGIONS)[number];

export const CLOUD_REGION_LABELS: Record<CloudRegion, string> = {
  us: "United States",
  eu: "Europe",
};

/** What an upgrade asks for, as it is raised. */
export interface NewCloudUpgrade {
  product: string;
  subscriptionId: string;
  planCode: string;
  /** The plan the subscription had when the upgrade was raised. */
  previousPlanCode?: string;
  kind: CloudUpgradeKind;
  /** A customer upgrade's Salesforce Account Id. */
  salesforceAccountId?: string;
  /** A customer upgrade's Salesforce Project Id: the account's project the organisation is linked to. */
  salesforceProjectId?: string;
  /** The WSO2 Cloud region the organisation is in: its billing API applies the upgrade. Every upgrade names one. */
  region: CloudRegion;
  /**
   * The last day of the customer's contract (YYYY-MM-DD), sent to WSO2 Cloud with the upgrade. Absent on an
   * upgrade raised before it was recorded: WSO2 Cloud then runs the term one year from the upgrade.
   */
  contractEnd?: string;
}

/** The Salesforce link of an approved customer upgrade, once it was tried. */
export interface CloudSalesforceLink {
  status: "linked" | "failed";
  /** Why it failed, written for the person who will put it right. */
  error?: string;
  linkedOn?: string;
}

/** An upgrade as stored. */
export interface CloudUpgrade extends Omit<NewCloudUpgrade, "product" | "kind" | "region"> {
  product?: string;
  /** The wire billing account created in WSO2 Cloud while the upgrade was approved. */
  billingAccountId?: string;
  /** Absent on an upgrade raised before the kind existed (treated as internal). */
  kind?: CloudUpgradeKind;
  region?: string;
  salesforceLink?: CloudSalesforceLink;
}

/** One product subscription of an organisation in WSO2 Cloud. */
export interface CloudSubscription {
  id: string;
  product: string;
  planCode: string;
  /** WSO2 Cloud's own status, e.g. active, trial, suspended, cancelled. */
  status: string;
  trialEnd?: string;
}

/** An Enterprise plan an upgrade can ask for. */
export interface CloudPlan {
  code: string;
  label: string;
}

/** The configured Enterprise plans, per product. */
export type CloudPlansByProduct = Record<string, CloudPlan[]>;

/** An active opportunity of a customer's Salesforce account. */
export interface CloudSalesforceOpportunity {
  id: string;
  name?: string;
  /** When the support it sold ends (YYYY-MM-DD). */
  endDate?: string;
}

/**
 * A project of a customer's Salesforce account. A project has at most one WSO2 Cloud organisation: `organization` is
 * the one already linked to it, absent when it has none.
 */
export interface CloudSalesforceProject {
  /** The Project Id, 18 characters. */
  id: string;
  name?: string;
  key?: string;
  organization?: { organizationId: string; handle?: string };
}

/** A customer's Salesforce account, whether it has an active subscription, and its projects. */
export interface CloudSalesforceAccount {
  /** The Account Id, 18 characters. */
  id: string;
  name?: string;
  hasActiveSubscription: boolean;
  activeOpportunities: CloudSalesforceOpportunity[];
  projects: CloudSalesforceProject[];
}

/** What Salesforce knows about an organisation: its record and the account it is under, when it has one. */
export interface CloudSalesforceStatus {
  record: { id: string; handle?: string; region?: string; projectId?: string } | null;
  account: CloudSalesforceAccount | null;
}
