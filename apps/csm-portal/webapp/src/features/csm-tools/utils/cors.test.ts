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
import { buildCorsHeaders, isValidMaxAge, type CorsOptions } from "./cors";

const DEFAULTS: CorsOptions = {
  origin: "*",
  methods: ["GET", "POST", "OPTIONS"],
  allowHeaders: "Content-Type, Authorization",
  exposeHeaders: "",
  maxAge: "86400",
  credentials: false,
};

describe("buildCorsHeaders", () => {
  it("builds the default set", () => {
    expect(buildCorsHeaders(DEFAULTS)).toBe(
      [
        "Access-Control-Allow-Origin: *",
        "Access-Control-Allow-Methods: GET, POST, OPTIONS",
        "Access-Control-Allow-Headers: Content-Type, Authorization",
        "Access-Control-Max-Age: 86400",
      ].join("\n"),
    );
  });

  it("falls back to * for a blank origin and trims fields", () => {
    expect(buildCorsHeaders({ ...DEFAULTS, origin: "  ", methods: [], allowHeaders: "", maxAge: "" })).toBe(
      "Access-Control-Allow-Origin: *",
    );
    expect(buildCorsHeaders({ ...DEFAULTS, origin: " https://app.example.com " }).split("\n")[0]).toBe(
      "Access-Control-Allow-Origin: https://app.example.com",
    );
  });

  it("lists methods in a fixed order and adds expose headers and credentials", () => {
    const out = buildCorsHeaders({
      ...DEFAULTS,
      methods: ["HEAD", "DELETE", "GET"],
      exposeHeaders: "X-Request-Id",
      credentials: true,
    });
    expect(out).toContain("Access-Control-Allow-Methods: GET, DELETE, HEAD\n");
    expect(out).toContain("Access-Control-Expose-Headers: X-Request-Id\n");
    expect(out.endsWith("Access-Control-Allow-Credentials: true")).toBe(true);
  });
});

describe("buildCorsHeaders Max-Age", () => {
  it("emits digits only and leaves out anything else", () => {
    expect(buildCorsHeaders({ ...DEFAULTS, maxAge: " 600 " })).toContain("Access-Control-Max-Age: 600");
    for (const bad of ["1e3", "-5", "1.5", "60\nX-Evil: 1", "abc"]) {
      expect(buildCorsHeaders({ ...DEFAULTS, maxAge: bad })).not.toContain("Max-Age");
    }
    expect(isValidMaxAge("")).toBe(true);
    expect(isValidMaxAge("1e3")).toBe(false);
  });
});
