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
 * The WSO2 Cloud requests, from the portal backend's `/wso2-cloud-requests`
 * routes (stored by entity-service). Plain functions over a `BackendApi`, so
 * they can be tested without React; the hooks in this folder bind them to the
 * session.
 *
 * The backend decides who may do what: raising and cancelling (the requester,
 * or an admin), approving and rejecting (the WSO2 Cloud approver role, never
 * the requester), one pending request per type and target. Its refusals carry
 * a message written for the user, which `BackendApiError.message` holds.
 */
import type { BackendApi } from "@api/backend/client";
import { errorStatus } from "@features/csm-wso2-cloud/utils/errorStatus";
import { formatDate } from "@features/csm-wso2-cloud/utils/format";
import {
  CLOUD_REGIONS,
  type AICreditOverride,
  type AICreditPeriod,
  type AICreditStats,
  type AICreditUsagePage,
  type CloudCreditLimit,
  CLOUD_REQUEST_TYPE_LABELS,
  type CloudOrganization,
  type CloudOrganizationMauMonth,
  type CloudPlansByProduct,
  type CloudRegion,
  type CloudSalesforceAccount,
  type CloudSalesforceStatus,
  type CloudUpgradeKind,
  type CloudRequest,
  type CloudRequestStatus,
  type CloudRequestTarget,
  type CloudRequestList,
  type CloudRequestType,
  type CloudSubscription,
  type CloudUser,
  type NewCloudRequest,
} from "@features/csm-wso2-cloud/types/wso2Cloud";

const BASE = "/wso2-cloud-requests";

/** The upstream's page cap. */
const PAGE_LIMIT = 50;
/** Stops a paging loop that never ends (a wrong total); 2,000 requests. */
const MAX_PAGES = 40;

/** A request as the backend sends it. */
export interface BeCloudRequest {
  id: string;
  /** WCR0000001: shown to people, never reused. */
  number: string;
  type: CloudRequestType;
  /**
   * The organisation's UUID or the user's SCIM id. Its handle or email is not stored
   * (WSO2 Cloud's Directory API terms): read it with getCloudTargetName.
   */
  targetId: string;
  reason: string | null;
  customerConsent: string | null;
  /** The upgrade fields: null for every other type. */
  product: string | null;
  subscriptionId: string | null;
  planCode: string | null;
  previousPlanCode: string | null;
  billingAccountId: string | null;
  /** Upgrades only; null on one raised before it existed (treated as internal). */
  upgradeKind?: CloudUpgradeKind | null;
  /** A customer upgrade's Salesforce Account Id (18 characters) and region. */
  salesforceAccountId?: string | null;
  /** A customer upgrade's Salesforce Project Id; null on one raised before projects were recorded. */
  salesforceProjectId?: string | null;
  region?: string | null;
  /** The last day of the customer's contract (YYYY-MM-DD); null when the upgrade names none. */
  contractEnd?: string | null;
  /** A raise of the AI credit allowance: the new allowance, its last day, and what the requester saw. */
  creditLimit?: number | null;
  creditLimitExpiresOn?: string | null;
  previousCreditLimit?: number | null;
  creditPlanCode?: string | null;
  /** An approved customer upgrade's Salesforce link: null until tried. */
  salesforceLinkStatus?: "linked" | "failed" | null;
  salesforceLinkError?: string | null;
  salesforceLinkedOn?: string | null;
  status: CloudRequestStatus;
  requestedBy: string;
  requestedOn: string;
  resolvedBy: string | null;
  resolvedOn: string | null;
  remark: string | null;
}

/** Narrows the search: every field is optional and they are ANDed. */
export interface CloudRequestFilters {
  statuses?: CloudRequestStatus[];
  /** Matched whatever its case. */
  targetId?: string;
}

interface BeSearchCloudRequestsBody {
  filters: CloudRequestFilters;
  pagination: { limit: number; offset: number };
}

interface BeSearchCloudRequestsResponse {
  requests: BeCloudRequest[] | null;
  total: number;
}

interface BeCreateCloudRequestBody {
  type: CloudRequestType;
  targetId: string;
  reason?: string;
  customerConsent?: string;
  product?: string;
  subscriptionId?: string;
  planCode?: string;
  previousPlanCode?: string;
  upgradeKind?: CloudUpgradeKind;
  salesforceAccountId?: string;
  salesforceProjectId?: string;
  region?: CloudRegion | string;
  contractEnd?: string;
  creditLimit?: number;
  creditLimitExpiresOn?: string;
  previousCreditLimit?: number;
  creditPlanCode?: string;
}

/** One line saying what a request changes, e.g. "Upgrade identity to identity-enterprise". */
export function describeCloudRequest(
  type: CloudRequestType,
  label: string,
  planCode?: string,
  product?: string,
  creditLimit?: CloudCreditLimit,
): string {
  if (type === "raise_ai_credit_limit") {
    if (!creditLimit) return `Raise AI credits for ${label}`;
    return `Raise AI credits for ${label} to ${creditLimit.limit.toLocaleString("en-US")} until ${formatDate(creditLimit.expiresOn)}`;
  }
  if (type === "upgrade_organization") {
    if (!planCode) return `Upgrade ${label}`;
    return `Upgrade ${product ?? label} to ${planCode}`;
  }
  if (type === "delete_organization") return `Delete ${label}`;
  return `${CLOUD_REQUEST_TYPE_LABELS[type]} ${label}`;
}

const isUserRequest = (type: CloudRequestType) => type.endsWith("_user");

/** Maps the backend's record onto the frontend's own shape. */
export function toCloudRequest(be: BeCloudRequest): CloudRequest {
  const creditLimit: CloudCreditLimit | undefined =
    be.type === "raise_ai_credit_limit" && typeof be.creditLimit === "number" && be.creditLimitExpiresOn
      ? {
          limit: be.creditLimit,
          expiresOn: be.creditLimitExpiresOn,
          region: be.region ?? undefined,
          previousLimit: be.previousCreditLimit ?? undefined,
          planCode: be.creditPlanCode ?? undefined,
        }
      : undefined;
  const upgrade =
    be.type === "upgrade_organization" && be.subscriptionId && be.planCode
      ? {
          product: be.product ?? undefined,
          subscriptionId: be.subscriptionId,
          planCode: be.planCode,
          previousPlanCode: be.previousPlanCode ?? undefined,
          billingAccountId: be.billingAccountId ?? undefined,
          kind: be.upgradeKind ?? undefined,
          salesforceAccountId: be.salesforceAccountId ?? undefined,
          salesforceProjectId: be.salesforceProjectId ?? undefined,
          region: be.region ?? undefined,
          contractEnd: be.contractEnd ?? undefined,
          salesforceLink: be.salesforceLinkStatus
            ? {
                status: be.salesforceLinkStatus,
                error: be.salesforceLinkError ?? undefined,
                linkedOn: be.salesforceLinkedOn ?? undefined,
              }
            : undefined,
        }
      : undefined;
  return {
    id: be.id,
    number: be.number,
    type: be.type,
    target: {
      kind: isUserRequest(be.type) ? "user" : "organization",
      id: be.targetId,
      label: be.targetId,
    },
    summary: describeCloudRequest(be.type, be.targetId, upgrade?.planCode, upgrade?.product, creditLimit),
    reason: be.reason ?? undefined,
    customerConsent: be.customerConsent ?? undefined,
    upgrade,
    creditLimit,
    requestedBy: be.requestedBy,
    requestedOn: be.requestedOn,
    status: be.status,
    resolvedBy: be.resolvedBy ?? undefined,
    resolvedOn: be.resolvedOn ?? undefined,
    remark: be.remark ?? undefined,
  };
}

/**
 * Every request `filters` match (all of them without any), newest first (the backend's order), paged through to the end.
 * The loop stops after MAX_PAGES; `complete` is false when it stopped before
 * reaching the backend's total, so the page can say older requests are not
 * listed instead of showing a part as the whole.
 *
 * Pages are read by offset, so a request raised or cancelled between two reads
 * shifts the rows: one can then be read twice (kept once) or fall between pages.
 * The list is called complete only when the total stayed the same on every page
 * and every one of those requests arrived; otherwise it says it may be partial,
 * and the next refresh reads it again. (Cursor paging on the search endpoint
 * would close the gap; it is not there yet.)
 */
export async function listCloudRequests(api: BackendApi, filters: CloudRequestFilters = {}): Promise<CloudRequestList> {
  const byId = new Map<string, BeCloudRequest>();
  let firstTotal: number | undefined;
  let totalChanged = false;
  let complete = false;
  for (let page = 0; page < MAX_PAGES; page++) {
    const res = await api.post<BeSearchCloudRequestsBody, BeSearchCloudRequestsResponse>(`${BASE}/search`, {
      filters,
      pagination: { limit: PAGE_LIMIT, offset: page * PAGE_LIMIT },
    });
    const rows = res.requests ?? [];
    for (const row of rows) if (!byId.has(row.id)) byId.set(row.id, row);
    firstTotal ??= res.total;
    if (res.total !== firstTotal) totalChanged = true;
    if (rows.length < PAGE_LIMIT || (page + 1) * PAGE_LIMIT >= res.total) {
      complete = !totalChanged && byId.size >= res.total;
      break;
    }
  }
  return { requests: [...byId.values()].map(toCloudRequest), complete };
}

/**
 * Every request for the Requests page. When the whole list was cut short, the pending ones are also read on their
 * own, so a request still waiting for approval is never missing from the queue however many came after it.
 */
export async function listAllCloudRequests(api: BackendApi): Promise<CloudRequestList> {
  const list = await listCloudRequests(api);
  if (list.complete) return { ...list, pendingComplete: true };
  const pending = await listCloudRequests(api, { statuses: ["pending"] });
  // The pending ones were read last, so theirs is the newer copy.
  const byId = new Map([...list.requests, ...pending.requests].map((r) => [r.id, r]));
  const requests = [...byId.values()].sort((a, b) => Date.parse(b.requestedOn) - Date.parse(a.requestedOn));
  return { requests, complete: false, pendingComplete: pending.complete };
}

/** One request, or `null` when there is none with that id (it may have been cancelled). */
export async function getCloudRequest(api: BackendApi, id: string): Promise<CloudRequest | null> {
  const be = await api.get<BeCloudRequest>(`${BASE}/${encodeURIComponent(id)}`);
  return be ? toCloudRequest(be) : null;
}

/** Raises a request. The requester is the signed-in user, taken from the token by the backend. */
export async function createCloudRequest(api: BackendApi, input: NewCloudRequest): Promise<CloudRequest> {
  const body: BeCreateCloudRequestBody = {
    type: input.type,
    targetId: input.target.id,
  };
  const reason = input.reason?.trim();
  if (reason) body.reason = reason;
  const consent = input.customerConsent?.trim();
  if (consent) body.customerConsent = consent;
  const upgrade = input.upgrade;
  const credit = input.creditLimit;
  if (credit) {
    body.region = credit.region;
    body.creditLimit = credit.limit;
    body.creditLimitExpiresOn = credit.expiresOn;
    if (credit.previousLimit !== undefined) body.previousCreditLimit = credit.previousLimit;
    if (credit.planCode) body.creditPlanCode = credit.planCode;
  }
  if (upgrade) {
    body.product = upgrade.product;
    body.subscriptionId = upgrade.subscriptionId;
    body.planCode = upgrade.planCode;
    if (upgrade.previousPlanCode) body.previousPlanCode = upgrade.previousPlanCode;
    body.upgradeKind = upgrade.kind;
    body.region = upgrade.region;
    if (upgrade.contractEnd) body.contractEnd = upgrade.contractEnd;
    if (upgrade.kind === "customer") {
      body.salesforceAccountId = upgrade.salesforceAccountId?.trim();
      body.salesforceProjectId = upgrade.salesforceProjectId;
    }
  }
  const be = await api.post<BeCreateCloudRequestBody, BeCloudRequest>(BASE, body);
  return toCloudRequest(be);
}

/**
 * Approves or rejects a pending request. Only an Enterprise upgrade is applied
 * in WSO2 Cloud, by the backend, before its approval is recorded; if it cannot
 * be, the request stays pending and the error says why. Approving any other
 * type is refused while WSO2 Cloud offers no API for it (it stays pending),
 * and in dry-run mode an approval is recorded without changing WSO2 Cloud, so
 * a recorded approval is not proof that anything changed there.
 */
export async function resolveCloudRequest(
  api: BackendApi,
  id: string,
  status: Exclude<CloudRequestStatus, "pending">,
  remark?: string,
): Promise<CloudRequest> {
  const trimmed = remark?.trim();
  const be = await api.post<{ status: string; remark?: string }, BeCloudRequest>(
    `${BASE}/${encodeURIComponent(id)}/resolve`,
    trimmed ? { status, remark: trimmed } : { status },
  );
  return toCloudRequest(be);
}

/** Withdraws a pending request (its requester, or an admin). */
export async function cancelCloudRequest(api: BackendApi, id: string): Promise<void> {
  await api.delete(`${BASE}/${encodeURIComponent(id)}`);
}

/**
 * An organisation's product subscriptions in WSO2 Cloud, so an upgrade can name
 * the one it moves. The backend answers 503 when WSO2 Cloud is not connected,
 * and 404 when the organisation is not in the chosen region. Read with
 * getResponse, which throws on every non-2xx: `get` turns a 404 into null,
 * which would read as "no subscriptions" and hide the region message.
 */
export async function listCloudSubscriptions(
  api: BackendApi,
  organizationId: string,
  region?: CloudRegion,
): Promise<CloudSubscription[]> {
  const query = region ? `?region=${encodeURIComponent(region)}` : "";
  const response = await api.getResponse(
    `/wso2-cloud/organizations/${encodeURIComponent(organizationId)}/subscriptions${query}`,
  );
  const res = (await response.json()) as { subscriptions: CloudSubscription[] | null } | null;
  return res?.subscriptions ?? [];
}

/**
 * A request target's name, read from WSO2 Cloud's Directory API each time (it is not
 * stored): an organisation's handle, a user's email. `null` when no region knows the id.
 */
export async function getCloudTargetName(
  api: BackendApi,
  target: Pick<CloudRequestTarget, "kind" | "id">,
  region?: CloudRegion | string,
): Promise<string | null> {
  const query = region ? `?region=${encodeURIComponent(region)}` : "";
  const id = encodeURIComponent(target.id);
  if (target.kind === "organization") {
    const org = await api.get<{ handle: string; name: string }>(`/wso2-cloud/organizations/${id}${query}`);
    return org?.handle || org?.name || null;
  }
  const user = await api.get<{ email: string }>(`/wso2-cloud/users/${id}${query}`);
  return user?.email || null;
}

interface BeCloudOrganization {
  id?: string;
  name?: string;
  handle?: string;
  region?: string;
}

function mapCloudOrganization(o: BeCloudOrganization | null, fallbackId: string): CloudOrganization | null {
  if (!o) return null;
  return { id: o.id || fallbackId, name: o.name ?? "", handle: o.handle ?? "", region: o.region ?? "" };
}

/**
 * One organisation by its id, read from WSO2 Cloud's Directory API (every region is asked,
 * US first, unless `region` names one). `null` when no region knows it.
 */
export async function getCloudOrganization(
  api: BackendApi,
  id: string,
  region?: CloudRegion | string,
): Promise<CloudOrganization | null> {
  const query = region ? `?region=${encodeURIComponent(region)}` : "";
  const org = await api.get<BeCloudOrganization>(`/wso2-cloud/organizations/${encodeURIComponent(id)}${query}`);
  return mapCloudOrganization(org, id);
}

interface BeCloudUser {
  id?: string;
  email?: string;
  organizationId?: string;
  region?: string;
}

/**
 * One user by their id, read from WSO2 Cloud's Directory API (every region is asked,
 * US first, unless `region` names one): their email and organisation, nothing else.
 * `null` when no region knows them.
 */
export async function getCloudUser(
  api: BackendApi,
  id: string,
  region?: CloudRegion | string,
): Promise<CloudUser | null> {
  const query = region ? `?region=${encodeURIComponent(region)}` : "";
  const user = await api.get<BeCloudUser>(`/wso2-cloud/users/${encodeURIComponent(id)}${query}`);
  if (!user) return null;
  return {
    id: user.id || id,
    email: user.email ?? "",
    organizationId: user.organizationId || undefined,
    region: user.region || undefined,
  };
}

interface BeCloudOrganizationMau {
  months?: { month?: string; activeUsers?: number; computedAt?: string }[] | null;
}

/**
 * An organisation's monthly active users, newest month first: the computed months only, so an
 * empty list means none has been computed yet. Counted once a day from Moesif.
 */
export async function getCloudOrganizationMau(api: BackendApi, id: string, months = 12): Promise<CloudOrganizationMauMonth[]> {
  const res = await api.get<BeCloudOrganizationMau>(
    `/wso2-cloud/organizations/${encodeURIComponent(id)}/monthly-active-users?months=${months}`,
  );
  return (res?.months ?? [])
    .filter((m) => typeof m.month === "string" && /^\d{4}-\d{2}$/.test(m.month))
    .map((m) => ({ month: m.month as string, activeUsers: Math.max(0, m.activeUsers ?? 0), computedAt: m.computedAt ?? "" }));
}

/**
 * The one organisation whose handle matches exactly (case ignored), or `null` when none does.
 * The handle goes in the body, not the URL: handles are personal data. WSO2 Cloud offers no
 * partial, name or email search.
 */
export async function lookupCloudOrganization(api: BackendApi, handle: string): Promise<CloudOrganization | null> {
  try {
    const org = await api.post<{ handle: string }, BeCloudOrganization>("/wso2-cloud/organizations/lookup", { handle });
    return mapCloudOrganization(org, "");
  } catch (err) {
    if (errorStatus(err) === 404) return null;
    throw err;
  }
}

/**
 * The WSO2 Cloud regions this environment can reach (one billing API each): one on
 * Dev and Stage, us and eu in production, none when WSO2 Cloud is not connected.
 * Codes the portal does not know are left out.
 */
export async function listCloudRegions(api: BackendApi): Promise<CloudRegion[]> {
  const res = await api.get<{ regions: string[] | null }>("/wso2-cloud/regions");
  return (res?.regions ?? []).filter((r): r is CloudRegion => (CLOUD_REGIONS as readonly string[]).includes(r));
}

/** The Enterprise plans an upgrade can ask for, per product (configured on the backend). */
export async function listCloudPlans(api: BackendApi): Promise<CloudPlansByProduct> {
  const res = await api.get<{ plans: CloudPlansByProduct | null }>("/wso2-cloud/plans");
  return res?.plans ?? {};
}

/** A Salesforce Account Id: the 001 key prefix, 15 or 18 letters and digits. */
export const SALESFORCE_ACCOUNT_ID_PATTERN = /^001[A-Za-z0-9]{12}(?:[A-Za-z0-9]{3})?$/;

interface BeSalesforceAccount {
  id: string;
  name: string | null;
  hasActiveSubscription: boolean;
  activeOpportunities: { id: string; name: string | null; endDate: string | null }[] | null;
  projects?:
    | {
        id: string;
        name: string | null;
        key: string | null;
        organization: { organizationId: string; handle: string | null } | null;
      }[]
    | null;
}

function toSalesforceAccount(be: BeSalesforceAccount): CloudSalesforceAccount {
  return {
    id: be.id,
    name: be.name ?? undefined,
    hasActiveSubscription: be.hasActiveSubscription,
    activeOpportunities: (be.activeOpportunities ?? []).map((o) => ({
      id: o.id,
      name: o.name ?? undefined,
      endDate: o.endDate ?? undefined,
    })),
    projects: (be.projects ?? []).map((p) => ({
      id: p.id,
      name: p.name ?? undefined,
      key: p.key ?? undefined,
      organization: p.organization
        ? { organizationId: p.organization.organizationId, handle: p.organization.handle ?? undefined }
        : undefined,
    })),
  };
}

/**
 * What Salesforce knows about an organisation: its record and the account it
 * is under, with that account's active subscriptions. The backend answers 503
 * when Salesforce is not connected.
 */
export async function getOrganizationSalesforce(api: BackendApi, organizationId: string): Promise<CloudSalesforceStatus> {
  const res = await api.get<{
    record: { id: string; handle: string | null; region: string | null; projectId?: string | null } | null;
    account: BeSalesforceAccount | null;
  }>(`/wso2-cloud/organizations/${encodeURIComponent(organizationId)}/salesforce`);
  return {
    record: res?.record
      ? {
          id: res.record.id,
          handle: res.record.handle ?? undefined,
          region: res.record.region ?? undefined,
          projectId: res.record.projectId ?? undefined,
        }
      : null,
    account: res?.account ? toSalesforceAccount(res.account) : null,
  };
}

/** A Salesforce account and whether it has an active subscription (404 when there is none). */
export async function getSalesforceAccount(api: BackendApi, accountId: string): Promise<CloudSalesforceAccount | null> {
  const res = await api.get<BeSalesforceAccount>(`/wso2-cloud/salesforce-accounts/${encodeURIComponent(accountId)}`);
  return res ? toSalesforceAccount(res) : null;
}

/**
 * Links an approved customer upgrade's organisation to its account in
 * Salesforce again, after the link failed. Answers with the request and the
 * link's outcome.
 */
export async function linkCloudRequestSalesforce(api: BackendApi, id: string): Promise<CloudRequest> {
  const be = await api.put<Record<string, never>, BeCloudRequest>(`${BASE}/${encodeURIComponent(id)}/salesforce-link`, {});
  return toCloudRequest(be);
}

/**
 * A page of the organisations' console agent AI credit usage in a region and
 * period, highest percent used first. 503 when WSO2 Cloud is not connected,
 * 404 when billing has no AI credits in that region yet. Read with
 * `getResponse` (as the subscriptions are): `get` turns a 404 into null, which
 * would read as "no usage" and hide the backend's message.
 */
export async function listAICredits(
  api: BackendApi,
  options: { region?: CloudRegion; period: AICreditPeriod; limit: number; offset: number },
): Promise<AICreditUsagePage> {
  const q = new URLSearchParams({ period: options.period, limit: String(options.limit), offset: String(options.offset) });
  if (options.region) q.set("region", options.region);
  const response = await api.getResponse(`/wso2-cloud/ai-credits?${q.toString()}`);
  const res = (await response.json()) as AICreditUsagePage | null;
  return { periodStart: res?.periodStart, organizations: res?.organizations ?? [], total: res?.total ?? 0 };
}

/** The period's AI credit totals in a region. */
export async function getAICreditStats(
  api: BackendApi,
  options: { region?: CloudRegion; period: AICreditPeriod },
): Promise<AICreditStats> {
  const q = new URLSearchParams({ period: options.period });
  if (options.region) q.set("region", options.region);
  const response = await api.getResponse(`/wso2-cloud/ai-credits/stats?${q.toString()}`);
  const res = (await response.json()) as AICreditStats | null;
  return {
    totalUsage: res?.totalUsage ?? 0,
    organizationsTracked: res?.organizationsTracked ?? 0,
    atSoftLimit: res?.atSoftLimit ?? 0,
    atHardLimit: res?.atHardLimit ?? 0,
  };
}

/** One organisation's AI credit overrides, active and ended (read when a raise is being requested). */
export async function listAICreditOverrides(
  api: BackendApi,
  organizationId: string,
  region?: CloudRegion,
): Promise<AICreditOverride[]> {
  const query = region ? `?region=${encodeURIComponent(region)}` : "";
  const response = await api.getResponse(
    `/wso2-cloud/organizations/${encodeURIComponent(organizationId)}/ai-credit-overrides${query}`,
  );
  const res = (await response.json()) as { overrides: AICreditOverride[] | null } | null;
  return res?.overrides ?? [];
}
