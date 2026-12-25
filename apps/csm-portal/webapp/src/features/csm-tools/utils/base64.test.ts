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
import {
  decodeBase64Text,
  decodeBase64UrlText,
  encodeBase64Text,
  encodeBase64UrlText,
  fromBase64,
  toBase64,
} from "./base64";

describe("base64", () => {
  it("encodes ASCII", () => {
    expect(encodeBase64Text("Hello, Jane Doe")).toEqual({ ok: true, value: "SGVsbG8sIEphbmUgRG9l" });
  });

  it("round-trips non-ASCII text as UTF-8", () => {
    const text = "caf\u00e9 \u2603 \u{1F600}";
    expect(toBase64(text)).toBe("Y2Fmw6kg4piDIPCfmIA=");
    expect(fromBase64(toBase64(text))).toBe(text);
  });

  it("encodes a large input without overflowing the stack", () => {
    const big = "a".repeat(300_000);
    expect(fromBase64(toBase64(big))).toBe(big);
  });

  it("asks for input when empty or blank", () => {
    expect(encodeBase64Text("  \n")).toEqual({ ok: false, error: "Please enter some text to encode." });
    expect(decodeBase64Text("")).toEqual({
      ok: false,
      error: "Please enter a Base64 string to decode.",
    });
  });

  it("trims the Base64 before decoding", () => {
    expect(decodeBase64Text("  SGVsbG8=\n")).toEqual({ ok: true, value: "Hello" });
  });

  it("reports malformed Base64", () => {
    expect(decodeBase64Text("not*base64!")).toEqual({
      ok: false,
      error: "Invalid Base64 string. Please check your input.",
    });
  });

  it("encodes Base64URL without padding and with the URL-safe alphabet", () => {
    // "\xfb\xff\xfe" style bytes: standard Base64 uses + and / here.
    expect(toBase64("??>>")).toBe("Pz8+Pg==");
    expect(encodeBase64UrlText("??>>")).toEqual({ ok: true, value: "Pz8-Pg" });
  });

  it("decodes Base64URL with the padding left off", () => {
    expect(decodeBase64UrlText("Pz8-Pg")).toEqual({ ok: true, value: "??>>" });
    expect(decodeBase64UrlText("SGVsbG8")).toEqual({ ok: true, value: "Hello" });
  });

  it("reports malformed Base64URL", () => {
    expect(decodeBase64UrlText("a")).toEqual({ ok: false, error: "Invalid Base64 URL string." });
    expect(decodeBase64UrlText(" ")).toEqual({
      ok: false,
      error: "Please enter a Base64 URL string to decode.",
    });
  });
});

describe("base64 robustness", () => {
  it("keeps a leading byte order mark when decoding", () => {
    const text = "\uFEFFhello";
    expect(fromBase64(toBase64(text))).toBe(text);
  });

  it("decodes wrapped Base64URL by ignoring line breaks before padding", () => {
    expect(decodeBase64UrlText("PHIv\nPg")).toEqual({ ok: true, value: "<r/>" });
    expect(decodeBase64UrlText("PHIv\r\n Pg==")).toMatchObject({ ok: true });
  });
});
