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
import { generatePassword, passwordStrength, type PasswordOptions } from "./password";

const ALL: PasswordOptions = { length: 16, upper: true, lower: true, numbers: true, symbols: true };

/** A source that plays back a fixed list of values. */
function sequence(values: number[]): (a: Uint32Array) => void {
  let at = 0;
  return (array) => {
    for (let i = 0; i < array.length; i++) array[i] = values[at++ % values.length];
  };
}

describe("generatePassword", () => {
  it("has the requested length and only the chosen character sets", () => {
    const r = generatePassword({ length: 40, upper: false, lower: false, numbers: true, symbols: false });
    expect(r.ok && r.value).toMatch(/^[0-9]{40}$/);
    const mixed = generatePassword({ ...ALL, length: 128 });
    expect(mixed.ok && mixed.value).toHaveLength(128);
  });

  it("maps random values onto the alphabet in order (upper, lower, numbers, symbols)", () => {
    const r = generatePassword(
      { length: 4, upper: true, lower: false, numbers: true, symbols: false },
      sequence([0, 25, 26, 35]),
    );
    expect(r).toEqual({ ok: true, value: "AZ09" });
  });

  it("redraws values from the uneven tail of the range", () => {
    // 36 characters: 2^32 % 36 = 4, so values at or above 2^32 - 4 are rejected.
    const r = generatePassword(
      { length: 4, upper: true, lower: false, numbers: true, symbols: false },
      sequence([0xffffffff, 0xfffffffc, 1, 2, 3, 4]),
    );
    expect(r).toEqual({ ok: true, value: "BCDE" });
  });

  it("clamps the length to 4..128", () => {
    expect(generatePassword({ ...ALL, length: 1 })).toMatchObject({ ok: true, value: expect.stringMatching(/^.{4}$/) });
    expect(generatePassword({ ...ALL, length: 9999 })).toMatchObject({
      ok: true,
      value: expect.stringMatching(/^.{128}$/),
    });
    expect(generatePassword({ ...ALL, length: Number.NaN })).toMatchObject({
      ok: true,
      value: expect.stringMatching(/^.{4}$/),
    });
  });

  it("needs at least one character set", () => {
    expect(generatePassword({ length: 16, upper: false, lower: false, numbers: false, symbols: false })).toEqual({
      ok: false,
      error: "Select at least one character type.",
    });
  });

  it("does not repeat itself between calls", () => {
    const a = generatePassword(ALL);
    const b = generatePassword(ALL);
    expect(a.ok && b.ok && a.value !== b.value).toBe(true);
  });
});

describe("passwordStrength", () => {
  it("scores length and character variety", () => {
    expect(passwordStrength({ length: 4, upper: false, lower: true, numbers: false, symbols: false })).toMatchObject({
      label: "Very Weak",
      percent: 16,
      tone: "error",
    });
    expect(passwordStrength({ length: 8, upper: false, lower: true, numbers: false, symbols: false }).label).toBe("Weak");
    expect(passwordStrength({ length: 12, upper: true, lower: true, numbers: false, symbols: false }).label).toBe("Good");
    expect(passwordStrength({ length: 16, upper: true, lower: true, numbers: false, symbols: false }).label).toBe("Strong");
    expect(passwordStrength(ALL)).toMatchObject({ label: "Very Strong", percent: 100, tone: "success" });
  });
});
