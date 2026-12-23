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

import { base64ToBytes, base64UrlToBase64 } from "./base64";
import { fail, ok, type ToolResult } from "./result";
import { formatXmlNode } from "./xml";

async function inflateRaw(bytes: Uint8Array): Promise<Uint8Array> {
  const ds = new DecompressionStream("deflate-raw");
  const writer = ds.writable.getWriter();
  const reader = ds.readable.getReader();
  // A write or close on a stream that is not deflate data rejects as well as
  // the read does; the read below reports it, so these must not go unhandled.
  writer.write(bytes as Uint8Array<ArrayBuffer>).catch(() => undefined);
  writer.close().catch(() => undefined);
  const chunks: Uint8Array[] = [];
  for (;;) {
    const { done, value } = await reader.read();
    if (done) break;
    chunks.push(value);
  }
  const total = new Uint8Array(chunks.reduce((s, c) => s + c.length, 0));
  let off = 0;
  for (const c of chunks) {
    total.set(c, off);
    off += c.length;
  }
  return total;
}

/**
 * Decodes a SAML message from either binding: URL-encoded, raw-deflated
 * Base64 (HTTP-Redirect) or plain Base64 (HTTP-POST). The XML is
 * pretty-printed when it parses and returned as decoded when it does not.
 * Nothing is verified: this only makes the message readable.
 */
export async function decodeSaml(input: string): Promise<ToolResult> {
  let val = input.trim();
  if (!val) return fail("Please paste a SAML request or response.");

  if (val.includes("%")) {
    try {
      val = decodeURIComponent(val);
    } catch {
      // Not valid percent-encoding: carry on with the text as pasted.
    }
  }

  let bytes: Uint8Array;
  try {
    bytes = base64ToBytes(base64UrlToBase64(val));
  } catch {
    return fail("Invalid Base64 encoding.");
  }

  let xml: string;
  try {
    xml = new TextDecoder().decode(await inflateRaw(bytes));
  } catch {
    xml = new TextDecoder().decode(bytes);
  }

  if (!xml.trim().startsWith("<")) return fail("Decoded content does not appear to be XML.");

  const doc = new DOMParser().parseFromString(xml, "application/xml");
  return ok(doc.querySelector("parsererror") ? xml : formatXmlNode(doc.documentElement, 0, "  "));
}
