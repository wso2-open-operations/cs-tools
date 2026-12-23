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

export type JsonIndent = 2 | 4;

/**
 * Re-lays out JSON text that is already known to be valid, token by token, so
 * number tokens (and string escapes) come out exactly as written. Going through
 * JSON.parse and JSON.stringify would round a large integer to the nearest
 * double and turn 1e400 into null. `indent` 0 minifies.
 */
export function layoutJson(text: string, indent: number): string {
  const pretty = indent > 0;
  const pad = " ".repeat(indent);
  let out = "";
  let depth = 0;
  const newline = (): void => {
    if (pretty) out += "\n" + pad.repeat(depth);
  };
  const nextSignificant = (from: number): string => {
    let j = from;
    while (j < text.length && /[ \t\r\n]/.test(text[j])) j++;
    return text[j];
  };
  let i = 0;
  while (i < text.length) {
    const c = text[i];
    if (c === " " || c === "\t" || c === "\r" || c === "\n") {
      i++;
    } else if (c === '"') {
      let j = i + 1;
      while (text[j] !== '"') j += text[j] === "\\" ? 2 : 1;
      out += text.slice(i, j + 1);
      i = j + 1;
    } else if (c === "{" || c === "[") {
      out += c;
      i++;
      const close = c === "{" ? "}" : "]";
      if (nextSignificant(i) === close) {
        out += close;
        while (text[i] !== close) i++;
        i++;
      } else {
        depth++;
        newline();
      }
    } else if (c === "}" || c === "]") {
      depth--;
      newline();
      out += c;
      i++;
    } else if (c === ",") {
      out += ",";
      newline();
      i++;
    } else if (c === ":") {
      out += pretty ? ": " : ":";
      i++;
    } else {
      // A number, true, false or null: copied untouched.
      let j = i;
      while (j < text.length && !/[ \t\r\n,:\]}]/.test(text[j])) j++;
      out += text.slice(i, j);
      i = j;
    }
  }
  return out;
}

function parseThen(input: string, indent: number): ToolResult {
  const val = input.trim();
  if (!val) return ok("");
  try {
    // Parsed only to prove the text is valid JSON; the output is laid out from the text itself.
    JSON.parse(val);
    return ok(layoutJson(val, indent));
  } catch (e) {
    return fail(`Invalid JSON: ${e instanceof Error ? e.message : "parse error"}`);
  }
}

export function beautifyJson(input: string, indent: JsonIndent = 2): ToolResult {
  return parseThen(input, indent);
}

export function minifyJson(input: string): ToolResult {
  return parseThen(input, 0);
}
