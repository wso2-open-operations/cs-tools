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
import { isBusinessDayWeekend } from "@features/csm-sla/utils/businessDayWeekend";

const at = (iso: string): boolean => isBusinessDayWeekend(new Date(iso));

describe("isBusinessDayWeekend", () => {
  it("flips Friday to Saturday at midnight New York (winter, UTC-5)", () => {
    expect(at("2026-12-19T04:59:59Z")).toBe(false);
    expect(at("2026-12-19T05:00:00Z")).toBe(true);
  });

  it("flips Sunday to Monday at midnight New York (winter, UTC-5)", () => {
    expect(at("2026-12-21T04:59:59Z")).toBe(true);
    expect(at("2026-12-21T05:00:00Z")).toBe(false);
  });

  it("uses UTC-4 in summer (EDT)", () => {
    expect(at("2026-07-11T03:59:59Z")).toBe(false);
    expect(at("2026-07-11T04:00:00Z")).toBe(true);
    expect(at("2026-07-13T03:59:59Z")).toBe(true);
    expect(at("2026-07-13T04:00:00Z")).toBe(false);
  });

  it("handles the spring-forward weekend (2026-03-08)", () => {
    // Sat 03-07 is EST, Sun 03-08 switches to EDT at 02:00 local.
    expect(at("2026-03-07T04:59:59Z")).toBe(false);
    expect(at("2026-03-07T05:00:00Z")).toBe(true);
    // Monday 03-09 starts at 04:00Z (EDT).
    expect(at("2026-03-09T03:59:59Z")).toBe(true);
    expect(at("2026-03-09T04:00:00Z")).toBe(false);
  });

  it("handles the fall-back weekend (2026-11-01)", () => {
    // Sat 10-31 is EDT; Sun 11-01 falls back at 02:00 local to EST.
    expect(at("2026-10-31T03:59:59Z")).toBe(false);
    expect(at("2026-10-31T04:00:00Z")).toBe(true);
    // Monday 11-02 starts at 05:00Z (EST).
    expect(at("2026-11-02T04:59:59Z")).toBe(true);
    expect(at("2026-11-02T05:00:00Z")).toBe(false);
  });

  it("ignores the viewer's zone: Saturday evening New York is Sunday UTC", () => {
    expect(at("2026-12-20T02:00:00Z")).toBe(true);
    expect(at("2026-12-16T12:00:00Z")).toBe(false);
  });
});
