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

import { afterEach, describe, expect, it, vi } from "vitest";
import { clampUuidCount, generateUuids, UUID_MAX_COUNT } from "./uuid";

describe("uuid", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("clamps the count to 1..100 and falls back to 1", () => {
    expect(clampUuidCount("5")).toBe(5);
    expect(clampUuidCount("0")).toBe(1);
    expect(clampUuidCount("-3")).toBe(1);
    expect(clampUuidCount("")).toBe(1);
    expect(clampUuidCount("abc")).toBe(1);
    expect(clampUuidCount("500")).toBe(UUID_MAX_COUNT);
    expect(clampUuidCount("2.9")).toBe(2);
  });

  it("makes the requested number of version 4 UUIDs", () => {
    const r = generateUuids(3);
    expect(r.ok).toBe(true);
    const values = r.ok ? r.value : [];
    expect(values).toHaveLength(3);
    for (const v of values) {
      expect(v).toMatch(/^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/);
    }
    expect(new Set(values).size).toBe(3);
  });

  it("caps the count at 100", () => {
    const r = generateUuids(1000);
    expect(r.ok && r.value).toHaveLength(100);
  });

  it("uses the supplied source", () => {
    expect(generateUuids(2, () => "00000000-0000-0000-0000-000000000000")).toEqual({
      ok: true,
      value: ["00000000-0000-0000-0000-000000000000", "00000000-0000-0000-0000-000000000000"],
    });
  });

  it("reports a browser without randomUUID", () => {
    vi.stubGlobal("crypto", {});
    expect(generateUuids(1)).toEqual({
      ok: false,
      error: "crypto.randomUUID() requires HTTPS or localhost.",
    });
  });
});

describe("clampUuidCount numeric forms", () => {
  it("reads exponents, truncates fractions, and falls back to 1 for non-numbers", () => {
    expect(clampUuidCount("1e2")).toBe(100);
    expect(clampUuidCount("2.9")).toBe(2);
    expect(clampUuidCount("1e400")).toBe(1);
    expect(clampUuidCount("5abc")).toBe(1);
    expect(clampUuidCount(" 7 ")).toBe(7);
  });
});
