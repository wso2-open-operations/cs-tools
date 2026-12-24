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

import { fail, ok, type ToolResult } from "./result";

export interface PasswordOptions {
  length: number;
  upper: boolean;
  lower: boolean;
  numbers: boolean;
  symbols: boolean;
}

export const PASSWORD_MIN_LENGTH = 4;
export const PASSWORD_MAX_LENGTH = 128;

const UPPER = "ABCDEFGHIJKLMNOPQRSTUVWXYZ";
const LOWER = "abcdefghijklmnopqrstuvwxyz";
const NUMBERS = "0123456789";
const SYMBOLS = "!@#$%^&*()_+-=[]{}|;:,.<>?";

type FillRandom = (array: Uint32Array) => void;

const defaultFill: FillRandom = (array) => {
  crypto.getRandomValues(array);
};

/**
 * Draws characters from the chosen sets with `crypto.getRandomValues`.
 * Values that would favour the first characters of the alphabet (the tail of
 * the 32-bit range that does not divide evenly) are redrawn, so every
 * character is equally likely.
 */
export function generatePassword(
  options: PasswordOptions,
  fillRandom: FillRandom = defaultFill,
): ToolResult {
  const { upper, lower, numbers, symbols } = options;
  if (!upper && !lower && !numbers && !symbols) return fail("Select at least one character type.");
  const length = Math.min(
    PASSWORD_MAX_LENGTH,
    Math.max(PASSWORD_MIN_LENGTH, Math.trunc(options.length) || PASSWORD_MIN_LENGTH),
  );

  const chars = (upper ? UPPER : "") + (lower ? LOWER : "") + (numbers ? NUMBERS : "") + (symbols ? SYMBOLS : "");
  const limit = 0x100000000 - (0x100000000 % chars.length);

  let out = "";
  while (out.length < length) {
    const batch = new Uint32Array(length - out.length);
    fillRandom(batch);
    for (const n of batch) {
      if (n < limit && out.length < length) out += chars[n % chars.length];
    }
  }
  return ok(out);
}

export interface PasswordStrength {
  /** 0 to 100, for the bar. */
  percent: number;
  label: string;
  /** Which theme colour the bar and label use. */
  tone: "error" | "warning" | "info" | "success";
}

const LEVELS: ReadonlyArray<PasswordStrength> = [
  { percent: 16, tone: "error", label: "Very Weak" },
  { percent: 33, tone: "error", label: "Weak" },
  { percent: 50, tone: "warning", label: "Fair" },
  { percent: 66, tone: "info", label: "Good" },
  { percent: 83, tone: "success", label: "Strong" },
  { percent: 100, tone: "success", label: "Very Strong" },
];

/** A rough score from the length and the character sets chosen, not from the password itself. */
export function passwordStrength(options: PasswordOptions): PasswordStrength {
  const { length, upper, lower, numbers, symbols } = options;
  let score = 0;
  if (length >= 8) score++;
  if (length >= 12) score++;
  if (length >= 16) score++;
  if (upper && lower) score++;
  if (numbers) score++;
  if (symbols) score++;
  return LEVELS[Math.min(score, LEVELS.length - 1)];
}
