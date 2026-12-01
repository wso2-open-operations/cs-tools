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

// Fixture responses of the CSM Product Dashboard API, built for any ordered
// list of tier names so tests can prove nothing depends on the names: a
// five-tier set (P0-P4, the first with no resolution clock) and a set whose
// tiers are named T1 and T2.
import { vi } from "vitest";
import type { ByPriorityRow, ItemsResponse, Overview, PriorityTier, SlaCounts, Timeseries } from "@api/types";

export const FIVE_TIERS = ["P0", "P1", "P2", "P3", "P4"];
export const RENAMED_TIERS = ["T1", "T2"];

const HOUR = 3600;

/** Builds the ordered tier list; the first tier has no resolution clock. */
export function tiersOf(names: string[]): PriorityTier[] {
  return names.map((priority, i) => ({
    priority,
    acknowledgement: { budgetSeconds: (i + 1) * HOUR, schedule: "24x7" },
    resolution: i === 0 ? null : { budgetSeconds: (i + 1) * 24 * HOUR, schedule: "business" },
  }));
}

const stat = (n: number, delta = 0) => ({ n, delta, spark: Array.from({ length: 16 }, (_, i) => (i < 8 ? 0 : n)) });

const counts = (c: Partial<SlaCounts>): SlaCounts => ({ violated: 0, atRisk: 0, onTrack: 0, paused: 0, finished: 0, none: 0, ...c });

/**
 * An overview whose tiers are `names`; every tier and "no priority" has counts and volume.
 * Each clock's counts of a row add up to its `open`, as the API's do.
 */
export function makeOverview(names: string[]): Overview {
  const byPriority: ByPriorityRow[] = [
    ...names.map((priority, i) => ({
      priority,
      open: 27 + i,
      sla: {
        acknowledgement: counts({ violated: 1 + i, atRisk: 1, onTrack: 2, paused: 1, finished: 22 }),
        resolution: i === 0 ? counts({ none: 27 }) : counts({ violated: 20 + i, atRisk: 2, onTrack: 3, paused: 1, none: 1 }),
      },
    })),
    { priority: null, open: 3, sla: { acknowledgement: counts({ none: 3 }), resolution: counts({ none: 3 }) } },
  ];
  return {
    generatedOn: "2026-01-02T00:00:00Z",
    filters: { products: [], priorities: [] },
    options: {
      products: [
        { productName: "Alpha", owner: "org", repository: "alpha" },
        { productName: null, owner: "org", repository: "gamma" },
      ],
      priorities: tiersOf(names),
      statuses: [
        { status: "OPEN", waitsOn: "PRODUCT_TEAM" },
        { status: "WAITING_ON_CS", waitsOn: "CS_TEAM" },
        { status: "WAITING_ON_PRODUCT_TEAM", waitsOn: "PRODUCT_TEAM" },
      ],
    },
    hero: {
      violated: { acknowledgement: stat(4, 1), resolution: stat(7, -2) },
      atRisk: { acknowledgement: stat(0), resolution: stat(5) },
      productSide: stat(9),
    },
    open: byPriority.reduce((sum, r) => sum + r.open, 0),
    byProduct: [
      {
        productName: "Alpha",
        owner: "org",
        repository: "alpha",
        open: 12,
        sla: { acknowledgement: counts({ violated: 3, atRisk: 1, onTrack: 8 }), resolution: counts({ violated: 6, atRisk: 2, onTrack: 4 }) },
        worst: true,
      },
      {
        productName: null,
        owner: "org",
        repository: "gamma",
        open: 4,
        sla: { acknowledgement: counts({ onTrack: 4 }), resolution: counts({ onTrack: 4 }) },
        worst: false,
      },
    ],
    byPriority,
    volume: [
      {
        productName: "Alpha",
        owner: "org",
        repository: "alpha",
        total: 20,
        weeks: ["2026-01-05", "2026-01-12"].map((weekStart) => ({
          weekStart,
          total: names.length + 1,
          byPriority: [...names.map((priority) => ({ priority, n: 1 })), { priority: null, n: 1 }],
        })),
      },
    ],
  };
}

/** A timeseries with one series per tier, keyed and labelled by the tier. */
export function makeTimeseries(names: string[]): Timeseries {
  return {
    days: 30,
    metric: "violated",
    groupBy: "priority",
    clock: "resolution",
    dates: ["2026-01-01", "2026-01-02"],
    series: names.map((key, i) => ({ key, label: key, points: [i, i + 1] })),
  };
}

/** A clock's standing: `percentage` of a budget of `budgetHours` is consumed. */
const standing = (bucket: "violated" | "atRisk" | "onTrack" | "none", percentage: number, budgetHours = 1) => {
  const budgetSeconds = budgetHours * HOUR;
  const consumedSeconds = Math.round((budgetSeconds * percentage) / 100);
  return {
    bucket,
    sla: {
      state: bucket === "violated" ? ("BREACHED" as const) : bucket === "atRisk" ? ("AT_RISK" as const) : bucket === "none" ? ("NONE" as const) : ("OK" as const),
      budgetSeconds,
      consumedSeconds,
      remainingSeconds: Math.max(0, budgetSeconds - consumedSeconds),
      percentage,
      running: true,
      priority: null,
      policyName: null,
      schedule: "business",
      startOn: null,
      endOn: null,
      pausedSince: null,
    },
  };
};

/** Three items: one at the last tier (acknowledgement violated, resolution at risk), one unprioritised and unmapped, one at the first tier (no resolution SLA; acknowledgement at risk). */
export function makeItems(names: string[]): ItemsResponse {
  return {
    items: [
      {
        id: "11111111-1111-1111-1111-111111111111",
        number: "PD0000101",
        title: "Fix the widget",
        productName: "Alpha",
        owner: "org",
        repository: "alpha",
        issueNumber: 101,
        htmlUrl: "https://github.com/org/alpha/issues/101",
        status: "WAITING_ON_PRODUCT_TEAM",
        boardStatusRaw: null,
        waitsOn: "PRODUCT_TEAM",
        priority: names[names.length - 1],
        openedOn: "2026-01-01T00:00:00Z",
        updatedOn: "2026-01-01T12:00:00Z",
        acknowledgement: standing("violated", 130, 10),
        resolution: standing("atRisk", 80, 24),
      },
      {
        id: "22222222-2222-2222-2222-222222222222",
        number: "PD0000102",
        title: "Untitled thing",
        productName: null,
        owner: "org",
        repository: "gamma",
        issueNumber: 102,
        htmlUrl: "https://github.com/org/gamma/issues/102",
        status: "OPEN",
        boardStatusRaw: null,
        waitsOn: "PRODUCT_TEAM",
        priority: null,
        openedOn: "2026-01-01T00:00:00Z",
        updatedOn: null,
        acknowledgement: standing("onTrack", 20),
        resolution: standing("none", 0),
      },
      {
        id: "33333333-3333-3333-3333-333333333333",
        number: "PD0000103",
        title: "Ack only thing",
        productName: "Alpha",
        owner: "org",
        repository: "alpha",
        issueNumber: 103,
        htmlUrl: "https://github.com/org/alpha/issues/103",
        status: "WAITING_ON_CS",
        boardStatusRaw: null,
        waitsOn: "CS_TEAM",
        priority: names[0],
        openedOn: "2026-01-01T00:00:00Z",
        updatedOn: "2026-01-01T12:00:00Z",
        acknowledgement: standing("atRisk", 90),
        resolution: standing("none", 0),
      },
    ],
    total: 3,
    limit: 20,
    offset: 0,
  };
}

/** Builds a 200 OK Response with a JSON body, for mocking fetch. */
export function jsonResponse(body: unknown): Response {
  return new Response(JSON.stringify(body), { status: 200, headers: { "Content-Type": "application/json" } });
}

/** A fetch mock answering the three routes from fixtures built for the given tier names. */
export function fetchMockFor(names: string[]) {
  return vi.fn((input: RequestInfo | URL) => {
    const path = new URL(String(input)).pathname;
    if (path.endsWith("/product-dashboard/overview")) return Promise.resolve(jsonResponse(makeOverview(names)));
    if (path.endsWith("/product-dashboard/timeseries")) return Promise.resolve(jsonResponse(makeTimeseries(names)));
    if (path.endsWith("/product-dashboard/items")) return Promise.resolve(jsonResponse(makeItems(names)));
    return Promise.reject(new Error(`unexpected fetch: ${String(input)}`));
  });
}
