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
import { REGEX_MAX_MATCHES, runRegex, type RegexFlags } from "./regex";

const G: RegexFlags = { g: true, i: false, m: false, s: false };
const NONE: RegexFlags = { g: false, i: false, m: false, s: false };

function run(pattern: string, flags: RegexFlags, text: string) {
  const r = runRegex(pattern, flags, text);
  if (!r.ok) throw new Error(r.error);
  return r.value;
}

describe("runRegex", () => {
  it("finds every match with a global flag and splits the text into segments", () => {
    const r = run("\\d+", G, "a1b22c333");
    expect(r.matches.map((m) => [m.value, m.index])).toEqual([
      ["1", 1],
      ["22", 3],
      ["333", 6],
    ]);
    expect(r.segments).toEqual([
      { text: "a", matched: false },
      { text: "1", matched: true },
      { text: "b", matched: false },
      { text: "22", matched: true },
      { text: "c", matched: false },
      { text: "333", matched: true },
    ]);
  });

  it("finds only the first match without the global flag", () => {
    const r = run("\\d+", NONE, "a1b22");
    expect(r.matches).toHaveLength(1);
    expect(r.matches[0].value).toBe("1");
  });

  it("honours the i, m and s flags", () => {
    expect(run("abc", { ...G, i: true }, "ABC abc").matches).toHaveLength(2);
    expect(run("^b", { ...G, m: true }, "a\nb").matches).toHaveLength(1);
    expect(run("^b", G, "a\nb").matches).toHaveLength(0);
    expect(run("a.b", { ...G, s: true }, "a\nb").matches).toHaveLength(1);
    expect(run("a.b", G, "a\nb").matches).toHaveLength(0);
  });

  it("returns capture groups by position, undefined for one that did not take part", () => {
    const r = run("(a)|(b)", G, "ab");
    expect(r.matches[0].groups).toEqual(["a", undefined]);
    expect(r.matches[1].groups).toEqual([undefined, "b"]);
  });

  it("does not loop on an empty match and shows no highlight for it", () => {
    const r = run("x*", G, "ab");
    expect(r.matches.length).toBe(3);
    expect(r.segments).toEqual([{ text: "ab", matched: false }]);
  });

  it("keeps markup in the test string as plain text", () => {
    const r = run("<b>", G, "<b>bold</b>");
    expect(r.segments[0]).toEqual({ text: "<b>", matched: true });
    expect(r.segments[1]).toEqual({ text: "bold</b>", matched: false });
  });

  it("stops at the match cap and says so", () => {
    const r = run(".", G, "x".repeat(REGEX_MAX_MATCHES + 10));
    expect(r.matches).toHaveLength(REGEX_MAX_MATCHES);
    expect(r.truncated).toBe(true);
    expect(run(".", G, "xyz").truncated).toBe(false);
  });

  it("reports an empty or invalid pattern", () => {
    expect(runRegex("", G, "x")).toEqual({ ok: false, error: "Please enter a regex pattern." });
    const bad = runRegex("(", G, "x");
    expect(!bad.ok && bad.error.startsWith("Invalid regex: ")).toBe(true);
  });
});
