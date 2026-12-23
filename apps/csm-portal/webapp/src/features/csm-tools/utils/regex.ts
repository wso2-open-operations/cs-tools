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

export interface RegexFlags {
  g: boolean;
  i: boolean;
  m: boolean;
  s: boolean;
}

export interface RegexMatch {
  index: number;
  length: number;
  value: string;
  /** Capture groups in order; `undefined` for a group that did not take part. */
  groups: Array<string | undefined>;
}

/** A run of the test string, either matched or not, for rendering as spans. */
export interface RegexSegment {
  text: string;
  matched: boolean;
}

export interface RegexRun {
  matches: RegexMatch[];
  segments: RegexSegment[];
  /** True when the match cap was reached and later matches were left out. */
  truncated: boolean;
}

/** What the page sends the worker. */
export interface RegexRequest {
  id: number;
  pattern: string;
  flags: RegexFlags;
  text: string;
}

/** What the worker sends back for the request with the same id. */
export interface RegexResponse {
  id: number;
  result: ToolResult<RegexRun>;
}

/** A pattern like `.` over a long text would otherwise yield an unrenderable number of matches. */
export const REGEX_MAX_MATCHES = 5000;

export function runRegex(pattern: string, flags: RegexFlags, text: string): ToolResult<RegexRun> {
  if (!pattern) return fail("Please enter a regex pattern.");
  const flagString = (["g", "i", "m", "s"] as const).filter((f) => flags[f]).join("");
  let re: RegExp;
  try {
    re = new RegExp(pattern, flagString);
  } catch (e) {
    return fail(`Invalid regex: ${e instanceof Error ? e.message : "bad pattern"}`);
  }

  const matches: RegexMatch[] = [];
  let truncated = false;
  const push = (m: RegExpExecArray): void => {
    matches.push({ index: m.index, length: m[0].length, value: m[0], groups: m.slice(1) });
  };
  if (flags.g) {
    re.lastIndex = 0;
    let m: RegExpExecArray | null;
    while ((m = re.exec(text)) !== null) {
      if (matches.length >= REGEX_MAX_MATCHES) {
        truncated = true;
        break;
      }
      push(m);
      if (m[0].length === 0) re.lastIndex++;
    }
  } else {
    const m = re.exec(text);
    if (m) push(m);
  }

  const segments: RegexSegment[] = [];
  let last = 0;
  for (const m of matches) {
    // An empty match highlights nothing and must not split the text around it.
    if (m.length === 0) continue;
    if (m.index > last) segments.push({ text: text.slice(last, m.index), matched: false });
    segments.push({ text: m.value, matched: true });
    last = m.index + m.length;
  }
  if (last < text.length) segments.push({ text: text.slice(last), matched: false });

  return ok({ matches, segments, truncated });
}
