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

import { beforeAll, beforeEach, describe, expect, it, vi } from "vitest";

const { del, patch } = vi.hoisted(() => ({ del: vi.fn(), patch: vi.fn() }));
vi.mock("@src/services/apiClient", () => ({ default: { delete: del, patch } }));

let users: typeof import("@src/services/users").users;

beforeAll(async () => {
  vi.stubEnv("CUSTOMER_PORTAL_BACKEND_URL", "https://api.example.com");
  ({ users } = await import("@src/services/users"));
});

const EMAIL = "jane.doe@example.com";
const PROJECT = "00000000-0000-0000-0000-000000000000";
const MEMBERSHIP = "00000000-0000-0000-0000-000000000001";
const roles = { isCsAdmin: true, isPortalUser: true, isSecurityContact: false };

describe("contact writes", () => {
  beforeEach(() => {
    del.mockReset();
    patch.mockReset();
    del.mockResolvedValue({ data: {} });
    patch.mockResolvedValue({ data: {} });
  });

  it("delete uses DELETE on the membership with no email in the URL", async () => {
    await users.delete(PROJECT, EMAIL, MEMBERSHIP).mutationFn!(undefined as never, undefined as never);
    expect(del).toHaveBeenCalledWith(`/projects/${PROJECT}/memberships/${MEMBERSHIP}`);
    expect(String(del.mock.calls[0][0])).not.toContain("example.com");
  });

  it("edit uses PATCH on the membership with only the role fields in the body", async () => {
    await users.edit(PROJECT, EMAIL, MEMBERSHIP).mutationFn!(roles, undefined as never);
    expect(patch).toHaveBeenCalledWith(`/projects/${PROJECT}/memberships/${MEMBERSHIP}`, roles);
    expect(String(patch.mock.calls[0][0])).not.toContain("example.com");
  });

  it("delete falls back to the deprecated email route when membershipId is absent", async () => {
    await users.delete(PROJECT, EMAIL).mutationFn!(undefined as never, undefined as never);
    expect(del).toHaveBeenCalledWith(`/projects/${PROJECT}/contacts/jane.doe%40example.com`);
  });

  it("edit falls back to the deprecated email route when membershipId is absent", async () => {
    await users.edit(PROJECT, EMAIL).mutationFn!(roles, undefined as never);
    expect(patch).toHaveBeenCalledWith(`/projects/${PROJECT}/contacts/jane.doe%40example.com`, roles);
  });
});
