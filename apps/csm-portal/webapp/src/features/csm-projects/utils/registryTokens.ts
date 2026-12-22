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

import { parseBackendTimestamp } from "@utils/dateTime";
import type {
  RegistryToken,
  RegistryTokenStatus,
} from "@features/csm-projects/types/registryTokens";

/** Column headers of the registry tokens table, in display order. */
export const REGISTRY_TOKEN_COLUMNS = [
  "Name",
  "Type",
  "Created for",
  "Created by",
  "Created",
  "Expires",
  "Status",
  "Access",
] as const;

/** True when the token carries a real expiry (-1, 0 and absent mean none). */
export function hasRegistryTokenExpiry(
  expiresAt: number | null | undefined,
): expiresAt is number {
  return typeof expiresAt === "number" && expiresAt > 0;
}

/**
 * Disabled wins over everything; otherwise a real expiry in the past is
 * Expired; everything else (including no expiry) is Active.
 */
export function deriveRegistryTokenStatus(
  token: Pick<RegistryToken, "disable" | "expiresAt">,
  nowMs: number = Date.now(),
): RegistryTokenStatus {
  if (token.disable) return "Disabled";
  if (hasRegistryTokenExpiry(token.expiresAt) && token.expiresAt * 1000 < nowMs) {
    return "Expired";
  }
  return "Active";
}

/** Expiry (Unix seconds) as an ISO string, or null when there is none. */
export function registryTokenExpiryIso(
  expiresAt: number | null | undefined,
): string | null {
  if (!hasRegistryTokenExpiry(expiresAt)) return null;
  const date = new Date(expiresAt * 1000);
  return Number.isNaN(date.getTime()) ? null : date.toISOString();
}

/** The name to show: displayName, falling back to name. */
export function registryTokenLabel(token: RegistryToken): string {
  return token.displayName?.trim() || token.name;
}

function createdMs(token: RegistryToken): number {
  return parseBackendTimestamp(token.creationTime)?.getTime() ?? Number.NEGATIVE_INFINITY;
}

/** Newest created first; tokens with no readable creation time go last. */
export function sortRegistryTokensNewestFirst(tokens: RegistryToken[]): RegistryToken[] {
  return [...tokens].sort((a, b) => {
    const ta = createdMs(a);
    const tb = createdMs(b);
    if (ta === tb) return 0;
    return ta < tb ? 1 : -1;
  });
}

/** Case-insensitive match on name, created for and created by. */
export function filterRegistryTokens(
  tokens: RegistryToken[],
  query: string,
): RegistryToken[] {
  const q = query.trim().toLowerCase();
  if (!q) return tokens;
  return tokens.filter((t) =>
    [t.displayName, t.name, t.createdFor, t.createdBy].some((v) =>
      (v ?? "").toLowerCase().includes(q),
    ),
  );
}
