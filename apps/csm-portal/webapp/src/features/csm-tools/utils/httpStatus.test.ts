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
import { HTTP_STATUSES } from "./httpStatusData";
import { filterHttpStatuses } from "./httpStatus";

describe("filterHttpStatuses", () => {
  it("lists every status, grouped by class in order", () => {
    const groups = filterHttpStatuses("");
    expect(groups.map((g) => g.category)).toEqual([1, 2, 3, 4, 5]);
    expect(groups.map((g) => g.label)).toEqual([
      "1xx Informational",
      "2xx Success",
      "3xx Redirection",
      "4xx Client Error",
      "5xx Server Error",
    ]);
    expect(groups.reduce((n, g) => n + g.statuses.length, 0)).toBe(HTTP_STATUSES.length);
    expect(HTTP_STATUSES).toHaveLength(61);
  });

  it("matches on code, name or description, ignoring case", () => {
    expect(filterHttpStatuses("404")[0].statuses.map((s) => s.code)).toEqual([404]);
    expect(filterHttpStatuses("teapot")[0].statuses.map((s) => s.code)).toEqual([418]);
    expect(filterHttpStatuses("RATE LIMITING")[0].statuses.map((s) => s.code)).toEqual([429]);
  });

  it("matches a code fragment across classes", () => {
    const groups = filterHttpStatuses("20");
    expect(groups.some((g) => g.category === 2)).toBe(true);
    expect(groups.flatMap((g) => g.statuses).every((s) => s.code.toString().includes("20") || s.name.toLowerCase().includes("20") || s.description.toLowerCase().includes("20"))).toBe(true);
  });

  it("returns nothing for no match", () => {
    expect(filterHttpStatuses("zzzz")).toEqual([]);
  });
});

describe("httpStatusData 203", () => {
  it("describes 203 as RFC 9110 does", async () => {
    const { HTTP_STATUSES } = await import("./httpStatusData");
    expect(HTTP_STATUSES.find((s) => s.code === 203)?.description).toBe(
      "A proxy modified the content of the origin server's successful response.",
    );
  });
});
