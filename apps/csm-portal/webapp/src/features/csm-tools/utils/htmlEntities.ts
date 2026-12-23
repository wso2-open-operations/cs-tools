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

export function encodeHtmlText(input: string): ToolResult {
  if (!input.trim()) return fail("Please enter some text to encode.");
  return ok(
    input
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;")
      .replace(/'/g, "&#39;"),
  );
}

/**
 * Decodes named and numeric character references with the browser's own
 * HTML parser. Every `<` is escaped first, so no tag can form: the parse
 * yields text only and nothing in the input is ever treated as markup. A
 * bare `<` therefore stays a `<` in the output, as it does when decoding
 * into a textarea.
 */
export function decodeHtmlText(input: string): ToolResult {
  // Trimming only detects blank input: the original text is decoded, so
  // boundary whitespace survives an encode, decode, encode round trip.
  if (!input.trim()) return fail("Please enter an HTML-encoded string to decode.");
  // An explicit body container: without it the parser drops whitespace that a
  // reference such as &#32; decodes to at the very start of the text.
  const doc = new DOMParser().parseFromString(`<!doctype html><body>${input.replace(/</g, "&lt;")}`, "text/html");
  return ok(doc.body.textContent ?? "");
}
