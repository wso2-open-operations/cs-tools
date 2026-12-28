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

import { QueryClient, QueryObserver } from "@tanstack/react-query";
import { describe, expect, it, vi } from "vitest";
import { WSO2_CLOUD_QUERY_KEY } from "@features/csm-wso2-cloud/api/queryKeys";
import { refreshAfterWrite } from "@features/csm-wso2-cloud/api/refreshAfterWrite";
import type { CloudRequest } from "@features/csm-wso2-cloud/types/wso2Cloud";

const NEVER = ["organization", "organizations", "user", "users", "target-name", "regions", "plans", "organization-mau"];
const UPGRADE = ["subscriptions", "salesforce-organization", "salesforce-account"];
const RAISE = ["ai-credits", "ai-credit-stats", "ai-credit-overrides"];

/** Every WSO2 Cloud query open on the page; says which were read again and which are stale after the write. */
async function write(result: Partial<CloudRequest> | undefined) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
  const reads = new Map<string, ReturnType<typeof vi.fn>>();
  for (const key of ["requests", ...NEVER, ...UPGRADE, ...RAISE]) {
    const queryFn = vi.fn().mockResolvedValue(key);
    reads.set(key, queryFn);
    const queryKey = [WSO2_CLOUD_QUERY_KEY, key, "x"];
    await client.fetchQuery({ queryKey, queryFn });
    new QueryObserver(client, { queryKey, queryFn }).subscribe(() => {});
    queryFn.mockClear();
  }
  // Read before the write settles: a query read again is no longer stale.
  const invalidated: string[] = [];
  const stop = client.getQueryCache().subscribe((e) => {
    if (e.type === "updated" && e.action.type === "invalidate") invalidated.push(String(e.query.queryKey[1]));
  });
  await refreshAfterWrite(client, result as CloudRequest | undefined);
  stop();
  const again = [...reads].filter(([, fn]) => fn.mock.calls.length > 0).map(([key]) => key);
  client.clear();
  return { again: again.sort(), invalidated: invalidated.sort() };
}

describe("refreshAfterWrite", () => {
  it.each([
    ["an applied upgrade", { type: "upgrade_organization", status: "approved" }, ["requests", ...UPGRADE]],
    ["an applied raise", { type: "raise_ai_credit_limit", status: "approved" }, ["requests", ...RAISE]],
    ["an approval that changes nothing shown elsewhere", { type: "lock_user", status: "approved" }, ["requests"]],
    ["a new pending request", { type: "upgrade_organization", status: "pending" }, ["requests"]],
    ["a rejection", { type: "raise_ai_credit_limit", status: "rejected" }, ["requests"]],
  ] as const)("reads again only what %s changed", async (_, result, expected) => {
    const { again, invalidated } = await write(result);
    expect(again).toEqual([...expected].sort());
    expect(invalidated).toEqual([...expected].sort());
  });

  it("reads only the requests again after a failure, and marks what may have changed stale", async () => {
    const { again, invalidated } = await write(undefined);
    expect(again).toEqual(["requests"]);
    expect(invalidated).toEqual(["requests", ...UPGRADE, ...RAISE].sort());
  });
});
