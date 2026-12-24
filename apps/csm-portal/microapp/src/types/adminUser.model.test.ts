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
import type { UserDto } from "./adminUser.dto";
import { toAdminUser } from "./adminUser.model";

const dto = (overrides: Partial<UserDto> = {}): UserDto => ({
  id: "00000000-0000-0000-0000-000000000000",
  userName: "jane.doe@example.com",
  firstName: "Jane",
  lastName: "Doe",
  email: "jane.doe@example.com",
  phone: "+15550100000",
  timezone: "UTC",
  userType: "internal",
  roles: ["agent"],
  createdOn: "2026-11-10T08:00:00Z",
  updatedOn: "2026-11-11T08:00:00Z",
  ...overrides,
});

describe("toAdminUser", () => {
  it("maps a search row", () => {
    expect(toAdminUser(dto())).toEqual({
      id: "00000000-0000-0000-0000-000000000000",
      userName: "jane.doe@example.com",
      name: "Jane Doe",
      email: "jane.doe@example.com",
      timezone: "UTC",
      userType: "internal",
      active: undefined,
      roles: ["agent"],
    });
  });

  it("strips the staff marker from first and last names", () => {
    expect(toAdminUser(dto({ firstName: "Jane Ⓦ", lastName: "Doe ⓦ" })).name).toBe("Jane Doe");
  });

  it("falls back to a single display name when first and last are empty", () => {
    expect(toAdminUser(dto({ firstName: "", lastName: "", name: "Jane Doe ⓦ" })).name).toBe("Jane Doe");
  });

  it("defaults a missing timezone to null", () => {
    expect(toAdminUser(dto({ timezone: undefined })).timezone).toBeNull();
    expect(toAdminUser(dto({ timezone: null })).timezone).toBeNull();
  });

  it("passes an activeness flag through when present", () => {
    expect(toAdminUser(dto({ active: false })).active).toBe(false);
  });
});
