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

import { fail, ok, type ToolResult } from "./result";

/** Unicode-safe Base64 of a string (UTF-8 bytes, standard alphabet, padded). */
export function toBase64(str: string): string {
  const bytes = new TextEncoder().encode(str);
  let binary = "";
  // Chunked so a large input cannot overflow the call stack through spread arguments.
  for (let i = 0; i < bytes.length; i += 0x8000) {
    binary += String.fromCharCode(...bytes.subarray(i, i + 0x8000));
  }
  return btoa(binary);
}

/** Inverse of {@link toBase64}. Throws on malformed Base64. */
export function fromBase64(b64: string): string {
  // ignoreBOM keeps a leading U+FEFF in the text instead of dropping it.
  return new TextDecoder("utf-8", { ignoreBOM: true }).decode(base64ToBytes(b64));
}

/** Raw bytes of a standard Base64 string. Throws on malformed Base64. */
export function base64ToBytes(b64: string): Uint8Array {
  const raw = atob(b64);
  const bytes = new Uint8Array(raw.length);
  for (let i = 0; i < raw.length; i++) bytes[i] = raw.charCodeAt(i);
  return bytes;
}

/** Turns a Base64URL string into standard padded Base64. */
export function base64UrlToBase64(str: string): string {
  // Line breaks and spaces are not part of the data: strip them before the
  // length is measured for padding, so wrapped input decodes.
  let out = str.replace(/[\t\n\f\r ]+/g, "").replace(/-/g, "+").replace(/_/g, "/");
  while (out.length % 4) out += "=";
  return out;
}

/** Decodes Base64URL (padding optional) into a string. Throws on malformed input. */
export function fromBase64Url(str: string): string {
  return fromBase64(base64UrlToBase64(str));
}

export function encodeBase64Text(input: string): ToolResult {
  if (!input.trim()) return fail("Please enter some text to encode.");
  try {
    return ok(toBase64(input));
  } catch (e) {
    return fail(`Encoding failed: ${e instanceof Error ? e.message : "unknown error"}`);
  }
}

export function decodeBase64Text(input: string): ToolResult {
  const val = input.trim();
  if (!val) return fail("Please enter a Base64 string to decode.");
  try {
    return ok(fromBase64(val));
  } catch {
    return fail("Invalid Base64 string. Please check your input.");
  }
}

export function encodeBase64UrlText(input: string): ToolResult {
  if (!input.trim()) return fail("Please enter some text to encode.");
  try {
    return ok(toBase64(input).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, ""));
  } catch (e) {
    return fail(`Encoding failed: ${e instanceof Error ? e.message : "unknown error"}`);
  }
}

export function decodeBase64UrlText(input: string): ToolResult {
  const val = input.trim();
  if (!val) return fail("Please enter a Base64 URL string to decode.");
  try {
    return ok(fromBase64Url(val));
  } catch {
    return fail("Invalid Base64 URL string.");
  }
}
