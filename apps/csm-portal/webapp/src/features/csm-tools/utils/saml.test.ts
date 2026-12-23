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
import { toBase64 } from "./base64";
import { decodeSaml } from "./saml";

const XML =
  '<samlp:AuthnRequest xmlns:samlp="urn:oasis:names:tc:SAML:2.0:protocol" ID="_00000000" Version="2.0">' +
  "<saml:Issuer xmlns:saml=\"urn:oasis:names:tc:SAML:2.0:assertion\">https://sp.example.com</saml:Issuer>" +
  "</samlp:AuthnRequest>";

const PRETTY = [
  '<samlp:AuthnRequest xmlns:samlp="urn:oasis:names:tc:SAML:2.0:protocol" ID="_00000000" Version="2.0">',
  '  <saml:Issuer xmlns:saml="urn:oasis:names:tc:SAML:2.0:assertion">https://sp.example.com</saml:Issuer>',
  "</samlp:AuthnRequest>",
].join("\n");

async function deflateRaw(text: string): Promise<Uint8Array> {
  const cs = new CompressionStream("deflate-raw");
  const writer = cs.writable.getWriter();
  void writer.write(new TextEncoder().encode(text));
  void writer.close();
  const chunks: Uint8Array[] = [];
  const reader = cs.readable.getReader();
  for (;;) {
    const { done, value } = await reader.read();
    if (done) break;
    chunks.push(value);
  }
  return new Uint8Array(chunks.flatMap((c) => Array.from(c)));
}

function bytesToBase64(bytes: Uint8Array): string {
  return btoa(String.fromCharCode(...bytes));
}

describe("decodeSaml", () => {
  it("decodes a plain Base64 message (HTTP-POST binding)", async () => {
    expect(await decodeSaml(toBase64(XML))).toEqual({ ok: true, value: PRETTY });
  });

  it("decodes a URL-encoded, raw-deflated message (HTTP-Redirect binding)", async () => {
    const encoded = encodeURIComponent(bytesToBase64(await deflateRaw(XML)));
    expect(await decodeSaml(encoded)).toEqual({ ok: true, value: PRETTY });
  });

  it("accepts the URL-safe alphabet", async () => {
    const b64 = bytesToBase64(await deflateRaw(XML)).replace(/\+/g, "-").replace(/\//g, "_");
    expect(await decodeSaml(b64)).toEqual({ ok: true, value: PRETTY });
  });

  it("returns the text as decoded when it starts like XML but does not parse", async () => {
    const broken = "<a><b></a>";
    expect(await decodeSaml(toBase64(broken))).toEqual({ ok: true, value: broken });
  });

  it("asks for input when blank", async () => {
    expect(await decodeSaml("  ")).toEqual({ ok: false, error: "Please paste a SAML request or response." });
  });

  it("reports input that is not Base64", async () => {
    expect(await decodeSaml("***")).toEqual({ ok: false, error: "Invalid Base64 encoding." });
  });

  it("reports content that is not XML", async () => {
    expect(await decodeSaml(toBase64("just some text"))).toEqual({
      ok: false,
      error: "Decoded content does not appear to be XML.",
    });
  });
});
