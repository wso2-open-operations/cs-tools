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

describe("xml fidelity", () => {
  it("keeps CDATA content untouched when beautifying and minifying", () => {
    const src = "<a><b><![CDATA[  <x> & y  ]]></b><c>t</c></a>";
    expect(beautifyXml(src)).toEqual({ ok: true, value: "<a>\n  <b><![CDATA[  <x> & y  ]]></b>\n  <c>t</c>\n</a>" });
    expect(minifyXml("<a>\n  <b><![CDATA[ \n <x> \n ]]></b>\n</a>")).toEqual({
      ok: true,
      value: "<a><b><![CDATA[ \n <x> \n ]]></b></a>",
    });
  });

  it("escapes attribute values and text when writing", () => {
    const r = beautifyXml('<a q="say &quot;hi&quot; &amp; &lt;go&gt;"><b>1 &lt; 2 &amp; 3</b><c>x</c></a>');
    expect(r).toEqual({
      ok: true,
      value: '<a q="say &quot;hi&quot; &amp; &lt;go>">\n  <b>1 &lt; 2 &amp; 3</b>\n  <c>x</c>\n</a>',
    });
    const lone = beautifyXml("<a><b>1 &lt; 2</b></a>");
    expect(lone).toEqual({ ok: true, value: "<a>\n  <b>1 &lt; 2</b>\n</a>" });
  });

  it("does not strip whitespace under xml:space=preserve, in either mode", () => {
    const src = '<a><p xml:space="preserve">  keep \n me  <i>  x </i></p> <q/></a>';
    expect(beautifyXml(src)).toEqual({
      ok: true,
      value: '<a>\n  <p xml:space="preserve">  keep \n me  <i>  x </i></p>\n  <q/>\n</a>',
    });
    expect(minifyXml(src)).toEqual({ ok: true, value: '<a><p xml:space="preserve">  keep \n me  <i>  x </i></p><q/></a>' });
  });

  it("keeps the space between inline elements in mixed content", () => {
    expect(minifyXml("<p>a <b>x</b> <i>y</i></p>")).toEqual({ ok: true, value: "<p>a <b>x</b> <i>y</i></p>" });
  });

  it("accepts a valid element called parsererror and still rejects broken XML", () => {
    expect(beautifyXml("<parsererror/>")).toEqual({ ok: true, value: "<parsererror/>" });
    expect(minifyXml("<a><parsererror>x</parsererror></a>")).toEqual({
      ok: true,
      value: "<a><parsererror>x</parsererror></a>",
    });
    expect(beautifyXml("<parsererror><b></parsererror>").ok).toBe(false);
    expect(minifyXml("<a><b></a>").ok).toBe(false);
  });

  it("trims XML whitespace in linear time and only the XML set", () => {
    const t0 = performance.now();
    const r = beautifyXml(`<a>a${" ".repeat(60000)}b</a>`);
    expect(performance.now() - t0).toBeLessThan(1000);
    expect(r.ok).toBe(true);
    expect(beautifyXml(" \t<a> x \r\n</a>\n")).toEqual({ ok: true, value: "<a>x</a>" });
    expect(beautifyXml("<a>\u00a0x\u00a0</a>")).toEqual({ ok: true, value: "<a>\u00a0x\u00a0</a>" });
  });
});
