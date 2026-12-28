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
import { parseUserSearch } from "@features/csm-wso2-cloud/utils/userSearch";

describe("parseUserSearch", () => {
  it("reads a user id, trimmed and lower-cased", () => {
    expect(parseUserSearch(" 00000000-0000-4000-8000-0000000000A1 ")).toEqual({
      kind: "id",
      id: "00000000-0000-4000-8000-0000000000a1",
    });
  });

  it("is empty for blank input", () => {
    expect(parseUserSearch("   ")).toEqual({ kind: "empty" });
  });

  it("says an email cannot be searched", () => {
    expect(parseUserSearch("jane@acme.com")).toMatchObject({ kind: "invalid", reason: expect.stringMatching(/by email/) });
  });

  it("refuses names and partial ids, before any call", () => {
    for (const q of ["jane", "00000000", "00000000-0000-4000-8000-0000000000a", "not-a-uuid-at-all-0000-000000000000"]) {
      expect(parseUserSearch(q)).toMatchObject({ kind: "invalid", reason: expect.stringMatching(/not a user ID/) });
    }
  });
});
