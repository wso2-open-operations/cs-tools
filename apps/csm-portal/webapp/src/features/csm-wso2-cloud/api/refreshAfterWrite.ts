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

import type { QueryClient } from "@tanstack/react-query";
import { WSO2_CLOUD_QUERY_KEY } from "@features/csm-wso2-cloud/api/queryKeys";
import type { CloudRequest } from "@features/csm-wso2-cloud/types/wso2Cloud";

/** What applying an upgrade changes: the organisation's plans, and its and its account's Salesforce records. */
const UPGRADE_KEYS = ["subscriptions", "salesforce-organization", "salesforce-account"];
/** What applying an AI credit raise changes. */
const RAISE_KEYS = ["ai-credits", "ai-credit-stats", "ai-credit-overrides"];

/**
 * Refreshes what a request write changed, and nothing else: every billing read writes a WSO2 Cloud audit row and
 * Directory lookups are rate-limited, so names, emails, regions and plans are never read again for one. The requests
 * always are. What an applied change shows in is read again when `result` is approved. With no `result` the write was
 * refused or failed; WSO2 Cloud may still have made the change (its answer can be lost), so those are only marked
 * stale, and read again when next opened.
 */
export function refreshAfterWrite(queryClient: QueryClient, result: CloudRequest | undefined): Promise<unknown> {
  const invalidate = (key: string, refetchType: "active" | "none" = "active") =>
    queryClient.invalidateQueries({ queryKey: [WSO2_CLOUD_QUERY_KEY, key], refetchType });
  const writes = [invalidate("requests")];
  if (!result) {
    writes.push(...[...UPGRADE_KEYS, ...RAISE_KEYS].map((key) => invalidate(key, "none")));
  } else if (result.status === "approved") {
    if (result.type === "upgrade_organization") writes.push(...UPGRADE_KEYS.map((key) => invalidate(key)));
    if (result.type === "raise_ai_credit_limit") writes.push(...RAISE_KEYS.map((key) => invalidate(key)));
  }
  return Promise.all(writes);
}
