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
import { decodeHtmlText, encodeHtmlText } from "./htmlEntities";

describe("htmlEntities", () => {
  it("escapes the five special characters", () => {
    expect(encodeHtmlText(`<a href="x">Tom & 'Jerry'</a>`)).toEqual({
      ok: true,
      value: "&lt;a href=&quot;x&quot;&gt;Tom &amp; &#39;Jerry&#39;&lt;/a&gt;",
    });
  });

  it("asks for input when blank", () => {
    expect(encodeHtmlText("")).toEqual({ ok: false, error: "Please enter some text to encode." });
    expect(decodeHtmlText("  ")).toEqual({
      ok: false,
      error: "Please enter an HTML-encoded string to decode.",
    });
  });

  it("decodes named and numeric references", () => {
    expect(decodeHtmlText("&lt;b&gt; &amp; &quot;x&quot; &#39;y&#39; &#x41; &copy; &nbsp;|")).toEqual({
      ok: true,
      value: '<b> & "x" \'y\' A \u00a9 \u00a0|',
    });
  });

  it("round-trips the encoder's output", () => {
    const text = `<script>alert("x")</script> & more`;
    const encoded = encodeHtmlText(text);
    expect(encoded.ok && decodeHtmlText(encoded.value)).toEqual({ ok: true, value: text });
  });

  it("never treats the input as markup: tags stay as text", () => {
    expect(decodeHtmlText(`<img src=x onerror="alert(1)"> &amp; <b>hi</b>`)).toEqual({
      ok: true,
      value: `<img src=x onerror="alert(1)"> & <b>hi</b>`,
    });
  });

  it("leaves an unknown reference as typed", () => {
    expect(decodeHtmlText("&bogus; & done")).toEqual({
      ok: true,
      value: "&bogus; & done",
    });
  });
});

describe("decodeHtmlText leading whitespace", () => {
  it("keeps whitespace that a reference decodes to at the start", () => {
    expect(decodeHtmlText("&#32;hello")).toEqual({ ok: true, value: " hello" });
    expect(decodeHtmlText("&#10;&#9;x")).toEqual({ ok: true, value: "\n\tx" });
  });

  it("still leaves pasted tags as text", () => {
    expect(decodeHtmlText("<b>&#32;x")).toEqual({ ok: true, value: "<b> x" });
  });
});

describe("boundary whitespace", () => {
  it("survives encode, decode, encode", () => {
    const text = "  x \n";
    const encoded = encodeHtmlText(text);
    expect(encoded).toEqual({ ok: true, value: text });
    const decoded = encoded.ok ? decodeHtmlText(encoded.value) : encoded;
    expect(decoded).toEqual({ ok: true, value: text });
    expect(decoded.ok && encodeHtmlText(decoded.value)).toEqual({ ok: true, value: text });
  });
});
