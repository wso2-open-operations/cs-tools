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

import { describe, expect, it } from "vitest";

import { DRILLDOWN_PATH, drilldownUrl, parseDrilldown, validDays } from "./drilldownRoute";

const parse = (url: string) => parseDrilldown(new URLSearchParams(url.split("?")[1]));

describe("drilldownRoute", () => {
  it("round-trips a segment through its address", () => {
    const url = drilldownUrl({ dimension: "qualifiedByUtm", label: "a&b=c", outcome: "ELIGIBLE" }, "UTM: a&b=c", 14);
    expect(url.startsWith(`${DRILLDOWN_PATH}?`)).toBe(true);
    expect(parse(url)).toEqual({
      query: { dimension: "qualifiedByUtm", label: "a&b=c", outcome: "ELIGIBLE", series: undefined },
      title: "UTM: a&b=c",
      days: 14,
    });
  });

  it("refuses an unknown chart or a missing label", () => {
    expect(parseDrilldown(new URLSearchParams("dimension=nope&label=x"))).toBeNull();
    expect(parseDrilldown(new URLSearchParams("dimension=region"))).toBeNull();
  });

  it("uses the label as the heading when the link has none", () => {
    expect(parseDrilldown(new URLSearchParams("dimension=region&label=us"))?.title).toBe("us");
  });

  it("accepts only the periods the overview offers", () => {
    expect(validDays("30")).toBe(30);
    expect(validDays("999")).toBe(7);
    expect(validDays(null)).toBe(7);
  });
});
