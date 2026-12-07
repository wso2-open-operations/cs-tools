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
import type { Item, Sla } from "@api/types";
import { makeItems, tiersOf } from "@/testing/fixtures";
import {
  bucketColor,
  bucketLabel,
  fmtBudget,
  fmtDuration,
  fmtSlaTime,
  isAckOnly,
  prettifyStatus,
  slaDetail,
  tiersWithoutResolution,
} from "./sla";

const HOUR = 3600;

/** A clock's sla block with `consumed` of `budget` hours used. */
const slaOf = (budgetHours: number, consumedHours: number, extra: Partial<Sla> = {}): Sla => ({
  state: "OK",
  budgetSeconds: budgetHours * HOUR,
  consumedSeconds: consumedHours * HOUR,
  remainingSeconds: Math.max(0, budgetHours - consumedHours) * HOUR,
  percentage: (consumedHours / budgetHours) * 100,
  running: true,
  priority: null,
  policyName: null,
  schedule: "business",
  startOn: null,
  endOn: null,
  pausedSince: null,
  ...extra,
});

describe("sla formatting", () => {
  it("prettifies an open status string: sentence case, underscores to spaces, known acronyms upper-case", () => {
    expect(prettifyStatus("WAITING_ON_PRODUCT_TEAM")).toBe("Waiting on product team");
    expect(prettifyStatus("WAITING_ON_CS")).toBe("Waiting on CS");
    expect(prettifyStatus("SLA_PAUSED")).toBe("SLA paused");
    expect(prettifyStatus("OPEN")).toBe("Open");
    expect(prettifyStatus("SOMETHING_NEW")).toBe("Something new");
    expect(prettifyStatus("")).toBe("");
  });

  it("names a finished clock by its kind", () => {
    expect(bucketLabel("finished", "acknowledgement")).toBe("Acknowledged");
    expect(bucketLabel("finished", "resolution")).toBe("Resolved");
    expect(bucketLabel("none", "resolution")).toBe("No SLA");
  });

  it.each([
    [3600, "1h"],
    [8 * 3600, "8h"],
    [24 * 3600, "24h"],
    [60 * 3600, "60h"],
    [30 * 60, "30m"],
  ])("formats a budget of %i seconds as %s", (seconds, text) => {
    expect(fmtBudget(seconds)).toBe(text);
  });

  it("formats a missing budget as a dash", () => {
    expect(fmtBudget(null)).toBe("—");
  });

  it("falls back to the none style and the raw value for a bucket it does not know", () => {
    expect(bucketLabel("somethingNew", "resolution")).toBe("somethingNew");
    expect(bucketColor("somethingNew")).toBe(bucketColor("none"));
    expect(bucketLabel("constructor", "resolution")).toBe("constructor");
    expect(bucketColor("constructor")).toBe(bucketColor("none"));
  });
});

describe("SLA time wording", () => {
  it.each([
    [0, "0m"],
    [30 * 60, "30m"],
    [59 * 60, "59m"],
    [3600, "1h"],
    [6 * 3600, "6h"],
    [118 * 3600, "118h"],
    [-5, "0m"],
  ])("words %i seconds as %s", (seconds, text) => {
    expect(fmtDuration(seconds)).toBe(text);
  });

  it("words a violated clock by how far past its budget it is, beyond 100 hours too, and never as a percentage", () => {
    expect(fmtSlaTime("violated", slaOf(24, 60))).toBe("Overdue by 36h");
    expect(fmtSlaTime("violated", slaOf(24, 142))).toBe("Overdue by 118h");
    expect(fmtSlaTime("violated", slaOf(24, 60))).not.toContain("%");
  });

  it("words at risk and on track by the time left, in minutes under one hour", () => {
    expect(fmtSlaTime("atRisk", slaOf(24, 18))).toBe("6h left");
    expect(fmtSlaTime("onTrack", slaOf(24, 2))).toBe("22h left");
    expect(fmtSlaTime("atRisk", slaOf(1, 0.9))).toBe("6m left");
  });

  it("words a paused clock by the day it paused, or nothing without one", () => {
    expect(fmtSlaTime("paused", slaOf(24, 5, { pausedSince: "2026-11-26T12:00:00Z" }))).toBe("since Nov 26");
    expect(fmtSlaTime("paused", slaOf(24, 5))).toBe("");
  });

  it("has no time text for a finished clock, no SLA, or an unknown bucket", () => {
    expect(fmtSlaTime("finished", slaOf(24, 5))).toBe("");
    expect(fmtSlaTime("none", slaOf(0, 0))).toBe("");
    expect(fmtSlaTime("somethingNew", slaOf(24, 5))).toBe("");
  });

  it("keeps the percentage, budget and schedule for the tooltip", () => {
    expect(slaDetail("violated", slaOf(24, 59, { percentage: 246 }))).toBe("246% of 24h budget · SLA hours on business");
    expect(slaDetail("violated", slaOf(24, 59, { percentage: 246, schedule: null }))).toBe("246% of 24h budget");
    expect(slaDetail("none", slaOf(0, 0))).toBe("");
  });

  it("finds a tier with no resolution SLA from the tier list, not by name, and tells an acknowledgement-only item", () => {
    const noResolution = tiersWithoutResolution(tiersOf(["X", "Y"]));
    expect([...noResolution]).toEqual(["X"]);
    const [, , ackOnly] = makeItems(["X", "Y"]).items;
    const [last] = makeItems(["X", "Y"]).items;
    expect(isAckOnly(ackOnly, noResolution)).toBe(true);
    expect(isAckOnly(last, noResolution)).toBe(false);
    // An item with a resolution clock is never acknowledgement-only, whatever its tier.
    expect(isAckOnly({ ...ackOnly, resolution: last.resolution } as Item, noResolution)).toBe(false);
    expect(tiersWithoutResolution(undefined).size).toBe(0);
  });
});
