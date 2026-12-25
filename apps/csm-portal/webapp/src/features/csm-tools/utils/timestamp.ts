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

export interface TimestampRow {
  label: string;
  value: string;
}

/** "5 min ago", "2 days from now" and so on, from a gap in milliseconds (positive = past). */
export function relativeTime(diffMs: number): string {
  const abs = Math.abs(diffMs);
  const dir = diffMs < 0 ? "from now" : "ago";
  if (abs < 60000) return "just now";
  if (abs < 3600000) return `${Math.round(abs / 60000)} min ${dir}`;
  if (abs < 86400000) return `${Math.round(abs / 3600000)} hr ${dir}`;
  if (abs < 2592000000) return `${Math.round(abs / 86400000)} days ${dir}`;
  if (abs < 31536000000) return `${Math.round(abs / 2592000000)} months ${dir}`;
  return `${Math.round(abs / 31536000000)} years ${dir}`;
}

/**
 * Reads a signed whole number as Unix seconds (or milliseconds when its size exceeds 1e11) and
 * anything else as a date string, then lists it in several forms.
 * `nowMs` is passed in so the "Relative" row is the caller's to refresh.
 */
export function convertTimestamp(input: string, nowMs: number): ToolResult<TimestampRow[]> {
  const val = input.trim();
  if (!val) return fail("Please enter a timestamp or date string.");

  let date: Date;
  if (/^[+-]?\d+$/.test(val)) {
    // Seconds or milliseconds by size alone, so a negative (pre-1970) value works too.
    const n = Number(val);
    date = new Date(Math.abs(n) > 1e11 ? n : n * 1000);
  } else {
    date = new Date(val);
  }
  if (Number.isNaN(date.getTime())) return fail("Invalid timestamp or date string.");

  const ms = date.getTime();
  return ok([
    { label: "UTC", value: date.toUTCString() },
    { label: "Local", value: date.toLocaleString() },
    { label: "ISO 8601", value: date.toISOString() },
    { label: "Unix (seconds)", value: Math.floor(ms / 1000).toString() },
    { label: "Unix (ms)", value: ms.toString() },
    { label: "Relative", value: relativeTime(nowMs - ms) },
  ]);
}
