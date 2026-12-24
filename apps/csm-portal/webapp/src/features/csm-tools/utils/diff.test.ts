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
import { computeDiff, diffText } from "./diff";

describe("diffText", () => {
  it("marks added, removed and unchanged lines", () => {
    const r = diffText("one\ntwo\nthree", "one\n2\nthree\nfour");
    expect(r).toEqual({
      ok: true,
      value: {
        lines: [
          { kind: "eq", text: "one" },
          { kind: "del", text: "two" },
          { kind: "add", text: "2" },
          { kind: "eq", text: "three" },
          { kind: "add", text: "four" },
        ],
        added: 2,
        removed: 1,
      },
    });
  });

  it("reports identical texts as all unchanged", () => {
    const r = diffText("a\nb", "a\nb");
    expect(r.ok && [r.value.added, r.value.removed]).toEqual([0, 0]);
  });

  it("treats an empty side as one empty line", () => {
    const r = diffText("", "x");
    expect(r.ok && r.value.lines).toEqual([
      { kind: "del", text: "" },
      { kind: "add", text: "x" },
    ]);
  });

  it("asks for input when both sides are empty", () => {
    expect(diffText("", "")).toEqual({ ok: false, error: "Please enter text in both panels." });
  });

  it("refuses more than 2000 lines on either side", () => {
    const big = Array.from({ length: 2001 }, (_, i) => String(i)).join("\n");
    expect(diffText(big, "x")).toEqual({ ok: false, error: "Input too large (max 2000 lines each)." });
    expect(diffText("x", big).ok).toBe(false);
    const edge = Array.from({ length: 2000 }, (_, i) => String(i)).join("\n");
    expect(diffText(edge, edge).ok).toBe(true);
  });
});

describe("computeDiff", () => {
  it("lists a removal before the addition that replaces it, as the original does", () => {
    expect(computeDiff(["a"], ["b"])).toEqual([
      { kind: "del", text: "a" },
      { kind: "add", text: "b" },
    ]);
  });
});
