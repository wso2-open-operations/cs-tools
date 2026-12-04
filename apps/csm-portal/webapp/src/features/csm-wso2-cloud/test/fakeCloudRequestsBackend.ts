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
 * An in-memory stand-in for the portal backend's `/wso2-cloud-requests`
 * routes, for page tests. It applies the backend's rules and answers with its
 * words: one pending request per type and target, a reason to lock or
 * disable, a remark to reject, nobody approves their own request (except a
 * customer upgrade, which needs no approval and is applied when raised), only the
 * requester or an admin cancels, and an approval WSO2 Cloud cannot apply
 * leaves the request pending. It also serves the reads the upgrade form needs
 * (an organisation's subscriptions, the configured Enterprise plans, its
 * Salesforce record and a Salesforce account) and the Salesforce side of a
 * customer upgrade: an account with an active subscription to raise and to
 * approve one, and the link made after approval (or retried). And the AI
 * credit usage list, totals and one org's overrides; approving a raise sets
 * that org's allowance and active override, as billing would.
 *
 * Use it by mocking the client:
 *
 *   vi.mock("@api/backend/client", async () => {
 *     const { fakeCloudBackend } = await import("@features/csm-wso2-cloud/test/fakeCloudRequestsBackend");
 *     return { useBackendApi: () => fakeCloudBackend.api };
 *   });
 */
import type { BackendApi } from "@api/backend/client";
import type { BeCloudRequest } from "@features/csm-wso2-cloud/api/cloudRequestsApi";
import type {
  AICreditOverride,
  AICreditUsage,
  CloudPlansByProduct,
  CloudSubscription,
} from "@features/csm-wso2-cloud/types/wso2Cloud";

/** A refusal, shaped like `BackendApiError` where the pages read it. */
export class FakeBackendError extends Error {
  constructor(
    readonly status: number,
    message: string,
  ) {
    super(message);
  }
}

/** Ids of the requests every reset starts with. */
export const SEEDED = {
  pendingUpgrade: "00000000-0000-4000-8000-000000000003",
  rejectedUnlock: "00000000-0000-4000-8000-000000000002",
  approvedUpgrade: "00000000-0000-4000-8000-000000000001",
} as const;

const BASE = "/wso2-cloud-requests";

/** A Salesforce account as the backend sends it. */
export interface FakeSalesforceAccount {
  id: string;
  name: string | null;
  hasActiveSubscription: boolean;
  activeOpportunities: { id: string; name: string | null; endDate: string | null }[];
  /** The account's projects; which org each is linked to is read from the org records. */
  projects: { id: string; name: string | null; key: string | null }[];
}

/** The project of the account with an active subscription. */
export const SF_PROJECT = { id: "a0P000000000001EAA", name: "Acme Cloud Support", key: "ACMECLOUD" };

/** An account with an active subscription, and one without. */
export const SF_ACTIVE: FakeSalesforceAccount = {
  id: "001000000000001AAA",
  name: "Acme Corp",
  hasActiveSubscription: true,
  activeOpportunities: [{ id: "006000000000001AAA", name: "Acme support 2027", endDate: "2027-06-30" }],
  projects: [SF_PROJECT],
};
export const SF_LAPSED: FakeSalesforceAccount = {
  id: "001000000000002AAA",
  name: "Initech",
  hasActiveSubscription: false,
  activeOpportunities: [],
  projects: [],
};
const REASON_REQUIRED = new Set(["lock_user", "disable_user"]);

function seeded(): BeCloudRequest[] {
  const empty = {
    reason: null,
    customerConsent: null,
    product: null,
    subscriptionId: null,
    planCode: null,
    previousPlanCode: null,
    billingAccountId: null,
    resolvedBy: null,
    resolvedOn: null,
    remark: null,
  };
  return [
    {
      ...empty,
      id: SEEDED.pendingUpgrade,
      number: "WCR0000003",
      type: "upgrade_organization",
      targetId: "org-initech",
      product: "identity",
      subscriptionId: "sub-initech-identity",
      planCode: "identity-enterprise",
      previousPlanCode: "identity-free",
      status: "pending",
      requestedBy: "sam.taylor@example.com",
      requestedOn: "2026-10-27T09:00:00Z",
    },
    {
      ...empty,
      id: SEEDED.rejectedUnlock,
      number: "WCR0000002",
      type: "unlock_user",
      targetId: "u-1002",
      status: "rejected",
      requestedBy: "sam.taylor@example.com",
      requestedOn: "2026-10-20T13:30:00Z",
      resolvedBy: "pat.morgan@example.com",
      resolvedOn: "2026-10-21T08:00:00Z",
      remark: "The lock clears on its own after the lockout period.",
    },
    {
      ...empty,
      id: SEEDED.approvedUpgrade,
      number: "WCR0000001",
      type: "upgrade_organization",
      targetId: "org-globex",
      product: "identity",
      subscriptionId: "sub-globex-identity",
      planCode: "identity-enterprise",
      previousPlanCode: "identity-payg",
      billingAccountId: "ba-globex",
      status: "approved",
      requestedBy: "sam.taylor@example.com",
      requestedOn: "2026-09-01T10:00:00Z",
      resolvedBy: "pat.morgan@example.com",
      resolvedOn: "2026-09-03T09:15:00Z",
    },
  ];
}

function defaultSubscriptions(): CloudSubscription[] {
  return [
    { id: "sub-identity", product: "identity", planCode: "identity-payg", status: "active" },
    { id: "sub-integration", product: "integration", planCode: "integration-free", status: "suspended" },
  ];
}

function defaultPlans(): CloudPlansByProduct {
  return {
    identity: [
      { code: "identity-enterprise", label: "Enterprise" },
      { code: "identity-payg", label: "Pay as you go" },
    ],
  };
}

/** Sample AI credit usage, highest share of the allowance used first, as billing sorts it. */
export const AI_CREDIT_ROWS: AICreditUsage[] = [
  { organizationId: "org-northwind", used: 20000, limit: 20000, exceeded: true, planCode: "free" },
  { organizationId: "org-blue-harbor", organizationName: "Blue Harbor", used: 96400, limit: 100000, exceeded: false, planCode: "enterprise" },
  { organizationId: "org-quanta", used: 17850, limit: 20000, exceeded: false, planCode: "free" },
  { organizationId: "org-cedar", used: 12600, limit: 50000, exceeded: false, planCode: "growth" },
];

class FakeCloudBackend {
  requests: BeCloudRequest[] = seeded();
  /** The signed-in user, as the token says. */
  me = "engineer@example.com";
  isAdmin = false;
  /** When set, an approval cannot be applied in WSO2 Cloud and fails with this message. */
  applyError: string | null = null;
  /** Every organisation's subscriptions; null answers 503 (WSO2 Cloud not connected). */
  subscriptions: CloudSubscription[] | null = defaultSubscriptions();
  /** The WSO2 Cloud regions this environment reaches (one, like Dev and Stage, unless a test sets more). */
  regions: string[] = ["us"];
  /** The region an organisation is in, where a test says; elsewhere it is found in any region. */
  orgRegions: Record<string, string> = {};
  plans: CloudPlansByProduct = defaultPlans();
  /** False answers 503 to every Salesforce read and refuses a customer upgrade. */
  salesforceConnected = true;
  /** Salesforce accounts by their 18-character id. */
  salesforceAccounts: Record<string, FakeSalesforceAccount> = { [SF_ACTIVE.id]: SF_ACTIVE, [SF_LAPSED.id]: SF_LAPSED };
  /** Organisations' Salesforce records: the account each is under, its region and its project. */
  salesforceOrgs: Record<string, { accountId: string | null; region: string | null; projectId?: string | null; handle?: string }> = {};
  /** When set, linking fails with this reason. */
  linkError: string | null = null;
  /**
   * WSO2 Cloud's Directory API: an org's handle or a user's email by id. Requests store
   * only the id, so the request page reads these live. Ids not listed here 404.
   */
  directory: Record<string, string> = {
    "org-initech": "initech",
    "u-1002": "john.smith@example.com",
    "org-globex": "globex",
  };
  /** When set, a read of an organisation's Salesforce record waits for it before answering. */
  organizationSalesforceGate: Promise<void> | null = null;
  /** How many of the next account reads fail (500) before they answer again. */
  salesforceAccountFailures = 0;
  /** Every organisation's AI credit usage this month; null answers 503 (WSO2 Cloud not connected). */
  aiCredits: AICreditUsage[] | null = AI_CREDIT_ROWS.map((r) => ({ ...r }));
  /** Last month's usage. */
  aiCreditsPrevious: AICreditUsage[] = [{ organizationId: "org-northwind", used: 15000, limit: 20000, exceeded: false, planCode: "free" }];
  /** Regions where billing has no AI credits yet (answers 404). */
  aiCreditsMissingIn: string[] = [];
  /** Organisations' AI credit overrides. */
  aiCreditOverrides: Record<string, AICreditOverride[]> = {};
  /** Every AI credit read, so a test can count the billing calls a page makes. */
  aiCreditReads: string[] = [];
  private seq = 3;

  reset(): void {
    this.aiCredits = AI_CREDIT_ROWS.map((r) => ({ ...r }));
    this.aiCreditsPrevious = [{ organizationId: "org-northwind", used: 15000, limit: 20000, exceeded: false, planCode: "free" }];
    this.aiCreditsMissingIn = [];
    this.aiCreditOverrides = {};
    this.aiCreditReads = [];
    this.requests = seeded();
    this.me = "engineer@example.com";
    this.isAdmin = false;
    this.applyError = null;
    this.subscriptions = defaultSubscriptions();
    this.regions = ["us"];
    this.orgRegions = {};
    this.plans = defaultPlans();
    this.salesforceConnected = true;
    this.salesforceAccounts = { [SF_ACTIVE.id]: SF_ACTIVE, [SF_LAPSED.id]: SF_LAPSED };
    this.salesforceOrgs = {};
    this.linkError = null;
    this.organizationSalesforceGate = null;
    this.salesforceAccountFailures = 0;
    this.seq = 3;
  }

  /**
   * The account with this id (15 or 18 characters), as Salesforce matches it,
   * with each project's linked org read from the org records.
   */
  private salesforceAccount(id: string) {
    const found = Object.values(this.salesforceAccounts).find((a) => a.id === id || a.id.slice(0, 15) === id);
    if (!found) return null;
    return {
      ...found,
      projects: found.projects.map((p) => {
        const linked = Object.entries(this.salesforceOrgs).find(([, rec]) => rec.projectId === p.id);
        return { ...p, organization: linked ? { organizationId: linked[0], handle: linked[1].handle ?? null } : null };
      }),
    };
  }

  private requireSalesforce(): void {
    if (!this.salesforceConnected) {
      throw new FakeBackendError(503, "Salesforce is not connected to this service, so a customer upgrade cannot be checked or linked");
    }
  }

  /** The account a customer upgrade names, which must have an active subscription. */
  private subscribedAccount(id: string | null | undefined) {
    this.requireSalesforce();
    const account = id ? this.salesforceAccount(id) : null;
    if (!account) throw new FakeBackendError(400, "salesforceAccountId: Salesforce has no account with this id");
    if (!account.hasActiveSubscription) {
      throw new FakeBackendError(409, "this Salesforce account has no active subscription (an active opportunity), which a customer upgrade needs");
    }
    return account;
  }

  /** Raises a request as `requestedBy`, by the backend's own rules. */
  raise(body: Partial<BeCloudRequest> & Pick<BeCloudRequest, "type" | "targetId">, requestedBy = this.me): BeCloudRequest {
    if (REASON_REQUIRED.has(body.type) && !body.reason?.trim()) {
      throw new FakeBackendError(400, "reason is required to lock or disable a user");
    }
    if (body.type === "upgrade_organization" && body.planCode && !(this.plans[body.product ?? ""] ?? []).some((p) => p.code === body.planCode)) {
      throw new FakeBackendError(400, "planCode is not one of the Enterprise plans configured for this product.");
    }
    if (body.type === "upgrade_organization") {
      if (!body.upgradeKind) throw new FakeBackendError(400, "upgradeKind is required for an upgrade_organization request (customer or internal)");
      if (!body.region) throw new FakeBackendError(400, "Choose the WSO2 Cloud region the organization is in.");
      if (body.contractEnd && body.contractEnd <= new Date().toISOString().slice(0, 10)) {
        throw new FakeBackendError(400, "contractEnd must be after today");
      }
      if (body.upgradeKind === "customer") {
        const account = this.subscribedAccount(body.salesforceAccountId);
        if (!body.salesforceProjectId) {
          throw new FakeBackendError(400, "salesforceProjectId is required for a customer upgrade: the account's project the organization is linked to");
        }
        const project = account.projects.find((p) => p.id === body.salesforceProjectId || p.id.slice(0, 15) === body.salesforceProjectId);
        if (!project) throw new FakeBackendError(400, "salesforceProjectId is not a project of this Salesforce account");
        if (project.organization && project.organization.organizationId !== body.targetId) {
          throw new FakeBackendError(
            409,
            "this project is already linked to another WSO2 Cloud organization; choose another project of the account",
          );
        }
        body = { ...body, salesforceAccountId: account.id, salesforceProjectId: project.id };
      }
    }
    if (body.type === "raise_ai_credit_limit") {
      if (!body.region) throw new FakeBackendError(400, "region is required for a raise_ai_credit_limit request");
      if (!body.creditLimit || body.creditLimit < 1 || body.creditLimit > 100_000_000) {
        throw new FakeBackendError(400, "creditLimit must be between 1 and 100000000");
      }
      if (!body.creditLimitExpiresOn) throw new FakeBackendError(400, "creditLimitExpiresOn is required for a raise_ai_credit_limit request");
      if (!body.reason?.trim()) throw new FakeBackendError(400, "reason is required for a raise ai credit limit request");
    }
    if (this.requests.some((r) => r.status === "pending" && r.type === body.type && r.targetId === body.targetId)) {
      throw new FakeBackendError(409, `a ${body.type.replaceAll("_", " ")} request for this target is already pending`);
    }
    this.seq += 1;
    const created: BeCloudRequest = {
      reason: null,
      customerConsent: null,
      product: null,
      subscriptionId: null,
      planCode: null,
      previousPlanCode: null,
      billingAccountId: null,
      ...body,
      id: `00000000-0000-4000-8000-${String(this.seq).padStart(12, "0")}`,
      number: `WCR${String(this.seq).padStart(7, "0")}`,
      status: "pending",
      requestedBy,
      requestedOn: new Date().toISOString(),
      resolvedBy: null,
      resolvedOn: null,
      remark: null,
    };
    this.requests = [created, ...this.requests];
    return created;
  }

  private find(id: string): BeCloudRequest {
    const found = this.requests.find((r) => r.id === id);
    if (!found) throw new FakeBackendError(404, "The requested resource was not found!");
    return found;
  }

  private resolve(id: string, body: { status: string; remark?: string }): BeCloudRequest {
    const request = this.find(id);
    if (request.status !== "pending") throw new FakeBackendError(409, "This request is no longer pending.");
    if (body.status === "rejected" && !body.remark?.trim()) {
      throw new FakeBackendError(400, "remark is required to reject a request");
    }
    // Nobody decides their own request; the one exception is approving a
    // customer upgrade, which needs no approval (rejecting it is a cancel).
    const own = request.requestedBy.trim().toLowerCase() === this.me.trim().toLowerCase();
    if (own && !(body.status === "approved" && request.upgradeKind === "customer")) {
      throw new FakeBackendError(
        403,
        body.status === "approved"
          ? "You cannot approve a request you raised."
          : "a requester cannot approve or reject their own request",
      );
    }
    if (body.status === "approved") {
      if (request.upgradeKind === "customer" && !this.salesforceAccount(request.salesforceAccountId ?? "")?.hasActiveSubscription) {
        throw new FakeBackendError(
          409,
          "The customer's Salesforce account no longer has an active subscription, so this upgrade cannot be approved. The request stays pending.",
        );
      }
      if (this.applyError) throw new FakeBackendError(503, this.applyError);
    }
    const resolved: BeCloudRequest = {
      ...request,
      status: body.status as BeCloudRequest["status"],
      resolvedBy: this.me,
      resolvedOn: new Date().toISOString(),
      remark: body.remark ?? null,
    };
    this.requests = this.requests.map((r) => (r.id === id ? resolved : r));
    if (resolved.status === "approved" && resolved.type === "raise_ai_credit_limit") this.applyRaise(resolved);
    // A customer upgrade is linked in Salesforce once approved.
    return resolved.status === "approved" && resolved.upgradeKind === "customer" ? this.link(id) : resolved;
  }

  /** What billing does with an approved raise: a "replace" override that ends any active one. */
  private applyRaise(request: BeCloudRequest): void {
    const limit = request.creditLimit ?? 0;
    const expiresAt = `${request.creditLimitExpiresOn}T23:59:59Z`;
    const earlier = (this.aiCreditOverrides[request.targetId] ?? []).map((o) => ({ ...o, active: false }));
    this.aiCreditOverrides[request.targetId] = [{ operation: "replace", limit, expiresAt, active: true }, ...earlier];
    this.aiCredits = (this.aiCredits ?? []).map((r) =>
      r.organizationId === request.targetId ? { ...r, limit, exceeded: r.used >= limit } : r,
    );
  }

  /** The AI credit reads: the usage list, its totals and one org's overrides. */
  private readAICredits(path: string): unknown {
    this.aiCreditReads.push(path);
    const url = new URL(path, "http://fake");
    if (this.aiCredits === null) {
      throw new FakeBackendError(503, "WSO2 Cloud is not connected yet, so AI credit usage cannot be loaded.");
    }
    const region = url.searchParams.get("region") ?? (this.regions.length === 1 ? this.regions[0] : undefined);
    if (!region) throw new FakeBackendError(400, "Choose the WSO2 Cloud region the organization is in.");
    if (this.aiCreditsMissingIn.includes(region)) {
      throw new FakeBackendError(404, `AI credit usage is not available in the ${region.toUpperCase()} region yet.`);
    }
    const overrides = url.pathname.match(/^\/wso2-cloud\/organizations\/([^/]+)\/ai-credit-overrides$/);
    if (overrides) return { overrides: this.aiCreditOverrides[decodeURIComponent(overrides[1])] ?? [] };
    const rows = url.searchParams.get("period") === "previous" ? this.aiCreditsPrevious : this.aiCredits;
    if (url.pathname === "/wso2-cloud/ai-credits/stats") {
      return {
        totalUsage: rows.reduce((n, r) => n + r.used, 0),
        organizationsTracked: rows.length,
        atSoftLimit: rows.filter((r) => r.used * 100 >= r.limit * 80).length,
        atHardLimit: rows.filter((r) => r.exceeded).length,
      };
    }
    const limit = Number(url.searchParams.get("limit") ?? 25);
    const offset = Number(url.searchParams.get("offset") ?? 0);
    return { organizations: rows.slice(offset, offset + limit), total: rows.length };
  }

  private link(id: string): BeCloudRequest {
    const request = this.find(id);
    if (request.upgradeKind !== "customer") throw new FakeBackendError(400, "only a customer upgrade has a Salesforce account");
    if (request.status !== "approved") throw new FakeBackendError(409, `only an approved request is linked in Salesforce; this one is ${request.status}`);
    if (request.salesforceLinkStatus === "linked") return request;
    // Sales Entity refuses a project another organisation already holds (PROJECT_HAS_ORG), which
    // entity-service records as a failed link with this reason.
    const projectHeld =
      !!request.salesforceProjectId &&
      Object.entries(this.salesforceOrgs).some(
        ([orgId, rec]) => orgId !== request.targetId && rec.projectId === request.salesforceProjectId,
      );
    const linkError =
      this.linkError ??
      (projectHeld
        ? "The chosen Salesforce project is already linked to another organization. Check it in Salesforce, then retry."
        : null);
    const linked: BeCloudRequest = linkError
      ? { ...request, salesforceLinkStatus: "failed", salesforceLinkError: linkError }
      : { ...request, salesforceLinkStatus: "linked", salesforceLinkError: null, salesforceLinkedOn: new Date().toISOString() };
    if (!linkError) {
      this.salesforceOrgs[request.targetId] = {
        accountId: request.salesforceAccountId ?? null,
        region: request.region ?? null,
        projectId: request.salesforceProjectId ?? null,
        handle: this.directory[request.targetId] ?? undefined,
      };
    }
    this.requests = this.requests.map((r) => (r.id === id ? linked : r));
    return linked;
  }

  private cancel(id: string): void {
    const request = this.find(id);
    if (request.status !== "pending") throw new FakeBackendError(409, "This request is no longer pending.");
    if (request.requestedBy.toLowerCase() !== this.me.toLowerCase() && !this.isAdmin) {
      throw new FakeBackendError(403, "Only the person who raised this request, or an admin, can cancel it.");
    }
    this.requests = this.requests.filter((r) => r.id !== id);
  }

  /** Answers a GET; a refusal (404 included) throws, as the real backend answers it. */
  private read = async <T>(path: string): Promise<T | null> => {
      if (path === "/wso2-cloud/plans") return { plans: this.plans } as T;
      const named = path.match(/^\/wso2-cloud\/(organizations|users)\/([^/?]+)(?:\?region=[a-z]+)?$/);
      if (named) {
        const id = decodeURIComponent(named[2]);
        const name = this.directory[id];
        if (!name) throw new FakeBackendError(404, "Not found in WSO2 Cloud.");
        return (named[1] === "organizations" ? { id, name, handle: name, region: "us" } : { id, email: name, region: "us" }) as T;
      }
      if (path.startsWith("/wso2-cloud/ai-credits") || path.includes("/ai-credit-overrides")) return this.readAICredits(path) as T;
      if (path === "/wso2-cloud/regions") return { regions: this.subscriptions === null ? [] : this.regions } as T;
      const subs = path.match(/^\/wso2-cloud\/organizations\/([^/?]+)\/subscriptions(?:\?region=([a-z]+))?$/);
      if (subs) {
        if (this.subscriptions === null) {
          throw new FakeBackendError(503, "WSO2 Cloud is not connected yet, so the organization's subscriptions cannot be loaded.");
        }
        const region = subs[2] ?? (this.regions.length === 1 ? this.regions[0] : undefined);
        if (!region) throw new FakeBackendError(400, "Choose the WSO2 Cloud region the organization is in.");
        const orgRegion = this.orgRegions[decodeURIComponent(subs[1])];
        if (orgRegion && orgRegion !== region) {
          throw new FakeBackendError(404, `This organization was not found in the ${region.toUpperCase()} region. Check the region.`);
        }
        return { subscriptions: this.subscriptions } as T;
      }
      const orgSalesforce = path.match(/^\/wso2-cloud\/organizations\/([^/]+)\/salesforce$/);
      if (orgSalesforce) {
        if (this.organizationSalesforceGate) await this.organizationSalesforceGate;
        this.requireSalesforce();
        const rec = this.salesforceOrgs[orgSalesforce[1]];
        if (!rec) return { record: null, account: null } as T;
        return {
          record: { id: `a0X-${orgSalesforce[1]}`, handle: rec.handle ?? null, region: rec.region, projectId: rec.projectId ?? null },
          account: rec.accountId ? this.salesforceAccount(rec.accountId) : null,
        } as T;
      }
      const account = path.match(/^\/wso2-cloud\/salesforce-accounts\/([^/]+)$/);
      if (account) {
        this.requireSalesforce();
        if (this.salesforceAccountFailures > 0) {
          this.salesforceAccountFailures -= 1;
          throw new FakeBackendError(500, "Salesforce could not be read.");
        }
        return this.salesforceAccount(decodeURIComponent(account[1])) as T | null;
      }
      const id = path.slice(BASE.length + 1);
      return (this.requests.find((r) => r.id === id) ?? null) as T | null;
  };

  readonly api = {
    // Like the real client: `get` turns a 404 into null, `getResponse` throws on every non-2xx.
    get: async <T>(path: string): Promise<T | null> => {
      try {
        return await this.read<T>(path);
      } catch (e) {
        if (e instanceof FakeBackendError && e.status === 404) return null;
        throw e;
      }
    },
    getResponse: async (path: string): Promise<Response> =>
      new Response(JSON.stringify(await this.read(path)), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      }),
    post: async <TReq, TRes>(path: string, body: TReq): Promise<TRes> => {
      if (path === BASE) {
        // The portal backend's own check: an upgrade's region must be one this environment reaches.
        const region = (body as { type?: string; region?: string }).region;
        const type = (body as { type?: string }).type;
        if ((type === "upgrade_organization" || type === "raise_ai_credit_limit") && region && !this.regions.includes(region)) {
          throw new FakeBackendError(400, `The ${region.toUpperCase()} region is not available in this environment.`);
        }
        const created = this.raise(body as Parameters<FakeCloudBackend["raise"]>[0]);
        // A customer upgrade needs no approval: applied at once, as the requester. If it
        // cannot be applied the request stays pending and the error is the answer.
        if (created.upgradeKind === "customer") return this.resolve(created.id, { status: "approved" }) as TRes;
        return created as TRes;
      }
      if (path === `${BASE}/search`) {
        const { pagination } = body as { pagination: { limit: number; offset: number } };
        const page = this.requests.slice(pagination.offset, pagination.offset + pagination.limit);
        return { requests: page, total: this.requests.length } as TRes;
      }
      const resolve = path.match(/^\/wso2-cloud-requests\/([^/]+)\/resolve$/);
      if (resolve) return this.resolve(resolve[1], body as { status: string; remark?: string }) as TRes;
      throw new Error(`unexpected POST ${path}`);
    },
    put: async <TRes>(path: string): Promise<TRes> => {
      const link = path.match(/^\/wso2-cloud-requests\/([^/]+)\/salesforce-link$/);
      if (link) return this.link(link[1]) as TRes;
      throw new Error(`unexpected PUT ${path}`);
    },
    delete: async (path: string): Promise<void> => {
      this.cancel(path.slice(BASE.length + 1));
    },
  } as unknown as BackendApi;
}

export const fakeCloudBackend = new FakeCloudBackend();
