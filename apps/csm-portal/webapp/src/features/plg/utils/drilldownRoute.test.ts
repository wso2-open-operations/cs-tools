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

import { describe, expect, it, vi } from "vitest";

import { DRILLDOWN_PATH, drilldownUrl, parseDrilldown, parsePage, validDays } from "./drilldownRoute";

const parse = (url: string) => parseDrilldown(new URLSearchParams(url.split("?")[1]));

describe("drilldownRoute", () => {
  it("keeps the chart's start date, so a UTC midnight does not move it", () => {
    const url = drilldownUrl({ dimension: "region", label: "us" }, "Region: us", 7, "2026-12-08");
    vi.useFakeTimers();
    vi.setSystemTime(Date.UTC(2026, 11, 15, 0, 5));
    expect(parse(url)?.from).toBe("2026-12-08");
    vi.useRealTimers();
  });

  it("counts back from today for a link with no usable start date", () => {
    vi.useFakeTimers();
    vi.setSystemTime(Date.UTC(2026, 11, 14, 12, 0));
    for (const from of ["", "&from=nope", "&from=2026-02-31", "&from=2026-12-8"]) {
      expect(parseDrilldown(new URLSearchParams(`dimension=region&label=us&days=7${from}`))?.from).toBe("2026-12-08");
    }
    vi.useRealTimers();
  });

  it("reads a page, and falls back to the first for anything it cannot trust", () => {
    const page = (v: string) => parsePage(new URLSearchParams(`page=${v}`));
    expect(page("3")).toBe(2);
    for (const bad of ["abc", "0", "-4", "1.5", "1e308", "1e21", "99999999999"]) expect(page(bad)).toBe(0);
  });

  it("round-trips a segment through its address", () => {
    const url = drilldownUrl({ dimension: "qualifiedByCampaign", label: "a&b=c", outcome: "ELIGIBLE" }, "UTM: a&b=c", 14, "2026-12-02");
    expect(url.startsWith(`${DRILLDOWN_PATH}?`)).toBe(true);
    expect(parse(url)).toEqual({
      query: { dimension: "qualifiedByCampaign", label: "a&b=c", outcome: "ELIGIBLE", series: undefined },
      title: "UTM: a&b=c",
      days: 14,
      from: "2026-12-02",
    });
  });

  it("opens an activated product's segment", () => {
    const url = drilldownUrl({ dimension: "activatedProduct", label: "API Platform" }, "Activated product: API Platform", 7, "2026-12-08");
    expect(parse(url)?.query).toEqual({ dimension: "activatedProduct", label: "API Platform", outcome: undefined, series: undefined });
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
