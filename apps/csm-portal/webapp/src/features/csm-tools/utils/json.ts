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

function parseThen(input: string, render: (parsed: unknown) => string): ToolResult {
  const val = input.trim();
  if (!val) return ok("");
  try {
    return ok(render(JSON.parse(val)));
  } catch (e) {
    return fail(`Invalid JSON: ${e instanceof Error ? e.message : "parse error"}`);
  }
}

export function beautifyJson(input: string, indent: JsonIndent = 2): ToolResult {
  return parseThen(input, (parsed) => JSON.stringify(parsed, null, indent));
}

export function minifyJson(input: string): ToolResult {
  return parseThen(input, (parsed) => JSON.stringify(parsed));
}
