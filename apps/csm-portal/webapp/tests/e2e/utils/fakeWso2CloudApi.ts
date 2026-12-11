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

// In-browser fake of the WSO2 Cloud tab's backend routes, for specs that must
// not reach WSO2 Cloud, Salesforce or a database. It does not copy the
// backend's rules: every `/wso2-cloud...` call the page makes is answered by
// the same in-memory fake the tab's Vitest page tests use
// (src/features/csm-wso2-cloud/test/fakeCloudRequestsBackend.ts), so the
// browser specs and the unit tests run against one set of rules and cannot
// drift apart. `/users/me` is answered too, as the fake's signed-in user
// (`fake.me`) with the cs_engineer role. Everything else still goes to the
// network, and the browser session is still the captured one.
import type { Page, Route } from "@playwright/test";

/** The parts of the Vitest fake these specs drive (see the file named above). */
export interface FakeCloudBackendLike {
  reset(): void;
  /** The signed-in user's email: the requester of what is raised, and the approver. */
  me: string;
  isAdmin: boolean;
  /** Monthly active users per org id, newest month first. */
  mau: Record<string, { month: string; activeUsers: number; computedAt: string }[]>;
  directoryDown: boolean;
  /** Directory names by id, for ids that are not sample organisations: an org id answers with this as its handle. */
  directory: Record<string, string>;
  /** Every handle the org search sent, lower-cased, so a spec can check none was sent. */
  handleLookups: string[];
  /** Answers a GET with the backend's own refusal (a 404 included). */
  read<T>(path: string): Promise<T | null>;
  api: {
    post<TReq, TRes>(path: string, body: TReq): Promise<TRes>;
    put<TRes>(path: string): Promise<TRes>;
    delete(path: string): Promise<void>;
  };
}

/** The sample organisations the fake knows, by id, handle and name. */
export const FAKE_ORGS = {
  acme: { id: "0f6c1a52-5b1e-4c39-9a51-2d7e1f3b8a01", handle: "acme", name: "Acme Corp" },
  globex: { id: "9e8a7b6c-1d2e-4f30-a1b2-c3d4e5f60703", handle: "Globex", name: "Globex Corporation" },
} as const;

/** The seeded requests: a pending upgrade raised by sam.taylor@example.com, and two decided ones. */
export const FAKE_REQUESTS = {
  pendingUpgrade: "00000000-0000-4000-8000-000000000003",
  approvedUpgrade: "00000000-0000-4000-8000-000000000001",
} as const;
export const FAKE_REQUESTER = "sam.taylor@example.com";

// Loaded at run time from the app's own tree. The path is a variable so the e2e
// type check does not follow it into the app's sources (they use the app's path
// aliases, which tests/e2e/tsconfig.json does not know); the fake imports only
// types, so nothing else is loaded with it.
const VITEST_FAKE = "../../../src/features/csm-wso2-cloud/test/fakeCloudRequestsBackend.ts";

interface FakeModule {
  fakeCloudBackend: FakeCloudBackendLike;
}

function isRefusal(e: unknown): e is { status: number; message: string } {
  return typeof e === "object" && e !== null && typeof (e as { status?: unknown }).status === "number";
}

/** The shared fake itself (one per test worker), reset to its seed. */
export async function loadFakeCloudBackend(): Promise<FakeCloudBackendLike> {
  const { fakeCloudBackend: fake } = (await import(VITEST_FAKE)) as FakeModule;
  fake.reset();
  return fake;
}

/**
 * Routes the WSO2 Cloud tab's backend calls to the shared fake, reset to its
 * seed, and returns the fake so a spec can set it up (`fake.mau[...]`,
 * `fake.me`, ...) and read what was sent.
 */
export async function installFakeWso2CloudApi(page: Page): Promise<FakeCloudBackendLike> {
  const fake = await loadFakeCloudBackend();

  const cors = (route: Route): Record<string, string> => ({
    "access-control-allow-origin": route.request().headers()["origin"] ?? "*",
    "access-control-allow-headers": "*",
    "access-control-allow-methods": "GET,POST,PATCH,PUT,DELETE,OPTIONS",
    "access-control-allow-credentials": "true",
    "access-control-expose-headers": "Retry-After",
  });
  const json = (route: Route, body: unknown, status = 200): Promise<void> =>
    route.fulfill({ status, contentType: "application/json", headers: cors(route), body: JSON.stringify(body) });

  await page.route(
    (url) => url.pathname.includes("/wso2-cloud") || url.pathname.endsWith("/users/me"),
    async (route) => {
      const req = route.request();
      const type = req.resourceType();
      // The webapp's own pages live under /wso2-cloud too: only API calls are faked.
      if (type !== "fetch" && type !== "xhr") return route.fallback();
      if (req.method() === "OPTIONS") return route.fulfill({ status: 204, headers: cors(route) });

      const url = new URL(req.url());
      if (url.pathname.endsWith("/users/me")) {
        if (req.method() !== "GET") return route.fallback();
        return json(route, {
          id: "00000000-0000-4000-8000-00000000e2e1",
          email: fake.me,
          firstName: "E2E",
          lastName: "Engineer",
          timeZone: "UTC",
          roles: fake.isAdmin ? ["admin"] : ["cs_engineer"],
        });
      }
      // The path the app asked for, from /wso2-cloud on (the backend may sit under a base path).
      const path = url.pathname.slice(url.pathname.indexOf("/wso2-cloud")) + url.search;
      try {
        switch (req.method()) {
          case "GET": {
            const body = await fake.read(path);
            return body === null ? json(route, { message: "Not found." }, 404) : json(route, body);
          }
          case "POST":
            return json(route, await fake.api.post(path, req.postDataJSON() ?? {}), path.endsWith("/wso2-cloud-requests") ? 201 : 200);
          case "PUT":
            return json(route, await fake.api.put(path));
          case "DELETE":
            await fake.api.delete(path);
            return route.fulfill({ status: 204, headers: cors(route) });
          default:
            return json(route, { message: `The e2e fake does not answer ${req.method()} ${path}.` }, 405);
        }
      } catch (e) {
        if (isRefusal(e)) return json(route, { message: e.message }, e.status);
        return json(route, { message: `The e2e fake failed on ${req.method()} ${path}: ${String(e)}` }, 500);
      }
    },
  );
  return fake;
}

/** Answers the next handle searches with the backend's per-user limit (429), as if the user were over it. */
export async function overDirectoryLimit(page: Page, retryAfterSeconds: number): Promise<void> {
  await page.route(
    (url) => url.pathname.endsWith("/wso2-cloud/organizations/lookup"),
    async (route) => {
      if (route.request().method() === "OPTIONS") return route.fallback();
      await route.fulfill({
        status: 429,
        contentType: "application/json",
        headers: {
          "access-control-allow-origin": route.request().headers()["origin"] ?? "*",
          "access-control-allow-credentials": "true",
          "access-control-expose-headers": "Retry-After",
          "retry-after": String(retryAfterSeconds),
        },
        body: JSON.stringify({
          message: `You've looked up a lot of WSO2 Cloud organizations and users in a short time. Try again in ${retryAfterSeconds} seconds.`,
          errorCode: "wso2_cloud_directory_rate_limited",
        }),
      });
    },
  );
}
