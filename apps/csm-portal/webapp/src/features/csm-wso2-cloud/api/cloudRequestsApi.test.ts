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

import { describe, expect, it, vi } from "vitest";
import type { BackendApi } from "@api/backend/client";
import {
  type BeCloudRequest,
  cancelCloudRequest,
  createCloudRequest,
  describeCloudRequest,
  getCloudRequest,
  getCloudTargetName,
  listAllCloudRequests,
  listCloudPlans,
  listCloudRequests,
  linkCloudRequestSalesforce,
  listCloudRegions,
  listCloudSubscriptions,
  resolveCloudRequest,
  toCloudRequest,
} from "@features/csm-wso2-cloud/api/cloudRequestsApi";

const ID = "11111111-2222-3333-4444-555555555555";

function be(overrides: Partial<BeCloudRequest> = {}): BeCloudRequest {
  return {
    id: ID,
    number: "WCR0000001",
    type: "lock_user",
    targetId: "scim-1",
    reason: "Suspicious sign-ins.",
    customerConsent: null,
    product: null,
    subscriptionId: null,
    planCode: null,
    previousPlanCode: null,
    billingAccountId: null,
    status: "pending",
    requestedBy: "engineer@example.com",
    requestedOn: "2026-11-09T10:00:00Z",
    resolvedBy: null,
    resolvedOn: null,
    remark: null,
    ...overrides,
  };
}

function api(overrides: Partial<Record<"get" | "getResponse" | "post" | "put" | "delete", ReturnType<typeof vi.fn>>>): BackendApi {
  return { get: vi.fn(), post: vi.fn(), put: vi.fn(), delete: vi.fn(), ...overrides } as unknown as BackendApi;
}

describe("toCloudRequest", () => {
  it("maps a user request, leaving out what is absent", () => {
    const r = toCloudRequest(be());
    expect(r).toMatchObject({
      id: ID,
      number: "WCR0000001",
      // The email is not stored: lists show the id, the request page reads the email live.
      target: { kind: "user", id: "scim-1", label: "scim-1" },
      summary: "Lock user scim-1",
      reason: "Suspicious sign-ins.",
      status: "pending",
    });
    expect(r.upgrade).toBeUndefined();
    expect(r.resolvedBy).toBeUndefined();
  });

  it("maps an upgrade with its subscription and plans", () => {
    const r = toCloudRequest(
      be({
        type: "upgrade_organization",
        targetId: "org-1",
        reason: null,
        product: "identity",
        subscriptionId: "sub-1",
        planCode: "identity-enterprise",
        previousPlanCode: "identity-payg",
        billingAccountId: "ba-1",
      }),
    );
    expect(r.target.kind).toBe("organization");
    expect(r.summary).toBe("Upgrade identity to identity-enterprise");
    expect(r.upgrade).toEqual({
      product: "identity",
      subscriptionId: "sub-1",
      planCode: "identity-enterprise",
      previousPlanCode: "identity-payg",
      billingAccountId: "ba-1",
    });
  });
});

describe("describeCloudRequest", () => {
  it("names the change", () => {
    expect(describeCloudRequest("upgrade_organization", "acme", "identity-enterprise", "identity")).toBe(
      "Upgrade identity to identity-enterprise",
    );
    expect(describeCloudRequest("upgrade_organization", "acme", "identity-enterprise")).toBe("Upgrade acme to identity-enterprise");
    expect(describeCloudRequest("upgrade_organization", "acme")).toBe("Upgrade acme");
    expect(describeCloudRequest("delete_organization", "acme")).toBe("Delete acme");
    expect(describeCloudRequest("unlock_user", "jane@example.com")).toBe("Unlock user jane@example.com");
  });
});

describe("listCloudRequests", () => {
  it("pages through every request", async () => {
    const first = Array.from({ length: 50 }, (_, i) => be({ id: `a-${i}` }));
    const post = vi
      .fn()
      .mockResolvedValueOnce({ requests: first, total: 51 })
      .mockResolvedValueOnce({ requests: [be({ id: "last" })], total: 51 });
    const all = await listCloudRequests(api({ post }));
    expect(all.requests).toHaveLength(51);
    expect(all.complete).toBe(true);
    expect(post).toHaveBeenNthCalledWith(1, "/wso2-cloud-requests/search", { filters: {}, pagination: { limit: 50, offset: 0 } });
    expect(post).toHaveBeenNthCalledWith(2, "/wso2-cloud-requests/search", { filters: {}, pagination: { limit: 50, offset: 50 } });
  });

  it("sends the filters with every page", async () => {
    const filters = { statuses: ["pending" as const], targetId: "org-1" };
    const post = vi.fn().mockResolvedValue({ requests: [], total: 0 });
    await listCloudRequests(api({ post }), filters);
    expect(post).toHaveBeenCalledWith("/wso2-cloud-requests/search", { filters, pagination: { limit: 50, offset: 0 } });
  });

  it("stops on a short page and treats a null list as empty", async () => {
    const post = vi.fn().mockResolvedValue({ requests: null, total: 0 });
    expect(await listCloudRequests(api({ post }))).toEqual({ requests: [], complete: true });
    expect(post).toHaveBeenCalledTimes(1);
  });

  /** A page of 50 distinct requests, numbered by the offset asked for. */
  const pageAt = (total: number) =>
    vi.fn(async (_path: string, body: { pagination: { offset: number } }) => ({
      requests: Array.from({ length: 50 }, (_, i) => be({ id: `r-${body.pagination.offset + i}` })),
      total,
    }));

  it("says when it stopped before the end, and not when the last page ends it exactly", async () => {
    const more = pageAt(2001);
    const cut = await listCloudRequests(api({ post: more }));
    expect(cut.requests).toHaveLength(2000);
    expect(cut.complete).toBe(false);
    expect(more).toHaveBeenCalledTimes(40);

    const exact = pageAt(2000);
    const all = await listCloudRequests(api({ post: exact }));
    expect(all.complete).toBe(true);
    expect(exact).toHaveBeenCalledTimes(40);
  });

  it("does not call the list complete when a request was cancelled between two pages", async () => {
    // 51 requests; a-0 is cancelled after page 1, so a-50 moves up into page 1's range and page 2 is empty.
    const first = Array.from({ length: 50 }, (_, i) => be({ id: `a-${i}` }));
    const post = vi
      .fn()
      .mockResolvedValueOnce({ requests: first, total: 51 })
      .mockResolvedValueOnce({ requests: [], total: 50 });
    const list = await listCloudRequests(api({ post }));
    expect(list.requests).toHaveLength(50);
    expect(list.complete).toBe(false);
  });

  it("keeps a request read twice once, when one was raised between two pages", async () => {
    const first = Array.from({ length: 50 }, (_, i) => be({ id: `a-${i}` }));
    // A new request at the top pushes a-49 onto page 2.
    const post = vi
      .fn()
      .mockResolvedValueOnce({ requests: first, total: 51 })
      .mockResolvedValueOnce({ requests: [be({ id: "a-49" }), be({ id: "a-50" })], total: 52 });
    const list = await listCloudRequests(api({ post }));
    expect(list.requests.map((r) => r.id).filter((id) => id === "a-49")).toHaveLength(1);
    expect(list.complete).toBe(false);
  });
});

describe("listAllCloudRequests", () => {
  type SearchBody = { filters: { statuses?: string[] }; pagination: { offset: number } };

  it("reads the list once when it is whole", async () => {
    const post = vi.fn().mockResolvedValue({ requests: [be()], total: 1 });
    const list = await listAllCloudRequests(api({ post }));
    expect(list).toMatchObject({ complete: true, pendingComplete: true });
    expect(post).toHaveBeenCalledTimes(1);
  });

  it("adds a pending request older than the newest 2,000, at the end", async () => {
    const old = be({ id: "old-pending", requestedOn: "2026-01-01T00:00:00Z" });
    const post = vi.fn(async (_path: string, body: SearchBody) =>
      body.filters.statuses
        ? { requests: [old], total: 1 }
        : {
            requests: Array.from({ length: 50 }, (_, i) => be({ id: `r-${body.pagination.offset + i}`, status: "approved" })),
            total: 2001,
          },
    );
    const list = await listAllCloudRequests(api({ post }));
    expect(list.requests).toHaveLength(2001);
    expect(list.requests.at(-1)?.id).toBe("old-pending");
    expect(list).toMatchObject({ complete: false, pendingComplete: true });
  });

  it("keeps a request found by both reads once, as the later read has it", async () => {
    const post = vi.fn(async (_path: string, body: SearchBody) =>
      body.filters.statuses
        ? { requests: [be({ reason: "newer" })], total: 1 }
        : { requests: [be({ reason: "older" })], total: 2 },
    );
    const list = await listAllCloudRequests(api({ post }));
    expect(list.requests).toHaveLength(1);
    expect(list.requests[0].reason).toBe("newer");
  });
});

describe("the single-request calls", () => {
  it("reads one, or null when there is none", async () => {
    const get = vi.fn().mockResolvedValueOnce(be()).mockResolvedValueOnce(null);
    expect((await getCloudRequest(api({ get }), ID))?.number).toBe("WCR0000001");
    expect(await getCloudRequest(api({ get }), ID)).toBeNull();
    expect(get).toHaveBeenCalledWith(`/wso2-cloud-requests/${ID}`);
  });

  it("raises a request with only what was given, trimmed", async () => {
    const post = vi.fn().mockResolvedValue(be());
    await createCloudRequest(api({ post }), {
      type: "lock_user",
      target: { kind: "user", id: "scim-1", label: "jane@example.com" },
      reason: "  Suspicious sign-ins.  ",
      customerConsent: "   ",
    });
    expect(post).toHaveBeenCalledWith("/wso2-cloud-requests", {
      type: "lock_user",
      targetId: "scim-1",
      reason: "Suspicious sign-ins.",
    });
  });

  it("raises an upgrade with its plan, leaving out what is not set", async () => {
    const post = vi.fn().mockResolvedValue(be({ type: "upgrade_organization" }));
    await createCloudRequest(api({ post }), {
      type: "upgrade_organization",
      target: { kind: "organization", id: "org-1", label: "acme" },
      upgrade: { product: "identity", subscriptionId: "sub-1", planCode: "identity-enterprise", kind: "internal", region: "us" },
    });
    expect(post).toHaveBeenCalledWith("/wso2-cloud-requests", {
      type: "upgrade_organization",
      targetId: "org-1",
      product: "identity",
      subscriptionId: "sub-1",
      planCode: "identity-enterprise",
      upgradeKind: "internal",
      region: "us",
    });
    await createCloudRequest(api({ post }), {
      type: "upgrade_organization",
      target: { kind: "organization", id: "org-1", label: "acme" },
      upgrade: {
        product: "identity",
        subscriptionId: "sub-1",
        planCode: "identity-enterprise",
        previousPlanCode: "identity-payg",
        kind: "customer",
        salesforceAccountId: " 001000000000001AAA ",
        region: "eu",
      },
    });
    expect(post).toHaveBeenLastCalledWith(
      "/wso2-cloud-requests",
      expect.objectContaining({
        previousPlanCode: "identity-payg",
        upgradeKind: "customer",
        salesforceAccountId: "001000000000001AAA",
        region: "eu",
      }),
    );
  });

  it("maps a customer upgrade's Salesforce fields and its link", () => {
    const got = toCloudRequest(
      be({
        type: "upgrade_organization",
        subscriptionId: "sub-1",
        planCode: "identity-enterprise",
        upgradeKind: "customer",
        salesforceAccountId: "001000000000001AAA",
        region: "eu",
        salesforceLinkStatus: "failed",
        salesforceLinkError: "Salesforce could not be reached. Retry later.",
      }),
    );
    expect(got.upgrade).toMatchObject({
      kind: "customer",
      salesforceAccountId: "001000000000001AAA",
      region: "eu",
      salesforceLink: { status: "failed", error: "Salesforce could not be reached. Retry later." },
    });
  });

  it("links a request in Salesforce with a PUT", async () => {
    const put = vi.fn().mockResolvedValue(be({ status: "approved" }));
    await linkCloudRequestSalesforce(api({ put }), ID);
    expect(put).toHaveBeenCalledWith(`/wso2-cloud-requests/${ID}/salesforce-link`, {});
  });

  it("resolves, sending a remark only when there is one", async () => {
    const post = vi.fn().mockResolvedValue(be({ status: "approved" }));
    await resolveCloudRequest(api({ post }), ID, "approved");
    expect(post).toHaveBeenLastCalledWith(`/wso2-cloud-requests/${ID}/resolve`, { status: "approved" });
    await resolveCloudRequest(api({ post }), ID, "rejected", " No contract. ");
    expect(post).toHaveBeenLastCalledWith(`/wso2-cloud-requests/${ID}/resolve`, { status: "rejected", remark: "No contract." });
  });

  it("cancels", async () => {
    const del = vi.fn().mockResolvedValue(undefined);
    await cancelCloudRequest(api({ delete: del }), ID);
    expect(del).toHaveBeenCalledWith(`/wso2-cloud-requests/${ID}`);
  });
});

describe("the upgrade form's reads", () => {
  const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200 });

  it("lists an organisation's subscriptions, empty when there are none", async () => {
    const subs = [{ id: "sub-1", product: "identity", planCode: "identity-payg", status: "active" }];
    const getResponse = vi
      .fn()
      .mockResolvedValueOnce(json({ subscriptions: subs }))
      .mockResolvedValueOnce(json({ subscriptions: null }));
    expect(await listCloudSubscriptions(api({ getResponse }), "org 1")).toEqual(subs);
    expect(getResponse).toHaveBeenCalledWith("/wso2-cloud/organizations/org%201/subscriptions");
    expect(await listCloudSubscriptions(api({ getResponse }), "org-1")).toEqual([]);
  });

  it("lists them in a region when one is named", async () => {
    const getResponse = vi.fn().mockResolvedValue(json({ subscriptions: [] }));
    await listCloudSubscriptions(api({ getResponse }), "org-1", "eu");
    expect(getResponse).toHaveBeenCalledWith("/wso2-cloud/organizations/org-1/subscriptions?region=eu");
  });

  it("lets a 404 (not in this region) through as an error, not as no subscriptions", async () => {
    const notFound = Object.assign(new Error("This organization was not found in the EU region."), { status: 404 });
    const getResponse = vi.fn().mockRejectedValue(notFound);
    await expect(listCloudSubscriptions(api({ getResponse }), "org-1", "eu")).rejects.toMatchObject({ status: 404 });
  });

  it("lists this environment's regions, leaving out codes it does not know", async () => {
    const get = vi.fn().mockResolvedValueOnce({ regions: ["us", "apac", "eu"] }).mockResolvedValueOnce(null);
    expect(await listCloudRegions(api({ get }))).toEqual(["us", "eu"]);
    expect(get).toHaveBeenCalledWith("/wso2-cloud/regions");
    expect(await listCloudRegions(api({ get }))).toEqual([]);
  });

  it("lists the configured plans", async () => {
    const plans = { identity: [{ code: "identity-enterprise", label: "Enterprise" }] };
    const get = vi.fn().mockResolvedValueOnce({ plans }).mockResolvedValueOnce(null);
    expect(await listCloudPlans(api({ get }))).toEqual(plans);
    expect(get).toHaveBeenCalledWith("/wso2-cloud/plans");
    expect(await listCloudPlans(api({ get }))).toEqual({});
  });
});

describe("getCloudTargetName", () => {
  it("reads an org's handle and a user's email from WSO2 Cloud's directory", async () => {
    const get = vi.fn().mockResolvedValueOnce({ handle: "acme", name: "Acme" }).mockResolvedValueOnce({ email: "jane@example.com" });
    await expect(getCloudTargetName(api({ get }), { kind: "organization", id: "org 1" }, "eu")).resolves.toBe("acme");
    expect(get).toHaveBeenLastCalledWith("/wso2-cloud/organizations/org%201?region=eu");
    await expect(getCloudTargetName(api({ get }), { kind: "user", id: "u-1" })).resolves.toBe("jane@example.com");
    expect(get).toHaveBeenLastCalledWith("/wso2-cloud/users/u-1");
  });

  it("is null when no region knows the id", async () => {
    const get = vi.fn().mockResolvedValue(null);
    await expect(getCloudTargetName(api({ get }), { kind: "user", id: "u-1" })).resolves.toBeNull();
  });
});
