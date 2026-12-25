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

/**
 * Percent-encodes every character but letters, digits and `-_.~`: the
 * built-in encoder leaves `!'()*` alone, so those are encoded as well.
 */
export function encodeUrlText(input: string): ToolResult {
  if (!input.trim()) return fail("Please enter text to encode.");
  try {
    return ok(
      encodeURIComponent(input).replace(
        /[!'()*]/g,
        (c) => `%${c.charCodeAt(0).toString(16).toUpperCase()}`,
      ),
    );
  } catch {
    // A lone surrogate cannot be encoded.
    return fail("Input contains characters that cannot be encoded.");
  }
}

export function decodeUrlText(input: string): ToolResult {
  const val = input.trim();
  if (!val) return fail("Please enter a URL-encoded string to decode.");
  try {
    return ok(decodeURIComponent(val));
  } catch {
    return fail("Invalid URL-encoded string. Please check your input.");
  }
}
