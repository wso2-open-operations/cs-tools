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

const { post } = vi.hoisted(() => ({ post: vi.fn() }));
vi.mock("@src/services/apiClient", () => ({ default: { post } }));

let users: typeof import("@src/services/users").users;

beforeAll(async () => {
  vi.stubEnv("CUSTOMER_PORTAL_BACKEND_URL", "https://api.example.com");
  ({ users } = await import("@src/services/users"));
});

const EMAIL = "jane.doe@example.com";
const PROJECT = "00000000-0000-0000-0000-000000000000";

describe("contact actions send the email in the body, not the URL", () => {
  beforeEach(() => {
    post.mockReset();
    post.mockResolvedValue({ data: {} });
  });

  it("delete posts to /contacts/remove", async () => {
    await users.delete(PROJECT, EMAIL).mutationFn!(undefined as never, undefined as never);
    expect(post).toHaveBeenCalledWith(`/projects/${PROJECT}/contacts/remove`, { email: EMAIL });
  });

  it("edit posts to /contacts/update-roles with the role fields", async () => {
    const roles = { isCsAdmin: true, isPortalUser: true, isSecurityContact: false };
    await users.edit(PROJECT, EMAIL).mutationFn!(roles, undefined as never);
    expect(post).toHaveBeenCalledWith(`/projects/${PROJECT}/contacts/update-roles`, { email: EMAIL, ...roles });
    expect(String(post.mock.calls[0][0])).not.toContain("example.com");
  });
});
