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

import { describe, expect, it } from "vitest";
import type { RegistryToken } from "@features/csm-projects/types/registryTokens";
import {
  deriveRegistryTokenStatus,
  filterRegistryTokens,
  registryTokenExpiryIso,
  registryTokenLabel,
  sortRegistryTokensNewestFirst,
} from "@features/csm-projects/utils/registryTokens";

const NOW = Date.UTC(2026, 5, 1, 12, 0, 0);
const NOW_S = NOW / 1000;

function tok(overrides: Partial<RegistryToken> = {}): RegistryToken {
  return { name: "token-a", disable: false, duration: 30, permissions: [], ...overrides };
}

describe("deriveRegistryTokenStatus", () => {
  it("is Disabled whenever disable is true, even when also expired", () => {
    expect(deriveRegistryTokenStatus(tok({ disable: true, expiresAt: NOW_S - 100 }), NOW)).toBe("Disabled");
  });

  it("is Expired for a past expiry", () => {
    expect(deriveRegistryTokenStatus(tok({ expiresAt: NOW_S - 1 }), NOW)).toBe("Expired");
  });

  it("is Active for a future expiry", () => {
    expect(deriveRegistryTokenStatus(tok({ expiresAt: NOW_S + 3600 }), NOW)).toBe("Active");
  });

  it.each([-1, 0, undefined])("is Active when expiresAt is %s (no expiry)", (expiresAt) => {
    expect(deriveRegistryTokenStatus(tok({ expiresAt }), NOW)).toBe("Active");
  });
});

describe("registryTokenExpiryIso", () => {
  it("converts Unix seconds to an ISO string", () => {
    expect(registryTokenExpiryIso(NOW_S)).toBe("2026-06-01T12:00:00.000Z");
  });

  it.each([-1, 0, undefined, null])("is null for %s", (v) => {
    expect(registryTokenExpiryIso(v)).toBeNull();
  });
});

describe("registryTokenLabel", () => {
  it("prefers displayName and falls back to name", () => {
    expect(registryTokenLabel(tok({ displayName: "Build pipeline" }))).toBe("Build pipeline");
    expect(registryTokenLabel(tok({ displayName: "  " }))).toBe("token-a");
    expect(registryTokenLabel(tok())).toBe("token-a");
  });
});

describe("sortRegistryTokensNewestFirst", () => {
  it("orders by creation time descending, unreadable times last, without mutating", () => {
    const input = [
      tok({ name: "old", creationTime: "2026-01-01T00:00:00Z" }),
      tok({ name: "none" }),
      tok({ name: "new", creationTime: "2026-03-01T00:00:00Z" }),
    ];
    const out = sortRegistryTokensNewestFirst(input);
    expect(out.map((t) => t.name)).toEqual(["new", "old", "none"]);
    expect(input.map((t) => t.name)).toEqual(["old", "none", "new"]);
  });
});

describe("filterRegistryTokens", () => {
  const list = [
    tok({ name: "a", displayName: "Build pipeline", createdBy: "jane.doe@example.com", createdFor: "svc-account@example.com" }),
    tok({ name: "b", createdBy: "someone.else@example.com" }),
  ];

  it("returns everything for a blank query", () => {
    expect(filterRegistryTokens(list, "  ")).toHaveLength(2);
  });

  it("matches name, created for and created by, case-insensitively", () => {
    expect(filterRegistryTokens(list, "BUILD")).toHaveLength(1);
    expect(filterRegistryTokens(list, "svc-account")).toHaveLength(1);
    expect(filterRegistryTokens(list, "someone.else")[0].name).toBe("b");
    expect(filterRegistryTokens(list, "nomatch")).toHaveLength(0);
  });
});
