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
import { convertTimestamp, relativeTime } from "./timestamp";

const NOW = Date.UTC(2030, 0, 1, 0, 0, 0);

function rows(input: string, now = NOW): Record<string, string> {
  const r = convertTimestamp(input, now);
  if (!r.ok) throw new Error(r.error);
  return Object.fromEntries(r.value.map((row) => [row.label, row.value]));
}

describe("convertTimestamp", () => {
  it("reads digits as Unix seconds", () => {
    const r = rows("1700000000");
    expect(r["ISO 8601"]).toBe("2023-11-14T22:13:20.000Z");
    expect(r["UTC"]).toBe("Tue, 14 Nov 2023 22:13:20 GMT");
    expect(r["Unix (seconds)"]).toBe("1700000000");
    expect(r["Unix (ms)"]).toBe("1700000000000");
  });

  it("reads large digit strings as milliseconds", () => {
    expect(rows("1700000000000")["ISO 8601"]).toBe("2023-11-14T22:13:20.000Z");
  });

  it("reads a date string", () => {
    const r = rows("2024-01-15T10:30:00Z");
    expect(r["Unix (seconds)"]).toBe("1705314600");
    expect(r["ISO 8601"]).toBe("2024-01-15T10:30:00.000Z");
  });

  it("lists the rows in order, including Local", () => {
    const r = convertTimestamp("0", NOW);
    expect(r.ok && r.value.map((x) => x.label)).toEqual([
      "UTC",
      "Local",
      "ISO 8601",
      "Unix (seconds)",
      "Unix (ms)",
      "Relative",
    ]);
  });

  it("computes the relative row against the given time", () => {
    expect(rows("1893456000", Date.UTC(2030, 0, 1, 0, 0, 0))["Relative"]).toBe("just now");
    expect(rows("1893456000", Date.UTC(2030, 0, 1, 2, 0, 0))["Relative"]).toBe("2 hr ago");
    expect(rows("1893456000", Date.UTC(2029, 11, 25, 0, 0, 0))["Relative"]).toBe("7 days from now");
  });

  it("asks for input and rejects what it cannot read", () => {
    expect(convertTimestamp("", NOW)).toEqual({ ok: false, error: "Please enter a timestamp or date string." });
    expect(convertTimestamp("not a date", NOW)).toEqual({ ok: false, error: "Invalid timestamp or date string." });
    expect(convertTimestamp("99999999999999999999", NOW).ok).toBe(false);
  });
});

describe("relativeTime", () => {
  it("steps through the units with the original's boundaries", () => {
    expect(relativeTime(59_999)).toBe("just now");
    expect(relativeTime(60_000)).toBe("1 min ago");
    expect(relativeTime(-120_000)).toBe("2 min from now");
    expect(relativeTime(3_600_000)).toBe("1 hr ago");
    expect(relativeTime(86_400_000)).toBe("1 days ago");
    expect(relativeTime(2_592_000_000)).toBe("1 months ago");
    expect(relativeTime(31_536_000_000 * 3)).toBe("3 years ago");
    expect(relativeTime(-31_536_000_000)).toBe("1 years from now");
  });
});

describe("convertTimestamp signed values", () => {
  it("reads a negative number as seconds before 1970", () => {
    expect(rows("-86400")["ISO 8601"]).toBe("1969-12-31T00:00:00.000Z");
    expect(rows("-1000")["Unix (seconds)"]).toBe("-1000");
  });

  it("picks milliseconds by absolute size, and accepts a plus sign", () => {
    expect(rows("-1700000000000")["Unix (ms)"]).toBe("-1700000000000");
    expect(rows("+86400")["ISO 8601"]).toBe("1970-01-02T00:00:00.000Z");
  });

  it("still reads an ISO date", () => {
    expect(rows("2030-01-01T00:00:00Z")["Unix (seconds)"]).toBe("1893456000");
  });
});
