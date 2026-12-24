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
import { decodeUrlText, encodeUrlText } from "./urlCodec";

describe("urlCodec", () => {
  it("encodes reserved characters and the ones encodeURIComponent leaves alone", () => {
    expect(encodeUrlText("a b&c=d/e?f")).toEqual({ ok: true, value: "a%20b%26c%3Dd%2Fe%3Ff" });
    expect(encodeUrlText("(x)*'!")).toEqual({ ok: true, value: "%28x%29%2A%27%21" });
  });

  it("encodes non-ASCII text as UTF-8", () => {
    expect(encodeUrlText("caf\u00e9")).toEqual({ ok: true, value: "caf%C3%A9" });
  });

  it("asks for input when blank", () => {
    expect(encodeUrlText(" ")).toEqual({ ok: false, error: "Please enter text to encode." });
    expect(decodeUrlText("")).toEqual({
      ok: false,
      error: "Please enter a URL-encoded string to decode.",
    });
  });

  it("decodes, leaving a plus sign as it is", () => {
    expect(decodeUrlText("a%20b+c%26")).toEqual({ ok: true, value: "a b+c&" });
  });

  it("reports a malformed escape", () => {
    expect(decodeUrlText("%E0%A4%A")).toEqual({
      ok: false,
      error: "Invalid URL-encoded string. Please check your input.",
    });
  });

  it("does not throw on a lone surrogate", () => {
    expect(encodeUrlText("\ud800").ok).toBe(false);
  });
});
