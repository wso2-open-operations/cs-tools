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
import { parseOrgSearch } from "@features/csm-wso2-cloud/utils/orgSearch";

describe("parseOrgSearch", () => {
  it("reads an organization id, lower-cased", () => {
    expect(parseOrgSearch(" 0F6C1A52-5B1E-4C39-9A51-2D7E1F3B8A01 ")).toEqual({
      kind: "id",
      id: "0f6c1a52-5b1e-4c39-9a51-2d7e1f3b8a01",
    });
  });

  it("reads a handle, lower-cased", () => {
    expect(parseOrgSearch("Acme-Corp")).toEqual({ kind: "handle", handle: "acme-corp" });
    expect(parseOrgSearch("a".repeat(63))).toEqual({ kind: "handle", handle: "a".repeat(63) });
  });

  it("is empty for blank input", () => {
    expect(parseOrgSearch("   ")).toEqual({ kind: "empty" });
  });

  it("refuses what WSO2 Cloud cannot search, before any call", () => {
    expect(parseOrgSearch("jane@acme.com")).toMatchObject({ kind: "invalid", reason: expect.stringMatching(/email/) });
    for (const q of ["a", "-acme", "acme corp", "Acme Corp", "acme_corp", "a".repeat(64)]) {
      expect(parseOrgSearch(q).kind).toBe("invalid");
    }
  });
});
