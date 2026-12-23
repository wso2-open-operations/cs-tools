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
import { beautifyXml, minifyXml } from "./xml";

describe("xml", () => {
  const input = '<root a="1"><item>one</item><item>two</item><empty/><group><leaf>x</leaf></group></root>';

  it("beautifies with the chosen indent", () => {
    expect(beautifyXml(input, 2)).toEqual({
      ok: true,
      value: [
        '<root a="1">',
        "  <item>one</item>",
        "  <item>two</item>",
        "  <empty/>",
        "  <group>",
        "    <leaf>x</leaf>",
        "  </group>",
        "</root>",
      ].join("\n"),
    });
    const four = beautifyXml("<a><b>x</b></a>", 4);
    expect(four).toEqual({ ok: true, value: "<a>\n    <b>x</b>\n</a>" });
  });

  it("keeps a single text child on one line and trims it", () => {
    expect(beautifyXml("<a>\n   hello  \n</a>")).toEqual({ ok: true, value: "<a>hello</a>" });
  });

  it("gives empty output for empty input", () => {
    expect(beautifyXml("")).toEqual({ ok: true, value: "" });
    expect(minifyXml("  ")).toEqual({ ok: true, value: "" });
  });

  it("reports malformed XML", () => {
    const r = beautifyXml("<a><b></a>");
    expect(r.ok).toBe(false);
    expect(!r.ok && r.error.startsWith("Invalid XML: ")).toBe(true);
    expect(minifyXml("<a><b></a>")).toEqual({ ok: false, error: "Invalid XML: cannot minify." });
  });

  it("minifies by dropping whitespace between tags", () => {
    expect(minifyXml("<a>\n  <b>x</b>\n  <c/>\n</a>")).toEqual({ ok: true, value: "<a><b>x</b><c/></a>" });
  });
});
