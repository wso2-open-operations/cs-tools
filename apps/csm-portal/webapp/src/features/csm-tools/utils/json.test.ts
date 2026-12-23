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
import { beautifyJson, minifyJson } from "./json";

describe("json", () => {
  const input = '{"name":"Jane Doe","tags":["a","b"],"nested":{"n":1}}';

  it("beautifies with 2 or 4 spaces", () => {
    expect(beautifyJson(input, 2)).toEqual({
      ok: true,
      value: '{\n  "name": "Jane Doe",\n  "tags": [\n    "a",\n    "b"\n  ],\n  "nested": {\n    "n": 1\n  }\n}',
    });
    const four = beautifyJson('{"a":1}', 4);
    expect(four).toEqual({ ok: true, value: '{\n    "a": 1\n}' });
  });

  it("minifies", () => {
    expect(minifyJson('{\n  "a": [1, 2],\n  "b": null\n}')).toEqual({ ok: true, value: '{"a":[1,2],"b":null}' });
  });

  it("gives empty output for empty input, not an error", () => {
    expect(beautifyJson("  ")).toEqual({ ok: true, value: "" });
    expect(minifyJson("")).toEqual({ ok: true, value: "" });
  });

  it("reports invalid JSON with the parser's message", () => {
    const r = beautifyJson("{a:1}");
    expect(r.ok).toBe(false);
    expect(!r.ok && r.error.startsWith("Invalid JSON: ")).toBe(true);
    expect(minifyJson("[1,").ok).toBe(false);
  });
});
